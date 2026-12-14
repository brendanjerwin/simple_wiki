package main

import (
	"context"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
)

type fakeSemanticSearcher struct {
	fn func(context.Context, *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error)
}

func (f *fakeSemanticSearcher) SemanticSearch(ctx context.Context, req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
	return f.fn(ctx, req)
}

var _ = Describe("Harness memory retrieval", func() {
	Describe("buildHarnessMemoryInjection", func() {
		When("the response has more than 2 chunks for a page and more than 5 chunks total", func() {
			var (
				injection harnessMemoryInjection
				ids       []string
				texts     []string
				ranks     []int
			)

			BeforeEach(func() {
				resp := &apiv1.SemanticSearchResponse{
					IndexReady: true,
					Results: []*apiv1.SemanticSearchResult{
						{Identifier: "page_a", Title: "Page A", ChunkText: "A1", HeadingPath: []string{"Intro"}, HeadingSlug: "intro", ChunkOrdinal: 0, ChunkCount: 4, Score: 12.5},
						{Identifier: "page_a", Title: "Page A", ChunkText: "A2", HeadingPath: []string{"Details"}, HeadingSlug: "details", ChunkOrdinal: 1, ChunkCount: 4, Score: 11.2},
						{Identifier: "page_a", Title: "Page A", ChunkText: "A3-must-be-dropped", HeadingPath: []string{"Extra"}, HeadingSlug: "extra", ChunkOrdinal: 2, ChunkCount: 4, Score: 10.9},
						{Identifier: "page_b", Title: "", ChunkText: "B1", HeadingPath: nil, ChunkOrdinal: 0, ChunkCount: 1, Score: 9.8},
						{Identifier: "page_c", Title: "Page C", ChunkText: "C1", HeadingPath: []string{"Section C"}, HeadingSlug: "section-c", ChunkOrdinal: 0, ChunkCount: 2, Score: 8.7},
						{Identifier: "page_c", Title: "Page C", ChunkText: "C2", HeadingPath: []string{"Section C", "Sub"}, HeadingSlug: "sub", ChunkOrdinal: 1, ChunkCount: 2, Score: 7.6},
						{Identifier: "page_d", Title: "Page D", ChunkText: "D1-must-be-dropped-by-total-cap", Score: 6.5},
					},
				}
				injection = buildHarnessMemoryInjection("harness-memory-1", "my query", resp, defaultHarnessMemoryLimit, defaultHarnessMemoryMaxChunksPerPage)
				ids = make([]string, len(injection.Results))
				texts = make([]string, len(injection.Results))
				ranks = make([]int, len(injection.Results))
				for i, r := range injection.Results {
					ids[i] = r.Identifier
					texts[i] = r.ChunkText
					ranks[i] = r.Rank
				}
			})

			It("should cap total results at 5", func() {
				Expect(injection.Results).To(HaveLen(5))
			})

			It("should enforce at most 2 chunks per page in rank order", func() {
				Expect(ids).To(Equal([]string{"page_a", "page_a", "page_b", "page_c", "page_c"}))
				Expect(texts).To(Equal([]string{"A1", "A2", "B1", "C1", "C2"}))
			})

			It("should assign contiguous 1-based ranks", func() {
				Expect(ranks).To(Equal([]int{1, 2, 3, 4, 5}))
			})

			It("should fall back missing titles to the page identifier", func() {
				Expect(injection.Results[2].Title).To(Equal("page_b"))
			})

			It("should preserve MaxSim scores without thresholding", func() {
				Expect(injection.Results[0].Score).To(BeNumerically("~", 12.5, 0.001))
				Expect(injection.Results[4].Score).To(BeNumerically("~", 7.6, 0.001))
			})

			It("should record indexReady true", func() {
				Expect(injection.IndexReady).NotTo(BeNil())
				Expect(*injection.IndexReady).To(BeTrue())
			})
		})
	})

	Describe("formatPromptBlock and toMemorySearchCall payload equality", func() {
		When("an injection contains ranked chunks with heading paths and long prose", func() {
			var (
				promptBlock string
				call        chatbuffer.MemorySearchCall
				longChunk   string
			)

			BeforeEach(func() {
				longChunk = strings.Repeat("AA and AAA batteries live in the kitchen junk drawer. ", 120)
				ready := true
				injection := harnessMemoryInjection{
					CallID:     "harness-memory-eq",
					Query:      "where are batteries",
					IndexReady: &ready,
					Results: []chatbuffer.MemorySearchResult{
						{
							Rank:         1,
							Identifier:   "household_batteries",
							Title:        "Household Batteries",
							Score:        14.25,
							ChunkText:    longChunk,
							HeadingPath:  []string{"Storage", "Batteries"},
							HeadingSlug:  "batteries",
							ChunkOrdinal: 0,
							ChunkCount:   2,
						},
						{
							Rank:         2,
							Identifier:   "garage_organizer",
							Title:        "Garage Organizer",
							Score:        9.5,
							ChunkText:    "Spare 9V batteries are in bin B3 on the west shelf.",
							HeadingPath:  nil,
							ChunkOrdinal: 1,
							ChunkCount:   3,
						},
					},
				}
				promptBlock = injection.formatPromptBlock()
				call = injection.toMemorySearchCall()
			})

			It("should clearly delimit retrieved wiki memories in the prompt block", func() {
				Expect(promptBlock).To(HavePrefix(harnessMemoryHeading))
				Expect(promptBlock).To(ContainSubstring(harnessMemoryHeadingIntro))
			})

			It("should render every disclosed chunk identically in the prompt block", func() {
				Expect(call.Results).To(HaveLen(2))
				Expect(promptBlock).To(ContainSubstring("### 1. " + call.Results[0].Title + " (`" + call.Results[0].Identifier + "`) — Storage › Batteries"))
				Expect(promptBlock).To(ContainSubstring(call.Results[0].ChunkText))
				Expect(promptBlock).To(ContainSubstring("### 2. " + call.Results[1].Title + " (`" + call.Results[1].Identifier + "`)"))
				Expect(promptBlock).To(ContainSubstring(call.Results[1].ChunkText))
			})

			It("should preserve query metadata in the disclosed MemorySearchCall", func() {
				Expect(call.ToolCallID).To(Equal("harness-memory-eq"))
				Expect(call.ToolName).To(Equal(harnessMemoryToolName))
				Expect(call.Query).To(Equal("where are batteries"))
				Expect(call.IsError).To(BeFalse())
				Expect(call.Error).To(BeEmpty())
				Expect(call.IndexReady).NotTo(BeNil())
				Expect(*call.IndexReady).To(BeTrue())
			})
		})

		When("an injection ran with zero hits", func() {
			var (
				promptBlock string
				call        chatbuffer.MemorySearchCall
			)

			BeforeEach(func() {
				ready := true
				inj := harnessMemoryInjection{
					CallID:     "harness-memory-empty",
					Query:      "something obscure",
					Results:    []chatbuffer.MemorySearchResult{},
					IndexReady: &ready,
				}
				promptBlock = inj.formatPromptBlock()
				call = inj.toMemorySearchCall()
			})

			It("should inject nothing into the prompt", func() {
				Expect(promptBlock).To(BeEmpty())
			})

			It("should emit a non-error disclosure call with zero results", func() {
				Expect(call.Query).To(Equal("something obscure"))
				Expect(call.IsError).To(BeFalse())
				Expect(call.Results).To(BeEmpty())
				Expect(call.IndexReady).NotTo(BeNil())
				Expect(*call.IndexReady).To(BeTrue())
			})
		})

		When("an injection failed with an error", func() {
			var (
				promptBlock string
				call        chatbuffer.MemorySearchCall
			)

			BeforeEach(func() {
				inj := harnessMemoryInjection{
					CallID:  "harness-memory-err",
					Query:   "failing query",
					Results: []chatbuffer.MemorySearchResult{},
					IsError: true,
					Error:   "deadline_exceeded: semantic search timed out",
				}
				promptBlock = inj.formatPromptBlock()
				call = inj.toMemorySearchCall()
			})

			It("should inject nothing into the prompt", func() {
				Expect(promptBlock).To(BeEmpty())
			})

			It("should record the error in the disclosed MemorySearchCall", func() {
				Expect(call.Query).To(Equal("failing query"))
				Expect(call.IsError).To(BeTrue())
				Expect(call.Error).To(Equal("deadline_exceeded: semantic search timed out"))
				Expect(call.Results).To(BeEmpty())
			})
		})
	})

	Describe("retrieveHarnessMemories", func() {
		When("SemanticSearch succeeds on the first attempt with default retry budget", func() {
			var (
				capturedReq *apiv1.SemanticSearchRequest
				sawDeadline bool
				injection   harnessMemoryInjection
			)

			BeforeEach(func() {
				searcher := &fakeSemanticSearcher{
					fn: func(ctx context.Context, req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
						_, sawDeadline = ctx.Deadline()
						capturedReq = req
						return &apiv1.SemanticSearchResponse{
							IndexReady: true,
							Results: []*apiv1.SemanticSearchResult{
								{
									Identifier:  "trash_schedule",
									Title:       "Trash Schedule",
									ChunkText:   "Curbside pickup is Tuesday.",
									HeadingPath: []string{"Weekly"},
									HeadingSlug: "weekly",
									Score:       15.4,
								},
							},
						}, nil
					},
				}
				injection = retrieveHarnessMemories(
					context.Background(),
					searcher,
					"harness-memory-ok",
					"when is trash pickup?",
					defaultHarnessMemoryLimit,
					defaultHarnessMemoryMaxChunksPerPage,
					nil,
				)
			})

			It("should send the raw user query with limit 5, cap 2 per page, and nil min_score", func() {
				Expect(capturedReq).NotTo(BeNil())
				Expect(capturedReq.GetQuery()).To(Equal("when is trash pickup?"))
				Expect(capturedReq.GetLimit()).To(Equal(int32(5)))
				Expect(capturedReq.GetMaxChunksPerPage()).To(Equal(int32(2)))
				Expect(capturedReq.MinScore).To(BeNil())
			})

			It("should attach an explicit deadline to the RPC context", func() {
				Expect(sawDeadline).To(BeTrue())
			})

			It("should return the retrieved result without error", func() {
				Expect(injection.IsError).To(BeFalse())
				Expect(injection.Results).To(HaveLen(1))
				Expect(injection.Results[0].ChunkText).To(Equal("Curbside pickup is Tuesday."))
			})
		})

		When("SemanticSearch returns zero results", func() {
			var (
				injection   harnessMemoryInjection
				promptBlock string
			)

			BeforeEach(func() {
				searcher := &fakeSemanticSearcher{
					fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
						return &apiv1.SemanticSearchResponse{
							IndexReady: true,
							Results:    []*apiv1.SemanticSearchResult{},
						}, nil
					},
				}
				injection = retrieveHarnessMemories(
					context.Background(),
					searcher,
					"harness-memory-zero",
					"empty query",
					defaultHarnessMemoryLimit,
					defaultHarnessMemoryMaxChunksPerPage,
					nil,
				)
				promptBlock = injection.formatPromptBlock()
			})

			It("should produce an empty prompt block", func() {
				Expect(promptBlock).To(BeEmpty())
			})

			It("should record a non-error zero-hit disclosure", func() {
				Expect(injection.IsError).To(BeFalse())
				Expect(injection.Query).To(Equal("empty query"))
				Expect(injection.Results).To(BeEmpty())
				Expect(injection.IndexReady).NotTo(BeNil())
				Expect(*injection.IndexReady).To(BeTrue())
			})
		})

		When("searcher is nil", func() {
			var (
				injection   harnessMemoryInjection
				promptBlock string
			)

			BeforeEach(func() {
				injection = retrieveHarnessMemories(
					context.Background(),
					nil,
					"harness-memory-nil",
					"any query",
					defaultHarnessMemoryLimit,
					defaultHarnessMemoryMaxChunksPerPage,
					nil,
				)
				promptBlock = injection.formatPromptBlock()
			})

			It("should return an errored injection with an empty prompt block", func() {
				Expect(promptBlock).To(BeEmpty())
				Expect(injection.IsError).To(BeTrue())
				Expect(injection.Error).To(ContainSubstring("not configured"))
				Expect(injection.Results).To(BeEmpty())
			})
		})

		When("the parent context is already canceled", func() {
			var (
				attempts  int
				injection harnessMemoryInjection
			)

			BeforeEach(func() {
				attempts = 0
				canceledCtx, cancel := context.WithCancel(context.Background())
				cancel()
				searcher := &fakeSemanticSearcher{
					fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
						attempts++
						return &apiv1.SemanticSearchResponse{}, nil
					},
				}
				injection = retrieveHarnessMemories(
					canceledCtx,
					searcher,
					"harness-memory-canceled",
					"canceled query",
					defaultHarnessMemoryLimit,
					defaultHarnessMemoryMaxChunksPerPage,
					nil,
				)
			})

			It("should abort immediately without invoking SemanticSearch", func() {
				Expect(attempts).To(Equal(0))
				Expect(injection.IsError).To(BeTrue())
				Expect(injection.Error).To(ContainSubstring("context canceled"))
			})
		})

		When("SemanticSearch fails transiently once before succeeding on retry", func() {
			var (
				attempts  int
				sleeps    []time.Duration
				injection harnessMemoryInjection
			)

			BeforeEach(func() {
				attempts = 0
				sleeps = nil
				searcher := &fakeSemanticSearcher{
					fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
						attempts++
						if attempts == 1 {
							return nil, connect.NewError(connect.CodeUnavailable, "transient blip")
						}
						return &apiv1.SemanticSearchResponse{
							IndexReady: true,
							Results: []*apiv1.SemanticSearchResult{
								{Identifier: "p1", Title: "P1", ChunkText: "Recovered chunk", Score: 8.1},
							},
						}, nil
					},
				}
				fastBudget := retryBudget{
					attemptTimeout:  50 * time.Millisecond,
					overallDeadline: 500 * time.Millisecond,
					baseBackoff:     10 * time.Millisecond,
					maxBackoff:      50 * time.Millisecond,
					maxAttempts:     2,
				}
				fastRetry := func(ctx context.Context, fn func(context.Context) error) error {
					return fastBudget.runWithHooks(
						ctx,
						fn,
						func() float64 { return 0.5 },
						func(_ context.Context, d time.Duration) error {
							sleeps = append(sleeps, d)
							return nil
						},
					)
				}
				injection = retrieveHarnessMemories(
					context.Background(),
					searcher,
					"harness-memory-retry",
					"retry query",
					defaultHarnessMemoryLimit,
					defaultHarnessMemoryMaxChunksPerPage,
					fastRetry,
				)
			})

			It("should retry once with jittered backoff", func() {
				Expect(attempts).To(Equal(2))
				Expect(sleeps).To(HaveLen(1))
				Expect(sleeps[0]).To(BeNumerically(">", 0))
			})

			It("should return the recovered chunk", func() {
				Expect(injection.IsError).To(BeFalse())
				Expect(injection.Results).To(HaveLen(1))
				Expect(injection.Results[0].ChunkText).To(Equal("Recovered chunk"))
			})
		})

		When("SemanticSearch fails with a non-retryable FailedPrecondition error", func() {
			var (
				attempts    int
				injection   harnessMemoryInjection
				promptBlock string
			)

			BeforeEach(func() {
				attempts = 0
				searcher := &fakeSemanticSearcher{
					fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
						attempts++
						return nil, connect.NewError(connect.CodeFailedPrecondition, "semantic search is disabled")
					},
				}
				fastBudget := retryBudget{
					attemptTimeout:  50 * time.Millisecond,
					overallDeadline: 500 * time.Millisecond,
					baseBackoff:     10 * time.Millisecond,
					maxBackoff:      50 * time.Millisecond,
					maxAttempts:     2,
				}
				fastRetry := func(ctx context.Context, fn func(context.Context) error) error {
					return fastBudget.runWithHooks(
						ctx,
						fn,
						func() float64 { return 0.5 },
						func(_ context.Context, _ time.Duration) error { return nil },
					)
				}
				injection = retrieveHarnessMemories(
					context.Background(),
					searcher,
					"harness-memory-disabled",
					"disabled query",
					defaultHarnessMemoryLimit,
					defaultHarnessMemoryMaxChunksPerPage,
					fastRetry,
				)
				promptBlock = injection.formatPromptBlock()
			})

			It("should fail fast in 1 attempt", func() {
				Expect(attempts).To(Equal(1))
			})

			It("should record the error with an empty prompt block", func() {
				Expect(injection.IsError).To(BeTrue())
				Expect(injection.Error).To(ContainSubstring("semantic search is disabled"))
				Expect(injection.Results).To(BeEmpty())
				Expect(promptBlock).To(BeEmpty())
			})
		})

		When("SemanticSearch hangs past the overall deadline", func() {
			var (
				attempts    int
				elapsed     time.Duration
				injection   harnessMemoryInjection
				promptBlock string
			)

			BeforeEach(func() {
				attempts = 0
				start := time.Now()
				searcher := &fakeSemanticSearcher{
					fn: func(ctx context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
						attempts++
						<-ctx.Done()
						return nil, ctx.Err()
					},
				}
				tightBudget := retryBudget{
					attemptTimeout:  25 * time.Millisecond,
					overallDeadline: 40 * time.Millisecond,
					baseBackoff:     50 * time.Millisecond,
					maxBackoff:      100 * time.Millisecond,
					maxAttempts:     2,
				}
				tightRetry := func(ctx context.Context, fn func(context.Context) error) error {
					return tightBudget.runWithHooks(ctx, fn, func() float64 { return 1.0 }, nil)
				}
				injection = retrieveHarnessMemories(
					context.Background(),
					searcher,
					"harness-memory-timeout",
					"slow query",
					defaultHarnessMemoryLimit,
					defaultHarnessMemoryMaxChunksPerPage,
					tightRetry,
				)
				elapsed = time.Since(start)
				promptBlock = injection.formatPromptBlock()
			})

			It("should bound total latency to the overall deadline", func() {
				Expect(elapsed).To(BeNumerically("<", 300*time.Millisecond))
				Expect(attempts).To(BeNumerically("<=", 2))
			})

			It("should record a timeout error with an empty prompt block", func() {
				Expect(injection.IsError).To(BeTrue())
				Expect(injection.Error).To(ContainSubstring("deadline exceeded"))
				Expect(injection.Results).To(BeEmpty())
				Expect(promptBlock).To(BeEmpty())
			})
		})
	})

	Describe("retryBudget", func() {
		When("a transient error occurs twice before succeeding", func() {
			var (
				attempts    int
				sleeps      []time.Duration
				sawDeadline []bool
				err         error
			)

			BeforeEach(func() {
				attempts = 0
				sleeps = nil
				sawDeadline = nil
				budget := retryBudget{
					attemptTimeout:  50 * time.Millisecond,
					overallDeadline: 500 * time.Millisecond,
					baseBackoff:     10 * time.Millisecond,
					maxBackoff:      100 * time.Millisecond,
					maxAttempts:     4,
				}
				err = budget.runWithHooks(
					context.Background(),
					func(attemptCtx context.Context) error {
						attempts++
						_, hasDeadline := attemptCtx.Deadline()
						sawDeadline = append(sawDeadline, hasDeadline)
						if attempts < 3 {
							return connect.NewError(connect.CodeUnavailable, "temporary outage")
						}
						return nil
					},
					func() float64 { return 0.5 },
					func(_ context.Context, d time.Duration) error {
						sleeps = append(sleeps, d)
						return nil
					},
				)
			})

			It("should succeed after retries", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(attempts).To(Equal(3))
			})

			It("should attach a deadline to every attempt context", func() {
				Expect(sawDeadline).To(Equal([]bool{true, true, true}))
			})

			It("should apply jittered exponential backoff between attempts", func() {
				Expect(sleeps).To(HaveLen(2))
				Expect(sleeps[0]).To(BeNumerically(">", 0))
				Expect(sleeps[1]).To(BeNumerically(">", sleeps[0]))
			})
		})

		When("a non-retryable InvalidArgument error occurs", func() {
			var (
				attempts int
				err      error
			)

			BeforeEach(func() {
				attempts = 0
				budget := retryBudget{
					attemptTimeout:  50 * time.Millisecond,
					overallDeadline: 500 * time.Millisecond,
					baseBackoff:     10 * time.Millisecond,
					maxBackoff:      100 * time.Millisecond,
					maxAttempts:     4,
				}
				err = budget.runWithHooks(
					context.Background(),
					func(_ context.Context) error {
						attempts++
						return connect.NewError(connect.CodeInvalidArgument, "bad page")
					},
					func() float64 { return 0.5 },
					func(_ context.Context, _ time.Duration) error { return nil },
				)
			})

			It("should fail immediately without retrying", func() {
				Expect(err).To(MatchError(ContainSubstring("bad page")))
				Expect(attempts).To(Equal(1))
			})
		})

		When("the overall deadline expires during retries", func() {
			var (
				attempts int
				err      error
			)

			BeforeEach(func() {
				attempts = 0
				budget := retryBudget{
					attemptTimeout:  20 * time.Millisecond,
					overallDeadline: 35 * time.Millisecond,
					baseBackoff:     50 * time.Millisecond,
					maxBackoff:      100 * time.Millisecond,
					maxAttempts:     5,
				}
				err = budget.runWithHooks(
					context.Background(),
					func(attemptCtx context.Context) error {
						attempts++
						<-attemptCtx.Done()
						return attemptCtx.Err()
					},
					func() float64 { return 1.0 },
					func(ctx context.Context, d time.Duration) error {
						timer := time.NewTimer(d)
						defer timer.Stop()
						select {
						case <-ctx.Done():
							return ctx.Err()
						case <-timer.C:
							return nil
						}
					},
				)
			})

			It("should stop bounded by the overall deadline", func() {
				Expect(err).To(MatchError(context.DeadlineExceeded))
				Expect(attempts).To(BeNumerically("<=", 2))
			})
		})

		When("the parent context is already canceled", func() {
			var (
				attempts int
				err      error
			)

			BeforeEach(func() {
				attempts = 0
				canceledCtx, cancel := context.WithCancel(context.Background())
				cancel()
				budget := retryBudget{
					attemptTimeout:  50 * time.Millisecond,
					overallDeadline: 500 * time.Millisecond,
					baseBackoff:     10 * time.Millisecond,
					maxBackoff:      100 * time.Millisecond,
					maxAttempts:     4,
				}
				err = budget.runWithHooks(
					canceledCtx,
					func(_ context.Context) error {
						attempts++
						return nil
					},
					func() float64 { return 0.5 },
					func(_ context.Context, _ time.Duration) error { return nil },
				)
			})

			It("should abort immediately without invoking sendFn", func() {
				Expect(err).To(MatchError(context.Canceled))
				Expect(attempts).To(Equal(0))
			})
		})
	})
})
