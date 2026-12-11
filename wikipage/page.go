package wikipage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	adrgfrontmatter "github.com/adrg/frontmatter"
	toml "github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v2"
)

// frontmatterFormats defines custom format handlers that use pelletier/go-toml/v2
// for TOML unmarshalling instead of the default BurntSushi/toml.
// pelletier produces []any for array-of-tables, which is compatible with structpb.NewStruct().
// BurntSushi produces []map[string]any, which structpb rejects.
var frontmatterFormats = []*adrgfrontmatter.Format{
	adrgfrontmatter.NewFormat("---", "---", yaml.Unmarshal),
	adrgfrontmatter.NewFormat("---yaml", "---", yaml.Unmarshal),
	adrgfrontmatter.NewFormat("+++", "+++", toml.Unmarshal),
	adrgfrontmatter.NewFormat("---toml", "---", toml.Unmarshal),
}

// DefaultPageTemplate is the default markdown template added to new wiki pages.
// This displays the page title or identifier as an H1 heading.
const DefaultPageTemplate = "# {{or .Title .Identifier}}"

// Page represents a wiki page
type Page struct {
	Identifier        string
	Text              string
	RenderedPage      []byte    `json:"-"`
	RenderedMarkdown  []byte    `json:"-"` // Template-expanded markdown before HTML conversion
	FrontmatterJSON   []byte    `json:"-"`
	WasLoadedFromDisk bool      `json:"-"`
	ModTime           time.Time `json:"-"`

	// parseCached is true once parsedFM/parsedMD/parsedErr have been populated.
	// Page objects are short-lived and never shared across goroutines, so a
	// plain bool (no sync.Once) is safe. This avoids repeating the TOML parse
	// when the same Page is passed to both GetFrontMatter and GetMarkdown —
	// a common pattern in ModifyFrontMatterAndMarkdown.
	parseCached bool
	parsedFM    FrontMatter
	parsedMD    Markdown
	parsedErr   error
}

// parse returns the frontmatter and markdown for this page, caching the
// result so subsequent calls on the same Page object pay no TOML cost.
func (p *Page) parse() (FrontMatter, Markdown, error) {
	if p.parseCached {
		return p.parsedFM, p.parsedMD, p.parsedErr
	}
	p.parsedFM, p.parsedMD, p.parsedErr = p.parseUncached()
	p.parseCached = true
	return p.parsedFM, p.parsedMD, p.parsedErr
}

// parseUncached performs the actual TOML/YAML parse without consulting the
// cache. Called exactly once per Page lifetime by parse().
func (p *Page) parseUncached() (FrontMatter, Markdown, error) {
	frontmatter := &map[string]any{}
	r := strings.NewReader(p.Text)

	// Try to parse with custom formats that use pelletier/go-toml/v2 for TOML
	mdContent, err := adrgfrontmatter.Parse(r, frontmatter, frontmatterFormats...)
	if err != nil && !errors.Is(err, io.EOF) {
		// Failed to parse, try swapping delimiters
		// This handles the case where content has TOML-like frontmatter with +++ delimiters
		// but the parser expects YAML-like frontmatter with --- delimiters
		swapped := strings.Replace(p.Text, "+++", "---", 2)
		mdContent, err = adrgfrontmatter.Parse(strings.NewReader(swapped), frontmatter, frontmatterFormats...)
		if err != nil && !errors.Is(err, io.EOF) {
			// Neither delimiter worked, return the error
			return nil, "", fmt.Errorf("failed to parse frontmatter: %w", err)
		}
	}

	// Ensure the frontmatter map is always non-nil
	if frontmatter == nil || *frontmatter == nil {
		empty := make(map[string]any)
		frontmatter = &empty
	}

	return FrontMatter(*frontmatter), Markdown(mdContent), nil
}

// GetFrontMatter returns the parsed frontmatter from the page
func (p *Page) GetFrontMatter() (FrontMatter, error) {
	fm, _, err := p.parse()
	return fm, err
}

// GetMarkdown returns the markdown content of the page
func (p *Page) GetMarkdown() (Markdown, error) {
	_, md, err := p.parse()
	return md, err
}

// MarkdownToHTMLRenderer is an interface that abstracts the rendering process
type MarkdownToHTMLRenderer interface {
	Render(input []byte) ([]byte, error)
}

// TemplateExecutor is an interface that abstracts template execution
type TemplateExecutor interface {
	ExecuteTemplate(templateString string, fm FrontMatter, reader PageReader, query IQueryFrontmatterIndex) ([]byte, error)
}

// DottedKeyPath represents a dot-separated path to a frontmatter key.
type DottedKeyPath = string

// Value represents a frontmatter value.
type Value = string

// IQueryFrontmatterIndex defines the interface for querying the frontmatter index.
type IQueryFrontmatterIndex interface {
	QueryExactMatch(dottedKeyPath DottedKeyPath, value Value) []PageIdentifier
	QueryKeyExistence(dottedKeyPath DottedKeyPath) []PageIdentifier
	QueryPrefixMatch(dottedKeyPath DottedKeyPath, valuePrefix string) []PageIdentifier
	QueryExactMatchSortedBy(matchKey DottedKeyPath, matchValue Value, sortByKey DottedKeyPath, ascending bool, maxResults int) []PageIdentifier
	GetValue(identifier PageIdentifier, dottedKeyPath DottedKeyPath) Value
}

// RenderingResult contains the results of rendering a page
type RenderingResult struct {
	HTML             []byte
	RenderedMarkdown []byte
	FrontmatterJSON  []byte
	// HasPageApp is true when the page body carried a ```wiki-page-app
	// fence; the composed view then renders <wiki-page-app-host> above the
	// prose (Addendum 22 of issue #1272 — composition, never XOR).
	HasPageApp bool
}

// ParseFrontmatterAndMarkdown parses a page's content string into frontmatter and markdown.
// It returns the markdown content, the parsed frontmatter map, and any error encountered.
func ParseFrontmatterAndMarkdown(content string) ([]byte, map[string]any, error) {
	matterMap := &map[string]any{}
	markdownBytes, err := adrgfrontmatter.Parse(strings.NewReader(content), &matterMap, frontmatterFormats...)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, fmt.Errorf("failed to parse frontmatter: %w", err)
	}

	// Ensure the frontmatter map is always non-nil
	if matterMap == nil || *matterMap == nil {
		empty := make(map[string]any)
		matterMap = &empty
	}

	return markdownBytes, *matterMap, nil
}

// ExecuteTemplatesOnMarkdown executes templates within markdown content using the provided
// frontmatter, page reader, template executor, and query interface.
// It returns the template-expanded markdown.
func ExecuteTemplatesOnMarkdown(markdown []byte, frontmatter map[string]any, reader PageReader, templateExecutor TemplateExecutor, query IQueryFrontmatterIndex) ([]byte, error) {
	if templateExecutor == nil {
		return nil, errors.New("template executor is not initialized")
	}
	if query == nil {
		return nil, errors.New("frontmatter index queryer is not initialized")
	}
	if reader == nil {
		return nil, errors.New("page reader is not initialized")
	}

	expandedMarkdown, err := templateExecutor.ExecuteTemplate(string(markdown), frontmatter, reader, query)
	if err != nil {
		return nil, fmt.Errorf("failed to execute templates: %w", err)
	}
	return expandedMarkdown, nil
}

// RenderMarkdownToHTML converts markdown content to HTML using the provided renderer.
// It returns the HTML output.
func RenderMarkdownToHTML(markdown []byte, renderer MarkdownToHTMLRenderer) ([]byte, error) {
	if renderer == nil {
		return nil, errors.New("renderer is not initialized")
	}

	html, err := renderer.Render(markdown)
	if err != nil {
		return nil, fmt.Errorf("failed to render markdown to HTML: %w", err)
	}
	return html, nil
}

// RenderPageWithTemplates renders a page by parsing frontmatter, executing templates on markdown,
// and converting the result to HTML. It composes ParseFrontmatterAndMarkdown, ExecuteTemplatesOnMarkdown,
// and RenderMarkdownToHTML to create a complete rendering pipeline.
// The pageIdentifier is injected into the frontmatter (if not already present) so
// template functions can reference the page's identifier.
// It returns both the HTML, the template-expanded markdown, and the frontmatter JSON.
func RenderPageWithTemplates(content, pageIdentifier string, reader PageReader, renderer MarkdownToHTMLRenderer, templateExecutor TemplateExecutor, query IQueryFrontmatterIndex) (RenderingResult, error) {
	var result RenderingResult

	// Validate required dependencies
	if reader == nil {
		return result, errors.New("page reader is not initialized")
	}
	if renderer == nil {
		return result, errors.New("renderer is not initialized")
	}
	if templateExecutor == nil {
		return result, errors.New("template executor is not initialized")
	}
	if query == nil {
		return result, errors.New("frontmatter index queryer is not initialized")
	}

	// Step 1: Parse frontmatter and markdown
	markdownBytes, frontmatter, err := ParseFrontmatterAndMarkdown(content)
	if err != nil {
		return result, err
	}

	// Inject the page identifier into the frontmatter if not already present
	// (or present but empty), so template functions (e.g. survey macro) can
	// always reference the page's identifier.
	if existing, ok := frontmatter[IdentifierKey]; !ok || isEmptyValue(existing) {
		if pageIdentifier != "" {
			frontmatter[IdentifierKey] = pageIdentifier
		}
	}

	// Serialize frontmatter to JSON
	result.FrontmatterJSON, err = json.Marshal(frontmatter)
	if err != nil {
		return result, fmt.Errorf("failed to marshal frontmatter to JSON: %w", err)
	}

	// Step 2: Execute templates on markdown first so Go template loops and
	// conditionals can both interpolate inside literal inline fences
	// (`openui`, `openui-lang`, `wiki-page-app inline`) and emit inline fences
	// dynamically. Protect OpenUI's literal `{{transcript}}` placeholder around
	// template execution so MicButton programs never fail template parsing.
	protectedMarkdown := ProtectOpenUITemplateTokens(string(markdownBytes))
	expandedMarkdown, err := ExecuteTemplatesOnMarkdown([]byte(protectedMarkdown), frontmatter, reader, templateExecutor, query)
	if err != nil {
		return result, err
	}
	expandedStr := RestoreOpenUITemplateTokens(string(expandedMarkdown))

	// Extract inline embedded page app fences AFTER template expansion so
	// dynamically generated fences are converted into inline app hosts in place.
	inlineFences, mdWithInlinePlaceholders := ExtractInlinePageAppFences(expandedStr)

	// The top-level fence's presence stamps the composed-view flag regardless of
	// prose state (app-above-prose, or app-alone when prose is empty).
	_, _, result.HasPageApp = SplitPageAppFences(string(markdownBytes))

	// Capture the template-expanded markdown before HTML conversion (without
	// internal inline-fence placeholder tokens).
	if len(inlineFences) > 0 {
		result.RenderedMarkdown = []byte(StripInlinePageAppPlaceholders(mdWithInlinePlaceholders, len(inlineFences)))
	} else {
		result.RenderedMarkdown = []byte(expandedStr)
	}

	// Step 3: Render markdown to HTML and re-inject inline page app hosts in place.
	result.HTML, err = RenderMarkdownToHTML([]byte(mdWithInlinePlaceholders), renderer)
	if err != nil {
		return result, err
	}
	if len(inlineFences) > 0 {
		result.HTML = []byte(InjectInlinePageAppHosts(string(result.HTML), string(pageIdentifier), inlineFences))
	}

	return result, nil
}

// Render renders the page content to HTML. The page's identifier is injected
// into the frontmatter before template execution so that template functions
// (e.g. the survey macro) can reference it even when the frontmatter on disk
// does not contain an explicit identifier field.
func (p *Page) Render(reader PageReader, renderer MarkdownToHTMLRenderer, templateExecutor TemplateExecutor, query IQueryFrontmatterIndex) error {
	result, err := RenderPageWithTemplates(p.Text, p.Identifier, reader, renderer, templateExecutor, query)
	if err != nil {
		return fmt.Errorf("error rendering page: %w", err)
	}
	p.RenderedPage = result.HTML
	p.RenderedMarkdown = result.RenderedMarkdown
	p.FrontmatterJSON = result.FrontmatterJSON
	return nil
}

// IsNew returns true if the page has not been loaded from disk
func (p *Page) IsNew() bool {
	return !p.WasLoadedFromDisk
}

// IsModifiedSince returns true if the page has been modified since the given timestamp
func (p *Page) IsModifiedSince(timestamp int64) bool {
	return p.ModTime.Unix() > timestamp
}

// isEmptyValue returns true if the given frontmatter value is an empty string
// or nil. Used to determine whether to inject the page identifier.
func isEmptyValue(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}
