//revive:disable:dot-imports
package semantic_test

import (
	"context"
	"errors"
	"fmt"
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
	mdErr map[wikipage.PageIdentifier]error
	fmErr map[wikipage.PageIdentifier]error
}

func newStubPageReader() *stubPageReader {
	return &stubPageReader{
		pages: make(map[wikipage.PageIdentifier]stubPage),
		mdErr: make(map[wikipage.PageIdentifier]error),
		fmErr: make(map[wikipage.PageIdentifier]error),
	}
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

func (r *stubPageReader) setMarkdownError(id wikipage.PageIdentifier, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mdErr[id] = err
}

func (r *stubPageReader) setFrontmatterError(id wikipage.PageIdentifier, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fmErr[id] = err
}

func (r *stubPageReader) ReadFrontMatter(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.FrontMatter, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if err, ok := r.fmErr[id]; ok {
		return "", nil, err
	}
	p, ok := r.pages[id]
	if !ok {
		return "", nil, os.ErrNotExist
	}
	return id, p.fm, nil
}

func (r *stubPageReader) ReadMarkdown(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.Markdown, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if err, ok := r.mdErr[id]; ok {
		return "", "", err
	}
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
	mu           sync.Mutex
	calls        int
	mode         semantic.EmbeddingMode
	err          error
	wrongCountOn bool
}

func (e *conceptEmbedder) Mode() semantic.EmbeddingMode {
	if e.mode != "" {
		return e.mode
	}
	return semantic.EmbeddingModeMultiVector
}

func (*conceptEmbedder) ModelAlias() string { return "wiki-embed" }

func (e *conceptEmbedder) Embed(_ context.Context, _ semantic.InputType, texts []string) ([]semantic.Embedding, error) {
	e.mu.Lock()
	e.calls++
	injectErr := e.err
	wrongCount := e.wrongCountOn
	mode := e.Mode()
	e.mu.Unlock()

	if injectErr != nil {
		return nil, injectErr
	}
	if wrongCount {
		return nil, nil
	}

	out := make([]semantic.Embedding, len(texts))
	for i, text := range texts {
		lower := strings.ToLower(text)
		if mode == semantic.EmbeddingModeDense {
			vec := []float32{0, 0, 1}
			if strings.Contains(lower, "auth") || strings.Contains(lower, "oidc") {
				vec = []float32{1, 0, 0}
			}
			out[i] = semantic.Embedding{Mode: semantic.EmbeddingModeDense, Dense: vec}
			continue
		}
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

type layoutTrackingStore struct {
	*semantic.FakeVectorStore
	layoutCalls int
	layoutErr   error
}

func (s *layoutTrackingStore) EnsureCollectionLayout(_ context.Context, _ semantic.EmbeddingMode) error {
	s.layoutCalls++
	return s.layoutErr
}

type scrollOnlyErrorStore struct {
	*semantic.FakeVectorStore
	scrollAllErr error
}

func (s *scrollOnlyErrorStore) ScrollAllMetas(_ context.Context) ([]semantic.StoredPointMeta, error) {
	return nil, s.scrollAllErr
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

		When("an opted-out or skipped page is saved repeatedly and later re-enabled", func() {
			var (
				deletesAfterFirstSave  int
				deletesAfterRepeatSave int
				pointsAfterReEnable    int
			)

			BeforeEach(func() {
				reader.setPage("churn_page", wikipage.FrontMatter{
					"title": "Churn Page",
					"wiki":  map[string]any{"semantic": map[string]any{"opt_out": true}},
				}, "# Churn\n\nTick 1.")
				Expect(idx.AddPageToIndex("churn_page")).To(Succeed())
				deletesAfterFirstSave = store.DeleteCalls

				reader.setPage("churn_page", wikipage.FrontMatter{
					"title": "Churn Page",
					"wiki":  map[string]any{"semantic": map[string]any{"opt_out": true}},
				}, "# Churn\n\nTick 2.")
				Expect(idx.AddPageToIndex("churn_page")).To(Succeed())
				Expect(idx.AddPageToIndex("churn_page")).To(Succeed())
				deletesAfterRepeatSave = store.DeleteCalls

				reader.setPage("churn_page", wikipage.FrontMatter{
					"title": "Churn Page",
				}, "# Churn\n\nOpt-out removed.")
				Expect(idx.AddPageToIndex("churn_page")).To(Succeed())
				pointsAfterReEnable = store.PointCount()
			})

			It("should issue DeletePage only once while skipped and re-index when opt-out is removed", func() {
				Expect(deletesAfterFirstSave).To(Equal(1))
				Expect(deletesAfterRepeatSave).To(Equal(1))
				Expect(pointsAfterReEnable).To(Equal(1))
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

		When("collection is empty and only observability_metrics exists", func() {
			var (
				stats semantic.BackfillStats
				err   error
			)

			BeforeEach(func() {
				reader.setPage("observability_metrics", wikipage.FrontMatter{"title": "Metrics"}, "# Metrics\n\nAuto page.")
				stats, err = idx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"observability_metrics"})
			})

			It("should skip observability_metrics and report SkippedReady", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(stats.PagesToIndex).To(BeEmpty())
				Expect(stats.SkippedReady).To(BeTrue())
			})
		})

		When("reconciliation encounters unreadable pages, opted-out stale points, and orphan delete errors", func() {
			var (
				stats semantic.BackfillStats
				err   error
			)

			BeforeEach(func() {
				reader.setPage("keep", wikipage.FrontMatter{"title": "Keep"}, "# Keep\n\nBody")
				reader.setPage("opted", wikipage.FrontMatter{"title": "Opted"}, "# Opted\n\nWas indexed")
				reader.setPage("orphan_fail", wikipage.FrontMatter{"title": "Orphan"}, "# Orphan\n\nGone")
				Expect(idx.AddPageToIndex("keep")).To(Succeed())
				Expect(idx.AddPageToIndex("opted")).To(Succeed())
				Expect(idx.AddPageToIndex("orphan_fail")).To(Succeed())

				reader.setPage("opted", wikipage.FrontMatter{
					"title": "Opted",
					"wiki":  map[string]any{"semantic": map[string]any{"opt_out": true}},
				}, "# Opted\n\nNow opted out")
				reader.deletePage("orphan_fail")
				reader.setMarkdownError("broken_page", errors.New("disk read failed"))
				store.DeleteErr = semantic.ErrUpstreamUnavailable

				stats, err = idx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"keep", "opted", "broken_page"})
			})

			It("should queue the newly opted-out page for cleanup and record read and orphan delete error counts", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(stats.PagesToIndex).To(ConsistOf(wikipage.PageIdentifier("opted")))
				Expect(stats.PageReadErrors).To(Equal(1))
				Expect(stats.OrphanDeleteErrors).To(Equal(1))
				Expect(stats.SkippedInvalidIdentifiers).To(BeEmpty())
			})
		})

		When("reconciliation receives identifiers that cannot be normalized", func() {
			var (
				stats semantic.BackfillStats
				err   error
			)

			BeforeEach(func() {
				reader.setPage("keep", wikipage.FrontMatter{"title": "Keep"}, "# Keep\n\nBody")
				stats, err = idx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"keep", "", "-"})
			})

			It("should name them instead of counting read errors", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(stats.SkippedInvalidIdentifiers).To(ConsistOf(wikipage.PageIdentifier(""), wikipage.PageIdentifier("-")))
				Expect(stats.PageReadErrors).To(Equal(0))
				Expect(stats.PagesToIndex).To(ConsistOf(wikipage.PageIdentifier("keep")))
			})
		})

		When("store implements CollectionLayoutEnsurer during PlanBackfill", func() {
			var (
				trackingStore *layoutTrackingStore
				err           error
				layoutErr     error
			)

			BeforeEach(func() {
				trackingStore = &layoutTrackingStore{FakeVectorStore: semantic.NewFakeVectorStore()}
				chunker, createErr := semantic.NewChunker(semantic.DefaultChunkTargetChars, semantic.DefaultChunkOverlapChars)
				Expect(createErr).NotTo(HaveOccurred())
				trackIdx, createErr := semantic.NewIndex(reader, chunker, embedder, trackingStore, nil)
				Expect(createErr).NotTo(HaveOccurred())
				DeferCleanup(func() { Expect(trackIdx.Close()).To(Succeed()) })

				reader.setPage("p1", wikipage.FrontMatter{"title": "P1"}, "# P1\n\nBody")
				_, err = trackIdx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"p1"})

				trackingStore.layoutErr = semantic.ErrSchemaMismatch
				_, layoutErr = trackIdx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"p1"})
			})

			It("should verify or upgrade collection layout before checking collection points and propagate errors", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(trackingStore.layoutCalls).To(Equal(2))
				Expect(layoutErr).To(MatchError(semantic.ErrSchemaMismatch))
			})
		})

		When("PlanBackfill reconciles an existing collection alongside observability_metrics with no stored points", func() {
			var deletesAfterSave int

			BeforeEach(func() {
				reader.setPage("keep", wikipage.FrontMatter{"title": "Keep"}, "# Keep\n\nBody")
				reader.setPage("observability_metrics", wikipage.FrontMatter{"title": "Metrics"}, "# Metrics\n\nTick.")
				Expect(idx.AddPageToIndex("keep")).To(Succeed())

				_, err := idx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"keep", "observability_metrics"})
				Expect(err).NotTo(HaveOccurred())

				deletesBefore := store.DeleteCalls
				Expect(idx.AddPageToIndex("observability_metrics")).To(Succeed())
				deletesAfterSave = store.DeleteCalls - deletesBefore
			})

			It("should warm the skipped sentinel so subsequent saves issue zero DeletePage calls", func() {
				Expect(deletesAfterSave).To(Equal(0))
			})
		})

		When("store queries fail during PlanBackfill", func() {
			It("should propagate CollectionHasPoints and ScrollAllMetas errors", func() {
				store.ScrollErr = semantic.ErrUpstreamUnavailable
				_, err := idx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"p1"})
				Expect(err).To(MatchError(semantic.ErrUpstreamUnavailable))

				store.ScrollErr = nil
				reader.setPage("p1", wikipage.FrontMatter{"title": "P1"}, "# P1\n\nBody")
				Expect(idx.AddPageToIndex("p1")).To(Succeed())

				chunker, createErr := semantic.NewChunker(semantic.DefaultChunkTargetChars, semantic.DefaultChunkOverlapChars)
				Expect(createErr).NotTo(HaveOccurred())
				wrapStore := &scrollOnlyErrorStore{FakeVectorStore: store, scrollAllErr: semantic.ErrDeadlineExceeded}
				wrapIdx, createErr := semantic.NewIndex(reader, chunker, embedder, wrapStore, nil)
				Expect(createErr).NotTo(HaveOccurred())
				DeferCleanup(func() { Expect(wrapIdx.Close()).To(Succeed()) })

				_, err = wrapIdx.PlanBackfill(context.Background(), []wikipage.PageIdentifier{"p1"})
				Expect(err).To(MatchError(semantic.ErrDeadlineExceeded))
			})
		})
	})

	Describe("constructor validation, dense mode, edge cases, and error propagation", func() {
		When("NewIndex receives nil dependencies", func() {
			It("should return ErrInvalidInput for each missing collaborator", func() {
				chunker, err := semantic.NewChunker(semantic.DefaultChunkTargetChars, semantic.DefaultChunkOverlapChars)
				Expect(err).NotTo(HaveOccurred())

				_, errReader := semantic.NewIndex(nil, chunker, embedder, store, nil)
				Expect(errReader).To(MatchError(semantic.ErrInvalidInput))

				_, errChunker := semantic.NewIndex(reader, nil, embedder, store, nil)
				Expect(errChunker).To(MatchError(semantic.ErrInvalidInput))

				_, errEmbedder := semantic.NewIndex(reader, chunker, nil, store, nil)
				Expect(errEmbedder).To(MatchError(semantic.ErrInvalidInput))

				_, errStore := semantic.NewIndex(reader, chunker, embedder, nil, nil)
				Expect(errStore).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("indexing and searching in dense mode with default score threshold and filters", func() {
			var (
				res semantic.SearchResult
				err error
			)

			BeforeEach(func() {
				denseEmbedder := &conceptEmbedder{mode: semantic.EmbeddingModeDense}
				denseStore := semantic.NewFakeVectorStore()
				chunker, createErr := semantic.NewChunker(semantic.DefaultChunkTargetChars, semantic.DefaultChunkOverlapChars)
				Expect(createErr).NotTo(HaveOccurred())

				threshold := float32(0.5)
				denseIdx, createErr := semantic.NewIndex(reader, chunker, denseEmbedder, denseStore, &threshold)
				Expect(createErr).NotTo(HaveOccurred())
				DeferCleanup(func() { Expect(denseIdx.Close()).To(Succeed()) })

				reader.setPage("dense_auth", wikipage.FrontMatter{"title": "Dense Auth"}, "# Auth\n\nOIDC flow")
				reader.setPage("dense_other", wikipage.FrontMatter{"title": "Other"}, "# Other\n\nGardening tips")
				Expect(denseIdx.AddPageToIndex("dense_auth")).To(Succeed())
				Expect(denseIdx.AddPageToIndex("dense_other")).To(Succeed())

				res, err = denseIdx.Search(context.Background(), "oidc auth", 0, 0, nil, []string{"dense_auth"}, []string{"dense_other"})
			})

			It("should apply default limits and default score threshold to return only matching hits", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(res.Hits).To(HaveLen(1))
				Expect(res.Hits[0].PageID).To(Equal("dense_auth"))
			})
		})

		When("AddPageToIndex handles missing pages, empty pages, and multi-batch chunking", func() {
			It("should delete points for missing or empty pages and batch large pages across embedder calls", func() {
				Expect(idx.AddPageToIndex("")).To(MatchError(ContainSubstring("invalid identifier")))

				reader.setPage("gone", wikipage.FrontMatter{"title": "Gone"}, "# Gone\n\nText")
				Expect(idx.AddPageToIndex("gone")).To(Succeed())
				reader.deletePage("gone")
				Expect(idx.AddPageToIndex("gone")).To(Succeed())
				Expect(store.PointCount()).To(Equal(0))

				reader.setPage("empty_only", wikipage.FrontMatter{"title": "Empty"}, "```wiki-page-app\nroot = Text(\"x\")\n```")
				Expect(idx.AddPageToIndex("empty_only")).To(Succeed())
				Expect(store.PointCount()).To(Equal(0))

				var manySections strings.Builder
				for i := range 10 {
					fmt.Fprintf(&manySections, "## Section %d\n\nContent for section %d.\n\n", i, i)
				}
				reader.setPage("many_chunks", wikipage.FrontMatter{"title": "Many"}, manySections.String())
				callsBefore := embedder.CallCount()
				Expect(idx.AddPageToIndex("many_chunks")).To(Succeed())
				Expect(embedder.CallCount() - callsBefore).To(Equal(2))
			})
		})

		When("dependencies return errors during AddPageToIndex, RemovePageFromIndex, and Search", func() {
			It("should propagate read, embed, ensure, scroll, upsert, delete, and search failures", func() {
				reader.setMarkdownError("io_md", errors.New("md read error"))
				Expect(idx.AddPageToIndex("io_md")).To(MatchError(ContainSubstring("md read error")))

				reader.setPage("io_fm", wikipage.FrontMatter{}, "# Body\n\nText")
				reader.setFrontmatterError("io_fm", errors.New("fm read error"))
				Expect(idx.AddPageToIndex("io_fm")).To(MatchError(ContainSubstring("fm read error")))

				reader.setFrontmatterError("gone_fm", os.ErrNotExist)
				reader.setPage("gone_fm", wikipage.FrontMatter{}, "# Body\n\nText")
				Expect(idx.AddPageToIndex("gone_fm")).To(Succeed())

				reader.setPage("ok_page", wikipage.FrontMatter{"title": "OK"}, "# OK\n\nContent")
				embedder.err = semantic.ErrUpstreamUnavailable
				Expect(idx.AddPageToIndex("ok_page")).To(MatchError(semantic.ErrUpstreamUnavailable))
				_, searchErr := idx.Search(context.Background(), "query", 5, 2, nil, nil, nil)
				Expect(searchErr).To(MatchError(semantic.ErrUpstreamUnavailable))

				embedder.err = nil
				embedder.wrongCountOn = true
				Expect(idx.AddPageToIndex("ok_page")).To(MatchError(semantic.ErrUpstreamUnavailable))
				_, countErr := idx.Search(context.Background(), "query", 5, 2, nil, nil, nil)
				Expect(countErr).To(MatchError(semantic.ErrUpstreamUnavailable))

				embedder.wrongCountOn = false
				store.EnsureErr = semantic.ErrSchemaMismatch
				Expect(idx.AddPageToIndex("ok_page")).To(MatchError(semantic.ErrSchemaMismatch))

				store.EnsureErr = nil
				store.ScrollErr = semantic.ErrUpstreamUnavailable
				Expect(idx.AddPageToIndex("ok_page")).To(MatchError(semantic.ErrUpstreamUnavailable))

				store.ScrollErr = nil
				store.UpsertErr = semantic.ErrUpstreamUnavailable
				Expect(idx.AddPageToIndex("ok_page")).To(MatchError(semantic.ErrUpstreamUnavailable))

				store.UpsertErr = nil
				store.QueryErr = semantic.ErrDeadlineExceeded
				_, queryErr := idx.Search(context.Background(), "query", 5, 2, nil, nil, nil)
				Expect(queryErr).To(MatchError(semantic.ErrDeadlineExceeded))

				store.QueryErr = nil
				store.DeleteErr = semantic.ErrUpstreamUnavailable
				Expect(idx.RemovePageFromIndex("ok_page")).To(MatchError(semantic.ErrUpstreamUnavailable))
			})
		})
	})
})
