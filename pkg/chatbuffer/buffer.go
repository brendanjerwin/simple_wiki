package chatbuffer

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxMessagesPerPage is the maximum number of messages stored per page.
	MaxMessagesPerPage = 200

	// BufferInactivityTimeout is the duration after which an inactive buffer is reclaimed.
	BufferInactivityTimeout = 24 * time.Hour

	// SenderAgentChanged marks a synthetic buffer message recording a
	// page's agent-binding change (replayed as a ChatAgentChanged event).
	SenderAgentChanged = "agent_changed"
)

var (
	// ErrMessageNotFound is returned when a message ID doesn't exist in the buffer.
	ErrMessageNotFound = errors.New("message not found")

	// ErrNoSubscribers is returned when trying to send a message but no channel subscribers are connected.
	ErrNoSubscribers = errors.New("no channel subscribers connected")
)

// Message represents a chat message stored in the buffer.
type Message struct {
	ID         string
	Sender     string // "user" or "assistant"
	Content    string
	Timestamp  time.Time
	Page       string
	Sequence   int64
	SenderName string
	ReplyToID  string
	Reactions  []Reaction
	// Agent identity, set on assistant messages: the inventory id and display
	// name of the agent that produced the message. Empty for user messages.
	AgentID          string
	AgentDisplayName string
	// ToolCalls, Plan, and InjectedMemories record tool invocations, execution
	// plans, and the harness-injected pre-inference memory payload attached to
	// this message so late-joining or reconnecting subscribers see them on replay.
	ToolCalls        []ToolCallEvent
	Plan             []PlanEntry
	InjectedMemories *InjectedMemories
}

// Reaction represents an emoji reaction on a message.
type Reaction struct {
	Emoji   string
	Reactor string
}

// PermissionOption represents a single option in a permission request.
type PermissionOption struct {
	OptionID    string
	Label       string
	Description string
}

// PermissionRequestEvent represents a permission request sent to the browser.
type PermissionRequestEvent struct {
	Page        string
	RequestID   string
	Title       string
	Description string
	Options     []PermissionOption
}

// pendingPermissionEntry holds the response channel and original event for a pending permission request.
type pendingPermissionEntry struct {
	responseChan chan string
	event        *PermissionRequestEvent
}

// Event represents a chat event that can be streamed to subscribers.
type Event struct {
	Type              EventType
	Message           *Message
	Edit              *EditEvent
	Reaction          *ReactionEvent
	ToolCall          *ToolCallEvent
	PermissionRequest *PermissionRequestEvent
	Cleared           *ClearedEvent
	Plan              *PlanEvent
	TurnStatus        *TurnStatusEvent
	BackgroundTask    *BackgroundTaskEvent
	AgentChanged      *AgentChangedEvent
	InjectedMemories  *InjectedMemoriesEvent
}

// AgentChangedEvent represents a change of the page's bound agent. Emitted by
// the binding write and replayed on subscribe, so all participants and late
// joiners see who the page is talking to.
type AgentChangedEvent struct {
	Page             string
	AgentID          string
	AgentDisplayName string
	SwitchedBy       string
}

// EventType identifies the type of chat event.
type EventType int

const (
	EventTypeNewMessage EventType = iota
	EventTypeEdit
	EventTypeReaction
	EventTypeToolCall
	EventTypePermissionRequest
	EventTypeCleared
	EventTypePlan
	EventTypeTurnStatus
	EventTypeBackgroundTask
	// EventTypeAgentChanged signals the page's bound agent changed. Stored in
	// the ring buffer and replayed on subscribe so late joiners see the
	// switch in context.
	EventTypeAgentChanged
	EventTypeInjectedMemories
)

// EditEvent represents a message edit.
type EditEvent struct {
	MessageID  string
	NewContent string
	Timestamp  time.Time
	Streaming  bool // true for ACP streaming updates, false for user edits
}

// ToolCallEvent represents an agent tool invocation notification. Fields mirror
// the ACP (Agent Client Protocol) tool-call model.
type ToolCallEvent struct {
	MessageID    string
	ToolCallID   string
	Title        string
	Status       string // ACP status: "pending", "in_progress", "completed", "failed"
	Kind         string // ACP tool kind: read/edit/delete/move/search/execute/think/fetch/switch_mode/other
	Detail       string // concise live detail line (e.g. affected "path:line" or latest output)
	Arguments    string // JSON-encoded tool arguments when available
	Result       string // tool execution result/output when available
	ErrorMessage string // error detail when status is "failed"
}

// BackgroundTaskEvent represents a tool call that has been promoted to a
// background task because it has been running for an extended period.
// The server auto-promotes tool calls after 30 seconds of in_progress status.
type BackgroundTaskEvent struct {
	MessageID   string
	ToolCallID  string
	Title       string
	Status      string // "promoted", "working", "completed", "failed"
	Detail      string
	StartedAtMs int64
}

// PlanEntry is one item in an agent execution plan, mirroring an ACP plan entry.
type PlanEntry struct {
	Content  string
	Status   string // ACP plan status: "pending", "in_progress", "completed"
	Priority string // ACP plan priority: "high", "medium", "low"
}

// PlanEvent represents an agent execution-plan update notification.
type PlanEvent struct {
	MessageID string
	Entries   []PlanEntry
}

// InjectedMemoryChunk is one ranked wiki chunk that the pool harness inserted
// into the turn prompt as memory context before inference.
type InjectedMemoryChunk struct {
	Rank         int      `json:"rank"`
	Identifier   string   `json:"identifier"`
	Title        string   `json:"title"`
	Score        float64  `json:"score"`
	ChunkText    string   `json:"chunkText"`
	HeadingPath  []string `json:"headingPath,omitempty"`
	HeadingSlug  string   `json:"headingSlug,omitempty"`
	ChunkOrdinal int      `json:"chunkOrdinal,omitempty"`
	ChunkCount   int      `json:"chunkCount,omitempty"`
}

// InjectedMemories records the single pre-inference memory payload inserted
// into an interactive turn by the pool harness (or the zero-hit / error record
// when the pre-inference search returned no results or failed).
type InjectedMemories struct {
	Query      string                `json:"query"`
	Chunks     []InjectedMemoryChunk `json:"chunks"`
	IndexReady *bool                 `json:"indexReady,omitempty"`
	IsError    bool                  `json:"isError,omitempty"`
	Error      string                `json:"error,omitempty"`
}

// InjectedMemoriesEvent attaches a turn's harness-injected memory payload to
// its assistant message for live streaming and replay.
type InjectedMemoriesEvent struct {
	MessageID string
	Memories  InjectedMemories
}

// TurnStatusEvent reports whether an agent turn is actively in progress on a page.
type TurnStatusEvent struct {
	Page    string
	Active  bool
	Outcome string // optional terminal outcome when Active is false: "success", "cancelled", "error"
}

// ReactionEvent represents a reaction added to a message.
type ReactionEvent struct {
	MessageID string
	Emoji     string
	Reactor   string
}

// ClearedEvent represents a page chat clear.
type ClearedEvent struct {
	Page string
}

// pageBuffer stores messages for a single page.
type pageBuffer struct {
	messages       []*Message
	lastAccess     time.Time
	nextSequence   int64
	mu             sync.RWMutex
	eventListeners []chan Event
}

// Manager manages chat message buffers for all pages.
type Manager struct {
	buffers map[string]*pageBuffer
	mu      sync.RWMutex

	pageChannelSubscribers   map[string][]chan *Message // page → per-page MCP subscribers
	pageChannelSubscribersMu sync.RWMutex

	instanceRequests     map[string]time.Time // page → request timestamp
	instanceRequestChans []chan string        // pool daemon subscribers
	instanceMu           sync.RWMutex

	cancelFuncs   map[string][]chan struct{} // page → cancellation signal subscribers
	cancelFuncsMu sync.Mutex

	pendingPermissions   map[string]*pendingPermissionEntry // request_id → pending entry
	pendingPermissionsMu sync.Mutex

	effectiveAgentID          map[string]string // page → effective (attached) agent id
	effectiveAgentDisplayName map[string]string // page → effective agent display name
	effectiveMu               sync.RWMutex

	done chan struct{}
}

// NewManager creates a new chat buffer manager.
func NewManager() *Manager {
	m := &Manager{
		buffers:                make(map[string]*pageBuffer),
		pageChannelSubscribers: make(map[string][]chan *Message),
		instanceRequests:       make(map[string]time.Time),
		instanceRequestChans:   make([]chan string, 0),
		cancelFuncs:            make(map[string][]chan struct{}),
		pendingPermissions:     make(map[string]*pendingPermissionEntry),

		effectiveAgentID:          make(map[string]string),
		effectiveAgentDisplayName: make(map[string]string),

		done: make(chan struct{}),
	}

	// Start background goroutine to reclaim stale buffers
	go m.reclaimStaleBuffers()

	return m
}

// Close shuts down the Manager, stopping the background reclaim goroutine.
func (m *Manager) Close() {
	close(m.done)
}

// reclaimStaleBuffers periodically removes buffers that haven't been accessed recently.
// Buffers with active listeners are never reclaimed to avoid breaking existing subscriptions.
func (m *Manager) reclaimStaleBuffers() {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-m.done:
			return
		case now := <-ticker.C:
			m.reclaimOnce(now)
		}
	}
}

// reclaimOnce removes inactive page buffers and expired instance requests as of the given time.
// Called by the reclaimStaleBuffers goroutine on each tick.
func (m *Manager) reclaimOnce(now time.Time) {
	m.mu.Lock()
	for page, buf := range m.buffers {
		buf.mu.RLock()
		inactive := now.Sub(buf.lastAccess) > BufferInactivityTimeout
		hasActiveListeners := len(buf.eventListeners) > 0
		buf.mu.RUnlock()

		// Only reclaim inactive buffers that have no active subscribers
		if inactive && !hasActiveListeners {
			delete(m.buffers, page)
		}
	}
	m.mu.Unlock()

	// Clear stale instance requests (older than 2 minutes)
	m.instanceMu.Lock()
	for page, ts := range m.instanceRequests {
		if now.Sub(ts) > 2*time.Minute {
			delete(m.instanceRequests, page)
		}
	}
	m.instanceMu.Unlock()
}

// getOrCreateBuffer returns the buffer for a page, creating it if necessary.
func (m *Manager) getOrCreateBuffer(page string) *pageBuffer {
	m.mu.Lock()
	defer m.mu.Unlock()

	buf, exists := m.buffers[page]
	if !exists {
		buf = &pageBuffer{
			messages:       make([]*Message, 0, MaxMessagesPerPage),
			lastAccess:     time.Now(),
			nextSequence:   1,
			eventListeners: make([]chan Event, 0),
		}
		m.buffers[page] = buf
	}

	buf.mu.Lock()
	buf.lastAccess = time.Now()
	buf.mu.Unlock()

	return buf
}

// AddUserMessage adds a user message to the buffer and notifies subscribers.
// Returns ErrNoSubscribers if no page-level channel subscribers or pool daemon are connected;
// in that case the message is NOT stored and page subscribers are NOT notified.
func (m *Manager) AddUserMessage(page, content, senderName string) (string, error) {
	// Check for channel subscribers BEFORE writing to the buffer so that if
	// ErrNoSubscribers is returned, the message was never stored and page
	// subscribers were never notified.
	if !m.HasPageChannelSubscriber(page) && !m.HasInstanceRequestSubscribers() {
		return "", ErrNoSubscribers
	}

	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()

	messageID := uuid.New().String()
	sequence := buf.nextSequence
	buf.nextSequence++

	msg := &Message{
		ID:         messageID,
		Sender:     "user",
		Content:    content,
		Timestamp:  time.Now(),
		Page:       page,
		Sequence:   sequence,
		SenderName: senderName,
		Reactions:  make([]Reaction, 0),
	}

	buf.appendToRingBuffer(msg)

	// Capture a copy of the message before releasing the lock.
	// Sending copies prevents callers of EditMessage/AddReaction from racing
	// with consumers reading the message fields.
	msgCopy := *msg
	buf.unlockAndNotify(Event{
		Type:    EventTypeNewMessage,
		Message: &msgCopy,
	})

	// Publish to page-specific channel subscribers (wiki-cli mcp --page / ACP pool).
	m.pageChannelSubscribersMu.RLock()
	if subs, ok := m.pageChannelSubscribers[page]; ok {
		msgCopy2 := *msg
		for _, subscriber := range subs {
			select {
			case subscriber <- &msgCopy2:
			default:
				// Don't block if subscriber is slow
			}
		}
	}
	m.pageChannelSubscribersMu.RUnlock()

	return messageID, nil
}

// AddAssistantMessage adds an assistant message to the buffer and notifies page subscribers.
// agentID/agentDisplayName stamp the producing agent's inventory identity onto
// the buffered message (empty allowed for tests/legacy callers).
func (m *Manager) AddAssistantMessage(page, content, replyToID, agentID, agentDisplayName string) (string, error) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()

	messageID := uuid.New().String()
	sequence := buf.nextSequence
	buf.nextSequence++

	msg := &Message{
		ID:         messageID,
		Sender:     "assistant",
		Content:    content,
		Timestamp:  time.Now(),
		Page:       page,
		Sequence:   sequence,
		SenderName: "",
		ReplyToID:  replyToID,
		Reactions:  make([]Reaction, 0),

		AgentID:          agentID,
		AgentDisplayName: agentDisplayName,
	}

	buf.appendToRingBuffer(msg)

	// Capture a copy of the message before releasing the lock.
	// Sending copies prevents callers of EditMessage/AddReaction from racing
	// with consumers reading the message fields.
	msgCopy := *msg
	buf.unlockAndNotify(Event{
		Type:    EventTypeNewMessage,
		Message: &msgCopy,
	})

	return messageID, nil
}

// NotifyAgentChanged records and streams an agent-binding change for a page.
// Unlike the other Notify* events this one IS stored in the ring buffer and
// replayed on subscribe (as a synthetic message with Sender "agent_changed"),
// so late joiners see the switch in transcript context.
func (m *Manager) NotifyAgentChanged(page, agentID, agentDisplayName, switchedBy string) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()

	sequence := buf.nextSequence
	buf.nextSequence++

	synthetic := &Message{
		ID:        uuid.New().String(),
		Sender:    "agent_changed",
		Content:   agentID,
		Timestamp: time.Now(),
		Page:      page,
		Sequence:  sequence,
		Reactions: make([]Reaction, 0),

		AgentID:          agentID,
		AgentDisplayName: agentDisplayName,
		SenderName:       switchedBy,
	}
	buf.appendToRingBuffer(synthetic)

	buf.unlockAndNotify(Event{
		Type: EventTypeAgentChanged,
		AgentChanged: &AgentChangedEvent{
			Page:             page,
			AgentID:          agentID,
			AgentDisplayName: agentDisplayName,
			SwitchedBy:       switchedBy,
		},
	})
}

// EffectiveAgent reports the agent the pool actually has attached to the page
// (empty when none is attached). The pool reports attachment via
// NotifyAgentAttached; this is the EFFECTIVE agent, distinct from the desired
// per-page binding held in frontmatter.
func (m *Manager) EffectiveAgent(page string) (agentID, agentDisplayName string) {
	m.effectiveMu.RLock()
	defer m.effectiveMu.RUnlock()
	return m.effectiveAgentID[page], m.effectiveAgentDisplayName[page]
}

// NotifyAgentAttached records the pool's report of which agent is actually
// attached to a page. Called by the pool after a successful attach; an empty
// agentID clears the record (detach).
func (m *Manager) NotifyAgentAttached(page, agentID, agentDisplayName string) {
	m.effectiveMu.Lock()
	defer m.effectiveMu.Unlock()
	if m.effectiveAgentID == nil {
		m.effectiveAgentID = map[string]string{}
		m.effectiveAgentDisplayName = map[string]string{}
	}
	m.effectiveAgentID[page] = agentID
	m.effectiveAgentDisplayName[page] = agentDisplayName
}

// ClearPage clears the visible chat history for a page and notifies subscribers.
func (m *Manager) ClearPage(page string) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()
	buf.messages = make([]*Message, 0, MaxMessagesPerPage)
	buf.nextSequence = 1
	buf.lastAccess = time.Now()

	buf.unlockAndNotify(Event{
		Type: EventTypeCleared,
		Cleared: &ClearedEvent{
			Page: page,
		},
	})
}

// notifyEventListeners sends an event to all listeners without blocking.
func notifyEventListeners(listeners []chan Event, event Event) {
	for _, listener := range listeners {
		select {
		case listener <- event:
		default:
			// Don't block if listener is slow
		}
	}
}

// unlockAndNotify copies the event listeners, releases buf.mu, then notifies them.
// MUST be called while holding buf.mu (write lock).
func (buf *pageBuffer) unlockAndNotify(event Event) {
	listeners := make([]chan Event, len(buf.eventListeners))
	copy(listeners, buf.eventListeners)
	buf.mu.Unlock()
	notifyEventListeners(listeners, event)
}

// makeUnsubscribeFn returns a function that removes eventChan from buf.eventListeners and closes it.
func (buf *pageBuffer) makeUnsubscribeFn(eventChan chan Event) func() {
	return func() {
		buf.mu.Lock()
		defer buf.mu.Unlock()

		for i, listener := range buf.eventListeners {
			if listener == eventChan {
				buf.eventListeners = append(buf.eventListeners[:i], buf.eventListeners[i+1:]...)
				close(eventChan)
				break
			}
		}
	}
}

// appendToRingBuffer adds msg to the buffer, evicting the oldest message if full.
func (buf *pageBuffer) appendToRingBuffer(msg *Message) {
	buf.messages = append(buf.messages, msg)
	if len(buf.messages) > MaxMessagesPerPage {
		buf.messages[0] = nil           // Allow GC of evicted message
		buf.messages = buf.messages[1:] // Evict oldest
	}
}

// clone returns a deep copy of msg including its Reactions slice.
func (msg *Message) clone() *Message {
	msgCopy := *msg
	msgCopy.Reactions = make([]Reaction, len(msg.Reactions))
	copy(msgCopy.Reactions, msg.Reactions)
	if len(msg.ToolCalls) > 0 {
		msgCopy.ToolCalls = make([]ToolCallEvent, len(msg.ToolCalls))
		copy(msgCopy.ToolCalls, msg.ToolCalls)
	}
	if len(msg.Plan) > 0 {
		msgCopy.Plan = make([]PlanEntry, len(msg.Plan))
		copy(msgCopy.Plan, msg.Plan)
	}
	if msg.InjectedMemories != nil {
		msgCopy.InjectedMemories = cloneInjectedMemories(msg.InjectedMemories)
	}
	return &msgCopy
}

// cloneInjectedMemories returns a deep copy of src, including its Chunks slice,
// each chunk's HeadingPath slice, and any IndexReady pointer.
func cloneInjectedMemories(src *InjectedMemories) *InjectedMemories {
	if src == nil {
		return nil
	}
	cloned := *src
	if src.IndexReady != nil {
		v := *src.IndexReady
		cloned.IndexReady = &v
	}
	if src.Chunks != nil {
		cloned.Chunks = make([]InjectedMemoryChunk, len(src.Chunks))
		for i, ch := range src.Chunks {
			chCopy := ch
			if len(ch.HeadingPath) > 0 {
				chCopy.HeadingPath = append([]string(nil), ch.HeadingPath...)
			}
			cloned.Chunks[i] = chCopy
		}
	}
	return &cloned
}

// upsertMessageToolCall merges tc into msg.ToolCalls (preserving non-empty fields
// from earlier updates when partial ACP updates arrive).
func upsertMessageToolCall(msg *Message, tc ToolCallEvent) {
	for i := range msg.ToolCalls {
		if msg.ToolCalls[i].ToolCallID == tc.ToolCallID {
			existing := &msg.ToolCalls[i]
			if tc.Title != "" {
				existing.Title = tc.Title
			}
			if tc.Status != "" {
				existing.Status = tc.Status
			}
			if tc.Kind != "" {
				existing.Kind = tc.Kind
			}
			if tc.Detail != "" {
				existing.Detail = tc.Detail
			}
			if tc.Arguments != "" {
				existing.Arguments = tc.Arguments
			}
			if tc.Result != "" {
				existing.Result = tc.Result
			}
			if tc.ErrorMessage != "" {
				existing.ErrorMessage = tc.ErrorMessage
			}
			return
		}
	}
	msg.ToolCalls = append(msg.ToolCalls, tc)
}

// hasReaction reports whether msg already has the given emoji reaction from reactor.
func hasReaction(msg *Message, emoji, reactor string) bool {
	for _, r := range msg.Reactions {
		if r.Emoji == emoji && r.Reactor == reactor {
			return true
		}
	}
	return false
}

// EditMessage updates the content of an existing message.
// If streaming is true, the edit event carries a streaming flag so the frontend
// can suppress the "(edited)" indicator for ACP streaming updates.
func (m *Manager) EditMessage(messageID, newContent string, streaming bool) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Find the message across all buffers
	for _, buf := range m.buffers {
		buf.mu.Lock()
		for _, msg := range buf.messages {
			if msg.ID != messageID {
				continue
			}

			msg.Content = newContent
			buf.lastAccess = time.Now() // Update lastAccess to prevent premature reclamation

			buf.unlockAndNotify(Event{
				Type: EventTypeEdit,
				Edit: &EditEvent{
					MessageID:  messageID,
					NewContent: newContent,
					Timestamp:  time.Now(),
					Streaming:  streaming,
				},
			})
			return nil
		}
		buf.mu.Unlock()
	}

	return ErrMessageNotFound
}

// AddReaction adds a reaction to a message.
func (m *Manager) AddReaction(messageID, emoji, reactor string) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Find the message across all buffers
	for _, buf := range m.buffers {
		buf.mu.Lock()
		for _, msg := range buf.messages {
			if msg.ID != messageID {
				continue
			}

			if !hasReaction(msg, emoji, reactor) {
				msg.Reactions = append(msg.Reactions, Reaction{
					Emoji:   emoji,
					Reactor: reactor,
				})
			}

			buf.lastAccess = time.Now() // Update lastAccess to prevent premature reclamation

			buf.unlockAndNotify(Event{
				Type: EventTypeReaction,
				Reaction: &ReactionEvent{
					MessageID: messageID,
					Emoji:     emoji,
					Reactor:   reactor,
				},
			})
			return nil
		}
		buf.mu.Unlock()
	}

	return ErrMessageNotFound
}

// NotifyToolCall records the tool call on its parent message (for replay on
// reconnect/late-join) and broadcasts the notification to page subscribers.
func (m *Manager) NotifyToolCall(page string, toolCall ToolCallEvent) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()
	buf.lastAccess = time.Now()

	// Copy so the caller's value cannot be aliased by the streamed event.
	tc := toolCall
	if tc.MessageID != "" {
		for _, msg := range buf.messages {
			if msg.ID == tc.MessageID {
				upsertMessageToolCall(msg, tc)
				break
			}
		}
	}
	buf.unlockAndNotify(Event{
		Type:     EventTypeToolCall,
		ToolCall: &tc,
	})
}

// NotifyBackgroundTask sends a background-task notification to page subscribers.
// This is ephemeral — not stored in the buffer, only streamed to active subscribers.
func (m *Manager) NotifyBackgroundTask(page string, bgTask BackgroundTaskEvent) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()
	buf.lastAccess = time.Now()
	bt := bgTask
	buf.unlockAndNotify(Event{
		Type:           EventTypeBackgroundTask,
		BackgroundTask: &bt,
	})
}

// NotifyPlan records the execution plan on its parent message (for replay on
// reconnect/late-join) and broadcasts the update to page subscribers.
func (m *Manager) NotifyPlan(page string, plan PlanEvent) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()
	buf.lastAccess = time.Now()

	// Deep-copy so the caller cannot mutate the streamed event's entries after
	// the call (copying the struct alone would still share the Entries backing
	// array).
	p := plan
	p.Entries = append([]PlanEntry(nil), plan.Entries...)
	if p.MessageID != "" {
		for _, msg := range buf.messages {
			if msg.ID == p.MessageID {
				msg.Plan = append([]PlanEntry(nil), p.Entries...)
				break
			}
		}
	}
	buf.unlockAndNotify(Event{
		Type: EventTypePlan,
		Plan: &p,
	})
}

// NotifyInjectedMemories records the turn's harness-injected memory payload on
// its parent message (for replay on reconnect/late-join) and broadcasts the
// update to page subscribers.
func (m *Manager) NotifyInjectedMemories(page string, event InjectedMemoriesEvent) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()
	buf.lastAccess = time.Now()

	clonedMemories := cloneInjectedMemories(&event.Memories)
	memEvent := InjectedMemoriesEvent{
		MessageID: event.MessageID,
		Memories:  *clonedMemories,
	}
	if memEvent.MessageID != "" {
		for _, msg := range buf.messages {
			if msg.ID == memEvent.MessageID {
				msg.InjectedMemories = cloneInjectedMemories(&memEvent.Memories)
				break
			}
		}
	}
	buf.unlockAndNotify(Event{
		Type:             EventTypeInjectedMemories,
		InjectedMemories: &memEvent,
	})
}

// NotifyTurnStatus reports whether an agent turn is active on a page to its
// subscribers. Ephemeral — not stored in the buffer.
func (m *Manager) NotifyTurnStatus(page string, active bool) {
	m.NotifyTurnStatusWithOutcome(page, active, "")
}

// NotifyTurnStatusWithOutcome reports whether an agent turn is active on a page
// along with an optional terminal outcome ("success", "cancelled", "error") when
// active is false. Ephemeral — not stored in the buffer.
func (m *Manager) NotifyTurnStatusWithOutcome(page string, active bool, outcome string) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()
	buf.lastAccess = time.Now()

	buf.unlockAndNotify(Event{
		Type:       EventTypeTurnStatus,
		TurnStatus: &TurnStatusEvent{Page: page, Active: active, Outcome: outcome},
	})
}

// GetMessages returns all messages for a page.
func (m *Manager) GetMessages(page string) []*Message {
	buf := m.getOrCreateBuffer(page)
	buf.mu.RLock()
	defer buf.mu.RUnlock()

	// Return copies to prevent race conditions
	messages := make([]*Message, len(buf.messages))
	for i, msg := range buf.messages {
		messages[i] = msg.clone()
	}

	return messages
}

// SubscribeToPage subscribes to chat events for a specific page.
// Returns a channel that receives events and an unsubscribe function.
func (m *Manager) SubscribeToPage(page string) (<-chan Event, func()) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()
	defer buf.mu.Unlock()

	eventChan := make(chan Event, 100) // Buffer events
	buf.eventListeners = append(buf.eventListeners, eventChan)

	return eventChan, buf.makeUnsubscribeFn(eventChan)
}

// SubscribeToPageWithReplay atomically subscribes to a page and returns existing messages
// to prevent race conditions between GetMessages and SubscribeToPage.
// Returns existing messages, event channel, and unsubscribe function.
func (m *Manager) SubscribeToPageWithReplay(page string) ([]*Message, <-chan Event, func()) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()
	defer buf.mu.Unlock()

	// Create subscription
	eventChan := make(chan Event, 100) // Buffer events
	buf.eventListeners = append(buf.eventListeners, eventChan)

	// Copy existing messages under the same lock
	messages := make([]*Message, len(buf.messages))
	for i, msg := range buf.messages {
		messages[i] = msg.clone()
	}

	return messages, eventChan, buf.makeUnsubscribeFn(eventChan)
}

// GetMessageByID retrieves a message by its ID across all pages.
func (m *Manager) GetMessageByID(messageID string) (*Message, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, buf := range m.buffers {
		buf.mu.RLock()
		for _, msg := range buf.messages {
			if msg.ID == messageID {
				msgCopy := msg.clone()
				buf.mu.RUnlock()
				return msgCopy, nil
			}
		}
		buf.mu.RUnlock()
	}

	return nil, fmt.Errorf("message %s: %w", messageID, ErrMessageNotFound)
}

// SubscribeToPageChannel subscribes to user messages for a specific page only.
// Used by wiki-cli mcp --page to receive messages for a single page's Claude instance.
// Returns a channel that receives messages and an unsubscribe function.
func (m *Manager) SubscribeToPageChannel(page string) (<-chan *Message, func()) {
	m.pageChannelSubscribersMu.Lock()
	defer m.pageChannelSubscribersMu.Unlock()

	msgChan := make(chan *Message, 100)
	m.pageChannelSubscribers[page] = append(m.pageChannelSubscribers[page], msgChan)

	unsubscribe := func() {
		m.pageChannelSubscribersMu.Lock()
		defer m.pageChannelSubscribersMu.Unlock()

		subs := m.pageChannelSubscribers[page]
		for i, subscriber := range subs {
			if subscriber == msgChan {
				m.pageChannelSubscribers[page] = append(subs[:i], subs[i+1:]...)
				close(msgChan)
				break
			}
		}
		if len(m.pageChannelSubscribers[page]) == 0 {
			delete(m.pageChannelSubscribers, page)
		}
	}

	return msgChan, unsubscribe
}

// SubscribeToPageChannelWithReplay atomically subscribes to a page channel and returns
// existing messages, preventing the first message from being lost between spawn and subscribe.
func (m *Manager) SubscribeToPageChannelWithReplay(page string) ([]*Message, <-chan *Message, func()) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()

	// Create page channel subscription
	m.pageChannelSubscribersMu.Lock()
	msgChan := make(chan *Message, 100)
	m.pageChannelSubscribers[page] = append(m.pageChannelSubscribers[page], msgChan)
	m.pageChannelSubscribersMu.Unlock()

	// Copy existing messages under the buffer lock
	messages := make([]*Message, len(buf.messages))
	for i, msg := range buf.messages {
		messages[i] = msg.clone()
	}
	buf.mu.Unlock()

	unsubscribe := func() {
		m.pageChannelSubscribersMu.Lock()
		defer m.pageChannelSubscribersMu.Unlock()
		subs := m.pageChannelSubscribers[page]
		for i, subscriber := range subs {
			if subscriber == msgChan {
				m.pageChannelSubscribers[page] = append(subs[:i], subs[i+1:]...)
				close(msgChan)
				break
			}
		}
		if len(m.pageChannelSubscribers[page]) == 0 {
			delete(m.pageChannelSubscribers, page)
		}
	}

	return messages, msgChan, unsubscribe
}

// HasPageChannelSubscriber returns true if a per-page channel subscriber exists for the given page.
func (m *Manager) HasPageChannelSubscriber(page string) bool {
	m.pageChannelSubscribersMu.RLock()
	defer m.pageChannelSubscribersMu.RUnlock()
	return len(m.pageChannelSubscribers[page]) > 0
}

// RequestInstance records that a page needs a Claude instance and notifies pool daemon subscribers.
// Deduplicates: if the page already has a subscriber or was recently requested, this is a no-op.
func (m *Manager) RequestInstance(page string) {
	// Don't request if page already has a per-page subscriber
	if m.HasPageChannelSubscriber(page) {
		return
	}

	m.instanceMu.Lock()
	defer m.instanceMu.Unlock()

	// Deduplicate: don't re-request if already requested within the last 2 minutes
	if ts, ok := m.instanceRequests[page]; ok && time.Since(ts) < 2*time.Minute {
		return
	}

	m.instanceRequests[page] = time.Now()

	// Notify exactly one pool daemon subscriber to prevent duplicate spawns.
	// Try each subscriber in order; use the first one that accepts.
	for _, ch := range m.instanceRequestChans {
		select {
		case ch <- page:
			return
		default:
			// Subscriber is full, try next
		}
	}
}

// SubscribeToInstanceRequests subscribes to instance request notifications.
// Used by the wiki-cli pool daemon to know when to spawn Claude instances.
// Returns a channel that receives page names and an unsubscribe function.
func (m *Manager) SubscribeToInstanceRequests() (<-chan string, func()) {
	m.instanceMu.Lock()
	defer m.instanceMu.Unlock()

	ch := make(chan string, 100)
	m.instanceRequestChans = append(m.instanceRequestChans, ch)

	unsubscribe := func() {
		m.instanceMu.Lock()
		defer m.instanceMu.Unlock()

		for i, subscriber := range m.instanceRequestChans {
			if subscriber == ch {
				m.instanceRequestChans = append(m.instanceRequestChans[:i], m.instanceRequestChans[i+1:]...)
				close(ch)
				break
			}
		}
	}

	return ch, unsubscribe
}

// HasInstanceRequestSubscribers returns true if any pool daemon is subscribed to instance requests.
func (m *Manager) HasInstanceRequestSubscribers() bool {
	m.instanceMu.RLock()
	defer m.instanceMu.RUnlock()
	return len(m.instanceRequestChans) > 0
}

// CancelPage signals cancellation for an in-progress agent prompt on the given page.
// Returns true if any cancellation subscribers were notified.
func (m *Manager) CancelPage(page string) bool {
	m.cancelFuncsMu.Lock()
	defer m.cancelFuncsMu.Unlock()

	chans, ok := m.cancelFuncs[page]
	if !ok || len(chans) == 0 {
		return false
	}

	// Signal all subscribers, then remove them (one-shot)
	for _, ch := range chans {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	delete(m.cancelFuncs, page)
	return true
}

// SubscribeToCancellation returns a channel that receives a signal when CancelPage is called
// for the given page. The returned unsubscribe function removes the subscription.
func (m *Manager) SubscribeToCancellation(page string) (<-chan struct{}, func()) {
	m.cancelFuncsMu.Lock()
	defer m.cancelFuncsMu.Unlock()

	ch := make(chan struct{}, 1)
	m.cancelFuncs[page] = append(m.cancelFuncs[page], ch)

	unsubscribe := func() {
		m.cancelFuncsMu.Lock()
		defer m.cancelFuncsMu.Unlock()

		chans := m.cancelFuncs[page]
		for i, c := range chans {
			if c == ch {
				m.cancelFuncs[page] = append(chans[:i], chans[i+1:]...)
				break
			}
		}
		if len(m.cancelFuncs[page]) == 0 {
			delete(m.cancelFuncs, page)
		}
	}

	return ch, unsubscribe
}

// IsInstanceRequested returns true if a Claude instance has been requested for the given page
// within the last 2 minutes and has not yet connected (no page channel subscriber exists).
func (m *Manager) IsInstanceRequested(page string) bool {
	if m.HasPageChannelSubscriber(page) {
		return false
	}

	m.instanceMu.RLock()
	defer m.instanceMu.RUnlock()
	ts, ok := m.instanceRequests[page]
	return ok && time.Since(ts) < 2*time.Minute
}

// RequestPermission emits a permission request event to page subscribers and blocks
// until a response arrives via RespondToPermission or the context is cancelled.
// Returns the selected option ID, or empty string if cancelled.
func (m *Manager) RequestPermission(ctx context.Context, page, requestID, title, description string, options []PermissionOption) string {
	// Create a response channel and register the pending entry with the full event for replay
	event := &PermissionRequestEvent{
		Page:        page,
		RequestID:   requestID,
		Title:       title,
		Description: description,
		Options:     options,
	}
	entry := &pendingPermissionEntry{
		responseChan: make(chan string, 1),
		event:        event,
	}

	m.pendingPermissionsMu.Lock()
	m.pendingPermissions[requestID] = entry
	m.pendingPermissionsMu.Unlock()

	// Ensure cleanup on all exit paths
	defer func() {
		m.pendingPermissionsMu.Lock()
		delete(m.pendingPermissions, requestID)
		m.pendingPermissionsMu.Unlock()
	}()

	// Emit the permission request event to page subscribers
	m.EmitPermissionRequest(page, event)

	// Block until a response arrives or context is cancelled
	select {
	case selectedOptionID := <-entry.responseChan:
		return selectedOptionID
	case <-ctx.Done():
		return ""
	}
}

// EmitPermissionRequest sends a permission request event to all subscribers of the given page.
func (m *Manager) EmitPermissionRequest(page string, event *PermissionRequestEvent) {
	buf := m.getOrCreateBuffer(page)
	buf.mu.Lock()
	buf.lastAccess = time.Now()

	buf.unlockAndNotify(Event{
		Type:              EventTypePermissionRequest,
		PermissionRequest: event,
	})
}

// RespondToPermission delivers a permission response to the waiting RequestPermission call.
func (m *Manager) RespondToPermission(requestID, selectedOptionID string) {
	m.pendingPermissionsMu.Lock()
	entry, ok := m.pendingPermissions[requestID]
	m.pendingPermissionsMu.Unlock()

	if !ok {
		return
	}

	select {
	case entry.responseChan <- selectedOptionID:
	default:
		// Channel already has a response or was closed
	}
}

// GetPendingPermissionsForPage returns all pending permission request events for a given page.
// This allows late-joining subscribers to replay permission prompts they missed.
func (m *Manager) GetPendingPermissionsForPage(page string) []*PermissionRequestEvent {
	m.pendingPermissionsMu.Lock()
	defer m.pendingPermissionsMu.Unlock()

	var events []*PermissionRequestEvent
	for _, entry := range m.pendingPermissions {
		if entry.event.Page == page {
			events = append(events, entry.event)
		}
	}
	return events
}
