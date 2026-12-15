//revive:disable:dot-imports
package agui_test

import (
	"context"
	"encoding/base64"
	"errors"
	"sync/atomic"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	internalagui "github.com/brendanjerwin/simple_wiki/internal/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/chatattachment"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeSemanticSearcher struct {
	fn func(ctx context.Context, req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error)
}

func (f *fakeSemanticSearcher) SemanticSearch(ctx context.Context, req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
	return f.fn(ctx, req)
}

type fakeAttachmentGetter struct {
	items map[string]*chatattachment.Attachment
}

func (f *fakeAttachmentGetter) Get(id string) (*chatattachment.Attachment, error) {
	if att, ok := f.items[id]; ok {
		return att, nil
	}
	return nil, errors.New("attachment not found")
}

type stubHarnessContextReader struct {
	ctx *apiv1.ChatContext
	err error
}

func (s *stubHarnessContextReader) Read(_ string) (*apiv1.ChatContext, error) {
	return s.ctx, s.err
}

var _ = Describe("TurnHarness", func() {
	Describe("SearchMemories", func() {
		When("SemanticSearch succeeds under a Tailscale caller identity", func() {
			var (
				seenLogin string
				payload   *internalagui.InjectedMemoriesPayload
			)

			BeforeEach(func() {
				searcher := &fakeSemanticSearcher{
					fn: func(ctx context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
						if ident := tailscale.IdentityFromContext(ctx); ident != nil {
							seenLogin = ident.LoginName()
						}
						return &apiv1.SemanticSearchResponse{
							IndexReady: true,
							Results: []*apiv1.SemanticSearchResult{
								{Identifier: "chores", Title: "Weekly Chores", Score: 0.91, ChunkText: "Trash goes out Tuesday.", HeadingPath: []string{"Schedule", "Tuesday"}},
								{Identifier: "chores", Title: "Weekly Chores", Score: 0.85, ChunkText: "Recycling every other week."},
								{Identifier: "chores", Title: "Weekly Chores", Score: 0.80, ChunkText: "Third chunk on same page should be capped."},
								{Identifier: "garden", Title: "Garden Notes", Score: 0.78, ChunkText: "Water tomatoes in morning."},
							},
						}, nil
					},
				}
				harness := internalagui.NewTurnHarness(searcher, nil, nil)
				ctx := tailscale.ContextWithIdentity(context.Background(), tailscale.NewIdentity("alice@example.com", "Alice", ""))
				payload = harness.SearchMemories(ctx, "when is trash day?")
			})

			It("should preserve the caller Tailscale identity in ctx", func() {
				Expect(seenLogin).To(Equal("alice@example.com"))
			})

			It("should enforce max 2 chunks per page and rank sequentially", func() {
				Expect(payload).NotTo(BeNil())
				Expect(payload.IsError).To(BeFalse())
				Expect(payload.IndexReady).NotTo(BeNil())
				Expect(*payload.IndexReady).To(BeTrue())
				Expect(payload.Chunks).To(HaveLen(3))
				Expect(payload.Chunks[0].Rank).To(Equal(1))
				Expect(payload.Chunks[1].Rank).To(Equal(2))
				Expect(payload.Chunks[2].Identifier).To(Equal("garden"))
				Expect(payload.Chunks[2].Rank).To(Equal(3))
			})

			It("should format both prompt block and AG-UI activity payload from the same data", func() {
				prompt := payload.FormatPromptBlock()
				Expect(prompt).To(ContainSubstring("## Injected Wiki Memories"))
				Expect(prompt).To(ContainSubstring("Trash goes out Tuesday."))
				Expect(prompt).To(ContainSubstring("Schedule › Tuesday"))

				act := payload.ToActivityContent()
				Expect(act["query"]).To(Equal("when is trash day?"))
				Expect(act["isError"]).To(BeFalse())
				Expect(act["indexReady"]).To(BeTrue())
			})
		})

		When("SemanticSearch fails with a transient Unavailable error then succeeds", func() {
			var (
				calls   atomic.Int32
				payload *internalagui.InjectedMemoriesPayload
			)

			BeforeEach(func() {
				calls.Store(0)
				searcher := &fakeSemanticSearcher{
					fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
						if calls.Add(1) == 1 {
							return nil, status.Error(codes.Unavailable, "warming index")
						}
						return &apiv1.SemanticSearchResponse{
							IndexReady: true,
							Results: []*apiv1.SemanticSearchResult{
								{Identifier: "notes", Title: "Notes", Score: 0.88, ChunkText: "Recovered chunk."},
							},
						}, nil
					},
				}
				harness := internalagui.NewTurnHarness(searcher, nil, nil)
				payload = harness.SearchMemories(context.Background(), "notes")
			})

			It("should retry and return the retrieved chunks", func() {
				Expect(calls.Load()).To(Equal(int32(2)))
				Expect(payload.IsError).To(BeFalse())
				Expect(payload.Chunks).To(HaveLen(1))
			})
		})

		When("SemanticSearch fails with non-retryable PermissionDenied", func() {
			var (
				calls   atomic.Int32
				payload *internalagui.InjectedMemoriesPayload
			)

			BeforeEach(func() {
				calls.Store(0)
				searcher := &fakeSemanticSearcher{
					fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
						calls.Add(1)
						return nil, status.Error(codes.PermissionDenied, "denied")
					},
				}
				harness := internalagui.NewTurnHarness(searcher, nil, nil)
				payload = harness.SearchMemories(context.Background(), "secret")
			})

			It("should not retry and should yield a transparent errored disclosure without prompt injection", func() {
				Expect(calls.Load()).To(Equal(int32(1)))
				Expect(payload).NotTo(BeNil())
				Expect(payload.IsError).To(BeTrue())
				Expect(payload.Error).To(ContainSubstring("denied"))
				Expect(payload.FormatPromptBlock()).To(BeEmpty())
			})
		})

		When("query is blank or searcher is nil", func() {
			It("should return nil cleanly", func() {
				harness := internalagui.NewTurnHarness(nil, nil, nil)
				Expect(harness.SearchMemories(context.Background(), "anything")).To(BeNil())
			})
		})
	})

	Describe("ReadContinuityNotes and BuildContextItems", func() {
		var items []agui.ContextItem

		BeforeEach(func() {
			reader := &stubHarnessContextReader{
				ctx: &apiv1.ChatContext{
					LastConversationSummary: "Discussed weekend plans",
					UserGoals:               []string{"Plan hike"},
					BackgroundActivity: []*apiv1.BackgroundActivityEntry{
						{
							ScheduleId: "daily",
							Status:     apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
							Summary:    "Checked forecast",
							Timestamp:  timestamppb.Now(),
						},
					},
				},
			}
			harness := internalagui.NewTurnHarness(nil, reader, nil)
			notes := harness.ReadContinuityNotes("weekend")
			memories := &internalagui.InjectedMemoriesPayload{
				Query: "trail",
				Chunks: []internalagui.InjectedMemoryChunk{
					{Rank: 1, Identifier: "trails", Title: "Local Trails", ChunkText: "Blue Ridge loop is 5 miles."},
				},
			}
			items = harness.BuildContextItems("weekend", notes, "[Alice]: Hi there", memories)
		})

		It("should assemble multiplayer instructions, handoff, continuity notes, and injected memories", func() {
			Expect(items).To(HaveLen(4))
			Expect(items[0].Description).To(Equal("Wiki Interactive Multiplayer Chat"))
			Expect(items[1].Description).To(ContainSubstring("handed off"))
			Expect(items[2].Description).To(ContainSubstring("Page Continuity Notes"))
			Expect(items[2].Value).To(ContainSubstring("Discussed weekend plans"))
			Expect(items[2].Value).To(ContainSubstring("Recent Background Activity"))
			Expect(items[3].Description).To(Equal("Injected Wiki Memories"))
			Expect(items[3].Value).To(ContainSubstring("Blue Ridge loop"))
		})
	})

	Describe("BuildUserMessage", func() {
		When("content references a valid stored image attachment", func() {
			var msg agui.Message
			const attUUID = "11111111-2222-3333-4444-555555555555"

			BeforeEach(func() {
				rawPNG := []byte{0x89, 0x50, 0x4e, 0x47}
				getter := &fakeAttachmentGetter{
					items: map[string]*chatattachment.Attachment{
						attUUID: {
							ID:       attUUID,
							Filename: "snap.png",
							MIMEType: "image/png",
							Data:     rawPNG,
						},
					},
				}
				harness := internalagui.NewTurnHarness(nil, nil, getter)
				msg = harness.BuildUserMessage("u-1", "Alice", "Look at ![snap](/api/chat-attachments/"+attUUID+")")
			})

			It("should attach the binary image ContentPart alongside the text part", func() {
				Expect(msg.ContentParts).To(HaveLen(2))
				Expect(msg.ContentParts[0].Type).To(Equal(agui.ContentPartTypeText))
				Expect(msg.ContentParts[1].Type).To(Equal(agui.ContentPartTypeBinary))
				Expect(msg.ContentParts[1].MimeType).To(Equal("image/png"))
				Expect(msg.ContentParts[1].Data).To(Equal(base64.StdEncoding.EncodeToString([]byte{0x89, 0x50, 0x4e, 0x47})))
			})
		})

		When("content has no attachment URLs", func() {
			var msg agui.Message

			BeforeEach(func() {
				harness := internalagui.NewTurnHarness(nil, nil, &fakeAttachmentGetter{})
				msg = harness.BuildUserMessage("u-2", "Bob", "Just plain text")
			})

			It("should keep ContentParts empty for plain string JSON encoding", func() {
				Expect(msg.ContentParts).To(BeEmpty())
				Expect(msg.Content).To(Equal("Just plain text"))
				Expect(msg.Name).To(Equal("Bob"))
			})
		})
	})
})
