package semantic

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/brendanjerwin/simple_wiki/internal/hashtags"
	"github.com/brendanjerwin/simple_wiki/pkg/markdown"
	"github.com/brendanjerwin/simple_wiki/templating"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/google/uuid"
	"golang.org/x/net/html"
)

const (
	// DefaultChunkTargetChars is the starting chunk size target (~400 tokens for prose).
	DefaultChunkTargetChars = 1600
	// DefaultChunkOverlapChars is the starting overlap between consecutive chunks inside an oversized section.
	DefaultChunkOverlapChars = 200

	chunkBreakWindowNumerator   = 3
	chunkBreakWindowDenominator = 4
	newlineSeparator            = "\n"
)

// semanticPointNamespace is a fixed UUIDv5 namespace for deterministic chunk point IDs.
var semanticPointNamespace = uuid.MustParse("7a6d491c-83b5-4d3b-9e94-4f4c2f92c8a1")

// Chunker transforms a wiki page's frontmatter and markdown into section-aware Chunks.
type Chunker struct {
	targetChars  int
	overlapChars int
}

// NewChunker creates a Chunker with validated character target and overlap parameters.
func NewChunker(targetChars, overlapChars int) (*Chunker, error) {
	if targetChars <= 0 {
		return nil, fmt.Errorf("%w: chunk targetChars must be > 0, got %d", ErrInvalidInput, targetChars)
	}
	if overlapChars < 0 {
		return nil, fmt.Errorf("%w: chunk overlapChars must be >= 0, got %d", ErrInvalidInput, overlapChars)
	}
	if overlapChars >= targetChars {
		return nil, fmt.Errorf("%w: chunk overlapChars (%d) must be < targetChars (%d)", ErrInvalidInput, overlapChars, targetChars)
	}
	return &Chunker{
		targetChars:  targetChars,
		overlapChars: overlapChars,
	}, nil
}

// IsOptedOut reports whether a page's frontmatter opts it out of semantic indexing
// via `wiki.semantic.opt_out = true`.
func IsOptedOut(fm wikipage.FrontMatter) bool {
	wikiMap, ok := fm["wiki"].(map[string]any)
	if !ok {
		return false
	}
	semanticMap, ok := wikiMap["semantic"].(map[string]any)
	if !ok {
		return false
	}
	optOut, ok := semanticMap["opt_out"].(bool)
	return ok && optOut
}

// ChunkPage renders page-local templates, cleans fences and residual HTML, splits
// the markdown along heading boundaries, and returns deterministic Chunks plus the
// page's overall normalized content hash.
func (c *Chunker) ChunkPage(canonicalPageID string, rawMarkdown string, fm wikipage.FrontMatter) ([]Chunk, string, error) {
	// Clone top-level frontmatter so injecting identifier does not mutate caller state.
	fmCopy := make(wikipage.FrontMatter, len(fm)+1)
	for k, v := range fm {
		fmCopy[k] = v
	}
	if _, exists := fmCopy["identifier"]; !exists || fmCopy["identifier"] == "" {
		fmCopy["identifier"] = canonicalPageID
	}

	renderedBytes, err := templating.ExecuteIndexTemplate(rawMarkdown, fmCopy)
	if err != nil {
		return nil, "", fmt.Errorf("execute index template for %q: %w", canonicalPageID, err)
	}

	cleaned := wikipage.StripInlinePageAppFences(string(renderedBytes))
	cleaned = stripResidualHTMLPreservingFences(cleaned)
	cleaned = normalizeBlankLines(cleaned)

	tags := hashtags.Extract(cleaned)
	title := extractTitle(fmCopy, canonicalPageID)
	contentHash := computePageContentHash(canonicalPageID, title, tags, cleaned, c.targetChars, c.overlapChars)

	sections := splitIntoHeadingSections(cleaned)
	if len(sections) == 0 {
		return nil, contentHash, nil
	}

	var chunks []Chunk
	seenKeys := make(map[string]int)
	for _, sec := range sections {
		pieces := splitSectionText(sec.body, c.targetChars, c.overlapChars)
		for _, piece := range pieces {
			piece = strings.TrimSpace(piece)
			if piece == "" {
				continue
			}
			embedText := formatEmbeddingText(title, sec.headingPath, tags, piece)
			chunkHash := sha256Hex(embedText)
			dedupKey := strings.Join(sec.headingPath, "\x1f") + "\x00" + chunkHash
			dupIdx := seenKeys[dedupKey]
			seenKeys[dedupKey] = dupIdx + 1

			pointID := deterministicChunkUUID(SchemaVersion, canonicalPageID, sec.headingPath, chunkHash, dupIdx)
			chunks = append(chunks, Chunk{
				PointID:       pointID,
				PageID:        canonicalPageID,
				HeadingPath:   cloneStrings(sec.headingPath),
				HeadingSlug:   sec.headingSlug,
				Tags:          cloneStrings(tags),
				Text:          piece,
				EmbeddingText: embedText,
				ContentHash:   contentHash,
				SchemaVersion: SchemaVersion,
			})
		}
	}

	total := len(chunks)
	for i := range chunks {
		chunks[i].Ordinal = i
		chunks[i].ChunkCount = total
	}
	return chunks, contentHash, nil
}

type headingSection struct {
	headingPath []string
	headingSlug string
	body        string
}

type headingStackEntry struct {
	level int
	text  string
}

func splitIntoHeadingSections(md string) []headingSection {
	trimmedAll := strings.TrimSpace(md)
	if trimmedAll == "" {
		return nil
	}

	headings := markdown.ParseHeadings(md)
	if len(headings) == 0 {
		return []headingSection{{body: trimmedAll}}
	}

	var sections []headingSection
	if preamble := strings.TrimSpace(md[:headings[0].LineStart]); preamble != "" {
		sections = append(sections, headingSection{body: preamble})
	}

	var stack []headingStackEntry
	for i, h := range headings {
		for len(stack) > 0 && stack[len(stack)-1].level >= h.Level {
			stack = stack[:len(stack)-1]
		}
		if h.Text != "" {
			stack = append(stack, headingStackEntry{level: h.Level, text: h.Text})
		}

		bodyStart := h.LineEnd
		bodyEnd := len(md)
		if i+1 < len(headings) {
			bodyEnd = headings[i+1].LineStart
		}

		body := strings.TrimSpace(md[bodyStart:bodyEnd])
		if body == "" {
			continue
		}

		path := make([]string, len(stack))
		for idx, entry := range stack {
			path[idx] = entry.text
		}
		sections = append(sections, headingSection{
			headingPath: path,
			headingSlug: h.Slug,
			body:        body,
		})
	}

	return sections
}

func splitSectionText(body string, targetChars, overlapChars int) []string {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil
	}
	if utf8.RuneCountInString(body) <= targetChars {
		return []string{body}
	}

	paragraphs := strings.Split(body, "\n\n")
	var chunks []string
	var current strings.Builder

	flush := func() {
		text := strings.TrimSpace(current.String())
		if text != "" {
			chunks = append(chunks, text)
		}
		current.Reset()
	}

	for _, rawPara := range paragraphs {
		para := strings.TrimSpace(rawPara)
		if para == "" {
			continue
		}

		if utf8.RuneCountInString(para) > targetChars {
			flush()
			chunks = append(chunks, splitOversizedBlock(para, targetChars, overlapChars)...)
			continue
		}

		sepLen := 0
		if current.Len() > 0 {
			sepLen = 2
		}
		if current.Len() > 0 && utf8.RuneCountInString(current.String())+sepLen+utf8.RuneCountInString(para) > targetChars {
			prev := strings.TrimSpace(current.String())
			flush()
			if overlapChars > 0 {
				tail := runeTail(prev, overlapChars)
				if tail != "" && utf8.RuneCountInString(tail)+2+utf8.RuneCountInString(para) <= targetChars {
					current.WriteString(tail)
					current.WriteString("\n\n")
				}
			}
		}

		if current.Len() > 0 {
			current.WriteString("\n\n")
		}
		current.WriteString(para)
	}
	flush()

	return chunks
}

func splitOversizedBlock(text string, targetChars, overlapChars int) []string {
	runes := []rune(text)
	if len(runes) <= targetChars {
		return []string{text}
	}

	var out []string
	for start := 0; start < len(runes); {
		end := min(start+targetChars, len(runes))
		if end < len(runes) {
			// Prefer splitting at a nearby newline or space in the last quarter of the window.
			minBreak := start + (targetChars*chunkBreakWindowNumerator)/chunkBreakWindowDenominator
			for idx := end; idx > minBreak; idx-- {
				if runes[idx-1] == '\n' || runes[idx-1] == ' ' {
					end = idx
					break
				}
			}
		}
		piece := strings.TrimSpace(string(runes[start:end]))
		if piece != "" {
			out = append(out, piece)
		}
		if end == len(runes) {
			break
		}
		nextStart := end - overlapChars
		if nextStart <= start {
			nextStart = end
		}
		start = nextStart
	}
	return out
}

func runeTail(text string, maxRunes int) string {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	tail := runes[len(runes)-maxRunes:]
	// Advance past a partial word at the start of the tail if possible.
	for i, r := range tail {
		if r == ' ' || r == '\n' {
			if i+1 < len(tail) {
				return strings.TrimSpace(string(tail[i+1:]))
			}
			break
		}
	}
	return strings.TrimSpace(string(tail))
}

// stripResidualHTMLPreservingFences unwraps literal HTML outside fenced code blocks
// while keeping code fence examples intact and unescaping HTML entities.
func stripResidualHTMLPreservingFences(md string) string {
	lines := strings.Split(md, newlineSeparator)
	var out strings.Builder
	var proseBuf strings.Builder
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0

	flushProse := func() {
		if proseBuf.Len() == 0 {
			return
		}
		out.WriteString(unwrapHTMLFragment(proseBuf.String()))
		proseBuf.Reset()
	}

	for i, line := range lines {
		trimmed := strings.TrimRight(line, "\r")
		if isFence, ch, n := markdown.IsFenceMarker(trimmed); isFence {
			if !inFence {
				flushProse()
				inFence = true
				fenceChar = ch
				fenceLen = n
				out.WriteString(line)
				if i < len(lines)-1 {
					out.WriteByte('\n')
				}
				continue
			}
			if ch == fenceChar && n >= fenceLen {
				inFence = false
				fenceChar = 0
				fenceLen = 0
				out.WriteString(line)
				if i < len(lines)-1 {
					out.WriteByte('\n')
				}
				continue
			}
		}

		if inFence {
			out.WriteString(line)
			if i < len(lines)-1 {
				out.WriteByte('\n')
			}
			continue
		}

		proseBuf.WriteString(line)
		if i < len(lines)-1 {
			proseBuf.WriteByte('\n')
		}
	}
	flushProse()

	return out.String()
}

func unwrapHTMLFragment(text string) string {
	if !strings.ContainsRune(text, '<') && !strings.ContainsRune(text, '&') {
		return text
	}
	tokenizer := html.NewTokenizer(strings.NewReader(text))
	var out strings.Builder
	prevTagBoundary := false
	for {
		tt := tokenizer.Next()
		switch tt {
		case html.ErrorToken:
			return out.String()
		case html.TextToken:
			tokText := html.UnescapeString(string(tokenizer.Text()))
			if prevTagBoundary && tokText != "" && out.Len() > 0 {
				last := out.String()[out.Len()-1]
				first := tokText[0]
				if last != '\n' && last != ' ' && first != '\n' && first != ' ' {
					out.WriteByte(' ')
				}
			}
			out.WriteString(tokText)
			prevTagBoundary = false
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			nameBytes, _ := tokenizer.TagName()
			tagName := string(nameBytes)
			if isBlockHTMLTag(tagName) && out.Len() > 0 && out.String()[out.Len()-1] != '\n' {
				out.WriteByte('\n')
				prevTagBoundary = false
			} else {
				prevTagBoundary = true
			}
		case html.CommentToken, html.DoctypeToken:
			// Drop HTML comments and doctypes.
		default:
			// Ignore any unrecognized HTML token types.
		}
	}
}

func isBlockHTMLTag(tag string) bool {
	switch tag {
	case "p", "div", "br", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "hr", "section", "article":
		return true
	default:
		return false
	}
}

func normalizeBlankLines(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", newlineSeparator), newlineSeparator)
	var out []string
	blankCount := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			blankCount++
			if blankCount <= 1 {
				out = append(out, "")
			}
			continue
		}
		blankCount = 0
		out = append(out, strings.TrimRight(line, " \t"))
	}
	return strings.TrimSpace(strings.Join(out, newlineSeparator))
}

func extractTitle(fm wikipage.FrontMatter, fallback string) string {
	if title, ok := fm["title"].(string); ok && strings.TrimSpace(title) != "" {
		return strings.TrimSpace(title)
	}
	return fallback
}

func formatEmbeddingText(title string, headingPath, tags []string, body string) string {
	var header strings.Builder
	_, _ = fmt.Fprintf(&header, "Title: %s\n", title)
	if len(headingPath) > 0 {
		_, _ = fmt.Fprintf(&header, "Section: %s\n", strings.Join(headingPath, " > "))
	}
	if len(tags) > 0 {
		_, _ = fmt.Fprintf(&header, "Tags: #%s\n", strings.Join(tags, " #"))
	}
	header.WriteByte('\n')
	header.WriteString(body)
	return header.String()
}

func computePageContentHash(pageID, title string, tags []string, cleaned string, targetChars, overlapChars int) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "v%d\x00%d\x00%d\x00%s\x00%s\x00%s\x00%s",
		SchemaVersion, targetChars, overlapChars, pageID, title, strings.Join(tags, ","), cleaned)
	return hex.EncodeToString(h.Sum(nil))
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func deterministicChunkUUID(schemaVersion int, pageID string, headingPath []string, chunkHash string, dupIdx int) string {
	key := fmt.Sprintf("%d\x00%s\x00%s\x00%s\x00%d",
		schemaVersion, pageID, strings.Join(headingPath, "\x1f"), chunkHash, dupIdx)
	return uuid.NewSHA1(semanticPointNamespace, []byte(key)).String()
}

func cloneStrings(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}
