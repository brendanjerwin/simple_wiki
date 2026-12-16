//revive:disable:dot-imports
package agui_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	internalagui "github.com/brendanjerwin/simple_wiki/internal/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/server"
)

func decodeJSONBody[T any](body io.Reader) T {
	var out T
	Expect(json.NewDecoder(body).Decode(&out)).NotTo(HaveOccurred())
	return out
}

var _ = Describe("RoomHub pool bridge", func() {
	Describe("thread status and agent resolution with pool bridge", func() {
		When("no direct AG-UI endpoints are configured and no pool is subscribed", func() {
			var (
				reg    *server.AgentRegistry
				mgr    *chatbuffer.Manager
				status internalagui.RoomStatus
			)

			BeforeEach(func() {
				reg = server.NewAgentRegistry()
				mgr = chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				status = hub.ThreadStatus("home")
			})

			It("should report connected false", func() {
				Expect(status.Connected).To(BeFalse())
			})
		})

		When("RegisterPoolAgent ran (stale poolRegistered=true) but no pool stream is subscribed", func() {
			var status internalagui.RoomStatus

			BeforeEach(func() {
				reg := server.NewAgentRegistry()
				Expect(reg.RegisterPoolAgent(&apiv1.RegisterPoolAgentRequest{
					Id:          server.LocalACPAgentID,
					DisplayName: "Assistant",
					Protocol:    apiv1.AgentProtocol_ACP_LOCAL,
				})).To(Succeed())

				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				status = hub.ThreadStatus("home")
			})

			It("should report connected false because no live subscriber exists", func() {
				Expect(status.Connected).To(BeFalse())
			})
		})

		When("a pool daemon is subscribed to instance requests", func() {
			var (
				status       internalagui.RoomStatus
				probedStatus internalagui.RoomStatus
			)

			BeforeEach(func() {
				reg := server.NewAgentRegistry()
				Expect(reg.RegisterPoolAgent(&apiv1.RegisterPoolAgentRequest{
					Id:          server.LocalACPAgentID,
					DisplayName: "Dorium",
					Protocol:    apiv1.AgentProtocol_ACP_LOCAL,
				})).To(Succeed())

				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)
				_, unsub := mgr.SubscribeToInstanceRequests()
				DeferCleanup(unsub)

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				status = hub.ThreadStatus("home")
				probedStatus = hub.ProbeThreadStatus(context.Background(), "home")
			})

			It("should report connected true with local-acp agent metadata", func() {
				Expect(status.Connected).To(BeTrue())
				Expect(status.AgentID).To(Equal(server.LocalACPAgentID))
				Expect(status.AgentDisplayName).To(Equal("Dorium"))
			})

			It("should keep connected true on ProbeThreadStatus without HTTP healthz errors", func() {
				Expect(probedStatus.Connected).To(BeTrue())
				Expect(probedStatus.HealthError).To(BeEmpty())
			})
		})

		When("a page is explicitly bound to an unavailable or orphaned agent while pool is connected", func() {
			var (
				unavailableStatus internalagui.RoomStatus
				orphanedStatus    internalagui.RoomStatus
				poolAGUIStatus    internalagui.RoomStatus
			)

			BeforeEach(func() {
				reg := server.NewAgentRegistry()
				reg.SetConfiguredAgents([]*apiv1.AgentInfo{
					{
						Id:          "offline-remote",
						DisplayName: "Offline Remote",
						Protocol:    apiv1.AgentProtocol_AG_UI_REMOTE,
					},
				})
				Expect(reg.RegisterPoolAgent(&apiv1.RegisterPoolAgentRequest{
					Id:          "pool-remote",
					DisplayName: "Pool Remote",
					Protocol:    apiv1.AgentProtocol_AG_UI_REMOTE,
				})).To(Succeed())

				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)
				_, unsub := mgr.SubscribeToInstanceRequests()
				DeferCleanup(unsub)

				binder := &stubPageBinder{}
				binder.Set("page-offline", "offline-remote")
				binder.Set("page-orphan", "deleted-agent")
				binder.Set("page-pool-remote", "pool-remote")

				hub := internalagui.NewRoomHub(reg, binder, nil, nil).WithPoolBridge(mgr)
				unavailableStatus = hub.ThreadStatus("page-offline")
				orphanedStatus = hub.ThreadStatus("page-orphan")
				poolAGUIStatus = hub.ThreadStatus("page-pool-remote")
			})

			It("should report connected false for an unavailable configured agent", func() {
				Expect(unavailableStatus.Connected).To(BeFalse())
			})

			It("should report connected false for an orphaned binding", func() {
				Expect(orphanedStatus.Connected).To(BeFalse())
			})

			It("should report connected true for a pool-registered available AG_UI_REMOTE agent", func() {
				Expect(poolAGUIStatus.Connected).To(BeTrue())
				Expect(poolAGUIStatus.AgentID).To(Equal("pool-remote"))
				Expect(poolAGUIStatus.AgentDisplayName).To(Equal("Pool Remote"))
			})
		})

		When("a non-default direct AG-UI agent coexists with RegisterPoolAgent (DefaultAgentID interaction)", func() {
			var (
				livePoolUnbound     internalagui.RoomStatus
				stalePoolUnbound    internalagui.RoomStatus
				stalePoolExplicit   internalagui.RoomStatus
				disconnectedUnbound internalagui.RoomStatus
			)

			BeforeEach(func() {
				reg := server.NewAgentRegistry()
				reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
					{
						ID:          "direct-helper",
						DisplayName: "Direct Helper",
						Endpoint:    "http://127.0.0.1:9999/run",
						IsDefault:   false,
					},
				}, nil)
				Expect(reg.RegisterPoolAgent(&apiv1.RegisterPoolAgentRequest{
					Id:          server.LocalACPAgentID,
					DisplayName: "Pool Assistant",
					Protocol:    apiv1.AgentProtocol_ACP_LOCAL,
				})).To(Succeed())

				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				binder := &stubPageBinder{}
				binder.Set("explicit-local", server.LocalACPAgentID)

				hub := internalagui.NewRoomHub(reg, binder, nil, nil).WithPoolBridge(mgr)

				// 1. Stale poolRegistered=true with no live stream: DefaultAgentID returns
				// local-acp, but unbound pages must recover the live direct agent while
				// explicit local-acp bindings stay disconnected.
				stalePoolUnbound = hub.ThreadStatus("unbound")
				stalePoolExplicit = hub.ThreadStatus("explicit-local")

				// 2. Pool stream connects: unbound pages route to live local-acp pool.
				_, unsub := mgr.SubscribeToInstanceRequests()
				livePoolUnbound = hub.ThreadStatus("unbound")

				// 3. Pool disconnects cleanly: falls back to direct-helper.
				unsub()
				reg.PoolDisconnected()
				disconnectedUnbound = hub.ThreadStatus("unbound")
			})

			It("should route unbound pages to local-acp when the pool is live", func() {
				Expect(livePoolUnbound.Connected).To(BeTrue())
				Expect(livePoolUnbound.AgentID).To(Equal(server.LocalACPAgentID))
				Expect(livePoolUnbound.AgentDisplayName).To(Equal("Pool Assistant"))
			})

			It("should recover the direct AG-UI agent on unbound pages when poolRegistered is stale", func() {
				Expect(stalePoolUnbound.Connected).To(BeTrue())
				Expect(stalePoolUnbound.AgentID).To(Equal("direct-helper"))
				Expect(stalePoolUnbound.AgentDisplayName).To(Equal("Direct Helper"))
			})

			It("should keep explicitly bound local-acp pages disconnected when no pool stream is live", func() {
				Expect(stalePoolExplicit.Connected).To(BeFalse())
			})

			It("should fall back to the direct AG-UI agent after pool disconnect", func() {
				Expect(disconnectedUnbound.Connected).To(BeTrue())
				Expect(disconnectedUnbound.AgentID).To(Equal("direct-helper"))
			})
		})
	})

	Describe("full interactive pool turn through RoomEndpoints", func() {
		When("a browser sends a message and answers a permission interrupt on a pool-backed page", func() {
			var (
				postStatus        int
				postResult        internalagui.StartRunResult
				firstResumeCode   int
				secondResumeRes   internalagui.StartRunResult
				secondResumeCode  int
				tabAEvents        []agui.RawEvent
				lateJoinerEvents  []agui.RawEvent
				chosenOption      string
				receivedUserText  string
				requestedInstance string
			)

			BeforeEach(func() {
				tabAEvents = nil
				lateJoinerEvents = nil
				reg := server.NewAgentRegistry()
				Expect(reg.RegisterPoolAgent(&apiv1.RegisterPoolAgentRequest{
					Id:          server.LocalACPAgentID,
					DisplayName: "Dorium",
					Protocol:    apiv1.AgentProtocol_ACP_LOCAL,
				})).To(Succeed())

				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				instCh, unsubInst := mgr.SubscribeToInstanceRequests()
				DeferCleanup(unsubInst)

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
				Expect(err).NotTo(HaveOccurred())

				srv := httptest.NewServer(endpoints)
				DeferCleanup(srv.Close)

				// Simulate pool worker spawning on InstanceRequest and executing a full turn.
				poolDone := make(chan struct{})
				go func() {
					defer GinkgoRecover()
					defer close(poolDone)
					requestedInstance = <-instCh

					existing, pageCh, unsubPage := mgr.SubscribeToPageChannelWithReplay(requestedInstance)
					defer unsubPage()

					var userMsg *chatbuffer.Message
					for i := len(existing) - 1; i >= 0; i-- {
						if existing[i].Sender == "user" {
							userMsg = existing[i]
							break
						}
					}
					if userMsg == nil {
						userMsg = <-pageCh
					}
					receivedUserText = userMsg.Content

					mgr.NotifyTurnStatus(requestedInstance, true)

					// Create placeholder bubble like wiki-cli pool does for tools/memories.
					assistantID, addErr := mgr.AddAssistantMessage(requestedInstance, "\u200B", userMsg.ID, server.LocalACPAgentID, "Dorium")
					Expect(addErr).NotTo(HaveOccurred())

					idxReady := true
					mgr.NotifyInjectedMemories(requestedInstance, chatbuffer.InjectedMemoriesEvent{
						MessageID: assistantID,
						Memories: chatbuffer.InjectedMemories{
							Query:      userMsg.Content,
							IndexReady: &idxReady,
							Chunks: []chatbuffer.InjectedMemoryChunk{
								{Rank: 1, Identifier: "notes", Title: "Notes", Score: 0.9, ChunkText: "remember this"},
							},
						},
					})

					Expect(mgr.EditMessage(
						assistantID,
						"<details><summary>Thinking...</summary>\n\nChecking page context.\n\n</details>\n\n",
						true,
					)).To(Succeed())

					mgr.NotifyToolCall(requestedInstance, chatbuffer.ToolCallEvent{
						MessageID:  assistantID,
						ToolCallID: "tc-pool-1",
						Title:      "read_page",
						Status:     "in_progress",
						Arguments:  `{"page":"home"}`,
					})
					mgr.NotifyToolCall(requestedInstance, chatbuffer.ToolCallEvent{
						MessageID:  assistantID,
						ToolCallID: "tc-pool-1",
						Title:      "read_page",
						Status:     "completed",
						Result:     `{"ok":true}`,
					})

					mgr.NotifyPlan(requestedInstance, chatbuffer.PlanEvent{
						MessageID: assistantID,
						Entries: []chatbuffer.PlanEntry{
							{Content: "Read page", Status: "completed", Priority: "high"},
						},
					})

					chosenOption = mgr.RequestPermission(
						context.Background(),
						requestedInstance,
						"perm-pool-1",
						"Edit home",
						"Allow editing home?",
						[]chatbuffer.PermissionOption{
							{OptionID: "approve", Label: "Approve"},
							{OptionID: "deny", Label: "Deny"},
						},
					)

					Expect(mgr.EditMessage(
						assistantID,
						"<details><summary>Thinking...</summary>\n\nChecking page context.\n\n</details>\n\nAll done!",
						true,
					)).To(Succeed())

					mgr.NotifyTurnStatusWithOutcome(requestedInstance, false, agui.RunStatusSuccess)
				}()

				subCtx, cancelSub := context.WithCancel(context.Background())
				DeferCleanup(cancelSub)
				tabACh, closeA := startSSESubscriber(subCtx, srv.Client(), srv.URL+"/api/agui/threads/home/events")
				DeferCleanup(closeA)

				// Drain initial empty MESSAGES_SNAPSHOT.
				initial := collectEventsUntil(tabACh, agui.EventTypeMessagesSnapshot, 2*time.Second)
				Expect(initial).NotTo(BeEmpty())

				postReq, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"home","messages":[{"id":"u-1","role":"user","content":"Help me edit home"}]}`))
				Expect(err).NotTo(HaveOccurred())
				postReq.Header.Set("Content-Type", "application/json")
				postReq.Header.Set("Accept", "application/json")
				postResp, err := srv.Client().Do(postReq)
				Expect(err).NotTo(HaveOccurred())
				postStatus = postResp.StatusCode
				postResult = decodeJSONBody[internalagui.StartRunResult](postResp.Body)
				_ = postResp.Body.Close()

				// Collect until the permission interrupt RUN_FINISHED arrives.
				untilInterrupt := collectEventsUntil(tabACh, agui.EventTypeRunFinished, 5*time.Second)
				tabAEvents = append(tabAEvents, untilInterrupt...)

				// Answer the interrupt (first tab wins, second tab gets AlreadyResolved).
				resumeReq1, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"home","resume":[{"interruptId":"perm-pool-1","response":"approve"}]}`))
				Expect(err).NotTo(HaveOccurred())
				resumeReq1.Header.Set("Content-Type", "application/json")
				resumeReq1.Header.Set("Accept", "application/json")
				res1, err := srv.Client().Do(resumeReq1)
				Expect(err).NotTo(HaveOccurred())
				firstResumeCode = res1.StatusCode
				_ = res1.Body.Close()

				resumeReq2, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"home","resume":[{"interruptId":"perm-pool-1","response":"deny"}]}`))
				Expect(err).NotTo(HaveOccurred())
				resumeReq2.Header.Set("Content-Type", "application/json")
				resumeReq2.Header.Set("Accept", "application/json")
				res2, err := srv.Client().Do(resumeReq2)
				Expect(err).NotTo(HaveOccurred())
				secondResumeCode = res2.StatusCode
				secondResumeRes = decodeJSONBody[internalagui.StartRunResult](res2.Body)
				_ = res2.Body.Close()

				// Collect remaining events until final RUN_FINISHED(success).
				afterResume := collectEventsUntil(tabACh, agui.EventTypeRunFinished, 5*time.Second)
				tabAEvents = append(tabAEvents, afterResume...)

				Eventually(poolDone, 5*time.Second).Should(BeClosed())

				// Late joiner subscribes after completion and gets full replay snapshot.
				lateCtx, cancelLate := context.WithCancel(context.Background())
				DeferCleanup(cancelLate)
				lateCh, closeLate := startSSESubscriber(lateCtx, srv.Client(), srv.URL+"/api/agui/threads/home/events")
				DeferCleanup(closeLate)

				// Expect MESSAGES_SNAPSHOT + memories_injected + PLAN activity snapshots.
				timer := time.NewTimer(500 * time.Millisecond)
				defer timer.Stop()
				for len(lateJoinerEvents) < 3 {
					select {
					case evt, ok := <-lateCh:
						if !ok {
							goto doneLate
						}
						lateJoinerEvents = append(lateJoinerEvents, evt)
					case <-timer.C:
						goto doneLate
					}
				}
			doneLate:
			})

			It("should accept the browser POST /api/agui/run with 202 JSON", func() {
				Expect(postStatus).To(Equal(http.StatusAccepted))
				Expect(postResult.ThreadID).To(Equal("home"))
				Expect(postResult.RunID).NotTo(BeEmpty())
				Expect(postResult.AssistantMessageID).NotTo(BeEmpty())
			})

			It("should request an instance and deliver the user message to the pool", func() {
				Expect(requestedInstance).To(Equal("home"))
				Expect(receivedUserText).To(Equal("Help me edit home"))
			})

			It("should relay reasoning, tool calls, memories, plan, interrupt, and final answer", func() {
				types := eventTypesOf(tabAEvents)
				Expect(types).To(ContainElements(
					agui.EventTypeRunStarted,
					agui.EventTypeActivitySnapshot,
					agui.EventTypeReasoningMessageContent,
					agui.EventTypeToolCallStart,
					agui.EventTypeToolCallResult,
					agui.EventTypeTextMessageContent,
					agui.EventTypeCustom,
					agui.EventTypeRunFinished,
				))

				var answerText, reasoningText string
				for _, evt := range tabAEvents {
					if evt.Type == agui.EventTypeTextMessageContent && evt.StringField("messageId") == postResult.AssistantMessageID {
						answerText += evt.StringField("delta")
					}
					if evt.Type == agui.EventTypeReasoningMessageContent {
						reasoningText += evt.StringField("delta")
					}
				}
				Expect(reasoningText).To(Equal("Checking page context."))
				Expect(answerText).To(Equal("All done!"))
			})

			It("should serialize PLAN activity entries with lowercase JSON keys", func() {
				var planContent struct {
					Entries []map[string]any `json:"entries"`
				}
				var foundPlan bool
				for _, evt := range tabAEvents {
					if evt.Type == agui.EventTypeActivitySnapshot && evt.StringField("activityType") == "PLAN" {
						Expect(json.Unmarshal(evt.Fields["content"], &planContent)).NotTo(HaveOccurred())
						foundPlan = true
					}
				}
				Expect(foundPlan).To(BeTrue())
				Expect(planContent.Entries).To(HaveLen(1))
				Expect(planContent.Entries[0]).To(HaveKeyWithValue("content", "Read page"))
				Expect(planContent.Entries[0]).To(HaveKeyWithValue("status", "completed"))
				Expect(planContent.Entries[0]).To(HaveKeyWithValue("priority", "high"))
			})

			It("should resolve the pool permission interrupt with first-answer-wins", func() {
				Expect(firstResumeCode).To(Equal(http.StatusAccepted))
				Expect(chosenOption).To(Equal("approve"))
				Expect(secondResumeCode).To(Equal(http.StatusOK))
				Expect(secondResumeRes.AlreadyResolved).To(BeTrue())
			})

			It("should replay full turn state to late joiners", func() {
				Expect(lateJoinerEvents).NotTo(BeEmpty())
				Expect(lateJoinerEvents[0].Type).To(Equal(agui.EventTypeMessagesSnapshot))

				var msgs []agui.SnapshotMessage
				Expect(json.Unmarshal(lateJoinerEvents[0].Fields["messages"], &msgs)).NotTo(HaveOccurred())
				Expect(msgs).To(HaveLen(2))
				Expect(msgs[0].Content).To(Equal("Help me edit home"))
				Expect(msgs[1].Content).To(Equal("All done!"))
				Expect(msgs[1].Reasoning).To(Equal("Checking page context."))
				Expect(msgs[1].ToolCalls).To(HaveLen(1))
				Expect(msgs[1].ToolCalls[0].ID).To(Equal("tc-pool-1"))

				var seenActivities []string
				for _, evt := range lateJoinerEvents[1:] {
					if evt.Type == agui.EventTypeActivitySnapshot {
						seenActivities = append(seenActivities, evt.StringField("activityType"))
					}
				}
				Expect(seenActivities).To(ContainElements("memories_injected", "PLAN"))
			})
		})
	})

	Describe("single-run SSE, cancel, and clear on pool-backed pages", func() {
		When("an external client sends POST /api/agui/run with Accept: text/event-stream", func() {
			var sseEvents []agui.RawEvent

			BeforeEach(func() {
				sseEvents = nil
				reg := server.NewAgentRegistry()
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				pageCh, unsubPage := mgr.SubscribeToPageChannel("sse-page")
				DeferCleanup(unsubPage)

				go func() {
					msg, ok := <-pageCh
					if !ok || msg == nil {
						return
					}
					mgr.NotifyTurnStatus("sse-page", true)
					_, _ = mgr.AddAssistantMessage("sse-page", "Hello over SSE", msg.ID, server.LocalACPAgentID, "Assistant")
					mgr.NotifyTurnStatusWithOutcome("sse-page", false, agui.RunStatusSuccess)
				}()

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
				Expect(err).NotTo(HaveOccurred())

				srv := httptest.NewServer(endpoints)
				DeferCleanup(srv.Close)

				req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"sse-page","messages":[{"id":"u1","role":"user","content":"ping"}]}`))
				Expect(err).NotTo(HaveOccurred())
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "text/event-stream")

				resp, err := srv.Client().Do(req)
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.StatusCode).To(Equal(http.StatusOK))
				raw, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				Expect(err).NotTo(HaveOccurred())

				for _, line := range strings.Split(string(raw), "\n") {
					if evt, ok, parseErr := agui.ParseSSEDataLine(line); parseErr == nil && ok {
						sseEvents = append(sseEvents, evt)
					}
				}
			})

			It("should stream RUN_STARTED, assistant text, and RUN_FINISHED", func() {
				types := eventTypesOf(sseEvents)
				Expect(types).To(ContainElements(
					agui.EventTypeRunStarted,
					agui.EventTypeTextMessageContent,
					agui.EventTypeRunFinished,
				))
			})
		})

		When("CancelThread and ClearThread are invoked during/after a pool-backed turn", func() {
			var (
				cancelSignalled  bool
				permDeniedResult string
				bufferClearedLen int
				roomClearedCount int
			)

			BeforeEach(func() {
				reg := server.NewAgentRegistry()
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				pageCh, unsubPage := mgr.SubscribeToPageChannel("cancel-page")
				DeferCleanup(unsubPage)
				cancelCh, unsubCancel := mgr.SubscribeToCancellation("cancel-page")
				DeferCleanup(unsubCancel)

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
				Expect(err).NotTo(HaveOccurred())
				srv := httptest.NewServer(endpoints)
				DeferCleanup(srv.Close)

				permResultCh := make(chan string, 1)
				go func() {
					if _, ok := <-pageCh; !ok {
						return
					}
					mgr.NotifyTurnStatus("cancel-page", true)
					chosen := mgr.RequestPermission(
						context.Background(),
						"cancel-page",
						"perm-cancel-1",
						"Confirm",
						"Proceed?",
						[]chatbuffer.PermissionOption{{OptionID: "approve", Label: "Approve"}},
					)
					permResultCh <- chosen
				}()

				subCtx, cancelSub := context.WithCancel(context.Background())
				DeferCleanup(cancelSub)
				subCh, closeSub := startSSESubscriber(subCtx, srv.Client(), srv.URL+"/api/agui/threads/cancel-page/events")
				DeferCleanup(closeSub)
				_ = collectEventsUntil(subCh, agui.EventTypeMessagesSnapshot, 2*time.Second)

				postReq, reqErr := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"cancel-page","messages":[{"id":"u1","role":"user","content":"do it"}]}`))
				Expect(reqErr).NotTo(HaveOccurred())
				postReq.Header.Set("Content-Type", "application/json")
				postReq.Header.Set("Accept", "application/json")
				postResp, err := srv.Client().Do(postReq)
				Expect(err).NotTo(HaveOccurred())
				_ = postResp.Body.Close()

				// Wait until permission interrupt is visible in room.
				_ = collectEventsUntil(subCh, agui.EventTypeRunFinished, 3*time.Second)

				cancelReq, reqErr := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/threads/cancel-page/cancel", nil)
				Expect(reqErr).NotTo(HaveOccurred())
				cancelResp, err := srv.Client().Do(cancelReq)
				Expect(err).NotTo(HaveOccurred())
				_ = cancelResp.Body.Close()

				select {
				case <-cancelCh:
					cancelSignalled = true
				case <-time.After(2 * time.Second):
				}

				select {
				case permDeniedResult = <-permResultCh:
				case <-time.After(2 * time.Second):
					Fail("pending pool permission was not unblocked on cancel")
				}

				delReq, reqErr := http.NewRequestWithContext(context.Background(), http.MethodDelete, srv.URL+"/api/agui/threads/cancel-page", nil)
				Expect(reqErr).NotTo(HaveOccurred())
				delResp, err := srv.Client().Do(delReq)
				Expect(err).NotTo(HaveOccurred())
				_ = delResp.Body.Close()

				bufferClearedLen = len(mgr.GetMessages("cancel-page"))
				roomClearedCount = hub.ThreadStatus("cancel-page").MessageCount
			})

			It("should signal cancellation to the pool channel", func() {
				Expect(cancelSignalled).To(BeTrue())
			})

			It("should unblock pending pool permissions with empty/denied option", func() {
				Expect(permDeniedResult).To(BeEmpty())
			})

			It("should clear both the room and chatbuffer history on DELETE", func() {
				Expect(bufferClearedLen).To(Equal(0))
				Expect(roomClearedCount).To(Equal(0))
			})
		})
	})

	Describe("thinking-to-answer transition and error/cancelled turn outcomes", func() {
		When("a pool turn streams reasoning directly into answer text and then completes with an error", func() {
			var events []agui.RawEvent

			BeforeEach(func() {
				events = nil
				reg := server.NewAgentRegistry()
				Expect(reg.RegisterPoolAgent(&apiv1.RegisterPoolAgentRequest{
					Id:             server.LocalACPAgentID,
					DisplayName:    "Dorium",
					Description:    "Local pool",
					Protocol:       apiv1.AgentProtocol_ACP_LOCAL,
					PoolInstanceId: "inst-err",
				})).To(Succeed())
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)
				_, unsubInst := mgr.SubscribeToInstanceRequests()
				DeferCleanup(unsubInst)
				pageCh, unsubPage := mgr.SubscribeToPageChannel("err-page")
				DeferCleanup(unsubPage)

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
				Expect(err).NotTo(HaveOccurred())
				srv := httptest.NewServer(endpoints)
				DeferCleanup(srv.Close)

				go func() {
					defer GinkgoRecover()
					msg, ok := <-pageCh
					if !ok || msg == nil {
						return
					}
					mgr.NotifyTurnStatus("err-page", true)
					msgID, addErr := mgr.AddAssistantMessage("err-page", "\u200B", msg.ID, server.LocalACPAgentID, "Dorium")
					Expect(addErr).NotTo(HaveOccurred())
					Expect(mgr.EditMessage(msgID, "<details><summary>Thinking...</summary>\n\nStep 1.\n\n</details>\n\n", true)).To(Succeed())
					Expect(mgr.EditMessage(msgID, "<details><summary>Thinking...</summary>\n\nStep 1.\n\n</details>\n\nPartial answer.", true)).To(Succeed())
					mgr.NotifyTurnStatusWithOutcome("err-page", false, "error")
				}()

				req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"err-page","messages":[{"id":"u1","role":"user","content":"trigger error"}]}`))
				Expect(err).NotTo(HaveOccurred())
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "text/event-stream")
				resp, err := srv.Client().Do(req)
				Expect(err).NotTo(HaveOccurred())
				raw, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				Expect(err).NotTo(HaveOccurred())
				for _, line := range strings.Split(string(raw), "\n") {
					if evt, ok, parseErr := agui.ParseSSEDataLine(line); parseErr == nil && ok {
						events = append(events, evt)
					}
				}
			})

			It("should close reasoning before opening answer text", func() {
				types := eventTypesOf(events)
				Expect(types).To(ContainElements(
					agui.EventTypeReasoningStart,
					agui.EventTypeReasoningMessageEnd,
					agui.EventTypeReasoningEnd,
					agui.EventTypeTextMessageStart,
					agui.EventTypeTextMessageContent,
				))
				reasonEndIdx := -1
				textStartIdx := -1
				for i, t := range types {
					if t == agui.EventTypeReasoningEnd && reasonEndIdx == -1 {
						reasonEndIdx = i
					}
					if t == agui.EventTypeTextMessageStart && textStartIdx == -1 {
						textStartIdx = i
					}
				}
				Expect(reasonEndIdx).To(BeNumerically(">=", 0))
				Expect(textStartIdx).To(BeNumerically(">", reasonEndIdx))
			})

			It("should terminate the stream with RUN_ERROR", func() {
				Expect(eventTypesOf(events)).To(ContainElement(agui.EventTypeRunError))
			})
		})

		When("a pool turn reports cancelled outcome", func() {
			var events []agui.RawEvent

			BeforeEach(func() {
				events = nil
				reg := server.NewAgentRegistry()
				Expect(reg.RegisterPoolAgent(&apiv1.RegisterPoolAgentRequest{
					Id:             server.LocalACPAgentID,
					DisplayName:    "Dorium",
					Description:    "Local pool",
					Protocol:       apiv1.AgentProtocol_ACP_LOCAL,
					PoolInstanceId: "inst-cancel-outcome",
				})).To(Succeed())
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)
				_, unsubInst := mgr.SubscribeToInstanceRequests()
				DeferCleanup(unsubInst)
				pageCh, unsubPage := mgr.SubscribeToPageChannel("cancel-outcome-page")
				DeferCleanup(unsubPage)

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
				Expect(err).NotTo(HaveOccurred())
				srv := httptest.NewServer(endpoints)
				DeferCleanup(srv.Close)

				go func() {
					if _, ok := <-pageCh; !ok {
						return
					}
					mgr.NotifyTurnStatus("cancel-outcome-page", true)
					mgr.NotifyTurnStatusWithOutcome("cancel-outcome-page", false, agui.RunStatusCancelled)
				}()

				req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"cancel-outcome-page","messages":[{"id":"u1","role":"user","content":"stop me"}]}`))
				Expect(err).NotTo(HaveOccurred())
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "text/event-stream")
				resp, err := srv.Client().Do(req)
				Expect(err).NotTo(HaveOccurred())
				raw, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				Expect(err).NotTo(HaveOccurred())
				for _, line := range strings.Split(string(raw), "\n") {
					if evt, ok, parseErr := agui.ParseSSEDataLine(line); parseErr == nil && ok {
						events = append(events, evt)
					}
				}
			})

			It("should emit RUN_FINISHED with cancelled status", func() {
				var foundCancelled bool
				for _, evt := range events {
					if evt.Type == agui.EventTypeRunFinished && evt.StringField("status") == agui.RunStatusCancelled {
						foundCancelled = true
					}
				}
				Expect(foundCancelled).To(BeTrue())
			})
		})

		When("a single-run SSE pool turn pauses on a permission interrupt and resumes over SSE", func() {
			var (
				firstEvents  []agui.RawEvent
				resumeEvents []agui.RawEvent
				chosenOption string
			)

			BeforeEach(func() {
				firstEvents = nil
				resumeEvents = nil
				chosenOption = ""

				reg := server.NewAgentRegistry()
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				pageCh, unsubPage := mgr.SubscribeToPageChannel("sse-resume-page")
				DeferCleanup(unsubPage)

				poolDone := make(chan struct{})
				go func() {
					defer GinkgoRecover()
					defer close(poolDone)
					msg, ok := <-pageCh
					if !ok || msg == nil {
						return
					}
					mgr.NotifyTurnStatus("sse-resume-page", true)
					msgID, addErr := mgr.AddAssistantMessage("sse-resume-page", "\u200B", msg.ID, server.LocalACPAgentID, "Dorium")
					Expect(addErr).NotTo(HaveOccurred())
					mgr.NotifyToolCall("sse-resume-page", chatbuffer.ToolCallEvent{
						MessageID:  msgID,
						ToolCallID: "tc-empty-result",
						Title:      "noop_tool",
						Status:     "completed",
					})
					chosenOption = mgr.RequestPermission(
						context.Background(),
						"sse-resume-page",
						"perm-sse-1",
						"Confirm edit",
						"Proceed?",
						[]chatbuffer.PermissionOption{{OptionID: "approve", Label: "Approve"}},
					)
					Expect(mgr.EditMessage(msgID, "Resumed over SSE!", true)).To(Succeed())
					mgr.NotifyTurnStatusWithOutcome("sse-resume-page", false, agui.RunStatusSuccess)
				}()

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
				Expect(err).NotTo(HaveOccurred())
				srv := httptest.NewServer(endpoints)
				DeferCleanup(srv.Close)

				req1, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"sse-resume-page","messages":[{"id":"u1","role":"user","content":"run tool"}]}`))
				Expect(err).NotTo(HaveOccurred())
				req1.Header.Set("Content-Type", "application/json")
				req1.Header.Set("Accept", "text/event-stream")
				resp1, err := srv.Client().Do(req1)
				Expect(err).NotTo(HaveOccurred())
				raw1, err := io.ReadAll(resp1.Body)
				_ = resp1.Body.Close()
				Expect(err).NotTo(HaveOccurred())
				for _, line := range strings.Split(string(raw1), "\n") {
					if evt, ok, parseErr := agui.ParseSSEDataLine(line); parseErr == nil && ok {
						firstEvents = append(firstEvents, evt)
					}
				}

				req2, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"sse-resume-page","resume":[{"interruptId":"perm-sse-1","response":"approve"}]}`))
				Expect(err).NotTo(HaveOccurred())
				req2.Header.Set("Content-Type", "application/json")
				req2.Header.Set("Accept", "text/event-stream")
				resp2, err := srv.Client().Do(req2)
				Expect(err).NotTo(HaveOccurred())
				raw2, err := io.ReadAll(resp2.Body)
				_ = resp2.Body.Close()
				Expect(err).NotTo(HaveOccurred())
				for _, line := range strings.Split(string(raw2), "\n") {
					if evt, ok, parseErr := agui.ParseSSEDataLine(line); parseErr == nil && ok {
						resumeEvents = append(resumeEvents, evt)
					}
				}

				Eventually(poolDone, 5*time.Second).Should(BeClosed())
			})

			It("should end the first SSE response with RUN_FINISHED interrupt without killing the pool turn", func() {
				var foundInterrupt bool
				for _, evt := range firstEvents {
					if evt.Type == agui.EventTypeRunFinished && evt.StringField("status") == agui.RunStatusInterrupt {
						foundInterrupt = true
					}
				}
				Expect(foundInterrupt).To(BeTrue())
				Expect(chosenOption).To(Equal("approve"))
			})

			It("should emit TOOL_CALL_RESULT even when tool completion has empty result content", func() {
				Expect(eventTypesOf(firstEvents)).To(ContainElement(agui.EventTypeToolCallResult))
			})

			It("should stream the resumed answer and RUN_FINISHED success on the resume SSE response", func() {
				var resumedText string
				var foundSuccess bool
				for _, evt := range resumeEvents {
					if evt.Type == agui.EventTypeTextMessageContent {
						resumedText += evt.StringField("delta")
					}
					if evt.Type == agui.EventTypeRunFinished && evt.StringField("status") == agui.RunStatusSuccess {
						foundSuccess = true
					}
				}
				Expect(resumedText).To(Equal("Resumed over SSE!"))
				Expect(foundSuccess).To(BeTrue())
			})
		})

		When("a pool permission request times out and the pool turn finishes without a user resume", func() {
			var (
				pendingCountAfter int
				resolvedBroadcast bool
			)

			BeforeEach(func() {
				resolvedBroadcast = false
				reg := server.NewAgentRegistry()
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				pageCh, unsubPage := mgr.SubscribeToPageChannel("perm-timeout-page")
				DeferCleanup(unsubPage)

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
				Expect(err).NotTo(HaveOccurred())
				srv := httptest.NewServer(endpoints)
				DeferCleanup(srv.Close)

				subCtx, cancelSub := context.WithCancel(context.Background())
				DeferCleanup(cancelSub)
				subCh, closeSub := startSSESubscriber(subCtx, srv.Client(), srv.URL+"/api/agui/threads/perm-timeout-page/events")
				DeferCleanup(closeSub)
				_ = collectEventsUntil(subCh, agui.EventTypeMessagesSnapshot, 2*time.Second)

				go func() {
					defer GinkgoRecover()
					msg, ok := <-pageCh
					if !ok || msg == nil {
						return
					}
					mgr.NotifyTurnStatus("perm-timeout-page", true)
					permCtx, permCancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
					defer permCancel()
					_ = mgr.RequestPermission(
						permCtx,
						"perm-timeout-page",
						"perm-expire-1",
						"Timed out",
						"Will expire",
						[]chatbuffer.PermissionOption{{OptionID: "approve", Label: "Approve"}},
					)
					_, addErr := mgr.AddAssistantMessage("perm-timeout-page", "Permission timed out.", msg.ID, server.LocalACPAgentID, "Dorium")
					Expect(addErr).NotTo(HaveOccurred())
					mgr.NotifyTurnStatusWithOutcome("perm-timeout-page", false, agui.RunStatusSuccess)
				}()

				req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"perm-timeout-page","messages":[{"id":"u1","role":"user","content":"go"}]}`))
				Expect(err).NotTo(HaveOccurred())
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json")
				resp, err := srv.Client().Do(req)
				Expect(err).NotTo(HaveOccurred())
				_ = resp.Body.Close()

				// Drain interrupt RUN_FINISHED, then final success RUN_FINISHED.
				_ = collectEventsUntil(subCh, agui.EventTypeRunFinished, 3*time.Second)
				tail := collectEventsUntil(subCh, agui.EventTypeRunFinished, 3*time.Second)
				for _, evt := range tail {
					if evt.Type == agui.EventTypeCustom && evt.StringField("name") == internalagui.CustomEventInterruptResolved {
						resolvedBroadcast = true
					}
				}
				pendingCountAfter = hub.ThreadStatus("perm-timeout-page").PendingInterruptCount
			})

			It("should clear the stale pending interrupt from the room", func() {
				Expect(pendingCountAfter).To(Equal(0))
				Expect(resolvedBroadcast).To(BeTrue())
			})
		})

		When("a stale Turn 1 finish arrives after Turn 2 starts following a cancel", func() {
			var (
				turn2Events []agui.RawEvent
				cancelCount int
			)

			BeforeEach(func() {
				turn2Events = nil
				cancelCount = 0
				reg := server.NewAgentRegistry()
				mgr := chatbuffer.NewManager()
				DeferCleanup(mgr.Close)

				pageCh, unsubPage := mgr.SubscribeToPageChannel("stale-turn-page")
				DeferCleanup(unsubPage)
				cancelCh, unsubCancel := mgr.SubscribeToCancellation("stale-turn-page")
				DeferCleanup(unsubCancel)

				hub := internalagui.NewRoomHub(reg, nil, nil, nil).WithPoolBridge(mgr)
				endpoints, err := internalagui.NewRoomEndpoints(hub, nil)
				Expect(err).NotTo(HaveOccurred())
				srv := httptest.NewServer(endpoints)
				DeferCleanup(srv.Close)

				turn1Started := make(chan string, 1)
				turn2Received := make(chan struct{}, 1)
				go func() {
					defer GinkgoRecover()
					msg1, ok := <-pageCh
					if !ok || msg1 == nil {
						return
					}
					mgr.NotifyTurnStatus("stale-turn-page", true)
					turn1Started <- msg1.ID

					// Wait for Turn 2 user message before emitting Turn 1's delayed abort events.
					msg2, ok := <-pageCh
					if !ok || msg2 == nil {
						return
					}
					close(turn2Received)
					// Delayed stale events from Turn 1:
					_, _ = mgr.AddAssistantMessage("stale-turn-page", "stale turn 1 text", msg1.ID, server.LocalACPAgentID, "Dorium")
					mgr.NotifyTurnStatusWithOutcome("stale-turn-page", false, agui.RunStatusCancelled)

					// Real Turn 2 lifecycle:
					mgr.NotifyTurnStatus("stale-turn-page", true)
					_, addErr := mgr.AddAssistantMessage("stale-turn-page", "fresh turn 2 answer", msg2.ID, server.LocalACPAgentID, "Dorium")
					Expect(addErr).NotTo(HaveOccurred())
					mgr.NotifyTurnStatusWithOutcome("stale-turn-page", false, agui.RunStatusSuccess)
				}()

				req1, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"stale-turn-page","messages":[{"id":"u1","role":"user","content":"turn 1"}]}`))
				Expect(err).NotTo(HaveOccurred())
				req1.Header.Set("Content-Type", "application/json")
				req1.Header.Set("Accept", "application/json")
				resp1, err := srv.Client().Do(req1)
				Expect(err).NotTo(HaveOccurred())
				_ = resp1.Body.Close()

				Eventually(turn1Started, 2*time.Second).Should(Receive())

				cancelReq, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/threads/stale-turn-page/cancel", nil)
				Expect(err).NotTo(HaveOccurred())
				cancelResp, err := srv.Client().Do(cancelReq)
				Expect(err).NotTo(HaveOccurred())
				_ = cancelResp.Body.Close()

				// Count how many cancel signals arrived on cancelCh.
				select {
				case <-cancelCh:
					cancelCount++
				case <-time.After(2 * time.Second):
					Fail("expected cancel signal on cancelCh")
				}
				// Re-subscribe to check whether a second cancel fires after brief settle.
				cancelCh2, unsubCancel2 := mgr.SubscribeToCancellation("stale-turn-page")
				DeferCleanup(unsubCancel2)
				select {
				case <-cancelCh2:
					cancelCount++
				case <-time.After(50 * time.Millisecond):
				}

				req2, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/agui/run",
					strings.NewReader(`{"threadId":"stale-turn-page","messages":[{"id":"u2","role":"user","content":"turn 2"}]}`))
				Expect(err).NotTo(HaveOccurred())
				req2.Header.Set("Content-Type", "application/json")
				req2.Header.Set("Accept", "text/event-stream")
				resp2, err := srv.Client().Do(req2)
				Expect(err).NotTo(HaveOccurred())
				raw2, err := io.ReadAll(resp2.Body)
				_ = resp2.Body.Close()
				Expect(err).NotTo(HaveOccurred())
				Eventually(turn2Received, 2*time.Second).Should(BeClosed())
				for _, line := range strings.Split(string(raw2), "\n") {
					if evt, ok, parseErr := agui.ParseSSEDataLine(line); parseErr == nil && ok {
						turn2Events = append(turn2Events, evt)
					}
				}
			})

			It("should send CancelPage only once per cancellation", func() {
				Expect(cancelCount).To(Equal(1))
			})

			It("should ignore stale Turn 1 events and deliver Turn 2's answer", func() {
				var text string
				var sawSuccess bool
				for _, evt := range turn2Events {
					if evt.Type == agui.EventTypeTextMessageContent {
						text += evt.StringField("delta")
					}
					if evt.Type == agui.EventTypeRunFinished && evt.StringField("status") == agui.RunStatusSuccess {
						sawSuccess = true
					}
				}
				Expect(text).To(Equal("fresh turn 2 answer"))
				Expect(sawSuccess).To(BeTrue())
			})
		})
	})
})
