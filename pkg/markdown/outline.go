// Package markdown provides shared CommonMark/simple_wiki markdown parsing helpers.
package markdown

import "strings"

// Heading describes an ATX heading extracted from markdown outside fenced code blocks,
// including its goldmark-compatible anchor slug and byte span of its section body.
type Heading struct {
	Level     int
	Text      string
	Slug      string
	LineStart int // byte offset of the first byte of the heading line (the '#')
	LineEnd   int // byte offset immediately after the '\n' terminating the heading line (or EOF)
	BodyStart int // byte offset where the section body begins (same as LineEnd)
	BodyEnd   int // byte offset where the section body ends (next heading of <= level, or EOF)
}

// utf8 byte boundary constants — mirrors the UTF-8 encoding specification.
const (
	utf8TwoByteMin   = 0x80
	utf8ThreeByteMin = 0xE0
	utf8FourByteMin  = 0xF0
	utf8ThreeByteLen = 3
	utf8FourByteLen  = 4
)

const (
	itoaBufLen         = 20
	itoaBase           = 10
	maxATXHeadingLevel = 6
	minFenceRunLen     = 3
	maxFenceIndent     = 3
	headingWhitespace  = " \t"
)

// HeadingSlugger generates slugs that match goldmark's AutoHeadingID algorithm,
// including duplicate-suffix tracking across all headings in a document.
type HeadingSlugger struct {
	seen map[string]int
}

// NewHeadingSlugger constructs a new stateful HeadingSlugger for a single document.
func NewHeadingSlugger() *HeadingSlugger {
	return &HeadingSlugger{seen: make(map[string]int)}
}

// Slug converts heading text to a kebab-case anchor ID using goldmark's algorithm:
//   - ASCII alphanumerics are lowercased and kept.
//   - Spaces, hyphens, and underscores become '-'.
//   - All other bytes (including multi-byte UTF-8) are dropped.
//   - If the result is empty, "heading" is used.
//   - Duplicate slugs get a "-N" suffix (N starting at 1).
func (s *HeadingSlugger) Slug(text string) string {
	result := GoldmarkSlugify(text)
	if count, exists := s.seen[result]; exists {
		s.seen[result] = count + 1
		return result + "-" + itoa(count+1)
	}
	s.seen[result] = 0
	return result
}

// GoldmarkSlugify converts text to a slug using goldmark's algorithm (no duplicate tracking).
func GoldmarkSlugify(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		c := text[i]
		l := utf8Len(c)
		i += int(l)
		if l != 1 {
			continue
		}
		if isASCIIAlphaNumeric(c) {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			b.WriteByte(c)
		} else if c == ' ' || c == '-' || c == '_' {
			b.WriteByte('-')
		}
	}
	result := b.String()
	if result == "" {
		return "heading"
	}
	return result
}

func utf8Len(b byte) uint8 {
	switch {
	case b < utf8TwoByteMin:
		return 1
	case b < utf8ThreeByteMin:
		return 2
	case b < utf8FourByteMin:
		return utf8ThreeByteLen
	default:
		return utf8FourByteLen
	}
}

func isASCIIAlphaNumeric(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z') || ('0' <= b && b <= '9')
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := [itoaBufLen]byte{}
	pos := len(buf)
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%itoaBase)
		n /= itoaBase
	}
	return string(buf[pos:])
}

type rawHeading struct {
	level     int
	text      string
	lineStart int
	lineEnd   int
}

// ParseHeadings parses markdown content, extracts all ATX headings (# through ######,
// including simple_wiki's collapsible ##^ syntax) outside fenced code blocks, and returns
// them with goldmark-compatible slugs and section byte spans.
func ParseHeadings(markdown string) []Heading {
	raws := extractRawHeadings(markdown)
	if len(raws) == 0 {
		return nil
	}

	slugger := NewHeadingSlugger()
	total := len(markdown)

	headings := make([]Heading, len(raws))
	for i, raw := range raws {
		bodyStart := raw.lineEnd
		bodyEnd := total
		for j := i + 1; j < len(raws); j++ {
			if raws[j].level <= raw.level {
				bodyEnd = raws[j].lineStart
				break
			}
		}

		headings[i] = Heading{
			Level:     raw.level,
			Text:      raw.text,
			Slug:      slugger.Slug(raw.text),
			LineStart: raw.lineStart,
			LineEnd:   raw.lineEnd,
			BodyStart: bodyStart,
			BodyEnd:   bodyEnd,
		}
	}

	return headings
}

// IsFenceMarker reports whether line is a code-fence open/close marker.
// Returns (true, fenceChar, fenceRunLength) when it is, or (false, 0, 0) otherwise.
func IsFenceMarker(line string) (bool, byte, int) {
	indent := 0
	for indent < maxFenceIndent && indent < len(line) && line[indent] == ' ' {
		indent++
	}
	stripped := line[indent:]

	if len(stripped) == 0 {
		return false, 0, 0
	}

	ch := stripped[0]
	if ch != '`' && ch != '~' {
		return false, 0, 0
	}

	n := 1
	for n < len(stripped) && stripped[n] == ch {
		n++
	}
	if n < minFenceRunLen {
		return false, 0, 0
	}

	if ch == '`' {
		info := stripped[n:]
		if strings.ContainsRune(info, '`') {
			return false, 0, 0
		}
	}

	return true, ch, n
}

func extractRawHeadings(markdown string) []rawHeading {
	var headings []rawHeading
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0

	pos := 0
	for pos < len(markdown) {
		lineStart := pos
		lineEnd := nextLineEnd(markdown, pos)

		line := markdown[pos:lineEnd]
		trimmed := strings.TrimRight(line, "\n\r")

		if fenceMatch, ch, n := IsFenceMarker(trimmed); fenceMatch {
			if !inFence {
				inFence = true
				fenceChar = ch
				fenceLen = n
			} else if ch == fenceChar && n >= fenceLen {
				inFence = false
				fenceChar = 0
				fenceLen = 0
			}
		} else if !inFence {
			if level, text, ok := ParseATXHeading(trimmed); ok {
				headings = append(headings, rawHeading{
					level:     level,
					text:      text,
					lineStart: lineStart,
					lineEnd:   lineEnd,
				})
			}
		}

		pos = lineEnd
	}

	return headings
}

func nextLineEnd(markdown string, pos int) int {
	for i := pos; i < len(markdown); i++ {
		if markdown[i] == '\n' {
			return i + 1
		}
	}
	return len(markdown)
}

// ParseATXHeading parses an ATX heading line (including simple_wiki's collapsible ##^ syntax).
func ParseATXHeading(line string) (int, string, bool) {
	if len(line) == 0 || line[0] != '#' {
		return 0, "", false
	}

	level := 0
	for level < len(line) && level < maxATXHeadingLevel && line[level] == '#' {
		level++
	}

	rest := line[level:]
	if len(rest) == 0 {
		return level, "", true
	}

	if rest[0] == '^' {
		text, ok := parseCollapsibleHeadingText(rest)
		if !ok {
			return 0, "", false
		}
		return level, text, true
	}

	if rest[0] != ' ' && rest[0] != '\t' {
		return 0, "", false
	}

	text := strings.TrimLeft(rest, headingWhitespace)
	return level, trimATXClosingText(text), true
}

func parseCollapsibleHeadingText(rest string) (string, bool) {
	if len(rest) < 2 || (rest[1] != ' ' && rest[1] != '\t') {
		return "", false
	}
	return trimATXClosingText(rest[2:]), true
}

func trimATXClosingText(text string) string {
	text = strings.TrimRight(text, headingWhitespace)
	if len(text) > 0 && text[len(text)-1] == '#' {
		return strings.TrimRight(strings.TrimRight(text, "#"), headingWhitespace)
	}
	return text
}
