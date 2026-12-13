package main

// agui_agent.go implements the AG-UI pool backend: an acpAgent that drives a
// remote AG-UI endpoint (HTTP+SSE) instead of a local ACP process.
//
// Design (issue #1275 §6.2):
//   - agUIAgent implements the acpAgent interface so it fits into instanceEntry.conn
//     without any changes to the ACP path.
//   - Initialize and NewSession are no-ops (no process handshake needed).
//   - Prompt POSTs an agui.RunAgentInput to the endpoint, consumes the SSE stream,
//     translates AG-UI events into wikiChatClient callbacks, and handles
//     interrupt/resume cycles (first-answer-wins, per §6.4.2).
//   - The threadId is pinned to the wiki page name so the session is owned and
//     governed by the wiki (§6.4 — wiki owns the session).
//
// Configuration (agUIBackendConfig) is the pool-side companion to the server's
// aguiAgentEntry: same agent id, but enriched with the bearer-token env-var
// reference for credentials.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"

	acp "github.com/coder/acp-go-sdk"
	"github.com/google/uuid"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
)

// ─── pool-side config ───────────────────────────────────────────────────────

// agUIBackendConfig is the pool's per-agent configuration for one remote AG-UI
// endpoint. The wiki server's companion config (server/agent_config.go) holds
// the public display metadata; this struct adds the credential reference.
type agUIBackendConfig struct {
	// ID is the stable inventory id (must match the server-side aguiAgentEntry).
	ID string `json:"id"`
	// DisplayName is the human-readable name shown in the selector.
	DisplayName string `json:"display_name"`
	// Description is the short capability summary shown in the selector.
	Description string `json:"description"`
	// Endpoint is the AG-UI run URL (POST here to start a run).
	Endpoint string `json:"endpoint"`
	// TokenEnv is the name of the environment variable that holds the bearer
	// token. Leave empty for unauthenticated endpoints.
	TokenEnv string `json:"token_env"`
}

// agUIBackendsFileFormat is the on-disk shape of the pool's AG-UI agents
// configuration file (--agui-agents-config).
type agUIBackendsFileFormat struct {
	Agents []agUIBackendConfig `json:"agents"`
}

// loadAGUIBackendConfigs reads the pool's AG-UI agent config from path.
// Missing file, empty path, or parse failures yield an empty slice rather
// than an error — the pool still serves ACP pages normally.
func loadAGUIBackendConfigs(path string) []agUIBackendConfig {
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		slog.Warn("agui: cannot read backend config; no AG-UI agents will be loaded", "path", path, logKeyError, err)
		return nil
	}
	var cfg agUIBackendsFileFormat
	if err := json.Unmarshal(raw, &cfg); err != nil {
		slog.Warn("agui: malformed backend config; no AG-UI agents will be loaded", "path", path, logKeyError, err)
		return nil
	}
	valid := cfg.Agents[:0]
	for _, a := range cfg.Agents {
		if a.ID == "" || a.Endpoint == "" {
			slog.Warn("agui: skipping backend config entry with missing id or endpoint", "entry", a.ID)
			continue
		}
		valid = append(valid, a)
	}
	return valid
}

// SSE field key constants.
const (
	sseKeyMessageID    = "messageId"
	sseKeyToolCallID   = "toolCallId"
	sseKeyToolCallName = "toolCallName"
	sseKeyDelta        = "delta"
	sseKeyContent      = "content"
	sseKeyIsError      = "isError"
	sseKeyRole         = "role"
	sseKeyStatus       = "status"
	sseKeyMessage      = "message"
	sseKeyCode         = "code"
	sseKeyInterrupts   = "interrupts"
	sseKeyActivityType = "activityType"
)

// agUIRunOutcome accumulates the result of one SSE stream.
type agUIRunOutcome struct {
	// Status is "success", "interrupt", "cancelled", or "" (treat as success).
	Status string
	// Interrupts is non-nil only when Status == "interrupt".
	Interrupts []agui.Interrupt
}

// agUIRunError signals that the remote producer emitted RUN_ERROR.
type agUIRunError struct {
	Message string
	Code    string
}

func (e *agUIRunError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("AG-UI run error [%s]: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("AG-UI run error: %s", e.Message)
}

// ─── agUIAgent ───────────────────────────────────────────────────────────────

// agUIAgent implements acpAgent using a remote AG-UI HTTP+SSE endpoint.
// It satisfies the same interface seam as *acp.ClientSideConnection so it
// fits into instanceEntry.conn without changing the ACP path.
type agUIAgent struct {
	cfg        agUIBackendConfig
	chatClient *wikiChatClient
	threadID   string // pinned to the wiki page name for wiki-owned sessions
	token      string // bearer token loaded from env at construction time
	httpClient *http.Client
}

// newAgUIAgent constructs an agUIAgent. envGetter is injectable for tests
// (pass os.Getenv in production).
func newAgUIAgent(cfg agUIBackendConfig, chatClient *wikiChatClient, threadID string, envGetter func(string) string) *agUIAgent {
	token := ""
	if cfg.TokenEnv != "" && envGetter != nil {
		token = envGetter(cfg.TokenEnv)
	}
	return &agUIAgent{
		cfg:        cfg,
		chatClient: chatClient,
		threadID:   threadID,
		token:      token,
		httpClient: &http.Client{},
	}
}

// Initialize is a no-op: AG-UI endpoints require no handshake.
func (*agUIAgent) Initialize(_ context.Context, _ acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{ProtocolVersion: acp.ProtocolVersionNumber}, nil
}

// NewSession is a no-op: the threadID is fixed at construction time.
// Returns the threadID as the session id so the instanceEntry can log it.
func (a *agUIAgent) NewSession(_ context.Context, _ acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	return acp.NewSessionResponse{SessionId: acp.SessionId(a.threadID)}, nil
}

// Prompt sends the user message to the remote AG-UI agent and processes the
// response stream. It blocks until the run completes, handling interrupt/resume
// cycles (approvals) inline — first answer wins per §6.4.2.
//
// The prompt text is taken directly from the first text content block in req,
// which already contains the "[Name]: " sender prefix and any first-message
// context injected by buildPromptText.
func (a *agUIAgent) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	// Extract message text from the ACP content blocks (always a single TextBlock).
	var msgText strings.Builder
	for _, block := range req.Prompt {
		if block.Text != nil {
			msgText.WriteString(block.Text.Text)
		}
	}

	var resume []agui.ResumeEntry

	for {
		runID := newAgUIRunID()
		input := a.buildRunInput(runID, msgText.String(), resume)

		outcome, err := a.executeRun(ctx, input)
		if err != nil {
			return acp.PromptResponse{}, err
		}

		switch outcome.Status {
		case "", agui.RunStatusSuccess, agui.RunStatusCancelled:
			return acp.PromptResponse{}, nil
		case agui.RunStatusInterrupt:
			resume, err = a.handleInterrupts(ctx, outcome.Interrupts)
			if err != nil {
				return acp.PromptResponse{}, err
			}
			// Resumed runs carry no new user message — only the resume answers.
			msgText.Reset()
		default:
			// Unknown outcome status: treat as success.
			slog.Warn("agui: unknown run outcome status, treating as success", "status", outcome.Status, logKeyPage, a.threadID)
			return acp.PromptResponse{}, nil
		}
	}
}

// ─── Run construction ────────────────────────────────────────────────────────

// buildRunInput assembles an agui.RunAgentInput for one prompt or resume cycle.
func (a *agUIAgent) buildRunInput(runID, msgText string, resume []agui.ResumeEntry) agui.RunAgentInput {
	input := agui.RunAgentInput{
		ThreadID: a.threadID,
		RunID:    runID,
		Context: []agui.ContextItem{
			{
				Description: "Multiplayer chat protocol",
				Value: "You are in an interactive multiplayer chat session on a wiki page. " +
					"Each user message is prefixed with [Name]: to identify the speaker. " +
					"Multiple distinct humans may participate. Address users by name, " +
					"attribute preferences and requests to the correct person, and never " +
					"conflate one user's preferences with another's.",
			},
		},
	}

	if msgText != "" {
		input.Messages = []agui.Message{
			{
				ID:      newAgUIRunID(),
				Role:    agui.RoleUser,
				Content: msgText,
			},
		}
	}

	if len(resume) > 0 {
		input.Resume = resume
	}

	return input
}

// newAgUIRunID generates a UUID for use as a run id or message id.
func newAgUIRunID() string {
	return uuid.New().String()
}

// ─── SSE stream execution ────────────────────────────────────────────────────

// executeRun POSTs input to the AG-UI endpoint and processes the SSE stream
// until RUN_FINISHED or RUN_ERROR. AG-UI events are translated into
// wikiChatClient callbacks (same downstream path as ACP).
func (a *agUIAgent) executeRun(ctx context.Context, input agui.RunAgentInput) (*agUIRunOutcome, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("agui: marshal run input: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("agui: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}

	resp, err := a.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return &agUIRunOutcome{Status: agui.RunStatusCancelled}, nil
		}
		return nil, fmt.Errorf("agui: HTTP request to %s: %w", a.cfg.Endpoint, err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("agui: endpoint returned HTTP %d", resp.StatusCode)
	}

	return a.consumeSSEStream(ctx, resp.Body)
}

// sseStreamState holds mutable tracking state for an active SSE stream.
type sseStreamState struct {
	// openMessages tracks in-flight text message accumulation by messageId.
	openMessages map[string]*sseOpenMsg
	// openToolCalls tracks active and recently-ended tool calls by toolCallId
	// so TOOL_CALL_ARGS and TOOL_CALL_RESULT can enrich the notification.
	openToolCalls map[string]*sseOpenToolCall
}

// sseOpenMsg accumulates one in-progress text message during streaming.
type sseOpenMsg struct {
	role string
	buf  strings.Builder
}

// sseOpenToolCall accumulates metadata and argument deltas for one tool call.
type sseOpenToolCall struct {
	name string
	args strings.Builder
}

// consumeSSEStream reads AG-UI events from the SSE body and returns the run
// outcome. Returns early on context cancellation (cancelled outcome).
func (a *agUIAgent) consumeSSEStream(ctx context.Context, body io.Reader) (*agUIRunOutcome, error) {
	state := &sseStreamState{
		openMessages:  make(map[string]*sseOpenMsg),
		openToolCalls: make(map[string]*sseOpenToolCall),
	}

	scanner := agui.NewSSEScanner(body)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return &agUIRunOutcome{Status: agui.RunStatusCancelled}, nil
		}

		evt, ok, err := agui.ParseSSEDataLine(scanner.Text())
		if err != nil {
			slog.Warn("agui: skipping malformed SSE event", logKeyPage, a.threadID, logKeyError, err)
			continue
		}
		if !ok {
			continue
		}

		outcome, err := a.dispatchSSEEvent(ctx, state, evt)
		if err != nil {
			return nil, err
		}
		if outcome != nil {
			return outcome, nil
		}
	}

	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return &agUIRunOutcome{Status: agui.RunStatusCancelled}, nil
		}
		return nil, fmt.Errorf("agui: SSE stream read error: %w", err)
	}

	// Stream ended without a terminal event — truncated run.
	slog.Warn("agui: SSE stream closed without terminal event (truncated run)", logKeyPage, a.threadID)
	return &agUIRunOutcome{Status: agui.RunStatusSuccess}, nil
}

// dispatchSSEEvent routes a parsed SSE event to the appropriate handler.
// Returns a non-nil outcome on terminal events (RUN_FINISHED, RUN_ERROR).
func (a *agUIAgent) dispatchSSEEvent(ctx context.Context, state *sseStreamState, evt agui.RawEvent) (*agUIRunOutcome, error) {
	switch evt.Type {
	case agui.EventTypeTextMessageStart, agui.EventTypeTextMessageContent,
		agui.EventTypeTextMessageEnd, agui.EventTypeTextMessageChunk:
		a.handleSSETextEvent(state, evt)

	case agui.EventTypeToolCallStart, agui.EventTypeToolCallArgs,
		agui.EventTypeToolCallEnd, agui.EventTypeToolCallResult,
		agui.EventTypeToolCallChunk:
		a.handleSSEToolEvent(state, evt)

	case agui.EventTypeReasoningMessageContent, agui.EventTypeReasoningMessageChunk:
		a.handleSSEReasoningEvent(evt)

	case agui.EventTypeActivitySnapshot:
		a.handleSSEActivitySnapshot(ctx, evt)

	case agui.EventTypeRunFinished:
		return a.parseRunFinished(evt), nil

	case agui.EventTypeRunError:
		return nil, &agUIRunError{
			Message: evt.StringField(sseKeyMessage),
			Code:    evt.StringField(sseKeyCode),
		}

	// Gracefully ignore lifecycle/snapshot events not yet surfaced in wikiChatClient.
	case agui.EventTypeRunStarted,
		agui.EventTypeStepStarted, agui.EventTypeStepFinished,
		agui.EventTypeReasoningStart, agui.EventTypeReasoningEnd,
		agui.EventTypeReasoningMessageStart, agui.EventTypeReasoningMessageEnd,
		agui.EventTypeStateSnapshot, agui.EventTypeStateDelta,
		agui.EventTypeMessagesSnapshot,
		agui.EventTypeCustom:

	default:
		slog.Debug("agui: dropping unknown event type", "event_type", evt.Type, logKeyPage, a.threadID)
	}
	return nil, nil
}

// handleSSETextEvent processes TEXT_MESSAGE_* events.
func (a *agUIAgent) handleSSETextEvent(state *sseStreamState, evt agui.RawEvent) {
	switch evt.Type {
	case agui.EventTypeTextMessageStart:
		msgID := evt.StringField(sseKeyMessageID)
		if msgID == "" {
			return
		}
		if _, already := state.openMessages[msgID]; !already {
			state.openMessages[msgID] = &sseOpenMsg{role: evt.StringFieldDefault(sseKeyRole, agui.RoleAssistant)}
		}

	case agui.EventTypeTextMessageContent:
		msgID := evt.StringField(sseKeyMessageID)
		delta := evt.StringField(sseKeyDelta)
		if msgID == "" || delta == "" {
			return
		}
		if m, ok := state.openMessages[msgID]; ok {
			m.buf.WriteString(delta)
		}
		a.streamTextDelta(delta)

	case agui.EventTypeTextMessageEnd:
		delete(state.openMessages, evt.StringField(sseKeyMessageID))

	case agui.EventTypeTextMessageChunk:
		a.handleSSETextMessageChunk(state, evt)

	default:
		// Unknown TEXT_MESSAGE_* subtype — no-op.
	}
}

// handleSSETextMessageChunk processes a TEXT_MESSAGE_CHUNK shorthand event,
// which opens, populates, and immediately closes a message in one shot.
func (a *agUIAgent) handleSSETextMessageChunk(state *sseStreamState, evt agui.RawEvent) {
	msgID := evt.StringField(sseKeyMessageID)
	if msgID == "" {
		return
	}
	if _, already := state.openMessages[msgID]; !already {
		state.openMessages[msgID] = &sseOpenMsg{role: agui.RoleAssistant}
	}
	if delta := evt.StringField(sseKeyDelta); delta != "" {
		state.openMessages[msgID].buf.WriteString(delta)
		a.streamTextDelta(delta)
	}
	delete(state.openMessages, msgID)
}

// handleSSEToolEvent processes TOOL_CALL_* events, accumulating JSON argument
// deltas and forwarding full arguments, results, and error states to the wiki chat.
func (a *agUIAgent) handleSSEToolEvent(state *sseStreamState, evt agui.RawEvent) {
	toolCallID := evt.StringField(sseKeyToolCallID)
	if toolCallID == "" {
		return
	}

	switch evt.Type {
	case agui.EventTypeToolCallStart:
		toolCallName := evt.StringField(sseKeyToolCallName)
		state.openToolCalls[toolCallID] = &sseOpenToolCall{name: toolCallName}
		a.chatClient.sendRichToolCallNotification(
			toolCallID, toolCallName, string(acp.ToolCallStatusInProgress), "", "", "", "", "",
		)

	case agui.EventTypeToolCallArgs:
		delta := evt.StringField(sseKeyDelta)
		if delta == "" {
			return
		}
		tc, ok := state.openToolCalls[toolCallID]
		if !ok {
			tc = &sseOpenToolCall{}
			state.openToolCalls[toolCallID] = tc
		}
		tc.args.WriteString(delta)

	case agui.EventTypeToolCallEnd:
		tc, ok := state.openToolCalls[toolCallID]
		if !ok {
			return
		}
		a.chatClient.sendRichToolCallNotification(
			toolCallID, tc.name, string(acp.ToolCallStatusCompleted), "", "", tc.args.String(), "", "",
		)

	case agui.EventTypeToolCallResult:
		content := evt.StringField(sseKeyContent)
		isErr := evt.BoolField(sseKeyIsError)
		tc := state.openToolCalls[toolCallID]
		name := ""
		args := ""
		if tc != nil {
			name = tc.name
			args = tc.args.String()
			delete(state.openToolCalls, toolCallID)
		}
		status := string(acp.ToolCallStatusCompleted)
		errMsg := ""
		if isErr {
			status = string(acp.ToolCallStatusFailed)
			errMsg = content
		}
		a.chatClient.sendRichToolCallNotification(
			toolCallID, name, status, "", "", args, content, errMsg,
		)

	case agui.EventTypeToolCallChunk:
		tc, already := state.openToolCalls[toolCallID]
		if !already {
			toolCallName := evt.StringField(sseKeyToolCallName)
			tc = &sseOpenToolCall{name: toolCallName}
			state.openToolCalls[toolCallID] = tc
			a.chatClient.sendRichToolCallNotification(
				toolCallID, toolCallName, string(acp.ToolCallStatusInProgress), "", "", "", "", "",
			)
		}
		if delta := evt.StringField(sseKeyDelta); delta != "" {
			tc.args.WriteString(delta)
		}

	default:
		// Unknown TOOL_CALL_* subtype — no-op.
	}
}

// handleSSEActivitySnapshot processes ACTIVITY_SNAPSHOT events (forwarding
// memories_injected snapshots to wikiChatClient).
func (a *agUIAgent) handleSSEActivitySnapshot(ctx context.Context, evt agui.RawEvent) {
	if evt.StringField(sseKeyActivityType) != aguiActivityTypeMemoriesInjected {
		return
	}
	calls, ok := decodeAGUIMemoriesSnapshot(evt.Fields[sseKeyContent])
	if !ok || len(calls) == 0 {
		return
	}
	a.chatClient.setMemoryCallsAndNotify(ctx, calls)
}

// handleSSEReasoningEvent processes REASONING_MESSAGE_CONTENT and _CHUNK events.
func (a *agUIAgent) handleSSEReasoningEvent(evt agui.RawEvent) {
	delta := evt.StringField(sseKeyDelta)
	if delta == "" {
		return
	}
	a.chatClient.handleThought(&acp.SessionUpdateAgentThoughtChunk{
		Content: acp.ContentBlock{
			Text: &acp.ContentBlockText{Text: delta, Type: "text"},
		},
	})
}

// streamTextDelta appends delta to the chat reply via wikiChatClient.
func (a *agUIAgent) streamTextDelta(delta string) {
	_ = a.chatClient.handleAgentMessage(&acp.SessionUpdateAgentMessageChunk{
		Content: acp.ContentBlock{
			Text: &acp.ContentBlockText{Text: delta, Type: "text"},
		},
	})
}

// parseRunFinished extracts the outcome from a RUN_FINISHED event's JSON.
func (a *agUIAgent) parseRunFinished(evt agui.RawEvent) *agUIRunOutcome {
	// AG-UI RUN_FINISHED carries a status string ("success"|"interrupt"|"cancelled")
	// and, for interrupt outcomes, an array of Interrupt objects.
	statusStr := evt.StringField(sseKeyStatus)
	switch statusStr {
	case "", agui.RunStatusSuccess:
		return &agUIRunOutcome{Status: agui.RunStatusSuccess}
	case agui.RunStatusCancelled:
		return &agUIRunOutcome{Status: agui.RunStatusCancelled}
	case agui.RunStatusInterrupt:
		var interrupts []agui.Interrupt
		if irRaw, ok := evt.Fields[sseKeyInterrupts]; ok {
			_ = json.Unmarshal(irRaw, &interrupts)
		}
		return &agUIRunOutcome{Status: agui.RunStatusInterrupt, Interrupts: interrupts}
	default:
		slog.Warn("agui: unrecognised RUN_FINISHED status, treating as success", "status", statusStr, logKeyPage, a.threadID)
		return &agUIRunOutcome{Status: agui.RunStatusSuccess}
	}
}

// ─── Interrupt / approval relay ──────────────────────────────────────────────

// handleInterrupts relays each AG-UI interrupt to the wiki permission UI (using
// the existing RequestPermissionFromUser RPC) and returns the resume entries
// needed for the next run. First-answer-wins semantics are provided by the wiki
// server's chatbuffer (§6.4.2).
func (a *agUIAgent) handleInterrupts(ctx context.Context, interrupts []agui.Interrupt) ([]agui.ResumeEntry, error) {
	resume := make([]agui.ResumeEntry, 0, len(interrupts))

	for _, interrupt := range interrupts {
		title := interrupt.Reason
		if interrupt.Message != "" {
			title = interrupt.Message
		}
		if title == "" {
			title = "Approval required"
		}

		// Reuse the existing ACP permission relay machinery (state transitions,
		// timeout, broadcast) by constructing a synthetic ACP permission request.
		permReq := acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: acp.ToolCallId(interrupt.ID),
				Title:      acp.PatchSet(title),
			},
			Options: []acp.PermissionOption{
				{OptionId: "approve", Name: "Approve", Kind: acp.PermissionOptionKindAllowOnce},
				{OptionId: "deny", Name: "Deny", Kind: acp.PermissionOptionKindRejectOnce},
			},
		}

		resp, err := a.chatClient.RequestPermission(ctx, permReq)
		if err != nil {
			return nil, fmt.Errorf("agui: interrupt relay for %q: %w", interrupt.ID, err)
		}

		var answer any
		if resp.Outcome.Selected != nil && string(resp.Outcome.Selected.OptionId) == "approve" {
			answer = "approved"
		} else {
			answer = "denied"
		}

		resume = append(resume, agui.ResumeEntry{
			InterruptID: interrupt.ID,
			Response:    answer,
		})
	}

	return resume, nil
}

// ─── pool registration helper ─────────────────────────────────────────────────

// registerAGUIAgentsWithInventory registers all configured AG-UI backends with
// the server's agent inventory. Called by the pool at startup and on reconnect.
// Best-effort: failures are logged so the pool still serves ACP pages.
func (d *poolDaemon) registerAGUIAgentsWithInventory(ctx context.Context) {
	for id, cfg := range d.agUIBackends {
		_, err := d.inventoryFor().RegisterPoolAgent(ctx, &apiv1.RegisterPoolAgentRequest{
			Id:             id,
			DisplayName:    cfg.DisplayName,
			Description:    cfg.Description,
			Protocol:       apiv1.AgentProtocol_AG_UI_REMOTE,
			Route:          cfg.Endpoint,
			PoolInstanceId: d.poolInstanceID,
		})
		if err != nil {
			slog.Warn("agui: failed to register agent with inventory", "agent_id", id, logKeyError, err, logKeyAction, "pool_register")
			continue
		}
		slog.Info("agui: agent registered with inventory", "agent_id", id, "endpoint", cfg.Endpoint, logKeyAction, "pool_register")
	}
}
