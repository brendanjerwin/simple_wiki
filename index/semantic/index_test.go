//revive:disable:dot-imports
package semantic_test

import (
	"context"
	"os"
	"strings"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/index/semantic"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

type stubPage struct {
	fm wikipage.FrontMatter
	md wikipage.Markdown
}

type stubPageReader struct {
	mu    sync.RWMutex
	pages map[wikipage.PageIdentifier]stubPage
}

func newStubPageReader() *stubPageReader {
	return &stubPageReader{pages: make(map[wikipage.PageIdentifier]stubPage)}
}

func (r *stubPageReader) setPage(id wikipage.PageIdentifier, fm wikipage.FrontMatter, md string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pages[id] = stubPage{fm: fm, md: wikipage.Markdown(md)}
}

func (r *stubPageReader) deletePage(id wikipage.PageIdentifier) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.pages, id)
}

func (r *stubPageReader) ReadFrontMatter(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.FrontMatter, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.pages[id]
	if !ok {
		return "", nil, os.ErrNotExist
	}
	return id, p.fm, nil
}

func (r *stubPageReader) ReadMarkdown(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.Markdown, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.pages[id]
	if !ok {
		return "", "", os.ErrNotExist
	}
	return id, p.md, nil
}

// conceptEmbedder produces deterministic multi-vector token embeddings that map
// synonyms onto shared concept axes (e.g., "auth"/"oidc"/"token" -> axis 0;
// "groceries"/"milk"/"pantry" -> axis 1) so paraphrase recall tests work offline.
type conceptEmbedder struct {
	mu    sync.Mutex
	calls int
}

func (e *conceptEmbedder) Mode() semantic.EmbeddingMode { return semantic.EmbeddingModeMultiVector }
func (e *conceptEmbedder) ModelAlias() string           { return "wiki-embed" }

func (e *conceptEmbedder) Embed(_ context.Context, _ semantic.InputType, texts []string) ([]semantic.Embedding, error) {
	e.mu.Lock()
	e.calls++
	e.mu.Unlock()

	out := make([]semantic.Embedding, len(texts))
	for i, text := range texts {
		lower := strings.ToLower(text)
		var tokenVecs [][]float32
		if strings.Contains(lower, "auth") || strings.Contains(lower, "oidc") || strings.Contains(lower, "token") || strings.Contains(lower, "jwt") {
			tokenVecs = append(tokenVecs, []float32{1, 0, 0})
		}
		if strings.Contains(lower, "grocer") || strings.Contains(lower, "milk") || strings.Contains(lower, "pantry") {
			tokenVecs = append(tokenVecs, []float32{0, 1, 0})
		}
		if len(tokenVecs) == 0 {
			tokenVecs = append(tokenVecs, []float32{0, 0, 1})
		}
		out[i] = semantic.Embedding{
			Mode:  semantic.EmbeddingModeMultiVector,
			Multi: tokenVecs,
		}
	}
	return out, nil
}

func (e *conceptEmbedder) CallCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls
}

var _ = Describe("SemanticIndex", func() {
	var (
		reader   *stubPageReader
		embedder *conceptEmbedder
		store    *semantic.FakeVectorStore
		idx      *semantic.Index
	)

	BeforeEach(func() {
		reader = newStubPageReader()
		embedder = &conceptEmbedder{}
		store = semantic.NewFakeVectorStore()
		chunker, err := semantic.NewChunker(semantic.DefaultChunkTargetChars, semantic.DefaultChunkOverlapChars)
		Expect(err).NotTo(HaveOccurred())

		idx, err = semantic.NewIndex(reader, chunker, embedder, store, nil)
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		Expect(idx.Close()).To(Succeed())
	})

	Describe("AddPageToIndex, Search, and RemovePageFromIndex", func() {
		When("indexing pages and searching with paraphrase terms sharing no keywords", func() {
			var (
				res semantic.SearchResult
				err error
			)

			BeforeEach(func() {
				reader.setPage("oidc_token_refresh", wikipage.FrontMatter{"title": "OIDC Token Refresh"}, "# OIDC Token Refresh\n\nRotate JWT refresh tokens before expiry.")
				reader.setPage("pantry_list", wikipage.FrontMatter{"title": "Pantry List"}, "# Pantry List\n\nBuy oat milk and groceries.")

				Expect(idx.AddPageToIndex("oidc_token_refresh")).To(Succeed())
				Expect(idx.AddPageToIndex("pantry_list")).To(Succeed())
				idx.MarkReady()

				res, err = idx.Search(context.Background(), "that auth thing", 5, 2, nil, nil, nil)
			})

			It("should succeed and mark index ready", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(res.IndexReady).To(BeTrue())
			})

			It("should rank the conceptually matching page first", func() {
				Expect(res.Hits).NotTo(BeEmpty())
				Expect(res.Hits[0].PageID).To(Equal("oidc_token_refresh"))
				Expect(res.Hits[0].HeadingPath).To(Equal([]string{"OIDC Token Refresh"}))
				Expect(res.Hits[0].Score).To(BeNumerically(">", 0.9))
			})
		})

		When("a page shrinks from multiple sections to one section", func() {
			var (
				metas []semantic.StoredPointMeta
				err   error
			)

			BeforeEach(func() {
				reader.setPage("runbook", wikipage.FrontMatter{"title": "Runbook"}, "# Runbook\n\n## Step 1\nFirst step.\n\n## Step 2\nSecond step.\n\n## Step 3\nThird step.")
				Expect(idx.AddPageToIndex("runbook")).To(Succeed())
				Expect(store.PointCount()).To(Equal(3))

				reader.setPage("runbook", wikipage.FrontMatter{"title": "Runbook"}, "# Runbook\n\n## Step 1\nOnly step left.")
				Expect(idx.AddPageToIndex("runbook")).To(Succeed())
				metas, err = store.ScrollPageMetas(context.Background(), "runbook")
			})

			It("should remove obsolete points and keep only the current chunk", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(metas).To(HaveLen(1))
				Expect(metas[0].ChunkCount).To(Equal(1))
			})
		})

		When("a page is saved again with unchanged prose", func() {
			var callsBefore, callsAfter int

			BeforeEach(func() {
				reader.setPage("unchanged", wikipage.FrontMatter{"title": "Unchanged"}, "# Unchanged\n\nStable text.")
				Expect(idx.AddPageToIndex("unchanged")).To(Succeed())
				callsBefore = embedder.CallCount()

				Expect(idx.AddPageToIndex("unchanged")).To(Succeed())
				callsAfter = embedder.CallCount()
			})

			It("should short-circuit without calling OmniRoute again", func() {
				Expect(callsAfter).To(Equal(callsBefore))
			})
		})

		When("a page opts out via wiki.semantic.opt_out", func() {
			var (
				pointsAfter int
				callsAfter  int
			)

			BeforeEach(func() {
				reader.setPage("observability_metrics", wikipage.FrontMatter{
					"title": "Observability Metrics",
					"wiki":  map[string]any{"semantic": map[string]any{"opt_out": true}},
				}, "# Metrics\n\nUpdated every minute.")

				Expect(idx.AddPageToIndex("observability_metrics")).To(Succeed())
				pointsAfter = store.PointCount()
				callsAfter = embedder.CallCount()
			})

			It("should not embed or store the opted-out page", func() {
				Expect(pointsAfter).To(Equal(0))
				Expect(callsAfter).To(Equal(0))
			})
		})

		When("removing a previously indexed page", func() {
			var pointsAfter int

			BeforeEach(func() {
				reader.setPage("to_delete", wikipage.FrontMatter{"title": "To Delete"}, "# To Delete\n\nSome content.")
				Expect(idx.AddPageToIndex("to_delete")).To(Succeed())
				Expect(store.PointCount()).To(Equal(1))

				Expect(idx.RemovePageFromIndex("to_delete")).To(Succeed())
				pointsAfter = store.PointCount()
			})

			It("should remove all points for the page", func() {
				Expect(pointsAfter).To(Equal(0))
			})
		})
	})

	Describe("PlanBackfill", func() {
		When("collection is missing or empty at startup", func() {
			var (
				stats semantic.BackfillStats
				err   error
			)

			BeforeEach(func() {
				reader.setPage("p1", wikipage.FrontMatter{"title": "P1"}, "# P1\n\nBody 1")
				reader.setPage("p2", wikipage.FrontMatter{"title": "P2"}, "# P2\n\nBody 2")

				stats, err = idx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"p1", "p2"})
			})

			It("should return every page for full backfill", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(stats.PagesToIndex).To(ConsistOf(wikipage.PageIdentifier("p1"), wikipage.PageIdentifier("p2")))
			})
		})

		When("collection already contains points and disk has changed plus deleted pages", func() {
			var (
				stats semantic.BackfillStats
				err   error
			)

			BeforeEach(func() {
				reader.setPage("clean", wikipage.FrontMatter{"title": "Clean"}, "# Clean\n\nSame")
				reader.setPage("drifted", wikipage.FrontMatter{"title": "Drifted"}, "# Drifted\n\nOld text")
				reader.setPage("orphan", wikipage.FrontMatter{"title": "Orphan"}, "# Orphan\n\nWill be deleted")

				Expect(idx.AddPageToIndex("clean")).To(Succeed())
				Expect(idx.AddPageToIndex("drifted")).To(Succeed())
				Expect(idx.AddPageToIndex("orphan")).To(Succeed())

				// Simulate offline edit and offline delete before restart.
				reader.setPage("drifted", wikipage.FrontMatter{"title": "Drifted"}, "# Drifted\n\nNew text")
				reader.deletePage("orphan")
				reader.setPage("brand_new", wikipage.FrontMatter{"title": "New"}, "# New\n\nFresh content")

				stats, err = idx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"clean", "drifted", "brand_new"})
			})

			It("should queue only drifted and missing pages and purge orphans", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(stats.PagesToIndex).To(ConsistOf(wikipage.PageIdentifier("drifted"), wikipage.PageIdentifier("brand_new")))
				Expect(stats.OrphansDeleted).To(Equal(1))
			})
		})
	})
})
