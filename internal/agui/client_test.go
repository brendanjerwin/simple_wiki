//revive:disable:dot-imports
package agui_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	internalagui "github.com/brendanjerwin/simple_wiki/internal/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
)

var _ = Describe("RetrySchedule", func() {
	Describe("when transient failures precede success", func() {
		var (
			attempts int
			sleeps   []time.Duration
			err      error
		)

		BeforeEach(func() {
			attempts = 0
			sleeps = nil
			sched := internalagui.RetrySchedule{
				AttemptTimeout:  time.Second,
				OverallDeadline: 5 * time.Second,
				BaseBackoff:     100 * time.Millisecond,
				MaxBackoff:      150 * time.Millisecond,
				MaxAttempts:     3,
				JitterFn:        func() float64 { return 0.5 }, // multiplier = 0.75
				SleepFn: func(_ context.Context, d time.Duration) error {
					sleeps = append(sleeps, d)
					return nil
				},
			}
			err = sched.Run(context.Background(), func(e error) bool { return e != nil }, func(_ context.Context) error {
				attempts++
				if attempts < 3 {
					return errors.New("transient failure")
				}
				return nil
			})
		})

		It("should succeed on the third attempt", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(attempts).To(Equal(3))
		})

		It("should apply jittered exponential backoff capped at MaxBackoff", func() {
			Expect(sleeps).To(Equal([]time.Duration{
				75 * time.Millisecond,     // 100ms * 0.75
				112500 * time.Microsecond, // capped at 150ms * 0.75
			}))
		})
	})

	Describe("when error is non-retryable", func() {
		var (
			attempts int
			err      error
		)

		BeforeEach(func() {
			attempts = 0
			sched := internalagui.RetrySchedule{
				AttemptTimeout:  time.Second,
				OverallDeadline: 5 * time.Second,
				BaseBackoff:     10 * time.Millisecond,
				MaxAttempts:     3,
				SleepFn:         func(_ context.Context, _ time.Duration) error { return nil },
			}
			err = sched.Run(context.Background(), func(_ error) bool { return false }, func(_ context.Context) error {
				attempts++
				return errors.New("permanent bad request")
			})
		})

		It("should fail immediately without retrying", func() {
			Expect(err).To(MatchError("permanent bad request"))
			Expect(attempts).To(Equal(1))
		})
	})

	Describe("when an attempt exceeds AttemptTimeout", func() {
		var err error

		BeforeEach(func() {
			sched := internalagui.RetrySchedule{
				AttemptTimeout:  25 * time.Millisecond,
				OverallDeadline: time.Second,
				MaxAttempts:     1,
			}
			err = sched.Run(context.Background(), nil, func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			})
		})

		It("should return context.DeadlineExceeded", func() {
			Expect(err).To(MatchError(context.DeadlineExceeded))
		})
	})
})

var _ = Describe("OutboundClient", func() {
	Describe("Run", func() {
		When("streaming a successful run with reasoning, tool calls, and text", func() {
			var (
				srv      *httptest.Server
				gotAuth  string
				gotInput agui.RunAgentInput
				events   []agui.RawEvent
				outcome  *internalagui.RunOutcome
				runErr   error
			)

			BeforeEach(func() {
				events = nil
				srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotAuth = r.Header.Get("Authorization")
					_ = json.NewDecoder(r.Body).Decode(&gotInput)
					agui.WriteSSEHeaders(w)
					sse, err := agui.NewSSEWriter(w)
					Expect(err).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.RunStartedEvent{Type: agui.EventTypeRunStarted, ThreadID: "home", RunID: "r1"})).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.ReasoningStartEvent{Type: agui.EventTypeReasoningStart, MessageID: "m1"})).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.ReasoningMessageStartEvent{Type: agui.EventTypeReasoningMessageStart, MessageID: "m1", Role: agui.RoleReasoning})).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.ReasoningMessageContentEvent{Type: agui.EventTypeReasoningMessageContent, MessageID: "m1", Delta: "thinking"})).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.TextMessageStartEvent{Type: agui.EventTypeTextMessageStart, MessageID: "m1", Role: agui.RoleAssistant})).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.TextMessageContentEvent{Type: agui.EventTypeTextMessageContent, MessageID: "m1", Delta: "hello"})).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.TextMessageEndEvent{Type: agui.EventTypeTextMessageEnd, MessageID: "m1"})).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.RunFinishedEvent{Type: agui.EventTypeRunFinished, ThreadID: "home", RunID: "r1", Status: agui.RunStatusSuccess})).NotTo(HaveOccurred())
				}))
				DeferCleanup(srv.Close)

				client := internalagui.NewOutboundClient(srv.Client())
				outcome, runErr = client.Run(context.Background(), srv.URL+"/run", "secret-tok", agui.RunAgentInput{
					ThreadID: "home",
					RunID:    "r1",
					Messages: []agui.Message{{ID: "u1", Role: agui.RoleUser, Content: "hi"}},
				}, func(evt agui.RawEvent) error {
					events = append(events, evt)
					return nil
				})
			})

			It("should send the bearer token and RunAgentInput payload", func() {
				Expect(gotAuth).To(Equal("Bearer secret-tok"))
				Expect(gotInput.ThreadID).To(Equal("home"))
			})

			It("should return success and deliver all SSE events", func() {
				Expect(runErr).NotTo(HaveOccurred())
				Expect(outcome).NotTo(BeNil())
				Expect(outcome.Status).To(Equal(agui.RunStatusSuccess))
				Expect(events).To(HaveLen(8))
			})
		})

		When("the endpoint returns transient 503 before succeeding", func() {
			var (
				hits    atomic.Int32
				outcome *internalagui.RunOutcome
				runErr  error
			)

			BeforeEach(func() {
				hits.Store(0)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					if hits.Add(1) == 1 {
						http.Error(w, "warming up", http.StatusServiceUnavailable)
						return
					}
					agui.WriteSSEHeaders(w)
					sse, err := agui.NewSSEWriter(w)
					Expect(err).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.RunFinishedEvent{Type: agui.EventTypeRunFinished, ThreadID: "home", RunID: "r2", Status: agui.RunStatusSuccess})).NotTo(HaveOccurred())
				}))
				DeferCleanup(srv.Close)

				client := internalagui.NewOutboundClient(srv.Client())
				outcome, runErr = client.Run(context.Background(), srv.URL+"/run", "", agui.RunAgentInput{ThreadID: "home", RunID: "r2"}, nil)
			})

			It("should retry the pre-stream 503 and succeed", func() {
				Expect(runErr).NotTo(HaveOccurred())
				Expect(hits.Load()).To(Equal(int32(2)))
				Expect(outcome.Status).To(Equal(agui.RunStatusSuccess))
			})
		})

		When("the endpoint returns non-retryable 400", func() {
			var (
				hits   atomic.Int32
				runErr error
			)

			BeforeEach(func() {
				hits.Store(0)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					hits.Add(1)
					http.Error(w, "bad input", http.StatusBadRequest)
				}))
				DeferCleanup(srv.Close)

				client := internalagui.NewOutboundClient(srv.Client())
				_, runErr = client.Run(context.Background(), srv.URL+"/run", "", agui.RunAgentInput{ThreadID: "home"}, nil)
			})

			It("should fail immediately with HTTPStatusError without retrying", func() {
				Expect(hits.Load()).To(Equal(int32(1)))
				var statusErr *internalagui.HTTPStatusError
				Expect(errors.As(runErr, &statusErr)).To(BeTrue())
				Expect(statusErr.StatusCode).To(Equal(http.StatusBadRequest))
				Expect(statusErr.Body).To(Equal("bad input"))
			})
		})

		When("the endpoint emits RUN_FINISHED with interrupt", func() {
			var (
				outcome *internalagui.RunOutcome
				runErr  error
			)

			BeforeEach(func() {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					agui.WriteSSEHeaders(w)
					sse, err := agui.NewSSEWriter(w)
					Expect(err).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.RunFinishedEvent{
						Type:     agui.EventTypeRunFinished,
						ThreadID: "home",
						RunID:    "r-int",
						Status:   agui.RunStatusInterrupt,
						Interrupts: []agui.Interrupt{
							{
								ID:      "int-1",
								Reason:  "Run command",
								Message: "Allow ls?",
								Options: []agui.InterruptOption{{OptionID: "allow", Label: "Allow"}},
							},
						},
					})).NotTo(HaveOccurred())
				}))
				DeferCleanup(srv.Close)

				client := internalagui.NewOutboundClient(srv.Client())
				outcome, runErr = client.Run(context.Background(), srv.URL+"/run", "", agui.RunAgentInput{ThreadID: "home", RunID: "r-int"}, nil)
			})

			It("should parse and return the interrupts", func() {
				Expect(runErr).NotTo(HaveOccurred())
				Expect(outcome.Status).To(Equal(agui.RunStatusInterrupt))
				Expect(outcome.Interrupts).To(HaveLen(1))
				Expect(outcome.Interrupts[0].ID).To(Equal("int-1"))
				Expect(outcome.Interrupts[0].Options).To(HaveLen(1))
			})
		})

		When("the endpoint emits RUN_ERROR", func() {
			var runErr error

			BeforeEach(func() {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					agui.WriteSSEHeaders(w)
					sse, err := agui.NewSSEWriter(w)
					Expect(err).NotTo(HaveOccurred())
					Expect(sse.WriteEvent(agui.RunErrorEvent{
						Type:    agui.EventTypeRunError,
						Code:    "BACKEND_BOOM",
						Message: "model crashed",
					})).NotTo(HaveOccurred())
				}))
				DeferCleanup(srv.Close)

				client := internalagui.NewOutboundClient(srv.Client())
				_, runErr = client.Run(context.Background(), srv.URL+"/run", "", agui.RunAgentInput{ThreadID: "home"}, nil)
			})

			It("should return a typed RunError", func() {
				var typed *internalagui.RunError
				Expect(errors.As(runErr, &typed)).To(BeTrue())
				Expect(typed.Code).To(Equal("BACKEND_BOOM"))
				Expect(typed.Message).To(Equal("model crashed"))
			})
		})

		When("every connect attempt times out before headers arrive while parent context is still alive", func() {
			var (
				hits    atomic.Int32
				release chan struct{}
				runErr  error
			)

			BeforeEach(func() {
				hits.Store(0)
				release = make(chan struct{})
				srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					select {
					case <-r.Context().Done():
					case <-release:
					}
				}))
				DeferCleanup(func() {
					close(release)
					srv.Close()
				})

				client := internalagui.NewOutboundClient(srv.Client()).WithConnectSchedule(internalagui.RetrySchedule{
					AttemptTimeout:  25 * time.Millisecond,
					OverallDeadline: 500 * time.Millisecond,
					BaseBackoff:     5 * time.Millisecond,
					MaxBackoff:      10 * time.Millisecond,
					MaxAttempts:     3,
					JitterFn:        func() float64 { return 0.5 },
				})
				_, runErr = client.Run(context.Background(), srv.URL+"/run", "", agui.RunAgentInput{ThreadID: "home"}, nil)
			})

			It("should retry across all configured attempts", func() {
				Expect(hits.Load()).To(Equal(int32(3)))
			})

			It("should return an error wrapping ErrConnectTimeout", func() {
				Expect(errors.Is(runErr, internalagui.ErrConnectTimeout)).To(BeTrue())
			})
		})
	})

	Describe("CheckHealth", func() {
		When("probing an agent endpoint whose /healthz returns 200 after one transient 503", func() {
			var (
				gotPath atomic.Value
				hits    atomic.Int32
				err     error
			)

			BeforeEach(func() {
				hits.Store(0)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotPath.Store(r.URL.Path)
					if hits.Add(1) == 1 {
						http.Error(w, "starting", http.StatusServiceUnavailable)
						return
					}
					w.WriteHeader(http.StatusOK)
					_, _ = fmt.Fprint(w, `{"status":"ok"}`)
				}))
				DeferCleanup(srv.Close)

				client := internalagui.NewOutboundClient(srv.Client())
				err = client.CheckHealth(context.Background(), srv.URL+"/ag-ui", "tok")
			})

			It("should derive /healthz and succeed on retry", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(gotPath.Load()).To(Equal("/healthz"))
				Expect(hits.Load()).To(Equal(int32(2)))
			})
		})

		When("endpoint URL is invalid or returns 404", func() {
			It("should reject invalid URLs and non-retryable HTTP errors cleanly", func() {
				client := internalagui.NewOutboundClient(nil)
				Expect(client.CheckHealth(context.Background(), "not-a-url", "")).To(MatchError(ContainSubstring("invalid endpoint URL")))

				_, emptyErr := client.Run(context.Background(), "", "", agui.RunAgentInput{ThreadID: "home"}, nil)
				Expect(emptyErr).To(MatchError(ContainSubstring("endpoint is required")))

				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "missing", http.StatusNotFound)
				}))
				DeferCleanup(srv.Close)

				healthClient := internalagui.NewOutboundClient(srv.Client())
				healthErr := healthClient.CheckHealth(context.Background(), srv.URL+"/run", "")
				var statusErr *internalagui.HTTPStatusError
				Expect(errors.As(healthErr, &statusErr)).To(BeTrue())
				Expect(statusErr.StatusCode).To(Equal(http.StatusNotFound))
				Expect(statusErr.Error()).To(ContainSubstring("404"))
			})
		})
	})
})
