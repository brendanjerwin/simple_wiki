//revive:disable:dot-imports
package server_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// seedRunningWithAge drives the schedule identified by (page, scheduleID) into
// RUNNING status and backdates its last_run by age to simulate a zombie run.
func seedRunningWithAge(store *server.AgentScheduleStore, pages *fakePageStore, page, scheduleID string, age time.Duration) {
	err := store.TransitionStatus(page, scheduleID, apiv1.ScheduleStatus_SCHEDULE_STATUS_RUNNING, "", 0)
	ExpectWithOffset(1, err).To(Succeed(), fmt.Sprintf("TransitionStatus to RUNNING failed for %s/%s", page, scheduleID))

	_, fm, readErr := pages.ReadFrontMatter(wikipage.PageIdentifier(page))
	ExpectWithOffset(1, readErr).To(Succeed())

	agent, ok := fm["agent"].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue())

	schedulesList, ok := agent["schedules"].([]any)
	ExpectWithOffset(1, ok).To(BeTrue())

	var targetSchedule map[string]any
	for _, item := range schedulesList {
		sc, ok := item.(map[string]any)
		if ok && sc["id"] == scheduleID {
			targetSchedule = sc
			break
		}
	}
	ExpectWithOffset(1, targetSchedule).NotTo(BeNil())

	targetSchedule["last_run"] = time.Now().UTC().Add(-age).Format(time.RFC3339Nano)
	ExpectWithOffset(1, pages.WriteFrontMatter(wikipage.PageIdentifier(page), fm, wikipage.AnonymousIdentity)).To(Succeed())
}

// fakeScheduledTurnRunner implements server.ScheduledTurnRunner for tests.
type fakeScheduledTurnRunner struct {
	mu      sync.Mutex
	calls   []server.ScheduledTurnInvocation
	outcome *server.ScheduledTurnOutcome
	err     error
	runFn   func(context.Context, server.ScheduledTurnInvocation) (*server.ScheduledTurnOutcome, error)
}

func (f *fakeScheduledTurnRunner) RunScheduledTurn(ctx context.Context, req server.ScheduledTurnInvocation) (*server.ScheduledTurnOutcome, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	fn := f.runFn
	outcome := f.outcome
	err := f.err
	f.mu.Unlock()

	if fn != nil {
		return fn(ctx, req)
	}
	if err != nil {
		return nil, err
	}
	return outcome, nil
}

func (f *fakeScheduledTurnRunner) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

var _ = Describe("AgentTurnJob", func() {
	var (
		pages      *fakePageStore
		store      *server.AgentScheduleStore
		chatStore  *server.AgentChatContextStore
		runner     *fakeScheduledTurnRunner
		job        *server.AgentTurnJob
		executeErr error
	)

	BeforeEach(func() {
		pages = newFakePageStore()
		store = server.NewAgentScheduleStore(pages)
		chatStore = server.NewAgentChatContextStore(pages)
		store.SetBackgroundActivitySink(chatStore)
		runner = &fakeScheduledTurnRunner{}
		Expect(store.Upsert("p", &apiv1.AgentSchedule{
			Id:           "s1",
			Cron:         "0 0 * * * *",
			Prompt:       "summarize status",
			Enabled:      true,
			AllowedTools: []string{"Bash(date:*)"},
		})).To(Succeed())
	})

	Describe("GetName and HardTimeout", func() {
		BeforeEach(func() {
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 7*time.Second)
		})

		It("should report AgentTurn and the configured hard timeout", func() {
			Expect(job.GetName()).To(Equal(server.AgentTurnJobName))
			Expect(job.HardTimeout()).To(Equal(7 * time.Second))
		})
	})

	When("a scheduled turn completes OK with fallback text", func() {
		BeforeEach(func() {
			runner.outcome = &server.ScheduledTurnOutcome{
				TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
				DurationSeconds: 4,
				FinalText:       "Checked all lights.\nEverything looks nominal.",
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second).
				WithChatContextStore(chatStore)
			executeErr = job.Execute()
		})

		It("should succeed and record OK with the fallback summary", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			Expect(runner.calls).To(HaveLen(1))
			Expect(runner.calls[0].MaxTurns).To(Equal(int32(20)))
			Expect(runner.calls[0].Prompt).To(Equal("summarize status"))
			Expect(runner.calls[0].AllowedTools).To(Equal([]string{"Bash(date:*)"}))

			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].GetLastStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
			Expect(list[0].GetLastDurationSeconds()).To(Equal(int32(4)))

			cc, err := chatStore.Read("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(cc.GetBackgroundActivity()).To(HaveLen(1))
			Expect(cc.GetBackgroundActivity()[0].GetSummary()).To(Equal("Checked all lights. Everything looks nominal."))
		})
	})

	When("the agent already wrote an explicit background activity summary", func() {
		BeforeEach(func() {
			runner.runFn = func(_ context.Context, _ server.ScheduledTurnInvocation) (*server.ScheduledTurnOutcome, error) {
				_, err := chatStore.AppendBackgroundActivitySummary("p", "s1", "Explicit MCP summary")
				Expect(err).NotTo(HaveOccurred())
				return &server.ScheduledTurnOutcome{
					TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
					DurationSeconds: 2,
					FinalText:       "Verbose fallback text that must not overwrite",
				}, nil
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second).
				WithChatContextStore(chatStore)
			executeErr = job.Execute()
		})

		It("should preserve the explicit summary instead of overwriting it", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			cc, err := chatStore.Read("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(cc.GetBackgroundActivity()).To(HaveLen(1))
			Expect(cc.GetBackgroundActivity()[0].GetSummary()).To(Equal("Explicit MCP summary"))
		})
	})

	When("the turn completes OK with neither MCP summary nor final text (hollow run)", func() {
		BeforeEach(func() {
			runner.outcome = &server.ScheduledTurnOutcome{
				TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
				DurationSeconds: 1,
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second).
				WithChatContextStore(chatStore)
			executeErr = job.Execute()
		})

		It("should downgrade the recorded status to WARN", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].GetLastStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_WARN))
		})
	})

	When("the fallback summary exceeds 280 runes", func() {
		BeforeEach(func() {
			runner.outcome = &server.ScheduledTurnOutcome{
				TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
				DurationSeconds: 1,
				FinalText:       strings.Repeat("a", 400),
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second).
				WithChatContextStore(chatStore)
			executeErr = job.Execute()
		})

		It("should truncate the stored summary with an ellipsis", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			cc, err := chatStore.Read("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(cc.GetBackgroundActivity()[0].GetSummary()).To(HaveSuffix("…"))
			Expect(len([]rune(cc.GetBackgroundActivity()[0].GetSummary()))).To(Equal(281))
		})
	})

	When("the schedule does not exist", func() {
		BeforeEach(func() {
			job = server.NewAgentTurnJob(store, runner, "p", "missing", 5*time.Second)
			executeErr = job.Execute()
		})

		It("should exit without invoking the runner", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			Expect(runner.callCount()).To(Equal(0))
		})
	})

	When("a fresh run is already RUNNING", func() {
		BeforeEach(func() {
			seedRunningWithAge(store, pages, "p", "s1", 10*time.Second)
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Minute)
			executeErr = job.Execute()
		})

		It("should skip the overlapping fire", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			Expect(runner.callCount()).To(Equal(0))
		})
	})

	When("a zombie RUNNING schedule exceeds twice the hard timeout", func() {
		BeforeEach(func() {
			seedRunningWithAge(store, pages, "p", "s1", 25*time.Minute)
			runner.outcome = &server.ScheduledTurnOutcome{
				TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
				DurationSeconds: 3,
				FinalText:       "Recovered run",
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Minute).
				WithChatContextStore(chatStore)
			executeErr = job.Execute()
		})

		It("should reclaim the zombie and execute the new run", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			Expect(runner.callCount()).To(Equal(1))
			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].GetLastStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
		})
	})

	When("the runner exceeds the hard timeout", func() {
		BeforeEach(func() {
			runner.runFn = func(ctx context.Context, _ server.ScheduledTurnInvocation) (*server.ScheduledTurnOutcome, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 40*time.Millisecond)
			executeErr = job.Execute()
		})

		It("should record TIMEOUT", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].GetLastStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_TIMEOUT))
			Expect(list[0].GetLastErrorMessage()).To(ContainSubstring("timed out"))
		})
	})

	When("process shutdown interrupts an in-flight turn", func() {
		var (
			tracker *server.ScheduledTurnTracker
			drained int
		)

		BeforeEach(func() {
			tracker = server.NewScheduledTurnTracker()
			started := make(chan struct{})
			runner.runFn = func(ctx context.Context, _ server.ScheduledTurnInvocation) (*server.ScheduledTurnOutcome, error) {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second).
				WithShutdownTracker(tracker)

			done := make(chan error, 1)
			go func() { done <- job.Execute() }()
			<-started
			drained = tracker.CancelAll("process shutdown")
			executeErr = <-done
		})

		It("should cancel the active run and record SCHEDULE_STATUS_INTERRUPTED", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			Expect(drained).To(Equal(1))
			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].GetLastStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_INTERRUPTED))
			Expect(list[0].GetLastErrorMessage()).To(HavePrefix("interrupted:"))
			Expect(list[0].GetLastErrorMessage()).To(ContainSubstring("process shutdown"))
		})
	})

	When("no AG-UI agent is transiently available and then recovers within the retry window", func() {
		var sleeps []time.Duration

		BeforeEach(func() {
			sleeps = nil
			attempt := 0
			runner.runFn = func(_ context.Context, _ server.ScheduledTurnInvocation) (*server.ScheduledTurnOutcome, error) {
				attempt++
				if attempt < 3 {
					return nil, server.ErrNoScheduledTurnAgent
				}
				return &server.ScheduledTurnOutcome{
					TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
					DurationSeconds: 2,
					FinalText:       "Recovered after retry",
				}, nil
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second).
				WithChatContextStore(chatStore).
				WithAgentRetryWindow(5*time.Second, func(d time.Duration) { sleeps = append(sleeps, d) })
			executeErr = job.Execute()
		})

		It("should retry with jittered backoff and succeed", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			Expect(runner.callCount()).To(Equal(3))
			Expect(sleeps).To(HaveLen(2))
			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].GetLastStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
		})
	})

	When("the runner returns ErrNoScheduledTurnAgent wrapping a connect DeadlineExceeded before hardTimeout", func() {
		var (
			sleeps     []time.Duration
			finalState apiv1.ScheduleStatus
		)

		BeforeEach(func() {
			sleeps = nil
			attempt := 0
			runner.runFn = func(_ context.Context, _ server.ScheduledTurnInvocation) (*server.ScheduledTurnOutcome, error) {
				attempt++
				if attempt == 1 {
					return nil, fmt.Errorf("%w: %w", server.ErrNoScheduledTurnAgent, context.DeadlineExceeded)
				}
				return &server.ScheduledTurnOutcome{
					TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
					DurationSeconds: 1,
					FinalText:       "Recovered after connect timeout",
				}, nil
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second).
				WithChatContextStore(chatStore).
				WithAgentRetryWindow(5*time.Second, func(d time.Duration) { sleeps = append(sleeps, d) })
			executeErr = job.Execute()
			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			finalState = list[0].GetLastStatus()
		})

		It("should not return an error", func() {
			Expect(executeErr).NotTo(HaveOccurred())
		})

		It("should retry with jittered backoff instead of immediately timing out", func() {
			Expect(runner.callCount()).To(Equal(2))
			Expect(sleeps).To(HaveLen(1))
			Expect(finalState).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
		})
	})

	When("no AG-UI agent becomes available before the retry window expires", func() {
		BeforeEach(func() {
			runner.err = server.ErrNoScheduledTurnAgent
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second).
				WithAgentRetryWindow(0, func(time.Duration) {})
			executeErr = job.Execute()
		})

		It("should record terminal ERROR", func() {
			Expect(executeErr).NotTo(HaveOccurred())
			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].GetLastStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
			Expect(list[0].GetLastErrorMessage()).To(ContainSubstring("dispatch failed"))
		})
	})

	When("the runner returns a terminal execution error or MAX_TURNS", func() {
		It("should record ERROR for a non-retryable error", func() {
			runner.err = errors.New("boom")
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second)
			Expect(job.Execute()).To(Succeed())

			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].GetLastStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
			Expect(list[0].GetLastErrorMessage()).To(Equal("boom"))
		})

		It("should record MAX_TURNS when returned by the runner", func() {
			runner.outcome = &server.ScheduledTurnOutcome{
				TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_MAX_TURNS,
				ErrorMessage:    "max_turns (20) reached",
				DurationSeconds: 12,
			}
			job = server.NewAgentTurnJob(store, runner, "p", "s1", 5*time.Second)
			Expect(job.Execute()).To(Succeed())

			list, err := store.List("p")
			Expect(err).NotTo(HaveOccurred())
			Expect(list[0].GetLastStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_MAX_TURNS))
			Expect(list[0].GetLastDurationSeconds()).To(Equal(int32(12)))
		})
	})

	Describe("DelegatingScheduledTurnRunner", func() {
		It("should return ErrNoScheduledTurnAgent before Set and forward afterward", func() {
			var delegator server.DelegatingScheduledTurnRunner
			_, err := delegator.RunScheduledTurn(context.Background(), server.ScheduledTurnInvocation{Page: "p"})
			Expect(err).To(MatchError(server.ErrNoScheduledTurnAgent))

			runner.outcome = &server.ScheduledTurnOutcome{TerminalStatus: apiv1.ScheduleStatus_SCHEDULE_STATUS_OK}
			delegator.Set(runner)
			out, err := delegator.RunScheduledTurn(context.Background(), server.ScheduledTurnInvocation{Page: "p"})
			Expect(err).NotTo(HaveOccurred())
			Expect(out.TerminalStatus).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
		})
	})
})
