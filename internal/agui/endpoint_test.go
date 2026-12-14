package agui_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	internalagui "github.com/brendanjerwin/simple_wiki/internal/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/tailscale"
)

type stubContextReader struct {
	ctx *apiv1.ChatContext
	err error
}

func (s *stubContextReader) Read(_ string) (*apiv1.ChatContext, error) {
	return s.ctx, s.err
}

func parseSSEEvents(body string) []agui.RawEvent {
	var events []agui.RawEvent
	scanner := agui.NewSSEScanner(strings.NewReader(body))
	for scanner.Scan() {
		evt, ok, err := agui.ParseSSEDataLine(scanner.Text())
		Expect(err).NotTo(HaveOccurred())
		if ok {
			events = append(events, evt)
		}
	}
	Expect(scanner.Err()).NotTo(HaveOccurred())
	return events
}

var _ = Describe("AgentRunEndpoint", func() {
	Describe("NewAgentRunEndpoint", func() {
		When("subscriber is nil", func() {
			var (
				ep  *internalagui.AgentRunEndpoint
				err error
			)

			BeforeEach(func() {
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)
				ep, err = internalagui.NewAgentRunEndpoint(nil, mgr, nil)
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
				Expect(ep).To(BeNil())
			})
		})

		When("coordinator is nil", func() {
			var (
				ep  *internalagui.AgentRunEndpoint
				err error
			)

			BeforeEach(func() {
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)
				ep, err = internalagui.NewAgentRunEndpoint(mgr, nil, nil)
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
				Expect(ep).To(BeNil())
			})
		})
	})

	Describe("ServeHTTP validation", func() {
		var (
			mgr      *chatbuffer.Manager
			endpoint *internalagui.AgentRunEndpoint
		)

		BeforeEach(func() {
			mgr = chatbuffer.NewManager()
			DeferCleanup(mgr.Close)
			var err error
			endpoint, err = internalagui.NewAgentRunEndpoint(mgr, mgr, nil)
			Expect(err).NotTo(HaveOccurred())
		})

		When("receiving a GET request", func() {
			var rec *httptest.ResponseRecorder

			BeforeEach(func() {
				rec = httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, "/api/agui/run", nil)
				endpoint.ServeHTTP(rec, req)
			})

			It("should return 405 Method Not Allowed", func() {
				Expect(rec.Code).To(Equal(http.StatusMethodNotAllowed))
				Expect(rec.Header().Get("Allow")).To(Equal(http.MethodPost))
			})
		})

		When("receiving malformed JSON", func() {
			var rec *httptest.ResponseRecorder

			BeforeEach(func() {
				rec = httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader("{bad"))
				endpoint.ServeHTTP(rec, req)
			})

			It("should return 400 Bad Request", func() {
				Expect(rec.Code).To(Equal(http.StatusBadRequest))
			})
		})

		When("threadId is empty", func() {
			var rec *httptest.ResponseRecorder

			BeforeEach(func() {
				rec = httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(`{"runId":"r1"}`))
				endpoint.ServeHTTP(rec, req)
			})

			It("should return 400 Bad Request", func() {
				Expect(rec.Code).To(Equal(http.StatusBadRequest))
			})
		})

		When("no agent or pool subscriber is connected", func() {
			var rec *httptest.ResponseRecorder

			BeforeEach(func() {
				rec = httptest.NewRecorder()
				body := `{"threadId":"home","runId":"r1","messages":[{"id":"u1","role":"user","content":"hello"}]}`
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(body))
				endpoint.ServeHTTP(rec, req)
			})

			It("should return 503 Service Unavailable", func() {
				Expect(rec.Code).To(Equal(http.StatusServiceUnavailable))
			})
		})
	})

	Describe("ServeHTTP streaming run lifecycle", func() {
		When("an agent streams text deltas, tool calls, plan, and completes", func() {
			var (
				rec             *httptest.ResponseRecorder
				events          []agui.RawEvent
				receivedUserMsg *chatbuffer.Message
			)

			BeforeEach(func() {
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				ctxReader := &stubContextReader{
					ctx: &apiv1.ChatContext{
						LastConversationSummary: "Prior work",
						UserGoals:               []string{"Ship AG-UI"},
						PendingItems:            []string{"Add tests"},
					},
				}
				endpoint, err := internalagui.NewAgentRunEndpoint(mgr, mgr, ctxReader)
				Expect(err).NotTo(HaveOccurred())

				// Attach a fake page agent subscriber.
				pageCh, unsubPage := mgr.SubscribeToPageChannel("home")
				DeferCleanup(unsubPage)

				go func() {
					msg := <-pageCh
					receivedUserMsg = msg

					mgr.NotifyTurnStatus("home", true)
					msgID, addErr := mgr.AddAssistantMessage("home", "Hello", msg.ID, "local-acp", "Claude")
					Expect(addErr).NotTo(HaveOccurred())

					Expect(mgr.EditMessage(msgID, "Hello, world!", true)).To(Succeed())

					mgr.NotifyToolCall("home", chatbuffer.ToolCallEvent{
						MessageID:  msgID,
						ToolCallID: "tc-1",
						Title:      "read_page",
						Status:     "in_progress",
						Arguments:  `{"page":"home"}`,
					})
					mgr.NotifyToolCall("home", chatbuffer.ToolCallEvent{
						MessageID:  msgID,
						ToolCallID: "tc-1",
						Title:      "read_page",
						Status:     "completed",
						Arguments:  `{"page":"home"}`,
						Result:     "# Home",
					})
					mgr.NotifyPlan("home", chatbuffer.PlanEvent{
						MessageID: msgID,
						Entries: []chatbuffer.PlanEntry{
							{Content: "Read page", Status: "completed", Priority: "high"},
						},
					})
					mgr.NotifyInjectedMemories("home", chatbuffer.InjectedMemoriesEvent{
						MessageID: msgID,
						Memories: chatbuffer.InjectedMemories{
							Query: "summary context",
							Chunks: []chatbuffer.InjectedMemoryChunk{
								{
									Rank:       1,
									Identifier: "home",
									Title:      "Home",
									Score:      0.95,
									ChunkText:  "Welcome home.",
								},
							},
						},
					})
					mgr.NotifyTurnStatusWithOutcome("home", false, agui.RunStatusSuccess)
				}()

				payload, mErr := json.Marshal(agui.RunAgentInput{
					ThreadID: "home",
					RunID:    "run-42",
					Messages: []agui.Message{
						{ID: "u1", Role: agui.RoleUser, Content: "Summarize this page"},
					},
				})
				Expect(mErr).NotTo(HaveOccurred())

				rec = httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", bytes.NewReader(payload))
				ident := tailscale.NewIdentity("brendan@example.com", "Brendan", "node1")
				req = req.WithContext(tailscale.ContextWithIdentity(req.Context(), ident))

				endpoint.ServeHTTP(rec, req)
				events = parseSSEEvents(rec.Body.String())
			})

			It("should respond with HTTP 200 and text/event-stream", func() {
				Expect(rec.Code).To(Equal(http.StatusOK))
				Expect(rec.Header().Get("Content-Type")).To(Equal("text/event-stream"))
			})

			It("should attribute the user message to the Tailscale identity", func() {
				Expect(receivedUserMsg).NotTo(BeNil())
				Expect(receivedUserMsg.SenderName).To(Equal("brendan@example.com"))
				Expect(receivedUserMsg.Content).To(Equal("Summarize this page"))
			})

			It("should emit RUN_STARTED first and RUN_FINISHED success last", func() {
				Expect(events).NotTo(BeEmpty())
				Expect(events[0].Type).To(Equal(agui.EventTypeRunStarted))
				Expect(events[0].StringField("threadId")).To(Equal("home"))
				Expect(events[0].StringField("runId")).To(Equal("run-42"))

				last := events[len(events)-1]
				Expect(last.Type).To(Equal(agui.EventTypeRunFinished))
				Expect(last.StringField("status")).To(Equal(agui.RunStatusSuccess))
			})

			It("should emit STATE_SNAPSHOT with chat_context fields", func() {
				var found bool
				for _, e := range events {
					if e.Type == agui.EventTypeStateSnapshot {
						found = true
						Expect(string(e.Fields["snapshot"])).To(ContainSubstring("Ship AG-UI"))
						break
					}
				}
				Expect(found).To(BeTrue())
			})

			It("should emit incremental text deltas without duplicating prefix text", func() {
				var deltas []string
				for _, e := range events {
					if e.Type == agui.EventTypeTextMessageContent {
						deltas = append(deltas, e.StringField("delta"))
					}
				}
				Expect(deltas).To(Equal([]string{"Hello", ", world!"}))
			})

			It("should emit TOOL_CALL_START, TOOL_CALL_ARGS, TOOL_CALL_END, and TOOL_CALL_RESULT", func() {
				var types []string
				var resultContent string
				for _, e := range events {
					if strings.HasPrefix(e.Type, "TOOL_CALL_") {
						types = append(types, e.Type)
						if e.Type == agui.EventTypeToolCallResult {
							resultContent = e.StringField("content")
						}
					}
				}
				Expect(types).To(Equal([]string{
					agui.EventTypeToolCallStart,
					agui.EventTypeToolCallArgs,
					agui.EventTypeToolCallEnd,
					agui.EventTypeToolCallResult,
				}))
				Expect(resultContent).To(Equal("# Home"))
			})

			It("should emit ACTIVITY_SNAPSHOT for the execution plan", func() {
				var found bool
				for _, e := range events {
					if e.Type == agui.EventTypeActivitySnapshot && e.StringField("activityType") == "PLAN" {
						found = true
					}
				}
				Expect(found).To(BeTrue())
			})

			It("should emit ACTIVITY_SNAPSHOT with activityType memories_injected carrying the injected payload", func() {
				var content string
				for _, e := range events {
					if e.Type == agui.EventTypeActivitySnapshot && e.StringField("activityType") == "memories_injected" {
						content = string(e.Fields["content"])
					}
				}
				Expect(content).To(ContainSubstring(`"query":"summary context"`))
				Expect(content).To(ContainSubstring(`"chunks":[`))
				Expect(content).To(ContainSubstring(`"Welcome home."`))
				Expect(content).NotTo(ContainSubstring(`"toolCallId"`))
				Expect(content).NotTo(ContainSubstring(`"toolName"`))
				Expect(content).NotTo(ContainSubstring(`"calls"`))
			})
		})

		When("the agent requests permission during the run", func() {
			var (
				events     []agui.RawEvent
				permResult chan string
			)

			BeforeEach(func() {
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				endpoint, err := internalagui.NewAgentRunEndpoint(mgr, mgr, nil)
				Expect(err).NotTo(HaveOccurred())

				pageCh, unsubPage := mgr.SubscribeToPageChannel("secure-page")
				DeferCleanup(unsubPage)
				permResult = make(chan string, 1)

				go func() {
					<-pageCh
					mgr.NotifyTurnStatus("secure-page", true)
					chosen := mgr.RequestPermission(
						context.Background(),
						"secure-page",
						"perm-99",
						"Delete file",
						"Delete /tmp/old.txt?",
						[]chatbuffer.PermissionOption{
							{OptionID: "approve", Label: "Approve"},
							{OptionID: "deny", Label: "Deny"},
						},
					)
					permResult <- chosen
					mgr.NotifyTurnStatusWithOutcome("secure-page", false, agui.RunStatusSuccess)
				}()

				body := `{"threadId":"secure-page","runId":"r-int","messages":[{"id":"u1","role":"user","content":"clean up"}]}`
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(body))
				endpoint.ServeHTTP(rec, req)
				events = parseSSEEvents(rec.Body.String())

				// Resume the run to unblock the permission goroutine.
				resumeBody := `{"threadId":"secure-page","runId":"r-res","resume":[{"interruptId":"perm-99","response":"approved"}]}`
				resumeRec := httptest.NewRecorder()
				resumeReq := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(resumeBody))
				endpoint.ServeHTTP(resumeRec, resumeReq)
			})

			It("should finish the first run with status interrupt and interrupt metadata", func() {
				last := events[len(events)-1]
				Expect(last.Type).To(Equal(agui.EventTypeRunFinished))
				Expect(last.StringField("status")).To(Equal(agui.RunStatusInterrupt))

				var interrupts []agui.Interrupt
				Expect(json.Unmarshal(last.Fields["interrupts"], &interrupts)).To(Succeed())
				Expect(interrupts).To(HaveLen(1))
				Expect(interrupts[0].ID).To(Equal("perm-99"))
				Expect(interrupts[0].Reason).To(Equal("Delete file"))
				Expect(interrupts[0].Options).To(HaveLen(2))
			})

			It("should deliver the resumed approval to the waiting permission request", func() {
				Eventually(permResult, time.Second).Should(Receive(Equal("approve")))
			})
		})

		When("the HTTP client cancels the request mid-run", func() {
			var cancelSignal <-chan struct{}

			BeforeEach(func() {
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				endpoint, err := internalagui.NewAgentRunEndpoint(mgr, mgr, nil)
				Expect(err).NotTo(HaveOccurred())

				pageCh, unsubPage := mgr.SubscribeToPageChannel("cancel-page")
				DeferCleanup(unsubPage)
				var unsubCancel func()
				cancelSignal, unsubCancel = mgr.SubscribeToCancellation("cancel-page")
				DeferCleanup(unsubCancel)

				ctx, cancel := context.WithCancel(context.Background())
				go func() {
					<-pageCh
					cancel()
				}()

				body := `{"threadId":"cancel-page","runId":"r-cancel","messages":[{"id":"u1","role":"user","content":"long task"}]}`
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(body)).WithContext(ctx)
				endpoint.ServeHTTP(rec, req)
			})

			It("should signal cancellation on the page", func() {
				Eventually(cancelSignal, time.Second).Should(Receive())
			})
		})

		When("the agent turn finishes with an error outcome", func() {
			var events []agui.RawEvent

			BeforeEach(func() {
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				endpoint, err := internalagui.NewAgentRunEndpoint(mgr, mgr, nil)
				Expect(err).NotTo(HaveOccurred())

				pageCh, unsubPage := mgr.SubscribeToPageChannel("err-page")
				DeferCleanup(unsubPage)

				go func() {
					<-pageCh
					mgr.NotifyTurnStatus("err-page", true)
					mgr.NotifyTurnStatusWithOutcome("err-page", false, "error")
				}()

				body := `{"threadId":"err-page","runId":"r-err","messages":[{"id":"u1","role":"user","content":"fail"}]}`
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(body))
				endpoint.ServeHTTP(rec, req)
				events = parseSSEEvents(rec.Body.String())
			})

			It("should terminate with RUN_ERROR", func() {
				last := events[len(events)-1]
				Expect(last.Type).To(Equal(agui.EventTypeRunError))
				Expect(last.StringField("code")).To(Equal("AGENT_ERROR"))
			})
		})

		When("the agent emits a background task, failed tool call, multiple assistant messages, and cancels", func() {
			var (
				events          []agui.RawEvent
				receivedUserMsg *chatbuffer.Message
			)

			BeforeEach(func() {
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				ctxReader := &stubContextReader{
					ctx: &apiv1.ChatContext{
						KeyContext: "Important context",
					},
				}
				endpoint, err := internalagui.NewAgentRunEndpoint(mgr, mgr, ctxReader)
				Expect(err).NotTo(HaveOccurred())

				pageCh, unsubPage := mgr.SubscribeToPageChannel("rich-page")
				DeferCleanup(unsubPage)

				go func() {
					msg := <-pageCh
					receivedUserMsg = msg

					mgr.NotifyTurnStatus("rich-page", true)
					msgID1, addErr := mgr.AddAssistantMessage("rich-page", "Part 1", msg.ID, "local-acp", "Claude")
					Expect(addErr).NotTo(HaveOccurred())

					// Non-prefix edit replaces content cleanly.
					Expect(mgr.EditMessage(msgID1, "Replaced content", true)).To(Succeed())

					// Second assistant message closes the first.
					msgID2, addErr2 := mgr.AddAssistantMessage("rich-page", "Part 2", msg.ID, "local-acp", "Claude")
					Expect(addErr2).NotTo(HaveOccurred())

					// Tool call with progressive arguments and failure error message.
					mgr.NotifyToolCall("rich-page", chatbuffer.ToolCallEvent{
						MessageID:  msgID2,
						ToolCallID: "tc-fail",
						Title:      "edit_page",
						Status:     "in_progress",
						Arguments:  `{"a":`,
					})
					mgr.NotifyToolCall("rich-page", chatbuffer.ToolCallEvent{
						MessageID:    msgID2,
						ToolCallID:   "tc-fail",
						Title:        "edit_page",
						Status:       "failed",
						Arguments:    `{"a":1}`,
						ErrorMessage: "disk full",
					})
					mgr.NotifyBackgroundTask("rich-page", chatbuffer.BackgroundTaskEvent{
						MessageID:   msgID2,
						ToolCallID:  "tc-bg",
						Title:       "Long job",
						Status:      "promoted",
						Detail:      "working",
						StartedAtMs: 12345,
					})
					mgr.NotifyTurnStatusWithOutcome("rich-page", false, agui.RunStatusCancelled)
				}()

				// Empty runId tests default UUID generation; DisplayName-only identity tests fallback.
				body := `{"threadId":"rich-page","messages":[{"id":"u1","role":"user","content":"go"}]}`
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(body))
				ident := tailscale.NewIdentity("", "DisplayOnlyUser", "node2")
				req = req.WithContext(tailscale.ContextWithIdentity(req.Context(), ident))

				endpoint.ServeHTTP(rec, req)
				events = parseSSEEvents(rec.Body.String())
			})

			It("should generate a non-empty runId when omitted", func() {
				Expect(events[0].StringField("runId")).NotTo(BeEmpty())
			})

			It("should fall back to DisplayName when LoginName is empty", func() {
				Expect(receivedUserMsg).NotTo(BeNil())
				Expect(receivedUserMsg.SenderName).To(Equal("DisplayOnlyUser"))
			})

			It("should emit ACTIVITY_SNAPSHOT for the background task", func() {
				var found bool
				for _, e := range events {
					if e.Type == agui.EventTypeActivitySnapshot && e.StringField("activityType") == "BACKGROUND_TASK" {
						found = true
					}
				}
				Expect(found).To(BeTrue())
			})

			It("should emit TOOL_CALL_RESULT with isError=true for the failed tool", func() {
				var found bool
				for _, e := range events {
					if e.Type == agui.EventTypeToolCallResult && e.BoolField("isError") {
						found = true
						Expect(e.StringField("content")).To(Equal("disk full"))
					}
				}
				Expect(found).To(BeTrue())
			})

			It("should emit RUN_FINISHED with status cancelled", func() {
				last := events[len(events)-1]
				Expect(last.Type).To(Equal(agui.EventTypeRunFinished))
				Expect(last.StringField("status")).To(Equal(agui.RunStatusCancelled))
			})
		})

		When("resuming interrupts with varied response shapes", func() {
			var results []string

			BeforeEach(func() {
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				endpoint, err := internalagui.NewAgentRunEndpoint(mgr, mgr, nil)
				Expect(err).NotTo(HaveOccurred())

				cases := []struct {
					id   string
					resp any
				}{
					{"p-true", true},
					{"p-false", false},
					{"p-denied", "denied"},
					{"p-custom", "allow_always"},
					{"p-num", 123},
				}

				results = make([]string, len(cases))
				var wg sync.WaitGroup
				doneCh := make(chan struct{})
				for i, tc := range cases {
					idx := i
					permID := tc.id
					wg.Add(1)
					go func() {
						defer wg.Done()
						results[idx] = mgr.RequestPermission(context.Background(), "resume-page", permID, "Title", "Desc", nil)
					}()
				}
				Eventually(func() int {
					return len(mgr.GetPendingPermissionsForPage("resume-page"))
				}, time.Second).Should(Equal(len(cases)))

				resumeEntries := make([]agui.ResumeEntry, len(cases))
				for i, tc := range cases {
					resumeEntries[i] = agui.ResumeEntry{InterruptID: tc.id, Response: tc.resp}
				}

				go func() {
					time.Sleep(20 * time.Millisecond)
					mgr.NotifyTurnStatusWithOutcome("resume-page", false, agui.RunStatusSuccess)
					close(doneCh)
				}()

				payload, mErr := json.Marshal(agui.RunAgentInput{
					ThreadID: "resume-page",
					RunID:    "r-varied",
					Resume:   resumeEntries,
				})
				Expect(mErr).NotTo(HaveOccurred())

				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", bytes.NewReader(payload))
				endpoint.ServeHTTP(rec, req)
				<-doneCh
				wg.Wait()
			})

			It("should map each resume response to the expected option ID", func() {
				Expect(results).To(Equal([]string{
					"approve",
					"",
					"",
					"allow_always",
					"",
				}))
			})
		})

		When("a pool daemon is subscribed without an active page channel", func() {
			var instanceReqCh <-chan string

			BeforeEach(func() {
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				endpoint, err := internalagui.NewAgentRunEndpoint(mgr, mgr, nil)
				Expect(err).NotTo(HaveOccurred())

				var unsubInst func()
				instanceReqCh, unsubInst = mgr.SubscribeToInstanceRequests()
				DeferCleanup(unsubInst)

				go func() {
					page := <-instanceReqCh
					mgr.NotifyTurnStatusWithOutcome(page, false, agui.RunStatusSuccess)
				}()

				body := `{"threadId":"lazy-page","runId":"r-lazy","messages":[{"id":"u1","role":"user","content":"wake up"}]}`
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(body))
				endpoint.ServeHTTP(rec, req)
			})

			It("should request an instance from the pool daemon", func() {
				// Instance request channel already delivered "lazy-page" to complete the run.
				Expect(instanceReqCh).NotTo(BeNil())
			})
		})
	})
})
