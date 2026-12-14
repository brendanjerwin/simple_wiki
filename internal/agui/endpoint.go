package agui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/tailscale"
)

const (
	maxRunInputBytes      = 2 * 1024 * 1024
	stepNameAgentTurn     = "agent_turn"
	activityTypePlan      = "PLAN"
	activityTypeMemories  = "memories_injected"
	activityTypeBGTask    = "BACKGROUND_TASK"
	errCodeAgentError     = "AGENT_ERROR"
	toolStatusCompleted   = "completed"
	toolStatusFailed      = "failed"
	outcomeError          = "error"
	resumeApproveOptionID = "approve"
)

// ChatEventSubscriber subscribes to live chat events for a wiki page.
type ChatEventSubscriber interface {
	SubscribeToPage(page string) (<-chan chatbuffer.Event, func())
}

// ChatRunCoordinator posts user messages, resolves permissions, and signals cancellations.
type ChatRunCoordinator interface {
	AddUserMessage(page, content, senderName string) (string, error)
	HasInstanceRequestSubscribers() bool
	HasPageChannelSubscriber(page string) bool
	RequestInstance(page string)
	RespondToPermission(requestID, selectedOptionID string)
	CancelPage(page string) bool
}

// ChatContextReader reads persisted agent.chat_context for a page.
type ChatContextReader interface {
	Read(page string) (*apiv1.ChatContext, error)
}

// AgentRunEndpoint serves POST /api/agui/run, bridging standard AG-UI 1.0
// RunAgentInput requests to the wiki's chatbuffer and streaming AG-UI SSE events.
type AgentRunEndpoint struct {
	subscriber    ChatEventSubscriber
	coordinator   ChatRunCoordinator
	contextReader ChatContextReader
}

// NewAgentRunEndpoint constructs an AgentRunEndpoint.
// subscriber and coordinator are required; contextReader is optional.
func NewAgentRunEndpoint(
	subscriber ChatEventSubscriber,
	coordinator ChatRunCoordinator,
	contextReader ChatContextReader,
) (*AgentRunEndpoint, error) {
	if subscriber == nil {
		return nil, errors.New("agui endpoint: subscriber cannot be nil")
	}
	if coordinator == nil {
		return nil, errors.New("agui endpoint: coordinator cannot be nil")
	}
	return &AgentRunEndpoint{
		subscriber:    subscriber,
		coordinator:   coordinator,
		contextReader: contextReader,
	}, nil
}

// ServeHTTP handles POST /api/agui/run requests.
func (e *AgentRunEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	input, ok := decodeRunInput(w, r)
	if !ok {
		return
	}

	runID := input.RunID
	if runID == "" {
		runID = uuid.New().String()
	}

	eventChan, unsubscribe := e.subscriber.SubscribeToPage(input.ThreadID)
	defer unsubscribe()

	for _, entry := range input.Resume {
		e.coordinator.RespondToPermission(entry.InterruptID, resolveResumeOptionID(entry.Response))
	}

	if userContent := lastUserMessageContent(input.Messages); userContent != "" {
		if !e.postUserMessage(w, r, input.ThreadID, userContent) {
			return
		}
	}

	agui.WriteSSEHeaders(w)
	sse, err := agui.NewSSEWriter(w)
	if err != nil {
		return
	}

	if err := sse.WriteEvent(agui.RunStartedEvent{
		Type:     agui.EventTypeRunStarted,
		ThreadID: input.ThreadID,
		RunID:    runID,
	}); err != nil {
		return
	}

	if err := e.emitStateSnapshot(sse, input.ThreadID); err != nil {
		return
	}
	e.streamRunEvents(r.Context(), sse, eventChan, input.ThreadID, runID)
}

func decodeRunInput(w http.ResponseWriter, r *http.Request) (agui.RunAgentInput, bool) {
	var input agui.RunAgentInput
	limited := http.MaxBytesReader(w, r.Body, maxRunInputBytes)
	if err := json.NewDecoder(limited).Decode(&input); err != nil {
		http.Error(w, "invalid AG-UI RunAgentInput JSON", http.StatusBadRequest)
		return agui.RunAgentInput{}, false
	}
	if strings.TrimSpace(input.ThreadID) == "" {
		http.Error(w, "threadId is required", http.StatusBadRequest)
		return agui.RunAgentInput{}, false
	}
	return input, true
}

func (e *AgentRunEndpoint) postUserMessage(w http.ResponseWriter, r *http.Request, page, content string) bool {
	senderName := identityNameFromContext(r.Context())
	if _, err := e.coordinator.AddUserMessage(page, content, senderName); err != nil {
		if errors.Is(err, chatbuffer.ErrNoSubscribers) {
			e.coordinator.RequestInstance(page)
			http.Error(w, "no agent subscriber connected", http.StatusServiceUnavailable)
			return false
		}
		http.Error(w, "failed to enqueue message", http.StatusInternalServerError)
		return false
	}
	if e.coordinator.HasInstanceRequestSubscribers() && !e.coordinator.HasPageChannelSubscriber(page) {
		e.coordinator.RequestInstance(page)
	}
	return true
}

type runStreamState struct {
	threadID      string
	runID         string
	activeMsgID   string
	lastContent   string
	stepActive    bool
	seenToolCalls map[string]*toolStreamState
}

type toolStreamState struct {
	sentArgs string
	ended    bool
}

func (e *AgentRunEndpoint) streamRunEvents(
	ctx context.Context,
	sse *agui.SSEWriter,
	eventChan <-chan chatbuffer.Event,
	threadID, runID string,
) {
	st := &runStreamState{
		threadID:      threadID,
		runID:         runID,
		seenToolCalls: make(map[string]*toolStreamState),
	}

	for {
		select {
		case <-ctx.Done():
			e.coordinator.CancelPage(threadID)
			return
		case event, ok := <-eventChan:
			if !ok {
				if err := closeActiveTextMessage(sse, st); err != nil {
					return
				}
				if err := sse.WriteEvent(agui.RunFinishedEvent{
					Type:     agui.EventTypeRunFinished,
					ThreadID: threadID,
					RunID:    runID,
					Status:   agui.RunStatusSuccess,
				}); err != nil {
					return
				}
				return
			}
			if done := e.handleBufferEvent(sse, st, event); done {
				return
			}
		}
	}
}

func (e *AgentRunEndpoint) handleBufferEvent(sse *agui.SSEWriter, st *runStreamState, event chatbuffer.Event) bool {
	switch event.Type {
	case chatbuffer.EventTypeNewMessage:
		return handleNewMessageEvent(sse, st, event.Message)
	case chatbuffer.EventTypeEdit:
		return handleEditEvent(sse, st, event.Edit)
	case chatbuffer.EventTypeToolCall:
		return handleToolCallEvent(sse, st, event.ToolCall)
	case chatbuffer.EventTypePlan:
		return handlePlanEvent(sse, event.Plan)
	case chatbuffer.EventTypeInjectedMemories:
		return handleInjectedMemoriesEvent(sse, event.InjectedMemories)
	case chatbuffer.EventTypeBackgroundTask:
		return handleBackgroundTaskEvent(sse, event.BackgroundTask)
	case chatbuffer.EventTypePermissionRequest:
		return handlePermissionRequestEvent(sse, st, event.PermissionRequest)
	case chatbuffer.EventTypeTurnStatus:
		return e.handleTurnStatusEvent(sse, st, event.TurnStatus)
	default:
		return false
	}
}

func closeActiveTextMessage(sse *agui.SSEWriter, st *runStreamState) error {
	if st.activeMsgID == "" {
		return nil
	}
	msgID := st.activeMsgID
	st.activeMsgID = ""
	st.lastContent = ""
	return sse.WriteEvent(agui.TextMessageEndEvent{
		Type:      agui.EventTypeTextMessageEnd,
		MessageID: msgID,
	})
}

func handleNewMessageEvent(sse *agui.SSEWriter, st *runStreamState, msg *chatbuffer.Message) bool {
	if msg == nil || msg.Sender != agui.RoleAssistant {
		return false
	}
	if st.activeMsgID != "" && st.activeMsgID != msg.ID {
		if err := closeActiveTextMessage(sse, st); err != nil {
			return true
		}
	}
	st.activeMsgID = msg.ID
	st.lastContent = ""
	if err := sse.WriteEvent(agui.TextMessageStartEvent{
		Type:      agui.EventTypeTextMessageStart,
		MessageID: msg.ID,
		Role:      agui.RoleAssistant,
	}); err != nil {
		return true
	}
	if msg.Content != "" {
		st.lastContent = msg.Content
		if err := sse.WriteEvent(agui.TextMessageContentEvent{
			Type:      agui.EventTypeTextMessageContent,
			MessageID: msg.ID,
			Delta:     msg.Content,
		}); err != nil {
			return true
		}
	}
	return false
}

func handleEditEvent(sse *agui.SSEWriter, st *runStreamState, edit *chatbuffer.EditEvent) bool {
	if edit == nil || edit.MessageID != st.activeMsgID {
		return false
	}
	delta := edit.NewContent
	if strings.HasPrefix(edit.NewContent, st.lastContent) {
		delta = edit.NewContent[len(st.lastContent):]
	}
	st.lastContent = edit.NewContent
	if delta == "" {
		return false
	}
	return sse.WriteEvent(agui.TextMessageContentEvent{
		Type:      agui.EventTypeTextMessageContent,
		MessageID: edit.MessageID,
		Delta:     delta,
	}) != nil
}

func handleToolCallEvent(sse *agui.SSEWriter, st *runStreamState, tc *chatbuffer.ToolCallEvent) bool {
	if tc == nil || tc.ToolCallID == "" {
		return false
	}
	ts, seen := st.seenToolCalls[tc.ToolCallID]
	if !seen {
		ts = &toolStreamState{}
		st.seenToolCalls[tc.ToolCallID] = ts
		if err := sse.WriteEvent(agui.ToolCallStartEvent{
			Type:            agui.EventTypeToolCallStart,
			ToolCallID:      tc.ToolCallID,
			ToolCallName:    tc.Title,
			ParentMessageID: tc.MessageID,
		}); err != nil {
			return true
		}
	}

	if tc.Arguments != "" && tc.Arguments != ts.sentArgs {
		delta := tc.Arguments
		if strings.HasPrefix(tc.Arguments, ts.sentArgs) {
			delta = tc.Arguments[len(ts.sentArgs):]
		}
		ts.sentArgs = tc.Arguments
		if delta != "" {
			if err := sse.WriteEvent(agui.ToolCallArgsEvent{
				Type:       agui.EventTypeToolCallArgs,
				ToolCallID: tc.ToolCallID,
				Delta:      delta,
			}); err != nil {
				return true
			}
		}
	}

	isTerminal := tc.Status == toolStatusCompleted || tc.Status == toolStatusFailed
	if !isTerminal {
		return false
	}

	if !ts.ended {
		ts.ended = true
		if err := sse.WriteEvent(agui.ToolCallEndEvent{
			Type:       agui.EventTypeToolCallEnd,
			ToolCallID: tc.ToolCallID,
		}); err != nil {
			return true
		}
	}

	resultContent := tc.Result
	if resultContent == "" && tc.ErrorMessage != "" {
		resultContent = tc.ErrorMessage
	}
	if resultContent == "" {
		resultContent = tc.Detail
	}
	if resultContent != "" || tc.Status == toolStatusFailed {
		if err := sse.WriteEvent(agui.ToolCallResultEvent{
			Type:       agui.EventTypeToolCallResult,
			MessageID:  tc.MessageID,
			ToolCallID: tc.ToolCallID,
			Content:    resultContent,
			Role:       agui.RoleTool,
			IsError:    tc.Status == toolStatusFailed,
		}); err != nil {
			return true
		}
	}
	return false
}

func handlePlanEvent(sse *agui.SSEWriter, plan *chatbuffer.PlanEvent) bool {
	if plan == nil {
		return false
	}
	return sse.WriteEvent(agui.ActivitySnapshotEvent{
		Type:         agui.EventTypeActivitySnapshot,
		MessageID:    plan.MessageID,
		ActivityType: activityTypePlan,
		Content:      map[string]any{"entries": plan.Entries},
		Replace:      true,
	}) != nil
}

func handleInjectedMemoriesEvent(sse *agui.SSEWriter, event *chatbuffer.InjectedMemoriesEvent) bool {
	if event == nil {
		return false
	}
	chunks := event.Memories.Chunks
	if chunks == nil {
		chunks = []chatbuffer.InjectedMemoryChunk{}
	}
	content := map[string]any{
		"query":   event.Memories.Query,
		"chunks":  chunks,
		"isError": event.Memories.IsError,
	}
	if event.Memories.IndexReady != nil {
		content["indexReady"] = *event.Memories.IndexReady
	}
	if event.Memories.Error != "" {
		content["error"] = event.Memories.Error
	}
	return sse.WriteEvent(agui.ActivitySnapshotEvent{
		Type:         agui.EventTypeActivitySnapshot,
		MessageID:    event.MessageID,
		ActivityType: activityTypeMemories,
		Content:      content,
		Replace:      true,
	}) != nil
}

func handleBackgroundTaskEvent(sse *agui.SSEWriter, bg *chatbuffer.BackgroundTaskEvent) bool {
	if bg == nil {
		return false
	}
	return sse.WriteEvent(agui.ActivitySnapshotEvent{
		Type:         agui.EventTypeActivitySnapshot,
		MessageID:    bg.MessageID,
		ActivityType: activityTypeBGTask,
		Content:      bg,
		Replace:      true,
	}) != nil
}

func handlePermissionRequestEvent(sse *agui.SSEWriter, st *runStreamState, perm *chatbuffer.PermissionRequestEvent) bool {
	if perm == nil {
		return false
	}
	if err := closeActiveTextMessage(sse, st); err != nil {
		return true
	}
	opts := make([]agui.InterruptOption, len(perm.Options))
	for i, o := range perm.Options {
		opts[i] = agui.InterruptOption{
			OptionID:    o.OptionID,
			Label:       o.Label,
			Description: o.Description,
		}
	}
	if err := sse.WriteEvent(agui.RunFinishedEvent{
		Type:     agui.EventTypeRunFinished,
		ThreadID: st.threadID,
		RunID:    st.runID,
		Status:   agui.RunStatusInterrupt,
		Interrupts: []agui.Interrupt{
			{
				ID:      perm.RequestID,
				Reason:  perm.Title,
				Message: perm.Description,
				Options: opts,
			},
		},
	}); err != nil {
		return true
	}
	return true
}

func (e *AgentRunEndpoint) handleTurnStatusEvent(sse *agui.SSEWriter, st *runStreamState, ts *chatbuffer.TurnStatusEvent) bool {
	if ts == nil {
		return false
	}
	if ts.Active {
		st.stepActive = true
		return sse.WriteEvent(agui.StepStartedEvent{
			Type:     agui.EventTypeStepStarted,
			StepName: stepNameAgentTurn,
		}) != nil
	}

	if err := closeActiveTextMessage(sse, st); err != nil {
		return true
	}
	if st.stepActive {
		st.stepActive = false
		if err := sse.WriteEvent(agui.StepFinishedEvent{
			Type:     agui.EventTypeStepFinished,
			StepName: stepNameAgentTurn,
		}); err != nil {
			return true
		}
	}
	if err := e.emitStateSnapshot(sse, st.threadID); err != nil {
		return true
	}

	var terminalEvent any
	switch ts.Outcome {
	case outcomeError:
		terminalEvent = agui.RunErrorEvent{
			Type:    agui.EventTypeRunError,
			Message: "agent turn failed",
			Code:    errCodeAgentError,
		}
	case agui.RunStatusCancelled:
		terminalEvent = agui.RunFinishedEvent{
			Type:     agui.EventTypeRunFinished,
			ThreadID: st.threadID,
			RunID:    st.runID,
			Status:   agui.RunStatusCancelled,
		}
	default:
		terminalEvent = agui.RunFinishedEvent{
			Type:     agui.EventTypeRunFinished,
			ThreadID: st.threadID,
			RunID:    st.runID,
			Status:   agui.RunStatusSuccess,
		}
	}
	if err := sse.WriteEvent(terminalEvent); err != nil {
		return true
	}
	return true
}

func (e *AgentRunEndpoint) emitStateSnapshot(sse *agui.SSEWriter, page string) error {
	if e.contextReader == nil {
		return nil
	}
	chatCtx, err := e.contextReader.Read(page)
	if err != nil || chatCtx == nil {
		return nil
	}
	snapshot := chatContextToSnapshot(chatCtx)
	if len(snapshot) == 0 {
		return nil
	}
	return sse.WriteEvent(agui.StateSnapshotEvent{
		Type:     agui.EventTypeStateSnapshot,
		Snapshot: snapshot,
	})
}

func chatContextToSnapshot(chatCtx *apiv1.ChatContext) map[string]any {
	out := make(map[string]any)
	if chatCtx.LastConversationSummary != "" {
		out["last_conversation_summary"] = chatCtx.LastConversationSummary
	}
	if len(chatCtx.UserGoals) > 0 {
		out["user_goals"] = chatCtx.UserGoals
	}
	if len(chatCtx.PendingItems) > 0 {
		out["pending_items"] = chatCtx.PendingItems
	}
	if chatCtx.KeyContext != "" {
		out["key_context"] = chatCtx.KeyContext
	}
	return out
}

func lastUserMessageContent(messages []agui.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == agui.RoleUser && strings.TrimSpace(messages[i].Content) != "" {
			return messages[i].Content
		}
	}
	return ""
}

func resolveResumeOptionID(response any) string {
	switch v := response.(type) {
	case bool:
		if v {
			return resumeApproveOptionID
		}
		return ""
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "approved", "approve", "allow", "yes":
			return resumeApproveOptionID
		case "denied", "deny", "rejected", "reject", "cancel", "cancelled", "no", "":
			return ""
		default:
			return v
		}
	default:
		return ""
	}
}

func identityNameFromContext(ctx context.Context) string {
	ident := tailscale.IdentityFromContext(ctx)
	if ident == nil {
		return ""
	}
	if login := ident.LoginName(); login != "" {
		return login
	}
	return ident.DisplayName()
}
