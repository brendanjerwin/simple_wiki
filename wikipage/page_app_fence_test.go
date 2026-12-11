package wikipage_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/wikipage"
)

var _ = Describe("SplitPageAppFences", func() {
	When("the body has no artifact fence", func() {
		It("returns empty artifact source and the body unchanged as prose", func() {
			body := "# Hello\n\nSome prose.\n"
			artifact, prose, found := wikipage.SplitPageAppFences(body)
			Expect(found).To(BeFalse())
			Expect(artifact).To(Equal(""))
			Expect(prose).To(Equal(body))
		})

		It("returns empty inputs unchanged", func() {
			artifact, prose, found := wikipage.SplitPageAppFences("")
			Expect(found).To(BeFalse())
			Expect(artifact).To(Equal(""))
			Expect(prose).To(Equal(""))
		})

		It("returns an empty body unchanged", func() {
			artifact, prose, found := wikipage.SplitPageAppFences("")
			Expect(found).To(BeFalse())
			Expect(artifact).To(Equal(""))
			Expect(prose).To(Equal(""))
		})
	})

	When("the body has a wiki-page-app fence", func() {
		It("extracts the program and removes the fence from the prose remainder", func() {
			body := "Intro prose.\n\n```wiki-page-app\n@Card {\n  Text [\"hi\"]\n}\n```\n\nOutro prose.\n"
			artifact, prose, found := wikipage.SplitPageAppFences(body)
			Expect(found).To(BeTrue())
			Expect(artifact).To(Equal("@Card {\n  Text [\"hi\"]\n}"))
			// The program bytes must not appear in the prose remainder.
			Expect(prose).NotTo(ContainSubstring("wiki-page-app"))
			Expect(prose).NotTo(ContainSubstring("@Card"))
			// Prose = body minus fence, exact.
			Expect(prose).To(Equal("Intro prose.\n\n\nOutro prose.\n"))
		})

		It("closes an unterminated fence at end of body instead of eating the rest silently", func() {
			body := "Prose.\n\n```wiki-page-app\n@Card {\n  Text [\"hi\"]\n"
			artifact, prose, found := wikipage.SplitPageAppFences(body)
			Expect(found).To(BeTrue())
			// Invariant: artifact source == exact fence-content text. The
			// unterminated fence's own trailing newline belongs to it.
			Expect(artifact).To(Equal("@Card {\n  Text [\"hi\"]\n"))
			Expect(prose).To(Equal("Prose.\n"))
		})
	})

	When("the body has multiple wiki-page-app fences", func() {
		It("keeps only the first fence as the artifact and leaves later fences out of prose", func() {
			body := "```wiki-page-app\n@First\n```\n\nmid prose\n\n```wiki-page-app\n@Second\n```\n"
			artifact, prose, found := wikipage.SplitPageAppFences(body)
			Expect(found).To(BeTrue())
			Expect(artifact).To(Equal("@First"))
			// Later fences are also artifact fences: excluded from prose, not rendered.
			Expect(prose).NotTo(ContainSubstring("@Second"))
			Expect(prose).To(ContainSubstring("mid prose"))
		})
	})

	When("the body has other fenced code blocks", func() {
		It("leaves ordinary fences in the prose remainder", func() {
			body := "```go\nfmt.Println(\"hi\")\n```\n\nprose after\n"
			artifact, prose, found := wikipage.SplitPageAppFences(body)
			Expect(found).To(BeFalse())
			Expect(artifact).To(Equal(""))
			Expect(prose).To(ContainSubstring("fmt.Println"))
			Expect(prose).To(ContainSubstring("prose after"))
		})

		It("leaves look-alike info strings in the prose remainder", func() {
			body := "```wiki-page-apps\n@NotAnArtifact\n```\n\nprose\n"
			artifact, prose, found := wikipage.SplitPageAppFences(body)
			Expect(found).To(BeFalse())
			Expect(artifact).To(Equal(""))
			Expect(prose).To(ContainSubstring("@NotAnArtifact"))
		})
	})
})

var _ = Describe("Inline PageApp fences", func() {
	When("the body has wiki-page-app inline, openui, and openui-lang fences interspersed with prose", func() {
		var (
			fences           []string
			withPlaceholders string
			injectedHTML     string
		)

		BeforeEach(func() {
			body := "## Intro\n\n```openui\nroot = Card(\"First\", Text(\"A\"))\n```\n\n## Middle\n\n```wiki-page-app inline\nroot = Card(\"Second\", Text(\"B\"))\n```\n\n## End\n\n```openui-lang\nroot = Card(\"Third\", Text(\"C → D\"))\n```\n"
			fences, withPlaceholders = wikipage.ExtractInlinePageAppFences(body)
			simulatedHTML := "<h2>Intro</h2>\n<p>WIKIPAGEAPPINLINE0END</p>\n<h2>Middle</h2>\n<p>WIKIPAGEAPPINLINE1END</p>\n<h2>End</h2>\n<p>WIKIPAGEAPPINLINE2END</p>\n"
			injectedHTML = wikipage.InjectInlinePageAppHosts(simulatedHTML, "my_page", fences)
		})

		It("should extract all three fence programs in order", func() {
			Expect(fences).To(Equal([]string{
				"root = Card(\"First\", Text(\"A\"))",
				"root = Card(\"Second\", Text(\"B\"))",
				"root = Card(\"Third\", Text(\"C → D\"))",
			}))
		})

		It("should replace each fence with its placeholder while keeping surrounding prose", func() {
			Expect(withPlaceholders).To(ContainSubstring("## Intro"))
			Expect(withPlaceholders).To(ContainSubstring("WIKIPAGEAPPINLINE0END"))
			Expect(withPlaceholders).To(ContainSubstring("## Middle"))
			Expect(withPlaceholders).To(ContainSubstring("WIKIPAGEAPPINLINE1END"))
			Expect(withPlaceholders).To(ContainSubstring("## End"))
			Expect(withPlaceholders).To(ContainSubstring("WIKIPAGEAPPINLINE2END"))
			Expect(withPlaceholders).NotTo(ContainSubstring("root = Card"))
		})

		It("should inject inline wiki-page-app-host tags at each placeholder with base64 source", func() {
			Expect(injectedHTML).To(ContainSubstring(`<wiki-page-app-host page="my_page" inline="true" data-source-b64="`))
			Expect(injectedHTML).NotTo(ContainSubstring("WIKIPAGEAPPINLINE"))
			Expect(injectedHTML).NotTo(ContainSubstring("<p><wiki-page-app-host"))
		})
	})

	When("the body has top-level wiki-page-app and regular code fences", func() {
		const body = "```wiki-page-app\nroot = Card(\"Top\")\n```\n\n```go\nfmt.Println(\"hi\")\n```\n"
		var (
			fences           []string
			withPlaceholders string
		)

		BeforeEach(func() {
			fences, withPlaceholders = wikipage.ExtractInlinePageAppFences(body)
		})

		It("should extract zero inline fences", func() {
			Expect(fences).To(BeEmpty())
		})

		It("should leave top-level wiki-page-app and ordinary code fences untouched", func() {
			Expect(withPlaceholders).To(Equal(body))
		})
	})

	When("stripping inline page app fences for validation or search indexing", func() {
		var stripped string

		BeforeEach(func() {
			body := "Before\n\n```openui\nmic = MicButton(\"Speak\", \"Log: {{transcript}}\")\nroot = Card(\"Voice\", mic)\n```\n\nAfter\n"
			stripped = wikipage.StripInlinePageAppFences(body)
		})

		It("should remove inline fence content including template-like braces while preserving prose", func() {
			Expect(stripped).To(ContainSubstring("Before"))
			Expect(stripped).To(ContainSubstring("After"))
			Expect(stripped).NotTo(ContainSubstring("{{transcript}}"))
			Expect(stripped).NotTo(ContainSubstring("MicButton"))
		})
	})

	When("protecting and restoring non-Go OpenUI template tokens", func() {
		var (
			protected string
			restored  string
		)

		BeforeEach(func() {
			body := "```openui\nmic = MicButton(\"Speak\", \"Log {{ .name }}: {{transcript}}\")\n```"
			protected = wikipage.ProtectOpenUITemplateTokens(body)
			restored = wikipage.RestoreOpenUITemplateTokens(protected)
		})

		It("should hide {{transcript}} from Go template parsing while leaving Go actions intact", func() {
			Expect(protected).NotTo(ContainSubstring("{{transcript}}"))
			Expect(protected).To(ContainSubstring("{{ .name }}"))
		})

		It("should restore {{transcript}} verbatim", func() {
			Expect(restored).To(ContainSubstring("{{transcript}}"))
			Expect(restored).To(ContainSubstring("{{ .name }}"))
		})
	})
})
