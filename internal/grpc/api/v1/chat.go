package v1

import (
	"context"
	"errors"
	"sync"
	"time"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/chatattachment"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	errPageRequired      = "page is required"
	errMessageIDRequired = "message_id is required"
)

const backgroundTaskPromotionThreshold = 30 * time.Second

type ToolCallPromotion struct {
	mu      sync.Mutex
	pending map[string]*promotionEntry // keyed by tool_call_id
}

type promotionEntry struct {
	messageID string
	page      string
	title     string
	kind      string
	detail    string
	startedAt time.Time
	timer     *time.Timer
	promoted  bool
}

func NewToolCallPromotion() *ToolCallPromotion {
	return &ToolCallPromotion{pending: make(map[string]*promotionEntry)}
}

// TrackStart records a tool call start and schedules promotion after the threshold.
// If called again for the same toolCallID (e.g., periodic in_progress updates),
// it updates the title/detail but does NOT reset the timer or startedAt —
// the original start time and promotion schedule are preserved.
func (p *ToolCallPromotion) TrackStart(bufManager ChatBufferManager, toolCallID, messageID, page, title, kind, detail string) {
	p.mu.Lock()

	// If already tracking this tool call, update mutable fields only.
	// Do not reset the timer or startedAt — that would delay promotion
	// indefinitely on chatty tool calls.
	if existing, ok := p.pending[toolCallID]; ok {
		if title != "" {
			existing.title = title
		}
		if detail != "" {
			existing.detail = detail
		}
		p.mu.Unlock()
		return
	}

	entry := &promotionEntry{
		messageID: messageID,
		page:      page,
		title:     title,
		kind:      kind,
		detail:    detail,
		startedAt: time.Now(),
	}
	entry.timer = time.AfterFunc(backgroundTaskPromotionThreshold, func() {
		p.mu.Lock()
		e, ok := p.pending[toolCallID]
		if !ok {
			p.mu.Unlock()
			return
		}
		e.promoted = true
		// Use values from the entry, not closed-over values, so any
		// updates via TrackStart are reflected in the promoted event.
		evt := chatbuffer.BackgroundTaskEvent{
			MessageID:   e.messageID,
			ToolCallID:  toolCallID,
			Title:       e.title,
			Status:      "promoted",
			Detail:      e.detail,
			StartedAtMs: e.startedAt.UnixMilli(),
		}
		p.mu.Unlock()

		bufManager.NotifyBackgroundTask(e.page, evt)
	})
	p.pending[toolCallID] = entry
	p.mu.Unlock()
}

// TrackComplete handles a tool call completion — cancels the promotion timer
// and, if the task was already promoted, broadcasts a final background task event.
// The lock is released before calling NotifyBackgroundTask to avoid blocking
// promotion tracking on slow subscriber notifications.
func (p *ToolCallPromotion) TrackComplete(bufManager ChatBufferManager, toolCallID, toolStatus, detail string) {
	p.mu.Lock()
	entry, ok := p.pending[toolCallID]
	if !ok {
		p.mu.Unlock()
		return
	}
	entry.timer.Stop()
	delete(p.pending, toolCallID)
	promoted := entry.promoted
	evt := chatbuffer.BackgroundTaskEvent{
		MessageID:   entry.messageID,
		ToolCallID:  toolCallID,
		Title:       entry.title,
		Status:      toolStatus,
		Detail:      detail,
		StartedAtMs: entry.startedAt.UnixMilli(),
	}
	page := entry.page
	p.mu.Unlock()

	if promoted {
		bufManager.NotifyBackgroundTask(page, evt)
	}
}

// SendMessage implements the SendMessage RPC.
// Receives a user message, assigns a UUID, writes it to the buffer, and pushes it to channel subscribers.
func (s *Server) SendMessage(ctx context.Context, req *apiv1.SendChatMessageRequest) (*apiv1.SendChatMessageResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}
	if req.Content == "" {
		return nil, status.Error(codes.InvalidArgument, "content is required")
	}

	// Get sender name from Tailscale identity
	senderName := s.identityName(ctx)

	// Add message to buffer and notify subscribers
	messageID, err := s.chatBufferManager.AddUserMessage(req.Page, req.Content, senderName)
	if err != nil {
		if errors.Is(err, chatbuffer.ErrNoSubscribers) {
			// Request an instance from the pool daemon before returning the error
			s.chatBufferManager.RequestInstance(req.Page)
			return nil, status.Error(codes.Unavailable, "no agent subscriber connected")
		}
		return nil, status.Errorf(codes.Internal, "failed to add message: %v", err)
	}

	// If a pool daemon is connected but no per-page subscriber exists for this page,
	// request an instance so the pool can spawn one.
	if s.chatBufferManager.HasInstanceRequestSubscribers() && !s.chatBufferManager.HasPageChannelSubscriber(req.Page) {
		s.chatBufferManager.RequestInstance(req.Page)
	}

	return &apiv1.SendChatMessageResponse{
		MessageId: messageID,
	}, nil
}

// SubscribeChat implements the SubscribeChat RPC.
// Streams ChatEvents for a given page. Replays existing buffer contents on connect,
// then streams new events (messages, edits, reactions).
func (s *Server) SubscribeChat(req *apiv1.SubscribeChatRequest, stream apiv1.ChatService_SubscribeChatServer) error {
	if req.Page == "" {
		return status.Error(codes.InvalidArgument, errPageRequired)
	}

	// Atomically subscribe and get existing messages to prevent race conditions
	existingMessages, eventChan, unsubscribe := s.chatBufferManager.SubscribeToPageWithReplay(req.Page)
	defer unsubscribe()

	// Flush HTTP response headers immediately so Connect/HTTP clients establish
	// the stream promptly even when the page buffer has no messages to replay.
	if err := stream.SendHeader(nil); err != nil {
		return err
	}

	if err := replayExistingMessages(existingMessages, stream); err != nil {
		return err
	}

	if err := replayPendingPermissions(s.chatBufferManager.GetPendingPermissionsForPage(req.Page), stream); err != nil {
		return err
	}

	// Stream new events as they arrive
	for {
		select {
		case event, ok := <-eventChan:
			if !ok {
				// Channel closed
				return nil
			}

			protoEvent := bufferEventToProto(event)
			if protoEvent != nil {
				if err := stream.Send(protoEvent); err != nil {
					return err
				}
			}

		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

// replayExistingMessages sends all buffered messages to the stream as NewMessage events.
// Synthetic agent_changed messages replay as ChatAgentChanged events instead,
// so late joiners see the binding history as switch events.
func replayExistingMessages(messages []*chatbuffer.Message, stream apiv1.ChatService_SubscribeChatServer) error {
	for _, msg := range messages {
		if msg.Sender == chatbuffer.SenderAgentChanged {
			event := &apiv1.ChatEvent{
				Event: &apiv1.ChatEvent_AgentChanged{
					AgentChanged: &apiv1.ChatAgentChanged{
						Page:             msg.Page,
						AgentId:          msg.AgentID,
						AgentDisplayName: msg.AgentDisplayName,
						SwitchedBy:       msg.SenderName,
					},
				},
			}
			if err := stream.Send(event); err != nil {
				return err
			}
			continue
		}
		event := &apiv1.ChatEvent{
			Event: &apiv1.ChatEvent_NewMessage{
				NewMessage: bufferMessageToProto(msg),
			},
		}
		if err := stream.Send(event); err != nil {
			return err
		}
		if err := replayMessageAttachments(msg, stream); err != nil {
			return err
		}
	}
	return nil
}

// replayMessageAttachments replays tool calls, execution plans, and memory
// search records attached to a buffered message.
func replayMessageAttachments(msg *chatbuffer.Message, stream apiv1.ChatService_SubscribeChatServer) error {
	for i := range msg.ToolCalls {
		tc := msg.ToolCalls[i]
		tcEvent := bufferEventToProto(chatbuffer.Event{
			Type:     chatbuffer.EventTypeToolCall,
			ToolCall: &tc,
		})
		if tcEvent != nil {
			if err := stream.Send(tcEvent); err != nil {
				return err
			}
		}
	}
	if len(msg.Plan) > 0 {
		planEvent := bufferEventToProto(chatbuffer.Event{
			Type: chatbuffer.EventTypePlan,
			Plan: &chatbuffer.PlanEvent{
				MessageID: msg.ID,
				Entries:   msg.Plan,
			},
		})
		if planEvent != nil {
			if err := stream.Send(planEvent); err != nil {
				return err
			}
		}
	}
	if msg.InjectedMemories != nil {
		memoriesEvent := bufferEventToProto(chatbuffer.Event{
			Type: chatbuffer.EventTypeInjectedMemories,
			InjectedMemories: &chatbuffer.InjectedMemoriesEvent{
				MessageID: msg.ID,
				Memories:  *msg.InjectedMemories,
			},
		})
		if memoriesEvent != nil {
			if err := stream.Send(memoriesEvent); err != nil {
				return err
			}
		}
	}
	return nil
}

// replayPendingPermissions sends pending permission requests to the stream so
// late-joining subscribers see them.
func replayPendingPermissions(perms []*chatbuffer.PermissionRequestEvent, stream apiv1.ChatService_SubscribeChatServer) error {
	for _, perm := range perms {
		protoEvent := bufferEventToProto(chatbuffer.Event{
			Type:              chatbuffer.EventTypePermissionRequest,
			PermissionRequest: perm,
		})
		if protoEvent != nil {
			if err := stream.Send(protoEvent); err != nil {
				return err
			}
		}
	}
	return nil
}

// SendChatReply implements the SendChatReply RPC.
// Called by wiki-cli mcp when the assistant uses the reply tool.
func (s *Server) SendChatReply(_ context.Context, req *apiv1.SendChatReplyRequest) (*apiv1.SendChatReplyResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}
	if req.Content == "" {
		return nil, status.Error(codes.InvalidArgument, "content is required")
	}

	messageID, err := s.chatBufferManager.AddAssistantMessage(req.Page, req.Content, req.ReplyToId, req.AgentId, req.AgentDisplayName)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to add reply: %v", err)
	}

	return &apiv1.SendChatReplyResponse{
		MessageId: messageID,
	}, nil
}

// EditChatMessage implements the EditChatMessage RPC.
// Called by wiki-cli mcp when the assistant uses the edit_message tool.
func (s *Server) EditChatMessage(_ context.Context, req *apiv1.EditChatMessageRequest) (*apiv1.EditChatMessageResponse, error) {
	if req.MessageId == "" {
		return nil, status.Error(codes.InvalidArgument, errMessageIDRequired)
	}
	if req.NewContent == "" {
		return nil, status.Error(codes.InvalidArgument, "new_content is required")
	}

	err := s.chatBufferManager.EditMessage(req.MessageId, req.NewContent, req.Streaming)
	if err != nil {
		if errors.Is(err, chatbuffer.ErrMessageNotFound) {
			return nil, status.Errorf(codes.NotFound, "message not found: %s", req.MessageId)
		}
		return nil, status.Errorf(codes.Internal, "failed to edit message: %v", err)
	}

	return &apiv1.EditChatMessageResponse{}, nil
}

// ReactToMessage implements the ReactToMessage RPC.
// Called by wiki-cli mcp when the assistant uses the react tool.
func (s *Server) ReactToMessage(_ context.Context, req *apiv1.ReactToMessageRequest) (*apiv1.ReactToMessageResponse, error) {
	if req.MessageId == "" {
		return nil, status.Error(codes.InvalidArgument, errMessageIDRequired)
	}
	if req.Emoji == "" {
		return nil, status.Error(codes.InvalidArgument, "emoji is required")
	}

	// Reactor is always "assistant" for channel subscriber reactions
	err := s.chatBufferManager.AddReaction(req.MessageId, req.Emoji, "assistant")
	if err != nil {
		if errors.Is(err, chatbuffer.ErrMessageNotFound) {
			return nil, status.Errorf(codes.NotFound, "message not found: %s", req.MessageId)
		}
		return nil, status.Errorf(codes.Internal, "failed to add reaction: %v", err)
	}

	return &apiv1.ReactToMessageResponse{}, nil
}

// ClearChat implements the ClearChat RPC.
// Clears the visible buffered chat history for a page and notifies active subscribers.
func (s *Server) ClearChat(_ context.Context, req *apiv1.ClearChatRequest) (*apiv1.ClearChatResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}

	s.chatBufferManager.ClearPage(req.Page)
	return &apiv1.ClearChatResponse{}, nil
}

// bufferMessageToProto converts a chatbuffer.Message to a protobuf ChatMessage.
// bufferEventToProto converts a chatbuffer.Event to a protobuf ChatEvent.
func bufferEventToProto(event chatbuffer.Event) *apiv1.ChatEvent {
	switch event.Type {
	case chatbuffer.EventTypeNewMessage:
		return &apiv1.ChatEvent{
			Event: &apiv1.ChatEvent_NewMessage{
				NewMessage: bufferMessageToProto(event.Message),
			},
		}
	case chatbuffer.EventTypeEdit:
		return &apiv1.ChatEvent{
			Event: &apiv1.ChatEvent_Edit{
				Edit: &apiv1.ChatMessageEdit{
					MessageId:  event.Edit.MessageID,
					NewContent: event.Edit.NewContent,
					Timestamp:  timestamppb.New(event.Edit.Timestamp),
					Streaming:  event.Edit.Streaming,
				},
			},
		}
	case chatbuffer.EventTypeReaction:
		return &apiv1.ChatEvent{
			Event: &apiv1.ChatEvent_Reaction{
				Reaction: &apiv1.ChatReaction{
					MessageId: event.Reaction.MessageID,
					Emoji:     event.Reaction.Emoji,
					Reactor:   event.Reaction.Reactor,
				},
			},
		}
	case chatbuffer.EventTypeToolCall:
		return toolCallEventToProto(event.ToolCall)
	case chatbuffer.EventTypePlan:
		return planEventToProto(event.Plan)
	case chatbuffer.EventTypeTurnStatus:
		return turnStatusEventToProto(event.TurnStatus)
	case chatbuffer.EventTypePermissionRequest:
		return permissionRequestEventToProto(event.PermissionRequest)
	case chatbuffer.EventTypeCleared:
		return clearedEventToProto(event.Cleared)
	case chatbuffer.EventTypeBackgroundTask:
		return backgroundTaskEventToProto(event.BackgroundTask)
	case chatbuffer.EventTypeAgentChanged:
		return agentChangedEventToProto(event.AgentChanged)
	case chatbuffer.EventTypeInjectedMemories:
		return injectedMemoriesEventToProto(event.InjectedMemories)
	default:
		return nil
	}
}

// agentChangedEventToProto converts a chatbuffer agent-change event to a
// ChatEvent carrying ChatAgentChanged.
func agentChangedEventToProto(ac *chatbuffer.AgentChangedEvent) *apiv1.ChatEvent {
	if ac == nil {
		return nil
	}
	return &apiv1.ChatEvent{
		Event: &apiv1.ChatEvent_AgentChanged{
			AgentChanged: &apiv1.ChatAgentChanged{
				Page:             ac.Page,
				AgentId:          ac.AgentID,
				AgentDisplayName: ac.AgentDisplayName,
				SwitchedBy:       ac.SwitchedBy,
			},
		},
	}
}

// identityName extracts the caller's stable identity name from auth context
// (Tailscale LoginName, falling back to DisplayName; empty when anonymous).
func (*Server) identityName(ctx context.Context) string {
	identity := tailscale.IdentityFromContext(ctx)
	if identity == nil {
		return ""
	}
	if name := identity.LoginName(); name != "" {
		return name
	}
	return identity.DisplayName()
}

func toolCallEventToProto(tc *chatbuffer.ToolCallEvent) *apiv1.ChatEvent {
	return &apiv1.ChatEvent{
		Event: &apiv1.ChatEvent_ToolCall{
			ToolCall: &apiv1.ChatToolCall{
				MessageId:    tc.MessageID,
				ToolCallId:   tc.ToolCallID,
				Title:        tc.Title,
				Status:       tc.Status,
				Kind:         tc.Kind,
				Detail:       tc.Detail,
				Arguments:    tc.Arguments,
				Result:       tc.Result,
				ErrorMessage: tc.ErrorMessage,
			},
		},
	}
}

func turnStatusEventToProto(ts *chatbuffer.TurnStatusEvent) *apiv1.ChatEvent {
	return &apiv1.ChatEvent{
		Event: &apiv1.ChatEvent_TurnStatus{
			TurnStatus: &apiv1.ChatTurnStatus{
				Page:    ts.Page,
				Active:  ts.Active,
				Outcome: ts.Outcome,
			},
		},
	}
}

func clearedEventToProto(c *chatbuffer.ClearedEvent) *apiv1.ChatEvent {
	return &apiv1.ChatEvent{
		Event: &apiv1.ChatEvent_ChatCleared{
			ChatCleared: &apiv1.ChatCleared{
				Page: c.Page,
			},
		},
	}
}

func backgroundTaskEventToProto(bt *chatbuffer.BackgroundTaskEvent) *apiv1.ChatEvent {
	return &apiv1.ChatEvent{
		Event: &apiv1.ChatEvent_BackgroundTask{
			BackgroundTask: &apiv1.ChatBackgroundTask{
				MessageId:   bt.MessageID,
				ToolCallId:  bt.ToolCallID,
				Title:       bt.Title,
				Status:      bt.Status,
				Detail:      bt.Detail,
				StartedAtMs: bt.StartedAtMs,
			},
		},
	}
}

// planEventToProto converts a chatbuffer plan event to a ChatEvent.
func planEventToProto(plan *chatbuffer.PlanEvent) *apiv1.ChatEvent {
	if plan == nil {
		return nil
	}
	entries := make([]*apiv1.ChatPlanEntry, len(plan.Entries))
	for i, e := range plan.Entries {
		entries[i] = &apiv1.ChatPlanEntry{
			Content:  e.Content,
			Status:   e.Status,
			Priority: e.Priority,
		}
	}
	return &apiv1.ChatEvent{
		Event: &apiv1.ChatEvent_Plan{
			Plan: &apiv1.ChatPlan{
				MessageId: plan.MessageID,
				Entries:   entries,
			},
		},
	}
}

// injectedMemoriesEventToProto converts a chatbuffer injected-memories event to
// a ChatEvent carrying ChatInjectedMemories.
func injectedMemoriesEventToProto(event *chatbuffer.InjectedMemoriesEvent) *apiv1.ChatEvent {
	if event == nil {
		return nil
	}
	chunks := make([]*apiv1.InjectedMemoryChunk, len(event.Memories.Chunks))
	for i, ch := range event.Memories.Chunks {
		chunks[i] = &apiv1.InjectedMemoryChunk{
			Rank:         int32(ch.Rank),
			Identifier:   ch.Identifier,
			Title:        ch.Title,
			Score:        ch.Score,
			ChunkText:    ch.ChunkText,
			HeadingPath:  append([]string(nil), ch.HeadingPath...),
			HeadingSlug:  ch.HeadingSlug,
			ChunkOrdinal: int32(ch.ChunkOrdinal),
			ChunkCount:   int32(ch.ChunkCount),
		}
	}
	var indexReady *bool
	if event.Memories.IndexReady != nil {
		v := *event.Memories.IndexReady
		indexReady = &v
	}
	return &apiv1.ChatEvent{
		Event: &apiv1.ChatEvent_InjectedMemories{
			InjectedMemories: &apiv1.ChatInjectedMemories{
				MessageId:  event.MessageID,
				Query:      event.Memories.Query,
				Chunks:     chunks,
				IndexReady: indexReady,
				IsError:    event.Memories.IsError,
				Error:      event.Memories.Error,
			},
		},
	}
}

// permissionRequestEventToProto converts a chatbuffer permission-request event to a ChatEvent.
func permissionRequestEventToProto(req *chatbuffer.PermissionRequestEvent) *apiv1.ChatEvent {
	options := make([]*apiv1.ChatPermissionOption, len(req.Options))
	for i, opt := range req.Options {
		options[i] = &apiv1.ChatPermissionOption{
			OptionId:    opt.OptionID,
			Label:       opt.Label,
			Description: opt.Description,
		}
	}
	return &apiv1.ChatEvent{
		Event: &apiv1.ChatEvent_PermissionRequest{
			PermissionRequest: &apiv1.ChatPermissionRequest{
				RequestId:   req.RequestID,
				Page:        req.Page,
				Title:       req.Title,
				Description: req.Description,
				Options:     options,
			},
		},
	}
}

func bufferMessageToProto(msg *chatbuffer.Message) *apiv1.ChatMessage {
	var sender apiv1.Sender
	switch msg.Sender {
	case "user":
		sender = apiv1.Sender_USER
	case "assistant":
		sender = apiv1.Sender_ASSISTANT
	default:
		// Unknown sender values map to UNSPECIFIED to avoid silently misrepresenting data
		sender = apiv1.Sender_SENDER_UNSPECIFIED
	}

	reactions := make([]*apiv1.Reaction, len(msg.Reactions))
	for i, r := range msg.Reactions {
		reactions[i] = &apiv1.Reaction{
			Emoji:   r.Emoji,
			Reactor: r.Reactor,
		}
	}

	return &apiv1.ChatMessage{
		Id:         msg.ID,
		Sender:     sender,
		Content:    msg.Content,
		Timestamp:  timestamppb.New(msg.Timestamp),
		Page:       msg.Page,
		Sequence:   msg.Sequence,
		SenderName: msg.SenderName,
		ReplyToId:  msg.ReplyToID,
		Reactions:  reactions,

		AgentId:          msg.AgentID,
		AgentDisplayName: msg.AgentDisplayName,
	}
}

// GetChatStatus implements the GetChatStatus RPC.
// Returns whether a Claude channel subscriber is currently connected.
// If a page is specified, checks for page-specific subscribers.
// If page is empty, returns only pool connection status.
func (s *Server) GetChatStatus(_ context.Context, req *apiv1.GetChatStatusRequest) (*apiv1.GetChatStatusResponse, error) {
	resp := &apiv1.GetChatStatusResponse{
		PoolConnected: s.chatBufferManager.HasInstanceRequestSubscribers(),
	}

	if req.Page != "" {
		resp.Connected = s.chatBufferManager.HasPageChannelSubscriber(req.Page)
		resp.Starting = resp.PoolConnected && s.chatBufferManager.IsInstanceRequested(req.Page)
		effectiveID, effectiveName := s.chatBufferManager.EffectiveAgent(req.Page)
		resp.EffectiveAgentId = effectiveID
		resp.EffectiveAgentDisplayName = effectiveName
	}

	return resp, nil
}

// SubscribePageChatMessages implements the SubscribePageChatMessages RPC.
// Streams user messages for a specific page. Replays existing unprocessed user
// messages first, then streams new ones. This ensures the first message that
// triggered the instance spawn is delivered to the agent.
func (s *Server) SubscribePageChatMessages(req *apiv1.SubscribePageChatMessagesRequest, stream apiv1.ChatService_SubscribePageChatMessagesServer) error {
	if req.Page == "" {
		return status.Error(codes.InvalidArgument, errPageRequired)
	}

	// Use replay subscription to get existing messages + new ones atomically
	existingMessages, msgChan, unsubscribe := s.chatBufferManager.SubscribeToPageChannelWithReplay(req.Page)
	defer unsubscribe()

	// Flush HTTP response headers immediately so Connect/HTTP clients establish
	// the stream promptly even when no replayable user message is buffered.
	if err := stream.SendHeader(nil); err != nil {
		return err
	}

	// Replay only the last user message — this is the one that triggered the
	// instance spawn. Replaying all messages would cause the agent to re-process
	// the entire conversation history from the buffer.
	for i := len(existingMessages) - 1; i >= 0; i-- {
		if existingMessages[i].Sender == "user" {
			protoMsg := bufferMessageToProto(existingMessages[i])
			if err := stream.Send(protoMsg); err != nil {
				return err
			}
			break
		}
	}

	for {
		select {
		case msg, ok := <-msgChan:
			if !ok {
				return nil
			}

			protoMsg := bufferMessageToProto(msg)
			if err := stream.Send(protoMsg); err != nil {
				return err
			}

		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

// GetChatMessages implements the GetChatMessages RPC.
// Returns recent messages from a page's chat buffer, oldest first, skipping
// synthetic agent_changed records. Called by the pool daemon at
// instance-spawn for transcript hand-off to a newly-bound agent.
func (s *Server) GetChatMessages(_ context.Context, req *apiv1.GetChatMessagesRequest) (*apiv1.GetChatMessagesResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}

	all := s.chatBufferManager.GetMessages(req.Page)
	// Filter synthetics; they are transcript events for humans, not agent context.
	realMessages := make([]*chatbuffer.Message, 0, len(all))
	for _, msg := range all {
		if msg.Sender == chatbuffer.SenderAgentChanged {
			continue
		}
		realMessages = append(realMessages, msg)
	}

	if req.Limit > 0 && len(realMessages) > int(req.Limit) {
		realMessages = realMessages[len(realMessages)-int(req.Limit):]
	}

	out := make([]*apiv1.ChatMessage, len(realMessages))
	for i, msg := range realMessages {
		out[i] = bufferMessageToProto(msg)
	}
	return &apiv1.GetChatMessagesResponse{Messages: out}, nil
}

// SubscribeInstanceRequests implements the SubscribeInstanceRequests RPC.
// Streams page names that need a Claude instance spawned. Used by the pool daemon.
// When the stream ends in any way, the pool-registered agents are marked
// unavailable in the inventory: a dead pool connection must grey the ACP
// entries (registration-driven availability, issue #1276 design), exactly as
// the pool re-registers on every reconnect.
func (s *Server) SubscribeInstanceRequests(_ *apiv1.SubscribeInstanceRequestsRequest, stream apiv1.ChatService_SubscribeInstanceRequestsServer) error {
	pageChan, unsubscribe := s.chatBufferManager.SubscribeToInstanceRequests()
	defer unsubscribe()
	defer s.agentInventoryPoolDisconnected()

	// Flush HTTP response headers immediately so Connect/HTTP clients (whose
	// CallServerStream blocks synchronously in http.Client.Do until headers
	// arrive) establish the stream promptly instead of hanging while idle.
	if err := stream.SendHeader(nil); err != nil {
		return err
	}

	for {
		select {
		case page, ok := <-pageChan:
			if !ok {
				return nil
			}

			if err := stream.Send(&apiv1.InstanceRequest{Page: page}); err != nil {
				return err
			}

		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

// agentInventoryPoolDisconnected reports the pool disconnection to the
// agent inventory when one is wired. Best-effort: an unwired inventory
// (tests, minimal builds) contributes no availability state.
func (s *Server) agentInventoryPoolDisconnected() {
	if reg, ok := s.agentInventory.(interface{ PoolDisconnected() }); ok {
		reg.PoolDisconnected()
	}
}

// CancelAgentPrompt implements the CancelAgentPrompt RPC.
// Cancels an in-progress agent prompt for a page.
func (s *Server) CancelAgentPrompt(_ context.Context, req *apiv1.CancelAgentPromptRequest) (*apiv1.CancelAgentPromptResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}

	s.chatBufferManager.CancelPage(req.Page)
	return &apiv1.CancelAgentPromptResponse{}, nil
}

// SubscribePageCancellations implements the SubscribePageCancellations RPC.
// Streams a signal when CancelAgentPrompt is called for the subscribed page.
func (s *Server) SubscribePageCancellations(req *apiv1.SubscribePageCancellationsRequest, stream apiv1.ChatService_SubscribePageCancellationsServer) error {
	if req.Page == "" {
		return status.Error(codes.InvalidArgument, errPageRequired)
	}

	cancelChan, unsubscribe := s.chatBufferManager.SubscribeToCancellation(req.Page)
	defer func() { unsubscribe() }()

	// Flush HTTP response headers immediately so Connect/HTTP clients establish
	// the stream promptly while waiting for cancellation signals.
	if err := stream.SendHeader(nil); err != nil {
		return err
	}

	for {
		select {
		case _, ok := <-cancelChan:
			if !ok {
				return nil
			}

			if err := stream.Send(&apiv1.PageCancellation{}); err != nil {
				return err
			}

			// Re-subscribe after receiving a signal (one-shot channel)
			unsubscribe()
			cancelChan, unsubscribe = s.chatBufferManager.SubscribeToCancellation(req.Page)

		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

// SendToolCallNotification implements the SendToolCallNotification RPC.
// Broadcasts a tool call event to all page subscribers.
func (s *Server) SendToolCallNotification(_ context.Context, req *apiv1.SendToolCallNotificationRequest) (*apiv1.SendToolCallNotificationResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}
	if req.MessageId == "" {
		return nil, status.Error(codes.InvalidArgument, errMessageIDRequired)
	}

	s.chatBufferManager.NotifyToolCall(req.Page, chatbuffer.ToolCallEvent{
		MessageID:    req.MessageId,
		ToolCallID:   req.ToolCallId,
		Title:        req.Title,
		Status:       req.Status,
		Kind:         req.Kind,
		Detail:       req.Detail,
		Arguments:    req.Arguments,
		Result:       req.Result,
		ErrorMessage: req.ErrorMessage,
	})

	// Promotion tracking: auto-promote long-running tool calls to background tasks
	isLive := req.Status == "pending" || req.Status == "in_progress"
	isTerminal := req.Status == "completed" || req.Status == "failed"

	if isLive && s.ToolCallPromoter != nil {
		s.ToolCallPromoter.TrackStart(s.chatBufferManager, req.ToolCallId, req.MessageId, req.Page, req.Title, req.Kind, req.Detail)
	}
	if isTerminal && s.ToolCallPromoter != nil {
		s.ToolCallPromoter.TrackComplete(s.chatBufferManager, req.ToolCallId, req.Status, req.Detail)
	}

	return &apiv1.SendToolCallNotificationResponse{}, nil
}

// SendPlanNotification implements the SendPlanNotification RPC.
// Broadcasts an execution-plan update to all page subscribers.
func (s *Server) SendPlanNotification(_ context.Context, req *apiv1.SendPlanNotificationRequest) (*apiv1.SendPlanNotificationResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}
	if req.MessageId == "" {
		return nil, status.Error(codes.InvalidArgument, errMessageIDRequired)
	}

	entries := make([]chatbuffer.PlanEntry, len(req.Entries))
	for i, e := range req.Entries {
		entries[i] = chatbuffer.PlanEntry{
			Content:  e.GetContent(),
			Status:   e.GetStatus(),
			Priority: e.GetPriority(),
		}
	}
	s.chatBufferManager.NotifyPlan(req.Page, chatbuffer.PlanEvent{
		MessageID: req.MessageId,
		Entries:   entries,
	})
	return &apiv1.SendPlanNotificationResponse{}, nil
}

// SendInjectedMemoriesNotification implements the SendInjectedMemoriesNotification RPC.
// Broadcasts the harness-injected memory payload for a turn to all page subscribers.
func (s *Server) SendInjectedMemoriesNotification(_ context.Context, req *apiv1.SendInjectedMemoriesNotificationRequest) (*apiv1.SendInjectedMemoriesNotificationResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}
	if req.MessageId == "" {
		return nil, status.Error(codes.InvalidArgument, errMessageIDRequired)
	}

	chunks := make([]chatbuffer.InjectedMemoryChunk, 0, len(req.GetChunks()))
	for _, ch := range req.GetChunks() {
		if ch == nil {
			continue
		}
		chunks = append(chunks, chatbuffer.InjectedMemoryChunk{
			Rank:         int(ch.GetRank()),
			Identifier:   ch.GetIdentifier(),
			Title:        ch.GetTitle(),
			Score:        ch.GetScore(),
			ChunkText:    ch.GetChunkText(),
			HeadingPath:  append([]string(nil), ch.GetHeadingPath()...),
			HeadingSlug:  ch.GetHeadingSlug(),
			ChunkOrdinal: int(ch.GetChunkOrdinal()),
			ChunkCount:   int(ch.GetChunkCount()),
		})
	}
	var indexReady *bool
	if req.IndexReady != nil {
		v := *req.IndexReady
		indexReady = &v
	}
	s.chatBufferManager.NotifyInjectedMemories(req.Page, chatbuffer.InjectedMemoriesEvent{
		MessageID: req.MessageId,
		Memories: chatbuffer.InjectedMemories{
			Query:      req.GetQuery(),
			Chunks:     chunks,
			IndexReady: indexReady,
			IsError:    req.GetIsError(),
			Error:      req.GetError(),
		},
	})
	return &apiv1.SendInjectedMemoriesNotificationResponse{}, nil
}

// SendTurnStatus implements the SendTurnStatus RPC.
// Broadcasts whether an agent turn is active on a page to all page subscribers.
func (s *Server) SendTurnStatus(_ context.Context, req *apiv1.SendTurnStatusRequest) (*apiv1.SendTurnStatusResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}

	if req.Outcome != "" {
		if outcomeNotifier, ok := s.chatBufferManager.(interface {
			NotifyTurnStatusWithOutcome(page string, active bool, outcome string)
		}); ok {
			outcomeNotifier.NotifyTurnStatusWithOutcome(req.Page, req.Active, req.Outcome)
			return &apiv1.SendTurnStatusResponse{}, nil
		}
	}
	s.chatBufferManager.NotifyTurnStatus(req.Page, req.Active)
	return &apiv1.SendTurnStatusResponse{}, nil
}

// RespondToPermission implements the RespondToPermission RPC.
// Called by the frontend when the user responds to a permission request.
func (s *Server) RespondToPermission(_ context.Context, req *apiv1.RespondToPermissionRequest) (*apiv1.RespondToPermissionResponse, error) {
	if req.RequestId == "" {
		return nil, status.Error(codes.InvalidArgument, "request_id is required")
	}
	// Empty selected_option_id means cancelled/denied per proto contract
	s.chatBufferManager.RespondToPermission(req.RequestId, req.SelectedOptionId)
	return &apiv1.RespondToPermissionResponse{}, nil
}

// RequestPermissionFromUser implements the RequestPermissionFromUser RPC.
// Called by the pool daemon to forward a permission request to the user.
// Blocks until the user responds via RespondToPermission.
func (s *Server) RequestPermissionFromUser(ctx context.Context, req *apiv1.RequestPermissionFromUserRequest) (*apiv1.RequestPermissionFromUserResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, errPageRequired)
	}
	if req.RequestId == "" {
		return nil, status.Error(codes.InvalidArgument, "request_id is required")
	}

	// Convert proto options to buffer options
	opts := make([]chatbuffer.PermissionOption, len(req.Options))
	for i, o := range req.Options {
		opts[i] = chatbuffer.PermissionOption{
			OptionID:    o.OptionId,
			Label:       o.Label,
			Description: o.Description,
		}
	}

	// This blocks until the user responds
	selectedID := s.chatBufferManager.RequestPermission(ctx, req.Page, req.RequestId, req.Title, req.Description, opts)

	return &apiv1.RequestPermissionFromUserResponse{
		SelectedOptionId: selectedID,
	}, nil
}

// GetChatAttachment implements the GetChatAttachment RPC.
// Returns attachment bytes by ID so the pool daemon can forward them to the
// agent as image content blocks without requiring a session credential.
func (s *Server) GetChatAttachment(_ context.Context, req *apiv1.GetChatAttachmentRequest) (*apiv1.GetChatAttachmentResponse, error) {
	if req.Id == "" {
		return nil, status.Error(codes.InvalidArgument, "id is required")
	}

	if s.chatAttachmentStore == nil {
		return nil, status.Error(codes.Unavailable, "chat attachment store not configured")
	}

	attachment, err := s.chatAttachmentStore.Get(req.Id)
	if err != nil {
		if errors.Is(err, chatattachment.ErrNotFound) {
			return nil, status.Errorf(codes.NotFound, "attachment not found: %s", req.Id)
		}
		if errors.Is(err, chatattachment.ErrInvalidID) {
			return nil, status.Errorf(codes.InvalidArgument, "invalid attachment ID: %s", req.Id)
		}
		return nil, status.Errorf(codes.Internal, "failed to get attachment: %v", err)
	}

	return &apiv1.GetChatAttachmentResponse{
		Data:     attachment.Data,
		MimeType: attachment.MIMEType,
	}, nil
}
