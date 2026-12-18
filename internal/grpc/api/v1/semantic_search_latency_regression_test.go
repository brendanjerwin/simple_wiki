//revive:disable:dot-imports
package v1_test

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"sort"
	"sync"
	"time"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/index/frontmatter"
	"github.com/brendanjerwin/simple_wiki/index/semantic"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
)

const (
	regressionPageCount             = 500
	regressionChunksPerPage         = 5
	regressionTotalChunks           = regressionPageCount * regressionChunksPerPage // 2,500 chunks
	regressionVectorDim             = 128
	regressionDocTokenCount         = 128
	regressionQueryTokenCount       = 16
	regressionHarnessAttemptBudget  = 3 * time.Second
	regressionLatencyCeiling        = 1500 * time.Millisecond
	regressionMaxAllowedMaxSimEvals = 500
	regressionTopicCount            = 5
	regressionTargetPagePrefix      = "target_topic_"
	regressionNoisePagePrefix       = "wiki_page_"
	regressionTargetWeight          = float32(0.85)
	regressionNoiseWeight           = float32(0.15)
	regressionQueryNoiseWeight      = float32(0.05)
	regressionDefaultGroupLimit     = 10
	regressionOverfetchGroups       = uint64(20)
	regressionRNGSeedHigh           = uint64(0x1337c0de)
	regressionRNGSeedLow            = uint64(0x9e3779b9)
)

type storedScoringPoint struct {
	id         string
	pageID     string
	ordinal    int64
	chunkCount int64
	text       string
	tokens     [][]float32
	tokensMean []float32
}

// scoringQdrantServer is an in-process Qdrant gRPC server that genuinely executes
// either two-stage dense prefetch + bounded MaxSim rescoring OR full-corpus MaxSim
// scoring depending on the incoming QueryPointGroups request. If QdrantStore regresses
// to unprefetched multivector queries, MaxSim scoring scales to the full corpus and
// violates both the structural evaluation cap and latency budget.
type scoringQdrantServer struct {
	mu                 sync.Mutex
	collectionName     string
	points             []storedScoringPoint
	collectionCreated  *qdrant.CreateCollection
	lastQueryReq       *qdrant.QueryPointGroups
	maxSimEvalCount    int
	prefetchUsedOnLast bool
}

type scoringCollectionsService struct {
	qdrant.UnimplementedCollectionsServer
	state *scoringQdrantServer
}

type scoringPointsService struct {
	qdrant.UnimplementedPointsServer
	state *scoringQdrantServer
}

func newScoringQdrantServer(collectionName string, points []storedScoringPoint) *scoringQdrantServer {
	return &scoringQdrantServer{
		collectionName: collectionName,
		points:         points,
	}
}

func (svc *scoringCollectionsService) CollectionExists(_ context.Context, req *qdrant.CollectionExistsRequest) (*qdrant.CollectionExistsResponse, error) {
	s := svc.state
	s.mu.Lock()
	defer s.mu.Unlock()
	exists := s.collectionCreated != nil && req.GetCollectionName() == s.collectionName
	return &qdrant.CollectionExistsResponse{
		Result: &qdrant.CollectionExists{Exists: exists},
	}, nil
}

func (svc *scoringCollectionsService) Create(_ context.Context, req *qdrant.CreateCollection) (*qdrant.CollectionOperationResponse, error) {
	s := svc.state
	s.mu.Lock()
	defer s.mu.Unlock()
	s.collectionCreated = req
	return &qdrant.CollectionOperationResponse{Result: true}, nil
}

func (svc *scoringCollectionsService) Get(_ context.Context, _ *qdrant.GetCollectionInfoRequest) (*qdrant.GetCollectionInfoResponse, error) {
	s := svc.state
	s.mu.Lock()
	defer s.mu.Unlock()
	var vecCfg *qdrant.VectorsConfig
	if s.collectionCreated != nil {
		vecCfg = s.collectionCreated.GetVectorsConfig()
	}
	return &qdrant.GetCollectionInfoResponse{
		Result: &qdrant.CollectionInfo{
			Config: &qdrant.CollectionConfig{
				Params: &qdrant.CollectionParams{
					VectorsConfig: vecCfg,
				},
			},
		},
	}, nil
}

func (*scoringPointsService) CreateFieldIndex(_ context.Context, _ *qdrant.CreateFieldIndexCollection) (*qdrant.PointsOperationResponse, error) {
	return &qdrant.PointsOperationResponse{}, nil
}

func (svc *scoringPointsService) QueryGroups(ctx context.Context, req *qdrant.QueryPointGroups) (*qdrant.QueryGroupsResponse, error) {
	s := svc.state
	s.mu.Lock()
	s.lastQueryReq = req
	pts := s.points
	s.mu.Unlock()

	candidates := pts
	usedPrefetch := false
	if len(req.GetPrefetch()) > 0 {
		pf := req.GetPrefetch()[0]
		if pf.GetUsing() == "tokens_mean" {
			usedPrefetch = true
			candidates = selectTopByDenseCosine(pts, extractQueryDense(pf.GetQuery()), int(pf.GetLimit()))
		}
	}

	queryTokens := extractQueryMulti(req.GetQuery())
	scored := make([]scoredCandidate, 0, len(candidates))
	evaluated := 0
	for _, pt := range candidates {
		if ctx.Err() != nil {
			s.mu.Lock()
			s.maxSimEvalCount += evaluated
			s.prefetchUsedOnLast = usedPrefetch
			s.mu.Unlock()
			return nil, ctx.Err()
		}
		score := semantic.MaxSimScore(queryTokens, pt.tokens)
		scored = append(scored, scoredCandidate{point: pt, score: score})
		evaluated++
	}

	s.mu.Lock()
	s.maxSimEvalCount += evaluated
	s.prefetchUsedOnLast = usedPrefetch
	s.mu.Unlock()

	groups := groupScoredCandidates(scored, int(req.GetLimit()), int(req.GetGroupSize()))
	return &qdrant.QueryGroupsResponse{
		Result: &qdrant.GroupsResult{Groups: groups},
	}, nil
}

type scoredCandidate struct {
	point storedScoringPoint
	score float32
}

func selectTopByDenseCosine(pts []storedScoringPoint, queryVec []float32, limit int) []storedScoringPoint {
	if limit <= 0 || limit >= len(pts) {
		return pts
	}
	ranked := make([]scoredCandidate, len(pts))
	for i, pt := range pts {
		ranked[i] = scoredCandidate{
			point: pt,
			score: semantic.CosineSimilarity(queryVec, pt.tokensMean),
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		return ranked[i].score > ranked[j].score
	})
	out := make([]storedScoringPoint, limit)
	for i := range limit {
		out[i] = ranked[i].point
	}
	return out
}

func groupScoredCandidates(scored []scoredCandidate, groupLimit, groupSize int) []*qdrant.PointGroup {
	if groupLimit <= 0 {
		groupLimit = regressionDefaultGroupLimit
	}
	if groupSize <= 0 {
		groupSize = 2
	}
	sort.Slice(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})
	byPage := make(map[string][]*qdrant.ScoredPoint)
	var pageOrder []string
	for _, sc := range scored {
		pid := sc.point.pageID
		if _, seen := byPage[pid]; !seen {
			if len(pageOrder) >= groupLimit {
				continue
			}
			pageOrder = append(pageOrder, pid)
		}
		if len(byPage[pid]) >= groupSize {
			continue
		}
		byPage[pid] = append(byPage[pid], &qdrant.ScoredPoint{
			Id:    qdrant.NewIDUUID(sc.point.id),
			Score: sc.score,
			Payload: qdrant.NewValueMap(map[string]any{
				"page_id":       sc.point.pageID,
				"chunk_ordinal": sc.point.ordinal,
				"chunk_count":   sc.point.chunkCount,
				"chunk_text":    sc.point.text,
			}),
		})
	}
	groups := make([]*qdrant.PointGroup, 0, len(pageOrder))
	for _, pid := range pageOrder {
		groups = append(groups, &qdrant.PointGroup{
			Id:   &qdrant.GroupId{Kind: &qdrant.GroupId_StringValue{StringValue: pid}},
			Hits: byPage[pid],
		})
	}
	return groups
}

func extractQueryDense(q *qdrant.Query) []float32 {
	if q == nil {
		return nil
	}
	nearest := q.GetNearest()
	if nearest == nil {
		return nil
	}
	return nearest.GetDense().GetData()
}

func extractQueryMulti(q *qdrant.Query) [][]float32 {
	if q == nil {
		return nil
	}
	nearest := q.GetNearest()
	if nearest == nil {
		return nil
	}
	md := nearest.GetMultiDense()
	if md == nil {
		return nil
	}
	vecs := md.GetVectors()
	out := make([][]float32, len(vecs))
	for i, v := range vecs {
		out[i] = v.GetData()
	}
	return out
}

func normalizeUnitVec(v []float32) []float32 {
	var normSq float64
	for _, x := range v {
		normSq += float64(x) * float64(x)
	}
	if normSq == 0 {
		return v
	}
	inv := float32(1.0 / math.Sqrt(normSq))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x * inv
	}
	return out
}

var (
	representativeCorpusOnce   sync.Once
	representativeCorpusPoints []storedScoringPoint
	representativeQueryTokens  [][]float32
	representativeCorpusFM     map[string]map[string]any
)

func getRepresentativeMultiVectorCorpus() ([]storedScoringPoint, [][]float32, map[string]map[string]any) {
	representativeCorpusOnce.Do(func() {
		representativeCorpusPoints, representativeQueryTokens, representativeCorpusFM = buildRepresentativeMultiVectorCorpus()
	})
	return representativeCorpusPoints, representativeQueryTokens, representativeCorpusFM
}

func buildRepresentativeMultiVectorCorpus() ([]storedScoringPoint, [][]float32, map[string]map[string]any) {
	rng := rand.New(rand.NewPCG(regressionRNGSeedHigh, regressionRNGSeedLow))

	// Construct a dedicated unit topic direction for planted target pages so recall is testable.
	topicDir := make([]float32, regressionVectorDim)
	for j := range regressionVectorDim {
		topicDir[j] = float32(rng.NormFloat64())
	}
	topicDir = normalizeUnitVec(topicDir)

	points := make([]storedScoringPoint, 0, regressionTotalChunks)
	fmByID := make(map[string]map[string]any, regressionPageCount)

	for pageIdx := range regressionPageCount {
		isTarget := pageIdx < regressionTopicCount
		pageID := fmt.Sprintf("%s%03d", regressionNoisePagePrefix, pageIdx)
		if isTarget {
			pageID = fmt.Sprintf("%s%02d", regressionTargetPagePrefix, pageIdx)
		}
		fmByID[pageID] = map[string]any{
			"identifier": pageID,
			"title":      "Page " + pageID,
		}

		// Each page gets its own random base direction orthogonalized from topicDir for noise pages.
		pageDir := make([]float32, regressionVectorDim)
		for j := range regressionVectorDim {
			pageDir[j] = float32(rng.NormFloat64())
		}
		if !isTarget {
			var proj float32
			for j := range regressionVectorDim {
				proj += pageDir[j] * topicDir[j]
			}
			for j := range regressionVectorDim {
				pageDir[j] -= proj * topicDir[j]
			}
		} else {
			for j := range regressionVectorDim {
				pageDir[j] = regressionTargetWeight*topicDir[j] + regressionNoiseWeight*pageDir[j]
			}
		}
		pageDir = normalizeUnitVec(pageDir)

		for ord := range regressionChunksPerPage {
			toks := make([][]float32, regressionDocTokenCount)
			for t := range regressionDocTokenCount {
				tok := make([]float32, regressionVectorDim)
				for j := range regressionVectorDim {
					tok[j] = pageDir[j] + regressionNoiseWeight*float32(rng.NormFloat64())
				}
				toks[t] = normalizeUnitVec(tok)
			}
			points = append(points, storedScoringPoint{
				id:         fmt.Sprintf("00000000-0000-5000-8000-%012d", pageIdx*regressionChunksPerPage+ord),
				pageID:     pageID,
				ordinal:    int64(ord),
				chunkCount: regressionChunksPerPage,
				text:       fmt.Sprintf("Chunk %d of %s", ord, pageID),
				tokens:     toks,
				tokensMean: semantic.MeanPoolNormalize(toks),
			})
		}
	}

	queryTokens := make([][]float32, regressionQueryTokenCount)
	for t := range regressionQueryTokenCount {
		tok := make([]float32, regressionVectorDim)
		for j := range regressionVectorDim {
			tok[j] = topicDir[j] + regressionQueryNoiseWeight*float32(rng.NormFloat64())
		}
		queryTokens[t] = normalizeUnitVec(tok)
	}

	return points, queryTokens, fmByID
}

type fixedMultiVectorEmbedder struct {
	queryTokens [][]float32
}

func (*fixedMultiVectorEmbedder) Mode() semantic.EmbeddingMode {
	return semantic.EmbeddingModeMultiVector
}

func (*fixedMultiVectorEmbedder) ModelAlias() string { return "wiki-embed-regression" }

func (e *fixedMultiVectorEmbedder) Embed(_ context.Context, _ semantic.InputType, texts []string) ([]semantic.Embedding, error) {
	out := make([]semantic.Embedding, len(texts))
	for i := range texts {
		out[i] = semantic.Embedding{
			Mode:  semantic.EmbeddingModeMultiVector,
			Multi: e.queryTokens,
		}
	}
	return out, nil
}

var _ = Describe("SemanticSearch latency and indexed fast-path regression guard", func() {
	When("querying SemanticSearch through QdrantStore against a representative 2,500-chunk multivector index under the 3s harness budget", func() {
		var (
			resp            *apiv1.SemanticSearchResponse
			searchErr       error
			elapsed         time.Duration
			maxSimEvals     int
			usedPrefetch    bool
			createdSchema   *qdrant.CreateCollection
			targetHitsFound int
		)

		BeforeEach(func() {
			corpus, queryTokens, fmByID := getRepresentativeMultiVectorCorpus()
			qdrantSrv := newScoringQdrantServer("wiki_chunks", corpus)

			lis, listenErr := net.Listen("tcp", "127.0.0.1:0")
			Expect(listenErr).NotTo(HaveOccurred())
			grpcSrv := grpc.NewServer()
			qdrant.RegisterCollectionsServer(grpcSrv, &scoringCollectionsService{state: qdrantSrv})
			qdrant.RegisterPointsServer(grpcSrv, &scoringPointsService{state: qdrantSrv})
			go func() {
				_ = grpcSrv.Serve(lis)
			}()
			DeferCleanup(func() {
				grpcSrv.Stop()
				_ = lis.Close()
			})

			store, storeErr := semantic.NewQdrantStore(
				lis.Addr().String(), "", false, "wiki_chunks", semantic.DefaultQdrantQueryTimeout, semantic.DefaultQdrantIndexTimeout,
			)
			Expect(storeErr).NotTo(HaveOccurred())
			DeferCleanup(func() { Expect(store.Close()).To(Succeed()) })

			// Ensure collection creation writes the indexed two-stage schema structurally.
			Expect(store.EnsureCollection(context.Background(), semantic.EmbeddingModeMultiVector, regressionVectorDim)).To(Succeed())

			mockPages := &MockPageReaderMutator{FrontmatterByID: fmByID}
			fmIdx := frontmatter.NewIndex(mockPages)
			for id := range fmByID {
				Expect(fmIdx.AddPageToIndex(wikipage.PageIdentifier(id))).To(Succeed())
			}

			chunker, chunkErr := semantic.NewChunker(semantic.DefaultChunkTargetChars, semantic.DefaultChunkOverlapChars)
			Expect(chunkErr).NotTo(HaveOccurred())
			semanticIdx, idxErr := semantic.NewIndex(mockPages, chunker, &fixedMultiVectorEmbedder{queryTokens: queryTokens}, store, nil)
			Expect(idxErr).NotTo(HaveOccurred())
			DeferCleanup(func() { Expect(semanticIdx.Close()).To(Succeed()) })
			semanticIdx.MarkReady()

			apiServer := mustNewServer(mockPages, nil, fmIdx).WithSemanticSearcher(semanticIdx)

			// Exercise the exact production pre-inference memory request under the 3s attempt budget.
			reqCtx, cancel := context.WithTimeout(context.Background(), regressionHarnessAttemptBudget)
			defer cancel()

			start := time.Now()
			resp, searchErr = apiServer.SemanticSearch(reqCtx, &apiv1.SemanticSearchRequest{
				Query:            "What has been happening this week?",
				Limit:            5,
				MaxChunksPerPage: 2,
			})
			elapsed = time.Since(start)

			qdrantSrv.mu.Lock()
			maxSimEvals = qdrantSrv.maxSimEvalCount
			usedPrefetch = qdrantSrv.prefetchUsedOnLast
			createdSchema = qdrantSrv.collectionCreated
			qdrantSrv.mu.Unlock()

			seenTargets := make(map[string]bool)
			for _, res := range resp.GetResults() {
				id := res.GetIdentifier()
				if len(id) >= len(regressionTargetPagePrefix) && id[:len(regressionTargetPagePrefix)] == regressionTargetPagePrefix {
					seenTargets[id] = true
				}
			}
			targetHitsFound = len(seenTargets)
		})

		It("should succeed well inside the 3s harness latency budget", func() {
			Expect(searchErr).NotTo(HaveOccurred())
			Expect(elapsed).To(BeNumerically("<", regressionLatencyCeiling))
			Expect(resp.GetResults()).To(HaveLen(5))
		})

		It("should structurally use dense tokens_mean prefetch and bound MaxSim rescoring to prefetched candidates", func() {
			Expect(usedPrefetch).To(BeTrue())
			Expect(maxSimEvals).To(BeNumerically("<=", regressionMaxAllowedMaxSimEvals))
			Expect(maxSimEvals).To(BeNumerically("<", regressionTotalChunks/4))
		})

		It("should configure tokens with disabled HNSW (m=0, payload_m=0) and tokens_mean dense HNSW", func() {
			Expect(createdSchema).NotTo(BeNil())
			Expect(semantic.HasDisabledMultiVectorHNSW(&qdrant.CollectionInfo{
				Config: &qdrant.CollectionConfig{
					Params: &qdrant.CollectionParams{VectorsConfig: createdSchema.GetVectorsConfig()},
				},
			})).To(BeTrue())
			Expect(semantic.HasIndexedPrefetchSchema(&qdrant.CollectionInfo{
				Config: &qdrant.CollectionConfig{
					Params: &qdrant.CollectionParams{VectorsConfig: createdSchema.GetVectorsConfig()},
				},
			}, regressionVectorDim)).To(BeTrue())
		})

		It("should preserve high retrieval quality for planted semantically relevant pages", func() {
			Expect(targetHitsFound).To(BeNumerically(">=", 3))
		})
	})

	When("a negative-control unprefetched direct multivector query hits the same scoring server", func() {
		var (
			unprefetchedEvals int
			usedPrefetch      bool
		)

		BeforeEach(func() {
			corpus, queryTokens, _ := getRepresentativeMultiVectorCorpus()
			qdrantSrv := newScoringQdrantServer("wiki_chunks", corpus)
			ptsSvc := &scoringPointsService{state: qdrantSrv}

			usingTokens := "tokens"
			groupLimit := regressionOverfetchGroups
			groupSize := uint64(2)
			_, err := ptsSvc.QueryGroups(context.Background(), &qdrant.QueryPointGroups{
				CollectionName: "wiki_chunks",
				Query:          qdrant.NewQueryMulti(queryTokens),
				Using:          &usingTokens,
				GroupBy:        "page_id",
				Limit:          &groupLimit,
				GroupSize:      &groupSize,
			})
			Expect(err).NotTo(HaveOccurred())

			qdrantSrv.mu.Lock()
			unprefetchedEvals = qdrantSrv.maxSimEvalCount
			usedPrefetch = qdrantSrv.prefetchUsedOnLast
			qdrantSrv.mu.Unlock()
		})

		It("should blow past the structural MaxSim evaluation cap by scanning the entire corpus", func() {
			Expect(usedPrefetch).To(BeFalse())
			Expect(unprefetchedEvals).To(Equal(regressionTotalChunks))
			Expect(unprefetchedEvals).To(BeNumerically(">", regressionMaxAllowedMaxSimEvals))
		})
	})
})
