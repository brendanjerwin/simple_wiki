package server

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
)

// AgentTurnJobName is the queue name shared by every AgentTurnJob; concurrency
// is controlled by JobQueueCoordinator.RegisterQueue at startup.
const AgentTurnJobName = "AgentTurn"

// Structured log keys repeated across this file. Hoisted into constants so
// rename / typo / consistency concerns surface at compile time rather than as
// silently-divergent log fields.
const (
	logKeyError      = "error"
	logKeyPage       = "page"
	logKeyScheduleID = "schedule_id"
	logKeyRequestID  = "request_id"
)

// ErrNoScheduledTurnAgent is returned by a ScheduledTurnRunner when no AG-UI
// agent endpoint is currently available for the page's scheduled turn. This is
// treated as transient (e.g. adapter restart) so AgentTurnJob retries within
// its bounded retry window before recording ERROR.
var ErrNoScheduledTurnAgent = errors.New("no AG-UI agent available for scheduled turn")

// ScheduledTurnInvocation describes one scheduled turn to execute against the
// page's resolved AG-UI agent endpoint.
type ScheduledTurnInvocation struct {
	RequestID    string
	Page         string
	ScheduleID   string
	Prompt       string
	MaxTurns     int32
	AllowedTools []string
}

// ScheduledTurnOutcome carries the terminal result of one scheduled-agent turn.
type ScheduledTurnOutcome struct {
	TerminalStatus  apiv1.ScheduleStatus
	ErrorMessage    string
	DurationSeconds int32
	// FinalText is the accumulated assistant text emitted during the AG-UI run.
	// When non-empty and the agent did not call AppendBackgroundActivitySummary
	// directly, AgentTurnJob records a bounded fallback summary so native AG-UI
	// agents without wiki MCP tools still leave an audit trail.
	FinalText string
}

// ScheduledTurnRunner executes a single scheduled agent turn over AG-UI and
// returns its terminal outcome.
type ScheduledTurnRunner interface {
	RunScheduledTurn(ctx context.Context, req ScheduledTurnInvocation) (*ScheduledTurnOutcome, error)
}

// DelegatingScheduledTurnRunner forwards scheduled turns to a late-bound
// ScheduledTurnRunner installed by bootstrap once the AG-UI outbound client
// is constructed. Returns ErrNoScheduledTurnAgent until a runner is wired.
type DelegatingScheduledTurnRunner struct {
	mu     sync.RWMutex
	runner ScheduledTurnRunner
}

// Set installs or replaces the underlying ScheduledTurnRunner.
func (d *DelegatingScheduledTurnRunner) Set(runner ScheduledTurnRunner) {
	d.mu.Lock()
	d.runner = runner
	d.mu.Unlock()
}

// RunScheduledTurn implements ScheduledTurnRunner.
func (d *DelegatingScheduledTurnRunner) RunScheduledTurn(ctx context.Context, req ScheduledTurnInvocation) (*ScheduledTurnOutcome, error) {
	d.mu.RLock()
	runner := d.runner
	d.mu.RUnlock()
	if runner == nil {
		return nil, ErrNoScheduledTurnAgent
	}
	return runner.RunScheduledTurn(ctx, req)
}

// ScheduledTurnTracker tracks in-flight scheduled turns so process shutdown
// cancels all active outbound AG-UI runs cleanly and lets each job stamp
// SCHEDULE_STATUS_INTERRUPTED with its real elapsed duration.
type ScheduledTurnTracker struct {
	mu          sync.Mutex
	active      map[string]context.CancelFunc
	shuttingDn  bool
	shutdownMsg string
}

// NewScheduledTurnTracker constructs an empty ScheduledTurnTracker.
func NewScheduledTurnTracker() *ScheduledTurnTracker {
	return &ScheduledTurnTracker{
		active: make(map[string]context.CancelFunc),
	}
}

// Register creates a child context for one in-flight scheduled turn. If
// shutdown has already been initiated, the returned context is immediately
// cancelled.
func (t *ScheduledTurnTracker) Register(requestID string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	t.mu.Lock()
	if t.shuttingDn {
		t.mu.Unlock()
		cancel()
		return ctx, func() {
			// No-op: turn was not registered because shutdown is already in progress.
		}
	}
	t.active[requestID] = cancel
	t.mu.Unlock()

	unregister := func() {
		t.mu.Lock()
		delete(t.active, requestID)
		t.mu.Unlock()
		cancel()
	}
	return ctx, unregister
}

// CancelAll cancels every currently active scheduled turn and records reason
// so in-flight jobs transition cleanly to SCHEDULE_STATUS_INTERRUPTED.
// Returns the number of turns signalled.
func (t *ScheduledTurnTracker) CancelAll(reason string) int {
	t.mu.Lock()
	t.shuttingDn = true
	if t.shutdownMsg == "" {
		t.shutdownMsg = reason
	}
	cancels := make([]context.CancelFunc, 0, len(t.active))
	for id, fn := range t.active {
		cancels = append(cancels, fn)
		delete(t.active, id)
	}
	t.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	return len(cancels)
}

// ShutdownReason returns the reason recorded by CancelAll and whether shutdown
// has been initiated.
func (t *ScheduledTurnTracker) ShutdownReason() (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.shutdownMsg, t.shuttingDn
}

// defaultAgentRetryWindow is the max wall-clock time AgentTurnJob will keep
// retrying when RunScheduledTurn returns ErrNoScheduledTurnAgent (for example
// while the local acp-adapter or remote AG-UI host restarts).
const defaultAgentRetryWindow = 90 * time.Second

// agentRetryBackoffs is the base exponential backoff schedule (1 s, 2 s, 4 s).
// Subsequent waits use agentRetryMaxBackoff. Equal jitter is applied on every
// wait so concurrent cron fires do not stampede a restarting adapter.
var agentRetryBackoffs = []time.Duration{
	1 * time.Second,
	2 * time.Second,
	4 * time.Second,
}

const agentRetryMaxBackoff = 5 * time.Second

// fallbackSummaryWriter attaches a fallback summary to a RUNNING background
// activity entry when the scheduled agent produced final text without calling
// AppendBackgroundActivitySummary directly.
type fallbackSummaryWriter interface {
	AttachFallbackSummaryIfMissing(page, scheduleID, summary string) error
}

// AgentTurnJob drives one fire of one schedule on one page. It is a Job
// (compatible with JobQueueCoordinator) so cron firings flow through the
// existing concurrency machinery.
//
// Lifecycle of one Execute() call:
//  1. Snapshot the schedule so we know prompt + max_turns + allowed_tools.
//  2. Apply the staleness-aware single-in-flight guard (skip fresh RUNNING;
//     reclaim zombie RUNNING past 2× hard timeout).
//  3. Transition to RUNNING (seeding the background_activity entry).
//  4. Invoke ScheduledTurnRunner.RunScheduledTurn (with bounded retry + equal
//     jitter on ErrNoScheduledTurnAgent and an overall deadline = hardTimeout).
//  5. Attach fallback summary text if the agent returned text without calling
//     AppendBackgroundActivitySummary, then transition to OK / WARN / ERROR /
//     TIMEOUT / MAX_TURNS / INTERRUPTED.
type AgentTurnJob struct {
	store            *AgentScheduleStore
	runner           ScheduledTurnRunner
	chatContextStore fallbackSummaryWriter
	tracker          *ScheduledTurnTracker
	page             string
	scheduleID       string
	hardTimeout      time.Duration
	retryWindow      time.Duration
	retrySleep       func(time.Duration)
}

// NewAgentTurnJob constructs a job for one cron fire of one schedule.
func NewAgentTurnJob(store *AgentScheduleStore, runner ScheduledTurnRunner, page, scheduleID string, hardTimeout time.Duration) *AgentTurnJob {
	return &AgentTurnJob{
		store:       store,
		runner:      runner,
		page:        page,
		scheduleID:  scheduleID,
		hardTimeout: hardTimeout,
		retryWindow: defaultAgentRetryWindow,
	}
}

// WithChatContextStore attaches a fallback summary writer so native AG-UI
// agents that return text without calling AppendBackgroundActivitySummary still
// populate background_activity.
func (j *AgentTurnJob) WithChatContextStore(store fallbackSummaryWriter) *AgentTurnJob {
	j.chatContextStore = store
	return j
}

// WithShutdownTracker attaches a ScheduledTurnTracker so process shutdown
// cancels in-flight AG-UI runs and records SCHEDULE_STATUS_INTERRUPTED.
func (j *AgentTurnJob) WithShutdownTracker(tracker *ScheduledTurnTracker) *AgentTurnJob {
	j.tracker = tracker
	return j
}

// WithAgentRetryWindow overrides the no-agent retry window and sleep function.
// Primarily used by tests to accelerate timing-dependent retry behaviour.
func (j *AgentTurnJob) WithAgentRetryWindow(window time.Duration, sleep func(time.Duration)) *AgentTurnJob {
	j.retryWindow = window
	j.retrySleep = sleep
	return j
}

// GetName implements jobs.Job.
func (*AgentTurnJob) GetName() string {
	return AgentTurnJobName
}

// HardTimeout returns the wall-clock timeout baked into this job instance.
func (j *AgentTurnJob) HardTimeout() time.Duration {
	return j.hardTimeout
}

// Execute implements jobs.Job. Returns nil on every expected failure mode
// (recorded on the schedule status).
func (j *AgentTurnJob) Execute() error {
	schedules, err := j.store.List(j.page)
	if err != nil { // nosemgrep: go.handler-returns-nil-after-error-logged
		slog.Error("agent turn: list schedules failed", logKeyPage, j.page, logKeyScheduleID, j.scheduleID, logKeyError, err)
		return nil
	}
	var snapshot *apiv1.AgentSchedule
	for _, sc := range schedules {
		if sc.GetId() == j.scheduleID {
			snapshot = sc
			break
		}
	}
	if snapshot == nil {
		slog.Warn("agent turn: schedule no longer exists", logKeyPage, j.page, logKeyScheduleID, j.scheduleID)
		return nil
	}

	if j.guardRunning(snapshot) {
		return nil
	}

	requestID := uuid.NewString()
	maxTurns := snapshot.GetMaxTurns()
	if maxTurns == 0 {
		const defaultMaxTurns = 20
		maxTurns = defaultMaxTurns
	}

	if err := j.store.TransitionStatus(j.page, j.scheduleID, apiv1.ScheduleStatus_SCHEDULE_STATUS_RUNNING, "", 0); err != nil { // nosemgrep: go.handler-returns-nil-after-error-logged
		slog.Error("agent turn: transition to RUNNING failed", logKeyPage, j.page, logKeyScheduleID, j.scheduleID, logKeyError, err)
		return nil
	}

	invocation := ScheduledTurnInvocation{
		RequestID:    requestID,
		Page:         j.page,
		ScheduleID:   j.scheduleID,
		Prompt:       snapshot.GetPrompt(),
		MaxTurns:     maxTurns,
		AllowedTools: append([]string(nil), snapshot.GetAllowedTools()...),
	}

	startedAt := time.Now()
	outcome := j.executeWithRetryAndShutdown(invocation, startedAt)

	if outcome.TerminalStatus == apiv1.ScheduleStatus_SCHEDULE_STATUS_OK &&
		strings.TrimSpace(outcome.FinalText) != "" &&
		j.chatContextStore != nil {
		if attachErr := j.chatContextStore.AttachFallbackSummaryIfMissing(j.page, j.scheduleID, outcome.FinalText); attachErr != nil {
			slog.Warn("agent turn: attach fallback summary failed",
				logKeyPage, j.page, logKeyScheduleID, j.scheduleID, logKeyError, attachErr)
		}
	}

	if err := j.store.TransitionStatus(j.page, j.scheduleID, outcome.TerminalStatus, outcome.ErrorMessage, outcome.DurationSeconds); err != nil {
		slog.Error("agent turn: terminal transition failed", logKeyPage, j.page, logKeyScheduleID, j.scheduleID, logKeyError, err)
	}
	return nil
}

func (j *AgentTurnJob) executeWithRetryAndShutdown(invocation ScheduledTurnInvocation, startedAt time.Time) *ScheduledTurnOutcome {
	parentCtx, unregister := j.registerTurn(invocation.RequestID)
	defer unregister()

	turnCtx, cancelTurn := j.deriveTurnContext(parentCtx)
	defer cancelTurn()

	retryDeadline := time.Now().Add(j.retryWindow)
	attempts := 0

	for {
		if outcome := j.contextOutcome(parentCtx, turnCtx, startedAt); outcome != nil {
			return outcome
		}

		outcome, err := j.invokeRunner(turnCtx, invocation)
		if err == nil && outcome != nil {
			if outcome.DurationSeconds == 0 && time.Since(startedAt) >= time.Second {
				outcome.DurationSeconds = timeoutDurationSeconds(time.Since(startedAt))
			}
			return outcome
		}

		attempts++
		if terminal := j.handleAttemptFailure(parentCtx, turnCtx, invocation.RequestID, retryDeadline, attempts, startedAt, err); terminal != nil {
			return terminal
		}
	}
}

func (j *AgentTurnJob) registerTurn(requestID string) (context.Context, func()) {
	if j.tracker == nil {
		return context.Background(), func() {
			// No-op: no shutdown tracker is configured.
		}
	}
	return j.tracker.Register(requestID)
}

func (j *AgentTurnJob) deriveTurnContext(parentCtx context.Context) (context.Context, context.CancelFunc) {
	if j.hardTimeout > 0 {
		return context.WithTimeout(parentCtx, j.hardTimeout)
	}
	return context.WithCancel(parentCtx)
}

func (j *AgentTurnJob) contextOutcome(parentCtx, turnCtx context.Context, startedAt time.Time) *ScheduledTurnOutcome {
	if reason, shuttingDown := j.shutdownReason(); shuttingDown || parentCtx.Err() != nil {
		return interruptedOutcome(reason, time.Since(startedAt))
	}
	if errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
		return timeoutOutcome(j.hardTimeout, time.Since(startedAt))
	}
	return nil
}

// handleAttemptFailure either sleeps for a retry (returning nil) or returns the
// terminal ScheduledTurnOutcome to record.
func (j *AgentTurnJob) handleAttemptFailure(
	parentCtx, turnCtx context.Context,
	requestID string,
	retryDeadline time.Time,
	attempt int,
	startedAt time.Time,
	err error,
) *ScheduledTurnOutcome {
	if outcome := j.contextOutcome(parentCtx, turnCtx, startedAt); outcome != nil {
		return outcome
	}
	if errors.Is(err, ErrNoScheduledTurnAgent) {
		if j.sleepBeforeRetry(turnCtx, retryDeadline, attempt, requestID) {
			return nil
		}
		if outcome := j.contextOutcome(parentCtx, turnCtx, startedAt); outcome != nil {
			return outcome
		}
		slog.Warn("agent turn: agent retry window exhausted, giving up",
			logKeyPage, j.page,
			logKeyScheduleID, j.scheduleID,
			logKeyRequestID, requestID,
			"attempts", attempt,
			"window", j.retryWindow,
		)
		return &ScheduledTurnOutcome{
			TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR,
			ErrorMessage:    fmt.Sprintf("dispatch failed: %v", err),
			DurationSeconds: elapsedDurationSeconds(time.Since(startedAt)),
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return timeoutOutcome(j.hardTimeout, time.Since(startedAt))
	}

	if err == nil {
		err = errors.New("scheduled turn runner returned nil outcome")
	}
	slog.Error("agent turn: execution failed",
		logKeyPage, j.page,
		logKeyScheduleID, j.scheduleID,
		logKeyRequestID, requestID,
		logKeyError, err,
	)
	return &ScheduledTurnOutcome{
		TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR,
		ErrorMessage:    err.Error(),
		DurationSeconds: elapsedDurationSeconds(time.Since(startedAt)),
	}
}

func (j *AgentTurnJob) invokeRunner(ctx context.Context, invocation ScheduledTurnInvocation) (*ScheduledTurnOutcome, error) {
	if j.runner == nil {
		return nil, ErrNoScheduledTurnAgent
	}
	return j.runner.RunScheduledTurn(ctx, invocation)
}

func (j *AgentTurnJob) shutdownReason() (string, bool) {
	if j.tracker == nil {
		return "", false
	}
	return j.tracker.ShutdownReason()
}

func (j *AgentTurnJob) sleepBeforeRetry(ctx context.Context, deadline time.Time, attempt int, requestID string) bool {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return false
	}
	var base time.Duration
	if attempt <= len(agentRetryBackoffs) {
		base = agentRetryBackoffs[attempt-1]
	} else {
		base = agentRetryMaxBackoff
	}
	backoff := equalJitterDuration(base)
	if backoff > remaining {
		backoff = remaining
	}
	slog.Info("agent turn: no AG-UI agent available, retrying",
		logKeyPage, j.page,
		logKeyScheduleID, j.scheduleID,
		logKeyRequestID, requestID,
		"attempt", attempt,
		"retry_in", backoff.Round(time.Millisecond),
	)
	if j.retrySleep != nil {
		j.retrySleep(backoff)
		return ctx.Err() == nil
	}
	timer := time.NewTimer(backoff)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func equalJitterDuration(base time.Duration) time.Duration {
	if base <= 1 {
		return base
	}
	half := base / 2
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return base
	}
	span := uint64(half)
	if span == 0 {
		return base
	}
	offset := time.Duration(binary.LittleEndian.Uint64(buf[:]) % span)
	return half + offset
}

func interruptedOutcome(reason string, elapsed time.Duration) *ScheduledTurnOutcome {
	if reason == "" {
		reason = "process shutdown"
	}
	return &ScheduledTurnOutcome{
		TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_INTERRUPTED,
		ErrorMessage:    fmt.Sprintf("interrupted: process shutting down: %s", reason),
		DurationSeconds: elapsedDurationSeconds(elapsed),
	}
}

func timeoutOutcome(hardTimeout, elapsed time.Duration) *ScheduledTurnOutcome {
	waited := hardTimeout
	if waited <= 0 {
		waited = elapsed
	}
	return &ScheduledTurnOutcome{
		TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_TIMEOUT,
		ErrorMessage:    fmt.Sprintf("scheduled turn timed out after %s", hardTimeout),
		DurationSeconds: timeoutDurationSeconds(waited),
	}
}

func elapsedDurationSeconds(duration time.Duration) int32 {
	if duration <= 0 {
		return 0
	}
	seconds := int64(duration / time.Second)
	if seconds > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(seconds)
}

// guardRunning implements the staleness-aware single-in-flight guard. It returns
// true when this fire should be skipped.
func (j *AgentTurnJob) guardRunning(snapshot *apiv1.AgentSchedule) bool {
	if snapshot.GetLastStatus() != apiv1.ScheduleStatus_SCHEDULE_STATUS_RUNNING {
		return false
	}

	age := time.Since(snapshot.GetLastRun().AsTime())
	if age < j.reclaimThreshold() {
		slog.Info("agent turn: skipping fire — previous run still in flight",
			logKeyPage, j.page, logKeyScheduleID, j.scheduleID)
		return true
	}

	msg := fmt.Sprintf("reclaimed stale RUNNING after %s", age.Round(time.Second))
	slog.Warn("agent turn: reclaiming zombie RUNNING schedule",
		logKeyPage, j.page, logKeyScheduleID, j.scheduleID, "age", age.Round(time.Second))
	if err := j.store.TransitionStatus(j.page, j.scheduleID, apiv1.ScheduleStatus_SCHEDULE_STATUS_TIMEOUT, msg, timeoutDurationSeconds(age)); err != nil { // nosemgrep: go.handler-returns-nil-after-error-logged
		slog.Error("agent turn: reclaim TIMEOUT transition failed; skipping fire",
			logKeyPage, j.page, logKeyScheduleID, j.scheduleID, logKeyError, err)
		return true
	}
	return false
}

func timeoutDurationSeconds(duration time.Duration) int32 {
	if duration <= 0 {
		return 0
	}
	seconds := int64(duration / time.Second)
	if duration%time.Second != 0 {
		seconds++
	}
	if seconds == 0 {
		return 1
	}
	if seconds > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(seconds)
}

// reclaimThreshold is how long a RUNNING schedule may sit before the next fire
// treats it as a zombie and reclaims it. 2x the hard timeout guarantees the
// prior run's own deadline has long since elapsed.
func (j *AgentTurnJob) reclaimThreshold() time.Duration {
	if j.hardTimeout > 0 {
		return 2 * j.hardTimeout
	}
	return 2 * DefaultAgentTurnHardTimeout
}
