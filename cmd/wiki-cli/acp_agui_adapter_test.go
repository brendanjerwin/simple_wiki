package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	acp "github.com/coder/acp-go-sdk"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cli "gopkg.in/urfave/cli.v1"

	"github.com/brendanjerwin/simple_wiki/pkg/agui"
)

type fakeAdapterACPAgent struct {
	mu          sync.Mutex
	promptFn    func(ctx context.Context, req acp.PromptRequest, client acp.Client) (acp.PromptResponse, error)
	client      acp.Client
	promptCount int
	lastReq     acp.PromptRequest
}

func (*fakeAdapterACPAgent) Initialize(_ context.Context, _ acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{ProtocolVersion: acp.ProtocolVersionNumber}, nil
}

func (*fakeAdapterACPAgent) NewSession(_ context.Context, _ acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	return acp.NewSessionResponse{SessionId: "fake-sess"}, nil
}

func (f *fakeAdapterACPAgent) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	f.mu.Lock()
	f.promptCount++
	f.lastReq = req
	fn := f.promptFn
	client := f.client
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, client)
	}
	return acp.PromptResponse{}, nil
}

type fakeAdapterSessionStarter struct {
	mu           sync.Mutex
	startCount   int
	cancelledCnt atomic.Int32
	onStart      func(threadID string, client acp.Client)
	promptFn     func(ctx context.Context, req acp.PromptRequest, client acp.Client) (acp.PromptResponse, error)
	agents       map[string]*fakeAdapterACPAgent
	startErr     error
}

func (s *fakeAdapterSessionStarter) Start(
	ctx context.Context,
	threadID string,
	client acp.Client,
	_ func(),
) (acpAgent, acp.SessionId, context.CancelFunc, error) {
	s.mu.Lock()
	s.startCount++
	startErr := s.startErr
	onStart := s.onStart
	promptFn := s.promptFn
	if s.agents == nil {
		s.agents = make(map[string]*fakeAdapterACPAgent)
	}
	agent := &fakeAdapterACPAgent{client: client, promptFn: promptFn}
	s.agents[threadID] = agent
	s.mu.Unlock()

	if startErr != nil {
		return nil, "", nil, startErr
	}
	if onStart != nil {
		onStart(threadID, client)
	}
	_, cancel := context.WithCancel(ctx)
	wrappedCancel := func() {
		s.cancelledCnt.Add(1)
		cancel()
	}
	return agent, acp.SessionId("sess-" + threadID), wrappedCancel, nil
}

func parseAdapterSSE(body string) []agui.RawEvent {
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

var _ = Describe("acpAguiAdapter", func() {
	Describe("newACPAguiAdapter", func() {
		When("starter is nil", func() {
			var (
				adapter *acpAguiAdapter
				err     error
			)

			BeforeEach(func() {
				adapter, err = newACPAguiAdapter(nil, 5, time.Minute, time.Minute, "")
			})

			It("should return an explicit error", func() {
				Expect(err).To(MatchError("acp-adapter: starter cannot be nil"))
				Expect(adapter).To(BeNil())
			})
		})
	})

	Describe("HTTP validation and health endpoints", func() {
		var (
			adapter *acpAguiAdapter
			handler http.Handler
		)

		BeforeEach(func() {
			var err error
			adapter, err = newACPAguiAdapter(&fakeAdapterSessionStarter{}, 5, time.Minute, time.Minute, "secret-token")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(adapter.Close)
			handler = adapter.Handler()
		})

		When("requesting GET /healthz", func() {
			var rec *httptest.ResponseRecorder

			BeforeEach(func() {
				rec = httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
				handler.ServeHTTP(rec, req)
			})

			It("should return 200 OK JSON", func() {
				Expect(rec.Code).To(Equal(http.StatusOK))
				Expect(rec.Body.String()).To(ContainSubstring(`"status":"ok"`))
			})
		})

		When("calling POST /run without bearer token", func() {
			var rec *httptest.ResponseRecorder

			BeforeEach(func() {
				rec = httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"home","messages":[{"id":"u1","role":"user","content":"hi"}]}`))
				handler.ServeHTTP(rec, req)
			})

			It("should return 401 Unauthorized", func() {
				Expect(rec.Code).To(Equal(http.StatusUnauthorized))
			})
		})

		When("calling GET /ag-ui", func() {
			var rec *httptest.ResponseRecorder

			BeforeEach(func() {
				rec = httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, "/ag-ui", nil)
				handler.ServeHTTP(rec, req)
			})

			It("should return 405 Method Not Allowed", func() {
				Expect(rec.Code).To(Equal(http.StatusMethodNotAllowed))
			})
		})

		When("calling POST /run with missing threadId", func() {
			var rec *httptest.ResponseRecorder

			BeforeEach(func() {
				rec = httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"messages":[{"id":"u1","role":"user","content":"hi"}]}`))
				req.Header.Set("Authorization", "Bearer secret-token")
				handler.ServeHTTP(rec, req)
			})

			It("should return 400 Bad Request", func() {
				Expect(rec.Code).To(Equal(http.StatusBadRequest))
			})
		})
	})

	Describe("End-to-end AG-UI streaming over POST /run and POST /ag-ui", func() {
		When("an ACP agent emits reasoning, tool calls, plan, pi-acp notify toast, and text with multimodal input", func() {
			var (
				starter     *fakeAdapterSessionStarter
				adapter     *acpAguiAdapter
				rec         *httptest.ResponseRecorder
				events      []agui.RawEvent
				capturedReq acp.PromptRequest
			)

			BeforeEach(func() {
				notifyMeta, metaErr := acp.NewMeta(map[string]any{
					"piAcp": map[string]any{
						"notify": map[string]any{"level": "info"},
					},
				})
				Expect(metaErr).NotTo(HaveOccurred())

				starter = &fakeAdapterSessionStarter{
					onStart: func(_ string, client acp.Client) {
						// Simulate pi-a2a-adaptor session_start notification before any run starts.
						Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
							SessionId: "sess-home",
							Update:    acp.UpdateAgentMessageText("A2A adaptor initialized. 2 agents restored from last session."),
						})).To(Succeed())
					},
					promptFn: func(ctx context.Context, req acp.PromptRequest, client acp.Client) (acp.PromptResponse, error) {
						capturedReq = req
						// Mid-turn pi-acp notify toast must also be dropped.
						Expect(client.SessionUpdate(ctx, acp.SessionNotification{
							SessionId: req.SessionId,
							Update: acp.SessionUpdate{
								AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
									Meta:    notifyMeta,
									Content: acp.TextBlock("Extension toast should never appear"),
								},
							},
						})).To(Succeed())

						// Reasoning chunk.
						Expect(client.SessionUpdate(ctx, acp.SessionNotification{
							SessionId: req.SessionId,
							Update:    acp.UpdateAgentThoughtText("Checking wiki page"),
						})).To(Succeed())

						// Tool call start + completed.
						Expect(client.SessionUpdate(ctx, acp.SessionNotification{
							SessionId: req.SessionId,
							Update: acp.SessionUpdate{
								ToolCall: &acp.SessionUpdateToolCall{
									ToolCallId: "tc-1",
									Title:      "ReadPage",
									Status:     acp.ToolCallStatusInProgress,
									RawInput:   json.RawMessage(`{"page":"home"}`),
								},
							},
						})).To(Succeed())
						Expect(client.SessionUpdate(ctx, acp.SessionNotification{
							SessionId: req.SessionId,
							Update: acp.SessionUpdate{
								ToolCallUpdate: &acp.SessionToolCallUpdate{
									ToolCallId: "tc-1",
									Status:     acp.PatchSet(acp.ToolCallStatusCompleted),
									RawOutput:  acp.PatchSet(json.RawMessage(`{"ok":true}`)),
								},
							},
						})).To(Succeed())

						// Plan update.
						Expect(client.SessionUpdate(ctx, acp.SessionNotification{
							SessionId: req.SessionId,
							Update: acp.UpdatePlan(
								acp.PlanEntry{Content: "Answer user", Status: acp.PlanEntryStatusCompleted},
							),
						})).To(Succeed())

						// Assistant text reply.
						Expect(client.SessionUpdate(ctx, acp.SessionNotification{
							SessionId: req.SessionId,
							Update:    acp.UpdateAgentMessageText("All set!"),
						})).To(Succeed())

						return acp.PromptResponse{}, nil
					},
				}

				var err error
				adapter, err = newACPAguiAdapter(starter, 5, time.Minute, time.Minute, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				payload := agui.RunAgentInput{
					ThreadID: "home",
					RunID:    "run-1",
					Context: []agui.ContextItem{
						{Description: "Injected Wiki Memories", Value: "Fact: boiler filter is 16x25x1"},
					},
					Messages: []agui.Message{
						{
							ID:   "u-1",
							Role: agui.RoleUser,
							Name: "Brendan",
							ContentParts: []agui.ContentPart{
								{Type: agui.ContentPartTypeText, Text: "Check this photo"},
								{Type: agui.ContentPartTypeBinary, MimeType: "image/png", Data: "aGVsbG8="},
							},
						},
					},
				}
				body, mErr := json.Marshal(payload)
				Expect(mErr).NotTo(HaveOccurred())

				rec = httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/ag-ui", bytes.NewReader(body))
				adapter.Handler().ServeHTTP(rec, req)
				events = parseAdapterSSE(rec.Body.String())
			})

			It("should return 200 OK SSE", func() {
				Expect(rec.Code).To(Equal(http.StatusOK))
				Expect(rec.Header().Get("Content-Type")).To(Equal("text/event-stream"))
			})

			It("should forward context, speaker name, and binary image block to ACP", func() {
				Expect(capturedReq.Prompt).To(HaveLen(2))
				Expect(capturedReq.Prompt[0].Text.Text).To(ContainSubstring("Injected Wiki Memories"))
				Expect(capturedReq.Prompt[0].Text.Text).To(ContainSubstring("[Brendan]: Check this photo"))
				Expect(capturedReq.Prompt[1].Image).NotTo(BeNil())
				Expect(capturedReq.Prompt[1].Image.MimeType).To(Equal("image/png"))
				Expect(capturedReq.Prompt[1].Image.Data).To(Equal("aGVsbG8="))
			})

			It("should suppress startup and pi-acp extension notifications", func() {
				Expect(rec.Body.String()).NotTo(ContainSubstring("A2A adaptor initialized"))
				Expect(rec.Body.String()).NotTo(ContainSubstring("Extension toast should never appear"))
			})

			It("should emit AG-UI reasoning events with role reasoning", func() {
				var foundStart, foundContent, foundEnd bool
				for _, evt := range events {
					switch evt.Type {
					case agui.EventTypeReasoningMessageStart:
						Expect(evt.StringField("role")).To(Equal(agui.RoleReasoning))
						foundStart = true
					case agui.EventTypeReasoningMessageContent:
						Expect(evt.StringField("delta")).To(Equal("Checking wiki page"))
						foundContent = true
					case agui.EventTypeReasoningEnd:
						foundEnd = true
					default:
						// other event types checked in separate specs
					}
				}
				Expect(foundStart).To(BeTrue())
				Expect(foundContent).To(BeTrue())
				Expect(foundEnd).To(BeTrue())
			})

			It("should emit tool call events with timestamp and result", func() {
				var foundStart, foundArgs, foundEnd, foundResult bool
				for _, evt := range events {
					switch evt.Type {
					case agui.EventTypeToolCallStart:
						Expect(evt.StringField("toolCallId")).To(Equal("tc-1"))
						Expect(evt.Int64Field("timestamp")).To(BeNumerically(">", 0))
						foundStart = true
					case agui.EventTypeToolCallArgs:
						Expect(evt.StringField("delta")).To(ContainSubstring(`"page":"home"`))
						foundArgs = true
					case agui.EventTypeToolCallEnd:
						foundEnd = true
					case agui.EventTypeToolCallResult:
						Expect(evt.StringField("content")).To(ContainSubstring(`"ok":true`))
						foundResult = true
					default:
						// other event types checked in separate specs
					}
				}
				Expect(foundStart).To(BeTrue())
				Expect(foundArgs).To(BeTrue())
				Expect(foundEnd).To(BeTrue())
				Expect(foundResult).To(BeTrue())
			})

			It("should emit PLAN activity snapshot, assistant text, and RUN_FINISHED success", func() {
				var foundPlan, foundText, foundFinished bool
				for _, evt := range events {
					switch evt.Type {
					case agui.EventTypeActivitySnapshot:
						if evt.StringField("activityType") == adapterActivityTypePlan {
							foundPlan = true
						}
					case agui.EventTypeTextMessageContent:
						if evt.StringField("delta") == "All set!" {
							foundText = true
						}
					case agui.EventTypeRunFinished:
						Expect(evt.StringField("status")).To(Equal(agui.RunStatusSuccess))
						foundFinished = true
					default:
						// other event types checked in separate specs
					}
				}
				Expect(foundPlan).To(BeTrue())
				Expect(foundText).To(BeTrue())
				Expect(foundFinished).To(BeTrue())
			})
		})
	})

	Describe("Interrupt and resume across HTTP requests", func() {
		When("an ACP agent calls RequestPermission and a second POST resumes with approval", func() {
			var (
				adapter          *acpAguiAdapter
				srv              *httptest.Server
				firstEvents      []agui.RawEvent
				secondEvents     []agui.RawEvent
				duplicateCode    int
				selectedOptionID acp.PermissionOptionId
			)

			BeforeEach(func() {
				starter := &fakeAdapterSessionStarter{
					promptFn: func(ctx context.Context, req acp.PromptRequest, client acp.Client) (acp.PromptResponse, error) {
						permResp, permErr := client.RequestPermission(ctx, acp.RequestPermissionRequest{
							SessionId: req.SessionId,
							ToolCall:  acp.ToolCallUpdate{ToolCallId: "tc-perm", Title: acp.PatchSet("Run shell command")},
							Options: []acp.PermissionOption{
								{OptionId: "allow-once", Name: "Allow once", Kind: acp.PermissionOptionKindAllowOnce},
								{OptionId: "reject-once", Name: "Deny", Kind: acp.PermissionOptionKindRejectOnce},
							},
						})
						if permErr != nil {
							return acp.PromptResponse{}, permErr
						}
						if permResp.Outcome.Selected != nil {
							selectedOptionID = permResp.Outcome.Selected.OptionId
						}
						Expect(client.SessionUpdate(ctx, acp.SessionNotification{
							SessionId: req.SessionId,
							Update:    acp.UpdateAgentMessageText("Approved and executed"),
						})).To(Succeed())
						return acp.PromptResponse{}, nil
					},
				}
				var err error
				adapter, err = newACPAguiAdapter(starter, 5, time.Minute, 5*time.Second, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				srv = httptest.NewServer(adapter.Handler())
				DeferCleanup(srv.Close)

				// Request 1: triggers RequestPermission -> RUN_FINISHED(interrupt)
				resp1, err1 := http.Post(
					srv.URL+"/run",
					"application/json",
					strings.NewReader(`{"threadId":"perm-page","runId":"r-1","messages":[{"id":"u1","role":"user","content":"do it"}]}`),
				)
				Expect(err1).NotTo(HaveOccurred())
				body1, readErr1 := io.ReadAll(resp1.Body)
				_ = resp1.Body.Close()
				Expect(readErr1).NotTo(HaveOccurred())
				firstEvents = parseAdapterSSE(string(body1))

				var interruptID string
				for _, evt := range firstEvents {
					if evt.Type == agui.EventTypeRunFinished && evt.StringField("status") == agui.RunStatusInterrupt {
						var interrupts []agui.Interrupt
						Expect(json.Unmarshal(evt.Fields["interrupts"], &interrupts)).To(Succeed())
						Expect(interrupts).To(HaveLen(1))
						interruptID = interrupts[0].ID
					}
				}
				Expect(interruptID).NotTo(BeEmpty())

				// Request 2: resumes with approval
				resumeBody, mErr := json.Marshal(agui.RunAgentInput{
					ThreadID: "perm-page",
					RunID:    "r-2",
					Resume: []agui.ResumeEntry{
						{InterruptID: interruptID, Response: "approved"},
					},
				})
				Expect(mErr).NotTo(HaveOccurred())

				resp2, err2 := http.Post(srv.URL+"/run", "application/json", bytes.NewReader(resumeBody))
				Expect(err2).NotTo(HaveOccurred())
				body2, readErr2 := io.ReadAll(resp2.Body)
				_ = resp2.Body.Close()
				Expect(readErr2).NotTo(HaveOccurred())
				secondEvents = parseAdapterSSE(string(body2))

				// Duplicate resume must be rejected with 409 Conflict (first-answer-wins).
				dupResp, dupErr := http.Post(srv.URL+"/run", "application/json", bytes.NewReader(resumeBody))
				Expect(dupErr).NotTo(HaveOccurred())
				duplicateCode = dupResp.StatusCode
				_ = dupResp.Body.Close()
			})

			It("should select the allow-once ACP option on approval", func() {
				Expect(selectedOptionID).To(Equal(acp.PermissionOptionId("allow-once")))
			})

			It("should stream resumed assistant text and RUN_FINISHED success on the second request", func() {
				var foundText, foundSuccess bool
				for _, evt := range secondEvents {
					if evt.Type == agui.EventTypeTextMessageContent && evt.StringField("delta") == "Approved and executed" {
						foundText = true
					}
					if evt.Type == agui.EventTypeRunFinished && evt.StringField("status") == agui.RunStatusSuccess {
						foundSuccess = true
					}
				}
				Expect(foundText).To(BeTrue())
				Expect(foundSuccess).To(BeTrue())
			})

			It("should reject duplicate resume attempts with 409 Conflict", func() {
				Expect(duplicateCode).To(Equal(http.StatusConflict))
			})
		})
	})

	Describe("Session reuse, eviction, and agent error handling", func() {
		When("sending two turns on the same threadId", func() {
			var starter *fakeAdapterSessionStarter

			BeforeEach(func() {
				starter = &fakeAdapterSessionStarter{
					promptFn: func(ctx context.Context, req acp.PromptRequest, client acp.Client) (acp.PromptResponse, error) {
						Expect(client.SessionUpdate(ctx, acp.SessionNotification{
							SessionId: req.SessionId,
							Update:    acp.UpdateAgentMessageText("ok"),
						})).To(Succeed())
						return acp.PromptResponse{}, nil
					},
				}
				adapter, err := newACPAguiAdapter(starter, 2, time.Minute, time.Minute, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				for _, runID := range []string{"r1", "r2"} {
					rec := httptest.NewRecorder()
					req := httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"same","runId":"`+runID+`","messages":[{"id":"u","role":"user","content":"hi"}]}`))
					adapter.Handler().ServeHTTP(rec, req)
					Expect(rec.Code).To(Equal(http.StatusOK))
				}
			})

			It("should reuse the existing persistent ACP session", func() {
				Expect(starter.startCount).To(Equal(1))
			})
		})

		When("maxSessions is exceeded by a new thread while older sessions are idle", func() {
			var starter *fakeAdapterSessionStarter

			BeforeEach(func() {
				starter = &fakeAdapterSessionStarter{}
				adapter, err := newACPAguiAdapter(starter, 1, time.Minute, time.Minute, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				rec1 := httptest.NewRecorder()
				req1 := httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"t1","messages":[{"id":"u1","role":"user","content":"hi"}]}`))
				adapter.Handler().ServeHTTP(rec1, req1)
				Expect(rec1.Code).To(Equal(http.StatusOK))

				rec2 := httptest.NewRecorder()
				req2 := httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"t2","messages":[{"id":"u2","role":"user","content":"hi"}]}`))
				adapter.Handler().ServeHTTP(rec2, req2)
				Expect(rec2.Code).To(Equal(http.StatusOK))
			})

			It("should evict and cancel the oldest idle session", func() {
				Expect(starter.cancelledCnt.Load()).To(Equal(int32(1)))
			})
		})

		When("the ACP prompt returns an error", func() {
			var events []agui.RawEvent

			BeforeEach(func() {
				starter := &fakeAdapterSessionStarter{
					promptFn: func(_ context.Context, _ acp.PromptRequest, _ acp.Client) (acp.PromptResponse, error) {
						return acp.PromptResponse{}, errors.New("upstream model failed")
					},
				}
				adapter, err := newACPAguiAdapter(starter, 2, time.Minute, time.Minute, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"err-page","messages":[{"id":"u1","role":"user","content":"hi"}]}`))
				adapter.Handler().ServeHTTP(rec, req)
				events = parseAdapterSSE(rec.Body.String())
			})

			It("should emit RUN_ERROR with the error message", func() {
				var foundErr bool
				for _, evt := range events {
					if evt.Type == agui.EventTypeRunError {
						Expect(evt.StringField("message")).To(Equal("upstream model failed"))
						foundErr = true
					}
				}
				Expect(foundErr).To(BeTrue())
			})
		})

		When("an interrupt is never resumed before permissionTimeout expires", func() {
			var (
				promptReturned atomic.Bool
				permCancelled  atomic.Bool
			)

			BeforeEach(func() {
				starter := &fakeAdapterSessionStarter{
					promptFn: func(ctx context.Context, req acp.PromptRequest, client acp.Client) (acp.PromptResponse, error) {
						defer promptReturned.Store(true)
						permResp, _ := client.RequestPermission(ctx, acp.RequestPermissionRequest{
							SessionId: req.SessionId,
							ToolCall:  acp.ToolCallUpdate{ToolCallId: "tc-timeout", Title: acp.PatchSet("Confirm")},
							Options: []acp.PermissionOption{
								{OptionId: "allow", Name: "Allow", Kind: acp.PermissionOptionKindAllowOnce},
							},
						})
						if permResp.Outcome.Cancelled != nil {
							permCancelled.Store(true)
						}
						return acp.PromptResponse{}, ctx.Err()
					},
				}
				adapter, err := newACPAguiAdapter(starter, 2, time.Minute, 80*time.Millisecond, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				srv := httptest.NewServer(adapter.Handler())
				DeferCleanup(srv.Close)

				resp, reqErr := http.Post(
					srv.URL+"/run",
					"application/json",
					strings.NewReader(`{"threadId":"timeout-page","messages":[{"id":"u1","role":"user","content":"go"}]}`),
				)
				Expect(reqErr).NotTo(HaveOccurred())
				_, _ = io.ReadAll(resp.Body)
				_ = resp.Body.Close()

				Eventually(promptReturned.Load, 2*time.Second, 10*time.Millisecond).Should(BeTrue())
			})

			It("should cancel the suspended permission callback and release the goroutine", func() {
				Expect(permCancelled.Load()).To(BeTrue())
			})
		})

		When("the HTTP client disconnects mid-prompt", func() {
			var promptCancelled atomic.Bool

			BeforeEach(func() {
				startedCh := make(chan struct{})
				starter := &fakeAdapterSessionStarter{
					promptFn: func(ctx context.Context, _ acp.PromptRequest, _ acp.Client) (acp.PromptResponse, error) {
						close(startedCh)
						<-ctx.Done()
						promptCancelled.Store(true)
						return acp.PromptResponse{}, ctx.Err()
					},
				}
				adapter, err := newACPAguiAdapter(starter, 2, time.Minute, time.Minute, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				srv := httptest.NewServer(adapter.Handler())
				DeferCleanup(srv.Close)

				reqCtx, cancel := context.WithCancel(context.Background())
				req, reqErr := http.NewRequestWithContext(
					reqCtx,
					http.MethodPost,
					srv.URL+"/run",
					strings.NewReader(`{"threadId":"cancel-page","messages":[{"id":"u1","role":"user","content":"go"}]}`),
				)
				Expect(reqErr).NotTo(HaveOccurred())

				go func() {
					<-startedCh
					cancel()
				}()

				resp, doErr := http.DefaultClient.Do(req)
				if doErr == nil && resp != nil {
					_, _ = io.ReadAll(resp.Body)
					_ = resp.Body.Close()
				}
				Eventually(promptCancelled.Load, 2*time.Second, 10*time.Millisecond).Should(BeTrue())
			})

			It("should cancel the ACP prompt context", func() {
				Expect(promptCancelled.Load()).To(BeTrue())
			})
		})

		When("calling health, reaper, invalid inputs, unsupported client methods, permission resolution, and CLI builder", func() {
			It("should serve healthz 200, reject POST with 405, and return 503 when healthCheck fails", func() {
				adapter, err := newACPAguiAdapter(&fakeAdapterSessionStarter{}, 0, 0, 0, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				recOK := httptest.NewRecorder()
				adapter.Handler().ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/healthz", nil))
				Expect(recOK.Code).To(Equal(http.StatusOK))

				recMethod := httptest.NewRecorder()
				adapter.Handler().ServeHTTP(recMethod, httptest.NewRequest(http.MethodPost, "/healthz", nil))
				Expect(recMethod.Code).To(Equal(http.StatusMethodNotAllowed))

				adapter.healthCheck = func() error { return errors.New("binary missing") }
				recErr := httptest.NewRecorder()
				adapter.Handler().ServeHTTP(recErr, httptest.NewRequest(http.MethodGet, "/readyz", nil))
				Expect(recErr.Code).To(Equal(http.StatusServiceUnavailable))
				Expect(recErr.Body.String()).To(ContainSubstring("binary missing"))
			})

			It("should reject nil starter, bad JSON, missing threadId, missing user message, and saturated sessions", func() {
				_, nilErr := newACPAguiAdapter(nil, 1, time.Minute, time.Minute, "")
				Expect(nilErr).To(MatchError(ContainSubstring("starter cannot be nil")))

				blockCh := make(chan struct{})
				startedCh := make(chan struct{})
				starter := &fakeAdapterSessionStarter{
					promptFn: func(ctx context.Context, _ acp.PromptRequest, _ acp.Client) (acp.PromptResponse, error) {
						select {
						case <-startedCh:
						default:
							close(startedCh)
						}
						select {
						case <-blockCh:
						case <-ctx.Done():
						}
						return acp.PromptResponse{}, nil
					},
				}
				adapter, err := newACPAguiAdapter(starter, 1, time.Minute, time.Minute, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				for _, body := range []string{`{bad`, `{}`, `{"threadId":"p1","messages":[{"role":"assistant","content":"hi"}]}`} {
					rec := httptest.NewRecorder()
					adapter.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(body)))
					Expect(rec.Code).To(Equal(http.StatusBadRequest))
				}

				// Occupy the single session slot with an active run, then verify 409 (same thread) and 503 (new thread).
				srv := httptest.NewServer(adapter.Handler())
				doneFirst := make(chan struct{})
				DeferCleanup(func() {
					close(blockCh)
					<-doneFirst
					srv.Close()
				})
				go func() {
					defer close(doneFirst)
					resp, postErr := http.Post(srv.URL+"/run", "application/json", strings.NewReader(`{"threadId":"busy","messages":[{"role":"user","content":"work"}]}`))
					if postErr == nil && resp != nil {
						_, _ = io.ReadAll(resp.Body)
						_ = resp.Body.Close()
					}
				}()
				Eventually(startedCh, 2*time.Second).Should(BeClosed())

				recConflict := httptest.NewRecorder()
				adapter.Handler().ServeHTTP(recConflict, httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"busy","messages":[{"role":"user","content":"again"}]}`)))
				Expect(recConflict.Code).To(Equal(http.StatusConflict))

				recFull := httptest.NewRecorder()
				adapter.Handler().ServeHTTP(recFull, httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"other","messages":[{"role":"user","content":"hi"}]}`)))
				Expect(recFull.Code).To(Equal(http.StatusServiceUnavailable))
			})

			It("should reap idle sessions past idleTimeout and stop the reaper on Close", func() {
				starter := &fakeAdapterSessionStarter{}
				adapter, err := newACPAguiAdapter(starter, 2, 50*time.Millisecond, time.Minute, "")
				Expect(err).NotTo(HaveOccurred())

				rec := httptest.NewRecorder()
				adapter.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"reap-me","messages":[{"role":"user","content":"hi"}]}`)))
				Expect(rec.Code).To(Equal(http.StatusOK))

				adapter.reapIdleSessions(time.Now().Add(time.Second))
				Expect(starter.cancelledCnt.Load()).To(Equal(int32(1)))

				adapter.StartReaper(10 * time.Millisecond)
				time.Sleep(25 * time.Millisecond)
				adapter.Close()
			})

			It("should resolve bool, string, map, and nil ACP permission responses cleanly", func() {
				opts := []acp.PermissionOption{
					{OptionId: "allow-once", Name: "Allow Once", Kind: acp.PermissionOptionKindAllowOnce},
					{OptionId: "reject-once", Name: "Reject Once", Kind: acp.PermissionOptionKindRejectOnce},
				}

				Expect(resolveACPPermissionResponse(true, opts).Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("allow-once")))
				Expect(resolveACPPermissionResponse(false, opts).Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("reject-once")))
				Expect(resolveACPPermissionResponse("allow-once", opts).Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("allow-once")))
				Expect(resolveACPPermissionResponse("approve", opts).Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("allow-once")))
				Expect(resolveACPPermissionResponse("deny", opts).Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("reject-once")))
				Expect(resolveACPPermissionResponse("unknown", opts).Outcome.Cancelled).NotTo(BeNil())
				Expect(resolveACPPermissionResponse(map[string]any{"optionId": "reject-once"}, opts).Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("reject-once")))
				Expect(resolveACPPermissionResponse(map[string]any{"approved": true}, opts).Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("allow-once")))
				Expect(resolveACPPermissionResponse(map[string]any{}, opts).Outcome.Cancelled).NotTo(BeNil())
				Expect(resolveACPPermissionResponse(nil, opts).Outcome.Cancelled).NotTo(BeNil())
				Expect(selectAllowOption(nil).Outcome.Cancelled).NotTo(BeNil())
				Expect(selectRejectOption(nil).Outcome.Cancelled).NotTo(BeNil())
				fallbackOnly := []acp.PermissionOption{{OptionId: "custom-opt", Name: "Custom"}}
				Expect(selectAllowOption(fallbackOnly).Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("custom-opt")))
			})

			It("should return not-supported errors for disabled ACP filesystem, terminal, and elicitation client stubs", func() {
				client := newAdapterACPClient("t1", 0)
				ctx := context.Background()
				_, err := client.ReadTextFile(ctx, acp.ReadTextFileRequest{})
				Expect(err).To(MatchError(ContainSubstring("not supported")))
				_, err = client.WriteTextFile(ctx, acp.WriteTextFileRequest{})
				Expect(err).To(MatchError(ContainSubstring("not supported")))
				_, err = client.CreateTerminal(ctx, acp.CreateTerminalRequest{})
				Expect(err).To(MatchError(ContainSubstring("not supported")))
				_, err = client.KillTerminal(ctx, acp.KillTerminalRequest{})
				Expect(err).To(MatchError(ContainSubstring("not supported")))
				_, err = client.TerminalOutput(ctx, acp.TerminalOutputRequest{})
				Expect(err).To(MatchError(ContainSubstring("not supported")))
				_, err = client.ReleaseTerminal(ctx, acp.ReleaseTerminalRequest{})
				Expect(err).To(MatchError(ContainSubstring("not supported")))
				_, err = client.WaitForTerminalExit(ctx, acp.WaitForTerminalExitRequest{})
				Expect(err).To(MatchError(ContainSubstring("not supported")))
				elicResp, err := client.CreateElicitation(ctx, acp.CreateElicitationRequest{})
				Expect(err).NotTo(HaveOccurred())
				Expect(elicResp.Cancel).NotTo(BeNil())
				Expect(client.CompleteElicitation(ctx, acp.CompleteElicitationNotification{})).To(Succeed())
			})

			It("should construct process commands with and without systemd-run and expose acp-adapter CLI flags", func() {
				plainStarter := &processACPSessionStarter{agentPath: "/usr/local/bin/pi-acp", useSystemd: false}
				plainCmd := plainStarter.buildCmd(context.Background(), "home")
				Expect(plainCmd.Path).To(Equal("/usr/local/bin/pi-acp"))

				systemdStarter := &processACPSessionStarter{agentPath: "/usr/local/bin/pi-acp", useSystemd: true}
				systemdCmd := systemdStarter.buildCmd(context.Background(), "home")
				Expect(systemdCmd.Path).To(Equal(systemdRunPath))
				Expect(systemdCmd.Args).To(ContainElement("/usr/local/bin/pi-acp"))

				cliCmd := buildACPAdapterCommand(cli.StringFlag{Name: "url"})
				Expect(cliCmd.Name).To(Equal("acp-adapter"))
				Expect(cliCmd.Flags).NotTo(BeEmpty())

				app := cli.NewApp()
				app.Commands = []cli.Command{cliCmd}
				Expect(app.Run([]string{"wiki-cli", "acp-adapter"})).To(MatchError(ContainSubstring("--agent-path is required")))
				Expect(app.Run([]string{"wiki-cli", "acp-adapter", "--agent-path", "/bin/true", "--tls-cert", "/tmp/only-cert"})).To(MatchError(ContainSubstring("--tls-cert and --tls-key")))
				Expect(app.Run([]string{"wiki-cli", "acp-adapter", "--agent-path", "/bin/true", "--listen", "127.0.0.1:99999", "--attach-wiki-mcp", "--url", "http://127.0.0.1:8050", "--token-env", "NONEXISTENT_ADAPTER_TOK"})).To(MatchError(ContainSubstring("invalid port")))

				// Exercise processACPSessionStarter.Start failure paths (missing binary and immediate EOF on Initialize).
				missingStarter := &processACPSessionStarter{agentPath: "/nonexistent-acp-adapter-binary"}
				_, _, _, startErr := missingStarter.Start(context.Background(), "t-miss", newAdapterACPClient("t-miss", time.Second), nil)
				Expect(startErr).To(MatchError(ContainSubstring("start agent")))

				truePath, lookErr := exec.LookPath("true")
				Expect(lookErr).NotTo(HaveOccurred())
				eofStarter := &processACPSessionStarter{agentPath: truePath}
				exited := make(chan struct{})
				_, _, _, initErr := eofStarter.Start(context.Background(), "t-eof", newAdapterACPClient("t-eof", time.Second), func() { close(exited) })
				Expect(initErr).To(MatchError(ContainSubstring("ACP initialize")))
				Eventually(exited, 2*time.Second).Should(BeClosed())

				// Exercise starter failure -> 502 Bad Gateway and unknown resume -> 404 Not Found.
				errAdapter, err := newACPAguiAdapter(&processACPSessionStarter{agentPath: "/nonexistent-acp-adapter-binary"}, 2, time.Minute, time.Minute, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(errAdapter.Close)

				rec502 := httptest.NewRecorder()
				errAdapter.Handler().ServeHTTP(rec502, httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"fail-start","messages":[{"role":"user","content":"hi"}]}`)))
				Expect(rec502.Code).To(Equal(http.StatusBadGateway))

				rec404 := httptest.NewRecorder()
				errAdapter.Handler().ServeHTTP(rec404, httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(`{"threadId":"missing-thread","resume":[{"interruptId":"unknown","response":true}]}`)))
				Expect(rec404.Code).To(Equal(http.StatusNotFound))
			})

			It("should handle headless permission allowlist, ephemeral session eviction, and internal loopback server", func() {
				var approvedResp, deniedResp acp.RequestPermissionResponse
				starter := &fakeAdapterSessionStarter{
					promptFn: func(ctx context.Context, req acp.PromptRequest, client acp.Client) (acp.PromptResponse, error) {
						var err error
						approvedResp, err = client.RequestPermission(ctx, acp.RequestPermissionRequest{
							SessionId: req.SessionId,
							ToolCall:  acp.ToolCallUpdate{ToolCallId: "tc-1", Title: acp.PatchSet("Bash(mkdir:/tmp/menu)")},
							Options: []acp.PermissionOption{
								{OptionId: "allow-once", Name: "Allow once", Kind: acp.PermissionOptionKindAllowOnce},
								{OptionId: "reject-once", Name: "Reject", Kind: acp.PermissionOptionKindRejectOnce},
							},
						})
						Expect(err).NotTo(HaveOccurred())

						deniedResp, err = client.RequestPermission(ctx, acp.RequestPermissionRequest{
							SessionId: req.SessionId,
							ToolCall:  acp.ToolCallUpdate{ToolCallId: "tc-2", Title: acp.PatchSet("Bash(rm:-rf /)")},
							Options: []acp.PermissionOption{
								{OptionId: "allow-once", Name: "Allow once", Kind: acp.PermissionOptionKindAllowOnce},
							},
						})
						Expect(err).NotTo(HaveOccurred())

						_ = client.SessionUpdate(ctx, acp.SessionNotification{
							Update: acp.SessionUpdate{
								AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
									Content: acp.ContentBlock{Text: &acp.ContentBlockText{Text: "scheduled done", Type: "text"}},
								},
							},
						})
						return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
					},
				}

				adapter, err := newACPAguiAdapter(starter, 4, time.Minute, time.Minute, "")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(adapter.Close)

				baseURL, stopLoopback, err := startLoopbackAdapterServer(adapter.Handler())
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(stopLoopback)

				body := `{"threadId":"scheduled-p-s1","messages":[{"role":"user","content":"run cron"}],"forwardedProps":{"headless":true,"ephemeral":true,"allowedTools":["Bash(mkdir:*)"]}}`
				req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, baseURL+"/run", strings.NewReader(body))
				Expect(err).NotTo(HaveOccurred())
				resp, err := http.DefaultClient.Do(req)
				Expect(err).NotTo(HaveOccurred())
				defer func() { _ = resp.Body.Close() }()
				Expect(resp.StatusCode).To(Equal(http.StatusOK))

				rawBody, err := io.ReadAll(resp.Body)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(rawBody)).To(ContainSubstring("scheduled done"))
				Expect(approvedResp.Outcome.Selected).NotTo(BeNil())
				Expect(approvedResp.Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("allow-once")))
				Expect(deniedResp.Outcome.Cancelled).NotTo(BeNil())

				// Ephemeral run should have evicted its session right after completion.
				adapter.mu.Lock()
				_, stillPresent := adapter.sessions["scheduled-p-s1"]
				adapter.mu.Unlock()
				Expect(stillPresent).To(BeFalse())

				// Verify wildcardMatch edge cases directly.
				Expect(wildcardMatch("exact", "exact")).To(BeTrue())
				Expect(wildcardMatch("exact", "other")).To(BeFalse())
				Expect(wildcardMatch("*suffix", "prefix-suffix")).To(BeTrue())
				Expect(wildcardMatch("prefix*", "prefix-suffix")).To(BeTrue())
				Expect(wildcardMatch("a*b*c", "axxbxxc")).To(BeTrue())
				Expect(wildcardMatch("a*b*c", "axxx")).To(BeFalse())
				Expect(wildcardMatch("prefix*", "nope")).To(BeFalse())
			})

			When("an ephemeral run's HTTP request is cancelled while the ACP prompt ignores promptCtx cancel", func() {
				var (
					handlerDone  chan struct{}
					stillPresent bool
					sessionDone  <-chan struct{}
				)

				BeforeEach(func() {
					promptStarted := make(chan struct{})
					releasePrompt := make(chan struct{})
					starter := &fakeAdapterSessionStarter{
						promptFn: func(_ context.Context, _ acp.PromptRequest, _ acp.Client) (acp.PromptResponse, error) {
							close(promptStarted)
							// Deliberately ignore promptCtx to simulate a wedged ACP subprocess.
							<-releasePrompt
							return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, context.Canceled
						},
					}
					DeferCleanup(func() { close(releasePrompt) })

					adapter, err := newACPAguiAdapter(starter, 4, time.Minute, time.Minute, "")
					Expect(err).NotTo(HaveOccurred())
					DeferCleanup(adapter.Close)

					reqCtx, cancelReq := context.WithCancel(context.Background())
					body := `{"threadId":"scheduled-stuck-s1","messages":[{"role":"user","content":"run"}],"forwardedProps":{"headless":true,"ephemeral":true}}`
					req := httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(body)).WithContext(reqCtx)
					rec := httptest.NewRecorder()

					handlerDone = make(chan struct{})
					go func() {
						defer close(handlerDone)
						adapter.Handler().ServeHTTP(rec, req)
					}()

					<-promptStarted
					adapter.mu.Lock()
					if sess := adapter.sessions["scheduled-stuck-s1"]; sess != nil {
						sessionDone = sess.done
					}
					adapter.mu.Unlock()

					cancelReq()
					Eventually(handlerDone, 3*time.Second).Should(BeClosed())

					adapter.mu.Lock()
					_, stillPresent = adapter.sessions["scheduled-stuck-s1"]
					adapter.mu.Unlock()
				})

				It("should evict and shut down the ephemeral session without hanging", func() {
					Expect(stillPresent).To(BeFalse())
					Expect(sessionDone).To(BeClosed())
				})
			})
		})
	})
})
