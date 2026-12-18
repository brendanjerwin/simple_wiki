package v1

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/index/semantic"
	"github.com/brendanjerwin/simple_wiki/internal/observability"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikiidentifiers"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	defaultSemanticLimit            = 10
	maxSemanticLimit                = 50
	defaultSemanticMaxChunksPerPage = 2
	maxSemanticChunksPerPage        = 10
	semanticOverfetchFactor         = 3
	minSemanticOverfetchGroups      = 20
	maxSemanticOverfetchGroups      = 100
	maxPushedFilterPageIDs          = 500
	slowSemanticSearchWarningMs     = int64(1500)
)

// SemanticSearcher is the contract SearchService.SemanticSearch uses to query
// the semantic vector index. Nil means semantic search is disabled/unconfigured.
type SemanticSearcher interface {
	IsReady() bool
	Search(
		ctx context.Context,
		queryText string,
		groupLimit int,
		maxChunksPerPage int,
		minScore *float32,
		includePageIDs []string,
		excludePageIDs []string,
	) (semantic.SearchResult, error)
}

// callerCanReadStrict reports whether the caller in ctx is permitted to read id
// under live wiki.authorization rules. Unlike SearchContent's legacy callerCanRead
// (which treats os.IsNotExist as allowed for in-memory Bleve orphans), this method
// fails closed on every error including os.IsNotExist so deleted pages with stale
// Qdrant chunks never leak content or existence.
func (s *Server) callerCanReadStrict(ctx context.Context, id wikipage.PageIdentifier) bool {
	_, fm, err := s.pageReaderMutator.ReadFrontMatter(id)
	if err != nil {
		if !os.IsNotExist(err) && s.logger != nil {
			s.logger.Error("SemanticSearch failed reading frontmatter for authorization check on %q: %v", id, err)
		}
		return false
	}
	identity := tailscale.IdentityFromContext(ctx)
	return wikipage.Authorize(identity, fm) == nil
}

// SemanticSearch implements the SearchService.SemanticSearch RPC.
func (s *Server) SemanticSearch(ctx context.Context, req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
	ctx, span := observability.Tracer("simple_wiki/grpc").Start(ctx, "SearchService.SemanticSearch")
	defer span.End()

	if s.semanticSearcher == nil {
		err := status.Error(codes.FailedPrecondition, "semantic search is not enabled; use SearchContent for keyword search")
		span.SetStatus(otelcodes.Error, err.Error())
		return nil, err
	}

	limit, maxChunksPerPage, err := validateSemanticSearchRequest(req)
	if err != nil {
		span.SetStatus(otelcodes.Error, err.Error())
		return nil, err
	}

	filters := s.prepareSemanticFilters(req)
	if filters.includeEmpty {
		return &apiv1.SemanticSearchResponse{
			Results:    []*apiv1.SemanticSearchResult{},
			IndexReady: s.semanticSearcher.IsReady(),
		}, nil
	}

	overfetchGroups := min(max(limit*semanticOverfetchFactor, minSemanticOverfetchGroups), maxSemanticOverfetchGroups)
	queryText := strings.TrimSpace(req.GetQuery())
	searchOut, err := s.semanticSearcher.Search(
		ctx, queryText, overfetchGroups, maxChunksPerPage, req.MinScore, filters.pushedInclude, filters.pushedExclude,
	)
	if err != nil {
		mappedErr := s.mapSemanticSearchError(err)
		span.RecordError(mappedErr)
		span.SetStatus(otelcodes.Error, mappedErr.Error())
		return nil, mappedErr
	}

	authStart := time.Now()
	authCache := make(map[wikipage.PageIdentifier]bool)
	results, checkedPageIDs, err := s.filterAndBuildSemanticResults(
		ctx, searchOut.Hits, filters.includeSets, filters.excludedPages, req.GetFrontmatterKeysToReturn(), limit, maxChunksPerPage, authCache,
	)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to convert semantic search results: %v", err)
	}
	searchOut.SearchDurationMs += time.Since(authStart).Milliseconds()

	refilled := false
	if len(results) < limit && len(checkedPageIDs) >= overfetchGroups && ctx.Err() == nil {
		refilled = true
		more, refillEmbedMs, refillSearchMs, refillConvErr := s.refillSemanticResults(
			ctx, queryText, req, overfetchGroups, limit-len(results), maxChunksPerPage,
			filters.pushedInclude, mergeUniqueStrings(filters.pushedExclude, checkedPageIDs),
			filters.includeSets, filters.excludedPages, authCache, len(results),
		)
		if refillConvErr != nil {
			return nil, refillConvErr
		}
		results = append(results, more...)
		searchOut.EmbedDurationMs += refillEmbedMs
		searchOut.SearchDurationMs += refillSearchMs
	}

	s.recordSemanticSearchTelemetry(span, limit, len(results), refilled, searchOut)
	return &apiv1.SemanticSearchResponse{
		Results:          results,
		IndexReady:       searchOut.IndexReady,
		EmbedDurationMs:  searchOut.EmbedDurationMs,
		SearchDurationMs: searchOut.SearchDurationMs,
	}, nil
}

func (s *Server) recordSemanticSearchTelemetry(
	span trace.Span,
	limit int,
	resultsCount int,
	refilled bool,
	searchOut semantic.SearchResult,
) {
	if s.logger != nil && searchOut.SearchDurationMs >= slowSemanticSearchWarningMs {
		s.logger.Warn(
			"SemanticSearch slow query (search_duration_ms=%d, embed_duration_ms=%d, results=%d, refilled=%v)",
			searchOut.SearchDurationMs, searchOut.EmbedDurationMs, resultsCount, refilled,
		)
	}
	span.SetAttributes(
		attribute.Int("semantic.limit", limit),
		attribute.Int("semantic.results_count", resultsCount),
		attribute.Bool("semantic.index_ready", searchOut.IndexReady),
		attribute.Bool("semantic.refilled", refilled),
		attribute.Int64("semantic.embed_duration_ms", searchOut.EmbedDurationMs),
		attribute.Int64("semantic.search_duration_ms", searchOut.SearchDurationMs),
	)
}

type semanticFilterPlan struct {
	includeSets   []map[wikipage.PageIdentifier]bool
	excludedPages map[wikipage.PageIdentifier]bool
	pushedInclude []string
	pushedExclude []string
	includeEmpty  bool
}

func (s *Server) prepareSemanticFilters(req *apiv1.SemanticSearchRequest) semanticFilterPlan {
	includeSets := s.buildIncludeFilterSets(req.GetFrontmatterKeyIncludeFilters())
	excludedPages := s.buildExcludedPagesSet(req.GetFrontmatterKeyExcludeFilters())
	if req.GetExcludeSystemPages() {
		excludedPages = s.addSystemPagesToExcludedSet(excludedPages)
	}
	pushedInclude, includeEmpty := computePushedIncludeIDs(includeSets)
	if includeEmpty {
		return semanticFilterPlan{
			includeSets:   includeSets,
			excludedPages: excludedPages,
			includeEmpty:  true,
		}
	}
	return semanticFilterPlan{
		includeSets:   includeSets,
		excludedPages: excludedPages,
		pushedInclude: pushedInclude,
		pushedExclude: computePushedExcludeIDs(excludedPages),
	}
}

// refillSemanticResults runs at most one bounded refill query excluding pages already
// checked in the initial pass when live authorization drops results below limit.
func (s *Server) refillSemanticResults(
	ctx context.Context,
	queryText string,
	req *apiv1.SemanticSearchRequest,
	overfetchGroups int,
	remainingLimit int,
	maxChunksPerPage int,
	pushedInclude []string,
	refillExclude []string,
	includeFilterSets []map[wikipage.PageIdentifier]bool,
	excludedPages map[wikipage.PageIdentifier]bool,
	authCache map[wikipage.PageIdentifier]bool,
	initialCount int,
) (results []*apiv1.SemanticSearchResult, embedDurationMs int64, searchDurationMs int64, err error) {
	refillOut, refillErr := s.semanticSearcher.Search(
		ctx,
		queryText,
		overfetchGroups,
		maxChunksPerPage,
		req.MinScore,
		pushedInclude,
		refillExclude,
	)
	if refillErr != nil {
		if s.logger != nil {
			s.logger.Warn("SemanticSearch refill query failed, returning %d initial results: %v", initialCount, refillErr)
		}
		return nil, 0, 0, nil
	}
	authStart := time.Now()
	more, _, convErr := s.filterAndBuildSemanticResults(
		ctx,
		refillOut.Hits,
		includeFilterSets,
		excludedPages,
		req.GetFrontmatterKeysToReturn(),
		remainingLimit,
		maxChunksPerPage,
		authCache,
	)
	if convErr != nil {
		return nil, 0, 0, status.Errorf(codes.Internal, "failed to convert semantic search refill results: %v", convErr)
	}
	return more, refillOut.EmbedDurationMs, refillOut.SearchDurationMs + time.Since(authStart).Milliseconds(), nil
}

func validateSemanticSearchRequest(req *apiv1.SemanticSearchRequest) (limit int, maxChunksPerPage int, err error) {
	if strings.TrimSpace(req.GetQuery()) == "" {
		return 0, 0, status.Error(codes.InvalidArgument, "query cannot be empty")
	}
	if req.GetLimit() < 0 {
		return 0, 0, status.Error(codes.InvalidArgument, "limit must be >= 0")
	}
	if req.GetMaxChunksPerPage() < 0 {
		return 0, 0, status.Error(codes.InvalidArgument, "max_chunks_per_page must be >= 0")
	}

	limit = int(req.GetLimit())
	if limit == 0 {
		limit = defaultSemanticLimit
	}
	if limit > maxSemanticLimit {
		limit = maxSemanticLimit
	}

	maxChunksPerPage = int(req.GetMaxChunksPerPage())
	if maxChunksPerPage == 0 {
		maxChunksPerPage = defaultSemanticMaxChunksPerPage
	}
	if maxChunksPerPage > maxSemanticChunksPerPage {
		maxChunksPerPage = maxSemanticChunksPerPage
	}

	return limit, maxChunksPerPage, nil
}

func (s *Server) addSystemPagesToExcludedSet(excluded map[wikipage.PageIdentifier]bool) map[wikipage.PageIdentifier]bool {
	sysPages := s.frontmatterIndexQueryer.QueryExactMatch("wiki.system", "true")
	if len(sysPages) == 0 {
		return excluded
	}
	if excluded == nil {
		excluded = make(map[wikipage.PageIdentifier]bool, len(sysPages))
	}
	for _, id := range sysPages {
		excluded[id] = true
	}
	return excluded
}

func computePushedIncludeIDs(filterSets []map[wikipage.PageIdentifier]bool) ([]string, bool) {
	if len(filterSets) == 0 {
		return nil, false
	}
	// Intersect all include sets starting from the first set.
	var matched []string
	for id := range filterSets[0] {
		if matchesAllIncludeFilters(id, filterSets[1:]) {
			matched = append(matched, string(id))
		}
	}
	if len(matched) == 0 {
		return nil, true
	}
	if len(matched) > maxPushedFilterPageIDs {
		return nil, false
	}
	return matched, false
}

func computePushedExcludeIDs(excluded map[wikipage.PageIdentifier]bool) []string {
	if len(excluded) == 0 || len(excluded) > maxPushedFilterPageIDs {
		return nil
	}
	out := make([]string, 0, len(excluded))
	for id := range excluded {
		out = append(out, string(id))
	}
	return out
}

func mergeUniqueStrings(base, extra []string) []string {
	seen := make(map[string]bool, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, s := range base {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range extra {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (s *Server) filterAndBuildSemanticResults(
	ctx context.Context,
	hits []semantic.SearchHit,
	includeFilterSets []map[wikipage.PageIdentifier]bool,
	excludedPages map[wikipage.PageIdentifier]bool,
	fmKeysToReturn []string,
	limit int,
	maxChunksPerPage int,
	authCache map[wikipage.PageIdentifier]bool,
) ([]*apiv1.SemanticSearchResult, []string, error) {
	results := make([]*apiv1.SemanticSearchResult, 0, min(len(hits), limit))
	perPageCount := make(map[wikipage.PageIdentifier]int)
	checkedSet := make(map[string]bool)
	var checkedList []string

	for _, hit := range hits {
		if len(results) >= limit {
			break
		}

		mungedStr, err := wikiidentifiers.MungeIdentifier(hit.PageID)
		if err != nil {
			continue
		}
		mungedID := wikipage.PageIdentifier(mungedStr)
		if !checkedSet[mungedStr] {
			checkedSet[mungedStr] = true
			checkedList = append(checkedList, mungedStr)
		}

		if !matchesAllIncludeFilters(mungedID, includeFilterSets) {
			continue
		}
		if excludedPages[mungedID] {
			continue
		}

		allowed, seenAuth := authCache[mungedID]
		if !seenAuth {
			allowed = s.callerCanReadStrict(ctx, mungedID)
			authCache[mungedID] = allowed
		}
		if !allowed {
			continue
		}

		if perPageCount[mungedID] >= maxChunksPerPage {
			continue
		}
		perPageCount[mungedID]++

		apiRes, convErr := s.buildSemanticSearchResult(hit, mungedID, fmKeysToReturn)
		if convErr != nil {
			return nil, checkedList, convErr
		}
		results = append(results, apiRes)
	}

	return results, checkedList, nil
}

func (s *Server) buildSemanticSearchResult(
	hit semantic.SearchHit,
	mungedID wikipage.PageIdentifier,
	fmKeysToReturn []string,
) (*apiv1.SemanticSearchResult, error) {
	title := s.frontmatterIndexQueryer.GetValue(mungedID, "title")
	if title == "" {
		title = string(mungedID)
	}

	res := &apiv1.SemanticSearchResult{
		Identifier:   string(mungedID),
		Title:        title,
		ChunkText:    hit.Text,
		HeadingPath:  hit.HeadingPath,
		HeadingSlug:  hit.HeadingSlug,
		ChunkOrdinal: int32(hit.Ordinal),
		ChunkCount:   int32(hit.ChunkCount),
		Score:        hit.Score,
	}

	if len(fmKeysToReturn) > 0 {
		res.Frontmatter = make(map[string]string, len(fmKeysToReturn))
		for _, key := range fmKeysToReturn {
			if value := s.frontmatterIndexQueryer.GetValue(mungedID, key); value != "" {
				res.Frontmatter[key] = value
			}
		}
	}

	inventoryCtx, err := s.buildInventoryContext(mungedID)
	if err != nil {
		return nil, err
	}
	res.InventoryContext = inventoryCtx
	return res, nil
}

func (s *Server) mapSemanticSearchError(err error) error {
	if s.logger != nil {
		s.logger.Error("SemanticSearch failed: %v", err)
	}
	switch {
	case errors.Is(err, semantic.ErrDisabled), errors.Is(err, semantic.ErrSchemaMismatch):
		return status.Errorf(codes.FailedPrecondition, "semantic search unavailable due to configuration or schema: %v", err)
	case errors.Is(err, semantic.ErrInvalidInput):
		return status.Errorf(codes.InvalidArgument, "invalid semantic search request: %v", err)
	case errors.Is(err, semantic.ErrDeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return status.Errorf(codes.DeadlineExceeded, "semantic search timed out: %v", err)
	case errors.Is(err, semantic.ErrRateLimited):
		return status.Errorf(codes.ResourceExhausted, "semantic search rate limited upstream: %v", err)
	case errors.Is(err, semantic.ErrUpstreamUnavailable):
		return status.Errorf(codes.Unavailable, "semantic search upstream unavailable: %v", err)
	default:
		return status.Errorf(codes.Unavailable, "semantic search failed: %v", err)
	}
}
