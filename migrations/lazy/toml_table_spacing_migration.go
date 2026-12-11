package lazy

import (
	"bytes"
	"strings"
)

type TOMLTableSpacingMigration struct{}

func NewTOMLTableSpacingMigration() *TOMLTableSpacingMigration {
	return &TOMLTableSpacingMigration{}
}

func (*TOMLTableSpacingMigration) SupportedTypes() []FrontmatterType {
	return []FrontmatterType{FrontmatterTOML}
}

func (*TOMLTableSpacingMigration) AppliesTo(content []byte) bool {
	fm := extractTOMLFrontmatterBytes(content)
	if len(fm) == 0 {
		return false
	}

	var prevTrimmed []byte
	lineIdx := 0
	rest := fm
	for len(rest) > 0 {
		line, next := nextLineBytes(rest)
		rest = next
		trimmed := bytes.TrimSpace(line)
		if tableHeaderBytesNeedsBlankLine(trimmed, prevTrimmed, lineIdx) {
			return true
		}
		prevTrimmed = trimmed
		lineIdx++
	}

	return false
}

func tableHeaderBytesNeedsBlankLine(trimmed, prevTrimmed []byte, lineIdx int) bool {
	tableName, ok := parseTableHeaderBytes(trimmed)
	if !ok {
		return false
	}
	if lineIdx == 0 || len(prevTrimmed) == 0 {
		return false
	}
	if prevTableName, prevOK := parseTableHeaderBytes(prevTrimmed); prevOK && isAncestorTablePathBytes(prevTableName, tableName) {
		return false
	}
	return true
}

func (*TOMLTableSpacingMigration) Apply(content []byte) ([]byte, error) {
	parts := splitTOMLContent(content)
	if len(parts) != tomlDelimiterLength {
		// Not proper TOML frontmatter format
		return content, nil
	}

	frontmatter := parts[1]
	transformedFrontmatter := addBlankLinesBeforeTables(frontmatter)

	// Reconstruct the content - parts[1] includes trailing newline, don't add extra
	result := tomlDelimiter + transformedFrontmatter + tomlDelimiter + newlineChar + parts[2]
	return []byte(result), nil
}

// needsBlankLineBefore returns true if there is a non-blank line immediately before line i.
func needsBlankLineBefore(lines []string, i int) bool {
	if i == 0 {
		return false
	}
	prevLineIndex := i - 1
	for prevLineIndex >= 0 && strings.TrimSpace(lines[prevLineIndex]) == "" {
		prevLineIndex--
	}
	return prevLineIndex >= 0 && prevLineIndex == i-1
}

// tableHeaderNeedsBlankLineBefore returns true if line i is a TOML table header
// that has a non-blank line immediately before it (i.e., it needs a blank line inserted).
//
// One exception: when the previous non-blank line is itself a table header that
// is an ancestor of this one (e.g. [wiki] immediately followed by [wiki.connectors]),
// we don't insert a blank line. pelletier/go-toml/v2 marshals nested empty parent
// tables as consecutive headers; inserting blank lines between them creates a
// write-loop because every connector write strips them again on re-marshal.
func tableHeaderNeedsBlankLineBefore(lines []string, i int) bool {
	trimmed := strings.TrimSpace(lines[i])
	tableName, ok := parseTableHeaderBytes([]byte(trimmed))
	if !ok {
		return false
	}
	if !needsBlankLineBefore(lines, i) {
		return false
	}
	// If the immediately-previous line is a table header that is an ancestor of
	// this one (parent or higher), skip the blank-line requirement.
	prevTrimmed := strings.TrimSpace(lines[i-1])
	if prevTableName, prevOK := parseTableHeaderBytes([]byte(prevTrimmed)); prevOK && isAncestorTablePathBytes(prevTableName, tableName) {
		return false
	}
	return true
}

func addBlankLinesBeforeTables(frontmatter string) string {
	lines := strings.Split(frontmatter, newlineChar)
	result := make([]string, 0, len(lines))

	for i, line := range lines {
		if tableHeaderNeedsBlankLineBefore(lines, i) {
			result = append(result, "")
		}
		result = append(result, line)
	}

	return strings.Join(result, newlineChar)
}
