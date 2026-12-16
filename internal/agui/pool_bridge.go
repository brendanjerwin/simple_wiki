package agui

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/server"
)

const (
	poolThinkingPrefix    = "<details><summary>Thinking...</summary>\n\n"
	poolThinkingSeparator = "\n\n</details>\n\n"
	poolEmptyPlaceholder  = "\u200B"
)

// PoolChatBridge connects RoomHub to the legacy wiki-cli pool chatbuffer path
// for pages whose resolved agent has no direct AG-UI endpoint configured.
type PoolChatBridge interface {
	SubscribeToPage(page string) (<-chan chatbuffer.Event, func())
	AddUserMessage(page, content, senderName string) (string, error)
	HasInstanceRequestSubscribers() bool
	HasPageChannelSubscriber(page string) bool
	RequestInstance(page string)
	RespondToPermission(requestID, selectedOptionID string)
	CancelPage(page string) bool
	ClearPage(page string)
	EffectiveAgent(page string) (agentID, agentDisplayName string)
}

type agentDescriptorLookup interface {
	FindByID(id string) *apiv1.AgentInfo
	List() []*apiv1.AgentInfo
}

// WithPoolBridge wires the legacy chatbuffer pool path so pages bound to
// pool-backed agents report live status and execute turns through RoomHub.
func (h *RoomHub) WithPoolBridge(pool PoolChatBridge) *RoomHub {
	h.pool = pool
	return h
}

func (h *RoomHub) isPoolLiveForPage(page string) bool {
	if h.pool == nil {
		return false
	}
	return h.pool.HasInstanceRequestSubscribers() || h.pool.HasPageChannelSubscriber(page)
}

// resolvePoolOrFallbackDirectAgent resolves a page when the primary agentID has
// no direct AG-UI endpoint configured. It checks true pool liveness first, and
// for unbound pages whose DefaultAgentID() pointed at local-acp while the pool
// stream is absent (e.g. stale poolRegistered=true), recovers the first direct
// AG-UI endpoint if one is configured.
func (h *RoomHub) resolvePoolOrFallbackDirectAgent(page, boundID, agentID string) (resolvedRoomAgent, bool) {
	poolLive := h.isPoolLiveForPage(page)
	if poolLive {
		if resolved, ok := h.resolveLivePoolAgent(page, agentID); ok {
			return resolved, true
		}
	}

	if boundID == "" && h.resolver != nil {
		if resolved, ok := h.firstDirectAGUIEndpoint(); ok {
			return resolved, true
		}
	}

	return resolvedRoomAgent{}, false
}

func (h *RoomHub) resolveLivePoolAgent(page, agentID string) (resolvedRoomAgent, bool) {
	if agentID == "" || agentID == server.LocalACPAgentID {
		displayName := ""
		if lookup, ok := h.resolver.(agentDescriptorLookup); ok {
			if info := lookup.FindByID(server.LocalACPAgentID); info != nil {
				displayName = info.GetDisplayName()
			}
		}
		if displayName == "" && h.pool != nil {
			_, displayName = h.pool.EffectiveAgent(page)
		}
		return resolvedRoomAgent{
			agentID:     server.LocalACPAgentID,
			displayName: displayName,
			isPool:      true,
		}, true
	}

	lookup, ok := h.resolver.(agentDescriptorLookup)
	if !ok {
		return resolvedRoomAgent{}, false
	}
	info := lookup.FindByID(agentID)
	if info == nil || !info.GetAvailable() {
		return resolvedRoomAgent{}, false
	}
	return resolvedRoomAgent{
		agentID:     agentID,
		displayName: info.GetDisplayName(),
		isPool:      true,
	}, true
}

func (h *RoomHub) firstDirectAGUIEndpoint() (resolvedRoomAgent, bool) {
	lookup, ok := h.resolver.(agentDescriptorLookup)
	if !ok {
		return resolvedRoomAgent{}, false
	}
	for _, info := range lookup.List() {
		if info == nil || info.GetId() == "" {
			continue
		}
		if endpoint, displayName, bearerToken, found := h.resolver.ResolveDirectAGUIEndpoint(info.GetId()); found {
			return resolvedRoomAgent{
				agentID:     info.GetId(),
				endpoint:    endpoint,
				displayName: displayName,
				bearerToken: bearerToken,
			}, true
		}
	}
	return resolvedRoomAgent{}, false
}

// resumePoolInterruptLocked unblocks a pending pool-backed permission prompt in
// place. Unlike direct AG-UI runs (which terminate at interrupt and start a new
// HTTP run on resume), the pool's RequestPermissionFromUser RPC stays blocked
// inside the active turn until RespondToPermission is called.
func (h *RoomHub) resumePoolInterruptLocked(
	room *pageRoom,
	page string,
	matched *pendingRoomInterrupt,
	matchedEntries []agui.ResumeEntry,
	onSubscribe runSubscribeHook,
) (*StartRunResult, error) {
	if onSubscribe != nil {
		// Single-run SSE caller resuming a pool interrupt subscribes to the
		// existing active run's events without cancelling the room run on its
		// own cancel hook (the room owns the pool turn lifecycle).
		onSubscribe(room, matched.runID, nil)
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
	broadcastLocked(room, roomEnvelope{
		runID: matched.runID,
		event: agui.RunStartedEvent{
			Type:      agui.EventTypeRunStarted,
			ThreadID:  page,
			RunID:     matched.runID,
			Timestamp: nowMs,
		},
	})
	room.mu.Unlock()

	if h.pool != nil {
		for _, entry := range matchedEntries {
			h.pool.RespondToPermission(entry.InterruptID, resolveResumeOptionID(entry.Response))
		}
	}

	return &StartRunResult{
		ThreadID:           page,
		RunID:              matched.runID,
		AssistantMessageID: matched.assistantMsgID,
	}, nil
}

type poolToolRelayState struct {
	sentArgs string
	ended    bool
}

type poolTurnRelayState struct {
	poolUserMsgID string
	poolMsgID     string
	sentThought   string
	sentAnswer    string
	stepActive    bool
	relay         outboundRelayState
	seenToolCalls map[string]*poolToolRelayState
}

func (h *RoomHub) cancelPoolPageOnce(sent *atomic.Bool, page string) bool {
	if h.pool == nil {
		return false
	}
	if sent != nil && !sent.CompareAndSwap(false, true) {
		return false
	}
	return h.pool.CancelPage(page)
}

func (h *RoomHub) cancelPoolPageForThread(page string, poolFlags []*atomic.Bool) bool {
	if h.pool == nil {
		return false
	}
	if len(poolFlags) == 0 {
		return h.pool.CancelPage(page)
	}
	claimed := false
	for _, flag := range poolFlags {
		if flag.CompareAndSwap(false, true) {
			claimed = true
		}
	}
	if !claimed {
		return false
	}
	return h.pool.CancelPage(page)
}

func (h *RoomHub) drainPoolPendingInterrupts(room *pageRoom, page, runID string) []*pendingRoomInterrupt {
	room.mu.Lock()
	var removed []*pendingRoomInterrupt
	for _, id := range room.pendingOrder {
		p := room.pendingInterrupts[id]
		if p != nil && p.isPool && p.runID == runID {
			removed = append(removed, p)
		}
	}
	if len(removed) > 0 {
		nowMs := h.nowFn().UnixMilli()
		for _, p := range removed {
			delete(room.pendingInterrupts, p.interrupt.ID)
			room.pendingOrder = removeString(room.pendingOrder, p.interrupt.ID)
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
	}
	room.mu.Unlock()
	return removed
}

func (h *RoomHub) denyPoolPendingInterrupts(pending []*pendingRoomInterrupt) {
	if h.pool == nil {
		return
	}
	for _, p := range pending {
		h.pool.RespondToPermission(p.interrupt.ID, "")
	}
}

func (h *RoomHub) executePoolTurn(runCtx context.Context, p turnExecutionParams) {
	h.recordAssistantPlaceholderAndMemories(p, nil)

	if h.pool == nil {
		h.emitPoolRunError(p.room, p.runID, "pool bridge not configured", errCodeAgentError)
		return
	}

	eventChan, unsub := h.pool.SubscribeToPage(p.page)
	defer unsub()

	poolUserMsgID, err := h.pool.AddUserMessage(p.page, p.userMsg.Content, p.senderName)
	if err != nil {
		if errors.Is(err, chatbuffer.ErrNoSubscribers) {
			h.pool.RequestInstance(p.page)
			h.emitPoolRunError(p.room, p.runID, "no agent subscriber connected", errCodeAgentError)
			return
		}
		h.emitPoolRunError(p.room, p.runID, err.Error(), errCodeAgentError)
		return
	}
	if h.pool.HasInstanceRequestSubscribers() && !h.pool.HasPageChannelSubscriber(p.page) {
		h.pool.RequestInstance(p.page)
	}

	target := outboundStreamTarget{
		room:             p.room,
		page:             p.page,
		runID:            p.runID,
		assistantMsgID:   p.assistantMsgID,
		replyToID:        p.userMsgID,
		agentID:          p.agentID,
		agentDisplayName: p.agentDisplayName,
	}
	state := &poolTurnRelayState{
		poolUserMsgID: poolUserMsgID,
		seenToolCalls: make(map[string]*poolToolRelayState),
	}

	for {
		select {
		case <-runCtx.Done():
			h.cancelPoolPageOnce(p.poolCancelSent, p.page)
			h.denyPoolPendingInterrupts(h.drainPoolPendingInterrupts(p.room, p.page, p.runID))
			h.closeOpenRelayBlocks(target, &state.relay)
			h.emitCancelledRun(p.room, p.page, p.runID)
			return

		case event, ok := <-eventChan:
			if !ok {
				h.denyPoolPendingInterrupts(h.drainPoolPendingInterrupts(p.room, p.page, p.runID))
				h.closeOpenRelayBlocks(target, &state.relay)
				h.finalizeOutboundOutcome(target, &RunOutcome{Status: agui.RunStatusSuccess})
				return
			}
			if done := h.applyPoolBufferEvent(&target, state, event); done {
				return
			}
		}
	}
}

func (h *RoomHub) emitPoolRunError(room *pageRoom, runID, message, code string) {
	room.mu.Lock()
	broadcastLocked(room, roomEnvelope{
		runID: runID,
		event: agui.RunErrorEvent{
			Type:      agui.EventTypeRunError,
			Message:   message,
			Code:      code,
			Timestamp: h.nowFn().UnixMilli(),
		},
	})
	room.mu.Unlock()
}

func (h *RoomHub) applyPoolBufferEvent(target *outboundStreamTarget, state *poolTurnRelayState, event chatbuffer.Event) bool {
	switch event.Type {
	case chatbuffer.EventTypeNewMessage:
		h.applyPoolNewMessage(target, state, event.Message)
	case chatbuffer.EventTypeEdit:
		h.applyPoolEdit(target, state, event.Edit)
	case chatbuffer.EventTypeToolCall:
		h.applyPoolToolCall(*target, state, event.ToolCall)
	case chatbuffer.EventTypePlan:
		h.applyPoolPlan(*target, event.Plan)
	case chatbuffer.EventTypeInjectedMemories:
		h.applyPoolInjectedMemories(*target, event.InjectedMemories)
	case chatbuffer.EventTypePermissionRequest:
		h.applyPoolPermissionRequest(*target, state, event.PermissionRequest)
	case chatbuffer.EventTypeTurnStatus:
		return h.applyPoolTurnStatus(*target, state, event.TurnStatus)
	default:
		return false
	}
	return false
}

func (h *RoomHub) applyPoolNewMessage(target *outboundStreamTarget, state *poolTurnRelayState, msg *chatbuffer.Message) {
	if msg == nil || msg.Sender != agui.RoleAssistant {
		return
	}
	if msg.ReplyToID != "" && state.poolUserMsgID != "" && msg.ReplyToID != state.poolUserMsgID {
		return
	}
	state.poolMsgID = msg.ID
	if msg.AgentID != "" {
		target.agentID = msg.AgentID
	}
	if msg.AgentDisplayName != "" {
		target.agentDisplayName = msg.AgentDisplayName
	}
	target.room.mu.Lock()
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		if target.agentID != "" {
			entry.msg.AgentID = target.agentID
		}
		if target.agentDisplayName != "" {
			entry.msg.AgentDisplayName = target.agentDisplayName
		}
	}
	target.room.mu.Unlock()

	h.applyPoolContent(*target, state, msg.Content)
}

func (h *RoomHub) applyPoolEdit(target *outboundStreamTarget, state *poolTurnRelayState, edit *chatbuffer.EditEvent) {
	if edit == nil || state.poolMsgID == "" || edit.MessageID != state.poolMsgID {
		return
	}
	h.applyPoolContent(*target, state, edit.NewContent)
}

func splitPoolThinkingContent(raw string) (thought, answer string) {
	if raw == "" || raw == poolEmptyPlaceholder {
		return "", ""
	}
	if strings.HasPrefix(raw, poolThinkingPrefix) {
		rest := raw[len(poolThinkingPrefix):]
		if idx := strings.Index(rest, poolThinkingSeparator); idx >= 0 {
			return rest[:idx], rest[idx+len(poolThinkingSeparator):]
		}
	}
	return "", raw
}

func (h *RoomHub) applyPoolContent(target outboundStreamTarget, state *poolTurnRelayState, raw string) {
	thought, answer := splitPoolThinkingContent(raw)
	nowMs := h.nowFn().UnixMilli()

	if thought != "" && thought != state.sentThought {
		delta := thought
		if strings.HasPrefix(thought, state.sentThought) {
			delta = thought[len(state.sentThought):]
		}
		state.sentThought = thought
		if delta != "" {
			h.emitPoolReasoningDelta(target, state, delta, nowMs)
		}
	}

	if answer != "" && answer != state.sentAnswer {
		delta := answer
		if strings.HasPrefix(answer, state.sentAnswer) {
			delta = answer[len(state.sentAnswer):]
		}
		state.sentAnswer = answer
		if delta != "" {
			h.closePoolReasoningIfOpen(target, state, nowMs)
			h.emitPoolAnswerDelta(target, state, delta, nowMs)
		}
	}
}

func (*RoomHub) emitPoolReasoningDelta(target outboundStreamTarget, state *poolTurnRelayState, delta string, nowMs int64) {
	target.room.mu.Lock()
	if !state.relay.reasoningOpen {
		state.relay.reasoningOpen = true
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningStartEvent{
				Type:      agui.EventTypeReasoningStart,
				MessageID: target.assistantMsgID,
				Timestamp: nowMs,
			},
		})
	}
	if !state.relay.reasoningMsgOpen {
		state.relay.reasoningMsgOpen = true
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningMessageStartEvent{
				Type:      agui.EventTypeReasoningMessageStart,
				MessageID: target.assistantMsgID,
				Role:      agui.RoleReasoning,
				Timestamp: nowMs,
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
			Timestamp: nowMs,
		},
	})
	target.room.mu.Unlock()
}

func (*RoomHub) closePoolReasoningIfOpen(target outboundStreamTarget, state *poolTurnRelayState, nowMs int64) {
	if !state.relay.reasoningOpen && !state.relay.reasoningMsgOpen {
		return
	}
	target.room.mu.Lock()
	if state.relay.reasoningMsgOpen {
		state.relay.reasoningMsgOpen = false
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningMessageEndEvent{
				Type:      agui.EventTypeReasoningMessageEnd,
				MessageID: target.assistantMsgID,
				Timestamp: nowMs,
			},
		})
	}
	if state.relay.reasoningOpen {
		state.relay.reasoningOpen = false
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ReasoningEndEvent{
				Type:      agui.EventTypeReasoningEnd,
				MessageID: target.assistantMsgID,
				Timestamp: nowMs,
			},
		})
	}
	target.room.mu.Unlock()
}

func (h *RoomHub) emitPoolAnswerDelta(target outboundStreamTarget, state *poolTurnRelayState, delta string, nowMs int64) {
	target.room.mu.Lock()
	h.ensureTextOpenLocked(target, &state.relay, nowMs)
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		entry.msg.Content += delta
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.TextMessageContentEvent{
			Type:      agui.EventTypeTextMessageContent,
			MessageID: target.assistantMsgID,
			Delta:     delta,
			Timestamp: nowMs,
		},
	})
	target.room.mu.Unlock()
}

func (h *RoomHub) applyPoolToolCall(target outboundStreamTarget, state *poolTurnRelayState, tc *chatbuffer.ToolCallEvent) {
	if tc == nil || tc.ToolCallID == "" {
		return
	}
	nowMs := h.nowFn().UnixMilli()
	ts := h.ensurePoolToolCallStarted(target, state, tc, nowMs)
	h.emitPoolToolCallArgs(target, ts, tc, nowMs)
	if tc.Status == toolStatusCompleted || tc.Status == toolStatusFailed {
		h.completePoolToolCall(target, ts, tc, nowMs)
	}
}

func (*RoomHub) ensurePoolToolCallStarted(
	target outboundStreamTarget,
	state *poolTurnRelayState,
	tc *chatbuffer.ToolCallEvent,
	nowMs int64,
) *poolToolRelayState {
	if ts, seen := state.seenToolCalls[tc.ToolCallID]; seen {
		return ts
	}
	ts := &poolToolRelayState{}
	state.seenToolCalls[tc.ToolCallID] = ts

	target.room.mu.Lock()
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		upsertSnapshotToolCall(&entry.msg, agui.SnapshotToolCall{
			ID:          tc.ToolCallID,
			Type:        toolTypeFunction,
			Function:    agui.SnapshotToolCallFunction{Name: tc.Title},
			Status:      toolStatusRunning,
			Kind:        tc.Kind,
			Detail:      tc.Detail,
			StartedAtMs: nowMs,
		})
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ToolCallStartEvent{
			Type:            agui.EventTypeToolCallStart,
			ToolCallID:      tc.ToolCallID,
			ToolCallName:    tc.Title,
			ParentMessageID: target.assistantMsgID,
			Timestamp:       nowMs,
		},
	})
	target.room.mu.Unlock()
	return ts
}

func (*RoomHub) emitPoolToolCallArgs(
	target outboundStreamTarget,
	ts *poolToolRelayState,
	tc *chatbuffer.ToolCallEvent,
	nowMs int64,
) {
	if tc.Arguments == "" || tc.Arguments == ts.sentArgs {
		return
	}
	delta := tc.Arguments
	if strings.HasPrefix(tc.Arguments, ts.sentArgs) {
		delta = tc.Arguments[len(ts.sentArgs):]
	}
	ts.sentArgs = tc.Arguments
	if delta == "" {
		return
	}

	target.room.mu.Lock()
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		for i := range entry.msg.ToolCalls {
			if entry.msg.ToolCalls[i].ID == tc.ToolCallID {
				entry.msg.ToolCalls[i].Function.Arguments += delta
				break
			}
		}
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ToolCallArgsEvent{
			Type:       agui.EventTypeToolCallArgs,
			ToolCallID: tc.ToolCallID,
			Delta:      delta,
			Timestamp:  nowMs,
		},
	})
	target.room.mu.Unlock()
}

func (*RoomHub) completePoolToolCall(
	target outboundStreamTarget,
	ts *poolToolRelayState,
	tc *chatbuffer.ToolCallEvent,
	nowMs int64,
) {
	resultContent := poolToolResultContent(tc)
	isErr := tc.Status == toolStatusFailed

	target.room.mu.Lock()
	if !ts.ended {
		ts.ended = true
		broadcastLocked(target.room, roomEnvelope{
			runID: target.runID,
			event: agui.ToolCallEndEvent{
				Type:       agui.EventTypeToolCallEnd,
				ToolCallID: tc.ToolCallID,
				Timestamp:  nowMs,
			},
		})
	}
	recordPoolToolCompletionLocked(target.room, target.assistantMsgID, tc, resultContent, nowMs)
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ToolCallResultEvent{
			Type:       agui.EventTypeToolCallResult,
			MessageID:  target.assistantMsgID,
			ToolCallID: tc.ToolCallID,
			Content:    resultContent,
			Role:       agui.RoleTool,
			IsError:    isErr,
			Timestamp:  nowMs,
		},
	})
	target.room.mu.Unlock()
}

func poolToolResultContent(tc *chatbuffer.ToolCallEvent) string {
	if tc.Result != "" {
		return tc.Result
	}
	if tc.ErrorMessage != "" {
		return tc.ErrorMessage
	}
	return tc.Detail
}

func recordPoolToolCompletionLocked(
	room *pageRoom,
	assistantMsgID string,
	tc *chatbuffer.ToolCallEvent,
	resultContent string,
	nowMs int64,
) {
	entry := findMessageLocked(room, assistantMsgID)
	if entry == nil {
		return
	}
	for i := range entry.msg.ToolCalls {
		if entry.msg.ToolCalls[i].ID != tc.ToolCallID {
			continue
		}
		entry.msg.ToolCalls[i].CompletedAtMs = nowMs
		if tc.Kind != "" {
			entry.msg.ToolCalls[i].Kind = tc.Kind
		}
		if tc.Detail != "" {
			entry.msg.ToolCalls[i].Detail = tc.Detail
		}
		if tc.Status == toolStatusFailed {
			entry.msg.ToolCalls[i].Status = toolStatusFailed
			entry.msg.ToolCalls[i].ErrorMessage = resultContent
		} else {
			entry.msg.ToolCalls[i].Status = toolStatusCompleted
			entry.msg.ToolCalls[i].Result = resultContent
		}
		return
	}
}

type poolPlanEntryJSON struct {
	Content  string `json:"content"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
}

func (h *RoomHub) applyPoolPlan(target outboundStreamTarget, plan *chatbuffer.PlanEvent) {
	if plan == nil {
		return
	}
	entries := make([]poolPlanEntryJSON, len(plan.Entries))
	for i, e := range plan.Entries {
		entries[i] = poolPlanEntryJSON{
			Content:  e.Content,
			Status:   e.Status,
			Priority: e.Priority,
		}
	}
	content := map[string]any{"entries": entries}
	nowMs := h.nowFn().UnixMilli()
	target.room.mu.Lock()
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		if entry.activities == nil {
			entry.activities = make(map[string]any)
		}
		entry.activities[activityTypePlan] = content
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ActivitySnapshotEvent{
			Type:         agui.EventTypeActivitySnapshot,
			MessageID:    target.assistantMsgID,
			ActivityType: activityTypePlan,
			Content:      content,
			Replace:      true,
			Timestamp:    nowMs,
		},
	})
	target.room.mu.Unlock()
}

func (h *RoomHub) applyPoolInjectedMemories(target outboundStreamTarget, ev *chatbuffer.InjectedMemoriesEvent) {
	if ev == nil {
		return
	}
	chunks := make([]InjectedMemoryChunk, len(ev.Memories.Chunks))
	for i, ch := range ev.Memories.Chunks {
		chunks[i] = InjectedMemoryChunk{
			Rank:         ch.Rank,
			Identifier:   ch.Identifier,
			Title:        ch.Title,
			Score:        ch.Score,
			ChunkText:    ch.ChunkText,
			HeadingPath:  append([]string(nil), ch.HeadingPath...),
			HeadingSlug:  ch.HeadingSlug,
			ChunkOrdinal: ch.ChunkOrdinal,
			ChunkCount:   ch.ChunkCount,
		}
	}
	payload := &InjectedMemoriesPayload{
		Query:      ev.Memories.Query,
		Chunks:     chunks,
		IndexReady: ev.Memories.IndexReady,
		IsError:    ev.Memories.IsError,
		Error:      ev.Memories.Error,
	}
	nowMs := h.nowFn().UnixMilli()
	target.room.mu.Lock()
	if entry := findMessageLocked(target.room, target.assistantMsgID); entry != nil {
		entry.memories = payload
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.ActivitySnapshotEvent{
			Type:         agui.EventTypeActivitySnapshot,
			MessageID:    target.assistantMsgID,
			ActivityType: activityTypeMemories,
			Content:      payload.ToActivityContent(),
			Replace:      true,
			Timestamp:    nowMs,
		},
	})
	target.room.mu.Unlock()
}

func (h *RoomHub) applyPoolPermissionRequest(target outboundStreamTarget, state *poolTurnRelayState, perm *chatbuffer.PermissionRequestEvent) {
	if perm == nil || perm.RequestID == "" {
		return
	}
	h.closeOpenRelayBlocks(target, &state.relay)

	opts := make([]agui.InterruptOption, len(perm.Options))
	for i, o := range perm.Options {
		opts[i] = agui.InterruptOption{
			OptionID:    o.OptionID,
			Label:       o.Label,
			Description: o.Description,
		}
	}
	intr := agui.Interrupt{
		ID:      perm.RequestID,
		Reason:  perm.Title,
		Message: perm.Description,
		Options: opts,
	}
	nowMs := h.nowFn().UnixMilli()
	target.room.mu.Lock()
	if _, dup := target.room.pendingInterrupts[intr.ID]; !dup {
		target.room.pendingOrder = append(target.room.pendingOrder, intr.ID)
	}
	target.room.pendingInterrupts[intr.ID] = &pendingRoomInterrupt{
		interrupt:        intr,
		runID:            target.runID,
		assistantMsgID:   target.assistantMsgID,
		agentID:          target.agentID,
		agentDisplayName: target.agentDisplayName,
		isPool:           true,
	}
	broadcastLocked(target.room, roomEnvelope{
		runID: target.runID,
		event: agui.RunFinishedEvent{
			Type:       agui.EventTypeRunFinished,
			ThreadID:   target.page,
			RunID:      target.runID,
			Status:     agui.RunStatusInterrupt,
			Interrupts: []agui.Interrupt{intr},
			Timestamp:  nowMs,
		},
	})
	target.room.mu.Unlock()
}

func (h *RoomHub) applyPoolTurnStatus(target outboundStreamTarget, state *poolTurnRelayState, ts *chatbuffer.TurnStatusEvent) bool {
	if ts == nil {
		return false
	}
	nowMs := h.nowFn().UnixMilli()
	if ts.Active {
		state.stepActive = true
		h.broadcastSingle(target, agui.StepStartedEvent{
			Type:      agui.EventTypeStepStarted,
			StepName:  stepNameAgentTurn,
			Timestamp: nowMs,
		})
		return false
	}
	if !state.stepActive && state.poolMsgID == "" {
		return false
	}

	h.drainPoolPendingInterrupts(target.room, target.page, target.runID)
	h.closeOpenRelayBlocks(target, &state.relay)
	if state.stepActive {
		state.stepActive = false
		h.broadcastSingle(target, agui.StepFinishedEvent{
			Type:      agui.EventTypeStepFinished,
			StepName:  stepNameAgentTurn,
			Timestamp: nowMs,
		})
	}

	if h.harness != nil {
		if snap := h.harness.ReadStateSnapshot(target.page); len(snap) > 0 {
			target.room.mu.Lock()
			target.room.lastStateSnapshot = snap
			broadcastLocked(target.room, roomEnvelope{
				runID: target.runID,
				event: agui.StateSnapshotEvent{
					Type:      agui.EventTypeStateSnapshot,
					Snapshot:  snap,
					Timestamp: nowMs,
				},
			})
			target.room.mu.Unlock()
		}
	}

	switch ts.Outcome {
	case outcomeError:
		h.emitPoolRunError(target.room, target.runID, "agent turn failed", errCodeAgentError)
	case agui.RunStatusCancelled:
		h.finalizeOutboundOutcome(target, &RunOutcome{Status: agui.RunStatusCancelled})
	default:
		h.finalizeOutboundOutcome(target, &RunOutcome{Status: agui.RunStatusSuccess})
	}
	return true
}
