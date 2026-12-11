package lazy

import (
	"bytes"
)

const (
	minTOMLTableHeaderLen = 3
	identifierFieldKey    = "identifier"
	inventoryFieldKey     = "inventory"
	containerFieldKey     = "container"
)

var (
	tomlDelimiterBytes          = []byte("+++")
	tomlClosingWithNewlineBytes = []byte("\n+++\n")
	tomlClosingEndBytes         = []byte("\n+++")
	tripleDoubleQuoteBytes      = []byte(`"""`)
	tripleSingleQuoteBytes      = []byte(`'''`)
	doubleBracketPrefixBytes    = []byte("[[")
	identifierKeyBytes          = []byte(identifierFieldKey)
	inventoryKeyBytes           = []byte(inventoryFieldKey)
	containerKeyBytes           = []byte(containerFieldKey)
	leftBracketBytes            = []byte("[")
	rightBracketBytes           = []byte("]")
)

// extractTOMLFrontmatterBytes returns the raw TOML frontmatter slice (including
// the leading and trailing newline between +++ delimiters) without allocating.
// Returns nil when content does not begin with valid +++ delimiters.
func extractTOMLFrontmatterBytes(content []byte) []byte {
	if !bytes.HasPrefix(content, tomlDelimiterBytes) {
		return nil
	}
	rest := content[tomlDelimiterLength:]
	if closingIdx := bytes.Index(rest, tomlClosingWithNewlineBytes); closingIdx >= 0 {
		return rest[:closingIdx+1]
	}
	if closingIdx := bytes.Index(rest, tomlClosingEndBytes); closingIdx >= 0 {
		return rest[:closingIdx+1]
	}
	return nil
}

// nextLineBytes splits rest at the first '\n' without allocating.
func nextLineBytes(rest []byte) (line, remaining []byte) {
	idx := bytes.IndexByte(rest, '\n')
	if idx < 0 {
		return rest, nil
	}
	return rest[:idx], rest[idx+1:]
}

// parseTableHeaderBytes matches `^\[([^\]]+)\]` on a trimmed line without regex.
func parseTableHeaderBytes(trimmed []byte) ([]byte, bool) {
	if len(trimmed) < minTOMLTableHeaderLen || trimmed[0] != '[' {
		return nil, false
	}
	closeIdx := bytes.IndexByte(trimmed[1:], ']')
	if closeIdx <= 0 {
		return nil, false
	}
	return trimmed[1 : 1+closeIdx], true
}

// isAncestorTablePathBytes reports whether ancestor is a strict TOML ancestor of descendant.
func isAncestorTablePathBytes(ancestor, descendant []byte) bool {
	if len(ancestor) == 0 || len(descendant) == 0 {
		return false
	}
	if ancestor[0] == '[' || descendant[0] == '[' {
		return false
	}
	if len(descendant) <= len(ancestor)+1 {
		return false
	}
	return descendant[len(ancestor)] == '.' && bytes.HasPrefix(descendant, ancestor)
}

func isASCIIIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isASCIIIdentCont(b byte) bool {
	return isASCIIIdentStart(b) || (b >= '0' && b <= '9')
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\f' || b == '\v'
}

// isDotNotationAssignmentLine matches `^([a-zA-Z_][a-zA-Z0-9_]*(?:\.[a-zA-Z_][a-zA-Z0-9_]*)+)\s*=`.
func isDotNotationAssignmentLine(trimmed []byte) bool {
	if len(trimmed) == 0 || !isASCIIIdentStart(trimmed[0]) {
		return false
	}
	pos := 1
	for pos < len(trimmed) && isASCIIIdentCont(trimmed[pos]) {
		pos++
	}
	dotCount := 0
	for pos < len(trimmed) && trimmed[pos] == '.' {
		pos++
		if pos >= len(trimmed) || !isASCIIIdentStart(trimmed[pos]) {
			return false
		}
		pos++
		for pos < len(trimmed) && isASCIIIdentCont(trimmed[pos]) {
			pos++
		}
		dotCount++
	}
	if dotCount == 0 {
		return false
	}
	for pos < len(trimmed) && isASCIIWhitespace(trimmed[pos]) {
		pos++
	}
	return pos < len(trimmed) && trimmed[pos] == '='
}

// hasTOMLDotNotationBytes reports whether fm contains any TOML dot-notation assignment line.
func hasTOMLDotNotationBytes(fm []byte) bool {
	rest := fm
	for len(rest) > 0 {
		line, next := nextLineBytes(rest)
		rest = next
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || trimmed[0] == '#' {
			continue
		}
		if isDotNotationAssignmentLine(trimmed) {
			return true
		}
	}
	return false
}

// hasTripleQuotes reports whether line contains TOML multiline string delimiters.
func hasTripleQuotes(line []byte) bool {
	return bytes.Contains(line, tripleDoubleQuoteBytes) || bytes.Contains(line, tripleSingleQuoteBytes)
}

// lineAssignsKey reports whether trimmed begins with key (bare or single/double quoted)
// followed by optional horizontal whitespace and '='.
func lineAssignsKey(trimmed, key []byte) bool {
	rest, ok := stripTOMLKeyPrefix(trimmed, key)
	if !ok {
		return false
	}
	i := 0
	for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
		i++
	}
	return i < len(rest) && rest[i] == '='
}

func stripTOMLKeyPrefix(trimmed, key []byte) ([]byte, bool) {
	if bytes.HasPrefix(trimmed, key) {
		return trimmed[len(key):], true
	}
	if len(trimmed) >= len(key)+2 && (trimmed[0] == '"' || trimmed[0] == '\'') && trimmed[len(key)+1] == trimmed[0] {
		if bytes.Equal(trimmed[1:1+len(key)], key) {
			return trimmed[len(key)+2:], true
		}
	}
	return nil, false
}

func hasUnbalancedBrackets(trimmed []byte) bool {
	return bytes.Count(trimmed, leftBracketBytes) != bytes.Count(trimmed, rightBracketBytes)
}

// extractTopLevelKeyLine scans TOML frontmatter before the first table header
// for a single-line assignment to key. Returns ambiguous=true when multiline
// strings or nested bracket literals require falling back to a full TOML parse.
func extractTopLevelKeyLine(fm, key []byte) (line []byte, found, ambiguous bool) {
	rest := fm
	for len(rest) > 0 {
		rawLine, next := nextLineBytes(rest)
		rest = next
		if hasTripleQuotes(rawLine) {
			return nil, false, true
		}
		trimmed := bytes.TrimSpace(rawLine)
		if len(trimmed) == 0 || trimmed[0] == '#' {
			continue
		}
		if hasUnbalancedBrackets(trimmed) {
			return nil, false, true
		}
		if trimmed[0] == '[' {
			if bytes.IndexByte(trimmed, ',') >= 0 {
				// Multiline nested array literal (e.g. `[1, 2],`) — not a table header.
				return nil, false, true
			}
			if _, ok := parseTableHeaderBytes(trimmed); !ok {
				return nil, false, true
			}
			// Reached the first table header; top-level keys cannot follow.
			return nil, false, false
		}
		if lineAssignsKey(trimmed, key) {
			return trimmed, true, false
		}
	}
	return nil, false, false
}

// extractTableKeyLine scans TOML frontmatter for a single-line assignment to key
// inside [tableName]. Returns ambiguous=true for multiline strings, inline tables,
// dotted keys, or quoted headers referencing tableName so callers fall back to full parsing.
func extractTableKeyLine(fm, tableName, key []byte) (line []byte, found, ambiguous bool) {
	inTargetTable := false
	rest := fm
	for len(rest) > 0 {
		rawLine, next := nextLineBytes(rest)
		rest = next
		if hasTripleQuotes(rawLine) {
			return nil, false, true
		}
		trimmed := bytes.TrimSpace(rawLine)
		if len(trimmed) == 0 || trimmed[0] == '#' {
			continue
		}
		if hasUnbalancedBrackets(trimmed) {
			return nil, false, true
		}
		if trimmed[0] == '[' {
			nextInTarget, hdrAmbiguous := classifyTargetTableHeader(trimmed, tableName)
			if hdrAmbiguous {
				return nil, false, true
			}
			inTargetTable = nextInTarget
			continue
		}
		if !inTargetTable {
			if lineMentionsTableAssignment(trimmed, tableName) {
				return nil, false, true
			}
			continue
		}
		if lineAssignsKey(trimmed, key) {
			return trimmed, true, false
		}
	}
	return nil, false, false
}

func classifyTargetTableHeader(trimmed, tableName []byte) (inTarget, ambiguous bool) {
	if bytes.IndexByte(trimmed, ',') >= 0 {
		return false, true
	}
	if bytes.HasPrefix(trimmed, doubleBracketPrefixBytes) {
		return false, false
	}
	hdr, ok := parseTableHeaderBytes(trimmed)
	if !ok {
		return false, true
	}
	hdrTrimmed := bytes.TrimSpace(hdr)
	if bytes.Equal(hdrTrimmed, tableName) {
		return true, false
	}
	if bytes.Contains(hdrTrimmed, tableName) && (bytes.IndexByte(hdrTrimmed, '"') >= 0 || bytes.IndexByte(hdrTrimmed, '\'') >= 0) {
		return false, true
	}
	return false, false
}

// lineMentionsTableAssignment detects top-level inline tables or dotted keys
// like `inventory = { ... }` or `inventory.container = ...`.
func lineMentionsTableAssignment(trimmed, tableName []byte) bool {
	rest, ok := stripTOMLKeyPrefix(trimmed, tableName)
	if !ok {
		return false
	}
	i := 0
	for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
		i++
	}
	return i < len(rest) && (rest[i] == '=' || rest[i] == '.')
}
