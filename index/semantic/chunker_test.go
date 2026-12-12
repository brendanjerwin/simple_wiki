//revive:disable:dot-imports
package semantic_test

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/index/semantic"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

var _ = Describe("Chunker", func() {
	Describe("NewChunker", func() {
		When("targetChars is non-positive", func() {
			var err error

			BeforeEach(func() {
				_, err = semantic.NewChunker(0, 0)
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("overlapChars is greater than or equal to targetChars", func() {
			var err error

			BeforeEach(func() {
				_, err = semantic.NewChunker(200, 200)
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})
	})

	Describe("IsOptedOut", func() {
		When("wiki.semantic.opt_out is true", func() {
			var optedOut bool

			BeforeEach(func() {
				fm := wikipage.FrontMatter{
					"wiki": map[string]any{
						"semantic": map[string]any{"opt_out": true},
					},
				}
				optedOut = semantic.IsOptedOut(fm)
			})

			It("should return true", func() {
				Expect(optedOut).To(BeTrue())
			})
		})

		When("wiki.semantic.opt_out is absent", func() {
			var optedOut bool

			BeforeEach(func() {
				optedOut = semantic.IsOptedOut(wikipage.FrontMatter{"title": "Regular Page"})
			})

			It("should return false", func() {
				Expect(optedOut).To(BeFalse())
			})
		})
	})

	Describe("ChunkPage", func() {
		When("chunking a page with nested headings, checklists, code fences, and inline HTML", func() {
			var (
				chunks      []semantic.Chunk
				contentHash string
				err         error
			)

			BeforeEach(func() {
				chunker, createErr := semantic.NewChunker(1600, 200)
				Expect(createErr).NotTo(HaveOccurred())

				fm := wikipage.FrontMatter{
					"title": "OIDC Token Refresh",
					"wiki": map[string]any{
						"checklists": map[string]any{
							"steps": map[string]any{
								"items": []any{
									map[string]any{"text": "Rotate refresh token", "checked": false},
									map[string]any{"text": "Verify JWKS cache", "checked": true},
								},
							},
						},
					},
				}

				md := "# {{.Title}}\n\n#auth #oidc\n\nOverview of token renewal.\n\n## Flow\n\n<span>First step</span><span>Second step</span>\n\n```bash\n# shell comment inside code block\ncurl https://example.com\n```\n\n### Checklist\n\n{{Checklist \"steps\"}}\n"
				chunks, contentHash, err = chunker.ChunkPage("oidc_token_refresh", md, fm)
			})

			It("should succeed without error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should compute a non-empty content hash", func() {
				Expect(contentHash).NotTo(BeEmpty())
			})

			It("should produce heading-aware chunks with accurate paths and slugs", func() {
				Expect(chunks).To(HaveLen(3))
				Expect(chunks[0].HeadingPath).To(Equal([]string{"OIDC Token Refresh"}))
				Expect(chunks[0].HeadingSlug).To(Equal("oidc-token-refresh"))
				Expect(chunks[1].HeadingPath).To(Equal([]string{"OIDC Token Refresh", "Flow"}))
				Expect(chunks[1].HeadingSlug).To(Equal("flow"))
				Expect(chunks[2].HeadingPath).To(Equal([]string{"OIDC Token Refresh", "Flow", "Checklist"}))
				Expect(chunks[2].HeadingSlug).To(Equal("checklist"))
			})

			It("should preserve fenced code blocks while separating unwrapped inline HTML", func() {
				Expect(chunks[1].Text).To(ContainSubstring("First step Second step"))
				Expect(chunks[1].Text).To(ContainSubstring("# shell comment inside code block"))
			})

			It("should include contextual headers in EmbeddingText and extract tags", func() {
				Expect(chunks[2].EmbeddingText).To(ContainSubstring("Title: OIDC Token Refresh"))
				Expect(chunks[2].EmbeddingText).To(ContainSubstring("Section: OIDC Token Refresh > Flow > Checklist"))
				Expect(chunks[2].EmbeddingText).To(ContainSubstring("Rotate refresh token"))
				Expect(chunks[2].Tags).To(ConsistOf("auth", "oidc"))
			})

			It("should populate deterministic UUID point IDs and chunk ordinals", func() {
				for idx, ch := range chunks {
					Expect(ch.Ordinal).To(Equal(idx))
					Expect(ch.ChunkCount).To(Equal(3))
					Expect(ch.PointID).To(HaveLen(36))
				}
			})
		})

		When("an oversized section exceeds targetChars", func() {
			var (
				chunks []semantic.Chunk
				err    error
			)

			BeforeEach(func() {
				chunker, createErr := semantic.NewChunker(120, 30)
				Expect(createErr).NotTo(HaveOccurred())

				para := strings.Repeat("word ", 40)
				md := "# Long Section\n\n" + para + "\n\n" + para
				chunks, _, err = chunker.ChunkPage("long_page", md, wikipage.FrontMatter{"title": "Long Page"})
			})

			It("should split into multiple overlapping chunks within target bounds", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(len(chunks)).To(BeNumerically(">=", 3))
				for _, ch := range chunks {
					Expect(len([]rune(ch.Text))).To(BeNumerically("<=", 120))
					Expect(ch.HeadingPath).To(Equal([]string{"Long Section"}))
				}
			})
		})

		When("a page contains only a wiki-page-app fence and no prose", func() {
			var (
				chunks []semantic.Chunk
				err    error
			)

			BeforeEach(func() {
				chunker, createErr := semantic.NewChunker(1600, 200)
				Expect(createErr).NotTo(HaveOccurred())

				md := "```wiki-page-app\nroot = Text(\"App only\")\n```\n"
				chunks, _, err = chunker.ChunkPage("app_only", md, wikipage.FrontMatter{"title": "App Only"})
			})

			It("should return zero chunks without error", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(chunks).To(BeEmpty())
			})
		})

		When("an oversized block has a long unbroken token spanning the split boundary", func() {
			var (
				chunks []semantic.Chunk
				marker string
				err    error
			)

			BeforeEach(func() {
				chunker, createErr := semantic.NewChunker(100, 10)
				Expect(createErr).NotTo(HaveOccurred())

				marker = "UNIQUE_BOUNDARY_TOKEN_9876543210"
				// 78 chars + space + 32-char marker + trailing text forces word-boundary rollback before start+step.
				md := strings.Repeat("a", 78) + " " + marker + " " + strings.Repeat("b", 80)
				chunks, _, err = chunker.ChunkPage("boundary_test", md, wikipage.FrontMatter{"title": "Boundary"})
			})

			It("should not drop the boundary token across chunks", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(len(chunks)).To(BeNumerically(">=", 2))
				combined := ""
				for _, c := range chunks {
					combined += "\n" + c.Text
				}
				Expect(combined).To(ContainSubstring(marker))
			})
		})

		When("a section contains multiple paragraphs exceeding targetChars", func() {
			var (
				chunks []semantic.Chunk
				err    error
			)

			BeforeEach(func() {
				chunker, createErr := semantic.NewChunker(120, 25)
				Expect(createErr).NotTo(HaveOccurred())

				md := "First paragraph talks about starter hydration and flour ratios carefully.\n\n" +
					"Second paragraph explains oven spring, steam baking, and Dutch oven preheating.\n\n" +
					"Third paragraph covers cooling on a wire rack before slicing the crust."
				chunks, _, err = chunker.ChunkPage("multi_para", md, wikipage.FrontMatter{})
			})

			It("should split across paragraph boundaries with overlap tail and fallback title", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(len(chunks)).To(BeNumerically(">=", 2))
				Expect(chunks[0].EmbeddingText).To(ContainSubstring("Title: multi_para"))
				Expect(chunks[1].Text).To(ContainSubstring("Second paragraph"))
			})
		})

		When("constructing a Chunker with invalid sizes", func() {
			It("should reject non-positive targetChars and invalid overlapChars", func() {
				_, errZero := semantic.NewChunker(0, 10)
				Expect(errZero).To(MatchError(semantic.ErrInvalidInput))

				_, errNegOverlap := semantic.NewChunker(100, -1)
				Expect(errNegOverlap).To(MatchError(semantic.ErrInvalidInput))

				_, errBigOverlap := semantic.NewChunker(100, 100)
				Expect(errBigOverlap).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("checking IsOptedOut across frontmatter shapes", func() {
			It("should return false for missing or non-map wiki.semantic values and true when opt_out is true", func() {
				Expect(semantic.IsOptedOut(nil)).To(BeFalse())
				Expect(semantic.IsOptedOut(wikipage.FrontMatter{"wiki": "not-a-map"})).To(BeFalse())
				Expect(semantic.IsOptedOut(wikipage.FrontMatter{"wiki": map[string]any{"semantic": "not-a-map"}})).To(BeFalse())
				Expect(semantic.IsOptedOut(wikipage.FrontMatter{"wiki": map[string]any{"semantic": map[string]any{"opt_out": false}}})).To(BeFalse())
				Expect(semantic.IsOptedOut(wikipage.FrontMatter{"wiki": map[string]any{"semantic": map[string]any{"opt_out": true}}})).To(BeTrue())
			})
		})
	})
})
