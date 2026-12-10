//revive:disable:dot-imports
package v1_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/ulid"
	"github.com/brendanjerwin/simple_wiki/server/checklistmutator"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// checklistSteadyClock implements checklistmutator.Clock for tests.
type checklistSteadyClock struct{}

const (
	checklistTestYear  = 2026
	checklistTestMonth = 4
	checklistTestDay   = 25
	checklistTestHour  = 12
)

func (*checklistSteadyClock) Now() time.Time {
	return time.Date(checklistTestYear, time.Month(checklistTestMonth), checklistTestDay, checklistTestHour, 0, 0, 0, time.UTC)
}

func checklistFrontmatterMap(fm wikipage.FrontMatter) map[string]any {
	wikiRaw, ok := fm["wiki"].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue())
	checklistsRaw, ok := wikiRaw["checklists"].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue())
	return checklistsRaw
}

var _ = Describe("ChecklistService handlers — errChecklistMutatorNotConfigured", func() {
	var (
		ctx    context.Context
		server *v1.Server
	)

	BeforeEach(func() {
		ctx = context.Background()
		// mustNewServer creates a server with NO checklistMutator wired in.
		server = mustNewServer(&MockPageReaderMutator{}, nil, nil)
	})

	Describe("AddItem", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.AddItem(ctx, &apiv1.AddItemRequest{Page: "p", ListName: "l", Text: "T"})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("UpdateItem", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.UpdateItem(ctx, &apiv1.UpdateItemRequest{Page: "p", ListName: "l", Uid: "u"})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("ToggleItem", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.ToggleItem(ctx, &apiv1.ToggleItemRequest{Page: "p", ListName: "l", Uid: "u"})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("DeleteItem", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.DeleteItem(ctx, &apiv1.DeleteItemRequest{Page: "p", ListName: "l", Uid: "u"})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("DeleteItems", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.DeleteItems(ctx, &apiv1.DeleteItemsRequest{Page: "p", ListName: "l", Uids: []string{"u"}})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("DeduplicateItems", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.DeduplicateItems(ctx, &apiv1.DeduplicateItemsRequest{Page: "p", ListName: "l"})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("ReorderItem", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.ReorderItem(ctx, &apiv1.ReorderItemRequest{Page: "p", ListName: "l", Uid: "u"})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("RenameChecklist", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.RenameChecklist(ctx, &apiv1.RenameChecklistRequest{Page: "p", OldName: "old", NewName: "new"})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("ListItems", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.ListItems(ctx, &apiv1.ListItemsRequest{Page: "p", ListName: "l"})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("GetChecklists", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				_, err = server.GetChecklists(ctx, &apiv1.GetChecklistsRequest{Page: "p"})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})

	Describe("WatchList", func() {
		When("checklistMutator is not configured", func() {
			var err error

			BeforeEach(func() {
				err = server.WatchList(&apiv1.WatchListRequest{Page: "p", ListName: "l"}, &fakeWatchListStream{ctx: ctx})
			})

			It("should return FailedPrecondition", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.FailedPrecondition, "checklist mutator not configured"))
			})
		})
	})
})

// fakeWatchListStream is a no-op ChecklistService_WatchListServer used
// by the WatchList validation specs; the validation paths bail before
// any Send so the only method that matters is Context.
type fakeWatchListStream struct {
	apiv1.ChecklistService_WatchListServer
	ctx context.Context
}

func (s *fakeWatchListStream) Context() context.Context { return s.ctx }
func (*fakeWatchListStream) Send(*apiv1.WatchListResponse) error {
	return nil
}

var _ = Describe("ChecklistService handlers — page required validation", func() {
	var (
		ctx    context.Context
		mock   *MockPageReaderMutator
		server *v1.Server
	)

	BeforeEach(func() {
		ctx = context.Background()
		mock = &MockPageReaderMutator{}
		cl := &checklistSteadyClock{}
		ug := ulid.NewSequenceGenerator("01HXAAAAAAAAAAAAAAAAAAAAAA")
		mutator := checklistmutator.New(mock, cl, ug)
		server = mustNewServer(mock, nil, nil).WithChecklistMutator(mutator)
	})

	Describe("AddItem", func() {
		When("page is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.AddItem(ctx, &apiv1.AddItemRequest{Page: "", ListName: "l", Text: "T"})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})
	})

	Describe("UpdateItem", func() {
		When("page is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.UpdateItem(ctx, &apiv1.UpdateItemRequest{Page: "", ListName: "l", Uid: "u"})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})

		When("uid is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.UpdateItem(ctx, &apiv1.UpdateItemRequest{Page: "p", ListName: "l", Uid: ""})
			})

			It("should return InvalidArgument naming uid", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "uid"))
			})
		})
	})

	Describe("ToggleItem", func() {
		When("page is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.ToggleItem(ctx, &apiv1.ToggleItemRequest{Page: "", ListName: "l", Uid: "u"})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})
	})

	Describe("DeleteItem", func() {
		When("page is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.DeleteItem(ctx, &apiv1.DeleteItemRequest{Page: "", ListName: "l", Uid: "u"})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})
	})

	Describe("DeduplicateItems", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.DeduplicateItems(ctx, &apiv1.DeduplicateItemsRequest{Page: "", ListName: "l"})
			})

			It("should return InvalidArgument", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})

		When("list_name is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.DeduplicateItems(ctx, &apiv1.DeduplicateItemsRequest{Page: "p", ListName: "   "})
			})

			It("should return InvalidArgument", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "list_name"))
			})
		})
	})

	Describe("ReorderItem", func() {
		When("page is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.ReorderItem(ctx, &apiv1.ReorderItemRequest{Page: "", ListName: "l", Uid: "u"})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})
	})

	Describe("RenameChecklist", func() {
		When("page is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.RenameChecklist(ctx, &apiv1.RenameChecklistRequest{Page: "", OldName: "old", NewName: "new"})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})

		When("old_name is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.RenameChecklist(ctx, &apiv1.RenameChecklistRequest{Page: "p", OldName: "", NewName: "new"})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "old_name"))
			})
		})

		When("new_name is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.RenameChecklist(ctx, &apiv1.RenameChecklistRequest{Page: "p", OldName: "old", NewName: ""})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "new_name"))
			})
		})
	})

	Describe("ListItems", func() {
		When("page is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.ListItems(ctx, &apiv1.ListItemsRequest{Page: "", ListName: "l"})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})
	})

	Describe("GetChecklists", func() {
		When("page is empty", func() {
			It("should return InvalidArgument", func() {
				_, err := server.GetChecklists(ctx, &apiv1.GetChecklistsRequest{Page: ""})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})
	})

	Describe("WatchList", func() {
		When("page is empty", func() {
			It("should return InvalidArgument", func() {
				err := server.WatchList(&apiv1.WatchListRequest{Page: "", ListName: "l"}, &fakeWatchListStream{ctx: ctx})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page"))
			})
		})

		When("list_name is empty", func() {
			It("should return InvalidArgument", func() {
				err := server.WatchList(&apiv1.WatchListRequest{Page: "p", ListName: ""}, &fakeWatchListStream{ctx: ctx})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "list_name"))
			})
		})
	})
})

var _ = Describe("ChecklistService handlers — public checklist response shape", func() {
	var (
		ctx      context.Context
		server   *v1.Server
		mutator  *checklistmutator.Mutator
		mock     *MockPageReaderMutator
		eggsUID  string
		listResp *apiv1.ListItemsResponse
		getResp  *apiv1.GetChecklistsResponse
		listErr  error
		getErr   error
	)

	BeforeEach(func() {
		ctx = context.Background()
		mock = &MockPageReaderMutator{Frontmatter: wikipage.FrontMatter{}}
		cl := &checklistSteadyClock{}
		ug := ulid.NewSequenceGenerator("01HXBBBBBBBBBBBBBBBBBBBBBB")
		mutator = checklistmutator.New(mock, cl, ug)
		server = mustNewServer(mock, nil, nil).WithChecklistMutator(mutator)

		firstItem, _, err := mutator.AddItem(ctx, "weekly_menu", "ingredients-on-hand", checklistmutator.AddItemArgs{Text: "milk"}, tailscale.Anonymous)
		Expect(err).NotTo(HaveOccurred())

		eggsItem, _, err := mutator.AddItem(ctx, "weekly_menu", "ingredients-on-hand", checklistmutator.AddItemArgs{Text: "eggs"}, tailscale.Anonymous)
		Expect(err).NotTo(HaveOccurred())
		eggsUID = eggsItem.GetUid()

		_, err = mutator.DeleteItem(ctx, "weekly_menu", "ingredients-on-hand", firstItem.GetUid(), nil, tailscale.Anonymous)
		Expect(err).NotTo(HaveOccurred())
	})

	JustBeforeEach(func() {
		listResp, listErr = server.ListItems(ctx, &apiv1.ListItemsRequest{Page: "weekly_menu", ListName: "ingredients-on-hand"})
		getResp, getErr = server.GetChecklists(ctx, &apiv1.GetChecklistsRequest{Page: "weekly_menu"})
	})

	Describe("ListItems", func() {
		It("should return no error", func() {
			Expect(listErr).NotTo(HaveOccurred())
		})

		It("should preserve live items", func() {
			Expect(listResp.GetChecklist().GetItems()).To(HaveLen(1))
			Expect(listResp.GetChecklist().GetItems()[0].GetText()).To(Equal("eggs"))
		})

		It("should preserve the sync token", func() {
			Expect(listResp.GetChecklist().GetSyncToken()).To(BeNumerically(">", 0))
		})

		It("should omit the internal event log", func() {
			Expect(listResp.GetChecklist().GetEvents()).To(BeEmpty())
		})

		It("should omit tombstones", func() {
			Expect(listResp.GetChecklist().GetTombstones()).To(BeEmpty())
		})

		It("should omit max_seq", func() {
			Expect(listResp.GetChecklist().GetMaxSeq()).To(BeZero())
		})

		When("a page size is requested", func() {
			var (
				firstPageResp  *apiv1.ListItemsResponse
				secondPageResp *apiv1.ListItemsResponse
				unpagedResp    *apiv1.Checklist
				firstPageErr   error
				secondPageErr  error
				unpagedErr     error
				addErr         error
			)

			BeforeEach(func() {
				_, _, addErr = mutator.AddItem(ctx, "weekly_menu", "ingredients-on-hand", checklistmutator.AddItemArgs{Text: "flour"}, tailscale.Anonymous)

				firstPageResp, firstPageErr = server.ListItems(ctx, &apiv1.ListItemsRequest{Page: "weekly_menu", ListName: "ingredients-on-hand", PageSize: 1})
				secondPageResp, secondPageErr = server.ListItems(ctx, &apiv1.ListItemsRequest{
					Page:      "weekly_menu",
					ListName:  "ingredients-on-hand",
					PageSize:  1,
					PageToken: firstPageResp.GetNextPageToken(),
				})
				unpagedResp, unpagedErr = mutator.ListItems(ctx, "weekly_menu", "ingredients-on-hand")
			})

			It("should add the second item", func() {
				Expect(addErr).NotTo(HaveOccurred())
			})

			It("should return the first page", func() {
				Expect(firstPageErr).NotTo(HaveOccurred())
				Expect(firstPageResp.GetChecklist().GetItems()).To(HaveLen(1))
			})

			It("should return a continuation token", func() {
				Expect(firstPageResp.GetNextPageToken()).To(Equal("1"))
			})

			It("should return the next page", func() {
				Expect(secondPageErr).NotTo(HaveOccurred())
				Expect(secondPageResp.GetChecklist().GetItems()).To(HaveLen(1))
				Expect(secondPageResp.GetChecklist().GetItems()[0].GetText()).To(Equal("flour"))
			})

			It("should not truncate the stored checklist", func() {
				Expect(unpagedErr).NotTo(HaveOccurred())
				Expect(unpagedResp.GetItems()).To(HaveLen(2))
			})
		})

		When("the page token is invalid", func() {
			var err error

			BeforeEach(func() {
				_, err = server.ListItems(ctx, &apiv1.ListItemsRequest{Page: "weekly_menu", ListName: "ingredients-on-hand", PageToken: "not-a-number"})
			})

			It("should return InvalidArgument", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page_token"))
			})
		})
	})

	Describe("GetChecklists", func() {
		It("should return no error", func() {
			Expect(getErr).NotTo(HaveOccurred())
		})

		It("should preserve the checklist", func() {
			Expect(getResp.GetChecklists()).To(HaveLen(1))
			Expect(getResp.GetChecklists()[0].GetName()).To(Equal("ingredients-on-hand"))
		})

		It("should preserve the sync token", func() {
			Expect(getResp.GetChecklists()[0].GetSyncToken()).To(BeNumerically(">", 0))
		})

		It("should omit the internal event log", func() {
			Expect(getResp.GetChecklists()[0].GetEvents()).To(BeEmpty())
		})

		It("should omit tombstones", func() {
			Expect(getResp.GetChecklists()[0].GetTombstones()).To(BeEmpty())
		})

		It("should omit max_seq", func() {
			Expect(getResp.GetChecklists()[0].GetMaxSeq()).To(BeZero())
		})
	})

	Describe("RenameChecklist", func() {
		When("the request is valid", func() {
			var (
				resp *apiv1.RenameChecklistResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.RenameChecklist(ctx, &apiv1.RenameChecklistRequest{
					Page:    "weekly_menu",
					OldName: "ingredients-on-hand",
					NewName: "ingredients",
				})
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return the renamed checklist", func() {
				Expect(resp.GetChecklist().GetName()).To(Equal("ingredients"))
			})

			It("should omit sync internals from the response", func() {
				Expect(resp.GetChecklist().GetEvents()).To(BeEmpty())
				Expect(resp.GetChecklist().GetTombstones()).To(BeEmpty())
				Expect(resp.GetChecklist().GetMaxSeq()).To(BeZero())
			})

			It("should remove the old frontmatter key", func() {
				wikiLists := checklistFrontmatterMap(mock.WrittenFrontmatter)
				Expect(wikiLists).NotTo(HaveKey("ingredients-on-hand"))
			})

			It("should write the new frontmatter key", func() {
				wikiLists := checklistFrontmatterMap(mock.WrittenFrontmatter)
				Expect(wikiLists).To(HaveKey("ingredients"))
			})
		})

		When("the new checklist already exists", func() {
			var err error

			BeforeEach(func() {
				_, addErr := server.AddItem(ctx, &apiv1.AddItemRequest{
					Page:     "weekly_menu",
					ListName: "ingredients",
					Text:     "existing item",
				})
				Expect(addErr).NotTo(HaveOccurred())

				_, err = server.RenameChecklist(ctx, &apiv1.RenameChecklistRequest{
					Page:    "weekly_menu",
					OldName: "ingredients-on-hand",
					NewName: "ingredients",
				})
			})

			It("should return AlreadyExists", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.AlreadyExists, "checklist already exists"))
			})
		})
	})

	Describe("mutation responses", func() {
		var (
			addResp     *apiv1.AddItemResponse
			updateResp  *apiv1.UpdateItemResponse
			toggleResp  *apiv1.ToggleItemResponse
			reorderResp *apiv1.ReorderItemResponse
			deleteResp  *apiv1.DeleteItemResponse
			err         error
			breadUID    string
		)

		BeforeEach(func() {
			addResp, err = server.AddItem(ctx, &apiv1.AddItemRequest{
				Page:     "weekly_menu",
				ListName: "ingredients-on-hand",
				Text:     "bread",
			})
			Expect(err).NotTo(HaveOccurred())
			breadUID = addResp.GetItem().GetUid()

			updatedText := "fresh eggs"
			updateResp, err = server.UpdateItem(ctx, &apiv1.UpdateItemRequest{
				Page:     "weekly_menu",
				ListName: "ingredients-on-hand",
				Uid:      eggsUID,
				Text:     &updatedText,
			})
			Expect(err).NotTo(HaveOccurred())

			toggleResp, err = server.ToggleItem(ctx, &apiv1.ToggleItemRequest{
				Page:     "weekly_menu",
				ListName: "ingredients-on-hand",
				Uid:      eggsUID,
			})
			Expect(err).NotTo(HaveOccurred())

			reorderResp, err = server.ReorderItem(ctx, &apiv1.ReorderItemRequest{
				Page:         "weekly_menu",
				ListName:     "ingredients-on-hand",
				Uid:          breadUID,
				NewSortOrder: 1,
			})
			Expect(err).NotTo(HaveOccurred())

			deleteResp, err = server.DeleteItem(ctx, &apiv1.DeleteItemRequest{
				Page:     "weekly_menu",
				ListName: "ingredients-on-hand",
				Uid:      breadUID,
			})
			Expect(err).NotTo(HaveOccurred())
		})

		It("should strip sync internals from AddItem", func() {
			expectPublicChecklist(addResp.GetChecklist())
		})

		It("should strip sync internals from UpdateItem", func() {
			expectPublicChecklist(updateResp.GetChecklist())
		})

		It("should strip sync internals from ToggleItem", func() {
			expectPublicChecklist(toggleResp.GetChecklist())
		})

		It("should strip sync internals from ReorderItem", func() {
			expectPublicChecklist(reorderResp.GetChecklist())
		})

		It("should strip sync internals from DeleteItem", func() {
			expectPublicChecklist(deleteResp.GetChecklist())
		})
	})

	Describe("DeleteItems", func() {
		When("page is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = server.DeleteItems(ctx, &apiv1.DeleteItemsRequest{Page: "", ListName: "ingredients-on-hand", Uids: []string{"u"}})
			})

			It("should return InvalidArgument", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "page is required"))
			})
		})

		When("multiple items are deleted in one RPC", func() {
			var (
				resp *apiv1.DeleteItemsResponse
				err  error
			)

			BeforeEach(func() {
				// Use distinct ULIDs so both added items have unique identifiers
				// (the outer BeforeEach uses a single-value sequence generator).
				bulkMutator := checklistmutator.New(mock, &checklistSteadyClock{}, ulid.NewSystemGenerator())
				bulkServer := mustNewServer(mock, nil, nil).WithChecklistMutator(bulkMutator)

				firstAdd, addErr := bulkServer.AddItem(ctx, &apiv1.AddItemRequest{
					Page:     "weekly_menu",
					ListName: "ingredients-on-hand",
					Text:     "milk",
				})
				Expect(addErr).NotTo(HaveOccurred())
				secondAdd, addErr := bulkServer.AddItem(ctx, &apiv1.AddItemRequest{
					Page:     "weekly_menu",
					ListName: "ingredients-on-hand",
					Text:     "bread",
				})
				Expect(addErr).NotTo(HaveOccurred())

				resp, err = bulkServer.DeleteItems(ctx, &apiv1.DeleteItemsRequest{
					Page:     "weekly_menu",
					ListName: "ingredients-on-hand",
					Uids:     []string{firstAdd.GetItem().GetUid(), secondAdd.GetItem().GetUid()},
				})
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should report two deleted items", func() {
				Expect(resp.GetDeletedCount()).To(Equal(int32(2)))
			})

			It("should strip sync internals from the returned checklist", func() {
				expectPublicChecklist(resp.GetChecklist())
			})
		})
	})
})

func expectPublicChecklist(checklist *apiv1.Checklist) {
	Expect(checklist.GetSyncToken()).To(BeNumerically(">", 0))
	Expect(checklist.GetEvents()).To(BeEmpty())
	Expect(checklist.GetTombstones()).To(BeEmpty())
	Expect(checklist.GetMaxSeq()).To(BeZero())
}

var _ = Describe("ChecklistService handlers — UpdateItem field persistence", func() {
	var (
		ctx     context.Context
		mock    *MockPageReaderMutator
		server  *v1.Server
		mutator *checklistmutator.Mutator
	)

	BeforeEach(func() {
		ctx = context.Background()
		mock = &MockPageReaderMutator{Frontmatter: wikipage.FrontMatter{}}
		cl := &checklistSteadyClock{}
		ug := ulid.NewSequenceGenerator("01HXCCCCCCCCCCCCCCCCCCCCCC")
		mutator = checklistmutator.New(mock, cl, ug)
		server = mustNewServer(mock, nil, nil).WithChecklistMutator(mutator)
	})

	Describe("UpdateItem", func() {
		When("a valid uid is supplied with updated text and description", func() {
			var (
				itemUID   string
				listItems *apiv1.ListItemsResponse
				listErr   error
			)

			BeforeEach(func() {
				addResp, addErr := server.AddItem(ctx, &apiv1.AddItemRequest{
					Page:     "persistence-page",
					ListName: "plist",
					Text:     "original text",
				})
				Expect(addErr).NotTo(HaveOccurred())
				itemUID = addResp.GetItem().GetUid()

				updatedText := "updated text"
				updatedDesc := "updated description"
				_, updateErr := server.UpdateItem(ctx, &apiv1.UpdateItemRequest{
					Page:        "persistence-page",
					ListName:    "plist",
					Uid:         itemUID,
					Text:        &updatedText,
					Description: &updatedDesc,
				})
				Expect(updateErr).NotTo(HaveOccurred())

				listItems, listErr = server.ListItems(ctx, &apiv1.ListItemsRequest{
					Page:     "persistence-page",
					ListName: "plist",
				})
			})

			It("should return no error from ListItems", func() {
				Expect(listErr).NotTo(HaveOccurred())
			})

			It("should persist the updated text (verified via ListItems, not the UpdateItem response)", func() {
				Expect(listItems.GetChecklist().GetItems()).To(HaveLen(1))
				Expect(listItems.GetChecklist().GetItems()[0].GetText()).To(Equal("updated text"))
			})

			It("should persist the updated description (verified via ListItems, not the UpdateItem response)", func() {
				Expect(listItems.GetChecklist().GetItems()).To(HaveLen(1))
				Expect(listItems.GetChecklist().GetItems()[0].GetDescription()).To(Equal("updated description"))
			})

			It("should update the correct item (uid matches)", func() {
				Expect(listItems.GetChecklist().GetItems()).To(HaveLen(1))
				Expect(listItems.GetChecklist().GetItems()[0].GetUid()).To(Equal(itemUID))
			})
		})

		// Acceptance test for #1489: a text-only update must not blank description.
		When("description is omitted from a text-only update request", func() {
			var (
				itemUID   string
				listItems *apiv1.ListItemsResponse
				listErr   error
			)

			BeforeEach(func() {
				auditTrail := "audit trail"
				addResp, addErr := server.AddItem(ctx, &apiv1.AddItemRequest{
					Page:        "audit-page",
					ListName:    "audit-list",
					Text:        "original text",
					Description: &auditTrail,
				})
				Expect(addErr).NotTo(HaveOccurred())
				itemUID = addResp.GetItem().GetUid()

				// Update only text — description field entirely absent from request.
				updatedText := "updated text"
				_, updateErr := server.UpdateItem(ctx, &apiv1.UpdateItemRequest{
					Page:     "audit-page",
					ListName: "audit-list",
					Uid:      itemUID,
					Text:     &updatedText,
					// Description intentionally omitted.
				})
				Expect(updateErr).NotTo(HaveOccurred())

				listItems, listErr = server.ListItems(ctx, &apiv1.ListItemsRequest{
					Page:     "audit-page",
					ListName: "audit-list",
				})
			})

			It("should return no error from ListItems", func() {
				Expect(listErr).NotTo(HaveOccurred())
			})

			It("should update the text", func() {
				Expect(listItems.GetChecklist().GetItems()).To(HaveLen(1))
				Expect(listItems.GetChecklist().GetItems()[0].GetText()).To(Equal("updated text"))
			})

			It("should preserve the description (not blank it)", func() {
				Expect(listItems.GetChecklist().GetItems()).To(HaveLen(1))
				Expect(listItems.GetChecklist().GetItems()[0].GetDescription()).To(Equal("audit trail"))
			})

			It("should update the correct item", func() {
				Expect(listItems.GetChecklist().GetItems()).To(HaveLen(1))
				Expect(listItems.GetChecklist().GetItems()[0].GetUid()).To(Equal(itemUID))
			})
		})

		When("uid is empty", func() {
			var (
				listItemsBefore *apiv1.ListItemsResponse
				updateErr       error
				listItemsAfter  *apiv1.ListItemsResponse
			)

			BeforeEach(func() {
				_, addErr := server.AddItem(ctx, &apiv1.AddItemRequest{
					Page:     "nowrite-page",
					ListName: "nlist",
					Text:     "sentinel",
				})
				Expect(addErr).NotTo(HaveOccurred())

				listItemsBefore, _ = server.ListItems(ctx, &apiv1.ListItemsRequest{
					Page:     "nowrite-page",
					ListName: "nlist",
				})

				updatedText := "should not be written"
				_, updateErr = server.UpdateItem(ctx, &apiv1.UpdateItemRequest{
					Page:     "nowrite-page",
					ListName: "nlist",
					Uid:      "",
					Text:     &updatedText,
				})

				listItemsAfter, _ = server.ListItems(ctx, &apiv1.ListItemsRequest{
					Page:     "nowrite-page",
					ListName: "nlist",
				})
			})

			It("should return InvalidArgument", func() {
				Expect(updateErr).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, "uid"))
			})

			It("should not mutate any item text", func() {
				Expect(listItemsAfter.GetChecklist().GetItems()[0].GetText()).To(
					Equal(listItemsBefore.GetChecklist().GetItems()[0].GetText()))
			})
		})
	})
})
