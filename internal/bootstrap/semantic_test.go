//revive:disable:dot-imports
package bootstrap

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/index/semantic"
	grpcapi "github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/observability"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/server/pagestore"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
)

type stubBootstrapEmbedder struct{}

func (*stubBootstrapEmbedder) ModelAlias() string           { return "wiki-embed-test" }
func (*stubBootstrapEmbedder) Mode() semantic.EmbeddingMode { return semantic.EmbeddingModeMultiVector }
func (*stubBootstrapEmbedder) Embed(_ context.Context, _ semantic.InputType, texts []string) ([]semantic.Embedding, error) {
	out := make([]semantic.Embedding, len(texts))
	for i := range texts {
		out[i] = semantic.Embedding{
			Mode:  semantic.EmbeddingModeMultiVector,
			Multi: [][]float32{{1, 0, 0, 0}},
		}
	}
	return out, nil
}

type deadlineCapturingQdrantPointsServer struct {
	qdrant.UnimplementedPointsServer
	mu               sync.Mutex
	capturedDeadline time.Duration
	hasDeadline      bool
}

func (s *deadlineCapturingQdrantPointsServer) QueryGroups(ctx context.Context, _ *qdrant.QueryPointGroups) (*qdrant.QueryGroupsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if deadline, ok := ctx.Deadline(); ok {
		s.capturedDeadline = time.Until(deadline)
		s.hasDeadline = true
	}
	return &qdrant.QueryGroupsResponse{Result: &qdrant.GroupsResult{}}, nil
}

func mapLookup(vals map[string]string) func(string) string {
	return func(key string) string {
		return vals[key]
	}
}

var _ = Describe("parseSemanticEnv", func() {
	When("SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED is unset", func() {
		var (
			parsed parsedSemanticEnv
			err    error
		)

		BeforeEach(func() {
			parsed, err = parseSemanticEnv(mapLookup(map[string]string{}))
		})

		It("should succeed with semantic search disabled", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed.enabled).To(BeFalse())
			Expect(parsed.missingRequired).To(BeEmpty())
		})
	})

	When("SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED is false", func() {
		var (
			parsed parsedSemanticEnv
			err    error
		)

		BeforeEach(func() {
			parsed, err = parseSemanticEnv(mapLookup(map[string]string{
				envSemanticSearchEnabled: "false",
			}))
		})

		It("should succeed with semantic search disabled", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed.enabled).To(BeFalse())
		})
	})

	When("enabled is true but required env vars are absent", func() {
		var (
			parsed parsedSemanticEnv
			err    error
		)

		BeforeEach(func() {
			parsed, err = parseSemanticEnv(mapLookup(map[string]string{
				envSemanticSearchEnabled: "true",
				envEmbedModel:            "wiki-embed",
			}))
		})

		It("should report graceful absence and list missing variable names", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed.enabled).To(BeFalse())
			Expect(parsed.missingRequired).To(ConsistOf(
				envOmniRouteBaseURL,
				envOmniRouteAPIKey,
				envQdrantAddr,
			))
		})
	})

	When("enabled with all required env vars and defaults", func() {
		var (
			parsed parsedSemanticEnv
			err    error
		)

		BeforeEach(func() {
			parsed, err = parseSemanticEnv(mapLookup(map[string]string{
				envSemanticSearchEnabled: "true",
				envOmniRouteBaseURL:      "http://omniroute.example.test:8080",
				envOmniRouteAPIKey:       "test-secret-key",
				envEmbedModel:            "test-embed-alias",
				envQdrantAddr:            "192.0.2.10:6334",
			}))
		})

		It("should enable semantic search with expected defaults", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed.enabled).To(BeTrue())
			Expect(parsed.omniRouteBaseURL).To(Equal("http://omniroute.example.test:8080"))
			Expect(parsed.omniRouteAPIKey).To(Equal("test-secret-key"))
			Expect(parsed.embedModel).To(Equal("test-embed-alias"))
			Expect(parsed.qdrantAddr).To(Equal("192.0.2.10:6334"))
			Expect(parsed.qdrantCollection).To(Equal(defaultSemanticCollection))
			Expect(parsed.qdrantUseTLS).To(BeFalse())
			Expect(parsed.embedMode).To(Equal(semantic.EmbeddingModeMultiVector))
			Expect(parsed.scoreThreshold).To(BeNil())
			Expect(parsed.chunkTargetChars).To(Equal(defaultChunkTargetChars))
			Expect(parsed.chunkOverlapChars).To(Equal(defaultChunkOverlapChars))
		})
	})

	When("optional tuning and TLS vars are configured", func() {
		var (
			parsed parsedSemanticEnv
			err    error
		)

		BeforeEach(func() {
			parsed, err = parseSemanticEnv(mapLookup(map[string]string{
				envSemanticSearchEnabled:  "1",
				envOmniRouteBaseURL:       "http://omniroute.example.test:8080",
				envOmniRouteAPIKey:        "test-secret-key",
				envEmbedModel:             "test-embed-alias",
				envQdrantAddr:             "qdrant.example.test:443",
				envQdrantAPIKey:           "qdrant-secret",
				envQdrantUseTLS:           "true",
				envQdrantCollection:       "wiki_chunks_v2",
				envEmbedMode:              "dense",
				envEmbedScoreThreshold:    "0.42",
				envEmbedChunkTargetChars:  "1200",
				envEmbedChunkOverlapChars: "150",
			}))
		})

		It("should parse all optional overrides", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed.enabled).To(BeTrue())
			Expect(parsed.qdrantAPIKey).To(Equal("qdrant-secret"))
			Expect(parsed.qdrantUseTLS).To(BeTrue())
			Expect(parsed.qdrantCollection).To(Equal("wiki_chunks_v2"))
			Expect(parsed.embedMode).To(Equal(semantic.EmbeddingModeDense))
			Expect(parsed.scoreThreshold).NotTo(BeNil())
			Expect(*parsed.scoreThreshold).To(BeNumerically("~", 0.42, 0.001))
			Expect(parsed.chunkTargetChars).To(Equal(1200))
			Expect(parsed.chunkOverlapChars).To(Equal(150))
		})
	})

	When("SIMPLE_WIKI_EMBED_MODE has an invalid value", func() {
		var err error

		BeforeEach(func() {
			_, err = parseSemanticEnv(mapLookup(map[string]string{
				envSemanticSearchEnabled: "true",
				envOmniRouteBaseURL:      "http://omniroute.example.test:8080",
				envOmniRouteAPIKey:       "test-secret-key",
				envEmbedModel:            "test-embed-alias",
				envQdrantAddr:            "192.0.2.10:6334",
				envEmbedMode:             "sparse",
			}))
		})

		It("should return a specific validation error", func() {
			Expect(err).To(MatchError(ContainSubstring("unsupported mode")))
		})
	})

	When("SIMPLE_WIKI_EMBED_SCORE_THRESHOLD is non-numeric", func() {
		var err error

		BeforeEach(func() {
			_, err = parseSemanticEnv(mapLookup(map[string]string{
				envSemanticSearchEnabled: "true",
				envOmniRouteBaseURL:      "http://omniroute.example.test:8080",
				envOmniRouteAPIKey:       "test-secret-key",
				envEmbedModel:            "test-embed-alias",
				envQdrantAddr:            "192.0.2.10:6334",
				envEmbedScoreThreshold:   "not-a-number",
			}))
		})

		It("should return a specific float parse error", func() {
			Expect(err).To(MatchError(ContainSubstring("invalid float")))
		})
	})

	Describe("additional env validation edge cases", func() {
		DescribeTable("rejects malformed boolean and chunk-size env vars",
			func(overrides map[string]string, expectedSubstr string) {
				base := map[string]string{
					envSemanticSearchEnabled: "yes",
					envOmniRouteBaseURL:      "http://omniroute.example.test:8080",
					envOmniRouteAPIKey:       "test-secret-key",
					envEmbedModel:            "test-embed-alias",
					envQdrantAddr:            "192.0.2.10:6334",
				}
				for k, v := range overrides {
					base[k] = v
				}
				_, err := parseSemanticEnv(mapLookup(base))
				Expect(err).To(MatchError(ContainSubstring(expectedSubstr)))
			},
			Entry("invalid enabled bool", map[string]string{envSemanticSearchEnabled: "maybe"}, "invalid boolean"),
			Entry("invalid use TLS bool", map[string]string{envQdrantUseTLS: "notabool"}, "invalid boolean"),
			Entry("non-positive target chars", map[string]string{envEmbedChunkTargetChars: "0"}, "positive integer"),
			Entry("negative overlap chars", map[string]string{envEmbedChunkOverlapChars: "-5"}, "non-negative integer"),
		)

		It("should parse yes/no boolean values cleanly", func() {
			yesVal, yesErr := parseEnvBool("YES")
			Expect(yesErr).NotTo(HaveOccurred())
			Expect(yesVal).To(BeTrue())

			noVal, noErr := parseEnvBool("no")
			Expect(noErr).NotTo(HaveOccurred())
			Expect(noVal).To(BeFalse())
		})
	})
})

func setScopedEnv(vars map[string]string) {
	allKeys := []string{
		envSemanticSearchEnabled,
		envOmniRouteBaseURL,
		envOmniRouteAPIKey,
		envEmbedModel,
		envQdrantAddr,
		envQdrantAPIKey,
		envQdrantUseTLS,
		envQdrantCollection,
		envEmbedMode,
		envEmbedScoreThreshold,
		envEmbedChunkTargetChars,
		envEmbedChunkOverlapChars,
	}
	prev := make(map[string]string, len(allKeys))
	had := make(map[string]bool, len(allKeys))
	for _, k := range allKeys {
		v, ok := os.LookupEnv(k)
		prev[k] = v
		had[k] = ok
		Expect(os.Unsetenv(k)).To(Succeed())
	}
	for k, v := range vars {
		Expect(os.Setenv(k, v)).To(Succeed())
	}
	DeferCleanup(func() {
		for _, k := range allKeys {
			if had[k] {
				Expect(os.Setenv(k, prev[k])).To(Succeed())
			} else {
				Expect(os.Unsetenv(k)).To(Succeed())
			}
		}
	})
}

var _ = Describe("setupSemanticSearch and runSemanticBackfill paths", func() {
	var (
		dataDir string
		site    *server.Site
		grpcSrv *grpcapi.Server
		logger  *lumber.ConsoleLogger
	)

	BeforeEach(func() {
		var err error
		dataDir, err = os.MkdirTemp("", "bootstrap-setup-semantic-*")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() {
			if site != nil && site.CronScheduler != nil {
				site.CronScheduler.Stop()
			}
			Expect(os.RemoveAll(dataDir)).To(Succeed())
		})

		logger = lumber.NewConsoleLogger(lumber.ERROR)
		site, err = server.NewSite(dataDir, "home", 10, "test-secret", logger)
		Expect(err).NotTo(HaveOccurred())

		grpcSrv, err = grpcapi.NewServer(
			grpcapi.BuildInfo{Commit: "test"},
			site, site.BleveIndexQueryer, site.FrontmatterIndexQueryer,
			logger, chatbuffer.NewManager(), site,
		)
		Expect(err).NotTo(HaveOccurred())
	})

	When("SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED is unset", func() {
		var (
			cleanup func()
			err     error
		)

		BeforeEach(func() {
			setScopedEnv(nil)
			cleanup, err = setupSemanticSearch(site, grpcSrv, logger)
		})

		It("should stay disabled with nil cleanup and no error", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(cleanup).To(BeNil())
		})
	})

	When("enabled but required env vars are missing", func() {
		var (
			cleanup func()
			err     error
		)

		BeforeEach(func() {
			setScopedEnv(map[string]string{
				envSemanticSearchEnabled: "true",
			})
			cleanup, err = setupSemanticSearch(site, grpcSrv, logger)
		})

		It("should gracefully disable with nil cleanup and no error", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(cleanup).To(BeNil())
		})
	})

	When("enabled with invalid configuration values", func() {
		It("should propagate parse, chunker, and qdrant address errors", func() {
			setScopedEnv(map[string]string{
				envSemanticSearchEnabled: "invalid-bool",
			})
			_, errBool := setupSemanticSearch(site, grpcSrv, logger)
			Expect(errBool).To(MatchError(ContainSubstring("parse semantic search environment")))

			setScopedEnv(map[string]string{
				envSemanticSearchEnabled:  "true",
				envOmniRouteBaseURL:       "http://omniroute.example.test:8080",
				envOmniRouteAPIKey:        "test-key",
				envEmbedModel:             "test-alias",
				envQdrantAddr:             "192.0.2.10:6334",
				envEmbedChunkTargetChars:  "100",
				envEmbedChunkOverlapChars: "100",
			})
			_, errChunk := setupSemanticSearch(site, grpcSrv, logger)
			Expect(errChunk).To(MatchError(ContainSubstring("create semantic chunker")))

			setScopedEnv(map[string]string{
				envSemanticSearchEnabled: "true",
				envOmniRouteBaseURL:      "http://omniroute.example.test:8080",
				envOmniRouteAPIKey:       "test-key",
				envEmbedModel:            "test-alias",
				envQdrantAddr:            "http://bad-scheme.example.test:6334",
			})
			_, errQdrant := setupSemanticSearch(site, grpcSrv, logger)
			Expect(errQdrant).To(MatchError(ContainSubstring("create Qdrant store")))
		})
	})

	When("enabled with valid env vars (lazy client construction, no live calls)", func() {
		var (
			cleanup func()
			err     error
		)

		BeforeEach(func() {
			setScopedEnv(map[string]string{
				envSemanticSearchEnabled: "true",
				envOmniRouteBaseURL:      "http://127.0.0.1:1",
				envOmniRouteAPIKey:       "test-key",
				envEmbedModel:            "test-alias",
				envQdrantAddr:            "127.0.0.1:1",
			})
			cleanup, err = setupSemanticSearch(site, grpcSrv, logger)
			if cleanup != nil {
				DeferCleanup(cleanup)
			}
		})

		It("should construct and wire semantic search and return a cleanup function", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(cleanup).NotTo(BeNil())
		})
	})

	When("serving SemanticSearch through bootstrap-wired QdrantStore", func() {
		var (
			searchErr        error
			capturedDeadline time.Duration
			hasDeadline      bool
		)

		BeforeEach(func() {
			embedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[[1.0,0.0]]}]}`))
			}))
			DeferCleanup(embedSrv.Close)

			lis, listenErr := net.Listen("tcp", "127.0.0.1:0")
			Expect(listenErr).NotTo(HaveOccurred())
			pointsSrv := &deadlineCapturingQdrantPointsServer{}
			rawGRPC := grpc.NewServer()
			qdrant.RegisterPointsServer(rawGRPC, pointsSrv)
			go func() {
				_ = rawGRPC.Serve(lis)
			}()
			DeferCleanup(func() {
				rawGRPC.Stop()
				_ = lis.Close()
			})

			setScopedEnv(map[string]string{
				envSemanticSearchEnabled: "true",
				envOmniRouteBaseURL:      embedSrv.URL,
				envOmniRouteAPIKey:       "test-key",
				envEmbedModel:            "test-alias",
				envQdrantAddr:            lis.Addr().String(),
			})

			cleanup, setupErr := setupSemanticSearch(site, grpcSrv, logger)
			Expect(setupErr).NotTo(HaveOccurred())
			Expect(cleanup).NotTo(BeNil())
			DeferCleanup(cleanup)

			_, searchErr = grpcSrv.SemanticSearch(context.Background(), &apiv1.SemanticSearchRequest{
				Query: "deadline verification query",
			})

			pointsSrv.mu.Lock()
			capturedDeadline = pointsSrv.capturedDeadline
			hasDeadline = pointsSrv.hasDeadline
			pointsSrv.mu.Unlock()
		})

		It("should complete without error", func() {
			Expect(searchErr).NotTo(HaveOccurred())
		})

		It("should propagate the 10s Qdrant query deadline onto the wire", func() {
			Expect(hasDeadline).To(BeTrue())
			Expect(capturedDeadline).To(BeNumerically(">", 5*time.Second))
			Expect(capturedDeadline).To(BeNumerically("<=", 10*time.Second))
		})
	})

	Describe("runSemanticBackfill edge cases", func() {
		var (
			store       *semantic.FakeVectorStore
			semanticIdx *semantic.Index
		)

		BeforeEach(func() {
			chunker, err := semantic.NewChunker(1600, 200)
			Expect(err).NotTo(HaveOccurred())
			store = semantic.NewFakeVectorStore()
			semanticIdx, err = semantic.NewIndex(site, chunker, &stubBootstrapEmbedder{}, store, nil)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { Expect(semanticIdx.Close()).To(Succeed()) })
		})

		When("context is already cancelled", func() {
			BeforeEach(func() {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				runSemanticBackfill(ctx, site, semanticIdx, logger)
			})

			It("should return immediately without marking ready", func() {
				Expect(semanticIdx.IsReady()).To(BeFalse())
			})
		})

		When("data directory is unreadable", func() {
			BeforeEach(func() {
				brokenSite := &server.Site{PathToData: filepath.Join(dataDir, "missing_dir"), Logger: logger}
				runSemanticBackfill(context.Background(), brokenSite, semanticIdx, logger)
			})

			It("should leave semantic index unready without panicking", func() {
				Expect(semanticIdx.IsReady()).To(BeFalse())
			})
		})

		When("PlanBackfill encounters ErrSchemaMismatch", func() {
			BeforeEach(func() {
				store.ScrollErr = semantic.ErrSchemaMismatch
				runSemanticBackfill(context.Background(), site, semanticIdx, logger)
			})

			It("should halt backfill and leave index unready", func() {
				Expect(semanticIdx.IsReady()).To(BeFalse())
			})
		})

		When("PlanBackfill encounters a transient upstream error", func() {
			BeforeEach(func() {
				store.ScrollErr = semantic.ErrUpstreamUnavailable
				runSemanticBackfill(context.Background(), site, semanticIdx, logger)
			})

			It("should leave index unready", func() {
				Expect(semanticIdx.IsReady()).To(BeFalse())
			})
		})

		When("no pages require indexing", func() {
			BeforeEach(func() {
				runSemanticBackfill(context.Background(), site, semanticIdx, logger)
			})

			It("should immediately mark the semantic index ready", func() {
				Expect(semanticIdx.IsReady()).To(BeTrue())
			})
		})
	})

	Describe("wrapHTTPHandlersWithIdentity", func() {
		When("wrapping valid MCP and AG-UI handlers", func() {
			var (
				wrappedMCP  http.Handler
				wrappedAGUI http.Handler
				err         error
			)

			BeforeEach(func() {
				noop := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
				})
				wrappedMCP, wrappedAGUI, err = wrapHTTPHandlersWithIdentity(
					nil, logger, observability.NewCompositeRequestCounter(), noop, noop,
				)
			})

			It("should wrap both handlers without error", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(wrappedMCP).NotTo(BeNil())
				Expect(wrappedAGUI).NotTo(BeNil())
			})
		})

		When("MCP or AG-UI handler is nil", func() {
			It("should return contextual middleware creation errors", func() {
				noop := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
				})
				counters := observability.NewCompositeRequestCounter()

				_, _, mcpErr := wrapHTTPHandlersWithIdentity(nil, logger, counters, nil, noop)
				Expect(mcpErr).To(MatchError(ContainSubstring("MCP identity middleware")))

				_, _, aguiErr := wrapHTTPHandlersWithIdentity(nil, logger, counters, noop, nil)
				Expect(aguiErr).To(MatchError(ContainSubstring("AG-UI identity middleware")))
			})
		})
	})
})

var _ = Describe("wireSemanticIndex startup backfill and live save fan-out", func() {
	var (
		dataDir     string
		site        *server.Site
		store       *semantic.FakeVectorStore
		semanticIdx *semantic.Index
		cleanup     func()
	)

	BeforeEach(func() {
		var err error
		dataDir, err = os.MkdirTemp("", "bootstrap-semantic-test-*")
		Expect(err).NotTo(HaveOccurred())

		seedStore := pagestore.NewStore(dataDir)
		Expect(seedStore.WriteFrontMatter("note_one", wikipage.FrontMatter{
			"identifier": "note_one",
			"title":      "Note One",
		}, tailscale.Anonymous)).To(Succeed())
		Expect(seedStore.WriteMarkdown("note_one", wikipage.Markdown("# Note One\n\nFirst memory page."), tailscale.Anonymous)).To(Succeed())

		logger := lumber.NewConsoleLogger(lumber.ERROR)
		site, err = server.NewSite(dataDir, "home", 10, "test-secret", logger)
		Expect(err).NotTo(HaveOccurred())

		grpcSrv, err := grpcapi.NewServer(
			grpcapi.BuildInfo{Commit: "test"},
			site, site.BleveIndexQueryer, site.FrontmatterIndexQueryer,
			logger, chatbuffer.NewManager(), site,
		)
		Expect(err).NotTo(HaveOccurred())

		chunker, err := semantic.NewChunker(1600, 200)
		Expect(err).NotTo(HaveOccurred())

		store = semantic.NewFakeVectorStore()
		semanticIdx, err = semantic.NewIndex(site, chunker, &stubBootstrapEmbedder{}, store, nil)
		Expect(err).NotTo(HaveOccurred())

		cleanup, err = wireSemanticIndex(site, grpcSrv, semanticIdx, logger)
		Expect(err).NotTo(HaveOccurred())

		Eventually(semanticIdx.IsReady, 5*time.Second, 20*time.Millisecond).Should(BeTrue())
	})

	AfterEach(func() {
		if cleanup != nil {
			cleanup()
		}
		if site != nil && site.CronScheduler != nil {
			site.CronScheduler.Stop()
		}
		Expect(os.RemoveAll(dataDir)).To(Succeed())
	})

	When("initial indexing completes on pre-existing pages", func() {
		var (
			metas []semantic.StoredPointMeta
			err   error
		)

		BeforeEach(func() {
			metas, err = store.ScrollPageMetas(context.Background(), "note_one")
		})

		It("should backfill existing pages into the semantic store once frontmatter is ready", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(metas).NotTo(BeEmpty())
		})
	})

	When("a new memory page is written via the wiki's normal page write API", func() {
		BeforeEach(func() {
			err := site.WriteFrontMatter(wikipage.PageIdentifier("agent_memory"), wikipage.FrontMatter{
				"identifier": "agent_memory",
				"title":      "Agent Memory",
			}, tailscale.Anonymous)
			Expect(err).NotTo(HaveOccurred())

			err = site.WriteMarkdown(wikipage.PageIdentifier("agent_memory"), wikipage.Markdown("# Memory\n\nSaved by agent."), tailscale.Anonymous)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should index the newly written page automatically via IndexCoordinator fan-out", func() {
			Eventually(func() int {
				metas, err := store.ScrollPageMetas(context.Background(), "agent_memory")
				if err != nil {
					return 0
				}
				return len(metas)
			}, 5*time.Second, 20*time.Millisecond).Should(BeNumerically(">", 0))
		})
	})

	When("checking committed deployment files for hardcoded secrets", func() {
		var serviceContent string

		BeforeEach(func() {
			raw, err := os.ReadFile(filepath.Join("..", "..", "deployment", "simple_wiki.service"))
			Expect(err).NotTo(HaveOccurred())
			serviceContent = string(raw)
		})

		It("should contain envsubst placeholders for required SIMPLE_WIKI_* vars with no hardcoded values", func() {
			for _, name := range []string{
				envSemanticSearchEnabled,
				envOmniRouteBaseURL,
				envOmniRouteAPIKey,
				envEmbedModel,
				envQdrantAddr,
			} {
				expectedLine := "Environment=" + name + "=${" + name + "}"
				Expect(strings.Contains(serviceContent, expectedLine)).To(BeTrue(), "expected placeholder line %q", expectedLine)
			}
		})
	})
})
