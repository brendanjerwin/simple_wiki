// Package semantic provides a multi-vector (and dense) semantic search index
// backed by OmniRoute embeddings and a Qdrant vector store.
package semantic

import (
	"context"
	"errors"
	"math"
)

// EmbeddingMode determines whether embeddings are multi-vector (ColBERT/mLateOn MaxSim)
// or single-vector dense (Cosine).
type EmbeddingMode string

const (
	// EmbeddingModeMultiVector stores per-token vector matrices scored via MaxSim.
	EmbeddingModeMultiVector EmbeddingMode = "multivector"
	// EmbeddingModeDense stores one single-vector embedding per chunk scored via Cosine.
	EmbeddingModeDense EmbeddingMode = "dense"
)

// InputType differentiates document indexing embeddings from query embeddings.
type InputType string

const (
	// InputTypeDocument is passed when embedding wiki page chunks for storage.
	InputTypeDocument InputType = "document"
	// InputTypeQuery is passed when embedding a user or agent search query.
	InputTypeQuery InputType = "query"
)

// SchemaVersion tracks the chunking and text-extraction pipeline version stamped on stored points.
const SchemaVersion = 1

// Sentinel errors classified by callers (such as gRPC handlers) without string matching.
var (
	ErrDisabled            = errors.New("semantic search is disabled")
	ErrInvalidInput        = errors.New("invalid semantic search input")
	ErrSchemaMismatch      = errors.New("qdrant collection schema mismatch")
	ErrUpstreamUnavailable = errors.New("semantic upstream service unavailable")
	ErrRateLimited         = errors.New("semantic upstream rate limited")
	ErrDeadlineExceeded    = errors.New("semantic upstream deadline exceeded")
)

// Embedding holds either a single dense vector or a multi-vector per-token matrix.
type Embedding struct {
	Mode  EmbeddingMode
	Dense []float32
	Multi [][]float32
}

// Dimension returns the vector dimensionality, or 0 if empty.
func (e Embedding) Dimension() int {
	if e.Mode == EmbeddingModeDense {
		return len(e.Dense)
	}
	if len(e.Multi) == 0 {
		return 0
	}
	return len(e.Multi[0])
}

// Validate verifies the embedding has non-empty, consistent dimensions.
func (e Embedding) Validate() error {
	switch e.Mode {
	case EmbeddingModeDense:
		if len(e.Dense) == 0 {
			return errors.New("dense embedding is empty")
		}
		return nil
	case EmbeddingModeMultiVector:
		if len(e.Multi) == 0 {
			return errors.New("multi-vector embedding has zero token vectors")
		}
		dim := len(e.Multi[0])
		if dim == 0 {
			return errors.New("multi-vector embedding token vector is empty")
		}
		for _, vec := range e.Multi[1:] {
			if len(vec) != dim {
				return errors.New("multi-vector embedding has inconsistent token vector dimensions")
			}
		}
		return nil
	default:
		return errors.New("unknown embedding mode")
	}
}

// MaxSimScore computes late-interaction MaxSim between query token vectors and doc token vectors
// using cosine similarity per token pair. Used by tests and FakeVectorStore.
func MaxSimScore(queryVecs, docVecs [][]float32) float32 {
	if len(queryVecs) == 0 || len(docVecs) == 0 {
		return 0
	}
	var total float64
	for _, qv := range queryVecs {
		best := math.Inf(-1)
		for _, dv := range docVecs {
			sim := float64(CosineSimilarity(qv, dv))
			if sim > best {
				best = sim
			}
		}
		if !math.IsInf(best, -1) {
			total += best
		}
	}
	return float32(total)
}

// CosineSimilarity computes cosine similarity between two equal-length vectors.
func CosineSimilarity(a, b []float32) float32 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		av := float64(a[i])
		bv := float64(b[i])
		dot += av * bv
		normA += av * av
		normB += bv * bv
	}
	denom := math.Sqrt(normA) * math.Sqrt(normB)
	if denom == 0 {
		return 0
	}
	return float32(dot / denom)
}

// MeanPoolNormalize computes the L2-normalized element-wise mean of a multi-vector
// token matrix, yielding a compact dense vector suitable for first-stage HNSW prefetch.
func MeanPoolNormalize(tokens [][]float32) []float32 {
	if len(tokens) == 0 || len(tokens[0]) == 0 {
		return nil
	}
	dim := len(tokens[0])
	sum := make([]float64, dim)
	count := 0
	for _, tok := range tokens {
		if len(tok) != dim {
			continue
		}
		for j, v := range tok {
			sum[j] += float64(v)
		}
		count++
	}
	invCount := 1.0 / float64(count)
	var normSq float64
	for j := range sum {
		sum[j] *= invCount
		normSq += sum[j] * sum[j]
	}
	invNorm := 1.0
	if normSq > 0 {
		invNorm = 1.0 / math.Sqrt(normSq)
	}
	out := make([]float32, dim)
	for j, v := range sum {
		out[j] = float32(v * invNorm)
	}
	return out
}

// Chunk represents a single section-aware chunk produced from a wiki page.
type Chunk struct {
	PointID       string
	PageID        string
	Ordinal       int
	ChunkCount    int
	HeadingPath   []string
	HeadingSlug   string
	Tags          []string
	Text          string // Clean prose stored in Qdrant payload and returned to callers
	EmbeddingText string // Contextualized text sent to the embedder (Title/Section/Tags + Text)
	ContentHash   string
	SchemaVersion int
}

// StoredPointMeta carries lightweight metadata returned by payload-only scrolls
// during reconciliation and incremental page diffs.
type StoredPointMeta struct {
	PointID       string
	PageID        string
	Ordinal       int
	ChunkCount    int
	ContentHash   string
	SchemaVersion int
}

// StoredChunk pairs a Chunk with its computed Embedding for storage upserts.
type StoredChunk struct {
	Chunk     Chunk
	Embedding Embedding
}

// SearchHit represents a single chunk hit returned from the VectorStore.
type SearchHit struct {
	PageID      string
	Ordinal     int
	ChunkCount  int
	HeadingPath []string
	HeadingSlug string
	Tags        []string
	Text        string
	Score       float32
}

// VectorQuery carries the parameters passed to VectorStore.QueryGroups.
type VectorQuery struct {
	Embedding       Embedding
	GroupLimit      int
	MaxChunksPerDoc int
	IncludePageIDs  []string
	ExcludePageIDs  []string
	ScoreThreshold  *float32
}

// Embedder generates embeddings exclusively via OmniRoute.
type Embedder interface {
	Embed(ctx context.Context, inputType InputType, texts []string) ([]Embedding, error)
	Mode() EmbeddingMode
	ModelAlias() string
}

// VectorStore abstracts Qdrant collection management, point mutations, scrolls, and search.
type VectorStore interface {
	EnsureCollection(ctx context.Context, mode EmbeddingMode, dimension int) error
	CollectionHasPoints(ctx context.Context) (exists bool, hasPoints bool, err error)
	ScrollAllMetas(ctx context.Context) ([]StoredPointMeta, error)
	ScrollPageMetas(ctx context.Context, pageID string) ([]StoredPointMeta, error)
	ReplacePageChunks(ctx context.Context, pageID string, chunks []StoredChunk, deletePointIDs []string) error
	DeletePage(ctx context.Context, pageID string) error
	QueryGroups(ctx context.Context, query VectorQuery) ([]SearchHit, error)
	Close() error
}

// CollectionLayoutEnsurer is an optional VectorStore capability invoked during startup
// reconciliation to verify or upgrade an existing collection's indexing layout (such as
// migrating a legacy direct-HNSW multivector collection to two-stage dense prefetch).
type CollectionLayoutEnsurer interface {
	EnsureCollectionLayout(ctx context.Context, mode EmbeddingMode) error
}
