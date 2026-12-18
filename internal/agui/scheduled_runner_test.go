//revive:disable:dot-imports
package agui_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	internalagui "github.com/brendanjerwin/simple_wiki/internal/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
	"github.com/brendanjerwin/simple_wiki/server"
)

var _ = Describe("ScheduledTurnRunner", func() {
	It("should return ErrNoScheduledTurnAgent when no direct AG-UI agent is configured", func() {
		runner := internalagui.NewScheduledTurnRunner(server.NewAgentRegistry(), nil, nil)
		_, err := runner.RunScheduledTurn(context.Background(), server.ScheduledTurnInvocation{
			RequestID:  "req-1",
			Page:       "daily",
			ScheduleID: "morning",
			Prompt:     "check lights",
		})
		Expect(err).To(MatchError(server.ErrNoScheduledTurnAgent))
	})

	It("should invoke the page's bound AG-UI agent with headless/ephemeral props and collect final text", func() {
		var capturedInput agui.RunAgentInput
		var capturedAuth string

		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedAuth = r.Header.Get("Authorization")
			Expect(json.NewDecoder(r.Body).Decode(&capturedInput)).To(Succeed())
			agui.WriteSSEHeaders(w)
			sse, err := agui.NewSSEWriter(w)
			Expect(err).NotTo(HaveOccurred())
			_ = sse.WriteEvent(agui.RunStartedEvent{Type: agui.EventTypeRunStarted, ThreadID: capturedInput.ThreadID, RunID: capturedInput.RunID})
			_ = sse.WriteEvent(agui.TextMessageStartEvent{Type: agui.EventTypeTextMessageStart, MessageID: "m1", Role: agui.RoleAssistant})
			_ = sse.WriteEvent(agui.TextMessageContentEvent{Type: agui.EventTypeTextMessageContent, MessageID: "m1", Delta: "All sensors "})
			_ = sse.WriteEvent(agui.TextMessageContentEvent{Type: agui.EventTypeTextMessageContent, MessageID: "m1", Delta: "nominal."})
			_ = sse.WriteEvent(agui.TextMessageEndEvent{Type: agui.EventTypeTextMessageEnd, MessageID: "m1"})
			_ = sse.WriteEvent(agui.RunFinishedEvent{Type: agui.EventTypeRunFinished, ThreadID: capturedInput.ThreadID, RunID: capturedInput.RunID, Status: agui.RunStatusSuccess})
		}))
		DeferCleanup(backend.Close)

		reg := server.NewAgentRegistry()
		reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
			{ID: "remote-agent", Endpoint: backend.URL + "/run", TokenEnv: "TEST_SCHED_TOK", IsDefault: true},
		}, func(key string) string {
			if key == "TEST_SCHED_TOK" {
				return "secret-tok"
			}
			return ""
		})
		binder := &stubPageBinder{}
		binder.Set("home", "remote-agent")

		runner := internalagui.NewScheduledTurnRunner(reg, binder, internalagui.NewOutboundClient(backend.Client()))
		out, err := runner.RunScheduledTurn(context.Background(), server.ScheduledTurnInvocation{
			RequestID:    "req-42",
			Page:         "home",
			ScheduleID:   "heartbeat",
			Prompt:       "Run heartbeat check",
			MaxTurns:     5,
			AllowedTools: []string{"Bash(date:*)"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(capturedAuth).To(Equal("Bearer secret-tok"))
		Expect(capturedInput.ThreadID).To(Equal("scheduled-home-heartbeat"))
		Expect(capturedInput.RunID).To(Equal("req-42"))
		Expect(capturedInput.Messages).To(HaveLen(1))
		Expect(capturedInput.Messages[0].Content).To(ContainSubstring("Run heartbeat check"))
		Expect(capturedInput.ForwardedProps).To(HaveKeyWithValue("headless", true))
		Expect(capturedInput.ForwardedProps).To(HaveKeyWithValue("ephemeral", true))
		Expect(capturedInput.ForwardedProps["allowedTools"]).To(ConsistOf("Bash(date:*)"))

		Expect(out.TerminalStatus).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
		Expect(out.FinalText).To(Equal("All sensors nominal."))
	})

	It("should enforce max_turns on assistant messages and tool calls", func() {
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var in agui.RunAgentInput
			_ = json.NewDecoder(r.Body).Decode(&in)
			agui.WriteSSEHeaders(w)
			sse, _ := agui.NewSSEWriter(w)
			_ = sse.WriteEvent(agui.RunStartedEvent{Type: agui.EventTypeRunStarted, ThreadID: in.ThreadID, RunID: in.RunID})
			_ = sse.WriteEvent(agui.ToolCallStartEvent{Type: agui.EventTypeToolCallStart, ToolCallID: "t1", ToolCallName: "read"})
			_ = sse.WriteEvent(agui.ToolCallStartEvent{Type: agui.EventTypeToolCallStart, ToolCallID: "t2", ToolCallName: "read"})
			<-r.Context().Done()
		}))
		DeferCleanup(backend.Close)

		reg := server.NewAgentRegistry()
		reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
			{ID: server.LocalACPAgentID, Endpoint: backend.URL + "/run", IsDefault: true},
		}, nil)

		runner := internalagui.NewScheduledTurnRunner(reg, nil, internalagui.NewOutboundClient(backend.Client()))
		out, err := runner.RunScheduledTurn(context.Background(), server.ScheduledTurnInvocation{
			RequestID:  "req-cap",
			Page:       "p",
			ScheduleID: "s",
			Prompt:     "loop",
			MaxTurns:   2,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(out.TerminalStatus).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_MAX_TURNS))
		Expect(out.ErrorMessage).To(ContainSubstring("max_turns (2) reached"))
	})

	It("should record ERROR on RUN_ERROR, unexpected interrupt, and HTTP 4xx, and wrap transient 5xx as ErrNoScheduledTurnAgent", func() {
		var mode atomic.Int32
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var in agui.RunAgentInput
			_ = json.NewDecoder(r.Body).Decode(&in)
			switch mode.Load() {
			case 0:
				agui.WriteSSEHeaders(w)
				sse, _ := agui.NewSSEWriter(w)
				_ = sse.WriteEvent(agui.RunErrorEvent{Type: agui.EventTypeRunError, Message: "model quota exceeded", Code: "QUOTA"})
			case 1:
				agui.WriteSSEHeaders(w)
				sse, _ := agui.NewSSEWriter(w)
				_ = sse.WriteEvent(agui.RunFinishedEvent{
					Type:       agui.EventTypeRunFinished,
					ThreadID:   in.ThreadID,
					RunID:      in.RunID,
					Status:     agui.RunStatusInterrupt,
					Interrupts: []agui.Interrupt{{ID: "int-1", Reason: "Bash(rm -rf)"}},
				})
			case 2:
				http.Error(w, "bad request", http.StatusBadRequest)
			case 3:
				http.Error(w, "restarting", http.StatusServiceUnavailable)
			default:
				http.Error(w, "unexpected mode", http.StatusInternalServerError)
			}
		}))
		DeferCleanup(backend.Close)

		reg := server.NewAgentRegistry()
		reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
			{ID: server.LocalACPAgentID, Endpoint: backend.URL + "/run", IsDefault: true},
		}, nil)
		client := internalagui.NewOutboundClient(backend.Client())
		runner := internalagui.NewScheduledTurnRunner(reg, nil, client)

		mode.Store(0)
		out, err := runner.RunScheduledTurn(context.Background(), server.ScheduledTurnInvocation{Page: "p", ScheduleID: "s"})
		Expect(err).NotTo(HaveOccurred())
		Expect(out.TerminalStatus).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
		Expect(out.ErrorMessage).To(ContainSubstring("model quota exceeded"))

		mode.Store(1)
		out, err = runner.RunScheduledTurn(context.Background(), server.ScheduledTurnInvocation{Page: "p", ScheduleID: "s"})
		Expect(err).NotTo(HaveOccurred())
		Expect(out.TerminalStatus).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
		Expect(out.ErrorMessage).To(ContainSubstring("Bash(rm -rf)"))

		mode.Store(2)
		out, err = runner.RunScheduledTurn(context.Background(), server.ScheduledTurnInvocation{Page: "p", ScheduleID: "s"})
		Expect(err).NotTo(HaveOccurred())
		Expect(out.TerminalStatus).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))

		mode.Store(3)
		_, err = runner.RunScheduledTurn(context.Background(), server.ScheduledTurnInvocation{Page: "p", ScheduleID: "s"})
		Expect(err).To(MatchError(ContainSubstring(server.ErrNoScheduledTurnAgent.Error())))
	})

	It("should propagate context cancellation/deadline to the caller", func() {
		release := make(chan struct{})
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			agui.WriteSSEHeaders(w)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		DeferCleanup(backend.Close)
		DeferCleanup(func() { close(release) })

		reg := server.NewAgentRegistry()
		reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
			{ID: server.LocalACPAgentID, Endpoint: backend.URL + "/run", IsDefault: true},
		}, nil)
		runner := internalagui.NewScheduledTurnRunner(reg, nil, internalagui.NewOutboundClient(backend.Client()))

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		_, err := runner.RunScheduledTurn(ctx, server.ScheduledTurnInvocation{Page: "p", ScheduleID: "s"})
		Expect(err).To(MatchError(context.DeadlineExceeded))
	})

	When("opening the AG-UI stream hits ErrConnectTimeout before the schedule hard timeout elapses", func() {
		var (
			release chan struct{}
			runErr  error
		)

		BeforeEach(func() {
			release = make(chan struct{})
			backend := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			DeferCleanup(func() {
				close(release)
				backend.Close()
			})

			reg := server.NewAgentRegistry()
			reg.SetDirectAGUIAgents([]server.AGUIEndpointSpec{
				{ID: server.LocalACPAgentID, Endpoint: backend.URL + "/run", IsDefault: true},
			}, nil)
			client := internalagui.NewOutboundClient(backend.Client()).WithConnectSchedule(internalagui.RetrySchedule{
				AttemptTimeout:  20 * time.Millisecond,
				OverallDeadline: 200 * time.Millisecond,
				BaseBackoff:     5 * time.Millisecond,
				MaxBackoff:      10 * time.Millisecond,
				MaxAttempts:     2,
			})
			runner := internalagui.NewScheduledTurnRunner(reg, nil, client)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			DeferCleanup(cancel)
			_, runErr = runner.RunScheduledTurn(ctx, server.ScheduledTurnInvocation{Page: "p", ScheduleID: "s"})
		})

		It("should wrap the error as ErrNoScheduledTurnAgent for outer job retries", func() {
			Expect(errors.Is(runErr, server.ErrNoScheduledTurnAgent)).To(BeTrue())
		})

		It("should preserve ErrConnectTimeout in the error chain", func() {
			Expect(errors.Is(runErr, internalagui.ErrConnectTimeout)).To(BeTrue())
		})
	})
})
