package v1_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/jcelliott/lumber"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	benchPageAppVersion      = int64(3)
	benchDebounceSeconds     = 100
	benchCategoryModulo      = 10
	benchQtyModulo           = 5
	benchSmallItemCount      = 5
	benchMediumItemCount     = 50
	benchLargeItemCount      = 200
	benchExtraLargeItemCount = 500
)

type benchSiteFixture struct {
	site    *server.Site
	srv     *v1.Server
	page    string
	ctx     context.Context
	cleanup func()
}

func buildFrontmatterPage(numItems int) (wikipage.FrontMatter, wikipage.Markdown) {
	items := make([]any, numItems)
	for i := range numItems {
		items[i] = map[string]any{
			"id":       fmt.Sprintf("item-%04d", i),
			"name":     fmt.Sprintf("Pantry Item %d", i),
			"category": fmt.Sprintf("Category %d", i%benchCategoryModulo),
			"status":   "in_stock",
			"qty":      float64(i%benchQtyModulo + 1),
			"unit":     "each",
			"location": "Main Shelf",
			"notes":    "Standard household pantry staple with notes",
			"updated":  "2026-12-01T12:00:00Z",
		}
	}
	fm := wikipage.FrontMatter{
		"identifier": "pantry_bench",
		"title":      "Pantry Inventory Benchmark",
		"tags":       []any{"pantry", "kitchen", "household"},
		"pantry": map[string]any{
			"last_checked": "2026-12-01",
			"items":        items,
		},
		"wiki": map[string]any{
			"page_app": map[string]any{
				"lang":         "openui-lang",
				"version":      benchPageAppVersion,
				"version_hash": "sha256:abcdef0123456789",
				"library":      "wiki-core@10",
			},
			"page_app_state": map[string]any{
				"filter": "all",
				"search": "",
			},
		},
	}
	md := wikipage.Markdown("# Pantry Inventory\n\n```wiki-page-app\nroot = Card(\"Pantry\")\n```\n\nSome prose notes here.\n")
	return fm, md
}

func newFrontmatterBenchFixture(b *testing.B, numItems int) *benchSiteFixture {
	b.Helper()

	logger := lumber.NewConsoleLogger(lumber.FATAL)
	site := &server.Site{
		PathToData:         b.TempDir(),
		DefaultPage:        "home",
		Logger:             logger,
		SkipBackgroundJobs: true,
	}
	return seedFrontmatterBenchFixture(b, site, logger, numItems)
}

func newIndexedFrontmatterBenchFixture(b *testing.B, numItems int) *benchSiteFixture {
	b.Helper()

	logger := lumber.NewConsoleLogger(lumber.FATAL)
	site, err := server.NewSite(b.TempDir(), "home", benchDebounceSeconds, "secret", logger)
	if err != nil {
		b.Fatalf("NewSite: %v", err)
	}
	return seedFrontmatterBenchFixture(b, site, logger, numItems)
}

func seedFrontmatterBenchFixture(b *testing.B, site *server.Site, logger *lumber.ConsoleLogger, numItems int) *benchSiteFixture {
	b.Helper()

	const pageName = "pantry_bench"
	fm, md := buildFrontmatterPage(numItems)
	err := site.ModifyFrontMatterAndMarkdown(
		wikipage.PageIdentifier(pageName),
		func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
			return fm, md, nil
		},
		wikipage.AnonymousIdentity,
	)
	if err != nil {
		b.Fatalf("seed page: %v", err)
	}

	srv, err := v1.NewServer(
		v1.BuildInfo{Commit: "bench", BuildTime: time.Now()},
		site,
		noOpBleveIndexQueryer{},
		noOpFrontmatterIndexQueryer{},
		logger,
		noOpChatBufferManager{},
		site,
	)
	if err != nil {
		b.Fatalf("NewServer: %v", err)
	}
	srv = srv.WithPageChangeSubscriber(site)

	ctx := tailscale.ContextWithIdentity(context.Background(), tailscale.NewIdentity("alice@example.com", "Alice", "alice"))

	cleanup := func() {
		if site.CronScheduler != nil {
			site.CronScheduler.Stop()
		}
	}

	return &benchSiteFixture{
		site:    site,
		srv:     srv,
		page:    pageName,
		ctx:     ctx,
		cleanup: cleanup,
	}
}

type noopSiteWatchStream struct {
	ctx   context.Context
	ready chan struct{}
}

func (n *noopSiteWatchStream) Send(*apiv1.WatchSiteChangesResponse) error {
	if n.ready != nil {
		select {
		case <-n.ready:
		default:
			close(n.ready)
		}
	}
	return nil
}

func (*noopSiteWatchStream) SetHeader(metadata.MD) error  { return nil }
func (*noopSiteWatchStream) SendHeader(metadata.MD) error { return nil }
func (*noopSiteWatchStream) SetTrailer(metadata.MD)       {}
func (n *noopSiteWatchStream) Context() context.Context   { return n.ctx }
func (*noopSiteWatchStream) SendMsg(any) error            { return nil }
func (*noopSiteWatchStream) RecvMsg(any) error            { return nil }

func runPatchFrontmatterBench(b *testing.B, f *benchSiteFixture) {
	b.Helper()

	inc := 1.0
	req := &apiv1.PatchFrontmatterRequest{
		Page:      f.page,
		Path:      "pantry.items[0].qty",
		Increment: &inc,
	}

	b.ResetTimer()
	for range b.N {
		if _, err := f.srv.PatchFrontmatter(f.ctx, req); err != nil {
			b.Fatalf("PatchFrontmatter: %v", err)
		}
	}
}

func benchPatchFrontmatter(b *testing.B, numItems int) {
	f := newFrontmatterBenchFixture(b, numItems)
	defer f.cleanup()
	runPatchFrontmatterBench(b, f)
}

func benchPatchFrontmatterWithSiteWatch(b *testing.B, numItems int) {
	f := newFrontmatterBenchFixture(b, numItems)
	defer f.cleanup()

	watchCtx, cancel := context.WithCancel(f.ctx)
	ready := make(chan struct{})
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- f.srv.WatchSiteChanges(&apiv1.WatchSiteChangesRequest{}, &noopSiteWatchStream{ctx: watchCtx, ready: ready})
	}()
	<-ready
	defer func() {
		b.StopTimer()
		cancel()
		<-watchDone
	}()

	runPatchFrontmatterBench(b, f)
}

func benchMergeFrontmatter(b *testing.B, numItems int) {
	f := newFrontmatterBenchFixture(b, numItems)
	defer f.cleanup()

	fmStruct, err := structpb.NewStruct(map[string]any{
		"pantry": map[string]any{
			"last_checked": "2026-12-11",
		},
	})
	if err != nil {
		b.Fatalf("NewStruct: %v", err)
	}
	req := &apiv1.MergeFrontmatterRequest{
		Page:        f.page,
		Frontmatter: fmStruct,
	}

	b.ResetTimer()
	for i := range b.N {
		req.Frontmatter.Fields["counter"] = structpb.NewNumberValue(float64(i))
		if _, err := f.srv.MergeFrontmatter(f.ctx, req); err != nil {
			b.Fatalf("MergeFrontmatter: %v", err)
		}
	}
}

func benchGetFrontmatter(b *testing.B, numItems int) {
	f := newFrontmatterBenchFixture(b, numItems)
	defer f.cleanup()

	req := &apiv1.GetFrontmatterRequest{Page: f.page}

	b.ResetTimer()
	for range b.N {
		if _, err := f.srv.GetFrontmatter(f.ctx, req); err != nil {
			b.Fatalf("GetFrontmatter: %v", err)
		}
	}
}

func benchPatchFrontmatterWithIndexing(b *testing.B, numItems int) {
	f := newIndexedFrontmatterBenchFixture(b, numItems)
	defer f.cleanup()
	runPatchFrontmatterBench(b, f)
}

func BenchmarkFrontmatterAPI(b *testing.B) {
	sizes := []struct {
		name     string
		numItems int
	}{
		{"5items", benchSmallItemCount},
		{"50items", benchMediumItemCount},
		{"200items", benchLargeItemCount},
		{"500items", benchExtraLargeItemCount},
	}

	for _, sz := range sizes {
		b.Run("PatchFrontmatter/"+sz.name, func(b *testing.B) { benchPatchFrontmatter(b, sz.numItems) })
		b.Run("PatchFrontmatter_WithSiteWatch/"+sz.name, func(b *testing.B) { benchPatchFrontmatterWithSiteWatch(b, sz.numItems) })
		b.Run("MergeFrontmatter/"+sz.name, func(b *testing.B) { benchMergeFrontmatter(b, sz.numItems) })
		b.Run("GetFrontmatter/"+sz.name, func(b *testing.B) { benchGetFrontmatter(b, sz.numItems) })
		b.Run("PatchFrontmatter_WithIndexing/"+sz.name, func(b *testing.B) { benchPatchFrontmatterWithIndexing(b, sz.numItems) })
	}
}
