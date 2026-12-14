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
	// Interactive chat waits on the search before inference, so total added
	// latency is strictly bounded to 5s overall (3s per attempt, at most 2
	// attempts = 1 initial + 1 retry on transient errors, equal-jitter backoff
	// in [75ms, 150ms]).
	defaultPreInferenceSearchLimit            = 5
	defaultPreInferenceSearchMaxChunksPerPage = 2
	defaultPreInferenceSearchAttemptTimeout   = 3 * time.Second
	defaultPreInferenceSearchOverallDeadline  = 5 * time.Second
	defaultPreInferenceSearchBaseBackoff      = 150 * time.Millisecond
	defaultPreInferenceSearchMaxBackoff       = 300 * time.Millisecond
	defaultPreInferenceSearchMaxAttempts      = 2

	injectedMemoriesHeading        = "## Injected Wiki Memories"
	injectedMemoriesHeadingIntro   = "Before this turn, the harness searched the wiki for context relevant to the user's message and inserted the following chunks as memories:"
	injectedMemoriesHeadingPathSep = " › "

	defaultInjectedMemoriesNotifyAttemptTimeout  = 5 * time.Second
	defaultInjectedMemoriesNotifyOverallDeadline = 15 * time.Second
	defaultInjectedMemoriesNotifyBaseBackoff     = 200 * time.Millisecond
	defaultInjectedMemoriesNotifyMaxBackoff      = 2 * time.Second
	defaultInjectedMemoriesNotifyMaxAttempts     = 4
	maxMemoryErrorRunes                          = 2000
)

// semanticSearcher queries the wiki's SearchService.SemanticSearch RPC.
// Extracted from apiv1connect.SearchServiceClient for testability.
type semanticSearcher interface {
	SemanticSearch(context.Context, *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error)
}

// harnessMemoryInjection is the single source of truth for one interactive turn's
// harness-injected memories. The pre-inference semantic search produces candidate
// results; those selected results become memories upon insertion, and both the
// markdown block inserted into the agent prompt and the chatbuffer.InjectedMemories
// payload disclosed to the chat UI and stored for replay derive directly from this
// struct.
type harnessMemoryInjection struct {
	Query      string
	Chunks     []chatbuffer.InjectedMemoryChunk
	IndexReady *bool
	IsError    bool
	Error      string
}

// buildHarnessMemoryInjection normalizes a SemanticSearchResponse into the
// turn's canonical harnessMemoryInjection, enforcing maxResults total chunks
// and maxPerPage chunks per unique page identifier in rank order.
func buildHarnessMemoryInjection(
	query string,
	resp *apiv1.SemanticSearchResponse,
	maxResults, maxPerPage int,
) harnessMemoryInjection {
	if maxResults <= 0 {
		maxResults = defaultPreInferenceSearchLimit
	}
	if maxPerPage <= 0 {
		maxPerPage = defaultPreInferenceSearchMaxChunksPerPage
	}

	selected := make([]chatbuffer.InjectedMemoryChunk, 0, min(len(resp.GetResults()), maxResults))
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
		selected = append(selected, chatbuffer.InjectedMemoryChunk{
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
		Query:      query,
		Chunks:     selected,
		IndexReady: indexReady,
		IsError:    false,
		Error:      "",
	}
}

// formatPromptBlock renders the exact inserted memory chunks as a clearly
// delimited compact markdown block for injection into the agent's prompt.
// Returns "" when the pre-inference search errored or returned zero results so
// nothing is injected.
func (m harnessMemoryInjection) formatPromptBlock() string {
	if m.IsError || len(m.Chunks) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString(injectedMemoriesHeading)
	sb.WriteString("\n\n")
	sb.WriteString(injectedMemoriesHeadingIntro)

	for _, ch := range m.Chunks {
		sb.WriteString("\n\n")
		title := firstNonEmpty(ch.Title, ch.Identifier)
		sb.WriteString(fmt.Sprintf("### %d. %s", ch.Rank, title))
		if ch.Identifier != "" {
			sb.WriteString(fmt.Sprintf(" (`%s`)", ch.Identifier))
		}
		if len(ch.HeadingPath) > 0 {
			sb.WriteString(" — ")
			sb.WriteString(strings.Join(ch.HeadingPath, injectedMemoriesHeadingPathSep))
		}
		sb.WriteString("\n\n")
		sb.WriteString(ch.ChunkText)
	}

	return sb.String()
}

// toInjectedMemories produces the chatbuffer.InjectedMemories payload emitted
// to the chat stream and stored for replay from the exact same data used by
// formatPromptBlock.
func (m harnessMemoryInjection) toInjectedMemories() chatbuffer.InjectedMemories {
	chunks := make([]chatbuffer.InjectedMemoryChunk, len(m.Chunks))
	for i, ch := range m.Chunks {
		chCopy := ch
		if len(ch.HeadingPath) > 0 {
			chCopy.HeadingPath = append([]string(nil), ch.HeadingPath...)
		}
		chunks[i] = chCopy
	}
	var indexReady *bool
	if m.IndexReady != nil {
		v := *m.IndexReady
		indexReady = &v
	}
	return chatbuffer.InjectedMemories{
		Query:      m.Query,
		Chunks:     chunks,
		IndexReady: indexReady,
		IsError:    m.IsError,
		Error:      m.Error,
	}
}

// searchPreInferenceMemories runs SearchService.SemanticSearch with an explicit
// per-attempt timeout, overall deadline, and jittered backoff retries for
// transient failures, turning the top matching chunks into the turn's
// harnessMemoryInjection payload. No score threshold (MinScore) is set because
// MaxSim scores are ranking-only. Errors never abort the turn — they return an
// errored harnessMemoryInjection so the prompt proceeds without a memory block
// while disclosing the failed attempt. Passing a nil runRetry uses the
// production harness latency budget (3s attempt / 5s overall / max 2 attempts).
func searchPreInferenceMemories(
	parentCtx context.Context,
	searcher semanticSearcher,
	query string,
	limit, maxChunksPerPage int,
	runRetry func(context.Context, func(context.Context) error) error,
) harnessMemoryInjection {
	if searcher == nil {
		return harnessMemoryInjection{
			Query:   query,
			Chunks:  []chatbuffer.InjectedMemoryChunk{},
			IsError: true,
			Error:   "semantic search client not configured",
		}
	}
	if limit <= 0 {
		limit = defaultPreInferenceSearchLimit
	}
	if maxChunksPerPage <= 0 {
		maxChunksPerPage = defaultPreInferenceSearchMaxChunksPerPage
	}
	if runRetry == nil {
		runRetry = preInferenceSearchRetryBudget.run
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
			Query:   query,
			Chunks:  []chatbuffer.InjectedMemoryChunk{},
			IsError: true,
			Error:   truncateRunes(err.Error(), maxMemoryErrorRunes),
		}
	}

	return buildHarnessMemoryInjection(query, resp, limit, maxChunksPerPage)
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

// injectedMemoryChunksToProto converts chatbuffer InjectedMemoryChunk values to proto.
func injectedMemoryChunksToProto(chunks []chatbuffer.InjectedMemoryChunk) []*apiv1.InjectedMemoryChunk {
	out := make([]*apiv1.InjectedMemoryChunk, len(chunks))
	for i, ch := range chunks {
		out[i] = &apiv1.InjectedMemoryChunk{
			Rank:         int32(ch.Rank),
			Identifier:   ch.Identifier,
			Title:        ch.Title,
			Score:        ch.Score,
			ChunkText:    ch.ChunkText,
			HeadingPath:  append([]string(nil), ch.HeadingPath...),
			HeadingSlug:  ch.HeadingSlug,
			ChunkOrdinal: int32(ch.ChunkOrdinal),
			ChunkCount:   int32(ch.ChunkCount),
		}
	}
	return out
}

// isRetryableRPCError reports whether err is a transient transport or server
// error worth retrying for pre-inference SemanticSearch or
// SendInjectedMemoriesNotification delivery.
func isRetryableRPCError(err error) bool {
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
	if !isRetryableRPCError(err) {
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
	preInferenceSearchRetryBudget = retryBudget{
		attemptTimeout:  defaultPreInferenceSearchAttemptTimeout,
		overallDeadline: defaultPreInferenceSearchOverallDeadline,
		baseBackoff:     defaultPreInferenceSearchBaseBackoff,
		maxBackoff:      defaultPreInferenceSearchMaxBackoff,
		maxAttempts:     defaultPreInferenceSearchMaxAttempts,
	}

	injectedMemoriesNotifyRetryBudget = retryBudget{
		attemptTimeout:  defaultInjectedMemoriesNotifyAttemptTimeout,
		overallDeadline: defaultInjectedMemoriesNotifyOverallDeadline,
		baseBackoff:     defaultInjectedMemoriesNotifyBaseBackoff,
		maxBackoff:      defaultInjectedMemoriesNotifyMaxBackoff,
		maxAttempts:     defaultInjectedMemoriesNotifyMaxAttempts,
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
