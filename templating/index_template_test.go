//revive:disable:dot-imports
package templating

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/wikipage"
)

var _ = Describe("ExecuteIndexTemplate", func() {
	When("rendering page-local macros alongside cross-page aggregators", func() {
		var (
			output string
			err    error
		)

		BeforeEach(func() {
			fm := wikipage.FrontMatter{
				"identifier": "grocery_notes",
				"title":      "Grocery & Chore Notes",
				"wiki": map[string]any{
					"checklists": map[string]any{
						"groceries": map[string]any{
							"items": []any{
								map[string]any{"text": "Oat milk & eggs", "checked": false},
								map[string]any{"text": "Coffee beans", "checked": true},
							},
						},
					},
					"surveys": map[string]any{
						"dinner": map[string]any{
							"question": "Friday dinner?",
							"responses": []any{
								map[string]any{
									"user":         "alice",
									"submitted_at": "2026-10-04T12:00:00Z",
									"values":       map[string]any{"choice": "tacos"},
								},
							},
						},
					},
				},
			}
			md := "# {{.Title}}\n\n## List\n{{Checklist \"groceries\"}}\n\n## Poll\n{{Survey \"dinner\"}}\n\n{{Blog \"family\" 5}}\n{{ShowInventoryContentsOf \"pantry\"}}\n{{KeepConnect}}\n"
			var raw []byte
			raw, err = ExecuteIndexTemplate(md, fm)
			output = string(raw)
		})

		It("should succeed without error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should preserve markdown headings and render checklist items cleanly on separate lines", func() {
			Expect(output).To(ContainSubstring("# Grocery & Chore Notes"))
			Expect(output).To(ContainSubstring("- [ ] Oat milk & eggs\n- [x] Coffee beans"))
			Expect(output).NotTo(ContainSubstring("<wiki-checklist"))
			Expect(output).NotTo(ContainSubstring("&amp;"))
		})

		It("should render survey question and responses as plain lines", func() {
			Expect(output).To(ContainSubstring("Friday dinner?\nalice (2026-10-04): choice=tacos"))
			Expect(output).NotTo(ContainSubstring("<wiki-survey"))
		})

		It("should stub cross-page aggregators and widget embeds", func() {
			Expect(output).NotTo(ContainSubstring("<wiki-blog"))
			Expect(output).NotTo(ContainSubstring("<keep-connect"))
		})
	})

	When("checking function parity with validationFuncMap", func() {
		var (
			indexKeys      []string
			validationKeys []string
		)

		BeforeEach(func() {
			for k := range indexTemplateFuncMap(TemplateContext{}) {
				indexKeys = append(indexKeys, k)
			}
			for k := range validationFuncMap() {
				validationKeys = append(validationKeys, k)
			}
		})

		It("should register the exact same template function names", func() {
			Expect(indexKeys).To(ConsistOf(validationKeys))
		})
	})
})
