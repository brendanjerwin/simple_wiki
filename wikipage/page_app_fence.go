package wikipage

import (
	"encoding/base64"
	"fmt"
	"html"
	"strings"
)

// PageAppFenceInfo is the fence info-string that marks a page app program
// embedded in a page body. A body may carry at most one top-level page app.
const PageAppFenceInfo = "wiki-page-app"

// PageAppFenceOpen is the exact fence line a top-level page app program is wrapped in.
const PageAppFenceOpen = "```" + PageAppFenceInfo

const (
	inlinePageAppPlaceholderPrefix = "WIKIPAGEAPPINLINE"
	inlinePageAppPlaceholderSuffix = "END"
	openUITranscriptToken          = "{{transcript}}"
	openUITranscriptSentinel       = "WIKIPAGEAPPOPENUITRANSCRIPTTOKEN"
	fenceNewline                   = "\n"
	fenceClose                     = "```"
)

// ProtectOpenUITemplateTokens replaces non-Go OpenUI Lang placeholder tokens
// (such as MicButton's {{transcript}}) with safe sentinel text before Go
// text/template parsing or execution so they do not trigger template errors.
func ProtectOpenUITemplateTokens(body string) string {
	return strings.ReplaceAll(body, openUITranscriptToken, openUITranscriptSentinel)
}

// RestoreOpenUITemplateTokens restores placeholder sentinels created by
// ProtectOpenUITemplateTokens back to their literal OpenUI Lang tokens.
func RestoreOpenUITemplateTokens(body string) string {
	return strings.ReplaceAll(body, openUITranscriptSentinel, openUITranscriptToken)
}

// isInlinePageAppFenceOpen reports whether a right-trimmed line opens an
// inline embedded page app fence that flows with the surrounding page prose.
func isInlinePageAppFenceOpen(trimmed string) bool {
	return trimmed == fenceClose+"wiki-page-app inline" ||
		trimmed == fenceClose+"openui" ||
		trimmed == fenceClose+"openui-lang"
}

func inlinePageAppPlaceholder(index int) string {
	return fmt.Sprintf("%s%d%s", inlinePageAppPlaceholderPrefix, index, inlinePageAppPlaceholderSuffix)
}

// SplitPageAppFences separates a page app program from a page body.
//
// It returns (pageAppSource, proseRemainder, found):
//
//   - pageAppSource: the program text inside the fence (first fence wins;
//     subsequent fences are dropped, not rendered)
//   - proseRemainder: the body with ALL page app fences removed — this is what
//     goldmark renders, what search indexes, and what template executors
//     process (removal semantics, not bypass)
//   - found: whether a page app fence was present
//
// Fences are recognized by info-string exact match on "wiki-page-app" at line
// start; look-alikes ("wiki-page-apps") and ordinary code fences are left in
// the prose. An unterminated page app fence closes at end of body.
func SplitPageAppFences(body string) (source string, prose string, found bool) {
	var (
		sourceBuilder strings.Builder
		proseBuilder  strings.Builder
		fenceCount    int
	)
	inArtifact := false

	for _, line := range strings.Split(body, fenceNewline) {
		trimmed := strings.TrimRight(line, " \t\r")
		switch {
		case !inArtifact && trimmed == PageAppFenceOpen:
			found = true
			fenceCount++
			inArtifact = true
		case inArtifact && trimmed == fenceClose:
			inArtifact = false
		case inArtifact && fenceCount > 1:
			// A later page app fence: its content is never in prose and never
			// concatenated into the captured program (first fence wins).
		case inArtifact:
			sourceBuilder.WriteString(line)
			sourceBuilder.WriteByte('\n')
		default:
			proseBuilder.WriteString(line)
			proseBuilder.WriteByte('\n')
		}
	}

	// Rejoin without the trailing newline the split introduced per line, and
	// drop the page app source's final synthetic newline.
	source = strings.TrimSuffix(sourceBuilder.String(), fenceNewline)

	return source, strings.TrimSuffix(proseBuilder.String(), fenceNewline), found
}

// ExtractInlinePageAppFences extracts inline page app fences (`wiki-page-app inline`,
// `openui`, `openui-lang`) from body in document order and replaces each fence with
// a unique blank-line-bounded placeholder token so Go templates and goldmark leave
// the exact document position intact. Top-level `wiki-page-app` fences and ordinary
// code fences are left untouched.
func ExtractInlinePageAppFences(body string) (fences []string, withPlaceholders string) {
	var (
		out         strings.Builder
		fenceBuf    strings.Builder
		inInline    bool
		inOtherCode bool
	)

	for _, line := range strings.Split(body, fenceNewline) {
		trimmed := strings.TrimRight(line, " \t\r")
		switch {
		case !inInline && !inOtherCode && isInlinePageAppFenceOpen(trimmed):
			inInline = true
			fenceBuf.Reset()
		case inInline && trimmed == fenceClose:
			idx := len(fences)
			fences = append(fences, strings.TrimSuffix(fenceBuf.String(), fenceNewline))
			inInline = false
			out.WriteString(fenceNewline + inlinePageAppPlaceholder(idx) + fenceNewline + fenceNewline)
		case inInline:
			fenceBuf.WriteString(line)
			fenceBuf.WriteByte('\n')
		case !inOtherCode && strings.HasPrefix(trimmed, fenceClose):
			inOtherCode = true
			out.WriteString(line)
			out.WriteByte('\n')
		case inOtherCode && trimmed == fenceClose:
			inOtherCode = false
			out.WriteString(line)
			out.WriteByte('\n')
		default:
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}

	if inInline {
		idx := len(fences)
		fences = append(fences, strings.TrimSuffix(fenceBuf.String(), fenceNewline))
		out.WriteString(fenceNewline + inlinePageAppPlaceholder(idx) + fenceNewline)
	}

	return fences, strings.TrimSuffix(out.String(), fenceNewline)
}

// StripInlinePageAppFences removes all inline page app fences from body,
// returning only the surrounding prose (used for template validation and
// search/hashtag indexing).
func StripInlinePageAppFences(body string) string {
	fences, withPlaceholders := ExtractInlinePageAppFences(body)
	if len(fences) == 0 {
		return body
	}
	return StripInlinePageAppPlaceholders(withPlaceholders, len(fences))
}

// StripInlinePageAppPlaceholders removes placeholder tokens produced by
// ExtractInlinePageAppFences from text.
func StripInlinePageAppPlaceholders(text string, count int) string {
	out := text
	for i := range count {
		out = strings.ReplaceAll(out, inlinePageAppPlaceholder(i), "")
	}
	return out
}

// InjectInlinePageAppHosts replaces each inline placeholder in renderedHTML
// with an inline <wiki-page-app-host> custom element carrying the base64-encoded
// OpenUI Lang program source.
func InjectInlinePageAppHosts(renderedHTML string, pageIdentifier string, fences []string) string {
	if len(fences) == 0 {
		return renderedHTML
	}
	escapedPage := html.EscapeString(pageIdentifier)
	out := renderedHTML
	for i, src := range fences {
		placeholder := inlinePageAppPlaceholder(i)
		encoded := base64.StdEncoding.EncodeToString([]byte(src))
		hostTag := fmt.Sprintf(`<wiki-page-app-host page="%s" inline="true" data-source-b64="%s"></wiki-page-app-host>`, escapedPage, encoded)
		out = strings.ReplaceAll(out, "<p>"+placeholder+"</p>", hostTag)
		out = strings.ReplaceAll(out, placeholder, hostTag)
	}
	return out
}
