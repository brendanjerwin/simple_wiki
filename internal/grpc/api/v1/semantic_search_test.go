//revive:disable:dot-imports
package v1_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/index/frontmatter"
	"github.com/brendanjerwin/simple_wiki/index/semantic"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
)

type bufferWriteCloser struct {
	bytes.Buffer
}

func (*bufferWriteCloser) Close() error { return nil }

// stubSemanticSearcher is a controllable test double for v1.SemanticSearcher.
type stubSemanticSearcher struct {
	ready   bool
	results []semantic.SearchResult
	errs    []error
	calls   []stubSearchCall
}

type stubSearchCall struct {
	query            string
	groupLimit       int
	maxChunksPerPage int
	minScore         *float32
	includePageIDs   []string
	excludePageIDs   []string
}

func (s *stubSemanticSearcher) IsReady() bool {
	return s.ready
}

func (s *stubSemanticSearcher) Search(
	_ context.Context,
	queryText string,
	groupLimit int,
	maxChunksPerPage int,
	minScore *float32,
	includePageIDs []string,
	excludePageIDs []string,
) (semantic.SearchResult, error) {
	idx := len(s.calls)
	s.calls = append(s.calls, stubSearchCall{
		query:            queryText,
		groupLimit:       groupLimit,
		maxChunksPerPage: maxChunksPerPage,
		minScore:         minScore,
		includePageIDs:   includePageIDs,
		excludePageIDs:   excludePageIDs,
	})
	if idx < len(s.errs) && s.errs[idx] != nil {
		return semantic.SearchResult{}, s.errs[idx]
	}
	if idx < len(s.results) {
		return s.results[idx], nil
	}
	if len(s.results) > 0 {
		return s.results[len(s.results)-1], nil
	}
	return semantic.SearchResult{IndexReady: s.ready}, nil
}

// conceptStubEmbedder maps semantic concepts to orthogonal multi-vector axes so tests
// verify real chunking, indexing, MaxSim ranking, and paraphrase matching offline.
type conceptStubEmbedder struct{}

func (*conceptStubEmbedder) ModelAlias() string { return "wiki-embed-stub" }

func (*conceptStubEmbedder) Mode() semantic.EmbeddingMode { return semantic.EmbeddingModeMultiVector }

const conceptAxisBaseline float32 = 0.05

const (
	conceptAxisBaking     = 0
	conceptAxisFinance    = 1
	conceptAxisPlumbing   = 2
	conceptAxisSystemHelp = 3
)

func (*conceptStubEmbedder) Embed(_ context.Context, _ semantic.InputType, texts []string) ([]semantic.Embedding, error) {
	out := make([]semantic.Embedding, 0, len(texts))
	for _, t := range texts {
		lower := strings.ToLower(t)
		vec := []float32{conceptAxisBaseline, conceptAxisBaseline, conceptAxisBaseline, conceptAxisBaseline}
		if strings.Contains(lower, "sourdough") || strings.Contains(lower, "fermentation") || strings.Contains(lower, "bread") {
			vec[conceptAxisBaking] = 1.0
		}
		if strings.Contains(lower, "payroll") || strings.Contains(lower, "compensation") || strings.Contains(lower, "salary") {
			vec[conceptAxisFinance] = 1.0
		}
		if strings.Contains(lower, "plumbing") || strings.Contains(lower, "shutoff") || strings.Contains(lower, "water valve") {
			vec[conceptAxisPlumbing] = 1.0
		}
		if strings.Contains(lower, "system help") || strings.Contains(lower, "documentation") {
			vec[conceptAxisSystemHelp] = 1.0
		}
		out = append(out, semantic.Embedding{
			Mode:  semantic.EmbeddingModeMultiVector,
			Multi: [][]float32{vec},
		})
	}
	return out, nil
}

// mapPageReader serves multiple pages (frontmatter + markdown) for end-to-end SemanticSearch tests.
type mapPageReader struct {
	*MockPageReaderMutator
	markdownByID map[string]wikipage.Markdown
}

func (m *mapPageReader) ReadMarkdown(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.Markdown, error) {
	if m.ErrByID != nil {
		if err, ok := m.ErrByID[string(id)]; ok {
			return "", "", err
		}
	}
	if md, ok := m.markdownByID[string(id)]; ok {
		return id, md, nil
	}
	return "", "", os.ErrNotExist
}

var _ = Describe("SemanticSearch RPC", func() {
	var (
		ctx context.Context
	)

	BeforeEach(func() {
		ctx = context.Background()
	})

	When("semantic search is disabled", func() {
		var err error

		BeforeEach(func() {
			s := mustNewServer(&MockPageReaderMutator{}, nil, nil)
			_, err = s.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{Query: "baking bread"})
		})

		It("should return FailedPrecondition pointing callers to SearchContent", func() {
			Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "SearchContent"))
		})
	})

	Describe("request validation", func() {
		var (
			server *v1.Server
		)

		BeforeEach(func() {
			stub := &stubSemanticSearcher{ready: true}
			server = mustNewServer(&MockPageReaderMutator{}, nil, nil).WithSemanticSearcher(stub)
		})

		When("query is blank", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{Query: "   "})
			})

			It("should return InvalidArgument", func() {
				Expect(err).To(HaveGrpcStatus(codes.InvalidArgument, "query cannot be empty"))
			})
		})

		When("limit is negative", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{Query: "bread", Limit: -1})
			})

			It("should return InvalidArgument", func() {
				Expect(err).To(HaveGrpcStatus(codes.InvalidArgument, "limit must be >= 0"))
			})
		})

		When("max_chunks_per_page is negative", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{Query: "bread", MaxChunksPerPage: -2})
			})

			It("should return InvalidArgument", func() {
				Expect(err).To(HaveGrpcStatus(codes.InvalidArgument, "max_chunks_per_page must be >= 0"))
			})
		})
	})

	Describe("upstream error mapping", func() {
		DescribeTable("maps semantic sentinel errors to explicit gRPC status codes",
			func(upstreamErr error, expectedCode codes.Code) {
				stub := &stubSemanticSearcher{ready: true, errs: []error{upstreamErr}}
				s := mustNewServer(&MockPageReaderMutator{}, nil, nil).WithSemanticSearcher(stub)

				_, err := s.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{Query: "test query"})

				Expect(err).To(HaveGrpcStatusWithSubstr(expectedCode, "semantic search"))
			},
			Entry("ErrDisabled maps to FailedPrecondition", semantic.ErrDisabled, codes.FailedPrecondition),
			Entry("ErrSchemaMismatch maps to FailedPrecondition", semantic.ErrSchemaMismatch, codes.FailedPrecondition),
			Entry("ErrInvalidInput maps to InvalidArgument", semantic.ErrInvalidInput, codes.InvalidArgument),
			Entry("ErrDeadlineExceeded maps to DeadlineExceeded", semantic.ErrDeadlineExceeded, codes.DeadlineExceeded),
			Entry("context.DeadlineExceeded maps to DeadlineExceeded", context.DeadlineExceeded, codes.DeadlineExceeded),
			Entry("ErrRateLimited maps to ResourceExhausted", semantic.ErrRateLimited, codes.ResourceExhausted),
			Entry("ErrUpstreamUnavailable maps to Unavailable", semantic.ErrUpstreamUnavailable, codes.Unavailable),
			Entry("unclassified upstream error maps to Unavailable", errors.New("unexpected backend error"), codes.Unavailable),
		)
	})

	Describe("end-to-end indexing, paraphrase search, live authorization, and filtering", func() {
		var (
			reader      *mapPageReader
			fmIndex     *frontmatter.Index
			semanticIdx *semantic.Index
			server      *v1.Server
		)

		BeforeEach(func() {
			baseMock := &MockPageReaderMutator{
				FrontmatterByID: map[string]map[string]any{
					"sourdough_notes": {
						"identifier": "sourdough_notes",
						"title":      "Weekend Sourdough Loaf",
						"tags":       []any{"baking", "kitchen"},
						"category":   "recipes",
					},
					"private_compensation": {
						"identifier": "private_compensation",
						"title":      "Private Compensation Notes",
						"category":   "finance",
						"wiki": map[string]any{
							"authorization": map[string]any{
								"owners":             []any{"brendan@example.com"},
								"allow_agent_access": false,
							},
						},
					},
					"house_maintenance": {
						"identifier": "house_maintenance",
						"title":      "House Plumbing Guide",
						"category":   "home",
					},
					"help_search": {
						"identifier": "help_search",
						"title":      "Search System Help",
						"wiki": map[string]any{
							"system": true,
						},
					},
				},
			}
			reader = &mapPageReader{
				MockPageReaderMutator: baseMock,
				markdownByID: map[string]wikipage.Markdown{
					"sourdough_notes":      "# Sourdough\n\n## Bulk Fermentation\n\nLet the dough rest for four hours at room temperature.",
					"private_compensation": "# Salary\n\n## Annual Bonus\n\nConfidential salary and compensation schedule.",
					"house_maintenance":    "# Plumbing\n\n## Main Shutoff\n\nThe main water valve shutoff is in the basement corner.",
					"help_search":          "# Help\n\nSystem help documentation for wiki search.",
				},
			}

			fmIndex = frontmatter.NewIndex(reader)
			for _, id := range []wikipage.PageIdentifier{"sourdough_notes", "private_compensation", "house_maintenance", "help_search"} {
				Expect(fmIndex.AddPageToIndex(id)).To(Succeed())
			}

			chunker, err := semantic.NewChunker(1600, 200)
			Expect(err).NotTo(HaveOccurred())

			store := semantic.NewFakeVectorStore()
			semanticIdx, err = semantic.NewIndex(reader, chunker, &conceptStubEmbedder{}, store, nil)
			Expect(err).NotTo(HaveOccurred())

			for _, id := range []wikipage.PageIdentifier{"sourdough_notes", "private_compensation", "house_maintenance", "help_search"} {
				Expect(semanticIdx.AddPageToIndex(id)).To(Succeed())
			}
			semanticIdx.MarkReady()

			server = mustNewServer(reader, nil, fmIndex).WithSemanticSearcher(semanticIdx)
		})

		AfterEach(func() {
			Expect(semanticIdx.Close()).To(Succeed())
		})

		When("searching by paraphrase", func() {
			var (
				resp *apiv1.SemanticSearchResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{
					Query:                   "bread fermentation timing",
					Limit:                   2,
					FrontmatterKeysToReturn: []string{"category"},
					ExcludeSystemPages:      proto.Bool(true),
				})
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should mark index_ready as true", func() {
				Expect(resp.GetIndexReady()).To(BeTrue())
			})

			It("should rank the sourdough chunk first with provenance and live frontmatter", func() {
				Expect(resp.GetResults()).NotTo(BeEmpty())
				top := resp.GetResults()[0]
				Expect(top.GetIdentifier()).To(Equal("sourdough_notes"))
				Expect(top.GetTitle()).To(Equal("Weekend Sourdough Loaf"))
				Expect(top.GetHeadingPath()).To(Equal([]string{"Sourdough", "Bulk Fermentation"}))
				Expect(top.GetHeadingSlug()).To(Equal("bulk-fermentation"))
				Expect(top.GetChunkText()).To(ContainSubstring("four hours"))
				Expect(top.GetFrontmatter()).To(HaveKeyWithValue("category", "recipes"))
			})
		})

		When("an agent queries a topic on a restricted page with allow_agent_access=false", func() {
			var (
				resp *apiv1.SemanticSearchResponse
				err  error
			)

			BeforeEach(func() {
				agentIdentity := tailscale.NewAgentIdentity("brendan@example.com", "Brendan", "")
				agentCtx := tailscale.ContextWithIdentity(ctx, agentIdentity)
				resp, err = server.SemanticSearch(agentCtx, &apiv1.SemanticSearchRequest{
					Query:    "salary and compensation schedule",
					MinScore: proto.Float32(0.5),
				})
			})

			It("should succeed without leaking the restricted page", func() {
				Expect(err).NotTo(HaveOccurred())
				for _, r := range resp.GetResults() {
					Expect(r.GetIdentifier()).NotTo(Equal("private_compensation"))
				}
			})
		})

		When("the owner queries the same restricted page as a human", func() {
			var (
				resp *apiv1.SemanticSearchResponse
				err  error
			)

			BeforeEach(func() {
				ownerIdentity := tailscale.NewIdentity("brendan@example.com", "Brendan", "")
				ownerCtx := tailscale.ContextWithIdentity(ctx, ownerIdentity)
				resp, err = server.SemanticSearch(ownerCtx, &apiv1.SemanticSearchRequest{
					Query:    "salary and compensation schedule",
					MinScore: proto.Float32(0.5),
				})
			})

			It("should return the restricted page to its authorized owner", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.GetResults()).NotTo(BeEmpty())
				Expect(resp.GetResults()[0].GetIdentifier()).To(Equal("private_compensation"))
			})
		})

		When("a previously indexed page has been deleted from disk (stale Qdrant chunk)", func() {
			var (
				resp *apiv1.SemanticSearchResponse
				err  error
			)

			BeforeEach(func() {
				delete(reader.FrontmatterByID, "house_maintenance")
				resp, err = server.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{
					Query:    "main water valve shutoff",
					MinScore: proto.Float32(0.5),
				})
			})

			It("should fail closed and omit the deleted page", func() {
				Expect(err).NotTo(HaveOccurred())
				for _, r := range resp.GetResults() {
					Expect(r.GetIdentifier()).NotTo(Equal("house_maintenance"))
				}
			})
		})

		When("exclude_system_pages is true", func() {
			var (
				resp *apiv1.SemanticSearchResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{
					Query:              "system help documentation",
					ExcludeSystemPages: proto.Bool(true),
				})
			})

			It("should exclude wiki.system=true pages", func() {
				Expect(err).NotTo(HaveOccurred())
				for _, r := range resp.GetResults() {
					Expect(r.GetIdentifier()).NotTo(Equal("help_search"))
				}
			})
		})

		When("frontmatter_key_include_filters matches no pages", func() {
			var (
				resp *apiv1.SemanticSearchResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{
					Query:                        "bread fermentation",
					FrontmatterKeyIncludeFilters: []string{"nonexistent_key"},
				})
			})

			It("should short-circuit with empty results and accurate index_ready", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.GetResults()).To(BeEmpty())
				Expect(resp.GetIndexReady()).To(BeTrue())
			})
		})

		When("frontmatter_key_exclude_filters excludes matching pages", func() {
			var (
				resp *apiv1.SemanticSearchResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{
					Query:                        "bread fermentation",
					FrontmatterKeyExcludeFilters: []string{"tags"},
				})
			})

			It("should omit pages having the excluded frontmatter key", func() {
				Expect(err).NotTo(HaveOccurred())
				for _, r := range resp.GetResults() {
					Expect(r.GetIdentifier()).NotTo(Equal("sourdough_notes"))
				}
			})
		})
	})

	Describe("overfetch refill when restricted pages crowd the initial batch", func() {
		var (
			stub *stubSemanticSearcher
			resp *apiv1.SemanticSearchResponse
			err  error
		)

		BeforeEach(func() {
			fmByID := make(map[string]map[string]any)
			firstBatch := make([]semantic.SearchHit, 0, 20)
			for i := range 20 {
				id := fmt.Sprintf("secret_%02d", i)
				fmByID[id] = map[string]any{
					"identifier": id,
					"title":      "Secret Page",
					"wiki": map[string]any{
						"authorization": map[string]any{
							"owners":             []any{"owner@example.com"},
							"allow_agent_access": false,
						},
					},
				}
				firstBatch = append(firstBatch, semantic.SearchHit{
					PageID: id,
					Text:   "secret chunk",
					Score:  0.95,
				})
			}
			fmByID["public_note"] = map[string]any{
				"identifier": "public_note",
				"title":      "Public Note",
			}

			stub = &stubSemanticSearcher{
				ready: true,
				results: []semantic.SearchResult{
					{Hits: firstBatch, IndexReady: true, EmbedDurationMs: 12, SearchDurationMs: 5},
					{
						Hits: []semantic.SearchHit{
							{PageID: "public_note", Text: "visible note", Score: 0.80},
						},
						IndexReady:       true,
						SearchDurationMs: 4,
					},
				},
			}

			mock := &MockPageReaderMutator{FrontmatterByID: fmByID}
			s := mustNewServer(mock, nil, nil).WithSemanticSearcher(stub)

			agentCtx := tailscale.ContextWithIdentity(ctx, tailscale.NewAgentIdentity("owner@example.com", "Owner", ""))
			resp, err = s.SemanticSearch(agentCtx, &apiv1.SemanticSearchRequest{
				Query: "notes",
				Limit: 2,
			})
		})

		It("should succeed", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should run exactly one bounded refill query excluding already-checked pages", func() {
			Expect(stub.calls).To(HaveLen(2))
			Expect(stub.calls[1].excludePageIDs).To(HaveLen(20))
			Expect(stub.calls[1].excludePageIDs).To(ContainElement("secret_00"))
		})

		It("should return only the authorized result from the refill batch", func() {
			Expect(resp.GetResults()).To(HaveLen(1))
			Expect(resp.GetResults()[0].GetIdentifier()).To(Equal("public_note"))
			Expect(resp.GetSearchDurationMs()).To(Equal(int64(9)))
		})
	})

	Describe("fail-closed error handling when ReadFrontMatter returns an I/O error", func() {
		var (
			resp *apiv1.SemanticSearchResponse
			err  error
		)

		BeforeEach(func() {
			stub := &stubSemanticSearcher{
				ready: true,
				results: []semantic.SearchResult{
					{
						Hits: []semantic.SearchHit{
							{PageID: "corrupt_page", Text: "unreadable", Score: 0.99},
						},
						IndexReady: true,
					},
				},
			}
			mock := &MockPageReaderMutator{
				ErrByID: map[string]error{
					"corrupt_page": errors.New("disk I/O failure"),
				},
			}
			s := mustNewServer(mock, nil, nil).WithSemanticSearcher(stub)
			resp, err = s.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{Query: "anything"})
		})

		It("should succeed and omit the unreadable page rather than leaking it", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.GetResults()).To(BeEmpty())
		})
	})

	Describe("include filter pushdown, upper clamping, and refill error degradation", func() {
		When("limit and max_chunks_per_page exceed upper bounds and include filters match pages", func() {
			var (
				stub *stubSemanticSearcher
				resp *apiv1.SemanticSearchResponse
				err  error
			)

			BeforeEach(func() {
				fmByID := map[string]map[string]any{
					"tagged_page": {
						"identifier": "tagged_page",
						"title":      "Tagged Page",
						"category":   "recipes",
					},
				}
				mock := &MockPageReaderMutator{FrontmatterByID: fmByID}
				fmIdx := frontmatter.NewIndex(mock)
				Expect(fmIdx.AddPageToIndex("tagged_page")).To(Succeed())

				stub = &stubSemanticSearcher{
					ready: true,
					results: []semantic.SearchResult{
						{
							Hits:       []semantic.SearchHit{{PageID: "tagged_page", Text: "recipe chunk", Score: 0.9}},
							IndexReady: true,
						},
					},
				}
				s := mustNewServer(mock, nil, fmIdx).WithSemanticSearcher(stub)
				resp, err = s.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{
					Query:                        "recipe",
					Limit:                        500,
					MaxChunksPerPage:             50,
					FrontmatterKeyIncludeFilters: []string{"category"},
				})
			})

			It("should clamp request bounds and push matching include page IDs to the searcher", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(stub.calls).To(HaveLen(1))
				Expect(stub.calls[0].maxChunksPerPage).To(Equal(10))
				Expect(stub.calls[0].includePageIDs).To(ConsistOf("tagged_page"))
				Expect(resp.GetResults()).To(HaveLen(1))
			})
		})

		When("the bounded refill query fails after returning partial authorized results", func() {
			var (
				resp *apiv1.SemanticSearchResponse
				err  error
			)

			BeforeEach(func() {
				fmByID := make(map[string]map[string]any)
				firstBatch := make([]semantic.SearchHit, 0, 20)
				fmByID["allowed_first"] = map[string]any{"identifier": "allowed_first", "title": "Allowed"}
				firstBatch = append(firstBatch, semantic.SearchHit{PageID: "allowed_first", Text: "visible", Score: 0.99})
				for i := range 19 {
					id := fmt.Sprintf("restricted_%02d", i)
					fmByID[id] = map[string]any{
						"identifier": id,
						"wiki": map[string]any{
							"authorization": map[string]any{
								"owners":             []any{"owner@example.com"},
								"allow_agent_access": false,
							},
						},
					}
					firstBatch = append(firstBatch, semantic.SearchHit{PageID: id, Text: "hidden", Score: 0.9})
				}

				stub := &stubSemanticSearcher{
					ready:   true,
					results: []semantic.SearchResult{{Hits: firstBatch, IndexReady: true}},
					errs:    []error{nil, semantic.ErrDeadlineExceeded},
				}
				mock := &MockPageReaderMutator{FrontmatterByID: fmByID}
				s := mustNewServer(mock, nil, nil).WithSemanticSearcher(stub)

				agentCtx := tailscale.ContextWithIdentity(ctx, tailscale.NewAgentIdentity("owner@example.com", "Owner", ""))
				resp, err = s.SemanticSearch(agentCtx, &apiv1.SemanticSearchRequest{Query: "notes", Limit: 5})
			})

			It("should degrade gracefully and return the authorized initial results", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.GetResults()).To(HaveLen(1))
				Expect(resp.GetResults()[0].GetIdentifier()).To(Equal("allowed_first"))
			})
		})

		When("the vector store search duration exceeds the slow-query warning threshold", func() {
			var (
				logOutput string
				err       error
			)

			BeforeEach(func() {
				logBuf := &bufferWriteCloser{}
				logger := lumber.NewBasicLogger(logBuf, lumber.WARN)
				mock := &MockPageReaderMutator{
					FrontmatterByID: map[string]map[string]any{
						"slow_page": {"identifier": "slow_page", "title": "Slow Page"},
					},
				}
				stub := &stubSemanticSearcher{
					ready: true,
					results: []semantic.SearchResult{
						{
							Hits:             []semantic.SearchHit{{PageID: "slow_page", Text: "hit", Score: 0.9}},
							IndexReady:       true,
							EmbedDurationMs:  80,
							SearchDurationMs: 1850,
						},
					},
				}
				fmIdx := frontmatter.NewIndex(mock)
				Expect(fmIdx.AddPageToIndex("slow_page")).To(Succeed())

				srv, createErr := v1.NewServer(
					v1.BuildInfo{Commit: "test"}, mock, noOpBleveIndexQueryer{}, fmIdx, logger, noOpChatBufferManager{}, noOpPageOpener{},
				)
				Expect(createErr).NotTo(HaveOccurred())
				srv.WithSemanticSearcher(stub)

				_, err = srv.SemanticSearch(ctx, &apiv1.SemanticSearchRequest{Query: "slow query", Limit: 5})
				logOutput = logBuf.String()
			})

			It("should succeed and log a slow-query warning with latency breakdown", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(logOutput).To(ContainSubstring("SemanticSearch slow query"))
				Expect(logOutput).To(ContainSubstring("search_duration_ms=1850"))
			})
		})
	})
})
