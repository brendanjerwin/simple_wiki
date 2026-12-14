package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
)

const (
	// Harness pre-inference SemanticSearch limits and latency budget.
	// Interactive chat waits on retrieval before inference, so total added
	// latency is strictly bounded to 5s overall (3s per attempt, at most 2
	// attempts = 1 initial + 1 retry on transient errors, equal-jitter backoff
	// in [75ms, 150ms]).
	defaultHarnessMemoryLimit            = 5
	defaultHarnessMemoryMaxChunksPerPage = 2
	defaultHarnessMemoryAttemptTimeout   = 3 * time.Second
	defaultHarnessMemoryOverallDeadline  = 5 * time.Second
	defaultHarnessMemoryBaseBackoff      = 150 * time.Millisecond
	defaultHarnessMemoryMaxBackoff       = 300 * time.Millisecond
	defaultHarnessMemoryMaxAttempts      = 2

	harnessMemoryToolName       = "harness_semantic_search"
	harnessMemoryCallIDPrefix   = "harness-memory-"
	harnessMemoryHeading        = "## Retrieved Wiki Memories (Automatically Injected)"
	harnessMemoryHeadingIntro   = "The harness automatically searched the wiki for context relevant to this user message and injected the top matching chunks below:"
	harnessMemoryHeadingPathSep = " › "

	defaultMemoriesNotifyAttemptTimeout  = 5 * time.Second
	defaultMemoriesNotifyOverallDeadline = 15 * time.Second
	defaultMemoriesNotifyBaseBackoff     = 200 * time.Millisecond
	defaultMemoriesNotifyMaxBackoff      = 2 * time.Second
	defaultMemoriesNotifyMaxAttempts     = 4
	maxMemoryErrorRunes                  = 2000
)

// semanticSearcher queries the wiki's SearchService.SemanticSearch RPC.
// Extracted from apiv1connect.SearchServiceClient for testability.
type semanticSearcher interface {
	SemanticSearch(context.Context, *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error)
}

// harnessMemoryInjection is the single source of truth for one interactive turn's
// pre-inference semantic memory retrieval. Both the markdown block injected into
// the agent prompt and the chatbuffer.MemorySearchCall disclosed to the chat UI
// and stored for replay are derived directly from this struct.
type harnessMemoryInjection struct {
	CallID     string
	Query      string
	Results    []chatbuffer.MemorySearchResult
	IndexReady *bool
	IsError    bool
	Error      string
}

// buildHarnessMemoryInjection normalizes a SemanticSearchResponse into the
// turn's canonical harnessMemoryInjection, enforcing maxResults total chunks
// and maxPerPage chunks per unique page identifier in rank order.
func buildHarnessMemoryInjection(
	callID, query string,
	resp *apiv1.SemanticSearchResponse,
	maxResults, maxPerPage int,
) harnessMemoryInjection {
	if maxResults <= 0 {
		maxResults = defaultHarnessMemoryLimit
	}
	if maxPerPage <= 0 {
		maxPerPage = defaultHarnessMemoryMaxChunksPerPage
	}

	selected := make([]chatbuffer.MemorySearchResult, 0, min(len(resp.GetResults()), maxResults))
	perPageCount := make(map[string]int)

	for _, r := range resp.GetResults() {
		if r == nil {
			continue
		}
		if len(selected) >= maxResults {
			break
		}
		id := r.GetIdentifier()
		if id != "" && perPageCount[id] >= maxPerPage {
			continue
		}
		if id != "" {
			perPageCount[id]++
		}
		selected = append(selected, chatbuffer.MemorySearchResult{
			Rank:         len(selected) + 1,
			Identifier:   id,
			Title:        firstNonEmpty(r.GetTitle(), id),
			Score:        float64(r.GetScore()),
			ChunkText:    r.GetChunkText(),
			HeadingPath:  append([]string(nil), r.GetHeadingPath()...),
			HeadingSlug:  r.GetHeadingSlug(),
			ChunkOrdinal: int(r.GetChunkOrdinal()),
			ChunkCount:   int(r.GetChunkCount()),
		})
	}

	var indexReady *bool
	if resp != nil {
		ready := resp.GetIndexReady()
		indexReady = &ready
	}

	return harnessMemoryInjection{
		CallID:     callID,
		Query:      query,
		Results:    selected,
		IndexReady: indexReady,
		IsError:    false,
		Error:      "",
	}
}

// formatPromptBlock renders the exact retrieved chunks as a clearly delimited
// compact markdown block for injection into the agent's prompt. Returns ""
// when retrieval errored or returned zero results so nothing is injected.
func (m harnessMemoryInjection) formatPromptBlock() string {
	if m.IsError || len(m.Results) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString(harnessMemoryHeading)
	sb.WriteString("\n\n")
	sb.WriteString(harnessMemoryHeadingIntro)

	for _, r := range m.Results {
		sb.WriteString("\n\n")
		title := firstNonEmpty(r.Title, r.Identifier)
		sb.WriteString(fmt.Sprintf("### %d. %s", r.Rank, title))
		if r.Identifier != "" {
			sb.WriteString(fmt.Sprintf(" (`%s`)", r.Identifier))
		}
		if len(r.HeadingPath) > 0 {
			sb.WriteString(" — ")
			sb.WriteString(strings.Join(r.HeadingPath, harnessMemoryHeadingPathSep))
		}
		sb.WriteString("\n\n")
		sb.WriteString(r.ChunkText)
	}

	return sb.String()
}

// toMemorySearchCall produces the chatbuffer.MemorySearchCall payload emitted
// to the chat stream and stored for replay from the exact same data used by
// formatPromptBlock.
func (m harnessMemoryInjection) toMemorySearchCall() chatbuffer.MemorySearchCall {
	results := make([]chatbuffer.MemorySearchResult, len(m.Results))
	for i, r := range m.Results {
		rCopy := r
		if len(r.HeadingPath) > 0 {
			rCopy.HeadingPath = append([]string(nil), r.HeadingPath...)
		}
		results[i] = rCopy
	}
	var indexReady *bool
	if m.IndexReady != nil {
		v := *m.IndexReady
		indexReady = &v
	}
	return chatbuffer.MemorySearchCall{
		ToolCallID: m.CallID,
		ToolName:   harnessMemoryToolName,
		Query:      m.Query,
		Results:    results,
		IndexReady: indexReady,
		IsError:    m.IsError,
		Error:      m.Error,
	}
}

// retrieveHarnessMemories executes SearchService.SemanticSearch with an
// explicit per-attempt timeout, overall deadline, and jittered backoff retries
// for transient failures. No score threshold (MinScore) is set because MaxSim
// scores are ranking-only. Errors never abort the turn — they return an
// errored harnessMemoryInjection so the prompt proceeds without a memory block
// while disclosing the failed attempt. Passing a nil runRetry uses the
// production harness latency budget (3s attempt / 5s overall / max 2 attempts).
func retrieveHarnessMemories(
	parentCtx context.Context,
	searcher semanticSearcher,
	callID, query string,
	limit, maxChunksPerPage int,
	runRetry func(context.Context, func(context.Context) error) error,
) harnessMemoryInjection {
	if searcher == nil {
		return harnessMemoryInjection{
			CallID:  callID,
			Query:   query,
			Results: []chatbuffer.MemorySearchResult{},
			IsError: true,
			Error:   "semantic search client not configured",
		}
	}
	if limit <= 0 {
		limit = defaultHarnessMemoryLimit
	}
	if maxChunksPerPage <= 0 {
		maxChunksPerPage = defaultHarnessMemoryMaxChunksPerPage
	}
	if runRetry == nil {
		runRetry = harnessMemoryRetryBudget.run
	}

	req := &apiv1.SemanticSearchRequest{
		Query:            query,
		Limit:            int32(limit),
		MaxChunksPerPage: int32(maxChunksPerPage),
		// MinScore intentionally omitted (nil): MaxSim scores are unthresholdable
		// and used strictly for ranking.
	}

	var resp *apiv1.SemanticSearchResponse
	err := runRetry(parentCtx, func(attemptCtx context.Context) error {
		r, callErr := searcher.SemanticSearch(attemptCtx, req)
		if callErr != nil {
			return callErr
		}
		resp = r
		return nil
	})
	if err != nil {
		return harnessMemoryInjection{
			CallID:  callID,
			Query:   query,
			Results: []chatbuffer.MemorySearchResult{},
			IsError: true,
			Error:   truncateRunes(err.Error(), maxMemoryErrorRunes),
		}
	}

	return buildHarnessMemoryInjection(callID, query, resp, limit, maxChunksPerPage)
}

func firstNonEmpty(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

// memorySearchCallsToProto converts chatbuffer MemorySearchCall values to proto.
func memorySearchCallsToProto(calls []chatbuffer.MemorySearchCall) []*apiv1.MemorySearchCall {
	out := make([]*apiv1.MemorySearchCall, len(calls))
	for i, c := range calls {
		results := make([]*apiv1.MemorySearchResult, len(c.Results))
		for j, r := range c.Results {
			results[j] = &apiv1.MemorySearchResult{
				Rank:         int32(r.Rank),
				Identifier:   r.Identifier,
				Title:        r.Title,
				Score:        r.Score,
				ChunkText:    r.ChunkText,
				HeadingPath:  append([]string(nil), r.HeadingPath...),
				HeadingSlug:  r.HeadingSlug,
				ChunkOrdinal: int32(r.ChunkOrdinal),
				ChunkCount:   int32(r.ChunkCount),
			}
		}
		var indexReady *bool
		if c.IndexReady != nil {
			v := *c.IndexReady
			indexReady = &v
		}
		out[i] = &apiv1.MemorySearchCall{
			ToolCallId: c.ToolCallID,
			ToolName:   c.ToolName,
			Query:      c.Query,
			Results:    results,
			IndexReady: indexReady,
			IsError:    c.IsError,
			Error:      c.Error,
		}
	}
	return out
}

// isRetryableMemoriesError reports whether err is a transient transport or
// server error worth retrying for SemanticSearch retrieval or
// SendMemoriesNotification delivery.
func isRetryableMemoriesError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		switch connectErr.Code() {
		case connect.CodeCanceled,
			connect.CodeInvalidArgument,
			connect.CodeFailedPrecondition,
			connect.CodePermissionDenied,
			connect.CodeUnauthenticated,
			connect.CodeUnimplemented,
			connect.CodeNotFound,
			connect.CodeAlreadyExists:
			return false
		default:
			return true
		}
	}
	return true
}

func defaultSleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func computeEqualJitterDelay(backoff time.Duration, jitterFn func() float64) time.Duration {
	j := jitterFn()
	if j < 0 {
		j = 0
	} else if j > 1 {
		j = 1
	}
	return time.Duration(float64(backoff) * (0.5 + 0.5*j))
}

func retryTerminalError(parentCtx, overallCtx context.Context, err error) (bool, error) {
	if parentCtx.Err() != nil {
		return true, parentCtx.Err()
	}
	if overallCtx.Err() != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return true, err
		}
		return true, overallCtx.Err()
	}
	if !isRetryableMemoriesError(err) {
		return true, err
	}
	return false, nil
}

// retryBudget defines the explicit per-attempt timeout, overall deadline, and
// exponential-backoff schedule for a bounded transient-retry operation.
type retryBudget struct {
	attemptTimeout  time.Duration
	overallDeadline time.Duration
	baseBackoff     time.Duration
	maxBackoff      time.Duration
	maxAttempts     int
}

var (
	harnessMemoryRetryBudget = retryBudget{
		attemptTimeout:  defaultHarnessMemoryAttemptTimeout,
		overallDeadline: defaultHarnessMemoryOverallDeadline,
		baseBackoff:     defaultHarnessMemoryBaseBackoff,
		maxBackoff:      defaultHarnessMemoryMaxBackoff,
		maxAttempts:     defaultHarnessMemoryMaxAttempts,
	}

	memoriesNotifyRetryBudget = retryBudget{
		attemptTimeout:  defaultMemoriesNotifyAttemptTimeout,
		overallDeadline: defaultMemoriesNotifyOverallDeadline,
		baseBackoff:     defaultMemoriesNotifyBaseBackoff,
		maxBackoff:      defaultMemoriesNotifyMaxBackoff,
		maxAttempts:     defaultMemoriesNotifyMaxAttempts,
	}
)

// run invokes sendFn under this retry budget using default jitter and sleep.
func (b retryBudget) run(parentCtx context.Context, sendFn func(context.Context) error) error {
	return b.runWithHooks(parentCtx, sendFn, rand.Float64, defaultSleepWithContext)
}

// runWithHooks invokes sendFn with an explicit per-attempt timeout, an overall
// deadline, and exponential-backoff retries with equal jitter.
func (b retryBudget) runWithHooks(
	parentCtx context.Context,
	sendFn func(context.Context) error,
	jitterFn func() float64,
	sleepFn func(context.Context, time.Duration) error,
) error {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	maxAttempts := b.maxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	if jitterFn == nil {
		jitterFn = rand.Float64
	}
	if sleepFn == nil {
		sleepFn = defaultSleepWithContext
	}

	overallCtx, overallCancel := context.WithTimeout(parentCtx, b.overallDeadline)
	defer overallCancel()

	var lastErr error
	backoff := b.baseBackoff
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if overallCtx.Err() != nil {
			if lastErr != nil {
				return lastErr
			}
			return overallCtx.Err()
		}

		attemptCtx, attemptCancel := context.WithTimeout(overallCtx, b.attemptTimeout)
		err := sendFn(attemptCtx)
		attemptCancel()
		if err == nil {
			return nil
		}
		lastErr = err

		if stop, termErr := retryTerminalError(parentCtx, overallCtx, err); stop {
			return termErr
		}
		if attempt == maxAttempts-1 {
			return err
		}

		// Equal jitter in [backoff/2, backoff] prevents thundering herds while
		// preserving monotonic exponential growth.
		delay := computeEqualJitterDelay(backoff, jitterFn)
		if sleepErr := sleepFn(overallCtx, delay); sleepErr != nil {
			return sleepErr
		}
		backoff *= 2
		if b.maxBackoff > 0 && backoff > b.maxBackoff {
			backoff = b.maxBackoff
		}
	}
	return lastErr
}
