package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/google/uuid"
	cli "gopkg.in/urfave/cli.v1"

	"github.com/brendanjerwin/simple_wiki/pkg/agui"
)

const (
	defaultAdapterListenAddr            = ":9090"
	defaultAdapterMaxSessions           = 5
	defaultAdapterIdleTimeout           = 30 * time.Minute
	defaultAdapterPermissionTimeout     = 5 * time.Minute
	defaultAdapterKeepaliveInterval     = 15 * time.Second
	defaultAdapterReadHeaderTimeout     = 10 * time.Second
	defaultAdapterHTTPIdleTimeout       = 120 * time.Second
	defaultAdapterShutdownTimeout       = 15 * time.Second
	defaultAdapterInitTimeout           = 30 * time.Second
	defaultAdapterEphemeralDrainTimeout = 2 * time.Second
	maxAdapterRunInputBytes             = 40 * 1024 * 1024 // allows up to 5 x 5 MiB base64 images + context
	adapterStreamBufferSize             = 256
	adapterActivityTypePlan             = "PLAN"
	adapterErrCodeAgentError            = "AGENT_ERROR"
	logKeyThreadID                      = "thread_id"
	errAdapterNotSupported              = "not supported"
)

// acpSessionStarter spawns and initializes one persistent ACP session for a thread.
type acpSessionStarter interface {
	Start(ctx context.Context, threadID string, client acp.Client, onExit func()) (acpAgent, acp.SessionId, context.CancelFunc, error)
}

type processACPSessionStarter struct {
	agentPath  string
	wikiURL    string
	useSystemd bool
}

func (s *processACPSessionStarter) Start(
	ctx context.Context,
	threadID string,
	client acp.Client,
	onExit func(),
) (acpAgent, acp.SessionId, context.CancelFunc, error) {
	sessionCtx, cancel := context.WithCancel(ctx)
	cmd := s.buildCmd(sessionCtx, threadID)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, "", nil, fmt.Errorf("acp-adapter: stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, "", nil, fmt.Errorf("acp-adapter: stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, "", nil, fmt.Errorf("acp-adapter: start agent for thread %q: %w", threadID, err)
	}

	go func() {
		waitErr := cmd.Wait()
		if waitErr != nil && sessionCtx.Err() == nil {
			slog.Warn("acp-adapter: agent process exited unexpectedly", logKeyThreadID, threadID, logKeyError, waitErr)
		} else {
			slog.Info("acp-adapter: agent process exited cleanly", logKeyThreadID, threadID)
		}
		if onExit != nil {
			onExit()
		}
	}()

	initCtx, initCancel := context.WithTimeout(sessionCtx, defaultAdapterInitTimeout)
	defer initCancel()

	conn := acp.NewClientSideConnection(client, stdinPipe, stdoutPipe)
	if _, err := conn.Initialize(initCtx, acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersionNumber,
		ClientCapabilities: acp.ClientCapabilities{
			Fs: acp.FileSystemCapabilities{
				ReadTextFile:  false,
				WriteTextFile: false,
			},
			Terminal: false,
		},
	}); err != nil {
		cancel()
		return nil, "", nil, fmt.Errorf("acp-adapter: ACP initialize for thread %q: %w", threadID, err)
	}

	sessResp, err := createAdapterACPSession(initCtx, conn, s.wikiURL, threadID)
	if err != nil {
		cancel()
		return nil, "", nil, err
	}
	return conn, sessResp.SessionId, cancel, nil
}

const (
	systemdSystemctlPath = "/usr/bin/systemctl"
	systemdRunPath       = "/usr/bin/systemd-run"
)

func (s *processACPSessionStarter) buildCmd(ctx context.Context, threadID string) *exec.Cmd {
	if s.useSystemd {
		unitName := "wiki-acp-adapter-" + sanitizeUnitName(threadID)
		// nosemgrep: go.error-discarded-with-blank-identifier -- best-effort cleanup of any stale scope before spawning
		_ = exec.Command(systemdSystemctlPath, "--user", "stop", unitName+".scope").Run()
		return exec.CommandContext(ctx, systemdRunPath, "--user", "--unit="+unitName, "--scope", s.agentPath)
	}
	cmd := exec.CommandContext(ctx, s.agentPath)
	cmd.Stderr = newPrefixWriter(os.Stderr, threadID)
	return cmd
}

func createAdapterACPSession(
	ctx context.Context,
	conn *acp.ClientSideConnection,
	wikiURL, threadID string,
) (acp.NewSessionResponse, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return acp.NewSessionResponse{}, fmt.Errorf("acp-adapter: resolve working directory: %w", err)
	}
	var mcpServers []acp.McpServer
	if strings.TrimSpace(wikiURL) != "" {
		wikiCLIBin, execErr := os.Executable()
		if execErr != nil {
			return acp.NewSessionResponse{}, fmt.Errorf("acp-adapter: locate wiki-cli binary: %w", execErr)
		}
		mcpServers = []acp.McpServer{{
			Stdio: &acp.McpServerStdio{
				Name:    "wiki",
				Command: wikiCLIBin,
				Args:    []string{"mcp", "--url", wikiURL},
				Env:     []acp.EnvVariable{},
			},
		}}
	}
	sess, err := conn.NewSession(ctx, acp.NewSessionRequest{
		Cwd:        cwd,
		McpServers: mcpServers,
	})
	if err != nil {
		return acp.NewSessionResponse{}, fmt.Errorf("acp-adapter: new ACP session for thread %q: %w", threadID, err)
	}
	return sess, nil
}

// adapterStreamItem is a single item queued from ACP callbacks to the active HTTP SSE stream.
type adapterStreamItem struct {
	event     any
	interrupt *agui.Interrupt
	done      bool
	err       error
}

type adapterToolState struct {
	name     string
	sentArgs string
	ended    bool
	msgID    string
}

type adapterRunStream struct {
	mu           sync.Mutex
	runID        string
	threadID     string
	textMsgID    string
	reasonMsgID  string
	seenTools    map[string]*adapterToolState
	items        chan adapterStreamItem
	closed       bool
	promptCancel context.CancelFunc
	headless     bool
	allowedTools []string
}

func newAdapterRunStream(threadID, runID string, promptCancel context.CancelFunc) *adapterRunStream {
	return &adapterRunStream{
		runID:        runID,
		threadID:     threadID,
		seenTools:    make(map[string]*adapterToolState),
		items:        make(chan adapterStreamItem, adapterStreamBufferSize),
		promptCancel: promptCancel,
	}
}

func (s *adapterRunStream) send(item adapterStreamItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.items <- item:
	default:
		slog.Warn("acp-adapter: dropping event because stream buffer is full", logKeyThreadID, s.threadID, "run_id", s.runID)
	}
}

func (s *adapterRunStream) closeStream() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.items)
}

func (s *adapterRunStream) closeOpenReasoningLocked() []any {
	if s.reasonMsgID == "" {
		return nil
	}
	id := s.reasonMsgID
	s.reasonMsgID = ""
	now := time.Now().UnixMilli()
	return []any{
		agui.ReasoningMessageEndEvent{
			Type:      agui.EventTypeReasoningMessageEnd,
			MessageID: id,
			Timestamp: now,
		},
		agui.ReasoningEndEvent{
			Type:      agui.EventTypeReasoningEnd,
			MessageID: id,
			Timestamp: now,
		},
	}
}

func (s *adapterRunStream) closeOpenTextLocked() []any {
	if s.textMsgID == "" {
		return nil
	}
	id := s.textMsgID
	s.textMsgID = ""
	return []any{
		agui.TextMessageEndEvent{
			Type:      agui.EventTypeTextMessageEnd,
			MessageID: id,
			Timestamp: time.Now().UnixMilli(),
		},
	}
}

func (s *adapterRunStream) closeAllOpenBlocks() []any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.closeOpenReasoningLocked()
	out = append(out, s.closeOpenTextLocked()...)
	return out
}

type pendingACPInterrupt struct {
	id           string
	options      []acp.PermissionOption
	responseCh   chan acp.RequestPermissionResponse
	promptCancel context.CancelFunc
}

type adapterSession struct {
	threadID string
	conn     acpAgent
	sessID   acp.SessionId
	client   *adapterACPClient
	done     chan struct{}
	closeOne sync.Once
	cancel   context.CancelFunc

	mu                sync.Mutex
	lastActive        time.Time
	promptInFlight    bool
	activeStream      *adapterRunStream
	pendingInterrupts map[string]*pendingACPInterrupt
}

func (s *adapterSession) shutdown() {
	s.closeOne.Do(func() {
		close(s.done)
		if s.cancel != nil {
			s.cancel()
		}
	})
}

func (s *adapterSession) touch() {
	s.mu.Lock()
	s.lastActive = time.Now()
	s.mu.Unlock()
}

func (s *adapterSession) isIdle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.promptInFlight && len(s.pendingInterrupts) == 0
}

// adapterACPClient implements acp.Client for one persistent thread session,
// translating ACP updates into AG-UI events on the currently attached HTTP run stream.
type adapterACPClient struct {
	threadID          string
	permissionTimeout time.Duration

	mu      sync.Mutex
	session *adapterSession
	stream  *adapterRunStream
}

func newAdapterACPClient(threadID string, permissionTimeout time.Duration) *adapterACPClient {
	if permissionTimeout <= 0 {
		permissionTimeout = defaultAdapterPermissionTimeout
	}
	return &adapterACPClient{
		threadID:          threadID,
		permissionTimeout: permissionTimeout,
	}
}

func (c *adapterACPClient) bindSession(sess *adapterSession) {
	c.mu.Lock()
	c.session = sess
	c.mu.Unlock()
}

func (c *adapterACPClient) attachStream(stream *adapterRunStream) {
	c.mu.Lock()
	c.stream = stream
	c.mu.Unlock()
}

func (c *adapterACPClient) detachStream(stream *adapterRunStream) {
	c.mu.Lock()
	if c.stream == stream {
		c.stream = nil
	}
	c.mu.Unlock()
}

func (c *adapterACPClient) currentStream() *adapterRunStream {
	c.mu.Lock()
	st := c.stream
	c.mu.Unlock()
	return st
}

func (c *adapterACPClient) finishPrompt(err error) {
	st := c.currentStream()
	if st != nil {
		st.send(adapterStreamItem{done: true, err: err})
	}
}

// SessionUpdate translates ACP session updates into AG-UI 1.0 events on the
// currently active run stream. Updates arriving outside an active run (e.g.
// startup notifications during NewSession) or tagged as pi-acp extension UI
// notifications (_meta.piAcp.notify) are dropped and logged.
func (c *adapterACPClient) SessionUpdate(_ context.Context, n acp.SessionNotification) error {
	st := c.currentStream()
	u := n.Update
	if st == nil {
		slog.Warn("acp-adapter: dropping out-of-turn ACP session update",
			logKeyThreadID, c.threadID,
			"has_message", u.AgentMessageChunk != nil,
			"has_thought", u.AgentThoughtChunk != nil,
			"has_tool_call", u.ToolCall != nil || u.ToolCallUpdate != nil,
			"has_plan", u.Plan != nil,
		)
		return nil
	}

	switch {
	case u.AgentMessageChunk != nil:
		if isPiAcpNotification(u.AgentMessageChunk.Meta) {
			slog.Info("acp-adapter: dropping pi-acp extension notification chunk", logKeyThreadID, c.threadID)
			return nil
		}
		c.handleTextChunk(st, u.AgentMessageChunk)
	case u.AgentThoughtChunk != nil:
		c.handleThoughtChunk(st, u.AgentThoughtChunk)
	case u.ToolCall != nil:
		c.handleToolCall(st, u.ToolCall)
	case u.ToolCallUpdate != nil:
		c.handleToolCallUpdate(st, u.ToolCallUpdate)
	case u.Plan != nil:
		c.handlePlan(st, u.Plan)
	default:
		// Ignore unknown ACP session update types.
	}
	return nil
}

func (*adapterACPClient) handleTextChunk(st *adapterRunStream, chunk *acp.SessionUpdateAgentMessageChunk) {
	if chunk.Content.Text == nil || chunk.Content.Text.Text == "" {
		return
	}
	now := time.Now().UnixMilli()
	st.mu.Lock()
	var events []any
	if st.textMsgID == "" {
		events = append(events, st.closeOpenReasoningLocked()...)
		st.textMsgID = uuid.New().String()
		events = append(events, agui.TextMessageStartEvent{
			Type:      agui.EventTypeTextMessageStart,
			MessageID: st.textMsgID,
			Role:      agui.RoleAssistant,
			Timestamp: now,
		})
	}
	msgID := st.textMsgID
	st.mu.Unlock()

	for _, ev := range events {
		st.send(adapterStreamItem{event: ev})
	}
	st.send(adapterStreamItem{
		event: agui.TextMessageContentEvent{
			Type:      agui.EventTypeTextMessageContent,
			MessageID: msgID,
			Delta:     chunk.Content.Text.Text,
			Timestamp: now,
		},
	})
}

func (*adapterACPClient) handleThoughtChunk(st *adapterRunStream, chunk *acp.SessionUpdateAgentThoughtChunk) {
	if chunk.Content.Text == nil || chunk.Content.Text.Text == "" {
		return
	}
	now := time.Now().UnixMilli()
	st.mu.Lock()
	var events []any
	if st.reasonMsgID == "" {
		events = append(events, st.closeOpenTextLocked()...)
		st.reasonMsgID = uuid.New().String()
		events = append(events,
			agui.ReasoningStartEvent{
				Type:      agui.EventTypeReasoningStart,
				MessageID: st.reasonMsgID,
				Timestamp: now,
			},
			agui.ReasoningMessageStartEvent{
				Type:      agui.EventTypeReasoningMessageStart,
				MessageID: st.reasonMsgID,
				Role:      agui.RoleReasoning,
				Timestamp: now,
			},
		)
	}
	msgID := st.reasonMsgID
	st.mu.Unlock()

	for _, ev := range events {
		st.send(adapterStreamItem{event: ev})
	}
	st.send(adapterStreamItem{
		event: agui.ReasoningMessageContentEvent{
			Type:      agui.EventTypeReasoningMessageContent,
			MessageID: msgID,
			Delta:     chunk.Content.Text.Text,
			Timestamp: now,
		},
	})
}

func (c *adapterACPClient) handleToolCall(st *adapterRunStream, tc *acp.SessionUpdateToolCall) {
	id := string(tc.ToolCallId)
	if id == "" {
		return
	}
	name := adapterToolName(tc.Title, tc.Locations, tc.RawInput)
	argsJSON := marshalBoundedToolPayload(tc.RawInput, maxToolPayloadBytes)
	resultText := extractToolResultText(tc.Content, tc.RawOutput, maxToolPayloadBytes)
	c.emitToolEvents(st, id, name, string(tc.Status), argsJSON, resultText)
}

func (c *adapterACPClient) handleToolCallUpdate(st *adapterRunStream, tcu *acp.SessionToolCallUpdate) {
	id := string(tcu.ToolCallId)
	if id == "" {
		return
	}
	title, _ := tcu.Title.Value()
	status := ""
	if s, ok := tcu.Status.Value(); ok {
		status = string(s)
	}
	locations, _ := tcu.Locations.Value()
	content, _ := tcu.Content.Value()
	rawInput, _ := tcu.RawInput.Value()
	rawOutput, _ := tcu.RawOutput.Value()
	name := adapterToolName(title, locations, rawInput)
	argsJSON := marshalBoundedToolPayload(rawInput, maxToolPayloadBytes)
	resultText := extractToolResultText(content, rawOutput, maxToolPayloadBytes)
	c.emitToolEvents(st, id, name, status, argsJSON, resultText)
}

func adapterToolName(title string, locations []acp.ToolCallLocation, rawInput any) string {
	if detail := toolCallDetail(locations, rawInput, nil, nil); detail != "" && (title == "" || strings.EqualFold(title, "mcp")) {
		return detail
	}
	if title != "" {
		return title
	}
	return "tool"
}

func (*adapterACPClient) emitToolEvents(st *adapterRunStream, toolCallID, name, status, argsJSON, resultText string) {
	now := time.Now().UnixMilli()
	var events []any

	st.mu.Lock()
	ts, startEv := ensureToolStartLocked(st, toolCallID, name, now)
	if startEv != nil {
		events = append(events, startEv)
	}
	if argsEv := appendToolArgsLocked(ts, toolCallID, argsJSON, now); argsEv != nil {
		events = append(events, argsEv)
	}
	events = append(events, appendToolTerminalLocked(ts, toolCallID, status, resultText, now)...)
	st.mu.Unlock()

	for _, ev := range events {
		st.send(adapterStreamItem{event: ev})
	}
}

func ensureToolStartLocked(st *adapterRunStream, toolCallID, name string, now int64) (*adapterToolState, any) {
	if ts, seen := st.seenTools[toolCallID]; seen {
		if name != "" && name != "tool" && ts.name == "tool" {
			ts.name = name
		}
		return ts, nil
	}
	parentMsgID := st.textMsgID
	if parentMsgID == "" {
		parentMsgID = uuid.New().String()
	}
	ts := &adapterToolState{name: name, msgID: parentMsgID}
	st.seenTools[toolCallID] = ts
	return ts, agui.ToolCallStartEvent{
		Type:            agui.EventTypeToolCallStart,
		ToolCallID:      toolCallID,
		ToolCallName:    name,
		ParentMessageID: parentMsgID,
		Timestamp:       now,
	}
}

func appendToolArgsLocked(ts *adapterToolState, toolCallID, argsJSON string, now int64) any {
	if argsJSON == "" || argsJSON == ts.sentArgs {
		return nil
	}
	delta := argsJSON
	if strings.HasPrefix(argsJSON, ts.sentArgs) {
		delta = argsJSON[len(ts.sentArgs):]
	}
	ts.sentArgs = argsJSON
	if delta == "" {
		return nil
	}
	return agui.ToolCallArgsEvent{
		Type:       agui.EventTypeToolCallArgs,
		ToolCallID: toolCallID,
		Delta:      delta,
		Timestamp:  now,
	}
}

func appendToolTerminalLocked(ts *adapterToolState, toolCallID, status, resultText string, now int64) []any {
	isCompleted := status == string(acp.ToolCallStatusCompleted)
	isFailed := status == string(acp.ToolCallStatusFailed)
	if !isCompleted && !isFailed {
		return nil
	}
	var events []any
	if !ts.ended {
		ts.ended = true
		events = append(events, agui.ToolCallEndEvent{
			Type:       agui.EventTypeToolCallEnd,
			ToolCallID: toolCallID,
			Timestamp:  now,
		})
	}
	if resultText != "" || isFailed {
		events = append(events, agui.ToolCallResultEvent{
			Type:       agui.EventTypeToolCallResult,
			MessageID:  ts.msgID,
			ToolCallID: toolCallID,
			Content:    resultText,
			Role:       agui.RoleTool,
			IsError:    isFailed,
			Timestamp:  now,
		})
	}
	return events
}

func (*adapterACPClient) handlePlan(st *adapterRunStream, plan *acp.SessionUpdatePlan) {
	entries := make([]map[string]string, 0, len(plan.Entries))
	for _, e := range plan.Entries {
		entries = append(entries, map[string]string{
			"content":  e.Content,
			"status":   string(e.Status),
			"priority": string(e.Priority),
		})
	}
	st.mu.Lock()
	msgID := st.textMsgID
	if msgID == "" {
		msgID = st.runID
	}
	st.mu.Unlock()

	st.send(adapterStreamItem{
		event: agui.ActivitySnapshotEvent{
			Type:         agui.EventTypeActivitySnapshot,
			MessageID:    msgID,
			ActivityType: adapterActivityTypePlan,
			Content:      map[string]any{"entries": entries},
			Replace:      true,
			Timestamp:    time.Now().UnixMilli(),
		},
	})
}

// RequestPermission bridges an ACP permission callback to an AG-UI interrupt/resume
// cycle across HTTP requests. It suspends the ACP prompt goroutine until a
// follow-up POST carrying resume arrives, the prompt is cancelled, or the
// permission timeout expires.
func (c *adapterACPClient) RequestPermission(ctx context.Context, p acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	c.mu.Lock()
	sess := c.session
	st := c.stream
	c.mu.Unlock()

	if sess == nil || st == nil {
		return cancelledACPPermission(), nil
	}

	if st.headless {
		return evaluateHeadlessPermission(p, st.allowedTools), nil
	}

	interruptID := uuid.New().String()
	pending := &pendingACPInterrupt{
		id:           interruptID,
		options:      append([]acp.PermissionOption(nil), p.Options...),
		responseCh:   make(chan acp.RequestPermissionResponse, 1),
		promptCancel: st.promptCancel,
	}

	sess.mu.Lock()
	if sess.pendingInterrupts == nil {
		sess.pendingInterrupts = make(map[string]*pendingACPInterrupt)
	}
	sess.pendingInterrupts[interruptID] = pending
	sess.mu.Unlock()

	title := "Approval required"
	if t, ok := p.ToolCall.Title.Value(); ok && t != "" {
		title = t
	}
	opts := make([]agui.InterruptOption, 0, len(p.Options))
	for _, o := range p.Options {
		opts = append(opts, agui.InterruptOption{
			OptionID:    string(o.OptionId),
			Label:       o.Name,
			Description: string(o.Kind),
		})
	}

	st.send(adapterStreamItem{
		interrupt: &agui.Interrupt{
			ID:      interruptID,
			Reason:  title,
			Message: title,
			Options: opts,
		},
	})

	timer := time.NewTimer(c.permissionTimeout)
	defer timer.Stop()

	select {
	case resp := <-pending.responseCh:
		return resp, nil
	case <-ctx.Done():
		c.removePendingInterrupt(sess, interruptID)
		return cancelledACPPermission(), nil
	case <-sess.done:
		c.removePendingInterrupt(sess, interruptID)
		return cancelledACPPermission(), nil
	case <-timer.C:
		c.removePendingInterrupt(sess, interruptID)
		slog.Warn("acp-adapter: permission interrupt timed out; cancelling prompt", logKeyThreadID, c.threadID, "interrupt_id", interruptID)
		if pending.promptCancel != nil {
			pending.promptCancel()
		}
		return cancelledACPPermission(), nil
	}
}

func (*adapterACPClient) removePendingInterrupt(sess *adapterSession, interruptID string) {
	sess.mu.Lock()
	delete(sess.pendingInterrupts, interruptID)
	sess.mu.Unlock()
}

func cancelledACPPermission() acp.RequestPermissionResponse {
	return acp.RequestPermissionResponse{
		Outcome: acp.RequestPermissionOutcome{
			Cancelled: &acp.RequestPermissionOutcomeCancelled{Outcome: "cancelled"},
		},
	}
}

func (*adapterACPClient) ReadTextFile(_ context.Context, _ acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
	return acp.ReadTextFileResponse{}, errors.New(errAdapterNotSupported)
}

func (*adapterACPClient) WriteTextFile(_ context.Context, _ acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
	return acp.WriteTextFileResponse{}, errors.New(errAdapterNotSupported)
}

func (*adapterACPClient) CreateTerminal(_ context.Context, _ acp.CreateTerminalRequest) (acp.CreateTerminalResponse, error) {
	return acp.CreateTerminalResponse{}, errors.New(errAdapterNotSupported)
}

func (*adapterACPClient) KillTerminal(_ context.Context, _ acp.KillTerminalRequest) (acp.KillTerminalResponse, error) {
	return acp.KillTerminalResponse{}, errors.New(errAdapterNotSupported)
}

func (*adapterACPClient) TerminalOutput(_ context.Context, _ acp.TerminalOutputRequest) (acp.TerminalOutputResponse, error) {
	return acp.TerminalOutputResponse{}, errors.New(errAdapterNotSupported)
}

func (*adapterACPClient) ReleaseTerminal(_ context.Context, _ acp.ReleaseTerminalRequest) (acp.ReleaseTerminalResponse, error) {
	return acp.ReleaseTerminalResponse{}, errors.New(errAdapterNotSupported)
}

func (*adapterACPClient) WaitForTerminalExit(_ context.Context, _ acp.WaitForTerminalExitRequest) (acp.WaitForTerminalExitResponse, error) {
	return acp.WaitForTerminalExitResponse{}, errors.New(errAdapterNotSupported)
}

func (*adapterACPClient) CreateElicitation(_ context.Context, _ acp.CreateElicitationRequest) (acp.CreateElicitationResponse, error) {
	return acp.CreateElicitationResponse{Cancel: &acp.CreateElicitationCancel{Action: "cancel"}}, nil
}

func (*adapterACPClient) CompleteElicitation(_ context.Context, _ acp.CompleteElicitationNotification) error {
	return nil
}

// acpAguiAdapter serves an AG-UI 1.0 HTTP+SSE interface in front of local ACP sessions.
type acpAguiAdapter struct {
	starter           acpSessionStarter
	maxSessions       int
	idleTimeout       time.Duration
	permissionTimeout time.Duration
	keepaliveInterval time.Duration
	bearerToken       string
	healthCheck       func() error

	done      chan struct{}
	closeOnce sync.Once

	mu       sync.Mutex
	sessions map[string]*adapterSession
}

func newACPAguiAdapter(
	starter acpSessionStarter,
	maxSessions int,
	idleTimeout, permissionTimeout time.Duration,
	bearerToken string,
) (*acpAguiAdapter, error) {
	if starter == nil {
		return nil, errors.New("acp-adapter: starter cannot be nil")
	}
	if maxSessions <= 0 {
		maxSessions = defaultAdapterMaxSessions
	}
	if idleTimeout <= 0 {
		idleTimeout = defaultAdapterIdleTimeout
	}
	if permissionTimeout <= 0 {
		permissionTimeout = defaultAdapterPermissionTimeout
	}
	return &acpAguiAdapter{
		starter:           starter,
		maxSessions:       maxSessions,
		idleTimeout:       idleTimeout,
		permissionTimeout: permissionTimeout,
		keepaliveInterval: defaultAdapterKeepaliveInterval,
		bearerToken:       bearerToken,
		done:              make(chan struct{}),
		sessions:          make(map[string]*adapterSession),
	}, nil
}

// StartReaper starts periodic eviction of idle ACP sessions until Close is called.
func (a *acpAguiAdapter) StartReaper(interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-a.done:
				return
			case <-ticker.C:
				a.reapIdleSessions(time.Now())
			}
		}
	}()
}

// Close cancels all active ACP sessions and stops the reaper.
func (a *acpAguiAdapter) Close() {
	a.closeOnce.Do(func() { close(a.done) })
	a.mu.Lock()
	sessions := make([]*adapterSession, 0, len(a.sessions))
	for id, s := range a.sessions {
		sessions = append(sessions, s)
		delete(a.sessions, id)
	}
	a.mu.Unlock()

	for _, s := range sessions {
		s.shutdown()
	}
}

func (a *acpAguiAdapter) evictSession(threadID string) {
	a.mu.Lock()
	sess, ok := a.sessions[threadID]
	if ok {
		delete(a.sessions, threadID)
	}
	a.mu.Unlock()
	if ok && sess != nil {
		sess.shutdown()
	}
}

func (a *acpAguiAdapter) reapIdleSessions(now time.Time) {
	var toEvict []*adapterSession
	a.mu.Lock()
	for id, sess := range a.sessions {
		if !sess.isIdle() {
			continue
		}
		sess.mu.Lock()
		idleFor := now.Sub(sess.lastActive)
		sess.mu.Unlock()
		if idleFor >= a.idleTimeout {
			delete(a.sessions, id)
			toEvict = append(toEvict, sess)
		}
	}
	a.mu.Unlock()

	for _, sess := range toEvict {
		slog.Info("acp-adapter: reaping idle ACP session", logKeyThreadID, sess.threadID)
		sess.shutdown()
	}
}

// Handler returns the HTTP handler exposing POST /run, POST /ag-ui, GET /healthz, and GET /readyz.
func (a *acpAguiAdapter) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/run", a.handleRun)
	mux.HandleFunc("/ag-ui", a.handleRun)
	mux.HandleFunc("/healthz", a.handleHealth)
	mux.HandleFunc("/readyz", a.handleHealth)
	return mux
}

func (a *acpAguiAdapter) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if a.healthCheck != nil {
		if err := a.healthCheck(); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprintf(w, `{"status":"error","error":%q}`, err.Error())
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func (a *acpAguiAdapter) authorize(r *http.Request) bool {
	if a.bearerToken == "" {
		return true
	}
	header := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	got := header[len(prefix):]
	return subtle.ConstantTimeCompare([]byte(got), []byte(a.bearerToken)) == 1
}

func (a *acpAguiAdapter) handleRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !a.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	input, ok := decodeAdapterRunInput(w, r)
	if !ok {
		return
	}

	runID := input.RunID
	if runID == "" {
		runID = uuid.New().String()
	}

	if len(input.Resume) > 0 {
		a.handleResumeRun(w, r, input, runID)
		return
	}
	a.handlePromptRun(w, r, input, runID)
}

func decodeAdapterRunInput(w http.ResponseWriter, r *http.Request) (agui.RunAgentInput, bool) {
	var input agui.RunAgentInput
	limited := http.MaxBytesReader(w, r.Body, maxAdapterRunInputBytes)
	if err := json.NewDecoder(limited).Decode(&input); err != nil {
		http.Error(w, "invalid AG-UI RunAgentInput JSON", http.StatusBadRequest)
		return agui.RunAgentInput{}, false
	}
	if strings.TrimSpace(input.ThreadID) == "" {
		http.Error(w, "threadId is required", http.StatusBadRequest)
		return agui.RunAgentInput{}, false
	}
	if len(input.Resume) == 0 {
		if _, ok := lastUserMessage(input.Messages); !ok {
			http.Error(w, "last message must have role 'user' when resume is empty", http.StatusBadRequest)
			return agui.RunAgentInput{}, false
		}
	}
	return input, true
}

func lastUserMessage(messages []agui.Message) (agui.Message, bool) {
	if len(messages) == 0 {
		return agui.Message{}, false
	}
	last := messages[len(messages)-1]
	if last.Role != agui.RoleUser {
		return agui.Message{}, false
	}
	return last, true
}

func (a *acpAguiAdapter) handlePromptRun(w http.ResponseWriter, r *http.Request, input agui.RunAgentInput, runID string) {
	sess, statusCode, err := a.getOrCreateSession(input.ThreadID)
	if err != nil {
		http.Error(w, err.Error(), statusCode)
		return
	}

	promptCtx, promptCancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-sess.done:
			promptCancel()
		case <-promptCtx.Done():
		}
	}()
	stream := newAdapterRunStream(input.ThreadID, runID, promptCancel)
	headless, ephemeral, allowedTools := parseRunForwardedProps(input.ForwardedProps)
	stream.headless = headless
	stream.allowedTools = allowedTools

	sess.mu.Lock()
	if sess.promptInFlight {
		sess.mu.Unlock()
		promptCancel()
		http.Error(w, `{"error":"run already in flight for thread"}`, http.StatusConflict)
		return
	}
	sess.promptInFlight = true
	sess.activeStream = stream
	sess.lastActive = time.Now()
	sess.mu.Unlock()

	sess.client.attachStream(stream)
	blocks := buildAdapterPromptBlocks(input)

	promptDone := make(chan struct{})
	go func() {
		defer close(promptDone)
		_, promptErr := sess.conn.Prompt(promptCtx, acp.PromptRequest{
			SessionId: sess.sessID,
			Prompt:    blocks,
		})
		sess.client.finishPrompt(promptErr)
		sess.mu.Lock()
		sess.promptInFlight = false
		sess.activeStream = nil
		sess.lastActive = time.Now()
		sess.mu.Unlock()
		promptCancel()
	}()

	a.streamRunToSSE(r.Context(), w, sess, stream, promptCancel)
	if ephemeral {
		a.finishEphemeralSession(r.Context(), input.ThreadID, promptDone)
	}
}

func (a *acpAguiAdapter) finishEphemeralSession(reqCtx context.Context, threadID string, promptDone <-chan struct{}) {
	if reqCtx.Err() != nil {
		a.evictSession(threadID)
		return
	}
	drainTimer := time.NewTimer(defaultAdapterEphemeralDrainTimeout)
	defer drainTimer.Stop()
	select {
	case <-promptDone:
	case <-drainTimer.C:
		slog.Warn("acp-adapter: ephemeral prompt did not exit before drain deadline; forcing eviction", logKeyThreadID, threadID)
	}
	a.evictSession(threadID)
}

func parseRunForwardedProps(props map[string]any) (headless, ephemeral bool, allowedTools []string) {
	if len(props) == 0 {
		return false, false, nil
	}
	headless, _ = props["headless"].(bool)
	ephemeral, _ = props["ephemeral"].(bool)
	switch raw := props["allowedTools"].(type) {
	case []string:
		allowedTools = append([]string(nil), raw...)
	case []any:
		for _, item := range raw {
			if s, ok := item.(string); ok && s != "" {
				allowedTools = append(allowedTools, s)
			}
		}
	}
	return headless, ephemeral, allowedTools
}

func evaluateHeadlessPermission(req acp.RequestPermissionRequest, allowedTools []string) acp.RequestPermissionResponse {
	if len(allowedTools) == 0 || len(req.Options) == 0 {
		return cancelledACPPermission()
	}
	target, ok := req.ToolCall.Title.Value()
	if !ok || target == "" {
		return cancelledACPPermission()
	}
	for _, pattern := range allowedTools {
		if wildcardMatch(pattern, target) {
			return selectAllowOption(req.Options)
		}
	}
	return cancelledACPPermission()
}

func wildcardMatch(pattern, target string) bool {
	const wildcard = "*"
	if !strings.Contains(pattern, wildcard) {
		return pattern == target
	}
	parts := strings.Split(pattern, wildcard)
	pos := 0
	if !strings.HasPrefix(pattern, wildcard) {
		if !strings.HasPrefix(target, parts[0]) {
			return false
		}
		pos = len(parts[0])
	}
	lastIdx := len(parts) - 1
	for i, part := range parts {
		if part == "" {
			continue
		}
		if i == 0 && !strings.HasPrefix(pattern, wildcard) {
			continue
		}
		if i == lastIdx && !strings.HasSuffix(pattern, wildcard) {
			return strings.HasSuffix(target, part)
		}
		next := strings.Index(target[pos:], part)
		if next < 0 {
			return false
		}
		pos += next + len(part)
	}
	return true
}

func (a *acpAguiAdapter) handleResumeRun(w http.ResponseWriter, r *http.Request, input agui.RunAgentInput, runID string) {
	a.mu.Lock()
	sess, exists := a.sessions[input.ThreadID]
	a.mu.Unlock()
	if !exists {
		http.Error(w, `{"error":"unknown thread for resume"}`, http.StatusNotFound)
		return
	}

	resumeEntry := input.Resume[0]
	sess.mu.Lock()
	pending, ok := sess.pendingInterrupts[resumeEntry.InterruptID]
	if !ok {
		sess.mu.Unlock()
		http.Error(w, `{"error":"interrupt not found or already resolved"}`, http.StatusConflict)
		return
	}
	delete(sess.pendingInterrupts, resumeEntry.InterruptID)
	stream := newAdapterRunStream(input.ThreadID, runID, pending.promptCancel)
	sess.activeStream = stream
	sess.lastActive = time.Now()
	sess.mu.Unlock()

	// Attach the new stream BEFORE unblocking RequestPermission so resumed ACP
	// events flow directly into this HTTP response without a race.
	sess.client.attachStream(stream)
	pending.responseCh <- resolveACPPermissionResponse(resumeEntry.Response, pending.options)

	a.streamRunToSSE(r.Context(), w, sess, stream, pending.promptCancel)
}

func (a *acpAguiAdapter) streamRunToSSE(
	reqCtx context.Context,
	w http.ResponseWriter,
	sess *adapterSession,
	stream *adapterRunStream,
	promptCancel context.CancelFunc,
) {
	agui.WriteSSEHeaders(w)
	sse, err := agui.NewSSEWriter(w)
	if err != nil {
		cancelIfNonNil(promptCancel)
		return
	}

	if err := sse.WriteEvent(agui.RunStartedEvent{
		Type:      agui.EventTypeRunStarted,
		ThreadID:  stream.threadID,
		RunID:     stream.runID,
		Timestamp: time.Now().UnixMilli(),
	}); err != nil {
		abortAdapterStream(sess, stream, promptCancel)
		return
	}

	keepalive := time.NewTicker(a.keepaliveInterval)
	defer keepalive.Stop()
	idle := true

	for {
		select {
		case <-reqCtx.Done():
			abortAdapterStream(sess, stream, promptCancel)
			return

		case item, ok := <-stream.items:
			if !ok {
				return
			}
			idle = false
			sess.touch()
			if handleAdapterStreamItem(reqCtx, sse, sess, stream, item, promptCancel) {
				return
			}

		case <-keepalive.C:
			if idle {
				if writeErr := sse.WriteComment("keepalive"); writeErr != nil {
					abortAdapterStream(sess, stream, promptCancel)
					return
				}
			}
		}
	}
}

func cancelIfNonNil(cancel context.CancelFunc) {
	if cancel != nil {
		cancel()
	}
}

func abortAdapterStream(sess *adapterSession, stream *adapterRunStream, promptCancel context.CancelFunc) {
	sess.client.detachStream(stream)
	stream.closeStream()
	cancelIfNonNil(promptCancel)
}

func writeClosingBlocks(sse *agui.SSEWriter, stream *adapterRunStream) error {
	for _, closing := range stream.closeAllOpenBlocks() {
		if err := sse.WriteEvent(closing); err != nil {
			return err
		}
	}
	return nil
}

func handleAdapterStreamItem(
	reqCtx context.Context,
	sse *agui.SSEWriter,
	sess *adapterSession,
	stream *adapterRunStream,
	item adapterStreamItem,
	promptCancel context.CancelFunc,
) bool {
	if item.interrupt != nil {
		if err := writeClosingBlocks(sse, stream); err != nil {
			sess.client.detachStream(stream)
			stream.closeStream()
			return true
		}
		// Detach WITHOUT cancelling promptCancel; ACP Prompt stays parked for resume POST.
		sess.client.detachStream(stream)
		stream.closeStream()
		if writeErr := sse.WriteEvent(agui.RunFinishedEvent{
			Type:       agui.EventTypeRunFinished,
			ThreadID:   stream.threadID,
			RunID:      stream.runID,
			Status:     agui.RunStatusInterrupt,
			Interrupts: []agui.Interrupt{*item.interrupt},
			Timestamp:  time.Now().UnixMilli(),
		}); writeErr != nil {
			slog.Warn("acp-adapter: failed writing interrupt event", logKeyThreadID, stream.threadID, logKeyError, writeErr)
		}
		return true
	}

	if item.done {
		if err := writeClosingBlocks(sse, stream); err != nil {
			sess.client.detachStream(stream)
			stream.closeStream()
			return true
		}
		sess.client.detachStream(stream)
		stream.closeStream()
		writeAdapterTerminalEvent(reqCtx, sse, stream, item.err)
		return true
	}

	if item.event != nil {
		if writeErr := sse.WriteEvent(item.event); writeErr != nil {
			abortAdapterStream(sess, stream, promptCancel)
			return true
		}
	}
	return false
}

func writeAdapterTerminalEvent(reqCtx context.Context, sse *agui.SSEWriter, stream *adapterRunStream, promptErr error) {
	now := time.Now().UnixMilli()
	var writeErr error
	if promptErr != nil {
		if errors.Is(promptErr, context.Canceled) || reqCtx.Err() != nil {
			writeErr = sse.WriteEvent(agui.RunFinishedEvent{
				Type:      agui.EventTypeRunFinished,
				ThreadID:  stream.threadID,
				RunID:     stream.runID,
				Status:    agui.RunStatusCancelled,
				Timestamp: now,
			})
		} else {
			writeErr = sse.WriteEvent(agui.RunErrorEvent{
				Type:      agui.EventTypeRunError,
				Message:   promptErr.Error(),
				Code:      adapterErrCodeAgentError,
				Timestamp: now,
			})
		}
	} else {
		writeErr = sse.WriteEvent(agui.RunFinishedEvent{
			Type:      agui.EventTypeRunFinished,
			ThreadID:  stream.threadID,
			RunID:     stream.runID,
			Status:    agui.RunStatusSuccess,
			Timestamp: now,
		})
	}
	if writeErr != nil {
		slog.Warn("acp-adapter: failed writing terminal event", logKeyThreadID, stream.threadID, logKeyError, writeErr)
	}
}

func (a *acpAguiAdapter) getOrCreateSession(threadID string) (*adapterSession, int, error) {
	a.mu.Lock()
	if existing, ok := a.sessions[threadID]; ok {
		a.mu.Unlock()
		existing.touch()
		return existing, http.StatusOK, nil
	}

	var evicted *adapterSession
	if len(a.sessions) >= a.maxSessions {
		evicted = a.evictOldestIdleLocked()
		if evicted == nil {
			a.mu.Unlock()
			return nil, http.StatusServiceUnavailable, errors.New("acp-adapter: max concurrent sessions reached")
		}
	}
	a.mu.Unlock()

	if evicted != nil {
		slog.Info("acp-adapter: evicting oldest idle ACP session", logKeyThreadID, evicted.threadID)
		evicted.shutdown()
	}

	client := newAdapterACPClient(threadID, a.permissionTimeout)
	var sess *adapterSession
	onExit := func() {
		a.mu.Lock()
		if current, ok := a.sessions[threadID]; ok && current == sess {
			delete(a.sessions, threadID)
		}
		a.mu.Unlock()
	}

	conn, sessID, cancel, err := a.starter.Start(context.Background(), threadID, client, onExit)
	if err != nil {
		return nil, http.StatusBadGateway, fmt.Errorf("acp-adapter: start session: %w", err)
	}

	sess = &adapterSession{
		threadID:          threadID,
		conn:              conn,
		sessID:            sessID,
		client:            client,
		done:              make(chan struct{}),
		cancel:            cancel,
		lastActive:        time.Now(),
		pendingInterrupts: make(map[string]*pendingACPInterrupt),
	}
	client.bindSession(sess)

	a.mu.Lock()
	if raceWinner, ok := a.sessions[threadID]; ok {
		a.mu.Unlock()
		cancel()
		return raceWinner, http.StatusOK, nil
	}
	a.sessions[threadID] = sess
	a.mu.Unlock()

	return sess, http.StatusOK, nil
}

// evictOldestIdleLocked removes and returns the least-recently-used idle session.
// Caller must hold a.mu.
func (a *acpAguiAdapter) evictOldestIdleLocked() *adapterSession {
	var oldest *adapterSession
	var oldestTime time.Time
	for _, sess := range a.sessions {
		if !sess.isIdle() {
			continue
		}
		sess.mu.Lock()
		t := sess.lastActive
		sess.mu.Unlock()
		if oldest == nil || t.Before(oldestTime) {
			oldest = sess
			oldestTime = t
		}
	}
	if oldest != nil {
		delete(a.sessions, oldest.threadID)
	}
	return oldest
}

// buildAdapterPromptBlocks converts an AG-UI RunAgentInput into ACP content blocks,
// prepending any Context items and preserving multimodal image parts as acp.ImageBlock.
func buildAdapterPromptBlocks(input agui.RunAgentInput) []acp.ContentBlock {
	userMsg, _ := lastUserMessage(input.Messages)
	text := userMsg.Content
	if userMsg.Name != "" && !strings.HasPrefix(text, "["+userMsg.Name+"]:") {
		text = fmt.Sprintf("[%s]: %s", userMsg.Name, text)
	}

	var prefix strings.Builder
	for _, item := range input.Context {
		val := strings.TrimSpace(item.Value)
		if val == "" {
			continue
		}
		if prefix.Len() > 0 {
			prefix.WriteString("\n\n---\n\n")
		}
		if desc := strings.TrimSpace(item.Description); desc != "" {
			prefix.WriteString("## ")
			prefix.WriteString(desc)
			prefix.WriteString("\n\n")
		}
		prefix.WriteString(val)
	}

	fullText := text
	if prefix.Len() > 0 {
		fullText = prefix.String() + "\n\n---\n\nUser message: " + text
	}

	blocks := []acp.ContentBlock{acp.TextBlock(fullText)}
	for _, bin := range userMsg.BinaryParts() {
		if strings.HasPrefix(bin.MimeType, "image/") && bin.Data != "" {
			blocks = append(blocks, acp.ImageBlock(bin.Data, bin.MimeType))
		}
	}
	return blocks
}

func resolveACPPermissionResponse(response any, options []acp.PermissionOption) acp.RequestPermissionResponse {
	switch v := response.(type) {
	case bool:
		if v {
			return selectAllowOption(options)
		}
		return selectRejectOption(options)
	case string:
		return resolveStringPermissionResponse(v, options)
	case map[string]any:
		return resolveMapPermissionResponse(v, options)
	default:
		return cancelledACPPermission()
	}
}

func resolveStringPermissionResponse(raw string, options []acp.PermissionOption) acp.RequestPermissionResponse {
	trimmed := strings.TrimSpace(raw)
	for _, opt := range options {
		if string(opt.OptionId) == trimmed {
			return selectedACPPermission(opt.OptionId)
		}
	}
	switch strings.ToLower(trimmed) {
	case "approve", "approved", "allow", "yes":
		return selectAllowOption(options)
	case "deny", "denied", "reject", "no":
		return selectRejectOption(options)
	default:
		return cancelledACPPermission()
	}
}

func resolveMapPermissionResponse(m map[string]any, options []acp.PermissionOption) acp.RequestPermissionResponse {
	if id, ok := m["optionId"].(string); ok {
		return resolveACPPermissionResponse(id, options)
	}
	if approved, ok := m["approved"].(bool); ok {
		return resolveACPPermissionResponse(approved, options)
	}
	return cancelledACPPermission()
}

func selectAllowOption(options []acp.PermissionOption) acp.RequestPermissionResponse {
	for _, opt := range options {
		if opt.Kind == acp.PermissionOptionKindAllowOnce || opt.Kind == acp.PermissionOptionKindAllowAlways {
			return selectedACPPermission(opt.OptionId)
		}
	}
	if len(options) > 0 {
		return selectedACPPermission(options[0].OptionId)
	}
	return cancelledACPPermission()
}

func selectRejectOption(options []acp.PermissionOption) acp.RequestPermissionResponse {
	for _, opt := range options {
		if opt.Kind == acp.PermissionOptionKindRejectOnce || opt.Kind == acp.PermissionOptionKindRejectAlways {
			return selectedACPPermission(opt.OptionId)
		}
	}
	return cancelledACPPermission()
}

func selectedACPPermission(optionID acp.PermissionOptionId) acp.RequestPermissionResponse {
	return acp.RequestPermissionResponse{
		Outcome: acp.RequestPermissionOutcome{
			Selected: &acp.RequestPermissionOutcomeSelected{
				OptionId: optionID,
				Outcome:  "selected",
			},
		},
	}
}

func buildACPAdapterCommand(urlFlag cli.StringFlag) cli.Command {
	return cli.Command{
		Name:  "acp-adapter",
		Usage: "Run the standalone ACP-to-AG-UI HTTP+SSE edge adapter",
		Description: `Exposes a standard AG-UI 1.0 HTTP+SSE endpoint (POST /run and POST /ag-ui)
backed by persistent local ACP subprocesses (one per threadId).

This is the sole edge component that speaks ACP; simple_wiki and any AG-UI
client (including Dojo) talk to it over standard AG-UI 1.0 HTTP+SSE.`,
		Flags: append([]cli.Flag{
			cli.StringFlag{
				Name:   "listen",
				Usage:  "HTTP listen address (e.g. :9090 or 100.104.115.52:9090)",
				EnvVar: "WIKI_ACP_ADAPTER_LISTEN",
				Value:  defaultAdapterListenAddr,
			},
			cli.StringFlag{
				Name:   "agent-path",
				Usage:  "path to ACP agent binary (e.g. pi-acp)",
				EnvVar: "WIKI_ACP_AGENT_PATH",
			},
			urlFlag,
			cli.BoolFlag{
				Name:  "attach-wiki-mcp",
				Usage: "attach wiki-cli mcp --url <url> as a stdio MCP server in spawned ACP sessions",
			},
			cli.IntFlag{
				Name:  "max-sessions",
				Usage: "maximum concurrent persistent ACP sessions",
				Value: defaultAdapterMaxSessions,
			},
			cli.DurationFlag{
				Name:  "idle-timeout",
				Usage: "idle duration before reaping an inactive ACP session",
				Value: defaultAdapterIdleTimeout,
			},
			cli.DurationFlag{
				Name:  "permission-timeout",
				Usage: "maximum wait for a suspended permission interrupt before auto-cancelling",
				Value: defaultAdapterPermissionTimeout,
			},
			cli.StringFlag{
				Name:   "token-env",
				Usage:  "name of environment variable holding optional bearer token for POST /run",
				EnvVar: "WIKI_ACP_ADAPTER_TOKEN_ENV",
			},
			cli.StringFlag{
				Name:  "tls-cert",
				Usage: "optional TLS certificate path (must be paired with --tls-key)",
			},
			cli.StringFlag{
				Name:  "tls-key",
				Usage: "optional TLS private key path (must be paired with --tls-cert)",
			},
			cli.BoolFlag{
				Name:  "systemd",
				Usage: "run spawned ACP subprocesses inside per-thread systemd-run --user scopes",
			},
		}, buildA2AFlags()...),
		Action: runACPAdapterCommand,
	}
}

func runACPAdapterCommand(c *cli.Context) error {
	agentPath := strings.TrimSpace(c.String("agent-path"))
	if agentPath == "" {
		return errors.New("acp-adapter: --agent-path is required")
	}
	tlsCert := strings.TrimSpace(c.String("tls-cert"))
	tlsKey := strings.TrimSpace(c.String("tls-key"))
	if (tlsCert == "") != (tlsKey == "") {
		return errors.New("acp-adapter: --tls-cert and --tls-key must both be set or both omitted")
	}

	wikiURL := ""
	if c.Bool("attach-wiki-mcp") {
		wikiURL = strings.TrimSpace(c.String("url"))
	}

	bearerToken := ""
	if tokenEnv := strings.TrimSpace(c.String("token-env")); tokenEnv != "" {
		bearerToken = os.Getenv(tokenEnv)
	}

	starter := &processACPSessionStarter{
		agentPath:  agentPath,
		wikiURL:    wikiURL,
		useSystemd: c.Bool("systemd"),
	}
	adapter, err := newACPAguiAdapter(
		starter,
		c.Int("max-sessions"),
		c.Duration("idle-timeout"),
		c.Duration("permission-timeout"),
		bearerToken,
	)
	if err != nil {
		return err
	}
	adapter.healthCheck = func() error {
		if _, lookErr := exec.LookPath(agentPath); lookErr != nil {
			return fmt.Errorf("agent binary %q not found: %w", agentPath, lookErr)
		}
		return nil
	}
	adapter.StartReaper(time.Minute)
	defer adapter.Close()

	var a2aSrv *a2aServer
	var loopbackStop func()
	if c.Int(flagA2APort) > 0 {
		loopbackURL, stopLoopback, loopErr := startLoopbackAdapterServer(adapter.Handler())
		if loopErr != nil {
			return fmt.Errorf("acp-adapter: start internal A2A loopback: %w", loopErr)
		}
		loopbackStop = stopLoopback
		defer loopbackStop()

		cfg := a2aConfigFromCLI(c, loopbackURL+"/run", bearerToken)
		a2aSrv, err = newA2AServer(cfg)
		if err != nil {
			return fmt.Errorf("invalid a2a config: %w", err)
		}
	}

	return serveAdapterHTTP(strings.TrimSpace(c.String("listen")), agentPath, tlsCert, tlsKey, adapter.Handler(), a2aSrv)
}

func startLoopbackAdapterServer(handler http.Handler) (baseURL string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: defaultAdapterReadHeaderTimeout,
		IdleTimeout:       defaultAdapterHTTPIdleTimeout,
	}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			slog.Warn("acp-adapter: loopback server exited with error", logKeyError, serveErr)
		}
	}()
	loopbackURL := (&url.URL{Scheme: "http", Host: ln.Addr().String()}).String()
	return loopbackURL, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}, nil
}

func serveAdapterHTTP(listenAddr, agentPath, tlsCert, tlsKey string, handler http.Handler, a2aSrv *a2aServer) error {
	ctx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: defaultAdapterReadHeaderTimeout,
		IdleTimeout:       defaultAdapterHTTPIdleTimeout,
	}

	errCh := make(chan error, 2)
	go func() {
		slog.Info("acp-adapter: listening", "addr", listenAddr, "agent_path", agentPath, "tls", tlsCert != "")
		var serveErr error
		if tlsCert != "" {
			serveErr = srv.ListenAndServeTLS(tlsCert, tlsKey)
		} else {
			serveErr = srv.ListenAndServe()
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
			return
		}
		errCh <- nil
	}()

	var a2aDone chan struct{}
	if a2aSrv != nil {
		a2aDone = make(chan struct{})
		go func() {
			defer close(a2aDone)
			if a2aErr := a2aSrv.serve(ctx); a2aErr != nil && ctx.Err() == nil {
				slog.Error("a2a server failed", logKeyError, a2aErr, logKeyAction, "a2a_serve_failed")
				errCh <- a2aErr
				cancel()
			}
		}()
	}

	waitA2A := func() {
		if a2aDone != nil {
			<-a2aDone
		}
	}

	select {
	case <-ctx.Done():
		slog.Info("acp-adapter: shutting down")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), defaultAdapterShutdownTimeout)
		defer shutdownCancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			waitA2A()
			return fmt.Errorf("acp-adapter: shutdown: %w", err)
		}
		waitA2A()
		return <-errCh
	case serveErr := <-errCh:
		cancel()
		waitA2A()
		return serveErr
	}
}
