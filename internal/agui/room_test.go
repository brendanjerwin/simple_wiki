//revive:disable:dot-imports
package agui_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	internalagui "github.com/brendanjerwin/simple_wiki/internal/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
	"github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/tailscale"
)

type stubPageBinder struct {
	mu       sync.RWMutex
	bindings map[string]string
}

func (b *stubPageBinder) BoundAgentID(page string) string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.bindings[page]
}

func (b *stubPageBinder) Set(page, agentID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bindings == nil {
		b.bindings = make(map[string]string)
	}
	b.bindings[page] = agentID
}

func startSSESubscriber(ctx context.Context, client *http.Client, url string) (<-chan agui.RawEvent, func()) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	Expect(err).NotTo(HaveOccurred())
	req.Header.Set("Accept", "text/event-stream")

	resp, err := client.Do(req)
	Expect(err).NotTo(HaveOccurred())
	Expect(resp.StatusCode).To(Equal(http.StatusOK))

	ch := make(chan agui.RawEvent, 128)
	go func() {
		defer close(ch)
		defer func() { _ = resp.Body.Close() }()
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			evt, ok, parseErr := agui.ParseSSEDataLine(scanner.Text())
			if parseErr == nil && ok {
				ch <- evt
			}
		}
	}()
	return ch, func() { _ = resp.Body.Close() }
}

func collectEventsUntil(ch <-chan agui.RawEvent, stopType string, timeout time.Duration) []agui.RawEvent {
	var collected []agui.RawEvent
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case evt, ok := <-ch:
			if !ok {
				return collected
			}
			collected = append(collected, evt)
			if evt.Type == stopType {
				return collected
			}
		case <-timer.C:
			return collected
		}
	}
}

func eventTypesOf(events []agui.RawEvent) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Type
	}
	return out
}

var _ = Describe("RoomHub and RoomEndpoints", func() {
	Describe("multiplayer fan-out, in-process harness memories, and late-joiner snapshot replay", func() {
		var (
			backendSrv   *httptest.Server
			hubSrv       *httptest.Server
			gotBackendIn atomic.Value
			tabAEvents   []agui.RawEvent
			tabBEvents   []agui.RawEvent
			tabCSnapshot []agui.RawEvent
			postStatus   int
		)

		BeforeEach(func() {
			backendSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in agui.RunAgentInput
				Expect(json.NewDecoder(r.Body).Decode(&in)).NotTo(HaveOccurred())
				gotBackendIn.Store(in)

				agui.WriteSSEHeaders(w)
				sse, err := agui.NewSSEWriter(w)
				Expect(err).NotTo(HaveOccurred())

				// Attempt to spoof memories_injected from remote backend — hub MUST drop it.
				Expect(sse.WriteEvent(agui.ActivitySnapshotEvent{
					Type:         agui.EventTypeActivitySnapshot,
					MessageID:    "remote-msg-1",
					ActivityType: "memories_injected",
					Content:      map[string]any{"query": "spoofed", "chunks": []any{}},
					Replace:      true,
				})).NotTo(HaveOccurred())

				Expect(sse.WriteEvent(agui.ReasoningStartEvent{Type: agui.EventTypeReasoningStart, MessageID: "remote-msg-1"})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.ReasoningMessageStartEvent{Type: agui.EventTypeReasoningMessageStart, MessageID: "remote-msg-1", Role: agui.RoleReasoning})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.ReasoningMessageContentEvent{Type: agui.EventTypeReasoningMessageContent, MessageID: "remote-msg-1", Delta: "checking wiki..."})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.ReasoningMessageEndEvent{Type: agui.EventTypeReasoningMessageEnd, MessageID: "remote-msg-1"})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.ReasoningEndEvent{Type: agui.EventTypeReasoningEnd, MessageID: "remote-msg-1"})).NotTo(HaveOccurred())

				Expect(sse.WriteEvent(agui.ToolCallStartEvent{
					Type:            agui.EventTypeToolCallStart,
					ToolCallID:      "tc-1",
					ToolCallName:    "ReadPage",
					ParentMessageID: "remote-msg-1",
					Timestamp:       1700000000000,
				})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.ToolCallArgsEvent{Type: agui.EventTypeToolCallArgs, ToolCallID: "tc-1", Delta: `{"page":"chores"}`})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.ToolCallEndEvent{Type: agui.EventTypeToolCallEnd, ToolCallID: "tc-1"})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.ToolCallResultEvent{
					Type:       agui.EventTypeToolCallResult,
					MessageID:  "remote-msg-1",
					ToolCallID: "tc-1",
					Content:    "Trash is Tuesday",
					Role:       agui.RoleTool,
				})).NotTo(HaveOccurred())

				Expect(sse.WriteEvent(agui.ActivitySnapshotEvent{
					Type:         agui.EventTypeActivitySnapshot,
					MessageID:    "remote-msg-1",
					ActivityType: "PLAN",
					Content:      map[string]any{"entries": []map[string]string{{"content": "Answer user", "status": "completed"}}},
					Replace:      true,
				})).NotTo(HaveOccurred())

				Expect(sse.WriteEvent(agui.TextMessageStartEvent{Type: agui.EventTypeTextMessageStart, MessageID: "remote-msg-1", Role: agui.RoleAssistant})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.TextMessageContentEvent{Type: agui.EventTypeTextMessageContent, MessageID: "remote-msg-1", Delta: "Trash goes out "})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.TextMessageContentEvent{Type: agui.EventTypeTextMessageContent, MessageID: "remote-msg-1", Delta: "Tuesday."})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.TextMessageEndEvent{Type: agui.EventTypeTextMessageEnd, MessageID: "remote-msg-1"})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.RunFinishedEvent{Type: agui.EventTypeRunFinished, ThreadID: in.ThreadID, RunID: in.RunID, Status: agui.RunStatusSuccess})).NotTo(HaveOccurred())
			}))
			DeferCleanup(backendSrv.Close)

			reg := server.NewAgentRegistry()
			reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
				{ID: server.LocalACPAgentID, DisplayName: "Household Agent", Endpoint: backendSrv.URL + "/run", IsDefault: true},
			}, nil)

			searcher := &fakeSemanticSearcher{
				fn: func(_ context.Context, req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
					return &apiv1.SemanticSearchResponse{
						IndexReady: true,
						Results: []*apiv1.SemanticSearchResult{
							{Identifier: "chores", Title: "Chores", Score: 0.95, ChunkText: "Trash goes out Tuesday."},
						},
					}, nil
				},
			}
			harness := internalagui.NewTurnHarness(searcher, nil, nil)
			hub := internalagui.NewRoomHub(reg, nil, internalagui.NewOutboundClient(backendSrv.Client()), harness)
			endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
			Expect(err).NotTo(HaveOccurred())

			hubSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := tailscale.ContextWithIdentity(r.Context(), tailscale.NewIdentity("alice@example.com", "Alice", ""))
				endpoints.ServeHTTP(w, r.WithContext(ctx))
			}))
			DeferCleanup(hubSrv.Close)

			subCtx, cancelSubs := context.WithCancel(context.Background())
			DeferCleanup(cancelSubs)

			tabACh, closeA := startSSESubscriber(subCtx, hubSrv.Client(), hubSrv.URL+"/api/agui/threads/home/events")
			DeferCleanup(closeA)
			tabBCh, closeB := startSSESubscriber(subCtx, hubSrv.Client(), hubSrv.URL+"/api/agui/threads/home/events")
			DeferCleanup(closeB)

			// Consume initial empty MESSAGES_SNAPSHOT from both tabs before posting.
			Expect(collectEventsUntil(tabACh, agui.EventTypeMessagesSnapshot, 2*time.Second)).To(HaveLen(1))
			Expect(collectEventsUntil(tabBCh, agui.EventTypeMessagesSnapshot, 2*time.Second)).To(HaveLen(1))

			postReq, err := http.NewRequestWithContext(context.Background(), http.MethodPost, hubSrv.URL+"/api/agui/run",
				strings.NewReader(`{"threadId":"home","messages":[{"role":"user","content":"When is trash day?"}]}`))
			Expect(err).NotTo(HaveOccurred())
			postReq.Header.Set("Content-Type", "application/json")
			postReq.Header.Set("Accept", "application/json")
			postResp, err := hubSrv.Client().Do(postReq)
			Expect(err).NotTo(HaveOccurred())
			postStatus = postResp.StatusCode
			_ = postResp.Body.Close()

			tabAEvents = collectEventsUntil(tabACh, agui.EventTypeRunFinished, 5*time.Second)
			tabBEvents = collectEventsUntil(tabBCh, agui.EventTypeRunFinished, 5*time.Second)

			// Late-joining Tab C subscribes after turn completion.
			tabCCh, closeC := startSSESubscriber(subCtx, hubSrv.Client(), hubSrv.URL+"/api/agui/threads/home/events")
			DeferCleanup(closeC)
			tabCSnapshot = collectEventsUntil(tabCCh, agui.EventTypeActivitySnapshot, 2*time.Second)
			// Collect second ActivitySnapshot (PLAN) right behind memories_injected.
			more := collectEventsUntil(tabCCh, agui.EventTypeActivitySnapshot, 500*time.Millisecond)
			tabCSnapshot = append(tabCSnapshot, more...)
		})

		It("should return 202 Accepted for multiplayer Accept: application/json runs", func() {
			Expect(postStatus).To(Equal(http.StatusAccepted))
		})

		It("should broadcast identical canonical AG-UI events to both Tab A and Tab B", func() {
			Expect(eventTypesOf(tabAEvents)).To(Equal(eventTypesOf(tabBEvents)))
			types := eventTypesOf(tabAEvents)
			Expect(types).To(ContainElements(
				agui.EventTypeRunStarted,
				agui.EventTypeActivitySnapshot,
				agui.EventTypeReasoningStart,
				agui.EventTypeReasoningMessageContent,
				agui.EventTypeToolCallStart,
				agui.EventTypeToolCallResult,
				agui.EventTypeTextMessageStart,
				agui.EventTypeTextMessageContent,
				agui.EventTypeRunFinished,
			))
		})

		It("should emit only harness memories_injected and drop spoofed remote memories_injected", func() {
			var memSnapshots []agui.RawEvent
			for _, evt := range tabAEvents {
				if evt.Type == agui.EventTypeActivitySnapshot && evt.StringField("activityType") == "memories_injected" {
					memSnapshots = append(memSnapshots, evt)
				}
			}
			Expect(memSnapshots).To(HaveLen(1))
			Expect(string(memSnapshots[0].Fields["content"])).To(ContainSubstring("When is trash day?"))
			Expect(string(memSnapshots[0].Fields["content"])).NotTo(ContainSubstring("spoofed"))
		})

		It("should inject multiplayer speaker prefix and memories into the backend RunAgentInput", func() {
			in, ok := gotBackendIn.Load().(agui.RunAgentInput)
			Expect(ok).To(BeTrue())
			Expect(in.Messages).To(HaveLen(1))
			Expect(in.Messages[0].Content).To(Equal("[alice@example.com]: When is trash day?"))
			var hasMemCtx bool
			for _, c := range in.Context {
				if c.Description == "Injected Wiki Memories" && strings.Contains(c.Value, "Trash goes out Tuesday.") {
					hasMemCtx = true
				}
			}
			Expect(hasMemCtx).To(BeTrue())
		})

		It("should replay complete messages, reasoning, toolCalls with timestamp, memories, and plan to late-joining Tab C", func() {
			Expect(tabCSnapshot).To(HaveLen(3))
			Expect(tabCSnapshot[0].Type).To(Equal(agui.EventTypeMessagesSnapshot))

			var msgs []agui.SnapshotMessage
			Expect(json.Unmarshal(tabCSnapshot[0].Fields["messages"], &msgs)).NotTo(HaveOccurred())
			Expect(msgs).To(HaveLen(2))
			Expect(msgs[0].Role).To(Equal(agui.RoleUser))
			Expect(msgs[0].Content).To(Equal("When is trash day?"))
			Expect(msgs[0].Name).To(Equal("alice@example.com"))

			Expect(msgs[1].Role).To(Equal(agui.RoleAssistant))
			Expect(msgs[1].Content).To(Equal("Trash goes out Tuesday."))
			Expect(msgs[1].Reasoning).To(Equal("checking wiki..."))
			Expect(msgs[1].AgentDisplayName).To(Equal("Household Agent"))
			Expect(msgs[1].ToolCalls).To(HaveLen(1))
			Expect(msgs[1].ToolCalls[0].StartedAtMs).To(Equal(int64(1700000000000)))
			Expect(msgs[1].ToolCalls[0].Result).To(Equal("Trash is Tuesday"))

			Expect(tabCSnapshot[1].Type).To(Equal(agui.EventTypeActivitySnapshot))
			Expect(tabCSnapshot[1].StringField("activityType")).To(Equal("memories_injected"))
			Expect(tabCSnapshot[1].StringField("messageId")).To(Equal(msgs[1].ID))

			Expect(tabCSnapshot[2].Type).To(Equal(agui.EventTypeActivitySnapshot))
			Expect(tabCSnapshot[2].StringField("activityType")).To(Equal("PLAN"))
			Expect(tabCSnapshot[2].StringField("messageId")).To(Equal(msgs[1].ID))
		})
	})

	Describe("interrupt and atomic first-answer-wins resume across multiplayer tabs", func() {
		var (
			resumeHits  atomic.Int32
			resA        internalagui.StartRunResult
			resB        internalagui.StartRunResult
			statusA     int
			statusB     int
			finalEvents []agui.RawEvent
		)

		BeforeEach(func() {
			resumeHits.Store(0)
			backendSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in agui.RunAgentInput
				Expect(json.NewDecoder(r.Body).Decode(&in)).NotTo(HaveOccurred())

				agui.WriteSSEHeaders(w)
				sse, err := agui.NewSSEWriter(w)
				Expect(err).NotTo(HaveOccurred())

				if len(in.Resume) == 0 {
					Expect(sse.WriteEvent(agui.RunFinishedEvent{
						Type:     agui.EventTypeRunFinished,
						ThreadID: in.ThreadID,
						RunID:    in.RunID,
						Status:   agui.RunStatusInterrupt,
						Interrupts: []agui.Interrupt{
							{
								ID:      "perm-42",
								Reason:  "Run bash",
								Message: "Allow git status?",
								Options: []agui.InterruptOption{{OptionID: "allow-once", Label: "Allow once"}},
							},
						},
					})).NotTo(HaveOccurred())
					return
				}

				resumeHits.Add(1)
				Expect(sse.WriteEvent(agui.TextMessageStartEvent{Type: agui.EventTypeTextMessageStart, MessageID: "r2", Role: agui.RoleAssistant})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.TextMessageContentEvent{Type: agui.EventTypeTextMessageContent, MessageID: "r2", Delta: "Approved and done."})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.TextMessageEndEvent{Type: agui.EventTypeTextMessageEnd, MessageID: "r2"})).NotTo(HaveOccurred())
				Expect(sse.WriteEvent(agui.RunFinishedEvent{Type: agui.EventTypeRunFinished, ThreadID: in.ThreadID, RunID: in.RunID, Status: agui.RunStatusSuccess})).NotTo(HaveOccurred())
			}))
			DeferCleanup(backendSrv.Close)

			reg := server.NewAgentRegistry()
			reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
				{ID: server.LocalACPAgentID, DisplayName: "Agent", Endpoint: backendSrv.URL + "/run", IsDefault: true},
			}, nil)
			hub := internalagui.NewRoomHub(reg, nil, internalagui.NewOutboundClient(backendSrv.Client()), nil)
			endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
			Expect(err).NotTo(HaveOccurred())
			hubSrv := httptest.NewServer(endpoints)
			DeferCleanup(hubSrv.Close)

			subCtx, cancelSub := context.WithCancel(context.Background())
			DeferCleanup(cancelSub)
			subCh, closeSub := startSSESubscriber(subCtx, hubSrv.Client(), hubSrv.URL+"/api/agui/threads/ops/events")
			DeferCleanup(closeSub)
			Expect(collectEventsUntil(subCh, agui.EventTypeMessagesSnapshot, 2*time.Second)).To(HaveLen(1))

			// Trigger turn that pauses on perm-42.
			req1, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, hubSrv.URL+"/api/agui/run",
				strings.NewReader(`{"threadId":"ops","messages":[{"role":"user","content":"check status"}]}`))
			req1.Header.Set("Accept", "application/json")
			resp1, err := hubSrv.Client().Do(req1)
			Expect(err).NotTo(HaveOccurred())
			_ = resp1.Body.Close()

			interruptedEvents := collectEventsUntil(subCh, agui.EventTypeRunFinished, 3*time.Second)
			Expect(interruptedEvents[len(interruptedEvents)-1].StringField("status")).To(Equal(agui.RunStatusInterrupt))

			// Race two concurrent resume POSTs from Tab A and Tab B.
			var wg sync.WaitGroup
			wg.Add(2)
			doResume := func(dst *internalagui.StartRunResult, statusDst *int) {
				defer wg.Done()
				req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, hubSrv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"ops","resume":[{"interruptId":"perm-42","response":"allow-once"}]}`))
				req.Header.Set("Accept", "application/json")
				resp, reqErr := hubSrv.Client().Do(req)
				Expect(reqErr).NotTo(HaveOccurred())
				*statusDst = resp.StatusCode
				Expect(json.NewDecoder(resp.Body).Decode(dst)).NotTo(HaveOccurred())
				_ = resp.Body.Close()
			}
			go doResume(&resA, &statusA)
			go doResume(&resB, &statusB)
			wg.Wait()

			finalEvents = collectEventsUntil(subCh, agui.EventTypeRunFinished, 3*time.Second)
		})

		It("should allow exactly one winner to resume the backend and return AlreadyResolved to the loser", func() {
			Expect(resumeHits.Load()).To(Equal(int32(1)))
			Expect(resA.AlreadyResolved != resB.AlreadyResolved).To(BeTrue())
			Expect([]int{statusA, statusB}).To(ConsistOf(http.StatusAccepted, http.StatusOK))
		})

		It("should broadcast interrupt_resolved and stream the resumed completion", func() {
			var sawResolved, sawText bool
			for _, evt := range finalEvents {
				if evt.Type == agui.EventTypeCustom && evt.StringField("name") == internalagui.CustomEventInterruptResolved {
					sawResolved = true
				}
				if evt.Type == agui.EventTypeTextMessageContent && evt.StringField("delta") == "Approved and done." {
					sawText = true
				}
			}
			Expect(sawResolved).To(BeTrue())
			Expect(sawText).To(BeTrue())
		})
	})

	Describe("cancel, clear, agent switch handoff, status, and single-run SSE / fallback", func() {
		It("should cancel a suspended interrupt and send a cancellation resume to the backend", func() {
			cancelResumeReceived := make(chan string, 1)
			backendSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in agui.RunAgentInput
				_ = json.NewDecoder(r.Body).Decode(&in)
				agui.WriteSSEHeaders(w)
				sse, _ := agui.NewSSEWriter(w)
				if len(in.Resume) == 0 {
					_ = sse.WriteEvent(agui.RunFinishedEvent{
						Type:       agui.EventTypeRunFinished,
						ThreadID:   in.ThreadID,
						RunID:      in.RunID,
						Status:     agui.RunStatusInterrupt,
						Interrupts: []agui.Interrupt{{ID: "perm-cancel", Reason: "Test"}},
					})
					return
				}
				cancelResumeReceived <- in.Resume[0].InterruptID
				_ = sse.WriteEvent(agui.RunFinishedEvent{Type: agui.EventTypeRunFinished, ThreadID: in.ThreadID, RunID: in.RunID, Status: agui.RunStatusCancelled})
			}))
			DeferCleanup(backendSrv.Close)

			reg := server.NewAgentRegistry()
			reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
				{ID: server.LocalACPAgentID, Endpoint: backendSrv.URL + "/run", IsDefault: true},
			}, nil)
			hub := internalagui.NewRoomHub(reg, nil, internalagui.NewOutboundClient(backendSrv.Client()), nil)
			endpoints, _ := internalagui.NewRoomEndpoints(hub, nil)
			hubSrv := httptest.NewServer(endpoints)
			DeferCleanup(hubSrv.Close)

			subCtx, cancelSub := context.WithCancel(context.Background())
			DeferCleanup(cancelSub)
			subCh, closeSub := startSSESubscriber(subCtx, hubSrv.Client(), hubSrv.URL+"/api/agui/threads/p1/events")
			DeferCleanup(closeSub)
			Expect(collectEventsUntil(subCh, agui.EventTypeMessagesSnapshot, 2*time.Second)).To(HaveLen(1))

			req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, hubSrv.URL+"/api/agui/run",
				strings.NewReader(`{"threadId":"p1","messages":[{"role":"user","content":"go"}]}`))
			req.Header.Set("Accept", "application/json")
			resp, err := hubSrv.Client().Do(req)
			Expect(err).NotTo(HaveOccurred())
			_ = resp.Body.Close()
			Expect(collectEventsUntil(subCh, agui.EventTypeRunFinished, 2*time.Second)).NotTo(BeEmpty())

			cancelReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, hubSrv.URL+"/api/agui/threads/p1/cancel", nil)
			cancelResp, err := hubSrv.Client().Do(cancelReq)
			Expect(err).NotTo(HaveOccurred())
			Expect(cancelResp.StatusCode).To(Equal(http.StatusOK))
			_ = cancelResp.Body.Close()

			Eventually(cancelResumeReceived, 3*time.Second).Should(Receive(Equal("perm-cancel")))
		})

		It("should handle single-run SSE streaming, agent switch handoff, status, and DELETE clear", func() {
			var receivedContexts []agui.ContextItem
			var ctxMu sync.Mutex
			backendSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/healthz" {
					w.WriteHeader(http.StatusOK)
					return
				}
				var in agui.RunAgentInput
				_ = json.NewDecoder(r.Body).Decode(&in)
				ctxMu.Lock()
				receivedContexts = in.Context
				ctxMu.Unlock()

				agui.WriteSSEHeaders(w)
				sse, _ := agui.NewSSEWriter(w)
				_ = sse.WriteEvent(agui.TextMessageStartEvent{Type: agui.EventTypeTextMessageStart, MessageID: "m", Role: agui.RoleAssistant})
				_ = sse.WriteEvent(agui.TextMessageContentEvent{Type: agui.EventTypeTextMessageContent, MessageID: "m", Delta: "reply"})
				_ = sse.WriteEvent(agui.TextMessageEndEvent{Type: agui.EventTypeTextMessageEnd, MessageID: "m"})
				_ = sse.WriteEvent(agui.RunFinishedEvent{Type: agui.EventTypeRunFinished, ThreadID: in.ThreadID, RunID: in.RunID, Status: agui.RunStatusSuccess})
			}))
			DeferCleanup(backendSrv.Close)

			reg := server.NewAgentRegistry()
			reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
				{ID: "agent-a", DisplayName: "Agent A", Endpoint: backendSrv.URL + "/run", IsDefault: true},
				{ID: "agent-b", DisplayName: "Agent B", Endpoint: backendSrv.URL + "/run"},
			}, nil)
			binder := &stubPageBinder{}
			hub := internalagui.NewRoomHub(reg, binder, internalagui.NewOutboundClient(backendSrv.Client()), nil)
			endpoints, _ := internalagui.NewRoomEndpoints(hub, nil)
			hubSrv := httptest.NewServer(endpoints)
			DeferCleanup(hubSrv.Close)

			// 1. Single-run SSE POST (Dojo style, Accept: text/event-stream) on agent-a.
			sseReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, hubSrv.URL+"/api/agui/run",
				strings.NewReader(`{"threadId":"notes","runId":"run-1","messages":[{"role":"user","content":"first turn"}]}`))
			sseReq.Header.Set("Accept", "text/event-stream")
			sseResp, err := hubSrv.Client().Do(sseReq)
			Expect(err).NotTo(HaveOccurred())
			Expect(sseResp.StatusCode).To(Equal(http.StatusOK))
			scanner := agui.NewSSEScanner(sseResp.Body)
			var streamTypes []string
			for scanner.Scan() {
				evt, ok, _ := agui.ParseSSEDataLine(scanner.Text())
				if ok {
					streamTypes = append(streamTypes, evt.Type)
				}
			}
			_ = sseResp.Body.Close()
			Expect(streamTypes).To(ContainElements(agui.EventTypeRunStarted, agui.EventTypeTextMessageContent, agui.EventTypeRunFinished))

			// 2. Switch page binding to agent-b and verify handoff transcript is passed on next turn.
			binder.Set("notes", "agent-b")
			hub.NotifyAgentChanged("notes", "agent-b", "Agent B", "alice")

			sseReq2, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, hubSrv.URL+"/api/agui/run",
				strings.NewReader(`{"threadId":"notes","runId":"run-2","messages":[{"role":"user","content":"second turn"}]}`))
			sseReq2.Header.Set("Accept", "text/event-stream")
			sseResp2, err := hubSrv.Client().Do(sseReq2)
			Expect(err).NotTo(HaveOccurred())
			_, _ = io.ReadAll(sseResp2.Body)
			_ = sseResp2.Body.Close()

			ctxMu.Lock()
			ctxs := append([]agui.ContextItem(nil), receivedContexts...)
			ctxMu.Unlock()
			var hasHandoff bool
			for _, c := range ctxs {
				if strings.Contains(c.Description, "handed off") && strings.Contains(c.Value, "first turn") {
					hasHandoff = true
				}
			}
			Expect(hasHandoff).To(BeTrue())

			// 3. Status + probe=1.
			statusResp, err := hubSrv.Client().Get(hubSrv.URL + "/api/agui/threads/notes/status?probe=1")
			Expect(err).NotTo(HaveOccurred())
			var status internalagui.RoomStatus
			Expect(json.NewDecoder(statusResp.Body).Decode(&status)).NotTo(HaveOccurred())
			_ = statusResp.Body.Close()
			Expect(status.Connected).To(BeTrue())
			Expect(status.AgentID).To(Equal("agent-b"))
			Expect(status.MessageCount).To(BeNumerically(">=", 3))

			// 4. DELETE clears room history.
			delReq, _ := http.NewRequestWithContext(context.Background(), http.MethodDelete, hubSrv.URL+"/api/agui/threads/notes", nil)
			delResp, err := hubSrv.Client().Do(delReq)
			Expect(err).NotTo(HaveOccurred())
			Expect(delResp.StatusCode).To(Equal(http.StatusOK))
			_ = delResp.Body.Close()

			Expect(hub.ThreadStatus("notes").MessageCount).To(Equal(0))
		})

		It("should delegate POST /api/agui/run to legacyFallback when no direct AG-UI agent is configured", func() {
			var fallbackCalled atomic.Bool
			var fallbackBody string
			fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fallbackCalled.Store(true)
				var in agui.RunAgentInput
				_ = json.NewDecoder(r.Body).Decode(&in)
				fallbackBody = in.ThreadID
				w.WriteHeader(http.StatusAccepted)
			})

			reg := server.NewAgentRegistry()
			hub := internalagui.NewRoomHub(reg, nil, nil, nil)
			endpoints, err := internalagui.NewRoomEndpoints(hub, fallback)
			Expect(err).NotTo(HaveOccurred())

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(`{"threadId":"legacy-page","messages":[{"role":"user","content":"hi"}]}`))
			endpoints.ServeHTTP(rec, req)

			Expect(fallbackCalled.Load()).To(BeTrue())
			Expect(fallbackBody).To(Equal("legacy-page"))
			Expect(rec.Code).To(Equal(http.StatusAccepted))
		})

		It("should replay partial content and RUN_STARTED to a tab that reloads mid-turn", func() {
			releaseSecondChunk := make(chan struct{})
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(releaseSecondChunk) }) }

			backendSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in agui.RunAgentInput
				_ = json.NewDecoder(r.Body).Decode(&in)
				agui.WriteSSEHeaders(w)
				sse, _ := agui.NewSSEWriter(w)
				_ = sse.WriteEvent(agui.TextMessageStartEvent{Type: agui.EventTypeTextMessageStart, MessageID: "m1", Role: agui.RoleAssistant})
				_ = sse.WriteEvent(agui.TextMessageContentEvent{Type: agui.EventTypeTextMessageContent, MessageID: "m1", Delta: "Hello "})
				<-releaseSecondChunk
				_ = sse.WriteEvent(agui.TextMessageContentEvent{Type: agui.EventTypeTextMessageContent, MessageID: "m1", Delta: "world!"})
				_ = sse.WriteEvent(agui.TextMessageEndEvent{Type: agui.EventTypeTextMessageEnd, MessageID: "m1"})
				_ = sse.WriteEvent(agui.RunFinishedEvent{Type: agui.EventTypeRunFinished, ThreadID: in.ThreadID, RunID: in.RunID, Status: agui.RunStatusSuccess})
			}))
			// Register Close BEFORE release so LIFO DeferCleanup unblocks the
			// backend handler before waiting for backendSrv.Close().
			DeferCleanup(backendSrv.Close)
			DeferCleanup(release)

			reg := server.NewAgentRegistry()
			reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
				{ID: server.LocalACPAgentID, Endpoint: backendSrv.URL + "/run", IsDefault: true},
			}, nil)
			hub := internalagui.NewRoomHub(reg, nil, internalagui.NewOutboundClient(backendSrv.Client()), nil)
			endpoints, _ := internalagui.NewRoomEndpoints(hub, nil)
			hubSrv := httptest.NewServer(endpoints)
			DeferCleanup(hubSrv.Close)

			// Connect an initial live tab so we can synchronize deterministically on
			// the room hub recording and fanning out the first assistant chunk before
			// the reloaded tab subscribes.
			liveCtx, cancelLive := context.WithCancel(context.Background())
			DeferCleanup(cancelLive)
			liveCh, closeLive := startSSESubscriber(liveCtx, hubSrv.Client(), hubSrv.URL+"/api/agui/threads/midturn/events")
			DeferCleanup(closeLive)
			_ = collectEventsUntil(liveCh, agui.EventTypeMessagesSnapshot, 2*time.Second)

			req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, hubSrv.URL+"/api/agui/run",
				strings.NewReader(`{"threadId":"midturn","messages":[{"role":"user","content":"say hello"}]}`))
			req.Header.Set("Accept", "application/json")
			resp, err := hubSrv.Client().Do(req)
			Expect(err).NotTo(HaveOccurred())
			_ = resp.Body.Close()

			// Wait for the assistant's first delta ("Hello "), skipping the user
			// message echo ("say hello").
			waitDeadline := time.NewTimer(3 * time.Second)
			defer waitDeadline.Stop()
			gotFirstAssistantDelta := false
			for !gotFirstAssistantDelta {
				select {
				case evt, ok := <-liveCh:
					Expect(ok).To(BeTrue())
					if evt.Type == agui.EventTypeTextMessageContent && evt.StringField("delta") == "Hello " {
						gotFirstAssistantDelta = true
					}
				case <-waitDeadline.C:
					Fail("timed out waiting for first assistant delta on live tab")
				}
			}

			subCtx, cancelSub := context.WithCancel(context.Background())
			DeferCleanup(cancelSub)
			reloadedCh, closeReloaded := startSSESubscriber(subCtx, hubSrv.Client(), hubSrv.URL+"/api/agui/threads/midturn/events")
			DeferCleanup(closeReloaded)

			initial := collectEventsUntil(reloadedCh, agui.EventTypeRunStarted, 2*time.Second)
			Expect(initial).To(HaveLen(2))
			Expect(initial[0].Type).To(Equal(agui.EventTypeMessagesSnapshot))
			Expect(string(initial[0].Fields["messages"])).To(ContainSubstring("Hello "))
			Expect(initial[1].Type).To(Equal(agui.EventTypeRunStarted))

			release()
			rest := collectEventsUntil(reloadedCh, agui.EventTypeRunFinished, 3*time.Second)
			var tailText string
			for _, evt := range rest {
				if evt.Type == agui.EventTypeTextMessageContent {
					tailText += evt.StringField("delta")
				}
			}
			Expect(tailText).To(Equal("world!"))
		})

		It("should enforce HTTP methods, handle 404/400/503, relay STATE/STEP/CUSTOM/RUN_ERROR, and report probe errors", func() {
			_, nilHubErr := internalagui.NewRoomEndpoints(nil, nil)
			Expect(nilHubErr).To(MatchError(ContainSubstring("room hub cannot be nil")))

			// No agents configured and no fallback -> 503.
			emptyHub := internalagui.NewRoomHub(server.NewAgentRegistry(), nil, nil, nil)
			emptyEndpoints, err := internalagui.NewRoomEndpoints(emptyHub, nil)
			Expect(err).NotTo(HaveOccurred())

			rec503 := httptest.NewRecorder()
			emptyEndpoints.ServeHTTP(rec503, httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(`{"threadId":"p1","messages":[{"role":"user","content":"hi"}]}`)))
			Expect(rec503.Code).To(Equal(http.StatusServiceUnavailable))

			// 404, 405s, and 400 bad inputs.
			rec404 := httptest.NewRecorder()
			emptyEndpoints.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/agui/unknown", nil))
			Expect(rec404.Code).To(Equal(http.StatusNotFound))

			for _, tc := range []struct {
				method string
				path   string
				code   int
			}{
				{http.MethodGet, "/api/agui/run", http.StatusMethodNotAllowed},
				{http.MethodPost, "/api/agui/threads/p1/events", http.StatusMethodNotAllowed},
				{http.MethodGet, "/api/agui/threads/p1/cancel", http.StatusMethodNotAllowed},
				{http.MethodPost, "/api/agui/threads/p1/status", http.StatusMethodNotAllowed},
				{http.MethodGet, "/api/agui/threads/p1", http.StatusMethodNotAllowed},
				{http.MethodPost, "/api/agui/run", http.StatusBadRequest},
				{http.MethodGet, "/api/agui/threads/%20/status", http.StatusBadRequest},
			} {
				rec := httptest.NewRecorder()
				var body *strings.Reader
				if tc.code == http.StatusBadRequest && tc.path == "/api/agui/run" {
					body = strings.NewReader("{bad")
				} else {
					body = strings.NewReader("")
				}
				emptyEndpoints.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, body))
				Expect(rec.Code).To(Equal(tc.code))
			}

			// Relay STATE_SNAPSHOT, STATE_DELTA, STEP_STARTED/FINISHED, CUSTOM, and RUN_ERROR + failing health probe.
			backendSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/healthz" {
					http.Error(w, "unhealthy", http.StatusInternalServerError)
					return
				}
				agui.WriteSSEHeaders(w)
				sse, _ := agui.NewSSEWriter(w)
				_ = sse.WriteEvent(agui.StepStartedEvent{Type: agui.EventTypeStepStarted, StepName: "search"})
				_ = sse.WriteEvent(agui.StateSnapshotEvent{Type: agui.EventTypeStateSnapshot, Snapshot: map[string]any{"k": "v"}})
				_ = sse.WriteEvent(agui.StateDeltaEvent{Type: agui.EventTypeStateDelta, Delta: []any{map[string]any{"op": "replace"}}})
				_ = sse.WriteEvent(agui.CustomEvent{Type: agui.EventTypeCustom, Name: "custom_ping", Value: map[string]any{"ok": true}})
				_ = sse.WriteEvent(agui.StepFinishedEvent{Type: agui.EventTypeStepFinished, StepName: "search"})
				_ = sse.WriteEvent(agui.RunErrorEvent{Type: agui.EventTypeRunError, Code: "TEST_ERR", Message: "boom"})
			}))
			DeferCleanup(backendSrv.Close)

			reg := server.NewAgentRegistry()
			reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
				{ID: "err-agent", Endpoint: backendSrv.URL + "/run", IsDefault: true},
			}, nil)
			hub := internalagui.NewRoomHub(reg, nil, internalagui.NewOutboundClient(backendSrv.Client()), nil)
			endpoints, _ := internalagui.NewRoomEndpoints(hub, nil)
			hubSrv := httptest.NewServer(endpoints)
			DeferCleanup(hubSrv.Close)

			sseReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, hubSrv.URL+"/api/agui/run",
				strings.NewReader(`{"threadId":"errpage","messages":[{"role":"user","content":"trigger"}]}`))
			sseReq.Header.Set("Accept", "text/event-stream")
			sseResp, err := hubSrv.Client().Do(sseReq)
			Expect(err).NotTo(HaveOccurred())
			scanner := agui.NewSSEScanner(sseResp.Body)
			var types []string
			for scanner.Scan() {
				if evt, ok, _ := agui.ParseSSEDataLine(scanner.Text()); ok {
					types = append(types, evt.Type)
				}
			}
			_ = sseResp.Body.Close()
			Expect(types).To(ContainElements(
				agui.EventTypeStepStarted,
				agui.EventTypeStateSnapshot,
				agui.EventTypeStateDelta,
				agui.EventTypeCustom,
				agui.EventTypeStepFinished,
				agui.EventTypeRunError,
			))

			// Probe reports Connected=false + HealthError when /healthz returns 500.
			probeResp, err := hubSrv.Client().Get(hubSrv.URL + "/api/agui/threads/errpage/status?probe=1")
			Expect(err).NotTo(HaveOccurred())
			var probed internalagui.RoomStatus
			Expect(json.NewDecoder(probeResp.Body).Decode(&probed)).NotTo(HaveOccurred())
			_ = probeResp.Body.Close()
			Expect(probed.Connected).To(BeFalse())
			Expect(probed.HealthError).To(ContainSubstring("500"))
		})
	})
})
