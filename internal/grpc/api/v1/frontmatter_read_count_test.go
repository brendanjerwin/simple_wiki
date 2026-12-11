//revive:disable:dot-imports
package v1_test

import (
	"context"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/structpb"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/server/pagestore"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// countingFrontmatterStore wraps a real *pagestore.Store and counts read/modify
// operations so tests can pin the exact I/O count of Frontmatter RPCs.
type countingFrontmatterStore struct {
	*pagestore.Store
	readFrontMatterCalls            atomic.Int64
	readMarkdownCalls               atomic.Int64
	readFrontMatterAndMarkdownCalls atomic.Int64
	modifyCalls                     atomic.Int64
	modifyExistingCalls             atomic.Int64
}

func (c *countingFrontmatterStore) resetCounts() {
	c.readFrontMatterCalls.Store(0)
	c.readMarkdownCalls.Store(0)
	c.readFrontMatterAndMarkdownCalls.Store(0)
	c.modifyCalls.Store(0)
	c.modifyExistingCalls.Store(0)
}

func (*countingFrontmatterStore) DeletePage(wikipage.PageIdentifier) error { return nil }

func (c *countingFrontmatterStore) ReadMarkdown(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.Markdown, error) {
	c.readMarkdownCalls.Add(1)
	p, err := c.Store.ReadPage(id)
	if err != nil {
		return id, "", err
	}
	md, err := p.GetMarkdown()
	if err != nil {
		return id, "", err
	}
	return wikipage.PageIdentifier(p.Identifier), md, nil
}

func (c *countingFrontmatterStore) ReadFrontMatterAndMarkdown(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.FrontMatter, wikipage.Markdown, error) {
	c.readFrontMatterAndMarkdownCalls.Add(1)
	return c.Store.ReadFrontMatterAndMarkdown(id)
}

func (c *countingFrontmatterStore) ReadFrontMatter(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.FrontMatter, error) {
	c.readFrontMatterCalls.Add(1)
	return c.Store.ReadFrontMatter(id)
}

func (c *countingFrontmatterStore) ModifyFrontMatterAndMarkdown(
	id wikipage.PageIdentifier,
	fn func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error),
	identity wikipage.Identity,
) error {
	c.modifyCalls.Add(1)
	return c.Store.ModifyFrontMatterAndMarkdown(id, fn, identity)
}

func (c *countingFrontmatterStore) ModifyExistingFrontMatterAndMarkdown(
	id wikipage.PageIdentifier,
	fn func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error),
	identity wikipage.Identity,
) error {
	c.modifyExistingCalls.Add(1)
	return c.Store.ModifyExistingFrontMatterAndMarkdown(id, fn, identity)
}

var _ = Describe("Frontmatter API single-read execution", func() {
	const pageID = "pantry_counts"

	var (
		ctx   context.Context
		store *countingFrontmatterStore
		srv   *v1.Server
	)

	BeforeEach(func() {
		ctx = tailscale.ContextWithIdentity(context.Background(), tailscale.NewIdentity("alice@example.com", "Alice", "alice"))
		store = &countingFrontmatterStore{
			Store: pagestore.NewStore(GinkgoT().TempDir()),
		}
		srv = mustNewServer(store, nil, nil)

		Expect(store.Store.WriteFrontMatter(pageID, wikipage.FrontMatter{
			"identifier": pageID,
			"title":      "Pantry",
			"counter":    float64(1),
			"removable":  "bye",
		}, wikipage.AnonymousIdentity)).To(Succeed())
		store.resetCounts()
	})

	When("calling GetFrontmatter on an existing page", func() {
		var (
			resp *apiv1.GetFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = srv.GetFrontmatter(ctx, &apiv1.GetFrontmatterRequest{Page: pageID})
		})

		It("should succeed", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.GetFrontmatter().AsMap()).To(HaveKeyWithValue("title", "Pantry"))
			Expect(resp.GetVersionHash()).To(HavePrefix("sha256:"))
		})

		It("should perform exactly one ReadFrontMatter call", func() {
			Expect(store.readFrontMatterCalls.Load()).To(Equal(int64(1)))
		})
	})

	When("calling PatchFrontmatter on an existing page", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			inc := 1.0
			resp, err = srv.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:      pageID,
				Path:      "counter",
				Increment: &inc,
			})
		})

		It("should succeed with updated frontmatter", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.GetFrontmatter().AsMap()).To(HaveKeyWithValue("counter", float64(2)))
		})

		It("should return a sha256 version hash", func() {
			Expect(resp.GetVersionHash()).To(HavePrefix("sha256:"))
		})

		It("should perform zero ReadFrontMatter pre-reads", func() {
			Expect(store.readFrontMatterCalls.Load()).To(Equal(int64(0)))
		})

		It("should perform exactly one ModifyExistingFrontMatterAndMarkdown call", func() {
			Expect(store.modifyExistingCalls.Load()).To(Equal(int64(1)))
			Expect(store.modifyCalls.Load()).To(Equal(int64(0)))
		})
	})

	When("calling PatchFrontmatter on a missing page", func() {
		var err error

		BeforeEach(func() {
			_, err = srv.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "does_not_exist",
				Path:  "title",
				Value: structpb.NewStringValue("nope"),
			})
		})

		It("should return NotFound without creating the page", func() {
			Expect(err).To(HaveGrpcStatus(codes.NotFound, "page not found: does_not_exist"))
		})

		It("should perform zero ReadFrontMatter pre-reads", func() {
			Expect(store.readFrontMatterCalls.Load()).To(Equal(int64(0)))
		})
	})

	When("calling PatchFrontmatter on a system page", func() {
		var err error

		BeforeEach(func() {
			Expect(store.Store.WriteFrontMatter("sys_page", wikipage.FrontMatter{
				"identifier": "sys_page",
				"wiki":       map[string]any{"system": true},
			}, wikipage.AnonymousIdentity)).To(Succeed())
			store.resetCounts()

			_, err = srv.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "sys_page",
				Path:  "title",
				Value: structpb.NewStringValue("hack"),
			})
		})

		It("should return FailedPrecondition", func() {
			Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "system page"))
		})

		It("should perform zero ReadFrontMatter pre-reads", func() {
			Expect(store.readFrontMatterCalls.Load()).To(Equal(int64(0)))
		})
	})

	When("calling PatchFrontmatter on an unauthorized page", func() {
		var err error

		BeforeEach(func() {
			Expect(store.Store.WriteFrontMatter("private_page", wikipage.FrontMatter{
				"identifier": "private_page",
				"wiki": map[string]any{
					"authorization": map[string]any{
						"acl": map[string]any{"owner": "bob@example.com"},
					},
				},
			}, wikipage.AnonymousIdentity)).To(Succeed())
			store.resetCounts()

			_, err = srv.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "private_page",
				Path:  "title",
				Value: structpb.NewStringValue("hack"),
			})
		})

		It("should return PermissionDenied", func() {
			Expect(err).To(HaveGrpcStatusWithSubstr(codes.PermissionDenied, "denied"))
		})

		It("should perform zero ReadFrontMatter pre-reads", func() {
			Expect(store.readFrontMatterCalls.Load()).To(Equal(int64(0)))
		})
	})

	When("calling MergeFrontmatter on an existing page", func() {
		var (
			resp *apiv1.MergeFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			body, structErr := structpb.NewStruct(map[string]any{"extra": "val"})
			Expect(structErr).NotTo(HaveOccurred())
			resp, err = srv.MergeFrontmatter(ctx, &apiv1.MergeFrontmatterRequest{
				Page:        pageID,
				Frontmatter: body,
			})
		})

		It("should succeed", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.GetFrontmatter().AsMap()).To(HaveKeyWithValue("extra", "val"))
		})

		It("should perform zero ReadFrontMatter pre-reads", func() {
			Expect(store.readFrontMatterCalls.Load()).To(Equal(int64(0)))
		})

		It("should perform one ModifyFrontMatterAndMarkdown call", func() {
			Expect(store.modifyCalls.Load()).To(Equal(int64(1)))
		})
	})

	When("calling ReplaceFrontmatter on an existing page", func() {
		var (
			resp *apiv1.ReplaceFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			body, structErr := structpb.NewStruct(map[string]any{"title": "Replaced"})
			Expect(structErr).NotTo(HaveOccurred())
			resp, err = srv.ReplaceFrontmatter(ctx, &apiv1.ReplaceFrontmatterRequest{
				Page:        pageID,
				Frontmatter: body,
			})
		})

		It("should succeed", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.GetFrontmatter().AsMap()).To(HaveKeyWithValue("title", "Replaced"))
		})

		It("should perform zero ReadFrontMatter pre-reads", func() {
			Expect(store.readFrontMatterCalls.Load()).To(Equal(int64(0)))
		})

		It("should perform one ModifyFrontMatterAndMarkdown call", func() {
			Expect(store.modifyCalls.Load()).To(Equal(int64(1)))
		})
	})

	When("calling RemoveKeyAtPath on an existing page", func() {
		var (
			resp *apiv1.RemoveKeyAtPathResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = srv.RemoveKeyAtPath(ctx, &apiv1.RemoveKeyAtPathRequest{
				Page: pageID,
				KeyPath: []*apiv1.PathComponent{
					{Component: &apiv1.PathComponent_Key{Key: "removable"}},
				},
			})
		})

		It("should succeed", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.GetFrontmatter().AsMap()).NotTo(HaveKey("removable"))
		})

		It("should perform zero ReadFrontMatter pre-reads", func() {
			Expect(store.readFrontMatterCalls.Load()).To(Equal(int64(0)))
		})

		It("should perform one ModifyExistingFrontMatterAndMarkdown call", func() {
			Expect(store.modifyExistingCalls.Load()).To(Equal(int64(1)))
		})
	})

	When("PatchFrontmatter runs with WithPageChangeSubscriber(store) and an active WatchSiteChanges subscriber", func() {
		var (
			watchCancel context.CancelFunc
			watchStream *fakeWatchSiteChangesStream
			watchDone   chan error
			patchErr    error
			siteEvent   *apiv1.WatchSiteChangesResponse
		)

		BeforeEach(func() {
			srv = srv.WithPageChangeSubscriber(store)
			var watchCtx context.Context
			watchCtx, watchCancel = context.WithCancel(ctx)
			watchStream = newFakeWatchSiteChangesStream(watchCtx)
			watchDone = make(chan error, 1)

			go func() {
				watchDone <- srv.WatchSiteChanges(&apiv1.WatchSiteChangesRequest{}, watchStream)
			}()
			var baseline *apiv1.WatchSiteChangesResponse
			Eventually(watchStream.events, time.Second).Should(Receive(&baseline))
			store.resetCounts()

			inc := 1.0
			_, patchErr = srv.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:      pageID,
				Path:      "counter",
				Increment: &inc,
			})
			Eventually(watchStream.events, time.Second).Should(Receive(&siteEvent))
		})

		AfterEach(func() {
			watchCancel()
			Eventually(watchDone, time.Second).Should(Receive())
		})

		It("should succeed without error", func() {
			Expect(patchErr).NotTo(HaveOccurred())
		})

		It("should notify the WatchSiteChanges subscriber", func() {
			Expect(siteEvent.GetPage()).To(Equal(pageID))
		})

		It("should compute the site-watch data hash once via ReadFrontMatterAndMarkdown", func() {
			Expect(store.readFrontMatterAndMarkdownCalls.Load()).To(Equal(int64(1)))
		})

		It("should perform zero separate ReadMarkdown calls", func() {
			Expect(store.readMarkdownCalls.Load()).To(Equal(int64(0)))
		})
	})

	When("GetPageApp is called on a page with an embedded page app", func() {
		var (
			resp *apiv1.GetPageAppResponse
			err  error
		)

		BeforeEach(func() {
			appErr := store.ModifyFrontMatterAndMarkdown(
				wikipage.PageIdentifier("app_page"),
				func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
					return wikipage.FrontMatter{
							"identifier": "app_page",
							"title":      "App Page",
							"wiki": map[string]any{
								"page_app": map[string]any{
									"lang":    "openui-lang",
									"version": int64(1),
								},
							},
						},
						wikipage.Markdown("# App\n\n```wiki-page-app\nroot = Card(\"Hello\")\n```\n"),
						nil
				},
				wikipage.AnonymousIdentity,
			)
			Expect(appErr).NotTo(HaveOccurred())
			store.resetCounts()

			resp, err = srv.GetPageApp(ctx, &apiv1.GetPageAppRequest{Page: "app_page"})
		})

		It("should return the page app without error", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.GetSource()).To(ContainSubstring(`Card("Hello")`))
		})

		It("should read frontmatter and markdown together via ReadFrontMatterAndMarkdown", func() {
			Expect(store.readFrontMatterAndMarkdownCalls.Load()).To(Equal(int64(1)))
		})

		It("should perform zero separate ReadMarkdown calls", func() {
			Expect(store.readMarkdownCalls.Load()).To(Equal(int64(0)))
		})
	})

	When("GetPageApp is called on a missing page", func() {
		var err error

		BeforeEach(func() {
			store.resetCounts()
			_, err = srv.GetPageApp(ctx, &apiv1.GetPageAppRequest{Page: "does_not_exist"})
		})

		It("should return codes.NotFound", func() {
			Expect(err).To(HaveGrpcStatus(codes.NotFound, `page "does_not_exist" not found`))
		})

		It("should read the page once via ReadFrontMatterAndMarkdown", func() {
			Expect(store.readFrontMatterAndMarkdownCalls.Load()).To(Equal(int64(1)))
		})
	})
})
