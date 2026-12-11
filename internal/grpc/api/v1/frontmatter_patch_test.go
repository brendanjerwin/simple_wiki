//revive:disable:dot-imports
package v1_test

import (
	"context"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/structpb"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

func mustValue(raw any) *structpb.Value {
	val, err := structpb.NewValue(raw)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return val
}

const (
	pantryFieldName     = "name"
	pantryFieldCategory = "category"
	pantryFieldStatus   = "status"
	pantryFieldQty      = "qty"
	pantryItemCount     = 4
	chickenQty          = 4
)

func pantryFrontmatter() wikipage.FrontMatter {
	return wikipage.FrontMatter{
		"identifier": "pantry_inventory",
		"title":      "Pantry Inventory",
		"pantry": map[string]any{
			"last_checked": "2026-12-01",
			"items": []any{
				map[string]any{pantryFieldName: "Olive Oil", pantryFieldCategory: "Oils", pantryFieldStatus: "in_stock", pantryFieldQty: int64(2)},
				map[string]any{pantryFieldName: "Chicken Breast", pantryFieldCategory: "Proteins", pantryFieldStatus: "in_stock", pantryFieldQty: int64(chickenQty)},
				map[string]any{pantryFieldName: "Ben & Jerry's [Pint]", pantryFieldCategory: "Frozen", pantryFieldStatus: "in_stock", pantryFieldQty: int64(1)},
				map[string]any{pantryFieldName: "Eggs", pantryFieldCategory: "Proteins", pantryFieldStatus: "low", pantryFieldQty: int64(1)},
			},
		},
	}
}

func pantryItemsFromMap(fm map[string]any) []any {
	pantry, ok := fm["pantry"].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue())
	items, ok := pantry["items"].([]any)
	ExpectWithOffset(1, ok).To(BeTrue())
	return items
}

var _ = Describe("PatchFrontmatter", func() {
	var (
		ctx    context.Context
		mock   *MockPageReaderMutator
		server *v1.Server
	)

	BeforeEach(func() {
		ctx = context.Background()
		mock = &MockPageReaderMutator{
			Frontmatter: pantryFrontmatter(),
			Markdown:    wikipage.Markdown("# Pantry\n"),
		}
		server = mustNewServer(mock, nil, nil)
	})

	When("patching a matched array element using inline [field=value] selector and value", func() {
		var (
			resp  *apiv1.PatchFrontmatterResponse
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items[name=Olive Oil].status",
				Value: mustValue("out"),
			})
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should succeed", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should update only the matching item's status", func() {
			Expect(items).To(HaveLen(pantryItemCount))
			Expect(items[0]).To(HaveKeyWithValue(pantryFieldStatus, "out"))
			Expect(items[0]).To(HaveKeyWithValue(pantryFieldCategory, "Oils"))
			Expect(items[1]).To(HaveKeyWithValue(pantryFieldStatus, "in_stock"))
		})

		It("should filter identifier out of the response", func() {
			Expect(resp.GetFrontmatter().AsMap()).NotTo(HaveKey("identifier"))
		})

		It("should preserve identifier in persisted frontmatter", func() {
			Expect(mock.WrittenFrontmatter).To(HaveKeyWithValue("identifier", "pantry_inventory"))
		})
	})

	When("patching a matched array element using structured match and merge", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items",
				Match: mustStruct(map[string]any{pantryFieldName: "Ben & Jerry's [Pint]"}),
				Merge: mustStruct(map[string]any{pantryFieldStatus: "out", pantryFieldQty: float64(0)}),
			})
		})

		It("should succeed even when item name contains brackets and punctuation", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should merge all specified fields into the matched element", func() {
			items := pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			Expect(items[2]).To(HaveKeyWithValue(pantryFieldStatus, "out"))
			Expect(items[2]).To(HaveKeyWithValue(pantryFieldQty, float64(0)))
			Expect(items[2]).To(HaveKeyWithValue(pantryFieldCategory, "Frozen"))
		})
	})

	When("patching a matched array element using structured match, field, and value", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items",
				Match: mustStruct(map[string]any{pantryFieldName: "Chicken Breast"}),
				Field: pantryFieldStatus,
				Value: mustValue("low"),
			})
		})

		It("should succeed", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should set the targeted field on the matched element", func() {
			items := pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			Expect(items[1]).To(HaveKeyWithValue(pantryFieldStatus, "low"))
		})
	})

	When("matching an integer TOML field with a protobuf number", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items",
				Match: mustStruct(map[string]any{pantryFieldQty: float64(chickenQty)}),
				Merge: mustStruct(map[string]any{pantryFieldStatus: "restocked"}),
			})
		})

		It("should match int64 against float64 cleanly", func() {
			Expect(err).NotTo(HaveOccurred())
			items := pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			Expect(items[1]).To(HaveKeyWithValue(pantryFieldStatus, "restocked"))
		})
	})

	When("patching with match_all=true across multiple matching elements", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:     "pantry_inventory",
				Path:     "pantry.items",
				Match:    mustStruct(map[string]any{pantryFieldCategory: "Proteins"}),
				Merge:    mustStruct(map[string]any{pantryFieldStatus: "out"}),
				MatchAll: true,
			})
		})

		It("should update every matching element", func() {
			Expect(err).NotTo(HaveOccurred())
			items := pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			Expect(items[0]).To(HaveKeyWithValue(pantryFieldStatus, "in_stock"))
			Expect(items[1]).To(HaveKeyWithValue(pantryFieldStatus, "out"))
			Expect(items[2]).To(HaveKeyWithValue(pantryFieldStatus, "in_stock"))
			Expect(items[3]).To(HaveKeyWithValue(pantryFieldStatus, "out"))
		})
	})

	When("patching with numeric array index", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items[1].status",
				Value: mustValue("out"),
			})
		})

		It("should update the element at that index", func() {
			Expect(err).NotTo(HaveOccurred())
			items := pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			Expect(items[1]).To(HaveKeyWithValue(pantryFieldStatus, "out"))
		})
	})

	When("patching a numeric array index out of bounds", func() {
		var err error

		BeforeEach(func() {
			_, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items[99].status",
				Value: mustValue("out"),
			})
		})

		It("should return OutOfRange", func() {
			Expect(err).To(HaveGrpcStatusWithSubstr(codes.OutOfRange, "out of range"))
		})
	})

	When("patching a nested scalar path and creating missing intermediate maps", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.audit.last_user",
				Value: mustValue("brendan"),
			})
		})

		It("should create the intermediate map and set the scalar value", func() {
			Expect(err).NotTo(HaveOccurred())
			pantry, ok := resp.GetFrontmatter().AsMap()["pantry"].(map[string]any)
			Expect(ok).To(BeTrue())
			audit, ok := pantry["audit"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(audit).To(HaveKeyWithValue("last_user", "brendan"))
		})
	})

	When("applying multiple patches atomically via patches list", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page: "pantry_inventory",
				Patches: []*apiv1.FrontmatterPatch{
					{
						Path:  "pantry.items",
						Match: mustStruct(map[string]any{pantryFieldName: "Olive Oil"}),
						Merge: mustStruct(map[string]any{pantryFieldStatus: "out"}),
					},
					{
						Path:  "pantry.last_checked",
						Value: mustValue("2026-12-11"),
					},
				},
			})
		})

		It("should apply all patches in order", func() {
			Expect(err).NotTo(HaveOccurred())
			fm := resp.GetFrontmatter().AsMap()
			items := pantryItemsFromMap(fm)
			Expect(items[0]).To(HaveKeyWithValue(pantryFieldStatus, "out"))
			pantry, ok := fm["pantry"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(pantry).To(HaveKeyWithValue("last_checked", "2026-12-11"))
		})
	})

	When("the second patch in a batch fails", func() {
		var err error

		BeforeEach(func() {
			_, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page: "pantry_inventory",
				Patches: []*apiv1.FrontmatterPatch{
					{
						Path:  "pantry.items",
						Match: mustStruct(map[string]any{pantryFieldName: "Olive Oil"}),
						Merge: mustStruct(map[string]any{pantryFieldStatus: "out"}),
					},
					{
						Path:  "pantry.items",
						Match: mustStruct(map[string]any{pantryFieldName: "Nonexistent Item"}),
						Merge: mustStruct(map[string]any{pantryFieldStatus: "out"}),
					},
				},
			})
		})

		It("should return NotFound", func() {
			Expect(err).To(HaveGrpcStatusWithSubstr(codes.NotFound, "no matching element"))
		})

		It("should not persist partial mutations from the first patch", func() {
			Expect(mock.WrittenIdentifier).To(Equal(wikipage.PageIdentifier("")))
			items := pantryItemsFromMap(mock.Frontmatter)
			Expect(items[0]).To(HaveKeyWithValue(pantryFieldStatus, "in_stock"))
		})
	})

	When("targeting a reserved top-level namespace", func() {
		DescribeTable("rejecting reserved namespaces",
			func(path string, expectedSubstr string) {
				_, err := server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
					Page:  "pantry_inventory",
					Path:  path,
					Value: mustValue("bad"),
				})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, expectedSubstr))
				Expect(mock.WrittenIdentifier).To(Equal(wikipage.PageIdentifier("")))
			},
			Entry("wiki namespace", "wiki.page_app.version", "wiki"),
			Entry("agent namespace", "agent.schedules[0].enabled", "agent"),
			Entry("maps namespace", "maps.yard.title", "maps"),
			Entry("surveys namespace", "surveys.poll.title", "surveys"),
			Entry("identifier key", "identifier", "identifier"),
		)
	})

	When("the page does not exist", func() {
		var err error

		BeforeEach(func() {
			mock.Err = os.ErrNotExist
			_, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "missing_page",
				Path:  "pantry.last_checked",
				Value: mustValue("2026-12-11"),
			})
		})

		It("should return NotFound", func() {
			Expect(err).To(HaveGrpcStatusWithSubstr(codes.NotFound, "page not found"))
		})
	})

	When("the request is malformed", func() {
		DescribeTable("returning InvalidArgument",
			func(req *apiv1.PatchFrontmatterRequest, expectedSubstr string) {
				_, err := server.PatchFrontmatter(ctx, req)
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, expectedSubstr))
			},
			Entry("empty page", &apiv1.PatchFrontmatterRequest{Path: "a", Value: mustValue("x")}, "page"),
			Entry("empty path and no patches", &apiv1.PatchFrontmatterRequest{Page: "pantry_inventory"}, "patch"),
			Entry("both value and merge set", &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry",
				Value: mustValue("x"),
				Merge: mustStruct(map[string]any{"a": "b"}),
			}, "mutually exclusive"),
			Entry("neither value nor merge set", &apiv1.PatchFrontmatterRequest{
				Page: "pantry_inventory",
				Path: "pantry.last_checked",
			}, "value or merge"),
			Entry("both shorthand path and patches list", &apiv1.PatchFrontmatterRequest{
				Page:    "pantry_inventory",
				Path:    "pantry.last_checked",
				Value:   mustValue("x"),
				Patches: []*apiv1.FrontmatterPatch{{Path: "title", Value: mustValue("y")}},
			}, "cannot combine"),
			Entry("malformed unclosed bracket", &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items[name=Olive Oil.status",
				Value: mustValue("out"),
			}, "unclosed"),
			Entry("field set without match", &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items",
				Field: pantryFieldStatus,
				Value: mustValue("out"),
			}, "field requires match"),
			Entry("merge on scalar target", &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.last_checked",
				Merge: mustStruct(map[string]any{"a": "b"}),
			}, "map"),
			Entry("stray closing bracket in key", &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items].status",
				Value: mustValue("out"),
			}, "unexpected ']'"),
			Entry("mismatched quote in selector", &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items[name=\"Olive Oil'].status",
				Value: mustValue("out"),
			}, "unclosed"),
			Entry("trailing characters after quoted selector", &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items[name=\"Olive Oil\"extra].status",
				Value: mustValue("out"),
			}, "mismatched"),
		)
	})

	When("patching with whitespace around quoted selector value", func() {
		var (
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, patchErr := server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  `pantry.items[name = "Olive Oil" ].status`,
				Value: mustValue("out"),
			})
			err = patchErr
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should succeed", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should update the matched item", func() {
			Expect(items[0]).To(HaveKeyWithValue(pantryFieldStatus, "out"))
		})
	})
})
