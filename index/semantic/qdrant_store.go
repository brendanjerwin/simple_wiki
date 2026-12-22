package semantic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qdrant/go-client/qdrant"
	"go.opentelemetry.io/otel"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	// DefaultQdrantQueryTimeout is the default overall deadline budget for Qdrant semantic search queries.
	DefaultQdrantQueryTimeout = 10 * time.Second
	// DefaultQdrantIndexTimeout is the default overall deadline budget for Qdrant indexing, deletion, and scroll operations.
	DefaultQdrantIndexTimeout = 30 * time.Second

	defaultQdrantGRPCPort         = 6334
	maxTCPPort                    = 65535
	defaultMaxGRPCMsgBytes        = 16 * 1024 * 1024 // 16 MB (above grpc-go's 4 MB default for multi-vector matrices)
	targetUpsertBatchBytes        = 2 * 1024 * 1024  // 2 MB estimated vector bytes per sub-batch
	estimatedPayloadOverheadBytes = 256
	defaultScrollPageSize         = 256
	defaultQdrantMaxRetries       = 3
	defaultQdrantRetryBaseBackoff = 100 * time.Millisecond
	defaultQdrantRetryMaxBackoff  = 2 * time.Second
	qdrantErrFormat               = "%w: qdrant %s: %w"

	// Explicit Qdrant optimizer defaults chosen for wiki-sized corpora:
	// - DefaultSegmentNumber=2 avoids spawning 8 segments on an 8-core host under
	//   smaller container CPU quotas while keeping write/merge concurrency clean.
	// - MultiVectorIndexingThresholdKB=20000 (20 MB ≈ ~90 multivector chunks) keeps
	//   every steady-state corpus segment HNSW-indexed on tokens_mean while avoiding
	//   segment-rewrite churn on every single-page edit.
	// - DenseIndexingThresholdKB=1000 (1 MB ≈ ~2,000 128-d dense chunks) ensures
	//   small dense-only corpora also build HNSW promptly.
	defaultQdrantSegmentNumber      = uint64(2)
	defaultMultiVectorIndexThreshKB = uint64(20000)
	defaultDenseIndexThreshKB       = uint64(1000)
	disabledHNSWM                   = uint64(0)
	disabledIndexingThresholdKB     = uint64(0)

	// Legacy v1 -> v2 zero-reembed collection migration parameters.
	defaultQdrantMigrationTimeout = 10 * time.Minute
	defaultMigrationBatchSize     = uint32(20)
	v2CollectionSuffix            = "_v2"

	// Stage-1 dense prefetch candidate bounds for two-stage multivector MaxSim search.
	// Benchmarked at 9,346 real wiki chunks: 200 prefetched candidates yields p50 ~217ms,
	// p95 ~462ms, and Recall@5 0.925 / Recall@10 0.931 vs exact brute-force MaxSim.
	multiVectorPrefetchFactor   = uint64(5)
	minMultiVectorPrefetchLimit = uint64(150)
	maxMultiVectorPrefetchLimit = uint64(500)

	multiVectorFieldName = "tokens"
	meanVectorFieldName  = "tokens_mean"
	denseVectorFieldName = "dense"

	payloadPageID        = "page_id"
	payloadChunkOrdinal  = "chunk_ordinal"
	payloadChunkCount    = "chunk_count"
	payloadHeadingPath   = "heading_path"
	payloadHeadingSlug   = "heading_slug"
	payloadTags          = "tags"
	payloadChunkText     = "chunk_text"
	payloadContentHash   = "content_hash"
	payloadSchemaVersion = "schema_version"
)

// QdrantStore implements VectorStore over Qdrant's gRPC API using github.com/qdrant/go-client.
type QdrantStore struct {
	client         *qdrant.Client
	collectionName string
	queryTimeout   time.Duration
	indexTimeout   time.Duration

	// stateMu protects only in-memory ensured/prefetch flags and is NEVER held
	// across network I/O so concurrent QueryGroups calls cannot block on startup
	// collection migration. ensureSem serializes EnsureCollection /
	// EnsureCollectionLayout RPCs in a context-aware manner.
	stateMu          sync.RWMutex
	ensured          bool
	ensuredM         EmbeddingMode
	ensuredD         int
	legacyNoPrefetch bool
	ensureSem        chan struct{}
}

// ParseQdrantAddr parses a host[:port] Qdrant gRPC address (including IPv6 or bare hostname,
// defaulting to port 6334 when omitted).
func ParseQdrantAddr(rawAddr string) (host string, port int, err error) {
	addr := strings.TrimSpace(rawAddr)
	if addr == "" {
		return "", 0, fmt.Errorf("%w: qdrant address is required", ErrInvalidInput)
	}
	if strings.Contains(addr, "://") {
		return "", 0, fmt.Errorf("%w: qdrant gRPC address %q must be host:port without URL scheme", ErrInvalidInput, addr)
	}

	h, pStr, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		// Allow bare hostnames / IPs without an explicit port.
		if strings.Contains(addr, ":") && !strings.HasPrefix(addr, "[") {
			return "", 0, fmt.Errorf("%w: invalid qdrant address %q: %w", ErrInvalidInput, addr, splitErr)
		}
		trimmedHost := strings.Trim(addr, "[]")
		if trimmedHost == "" {
			return "", 0, fmt.Errorf("%w: empty qdrant host in %q", ErrInvalidInput, addr)
		}
		return trimmedHost, defaultQdrantGRPCPort, nil
	}

	if strings.TrimSpace(h) == "" {
		return "", 0, fmt.Errorf("%w: empty qdrant host in %q", ErrInvalidInput, addr)
	}
	p, parseErr := strconv.Atoi(pStr)
	if parseErr != nil || p <= 0 || p > maxTCPPort {
		return "", 0, fmt.Errorf("%w: invalid qdrant port %q in %q", ErrInvalidInput, pStr, addr)
	}
	return h, p, nil
}

// NewQdrantStore connects a lazy gRPC Qdrant client for collectionName without blocking startup
// on an immediate network handshake.
func NewQdrantStore(
	addr string,
	apiKey string,
	useTLS bool,
	collectionName string,
	queryTimeout time.Duration,
	indexTimeout time.Duration,
) (*QdrantStore, error) {
	host, port, err := ParseQdrantAddr(addr)
	if err != nil {
		return nil, err
	}
	trimmedCollection := strings.TrimSpace(collectionName)
	if trimmedCollection == "" {
		return nil, fmt.Errorf("%w: qdrant collection name is required", ErrInvalidInput)
	}
	if queryTimeout <= 0 {
		queryTimeout = DefaultQdrantQueryTimeout
	}
	if indexTimeout <= 0 {
		indexTimeout = DefaultQdrantIndexTimeout
	}

	client, err := qdrant.NewClient(&qdrant.Config{
		Host:                   host,
		Port:                   port,
		APIKey:                 apiKey,
		UseTLS:                 useTLS,
		SkipCompatibilityCheck: true,
		RetryConfig: &qdrant.RetryConfig{
			MaxRetries:  defaultQdrantMaxRetries,
			BaseBackoff: defaultQdrantRetryBaseBackoff,
			MaxBackoff:  defaultQdrantRetryMaxBackoff,
		},
		GrpcOptions: []grpc.DialOption{
			grpc.WithDefaultCallOptions(
				grpc.MaxCallSendMsgSize(defaultMaxGRPCMsgBytes),
				grpc.MaxCallRecvMsgSize(defaultMaxGRPCMsgBytes),
			),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create qdrant client for %s:%d: %w", host, port, err)
	}

	return &QdrantStore{
		client:         client,
		collectionName: trimmedCollection,
		queryTimeout:   queryTimeout,
		indexTimeout:   indexTimeout,
		ensureSem:      make(chan struct{}, 1),
	}, nil
}

func (s *QdrantStore) acquireEnsureLock(ctx context.Context) (func(), error) {
	select {
	case s.ensureSem <- struct{}{}:
		return func() { <-s.ensureSem }, nil
	case <-ctx.Done():
		return nil, wrapQdrantError("EnsureCollection(wait)", ctx.Err())
	}
}

func (s *QdrantStore) readEnsuredState() (ensured bool, mode EmbeddingMode, dim int) {
	s.stateMu.RLock()
	ensured, mode, dim = s.ensured, s.ensuredM, s.ensuredD
	s.stateMu.RUnlock()
	return ensured, mode, dim
}

func (s *QdrantStore) setEnsuredState(mode EmbeddingMode, dim int) {
	s.stateMu.Lock()
	s.ensured = true
	s.ensuredM = mode
	s.ensuredD = dim
	s.legacyNoPrefetch = false
	s.stateMu.Unlock()
}

// EnsureCollection creates the collection and payload indexes if missing, or validates that
// an existing collection matches (mode, dimension). Never drops or overwrites a mismatched collection.
func (s *QdrantStore) EnsureCollection(ctx context.Context, mode EmbeddingMode, dimension int) error {
	if dimension <= 0 {
		return fmt.Errorf("%w: vector dimension must be > 0, got %d", ErrInvalidInput, dimension)
	}

	if ensured, ensuredM, ensuredD := s.readEnsuredState(); ensured && ensuredM == mode && ensuredD == dimension {
		return nil
	}

	release, lockErr := s.acquireEnsureLock(ctx)
	if lockErr != nil {
		return lockErr
	}
	defer release()

	if ensured, ensuredM, ensuredD := s.readEnsuredState(); ensured {
		if ensuredM == mode && ensuredD == dimension {
			return nil
		}
		return fmt.Errorf("%w: collection %q initialized with (%s, dim=%d), got (%s, dim=%d)",
			ErrSchemaMismatch, s.collectionName, ensuredM, ensuredD, mode, dimension)
	}

	callCtx, cancel := s.withIndexTimeout(ctx)
	defer cancel()

	exists, err := s.client.CollectionExists(callCtx, s.collectionName)
	if err != nil {
		return wrapQdrantCallError(callCtx, "CollectionExists", err)
	}

	if !exists {
		return s.ensureMissingCollectionLocked(ctx, callCtx, mode, dimension)
	}
	return s.ensureExistingCollectionLocked(ctx, callCtx, mode, dimension)
}

func (s *QdrantStore) ensureMissingCollectionLocked(
	ctx context.Context,
	callCtx context.Context,
	mode EmbeddingMode,
	dimension int,
) error {
	if mode == EmbeddingModeMultiVector {
		recovered, recErr := s.recoverStagingAliasLocked(ctx, dimension)
		if recErr != nil {
			return recErr
		}
		if recovered {
			return nil
		}
	}
	if createErr := s.createCollectionLocked(callCtx, mode, dimension); createErr != nil {
		return createErr
	}
	return s.finalizeEnsureLocked(callCtx, mode, dimension)
}

func (s *QdrantStore) ensureExistingCollectionLocked(
	ctx context.Context,
	callCtx context.Context,
	mode EmbeddingMode,
	dimension int,
) error {
	info, infoErr := s.client.GetCollectionInfo(callCtx, s.collectionName)
	if infoErr != nil {
		return wrapQdrantCallError(callCtx, "GetCollectionInfo", infoErr)
	}
	if validateErr := ValidateQdrantCollectionSchema(s.collectionName, info, mode, dimension); validateErr != nil {
		return validateErr
	}
	if mode == EmbeddingModeMultiVector {
		return s.ensureMultiVectorLayoutLocked(ctx, info, dimension)
	}
	return s.finalizeEnsureLocked(callCtx, mode, dimension)
}

func (s *QdrantStore) finalizeEnsureLocked(callCtx context.Context, mode EmbeddingMode, dimension int) error {
	if idxErr := s.ensurePayloadIndexesForCollectionLocked(callCtx, s.collectionName); idxErr != nil {
		return idxErr
	}
	s.setEnsuredState(mode, dimension)
	return nil
}

func (s *QdrantStore) createCollectionLocked(ctx context.Context, mode EmbeddingMode, dimension int) error {
	return s.createNamedCollectionLocked(ctx, s.collectionName, mode, dimension, defaultIndexingThresholdKB(mode))
}

func defaultIndexingThresholdKB(mode EmbeddingMode) uint64 {
	if mode == EmbeddingModeDense {
		return defaultDenseIndexThreshKB
	}
	return defaultMultiVectorIndexThreshKB
}

func (s *QdrantStore) createNamedCollectionLocked(
	ctx context.Context,
	collectionName string,
	mode EmbeddingMode,
	dimension int,
	indexingThresholdKB uint64,
) error {
	vectors := buildCollectionVectorsMap(mode, dimension)
	defSegs := defaultQdrantSegmentNumber
	err := s.client.CreateCollection(ctx, &qdrant.CreateCollection{
		CollectionName: collectionName,
		VectorsConfig:  qdrant.NewVectorsConfigMap(vectors),
		OptimizersConfig: &qdrant.OptimizersConfigDiff{
			IndexingThreshold:    &indexingThresholdKB,
			DefaultSegmentNumber: &defSegs,
		},
	})
	if err != nil {
		return wrapQdrantCallError(ctx, "CreateCollection", err)
	}
	return nil
}

func buildCollectionVectorsMap(mode EmbeddingMode, dimension int) map[string]*qdrant.VectorParams {
	if mode == EmbeddingModeDense {
		return map[string]*qdrant.VectorParams{
			denseVectorFieldName: {
				Size:     uint64(dimension),
				Distance: qdrant.Distance_Cosine,
			},
		}
	}
	mZero := disabledHNSWM
	payloadMZero := disabledHNSWM
	return map[string]*qdrant.VectorParams{
		multiVectorFieldName: {
			Size:     uint64(dimension),
			Distance: qdrant.Distance_Cosine,
			MultivectorConfig: &qdrant.MultiVectorConfig{
				Comparator: qdrant.MultiVectorComparator_MaxSim,
			},
			HnswConfig: &qdrant.HnswConfigDiff{
				M:        &mZero,
				PayloadM: &payloadMZero,
			},
		},
		meanVectorFieldName: {
			Size:     uint64(dimension),
			Distance: qdrant.Distance_Cosine,
		},
	}
}

func (s *QdrantStore) ensurePayloadIndexesForCollectionLocked(ctx context.Context, collectionName string) error {
	waitTrue := true
	if _, err := s.client.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
		CollectionName: collectionName,
		FieldName:      payloadPageID,
		FieldType:      qdrant.FieldType_FieldTypeKeyword.Enum(),
		Wait:           &waitTrue,
	}); err != nil {
		return wrapQdrantCallError(ctx, "CreateFieldIndex(page_id)", err)
	}

	if _, err := s.client.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
		CollectionName: collectionName,
		FieldName:      payloadChunkOrdinal,
		FieldType:      qdrant.FieldType_FieldTypeInteger.Enum(),
		Wait:           &waitTrue,
	}); err != nil {
		return wrapQdrantCallError(ctx, "CreateFieldIndex(chunk_ordinal)", err)
	}
	return nil
}

// ValidateQdrantCollectionSchema verifies an existing Qdrant collection's vector geometry
// matches the configured embedding mode and dimension.
func ValidateQdrantCollectionSchema(collectionName string, info *qdrant.CollectionInfo, mode EmbeddingMode, dimension int) error {
	vecName := vectorFieldName(mode)
	paramsMap := info.GetConfig().GetParams().GetVectorsConfig().GetParamsMap().GetMap()
	vp, ok := paramsMap[vecName]
	if !ok || vp == nil {
		return fmt.Errorf("%w: collection %q missing named vector %q for mode %s", ErrSchemaMismatch, collectionName, vecName, mode)
	}
	if int(vp.GetSize()) != dimension {
		return fmt.Errorf("%w: collection %q vector %q has dim=%d, expected %d", ErrSchemaMismatch, collectionName, vecName, vp.GetSize(), dimension)
	}
	if mode == EmbeddingModeMultiVector {
		mv := vp.GetMultivectorConfig()
		if mv == nil || mv.GetComparator() != qdrant.MultiVectorComparator_MaxSim {
			return fmt.Errorf("%w: collection %q vector %q is not configured for MaxSim multivector", ErrSchemaMismatch, collectionName, vecName)
		}
	} else if vp.GetMultivectorConfig() != nil {
		return fmt.Errorf("%w: collection %q vector %q is configured as multivector, expected dense", ErrSchemaMismatch, collectionName, vecName)
	}
	return nil
}

// HasIndexedPrefetchSchema reports whether info configures the dense first-stage
// prefetch vector ("tokens_mean") matching dimension alongside "tokens".
func HasIndexedPrefetchSchema(info *qdrant.CollectionInfo, dimension int) bool {
	paramsMap := info.GetConfig().GetParams().GetVectorsConfig().GetParamsMap().GetMap()
	meanVP, ok := paramsMap[meanVectorFieldName]
	if !ok || meanVP == nil {
		return false
	}
	if int(meanVP.GetSize()) != dimension {
		return false
	}
	return meanVP.GetMultivectorConfig() == nil
}

// HasDisabledMultiVectorHNSW reports whether info explicitly disables HNSW graph
// construction (m=0 and payload_m=0) on the "tokens" multivector field.
func HasDisabledMultiVectorHNSW(info *qdrant.CollectionInfo) bool {
	paramsMap := info.GetConfig().GetParams().GetVectorsConfig().GetParamsMap().GetMap()
	tokensVP, ok := paramsMap[multiVectorFieldName]
	if !ok || tokensVP == nil {
		return false
	}
	hnsw := tokensVP.GetHnswConfig()
	if hnsw == nil || hnsw.M == nil || *hnsw.M != disabledHNSWM {
		return false
	}
	return hnsw.PayloadM != nil && *hnsw.PayloadM == disabledHNSWM
}

// EnsureCollectionLayout inspects an existing collection and upgrades legacy
// direct-HNSW multivector schemas to two-stage dense prefetch without re-embedding.
func (s *QdrantStore) EnsureCollectionLayout(ctx context.Context, mode EmbeddingMode) error {
	if mode != EmbeddingModeMultiVector {
		return nil
	}

	if ensured, ensuredM, _ := s.readEnsuredState(); ensured && ensuredM == mode {
		return nil
	}

	release, lockErr := s.acquireEnsureLock(ctx)
	if lockErr != nil {
		return lockErr
	}
	defer release()

	if ensured, ensuredM, _ := s.readEnsuredState(); ensured && ensuredM == mode {
		return nil
	}

	existsCtx, existsCancel := s.withIndexTimeout(ctx)
	exists, err := s.client.CollectionExists(existsCtx, s.collectionName)
	existsCancel()
	if err != nil {
		return wrapQdrantCallError(existsCtx, "CollectionExists", err)
	}

	if !exists {
		_, recErr := s.recoverStagingAliasLocked(ctx, 0)
		return recErr
	}

	infoCtx, infoCancel := s.withIndexTimeout(ctx)
	info, err := s.client.GetCollectionInfo(infoCtx, s.collectionName)
	infoCancel()
	if err != nil {
		return wrapQdrantCallError(infoCtx, "GetCollectionInfo", err)
	}

	dim, err := extractMultiVectorDim(s.collectionName, info)
	if err != nil {
		return err
	}
	return s.ensureMultiVectorLayoutLocked(ctx, info, dim)
}

func extractMultiVectorDim(collectionName string, info *qdrant.CollectionInfo) (int, error) {
	paramsMap := info.GetConfig().GetParams().GetVectorsConfig().GetParamsMap().GetMap()
	vp, ok := paramsMap[multiVectorFieldName]
	if !ok || vp == nil {
		return 0, fmt.Errorf("%w: collection %q missing named vector %q for mode %s",
			ErrSchemaMismatch, collectionName, multiVectorFieldName, EmbeddingModeMultiVector)
	}
	dim := int(vp.GetSize())
	if dim <= 0 {
		return 0, fmt.Errorf("%w: collection %q vector %q has invalid dim=%d",
			ErrSchemaMismatch, collectionName, multiVectorFieldName, dim)
	}
	if err := ValidateQdrantCollectionSchema(collectionName, info, EmbeddingModeMultiVector, dim); err != nil {
		return 0, err
	}
	return dim, nil
}

func (s *QdrantStore) ensureMultiVectorLayoutLocked(ctx context.Context, info *qdrant.CollectionInfo, dim int) error {
	if HasIndexedPrefetchSchema(info, dim) {
		if !HasDisabledMultiVectorHNSW(info) {
			if err := s.disableMultiVectorHNSWLocked(ctx, s.collectionName); err != nil {
				return err
			}
		}
		idxCtx, idxCancel := s.withIndexTimeout(ctx)
		err := s.ensurePayloadIndexesForCollectionLocked(idxCtx, s.collectionName)
		idxCancel()
		if err != nil {
			return err
		}
		s.setEnsuredState(EmbeddingModeMultiVector, dim)
		return nil
	}

	return s.migrateLegacyMultiVectorCollectionLocked(ctx, dim)
}

func (s *QdrantStore) disableMultiVectorHNSWLocked(ctx context.Context, collectionName string) error {
	callCtx, cancel := s.withIndexTimeout(ctx)
	defer cancel()

	mZero := disabledHNSWM
	payloadMZero := disabledHNSWM
	idxThresh := defaultMultiVectorIndexThreshKB
	defSegs := defaultQdrantSegmentNumber
	err := s.client.UpdateCollection(callCtx, &qdrant.UpdateCollection{
		CollectionName: collectionName,
		VectorsConfig: qdrant.NewVectorsConfigDiffMap(map[string]*qdrant.VectorParamsDiff{
			multiVectorFieldName: {
				HnswConfig: &qdrant.HnswConfigDiff{
					M:        &mZero,
					PayloadM: &payloadMZero,
				},
			},
		}),
		OptimizersConfig: &qdrant.OptimizersConfigDiff{
			IndexingThreshold:    &idxThresh,
			DefaultSegmentNumber: &defSegs,
		},
	})
	if err != nil {
		return wrapQdrantCallError(callCtx, "UpdateCollection(disable_multivector_hnsw)", err)
	}
	return nil
}

func (s *QdrantStore) stagingCollectionName() string {
	return s.collectionName + v2CollectionSuffix
}

// recoverStagingAliasLocked checks whether an earlier migration deleted the legacy
// primary collection right before creating the alias to the already-populated _v2
// collection. If expectedDim > 0, it validates dimension before mutating Qdrant.
func (s *QdrantStore) recoverStagingAliasLocked(ctx context.Context, expectedDim int) (bool, error) {
	stagingName := s.stagingCollectionName()
	existsCtx, existsCancel := s.withIndexTimeout(ctx)
	stagingExists, err := s.client.CollectionExists(existsCtx, stagingName)
	existsCancel()
	if err != nil {
		return false, wrapQdrantCallError(existsCtx, "CollectionExists(staging)", err)
	}
	if !stagingExists {
		return false, nil
	}

	infoCtx, infoCancel := s.withIndexTimeout(ctx)
	stagingInfo, err := s.client.GetCollectionInfo(infoCtx, stagingName)
	infoCancel()
	if err != nil {
		return false, wrapQdrantCallError(infoCtx, "GetCollectionInfo(staging)", err)
	}
	dim, err := extractMultiVectorDim(stagingName, stagingInfo)
	if err != nil {
		return false, err
	}
	if expectedDim > 0 && dim != expectedDim {
		return false, fmt.Errorf("%w: staging collection %q has dim=%d, expected %d",
			ErrSchemaMismatch, stagingName, dim, expectedDim)
	}
	if !HasIndexedPrefetchSchema(stagingInfo, dim) {
		return false, fmt.Errorf("%w: staging collection %q lacks %q vector", ErrSchemaMismatch, stagingName, meanVectorFieldName)
	}

	// Ensure staging has indexing enabled, multivector HNSW disabled, and payload indexes
	// before exposing it under the primary alias.
	if err := s.disableMultiVectorHNSWLocked(ctx, stagingName); err != nil {
		return false, err
	}
	idxCtx, idxCancel := s.withIndexTimeout(ctx)
	idxErr := s.ensurePayloadIndexesForCollectionLocked(idxCtx, stagingName)
	idxCancel()
	if idxErr != nil {
		return false, idxErr
	}

	aliasCtx, aliasCancel := s.withIndexTimeout(ctx)
	aliasErr := s.client.CreateAlias(aliasCtx, s.collectionName, stagingName)
	aliasCancel()
	if aliasErr != nil {
		return false, wrapQdrantCallError(aliasCtx, "CreateAlias(recover)", aliasErr)
	}

	s.setEnsuredState(EmbeddingModeMultiVector, dim)
	return true, nil
}

// migrateLegacyMultiVectorCollectionLocked upgrades a legacy v1 multivector collection
// ("tokens" only) to a v2 two-stage collection ("tokens" m=0/payload_m=0 + "tokens_mean"
// dense HNSW) with zero re-embedding calls, then swaps an alias under s.collectionName.
func (s *QdrantStore) migrateLegacyMultiVectorCollectionLocked(ctx context.Context, dim int) error {
	migCtx, migCancel := context.WithTimeout(ctx, defaultQdrantMigrationTimeout)
	defer migCancel()

	stagingName := s.stagingCollectionName()
	if err := s.prepareMigrationStagingLocked(migCtx, stagingName, dim); err != nil {
		return err
	}
	if err := s.copyLegacyPointsToStagingLocked(migCtx, stagingName); err != nil {
		return err
	}
	if err := s.enableStagingIndexingLocked(migCtx, stagingName); err != nil {
		return err
	}
	if err := s.verifyMigrationCountsLocked(migCtx, stagingName); err != nil {
		return err
	}
	if err := s.swapLegacyToStagingAliasLocked(migCtx, stagingName); err != nil {
		return err
	}

	s.setEnsuredState(EmbeddingModeMultiVector, dim)
	return nil
}

func (s *QdrantStore) prepareMigrationStagingLocked(migCtx context.Context, stagingName string, dim int) error {
	existsCtx, existsCancel := s.withIndexTimeout(migCtx)
	stagingExists, err := s.client.CollectionExists(existsCtx, stagingName)
	existsCancel()
	if err != nil {
		return wrapQdrantCallError(existsCtx, "CollectionExists(staging)", err)
	}

	if !stagingExists {
		createCtx, createCancel := s.withIndexTimeout(migCtx)
		createErr := s.createNamedCollectionLocked(createCtx, stagingName, EmbeddingModeMultiVector, dim, disabledIndexingThresholdKB)
		createCancel()
		if createErr != nil {
			return createErr
		}
	} else {
		infoCtx, infoCancel := s.withIndexTimeout(migCtx)
		info, infoErr := s.client.GetCollectionInfo(infoCtx, stagingName)
		infoCancel()
		if infoErr != nil {
			return wrapQdrantCallError(infoCtx, "GetCollectionInfo(staging)", infoErr)
		}
		if err := ValidateQdrantCollectionSchema(stagingName, info, EmbeddingModeMultiVector, dim); err != nil {
			return err
		}
		if !HasIndexedPrefetchSchema(info, dim) {
			return fmt.Errorf("%w: existing staging collection %q lacks %q vector", ErrSchemaMismatch, stagingName, meanVectorFieldName)
		}
	}

	idxCtx, idxCancel := s.withIndexTimeout(migCtx)
	idxErr := s.ensurePayloadIndexesForCollectionLocked(idxCtx, stagingName)
	idxCancel()
	return idxErr
}

func (s *QdrantStore) copyLegacyPointsToStagingLocked(migCtx context.Context, stagingName string) error {
	batchLimit := defaultMigrationBatchSize
	var offset *qdrant.PointId
	for {
		scrollCtx, scrollCancel := s.withIndexTimeout(migCtx)
		pts, nextOff, err := s.client.ScrollAndOffset(scrollCtx, &qdrant.ScrollPoints{
			CollectionName: s.collectionName,
			Limit:          &batchLimit,
			Offset:         offset,
			WithVectors:    qdrant.NewWithVectors(true),
			WithPayload:    qdrant.NewWithPayloadEnable(true),
		})
		scrollCancel()
		if err != nil {
			return wrapQdrantCallError(scrollCtx, "ScrollAndOffset(migrate)", err)
		}
		if len(pts) == 0 {
			break
		}

		batch := convertRetrievedPointsForV2(pts)
		waitTrue := true
		for _, subBatch := range splitPointStructBatches(batch, targetUpsertBatchBytes) {
			upsertCtx, upsertCancel := s.withIndexTimeout(migCtx)
			_, upsertErr := s.client.Upsert(upsertCtx, &qdrant.UpsertPoints{
				CollectionName: stagingName,
				Wait:           &waitTrue,
				Points:         subBatch,
			})
			upsertCancel()
			if upsertErr != nil {
				return wrapQdrantCallError(upsertCtx, "Upsert(migrate)", upsertErr)
			}
		}

		if nextOff == nil {
			break
		}
		offset = nextOff
	}
	return nil
}

func splitPointStructBatches(points []*qdrant.PointStruct, maxBatchBytes int) [][]*qdrant.PointStruct {
	if len(points) == 0 {
		return nil
	}
	if maxBatchBytes <= 0 {
		return [][]*qdrant.PointStruct{points}
	}
	var batches [][]*qdrant.PointStruct
	var current []*qdrant.PointStruct
	currentBytes := 0
	for _, pt := range points {
		est := estimatePointStructBytes(pt)
		if len(current) > 0 && currentBytes+est > maxBatchBytes {
			batches = append(batches, current)
			current = nil
			currentBytes = 0
		}
		current = append(current, pt)
		currentBytes += est
	}
	if len(current) > 0 {
		batches = append(batches, current)
	}
	return batches
}

func estimatePointStructBytes(pt *qdrant.PointStruct) int {
	const bytesPerFloat32 = 4
	total := estimatedPayloadOverheadBytes
	named := pt.GetVectors().GetVectors().GetVectors()
	for _, vec := range named {
		if dense := vec.GetDense(); dense != nil {
			total += len(dense.GetData()) * bytesPerFloat32
		}
		if mv := vec.GetMultiDense(); mv != nil {
			for _, tok := range mv.GetVectors() {
				total += len(tok.GetData()) * bytesPerFloat32
			}
		}
	}
	return total
}

func convertRetrievedPointsForV2(pts []*qdrant.RetrievedPoint) []*qdrant.PointStruct {
	batch := make([]*qdrant.PointStruct, 0, len(pts))
	for _, pt := range pts {
		tokens := extractRetrievedMultiVector(pt)
		if len(tokens) == 0 {
			continue
		}
		vecMap := map[string]*qdrant.Vector{
			multiVectorFieldName: qdrant.NewVectorMulti(tokens),
		}
		if meanVec := MeanPoolNormalize(tokens); len(meanVec) > 0 {
			vecMap[meanVectorFieldName] = qdrant.NewVectorDense(meanVec)
		}
		batch = append(batch, &qdrant.PointStruct{
			Id:      pt.GetId(),
			Vectors: qdrant.NewVectorsMap(vecMap),
			Payload: pt.GetPayload(),
		})
	}
	return batch
}

func extractRetrievedMultiVector(pt *qdrant.RetrievedPoint) [][]float32 {
	named := pt.GetVectors().GetVectors().GetVectors()
	mv := named[multiVectorFieldName].GetMultiVector()
	if mv == nil || len(mv.GetVectors()) == 0 {
		return nil
	}
	tokens := make([][]float32, len(mv.GetVectors()))
	for i, v := range mv.GetVectors() {
		tokens[i] = v.GetData()
	}
	return tokens
}

func (s *QdrantStore) enableStagingIndexingLocked(migCtx context.Context, stagingName string) error {
	callCtx, cancel := s.withIndexTimeout(migCtx)
	defer cancel()

	idxThresh := defaultMultiVectorIndexThreshKB
	defSegs := defaultQdrantSegmentNumber
	err := s.client.UpdateCollection(callCtx, &qdrant.UpdateCollection{
		CollectionName: stagingName,
		OptimizersConfig: &qdrant.OptimizersConfigDiff{
			IndexingThreshold:    &idxThresh,
			DefaultSegmentNumber: &defSegs,
		},
	})
	if err != nil {
		return wrapQdrantCallError(callCtx, "UpdateCollection(enable_staging_indexing)", err)
	}
	return nil
}

func (s *QdrantStore) verifyMigrationCountsLocked(migCtx context.Context, stagingName string) error {
	exactTrue := true

	srcCtx, srcCancel := s.withIndexTimeout(migCtx)
	srcCount, err := s.client.Count(srcCtx, &qdrant.CountPoints{
		CollectionName: s.collectionName,
		Exact:          &exactTrue,
	})
	srcCancel()
	if err != nil {
		return wrapQdrantCallError(srcCtx, "Count(migrate_source)", err)
	}

	dstCtx, dstCancel := s.withIndexTimeout(migCtx)
	dstCount, err := s.client.Count(dstCtx, &qdrant.CountPoints{
		CollectionName: stagingName,
		Exact:          &exactTrue,
	})
	dstCancel()
	if err != nil {
		return wrapQdrantCallError(dstCtx, "Count(migrate_staging)", err)
	}

	if dstCount < srcCount {
		return fmt.Errorf("%w: migration count verification failed for %q: staging %q has %d points, source has %d",
			ErrUpstreamUnavailable, s.collectionName, stagingName, dstCount, srcCount)
	}
	return nil
}

func (s *QdrantStore) swapLegacyToStagingAliasLocked(migCtx context.Context, stagingName string) error {
	delCtx, delCancel := s.withIndexTimeout(migCtx)
	delErr := s.client.DeleteCollection(delCtx, s.collectionName)
	delCancel()
	if delErr != nil {
		return wrapQdrantCallError(delCtx, "DeleteCollection(migrate_swap)", delErr)
	}

	aliasCtx, aliasCancel := s.withIndexTimeout(migCtx)
	aliasErr := s.client.CreateAlias(aliasCtx, s.collectionName, stagingName)
	aliasCancel()
	if aliasErr != nil {
		return wrapQdrantCallError(aliasCtx, "CreateAlias(migrate_swap)", aliasErr)
	}
	return nil
}

// CollectionHasPoints reports whether the collection exists and contains at least one point.
func (s *QdrantStore) CollectionHasPoints(ctx context.Context) (exists bool, hasPoints bool, err error) {
	callCtx, cancel := s.withIndexTimeout(ctx)
	defer cancel()

	exists, err = s.client.CollectionExists(callCtx, s.collectionName)
	if err != nil {
		return false, false, wrapQdrantCallError(callCtx, "CollectionExists", err)
	}
	if !exists {
		return false, false, nil
	}

	exact := false
	count, err := s.client.Count(callCtx, &qdrant.CountPoints{
		CollectionName: s.collectionName,
		Exact:          &exact,
	})
	if err != nil {
		return true, false, wrapQdrantCallError(callCtx, "Count", err)
	}
	return true, count > 0, nil
}

// ScrollAllMetas returns metadata for every point in the collection without fetching vectors.
func (s *QdrantStore) ScrollAllMetas(ctx context.Context) ([]StoredPointMeta, error) {
	return s.scrollMetas(ctx, nil)
}

// ScrollPageMetas returns metadata for all points belonging to pageID without fetching vectors.
func (s *QdrantStore) ScrollPageMetas(ctx context.Context, pageID string) ([]StoredPointMeta, error) {
	filter := &qdrant.Filter{
		Must: []*qdrant.Condition{
			qdrant.NewMatchKeyword(payloadPageID, pageID),
		},
	}
	return s.scrollMetas(ctx, filter)
}

func (s *QdrantStore) scrollMetas(ctx context.Context, filter *qdrant.Filter) ([]StoredPointMeta, error) {
	callCtx, cancel := s.withIndexTimeout(ctx)
	defer cancel()

	limit := uint32(defaultScrollPageSize)
	iter := s.client.ScrollAll(callCtx, &qdrant.ScrollPoints{
		CollectionName: s.collectionName,
		Filter:         filter,
		Limit:          &limit,
		WithVectors:    qdrant.NewWithVectors(false),
		WithPayload: qdrant.NewWithPayloadInclude(
			payloadPageID,
			payloadChunkOrdinal,
			payloadChunkCount,
			payloadContentHash,
			payloadSchemaVersion,
		),
	})

	var metas []StoredPointMeta
	for {
		batch, err := iter.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, wrapQdrantCallError(callCtx, "ScrollAll", err)
		}
		for _, pt := range batch {
			metas = append(metas, pointToStoredMeta(pt))
		}
	}
	return metas, nil
}

// ReplacePageChunks upserts the page's new chunks in byte-capped sub-batches and removes obsolete point IDs.
func (s *QdrantStore) ReplacePageChunks(ctx context.Context, _ string, chunks []StoredChunk, deletePointIDs []string) error {
	callCtx, cancel := s.withIndexTimeout(ctx)
	defer cancel()

	waitTrue := true
	batches := SplitUpsertBatches(chunks, targetUpsertBatchBytes)
	for _, batch := range batches {
		points := make([]*qdrant.PointStruct, len(batch))
		for i, sc := range batch {
			points[i] = storedChunkToPointStruct(sc)
		}
		if _, err := s.client.Upsert(callCtx, &qdrant.UpsertPoints{
			CollectionName: s.collectionName,
			Wait:           &waitTrue,
			Points:         points,
		}); err != nil {
			return wrapQdrantCallError(callCtx, "Upsert", err)
		}
	}

	if len(deletePointIDs) > 0 {
		ids := make([]*qdrant.PointId, len(deletePointIDs))
		for i, id := range deletePointIDs {
			ids[i] = qdrant.NewIDUUID(id)
		}
		if _, err := s.client.Delete(callCtx, &qdrant.DeletePoints{
			CollectionName: s.collectionName,
			Wait:           &waitTrue,
			Points:         qdrant.NewPointsSelectorIDs(ids),
		}); err != nil {
			return wrapQdrantCallError(callCtx, "Delete(obsolete)", err)
		}
	}
	return nil
}

// DeletePage removes all points belonging to pageID from the collection.
func (s *QdrantStore) DeletePage(ctx context.Context, pageID string) error {
	callCtx, cancel := s.withIndexTimeout(ctx)
	defer cancel()

	waitTrue := true
	_, err := s.client.Delete(callCtx, &qdrant.DeletePoints{
		CollectionName: s.collectionName,
		Wait:           &waitTrue,
		Points: qdrant.NewPointsSelectorFilter(&qdrant.Filter{
			Must: []*qdrant.Condition{
				qdrant.NewMatchKeyword(payloadPageID, pageID),
			},
		}),
	})
	if err != nil {
		if st, ok := status.FromError(err); ok && st.Code() == codes.NotFound {
			return nil
		}
		return wrapQdrantCallError(callCtx, "DeletePage", err)
	}
	return nil
}

// QueryGroups runs a grouped semantic search (grouped by page_id) against Qdrant.
// In multivector mode, it structurally uses two-stage retrieval: a fast dense HNSW
// prefetch over "tokens_mean" followed by exact MaxSim rescoring on "tokens".
func (s *QdrantStore) QueryGroups(ctx context.Context, query VectorQuery) ([]SearchHit, error) {
	callCtx, cancel := s.withQueryTimeout(ctx)
	defer cancel()

	filter := buildPageFilter(query.IncludePageIDs, query.ExcludePageIDs)
	groupLimit := uint64(max(query.GroupLimit, 1))
	groupSize := uint64(max(query.MaxChunksPerDoc, 1))

	req := s.buildQueryGroupsRequest(query, filter, groupLimit, groupSize)
	if s.shouldUseMultiVectorPrefetch(query.Embedding.Mode) {
		attachMultiVectorPrefetch(req, query, filter, groupLimit, groupSize)
	}

	groups, err := s.client.QueryGroups(callCtx, req)
	if err != nil && status.Code(err) == codes.InvalidArgument && len(req.GetPrefetch()) > 0 && !s.isEnsured() {
		if s.isLegacyCollectionWithoutPrefetch(callCtx, query.Embedding.Dimension()) {
			s.markLegacyNoPrefetch()
			directReq := s.buildQueryGroupsRequest(query, filter, groupLimit, groupSize)
			groups, err = s.client.QueryGroups(callCtx, directReq)
		}
	}
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, nil
		}
		return nil, wrapQdrantCallError(callCtx, "QueryGroups", err)
	}

	return decodePointGroupHits(groups), nil
}

func (s *QdrantStore) buildQueryGroupsRequest(
	query VectorQuery,
	filter *qdrant.Filter,
	groupLimit uint64,
	groupSize uint64,
) *qdrant.QueryPointGroups {
	vecName := vectorFieldName(query.Embedding.Mode)
	var qdrantQuery *qdrant.Query
	if query.Embedding.Mode == EmbeddingModeDense {
		qdrantQuery = qdrant.NewQueryDense(query.Embedding.Dense)
	} else {
		qdrantQuery = qdrant.NewQueryMulti(query.Embedding.Multi)
	}
	return &qdrant.QueryPointGroups{
		CollectionName: s.collectionName,
		Query:          qdrantQuery,
		Using:          &vecName,
		GroupBy:        payloadPageID,
		Limit:          &groupLimit,
		GroupSize:      &groupSize,
		ScoreThreshold: query.ScoreThreshold,
		Filter:         filter,
		WithPayload:    qdrant.NewWithPayloadEnable(true),
		WithVectors:    qdrant.NewWithVectors(false),
	}
}

func attachMultiVectorPrefetch(
	req *qdrant.QueryPointGroups,
	query VectorQuery,
	filter *qdrant.Filter,
	groupLimit uint64,
	groupSize uint64,
) {
	meanVec := MeanPoolNormalize(query.Embedding.Multi)
	if len(meanVec) == 0 {
		return
	}
	meanName := meanVectorFieldName
	prefetchLimit := computeMultiVectorPrefetchLimit(groupLimit, groupSize)
	req.Prefetch = []*qdrant.PrefetchQuery{
		{
			Query:  qdrant.NewQueryDense(meanVec),
			Using:  &meanName,
			Filter: filter,
			Limit:  &prefetchLimit,
		},
	}
}

func computeMultiVectorPrefetchLimit(groupLimit, groupSize uint64) uint64 {
	desired := groupLimit * groupSize * multiVectorPrefetchFactor
	if desired < minMultiVectorPrefetchLimit {
		return minMultiVectorPrefetchLimit
	}
	if desired > maxMultiVectorPrefetchLimit {
		return maxMultiVectorPrefetchLimit
	}
	return desired
}

func (s *QdrantStore) shouldUseMultiVectorPrefetch(mode EmbeddingMode) bool {
	if mode != EmbeddingModeMultiVector {
		return false
	}
	s.stateMu.RLock()
	legacy := s.legacyNoPrefetch
	s.stateMu.RUnlock()
	return !legacy
}

func (s *QdrantStore) isEnsured() bool {
	s.stateMu.RLock()
	ensured := s.ensured
	s.stateMu.RUnlock()
	return ensured
}

func (s *QdrantStore) markLegacyNoPrefetch() {
	s.stateMu.Lock()
	if !s.ensured {
		s.legacyNoPrefetch = true
	}
	s.stateMu.Unlock()
}

func (s *QdrantStore) isLegacyCollectionWithoutPrefetch(ctx context.Context, dimension int) bool {
	if dimension <= 0 {
		return false
	}
	info, err := s.client.GetCollectionInfo(ctx, s.collectionName)
	if err != nil {
		return false
	}
	if ValidateQdrantCollectionSchema(s.collectionName, info, EmbeddingModeMultiVector, dimension) != nil {
		return false
	}
	return !HasIndexedPrefetchSchema(info, dimension)
}

func decodePointGroupHits(groups []*qdrant.PointGroup) []SearchHit {
	var hits []SearchHit
	for _, group := range groups {
		for _, pt := range group.GetHits() {
			hits = append(hits, scoredPointToSearchHit(pt))
		}
	}
	return hits
}

// Close closes the underlying gRPC connection pool.
func (s *QdrantStore) Close() error {
	if s.client == nil {
		return nil
	}
	return s.client.Close()
}

func (s *QdrantStore) withIndexTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx = injectTraceMetadata(ctx)
	return context.WithTimeout(ctx, s.indexTimeout)
}

func (s *QdrantStore) withQueryTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx = injectTraceMetadata(ctx)
	return context.WithTimeout(ctx, s.queryTimeout)
}

type grpcMetadataCarrier metadata.MD

func (c grpcMetadataCarrier) Get(key string) string {
	vals := metadata.MD(c).Get(key)
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}

func (c grpcMetadataCarrier) Set(key, val string) {
	metadata.MD(c).Set(key, val)
}

func (c grpcMetadataCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

func injectTraceMetadata(ctx context.Context) context.Context {
	md, ok := metadata.FromOutgoingContext(ctx)
	if ok {
		md = md.Copy()
	} else {
		md = metadata.New(nil)
	}
	otel.GetTextMapPropagator().Inject(ctx, grpcMetadataCarrier(md))
	if len(md) == 0 {
		return ctx
	}
	return metadata.NewOutgoingContext(ctx, md)
}

func vectorFieldName(mode EmbeddingMode) string {
	if mode == EmbeddingModeDense {
		return denseVectorFieldName
	}
	return multiVectorFieldName
}

// SplitUpsertBatches partitions chunks into sub-batches whose estimated binary vector bytes
// stay within maxBatchBytes (always placing at least 1 chunk per batch).
func SplitUpsertBatches(chunks []StoredChunk, maxBatchBytes int) [][]StoredChunk {
	if len(chunks) == 0 {
		return nil
	}
	if maxBatchBytes <= 0 {
		return [][]StoredChunk{chunks}
	}

	var batches [][]StoredChunk
	var current []StoredChunk
	currentBytes := 0
	for _, sc := range chunks {
		est := estimateStoredChunkBytes(sc)
		if len(current) > 0 && currentBytes+est > maxBatchBytes {
			batches = append(batches, current)
			current = nil
			currentBytes = 0
		}
		current = append(current, sc)
		currentBytes += est
	}
	if len(current) > 0 {
		batches = append(batches, current)
	}
	return batches
}

func estimateStoredChunkBytes(sc StoredChunk) int {
	const bytesPerFloat32 = 4
	vecBytes := 0
	if sc.Embedding.Mode == EmbeddingModeDense {
		vecBytes = len(sc.Embedding.Dense) * bytesPerFloat32
	} else {
		for _, tok := range sc.Embedding.Multi {
			vecBytes += len(tok) * bytesPerFloat32
		}
		if len(sc.Embedding.Multi) > 0 {
			vecBytes += len(sc.Embedding.Multi[0]) * bytesPerFloat32 // tokens_mean dense prefetch vector
		}
	}
	return vecBytes + len(sc.Chunk.Text) + estimatedPayloadOverheadBytes
}

func storedChunkToPointStruct(sc StoredChunk) *qdrant.PointStruct {
	vecMap := make(map[string]*qdrant.Vector, 2)
	if sc.Embedding.Mode == EmbeddingModeDense {
		vecMap[denseVectorFieldName] = qdrant.NewVectorDense(sc.Embedding.Dense)
	} else {
		vecMap[multiVectorFieldName] = qdrant.NewVectorMulti(sc.Embedding.Multi)
		if meanVec := MeanPoolNormalize(sc.Embedding.Multi); len(meanVec) > 0 {
			vecMap[meanVectorFieldName] = qdrant.NewVectorDense(meanVec)
		}
	}

	payload := qdrant.NewValueMap(map[string]any{
		payloadPageID:        sc.Chunk.PageID,
		payloadChunkOrdinal:  int64(sc.Chunk.Ordinal),
		payloadChunkCount:    int64(sc.Chunk.ChunkCount),
		payloadHeadingPath:   toAnySlice(sc.Chunk.HeadingPath),
		payloadHeadingSlug:   sc.Chunk.HeadingSlug,
		payloadTags:          toAnySlice(sc.Chunk.Tags),
		payloadChunkText:     sc.Chunk.Text,
		payloadContentHash:   sc.Chunk.ContentHash,
		payloadSchemaVersion: int64(sc.Chunk.SchemaVersion),
	})

	return &qdrant.PointStruct{
		Id:      qdrant.NewIDUUID(sc.Chunk.PointID),
		Vectors: qdrant.NewVectorsMap(vecMap),
		Payload: payload,
	}
}

func toAnySlice(items []string) []any {
	out := make([]any, len(items))
	for i, s := range items {
		out[i] = s
	}
	return out
}

func buildPageFilter(includeIDs, excludeIDs []string) *qdrant.Filter {
	if len(includeIDs) == 0 && len(excludeIDs) == 0 {
		return nil
	}
	f := &qdrant.Filter{}
	if len(includeIDs) > 0 {
		f.Must = []*qdrant.Condition{qdrant.NewMatchKeywords(payloadPageID, includeIDs...)}
	}
	if len(excludeIDs) > 0 {
		f.MustNot = []*qdrant.Condition{qdrant.NewMatchKeywords(payloadPageID, excludeIDs...)}
	}
	return f
}

func pointToStoredMeta(pt *qdrant.RetrievedPoint) StoredPointMeta {
	p := pt.GetPayload()
	return StoredPointMeta{
		PointID:       pt.GetId().GetUuid(),
		PageID:        payloadString(p, payloadPageID),
		Ordinal:       payloadInt(p, payloadChunkOrdinal),
		ChunkCount:    payloadInt(p, payloadChunkCount),
		ContentHash:   payloadString(p, payloadContentHash),
		SchemaVersion: payloadInt(p, payloadSchemaVersion),
	}
}

func scoredPointToSearchHit(pt *qdrant.ScoredPoint) SearchHit {
	p := pt.GetPayload()
	return SearchHit{
		PageID:      payloadString(p, payloadPageID),
		Ordinal:     payloadInt(p, payloadChunkOrdinal),
		ChunkCount:  payloadInt(p, payloadChunkCount),
		HeadingPath: payloadStringList(p, payloadHeadingPath),
		HeadingSlug: payloadString(p, payloadHeadingSlug),
		Tags:        payloadStringList(p, payloadTags),
		Text:        payloadString(p, payloadChunkText),
		Score:       pt.GetScore(),
	}
}

func payloadString(payload map[string]*qdrant.Value, key string) string {
	v, ok := payload[key]
	if !ok || v == nil {
		return ""
	}
	return v.GetStringValue()
}

func payloadInt(payload map[string]*qdrant.Value, key string) int {
	v, ok := payload[key]
	if !ok || v == nil {
		return 0
	}
	return int(v.GetIntegerValue())
}

func payloadStringList(payload map[string]*qdrant.Value, key string) []string {
	v, ok := payload[key]
	if !ok || v == nil {
		return nil
	}
	lv := v.GetListValue()
	if lv == nil {
		return nil
	}
	values := lv.GetValues()
	out := make([]string, 0, len(values))
	for _, elem := range values {
		if elem != nil {
			out = append(out, elem.GetStringValue())
		}
	}
	return out
}

// wrapQdrantCallError classifies a failed RPC against the call's own budget. The
// gRPC client retries transient codes itself, and when the retries consume the
// deadline it surfaces the last attempt's error rather than the context error. Left
// alone, a call that spent its whole budget reports "upstream unavailable", which
// tells a caller to retry later instead of giving up. Caller cancellation is left to
// wrapQdrantError: only an expired budget is reclassified.
//
// The client also abandons a retry whose backoff cannot fit in the remaining
// deadline, surfacing the last attempt's error while the call context is still
// live. That is not an expired budget — the call returned early — so it keeps the
// retryable classification.
func wrapQdrantCallError(callCtx context.Context, op string, err error) error {
	if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf(qdrantErrFormat, ErrDeadlineExceeded, op, errors.Join(err, callCtx.Err()))
	}
	return wrapQdrantError(op, err)
}

func wrapQdrantError(op string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf(qdrantErrFormat, ErrDeadlineExceeded, op, err)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("qdrant %s cancelled: %w", op, err)
	}
	if st, ok := status.FromError(err); ok {
		switch st.Code() {
		case codes.DeadlineExceeded:
			return fmt.Errorf(qdrantErrFormat, ErrDeadlineExceeded, op, err)
		case codes.ResourceExhausted:
			return fmt.Errorf(qdrantErrFormat, ErrRateLimited, op, err)
		case codes.InvalidArgument:
			return fmt.Errorf(qdrantErrFormat, ErrInvalidInput, op, err)
		case codes.Unavailable:
			return fmt.Errorf(qdrantErrFormat, ErrUpstreamUnavailable, op, err)
		default:
			return fmt.Errorf(qdrantErrFormat, ErrUpstreamUnavailable, op, err)
		}
	}
	return fmt.Errorf(qdrantErrFormat, ErrUpstreamUnavailable, op, err)
}
