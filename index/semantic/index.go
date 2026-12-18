package semantic

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brendanjerwin/simple_wiki/internal/observability"
	"github.com/brendanjerwin/simple_wiki/wikiidentifiers"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
)

const (
	defaultMaxBatchChunksMulti = 8
	defaultMaxBatchChunksDense = 16
	defaultSearchLimit         = 10
	defaultMaxChunksPerPage    = 2
	observabilityMetricsPageID = "observability_metrics"
	skippedHashSentinel        = "\x00skipped"
)

// SearchResult captures the outcome and timing telemetry of a semantic search execution.
type SearchResult struct {
	Hits             []SearchHit
	IndexReady       bool
	EmbedDurationMs  int64
	SearchDurationMs int64
}

// BackfillStats summarizes the work performed by a startup backfill or reconciliation pass.
type BackfillStats struct {
	PagesScanned       int
	PagesToIndex       []wikipage.PageIdentifier
	OrphansDeleted     int
	OrphanDeleteErrors int
	PageReadErrors     int
	// SkippedInvalidIdentifiers names pages whose identifiers cannot be normalized,
	// so they can never be embedded. They are reported here instead of counted as
	// read errors: reading them is not what failed.
	SkippedInvalidIdentifiers []wikipage.PageIdentifier
	SkippedReady              bool
}

// Index is a semantic search index operator that chunks wiki pages, requests embeddings
// through OmniRoute, stores points in Qdrant, and serves MaxSim / Cosine semantic queries.
// It implements index.IndexOperator (AddPageToIndex / RemovePageFromIndex).
type Index struct {
	pageReader            wikipage.PageReader
	chunker               *Chunker
	embedder              Embedder
	store                 VectorStore
	defaultScoreThreshold *float32
	maxBatchChunks        int

	baseCtx    context.Context
	cancelFunc context.CancelFunc

	ready atomic.Bool

	hashMu    sync.RWMutex
	hashCache map[string]string // canonicalPageID -> last indexed contentHash

	// Per-page mutexes prevent concurrent Add/Remove for the same page from racing.
	pageLocks sync.Map

	// OTel instruments (graceful no-ops when OTEL_ENABLED=false).
	searchDurationHist metric.Float64Histogram
	indexCounter       metric.Int64Counter
}

// NewIndex creates a new semantic Index wired with explicit collaborators.
// defaultScoreThreshold may be nil when no default cutoff is configured.
func NewIndex(
	pageReader wikipage.PageReader,
	chunker *Chunker,
	embedder Embedder,
	store VectorStore,
	defaultScoreThreshold *float32,
) (*Index, error) {
	if pageReader == nil {
		return nil, fmt.Errorf("%w: pageReader is required", ErrInvalidInput)
	}
	if chunker == nil {
		return nil, fmt.Errorf("%w: chunker is required", ErrInvalidInput)
	}
	if embedder == nil {
		return nil, fmt.Errorf("%w: embedder is required", ErrInvalidInput)
	}
	if store == nil {
		return nil, fmt.Errorf("%w: store is required", ErrInvalidInput)
	}

	batchSize := defaultMaxBatchChunksMulti
	if embedder.Mode() == EmbeddingModeDense {
		batchSize = defaultMaxBatchChunksDense
	}

	baseCtx, cancel := context.WithCancel(context.Background())

	meter := observability.Meter(semanticTracerName)
	searchHist, _ := meter.Float64Histogram(
		"semantic_search_duration_seconds",
		metric.WithDescription("Duration of semantic search queries"),
		metric.WithUnit("s"),
	)
	indexCtr, _ := meter.Int64Counter(
		"semantic_index_operations_total",
		metric.WithDescription("Semantic index add/remove/skip operations"),
		metric.WithUnit("{operation}"),
	)

	var thresholdCopy *float32
	if defaultScoreThreshold != nil {
		v := *defaultScoreThreshold
		thresholdCopy = &v
	}

	return &Index{
		pageReader:            pageReader,
		chunker:               chunker,
		embedder:              embedder,
		store:                 store,
		defaultScoreThreshold: thresholdCopy,
		maxBatchChunks:        batchSize,
		baseCtx:               baseCtx,
		cancelFunc:            cancel,
		hashCache:             make(map[string]string),
		searchDurationHist:    searchHist,
		indexCounter:          indexCtr,
	}, nil
}

// IsReady reports whether startup backfill/reconciliation has completed.
func (idx *Index) IsReady() bool {
	return idx.ready.Load()
}

// MarkReady marks the index ready for serving steady-state queries.
func (idx *Index) MarkReady() {
	idx.ready.Store(true)
}

// Close cancels in-flight indexing contexts and closes the underlying VectorStore.
func (idx *Index) Close() error {
	idx.cancelFunc()
	return idx.store.Close()
}

func (idx *Index) pageMutex(canonicalID string) *sync.Mutex {
	mu, _ := idx.pageLocks.LoadOrStore(canonicalID, &sync.Mutex{})
	if locked, ok := mu.(*sync.Mutex); ok {
		return locked
	}
	return &sync.Mutex{}
}

// AddPageToIndex implements index.IndexOperator. It reads the page, skips opted-out or
// unchanged pages, chunks markdown with heading provenance, embeds chunks via OmniRoute,
// ensures the Qdrant collection schema, upserts new points, and deletes obsolete points.
func (idx *Index) AddPageToIndex(requestedIdentifier wikipage.PageIdentifier) error {
	return idx.AddPageToIndexWithContext(idx.baseCtx, requestedIdentifier)
}

// AddPageToIndexWithContext executes AddPageToIndex with an explicit context.
func (idx *Index) AddPageToIndexWithContext(ctx context.Context, requestedIdentifier wikipage.PageIdentifier) error {
	tracer := observability.Tracer(semanticTracerName)
	ctx, span := tracer.Start(ctx, "semantic.index_page")
	defer span.End()

	mungedID, err := wikiidentifiers.MungeIdentifier(string(requestedIdentifier))
	if err != nil {
		return fmt.Errorf("invalid identifier %q: %w", requestedIdentifier, err)
	}

	mu := idx.pageMutex(mungedID)
	mu.Lock()
	defer mu.Unlock()

	rawMD, fm, exists, err := idx.readPageForIndexing(requestedIdentifier)
	if err != nil {
		return err
	}
	if !exists {
		return idx.removePageLocked(ctx, mungedID)
	}
	if isSkippedPage(mungedID, fm) {
		idx.recordIndexOp(ctx, "opt_out_skip")
		if idx.cachedHashMatches(mungedID, skippedHashSentinel) {
			return nil
		}
		if rmErr := idx.removePageLocked(ctx, mungedID); rmErr != nil {
			return rmErr
		}
		idx.setCachedHash(mungedID, skippedHashSentinel)
		return nil
	}

	chunks, contentHash, err := idx.chunker.ChunkPage(mungedID, string(rawMD), fm)
	if err != nil {
		idx.recordIndexOp(ctx, "chunk_error")
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("semantic indexer chunk %q: %w", mungedID, err)
	}

	if idx.cachedHashMatches(mungedID, contentHash) {
		idx.recordIndexOp(ctx, "skipped_unchanged")
		return nil
	}
	if len(chunks) == 0 {
		if rmErr := idx.removePageLocked(ctx, mungedID); rmErr != nil {
			return rmErr
		}
		idx.setCachedHash(mungedID, contentHash)
		idx.recordIndexOp(ctx, "empty_deleted")
		return nil
	}

	if err := idx.embedAndUpsertChunks(ctx, mungedID, chunks); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	idx.setCachedHash(mungedID, contentHash)
	idx.recordIndexOp(ctx, "upserted")
	return nil
}

func (idx *Index) readPageForIndexing(requestedIdentifier wikipage.PageIdentifier) (wikipage.Markdown, wikipage.FrontMatter, bool, error) {
	identifier, rawMD, err := idx.pageReader.ReadMarkdown(requestedIdentifier)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, false, nil
		}
		return "", nil, false, fmt.Errorf("semantic indexer read markdown %q: %w", requestedIdentifier, err)
	}
	_, fm, err := idx.pageReader.ReadFrontMatter(identifier)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, false, nil
		}
		return "", nil, false, fmt.Errorf("semantic indexer read frontmatter %q: %w", requestedIdentifier, err)
	}
	return rawMD, fm, true, nil
}

func (idx *Index) embedAndUpsertChunks(ctx context.Context, mungedID string, chunks []Chunk) error {
	storedChunks, dim, err := idx.embedChunks(ctx, chunks)
	if err != nil {
		idx.recordIndexOp(ctx, "embed_error")
		return fmt.Errorf("semantic indexer embed %q: %w", mungedID, err)
	}
	if err := idx.store.EnsureCollection(ctx, idx.embedder.Mode(), dim); err != nil {
		idx.recordIndexOp(ctx, "ensure_collection_error")
		return fmt.Errorf("semantic indexer ensure collection for %q: %w", mungedID, err)
	}
	obsoleteIDs, err := idx.findObsoletePointIDs(ctx, mungedID, chunks)
	if err != nil {
		return fmt.Errorf("semantic indexer diff existing points for %q: %w", mungedID, err)
	}
	if err := idx.store.ReplacePageChunks(ctx, mungedID, storedChunks, obsoleteIDs); err != nil {
		idx.recordIndexOp(ctx, "upsert_error")
		return fmt.Errorf("semantic indexer replace chunks for %q: %w", mungedID, err)
	}
	return nil
}

// RemovePageFromIndex implements index.IndexOperator and deletes all points for identifier.
func (idx *Index) RemovePageFromIndex(identifier wikipage.PageIdentifier) error {
	return idx.RemovePageFromIndexWithContext(idx.baseCtx, identifier)
}

// RemovePageFromIndexWithContext removes all points for identifier using ctx.
func (idx *Index) RemovePageFromIndexWithContext(ctx context.Context, identifier wikipage.PageIdentifier) error {
	mungedID := string(identifier)
	if munged, err := wikiidentifiers.MungeIdentifier(string(identifier)); err == nil {
		mungedID = munged
	}
	mu := idx.pageMutex(mungedID)
	mu.Lock()
	defer mu.Unlock()
	return idx.removePageLocked(ctx, mungedID)
}

func (idx *Index) removePageLocked(ctx context.Context, mungedID string) error {
	if err := idx.store.DeletePage(ctx, mungedID); err != nil {
		idx.recordIndexOp(ctx, "delete_error")
		return fmt.Errorf("semantic indexer delete %q: %w", mungedID, err)
	}
	idx.deleteCachedHash(mungedID)
	idx.recordIndexOp(ctx, "deleted")
	return nil
}

func (idx *Index) embedChunks(ctx context.Context, chunks []Chunk) ([]StoredChunk, int, error) {
	stored := make([]StoredChunk, 0, len(chunks))
	dim := 0

	for start := 0; start < len(chunks); start += idx.maxBatchChunks {
		end := min(start+idx.maxBatchChunks, len(chunks))
		batch := chunks[start:end]
		texts := make([]string, len(batch))
		for i, ch := range batch {
			texts[i] = ch.EmbeddingText
		}

		embeddings, err := idx.embedder.Embed(ctx, InputTypeDocument, texts)
		if err != nil {
			return nil, 0, err
		}
		if len(embeddings) != len(batch) {
			return nil, 0, fmt.Errorf("%w: embedder returned %d embeddings for %d chunks", ErrUpstreamUnavailable, len(embeddings), len(batch))
		}

		for i, emb := range embeddings {
			embDim := emb.Dimension()
			if dim == 0 {
				dim = embDim
			} else if embDim != dim {
				return nil, 0, fmt.Errorf("%w: inconsistent embedding dimensions %d vs %d", ErrUpstreamUnavailable, embDim, dim)
			}
			stored = append(stored, StoredChunk{
				Chunk:     batch[i],
				Embedding: emb,
			})
		}
	}

	return stored, dim, nil
}

func (idx *Index) findObsoletePointIDs(ctx context.Context, mungedID string, newChunks []Chunk) ([]string, error) {
	existing, err := idx.store.ScrollPageMetas(ctx, mungedID)
	if err != nil {
		return nil, err
	}
	if len(existing) == 0 {
		return nil, nil
	}

	desired := make(map[string]bool, len(newChunks))
	for _, ch := range newChunks {
		desired[ch.PointID] = true
	}

	var obsolete []string
	for _, meta := range existing {
		if !desired[meta.PointID] {
			obsolete = append(obsolete, meta.PointID)
		}
	}
	return obsolete, nil
}

// PlanBackfill inspects the Qdrant collection and compares it against the current page list.
// When the collection is missing or empty, it returns all pages to enqueue for backfill.
// When the collection already has points, it reconciles content hashes and schema versions,
// deletes offline-removed orphan pages, warms the in-memory hash cache, and returns only
// missing or drifted pages to enqueue.
func (idx *Index) PlanBackfill(ctx context.Context, pageIDs []wikipage.PageIdentifier) (BackfillStats, error) {
	tracer := observability.Tracer(semanticTracerName)
	ctx, span := tracer.Start(ctx, "semantic.plan_backfill")
	defer span.End()

	stats := BackfillStats{PagesScanned: len(pageIDs)}

	// Pages whose identifiers cannot be normalized can never be embedded, in either
	// planning branch below. Report them by name instead of queueing work that every
	// index implementation rejects.
	indexableIDs := make([]wikipage.PageIdentifier, 0, len(pageIDs))
	for _, id := range pageIDs {
		if _, mungeErr := wikiidentifiers.MungeIdentifier(string(id)); mungeErr != nil {
			stats.SkippedInvalidIdentifiers = append(stats.SkippedInvalidIdentifiers, id)
			continue
		}
		indexableIDs = append(indexableIDs, id)
	}

	if ensurer, ok := idx.store.(CollectionLayoutEnsurer); ok {
		if layoutErr := ensurer.EnsureCollectionLayout(ctx, idx.embedder.Mode()); layoutErr != nil {
			span.RecordError(layoutErr)
			span.SetStatus(codes.Error, layoutErr.Error())
			return stats, fmt.Errorf("ensure collection layout: %w", layoutErr)
		}
	}

	exists, hasPoints, err := idx.store.CollectionHasPoints(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return stats, fmt.Errorf("check collection state: %w", err)
	}

	if !exists || !hasPoints {
		for _, id := range indexableIDs {
			if munged, mErr := wikiidentifiers.MungeIdentifier(string(id)); mErr == nil && munged == observabilityMetricsPageID {
				continue
			}
			stats.PagesToIndex = append(stats.PagesToIndex, id)
		}
		if len(stats.PagesToIndex) == 0 {
			stats.SkippedReady = true
		}
		return stats, nil
	}

	storedMetas, err := idx.store.ScrollAllMetas(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return stats, fmt.Errorf("scroll stored point metadata: %w", err)
	}

	idx.reconcileAgainstStoredMetas(ctx, indexableIDs, storedMetas, &stats)
	return stats, nil
}

func (idx *Index) reconcileAgainstStoredMetas(
	ctx context.Context,
	pageIDs []wikipage.PageIdentifier,
	storedMetas []StoredPointMeta,
	stats *BackfillStats,
) {
	byPage := make(map[string][]StoredPointMeta)
	for _, meta := range storedMetas {
		byPage[meta.PageID] = append(byPage[meta.PageID], meta)
	}

	diskSet := make(map[string]bool, len(pageIDs))
	for _, id := range pageIDs {
		mungedID, mungeErr := wikiidentifiers.MungeIdentifier(string(id))
		if mungeErr != nil {
			// Defensive: PlanBackfill already filters unnormalizable identifiers into
			// SkippedInvalidIdentifiers. Reaching this means a caller bypassed it, so
			// count it as the failure it is rather than silently indexing nothing.
			stats.PageReadErrors++
			continue
		}
		diskSet[mungedID] = true

		needsIndex, cachedHash, checkErr := idx.pageNeedsReindex(id, mungedID, byPage[mungedID])
		if checkErr != nil {
			stats.PageReadErrors++
			continue
		}
		if needsIndex {
			stats.PagesToIndex = append(stats.PagesToIndex, id)
		} else if cachedHash != "" {
			idx.setCachedHash(mungedID, cachedHash)
		}
	}

	// Purge points whose backing wiki pages no longer exist on disk.
	for storedPageID := range byPage {
		if !diskSet[storedPageID] {
			if idx.store.DeletePage(ctx, storedPageID) != nil {
				stats.OrphanDeleteErrors++
			} else {
				stats.OrphansDeleted++
			}
		}
	}

	if len(stats.PagesToIndex) == 0 {
		stats.SkippedReady = true
	}
}

func isSkippedPage(mungedID string, fm wikipage.FrontMatter) bool {
	return mungedID == observabilityMetricsPageID || IsOptedOut(fm)
}

func (idx *Index) pageNeedsReindex(rawID wikipage.PageIdentifier, mungedID string, metas []StoredPointMeta) (bool, string, error) {
	id, rawMD, err := idx.pageReader.ReadMarkdown(rawID)
	if err != nil {
		return false, "", err
	}
	_, fm, err := idx.pageReader.ReadFrontMatter(id)
	if err != nil {
		return false, "", err
	}
	if isSkippedPage(mungedID, fm) {
		if len(metas) > 0 {
			return true, "", nil
		}
		return false, skippedHashSentinel, nil
	}

	chunks, contentHash, err := idx.chunker.ChunkPage(mungedID, string(rawMD), fm)
	if err != nil {
		return false, "", err
	}
	if len(chunks) == 0 {
		return len(metas) > 0, contentHash, nil
	}
	if len(metas) != len(chunks) {
		return true, "", nil
	}

	storedByID := make(map[string]StoredPointMeta, len(metas))
	for _, m := range metas {
		storedByID[m.PointID] = m
	}
	for _, ch := range chunks {
		m, ok := storedByID[ch.PointID]
		if !ok || m.ContentHash != contentHash || m.SchemaVersion != SchemaVersion || m.ChunkCount != len(chunks) {
			return true, "", nil
		}
	}
	return false, contentHash, nil
}

// Search embeds queryText via OmniRoute (input_type: query) and queries Qdrant grouped by page.
func (idx *Index) Search(
	ctx context.Context,
	queryText string,
	groupLimit int,
	maxChunksPerPage int,
	minScore *float32,
	includePageIDs []string,
	excludePageIDs []string,
) (SearchResult, error) {
	startTotal := time.Now()
	tracer := observability.Tracer(semanticTracerName)
	ctx, span := tracer.Start(ctx, "semantic.search")
	defer span.End()

	if groupLimit <= 0 {
		groupLimit = defaultSearchLimit
	}
	if maxChunksPerPage <= 0 {
		maxChunksPerPage = defaultMaxChunksPerPage
	}

	embedStart := time.Now()
	embeddings, err := idx.embedder.Embed(ctx, InputTypeQuery, []string{queryText})
	embedMs := time.Since(embedStart).Milliseconds()
	span.SetAttributes(attribute.Int64("semantic.embed_duration_ms", embedMs))
	if err != nil {
		idx.recordSearchDuration(ctx, startTotal, "embed_error")
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return SearchResult{}, fmt.Errorf("embed semantic query: %w", err)
	}
	if len(embeddings) != 1 {
		idx.recordSearchDuration(ctx, startTotal, "embed_error")
		return SearchResult{}, fmt.Errorf("%w: expected 1 query embedding, got %d", ErrUpstreamUnavailable, len(embeddings))
	}

	effectiveThreshold := minScore
	if effectiveThreshold == nil {
		effectiveThreshold = idx.defaultScoreThreshold
	}

	storeStart := time.Now()
	hits, err := idx.store.QueryGroups(ctx, VectorQuery{
		Embedding:       embeddings[0],
		GroupLimit:      groupLimit,
		MaxChunksPerDoc: maxChunksPerPage,
		IncludePageIDs:  includePageIDs,
		ExcludePageIDs:  excludePageIDs,
		ScoreThreshold:  effectiveThreshold,
	})
	storeMs := time.Since(storeStart).Milliseconds()
	span.SetAttributes(attribute.Int64("semantic.search_duration_ms", storeMs))
	if err != nil {
		idx.recordSearchDuration(ctx, startTotal, "store_error")
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return SearchResult{}, fmt.Errorf("query vector store: %w", err)
	}

	idx.recordSearchDuration(ctx, startTotal, "ok")
	return SearchResult{
		Hits:             hits,
		IndexReady:       idx.IsReady(),
		EmbedDurationMs:  embedMs,
		SearchDurationMs: storeMs,
	}, nil
}

func (idx *Index) cachedHashMatches(mungedID, hash string) bool {
	idx.hashMu.RLock()
	defer idx.hashMu.RUnlock()
	cached, ok := idx.hashCache[mungedID]
	return ok && cached == hash
}

func (idx *Index) setCachedHash(mungedID, hash string) {
	idx.hashMu.Lock()
	defer idx.hashMu.Unlock()
	idx.hashCache[mungedID] = hash
}

func (idx *Index) deleteCachedHash(mungedID string) {
	idx.hashMu.Lock()
	defer idx.hashMu.Unlock()
	delete(idx.hashCache, mungedID)
}

func (idx *Index) recordIndexOp(ctx context.Context, outcome string) {
	if idx.indexCounter == nil {
		return
	}
	idx.indexCounter.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", outcome)))
}

func (idx *Index) recordSearchDuration(ctx context.Context, start time.Time, outcome string) {
	if idx.searchDurationHist == nil {
		return
	}
	idx.searchDurationHist.Record(
		ctx, time.Since(start).Seconds(),
		metric.WithAttributes(
			attribute.String("mode", string(idx.embedder.Mode())),
			attribute.String("outcome", outcome),
		),
	)
}
