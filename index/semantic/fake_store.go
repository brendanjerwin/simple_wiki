package semantic

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// FakeVectorStore is an in-memory VectorStore implementation with real MaxSim and Cosine
// scoring, grouping, and filter support for deterministic tests without live Qdrant.
type FakeVectorStore struct {
	mu             sync.RWMutex
	created        bool
	mode           EmbeddingMode
	dimension      int
	points         map[string]StoredChunk
	QueryErr       error
	UpsertErr      error
	DeleteErr      error
	EnsureErr      error
	ScrollErr      error
	EnsureCalls    int
	UpsertCalls    int
	DeleteCalls    int
	QueryCalls     int
}

// NewFakeVectorStore returns an empty in-memory FakeVectorStore.
func NewFakeVectorStore() *FakeVectorStore {
	return &FakeVectorStore{
		points: make(map[string]StoredChunk),
	}
}

// EnsureCollection initializes or validates the in-memory collection schema.
func (f *FakeVectorStore) EnsureCollection(_ context.Context, mode EmbeddingMode, dimension int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.EnsureCalls++
	if f.EnsureErr != nil {
		return f.EnsureErr
	}
	if !f.created {
		f.created = true
		f.mode = mode
		f.dimension = dimension
		return nil
	}
	if f.mode != mode || f.dimension != dimension {
		return fmt.Errorf("%w: existing (%s, dim=%d) != requested (%s, dim=%d)",
			ErrSchemaMismatch, f.mode, f.dimension, mode, dimension)
	}
	return nil
}

// CollectionHasPoints reports whether the collection exists and contains at least one point.
func (f *FakeVectorStore) CollectionHasPoints(_ context.Context) (exists bool, hasPoints bool, err error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.ScrollErr != nil {
		return false, false, f.ScrollErr
	}
	return f.created, len(f.points) > 0, nil
}

// ScrollAllMetas returns metadata for every stored point.
func (f *FakeVectorStore) ScrollAllMetas(_ context.Context) ([]StoredPointMeta, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.ScrollErr != nil {
		return nil, f.ScrollErr
	}
	out := make([]StoredPointMeta, 0, len(f.points))
	for _, sc := range f.points {
		out = append(out, StoredPointMeta{
			PointID:       sc.Chunk.PointID,
			PageID:        sc.Chunk.PageID,
			Ordinal:       sc.Chunk.Ordinal,
			ChunkCount:    sc.Chunk.ChunkCount,
			ContentHash:   sc.Chunk.ContentHash,
			SchemaVersion: sc.Chunk.SchemaVersion,
		})
	}
	return out, nil
}

// ScrollPageMetas returns metadata for points belonging to pageID.
func (f *FakeVectorStore) ScrollPageMetas(_ context.Context, pageID string) ([]StoredPointMeta, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.ScrollErr != nil {
		return nil, f.ScrollErr
	}
	var out []StoredPointMeta
	for _, sc := range f.points {
		if sc.Chunk.PageID == pageID {
			out = append(out, StoredPointMeta{
				PointID:       sc.Chunk.PointID,
				PageID:        sc.Chunk.PageID,
				Ordinal:       sc.Chunk.Ordinal,
				ChunkCount:    sc.Chunk.ChunkCount,
				ContentHash:   sc.Chunk.ContentHash,
				SchemaVersion: sc.Chunk.SchemaVersion,
			})
		}
	}
	return out, nil
}

// ReplacePageChunks upserts the provided chunks and deletes any listed obsolete point IDs.
func (f *FakeVectorStore) ReplacePageChunks(_ context.Context, _ string, chunks []StoredChunk, deletePointIDs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.UpsertCalls++
	if f.UpsertErr != nil {
		return f.UpsertErr
	}
	for _, id := range deletePointIDs {
		delete(f.points, id)
	}
	for _, sc := range chunks {
		f.points[sc.Chunk.PointID] = sc
	}
	return nil
}

// DeletePage deletes all points matching pageID.
func (f *FakeVectorStore) DeletePage(_ context.Context, pageID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.DeleteCalls++
	if f.DeleteErr != nil {
		return f.DeleteErr
	}
	for id, sc := range f.points {
		if sc.Chunk.PageID == pageID {
			delete(f.points, id)
		}
	}
	return nil
}

// QueryGroups scores all matching points using MaxSim or Cosine, groups by PageID,
// caps each group to MaxChunksPerDoc, and returns up to GroupLimit groups flattened in score order.
func (f *FakeVectorStore) QueryGroups(_ context.Context, query VectorQuery) ([]SearchHit, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	f.QueryCalls++
	if f.QueryErr != nil {
		return nil, f.QueryErr
	}
	if !f.created {
		return nil, nil
	}

	includeSet := toStringSet(query.IncludePageIDs)
	excludeSet := toStringSet(query.ExcludePageIDs)

	byPage := make(map[string][]SearchHit)
	for _, sc := range f.points {
		if len(includeSet) > 0 && !includeSet[sc.Chunk.PageID] {
			continue
		}
		if excludeSet[sc.Chunk.PageID] {
			continue
		}

		var score float32
		if query.Embedding.Mode == EmbeddingModeDense {
			score = CosineSimilarity(query.Embedding.Dense, sc.Embedding.Dense)
		} else {
			score = MaxSimScore(query.Embedding.Multi, sc.Embedding.Multi)
		}
		if query.ScoreThreshold != nil && score < *query.ScoreThreshold {
			continue
		}

		byPage[sc.Chunk.PageID] = append(byPage[sc.Chunk.PageID], SearchHit{
			PageID:      sc.Chunk.PageID,
			Ordinal:     sc.Chunk.Ordinal,
			ChunkCount:  sc.Chunk.ChunkCount,
			HeadingPath: cloneStrings(sc.Chunk.HeadingPath),
			HeadingSlug: sc.Chunk.HeadingSlug,
			Tags:        cloneStrings(sc.Chunk.Tags),
			Text:        sc.Chunk.Text,
			Score:       score,
		})
	}

	type pageGroup struct {
		topScore float32
		hits     []SearchHit
	}
	groups := make([]pageGroup, 0, len(byPage))
	maxPerDoc := query.MaxChunksPerDoc
	if maxPerDoc <= 0 {
		maxPerDoc = 1
	}
	for _, hits := range byPage {
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].Score != hits[j].Score {
				return hits[i].Score > hits[j].Score
			}
			return hits[i].Ordinal < hits[j].Ordinal
		})
		if len(hits) > maxPerDoc {
			hits = hits[:maxPerDoc]
		}
		groups = append(groups, pageGroup{topScore: hits[0].Score, hits: hits})
	}

	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].topScore != groups[j].topScore {
			return groups[i].topScore > groups[j].topScore
		}
		return groups[i].hits[0].PageID < groups[j].hits[0].PageID
	})

	if query.GroupLimit > 0 && len(groups) > query.GroupLimit {
		groups = groups[:query.GroupLimit]
	}

	var results []SearchHit
	for _, g := range groups {
		results = append(results, g.hits...)
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].PageID < results[j].PageID
	})
	return results, nil
}

// Close is a no-op for FakeVectorStore.
func (*FakeVectorStore) Close() error {
	return nil
}

// PointCount returns the number of stored points (helper for tests).
func (f *FakeVectorStore) PointCount() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.points)
}

func toStringSet(items []string) map[string]bool {
	if len(items) == 0 {
		return nil
	}
	set := make(map[string]bool, len(items))
	for _, item := range items {
		set[item] = true
	}
	return set
}
