//revive:disable:dot-imports
package goldmarkrenderer_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/utils/goldmarkrenderer"
)

var _ = Describe("Nutrition label rendering", func() {
	var renderer *goldmarkrenderer.GoldmarkRenderer

	BeforeEach(func() {
		renderer = &goldmarkrenderer.GoldmarkRenderer{}
	})

	render := func(source string) string {
		out, err := renderer.Render([]byte(source))
		Expect(err).NotTo(HaveOccurred())
		return string(out)
	}

	const verifiedFence = "```nutrition-verified\n" +
		"| Nutrient | Amount |\n" +
		"| --- | --- |\n" +
		"| Serving size | 3 oz (84 g) |\n" +
		"| Servings per container | 2.7 |\n" +
		"| Calories | 150 |\n" +
		"| Total Fat | 6 g |\n" +
		"| Cholesterol | 0 mg |\n" +
		"| Sodium | 15 mg |\n" +
		"| Protein | 18 g |\n" +
		"| Calcium | 60 mg |\n" +
		"\n" +
		"*Panel read 2026-11-29*\n" +
		"```\n"

	When("rendering a nutrition-verified fence", func() {
		var output string

		BeforeEach(func() {
			output = render(verifiedFence)
		})

		It("renders a Nutrition Facts panel that survives sanitization", func() {
			Expect(output).To(ContainSubstring(`<div class="nutrition-label nutrition-label-verified">`))
			Expect(output).To(ContainSubstring("Nutrition Facts"))
			Expect(output).To(ContainSubstring("% Daily Value*"))
		})

		It("renders serving lines and the calories value", func() {
			Expect(output).To(ContainSubstring("About 2.7 servings per container"))
			Expect(output).To(ContainSubstring("3 oz (84 g)"))
			Expect(output).To(ContainSubstring(`<td class="nutrition-label-calories-value">150</td>`))
		})

		It("renders the verified badge derived from the info string", func() {
			Expect(output).To(ContainSubstring("VERIFIED — READ FROM PANEL"))
		})

		It("renders the citation verbatim below the badge", func() {
			Expect(output).To(ContainSubstring("<em>Panel read 2026-11-29</em>"))
		})

		It("computes % DV from FDA 2020 references", func() {
			// Sodium 15 mg / 2300 mg -> 1%; Total Fat 6 g / 78 g -> 8%.
			Expect(output).To(ContainSubstring("15 mg"))
			Expect(output).To(ContainSubstring(">1%</td>"))
			Expect(output).To(ContainSubstring(">8%</td>"))
		})

		It("renders an authored 0 as 0 and 0%", func() {
			Expect(output).To(ContainSubstring("0 mg"))
			Expect(output).To(ContainSubstring(">0%</td>"))
		})

		It("renders blank cells for nutrients with no data", func() {
			// Dietary Fiber was not authored: its DV cell is blank,
			// unlike the authored Cholesterol 0 above.
			Expect(output).To(ContainSubstring("Dietary Fiber"))
			Expect(output).To(ContainSubstring(`<td class="nutrition-label-dv"></td>`))
		})

		It("renders the footnote", func() {
			Expect(output).To(ContainSubstring("2,000 calories a day is used for general nutrition advice"))
		})
	})

	When("rendering a nutrition-estimated fence without vitamins", func() {
		var output string

		BeforeEach(func() {
			output = render("```nutrition-estimated\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 4 oz (112 g) |\n" +
				"| Calories | 240 |\n" +
				"| Protein | 21 g |\n" +
				"\n" +
				"*USDA FoodData Central; no panel photographed*\n" +
				"```\n")
		})

		It("renders the estimated badge", func() {
			Expect(output).To(ContainSubstring("ESTIMATED — NOT A READ PANEL"))
		})

		It("renders the not-a-significant-source line", func() {
			Expect(output).To(ContainSubstring(
				"Not a significant source of vitamin D, calcium, iron, and potassium."))
		})

		It("renders the citation without changing the badge", func() {
			Expect(output).To(ContainSubstring("<em>USDA FoodData Central; no panel photographed</em>"))
			Expect(output).NotTo(ContainSubstring("READ FROM PANEL"))
		})
	})

	When("rendering a nutrition-packaged fence", func() {
		It("renders the per-container badge and labelling", func() {
			output := render("```nutrition-packaged\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 1 bottle (7 fl oz) |\n" +
				"| Servings per container | 1 |\n" +
				"| Calories | 140 |\n" +
				"| Protein | 23 g |\n" +
				"```\n")
			Expect(output).To(ContainSubstring("VERIFIED — PER-CONTAINER VALUES"))
			Expect(output).To(ContainSubstring("Per-container values"))
			Expect(output).To(ContainSubstring("1 serving per container"))
		})

		It("diagnoses a packaged fence without Servings per container", func() {
			output := render("```nutrition-packaged\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 1 bottle (7 fl oz) |\n" +
				"| Calories | 140 |\n" +
				"```\n")
			Expect(output).To(ContainSubstring("nutrition-label-diagnostic"))
			Expect(output).To(ContainSubstring("Servings per container"))
			Expect(output).NotTo(ContainSubstring("Nutrition Facts"))
		})
	})

	When("rendering a bare nutrition fence", func() {
		It("renders a diagnostic naming the three valid forms, not a panel or code block", func() {
			output := render("```nutrition\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 3 oz (84 g) |\n" +
				"| Calories | 150 |\n" +
				"```\n")
			Expect(output).To(ContainSubstring("nutrition-label-diagnostic"))
			Expect(output).To(ContainSubstring(
				"use nutrition-verified, nutrition-estimated, or nutrition-packaged"))
			Expect(output).NotTo(ContainSubstring("Nutrition Facts"))
			Expect(output).NotTo(ContainSubstring("<code"))
		})
	})

	When("a fence is missing a required row", func() {
		It("renders a diagnostic, not a half-panel", func() {
			output := render("```nutrition-verified\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 3 oz (84 g) |\n" +
				"| Protein | 18 g |\n" +
				"```\n")
			Expect(output).To(ContainSubstring("nutrition-label-diagnostic"))
			Expect(output).To(ContainSubstring("Calories"))
			Expect(output).NotTo(ContainSubstring("Nutrition Facts"))
		})
	})

	When("a fence contains an unknown row", func() {
		It("renders the panel with a visible diagnostic naming the row", func() {
			output := render("```nutrition-verified\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 3 oz (84 g) |\n" +
				"| Calories | 150 |\n" +
				"| Protien | 18 g |\n" +
				"```\n")
			Expect(output).To(ContainSubstring("Nutrition Facts"))
			Expect(output).To(ContainSubstring("NutritionLabel: unknown row"))
			Expect(output).To(ContainSubstring("Protien"))
		})
	})

	When("fence content contains raw HTML", func() {
		It("escapes it instead of passing it through", func() {
			output := render("```nutrition-verified\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | <script>alert(1)</script> |\n" +
				"| Calories | 150 |\n" +
				"```\n")
			Expect(output).NotTo(ContainSubstring("<script>"))
			Expect(output).To(ContainSubstring("&lt;script&gt;"))
		})
	})

	When("rendering a fence with a bold title line", func() {
		var output string

		BeforeEach(func() {
			output = render("```nutrition-verified\n" +
				"**Lightlife Original Tempeh**\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 3 oz (84 g) |\n" +
				"| Calories | 150 |\n" +
				"| Protein | 18 g |\n" +
				"```\n")
		})

		It("wraps the unit so consecutive units can flow side by side", func() {
			Expect(output).To(ContainSubstring(`<div class="nutrition-label-unit">`))
		})

		It("renders the title as the unit's name above the panel", func() {
			Expect(output).To(ContainSubstring(
				`<div class="nutrition-label-product">Lightlife Original Tempeh</div>`))
		})

		It("keeps the badge derived from the info string", func() {
			Expect(output).To(ContainSubstring("VERIFIED — READ FROM PANEL"))
		})
	})

	When("a fence has no title line", func() {
		It("renders no name element but still wraps the unit", func() {
			output := render(verifiedFence)
			Expect(output).To(ContainSubstring(`<div class="nutrition-label-unit">`))
			Expect(output).NotTo(ContainSubstring("nutrition-label-product"))
		})
	})

	When("a bold line appears after the table", func() {
		It("diagnoses it instead of reading it as a title or citation", func() {
			output := render("```nutrition-verified\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 3 oz (84 g) |\n" +
				"| Calories | 150 |\n" +
				"**Not a title**\n" +
				"```\n")
			Expect(output).To(ContainSubstring("NutritionLabel: unrecognized content"))
			Expect(output).NotTo(ContainSubstring("nutrition-label-product"))
		})
	})

	When("a title line contains raw HTML", func() {
		It("escapes it instead of passing it through", func() {
			output := render("```nutrition-verified\n" +
				"**<script>alert(1)</script>**\n" +
				"| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 3 oz (84 g) |\n" +
				"| Calories | 150 |\n" +
				"```\n")
			Expect(output).NotTo(ContainSubstring("<script>"))
			Expect(output).To(ContainSubstring("&lt;script&gt;"))
		})
	})

	When("a Nutrient/Amount table appears outside a fence", func() {
		It("stays a plain table and does not become a panel", func() {
			output := render("| Nutrient | Amount |\n" +
				"| --- | --- |\n" +
				"| Serving size | 3 oz (84 g) |\n" +
				"| Calories | 150 |\n")
			Expect(output).NotTo(ContainSubstring("nutrition-label"))
			Expect(output).NotTo(ContainSubstring("Nutrition Facts"))
		})
	})
})
