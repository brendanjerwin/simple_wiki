//revive:disable:dot-imports
package semantic_test

import (
	"context"
	"net"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/qdrant/go-client/qdrant"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/brendanjerwin/simple_wiki/index/semantic"
)

const (
	testCollectionName      = "wiki_chunks"
	testMultiVectorDim      = 128
	testDenseVectorDim      = 64
	testMismatchedDim       = 96
	testDefaultGRPCPort     = 6334
	testPointIDOne          = "11111111-1111-5111-8111-111111111111"
	testPointIDTwo          = "22222222-2222-5222-8222-222222222222"
	testPointIDThree        = "33333333-3333-5333-8333-333333333333"
	testBatchTokenCount     = 100
	testBatchTokenDim       = 10
	testBatchMaxBytes       = 5000
	testChunkCountTwo       = 2
	testQueryScoreHigh      = float32(0.91)
	testScoreThresholdValue = float32(0.45)
)

// fakeQdrantGRPCServer holds shared state for the in-process fake Collections and Points
// gRPC services exercised by QdrantStore, recording incoming requests and metadata.
type fakeQdrantGRPCServer struct {
	mu                            sync.Mutex
	collectionExists              bool
	collectionInfo                *qdrant.CollectionInfo
	pointCount                    uint64
	scrollPages                   [][]*qdrant.RetrievedPoint
	queryGroupsResult             []*qdrant.PointGroup
	existsErr                     error
	getInfoErr                    error
	createErr                     error
	createFieldIndexErrAt         int // 1-based call number to fail on (0 = never fail)
	createFieldIndexErr           error
	countErr                      error
	scrollErr                     error
	upsertErr                     error
	upsertTransientErr            error
	upsertTransientRemaining      int
	deleteErr                     error
	queryGroupsErr                error
	queryGroupsTransientErr       error
	queryGroupsTransientRemaining int
	queryGroupsDelay              time.Duration

	existsCalls         int
	createdCollections  []*qdrant.CreateCollection
	createdFieldIndexes []*qdrant.CreateFieldIndexCollection
	scrollRequests      []*qdrant.ScrollPoints
	upsertRequests      []*qdrant.UpsertPoints
	deleteRequests      []*qdrant.DeletePoints
	queryGroupRequests  []*qdrant.QueryPointGroups
	capturedMetadata    []metadata.MD
	capturedDeadlines   []time.Duration
}

type fakeCollectionsServer struct {
	qdrant.UnimplementedCollectionsServer
	state *fakeQdrantGRPCServer
}

type fakePointsServer struct {
	qdrant.UnimplementedPointsServer
	state *fakeQdrantGRPCServer
}

func (f *fakeQdrantGRPCServer) recordMetadata(ctx context.Context) {
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		f.capturedMetadata = append(f.capturedMetadata, md.Copy())
	}
	if deadline, ok := ctx.Deadline(); ok {
		f.capturedDeadlines = append(f.capturedDeadlines, time.Until(deadline))
	}
}

func (s *fakeCollectionsServer) CollectionExists(ctx context.Context, _ *qdrant.CollectionExistsRequest) (*qdrant.CollectionExistsResponse, error) {
	f := s.state
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordMetadata(ctx)
	f.existsCalls++
	if f.existsErr != nil {
		return nil, f.existsErr
	}
	return &qdrant.CollectionExistsResponse{
		Result: &qdrant.CollectionExists{Exists: f.collectionExists},
	}, nil
}

func (s *fakeCollectionsServer) Get(ctx context.Context, _ *qdrant.GetCollectionInfoRequest) (*qdrant.GetCollectionInfoResponse, error) {
	f := s.state
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordMetadata(ctx)
	if f.getInfoErr != nil {
		return nil, f.getInfoErr
	}
	return &qdrant.GetCollectionInfoResponse{Result: f.collectionInfo}, nil
}

func (s *fakeCollectionsServer) Create(ctx context.Context, req *qdrant.CreateCollection) (*qdrant.CollectionOperationResponse, error) {
	f := s.state
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordMetadata(ctx)
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.createdCollections = append(f.createdCollections, req)
	f.collectionExists = true
	return &qdrant.CollectionOperationResponse{Result: true}, nil
}

func (s *fakePointsServer) CreateFieldIndex(ctx context.Context, req *qdrant.CreateFieldIndexCollection) (*qdrant.PointsOperationResponse, error) {
	f := s.state
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordMetadata(ctx)
	f.createdFieldIndexes = append(f.createdFieldIndexes, req)
	if f.createFieldIndexErrAt > 0 && len(f.createdFieldIndexes) == f.createFieldIndexErrAt {
		return nil, f.createFieldIndexErr
	}
	return &qdrant.PointsOperationResponse{}, nil
}

func (s *fakePointsServer) Count(ctx context.Context, _ *qdrant.CountPoints) (*qdrant.CountResponse, error) {
	f := s.state
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordMetadata(ctx)
	if f.countErr != nil {
		return nil, f.countErr
	}
	return &qdrant.CountResponse{
		Result: &qdrant.CountResult{Count: f.pointCount},
	}, nil
}

func (s *fakePointsServer) Scroll(ctx context.Context, req *qdrant.ScrollPoints) (*qdrant.ScrollResponse, error) {
	f := s.state
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordMetadata(ctx)
	pageIdx := len(f.scrollRequests)
	f.scrollRequests = append(f.scrollRequests, req)
	if f.scrollErr != nil {
		return nil, f.scrollErr
	}
	if pageIdx >= len(f.scrollPages) {
		return &qdrant.ScrollResponse{}, nil
	}
	resp := &qdrant.ScrollResponse{
		Result: f.scrollPages[pageIdx],
	}
	if pageIdx+1 < len(f.scrollPages) {
		resp.NextPageOffset = qdrant.NewIDUUID(testPointIDTwo)
	}
	return resp, nil
}

func (s *fakePointsServer) Upsert(ctx context.Context, req *qdrant.UpsertPoints) (*qdrant.PointsOperationResponse, error) {
	f := s.state
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordMetadata(ctx)
	f.upsertRequests = append(f.upsertRequests, req)
	if f.upsertTransientRemaining > 0 {
		f.upsertTransientRemaining--
		return nil, f.upsertTransientErr
	}
	if f.upsertErr != nil {
		return nil, f.upsertErr
	}
	return &qdrant.PointsOperationResponse{}, nil
}

func (s *fakePointsServer) Delete(ctx context.Context, req *qdrant.DeletePoints) (*qdrant.PointsOperationResponse, error) {
	f := s.state
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordMetadata(ctx)
	f.deleteRequests = append(f.deleteRequests, req)
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	return &qdrant.PointsOperationResponse{}, nil
}

func (s *fakePointsServer) QueryGroups(ctx context.Context, req *qdrant.QueryPointGroups) (*qdrant.QueryGroupsResponse, error) {
	f := s.state
	f.mu.Lock()
	delay := f.queryGroupsDelay
	f.recordMetadata(ctx)
	f.queryGroupRequests = append(f.queryGroupRequests, req)
	transientRemaining := f.queryGroupsTransientRemaining
	var transientErr error
	if transientRemaining > 0 {
		f.queryGroupsTransientRemaining--
		transientErr = f.queryGroupsTransientErr
	}
	permErr := f.queryGroupsErr
	result := f.queryGroupsResult
	f.mu.Unlock()

	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, status.FromContextError(ctx.Err()).Err()
		case <-timer.C:
		}
	}
	if transientErr != nil {
		return nil, transientErr
	}
	if permErr != nil {
		return nil, permErr
	}
	return &qdrant.QueryGroupsResponse{
		Result: &qdrant.GroupsResult{Groups: result},
	}, nil
}

func startFakeQdrantServer(fake *fakeQdrantGRPCServer) (addr string, stop func()) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	Expect(err).NotTo(HaveOccurred())

	grpcSrv := grpc.NewServer()
	qdrant.RegisterCollectionsServer(grpcSrv, &fakeCollectionsServer{state: fake})
	qdrant.RegisterPointsServer(grpcSrv, &fakePointsServer{state: fake})
	go func() {
		_ = grpcSrv.Serve(lis)
	}()

	return lis.Addr().String(), func() {
		grpcSrv.Stop()
		_ = lis.Close()
	}
}

func makeMultiVectorCollectionInfo(dim uint64) *qdrant.CollectionInfo {
	return &qdrant.CollectionInfo{
		Config: &qdrant.CollectionConfig{
			Params: &qdrant.CollectionParams{
				VectorsConfig: qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{
					"tokens": {
						Size:     dim,
						Distance: qdrant.Distance_Cosine,
						MultivectorConfig: &qdrant.MultiVectorConfig{
							Comparator: qdrant.MultiVectorComparator_MaxSim,
						},
					},
				}),
			},
		},
	}
}

func makeDenseCollectionInfo(dim uint64) *qdrant.CollectionInfo {
	return &qdrant.CollectionInfo{
		Config: &qdrant.CollectionConfig{
			Params: &qdrant.CollectionParams{
				VectorsConfig: qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{
					"dense": {
						Size:     dim,
						Distance: qdrant.Distance_Cosine,
					},
				}),
			},
		},
	}
}

var _ = Describe("QdrantStore helpers", func() {
	Describe("ParseQdrantAddr", func() {
		When("given host and port for a LAN ingress endpoint", func() {
			var (
				host string
				port int
				err  error
			)

			BeforeEach(func() {
				host, port, err = semantic.ParseQdrantAddr("qdrant.example.test:6334")
			})

			It("should parse host and port without error", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(host).To(Equal("qdrant.example.test"))
				Expect(port).To(Equal(testDefaultGRPCPort))
			})
		})

		When("given a bare hostname without port", func() {
			var (
				host string
				port int
				err  error
			)

			BeforeEach(func() {
				host, port, err = semantic.ParseQdrantAddr("qdrant.example.test")
			})

			It("should default to port 6334", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(host).To(Equal("qdrant.example.test"))
				Expect(port).To(Equal(testDefaultGRPCPort))
			})
		})

		When("given an address with an http URL scheme", func() {
			var err error

			BeforeEach(func() {
				_, _, err = semantic.ParseQdrantAddr("http://qdrant.example.test:6334")
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("given an empty address", func() {
			var err error

			BeforeEach(func() {
				_, _, err = semantic.ParseQdrantAddr("   ")
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("given a port without a host", func() {
			var err error

			BeforeEach(func() {
				_, _, err = semantic.ParseQdrantAddr(":6334")
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("given bracketed empty host", func() {
			var err error

			BeforeEach(func() {
				_, _, err = semantic.ParseQdrantAddr("[]")
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("given a malformed multi-colon address", func() {
			var err error

			BeforeEach(func() {
				_, _, err = semantic.ParseQdrantAddr("host:123:456")
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("given an invalid port", func() {
			var err error

			BeforeEach(func() {
				_, _, err = semantic.ParseQdrantAddr("qdrant.example.test:99999")
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})
	})

	Describe("ValidateQdrantCollectionSchema", func() {
		When("existing collection matches multivector MaxSim dimension", func() {
			var err error

			BeforeEach(func() {
				err = semantic.ValidateQdrantCollectionSchema(
					testCollectionName, makeMultiVectorCollectionInfo(testMultiVectorDim), semantic.EmbeddingModeMultiVector, testMultiVectorDim,
				)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("existing collection matches dense dimension", func() {
			var err error

			BeforeEach(func() {
				err = semantic.ValidateQdrantCollectionSchema(
					testCollectionName, makeDenseCollectionInfo(testDenseVectorDim), semantic.EmbeddingModeDense, testDenseVectorDim,
				)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("existing collection has a mismatched dimension", func() {
			var err error

			BeforeEach(func() {
				err = semantic.ValidateQdrantCollectionSchema(
					testCollectionName, makeMultiVectorCollectionInfo(testMismatchedDim), semantic.EmbeddingModeMultiVector, testMultiVectorDim,
				)
			})

			It("should return ErrSchemaMismatch", func() {
				Expect(err).To(MatchError(semantic.ErrSchemaMismatch))
			})
		})

		When("existing collection is missing the expected named vector", func() {
			var err error

			BeforeEach(func() {
				err = semantic.ValidateQdrantCollectionSchema(
					testCollectionName, makeDenseCollectionInfo(testDenseVectorDim), semantic.EmbeddingModeMultiVector, testDenseVectorDim,
				)
			})

			It("should return ErrSchemaMismatch", func() {
				Expect(err).To(MatchError(semantic.ErrSchemaMismatch))
			})
		})

		When("multivector collection lacks MaxSim configuration", func() {
			var err error

			BeforeEach(func() {
				info := &qdrant.CollectionInfo{
					Config: &qdrant.CollectionConfig{
						Params: &qdrant.CollectionParams{
							VectorsConfig: qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{
								"tokens": {Size: testMultiVectorDim, Distance: qdrant.Distance_Cosine},
							}),
						},
					},
				}
				err = semantic.ValidateQdrantCollectionSchema(testCollectionName, info, semantic.EmbeddingModeMultiVector, testMultiVectorDim)
			})

			It("should return ErrSchemaMismatch", func() {
				Expect(err).To(MatchError(semantic.ErrSchemaMismatch))
			})
		})

		When("dense mode encounters a collection vector configured as multivector", func() {
			var err error

			BeforeEach(func() {
				info := &qdrant.CollectionInfo{
					Config: &qdrant.CollectionConfig{
						Params: &qdrant.CollectionParams{
							VectorsConfig: qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{
								"dense": {
									Size:     testDenseVectorDim,
									Distance: qdrant.Distance_Cosine,
									MultivectorConfig: &qdrant.MultiVectorConfig{
										Comparator: qdrant.MultiVectorComparator_MaxSim,
									},
								},
							}),
						},
					},
				}
				err = semantic.ValidateQdrantCollectionSchema(testCollectionName, info, semantic.EmbeddingModeDense, testDenseVectorDim)
			})

			It("should return ErrSchemaMismatch", func() {
				Expect(err).To(MatchError(semantic.ErrSchemaMismatch))
			})
		})
	})

	Describe("SplitUpsertBatches", func() {
		When("chunks slice is empty", func() {
			var batches [][]semantic.StoredChunk

			BeforeEach(func() {
				batches = semantic.SplitUpsertBatches(nil, testBatchMaxBytes)
			})

			It("should return nil", func() {
				Expect(batches).To(BeNil())
			})
		})

		When("maxBatchBytes is non-positive", func() {
			var batches [][]semantic.StoredChunk

			BeforeEach(func() {
				chunks := []semantic.StoredChunk{
					{Chunk: semantic.Chunk{PointID: "a"}, Embedding: semantic.Embedding{Mode: semantic.EmbeddingModeDense, Dense: []float32{1, 2}}},
					{Chunk: semantic.Chunk{PointID: "b"}, Embedding: semantic.Embedding{Mode: semantic.EmbeddingModeDense, Dense: []float32{3, 4}}},
				}
				batches = semantic.SplitUpsertBatches(chunks, 0)
			})

			It("should keep all chunks in a single batch", func() {
				Expect(batches).To(HaveLen(1))
				Expect(batches[0]).To(HaveLen(testChunkCountTwo))
			})
		})

		When("multi-vector chunks exceed maxBatchBytes", func() {
			var batches [][]semantic.StoredChunk

			BeforeEach(func() {
				makeChunk := func(id string) semantic.StoredChunk {
					vecs := make([][]float32, testBatchTokenCount)
					for i := range vecs {
						vecs[i] = make([]float32, testBatchTokenDim)
					}
					return semantic.StoredChunk{
						Chunk:     semantic.Chunk{PointID: id, Text: "chunk"},
						Embedding: semantic.Embedding{Mode: semantic.EmbeddingModeMultiVector, Multi: vecs},
					}
				}
				chunks := []semantic.StoredChunk{makeChunk("a"), makeChunk("b"), makeChunk("c")}
				batches = semantic.SplitUpsertBatches(chunks, testBatchMaxBytes)
			})

			It("should split into one chunk per sub-batch", func() {
				Expect(batches).To(HaveLen(3))
			})
		})
	})
})

var _ = Describe("QdrantStore gRPC client", func() {
	var (
		fake       *fakeQdrantGRPCServer
		serverAddr string
		stopServer func()
		store      *semantic.QdrantStore
	)

	BeforeEach(func() {
		fake = &fakeQdrantGRPCServer{}
		serverAddr, stopServer = startFakeQdrantServer(fake)
		DeferCleanup(func() {
			if store != nil {
				Expect(store.Close()).To(Succeed())
			}
			stopServer()
		})

		var err error
		store, err = semantic.NewQdrantStore(serverAddr, "", false, testCollectionName, 0, 0)
		Expect(err).NotTo(HaveOccurred())
	})

	Describe("NewQdrantStore validation", func() {
		When("address is invalid", func() {
			var err error

			BeforeEach(func() {
				_, err = semantic.NewQdrantStore("http://bad-scheme:6334", "", false, testCollectionName, time.Second, time.Second)
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("collection name is blank", func() {
			var err error

			BeforeEach(func() {
				_, err = semantic.NewQdrantStore(serverAddr, "", false, "   ", time.Second, time.Second)
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})
	})

	Describe("EnsureCollection", func() {
		When("dimension is non-positive", func() {
			var err error

			BeforeEach(func() {
				err = store.EnsureCollection(context.Background(), semantic.EmbeddingModeMultiVector, 0)
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("collection does not exist in multivector mode", func() {
			var (
				firstErr    error
				secondErr   error
				mismatchErr error
			)

			BeforeEach(func() {
				firstErr = store.EnsureCollection(context.Background(), semantic.EmbeddingModeMultiVector, testMultiVectorDim)
				secondErr = store.EnsureCollection(context.Background(), semantic.EmbeddingModeMultiVector, testMultiVectorDim)
				mismatchErr = store.EnsureCollection(context.Background(), semantic.EmbeddingModeDense, testDenseVectorDim)
			})

			It("should create a MaxSim multivector collection and payload indexes once", func() {
				Expect(firstErr).NotTo(HaveOccurred())
				Expect(secondErr).NotTo(HaveOccurred())
				Expect(fake.existsCalls).To(Equal(1))
				Expect(fake.createdCollections).To(HaveLen(1))
				created := fake.createdCollections[0]
				Expect(created.GetCollectionName()).To(Equal(testCollectionName))
				vp := created.GetVectorsConfig().GetParamsMap().GetMap()["tokens"]
				Expect(vp).NotTo(BeNil())
				Expect(vp.GetSize()).To(Equal(uint64(testMultiVectorDim)))
				Expect(vp.GetMultivectorConfig().GetComparator()).To(Equal(qdrant.MultiVectorComparator_MaxSim))
				Expect(fake.createdFieldIndexes).To(HaveLen(testChunkCountTwo))
				Expect(fake.createdFieldIndexes[0].GetFieldName()).To(Equal("page_id"))
				Expect(fake.createdFieldIndexes[1].GetFieldName()).To(Equal("chunk_ordinal"))
			})

			It("should reject subsequent EnsureCollection calls with a mismatched schema", func() {
				Expect(mismatchErr).To(MatchError(semantic.ErrSchemaMismatch))
			})
		})

		When("collection does not exist in dense mode", func() {
			var err error

			BeforeEach(func() {
				err = store.EnsureCollection(context.Background(), semantic.EmbeddingModeDense, testDenseVectorDim)
			})

			It("should create a dense Cosine collection without multivector config", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(fake.createdCollections).To(HaveLen(1))
				vp := fake.createdCollections[0].GetVectorsConfig().GetParamsMap().GetMap()["dense"]
				Expect(vp).NotTo(BeNil())
				Expect(vp.GetSize()).To(Equal(uint64(testDenseVectorDim)))
				Expect(vp.GetMultivectorConfig()).To(BeNil())
			})
		})

		When("collection already exists with matching schema", func() {
			var err error

			BeforeEach(func() {
				fake.collectionExists = true
				fake.collectionInfo = makeMultiVectorCollectionInfo(testMultiVectorDim)
				err = store.EnsureCollection(context.Background(), semantic.EmbeddingModeMultiVector, testMultiVectorDim)
			})

			It("should validate schema without recreating the collection", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(fake.createdCollections).To(BeEmpty())
				Expect(fake.createdFieldIndexes).To(HaveLen(testChunkCountTwo))
			})
		})

		When("collection already exists with incompatible schema", func() {
			var err error

			BeforeEach(func() {
				fake.collectionExists = true
				fake.collectionInfo = makeMultiVectorCollectionInfo(testMismatchedDim)
				err = store.EnsureCollection(context.Background(), semantic.EmbeddingModeMultiVector, testMultiVectorDim)
			})

			It("should fail loudly with ErrSchemaMismatch", func() {
				Expect(err).To(MatchError(semantic.ErrSchemaMismatch))
			})
		})

		When("upstream RPCs fail during EnsureCollection", func() {
			DescribeTable("maps Qdrant failures cleanly",
				func(setup func(), expectedErr error) {
					setup()
					err := store.EnsureCollection(context.Background(), semantic.EmbeddingModeMultiVector, testMultiVectorDim)
					Expect(err).To(MatchError(expectedErr))
				},
				Entry("CollectionExists unavailable", func() {
					fake.existsErr = status.Error(codes.Unavailable, "qdrant down")
				}, semantic.ErrUpstreamUnavailable),
				Entry("GetCollectionInfo deadline exceeded", func() {
					fake.collectionExists = true
					fake.getInfoErr = status.Error(codes.DeadlineExceeded, "timed out")
				}, semantic.ErrDeadlineExceeded),
				Entry("CreateCollection resource exhausted", func() {
					fake.createErr = status.Error(codes.ResourceExhausted, "quota")
				}, semantic.ErrRateLimited),
				Entry("CreateFieldIndex(page_id) invalid argument", func() {
					fake.createFieldIndexErrAt = 1
					fake.createFieldIndexErr = status.Error(codes.InvalidArgument, "bad field")
				}, semantic.ErrInvalidInput),
				Entry("CreateFieldIndex(chunk_ordinal) internal error", func() {
					fake.createFieldIndexErrAt = 2
					fake.createFieldIndexErr = status.Error(codes.Internal, "disk error")
				}, semantic.ErrUpstreamUnavailable),
			)
		})
	})

	Describe("CollectionHasPoints", func() {
		When("collection does not exist", func() {
			var (
				exists    bool
				hasPoints bool
				err       error
			)

			BeforeEach(func() {
				exists, hasPoints, err = store.CollectionHasPoints(context.Background())
			})

			It("should report exists=false and hasPoints=false", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(exists).To(BeFalse())
				Expect(hasPoints).To(BeFalse())
			})
		})

		When("collection exists with points", func() {
			var (
				exists    bool
				hasPoints bool
				err       error
			)

			BeforeEach(func() {
				fake.collectionExists = true
				fake.pointCount = 5
				exists, hasPoints, err = store.CollectionHasPoints(context.Background())
			})

			It("should report exists=true and hasPoints=true", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(exists).To(BeTrue())
				Expect(hasPoints).To(BeTrue())
			})
		})

		When("Count fails on an existing collection", func() {
			var (
				exists bool
				err    error
			)

			BeforeEach(func() {
				fake.collectionExists = true
				fake.countErr = status.Error(codes.Unavailable, "count failed")
				exists, _, err = store.CollectionHasPoints(context.Background())
			})

			It("should return exists=true and ErrUpstreamUnavailable", func() {
				Expect(exists).To(BeTrue())
				Expect(err).To(MatchError(semantic.ErrUpstreamUnavailable))
			})
		})

		When("CollectionExists fails", func() {
			var err error

			BeforeEach(func() {
				fake.existsErr = status.Error(codes.Unavailable, "unreachable")
				_, _, err = store.CollectionHasPoints(context.Background())
			})

			It("should return ErrUpstreamUnavailable", func() {
				Expect(err).To(MatchError(semantic.ErrUpstreamUnavailable))
			})
		})
	})

	Describe("ScrollAllMetas and ScrollPageMetas", func() {
		When("scrolling across multiple pages", func() {
			var (
				metas []semantic.StoredPointMeta
				err   error
			)

			BeforeEach(func() {
				fake.scrollPages = [][]*qdrant.RetrievedPoint{
					{
						{
							Id: qdrant.NewIDUUID(testPointIDOne),
							Payload: qdrant.NewValueMap(map[string]any{
								"page_id":        "alpha",
								"chunk_ordinal":  int64(0),
								"chunk_count":    int64(testChunkCountTwo),
								"content_hash":   "hash-a",
								"schema_version": int64(semantic.SchemaVersion),
							}),
						},
					},
					{
						{
							Id: qdrant.NewIDUUID(testPointIDTwo),
							Payload: qdrant.NewValueMap(map[string]any{
								"page_id":        "beta",
								"chunk_ordinal":  int64(1),
								"chunk_count":    int64(testChunkCountTwo),
								"content_hash":   "hash-b",
								"schema_version": int64(semantic.SchemaVersion),
							}),
						},
					},
				}
				metas, err = store.ScrollAllMetas(context.Background())
			})

			It("should paginate all points without fetching vectors", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(fake.scrollRequests).To(HaveLen(testChunkCountTwo))
				Expect(fake.scrollRequests[0].GetWithVectors().GetEnable()).To(BeFalse())
				Expect(metas).To(HaveLen(testChunkCountTwo))
				Expect(metas[0]).To(Equal(semantic.StoredPointMeta{
					PointID:       testPointIDOne,
					PageID:        "alpha",
					Ordinal:       0,
					ChunkCount:    testChunkCountTwo,
					ContentHash:   "hash-a",
					SchemaVersion: semantic.SchemaVersion,
				}))
				Expect(metas[1].PageID).To(Equal("beta"))
			})
		})

		When("scrolling metadata for a single page", func() {
			var (
				metas []semantic.StoredPointMeta
				err   error
			)

			BeforeEach(func() {
				fake.scrollPages = [][]*qdrant.RetrievedPoint{
					{
						{
							Id:      qdrant.NewIDUUID(testPointIDOne),
							Payload: qdrant.NewValueMap(map[string]any{"page_id": "target_page"}),
						},
					},
				}
				metas, err = store.ScrollPageMetas(context.Background(), "target_page")
			})

			It("should send a page_id filter and decode sparse payloads safely", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(fake.scrollRequests).To(HaveLen(1))
				Expect(fake.scrollRequests[0].GetFilter().GetMust()).To(HaveLen(1))
				Expect(metas).To(HaveLen(1))
				Expect(metas[0].PageID).To(Equal("target_page"))
				Expect(metas[0].Ordinal).To(Equal(0))
				Expect(metas[0].ContentHash).To(BeEmpty())
			})
		})

		When("Scroll RPC returns an error", func() {
			var err error

			BeforeEach(func() {
				fake.scrollErr = status.Error(codes.DeadlineExceeded, "scroll timeout")
				_, err = store.ScrollAllMetas(context.Background())
			})

			It("should wrap the error as ErrDeadlineExceeded", func() {
				Expect(err).To(MatchError(semantic.ErrDeadlineExceeded))
			})
		})
	})

	Describe("ReplacePageChunks and DeletePage", func() {
		When("upserting multivector and dense chunks and deleting obsolete point IDs", func() {
			var err error

			BeforeEach(func() {
				chunks := []semantic.StoredChunk{
					{
						Chunk: semantic.Chunk{
							PointID:       testPointIDOne,
							PageID:        "sourdough",
							Ordinal:       0,
							ChunkCount:    testChunkCountTwo,
							HeadingPath:   []string{"Sourdough", "Fermentation"},
							HeadingSlug:   "fermentation",
							Tags:          []string{"baking"},
							Text:          "Bulk ferment for four hours.",
							ContentHash:   "hash-1",
							SchemaVersion: semantic.SchemaVersion,
						},
						Embedding: semantic.Embedding{
							Mode:  semantic.EmbeddingModeMultiVector,
							Multi: [][]float32{{1, 0}, {0, 1}},
						},
					},
					{
						Chunk: semantic.Chunk{
							PointID:       testPointIDTwo,
							PageID:        "sourdough",
							Ordinal:       1,
							ChunkCount:    testChunkCountTwo,
							Text:          "Dense chunk.",
							ContentHash:   "hash-1",
							SchemaVersion: semantic.SchemaVersion,
						},
						Embedding: semantic.Embedding{
							Mode:  semantic.EmbeddingModeDense,
							Dense: []float32{0.5, 0.5},
						},
					},
				}
				err = store.ReplacePageChunks(context.Background(), "sourdough", chunks, []string{testPointIDThree})
			})

			It("should upsert all points with full payloads and delete obsolete IDs", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(fake.upsertRequests).To(HaveLen(1))
				pts := fake.upsertRequests[0].GetPoints()
				Expect(pts).To(HaveLen(testChunkCountTwo))
				Expect(pts[0].GetId().GetUuid()).To(Equal(testPointIDOne))
				Expect(pts[0].GetVectors().GetVectors().GetVectors()).To(HaveKey("tokens"))
				Expect(pts[1].GetVectors().GetVectors().GetVectors()).To(HaveKey("dense"))

				Expect(fake.deleteRequests).To(HaveLen(1))
				deletedIDs := fake.deleteRequests[0].GetPoints().GetPoints().GetIds()
				Expect(deletedIDs).To(HaveLen(1))
				Expect(deletedIDs[0].GetUuid()).To(Equal(testPointIDThree))
			})
		})

		When("Upsert fails", func() {
			var err error

			BeforeEach(func() {
				fake.upsertErr = status.Error(codes.Unavailable, "upsert failed")
				err = store.ReplacePageChunks(context.Background(), "p", []semantic.StoredChunk{
					{
						Chunk:     semantic.Chunk{PointID: testPointIDOne, PageID: "p"},
						Embedding: semantic.Embedding{Mode: semantic.EmbeddingModeDense, Dense: []float32{1}},
					},
				}, nil)
			})

			It("should return ErrUpstreamUnavailable", func() {
				Expect(err).To(MatchError(semantic.ErrUpstreamUnavailable))
			})
		})

		When("obsolete point deletion fails", func() {
			var err error

			BeforeEach(func() {
				fake.deleteErr = status.Error(codes.Internal, "delete failed")
				err = store.ReplacePageChunks(context.Background(), "p", nil, []string{testPointIDThree})
			})

			It("should return ErrUpstreamUnavailable", func() {
				Expect(err).To(MatchError(semantic.ErrUpstreamUnavailable))
			})
		})

		When("DeletePage runs for an existing page", func() {
			var err error

			BeforeEach(func() {
				err = store.DeletePage(context.Background(), "old_page")
			})

			It("should issue a filtered delete by page_id", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(fake.deleteRequests).To(HaveLen(1))
				Expect(fake.deleteRequests[0].GetPoints().GetFilter().GetMust()).To(HaveLen(1))
			})
		})

		When("DeletePage hits codes.NotFound on a missing collection", func() {
			var err error

			BeforeEach(func() {
				fake.deleteErr = status.Error(codes.NotFound, "collection missing")
				err = store.DeletePage(context.Background(), "old_page")
			})

			It("should treat NotFound as a no-op success", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("DeletePage hits a transport error", func() {
			var err error

			BeforeEach(func() {
				fake.deleteErr = status.Error(codes.Unavailable, "down")
				err = store.DeletePage(context.Background(), "old_page")
			})

			It("should return ErrUpstreamUnavailable", func() {
				Expect(err).To(MatchError(semantic.ErrUpstreamUnavailable))
			})
		})
	})

	Describe("QueryGroups and trace metadata propagation", func() {
		When("querying grouped multivector hits with include/exclude filters, score threshold, and W3C traceparent", func() {
			var (
				hits []semantic.SearchHit
				err  error
			)

			BeforeEach(func() {
				origProp := otel.GetTextMapPropagator()
				otel.SetTextMapPropagator(propagation.TraceContext{})
				DeferCleanup(func() {
					otel.SetTextMapPropagator(origProp)
				})

				fake.queryGroupsResult = []*qdrant.PointGroup{
					{
						Hits: []*qdrant.ScoredPoint{
							{
								Score: testQueryScoreHigh,
								Payload: qdrant.NewValueMap(map[string]any{
									"page_id":       "sourdough",
									"chunk_ordinal": int64(0),
									"chunk_count":   int64(testChunkCountTwo),
									"heading_path":  []any{"Sourdough", "Fermentation"},
									"heading_slug":  "fermentation",
									"tags":          []any{"baking", "bread"},
									"chunk_text":    "Bulk ferment for four hours.",
								}),
							},
						},
					},
				}

				traceID, parseErr := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
				Expect(parseErr).NotTo(HaveOccurred())
				spanID, parseErr := trace.SpanIDFromHex("00f067aa0ba902b7")
				Expect(parseErr).NotTo(HaveOccurred())
				sc := trace.NewSpanContext(trace.SpanContextConfig{
					TraceID:    traceID,
					SpanID:     spanID,
					TraceFlags: trace.FlagsSampled,
				})
				ctx := trace.ContextWithSpanContext(context.Background(), sc)
				ctx = metadata.AppendToOutgoingContext(ctx, "x-custom-test", "yes")

				threshold := testScoreThresholdValue
				hits, err = store.QueryGroups(ctx, semantic.VectorQuery{
					Embedding: semantic.Embedding{
						Mode:  semantic.EmbeddingModeMultiVector,
						Multi: [][]float32{{1, 0}},
					},
					GroupLimit:      5,
					MaxChunksPerDoc: testChunkCountTwo,
					ScoreThreshold:  &threshold,
					IncludePageIDs:  []string{"sourdough"},
					ExcludePageIDs:  []string{"secret"},
				})
			})

			It("should send filters, named vector, traceparent metadata, and decode hits accurately", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(fake.queryGroupRequests).To(HaveLen(1))
				req := fake.queryGroupRequests[0]
				Expect(req.GetUsing()).To(Equal("tokens"))
				Expect(req.GetGroupBy()).To(Equal("page_id"))
				Expect(req.GetFilter().GetMust()).To(HaveLen(1))
				Expect(req.GetFilter().GetMustNot()).To(HaveLen(1))
				Expect(req.GetScoreThreshold()).To(BeNumerically("~", testScoreThresholdValue, 0.001))

				Expect(fake.capturedMetadata).NotTo(BeEmpty())
				lastMD := fake.capturedMetadata[len(fake.capturedMetadata)-1]
				Expect(lastMD.Get("traceparent")).To(ContainElement("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"))
				Expect(lastMD.Get("x-custom-test")).To(ContainElement("yes"))

				Expect(hits).To(HaveLen(1))
				Expect(hits[0]).To(Equal(semantic.SearchHit{
					PageID:      "sourdough",
					Ordinal:     0,
					ChunkCount:  testChunkCountTwo,
					HeadingPath: []string{"Sourdough", "Fermentation"},
					HeadingSlug: "fermentation",
					Tags:        []string{"baking", "bread"},
					Text:        "Bulk ferment for four hours.",
					Score:       testQueryScoreHigh,
				}))
			})
		})

		When("querying in dense mode with missing payload list fields", func() {
			var (
				hits []semantic.SearchHit
				err  error
			)

			BeforeEach(func() {
				fake.queryGroupsResult = []*qdrant.PointGroup{
					{
						Hits: []*qdrant.ScoredPoint{
							{
								Score: testQueryScoreHigh,
								Payload: qdrant.NewValueMap(map[string]any{
									"page_id": "minimal",
								}),
							},
						},
					},
				}
				hits, err = store.QueryGroups(context.Background(), semantic.VectorQuery{
					Embedding: semantic.Embedding{
						Mode:  semantic.EmbeddingModeDense,
						Dense: []float32{1, 0},
					},
				})
			})

			It("should query the dense named vector and decode missing payload fields cleanly", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(fake.queryGroupRequests).To(HaveLen(1))
				Expect(fake.queryGroupRequests[0].GetUsing()).To(Equal("dense"))
				Expect(hits).To(HaveLen(1))
				Expect(hits[0].PageID).To(Equal("minimal"))
				Expect(hits[0].HeadingPath).To(BeNil())
				Expect(hits[0].Tags).To(BeNil())
			})
		})

		When("QueryGroups hits codes.NotFound because the collection is not created yet", func() {
			var (
				hits []semantic.SearchHit
				err  error
			)

			BeforeEach(func() {
				fake.queryGroupsErr = status.Error(codes.NotFound, "collection not found")
				hits, err = store.QueryGroups(context.Background(), semantic.VectorQuery{
					Embedding: semantic.Embedding{
						Mode:  semantic.EmbeddingModeMultiVector,
						Multi: [][]float32{{1, 0}},
					},
				})
			})

			It("should return empty hits without error", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(hits).To(BeNil())
			})
		})

		When("QueryGroups fails with a cancelled context", func() {
			var err error

			BeforeEach(func() {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				_, err = store.QueryGroups(ctx, semantic.VectorQuery{
					Embedding: semantic.Embedding{
						Mode:  semantic.EmbeddingModeMultiVector,
						Multi: [][]float32{{1, 0}},
					},
				})
			})

			It("should return an error reflecting context cancellation", func() {
				Expect(err).To(MatchError(semantic.ErrUpstreamUnavailable))
				Expect(err.Error()).To(ContainSubstring("context canceled"))
			})
		})

		When("QueryGroups fails with an upstream gRPC error", func() {
			var err error

			BeforeEach(func() {
				fake.queryGroupsErr = status.Error(codes.Unavailable, "qdrant unavailable")
				_, err = store.QueryGroups(context.Background(), semantic.VectorQuery{
					Embedding: semantic.Embedding{
						Mode:  semantic.EmbeddingModeMultiVector,
						Multi: [][]float32{{1, 0}},
					},
				})
			})

			It("should wrap the error as ErrUpstreamUnavailable", func() {
				Expect(err).To(MatchError(semantic.ErrUpstreamUnavailable))
			})
		})
	})

	Describe("default deadlines and transient retry behavior", func() {
		When("QueryGroups runs with default timeouts", func() {
			var (
				err          error
				wireDeadline time.Duration
			)

			BeforeEach(func() {
				_, err = store.QueryGroups(context.Background(), semantic.VectorQuery{
					Embedding: semantic.Embedding{
						Mode:  semantic.EmbeddingModeMultiVector,
						Multi: [][]float32{{1, 0}},
					},
				})
				fake.mu.Lock()
				if len(fake.capturedDeadlines) > 0 {
					wireDeadline = fake.capturedDeadlines[len(fake.capturedDeadlines)-1]
				}
				fake.mu.Unlock()
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should propagate the 10s default query deadline onto the gRPC wire", func() {
				Expect(wireDeadline).To(BeNumerically(">", 5*time.Second))
				Expect(wireDeadline).To(BeNumerically("<=", 10*time.Second))
			})
		})

		When("DeletePage runs with default timeouts", func() {
			var (
				err          error
				wireDeadline time.Duration
			)

			BeforeEach(func() {
				err = store.DeletePage(context.Background(), "page_deadline_check")
				fake.mu.Lock()
				if len(fake.capturedDeadlines) > 0 {
					wireDeadline = fake.capturedDeadlines[len(fake.capturedDeadlines)-1]
				}
				fake.mu.Unlock()
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should propagate the 30s default index deadline onto the gRPC wire", func() {
				Expect(wireDeadline).To(BeNumerically(">", 20*time.Second))
				Expect(wireDeadline).To(BeNumerically("<=", 30*time.Second))
			})
		})

		When("QueryGroups hits transient Unavailable errors before succeeding", func() {
			var (
				hits     []semantic.SearchHit
				err      error
				attempts int
			)

			BeforeEach(func() {
				fake.queryGroupsTransientErr = status.Error(codes.Unavailable, "transient blip")
				fake.queryGroupsTransientRemaining = 2
				fake.queryGroupsResult = []*qdrant.PointGroup{
					{
						Hits: []*qdrant.ScoredPoint{
							{
								Score:   testQueryScoreHigh,
								Payload: qdrant.NewValueMap(map[string]any{"page_id": "recovered"}),
							},
						},
					},
				}

				hits, err = store.QueryGroups(context.Background(), semantic.VectorQuery{
					Embedding: semantic.Embedding{
						Mode:  semantic.EmbeddingModeMultiVector,
						Multi: [][]float32{{1, 0}},
					},
				})
				fake.mu.Lock()
				attempts = len(fake.queryGroupRequests)
				fake.mu.Unlock()
			})

			It("should succeed without error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should make three attempts", func() {
				Expect(attempts).To(Equal(3))
			})

			It("should return the recovered search hit", func() {
				Expect(hits).To(HaveLen(1))
				Expect(hits[0].PageID).To(Equal("recovered"))
			})
		})

		When("QueryGroups hits transient ResourceExhausted before succeeding", func() {
			var (
				hits     []semantic.SearchHit
				err      error
				attempts int
			)

			BeforeEach(func() {
				fake.queryGroupsTransientErr = status.Error(codes.ResourceExhausted, "busy")
				fake.queryGroupsTransientRemaining = 1
				fake.queryGroupsResult = []*qdrant.PointGroup{
					{
						Hits: []*qdrant.ScoredPoint{
							{
								Score:   testQueryScoreHigh,
								Payload: qdrant.NewValueMap(map[string]any{"page_id": "throttled_ok"}),
							},
						},
					},
				}

				hits, err = store.QueryGroups(context.Background(), semantic.VectorQuery{
					Embedding: semantic.Embedding{
						Mode:  semantic.EmbeddingModeMultiVector,
						Multi: [][]float32{{1, 0}},
					},
				})
				fake.mu.Lock()
				attempts = len(fake.queryGroupRequests)
				fake.mu.Unlock()
			})

			It("should succeed without error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should make two attempts", func() {
				Expect(attempts).To(Equal(2))
			})

			It("should return the recovered search hit", func() {
				Expect(hits).To(HaveLen(1))
				Expect(hits[0].PageID).To(Equal("throttled_ok"))
			})
		})

		When("ReplacePageChunks hits a transient Unavailable error before succeeding", func() {
			var (
				err      error
				attempts int
			)

			BeforeEach(func() {
				fake.upsertTransientErr = status.Error(codes.Unavailable, "restarting")
				fake.upsertTransientRemaining = 1

				err = store.ReplacePageChunks(context.Background(), "retry_page", []semantic.StoredChunk{
					{
						Chunk:     semantic.Chunk{PointID: testPointIDOne, PageID: "retry_page"},
						Embedding: semantic.Embedding{Mode: semantic.EmbeddingModeDense, Dense: []float32{1, 0}},
					},
				}, nil)
				fake.mu.Lock()
				attempts = len(fake.upsertRequests)
				fake.mu.Unlock()
			})

			It("should succeed without error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should make two upsert attempts", func() {
				Expect(attempts).To(Equal(2))
			})
		})

		When("QueryGroups retries exceed the overall query deadline budget", func() {
			var err error

			BeforeEach(func() {
				shortStore, createErr := semantic.NewQdrantStore(
					serverAddr, "", false, testCollectionName, 100*time.Millisecond, time.Second,
				)
				Expect(createErr).NotTo(HaveOccurred())
				DeferCleanup(func() { Expect(shortStore.Close()).To(Succeed()) })

				fake.queryGroupsErr = status.Error(codes.Unavailable, "slowly failing")
				fake.queryGroupsDelay = 45 * time.Millisecond

				_, err = shortStore.QueryGroups(context.Background(), semantic.VectorQuery{
					Embedding: semantic.Embedding{
						Mode:  semantic.EmbeddingModeMultiVector,
						Multi: [][]float32{{1, 0}},
					},
				})
			})

			It("should return ErrDeadlineExceeded", func() {
				Expect(err).To(MatchError(semantic.ErrDeadlineExceeded))
			})
		})
	})
})
