package goldmarkrenderer

import (
	"bytes"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/brendanjerwin/simple_wiki/templating"
	"github.com/brendanjerwin/simple_wiki/wikiidentifiers"
	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	emoji "github.com/yuin/goldmark-emoji"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"

	"go.abhg.dev/goldmark/mermaid"
	"go.abhg.dev/goldmark/wikilink"
	nethtml "golang.org/x/net/html"
)

// wikiImageRendererPriority sets the priority for the custom image renderer.
// Higher priority means it runs before default renderers.
const wikiImageRendererPriority = 100

// wikiTableRendererPriority must be lower than the GFM default table renderer (500)
// because goldmark registers renderers from highest to lowest priority,
// and the last registration wins.
const wikiTableRendererPriority = 400

// collapsibleHeadingParserPriority must be lower than the ATX heading parser (600)
// so the collapsible heading parser runs first and intercepts #^ syntax.
const collapsibleHeadingParserPriority = 550

// collapsibleSectionRendererPriority for the custom collapsible section renderer.
const collapsibleSectionRendererPriority = 100

// alertTransformerPriority for the alert AST transformer.
// Uses the same priority as collapsibleSectionRendererPriority; both handle
// different node types so ordering between them does not matter.
const alertTransformerPriority = 100

// alertRendererPriority for the custom alert node renderer.
const alertRendererPriority = 500

// nutritionTransformerPriority for the nutrition label AST transformer.
const nutritionTransformerPriority = 100

// nutritionRendererPriority for the nutrition label node renderer.
const nutritionRendererPriority = 500

const (
	divElement    = "div"
	iframeElement = "iframe"
)

// hashtagInlineParserPriority must run after the link parser so `(#anchor)`
// inside markdown link syntax `[text](#anchor)` is consumed as part of the
// link before the hashtag parser sees it. The default link parser is at
// priority 200, so we use a larger number (lower priority).
const hashtagInlineParserPriority = 999

// hashtagRendererPriority for the custom hashtag node renderer.
const hashtagRendererPriority = 500

// externalLinkRendererPriority must be lower than the default HTML renderer (1000)
// so it is registered after (and therefore overrides) the default link rendering.
const externalLinkRendererPriority = 100

// relAttrPattern locates an existing rel="..." attribute inside a raw start
// tag. Compiled once because appendRelTokens runs per anchor per render.
var relAttrPattern = regexp.MustCompile(`(?:^|\s)rel\s*=\s*"([^"]*)"`)

type GoldmarkRenderer struct{}

// Render renders the input markdown to HTML.
func (GoldmarkRenderer) Render(input []byte) ([]byte, error) {
	md := newGoldmark()

	var buf bytes.Buffer
	if err := md.Convert(input, &buf); err != nil {
		return []byte{}, err
	}
	return forceNewTabOnAllLinks(sanitizeWikiHTML(buf.Bytes())), nil
}

// forceNewTabOnAllLinks rewrites every anchor in already-sanitized HTML so it
// opens in a new tab. bluemonday's AddTargetBlankToFullyQualifiedLinks only
// covers absolute links; relative page links, wikilinks and anchor links are
// handled here. Anchors that already carry a target attribute are left exactly
// as the sanitizer produced them.
func forceNewTabOnAllLinks(rawHTML []byte) []byte {
	tokenizer := nethtml.NewTokenizer(bytes.NewReader(rawHTML))
	var out bytes.Buffer

	for {
		tokenType := tokenizer.Next()
		if tokenType == nethtml.ErrorToken {
			if !errors.Is(tokenizer.Err(), io.EOF) {
				// Never fail rendering over the rewrite; fall back untouched.
				return rawHTML
			}
			break
		}

		raw := tokenizer.Raw()
		if tokenType != nethtml.StartTagToken && tokenType != nethtml.SelfClosingTagToken {
			_, _ = out.Write(raw)
			continue
		}

		token := tokenizer.Token()
		if !shouldRewriteAnchor(token) {
			_, _ = out.Write(raw)
			continue
		}

		attrs := ` target="_blank"`
		if hasAttribute(token, "rel") {
			raw = appendRelTokens(raw, "noopener", "noreferrer")
		} else {
			attrs += ` rel="noopener noreferrer"`
		}

		_, _ = out.Write(insertAttributesBeforeTagEnd(raw, attrs))
	}

	return out.Bytes()
}

// shouldRewriteAnchor reports whether token is an anchor that needs a
// target="_blank" (and rel) attribute added. Anchors that already carry a
// target, are not anchors, or are same-page fragment links are left alone.
func shouldRewriteAnchor(token nethtml.Token) bool {
	if !strings.EqualFold(token.Data, "a") || !hasAttribute(token, "href") {
		return false
	}
	if hasAttribute(token, "target") {
		return false
	}
	// Same-page fragment links (href="#...") must scroll in place, not open a new tab.
	href, ok := getAttributeValue(token, "href")
	return !ok || !strings.HasPrefix(href, "#")
}

func hasAttribute(token nethtml.Token, name string) bool {
	for _, attr := range token.Attr {
		if strings.EqualFold(attr.Key, name) {
			return true
		}
	}
	return false
}

func getAttributeValue(token nethtml.Token, name string) (string, bool) {
	for _, attr := range token.Attr {
		if strings.EqualFold(attr.Key, name) {
			return attr.Val, true
		}
	}
	return "", false
}

// appendRelTokens adds missing tokens to an existing rel attribute value in a raw
// start tag. If the attribute cannot be located the tag is returned unchanged.
func appendRelTokens(raw []byte, tokens ...string) []byte {
	match := relAttrPattern.FindSubmatchIndex(raw)
	if match == nil {
		return raw
	}

	value := string(raw[match[2]:match[3]])
	for _, want := range tokens {
		present := false
		for _, existing := range strings.Fields(value) {
			if strings.EqualFold(existing, want) {
				present = true
				break
			}
		}
		if !present {
			value += " " + want
		}
	}

	result := make([]byte, 0, len(raw)+len(value))
	result = append(result, raw[:match[2]]...)
	result = append(result, value...)
	result = append(result, raw[match[3]:]...)
	return result
}

// insertAttributesBeforeTagEnd appends extra attributes to a raw start tag,
// keeping the rest of the tag byte-identical.
func insertAttributesBeforeTagEnd(raw []byte, attrs string) []byte {
	end := len(raw)
	if end > 0 && raw[end-1] == '>' {
		end--
		if end > 0 && raw[end-1] == '/' {
			end--
		}
	}
	result := make([]byte, 0, len(raw)+len(attrs))
	result = append(result, raw[:end]...)
	result = append(result, attrs...)
	result = append(result, raw[end:]...)
	return result
}

// newGoldmark constructs the configured Goldmark instance with all parser
// and renderer extensions used by the wiki.
func newGoldmark() goldmark.Markdown {
	return goldmark.New(
		goldmark.WithExtensions(
			extension.GFM,
			emoji.Emoji,
			&mermaid.Extender{},
			&wikilink.Extender{
				Resolver: wikilinkResolver{},
			},
		),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
			parser.WithBlockParsers(
				util.Prioritized(NewCollapsibleHeadingBlockParser(), collapsibleHeadingParserPriority),
			),
			parser.WithInlineParsers(
				util.Prioritized(NewHashtagInlineParser(), hashtagInlineParserPriority),
			),
			parser.WithASTTransformers(
				util.Prioritized(NewCollapsibleSectionTransformer(), collapsibleSectionRendererPriority),
				util.Prioritized(NewAlertTransformer(), alertTransformerPriority),
				util.Prioritized(NewNutritionTransformer(), nutritionTransformerPriority),
			),
		),
		goldmark.WithRendererOptions(
			html.WithHardWraps(),
			html.WithXHTML(),
			html.WithUnsafe(),
			renderer.WithNodeRenderers(
				util.Prioritized(NewWikiImageRenderer(html.WithUnsafe()), wikiImageRendererPriority),
				util.Prioritized(NewWikiTableRenderer(html.WithUnsafe()), wikiTableRendererPriority),
				util.Prioritized(NewCollapsibleSectionRenderer(html.WithUnsafe()), collapsibleSectionRendererPriority),
				util.Prioritized(NewAlertRenderer(html.WithUnsafe()), alertRendererPriority),
				util.Prioritized(NewHashtagRenderer(html.WithUnsafe()), hashtagRendererPriority),
				util.Prioritized(NewNutritionRenderer(html.WithUnsafe()), nutritionRendererPriority),
				util.Prioritized(NewExternalLinkRenderer(html.WithUnsafe()), externalLinkRendererPriority),
			),
		),
	)
}

// sanitizeWikiHTML applies the wiki's bluemonday allowlist to raw HTML
// produced by Goldmark. The allowlist is the union of the default UGC
// policy plus every custom element/attribute the wiki's renderers emit.
func sanitizeWikiHTML(rawHTML []byte) []byte {
	p := bluemonday.UGCPolicy()
	p.AddTargetBlankToFullyQualifiedLinks(true)
	p.RequireNoReferrerOnFullyQualifiedLinks(true)
	// Allow GFM task list checkboxes
	p.AllowElements("input")
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^checkbox$`)).OnElements("input")
	p.AllowAttrs("disabled", "checked").OnElements("input")
	// Allow wiki-image custom element (emitted by a goldmark plugin, not a
	// templating macro — kept inline here).
	p.AllowElements("wiki-image")
	p.AllowAttrs("src", "alt", "title").OnElements("wiki-image")
	// Allow wiki-table custom element (also a goldmark plugin output;
	// AllowNoAttrs is required for bluemonday to preserve the element).
	p.AllowNoAttrs().OnElements("wiki-table")

	// Custom elements emitted by templating macros are sourced from a
	// single registry so a new macro author touches one list, not two.
	// See templating.MacroCustomElements for the rationale.
	for _, ce := range templating.MacroCustomElements() {
		if len(ce.Attrs) == 0 {
			p.AllowNoAttrs().OnElements(ce.Name)
			continue
		}
		p.AllowElements(ce.Name)
		p.AllowAttrs(ce.Attrs...).OnElements(ce.Name)
	}
	// Allow collapsible-heading custom element for #^ syntax
	p.AllowElements("collapsible-heading")
	p.AllowAttrs("heading-level").OnElements("collapsible-heading")
	// Allow slot attribute on heading elements for the collapsible-heading named slot
	p.AllowAttrs("slot").OnElements("h1", "h2", "h3", "h4", "h5", "h6")
	p.AllowAttrs("class").OnElements("span", "a")
	// Allow wiki-hashtag custom element emitted by the hashtag inline
	// parser/renderer. The `tag` attribute carries the normalized tag value
	// (letters, digits, hyphen, underscore — Unicode allowed via the
	// non-ASCII range below); the Lit component handles its own click
	// behavior, opening a small popover anchored to the pill.
	p.AllowElements("wiki-hashtag")
	p.AllowAttrs("tag").Matching(regexp.MustCompile(`^[\p{L}\p{N}\-_]+$`)).OnElements("wiki-hashtag")
	// Allow GitHub-style alert/admonition blocks rendered by the alert transformer.
	p.AllowElements(divElement)
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^markdown-alert(?: markdown-alert-(?:note|tip|important|warning|caution))?$`)).OnElements(divElement)
	p.AllowAttrs("role").Matching(regexp.MustCompile(`^note$`)).OnElements(divElement)
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^markdown-alert-title$`)).OnElements("p")
	p.AllowAttrs("aria-hidden").Matching(regexp.MustCompile(`^true$`)).OnElements("span")
	// Allow Google Maps embed iframes emitted by the GoogleMapsEmbed macro.
	// Only src values that begin with the Google Maps embed prefix are
	// permitted; all other origins are stripped by the regex match.
	p.AllowElements(iframeElement)
	p.AllowAttrs("src").Matching(regexp.MustCompile(`^https://www\.google\.com/maps/embed`)).OnElements(iframeElement)
	p.AllowAttrs("allowfullscreen").OnElements(iframeElement)
	p.AllowAttrs("loading").Matching(regexp.MustCompile(`^(?:lazy|eager|auto)$`)).OnElements(iframeElement)
	p.AllowAttrs("referrerpolicy").Matching(regexp.MustCompile(`^(?:no-referrer|no-referrer-when-downgrade|origin|origin-when-cross-origin|same-origin|strict-origin|strict-origin-when-cross-origin|unsafe-url)$`)).OnElements(iframeElement)
	// Allow the map-embed wrapper div emitted by the GoogleMapsEmbed macro.
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^map-embed$`)).OnElements(divElement)
	// Allow the Nutrition Facts panel emitted by the nutrition label
	// goldmark transformer: plain div/table/span markup whose only styling
	// hooks are nutrition-label* classes (all presentation lives in
	// default.css, so no inline styles need to survive sanitization).
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^nutrition-label[-\w]*( nutrition-label[-\w]*)*$`)).OnElements(
		divElement, "table", "thead", "tbody", "tr", "th", "td", "p")
	return p.SanitizeBytes(rawHTML)
}

type wikilinkResolver struct{}

func (wikilinkResolver) ResolveWikilink(n *wikilink.Node) ([]byte, error) {
	sourceTarget := string(n.Target)
	mungedTarget, err := wikiidentifiers.MungeIdentifier(sourceTarget)
	if err != nil {
		// Invalid identifier - use URL-escaped original as fallback
		mungedTarget = url.PathEscape(sourceTarget)
	}
	urlTarget := url.QueryEscape(sourceTarget)
	relativeTarget := "/" + mungedTarget + "?title=" + urlTarget

	return []byte(relativeTarget), nil
}
