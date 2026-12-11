//revive:disable:dot-imports
package v1_test

import (
	"context"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/metadata"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

type fakeWatchPageAppStream struct {
	ctx    context.Context
	events chan *apiv1.WatchPageAppResponse
}

func newFakeWatchPageAppStream(ctx context.Context) *fakeWatchPageAppStream {
	return &fakeWatchPageAppStream{
		ctx:    ctx,
		events: make(chan *apiv1.WatchPageAppResponse, 16),
	}
}

func (f *fakeWatchPageAppStream) Send(resp *apiv1.WatchPageAppResponse) error {
	f.events <- resp
	return nil
}

func (*fakeWatchPageAppStream) SetHeader(metadata.MD) error  { return nil }
func (*fakeWatchPageAppStream) SendHeader(metadata.MD) error { return nil }
func (*fakeWatchPageAppStream) SetTrailer(metadata.MD)       {}
func (f *fakeWatchPageAppStream) Context() context.Context   { return f.ctx }
func (*fakeWatchPageAppStream) SendMsg(any) error            { return nil }
func (*fakeWatchPageAppStream) RecvMsg(any) error            { return nil }

type fakePageChangeSubscriber struct {
	mu       sync.Mutex
	listener func(wikipage.PageIdentifier)
}

func (f *fakePageChangeSubscriber) SubscribePageChanges(listener func(wikipage.PageIdentifier)) func() {
	f.mu.Lock()
	f.listener = listener
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.listener = nil
		f.mu.Unlock()
	}
}

func (f *fakePageChangeSubscriber) Emit(page wikipage.PageIdentifier) {
	f.mu.Lock()
	fn := f.listener
	f.mu.Unlock()
	if fn != nil {
		fn(page)
	}
}

var _ = Describe("WatchPageApp DATA_CHANGED server-push", func() {
	var (
		ctx    context.Context
		cancel context.CancelFunc
		mock   *MockPageReaderMutator
		server *v1.Server
		stream *fakeWatchPageAppStream
		doneCh chan error
	)

	BeforeEach(func() {
		ctx, cancel = context.WithCancel(context.Background())
		mock = &MockPageReaderMutator{
			Frontmatter: pantryFrontmatter(),
			Markdown:    wikipage.Markdown("```wiki-page-app\n" + pageAppCounterProgram + "```\n# Pantry\n"),
		}
		server = mustNewServer(mock, nil, nil)
		stream = newFakeWatchPageAppStream(ctx)
		doneCh = make(chan error, 1)
	})

	AfterEach(func() {
		cancel()
		Eventually(doneCh, time.Second).Should(Receive())
	})

	When("frontmatter is patched while a client watches the page app", func() {
		var (
			initialEvent *apiv1.WatchPageAppResponse
			changeEvent  *apiv1.WatchPageAppResponse
		)

		BeforeEach(func() {
			go func() {
				doneCh <- server.WatchPageApp(&apiv1.WatchPageAppRequest{Page: "pantry_inventory"}, stream)
			}()

			Eventually(stream.events, time.Second).Should(Receive(&initialEvent))

			_, err := server.PatchFrontmatter(context.Background(), &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items[name=Olive Oil].status",
				Value: mustValue("out"),
			})
			Expect(err).NotTo(HaveOccurred())

			Eventually(stream.events, time.Second).Should(Receive(&changeEvent))
		})

		It("should include an initial data_version_hash on INITIAL", func() {
			Expect(initialEvent.GetKind()).To(Equal(apiv1.WatchPageAppResponse_INITIAL))
			Expect(initialEvent.GetDataVersionHash()).NotTo(BeEmpty())
		})

		It("should emit DATA_CHANGED with an updated data_version_hash", func() {
			Expect(changeEvent.GetKind()).To(Equal(apiv1.WatchPageAppResponse_DATA_CHANGED))
			Expect(changeEvent.GetDataVersionHash()).NotTo(BeEmpty())
			Expect(changeEvent.GetDataVersionHash()).NotTo(Equal(initialEvent.GetDataVersionHash()))
		})
	})

	When("PageAppStateService merges wiki.page_app_state", func() {
		var (
			sub          *fakePageChangeSubscriber
			initialEvent *apiv1.WatchPageAppResponse
		)

		BeforeEach(func() {
			sub = &fakePageChangeSubscriber{}
			server = server.WithPageChangeSubscriber(sub)

			go func() {
				doneCh <- server.WatchPageApp(&apiv1.WatchPageAppRequest{Page: "pantry_inventory"}, stream)
			}()

			Eventually(stream.events, time.Second).Should(Receive(&initialEvent))

			_, err := server.MergePageAppState(context.Background(), &apiv1.MergePageAppStateRequest{
				Page:  "pantry_inventory",
				State: mustStruct(map[string]any{"$tab": float64(1)}),
			})
			Expect(err).NotTo(HaveOccurred())

			// Explicitly emit a store change signal (mirroring pagestore's post-write hook)
			// so WatchPageApp actually recomputes data_version_hash and verifies that
			// wiki.page_app_state is excluded from the hash.
			sub.Emit("pantry_inventory")
		})

		It("should NOT emit a spurious DATA_CHANGED event", func() {
			Consistently(stream.events, 150*time.Millisecond).ShouldNot(Receive())
		})
	})

	When("a page has no top-level page app fence (inline-only or data page)", func() {
		var (
			sub          *fakePageChangeSubscriber
			initialEvent *apiv1.WatchPageAppResponse
			changeEvent  *apiv1.WatchPageAppResponse
		)

		BeforeEach(func() {
			mock.Markdown = wikipage.Markdown("# Plain data page\n\n```openui\nroot = Text(\"hi\")\n```\n")
			sub = &fakePageChangeSubscriber{}
			server = server.WithPageChangeSubscriber(sub)

			go func() {
				doneCh <- server.WatchPageApp(&apiv1.WatchPageAppRequest{Page: "pantry_inventory"}, stream)
			}()

			Eventually(stream.events, time.Second).Should(Receive(&initialEvent))

			// Simulate an external write (e.g. checklist/chat/connector via pagestore)
			// using a different identifier spelling (hyphen vs underscore).
			mock.Frontmatter["title"] = "Updated Pantry"
			sub.Emit("pantry-inventory")

			Eventually(stream.events, time.Second).Should(Receive(&changeEvent))
		})

		It("should send an INITIAL baseline frame with empty source and non-empty data_version_hash", func() {
			Expect(initialEvent.GetKind()).To(Equal(apiv1.WatchPageAppResponse_INITIAL))
			Expect(initialEvent.GetSource()).To(BeEmpty())
			Expect(initialEvent.GetDataVersionHash()).NotTo(BeEmpty())
		})

		It("should emit DATA_CHANGED across canonicalized page spellings", func() {
			Expect(changeEvent.GetKind()).To(Equal(apiv1.WatchPageAppResponse_DATA_CHANGED))
			Expect(changeEvent.GetDataVersionHash()).NotTo(BeEmpty())
			Expect(changeEvent.GetDataVersionHash()).NotTo(Equal(initialEvent.GetDataVersionHash()))
		})
	})

	When("ClearPageApp removes the top-level page app", func() {
		var (
			initialEvent *apiv1.WatchPageAppResponse
			clearedEvent *apiv1.WatchPageAppResponse
		)

		BeforeEach(func() {
			go func() {
				doneCh <- server.WatchPageApp(&apiv1.WatchPageAppRequest{Page: "pantry_inventory"}, stream)
			}()

			Eventually(stream.events, time.Second).Should(Receive(&initialEvent))

			_, err := server.ClearPageApp(context.Background(), &apiv1.ClearPageAppRequest{
				Page: "pantry_inventory",
			})
			Expect(err).NotTo(HaveOccurred())

			Eventually(stream.events, time.Second).Should(Receive(&clearedEvent))
		})

		It("should emit CLEARED with the updated data_version_hash", func() {
			Expect(clearedEvent.GetKind()).To(Equal(apiv1.WatchPageAppResponse_CLEARED))
			Expect(clearedEvent.GetDataVersionHash()).NotTo(BeEmpty())
			Expect(clearedEvent.GetDataVersionHash()).NotTo(Equal(initialEvent.GetDataVersionHash()))
		})
	})
})
