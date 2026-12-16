package agui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/brendanjerwin/simple_wiki/pkg/agui"
)

const (
	// MaxRoomMessages bounds the per-page in-memory AG-UI room scrollback.
	MaxRoomMessages = 200

	// DefaultRoomTTL evicts idle page rooms after 24 hours without activity.
	DefaultRoomTTL = 24 * time.Hour

	// CustomEventChatCleared is broadcast via AG-UI CUSTOM when a page thread is cleared.
	CustomEventChatCleared = "chat_cleared"

	// CustomEventAgentChanged is broadcast via AG-UI CUSTOM when a page switches agents.
	CustomEventAgentChanged = "agent_changed"

	// CustomEventInterruptResolved is broadcast via AG-UI CUSTOM when a pending interrupt is answered or cancelled.
	CustomEventInterruptResolved = "interrupt_resolved"

	roomSubscriberBufferSize = 128
	maxHandoffMessages       = 20
	maxHandoffRunes          = 8000
	cancelResumeTimeout      = 5 * time.Second
	toolStatusRunning        = "running"
	toolTypeFunction         = "function"
	errCodeOutboundFailed    = "OUTBOUND_ERROR"
	fieldTimestamp           = "timestamp"
	fieldToolCallID          = "toolCallId"
	fieldDelta               = "delta"
)

// ErrNoDirectAgent is returned when a page's bound/default agent has no direct
// AG-UI endpoint configured in the server registry.
var ErrNoDirectAgent = errors.New("agui room: no direct AG-UI agent configured")

// AgentEndpointResolver resolves direct AG-UI endpoints from the agent registry.
type AgentEndpointResolver interface {
	DefaultAgentID() string
	ResolveDirectAGUIEndpoint(id string) (endpoint, displayName, bearerToken string, ok bool)
}

// PageAgentBinder resolves the persisted per-page agent binding (agent.chat_agent).
type PageAgentBinder interface {
	BoundAgentID(page string) string
}

// OutboundRunner invokes an external or edge AG-UI 1.0 HTTP+SSE agent endpoint.
type OutboundRunner interface {
	Run(
		ctx context.Context,
		endpoint string,
		bearerToken string,
		input agui.RunAgentInput,
		onEvent func(agui.RawEvent) error,
	) (*RunOutcome, error)
	CheckHealth(ctx context.Context, endpoint, bearerToken string) error
}

// RoomStatus summarizes the current state of one wiki page's AG-UI chat room.
type RoomStatus struct {
	ThreadID              string `json:"threadId"`
	Connected             bool   `json:"connected"`
	Running               bool   `json:"running"`
	AgentID               string `json:"agentId,omitempty"`
	AgentDisplayName      string `json:"agentDisplayName,omitempty"`
	MessageCount          int    `json:"messageCount"`
	PendingInterruptCount int    `json:"pendingInterruptCount"`
	HealthError           string `json:"healthError,omitempty"`
}

// StartRunResult is returned by RoomHub when starting or resuming a run.
type StartRunResult struct {
	ThreadID           string `json:"threadId"`
	RunID              string `json:"runId"`
	MessageID          string `json:"messageId,omitempty"`
	AssistantMessageID string `json:"assistantMessageId,omitempty"`
	AlreadyResolved    bool   `json:"alreadyResolved,omitempty"`
}

// roomEnvelope carries an AG-UI event struct plus the originating runID (empty
// for room-level events such as user messages, clear, and agent switch).
type roomEnvelope struct {
	runID string
	event any
}

type storedRoomMessage struct {
	msg        agui.SnapshotMessage
	memories   *InjectedMemoriesPayload
	activities map[string]any
}

type pendingRoomInterrupt struct {
	interrupt        agui.Interrupt
	runID            string
	assistantMsgID   string
	agentID          string
	agentDisplayName string
	endpoint         string
	bearerToken      string
	isPool           bool
}

type roomSubscriber struct {
	ch    chan roomEnvelope
	runID string // non-empty filters to a single run's events
}

type pageRoom struct {
	mu                  sync.Mutex
	page                string
	messages            []*storedRoomMessage
	lastAccess          time.Time
	lastAgentID         string
	sentContinuityNotes bool
	lastStateSnapshot   map[string]any

	activeRunID       string
	runTail           chan struct{}
	runCancels        map[string]context.CancelFunc
	poolCancelFlags   map[string]*atomic.Bool
	pendingInterrupts map[string]*pendingRoomInterrupt
	pendingOrder      []string

	nextSubID   uint64
	subscribers map[uint64]*roomSubscriber
}

// RoomHub is simple_wiki's AG-UI-native multiplayer chat room coordinator.
// Each wiki page maps to one AG-UI threadId with bounded scrollback replay,
// multi-tab live fan-out, in-process harness memory injection, and atomic
// first-answer-wins interrupt resolution.
type RoomHub struct {
	mu       sync.RWMutex
	rooms    map[string]*pageRoom
	ttl      time.Duration
	nowFn    func() time.Time
	resolver AgentEndpointResolver
	binder   PageAgentBinder
	runner   OutboundRunner
	harness  *TurnHarness
	pool     PoolChatBridge
}

// NewRoomHub constructs a RoomHub wired to an agent endpoint resolver, optional
// per-page binder, outbound AG-UI client, and pre-inference turn harness.
func NewRoomHub(
	resolver AgentEndpointResolver,
	binder PageAgentBinder,
	runner OutboundRunner,
	harness *TurnHarness,
) *RoomHub {
	if runner == nil {
		runner = NewOutboundClient(nil)
	}
	if harness == nil {
		harness = NewTurnHarness(nil, nil, nil)
	}
	return &RoomHub{
		rooms:    make(map[string]*pageRoom),
		ttl:      DefaultRoomTTL,
		nowFn:    time.Now,
		resolver: resolver,
		binder:   binder,
		runner:   runner,
		harness:  harness,
	}
}

// CanRouteThread reports whether page resolves to a direct AG-UI endpoint or has
// pending room interrupts awaiting resume.
func (h *RoomHub) CanRouteThread(page string, resume []agui.ResumeEntry) bool {
	if len(resume) > 0 && h.hasMatchingPendingInterrupt(page, resume) {
		return true
	}
	_, ok := h.resolveAgentForPage(page)
	return ok
}

type resolvedRoomAgent struct {
	agentID     string
	endpoint    string
	displayName string
	bearerToken string
	isPool      bool
}

func (h *RoomHub) hasMatchingPendingInterrupt(page string, resume []agui.ResumeEntry) bool {
	h.mu.RLock()
	room, exists := h.rooms[page]
	h.mu.RUnlock()
	if !exists {
		return false
	}
	room.mu.Lock()
	defer room.mu.Unlock()
	for _, entry := range resume {
		if _, ok := room.pendingInterrupts[entry.InterruptID]; ok {
			return true
		}
	}
	return false
}

func (h *RoomHub) resolveAgentForPage(page string) (resolvedRoomAgent, bool) {
	var boundID string
	if h.binder != nil {
		boundID = strings.TrimSpace(h.binder.BoundAgentID(page))
	}
	agentID := boundID
	if agentID == "" && h.resolver != nil {
		agentID = h.resolver.DefaultAgentID()
	}
	if h.resolver != nil && agentID != "" {
		if endpoint, displayName, bearerToken, ok := h.resolver.ResolveDirectAGUIEndpoint(agentID); ok {
			return resolvedRoomAgent{
				agentID:     agentID,
				endpoint:    endpoint,
				displayName: displayName,
				bearerToken: bearerToken,
			}, true
		}
	}
	return h.resolvePoolOrFallbackDirectAgent(page, boundID, agentID)
}

func (h *RoomHub) getOrCreateRoom(page string) *pageRoom {
	now := h.nowFn()
	h.mu.Lock()
	defer h.mu.Unlock()

	h.evictExpiredLocked(now)

	room, exists := h.rooms[page]
	if !exists {
		room = &pageRoom{
			page:              page,
			messages:          make([]*storedRoomMessage, 0, 16),
			lastAccess:        now,
			runCancels:        make(map[string]context.CancelFunc),
			poolCancelFlags:   make(map[string]*atomic.Bool),
			pendingInterrupts: make(map[string]*pendingRoomInterrupt),
			subscribers:       make(map[uint64]*roomSubscriber),
		}
		h.rooms[page] = room
	}
	return room
}

func (h *RoomHub) evictExpiredLocked(now time.Time) {
	if h.ttl <= 0 {
		return
	}
	for page, room := range h.rooms {
		room.mu.Lock()
		expired := len(room.subscribers) == 0 &&
			room.activeRunID == "" &&
			len(room.pendingInterrupts) == 0 &&
			now.Sub(room.lastAccess) > h.ttl
		room.mu.Unlock()
		if expired {
			delete(h.rooms, page)
		}
	}
}

// Subscribe attaches a persistent multiplayer listener to page and atomically
// returns the initial AG-UI replay snapshot events plus a live event channel and
// an unsubscribe function.
func (h *RoomHub) Subscribe(page string) (snapshot []any, live <-chan any, unsubscribe func()) {
	room := h.getOrCreateRoom(page)

	room.mu.Lock()
	room.lastAccess = h.nowFn()
	snapshot = h.buildReplaySnapshotLocked(room)
	subID := room.nextSubID
	room.nextSubID++
	envCh := make(chan roomEnvelope, roomSubscriberBufferSize)
	room.subscribers[subID] = &roomSubscriber{ch: envCh}
	room.mu.Unlock()

	out := make(chan any, roomSubscriberBufferSize)
	done := make(chan struct{})
	go func() {
		defer close(out)
		for {
			select {
			case <-done:
				return
			case env, ok := <-envCh:
				if !ok {
					return
				}
				select {
				case out <- env.event:
				case <-done:
					return
				}
			}
		}
	}()

	var once sync.Once
	unsubscribe = func() {
		once.Do(func() {
			close(done)
			room.mu.Lock()
			if sub, ok := room.subscribers[subID]; ok {
				delete(room.subscribers, subID)
				close(sub.ch)
			}
			room.mu.Unlock()
		})
	}
	return snapshot, out, unsubscribe
}

func (h *RoomHub) buildReplaySnapshotLocked(room *pageRoom) []any {
	events := make([]any, 0, len(room.messages)+4)
	snapMsgs := make([]agui.SnapshotMessage, 0, len(room.messages))
	for _, entry := range room.messages {
		snapMsgs = append(snapMsgs, cloneSnapshotMessage(entry.msg))
	}
	events = append(events, agui.MessagesSnapshotEvent{
		Type:     agui.EventTypeMessagesSnapshot,
		Messages: snapMsgs,
	})

	for _, entry := range room.messages {
		if entry.memories != nil {
			events = append(events, agui.ActivitySnapshotEvent{
				Type:         agui.EventTypeActivitySnapshot,
				MessageID:    entry.msg.ID,
				ActivityType: activityTypeMemories,
				Content:      entry.memories.ToActivityContent(),
				Replace:      true,
			})
		}
		if len(entry.activities) > 0 {
			keys := make([]string, 0, len(entry.activities))
			for k := range entry.activities {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, actType := range keys {
				events = append(events, agui.ActivitySnapshotEvent{
					Type:         agui.EventTypeActivitySnapshot,
					MessageID:    entry.msg.ID,
					ActivityType: actType,
					Content:      entry.activities[actType],
					Replace:      true,
				})
			}
		}
	}

	stateSnap := room.lastStateSnapshot
	if len(stateSnap) == 0 && h.harness != nil {
		stateSnap = h.harness.ReadStateSnapshot(room.page)
	}
	if len(stateSnap) > 0 {
		events = append(events, agui.StateSnapshotEvent{
			Type:     agui.EventTypeStateSnapshot,
			Snapshot: stateSnap,
		})
	}

	if room.activeRunID != "" {
		events = append(events, agui.RunStartedEvent{
			Type:     agui.EventTypeRunStarted,
			ThreadID: room.page,
			RunID:    room.activeRunID,
		})
	}

	if len(room.pendingInterrupts) > 0 {
		interrupts := collectPendingInterruptsLocked(room)
		lastRunID := ""
		if first, ok := room.pendingInterrupts[room.pendingOrder[0]]; ok {
			lastRunID = first.runID
		}
		events = append(events, agui.RunFinishedEvent{
			Type:       agui.EventTypeRunFinished,
			ThreadID:   room.page,
			RunID:      lastRunID,
			Status:     agui.RunStatusInterrupt,
			Interrupts: interrupts,
		})
	}

	return events
}

func collectPendingInterruptsLocked(room *pageRoom) []agui.Interrupt {
	out := make([]agui.Interrupt, 0, len(room.pendingOrder))
	for _, id := range room.pendingOrder {
		if p, ok := room.pendingInterrupts[id]; ok {
			out = append(out, p.interrupt)
		}
	}
	return out
}

type runSubscribeHook func(room *pageRoom, runID string, cancelRun context.CancelFunc)

// StartAsyncRun launches a user turn or interrupt resume in the background
// (detaching HTTP cancellation while preserving caller identity values for
// in-process SemanticSearch). Designed for multiplayer browsers listening on
// GET /api/agui/threads/{page}/events.
func (h *RoomHub) StartAsyncRun(ctx context.Context, input agui.RunAgentInput, senderName string) (*StartRunResult, error) {
	runCtx := context.WithoutCancel(ctx)
	return h.launchRun(runCtx, input, senderName, nil)
}

// StartStreamingRun launches a user turn or interrupt resume and returns a
// live channel of AG-UI events scoped exclusively to that run until
// RUN_FINISHED or RUN_ERROR. Designed for single-run POST /api/agui/run
// callers (Dojo / external AG-UI clients).
func (h *RoomHub) StartStreamingRun(
	ctx context.Context,
	input agui.RunAgentInput,
	senderName string,
) (*StartRunResult, <-chan any, func(), error) {
	var streamCh <-chan any
	var unsub func()
	hook := func(room *pageRoom, runID string, cancelRun context.CancelFunc) {
		streamCh, unsub = subscribeRunLocked(room, runID, cancelRun)
	}
	res, err := h.launchRun(ctx, input, senderName, hook)
	if err != nil {
		return nil, nil, nil, err
	}
	return res, streamCh, unsub, nil
}

func (h *RoomHub) launchRun(
	ctx context.Context,
	input agui.RunAgentInput,
	senderName string,
	onSubscribe runSubscribeHook,
) (*StartRunResult, error) {
	page := strings.TrimSpace(input.ThreadID)
	if page == "" {
		return nil, errors.New("agui room: threadId is required")
	}

	runID := strings.TrimSpace(input.RunID)
	if runID == "" {
		runID = uuid.NewString()
	}

	if len(input.Resume) > 0 {
		return h.launchResumeRun(ctx, page, runID, input.Resume, onSubscribe)
	}

	userMsg := extractLastUserMessage(input.Messages)
	if strings.TrimSpace(userMsg.Content) == "" && len(userMsg.BinaryParts()) == 0 {
		return nil, errors.New("agui room: user message or resume entry is required")
	}

	resolved, ok := h.resolveAgentForPage(page)
	if !ok {
		return nil, ErrNoDirectAgent
	}

	if senderName == "" {
		senderName = userMsg.Name
	}

	room := h.getOrCreateRoom(page)
	return h.enqueueAndStartTurn(ctx, room, page, runID, userMsg, senderName, resolved, onSubscribe), nil
}

func (h *RoomHub) enqueueAndStartTurn(
	ctx context.Context,
	room *pageRoom,
	page string,
	runID string,
	userMsg agui.Message,
	senderName string,
	resolved resolvedRoomAgent,
	onSubscribe runSubscribeHook,
) *StartRunResult {
	userMsgID := strings.TrimSpace(userMsg.ID)
	if userMsgID == "" {
		userMsgID = uuid.NewString()
	}
	assistantMsgID := uuid.NewString()

	baseCtx := ctx
	var poolCancelSent *atomic.Bool
	if resolved.isPool {
		// Keep pool turns alive across permission interrupts even after a
		// single-run SSE POST /api/agui/run finishes on RUN_FINISHED(interrupt),
		// so a subsequent resume POST can unblock the waiting pool permission.
		baseCtx = context.WithoutCancel(ctx)
		poolCancelSent = &atomic.Bool{}
	}
	runCtx, cancelRun := context.WithCancel(baseCtx)
	myDone := make(chan struct{})

	room.mu.Lock()
	room.lastAccess = h.nowFn()
	prevTail := room.runTail
	room.runTail = myDone
	room.runCancels[runID] = cancelRun
	if poolCancelSent != nil {
		room.poolCancelFlags[runID] = poolCancelSent
	}
	if onSubscribe != nil {
		onSubscribe(room, runID, cancelRun)
	}
	h.recordAndBroadcastUserMessageLocked(room, userMsgID, senderName, userMsg.Content)
	room.mu.Unlock()

	params := turnExecutionParams{
		room:             room,
		page:             page,
		runID:            runID,
		userMsgID:        userMsgID,
		userMsg:          userMsg,
		senderName:       senderName,
		assistantMsgID:   assistantMsgID,
		agentID:          resolved.agentID,
		agentDisplayName: resolved.displayName,
		endpoint:         resolved.endpoint,
		bearerToken:      resolved.bearerToken,
		isPool:           resolved.isPool,
		poolCancelSent:   poolCancelSent,
		prevTail:         prevTail,
		myDone:           myDone,
		cancelRun:        cancelRun,
	}
	go h.executeTurn(runCtx, params)

	return &StartRunResult{
		ThreadID:           page,
		RunID:              runID,
		MessageID:          userMsgID,
		AssistantMessageID: assistantMsgID,
	}
}

func (h *RoomHub) recordAndBroadcastUserMessageLocked(room *pageRoom, msgID, senderName, content string) {
	nowMs := h.nowFn().UnixMilli()
	appendRoomMessageLocked(room, &storedRoomMessage{
		msg: agui.SnapshotMessage{
			ID:        msgID,
			Role:      agui.RoleUser,
			Content:   content,
			Name:      senderName,
			Timestamp: nowMs,
		},
	})
	broadcastLocked(room,
		roomEnvelope{
			event: agui.TextMessageStartEvent{
				Type:      agui.EventTypeTextMessageStart,
				MessageID: msgID,
				Role:      agui.RoleUser,
				Name:      senderName,
				Timestamp: nowMs,
			},
		},
		roomEnvelope{
			event: agui.TextMessageContentEvent{
				Type:      agui.EventTypeTextMessageContent,
				MessageID: msgID,
				Delta:     content,
				Timestamp: nowMs,
			},
		},
		roomEnvelope{
			event: agui.TextMessageEndEvent{
				Type:      agui.EventTypeTextMessageEnd,
				MessageID: msgID,
				Timestamp: nowMs,
			},
		},
	)
}

func (h *RoomHub) launchResumeRun(
	ctx context.Context,
	page, runID string,
	resume []agui.ResumeEntry,
	onSubscribe runSubscribeHook,
) (*StartRunResult, error) {
	room := h.getOrCreateRoom(page)
	runCtx, cancelRun := context.WithCancel(ctx)
	myDone := make(chan struct{})

	room.mu.Lock()
	room.lastAccess = h.nowFn()

	matched, matchedEntries := claimPendingInterruptsLocked(room, resume)
	if matched == nil {
		room.mu.Unlock()
		cancelRun()
		close(myDone)
		return &StartRunResult{
			ThreadID:        page,
			RunID:           runID,
			AlreadyResolved: true,
		}, nil
	}

	if matched.isPool {
		cancelRun()
		close(myDone)
		return h.resumePoolInterruptLocked(room, page, matched, matchedEntries, onSubscribe)
	}

	prevTail := room.runTail
	room.runTail = myDone
	room.runCancels[runID] = cancelRun
	if onSubscribe != nil {
		onSubscribe(room, runID, cancelRun)
	}

	nowMs := h.nowFn().UnixMilli()
	for _, entry := range matchedEntries {
		broadcastLocked(room, roomEnvelope{
			event: agui.CustomEvent{
				Type: agui.EventTypeCustom,
				Name: CustomEventInterruptResolved,
				Value: map[string]any{
					"interruptId": entry.InterruptID,
					"threadId":    page,
				},
				Timestamp: nowMs,
			},
		})
	}
	room.mu.Unlock()

	params := resumeExecutionParams{
		room:             room,
		page:             page,
		runID:            runID,
		assistantMsgID:   matched.assistantMsgID,
		agentID:          matched.agentID,
		agentDisplayName: matched.agentDisplayName,
		endpoint:         matched.endpoint,
		bearerToken:      matched.bearerToken,
		resumeEntries:    matchedEntries,
		prevTail:         prevTail,
		myDone:           myDone,
		cancelRun:        cancelRun,
	}
	go h.executeResume(runCtx, params)

	return &StartRunResult{
		ThreadID:           page,
		RunID:              runID,
		AssistantMessageID: matched.assistantMsgID,
	}, nil
}

func claimPendingInterruptsLocked(room *pageRoom, resume []agui.ResumeEntry) (*pendingRoomInterrupt, []agui.ResumeEntry) {
	var matched *pendingRoomInterrupt
	matchedEntries := make([]agui.ResumeEntry, 0, len(resume))
	for _, entry := range resume {
		p, exists := room.pendingInterrupts[entry.InterruptID]
		if !exists {
			continue
		}
		if matched == nil {
			matched = p
		}
		delete(room.pendingInterrupts, entry.InterruptID)
		room.pendingOrder = removeString(room.pendingOrder, entry.InterruptID)
		matchedEntries = append(matchedEntries, entry)
	}
	return matched, matchedEntries
}

func subscribeRunLocked(room *pageRoom, runID string, cancelRun context.CancelFunc) (<-chan any, func()) {
	subID := room.nextSubID
	room.nextSubID++
	envCh := make(chan roomEnvelope, roomSubscriberBufferSize)
	room.subscribers[subID] = &roomSubscriber{ch: envCh, runID: runID}

	out := make(chan any, roomSubscriberBufferSize)
	done := make(chan struct{})
	var endedOnInterrupt atomic.Bool
	go func() {
		defer close(out)
		for {
			select {
			case <-done:
				return
			case env, ok := <-envCh:
				if !ok {
					return
				}
				if rf, isRF := env.event.(agui.RunFinishedEvent); isRF && rf.Status == agui.RunStatusInterrupt {
					endedOnInterrupt.Store(true)
				}
				select {
				case out <- env.event:
				case <-done:
					return
				}
				if isTerminalRunEvent(env.event) {
					return
				}
			}
		}
	}()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			close(done)
			room.mu.Lock()
			if sub, ok := room.subscribers[subID]; ok {
				delete(room.subscribers, subID)
				close(sub.ch)
			}
			room.mu.Unlock()
			if cancelRun != nil && !endedOnInterrupt.Load() {
				cancelRun()
			}
		})
	}
	return out, unsub
}

func isTerminalRunEvent(evt any) bool {
	switch evt.(type) {
	case agui.RunFinishedEvent, agui.RunErrorEvent:
		return true
	default:
		return false
	}
}

type turnExecutionParams struct {
	room             *pageRoom
	page             string
	runID            string
	userMsgID        string
	userMsg          agui.Message
	senderName       string
	assistantMsgID   string
	agentID          string
	agentDisplayName string
	endpoint         string
	bearerToken      string
	isPool           bool
	poolCancelSent   *atomic.Bool
	prevTail         chan struct{}
	myDone           chan struct{}
	cancelRun        context.CancelFunc
}

func (h *RoomHub) executeTurn(runCtx context.Context, p turnExecutionParams) {
	defer h.finishRoomRun(p.room, p.runID, p.cancelRun, p.myDone)

	if !waitForPreviousRun(runCtx, p.prevTail) {
		h.emitCancelledRun(p.room, p.page, p.runID)
		return
	}

	needContinuity, handoff := h.beginTurnLockedAndBroadcast(p)
	if p.isPool {
		h.executePoolTurn(runCtx, p)
		return
	}
	memories := h.harness.SearchMemories(runCtx, p.userMsg.Content)
	continuityNotes := ""
	if needContinuity {
		continuityNotes = h.harness.ReadContinuityNotes(p.page)
	}

	h.recordAssistantPlaceholderAndMemories(p, memories)

	outboundMsg := h.buildOutboundUserMessage(p.userMsgID, p.senderName, p.userMsg)
	runInput := agui.RunAgentInput{
		ThreadID: p.page,
		RunID:    p.runID,
		Messages: []agui.Message{outboundMsg},
		Context:  h.harness.BuildContextItems(p.page, continuityNotes, handoff, memories),
	}

	h.streamOutboundToRoom(runCtx, outboundStreamTarget{
		room:             p.room,
		page:             p.page,
		runID:            p.runID,
		assistantMsgID:   p.assistantMsgID,
		replyToID:        p.userMsgID,
		agentID:          p.agentID,
		agentDisplayName: p.agentDisplayName,
		endpoint:         p.endpoint,
		bearerToken:      p.bearerToken,
		input:            runInput,
	})
}

func (h *RoomHub) finishRoomRun(room *pageRoom, runID string, cancelRun context.CancelFunc, done chan struct{}) {
	room.mu.Lock()
	if room.activeRunID == runID {
		room.activeRunID = ""
	}
	delete(room.runCancels, runID)
	delete(room.poolCancelFlags, runID)
	room.lastAccess = h.nowFn()
	room.mu.Unlock()
	cancelRun()
	close(done)
}

func (h *RoomHub) beginTurnLockedAndBroadcast(p turnExecutionParams) (bool, string) {
	p.room.mu.Lock()
	defer p.room.mu.Unlock()

	p.room.activeRunID = p.runID
	needContinuity := !p.room.sentContinuityNotes
	handoff := ""
	if p.room.lastAgentID != "" && p.room.lastAgentID != p.agentID {
		handoff = formatHandoffTranscriptLocked(p.room, p.userMsgID)
		needContinuity = true
	}
	p.room.lastAgentID = p.agentID
	p.room.sentContinuityNotes = true
	broadcastLocked(p.room, roomEnvelope{
		runID: p.runID,
		event: agui.RunStartedEvent{
			Type:      agui.EventTypeRunStarted,
			ThreadID:  p.page,
			RunID:     p.runID,
			Timestamp: h.nowFn().UnixMilli(),
		},
	})
	return needContinuity, handoff
}

func (h *RoomHub) recordAssistantPlaceholderAndMemories(p turnExecutionParams, memories *InjectedMemoriesPayload) {
	nowMs := h.nowFn().UnixMilli()
	assistantEntry := &storedRoomMessage{
		msg: agui.SnapshotMessage{
			ID:               p.assistantMsgID,
			Role:             agui.RoleAssistant,
			AgentID:          p.agentID,
			AgentDisplayName: p.agentDisplayName,
			ReplyToID:        p.userMsgID,
			Timestamp:        nowMs,
		},
		memories: memories,
	}

	p.room.mu.Lock()
	appendRoomMessageLocked(p.room, assistantEntry)
	if memories != nil {
		broadcastLocked(p.room, roomEnvelope{
			runID: p.runID,
			event: agui.ActivitySnapshotEvent{
				Type:         agui.EventTypeActivitySnapshot,
				MessageID:    p.assistantMsgID,
				ActivityType: activityTypeMemories,
				Content:      memories.ToActivityContent(),
				Replace:      true,
				Timestamp:    nowMs,
			},
		})
	}
	p.room.mu.Unlock()
}

type resumeExecutionParams struct {
	room             *pageRoom
	page             string
	runID            string
	assistantMsgID   string
	agentID          string
	agentDisplayName string
	endpoint         string
	bearerToken      string
	resumeEntries    []agui.ResumeEntry
	prevTail         chan struct{}
	myDone           chan struct{}
	cancelRun        context.CancelFunc
}

func (h *RoomHub) executeResume(runCtx context.Context, p resumeExecutionParams) {
	defer func() {
		p.room.mu.Lock()
		if p.room.activeRunID == p.runID {
			p.room.activeRunID = ""
		}
		delete(p.room.runCancels, p.runID)
		p.room.lastAccess = h.nowFn()
		p.room.mu.Unlock()
		p.cancelRun()
		close(p.myDone)
	}()

	if !waitForPreviousRun(runCtx, p.prevTail) {
		h.emitCancelledRun(p.room, p.page, p.runID)
		return
	}

	p.room.mu.Lock()
	p.room.activeRunID = p.runID
	broadcastLocked(p.room, roomEnvelope{
		runID: p.runID,
		event: agui.RunStartedEvent{
			Type:      agui.EventTypeRunStarted,
			ThreadID:  p.page,
			RunID:     p.runID,
			Timestamp: h.nowFn().UnixMilli(),
		},
	})
	p.room.mu.Unlock()

	runInput := agui.RunAgentInput{
		ThreadID: p.page,
		RunID:    p.runID,
		Resume:   p.resumeEntries,
	}

	h.streamOutboundToRoom(runCtx, outboundStreamTarget{
		room:             p.room,
		page:             p.page,
		runID:            p.runID,
		assistantMsgID:   p.assistantMsgID,
		agentID:          p.agentID,
		agentDisplayName: p.agentDisplayName,
		endpoint:         p.endpoint,
		bearerToken:      p.bearerToken,
		input:            runInput,
	})
}

func (h *RoomHub) buildOutboundUserMessage(msgID, senderName string, incoming agui.Message) agui.Message {
	promptText := incoming.Content
	if senderName != "" && promptText != "" && !strings.HasPrefix(promptText, "[") {
		promptText = fmt.Sprintf("[%s]: %s", senderName, promptText)
	}
	if len(incoming.BinaryParts()) > 0 {
		parts := make([]agui.ContentPart, 0, len(incoming.ContentParts))
		textReplaced := false
		for _, part := range incoming.ContentParts {
			if part.Type == agui.ContentPartTypeText && !textReplaced {
				part.Text = promptText
				textReplaced = true
			}
			parts = append(parts, part)
		}
		if !textReplaced && promptText != "" {
			parts = append([]agui.ContentPart{{Type: agui.ContentPartTypeText, Text: promptText}}, parts...)
		}
		return agui.Message{
			ID:           msgID,
			Role:         agui.RoleUser,
			Content:      promptText,
			ContentParts: parts,
			Name:         senderName,
		}
	}
	return h.harness.BuildUserMessage(msgID, senderName, promptText)
}

type outboundStreamTarget struct {
	room             *pageRoom
	page             string
	runID            string
	assistantMsgID   string
	replyToID        string
	agentID          string
	agentDisplayName string
	endpoint         string
	bearerToken      string
	input            agui.RunAgentInput
}

type outboundRelayState struct {
	textOpen         bool
	reasoningOpen    bool
	reasoningMsgOpen bool
}

func (h *RoomHub) streamOutboundToRoom(runCtx context.Context, target outboundStreamTarget) {
	relay := &outboundRelayState{}
	outcome, err := h.runner.Run(runCtx, target.endpoint, target.bearerToken, target.input, func(evt agui.RawEvent) error {
		h.relayOutboundEvent(target, relay, evt)
		return nil
	})

	h.closeOpenRelayBlocks(target, relay)

	if err != nil {
		if errors.Is(err, context.Canceled) || runCtx.Err() != nil {
			h.emitCancelledRun(target.room, target.page, target.runID)
			return
		}
		errCode := errCodeOutboundFailed
		errMsg := err.Error()
		var runErr *RunError
		if errors.As(err, &runErr) {
			if runErr.Code != "" {
				errCode = runErr.Code
			}
			errMsg = runErr.Message
		}
		target.room.mu.Lock()
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.RunErrorEvent{
				Type:      agui.EventTypeRunError,
				Message:   errMsg,
				Code:      errCode,
				Timestamp: h.nowFn().UnixMilli(),
			},
		})
		target.room.mu.Unlock()
		return
	}

	h.finalizeOutboundOutcome(target, outcome)
}

func (h *RoomHub) finalizeOutboundOutcome(target outboundStreamTarget, outcome *RunOutcome) {
	status := agui.RunStatusSuccess
	var interrupts []agui.Interrupt
	if outcome != nil {
		if outcome.Status != "" {
			status = outcome.Status
		}
		interrupts = outcome.Interrupts
	}

	nowMs := h.nowFn().UnixMilli()
	target.room.mu.Lock()
	if status == agui.RunStatusInterrupt && len(interrupts) > 0 {
		for _, intr := range interrupts {
			if intr.ID == "" {
				continue
			}
			if _, dup := target.room.pendingInterrupts[intr.ID]; !dup {
				target.room.pendingOrder = append(target.room.pendingOrder, intr.ID)
			}
			target.room.pendingInterrupts[intr.ID] = &pendingRoomInterrupt{
				interrupt:        intr,
				runID:            target.runID,
				assistantMsgID:   target.assistantMsgID,
				agentID:          target.agentID,
				agentDisplayName: target.agentDisplayName,
				endpoint:         target.endpoint,
				bearerToken:      target.bearerToken,
			}
		}
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.RunFinishedEvent{
			Type:       agui.EventTypeRunFinished,
			ThreadID:   target.page,
			RunID:      target.runID,
			Status:     status,
			Interrupts: interrupts,
			Timestamp:  nowMs,
		},
	})
	target.room.mu.Unlock()
}

func (h *RoomHub) closeOpenRelayBlocks(target outboundStreamTarget, relay *outboundRelayState) {
	nowMs := h.nowFn().UnixMilli()
	target.room.mu.Lock()
	defer target.room.mu.Unlock()

	if relay.reasoningMsgOpen {
		relay.reasoningMsgOpen = false
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningMessageEndEvent{
				Type:      agui.EventTypeReasoningMessageEnd,
				MessageID: target.assistantMsgID,
				Timestamp: nowMs,
			},
		})
	}
	if relay.reasoningOpen {
		relay.reasoningOpen = false
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningEndEvent{
				Type:      agui.EventTypeReasoningEnd,
				MessageID: target.assistantMsgID,
				Timestamp: nowMs,
			},
		})
	}
	if relay.textOpen {
		relay.textOpen = false
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.TextMessageEndEvent{
				Type:      agui.EventTypeTextMessageEnd,
				MessageID: target.assistantMsgID,
				Timestamp: nowMs,
			},
		})
	}
}

func (h *RoomHub) relayOutboundEvent(target outboundStreamTarget, relay *outboundRelayState, evt agui.RawEvent) {
	switch evt.Type {
	case agui.EventTypeRunStarted, agui.EventTypeRunFinished, agui.EventTypeRunError:
		// Lifecycle events are emitted authoritatively by RoomHub.
		return

	case agui.EventTypeTextMessageStart:
		h.relayTextStart(target, relay, evt)
	case agui.EventTypeTextMessageContent, agui.EventTypeTextMessageChunk:
		h.relayTextDelta(target, relay, evt)
	case agui.EventTypeTextMessageEnd:
		// Keep the canonical assistant message open until run completion so
		// multi-segment turns (text -> tool -> text) keep one valid AG-UI lifecycle.
		return

	case agui.EventTypeReasoningStart:
		h.relayReasoningStart(target, relay, evt)
	case agui.EventTypeReasoningMessageStart:
		h.relayReasoningMessageStart(target, relay, evt)
	case agui.EventTypeReasoningMessageContent, agui.EventTypeReasoningMessageChunk:
		h.relayReasoningDelta(target, relay, evt)
	case agui.EventTypeReasoningMessageEnd:
		h.relayReasoningMessageEnd(target, relay, evt)
	case agui.EventTypeReasoningEnd:
		h.relayReasoningEnd(target, relay, evt)

	case agui.EventTypeToolCallStart:
		h.relayToolCallStart(target, evt)
	case agui.EventTypeToolCallArgs:
		h.relayToolCallArgs(target, evt)
	case agui.EventTypeToolCallEnd:
		h.relayToolCallEnd(target, evt)
	case agui.EventTypeToolCallResult:
		h.relayToolCallResult(target, evt)

	case agui.EventTypeActivitySnapshot:
		h.relayActivitySnapshot(target, evt)
	case agui.EventTypeStateSnapshot:
		h.relayStateSnapshot(target, evt)
	case agui.EventTypeStateDelta:
		h.relayStateDelta(target, evt)
	case agui.EventTypeStepStarted:
		h.broadcastSingle(target, agui.StepStartedEvent{
			Type:      agui.EventTypeStepStarted,
			StepName:  evt.StringField("stepName"),
			Timestamp: evt.Int64Field(fieldTimestamp),
		})
	case agui.EventTypeStepFinished:
		h.broadcastSingle(target, agui.StepFinishedEvent{
			Type:      agui.EventTypeStepFinished,
			StepName:  evt.StringField("stepName"),
			Timestamp: evt.Int64Field(fieldTimestamp),
		})
	case agui.EventTypeCustom:
		var val any
		if raw, ok := evt.Fields["value"]; ok {
			if err := json.Unmarshal(raw, &val); err != nil {
				slog.Warn("agui room: skipping malformed CUSTOM event value", "error", err)
				return
			}
		}
		h.broadcastSingle(target, agui.CustomEvent{
			Type:      agui.EventTypeCustom,
			Name:      evt.StringField("name"),
			Value:     val,
			Timestamp: evt.Int64Field(fieldTimestamp),
		})
	default:
		return
	}
}

func (*RoomHub) broadcastSingle(target outboundStreamTarget, event any) {
	target.room.mu.Lock()
	broadcastLocked(target.room, roomEnvelope{runID: target.runID, event: event})
	target.room.mu.Unlock()
}

func (h *RoomHub) ensureTextOpenLocked(target outboundStreamTarget, relay *outboundRelayState, ts int64) {
	if relay.textOpen {
		return
	}
	relay.textOpen = true
	if ts == 0 {
		ts = h.nowFn().UnixMilli()
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.TextMessageStartEvent{
			Type:             agui.EventTypeTextMessageStart,
			MessageID:        target.assistantMsgID,
			Role:             agui.RoleAssistant,
			AgentID:          target.agentID,
			AgentDisplayName: target.agentDisplayName,
			ReplyToID:        target.replyToID,
			Timestamp:        ts,
		},
	})
}

func (h *RoomHub) relayTextStart(target outboundStreamTarget, relay *outboundRelayState, evt agui.RawEvent) {
	target.room.mu.Lock()
	h.ensureTextOpenLocked(target, relay, evt.Int64Field(fieldTimestamp))
	target.room.mu.Unlock()
}

func (h *RoomHub) relayTextDelta(target outboundStreamTarget, relay *outboundRelayState, evt agui.RawEvent) {
	delta := evt.StringField(fieldDelta)
	if delta == "" {
		return
	}
	ts := evt.Int64Field(fieldTimestamp)
	target.room.mu.Lock()
	h.ensureTextOpenLocked(target, relay, ts)
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		entry.msg.Content += delta
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.TextMessageContentEvent{
			Type:      agui.EventTypeTextMessageContent,
			MessageID: target.assistantMsgID,
			Delta:     delta,
			Timestamp: ts,
		},
	})
	target.room.mu.Unlock()
}

func (*RoomHub) relayReasoningStart(target outboundStreamTarget, relay *outboundRelayState, evt agui.RawEvent) {
	target.room.mu.Lock()
	if !relay.reasoningOpen {
		relay.reasoningOpen = true
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningStartEvent{
				Type:      agui.EventTypeReasoningStart,
				MessageID: target.assistantMsgID,
				Timestamp: evt.Int64Field(fieldTimestamp),
			},
		})
	}
	target.room.mu.Unlock()
}

func (*RoomHub) relayReasoningMessageStart(target outboundStreamTarget, relay *outboundRelayState, evt agui.RawEvent) {
	ts := evt.Int64Field(fieldTimestamp)
	target.room.mu.Lock()
	if !relay.reasoningOpen {
		relay.reasoningOpen = true
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningStartEvent{
				Type:      agui.EventTypeReasoningStart,
				MessageID: target.assistantMsgID,
				Timestamp: ts,
			},
		})
	}
	if !relay.reasoningMsgOpen {
		relay.reasoningMsgOpen = true
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningMessageStartEvent{
				Type:      agui.EventTypeReasoningMessageStart,
				MessageID: target.assistantMsgID,
				Role:      agui.RoleReasoning,
				Timestamp: ts,
			},
		})
	}
	target.room.mu.Unlock()
}

func (*RoomHub) relayReasoningDelta(target outboundStreamTarget, relay *outboundRelayState, evt agui.RawEvent) {
	delta := evt.StringField(fieldDelta)
	if delta == "" {
		return
	}
	ts := evt.Int64Field(fieldTimestamp)
	target.room.mu.Lock()
	if !relay.reasoningOpen {
		relay.reasoningOpen = true
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningStartEvent{
				Type:      agui.EventTypeReasoningStart,
				MessageID: target.assistantMsgID,
				Timestamp: ts,
			},
		})
	}
	if !relay.reasoningMsgOpen {
		relay.reasoningMsgOpen = true
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningMessageStartEvent{
				Type:      agui.EventTypeReasoningMessageStart,
				MessageID: target.assistantMsgID,
				Role:      agui.RoleReasoning,
				Timestamp: ts,
			},
		})
	}
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		entry.msg.Reasoning += delta
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ReasoningMessageContentEvent{
			Type:      agui.EventTypeReasoningMessageContent,
			MessageID: target.assistantMsgID,
			Delta:     delta,
			Timestamp: ts,
		},
	})
	target.room.mu.Unlock()
}

func (*RoomHub) relayReasoningMessageEnd(target outboundStreamTarget, relay *outboundRelayState, evt agui.RawEvent) {
	target.room.mu.Lock()
	if relay.reasoningMsgOpen {
		relay.reasoningMsgOpen = false
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningMessageEndEvent{
				Type:      agui.EventTypeReasoningMessageEnd,
				MessageID: target.assistantMsgID,
				Timestamp: evt.Int64Field(fieldTimestamp),
			},
		})
	}
	target.room.mu.Unlock()
}

func (*RoomHub) relayReasoningEnd(target outboundStreamTarget, relay *outboundRelayState, evt agui.RawEvent) {
	ts := evt.Int64Field(fieldTimestamp)
	target.room.mu.Lock()
	if relay.reasoningMsgOpen {
		relay.reasoningMsgOpen = false
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningMessageEndEvent{
				Type:      agui.EventTypeReasoningMessageEnd,
				MessageID: target.assistantMsgID,
				Timestamp: ts,
			},
		})
	}
	if relay.reasoningOpen {
		relay.reasoningOpen = false
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningEndEvent{
				Type:      agui.EventTypeReasoningEnd,
				MessageID: target.assistantMsgID,
				Timestamp: ts,
			},
		})
	}
	target.room.mu.Unlock()
}

func (h *RoomHub) relayToolCallStart(target outboundStreamTarget, evt agui.RawEvent) {
	toolCallID := evt.StringField(fieldToolCallID)
	if toolCallID == "" {
		return
	}
	toolName := evt.StringField("toolCallName")
	ts := evt.Int64Field(fieldTimestamp)
	if ts == 0 {
		ts = h.nowFn().UnixMilli()
	}

	target.room.mu.Lock()
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		upsertSnapshotToolCall(&entry.msg, agui.SnapshotToolCall{
			ID:          toolCallID,
			Type:        toolTypeFunction,
			Function:    agui.SnapshotToolCallFunction{Name: toolName},
			Status:      toolStatusRunning,
			StartedAtMs: ts,
		})
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ToolCallStartEvent{
			Type:            agui.EventTypeToolCallStart,
			ToolCallID:      toolCallID,
			ToolCallName:    toolName,
			ParentMessageID: target.assistantMsgID,
			Timestamp:       ts,
		},
	})
	target.room.mu.Unlock()
}

func (*RoomHub) relayToolCallArgs(target outboundStreamTarget, evt agui.RawEvent) {
	toolCallID := evt.StringField(fieldToolCallID)
	delta := evt.StringField(fieldDelta)
	if toolCallID == "" || delta == "" {
		return
	}
	target.room.mu.Lock()
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		for i := range entry.msg.ToolCalls {
			if entry.msg.ToolCalls[i].ID == toolCallID {
				entry.msg.ToolCalls[i].Function.Arguments += delta
				break
			}
		}
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ToolCallArgsEvent{
			Type:       agui.EventTypeToolCallArgs,
			ToolCallID: toolCallID,
			Delta:      delta,
			Timestamp:  evt.Int64Field(fieldTimestamp),
		},
	})
	target.room.mu.Unlock()
}

func (h *RoomHub) relayToolCallEnd(target outboundStreamTarget, evt agui.RawEvent) {
	toolCallID := evt.StringField(fieldToolCallID)
	if toolCallID == "" {
		return
	}
	h.broadcastSingle(target, agui.ToolCallEndEvent{
		Type:       agui.EventTypeToolCallEnd,
		ToolCallID: toolCallID,
		Timestamp:  evt.Int64Field(fieldTimestamp),
	})
}

func (h *RoomHub) relayToolCallResult(target outboundStreamTarget, evt agui.RawEvent) {
	toolCallID := evt.StringField(fieldToolCallID)
	if toolCallID == "" {
		return
	}
	content := evt.StringField("content")
	isError := evt.BoolField("isError")
	ts := evt.Int64Field(fieldTimestamp)
	if ts == 0 {
		ts = h.nowFn().UnixMilli()
	}

	target.room.mu.Lock()
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		updated := false
		for i := range entry.msg.ToolCalls {
			if entry.msg.ToolCalls[i].ID == toolCallID {
				entry.msg.ToolCalls[i].CompletedAtMs = ts
				if isError {
					entry.msg.ToolCalls[i].Status = toolStatusFailed
					entry.msg.ToolCalls[i].ErrorMessage = content
				} else {
					entry.msg.ToolCalls[i].Status = toolStatusCompleted
					entry.msg.ToolCalls[i].Result = content
				}
				updated = true
				break
			}
		}
		if !updated {
			tc := agui.SnapshotToolCall{
				ID:            toolCallID,
				Type:          toolTypeFunction,
				CompletedAtMs: ts,
				Status:        toolStatusCompleted,
				Result:        content,
			}
			if isError {
				tc.Status = toolStatusFailed
				tc.Result = ""
				tc.ErrorMessage = content
			}
			entry.msg.ToolCalls = append(entry.msg.ToolCalls, tc)
		}
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ToolCallResultEvent{
			Type:       agui.EventTypeToolCallResult,
			MessageID:  target.assistantMsgID,
			ToolCallID: toolCallID,
			Content:    content,
			Role:       agui.RoleTool,
			IsError:    isError,
			Timestamp:  ts,
		},
	})
	target.room.mu.Unlock()
}

func (*RoomHub) relayActivitySnapshot(target outboundStreamTarget, evt agui.RawEvent) {
	activityType := evt.StringField("activityType")
	if activityType == "" {
		return
	}
	// The wiki server's in-process TurnHarness is the sole authority on
	// harness-injected memories; drop any remote attempt to emit them.
	if strings.EqualFold(activityType, activityTypeMemories) {
		return
	}
	var content any
	if raw, ok := evt.Fields["content"]; ok {
		if err := json.Unmarshal(raw, &content); err != nil {
			return
		}
	}
	target.room.mu.Lock()
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		if entry.activities == nil {
			entry.activities = make(map[string]any)
		}
		entry.activities[activityType] = content
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ActivitySnapshotEvent{
			Type:         agui.EventTypeActivitySnapshot,
			MessageID:    target.assistantMsgID,
			ActivityType: activityType,
			Content:      content,
			Replace:      true,
			Timestamp:    evt.Int64Field(fieldTimestamp),
		},
	})
	target.room.mu.Unlock()
}

func (*RoomHub) relayStateSnapshot(target outboundStreamTarget, evt agui.RawEvent) {
	raw, ok := evt.Fields["snapshot"]
	if !ok {
		return
	}
	var snapshot map[string]any
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return
	}
	target.room.mu.Lock()
	target.room.lastStateSnapshot = snapshot
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.StateSnapshotEvent{
			Type:      agui.EventTypeStateSnapshot,
			Snapshot:  snapshot,
			Timestamp: evt.Int64Field(fieldTimestamp),
		},
	})
	target.room.mu.Unlock()
}

func (h *RoomHub) relayStateDelta(target outboundStreamTarget, evt agui.RawEvent) {
	raw, ok := evt.Fields[fieldDelta]
	if !ok {
		return
	}
	var delta []any
	if err := json.Unmarshal(raw, &delta); err != nil {
		return
	}
	h.broadcastSingle(target, agui.StateDeltaEvent{
		Type:      agui.EventTypeStateDelta,
		Delta:     delta,
		Timestamp: evt.Int64Field(fieldTimestamp),
	})
}

func (h *RoomHub) emitCancelledRun(room *pageRoom, page, runID string) {
	room.mu.Lock()
	broadcastLocked(room, roomEnvelope{
		runID: runID,
		event: agui.RunFinishedEvent{
			Type:      agui.EventTypeRunFinished,
			ThreadID:  page,
			RunID:     runID,
			Status:    agui.RunStatusCancelled,
			Timestamp: h.nowFn().UnixMilli(),
		},
	})
	room.mu.Unlock()
}

// CancelThread cancels any active or queued run on page and unblocks any
// suspended remote interrupts with a bounded cancellation resume.
func (h *RoomHub) CancelThread(page string) bool {
	h.mu.RLock()
	room, exists := h.rooms[page]
	h.mu.RUnlock()
	if !exists {
		if h.pool != nil {
			return h.pool.CancelPage(page)
		}
		return false
	}

	room.mu.Lock()
	cancelled := len(room.runCancels) > 0 || len(room.pendingInterrupts) > 0
	poolFlags := make([]*atomic.Bool, 0, len(room.poolCancelFlags))
	for _, flag := range room.poolCancelFlags {
		poolFlags = append(poolFlags, flag)
	}
	for _, cancelFn := range room.runCancels {
		cancelFn()
	}
	pending := drainPendingInterruptsLocked(room)
	nowMs := h.nowFn().UnixMilli()
	for _, p := range pending {
		broadcastLocked(room, roomEnvelope{
			event: agui.CustomEvent{
				Type: agui.EventTypeCustom,
				Name: CustomEventInterruptResolved,
				Value: map[string]any{
					"interruptId": p.interrupt.ID,
					"threadId":    page,
					"cancelled":   true,
				},
				Timestamp: nowMs,
			},
		})
	}
	if len(pending) > 0 && room.activeRunID == "" {
		broadcastLocked(room, roomEnvelope{
			event: agui.RunFinishedEvent{
				Type:      agui.EventTypeRunFinished,
				ThreadID:  page,
				RunID:     pending[0].runID,
				Status:    agui.RunStatusCancelled,
				Timestamp: nowMs,
			},
		})
	}
	room.mu.Unlock()

	for _, p := range pending {
		if p.isPool {
			if h.pool != nil {
				h.pool.RespondToPermission(p.interrupt.ID, "")
			}
			continue
		}
		go h.releaseCancelledInterrupt(page, p)
	}
	if h.cancelPoolPageForThread(page, poolFlags) {
		cancelled = true
	}
	return cancelled
}

func (h *RoomHub) releaseCancelledInterrupt(page string, p *pendingRoomInterrupt) {
	ctx, cancel := context.WithTimeout(context.Background(), cancelResumeTimeout)
	defer cancel()
	_, err := h.runner.Run(ctx, p.endpoint, p.bearerToken, agui.RunAgentInput{
		ThreadID: page,
		RunID:    uuid.NewString(),
		Resume: []agui.ResumeEntry{
			{InterruptID: p.interrupt.ID, Response: agui.RunStatusCancelled},
		},
	}, nil)
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Debug("agui room: cancel resume completed with error", "page", page, "interrupt_id", p.interrupt.ID, "error", err)
	}
}

// ClearThread clears page scrollback, resets session continuity state, cancels
// any active run/interrupt, and broadcasts CUSTOM "chat_cleared".
func (h *RoomHub) ClearThread(page string) {
	h.CancelThread(page)

	room := h.getOrCreateRoom(page)
	room.mu.Lock()
	room.messages = make([]*storedRoomMessage, 0, 16)
	room.sentContinuityNotes = false
	room.lastAgentID = ""
	room.lastStateSnapshot = nil
	room.lastAccess = h.nowFn()
	broadcastLocked(room, roomEnvelope{
		event: agui.CustomEvent{
			Type:      agui.EventTypeCustom,
			Name:      CustomEventChatCleared,
			Value:     map[string]any{"page": page},
			Timestamp: h.nowFn().UnixMilli(),
		},
	})
	room.mu.Unlock()
	if h.pool != nil {
		h.pool.ClearPage(page)
	}
}

// NotifyAgentChanged implements ChatAgentChangeNotifier, recording a replayable
// agent-switch divider in the room and broadcasting CUSTOM "agent_changed".
func (h *RoomHub) NotifyAgentChanged(page, agentID, agentDisplayName, switchedBy string) {
	room := h.getOrCreateRoom(page)
	nowMs := h.nowFn().UnixMilli()

	room.mu.Lock()
	room.lastAccess = h.nowFn()
	room.sentContinuityNotes = false
	appendRoomMessageLocked(room, &storedRoomMessage{
		msg: agui.SnapshotMessage{
			ID:               uuid.NewString(),
			Role:             agui.RoleSystem,
			Content:          agentID,
			Name:             switchedBy,
			AgentID:          agentID,
			AgentDisplayName: agentDisplayName,
			Timestamp:        nowMs,
			SystemEvent:      true,
		},
	})
	broadcastLocked(room, roomEnvelope{
		event: agui.CustomEvent{
			Type: agui.EventTypeCustom,
			Name: CustomEventAgentChanged,
			Value: map[string]any{
				"page":             page,
				"agentId":          agentID,
				"agentDisplayName": agentDisplayName,
				"switchedBy":       switchedBy,
			},
			Timestamp: nowMs,
		},
	})
	room.mu.Unlock()
}

// ThreadStatus returns the current AG-UI room status for page.
func (h *RoomHub) ThreadStatus(page string) RoomStatus {
	resolved, ok := h.resolveAgentForPage(page)
	status := RoomStatus{
		ThreadID:         page,
		Connected:        ok,
		AgentID:          resolved.agentID,
		AgentDisplayName: resolved.displayName,
	}

	h.mu.RLock()
	room, exists := h.rooms[page]
	h.mu.RUnlock()
	if exists {
		room.mu.Lock()
		status.Running = room.activeRunID != ""
		status.MessageCount = len(room.messages)
		status.PendingInterruptCount = len(room.pendingInterrupts)
		room.mu.Unlock()
	}
	return status
}

// ProbeThreadStatus returns ThreadStatus enriched with a live bounded /healthz
// probe against the resolved AG-UI agent endpoint.
func (h *RoomHub) ProbeThreadStatus(ctx context.Context, page string) RoomStatus {
	status := h.ThreadStatus(page)
	resolved, ok := h.resolveAgentForPage(page)
	if !ok || resolved.isPool {
		return status
	}
	if err := h.runner.CheckHealth(ctx, resolved.endpoint, resolved.bearerToken); err != nil {
		status.Connected = false
		status.HealthError = err.Error()
	}
	return status
}

func waitForPreviousRun(ctx context.Context, prevTail chan struct{}) bool {
	if prevTail == nil {
		return ctx.Err() == nil
	}
	select {
	case <-prevTail:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func appendRoomMessageLocked(room *pageRoom, entry *storedRoomMessage) {
	room.messages = append(room.messages, entry)
	if len(room.messages) > MaxRoomMessages {
		room.messages[0] = nil
		room.messages = room.messages[1:]
	}
}

func findMessageLocked(room *pageRoom, msgID string) *storedRoomMessage {
	for i := len(room.messages) - 1; i >= 0; i-- {
		if room.messages[i].msg.ID == msgID {
			return room.messages[i]
		}
	}
	return nil
}

func broadcastLocked(room *pageRoom, envelopes ...roomEnvelope) {
	for _, env := range envelopes {
		for _, sub := range room.subscribers {
			if sub.runID != "" && sub.runID != env.runID {
				continue
			}
			select {
			case sub.ch <- env:
			default:
			}
		}
	}
}

func drainPendingInterruptsLocked(room *pageRoom) []*pendingRoomInterrupt {
	out := make([]*pendingRoomInterrupt, 0, len(room.pendingOrder))
	for _, id := range room.pendingOrder {
		if p, ok := room.pendingInterrupts[id]; ok {
			out = append(out, p)
		}
	}
	room.pendingInterrupts = make(map[string]*pendingRoomInterrupt)
	room.pendingOrder = nil
	return out
}

func upsertSnapshotToolCall(msg *agui.SnapshotMessage, tc agui.SnapshotToolCall) {
	for i := range msg.ToolCalls {
		if msg.ToolCalls[i].ID == tc.ID {
			if tc.Function.Name != "" {
				msg.ToolCalls[i].Function.Name = tc.Function.Name
			}
			if tc.StartedAtMs > 0 && msg.ToolCalls[i].StartedAtMs == 0 {
				msg.ToolCalls[i].StartedAtMs = tc.StartedAtMs
			}
			return
		}
	}
	msg.ToolCalls = append(msg.ToolCalls, tc)
}

func formatHandoffTranscriptLocked(room *pageRoom, excludeMsgID string) string {
	var lines []string
	for _, entry := range room.messages {
		m := entry.msg
		if m.ID == excludeMsgID || m.SystemEvent || strings.TrimSpace(m.Content) == "" {
			continue
		}
		switch m.Role {
		case agui.RoleUser:
			label := m.Name
			if label == "" {
				label = "User"
			}
			lines = append(lines, fmt.Sprintf("[%s]: %s", label, m.Content))
		case agui.RoleAssistant:
			label := m.AgentDisplayName
			if label == "" {
				label = "Assistant"
			}
			lines = append(lines, fmt.Sprintf("[%s]: %s", label, m.Content))
		default:
			continue
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if len(lines) > maxHandoffMessages {
		lines = lines[len(lines)-maxHandoffMessages:]
	}
	return truncateRunes(strings.Join(lines, "\n"), maxHandoffRunes)
}

func extractLastUserMessage(messages []agui.Message) agui.Message {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == agui.RoleUser {
			return messages[i]
		}
	}
	return agui.Message{}
}

func cloneSnapshotMessage(src agui.SnapshotMessage) agui.SnapshotMessage {
	out := src
	if len(src.ToolCalls) > 0 {
		out.ToolCalls = make([]agui.SnapshotToolCall, len(src.ToolCalls))
		copy(out.ToolCalls, src.ToolCalls)
	}
	return out
}

func removeString(slice []string, target string) []string {
	for i, s := range slice {
		if s == target {
			return append(slice[:i], slice[i+1:]...)
		}
	}
	return slice
}
