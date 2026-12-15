package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	acp "github.com/coder/acp-go-sdk"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/gen/go/api/v1/apiv1connect"
)

// scheduledTurnPreamble is prepended to every scheduled-agent prompt. Tells
// the agent it is a one-shot background task, not an interactive chat, and
// MUST close out by recording a summary so chat users can see what happened.
const scheduledTurnPreamble = `You are a scheduled background agent acting on wiki page %q. This is NOT an interactive chat. ` +
	`Complete the scheduled task below using wiki MCP tools as needed, then stop. Do NOT ask clarifying questions. ` +
	`Before finishing, call api_v1_AgentMetadataService_AppendBackgroundActivitySummary with a concise one-sentence ` +
	`summary of what you did — this is the only way a user chatting on this page later will know what happened.

## Scheduled task

%s`

const wildcardPattern = "*"

// scheduledTurnClient implements the acp.Client interface for one ephemeral
// scheduled-turn instance. It counts distinct assistant messages (real turns)
// and cancels the prompt context when the count reaches maxTurns.
type scheduledTurnClient struct {
	page         string
	maxTurns     int32
	allowedTools []string
	turnCount    atomic.Int32
	cancelPrompt context.CancelFunc

	mu            sync.Mutex
	hitLimit      bool
	lastMessageID *acp.MessageId // guards message-boundary detection for turn counting
	seenMsgID     bool           // true once any messageId has been observed

	chunkCount   atomic.Int32 // every AgentMessageChunk notification seen
	messageCount atomic.Int32 // distinct messageIds seen (#1470 path)
}

// newScheduledTurnClient constructs a client. cancelPrompt is the function
// returned by the context.WithCancel that wraps the Prompt call.
func newScheduledTurnClient(page string, maxTurns int32, allowedTools []string, cancelPrompt context.CancelFunc) *scheduledTurnClient {
	return &scheduledTurnClient{
		page:         page,
		maxTurns:     maxTurns,
		allowedTools: append([]string(nil), allowedTools...),
		cancelPrompt: cancelPrompt,
	}
}

// SessionUpdate implements acp.Client. It counts distinct assistant messages
// (real turns) and triggers cancellation when the count reaches maxTurns.
//
// Each assistant message may be streamed as many AgentMessageChunk notifications.
// When the messageId field is present, all chunks sharing the same messageId
// belong to one message and are counted as a single turn. When messageId is
// absent (the field is marked unstable in the ACP spec), each SessionUpdateToolCall
// notification is counted as a turn — a far better proxy for real work than
// counting streaming text deltas.
//
// Both raw chunk counts and distinct messageId counts are tracked simultaneously
// so operators can verify which counting path is active from the finished log line.
func (c *scheduledTurnClient) SessionUpdate(_ context.Context, n acp.SessionNotification) error {
	// Track every agent message chunk.
	if chunk := n.Update.AgentMessageChunk; chunk != nil {
		c.chunkCount.Add(1)

		if chunk.MessageId != nil {
			c.mu.Lock()
			isNewMessage := c.lastMessageID == nil || *c.lastMessageID != *chunk.MessageId
			if isNewMessage {
				id := *chunk.MessageId // acp.MessageId
				c.lastMessageID = &id
				c.seenMsgID = true
			}
			c.mu.Unlock()
			if isNewMessage {
				c.messageCount.Add(1)
				c.countTurn()
			}
		}
		// messageId absent: do not count text chunks — ToolCall updates are
		// the fallback turn proxy when messageId is unavailable.
		return nil
	}

	// When messageId has never appeared, count each new tool-call notification
	// as a turn. This is a better proxy for real work than streaming text deltas.
	if n.Update.ToolCall != nil {
		c.mu.Lock()
		inMessageIDMode := c.seenMsgID
		c.mu.Unlock()
		if !inMessageIDMode {
			c.countTurn()
		}
	}

	return nil
}

// countTurn increments the turn counter and cancels the prompt if max_turns is reached.
func (c *scheduledTurnClient) countTurn() {
	count := c.turnCount.Add(1)
	if c.maxTurns > 0 && count >= c.maxTurns {
		c.mu.Lock()
		alreadyTriggered := c.hitLimit
		c.hitLimit = true
		c.mu.Unlock()
		if !alreadyTriggered {
			slog.Warn("scheduled turn: max_turns reached, cancelling prompt",
				logKeyPage, c.page,
				"max_turns", c.maxTurns,
				"chunk_count", c.chunkCount.Load(),
				"message_count", c.messageCount.Load())
			c.cancelPrompt()
		}
	}
}

// Counts returns the diagnostic counters for the finished log line.
// chunkCount is the total AgentMessageChunk notifications received;
// messageCount is the number of distinct messageId values seen (the #1470 path).
// When messageCount > 0 the counter used messageId boundaries; when messageCount
// is 0 and chunkCount > 0 the counter fell back to ToolCall counting.
func (c *scheduledTurnClient) Counts() (chunkCount, messageCount int32) {
	return c.chunkCount.Load(), c.messageCount.Load()
}

// HitLimit returns true if max_turns was reached during this turn.
func (c *scheduledTurnClient) HitLimit() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hitLimit
}

// RequestPermission implements acp.Client. Scheduled turns must not block on
// user permission — auto-deny so the agent finishes deterministically.
func (c *scheduledTurnClient) RequestPermission(_ context.Context, req acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	if c.permissionAllowed(req) && len(req.Options) > 0 {
		return permissionSelectedResponse(req.Options[0].OptionId), nil
	}
	return permissionCancelledResponse(), nil
}

func (c *scheduledTurnClient) permissionAllowed(req acp.RequestPermissionRequest) bool {
	if len(c.allowedTools) == 0 {
		return false
	}

	// Prefer the human-readable title when available because that's the value
	// Claude emits in RequestPermission for tool invocations like
	// "Bash(mkdir:/tmp/menu)", which is what allowlist patterns target.
	target, ok := req.ToolCall.Title.Value()
	if !ok || target == "" {
		return false
	}

	for _, pattern := range c.allowedTools {
		if wildcardMatch(pattern, target) {
			return true
		}
	}
	return false
}

func wildcardMatch(pattern, target string) bool {
	// path.Match/filepath.Match are not suitable here because '*' does not
	// match '/' there. We need "Bash(mkdir:*)" to match
	// "Bash(mkdir:/tmp/menu)".
	if !strings.Contains(pattern, wildcardPattern) {
		return pattern == target
	}

	parts := strings.Split(pattern, wildcardPattern)
	position := 0

	if !strings.HasPrefix(pattern, wildcardPattern) {
		if !strings.HasPrefix(target, parts[0]) {
			return false
		}
		position = len(parts[0])
	}

	lastIndex := len(parts) - 1
	for i, part := range parts {
		if part == "" {
			continue
		}
		if i == 0 && !strings.HasPrefix(pattern, wildcardPattern) {
			continue
		}
		if i == lastIndex && !strings.HasSuffix(pattern, wildcardPattern) {
			return strings.HasSuffix(target, part)
		}
		next := strings.Index(target[position:], part)
		if next < 0 {
			return false
		}
		position += next + len(part)
	}
	return true
}

// ReadTextFile implements acp.Client. Filesystem access is disabled.
func (*scheduledTurnClient) ReadTextFile(_ context.Context, _ acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
	return acp.ReadTextFileResponse{}, errors.New("file system access not available in scheduled turns")
}

// WriteTextFile implements acp.Client. Filesystem access is disabled.
func (*scheduledTurnClient) WriteTextFile(_ context.Context, _ acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
	return acp.WriteTextFileResponse{}, errors.New("file system access not available in scheduled turns")
}

// CreateTerminal implements acp.Client. Terminal access is disabled.
func (*scheduledTurnClient) CreateTerminal(_ context.Context, _ acp.CreateTerminalRequest) (acp.CreateTerminalResponse, error) {
	return acp.CreateTerminalResponse{}, errors.New(errTerminalAccessUnavailable)
}

// TerminalOutput implements acp.Client. Terminal access is disabled.
func (*scheduledTurnClient) TerminalOutput(_ context.Context, _ acp.TerminalOutputRequest) (acp.TerminalOutputResponse, error) {
	return acp.TerminalOutputResponse{}, errors.New(errTerminalAccessUnavailable)
}

// ReleaseTerminal implements acp.Client. Terminal access is disabled.
func (*scheduledTurnClient) ReleaseTerminal(_ context.Context, _ acp.ReleaseTerminalRequest) (acp.ReleaseTerminalResponse, error) {
	return acp.ReleaseTerminalResponse{}, errors.New(errTerminalAccessUnavailable)
}

// WaitForTerminalExit implements acp.Client. Terminal access is disabled.
func (*scheduledTurnClient) WaitForTerminalExit(_ context.Context, _ acp.WaitForTerminalExitRequest) (acp.WaitForTerminalExitResponse, error) {
	return acp.WaitForTerminalExitResponse{}, errors.New(errTerminalAccessUnavailable)
}

// KillTerminal implements acp.Client. Terminal access is disabled.
func (*scheduledTurnClient) KillTerminal(_ context.Context, _ acp.KillTerminalRequest) (acp.KillTerminalResponse, error) {
	return acp.KillTerminalResponse{}, errors.New(errTerminalAccessUnavailable)
}

// CreateElicitation implements acp.Client. Elicitation is not supported in
// scheduled turns; cancel immediately.
func (*scheduledTurnClient) CreateElicitation(_ context.Context, _ acp.CreateElicitationRequest) (acp.CreateElicitationResponse, error) {
	return acp.CreateElicitationResponse{Cancel: &acp.CreateElicitationCancel{Action: "cancel"}}, nil
}

// CompleteElicitation implements acp.Client. URL-based elicitation completion
// notifications are ignored in scheduled turns.
func (*scheduledTurnClient) CompleteElicitation(_ context.Context, _ acp.CompleteElicitationNotification) error {
	return nil
}

// runScheduledTurnLoop subscribes to the wiki's ScheduledTurnService stream
// and dispatches each request to runScheduledTurn. It reconnects on transient
// errors using the existing backoff helper.
func (d *poolDaemon) runScheduledTurnLoop(ctx context.Context) {
	backoffMs := initialBackoffMs

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		start := time.Now()
		established, err := d.subscribeScheduledTurnsOnce(ctx)
		if err == nil {
			return
		}

		healthyDuration := time.Duration(0)
		if established {
			healthyDuration = time.Since(start)
		}
		baseDelayMs, nextMs := computeBackoffAfterFailure(backoffMs, healthyDuration)
		delayMs := applyEqualJitterMs(baseDelayMs, d.nextReconnectJitter())
		slog.Warn("scheduled-turn subscription error, reconnecting",
			logKeyError, err, "established", established, "delay_ms", delayMs, logKeyAction, "reconnect")

		if sleepErr := d.sleepReconnect(ctx, time.Duration(delayMs)*time.Millisecond); sleepErr != nil {
			return
		}
		backoffMs = nextMs
	}
}

// subscribeScheduledTurns opens the ScheduledTurnService stream and dispatches
// each ScheduledTurnRequest to its own goroutine. Returns the underlying
// stream error if the connection drops.
func (d *poolDaemon) subscribeScheduledTurns(ctx context.Context) error {
	_, err := d.subscribeScheduledTurnsOnce(ctx)
	return err
}

func (d *poolDaemon) subscribeScheduledTurnsOnce(ctx context.Context) (bool, error) {
	baseClient, tracker := newStreamHTTPClient(d.subscribeResponseHeaderTimeout)
	defer tracker.CloseIdleConnections()
	httpClient := newAgentAwareHTTPClient(baseClient)
	client := apiv1connect.NewScheduledTurnServiceClient(newConnectClient(httpClient, d.wikiURL))

	stream, err := client.SubscribeScheduledTurns(ctx, &apiv1.SubscribeScheduledTurnsRequest{})
	if err != nil {
		if ctx.Err() != nil {
			return false, nil
		}
		return false, fmt.Errorf("subscribe scheduled turns: %w", err)
	}
	defer func() { _ = stream.Close() }()

	if estErr := tracker.establishmentErr(); estErr != nil {
		if ctx.Err() != nil {
			return false, nil
		}
		return false, fmt.Errorf("subscribe scheduled turns: %w", estErr)
	}

	slog.Info("connected to wiki for scheduled turns", logKeyAction, "scheduled_turns_connected")

	for {
		req, recvErr := stream.Receive()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			if ctx.Err() != nil {
				return true, nil
			}
			return true, fmt.Errorf("scheduled-turn stream error: %w", recvErr)
		}
		d.startScheduledTurn(ctx, client, req)
	}

	if ctx.Err() != nil {
		return true, nil
	}
	return true, errors.New("scheduled-turn stream closed by server")
}

func (d *poolDaemon) startScheduledTurn(ctx context.Context, completer apiv1connect.ScheduledTurnServiceClient, req *apiv1.ScheduledTurnRequest) {
	d.scheduledTurns.Add(1)
	go func() {
		defer d.scheduledTurns.Done()
		// The subscription context is canceled during pool shutdown or
		// reconnects. In-flight scheduled turns must drain and report their
		// terminal outcome instead of being converted into shutdown errors.
		d.runScheduledTurn(context.WithoutCancel(ctx), completer, req)
	}()
}

func (d *poolDaemon) waitForScheduledTurns() {
	d.scheduledTurns.Wait()
}

// runScheduledTurn handles one scheduled-turn request end-to-end: spawn an
// ephemeral ACP instance outside the d.instances pool, send a single Prompt
// with the scheduled-turn preamble, count AgentMessageChunk callbacks for
// max_turns enforcement, then complete the turn back to the wiki regardless
// of outcome.
func (d *poolDaemon) runScheduledTurn(ctx context.Context, completer apiv1connect.ScheduledTurnServiceClient, req *apiv1.ScheduledTurnRequest) {
	start := time.Now()
	slog.Info("scheduled turn: starting",
		logKeyPage, req.GetPage(),
		"request_id", req.GetRequestId(),
		"max_turns", req.GetMaxTurns())

	executeScheduledTurn := d.executeScheduledTurn
	if d.scheduledTurnRunner != nil {
		executeScheduledTurn = d.scheduledTurnRunner
	}

	terminalStatus, errMsg, chunkCount, messageCount := executeScheduledTurn(ctx, req)

	duration := time.Since(start)
	completeReq := &apiv1.CompleteScheduledTurnRequest{
		RequestId:       req.GetRequestId(),
		TerminalStatus:  terminalStatus,
		ErrorMessage:    errMsg,
		DurationSeconds: int32(duration / time.Second),
	}
	completeCtx, cancelComplete := scheduledTurnCompletionContext(ctx)
	defer cancelComplete()
	if _, completeErr := completer.CompleteScheduledTurn(completeCtx, completeReq); completeErr != nil {
		slog.Error("scheduled turn: complete failed",
			logKeyPage, req.GetPage(),
			"request_id", req.GetRequestId(),
			logKeyError, completeErr)
	}
	slog.Info("scheduled turn: finished",
		logKeyPage, req.GetPage(),
		"request_id", req.GetRequestId(),
		"terminal", terminalStatus.String(),
		"duration_seconds", completeReq.DurationSeconds,
		"chunk_count", chunkCount,
		"message_count", messageCount)
}

func scheduledTurnCompletionContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

// executeScheduledTurn does the real work: spawn a fresh ephemeral ACP
// instance (NOT registered in d.instances), send the preamble + prompt, watch
// for max_turns, tear down. Returns the terminal status, error message, and
// diagnostic counters (chunkCount, messageCount) for the finished log line.
func (d *poolDaemon) executeScheduledTurn(ctx context.Context, req *apiv1.ScheduledTurnRequest) (status apiv1.ScheduleStatus, errMsg string, chunkCount int32, messageCount int32) {
	start := time.Now()
	turnCtx, cancelTurn := context.WithCancel(ctx)
	defer cancelTurn()

	spawn := d.spawnEphemeralForScheduledTurn
	if d.scheduledTurnSpawnFn != nil {
		spawn = d.scheduledTurnSpawnFn
	}
	conn, cleanup, spawnErr := spawn(turnCtx, req.GetPage(), req.GetRequestId(), req.GetMaxTurns(), req.GetAllowedTools(), cancelTurn)
	if spawnErr != nil {
		return apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR, fmt.Sprintf("spawn failed: %v", spawnErr), 0, 0
	}
	defer cleanup()

	promptText := fmt.Sprintf(scheduledTurnPreamble, req.GetPage(), req.GetPrompt())
	promptResp, promptErr := conn.connection.Prompt(turnCtx, acp.PromptRequest{
		SessionId: conn.sessionID,
		Prompt:    []acp.ContentBlock{acp.TextBlock(promptText)},
	})

	chunks, msgs := conn.client.Counts()
	if conn.client.HitLimit() {
		return apiv1.ScheduleStatus_SCHEDULE_STATUS_MAX_TURNS, fmt.Sprintf("max_turns (%d) reached after %s", req.GetMaxTurns(), time.Since(start).Round(time.Second)), chunks, msgs
	}
	if promptErr != nil {
		// If we cancelled because the parent context was done (process
		// shutdown, etc.), report that as ERROR with a clear message.
		if ctx.Err() != nil {
			return apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR, "shutting down before turn completed", chunks, msgs
		}
		return apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR, fmt.Sprintf("prompt failed: %v", promptErr), chunks, msgs
	}
	if isAgentErrorStop(promptResp.StopReason) {
		return apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR, fmt.Sprintf("agent turn ended with stop reason %q", promptResp.StopReason), chunks, msgs
	}

	// Foreground turn completed. Close stdin to signal the agent we are done
	// sending prompts, then wait for it to exit naturally. Background sub-agents
	// launched with run_in_background live inside the agent process; giving the
	// process a bounded drain window lets those tasks finish before the process
	// is killed by cancelTurn (deferred above).
	cleanup() // idempotent; deferred call becomes a no-op

	drain := d.drainBackgroundTasks
	if d.backgroundTaskDrainer != nil {
		drain = d.backgroundTaskDrainer
	}
	status, errMsg = drain(ctx, conn.connection.Done())
	return status, errMsg, chunks, msgs
}

// scheduledEphemeralConnection bundles the bits the caller needs to drive one
// ephemeral instance: the ACP connection, the session id, and the
// scheduledTurnClient (for HitLimit inspection after the prompt returns).
type scheduledEphemeralConnection struct {
	connection acpEphemeralConn
	sessionID  acp.SessionId
	client     *scheduledTurnClient
}

// ephemeralAgent bundles the bits a caller needs to drive one ephemeral ACP
// instance spawned outside the per-page pool: the connection, the session id,
// and a cleanup function that tears the process down.
type ephemeralAgent struct {
	conn      acpEphemeralConn
	sessionID acp.SessionId
	cleanup   func()
}

// a2aUnitPrefix is the unit-name prefix for ephemeral A2A-task systemd scope
// units. Distinct from the scheduled-turn prefix so A2A spawns don't collide
// with chat or scheduled-turn units.
const a2aUnitPrefix = "wiki-a2a-"

// spawnEphemeralAgent spawns a one-shot ACP agent outside d.instances for a
// unitPrefix + label pair (used for the systemd unit name and stderr prefix).
// Unlike the chat path, the resulting instance is NOT registered in
// d.instances — it lives only for the duration of one Prompt call. The caller
// MUST invoke the returned cleanup (typically via defer) after the prompt
// completes to avoid leaking the agent process.
//
// Shared by the scheduled-turn and A2A one-shot paths; both need the same
// pipes/start/handshake/session choreography with a unique unit name per
// spawn.
func (d *poolDaemon) spawnEphemeralAgent(ctx context.Context, client acp.Client, unitPrefix, label string) (*ephemeralAgent, error) {
	if d.a2aEphemeralSpawner != nil {
		return d.a2aEphemeralSpawner(ctx, client, unitPrefix, label)
	}
	cmd := d.buildEphemeralAgentCmd(ctx, unitPrefix, label)
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	if startErr := cmd.Start(); startErr != nil {
		return nil, fmt.Errorf("start agent: %w", startErr)
	}

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			// Closing stdin is the polite way to ask the agent to exit; if it
			// does not, the cancelled context will eventually kill it via
			// CommandContext.
			_ = stdinPipe.Close()
			// Best-effort wait so we don't leak zombies. The wait races with
			// the kill, which is fine.
			go func() {
				_ = cmd.Wait()
			}()
		})
	}

	conn := acp.NewClientSideConnection(client, stdinPipe, stdoutPipe)

	if _, initErr := conn.Initialize(ctx, acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersionNumber,
		ClientCapabilities: acp.ClientCapabilities{
			Fs: acp.FileSystemCapabilities{
				ReadTextFile:  false,
				WriteTextFile: false,
			},
			Terminal: false,
		},
	}); initErr != nil {
		cleanup()
		return nil, fmt.Errorf("ACP handshake: %w", initErr)
	}

	sess, sessionErr := d.initializeACPSession(ctx, conn, label)
	if sessionErr != nil {
		cleanup()
		return nil, sessionErr
	}

	return &ephemeralAgent{
		conn:      conn,
		sessionID: sess.SessionId,
		cleanup:   cleanup,
	}, nil
}

// spawnEphemeralForScheduledTurn spawns a one-shot ACP agent for a scheduled
// turn. Unlike the chat path, the resulting instance is NOT added to
// d.instances — it lives only for the duration of one Prompt call.
//
// Each ephemeral spawn uses a UNIQUE systemd unit name
// ("wiki-scheduled-<page>-<short-request-id>") so concurrent fires and
// collisions with the per-page interactive chat unit ("wiki-chat-<page>")
// are avoided. The earlier code reused buildAgentCmd which always
// stop+restart's wiki-chat-<page>.scope — that killed both interactive
// chat instances and competing scheduled turns mid-turn.
func (d *poolDaemon) spawnEphemeralForScheduledTurn(ctx context.Context, page, requestID string, maxTurns int32, allowedTools []string, cancelTurn context.CancelFunc) (*scheduledEphemeralConnection, func(), error) {
	client := newScheduledTurnClient(page, maxTurns, allowedTools, cancelTurn)
	agent, spawnErr := d.spawnEphemeralAgent(ctx, client, scheduledTurnUnitPrefix, page+"-"+shortIDForUnit(requestID))
	if spawnErr != nil {
		return nil, func() { /* no cleanup needed on spawn error path */ }, spawnErr
	}
	return &scheduledEphemeralConnection{
		connection: agent.conn,
		sessionID:  agent.sessionID,
		client:     client,
	}, agent.cleanup, nil
}

// defaultBackgroundTaskDrainTimeout is the maximum time executeScheduledTurn
// waits for the agent process to exit naturally after the foreground turn
// completes. It gives background sub-agents (launched via run_in_background)
// a bounded window to finish before the process is force-killed by
// cancelTurn. Deployments that expect very long background work can override
// poolDaemon.backgroundTaskDrainTimeout.
const defaultBackgroundTaskDrainTimeout = 5 * time.Minute

// drainBackgroundTasks closes the implicit drain window opened by
// executeScheduledTurn after a successful Prompt(). It blocks until either
// the agent process exits naturally (done closes) or the timeout expires.
//
//   - done closes before timeout → SCHEDULE_STATUS_OK (all work finished)
//   - timeout expires, ctx still valid → SCHEDULE_STATUS_WARN (background
//     sub-agents may have been torn down while still running)
//   - timeout expires, ctx cancelled → SCHEDULE_STATUS_ERROR (pool shutdown)
func (d *poolDaemon) drainBackgroundTasks(ctx context.Context, done <-chan struct{}) (apiv1.ScheduleStatus, string) {
	timeout := d.backgroundTaskDrainTimeout
	if timeout <= 0 {
		timeout = defaultBackgroundTaskDrainTimeout
	}

	drainCtx, cancelDrain := context.WithTimeout(ctx, timeout)
	defer cancelDrain()

	select {
	case <-done:
		return apiv1.ScheduleStatus_SCHEDULE_STATUS_OK, ""
	case <-drainCtx.Done():
		if ctx.Err() != nil {
			return apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR, "shutting down before background tasks completed"
		}
		return apiv1.ScheduleStatus_SCHEDULE_STATUS_WARN, fmt.Sprintf(
			"agent process did not exit within the %s background-task drain window after the foreground turn completed; "+
				"background sub-agents may have been torn down while still running",
			timeout,
		)
	}
}

// scheduledTurnUnitPrefix is the unit-name prefix for ephemeral
// scheduled-turn systemd scope units. Distinct from the chat path's
// "wiki-chat-<page>" prefix so concurrent scheduled turns and interactive
// chats on the same page don't kill each other.
const scheduledTurnUnitPrefix = "wiki-scheduled-"

// scheduledTurnRequestIDInUnit is how many characters of the request_id we
// embed in the systemd unit name. Full UUIDs would push the unit name past
// the 256-char systemd limit on some pages.
const scheduledTurnRequestIDInUnit = 8

// shortIDForUnit truncates an id to scheduledTurnRequestIDInUnit characters
// for embedding in a systemd unit name.
func shortIDForUnit(id string) string {
	if len(id) > scheduledTurnRequestIDInUnit {
		return id[:scheduledTurnRequestIDInUnit]
	}
	return id
}

// buildScheduledTurnAgentCmd constructs the exec.Cmd for one ephemeral
// scheduled-turn agent: a thin wrapper over buildEphemeralAgentCmd with the
// scheduled-turn unit prefix and a "<page>-<short-request-id>" label.
func (d *poolDaemon) buildScheduledTurnAgentCmd(ctx context.Context, page, requestID string) *exec.Cmd {
	shortID := requestID
	if len(shortID) > scheduledTurnRequestIDInUnit {
		shortID = shortID[:scheduledTurnRequestIDInUnit]
	}
	return d.buildEphemeralAgentCmd(ctx, scheduledTurnUnitPrefix, page+"-"+shortID)
}

// buildEphemeralAgentCmd constructs the exec.Cmd for one ephemeral one-shot
// agent. Mirrors buildAgentCmd's systemd vs. plain exec behavior, with two
// important differences:
//
//   - Unit name is "<unitPrefix><sanitized-label>" (unique per spawn) so
//     concurrent one-shot spawns and the per-page interactive chat unit
//     ("wiki-chat-<page>") cannot collide.
//   - The working directory is pinned to the daemon's cwd so the
//     ephemeral agent inherits the same shell env (1Password tokens,
//     ~/.claude config, etc.) the long-lived interactive instances see.
func (d *poolDaemon) buildEphemeralAgentCmd(ctx context.Context, unitPrefix, label string) *exec.Cmd {
	if d.useSystemd {
		unitName := unitPrefix + sanitizeUnitName(label)
		// Pin cwd so 1Password / claude config / agent CLAUDE.md are found
		// the same way the interactive chat instances find them.
		cwd, _ := os.Getwd()
		args := []string{
			"--user",
			"--unit=" + unitName,
			"--scope",
		}
		if cwd != "" {
			args = append(args, "--working-directory="+cwd)
		}
		args = append(args, d.agentPath)
		return exec.CommandContext(ctx, "systemd-run", args...)
	}
	cmd := exec.CommandContext(ctx, d.agentPath)
	cmd.Stderr = newPrefixWriter(os.Stderr, unitPrefix+label)
	return cmd
}
