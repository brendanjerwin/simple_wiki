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
	defaultMaxGRPCSendBytes       = 16 * 1024 * 1024 // 16 MB (above grpc-go's 4 MB default for multi-vector matrices)
	targetUpsertBatchBytes        = 2 * 1024 * 1024  // 2 MB estimated vector bytes per sub-batch
	estimatedPayloadOverheadBytes = 256
	defaultScrollPageSize         = 256
	defaultQdrantMaxRetries       = 3
	defaultQdrantRetryBaseBackoff = 100 * time.Millisecond
	defaultQdrantRetryMaxBackoff  = 2 * time.Second
	qdrantErrFormat               = "%w: qdrant %s: %w"

	multiVectorFieldName = "tokens"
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

	mu       sync.RWMutex
	ensured  bool
	ensuredM EmbeddingMode
	ensuredD int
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
			grpc.WithDefaultCallOptions(grpc.MaxCallSendMsgSize(defaultMaxGRPCSendBytes)),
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
	}, nil
}

// EnsureCollection creates the collection and payload indexes if missing, or validates that
// an existing collection matches (mode, dimension). Never drops or overwrites a mismatched collection.
func (s *QdrantStore) EnsureCollection(ctx context.Context, mode EmbeddingMode, dimension int) error {
	if dimension <= 0 {
		return fmt.Errorf("%w: vector dimension must be > 0, got %d", ErrInvalidInput, dimension)
	}

	s.mu.RLock()
	if s.ensured && s.ensuredM == mode && s.ensuredD == dimension {
		s.mu.RUnlock()
		return nil
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ensured {
		if s.ensuredM == mode && s.ensuredD == dimension {
			return nil
		}
		return fmt.Errorf("%w: collection %q initialized with (%s, dim=%d), got (%s, dim=%d)",
			ErrSchemaMismatch, s.collectionName, s.ensuredM, s.ensuredD, mode, dimension)
	}

	callCtx, cancel := s.withIndexTimeout(ctx)
	defer cancel()

	exists, err := s.client.CollectionExists(callCtx, s.collectionName)
	if err != nil {
		return wrapQdrantCallError(callCtx, "CollectionExists", err)
	}

	if !exists {
		if createErr := s.createCollectionLocked(callCtx, mode, dimension); createErr != nil {
			return createErr
		}
	} else {
		info, infoErr := s.client.GetCollectionInfo(callCtx, s.collectionName)
		if infoErr != nil {
			return wrapQdrantCallError(callCtx, "GetCollectionInfo", infoErr)
		}
		if validateErr := ValidateQdrantCollectionSchema(s.collectionName, info, mode, dimension); validateErr != nil {
			return validateErr
		}
	}

	if idxErr := s.ensurePayloadIndexesLocked(callCtx); idxErr != nil {
		return idxErr
	}

	s.ensured = true
	s.ensuredM = mode
	s.ensuredD = dimension
	return nil
}

func (s *QdrantStore) createCollectionLocked(ctx context.Context, mode EmbeddingMode, dimension int) error {
	vecName := vectorFieldName(mode)
	params := &qdrant.VectorParams{
		Size:     uint64(dimension),
		Distance: qdrant.Distance_Cosine,
	}
	if mode == EmbeddingModeMultiVector {
		params.MultivectorConfig = &qdrant.MultiVectorConfig{
			Comparator: qdrant.MultiVectorComparator_MaxSim,
		}
	}

	err := s.client.CreateCollection(ctx, &qdrant.CreateCollection{
		CollectionName: s.collectionName,
		VectorsConfig: qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{
			vecName: params,
		}),
	})
	if err != nil {
		return wrapQdrantCallError(ctx, "CreateCollection", err)
	}
	return nil
}

func (s *QdrantStore) ensurePayloadIndexesLocked(ctx context.Context) error {
	waitTrue := true
	if _, err := s.client.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
		CollectionName: s.collectionName,
		FieldName:      payloadPageID,
		FieldType:      qdrant.FieldType_FieldTypeKeyword.Enum(),
		Wait:           &waitTrue,
	}); err != nil {
		return wrapQdrantError("CreateFieldIndex(page_id)", err)
	}

	if _, err := s.client.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
		CollectionName: s.collectionName,
		FieldName:      payloadChunkOrdinal,
		FieldType:      qdrant.FieldType_FieldTypeInteger.Enum(),
		Wait:           &waitTrue,
	}); err != nil {
		return wrapQdrantError("CreateFieldIndex(chunk_ordinal)", err)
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
func (s *QdrantStore) QueryGroups(ctx context.Context, query VectorQuery) ([]SearchHit, error) {
	callCtx, cancel := s.withQueryTimeout(ctx)
	defer cancel()

	vecName := vectorFieldName(query.Embedding.Mode)
	var qdrantQuery *qdrant.Query
	if query.Embedding.Mode == EmbeddingModeDense {
		qdrantQuery = qdrant.NewQueryDense(query.Embedding.Dense)
	} else {
		qdrantQuery = qdrant.NewQueryMulti(query.Embedding.Multi)
	}

	groupLimit := uint64(max(query.GroupLimit, 1))
	groupSize := uint64(max(query.MaxChunksPerDoc, 1))

	req := &qdrant.QueryPointGroups{
		CollectionName: s.collectionName,
		Query:          qdrantQuery,
		Using:          &vecName,
		GroupBy:        payloadPageID,
		Limit:          &groupLimit,
		GroupSize:      &groupSize,
		ScoreThreshold: query.ScoreThreshold,
		Filter:         buildPageFilter(query.IncludePageIDs, query.ExcludePageIDs),
		WithPayload:    qdrant.NewWithPayloadEnable(true),
		WithVectors:    qdrant.NewWithVectors(false),
	}

	groups, err := s.client.QueryGroups(callCtx, req)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, nil
		}
		return nil, wrapQdrantCallError(callCtx, "QueryGroups", err)
	}

	var hits []SearchHit
	for _, group := range groups {
		for _, pt := range group.GetHits() {
			hits = append(hits, scoredPointToSearchHit(pt))
		}
	}
	return hits, nil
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
	}
	return vecBytes + len(sc.Chunk.Text) + estimatedPayloadOverheadBytes
}

func storedChunkToPointStruct(sc StoredChunk) *qdrant.PointStruct {
	vecName := vectorFieldName(sc.Embedding.Mode)
	var vec *qdrant.Vector
	if sc.Embedding.Mode == EmbeddingModeDense {
		vec = qdrant.NewVectorDense(sc.Embedding.Dense)
	} else {
		vec = qdrant.NewVectorMulti(sc.Embedding.Multi)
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
		Vectors: qdrant.NewVectorsMap(map[string]*qdrant.Vector{vecName: vec}),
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
