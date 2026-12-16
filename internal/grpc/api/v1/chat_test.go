//revive:disable:dot-imports
package v1_test

import (
	"context"
	"errors"
	"sync"
	"time"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/chatattachment"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	wikiserver "github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// fakeAttachmentStore is a controllable ChatAttachmentRetriever for handler testing.
type fakeAttachmentStore struct {
	attachment   *chatattachment.Attachment
	notFoundErr  bool
	invalidIDErr bool
}

func (f *fakeAttachmentStore) Get(_ string) (*chatattachment.Attachment, error) {
	if f.notFoundErr {
		return nil, chatattachment.ErrNotFound
	}
	if f.invalidIDErr {
		return nil, chatattachment.ErrInvalidID
	}
	return f.attachment, nil
}

// mockChatBufferManager is a test implementation of ChatBufferManager.
type mockChatBufferManager struct {
	mu                  sync.Mutex
	messages            map[string][]*chatbuffer.Message
	pageSubscribers     map[string][]chan chatbuffer.Event
	addUserMessageError error
	addAssistantError   error
	editMessageError    error
	addReactionError    error

	// Tracking fields for new handler tests
	notifyToolCallCalls         []notifyToolCallArgs
	notifyBackgroundTaskCalls   []notifyBackgroundTaskArgs
	notifyPlanCalls             []notifyPlanArgs
	notifyInjectedMemoriesCalls []notifyInjectedMemoriesArgs
	notifyTurnStatusCalls       []turnStatusArgs
	clearPageCalls              []string
	cancelPageCalls             []string
	respondToPermissionCalls    []respondToPermissionArgs
	requestPermissionCalls      []requestPermissionArgs
	requestPermissionResponse   string

	// Configurable return values for status methods
	hasPageChannelSubscriberVal     bool
	hasInstanceRequestSubscriberVal bool
	isInstanceRequestedVal          bool

	// Configurable replay messages for SubscribeToPageChannelWithReplay
	pageChannelReplayMessages []*chatbuffer.Message
	pageChannelChan           chan *chatbuffer.Message

	// Configurable cancellation channels for SubscribeToCancellation
	cancellationChans []chan struct{}

	// Configurable pending permissions for GetPendingPermissionsForPage
	pendingPermissions map[string][]*chatbuffer.PermissionRequestEvent

	// Configurable pre-built instance requests channel (e.g. pre-closed for !ok path)
	instanceRequestsChan chan string

	// Configurable event channel to return from SubscribeToPageWithReplay
	subscribeWithReplayEventChan chan chatbuffer.Event
}

type notifyToolCallArgs struct {
	page, messageID, toolCallID, title, toolStatus, kind, detail string
}

type notifyBackgroundTaskArgs struct {
	page   string
	bgTask chatbuffer.BackgroundTaskEvent
}

type notifyPlanArgs struct {
	page string
	plan chatbuffer.PlanEvent
}

type notifyInjectedMemoriesArgs struct {
	page  string
	event chatbuffer.InjectedMemoriesEvent
}

type turnStatusArgs struct {
	page   string
	active bool
}

type respondToPermissionArgs struct {
	requestID, selectedOptionID string
}

type requestPermissionArgs struct {
	page, requestID, title, description string
	options                             []chatbuffer.PermissionOption
}

func newMockChatBufferManager() *mockChatBufferManager {
	return &mockChatBufferManager{
		messages:           make(map[string][]*chatbuffer.Message),
		pageSubscribers:    make(map[string][]chan chatbuffer.Event),
		pendingPermissions: make(map[string][]*chatbuffer.PermissionRequestEvent),
	}
}

// sendEventToPage sends an event to all page subscribers (for testing)
func (m *mockChatBufferManager) sendEventToPage(page string, event chatbuffer.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sendEventToPageLocked(page, event)
}

func (m *mockChatBufferManager) sendEventToPageLocked(page string, event chatbuffer.Event) {
	for _, ch := range m.pageSubscribers[page] {
		select {
		case ch <- event:
		default:
		}
	}
}

func (m *mockChatBufferManager) AddUserMessage(page, content, senderName string) (string, error) {
	if m.addUserMessageError != nil {
		return "", m.addUserMessageError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	messageID := "test-message-id"
	msg := &chatbuffer.Message{
		ID:         messageID,
		Sender:     "user",
		Content:    content,
		Page:       page,
		SenderName: senderName,
		Reactions:  []chatbuffer.Reaction{},
	}

	m.messages[page] = append(m.messages[page], msg)

	// Notify page subscribers
	event := chatbuffer.Event{
		Type:    chatbuffer.EventTypeNewMessage,
		Message: msg,
	}
	for _, ch := range m.pageSubscribers[page] {
		select {
		case ch <- event:
		default:
		}
	}

	return messageID, nil
}

func (m *mockChatBufferManager) AddAssistantMessage(page, content, replyToID, agentID, agentDisplayName string) (string, error) {
	if m.addAssistantError != nil {
		return "", m.addAssistantError
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	messageID := "assistant-message-id"
	msg := &chatbuffer.Message{
		ID:         messageID,
		Sender:     "assistant",
		Content:    content,
		Page:       page,
		SenderName: "Claude",
		ReplyToID:  replyToID,
		Reactions:  []chatbuffer.Reaction{},

		AgentID:          agentID,
		AgentDisplayName: agentDisplayName,
	}

	m.messages[page] = append(m.messages[page], msg)

	// Notify page subscribers
	event := chatbuffer.Event{
		Type:    chatbuffer.EventTypeNewMessage,
		Message: msg,
	}
	for _, ch := range m.pageSubscribers[page] {
		select {
		case ch <- event:
		default:
		}
	}

	return messageID, nil
}

func (*mockChatBufferManager) NotifyAgentChanged(_, _, _, _ string) {}

func (*mockChatBufferManager) NotifyAgentAttached(_, _, _ string) {}

func (*mockChatBufferManager) EffectiveAgent(string) (agentID string, displayName string) {
	return "", ""
}

func (m *mockChatBufferManager) EditMessage(messageID, newContent string, _ bool) error {
	if m.editMessageError != nil {
		return m.editMessageError
	}
	return nil
}

func (m *mockChatBufferManager) AddReaction(messageID, emoji, reactor string) error {
	if m.addReactionError != nil {
		return m.addReactionError
	}
	return nil
}

func (m *mockChatBufferManager) ClearPage(page string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.clearPageCalls = append(m.clearPageCalls, page)
	m.messages[page] = nil
	m.sendEventToPageLocked(page, chatbuffer.Event{
		Type: chatbuffer.EventTypeCleared,
		Cleared: &chatbuffer.ClearedEvent{
			Page: page,
		},
	})
}

func (m *mockChatBufferManager) GetMessages(page string) []*chatbuffer.Message {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.messages[page]
}

func (m *mockChatBufferManager) SubscribeToPage(page string) (<-chan chatbuffer.Event, func()) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ch := make(chan chatbuffer.Event, 10)
	m.pageSubscribers[page] = append(m.pageSubscribers[page], ch)

	unsubscribe := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		for i, subscriber := range m.pageSubscribers[page] {
			if subscriber == ch {
				m.pageSubscribers[page] = append(m.pageSubscribers[page][:i], m.pageSubscribers[page][i+1:]...)
				close(ch)
				break
			}
		}
	}

	return ch, unsubscribe
}

func (m *mockChatBufferManager) SubscribeToPageWithReplay(page string) ([]*chatbuffer.Message, <-chan chatbuffer.Event, func()) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// If a pre-configured channel is set (e.g. pre-closed), use it directly
	if m.subscribeWithReplayEventChan != nil {
		ch := m.subscribeWithReplayEventChan
		messages := m.messages[page]
		return messages, ch, func() {}
	}

	// Subscribe first
	ch := make(chan chatbuffer.Event, 10)
	m.pageSubscribers[page] = append(m.pageSubscribers[page], ch)

	// Return existing messages
	messages := m.messages[page]

	unsubscribe := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		for i, subscriber := range m.pageSubscribers[page] {
			if subscriber == ch {
				m.pageSubscribers[page] = append(m.pageSubscribers[page][:i], m.pageSubscribers[page][i+1:]...)
				close(ch)
				break
			}
		}
	}

	return messages, ch, unsubscribe
}

func (m *mockChatBufferManager) SubscribeToPageChannelWithReplay(string) ([]*chatbuffer.Message, <-chan *chatbuffer.Message, func()) {
	if m.pageChannelChan != nil {
		return m.pageChannelReplayMessages, m.pageChannelChan, func() {
			// no-op: no cleanup needed for this pre-configured mock channel
		}
	}
	ch := make(chan *chatbuffer.Message, 10)
	return m.pageChannelReplayMessages, ch, func() { close(ch) }
}

func (*mockChatBufferManager) SubscribeToPageChannel(string) (<-chan *chatbuffer.Message, func()) {
	ch := make(chan *chatbuffer.Message, 10)
	return ch, func() { close(ch) }
}

func (m *mockChatBufferManager) HasPageChannelSubscriber(string) bool {
	return m.hasPageChannelSubscriberVal
}

func (*mockChatBufferManager) RequestInstance(string) {
	// no-op: satisfies interface; mock does not manage chat instances
}

func (m *mockChatBufferManager) SubscribeToInstanceRequests() (<-chan string, func()) {
	if m.instanceRequestsChan != nil {
		ch := m.instanceRequestsChan
		return ch, func() {}
	}
	ch := make(chan string, 10)
	return ch, func() { close(ch) }
}

func (m *mockChatBufferManager) HasInstanceRequestSubscribers() bool {
	return m.hasInstanceRequestSubscriberVal
}

func (m *mockChatBufferManager) IsInstanceRequested(string) bool {
	return m.isInstanceRequestedVal
}

func (m *mockChatBufferManager) NotifyToolCall(page string, tc chatbuffer.ToolCallEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifyToolCallCalls = append(m.notifyToolCallCalls, notifyToolCallArgs{page, tc.MessageID, tc.ToolCallID, tc.Title, tc.Status, tc.Kind, tc.Detail})
}

func (m *mockChatBufferManager) NotifyBackgroundTask(page string, bgTask chatbuffer.BackgroundTaskEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifyBackgroundTaskCalls = append(m.notifyBackgroundTaskCalls, notifyBackgroundTaskArgs{page, bgTask})
}

func (m *mockChatBufferManager) NotifyPlan(page string, plan chatbuffer.PlanEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifyPlanCalls = append(m.notifyPlanCalls, notifyPlanArgs{page, plan})
}

func (m *mockChatBufferManager) NotifyInjectedMemories(page string, event chatbuffer.InjectedMemoriesEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifyInjectedMemoriesCalls = append(m.notifyInjectedMemoriesCalls, notifyInjectedMemoriesArgs{page, event})
}

func (m *mockChatBufferManager) NotifyTurnStatus(page string, active bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifyTurnStatusCalls = append(m.notifyTurnStatusCalls, turnStatusArgs{page, active})
}

func (m *mockChatBufferManager) CancelPage(page string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelPageCalls = append(m.cancelPageCalls, page)
	return true
}

func (m *mockChatBufferManager) SubscribeToCancellation(string) (<-chan struct{}, func()) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.cancellationChans) > 0 {
		ch := m.cancellationChans[0]
		m.cancellationChans = m.cancellationChans[1:]
		return ch, func() {
			// no-op: no cleanup needed for this pre-created mock cancellation channel
		}
	}

	ch := make(chan struct{}, 1)
	return ch, func() {
		// no-op: no cleanup needed for this ad-hoc mock cancellation channel
	}
}

func (*mockChatBufferManager) EmitPermissionRequest(string, *chatbuffer.PermissionRequestEvent) {
	// no-op: satisfies interface; test mock does not emit permission request events
}

func (m *mockChatBufferManager) RespondToPermission(requestID, selectedOptionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.respondToPermissionCalls = append(m.respondToPermissionCalls, respondToPermissionArgs{requestID, selectedOptionID})
}

func (m *mockChatBufferManager) GetPendingPermissionsForPage(page string) []*chatbuffer.PermissionRequestEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pendingPermissions[page]
}

func (m *mockChatBufferManager) pageSubscriberCount(page string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pageSubscribers[page])
}

// mockChatStreamServer is a mock for testing SubscribeChat.
type mockChatStreamServer struct {
	mu               sync.Mutex
	events           []*apiv1.ChatEvent
	sendErr          error
	sendHeaderErr    error
	sendHeaderCalled bool
	contextDone      bool
}

func (m *mockChatStreamServer) Send(event *apiv1.ChatEvent) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, event)
	return nil
}

func (m *mockChatStreamServer) GetEventCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.events)
}

func (m *mockChatStreamServer) GetEvents() []*apiv1.ChatEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]*apiv1.ChatEvent, len(m.events))
	copy(result, m.events)
	return result
}

func (m *mockChatStreamServer) Context() context.Context {
	if m.contextDone {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx
	}
	return context.Background()
}

func (*mockChatStreamServer) SetHeader(metadata.MD) error { return nil }
func (m *mockChatStreamServer) SendHeader(metadata.MD) error {
	m.mu.Lock()
	m.sendHeaderCalled = true
	m.mu.Unlock()
	return m.sendHeaderErr
}
func (*mockChatStreamServer) SetTrailer(metadata.MD) {
	// No-op test stub — not needed for this test scenario
}
func (*mockChatStreamServer) SendMsg(any) error { return nil }
func (*mockChatStreamServer) RecvMsg(any) error { return nil }

// mockChatMessagesStreamServer is a mock for testing SubscribePageChatMessages.
type mockChatMessagesStreamServer struct {
	mu               sync.Mutex
	messages         []*apiv1.ChatMessage
	sendErr          error
	sendHeaderErr    error
	sendHeaderCalled bool
	contextDone      bool
}

func (m *mockChatMessagesStreamServer) Send(msg *apiv1.ChatMessage) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages = append(m.messages, msg)
	return nil
}

func (m *mockChatMessagesStreamServer) GetMessageCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.messages)
}

func (m *mockChatMessagesStreamServer) Context() context.Context {
	if m.contextDone {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx
	}
	return context.Background()
}

func (*mockChatMessagesStreamServer) SetHeader(metadata.MD) error { return nil }
func (m *mockChatMessagesStreamServer) SendHeader(metadata.MD) error {
	m.mu.Lock()
	m.sendHeaderCalled = true
	m.mu.Unlock()
	return m.sendHeaderErr
}
func (*mockChatMessagesStreamServer) SetTrailer(metadata.MD) {
	// No-op test stub — not needed for this test scenario
}
func (*mockChatMessagesStreamServer) SendMsg(any) error { return nil }
func (*mockChatMessagesStreamServer) RecvMsg(any) error { return nil }

// mockInstanceRequestStreamServer mocks the SubscribeInstanceRequests stream server.
type mockInstanceRequestStreamServer struct {
	mu               sync.Mutex
	requests         []*apiv1.InstanceRequest
	sendErr          error
	sendHeaderErr    error
	sendHeaderCalled bool
	contextDone      bool
}

func (m *mockInstanceRequestStreamServer) Send(req *apiv1.InstanceRequest) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, req)
	return nil
}

func (m *mockInstanceRequestStreamServer) Context() context.Context {
	if m.contextDone {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx
	}
	return context.Background()
}

func (*mockInstanceRequestStreamServer) SetHeader(metadata.MD) error { return nil }
func (m *mockInstanceRequestStreamServer) SendHeader(metadata.MD) error {
	m.mu.Lock()
	m.sendHeaderCalled = true
	m.mu.Unlock()
	return m.sendHeaderErr
}
func (*mockInstanceRequestStreamServer) SetTrailer(metadata.MD) {
	// No-op test stub — not needed for this test scenario
}
func (*mockInstanceRequestStreamServer) SendMsg(any) error { return nil }
func (*mockInstanceRequestStreamServer) RecvMsg(any) error { return nil }

// mockCancellationStreamServer mocks the SubscribePageCancellations stream server.
type mockCancellationStreamServer struct {
	mu               sync.Mutex
	cancellations    []*apiv1.PageCancellation
	sendErr          error
	sendHeaderErr    error
	sendHeaderCalled bool
	ctx              context.Context
	ctxCancel        context.CancelFunc
}

func newMockCancellationStreamServer() *mockCancellationStreamServer {
	ctx, cancel := context.WithCancel(context.Background())
	return &mockCancellationStreamServer{
		ctx:       ctx,
		ctxCancel: cancel,
	}
}

func (m *mockCancellationStreamServer) Send(msg *apiv1.PageCancellation) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancellations = append(m.cancellations, msg)
	return nil
}

func (m *mockCancellationStreamServer) GetCancellationCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.cancellations)
}

func (m *mockCancellationStreamServer) Context() context.Context {
	return m.ctx
}

func (*mockCancellationStreamServer) SetHeader(metadata.MD) error { return nil }
func (m *mockCancellationStreamServer) SendHeader(metadata.MD) error {
	m.mu.Lock()
	m.sendHeaderCalled = true
	m.mu.Unlock()
	return m.sendHeaderErr
}
func (*mockCancellationStreamServer) SetTrailer(metadata.MD) {
	// No-op test stub — not needed for this test scenario
}
func (*mockCancellationStreamServer) SendMsg(any) error { return nil }
func (*mockCancellationStreamServer) RecvMsg(any) error { return nil }

var _ = Describe("ChatService", func() {
	var (
		server      *v1.Server
		ctx         context.Context
		chatManager *mockChatBufferManager
	)

	BeforeEach(func() {
		ctx = context.Background()
		chatManager = newMockChatBufferManager()

		var err error
		server, err = v1.NewServer(
			v1.BuildInfo{Commit: "test-commit", BuildTime: time.Now()},
			noOpPageReaderMutator{},
			noOpBleveIndexQueryer{},
			noOpFrontmatterIndexQueryer{},
			lumber.NewConsoleLogger(lumber.WARN),
			chatManager,
			noOpPageOpener{},
		)
		Expect(err).NotTo(HaveOccurred())
	})

	Describe("SendMessage", func() {
		When("sending a valid user message", func() {
			var (
				req  *apiv1.SendChatMessageRequest
				resp *apiv1.SendChatMessageResponse
				err  error
			)

			BeforeEach(func() {
				req = &apiv1.SendChatMessageRequest{
					Page:    "test-page",
					Content: "Hello, world!",
				}

				resp, err = server.SendMessage(ctx, req)
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a message ID", func() {
				Expect(resp.MessageId).NotTo(BeEmpty())
			})
		})

		When("page is empty", func() {
			var (
				req *apiv1.SendChatMessageRequest
				err error
			)

			BeforeEach(func() {
				req = &apiv1.SendChatMessageRequest{
					Page:    "",
					Content: "Hello",
				}

				_, err = server.SendMessage(ctx, req)
			})

			It("should return InvalidArgument error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("content is empty", func() {
			var (
				req *apiv1.SendChatMessageRequest
				err error
			)

			BeforeEach(func() {
				req = &apiv1.SendChatMessageRequest{
					Page:    "test-page",
					Content: "",
				}

				_, err = server.SendMessage(ctx, req)
			})

			It("should return InvalidArgument error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("no agent subscribers are connected", func() {
			var (
				req *apiv1.SendChatMessageRequest
				err error
			)

			BeforeEach(func() {
				chatManager.addUserMessageError = chatbuffer.ErrNoSubscribers

				req = &apiv1.SendChatMessageRequest{
					Page:    "test-page",
					Content: "Hello",
				}

				_, err = server.SendMessage(ctx, req)
			})

			It("should return Unavailable error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Unavailable))
				Expect(st.Message()).To(ContainSubstring("no agent subscriber connected"))
			})
		})

		When("buffer manager returns an unexpected internal error", func() {
			var err error

			BeforeEach(func() {
				chatManager.addUserMessageError = errors.New("unexpected storage failure")

				_, err = server.SendMessage(ctx, &apiv1.SendChatMessageRequest{
					Page:    "test-page",
					Content: "Hello",
				})
			})

			It("should return Internal error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
				Expect(st.Message()).To(ContainSubstring("failed to add message"))
			})
		})

		When("Tailscale identity with LoginName is in context", func() {
			var (
				resp *apiv1.SendChatMessageResponse
				err  error
			)

			BeforeEach(func() {
				identity := tailscale.NewIdentity("alice@example.com", "Alice", "node-1")
				ctxWithIdentity := tailscale.ContextWithIdentity(ctx, identity)

				resp, err = server.SendMessage(ctxWithIdentity, &apiv1.SendChatMessageRequest{
					Page:    "test-page",
					Content: "Hello from alice",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a message ID", func() {
				Expect(resp.MessageId).NotTo(BeEmpty())
			})
		})

		When("Tailscale identity has only DisplayName (no LoginName)", func() {
			var (
				resp *apiv1.SendChatMessageResponse
				err  error
			)

			BeforeEach(func() {
				identity := tailscale.NewIdentity("", "Bob", "node-2")
				ctxWithIdentity := tailscale.ContextWithIdentity(ctx, identity)

				resp, err = server.SendMessage(ctxWithIdentity, &apiv1.SendChatMessageRequest{
					Page:    "test-page",
					Content: "Hello from bob",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a message ID", func() {
				Expect(resp.MessageId).NotTo(BeEmpty())
			})
		})

		When("pool daemon is connected but no per-page subscriber exists after successful send", func() {
			var (
				resp *apiv1.SendChatMessageResponse
				err  error
			)

			BeforeEach(func() {
				chatManager.hasInstanceRequestSubscriberVal = true
				chatManager.hasPageChannelSubscriberVal = false

				resp, err = server.SendMessage(ctx, &apiv1.SendChatMessageRequest{
					Page:    "test-page",
					Content: "Hello",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a message ID", func() {
				Expect(resp.MessageId).NotTo(BeEmpty())
			})
		})
	})

	Describe("SendChatReply", func() {
		When("sending a valid assistant reply", func() {
			var (
				req  *apiv1.SendChatReplyRequest
				resp *apiv1.SendChatReplyResponse
				err  error
			)

			BeforeEach(func() {
				req = &apiv1.SendChatReplyRequest{
					Page:      "test-page",
					Content:   "Hello from Claude!",
					ReplyToId: "parent-message-id",
				}

				resp, err = server.SendChatReply(ctx, req)
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a message ID", func() {
				Expect(resp.MessageId).NotTo(BeEmpty())
			})
		})

		When("page is empty", func() {
			var (
				req *apiv1.SendChatReplyRequest
				err error
			)

			BeforeEach(func() {
				req = &apiv1.SendChatReplyRequest{
					Page:    "",
					Content: "Hello",
				}

				_, err = server.SendChatReply(ctx, req)
			})

			It("should return InvalidArgument error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("content is empty", func() {
			var (
				req *apiv1.SendChatReplyRequest
				err error
			)

			BeforeEach(func() {
				req = &apiv1.SendChatReplyRequest{
					Page:    "test-page",
					Content: "",
				}

				_, err = server.SendChatReply(ctx, req)
			})

			It("should return InvalidArgument error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("buffer manager returns an internal error", func() {
			var err error

			BeforeEach(func() {
				chatManager.addAssistantError = errors.New("storage failure")

				_, err = server.SendChatReply(ctx, &apiv1.SendChatReplyRequest{
					Page:    "test-page",
					Content: "Hello",
				})
			})

			It("should return Internal error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
				Expect(st.Message()).To(ContainSubstring("failed to add reply"))
			})
		})
	})

	Describe("EditChatMessage", func() {
		When("editing an existing message", func() {
			var (
				req  *apiv1.EditChatMessageRequest
				resp *apiv1.EditChatMessageResponse
				err  error
			)

			BeforeEach(func() {
				req = &apiv1.EditChatMessageRequest{
					MessageId:  "message-123",
					NewContent: "Updated content",
				}

				resp, err = server.EditChatMessage(ctx, req)
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})
		})

		When("message_id is empty", func() {
			var (
				req *apiv1.EditChatMessageRequest
				err error
			)

			BeforeEach(func() {
				req = &apiv1.EditChatMessageRequest{
					MessageId:  "",
					NewContent: "Updated",
				}

				_, err = server.EditChatMessage(ctx, req)
			})

			It("should return InvalidArgument error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("new_content is empty", func() {
			var (
				req *apiv1.EditChatMessageRequest
				err error
			)

			BeforeEach(func() {
				req = &apiv1.EditChatMessageRequest{
					MessageId:  "message-123",
					NewContent: "",
				}

				_, err = server.EditChatMessage(ctx, req)
			})

			It("should return InvalidArgument error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("message is not found", func() {
			var (
				req *apiv1.EditChatMessageRequest
				err error
			)

			BeforeEach(func() {
				chatManager.editMessageError = chatbuffer.ErrMessageNotFound

				req = &apiv1.EditChatMessageRequest{
					MessageId:  "nonexistent",
					NewContent: "Updated",
				}

				_, err = server.EditChatMessage(ctx, req)
			})

			It("should return NotFound error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.NotFound))
			})
		})

		When("buffer manager returns an unexpected internal error", func() {
			var err error

			BeforeEach(func() {
				chatManager.editMessageError = errors.New("storage corruption")

				_, err = server.EditChatMessage(ctx, &apiv1.EditChatMessageRequest{
					MessageId:  "msg-1",
					NewContent: "Updated",
				})
			})

			It("should return Internal error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
				Expect(st.Message()).To(ContainSubstring("failed to edit message"))
			})
		})
	})

	Describe("ReactToMessage", func() {
		When("adding a reaction to a message", func() {
			var (
				req  *apiv1.ReactToMessageRequest
				resp *apiv1.ReactToMessageResponse
				err  error
			)

			BeforeEach(func() {
				req = &apiv1.ReactToMessageRequest{
					MessageId: "message-123",
					Emoji:     "👍",
				}

				resp, err = server.ReactToMessage(ctx, req)
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})
		})

		When("message_id is empty", func() {
			var (
				req *apiv1.ReactToMessageRequest
				err error
			)

			BeforeEach(func() {
				req = &apiv1.ReactToMessageRequest{
					MessageId: "",
					Emoji:     "👍",
				}

				_, err = server.ReactToMessage(ctx, req)
			})

			It("should return InvalidArgument error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("emoji is empty", func() {
			var (
				req *apiv1.ReactToMessageRequest
				err error
			)

			BeforeEach(func() {
				req = &apiv1.ReactToMessageRequest{
					MessageId: "message-123",
					Emoji:     "",
				}

				_, err = server.ReactToMessage(ctx, req)
			})

			It("should return InvalidArgument error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("message is not found", func() {
			var (
				req *apiv1.ReactToMessageRequest
				err error
			)

			BeforeEach(func() {
				chatManager.addReactionError = chatbuffer.ErrMessageNotFound

				req = &apiv1.ReactToMessageRequest{
					MessageId: "nonexistent",
					Emoji:     "👍",
				}

				_, err = server.ReactToMessage(ctx, req)
			})

			It("should return NotFound error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.NotFound))
			})
		})

		When("buffer manager returns an unexpected internal error", func() {
			var err error

			BeforeEach(func() {
				chatManager.addReactionError = errors.New("storage corruption")

				_, err = server.ReactToMessage(ctx, &apiv1.ReactToMessageRequest{
					MessageId: "msg-1",
					Emoji:     "👍",
				})
			})

			It("should return Internal error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
				Expect(st.Message()).To(ContainSubstring("failed to add reaction"))
			})
		})
	})

	Describe("SubscribeChat", func() {
		When("subscribing to a page with existing messages", func() {
			var (
				req          *apiv1.SubscribeChatRequest
				streamServer *mockChatStreamServer
			)

			BeforeEach(func() {
				// Add some existing messages
				chatManager.messages["test-page"] = []*chatbuffer.Message{
					{ID: "msg-1", Sender: "user", Content: "Hello", Page: "test-page"},
					{ID: "msg-2", Sender: "assistant", Content: "Hi!", Page: "test-page"},
				}

				req = &apiv1.SubscribeChatRequest{
					Page: "test-page",
				}
				streamServer = &mockChatStreamServer{contextDone: true}

				_ = server.SubscribeChat(req, streamServer)
			})

			It("should replay existing messages", func() {
				Expect(streamServer.events).To(HaveLen(2))
			})

			It("should send messages as new_message events", func() {
				Expect(streamServer.events[0].GetNewMessage()).NotTo(BeNil())
				Expect(streamServer.events[1].GetNewMessage()).NotTo(BeNil())
			})
		})

		When("subscribing and receiving new messages", func() {
			var (
				req          *apiv1.SubscribeChatRequest
				streamServer *mockChatStreamServer
			)

			BeforeEach(func() {
				req = &apiv1.SubscribeChatRequest{
					Page: "test-page",
				}
				streamServer = &mockChatStreamServer{}

				// Run subscription in background
				go func() {
					_ = server.SubscribeChat(req, streamServer)
				}()

				// Wait for subscription to be registered before sending events
				Eventually(func() int { return chatManager.pageSubscriberCount("test-page") }, "1s", "10ms").Should(BeNumerically(">=", 1))

				// Trigger a new message through AddUserMessage which will notify subscribers
				_, _ = chatManager.AddUserMessage("test-page", "New message", "test-user")

				// Wait for event to be processed
				Eventually(streamServer.GetEventCount, "1s", "10ms").Should(BeNumerically(">=", 1))

				// Cancel context to stop subscription
				streamServer.contextDone = true
			})

			It("should stream new message events", func() {
				Expect(streamServer.GetEventCount()).To(BeNumerically(">=", 1))
			})
		})

		When("subscribing and receiving edit events", func() {
			var (
				req          *apiv1.SubscribeChatRequest
				streamServer *mockChatStreamServer
			)

			BeforeEach(func() {
				req = &apiv1.SubscribeChatRequest{
					Page: "test-page",
				}
				streamServer = &mockChatStreamServer{}

				// Run subscription in background
				go func() {
					_ = server.SubscribeChat(req, streamServer)
				}()

				// Wait for subscription to be registered before sending events
				Eventually(func() int { return chatManager.pageSubscriberCount("test-page") }, "1s", "10ms").Should(BeNumerically(">=", 1))

				// Trigger an edit event using mock helper
				event := chatbuffer.Event{
					Type: chatbuffer.EventTypeEdit,
					Edit: &chatbuffer.EditEvent{
						MessageID:  "msg-1",
						NewContent: "Updated content",
						Timestamp:  time.Now(),
					},
				}
				chatManager.sendEventToPage("test-page", event)

				// Wait for event to be processed
				Eventually(streamServer.GetEventCount, "1s", "10ms").Should(BeNumerically(">=", 1))

				// Cancel context to stop subscription
				streamServer.contextDone = true
			})

			It("should stream edit events", func() {
				hasEdit := false
				for _, e := range streamServer.GetEvents() {
					if e.GetEdit() != nil {
						hasEdit = true
						break
					}
				}
				Expect(hasEdit).To(BeTrue())
			})
		})

		When("subscribing and receiving reaction events", func() {
			var (
				req          *apiv1.SubscribeChatRequest
				streamServer *mockChatStreamServer
			)

			BeforeEach(func() {
				req = &apiv1.SubscribeChatRequest{
					Page: "test-page",
				}
				streamServer = &mockChatStreamServer{}

				// Run subscription in background
				go func() {
					_ = server.SubscribeChat(req, streamServer)
				}()

				// Wait for subscription to be registered before sending events
				Eventually(func() int { return chatManager.pageSubscriberCount("test-page") }, "1s", "10ms").Should(BeNumerically(">=", 1))

				// Trigger a reaction event using mock helper
				event := chatbuffer.Event{
					Type: chatbuffer.EventTypeReaction,
					Reaction: &chatbuffer.ReactionEvent{
						MessageID: "msg-1",
						Emoji:     "👍",
						Reactor:   "user",
					},
				}
				chatManager.sendEventToPage("test-page", event)

				// Wait for event to be processed
				Eventually(streamServer.GetEventCount, "1s", "10ms").Should(BeNumerically(">=", 1))

				// Cancel context to stop subscription
				streamServer.contextDone = true
			})

			It("should stream reaction events", func() {
				hasReaction := false
				for _, e := range streamServer.GetEvents() {
					if e.GetReaction() != nil {
						hasReaction = true
						break
					}
				}
				Expect(hasReaction).To(BeTrue())
			})
		})

		When("subscribing and receiving clear events", func() {
			var (
				streamServer *mockChatStreamServer
				events       []*apiv1.ChatEvent
			)

			BeforeEach(func() {
				streamServer = &mockChatStreamServer{}

				go func() {
					_ = server.SubscribeChat(&apiv1.SubscribeChatRequest{Page: "test-page"}, streamServer)
				}()

				Eventually(func() int { return chatManager.pageSubscriberCount("test-page") }, "1s", "10ms").Should(BeNumerically(">=", 1))

				chatManager.sendEventToPage("test-page", chatbuffer.Event{
					Type: chatbuffer.EventTypeCleared,
					Cleared: &chatbuffer.ClearedEvent{
						Page: "test-page",
					},
				})

				Eventually(streamServer.GetEventCount, "1s", "10ms").Should(BeNumerically(">=", 1))
				events = streamServer.GetEvents()
				streamServer.contextDone = true
			})

			It("should stream chat_cleared events", func() {
				Expect(events).To(ContainElement(WithTransform(
					func(event *apiv1.ChatEvent) string {
						if event.GetChatCleared() == nil {
							return ""
						}
						return event.GetChatCleared().GetPage()
					},
					Equal("test-page"),
				)))
			})
		})

		When("send fails on replay", func() {
			var (
				req          *apiv1.SubscribeChatRequest
				streamServer *mockChatStreamServer
				err          error
			)

			BeforeEach(func() {
				// Add an existing message
				chatManager.messages["test-page"] = []*chatbuffer.Message{
					{ID: "msg-1", Sender: "user", Content: "Hello", Page: "test-page"},
				}

				req = &apiv1.SubscribeChatRequest{
					Page: "test-page",
				}
				streamServer = &mockChatStreamServer{
					sendErr: status.Error(codes.Internal, "send failed"),
				}

				err = server.SubscribeChat(req, streamServer)
			})

			It("should return error", func() {
				Expect(err).To(HaveOccurred())
			})
		})

		When("page is empty", func() {
			var (
				req          *apiv1.SubscribeChatRequest
				streamServer *mockChatStreamServer
				err          error
			)

			BeforeEach(func() {
				req = &apiv1.SubscribeChatRequest{
					Page: "",
				}
				streamServer = &mockChatStreamServer{}

				err = server.SubscribeChat(req, streamServer)
			})

			It("should return InvalidArgument error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("subscribing with pending permission requests", func() {
			var (
				req          *apiv1.SubscribeChatRequest
				streamServer *mockChatStreamServer
			)

			BeforeEach(func() {
				chatManager.pendingPermissions["test-page"] = []*chatbuffer.PermissionRequestEvent{
					{
						Page:        "test-page",
						RequestID:   "req-pending-1",
						Title:       "Allow file write?",
						Description: "The agent wants to write to disk.",
						Options: []chatbuffer.PermissionOption{
							{OptionID: "allow", Label: "Allow", Description: "Permit the action"},
							{OptionID: "deny", Label: "Deny", Description: "Block the action"},
						},
					},
				}

				req = &apiv1.SubscribeChatRequest{
					Page: "test-page",
				}
				streamServer = &mockChatStreamServer{contextDone: true}

				_ = server.SubscribeChat(req, streamServer)
			})

			It("should replay the pending permission request", func() {
				Expect(streamServer.events).To(HaveLen(1))
			})

			It("should send it as a permission_request event", func() {
				Expect(streamServer.events[0].GetPermissionRequest()).NotTo(BeNil())
			})

			It("should include the correct request ID", func() {
				Expect(streamServer.events[0].GetPermissionRequest().GetRequestId()).To(Equal("req-pending-1"))
			})

			It("should include the correct title", func() {
				Expect(streamServer.events[0].GetPermissionRequest().GetTitle()).To(Equal("Allow file write?"))
			})

			It("should include the correct options", func() {
				opts := streamServer.events[0].GetPermissionRequest().GetOptions()
				Expect(opts).To(HaveLen(2))
				Expect(opts[0].GetOptionId()).To(Equal("allow"))
				Expect(opts[1].GetOptionId()).To(Equal("deny"))
			})
		})

		When("send fails during pending permission replay", func() {
			var err error

			BeforeEach(func() {
				chatManager.pendingPermissions["test-page"] = []*chatbuffer.PermissionRequestEvent{
					{
						Page:      "test-page",
						RequestID: "req-send-fail",
						Title:     "Allow?",
						Options: []chatbuffer.PermissionOption{
							{OptionID: "yes", Label: "Yes"},
						},
					},
				}

				streamServer := &mockChatStreamServer{
					sendErr: status.Error(codes.Internal, "send failed during permission replay"),
				}

				err = server.SubscribeChat(&apiv1.SubscribeChatRequest{Page: "test-page"}, streamServer)
			})

			It("should return the send error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
			})
		})

		When("replaying a message with reactions", func() {
			var streamServer *mockChatStreamServer

			BeforeEach(func() {
				chatManager.messages["test-page"] = []*chatbuffer.Message{
					{
						ID:      "msg-with-reactions",
						Sender:  "user",
						Content: "Hello",
						Page:    "test-page",
						Reactions: []chatbuffer.Reaction{
							{Emoji: "👍", Reactor: "alice"},
							{Emoji: "❤️", Reactor: "bob"},
						},
					},
				}

				streamServer = &mockChatStreamServer{contextDone: true}
				_ = server.SubscribeChat(&apiv1.SubscribeChatRequest{Page: "test-page"}, streamServer)
			})

			It("should include reactions in the replayed message", func() {
				Expect(streamServer.events).To(HaveLen(1))
				msg := streamServer.events[0].GetNewMessage()
				Expect(msg).NotTo(BeNil())
				Expect(msg.Reactions).To(HaveLen(2))
				Expect(msg.Reactions[0].Emoji).To(Equal("👍"))
				Expect(msg.Reactions[1].Emoji).To(Equal("❤️"))
			})
		})

		When("event channel is closed while streaming", func() {
			var (
				err    error
				doneCh chan struct{}
			)

			BeforeEach(func() {
				// Pre-close the channel to trigger the !ok path in the streaming loop
				closedChan := make(chan chatbuffer.Event)
				close(closedChan)
				chatManager.subscribeWithReplayEventChan = closedChan

				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					err = server.SubscribeChat(
						&apiv1.SubscribeChatRequest{Page: "test-page"},
						&mockChatStreamServer{},
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should return nil when channel is closed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("send fails while streaming a live event", func() {
			var (
				err    error
				doneCh chan struct{}
			)

			BeforeEach(func() {
				streamServer := &mockChatStreamServer{
					sendErr: status.Error(codes.Internal, "send failed for live event"),
				}

				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					err = server.SubscribeChat(
						&apiv1.SubscribeChatRequest{Page: "test-page"},
						streamServer,
					)
				}()

				// Wait for subscription to be registered
				Eventually(func() int { return chatManager.pageSubscriberCount("test-page") }, "1s", "10ms").Should(BeNumerically(">=", 1))

				// Send an event that will trigger the failing Send
				chatManager.sendEventToPage("test-page", chatbuffer.Event{
					Type:    chatbuffer.EventTypeNewMessage,
					Message: &chatbuffer.Message{ID: "fail-msg", Sender: "user", Content: "Hello", Page: "test-page"},
				})

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should return the send error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
			})
		})

		When("replaying a message with an unknown sender value", func() {
			var streamServer *mockChatStreamServer

			BeforeEach(func() {
				chatManager.messages["test-page"] = []*chatbuffer.Message{
					{ID: "msg-unknown", Sender: "bot", Content: "Hello", Page: "test-page"},
				}

				streamServer = &mockChatStreamServer{contextDone: true}

				_ = server.SubscribeChat(&apiv1.SubscribeChatRequest{Page: "test-page"}, streamServer)
			})

			It("should replay the message with SENDER_UNSPECIFIED", func() {
				Expect(streamServer.events).To(HaveLen(1))
				msg := streamServer.events[0].GetNewMessage()
				Expect(msg).NotTo(BeNil())
				Expect(msg.Sender).To(Equal(apiv1.Sender_SENDER_UNSPECIFIED))
			})
		})

		When("subscribing with pending permissions for a different page", func() {
			var (
				req          *apiv1.SubscribeChatRequest
				streamServer *mockChatStreamServer
			)

			BeforeEach(func() {
				chatManager.pendingPermissions["other-page"] = []*chatbuffer.PermissionRequestEvent{
					{
						Page:      "other-page",
						RequestID: "req-other-1",
						Title:     "Other page permission",
					},
				}

				req = &apiv1.SubscribeChatRequest{
					Page: "test-page",
				}
				streamServer = &mockChatStreamServer{contextDone: true}

				_ = server.SubscribeChat(req, streamServer)
			})

			It("should not replay permissions for other pages", func() {
				Expect(streamServer.events).To(HaveLen(0))
			})
		})
	})

	Describe("GetChatStatus", func() {
		When("called without a page parameter", func() {
			var (
				resp *apiv1.GetChatStatusResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.GetChatStatus(ctx, &apiv1.GetChatStatusRequest{})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return connected false", func() {
				Expect(resp.Connected).To(BeFalse())
			})
		})

		When("called with a page parameter", func() {
			var (
				resp *apiv1.GetChatStatusResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.GetChatStatus(ctx, &apiv1.GetChatStatusRequest{Page: "test-page"})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return connected false when no subscribers", func() {
				Expect(resp.Connected).To(BeFalse())
			})

			It("should return pool_connected false when no pool daemon", func() {
				Expect(resp.PoolConnected).To(BeFalse())
			})

			It("should return starting false when no instance requested", func() {
				Expect(resp.Starting).To(BeFalse())
			})
		})
	})

	Describe("SubscribePageChatMessages", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				err = server.SubscribePageChatMessages(
					&apiv1.SubscribePageChatMessagesRequest{},
					&mockChatMessagesStreamServer{},
				)
			})

			It("should return InvalidArgument status code", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})

		When("context is cancelled", func() {
			var (
				streamServer *mockChatMessagesStreamServer
				doneCh       chan struct{}
			)

			BeforeEach(func() {
				streamServer = &mockChatMessagesStreamServer{contextDone: true}
				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					_ = server.SubscribePageChatMessages(
						&apiv1.SubscribePageChatMessagesRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should exit cleanly", func() {
				Expect(true).To(BeTrue())
			})
		})
	})

	Describe("SubscribeInstanceRequests", func() {
		When("context is cancelled", func() {
			var doneCh chan struct{}

			BeforeEach(func() {
				streamServer := &mockInstanceRequestStreamServer{contextDone: true}
				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					_ = server.SubscribeInstanceRequests(
						&apiv1.SubscribeInstanceRequestsRequest{},
						streamServer,
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should exit cleanly", func() {
				Expect(true).To(BeTrue())
			})
		})

		When("the instance requests channel is closed", func() {
			var (
				err    error
				doneCh chan struct{}
			)

			BeforeEach(func() {
				// Pre-close the channel so the handler sees !ok immediately
				closedChan := make(chan string)
				close(closedChan)
				chatManager.instanceRequestsChan = closedChan

				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					err = server.SubscribeInstanceRequests(
						&apiv1.SubscribeInstanceRequestsRequest{},
						&mockInstanceRequestStreamServer{},
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should return nil", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("send fails while streaming a page request", func() {
			var (
				err    error
				doneCh chan struct{}
			)

			BeforeEach(func() {
				pageChan := make(chan string, 1)
				chatManager.instanceRequestsChan = pageChan
				pageChan <- "test-page"

				streamServer := &mockInstanceRequestStreamServer{
					sendErr: status.Error(codes.Internal, "send failed"),
				}

				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					err = server.SubscribeInstanceRequests(
						&apiv1.SubscribeInstanceRequestsRequest{},
						streamServer,
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should return the send error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
			})
		})
	})

	Describe("SendToolCallNotification", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SendToolCallNotification(ctx, &apiv1.SendToolCallNotificationRequest{
					Page:      "",
					MessageId: "msg-1",
				})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("page is required"))
			})
		})

		When("message_id is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SendToolCallNotification(ctx, &apiv1.SendToolCallNotificationRequest{
					Page:      "test-page",
					MessageId: "",
				})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("message_id is required"))
			})
		})

		When("request is valid", func() {
			var (
				resp *apiv1.SendToolCallNotificationResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.SendToolCallNotification(ctx, &apiv1.SendToolCallNotificationRequest{
					Page:       "test-page",
					MessageId:  "msg-1",
					ToolCallId: "tc-1",
					Title:      "Reading file",
					Status:     "in_progress",
					Kind:       "read",
					Detail:     "server/site.go:42",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})

			It("should call NotifyToolCall with correct arguments", func() {
				Expect(chatManager.notifyToolCallCalls).To(HaveLen(1))
				call := chatManager.notifyToolCallCalls[0]
				Expect(call.page).To(Equal("test-page"))
				Expect(call.messageID).To(Equal("msg-1"))
				Expect(call.toolCallID).To(Equal("tc-1"))
				Expect(call.title).To(Equal("Reading file"))
				Expect(call.toolStatus).To(Equal("in_progress"))
			})

			It("should forward the ACP kind", func() {
				Expect(chatManager.notifyToolCallCalls[0].kind).To(Equal("read"))
			})

			It("should forward the detail line", func() {
				Expect(chatManager.notifyToolCallCalls[0].detail).To(Equal("server/site.go:42"))
			})
		})

		When("called with a terminal status (completed) after a prior pending call", func() {
			var (
				resp *apiv1.SendToolCallNotificationResponse
				err  error
			)

			BeforeEach(func() {
				// Start tracking by sending "pending" (isLive path)
				_, _ = server.SendToolCallNotification(ctx, &apiv1.SendToolCallNotificationRequest{
					Page:       "test-page",
					MessageId:  "msg-1",
					ToolCallId: "tc-term",
					Title:      "Reading file",
					Status:     "pending",
				})
				// Complete it (isTerminal path)
				resp, err = server.SendToolCallNotification(ctx, &apiv1.SendToolCallNotificationRequest{
					Page:       "test-page",
					MessageId:  "msg-1",
					ToolCallId: "tc-term",
					Title:      "Reading file",
					Status:     "completed",
					Detail:     "done",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})
		})

		When("called with a failed status (terminal without prior tracking)", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SendToolCallNotification(ctx, &apiv1.SendToolCallNotificationRequest{
					Page:       "test-page",
					MessageId:  "msg-1",
					ToolCallId: "tc-fail",
					Title:      "Writing file",
					Status:     "failed",
					Detail:     "permission denied",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})
	})

	Describe("SendPlanNotification", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SendPlanNotification(ctx, &apiv1.SendPlanNotificationRequest{
					Page:      "",
					MessageId: "msg-1",
				})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("page is required"))
			})
		})

		When("message_id is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SendPlanNotification(ctx, &apiv1.SendPlanNotificationRequest{
					Page:      "test-page",
					MessageId: "",
				})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("message_id is required"))
			})
		})

		When("request is valid", func() {
			var (
				resp *apiv1.SendPlanNotificationResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.SendPlanNotification(ctx, &apiv1.SendPlanNotificationRequest{
					Page:      "test-page",
					MessageId: "msg-1",
					Entries: []*apiv1.ChatPlanEntry{
						{Content: "Investigate", Status: "completed", Priority: "high"},
						{Content: "Fix", Status: "in_progress", Priority: "high"},
					},
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})

			It("should call NotifyPlan with the page and message_id", func() {
				Expect(chatManager.notifyPlanCalls).To(HaveLen(1))
				Expect(chatManager.notifyPlanCalls[0].page).To(Equal("test-page"))
				Expect(chatManager.notifyPlanCalls[0].plan.MessageID).To(Equal("msg-1"))
			})

			It("should forward the plan entries", func() {
				entries := chatManager.notifyPlanCalls[0].plan.Entries
				Expect(entries).To(HaveLen(2))
				Expect(entries[1].Content).To(Equal("Fix"))
				Expect(entries[1].Status).To(Equal("in_progress"))
				Expect(entries[1].Priority).To(Equal("high"))
			})
		})
	})

	Describe("SendInjectedMemoriesNotification", func() {
		When("page is empty", func() {
			var (
				st *status.Status
				ok bool
			)

			BeforeEach(func() {
				_, err := server.SendInjectedMemoriesNotification(ctx, &apiv1.SendInjectedMemoriesNotificationRequest{
					Page:      "",
					MessageId: "msg-1",
				})
				st, ok = status.FromError(err)
			})

			It("should return InvalidArgument error", func() {
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("page is required"))
			})
		})

		When("message_id is empty", func() {
			var (
				st *status.Status
				ok bool
			)

			BeforeEach(func() {
				_, err := server.SendInjectedMemoriesNotification(ctx, &apiv1.SendInjectedMemoriesNotificationRequest{
					Page:      "test-page",
					MessageId: "",
				})
				st, ok = status.FromError(err)
			})

			It("should return InvalidArgument error", func() {
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("message_id is required"))
			})
		})

		When("request is valid", func() {
			var (
				resp *apiv1.SendInjectedMemoriesNotificationResponse
				err  error
			)

			BeforeEach(func() {
				indexReady := false
				resp, err = server.SendInjectedMemoriesNotification(ctx, &apiv1.SendInjectedMemoriesNotificationRequest{
					Page:       "test-page",
					MessageId:  "msg-1",
					Query:      "where are batteries",
					IndexReady: &indexReady,
					Chunks: []*apiv1.InjectedMemoryChunk{
						{
							Rank:         1,
							Identifier:   "household_batteries",
							Title:        "Household Batteries",
							Score:        0.8742,
							ChunkText:    "AA and AAA batteries live in the kitchen junk drawer.",
							HeadingPath:  []string{"Storage", "Batteries"},
							HeadingSlug:  "batteries",
							ChunkOrdinal: 0,
							ChunkCount:   2,
						},
					},
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})

			It("should call NotifyInjectedMemories with converted fields", func() {
				Expect(chatManager.notifyInjectedMemoriesCalls).To(HaveLen(1))
				Expect(chatManager.notifyInjectedMemoriesCalls[0].page).To(Equal("test-page"))
				Expect(chatManager.notifyInjectedMemoriesCalls[0].event.MessageID).To(Equal("msg-1"))
				Expect(chatManager.notifyInjectedMemoriesCalls[0].event.Memories.Query).To(Equal("where are batteries"))
				Expect(chatManager.notifyInjectedMemoriesCalls[0].event.Memories.IndexReady).NotTo(BeNil())
				Expect(*chatManager.notifyInjectedMemoriesCalls[0].event.Memories.IndexReady).To(BeFalse())
				Expect(chatManager.notifyInjectedMemoriesCalls[0].event.Memories.Chunks).To(HaveLen(1))
				Expect(chatManager.notifyInjectedMemoriesCalls[0].event.Memories.Chunks[0].ChunkText).To(Equal("AA and AAA batteries live in the kitchen junk drawer."))
				Expect(chatManager.notifyInjectedMemoriesCalls[0].event.Memories.Chunks[0].HeadingPath).To(Equal([]string{"Storage", "Batteries"}))
			})
		})

		When("SubscribeChat replays a buffered message with injected memories", func() {
			var streamServer *mockChatStreamServer

			BeforeEach(func() {
				indexReady := true
				chatManager.messages["replay-mem-page"] = []*chatbuffer.Message{
					{
						ID:        "msg-mem-1",
						Sender:    "assistant",
						Content:   "They are in the kitchen drawer.",
						Page:      "replay-mem-page",
						Sequence:  1,
						Timestamp: time.Now(),
						InjectedMemories: &chatbuffer.InjectedMemories{
							Query:      "batteries",
							IndexReady: &indexReady,
							Chunks: []chatbuffer.InjectedMemoryChunk{
								{
									Rank:       1,
									Identifier: "household_batteries",
									Title:      "Household Batteries",
									Score:      0.91,
									ChunkText:  "Kitchen junk drawer.",
								},
							},
						},
					},
				}
				streamServer = &mockChatStreamServer{contextDone: true}
				_ = server.SubscribeChat(&apiv1.SubscribeChatRequest{Page: "replay-mem-page"}, streamServer)
			})

			It("should replay both the message and its injected memories event", func() {
				Expect(streamServer.events).To(HaveLen(2))
				Expect(streamServer.events[0].GetNewMessage()).NotTo(BeNil())
				Expect(streamServer.events[1].GetInjectedMemories()).NotTo(BeNil())
				Expect(streamServer.events[1].GetInjectedMemories().GetMessageId()).To(Equal("msg-mem-1"))
				Expect(streamServer.events[1].GetInjectedMemories().GetQuery()).To(Equal("batteries"))
				Expect(streamServer.events[1].GetInjectedMemories().GetChunks()).To(HaveLen(1))
				Expect(streamServer.events[1].GetInjectedMemories().GetChunks()[0].GetChunkText()).To(Equal("Kitchen junk drawer."))
			})
		})
	})

	Describe("SendTurnStatus", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SendTurnStatus(ctx, &apiv1.SendTurnStatusRequest{Page: "", Active: true})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("page is required"))
			})
		})

		When("a turn becomes active", func() {
			var (
				resp *apiv1.SendTurnStatusResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.SendTurnStatus(ctx, &apiv1.SendTurnStatusRequest{Page: "test-page", Active: true})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})

			It("should call NotifyTurnStatus with page and active=true", func() {
				Expect(chatManager.notifyTurnStatusCalls).To(HaveLen(1))
				Expect(chatManager.notifyTurnStatusCalls[0].page).To(Equal("test-page"))
				Expect(chatManager.notifyTurnStatusCalls[0].active).To(BeTrue())
			})
		})

		When("a turn completes", func() {
			BeforeEach(func() {
				_, _ = server.SendTurnStatus(ctx, &apiv1.SendTurnStatusRequest{Page: "test-page", Active: false})
			})

			It("should forward active=false", func() {
				Expect(chatManager.notifyTurnStatusCalls).To(HaveLen(1))
				Expect(chatManager.notifyTurnStatusCalls[0].active).To(BeFalse())
			})
		})
	})

	Describe("CancelAgentPrompt", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.CancelAgentPrompt(ctx, &apiv1.CancelAgentPromptRequest{
					Page: "",
				})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("page is required"))
			})
		})

		When("request is valid", func() {
			var (
				resp *apiv1.CancelAgentPromptResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.CancelAgentPrompt(ctx, &apiv1.CancelAgentPromptRequest{
					Page: "test-page",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})

			It("should call CancelPage with the correct page", func() {
				Expect(chatManager.cancelPageCalls).To(HaveLen(1))
				Expect(chatManager.cancelPageCalls[0]).To(Equal("test-page"))
			})
		})
	})

	Describe("ClearChat", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.ClearChat(ctx, &apiv1.ClearChatRequest{
					Page: "",
				})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("page is required"))
			})
		})

		When("request is valid", func() {
			var (
				resp *apiv1.ClearChatResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.ClearChat(ctx, &apiv1.ClearChatRequest{
					Page: "test-page",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})

			It("should call ClearPage with the correct page", func() {
				Expect(chatManager.clearPageCalls).To(Equal([]string{"test-page"}))
			})
		})
	})

	Describe("RespondToPermission", func() {
		When("request_id is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.RespondToPermission(ctx, &apiv1.RespondToPermissionRequest{
					RequestId:        "",
					SelectedOptionId: "allow",
				})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("request_id is required"))
			})
		})

		When("selected_option_id is empty (cancelled/denied)", func() {
			var (
				resp *apiv1.RespondToPermissionResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.RespondToPermission(ctx, &apiv1.RespondToPermissionRequest{
					RequestId:        "req-1",
					SelectedOptionId: "",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})

			It("should forward empty option to buffer manager", func() {
				Expect(chatManager.respondToPermissionCalls).To(HaveLen(1))
				Expect(chatManager.respondToPermissionCalls[0].selectedOptionID).To(BeEmpty())
			})
		})

		When("request is valid", func() {
			var (
				resp *apiv1.RespondToPermissionResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.RespondToPermission(ctx, &apiv1.RespondToPermissionRequest{
					RequestId:        "req-1",
					SelectedOptionId: "allow",
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return a response", func() {
				Expect(resp).NotTo(BeNil())
			})

			It("should call RespondToPermission with correct arguments", func() {
				Expect(chatManager.respondToPermissionCalls).To(HaveLen(1))
				call := chatManager.respondToPermissionCalls[0]
				Expect(call.requestID).To(Equal("req-1"))
				Expect(call.selectedOptionID).To(Equal("allow"))
			})
		})
	})

	Describe("RequestPermissionFromUser", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.RequestPermissionFromUser(ctx, &apiv1.RequestPermissionFromUserRequest{
					Page:      "",
					RequestId: "req-1",
				})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("page is required"))
			})
		})

		When("request_id is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.RequestPermissionFromUser(ctx, &apiv1.RequestPermissionFromUserRequest{
					Page:      "test-page",
					RequestId: "",
				})
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("request_id is required"))
			})
		})

		When("request is valid", func() {
			var (
				resp *apiv1.RequestPermissionFromUserResponse
				err  error
			)

			BeforeEach(func() {
				chatManager.requestPermissionResponse = "allow-once"

				resp, err = server.RequestPermissionFromUser(ctx, &apiv1.RequestPermissionFromUserRequest{
					Page:        "test-page",
					RequestId:   "req-1",
					Title:       "Execute command",
					Description: "Run npm install",
					Options: []*apiv1.ChatPermissionOption{
						{OptionId: "allow-once", Label: "Allow", Description: "Allow this action"},
						{OptionId: "deny", Label: "Deny", Description: "Deny this action"},
					},
				})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return the selected option from the buffer", func() {
				Expect(resp.SelectedOptionId).To(Equal("allow-once"))
			})

			It("should call RequestPermission with correct arguments", func() {
				Expect(chatManager.requestPermissionCalls).To(HaveLen(1))
				call := chatManager.requestPermissionCalls[0]
				Expect(call.page).To(Equal("test-page"))
				Expect(call.requestID).To(Equal("req-1"))
				Expect(call.title).To(Equal("Execute command"))
				Expect(call.description).To(Equal("Run npm install"))
				Expect(call.options).To(HaveLen(2))
				Expect(call.options[0].OptionID).To(Equal("allow-once"))
				Expect(call.options[1].OptionID).To(Equal("deny"))
			})
		})
	})

	Describe("SubscribePageChatMessages send errors", func() {
		When("send fails while replaying the last user message", func() {
			var err error

			BeforeEach(func() {
				chatManager.pageChannelReplayMessages = []*chatbuffer.Message{
					{ID: "msg-1", Sender: "user", Content: "Hello", Page: "test-page"},
				}

				streamServer := &mockChatMessagesStreamServer{
					sendErr: status.Error(codes.Internal, "send failed during replay"),
				}

				err = server.SubscribePageChatMessages(
					&apiv1.SubscribePageChatMessagesRequest{Page: "test-page"},
					streamServer,
				)
			})

			It("should return the send error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
			})
		})

		When("send fails while streaming a new message", func() {
			var (
				err    error
				doneCh chan struct{}
			)

			BeforeEach(func() {
				msgChan := make(chan *chatbuffer.Message, 10)
				chatManager.pageChannelChan = msgChan

				msgChan <- &chatbuffer.Message{
					ID:      "new-msg-fail",
					Sender:  "user",
					Content: "Hello",
					Page:    "test-page",
				}

				streamServer := &mockChatMessagesStreamServer{
					sendErr: status.Error(codes.Internal, "send failed during stream"),
				}

				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					err = server.SubscribePageChatMessages(
						&apiv1.SubscribePageChatMessagesRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should return the send error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
			})
		})
	})

	Describe("SubscribePageChatMessages with replay", func() {
		When("buffer has existing messages including user messages", func() {
			var (
				streamServer *mockChatMessagesStreamServer
				doneCh       chan struct{}
			)

			BeforeEach(func() {
				chatManager.pageChannelReplayMessages = []*chatbuffer.Message{
					{ID: "msg-1", Sender: "user", Content: "First user message", Page: "test-page"},
					{ID: "msg-2", Sender: "assistant", Content: "Reply", Page: "test-page"},
					{ID: "msg-3", Sender: "user", Content: "Latest user message", Page: "test-page"},
				}

				streamServer = &mockChatMessagesStreamServer{contextDone: true}
				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					_ = server.SubscribePageChatMessages(
						&apiv1.SubscribePageChatMessagesRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should replay only the last user message", func() {
				Expect(streamServer.GetMessageCount()).To(Equal(1))
			})

			It("should replay the correct message", func() {
				streamServer.mu.Lock()
				defer streamServer.mu.Unlock()
				Expect(streamServer.messages[0].Id).To(Equal("msg-3"))
				Expect(streamServer.messages[0].Content).To(Equal("Latest user message"))
			})
		})

		When("buffer has only assistant messages", func() {
			var (
				streamServer *mockChatMessagesStreamServer
				doneCh       chan struct{}
			)

			BeforeEach(func() {
				chatManager.pageChannelReplayMessages = []*chatbuffer.Message{
					{ID: "msg-1", Sender: "assistant", Content: "Hello", Page: "test-page"},
					{ID: "msg-2", Sender: "assistant", Content: "World", Page: "test-page"},
				}

				streamServer = &mockChatMessagesStreamServer{contextDone: true}
				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					_ = server.SubscribePageChatMessages(
						&apiv1.SubscribePageChatMessagesRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should not replay any messages", func() {
				Expect(streamServer.GetMessageCount()).To(Equal(0))
			})
		})
	})

	Describe("GetChatStatus page-aware", func() {
		When("pool is connected and page has a subscriber", func() {
			var (
				resp *apiv1.GetChatStatusResponse
				err  error
			)

			BeforeEach(func() {
				chatManager.hasInstanceRequestSubscriberVal = true
				chatManager.hasPageChannelSubscriberVal = true

				resp, err = server.GetChatStatus(ctx, &apiv1.GetChatStatusRequest{Page: "test-page"})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return pool_connected true", func() {
				Expect(resp.PoolConnected).To(BeTrue())
			})

			It("should return connected true", func() {
				Expect(resp.Connected).To(BeTrue())
			})
		})

		When("pool is connected but page has no subscriber", func() {
			var (
				resp *apiv1.GetChatStatusResponse
				err  error
			)

			BeforeEach(func() {
				chatManager.hasInstanceRequestSubscriberVal = true
				chatManager.hasPageChannelSubscriberVal = false

				resp, err = server.GetChatStatus(ctx, &apiv1.GetChatStatusRequest{Page: "test-page"})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return pool_connected true", func() {
				Expect(resp.PoolConnected).To(BeTrue())
			})

			It("should return connected false because per-page subscribers are required", func() {
				Expect(resp.Connected).To(BeFalse())
			})
		})

		When("pool is connected and instance is requested for page", func() {
			var (
				resp *apiv1.GetChatStatusResponse
				err  error
			)

			BeforeEach(func() {
				chatManager.hasInstanceRequestSubscriberVal = true
				chatManager.isInstanceRequestedVal = true

				resp, err = server.GetChatStatus(ctx, &apiv1.GetChatStatusRequest{Page: "test-page"})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return starting true", func() {
				Expect(resp.Starting).To(BeTrue())
			})
		})

		When("no page is specified and pool is connected", func() {
			var (
				resp *apiv1.GetChatStatusResponse
				err  error
			)

			BeforeEach(func() {
				chatManager.hasInstanceRequestSubscriberVal = true

				resp, err = server.GetChatStatus(ctx, &apiv1.GetChatStatusRequest{})
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return pool_connected true", func() {
				Expect(resp.PoolConnected).To(BeTrue())
			})

			It("should return connected false because no page was queried", func() {
				Expect(resp.Connected).To(BeFalse())
			})

			It("should return starting false because no page was queried", func() {
				Expect(resp.Starting).To(BeFalse())
			})
		})
	})

	Describe("SubscribeChat with tool call events", func() {
		When("receiving a tool call event", func() {
			var streamServer *mockChatStreamServer

			BeforeEach(func() {
				streamServer = &mockChatStreamServer{}

				go func() {
					_ = server.SubscribeChat(
						&apiv1.SubscribeChatRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(func() int { return chatManager.pageSubscriberCount("test-page") }, "1s", "10ms").Should(BeNumerically(">=", 1))

				event := chatbuffer.Event{
					Type: chatbuffer.EventTypeToolCall,
					ToolCall: &chatbuffer.ToolCallEvent{
						MessageID:  "msg-1",
						ToolCallID: "tc-1",
						Title:      "Reading file",
						Status:     "running",
					},
				}
				chatManager.sendEventToPage("test-page", event)

				Eventually(streamServer.GetEventCount, "1s", "10ms").Should(BeNumerically(">=", 1))

				streamServer.contextDone = true
			})

			It("should stream tool call events", func() {
				hasToolCall := false
				for _, e := range streamServer.GetEvents() {
					if tc := e.GetToolCall(); tc != nil {
						hasToolCall = true
						Expect(tc.MessageId).To(Equal("msg-1"))
						Expect(tc.ToolCallId).To(Equal("tc-1"))
						Expect(tc.Title).To(Equal("Reading file"))
						Expect(tc.Status).To(Equal("running"))
						break
					}
				}
				Expect(hasToolCall).To(BeTrue())
			})
		})

		When("replaying existing messages with stored tool calls and plan", func() {
			var streamServer *mockChatStreamServer

			BeforeEach(func() {
				chatManager.messages["replay-tc-page"] = []*chatbuffer.Message{
					{
						ID:      "msg-hist",
						Sender:  "assistant",
						Content: "All set.",
						Page:    "replay-tc-page",
						ToolCalls: []chatbuffer.ToolCallEvent{
							{
								MessageID:  "msg-hist",
								ToolCallID: "tc-hist-1",
								Title:      "GetFrontmatter",
								Status:     "completed",
								Kind:       "read",
								Detail:     "pantry_inventory",
							},
						},
						Plan: []chatbuffer.PlanEntry{
							{Content: "Update pantry", Status: "completed", Priority: "high"},
						},
					},
				}
				streamServer = &mockChatStreamServer{}
				go func() {
					_ = server.SubscribeChat(
						&apiv1.SubscribeChatRequest{Page: "replay-tc-page"},
						streamServer,
					)
				}()
				Eventually(streamServer.GetEventCount, "1s", "10ms").Should(BeNumerically(">=", 3))
				streamServer.contextDone = true
			})

			It("should replay the message, its tool calls, and its plan in order", func() {
				events := streamServer.GetEvents()
				Expect(events).To(HaveLen(3))
				Expect(events[0].GetNewMessage().GetId()).To(Equal("msg-hist"))
				Expect(events[1].GetToolCall().GetToolCallId()).To(Equal("tc-hist-1"))
				Expect(events[1].GetToolCall().GetTitle()).To(Equal("GetFrontmatter"))
				Expect(events[2].GetPlan().GetEntries()).To(HaveLen(1))
				Expect(events[2].GetPlan().GetEntries()[0].GetContent()).To(Equal("Update pantry"))
			})
		})

		When("receiving a permission request event", func() {
			var streamServer *mockChatStreamServer

			BeforeEach(func() {
				streamServer = &mockChatStreamServer{}

				go func() {
					_ = server.SubscribeChat(
						&apiv1.SubscribeChatRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(func() int { return chatManager.pageSubscriberCount("test-page") }, "1s", "10ms").Should(BeNumerically(">=", 1))

				event := chatbuffer.Event{
					Type: chatbuffer.EventTypePermissionRequest,
					PermissionRequest: &chatbuffer.PermissionRequestEvent{
						RequestID:   "perm-1",
						Page:        "test-page",
						Title:       "Execute command",
						Description: "Run npm install",
						Options: []chatbuffer.PermissionOption{
							{OptionID: "allow", Label: "Allow", Description: "Allow this"},
							{OptionID: "deny", Label: "Deny", Description: "Deny this"},
						},
					},
				}
				chatManager.sendEventToPage("test-page", event)

				Eventually(streamServer.GetEventCount, "1s", "10ms").Should(BeNumerically(">=", 1))

				streamServer.contextDone = true
			})

			It("should stream permission request events", func() {
				hasPermReq := false
				for _, e := range streamServer.GetEvents() {
					if pr := e.GetPermissionRequest(); pr != nil {
						hasPermReq = true
						Expect(pr.RequestId).To(Equal("perm-1"))
						Expect(pr.Page).To(Equal("test-page"))
						Expect(pr.Title).To(Equal("Execute command"))
						Expect(pr.Description).To(Equal("Run npm install"))
						Expect(pr.Options).To(HaveLen(2))
						Expect(pr.Options[0].OptionId).To(Equal("allow"))
						Expect(pr.Options[1].OptionId).To(Equal("deny"))
						break
					}
				}
				Expect(hasPermReq).To(BeTrue())
			})
		})

		When("receiving an unknown event type", func() {
			var streamServer *mockChatStreamServer

			BeforeEach(func() {
				streamServer = &mockChatStreamServer{}

				go func() {
					_ = server.SubscribeChat(
						&apiv1.SubscribeChatRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(func() int { return chatManager.pageSubscriberCount("test-page") }, "1s", "10ms").Should(BeNumerically(">=", 1))

				// Send an event with an unknown type (high value not in the enum)
				event := chatbuffer.Event{
					Type: chatbuffer.EventType(999),
				}
				chatManager.sendEventToPage("test-page", event)

				// Send a known event after so we can verify the stream is still working
				event2 := chatbuffer.Event{
					Type:    chatbuffer.EventTypeNewMessage,
					Message: &chatbuffer.Message{ID: "msg-after", Sender: "user", Content: "After unknown", Page: "test-page"},
				}
				chatManager.sendEventToPage("test-page", event2)

				Eventually(streamServer.GetEventCount, "1s", "10ms").Should(BeNumerically(">=", 1))

				streamServer.contextDone = true
			})

			It("should skip the unknown event and continue streaming", func() {
				events := streamServer.GetEvents()
				Expect(events).To(HaveLen(1))
				Expect(events[0].GetNewMessage()).NotTo(BeNil())
				Expect(events[0].GetNewMessage().Id).To(Equal("msg-after"))
			})
		})
	})

	Describe("SubscribePageChatMessages streaming new messages", func() {
		When("a new message arrives on the channel", func() {
			var (
				streamServer *mockChatMessagesStreamServer
				msgChan      chan *chatbuffer.Message
			)

			BeforeEach(func() {
				msgChan = make(chan *chatbuffer.Message, 10)
				chatManager.pageChannelChan = msgChan

				streamServer = &mockChatMessagesStreamServer{}

				go func() {
					_ = server.SubscribePageChatMessages(
						&apiv1.SubscribePageChatMessagesRequest{Page: "test-page"},
						streamServer,
					)
				}()

				// Send a new message on the channel
				msgChan <- &chatbuffer.Message{
					ID:      "new-msg-1",
					Sender:  "user",
					Content: "Hello from user",
					Page:    "test-page",
				}

				Eventually(streamServer.GetMessageCount, "1s", "10ms").Should(Equal(1))

				streamServer.contextDone = true
			})

			It("should stream the new message", func() {
				streamServer.mu.Lock()
				defer streamServer.mu.Unlock()
				Expect(streamServer.messages[0].Id).To(Equal("new-msg-1"))
				Expect(streamServer.messages[0].Content).To(Equal("Hello from user"))
			})
		})

		When("replay has messages but channel closes immediately", func() {
			var (
				streamServer *mockChatMessagesStreamServer
				doneCh       chan struct{}
			)

			BeforeEach(func() {
				closedChan := make(chan *chatbuffer.Message)
				close(closedChan)
				chatManager.pageChannelChan = closedChan
				chatManager.pageChannelReplayMessages = []*chatbuffer.Message{
					{ID: "msg-1", Sender: "user", Content: "User msg", Page: "test-page"},
				}

				streamServer = &mockChatMessagesStreamServer{}
				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					_ = server.SubscribePageChatMessages(
						&apiv1.SubscribePageChatMessagesRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should replay the last user message before exiting", func() {
				Expect(streamServer.GetMessageCount()).To(Equal(1))
			})
		})
	})

	Describe("SubscribePageCancellations", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				streamServer := newMockCancellationStreamServer()
				err = server.SubscribePageCancellations(
					&apiv1.SubscribePageCancellationsRequest{},
					streamServer,
				)
			})

			It("should return InvalidArgument error", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
				Expect(st.Message()).To(ContainSubstring("page is required"))
			})
		})

		When("a cancellation signal is sent", func() {
			var streamServer *mockCancellationStreamServer

			BeforeEach(func() {
				// Create two cancellation channels: one for initial subscribe, one for re-subscribe
				ch1 := make(chan struct{}, 1)
				ch2 := make(chan struct{}, 1)
				chatManager.cancellationChans = []chan struct{}{ch1, ch2}

				streamServer = newMockCancellationStreamServer()

				go func() {
					_ = server.SubscribePageCancellations(
						&apiv1.SubscribePageCancellationsRequest{Page: "test-page"},
						streamServer,
					)
				}()

				// Send cancellation signal
				ch1 <- struct{}{}

				Eventually(streamServer.GetCancellationCount, "1s", "10ms").Should(Equal(1))

				// Cancel context to stop the stream
				streamServer.ctxCancel()
			})

			It("should send a PageCancellation message", func() {
				Expect(streamServer.GetCancellationCount()).To(Equal(1))
			})
		})

		When("context is cancelled before any signal", func() {
			var doneCh chan struct{}

			BeforeEach(func() {
				streamServer := newMockCancellationStreamServer()
				streamServer.ctxCancel()
				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					_ = server.SubscribePageCancellations(
						&apiv1.SubscribePageCancellationsRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should exit cleanly", func() {
				Expect(true).To(BeTrue())
			})
		})

		When("the cancellation channel is closed", func() {
			var (
				err    error
				doneCh chan struct{}
			)

			BeforeEach(func() {
				// Pre-close the channel to trigger the !ok path
				closedChan := make(chan struct{})
				close(closedChan)
				chatManager.cancellationChans = []chan struct{}{closedChan}

				streamServer := newMockCancellationStreamServer()
				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					err = server.SubscribePageCancellations(
						&apiv1.SubscribePageCancellationsRequest{Page: "test-page"},
						streamServer,
					)
				}()

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should return nil", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("send fails after receiving a cancellation signal", func() {
			var (
				err    error
				doneCh chan struct{}
			)

			BeforeEach(func() {
				ch1 := make(chan struct{}, 1)
				// ch2 is used after re-subscribe; provide one so the mock doesn't create a new ad-hoc channel
				ch2 := make(chan struct{}, 1)
				chatManager.cancellationChans = []chan struct{}{ch1, ch2}

				streamServer := newMockCancellationStreamServer()
				streamServer.sendErr = status.Error(codes.Internal, "send failed after cancel")
				doneCh = make(chan struct{})

				go func() {
					defer close(doneCh)
					err = server.SubscribePageCancellations(
						&apiv1.SubscribePageCancellationsRequest{Page: "test-page"},
						streamServer,
					)
				}()

				// Trigger the cancellation signal
				ch1 <- struct{}{}

				Eventually(doneCh, "1s", "10ms").Should(BeClosed())
			})

			It("should return the send error", func() {
				Expect(err).To(HaveOccurred())
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Internal))
			})
		})
	})

	Describe("RequestPermissionFromUser blocking behavior", func() {
		When("the response arrives after a delay", func() {
			var (
				resp     *apiv1.RequestPermissionFromUserResponse
				err      error
				doneCh   chan struct{}
				duration time.Duration
			)

			BeforeEach(func() {
				chatManager.requestPermissionResponse = "deny"
				doneCh = make(chan struct{})
				startTime := time.Now()

				go func() {
					defer close(doneCh)
					resp, err = server.RequestPermissionFromUser(ctx, &apiv1.RequestPermissionFromUserRequest{
						Page:        "test-page",
						RequestId:   "perm-req-1",
						Title:       "Execute dangerous command",
						Description: "rm -rf /tmp/test",
						Options: []*apiv1.ChatPermissionOption{
							{OptionId: "allow", Label: "Allow", Description: "Allow this action"},
							{OptionId: "deny", Label: "Deny", Description: "Deny this action"},
						},
					})
					duration = time.Since(startTime)
				}()

				Eventually(doneCh, "2s", "10ms").Should(BeClosed())
			})

			It("should not error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return the selected option ID", func() {
				Expect(resp.SelectedOptionId).To(Equal("deny"))
			})

			It("should have called RequestPermission with converted options", func() {
				Expect(chatManager.requestPermissionCalls).To(HaveLen(1))
				call := chatManager.requestPermissionCalls[0]
				Expect(call.options).To(HaveLen(2))
				Expect(call.options[0].OptionID).To(Equal("allow"))
				Expect(call.options[0].Label).To(Equal("Allow"))
				Expect(call.options[0].Description).To(Equal("Allow this action"))
				Expect(call.options[1].OptionID).To(Equal("deny"))
			})

			It("should complete quickly since mock returns immediately", func() {
				Expect(duration).To(BeNumerically("<", time.Second))
			})
		})
	})
})

// disconnectableInventory is a minimal fake AgentInventory (see
// agent_inventory_test.go for the full one) that records PoolDisconnected
// calls for the stream-exit hook.
type disconnectableInventory struct {
	disconnected bool
}

func (*disconnectableInventory) List() []*apiv1.AgentInfo         { return nil }
func (*disconnectableInventory) FindByID(string) *apiv1.AgentInfo { return nil }
func (*disconnectableInventory) DefaultAgentID() string           { return "local-acp" }
func (*disconnectableInventory) RegisterPoolAgent(_ *apiv1.RegisterPoolAgentRequest) error {
	return nil
}

func (d *disconnectableInventory) PoolDisconnected() { d.disconnected = true }

var _ = Describe("SubscribeInstanceRequests inventory hook", func() {
	When("the instance request stream ends", func() {
		var (
			inv     *disconnectableInventory
			testSrv *v1.Server
		)

		BeforeEach(func() {
			var err error
			inv = &disconnectableInventory{}
			testSrv, err = v1.NewServer(
				v1.BuildInfo{Commit: "test-commit", BuildTime: time.Now()},
				noOpPageReaderMutator{},
				noOpBleveIndexQueryer{},
				noOpFrontmatterIndexQueryer{},
				lumber.NewConsoleLogger(lumber.WARN),
				newMockChatBufferManager(),
				noOpPageOpener{},
			)
			Expect(err).NotTo(HaveOccurred())
			testSrv = testSrv.WithAgentInventory(inv)

			streamServer := &mockInstanceRequestStreamServer{contextDone: true}
			doneCh := make(chan struct{})
			go func() {
				defer close(doneCh)
				_ = testSrv.SubscribeInstanceRequests(
					&apiv1.SubscribeInstanceRequestsRequest{},
					streamServer,
				)
			}()
			Eventually(doneCh, "1s", "10ms").Should(BeClosed())
		})

		It("should mark pool agents unavailable in the inventory", func() {
			Expect(inv.disconnected).To(BeTrue())
		})
	})
})

var _ = Describe("GetChatMessages", func() {
	var testCtx context.Context

	When("the page has messages including synthetic agent_changed records", func() {
		var (
			testSrv *v1.Server
			resp    *apiv1.GetChatMessagesResponse
			err     error
		)

		BeforeEach(func() {
			testCtx = context.Background()
			mgr := chatbuffer.NewManager()
			DeferCleanup(mgr.Close)
			testSrv, err = v1.NewServer(
				v1.BuildInfo{Commit: "test-commit", BuildTime: time.Now()},
				noOpPageReaderMutator{},
				noOpBleveIndexQueryer{},
				noOpFrontmatterIndexQueryer{},
				lumber.NewConsoleLogger(lumber.WARN),
				mgr,
				noOpPageOpener{},
			)
			Expect(err).NotTo(HaveOccurred())
			// oldest → newest: assistant, synthetic, assistant
			_, _ = mgr.AddAssistantMessage("test-page", "hello", "", "local-acp", "Assistant")
			mgr.NotifyAgentChanged("test-page", "new-agent", "New Agent", "alice")
			_, _ = mgr.AddAssistantMessage("test-page", "hi", "", "local-acp", "Assistant")

			resp, err = testSrv.GetChatMessages(testCtx, &apiv1.GetChatMessagesRequest{Page: "test-page"})
		})

		It("should not error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return only real messages, oldest first", func() {
			Expect(resp.GetMessages()).To(HaveLen(2))
			Expect(resp.GetMessages()[0].GetContent()).To(Equal("hello"))
			Expect(resp.GetMessages()[1].GetContent()).To(Equal("hi"))
		})
	})

	When("a limit is set", func() {
		var resp *apiv1.GetChatMessagesResponse

		BeforeEach(func() {
			mgr := chatbuffer.NewManager()
			DeferCleanup(mgr.Close)
			testSrv2, errSrv := v1.NewServer(
				v1.BuildInfo{Commit: "test-commit", BuildTime: time.Now()},
				noOpPageReaderMutator{},
				noOpBleveIndexQueryer{},
				noOpFrontmatterIndexQueryer{},
				lumber.NewConsoleLogger(lumber.WARN),
				mgr,
				noOpPageOpener{},
			)
			Expect(errSrv).NotTo(HaveOccurred())
			for _, c := range []string{"one", "two", "three"} {
				_, _ = mgr.AddAssistantMessage("test-page", c, "", "local-acp", "Assistant")
			}
			resp, _ = testSrv2.GetChatMessages(testCtx, &apiv1.GetChatMessagesRequest{Page: "test-page", Limit: 2})
		})

		It("should return only the newest messages within the limit", func() {
			contents := []string{}
			for _, m := range resp.GetMessages() {
				contents = append(contents, m.GetContent())
			}
			Expect(contents).To(Equal([]string{"two", "three"}))
		})
	})

	When("page is empty", func() {
		It("should return InvalidArgument", func() {
			emptyPageSrv, errSrv := v1.NewServer(
				v1.BuildInfo{Commit: "c", BuildTime: time.Now()},
				noOpPageReaderMutator{},
				noOpBleveIndexQueryer{},
				noOpFrontmatterIndexQueryer{},
				lumber.NewConsoleLogger(lumber.WARN),
				newMockChatBufferManager(),
				noOpPageOpener{},
			)
			Expect(errSrv).NotTo(HaveOccurred())
			_, err := emptyPageSrv.GetChatMessages(context.Background(), &apiv1.GetChatMessagesRequest{Page: ""})
			st, ok := status.FromError(err)
			Expect(ok).To(BeTrue())
			Expect(st.Code()).To(Equal(codes.InvalidArgument))
		})
	})
})

var _ = Describe("AgentInventoryService pool-facing RPCs", func() {
	Describe("RegisterPoolAgent", func() {
		Describe("when the descriptor is valid", func() {
			var (
				regInv      *disconnectableInventory
				regSrv      *v1.Server
				registerErr error
			)

			BeforeEach(func() {
				regInv = &disconnectableInventory{}
				var err error
				regSrv, err = v1.NewServer(
					v1.BuildInfo{Commit: "c", BuildTime: time.Now()},
					noOpPageReaderMutator{},
					noOpBleveIndexQueryer{},
					noOpFrontmatterIndexQueryer{},
					lumber.NewConsoleLogger(lumber.WARN),
					newMockChatBufferManager(),
					noOpPageOpener{},
				)
				Expect(err).NotTo(HaveOccurred())
				regSrv = regSrv.WithAgentInventory(regInv)
				_, registerErr = regSrv.RegisterPoolAgent(context.Background(), &apiv1.RegisterPoolAgentRequest{
					Id:       "local-acp",
					Protocol: apiv1.AgentProtocol_ACP_LOCAL,
				})
			})

			It("should not error", func() {
				Expect(registerErr).NotTo(HaveOccurred())
			})
		})

		Describe("when the inventory is not configured", func() {
			It("should return FailedPrecondition", func() {
				noInvSrv, errSrv := v1.NewServer(
					v1.BuildInfo{Commit: "c", BuildTime: time.Now()},
					noOpPageReaderMutator{},
					noOpBleveIndexQueryer{},
					noOpFrontmatterIndexQueryer{},
					lumber.NewConsoleLogger(lumber.WARN),
					newMockChatBufferManager(),
					noOpPageOpener{},
				)
				Expect(errSrv).NotTo(HaveOccurred())
				_, err := noInvSrv.RegisterPoolAgent(context.Background(), &apiv1.RegisterPoolAgentRequest{})
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.FailedPrecondition))
			})
		})

		Describe("when the registry rejects the descriptor (unsupported protocol)", func() {
			It("should return InvalidArgument", func() {
				rejSrv, rejErr := v1.NewServer(
					v1.BuildInfo{Commit: "c", BuildTime: time.Now()},
					noOpPageReaderMutator{},
					noOpBleveIndexQueryer{},
					noOpFrontmatterIndexQueryer{},
					lumber.NewConsoleLogger(lumber.WARN),
					newMockChatBufferManager(),
					noOpPageOpener{},
				)
				Expect(rejErr).NotTo(HaveOccurred())
				rejSrv = rejSrv.WithAgentInventory(wikiserver.NewAgentRegistry())
				_, err := rejSrv.RegisterPoolAgent(context.Background(), &apiv1.RegisterPoolAgentRequest{
					Id:       "unknown-agent",
					Protocol: apiv1.AgentProtocol_AGENT_PROTOCOL_UNSPECIFIED,
				})
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})
	})

	Describe("NotifyAgentAttached", func() {
		Describe("when the pool reports an attachment", func() {
			It("should not error and record the effective agent", func() {
				mgr := newMockChatBufferManager()
				attachSrv, errSrv := v1.NewServer(
					v1.BuildInfo{Commit: "test-commit", BuildTime: time.Now()},
					noOpPageReaderMutator{},
					noOpBleveIndexQueryer{},
					noOpFrontmatterIndexQueryer{},
					lumber.NewConsoleLogger(lumber.WARN),
					mgr,
					noOpPageOpener{},
				)
				Expect(errSrv).NotTo(HaveOccurred())
				_, err := attachSrv.NotifyAgentAttached(context.Background(), &apiv1.NotifyAgentAttachedRequest{
					Page:    "test-page",
					AgentId: "local-acp",
				})
				Expect(err).NotTo(HaveOccurred())
			})
		})

		Describe("when page is empty", func() {
			It("should return InvalidArgument", func() {
				emptySrv, errSrv := v1.NewServer(
					v1.BuildInfo{Commit: "c", BuildTime: time.Now()},
					noOpPageReaderMutator{},
					noOpBleveIndexQueryer{},
					noOpFrontmatterIndexQueryer{},
					lumber.NewConsoleLogger(lumber.WARN),
					newMockChatBufferManager(),
					noOpPageOpener{},
				)
				Expect(errSrv).NotTo(HaveOccurred())
				_, err := emptySrv.NotifyAgentAttached(context.Background(), &apiv1.NotifyAgentAttachedRequest{Page: ""})
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.InvalidArgument))
			})
		})
	})

	Describe("GetChatAttachment", func() {
		var (
			server *v1.Server
			ctx    context.Context
		)

		BeforeEach(func() {
			ctx = context.Background()

			var err error
			server, err = v1.NewServer(
				v1.BuildInfo{Commit: "c", BuildTime: time.Now()},
				noOpPageReaderMutator{},
				noOpBleveIndexQueryer{},
				noOpFrontmatterIndexQueryer{},
				lumber.NewConsoleLogger(lumber.WARN),
				newMockChatBufferManager(),
				noOpPageOpener{},
			)
			Expect(err).NotTo(HaveOccurred())
		})

		When("no attachment store is configured", func() {
			var (
				err error
			)

			BeforeEach(func() {
				_, err = server.GetChatAttachment(ctx, &apiv1.GetChatAttachmentRequest{Id: "some-id"})
			})

			It("should return Unavailable", func() {
				st, ok := status.FromError(err)
				Expect(ok).To(BeTrue())
				Expect(st.Code()).To(Equal(codes.Unavailable))
			})
		})

		When("an attachment store is configured", func() {
			var (
				attachmentServer *v1.Server
				store            *fakeAttachmentStore
			)

			BeforeEach(func() {
				store = &fakeAttachmentStore{}
				var err error
				attachmentServer, err = v1.NewServer(
					v1.BuildInfo{Commit: "c", BuildTime: time.Now()},
					noOpPageReaderMutator{},
					noOpBleveIndexQueryer{},
					noOpFrontmatterIndexQueryer{},
					lumber.NewConsoleLogger(lumber.WARN),
					newMockChatBufferManager(),
					noOpPageOpener{},
				)
				Expect(err).NotTo(HaveOccurred())
				attachmentServer = attachmentServer.WithChatAttachmentStore(store)
			})

			When("id is empty", func() {
				var err error

				BeforeEach(func() {
					_, err = attachmentServer.GetChatAttachment(ctx, &apiv1.GetChatAttachmentRequest{Id: ""})
				})

				It("should return InvalidArgument", func() {
					st, ok := status.FromError(err)
					Expect(ok).To(BeTrue())
					Expect(st.Code()).To(Equal(codes.InvalidArgument))
				})
			})

			When("attachment is found", func() {
				var (
					resp *apiv1.GetChatAttachmentResponse
					err  error
				)

				BeforeEach(func() {
					store.attachment = &chatattachment.Attachment{
						ID:       "abc-123",
						Filename: "screenshot.png",
						MIMEType: "image/png",
						Data:     []byte{0x89, 0x50, 0x4e, 0x47},
					}
					resp, err = attachmentServer.GetChatAttachment(ctx, &apiv1.GetChatAttachmentRequest{Id: "abc-123"})
				})

				It("should not error", func() {
					Expect(err).NotTo(HaveOccurred())
				})

				It("should return the attachment data", func() {
					Expect(resp.Data).To(Equal([]byte{0x89, 0x50, 0x4e, 0x47}))
				})

				It("should return the mime type", func() {
					Expect(resp.MimeType).To(Equal("image/png"))
				})
			})

			When("attachment is not found", func() {
				var err error

				BeforeEach(func() {
					store.notFoundErr = true
					_, err = attachmentServer.GetChatAttachment(ctx, &apiv1.GetChatAttachmentRequest{Id: "missing-id"})
				})

				It("should return NotFound", func() {
					st, ok := status.FromError(err)
					Expect(ok).To(BeTrue())
					Expect(st.Code()).To(Equal(codes.NotFound))
				})
			})

			When("id is invalid", func() {
				var err error

				BeforeEach(func() {
					store.invalidIDErr = true
					_, err = attachmentServer.GetChatAttachment(ctx, &apiv1.GetChatAttachmentRequest{Id: "bad!id"})
				})

				It("should return InvalidArgument", func() {
					st, ok := status.FromError(err)
					Expect(ok).To(BeTrue())
					Expect(st.Code()).To(Equal(codes.InvalidArgument))
				})
			})
		})
	})
})

var _ = Describe("ToolCallPromotion", func() {
	var (
		promoter    *v1.ToolCallPromotion
		chatManager *mockChatBufferManager
	)

	BeforeEach(func() {
		chatManager = newMockChatBufferManager()
		promoter = v1.NewToolCallPromotion()
	})

	Describe("TrackStart", func() {
		When("called twice for the same tool call ID", func() {
			BeforeEach(func() {
				promoter.TrackStart(chatManager, "tc-1", "msg-1", "page1", "Title A", "read", "detail A")
				promoter.TrackStart(chatManager, "tc-1", "msg-1", "page1", "Title B", "read", "detail B")
			})

			It("should not immediately notify background task", func() {
				Expect(chatManager.notifyBackgroundTaskCalls).To(BeEmpty())
			})
		})

		When("called with empty title and detail on a second call (should not overwrite)", func() {
			BeforeEach(func() {
				promoter.TrackStart(chatManager, "tc-2", "msg-2", "page2", "Original Title", "read", "original detail")
				promoter.TrackStart(chatManager, "tc-2", "msg-2", "page2", "", "read", "")
			})

			It("should not immediately notify background task", func() {
				Expect(chatManager.notifyBackgroundTaskCalls).To(BeEmpty())
			})
		})
	})

	Describe("TrackComplete", func() {
		When("called with an unknown tool call ID", func() {
			var completedWithoutPanic bool

			BeforeEach(func() {
				promoter.TrackComplete(chatManager, "no-such-tc", "completed", "done")
				completedWithoutPanic = true
			})

			It("should not panic", func() {
				Expect(completedWithoutPanic).To(BeTrue())
			})

			It("should not notify background task", func() {
				Expect(chatManager.notifyBackgroundTaskCalls).To(BeEmpty())
			})
		})

		When("completing a tracked tool call that has not been promoted yet", func() {
			BeforeEach(func() {
				promoter.TrackStart(chatManager, "tc-1", "msg-1", "page1", "Reading file", "read", "server.go:42")
				promoter.TrackComplete(chatManager, "tc-1", "completed", "done")
			})

			It("should not notify background task (no promotion occurred)", func() {
				Expect(chatManager.notifyBackgroundTaskCalls).To(BeEmpty())
			})
		})
	})
})

func (m *mockChatBufferManager) RequestPermission(_ context.Context, page, requestID, title, description string, options []chatbuffer.PermissionOption) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requestPermissionCalls = append(m.requestPermissionCalls, requestPermissionArgs{page, requestID, title, description, options})
	return m.requestPermissionResponse
}

var _ = Describe("ChatService streaming SendHeader error propagation", func() {
	var (
		testSrv   *v1.Server
		headerErr error
	)

	BeforeEach(func() {
		headerErr = errors.New("header write failed")
		var err error
		testSrv, err = v1.NewServer(
			v1.BuildInfo{Commit: "test-commit", BuildTime: time.Now()},
			noOpPageReaderMutator{},
			noOpBleveIndexQueryer{},
			noOpFrontmatterIndexQueryer{},
			lumber.NewConsoleLogger(lumber.WARN),
			newMockChatBufferManager(),
			noOpPageOpener{},
		)
		Expect(err).NotTo(HaveOccurred())
	})

	When("SendHeader fails on SubscribeInstanceRequests", func() {
		var (
			stream *mockInstanceRequestStreamServer
			err    error
		)

		BeforeEach(func() {
			stream = &mockInstanceRequestStreamServer{sendHeaderErr: headerErr}
			err = testSrv.SubscribeInstanceRequests(&apiv1.SubscribeInstanceRequestsRequest{}, stream)
		})

		It("should invoke SendHeader", func() {
			Expect(stream.sendHeaderCalled).To(BeTrue())
		})

		It("should return the SendHeader error", func() {
			Expect(err).To(MatchError("header write failed"))
		})
	})

	When("SendHeader fails on SubscribePageCancellations", func() {
		var (
			stream *mockCancellationStreamServer
			err    error
		)

		BeforeEach(func() {
			stream = newMockCancellationStreamServer()
			stream.sendHeaderErr = headerErr
			err = testSrv.SubscribePageCancellations(&apiv1.SubscribePageCancellationsRequest{Page: "home"}, stream)
		})

		It("should invoke SendHeader", func() {
			Expect(stream.sendHeaderCalled).To(BeTrue())
		})

		It("should return the SendHeader error", func() {
			Expect(err).To(MatchError("header write failed"))
		})
	})

	When("SendHeader fails on SubscribePageChatMessages", func() {
		var (
			stream *mockChatMessagesStreamServer
			err    error
		)

		BeforeEach(func() {
			stream = &mockChatMessagesStreamServer{sendHeaderErr: headerErr}
			err = testSrv.SubscribePageChatMessages(&apiv1.SubscribePageChatMessagesRequest{Page: "home"}, stream)
		})

		It("should invoke SendHeader", func() {
			Expect(stream.sendHeaderCalled).To(BeTrue())
		})

		It("should return the SendHeader error", func() {
			Expect(err).To(MatchError("header write failed"))
		})
	})

	When("SendHeader fails on SubscribeChat", func() {
		var (
			stream *mockChatStreamServer
			err    error
		)

		BeforeEach(func() {
			stream = &mockChatStreamServer{sendHeaderErr: headerErr}
			err = testSrv.SubscribeChat(&apiv1.SubscribeChatRequest{Page: "home"}, stream)
		})

		It("should invoke SendHeader", func() {
			Expect(stream.sendHeaderCalled).To(BeTrue())
		})

		It("should return the SendHeader error", func() {
			Expect(err).To(MatchError("header write failed"))
		})
	})
})
