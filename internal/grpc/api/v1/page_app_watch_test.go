//revive:disable:dot-imports
package v1_test

import (
	"context"
	"os"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/metadata"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

type fakeWatchSiteChangesStream struct {
	ctx    context.Context
	events chan *apiv1.WatchSiteChangesResponse
}

func newFakeWatchSiteChangesStream(ctx context.Context) *fakeWatchSiteChangesStream {
	return &fakeWatchSiteChangesStream{
		ctx:    ctx,
		events: make(chan *apiv1.WatchSiteChangesResponse, 16),
	}
}

func (f *fakeWatchSiteChangesStream) Send(resp *apiv1.WatchSiteChangesResponse) error {
	f.events <- resp
	return nil
}

func (*fakeWatchSiteChangesStream) SetHeader(metadata.MD) error  { return nil }
func (*fakeWatchSiteChangesStream) SendHeader(metadata.MD) error { return nil }
func (*fakeWatchSiteChangesStream) SetTrailer(metadata.MD)       {}
func (f *fakeWatchSiteChangesStream) Context() context.Context   { return f.ctx }
func (*fakeWatchSiteChangesStream) SendMsg(any) error            { return nil }
func (*fakeWatchSiteChangesStream) RecvMsg(any) error            { return nil }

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
			stateEvent   *apiv1.WatchPageAppResponse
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

			Eventually(stream.events, time.Second).Should(Receive(&stateEvent))

			// Explicitly emit a store change signal (mirroring pagestore's post-write hook)
			// so WatchPageApp actually recomputes data_version_hash and verifies that
			// wiki.page_app_state is excluded from the hash.
			sub.Emit("pantry_inventory")
		})

		It("should include an initial state_version_hash on INITIAL", func() {
			Expect(initialEvent.GetStateVersionHash()).To(HavePrefix("sha256:"))
		})

		It("should emit STATE_CHANGED with the merged state and new state_version_hash", func() {
			Expect(stateEvent.GetKind()).To(Equal(apiv1.WatchPageAppResponse_STATE_CHANGED))
			Expect(stateEvent.GetStateVersionHash()).To(HavePrefix("sha256:"))
			Expect(stateEvent.GetStateVersionHash()).NotTo(Equal(initialEvent.GetStateVersionHash()))
			Expect(stateEvent.GetState().AsMap()).To(HaveKeyWithValue("$tab", float64(1)))
		})

		It("should NOT emit a spurious DATA_CHANGED event", func() {
			Consistently(stream.events, 150*time.Millisecond).ShouldNot(Receive())
		})

		When("the identical state is merged again", func() {
			var remergeErr error

			BeforeEach(func() {
				_, remergeErr = server.MergePageAppState(context.Background(), &apiv1.MergePageAppStateRequest{
					Page:  "pantry_inventory",
					State: mustStruct(map[string]any{"$tab": float64(1)}),
				})
			})

			It("should succeed without error", func() {
				Expect(remergeErr).NotTo(HaveOccurred())
			})

			It("should deduplicate identical subsequent STATE_CHANGED hashes", func() {
				Consistently(stream.events, 150*time.Millisecond).ShouldNot(Receive())
			})
		})
	})

	When("PageAppStateService deletes wiki.page_app_state", func() {
		var (
			sub          *fakePageChangeSubscriber
			initialEvent *apiv1.WatchPageAppResponse
			deleteEvent  *apiv1.WatchPageAppResponse
		)

		BeforeEach(func() {
			mock.Frontmatter["wiki"] = map[string]any{
				"page_app_state": map[string]any{"$tab": float64(2)},
			}
			sub = &fakePageChangeSubscriber{}
			server = server.WithPageChangeSubscriber(sub)

			go func() {
				doneCh <- server.WatchPageApp(&apiv1.WatchPageAppRequest{Page: "pantry_inventory"}, stream)
			}()

			Eventually(stream.events, time.Second).Should(Receive(&initialEvent))

			_, err := server.DeletePageAppState(context.Background(), &apiv1.DeletePageAppStateRequest{
				Page: "pantry_inventory",
			})
			Expect(err).NotTo(HaveOccurred())

			Eventually(stream.events, time.Second).Should(Receive(&deleteEvent))
			sub.Emit("pantry_inventory")
		})

		It("should emit STATE_CHANGED with empty state and updated state_version_hash", func() {
			Expect(deleteEvent.GetKind()).To(Equal(apiv1.WatchPageAppResponse_STATE_CHANGED))
			Expect(deleteEvent.GetStateVersionHash()).To(HavePrefix("sha256:"))
			Expect(deleteEvent.GetStateVersionHash()).NotTo(Equal(initialEvent.GetStateVersionHash()))
			Expect(deleteEvent.GetState().AsMap()).To(BeEmpty())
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

var _ = Describe("WatchSiteChanges server-push", func() {
	var (
		ctx    context.Context
		cancel context.CancelFunc
		mock   *MockPageReaderMutator
		sub    *fakePageChangeSubscriber
		server *v1.Server
		stream *fakeWatchSiteChangesStream
		doneCh chan error
	)

	BeforeEach(func() {
		ctx, cancel = context.WithCancel(context.Background())
		mock = &MockPageReaderMutator{
			Frontmatter: pantryFrontmatter(),
			Markdown:    wikipage.Markdown("# Pantry\n"),
		}
		sub = &fakePageChangeSubscriber{}
		server = mustNewServer(mock, nil, nil).WithPageChangeSubscriber(sub)
		stream = newFakeWatchSiteChangesStream(ctx)
		doneCh = make(chan error, 1)
	})

	AfterEach(func() {
		cancel()
		Eventually(doneCh, time.Second).Should(Receive())
	})

	When("pages mutate while watching site changes", func() {
		var (
			baseline *apiv1.WatchSiteChangesResponse
			first    *apiv1.WatchSiteChangesResponse
			second   *apiv1.WatchSiteChangesResponse
		)

		BeforeEach(func() {
			go func() {
				doneCh <- server.WatchSiteChanges(&apiv1.WatchSiteChangesRequest{}, stream)
			}()

			Eventually(stream.events, time.Second).Should(Receive(&baseline))

			_, err := server.PatchFrontmatter(context.Background(), &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.last_checked",
				Value: mustValue("2026-12-12"),
			})
			Expect(err).NotTo(HaveOccurred())
			Eventually(stream.events, time.Second).Should(Receive(&first))

			mock.Frontmatter["title"] = "Recipes Book"
			sub.Emit("Recipes-Book")
			Eventually(stream.events, time.Second).Should(Receive(&second))
		})

		It("should emit an initial baseline frame with sequence 0 and empty page", func() {
			Expect(baseline.GetPage()).To(BeEmpty())
			Expect(baseline.GetSequence()).To(Equal(int64(0)))
		})

		It("should emit canonicalized page identifiers with incrementing sequence numbers", func() {
			Expect(first.GetPage()).To(Equal("pantry_inventory"))
			Expect(first.GetSequence()).To(Equal(int64(1)))
			Expect(second.GetPage()).To(Equal("recipes_book"))
			Expect(second.GetSequence()).To(Equal(int64(2)))
		})
	})

	When("only wiki.page_app_state is written or deleted", func() {
		var baseline *apiv1.WatchSiteChangesResponse

		BeforeEach(func() {
			go func() {
				doneCh <- server.WatchSiteChanges(&apiv1.WatchSiteChangesRequest{}, stream)
			}()
			Eventually(stream.events, time.Second).Should(Receive(&baseline))

			_, err := server.MergePageAppState(context.Background(), &apiv1.MergePageAppStateRequest{
				Page:  "pantry_inventory",
				State: mustStruct(map[string]any{"$search": "oil"}),
			})
			Expect(err).NotTo(HaveOccurred())
			sub.Emit("pantry_inventory")

			_, delErr := server.DeletePageAppState(context.Background(), &apiv1.DeletePageAppStateRequest{
				Page: "pantry_inventory",
			})
			Expect(delErr).NotTo(HaveOccurred())
			sub.Emit("pantry_inventory")
		})

		It("should NOT emit a site change event", func() {
			Consistently(stream.events, 150*time.Millisecond).ShouldNot(Receive())
		})
	})

	When("a private page is deleted (missing on disk)", func() {
		var baseline *apiv1.WatchSiteChangesResponse

		BeforeEach(func() {
			bob := tailscale.NewIdentity("bob@example.com", "Bob", "bob-device")
			bobCtx := tailscale.ContextWithIdentity(ctx, bob)
			stream = newFakeWatchSiteChangesStream(bobCtx)

			go func() {
				doneCh <- server.WatchSiteChanges(&apiv1.WatchSiteChangesRequest{}, stream)
			}()
			Eventually(stream.events, time.Second).Should(Receive(&baseline))

			mock.Err = os.ErrNotExist
			sub.Emit("deleted_private_page")
		})

		It("should fail closed and never emit the deleted page identifier", func() {
			Consistently(stream.events, 150*time.Millisecond).ShouldNot(Receive())
		})
	})

	When("an unauthorized private page changes", func() {
		var baseline *apiv1.WatchSiteChangesResponse

		BeforeEach(func() {
			bob := tailscale.NewIdentity("bob@example.com", "Bob", "bob-device")
			bobCtx := tailscale.ContextWithIdentity(ctx, bob)
			stream = newFakeWatchSiteChangesStream(bobCtx)
			mock.Frontmatter["wiki"] = map[string]any{
				"authorization": map[string]any{
					"acl": map[string]any{
						"owner": "alice@example.com",
					},
				},
			}

			go func() {
				doneCh <- server.WatchSiteChanges(&apiv1.WatchSiteChangesRequest{}, stream)
			}()
			Eventually(stream.events, time.Second).Should(Receive(&baseline))

			mock.Frontmatter["title"] = "Secret Updated"
			sub.Emit("secret_page")
		})

		It("should filter out unauthorized pages without leaking existence", func() {
			Consistently(stream.events, 150*time.Millisecond).ShouldNot(Receive())
		})
	})
})
