//revive:disable:dot-imports
package markdown_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/pkg/markdown"
)

var _ = Describe("ParseHeadings", func() {
	When("markdown contains nested headings, collapsible headings, and fenced code comments", func() {
		var headings []markdown.Heading

		BeforeEach(func() {
			doc := "# Auth Overview\nIntro text.\n```bash\n# shell comment not a heading\n```\n##^ OIDC Token Refresh\nDetails here.\n## OIDC Token Refresh ##\nDuplicate heading.\n"
			headings = markdown.ParseHeadings(doc)
		})

		It("should extract only real headings outside fenced code blocks", func() {
			Expect(headings).To(HaveLen(3))
		})

		It("should preserve levels and text including collapsible headings", func() {
			Expect(headings[0].Level).To(Equal(1))
			Expect(headings[0].Text).To(Equal("Auth Overview"))
			Expect(headings[1].Level).To(Equal(2))
			Expect(headings[1].Text).To(Equal("OIDC Token Refresh"))
			Expect(headings[2].Level).To(Equal(2))
			Expect(headings[2].Text).To(Equal("OIDC Token Refresh"))
		})

		It("should generate deduplicated goldmark-compatible slugs", func() {
			Expect(headings[0].Slug).To(Equal("auth-overview"))
			Expect(headings[1].Slug).To(Equal("oidc-token-refresh"))
			Expect(headings[2].Slug).To(Equal("oidc-token-refresh-1"))
		})
	})

	When("markdown has no headings", func() {
		var headings []markdown.Heading

		BeforeEach(func() {
			headings = markdown.ParseHeadings("Just plain text\nwith #hashtag not a heading\n")
		})

		It("should return nil", func() {
			Expect(headings).To(BeNil())
		})
	})
})
