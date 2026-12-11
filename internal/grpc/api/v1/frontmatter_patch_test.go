//revive:disable:dot-imports
package v1_test

import (
	"context"
	"math"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/structpb"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/pelletier/go-toml/v2"
)

func float64Ptr(v float64) *float64 {
	return &v
}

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
			func(path, expectedSubstr string) {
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
			Entry("no operation set", &apiv1.PatchFrontmatterRequest{
				Page: "pantry_inventory",
				Path: "pantry.last_checked",
			}, "one of value, merge, append, remove, or increment"),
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
			Entry("append combined with value", &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.items",
				Value:  mustValue("x"),
				Append: mustValue("y"),
			}, "mutually exclusive"),
			Entry("remove combined with merge", &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.items",
				Remove: true,
				Merge:  mustStruct(map[string]any{"a": "b"}),
			}, "mutually exclusive"),
			Entry("min without increment", &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items[0].qty",
				Value: mustValue(1),
				Min:   float64Ptr(0),
			}, "min and max require increment"),
			Entry("max without increment", &apiv1.PatchFrontmatterRequest{
				Page:  "pantry_inventory",
				Path:  "pantry.items[0].qty",
				Value: mustValue(1),
				Max:   float64Ptr(10),
			}, "min and max require increment"),
			Entry("min greater than max", &apiv1.PatchFrontmatterRequest{
				Page:      "pantry_inventory",
				Path:      "pantry.items[0].qty",
				Increment: float64Ptr(1),
				Min:       float64Ptr(10),
				Max:       float64Ptr(2),
			}, "min cannot be greater than max"),
			Entry("NaN increment", &apiv1.PatchFrontmatterRequest{
				Page:      "pantry_inventory",
				Path:      "pantry.items[0].qty",
				Increment: float64Ptr(math.NaN()),
			}, "finite"),
			Entry("Inf max bound", &apiv1.PatchFrontmatterRequest{
				Page:      "pantry_inventory",
				Path:      "pantry.items[0].qty",
				Increment: float64Ptr(1),
				Max:       float64Ptr(math.Inf(1)),
			}, "finite"),
			Entry("NaN min bound", &apiv1.PatchFrontmatterRequest{
				Page:      "pantry_inventory",
				Path:      "pantry.items[0].qty",
				Increment: float64Ptr(1),
				Min:       float64Ptr(math.NaN()),
			}, "finite"),
			Entry("Inf min bound", &apiv1.PatchFrontmatterRequest{
				Page:      "pantry_inventory",
				Path:      "pantry.items[0].qty",
				Increment: float64Ptr(1),
				Min:       float64Ptr(math.Inf(-1)),
			}, "finite"),
			Entry("upsert without match selector", &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.last_checked",
				Value:  mustValue("2026-12-12"),
				Upsert: true,
			}, "upsert requires a match selector"),
			Entry("upsert combined with remove", &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.items",
				Match:  mustStruct(map[string]any{pantryFieldName: "Eggs"}),
				Remove: true,
				Upsert: true,
			}, "upsert cannot be combined with remove"),
			Entry("append on non-array target", &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.last_checked",
				Append: mustValue("x"),
			}, "array target"),
			Entry("increment on non-numeric target", &apiv1.PatchFrontmatterRequest{
				Page:      "pantry_inventory",
				Path:      "pantry.last_checked",
				Increment: float64Ptr(1),
			}, "numeric target"),
		)
	})

	When("appending an item to an existing array", func() {
		var (
			resp  *apiv1.PatchFrontmatterResponse
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page: "pantry_inventory",
				Path: "pantry.items",
				Append: mustValue(map[string]any{
					pantryFieldName:     "Sourdough Bread",
					pantryFieldCategory: "Bakery",
					pantryFieldStatus:   "in_stock",
					pantryFieldQty:      float64(1),
				}),
			})
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should succeed and increase the array length by 1", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(items).To(HaveLen(pantryItemCount + 1))
			Expect(items[pantryItemCount]).To(HaveKeyWithValue(pantryFieldName, "Sourdough Bread"))
		})
	})

	When("appending to a missing array path with missing intermediate maps", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "logs.restocks",
				Append: mustValue("2026-12-11"),
			})
		})

		It("should create intermediate maps and initialize a 1-element array", func() {
			Expect(err).NotTo(HaveOccurred())
			logs, ok := resp.GetFrontmatter().AsMap()["logs"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(logs["restocks"]).To(Equal([]any{"2026-12-11"}))
		})
	})

	When("removing an array element by match selector", func() {
		var (
			resp  *apiv1.PatchFrontmatterResponse
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.items",
				Match:  mustStruct(map[string]any{pantryFieldName: "Eggs"}),
				Remove: true,
			})
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should remove only the matching element", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(items).To(HaveLen(pantryItemCount - 1))
			for _, elem := range items {
				Expect(elem).NotTo(HaveKeyWithValue(pantryFieldName, "Eggs"))
			}
		})
	})

	When("removing multiple array elements with match_all=true", func() {
		var (
			resp  *apiv1.PatchFrontmatterResponse
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:     "pantry_inventory",
				Path:     "pantry.items",
				Match:    mustStruct(map[string]any{pantryFieldCategory: "Proteins"}),
				MatchAll: true,
				Remove:   true,
			})
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should remove every matching element", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(items).To(HaveLen(pantryItemCount - 2))
			for _, elem := range items {
				Expect(elem).NotTo(HaveKeyWithValue(pantryFieldCategory, "Proteins"))
			}
		})
	})

	When("removing an array element by numeric index", func() {
		var (
			resp  *apiv1.PatchFrontmatterResponse
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.items[0]",
				Remove: true,
			})
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should delete the element at index 0", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(items).To(HaveLen(pantryItemCount - 1))
			Expect(items[0]).To(HaveKeyWithValue(pantryFieldName, "Chicken Breast"))
		})
	})

	When("removing a map key", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.last_checked",
				Remove: true,
			})
		})

		It("should delete the key from the map", func() {
			Expect(err).NotTo(HaveOccurred())
			pantry, ok := resp.GetFrontmatter().AsMap()["pantry"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(pantry).NotTo(HaveKey("last_checked"))
		})
	})

	When("removing a missing key or unmatched element", func() {
		DescribeTable("returning NotFound without mutating",
			func(req *apiv1.PatchFrontmatterRequest, expectedSubstr string) {
				_, err := server.PatchFrontmatter(ctx, req)
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.NotFound, expectedSubstr))
				Expect(mock.WrittenIdentifier).To(Equal(wikipage.PageIdentifier("")))
			},
			Entry("missing leaf key", &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.nonexistent",
				Remove: true,
			}, "not found"),
			Entry("missing intermediate key", &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "missing_root.child",
				Remove: true,
			}, "not found"),
			Entry("unmatched array element", &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.items",
				Match:  mustStruct(map[string]any{pantryFieldName: "Ghost"}),
				Remove: true,
			}, "no matching element"),
		)
	})

	When("incrementing a numeric field with min and max clamps", func() {
		var (
			resp  *apiv1.PatchFrontmatterResponse
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page: "pantry_inventory",
				Patches: []*apiv1.FrontmatterPatch{
					{
						Path:      "pantry.items",
						Match:     mustStruct(map[string]any{pantryFieldName: "Olive Oil"}),
						Field:     pantryFieldQty,
						Increment: float64Ptr(-5),
						Min:       float64Ptr(0),
					},
					{
						Path:      "pantry.items",
						Match:     mustStruct(map[string]any{pantryFieldName: "Chicken Breast"}),
						Field:     pantryFieldQty,
						Increment: float64Ptr(10),
						Max:       float64Ptr(6),
					},
					{
						Path:      "pantry.check_count",
						Increment: float64Ptr(1),
					},
				},
			})
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should clamp at min, clamp at max, and initialize missing numeric keys from 0", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(items[0]).To(HaveKeyWithValue(pantryFieldQty, float64(0)))
			Expect(items[1]).To(HaveKeyWithValue(pantryFieldQty, float64(6)))
			pantry, ok := resp.GetFrontmatter().AsMap()["pantry"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(pantry).To(HaveKeyWithValue("check_count", float64(1)))
		})
	})

	When("upserting into an existing array where no element matches", func() {
		var (
			resp  *apiv1.PatchFrontmatterResponse
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.items",
				Match:  mustStruct(map[string]any{pantryFieldName: "Butter"}),
				Merge:  mustStruct(map[string]any{pantryFieldStatus: "in_stock", pantryFieldQty: float64(2)}),
				Upsert: true,
			})
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should append a new element combining match and merge fields", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(items).To(HaveLen(pantryItemCount + 1))
			Expect(items[pantryItemCount]).To(Equal(map[string]any{
				pantryFieldName:   "Butter",
				pantryFieldStatus: "in_stock",
				pantryFieldQty:    float64(2),
			}))
		})
	})

	When("upserting into an existing array where an element already matches", func() {
		var (
			resp  *apiv1.PatchFrontmatterResponse
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:   "pantry_inventory",
				Path:   "pantry.items",
				Match:  mustStruct(map[string]any{pantryFieldName: "Eggs"}),
				Merge:  mustStruct(map[string]any{pantryFieldStatus: "in_stock", pantryFieldQty: float64(12)}),
				Upsert: true,
			})
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should update the matched element in place without duplicating it", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(items).To(HaveLen(pantryItemCount))
			Expect(items[3]).To(HaveKeyWithValue(pantryFieldStatus, "in_stock"))
			Expect(items[3]).To(HaveKeyWithValue(pantryFieldQty, float64(12)))
		})
	})

	When("upserting with increment on a missing array path", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:      "pantry_inventory",
				Path:      "habits.daily",
				Match:     mustStruct(map[string]any{"date": "2026-12-11"}),
				Field:     "count",
				Increment: float64Ptr(1),
				Upsert:    true,
			})
		})

		It("should create the array and insert the seeded incremented element", func() {
			Expect(err).NotTo(HaveOccurred())
			habits, ok := resp.GetFrontmatter().AsMap()["habits"].(map[string]any)
			Expect(ok).To(BeTrue())
			daily, ok := habits["daily"].([]any)
			Expect(ok).To(BeTrue())
			Expect(daily).To(Equal([]any{
				map[string]any{"date": "2026-12-11", "count": float64(1)},
			}))
		})
	})

	When("using expected_version_hash for optimistic concurrency", func() {
		var initialHash string

		BeforeEach(func() {
			getResp, getErr := server.GetFrontmatter(ctx, &apiv1.GetFrontmatterRequest{Page: "pantry_inventory"})
			Expect(getErr).NotTo(HaveOccurred())
			initialHash = getResp.GetVersionHash()
		})

		It("should return a sha256 version_hash from GetFrontmatter", func() {
			Expect(initialHash).To(HavePrefix("sha256:"))
		})

		When("a matching expected_version_hash is supplied", func() {
			var (
				resp *apiv1.PatchFrontmatterResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
					Page:                "pantry_inventory",
					Path:                "pantry.last_checked",
					Value:               mustValue("2026-12-12"),
					ExpectedVersionHash: initialHash,
				})
			})

			It("should succeed and return a new version_hash", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.GetVersionHash()).To(HavePrefix("sha256:"))
				Expect(resp.GetVersionHash()).NotTo(Equal(initialHash))
			})
		})

		When("a stale expected_version_hash is supplied", func() {
			var err error

			BeforeEach(func() {
				_, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
					Page:                "pantry_inventory",
					Path:                "pantry.last_checked",
					Value:               mustValue("2026-12-12"),
					ExpectedVersionHash: "sha256:stale",
				})
			})

			It("should fail with Aborted and not persist changes", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.Aborted, "version mismatch"))
				Expect(mock.WrittenIdentifier).To(Equal(wikipage.PageIdentifier("")))
			})
		})

		When("only wiki.page_app_state changes between read and patch", func() {
			var err error

			BeforeEach(func() {
				mock.Frontmatter["wiki"] = map[string]any{
					"page_app_state": map[string]any{"filter": "Proteins"},
				}
				_, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
					Page:                "pantry_inventory",
					Path:                "pantry.last_checked",
					Value:               mustValue("2026-12-12"),
					ExpectedVersionHash: initialHash,
				})
			})

			It("should still accept the prior version_hash", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("a patch writes a null value and frontmatter round-trips through TOML", func() {
			var (
				returnedHash string
				secondErr    error
			)

			BeforeEach(func() {
				firstResp, firstErr := server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
					Page:  "pantry_inventory",
					Path:  "pantry.optional_note",
					Value: mustValue(nil),
				})
				Expect(firstErr).NotTo(HaveOccurred())
				returnedHash = firstResp.GetVersionHash()

				// Simulate TOML disk round-trip (which omits nil keys).
				encoded, encErr := toml.Marshal(mock.WrittenFrontmatter)
				Expect(encErr).NotTo(HaveOccurred())
				var reloaded map[string]any
				Expect(toml.Unmarshal(encoded, &reloaded)).To(Succeed())
				mock.Frontmatter = reloaded

				_, secondErr = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
					Page:                "pantry_inventory",
					Path:                "pantry.last_checked",
					Value:               mustValue("2026-12-13"),
					ExpectedVersionHash: returnedHash,
				})
			})

			It("should keep PatchFrontmatter version_hash consistent with TOML-persisted frontmatter", func() {
				Expect(secondErr).NotTo(HaveOccurred())
			})
		})
	})

	When("removing with match_all=false when multiple elements match", func() {
		var (
			items []any
			err   error
		)

		BeforeEach(func() {
			resp, patchErr := server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page:     "pantry_inventory",
				Path:     "pantry.items",
				Match:    mustStruct(map[string]any{pantryFieldCategory: "Proteins"}),
				MatchAll: false,
				Remove:   true,
			})
			err = patchErr
			if resp != nil {
				items = pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			}
		})

		It("should remove only the first matching element", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(items).To(HaveLen(pantryItemCount - 1))
			Expect(items[1]).NotTo(HaveKeyWithValue(pantryFieldName, "Chicken Breast"))
			Expect(items[2]).To(HaveKeyWithValue(pantryFieldName, "Eggs"))
		})
	})

	When("incrementing at exact min/max boundaries and with increment=0", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page: "pantry_inventory",
				Patches: []*apiv1.FrontmatterPatch{
					{
						Path:      "pantry.items[0].qty",
						Increment: float64Ptr(0),
						Min:       float64Ptr(2),
						Max:       float64Ptr(2),
					},
					{
						Path:      "pantry.items[1].qty",
						Increment: float64Ptr(0),
						Min:       float64Ptr(5),
						Max:       float64Ptr(5),
					},
				},
			})
		})

		It("should allow min == max and clamp cleanly with increment=0", func() {
			Expect(err).NotTo(HaveOccurred())
			items := pantryItemsFromMap(resp.GetFrontmatter().AsMap())
			Expect(items[0]).To(HaveKeyWithValue(pantryFieldQty, float64(2)))
			Expect(items[1]).To(HaveKeyWithValue(pantryFieldQty, float64(5)))
		})
	})

	When("upserting with inline selectors across numeric, boolean, letter, non-finite, and quoted values", func() {
		var (
			resp *apiv1.PatchFrontmatterResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = server.PatchFrontmatter(ctx, &apiv1.PatchFrontmatterRequest{
				Page: "pantry_inventory",
				Patches: []*apiv1.FrontmatterPatch{
					{Path: "records[id=1].count", Increment: float64Ptr(1), Upsert: true},
					{Path: "records[id=0].count", Increment: float64Ptr(1), Upsert: true},
					{Path: "records[grade=F].count", Increment: float64Ptr(1), Upsert: true},
					{Path: "records[active=true].count", Increment: float64Ptr(1), Upsert: true},
					{Path: "records[code=NaN].count", Increment: float64Ptr(1), Upsert: true},
					{Path: `records[label="1"].count`, Increment: float64Ptr(1), Upsert: true},
					{
						Path:   "records",
						Match:  mustStruct(map[string]any{"id": "custom"}),
						Value:  mustValue(map[string]any{"id": "custom", "direct": true}),
						Upsert: true,
					},
				},
			})
		})

		It("should seed exact types without converting 1/0/F into booleans or accepting NaN as float", func() {
			Expect(err).NotTo(HaveOccurred())
			records, ok := resp.GetFrontmatter().AsMap()["records"].([]any)
			Expect(ok).To(BeTrue())
			Expect(records).To(Equal([]any{
				map[string]any{"id": float64(1), "count": float64(1)},
				map[string]any{"id": float64(0), "count": float64(1)},
				map[string]any{"grade": "F", "count": float64(1)},
				map[string]any{"active": true, "count": float64(1)},
				map[string]any{"code": "NaN", "count": float64(1)},
				map[string]any{"label": "1", "count": float64(1)},
				map[string]any{"id": "custom", "direct": true},
			}))
		})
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
