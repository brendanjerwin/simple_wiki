//revive:disable:dot-imports
package wikipage_test

import (
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/brendanjerwin/simple_wiki/wikipage"
	"google.golang.org/protobuf/types/known/structpb"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Page", func() {
	Describe("frontmatter and markdown parsing", func() {
		var (
			p           *wikipage.Page
			frontmatter wikipage.FrontMatter
			markdown    wikipage.Markdown
			err         error
		)

		BeforeEach(func() {
			p = &wikipage.Page{
				Identifier: "testpage",
				Text:       "",
			}
		})

		JustBeforeEach(func() {
			frontmatter, err = p.GetFrontMatter()
			if err == nil {
				markdown, err = p.GetMarkdown()
			}
		})

		When("the page has no frontmatter", func() {
			BeforeEach(func() {
				p.Text = "Just some markdown content."
			})

			It("should return empty frontmatter", func() {
				Expect(frontmatter).To(BeEmpty())
			})

			It("should return the full text as markdown", func() {
				Expect(string(markdown)).To(Equal("Just some markdown content."))
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("the page has valid frontmatter", func() {
			BeforeEach(func() {
				content := `---
title: Test Page
tags: [one, two]
---
This is the markdown content.`
				p.Text = content
			})

			It("should correctly parse the frontmatter", func() {
				Expect(frontmatter).To(HaveKeyWithValue("title", "Test Page"))
				Expect(frontmatter).To(HaveKey("tags"))
				Expect(frontmatter["tags"]).To(BeEquivalentTo([]any{"one", "two"}))
			})

			It("should return the content after the frontmatter as markdown", func() {
				Expect(string(markdown)).To(Equal("This is the markdown content."))
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("the page has invalid YAML in frontmatter", func() {
			BeforeEach(func() {
				content := `---
title: Test Page
tags: [one, two
---
This is the markdown content.`
				p.Text = content
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to parse frontmatter"))
			})
		})

		When("the content is empty", func() {
			BeforeEach(func() {
				p.Text = ""
			})

			It("should return empty frontmatter and markdown", func() {
				Expect(frontmatter).To(BeEmpty())
				Expect(string(markdown)).To(BeEmpty())
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("there is only frontmatter", func() {
			BeforeEach(func() {
				content := `---
title: Only Frontmatter
---
`
				p.Text = content
			})

			It("should parse the frontmatter", func() {
				Expect(frontmatter).To(HaveKeyWithValue("title", "Only Frontmatter"))
			})

			It("should return empty markdown", func() {
				Expect(string(markdown)).To(BeEmpty())
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("the text contains '---' but not as a separator", func() {
			var content string
			BeforeEach(func() {
				content = `Here is some text.
---
And some more text. But this is not frontmatter.`
				p.Text = content
			})

			It("should return empty frontmatter", func() {
				Expect(frontmatter).To(BeEmpty())
			})

			It("should return the full text as markdown", func() {
				Expect(string(markdown)).To(Equal(content))
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})
	})

	Describe("IsModifiedSince", func() {
		var (
			p        *wikipage.Page
			baseTime time.Time
			result   bool
		)

		BeforeEach(func() {
			baseTime = time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
			p = &wikipage.Page{
				Identifier: "testpage",
				ModTime:    baseTime,
			}
		})

		When("checking against earlier timestamp", func() {
			BeforeEach(func() {
				earlierTimestamp := baseTime.Add(-1 * time.Hour).Unix()
				result = p.IsModifiedSince(earlierTimestamp)
			})

			It("should return true", func() {
				Expect(result).To(BeTrue())
			})
		})

		When("checking against later timestamp", func() {
			BeforeEach(func() {
				laterTimestamp := baseTime.Add(1 * time.Hour).Unix()
				result = p.IsModifiedSince(laterTimestamp)
			})

			It("should return false", func() {
				Expect(result).To(BeFalse())
			})
		})

		When("checking against same timestamp", func() {
			BeforeEach(func() {
				sameTimestamp := baseTime.Unix()
				result = p.IsModifiedSince(sameTimestamp)
			})

			It("should return false", func() {
				Expect(result).To(BeFalse())
			})
		})

		When("ModTime is zero", func() {
			BeforeEach(func() {
				p.ModTime = time.Time{}
				result = p.IsModifiedSince(time.Now().Unix())
			})

			It("should return false", func() {
				Expect(result).To(BeFalse())
			})
		})
	})

	Describe("ParseFrontmatterAndMarkdown", func() {
		var (
			content     string
			markdown    []byte
			frontmatter map[string]any
			err         error
		)

		JustBeforeEach(func() {
			markdown, frontmatter, err = wikipage.ParseFrontmatterAndMarkdown(content)
		})

		When("content has valid YAML frontmatter", func() {
			BeforeEach(func() {
				content = `---
title: Test Page
tags: [one, two]
---
This is the markdown content.`
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should parse frontmatter correctly", func() {
				Expect(frontmatter).To(HaveKeyWithValue("title", "Test Page"))
				Expect(frontmatter).To(HaveKey("tags"))
			})

			It("should extract markdown content", func() {
				Expect(string(markdown)).To(Equal("This is the markdown content."))
			})
		})

		When("content has no frontmatter", func() {
			BeforeEach(func() {
				content = "Just plain markdown"
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return empty frontmatter", func() {
				Expect(frontmatter).To(BeEmpty())
			})

			It("should return all content as markdown", func() {
				Expect(string(markdown)).To(Equal("Just plain markdown"))
			})
		})

		When("content has invalid YAML frontmatter", func() {
			BeforeEach(func() {
				content = `---
title: Test
tags: [unclosed
---
Content`
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should wrap the error with context", func() {
				Expect(err.Error()).To(ContainSubstring("failed to parse frontmatter"))
			})
		})

		When("content is empty", func() {
			BeforeEach(func() {
				content = ""
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return empty markdown", func() {
				Expect(markdown).To(BeEmpty())
			})

			It("should return empty frontmatter", func() {
				Expect(frontmatter).To(BeEmpty())
			})
		})
	})

	Describe("ExecuteTemplatesOnMarkdown", func() {
		var (
			markdown         []byte
			frontmatter      map[string]any
			reader           wikipage.PageReader
			templateExecutor wikipage.TemplateExecutor
			query            wikipage.IQueryFrontmatterIndex
			result           []byte
			err              error
		)

		BeforeEach(func() {
			markdown = []byte("# Original Content")
			frontmatter = map[string]any{"title": "Test"}
			reader = &mockPageReader{}
			templateExecutor = &mockTemplateExecutor{}
			query = &mockQueryFrontmatterIndex{}
		})

		JustBeforeEach(func() {
			result, err = wikipage.ExecuteTemplatesOnMarkdown(markdown, frontmatter, reader, templateExecutor, query)
		})

		When("template execution succeeds", func() {
			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return template-expanded markdown", func() {
				Expect(result).NotTo(BeEmpty())
				Expect(string(result)).To(Equal("# Expanded Content"))
			})
		})

		When("template executor fails", func() {
			BeforeEach(func() {
				templateExecutor = &mockTemplateExecutorError{}
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should wrap the error with context", func() {
				Expect(err.Error()).To(ContainSubstring("failed to execute templates"))
			})
		})

		When("template executor is nil", func() {
			BeforeEach(func() {
				templateExecutor = nil
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should indicate template executor is not initialized", func() {
				Expect(err.Error()).To(ContainSubstring("template executor is not initialized"))
			})
		})

		When("query is nil", func() {
			BeforeEach(func() {
				query = nil
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should indicate frontmatter index queryer is not initialized", func() {
				Expect(err.Error()).To(ContainSubstring("frontmatter index queryer is not initialized"))
			})
		})

		When("reader is nil", func() {
			BeforeEach(func() {
				reader = nil
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should indicate page reader is not initialized", func() {
				Expect(err.Error()).To(ContainSubstring("page reader is not initialized"))
			})
		})
	})

	Describe("RenderMarkdownToHTML", func() {
		var (
			markdown []byte
			renderer wikipage.MarkdownToHTMLRenderer
			result   []byte
			err      error
		)

		BeforeEach(func() {
			markdown = []byte("# Test Heading")
			renderer = &mockRenderer{}
		})

		JustBeforeEach(func() {
			result, err = wikipage.RenderMarkdownToHTML(markdown, renderer)
		})

		When("renderer is nil", func() {
			BeforeEach(func() {
				renderer = nil
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should indicate renderer is not initialized", func() {
				Expect(err.Error()).To(ContainSubstring("renderer is not initialized"))
			})
		})

		When("rendering succeeds", func() {
			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return HTML content", func() {
				Expect(result).NotTo(BeEmpty())
				Expect(string(result)).To(Equal("<h1>Test Heading</h1>"))
			})
		})

		When("renderer fails", func() {
			BeforeEach(func() {
				renderer = &mockRendererError{}
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should wrap the error with context", func() {
				Expect(err.Error()).To(ContainSubstring("failed to render markdown to HTML"))
			})
		})
	})

	Describe("RenderPageWithTemplates integration", func() {
		var (
			content          string
			reader           wikipage.PageReader
			renderer         wikipage.MarkdownToHTMLRenderer
			templateExecutor wikipage.TemplateExecutor
			query            wikipage.IQueryFrontmatterIndex
			result           wikipage.RenderingResult
			err              error
		)

		BeforeEach(func() {
			content = `---
title: Integration Test
---
# Original Markdown`
			reader = &mockPageReader{}
			renderer = &mockRenderer{}
			templateExecutor = &mockTemplateExecutor{}
			query = &mockQueryFrontmatterIndex{}
		})

		JustBeforeEach(func() {
			result, err = wikipage.RenderPageWithTemplates(content, "test-page", reader, renderer, templateExecutor, query)
		})

		When("full rendering pipeline succeeds", func() {
			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should populate HTML field", func() {
				Expect(result.HTML).NotTo(BeEmpty())
			})

			It("should populate RenderedMarkdown field with template-expanded markdown", func() {
				Expect(result.RenderedMarkdown).NotTo(BeEmpty())
				Expect(string(result.RenderedMarkdown)).To(Equal("# Expanded Content"))
			})

			It("should populate FrontmatterJSON field", func() {
				Expect(result.FrontmatterJSON).NotTo(BeEmpty())
			})

			It("should have valid frontmatter JSON", func() {
				Expect(string(result.FrontmatterJSON)).To(ContainSubstring("title"))
			})
		})

		When("page identifier is injected into frontmatter without identifier", func() {
			var capturedFM map[string]any

			BeforeEach(func() {
				templateExecutor = &frontmatterCapturingExecutor{captured: &capturedFM}
			})

			It("should inject the page identifier into frontmatter", func() {
				Expect(capturedFM).To(HaveKey("identifier"))
				Expect(capturedFM["identifier"]).To(Equal("test-page"))
			})

			It("should include the identifier in FrontmatterJSON", func() {
				Expect(string(result.FrontmatterJSON)).To(ContainSubstring("identifier"))
			})
		})
		When("template expansion produces inline openui fences", func() {
			var decodedSources []string

			BeforeEach(func() {
				content = "---\ntitle: Pantry\n---\nignored by mock executor"
				templateExecutor = &staticTemplateExecutor{
					output: "### Olive oil\n\n```openui\nroot = Button(\"Restocked\", @ToAssistant(\"Olive oil\"))\n```\n\n### Tempeh\n\n```openui\nroot = MicButton(\"Speak\", \"Note: {{transcript}}\")\n```\n",
				}
				renderer = &passthroughRenderer{}
			})

			JustBeforeEach(func() {
				decodedSources = nil
				re := regexp.MustCompile(`data-source-b64="([^"]+)"`)
				for _, match := range re.FindAllStringSubmatch(string(result.HTML), -1) {
					raw, decErr := base64.StdEncoding.DecodeString(match[1])
					Expect(decErr).NotTo(HaveOccurred())
					decodedSources = append(decodedSources, string(raw))
				}
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should inject an inline wiki-page-app-host for every template-expanded fence", func() {
				Expect(decodedSources).To(Equal([]string{
					`root = Button("Restocked", @ToAssistant("Olive oil"))`,
					`root = MicButton("Speak", "Note: {{transcript}}")`,
				}))
			})

			It("should strip internal inline placeholders from RenderedMarkdown", func() {
				Expect(string(result.RenderedMarkdown)).NotTo(ContainSubstring("WIKIPAGEAPPINLINE"))
				Expect(string(result.RenderedMarkdown)).To(ContainSubstring("### Olive oil"))
				Expect(string(result.RenderedMarkdown)).To(ContainSubstring("### Tempeh"))
			})
		})

		When("renderer is nil", func() {
			BeforeEach(func() {
				renderer = nil
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should indicate renderer is not initialized", func() {
				Expect(err.Error()).To(ContainSubstring("renderer is not initialized"))
			})

			It("should not populate HTML field with error message", func() {
				Expect(result.HTML).To(BeEmpty())
			})
		})

		When("reader is nil", func() {
			BeforeEach(func() {
				reader = nil
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should indicate page reader is not initialized", func() {
				Expect(err.Error()).To(ContainSubstring("page reader is not initialized"))
			})
		})

		When("template executor is nil", func() {
			BeforeEach(func() {
				templateExecutor = nil
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should indicate template executor is not initialized", func() {
				Expect(err.Error()).To(ContainSubstring("template executor is not initialized"))
			})
		})

		When("query is nil", func() {
			BeforeEach(func() {
				query = nil
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should indicate frontmatter index queryer is not initialized", func() {
				Expect(err.Error()).To(ContainSubstring("frontmatter index queryer is not initialized"))
			})
		})

		When("frontmatter parsing fails", func() {
			BeforeEach(func() {
				content = `---
invalid: [unclosed
---
Content`
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should not populate HTML field with error message", func() {
				Expect(result.HTML).To(BeEmpty())
			})
		})

		When("template execution fails", func() {
			BeforeEach(func() {
				templateExecutor = &mockTemplateExecutorError{}
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should not populate HTML field with error message", func() {
				Expect(result.HTML).To(BeEmpty())
			})
		})
	})
})

var _ = Describe("ParseFrontmatterAndMarkdown TOML array-of-tables", func() {
	var (
		content     string
		markdown    []byte
		frontmatter map[string]any
		err         error
	)

	JustBeforeEach(func() {
		markdown, frontmatter, err = wikipage.ParseFrontmatterAndMarkdown(content)
	})

	When("page has TOML with array of tables (checklist items)", func() {
		var (
			checklists    map[string]any
			groceryList   map[string]any
			items         []any
			checklistsOk  bool
			groceryListOk bool
			itemsOk       bool
		)

		BeforeEach(func() {
			content = `+++
title = "Test Page"

[checklists.grocery_list]
name = "Grocery List"

[[checklists.grocery_list.items]]
text = "Milk"
checked = false

[[checklists.grocery_list.items]]
text = "Eggs"
checked = true
+++
# Shopping List`
		})

		JustBeforeEach(func() {
			if frontmatter != nil {
				var rawChecklists any
				rawChecklists, checklistsOk = frontmatter["checklists"]
				if checklistsOk {
					checklists, checklistsOk = rawChecklists.(map[string]any)
				}
			}
			if checklistsOk {
				var rawGroceryList any
				rawGroceryList, groceryListOk = checklists["grocery_list"]
				if groceryListOk {
					groceryList, groceryListOk = rawGroceryList.(map[string]any)
				}
			}
			if groceryListOk {
				var rawItems any
				rawItems, itemsOk = groceryList["items"]
				if itemsOk {
					items, itemsOk = rawItems.([]any)
				}
			}
		})

		It("should parse without error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should extract markdown content", func() {
			Expect(string(markdown)).To(Equal("# Shopping List"))
		})

		It("should have checklists key in frontmatter", func() {
			Expect(frontmatter).To(HaveKey("checklists"))
		})

		It("should have items as []any not []map[string]any", func() {
			// This is the key assertion: pelletier/go-toml/v2 produces []any
			// while BurntSushi/toml produces []map[string]any which breaks structpb
			Expect(itemsOk).To(BeTrue())
		})

		It("should have map[string]any for each item", func() {
			Expect(items).To(HaveLen(2))
			_, isMap := items[0].(map[string]any)
			Expect(isMap).To(BeTrue())
		})

		It("should preserve item field values", func() {
			Expect(items).To(HaveLen(2))

			firstItem, ok := items[0].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(firstItem["text"]).To(Equal("Milk"))
			Expect(firstItem["checked"]).To(Equal(false))

			secondItem, ok := items[1].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(secondItem["text"]).To(Equal("Eggs"))
			Expect(secondItem["checked"]).To(Equal(true))
		})

		It("should be compatible with structpb.NewStruct", func() {
			_, structErr := structpb.NewStruct(frontmatter)
			Expect(structErr).NotTo(HaveOccurred())
		})
	})
})

var _ = Describe("Page.parse TOML array-of-tables", func() {
	var (
		p           *wikipage.Page
		frontmatter wikipage.FrontMatter
		err         error
	)

	BeforeEach(func() {
		p = &wikipage.Page{
			Identifier: "testpage",
		}
	})

	JustBeforeEach(func() {
		frontmatter, err = p.GetFrontMatter()
	})

	When("page has TOML with array of tables (checklist items)", func() {
		var itemsIsSliceAny bool

		BeforeEach(func() {
			p.Text = `+++
title = "Checklist Page"

[[checklists.grocery_list.items]]
text = "Bread"
checked = false
+++
# Content`
		})

		JustBeforeEach(func() {
			itemsIsSliceAny = false
			if frontmatter != nil {
				if checklists, ok := frontmatter["checklists"].(map[string]any); ok {
					if groceryList, ok := checklists["grocery_list"].(map[string]any); ok {
						_, itemsIsSliceAny = groceryList["items"].([]any)
					}
				}
			}
		})

		It("should parse without error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should have items as []any", func() {
			Expect(itemsIsSliceAny).To(BeTrue())
		})
	})
})

var _ = Describe("Page.Render", func() {
	var (
		page             *wikipage.Page
		reader           wikipage.PageReader
		renderer         wikipage.MarkdownToHTMLRenderer
		templateExecutor wikipage.TemplateExecutor
		query            wikipage.IQueryFrontmatterIndex
		err              error
	)

	BeforeEach(func() {
		page = &wikipage.Page{
			Identifier: "test-page",
			Text: `---
title: Test Page
---
# Test Content`,
		}
		reader = &mockPageReader{}
		renderer = &mockRenderer{}
		templateExecutor = &mockTemplateExecutor{}
		query = &mockQueryFrontmatterIndex{}
	})

	JustBeforeEach(func() {
		err = page.Render(reader, renderer, templateExecutor, query)
	})

	When("rendering succeeds", func() {
		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should populate RenderedPage field", func() {
			Expect(page.RenderedPage).NotTo(BeEmpty())
		})

		It("should populate RenderedMarkdown field", func() {
			Expect(page.RenderedMarkdown).NotTo(BeEmpty())
		})

		It("should populate FrontmatterJSON field", func() {
			Expect(page.FrontmatterJSON).NotTo(BeEmpty())
		})
	})

	When("rendering fails", func() {
		BeforeEach(func() {
			renderer = &mockRendererError{}
		})

		It("should return an error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should wrap the error", func() {
			Expect(err.Error()).To(ContainSubstring("error rendering page"))
		})
	})
})

// Regression guard for the parse-result cache introduced in issue #1409.
// A single Page object should return consistent frontmatter and markdown
// regardless of whether GetFrontMatter or GetMarkdown is called first, and
// regardless of how many times each is called.
var _ = Describe("Page parse caching", func() {
	const content = `+++
title = "Cache Test"
[section]
key = "value"
+++
# Hello from markdown
`

	Describe("calling GetFrontMatter then GetMarkdown", func() {
		var (
			p           *wikipage.Page
			frontmatter wikipage.FrontMatter
			markdown    wikipage.Markdown
			fmErr       error
			mdErr       error
		)

		BeforeEach(func() {
			p = &wikipage.Page{Text: content}
			frontmatter, fmErr = p.GetFrontMatter()
			markdown, mdErr = p.GetMarkdown()
		})

		It("should not error on GetFrontMatter", func() {
			Expect(fmErr).NotTo(HaveOccurred())
		})

		It("should not error on GetMarkdown", func() {
			Expect(mdErr).NotTo(HaveOccurred())
		})

		It("should return the frontmatter title", func() {
			Expect(frontmatter).To(HaveKeyWithValue("title", "Cache Test"))
		})

		It("should return the markdown body", func() {
			Expect(string(markdown)).To(ContainSubstring("# Hello from markdown"))
		})
	})

	Describe("calling GetMarkdown then GetFrontMatter", func() {
		var (
			p           *wikipage.Page
			frontmatter wikipage.FrontMatter
			markdown    wikipage.Markdown
			fmErr       error
			mdErr       error
		)

		BeforeEach(func() {
			p = &wikipage.Page{Text: content}
			markdown, mdErr = p.GetMarkdown()
			frontmatter, fmErr = p.GetFrontMatter()
		})

		It("should not error on GetMarkdown", func() {
			Expect(mdErr).NotTo(HaveOccurred())
		})

		It("should not error on GetFrontMatter", func() {
			Expect(fmErr).NotTo(HaveOccurred())
		})

		It("should return the same frontmatter as the forward order", func() {
			Expect(frontmatter).To(HaveKeyWithValue("title", "Cache Test"))
		})

		It("should return the same markdown as the forward order", func() {
			Expect(string(markdown)).To(ContainSubstring("# Hello from markdown"))
		})
	})

	Describe("calling GetFrontMatter twice on the same Page", func() {
		var (
			fm1, fm2 wikipage.FrontMatter
			err1     error
		)

		BeforeEach(func() {
			p := &wikipage.Page{Text: content}
			fm1, err1 = p.GetFrontMatter()
			fm2, _ = p.GetFrontMatter()
		})

		It("should not error", func() {
			Expect(err1).NotTo(HaveOccurred())
		})

		It("should return the same title both times", func() {
			Expect(fm1["title"]).To(Equal(fm2["title"]))
		})
	})
})

var _ = Describe("Page.IsNew", func() {
	var page *wikipage.Page

	Context("when page was not loaded from disk", func() {
		BeforeEach(func() {
			page = &wikipage.Page{
				Identifier:        "new-page",
				WasLoadedFromDisk: false,
			}
		})

		It("should return true", func() {
			Expect(page.IsNew()).To(BeTrue())
		})
	})

	Context("when page was loaded from disk", func() {
		BeforeEach(func() {
			page = &wikipage.Page{
				Identifier:        "existing-page",
				WasLoadedFromDisk: true,
			}
		})

		It("should return false", func() {
			Expect(page.IsNew()).To(BeFalse())
		})
	})
})

// Mock implementations for testing

type mockRenderer struct{}

func (*mockRenderer) Render(input []byte) ([]byte, error) {
	return []byte("<h1>Test Heading</h1>"), nil
}

type mockRendererError struct{}

func (*mockRendererError) Render(input []byte) ([]byte, error) {
	return nil, errors.New("render error")
}

type mockTemplateExecutor struct{}

func (*mockTemplateExecutor) ExecuteTemplate(templateString string, fm wikipage.FrontMatter, reader wikipage.PageReader, query wikipage.IQueryFrontmatterIndex) ([]byte, error) {
	return []byte("# Expanded Content"), nil
}

type staticTemplateExecutor struct {
	output string
}

func (s *staticTemplateExecutor) ExecuteTemplate(templateString string, fm wikipage.FrontMatter, reader wikipage.PageReader, query wikipage.IQueryFrontmatterIndex) ([]byte, error) {
	return []byte(s.output), nil
}

type passthroughRenderer struct{}

func (*passthroughRenderer) Render(input []byte) ([]byte, error) {
	var out strings.Builder
	for _, line := range strings.Split(string(input), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		out.WriteString("<p>")
		out.WriteString(line)
		out.WriteString("</p>\n")
	}
	return []byte(out.String()), nil
}

type frontmatterCapturingExecutor struct {
	captured *map[string]any
}

func (f *frontmatterCapturingExecutor) ExecuteTemplate(templateString string, fm wikipage.FrontMatter, reader wikipage.PageReader, query wikipage.IQueryFrontmatterIndex) ([]byte, error) {
	*f.captured = fm
	return []byte("# Expanded Content"), nil
}

type mockTemplateExecutorError struct{}

func (*mockTemplateExecutorError) ExecuteTemplate(templateString string, fm wikipage.FrontMatter, reader wikipage.PageReader, query wikipage.IQueryFrontmatterIndex) ([]byte, error) {
	return nil, errors.New("template execution error")
}

type mockPageReader struct{}

func (*mockPageReader) ReadFrontMatter(identifier wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.FrontMatter, error) {
	return identifier, wikipage.FrontMatter{"title": "Mock Page"}, nil
}

func (*mockPageReader) ReadMarkdown(identifier wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.Markdown, error) {
	return identifier, "# Mock Markdown", nil
}

type mockQueryFrontmatterIndex struct{}

func (*mockQueryFrontmatterIndex) QueryExactMatch(dottedKeyPath wikipage.DottedKeyPath, value wikipage.Value) []wikipage.PageIdentifier {
	return []wikipage.PageIdentifier{}
}

func (*mockQueryFrontmatterIndex) QueryKeyExistence(dottedKeyPath wikipage.DottedKeyPath) []wikipage.PageIdentifier {
	return []wikipage.PageIdentifier{}
}

func (*mockQueryFrontmatterIndex) QueryPrefixMatch(dottedKeyPath wikipage.DottedKeyPath, valuePrefix string) []wikipage.PageIdentifier {
	return []wikipage.PageIdentifier{}
}

func (*mockQueryFrontmatterIndex) GetValue(identifier wikipage.PageIdentifier, dottedKeyPath wikipage.DottedKeyPath) wikipage.Value {
	return ""
}

func (*mockQueryFrontmatterIndex) QueryExactMatchSortedBy(_ wikipage.DottedKeyPath, _ wikipage.Value, _ wikipage.DottedKeyPath, _ bool, _ int) []wikipage.PageIdentifier {
	return nil
}
