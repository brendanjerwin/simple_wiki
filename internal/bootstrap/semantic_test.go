//revive:disable:dot-imports
package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/brendanjerwin/simple_wiki/index/semantic"
	grpcapi "github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/server/pagestore"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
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
