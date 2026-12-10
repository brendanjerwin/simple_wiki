package agui

import "encoding/json"

// Canonical AG-UI 1.0 event type wire strings.
const (
	EventTypeRunStarted              = "RUN_STARTED"
	EventTypeRunFinished             = "RUN_FINISHED"
	EventTypeRunError                = "RUN_ERROR"
	EventTypeStepStarted             = "STEP_STARTED"
	EventTypeStepFinished            = "STEP_FINISHED"
	EventTypeTextMessageStart        = "TEXT_MESSAGE_START"
	EventTypeTextMessageContent      = "TEXT_MESSAGE_CONTENT"
	EventTypeTextMessageEnd          = "TEXT_MESSAGE_END"
	EventTypeTextMessageChunk        = "TEXT_MESSAGE_CHUNK"
	EventTypeToolCallStart           = "TOOL_CALL_START"
	EventTypeToolCallArgs            = "TOOL_CALL_ARGS"
	EventTypeToolCallEnd             = "TOOL_CALL_END"
	EventTypeToolCallResult          = "TOOL_CALL_RESULT"
	EventTypeToolCallChunk           = "TOOL_CALL_CHUNK"
	EventTypeReasoningStart          = "REASONING_START"
	EventTypeReasoningEnd            = "REASONING_END"
	EventTypeReasoningMessageStart   = "REASONING_MESSAGE_START"
	EventTypeReasoningMessageContent = "REASONING_MESSAGE_CONTENT"
	EventTypeReasoningMessageEnd     = "REASONING_MESSAGE_END"
	EventTypeReasoningMessageChunk   = "REASONING_MESSAGE_CHUNK"
	EventTypeStateSnapshot           = "STATE_SNAPSHOT"
	EventTypeStateDelta              = "STATE_DELTA"
	EventTypeMessagesSnapshot        = "MESSAGES_SNAPSHOT"
	EventTypeActivitySnapshot        = "ACTIVITY_SNAPSHOT"
	EventTypeCustom                  = "CUSTOM"
)

// Run outcome statuses carried in RUN_FINISHED events.
const (
	RunStatusSuccess   = "success"
	RunStatusInterrupt = "interrupt"
	RunStatusCancelled = "cancelled"
)

// Common message role wire values.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleSystem    = "system"
	RoleTool      = "tool"
)

// RunAgentInput is the standard AG-UI request payload posted to an agent run endpoint.
type RunAgentInput struct {
	ThreadID       string         `json:"threadId"`
	RunID          string         `json:"runId"`
	Messages       []Message      `json:"messages,omitempty"`
	Context        []ContextItem  `json:"context,omitempty"`
	State          any            `json:"state,omitempty"`
	Tools          []any          `json:"tools,omitempty"`
	ForwardedProps map[string]any `json:"forwardedProps,omitempty"`
	Resume         []ResumeEntry  `json:"resume,omitempty"`
}

// Message is a single conversation message in RunAgentInput or MESSAGES_SNAPSHOT.
type Message struct {
	ID      string `json:"id"`
	Role    string `json:"role"`
	Content string `json:"content"`
	Name    string `json:"name,omitempty"`
}

// ContextItem is a description/value pair provided as run context to the agent.
type ContextItem struct {
	Description string `json:"description"`
	Value       string `json:"value"`
}

// ResumeEntry carries a user's answer to a previously emitted interrupt.
type ResumeEntry struct {
	InterruptID string `json:"interruptId"`
	Response    any    `json:"response"`
}

// InterruptOption represents an explicit selectable choice on an interrupt.
type InterruptOption struct {
	OptionID    string `json:"optionId"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Interrupt describes a pending human-in-the-loop pause in a RUN_FINISHED event.
type Interrupt struct {
	ID      string            `json:"id"`
	Reason  string            `json:"reason,omitempty"`
	Message string            `json:"message,omitempty"`
	Options []InterruptOption `json:"options,omitempty"`
}

// RunStartedEvent signals that an agent run has begun.
type RunStartedEvent struct {
	Type      string `json:"type"`
	ThreadID  string `json:"threadId"`
	RunID     string `json:"runId"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// RunFinishedEvent signals that an agent run has finished (success, interrupt, or cancelled).
type RunFinishedEvent struct {
	Type       string      `json:"type"`
	ThreadID   string      `json:"threadId"`
	RunID      string      `json:"runId"`
	Status     string      `json:"status,omitempty"`
	Interrupts []Interrupt `json:"interrupts,omitempty"`
	Timestamp  int64       `json:"timestamp,omitempty"`
}

// RunErrorEvent signals that an agent run terminated with an error.
type RunErrorEvent struct {
	Type      string `json:"type"`
	Message   string `json:"message"`
	Code      string `json:"code,omitempty"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// StepStartedEvent signals the start of a named execution step.
type StepStartedEvent struct {
	Type      string `json:"type"`
	StepName  string `json:"stepName"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// StepFinishedEvent signals the end of a named execution step.
type StepFinishedEvent struct {
	Type      string `json:"type"`
	StepName  string `json:"stepName"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// TextMessageStartEvent opens a streamed text message.
type TextMessageStartEvent struct {
	Type      string `json:"type"`
	MessageID string `json:"messageId"`
	Role      string `json:"role"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// TextMessageContentEvent appends an incremental text delta to an open message.
type TextMessageContentEvent struct {
	Type      string `json:"type"`
	MessageID string `json:"messageId"`
	Delta     string `json:"delta"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// TextMessageEndEvent closes an open streamed text message.
type TextMessageEndEvent struct {
	Type      string `json:"type"`
	MessageID string `json:"messageId"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// ToolCallStartEvent announces the start of a tool invocation.
type ToolCallStartEvent struct {
	Type            string `json:"type"`
	ToolCallID      string `json:"toolCallId"`
	ToolCallName    string `json:"toolCallName"`
	ParentMessageID string `json:"parentMessageId,omitempty"`
	Timestamp       int64  `json:"timestamp,omitempty"`
}

// ToolCallArgsEvent streams a JSON arguments chunk for an active tool call.
type ToolCallArgsEvent struct {
	Type       string `json:"type"`
	ToolCallID string `json:"toolCallId"`
	Delta      string `json:"delta"`
	Timestamp  int64  `json:"timestamp,omitempty"`
}

// ToolCallEndEvent closes the arguments phase of a tool call.
type ToolCallEndEvent struct {
	Type       string `json:"type"`
	ToolCallID string `json:"toolCallId"`
	Timestamp  int64  `json:"timestamp,omitempty"`
}

// ToolCallResultEvent reports the output of a completed or failed tool call.
type ToolCallResultEvent struct {
	Type       string `json:"type"`
	MessageID  string `json:"messageId"`
	ToolCallID string `json:"toolCallId"`
	Content    string `json:"content"`
	Role       string `json:"role,omitempty"`
	IsError    bool   `json:"isError,omitempty"`
	Timestamp  int64  `json:"timestamp,omitempty"`
}

// StateSnapshotEvent publishes a complete snapshot of synchronized agent state.
type StateSnapshotEvent struct {
	Type      string `json:"type"`
	Snapshot  any    `json:"snapshot"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// ActivitySnapshotEvent publishes a live activity state (e.g. plan or background task).
type ActivitySnapshotEvent struct {
	Type         string `json:"type"`
	MessageID    string `json:"messageId"`
	ActivityType string `json:"activityType"`
	Content      any    `json:"content"`
	Replace      bool   `json:"replace,omitempty"`
	Timestamp    int64  `json:"timestamp,omitempty"`
}

// RawEvent holds the decoded event type and raw JSON fields of a parsed AG-UI SSE event.
type RawEvent struct {
	Type   string
	Fields map[string]json.RawMessage
}

// StringField extracts a string value from a RawEvent by key.
// Returns "" when the key is missing or not a JSON string.
func (e RawEvent) StringField(key string) string {
	raw, ok := e.Fields[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// StringFieldDefault returns StringField(key), falling back to def if empty.
func (e RawEvent) StringFieldDefault(key, def string) string {
	if s := e.StringField(key); s != "" {
		return s
	}
	return def
}

// BoolField extracts a boolean value from a RawEvent by key.
// Returns false when the key is missing or not a JSON boolean.
func (e RawEvent) BoolField(key string) bool {
	raw, ok := e.Fields[key]
	if !ok {
		return false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false
	}
	return b
}
