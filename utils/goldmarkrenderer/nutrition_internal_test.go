//revive:disable:dot-imports
package goldmarkrenderer

import (
	"math/big"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// parseLabel parses fence content for the given variant into label data.
func parseLabel(variant NutritionVariant, content string) *NutritionLabelData {
	label := &NutritionLabelData{
		Variant:  variant,
		Rows:     map[string]*NutritionRowData{},
		Vitamins: map[string]*NutritionRowData{},
	}
	parseNutritionContent(content, label)
	return label
}

const tempehTable = `| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Servings per container | 2.7 |
| Calories | 150 |
| Total Fat | 6 g |
| Saturated Fat | 1 g |
| Trans Fat | 0 g |
| Cholesterol | 0 mg |
| Sodium | 15 mg |
| Total Carbohydrate | 8 g |
| Dietary Fiber | 5 g |
| Total Sugars | 1 g |
| Protein | 18 g |
| Vitamin D | 0 mcg |
| Calcium | 60 mg |
| Iron | 2.7 mg |
| Potassium | 420 mg |

*Panel read 2026-11-29*
`

var _ = Describe("Nutrition fence parsing", func() {
	var label *NutritionLabelData

	When("parsing a complete verified table", func() {
		BeforeEach(func() {
			label = parseLabel(NutritionVerified, tempehTable)
		})

		It("produces no diagnostics and is not fatal", func() {
			Expect(label.Diagnostics).To(BeEmpty())
			Expect(label.Fatal).To(BeFalse())
		})

		It("captures serving size, servings and calories", func() {
			Expect(label.ServingSize).To(Equal("3 oz (84 g)"))
			Expect(label.ServingsPerContainer).To(Equal("2.7"))
			Expect(label.Calories).To(Equal(big.NewRat(150, 1)))
		})

		It("captures the citation verbatim", func() {
			Expect(label.Citation).To(Equal("Panel read 2026-11-29"))
		})

		It("parses nutrient amounts in canonical units", func() {
			Expect(label.Rows["sodium"].Amount).To(Equal(big.NewRat(15, 1)))
			Expect(label.Rows["sodium"].Unit).To(Equal("mg"))
			Expect(label.Rows["total_fat"].Amount).To(Equal(big.NewRat(6, 1)))
			Expect(label.Vitamins["iron"].Amount).To(Equal(big.NewRat(27, 10)))
		})

		It("distinguishes an authored 0 from a missing row", func() {
			Expect(label.Rows["cholesterol"].Amount).NotTo(BeNil())
			Expect(label.Rows["cholesterol"].Amount.Sign()).To(Equal(0))
			Expect(label.Rows).NotTo(HaveKey("added_sugars"))
		})
	})

	When("converting units", func() {
		It("converts grams to milligrams losslessly", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Calories | 150 |
| Sodium | 0.015 g |
`)
			Expect(label.Diagnostics).To(BeEmpty())
			Expect(label.Rows["sodium"].Amount).To(Equal(big.NewRat(15, 1)))
			Expect(label.Rows["sodium"].Unit).To(Equal("mg"))
		})

		It("converts milligrams to grams losslessly", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Calories | 150 |
| Total Fat | 6000 mg |
`)
			Expect(label.Rows["total_fat"].Amount).To(Equal(big.NewRat(6, 1)))
		})

		It("diagnoses a unit that cannot be converted", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Calories | 150 |
| Total Fat | 3 fl oz |
`)
			Expect(label.Diagnostics).To(ContainElement(ContainSubstring("cannot be converted")))
			Expect(label.Rows["total_fat"].Amount).To(BeNil())
		})

		It("uses the canonical unit when the cell omits one", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Calories | 150 |
| Sodium | 1,020 |
`)
			Expect(label.Rows["sodium"].Amount).To(Equal(big.NewRat(1020, 1)))
			Expect(label.Rows["sodium"].Unit).To(Equal("mg"))
		})
	})

	When("a row is unknown or misspelled", func() {
		It("renders a diagnostic naming the row instead of dropping it", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Calories | 150 |
| Protien | 18 g |
`)
			Expect(label.Diagnostics).To(ContainElement(`NutritionLabel: unknown row "Protien"`))
			Expect(label.Fatal).To(BeFalse())
		})
	})

	When("an amount is non-numeric", func() {
		It("renders a diagnostic and leaves the amount blank", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Calories | 150 |
| Sodium | lots |
`)
			Expect(label.Diagnostics).To(ContainElement(ContainSubstring("non-numeric amount")))
			Expect(label.Rows["sodium"].Amount).To(BeNil())
		})
	})

	When("required rows are missing", func() {
		It("is fatal without Serving size", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Calories | 150 |
`)
			Expect(label.Fatal).To(BeTrue())
			Expect(label.Diagnostics).To(ContainElement(ContainSubstring("Serving size")))
		})

		It("is fatal without Calories", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
`)
			Expect(label.Fatal).To(BeTrue())
			Expect(label.Diagnostics).To(ContainElement(ContainSubstring("Calories")))
		})

		It("is fatal for packaged without Servings per container", func() {
			label = parseLabel(NutritionPackaged, `| Nutrient | Amount |
| --- | --- |
| Serving size | 1 bottle (7 fl oz) |
| Calories | 140 |
`)
			Expect(label.Fatal).To(BeTrue())
			Expect(label.Diagnostics).To(ContainElement(ContainSubstring("Servings per container")))
		})

		It("is not fatal for verified without Servings per container", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Serving size | 1 bottle (7 fl oz) |
| Calories | 140 |
`)
			Expect(label.Fatal).To(BeFalse())
		})
	})

	When("an authored % DV column is present", func() {
		It("keeps the authored value for rendering", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount | % DV |
| --- | --- | --- |
| Serving size | 3 oz (84 g) | |
| Calories | 150 | |
| Sodium | 15 mg | 1% |
`)
			Expect(label.Diagnostics).To(BeEmpty())
			Expect(label.Rows["sodium"].AuthoredDV).To(Equal("1%"))
		})
	})

	When("the Added Sugars row uses the FDA nested label form", func() {
		It("takes the amount from the label text", func() {
			label = parseLabel(NutritionVerified, `| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Calories | 150 |
| Includes 12 g Added Sugars | |
`)
			Expect(label.Rows["added_sugars"].Amount).To(Equal(big.NewRat(12, 1)))
		})
	})
})

var _ = Describe("Nutrition % DV computation", func() {
	row := func(key, amount string) *NutritionRowData {
		rat, ok := parseDecimal(amount)
		Expect(ok).To(BeTrue())
		return &NutritionRowData{Key: key, Amount: rat, Unit: nutritionSpecByKey[key].unit}
	}

	It("computes FDA 2020 percentages", func() {
		Expect(computeDVPercent(row("total_fat", "6")).String()).To(Equal("8"))
		Expect(computeDVPercent(row("sodium", "15")).String()).To(Equal("1"))
		Expect(computeDVPercent(row("potassium", "420")).String()).To(Equal("9"))
	})

	It("rounds halves up at the 0.5 boundary", func() {
		// 1.25 g protein against the 50 g reference is exactly 2.5%.
		Expect(computeDVPercent(row("protein", "1.25")).String()).To(Equal("3"))
	})

	It("renders an authored 0 as 0%", func() {
		Expect(computeDVPercent(row("cholesterol", "0")).String()).To(Equal("0"))
	})

	It("has no DV for Total Sugars or Trans Fat", func() {
		Expect(computeDVPercent(row("total_sugars", "1"))).To(BeNil())
		Expect(computeDVPercent(row("trans_fat", "0"))).To(BeNil())
	})

	It("has no DV when the amount is missing", func() {
		Expect(computeDVPercent(&NutritionRowData{Key: "sodium"})).To(BeNil())
	})
})
