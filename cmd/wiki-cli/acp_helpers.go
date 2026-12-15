package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	acp "github.com/coder/acp-go-sdk"
)

const (
	errTerminalAccessUnavailable = "terminal access not available"

	// Structured log field keys shared across wiki-cli daemons and adapters.
	logKeyPage   = "page"
	logKeyAction = "action"
	logKeyError  = "error"

	// toolDetailMaxLen bounds the live detail line so a chatty tool input cannot
	// blow out the chat layout.
	toolDetailMaxLen = 140

	// maxToolPayloadBytes bounds serialized tool input/output payloads for UI inspection.
	maxToolPayloadBytes = 16 * 1024
)

// acpAgent provides session and prompt capabilities.
// Extracted from *acp.ClientSideConnection for testability.
type acpAgent interface {
	Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error)
	NewSession(context.Context, acp.NewSessionRequest) (acp.NewSessionResponse, error)
	Prompt(context.Context, acp.PromptRequest) (acp.PromptResponse, error)
}

// acpEphemeralConn is the minimal ACP connection surface needed by ephemeral
// agent paths (A2A one-shot tasks and scheduled turns). Defining it as an
// interface lets tests inject a lightweight fake without standing up a real
// agent process.
type acpEphemeralConn interface {
	Prompt(context.Context, acp.PromptRequest) (acp.PromptResponse, error)
	Done() <-chan struct{}
}

// isAgentErrorStop reports whether the ACP stop reason indicates a model-side
// failure rather than a normal turn completion. The empty string is treated as
// success to remain compatible with agents that omit the field.
func isAgentErrorStop(r acp.StopReason) bool {
	switch r {
	case acp.StopReasonEndTurn, acp.StopReasonMaxTokens, acp.StopReasonMaxTurnRequests,
		acp.StopReasonRefusal, acp.StopReasonCancelled, "":
		return false
	default:
		return true
	}
}

// isPiAcpNotification reports whether an ACP session update carries the
// pi-acp UI notification envelope (`_meta.piAcp.notify`), emitted by pi
// extensions (such as pi-a2a-adaptor) rather than the assistant model.
func isPiAcpNotification(meta acp.Meta) bool {
	if len(meta) == 0 {
		return false
	}
	rawPiAcp, ok := meta["piAcp"]
	if !ok || len(rawPiAcp) == 0 {
		return false
	}
	var payload struct {
		Notify json.RawMessage `json:"notify"`
	}
	if err := json.Unmarshal(rawPiAcp, &payload); err != nil {
		return false
	}
	trimmed := strings.TrimSpace(string(payload.Notify))
	return trimmed != "" && trimmed != "null"
}

// nonAlphanumeric matches runs of characters disallowed in systemd unit suffixes.
var nonAlphanumeric = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// sanitizeUnitName converts an identifier into a valid systemd unit name suffix.
func sanitizeUnitName(name string) string {
	return nonAlphanumeric.ReplaceAllString(name, "-")
}

// isSystemdAvailable checks if systemd is the init system.
func isSystemdAvailable() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

// toolCallDetail builds a concise one-line "what's happening" detail for a tool
// call, drawing on whatever ACP provides. The agent's title is often a generic
// category (e.g. "mcp"), so the detail surfaces the specifics: the affected file
// location, else the tool input (command/query/args), else the tool output.
func toolCallDetail(locations []acp.ToolCallLocation, rawInput any, content []acp.ToolCallContent, rawOutput any) string {
	if len(locations) > 0 {
		loc := locations[0]
		if loc.Line != nil {
			return fmt.Sprintf("%s:%d", loc.Path, *loc.Line)
		}
		return loc.Path
	}

	if summary := rawInputSummary(rawInput); summary != "" {
		return summary
	}

	if summary := contentSummary(content); summary != "" {
		return summary
	}

	return compactValue(rawOutput)
}

// rawInputSummary renders a compact, single-line summary of an ACP tool call's
// raw input. pi-acp wraps MCP calls in an envelope — {"tool": "<name>", "args":
// "<json>"} for a call and {"search": "<query>"} for a tool search — so those
// are surfaced specifically (naming the actual tool + its arguments). Otherwise
// a well-known identifying field (command, query, path, …) is used, falling back
// to the compact JSON of the whole input.
func rawInputSummary(rawInput any) string {
	encoded, err := json.Marshal(rawInput)
	if err != nil || rawInput == nil {
		return ""
	}

	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		return compactValue(rawInput)
	}

	// pi-acp MCP envelope: the real tool name + args live under nested keys.
	if tool, ok := stringField(fields, "tool"); ok {
		if args, ok := stringField(fields, "args"); ok {
			return truncate(collapseWhitespace(tool+" "+args), toolDetailMaxLen)
		}
		return truncate(collapseWhitespace(tool), toolDetailMaxLen)
	}
	if search, ok := stringField(fields, "search"); ok {
		return truncate(collapseWhitespace("search "+search), toolDetailMaxLen)
	}

	for _, key := range []string{"command", "file_path", "path", "query", "pattern", "url", "prompt", "description", "identifier", "name", "page", "title"} {
		if value, ok := stringField(fields, key); ok {
			return truncate(collapseWhitespace(value), toolDetailMaxLen)
		}
	}

	return compactValue(rawInput)
}

// stringField returns a trimmed non-empty string value for key, or ("", false).
func stringField(fields map[string]any, key string) (string, bool) {
	value, ok := fields[key].(string)
	if !ok {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	return value, true
}

// contentSummary returns a one-line summary of the first meaningful tool-output
// content block (text or a diff's path).
func contentSummary(content []acp.ToolCallContent) string {
	for _, block := range content {
		if block.Content != nil && block.Content.Content.Text != nil {
			if text := strings.TrimSpace(block.Content.Content.Text.Text); text != "" {
				return truncate(collapseWhitespace(text), toolDetailMaxLen)
			}
		}
		if block.Diff != nil && strings.TrimSpace(block.Diff.Path) != "" {
			return block.Diff.Path
		}
	}
	return ""
}

// compactValue renders any value as a single-line, truncated JSON string,
// returning "" for nil/empty values so it doesn't surface noise like "{}".
func compactValue(value any) string {
	if value == nil {
		return ""
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	flattened := collapseWhitespace(string(encoded))
	switch flattened {
	case "", "{}", "[]", "null", `""`:
		return ""
	default:
		return truncate(flattened, toolDetailMaxLen)
	}
}

// collapseWhitespace flattens a value to a single line for the detail row.
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// marshalBoundedToolPayload serializes a tool input or output payload into a
// bounded string (at most maxBytes bytes) for chat tool-call inspection.
func marshalBoundedToolPayload(v any, maxBytes int) string {
	if v == nil || maxBytes <= 0 {
		return ""
	}
	var out string
	switch typed := v.(type) {
	case string:
		out = strings.TrimSpace(typed)
	case json.RawMessage:
		out = strings.TrimSpace(string(typed))
	default:
		b, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		out = string(b)
	}
	if out == "" || out == "null" || out == "{}" || out == "[]" {
		return ""
	}
	return truncate(out, maxBytes)
}

// extractToolResultText extracts a bounded text or JSON result from ACP tool
// call outputs (preferring rawOutput, falling back to text content blocks).
func extractToolResultText(content []acp.ToolCallContent, rawOutput any, maxBytes int) string {
	if s := marshalBoundedToolPayload(rawOutput, maxBytes); s != "" {
		return s
	}
	var parts []string
	for _, block := range content {
		if block.Content != nil && block.Content.Content.Text != nil {
			if txt := strings.TrimSpace(block.Content.Content.Text.Text); txt != "" {
				parts = append(parts, txt)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return truncate(strings.Join(parts, "\n"), maxBytes)
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "..."
}

func permissionCancelledResponse() acp.RequestPermissionResponse {
	return acp.RequestPermissionResponse{
		Outcome: acp.RequestPermissionOutcome{
			Cancelled: &acp.RequestPermissionOutcomeCancelled{},
		},
	}
}

func permissionSelectedResponse(optionID acp.PermissionOptionId) acp.RequestPermissionResponse {
	return acp.RequestPermissionResponse{
		Outcome: acp.RequestPermissionOutcome{
			Selected: &acp.RequestPermissionOutcomeSelected{OptionId: optionID},
		},
	}
}

// prefixWriter wraps an *os.File and prefixes each line with a tag.
type prefixWriter struct {
	w      *os.File
	prefix string
	buf    []byte
}

func newPrefixWriter(w *os.File, tag string) *prefixWriter {
	return &prefixWriter{
		w:      w,
		prefix: "[" + tag + "] ",
	}
}

func (pw *prefixWriter) Write(p []byte) (int, error) {
	pw.buf = append(pw.buf, p...)

	for {
		idx := bytes.IndexByte(pw.buf, '\n')
		if idx < 0 {
			break
		}

		line := pw.buf[:idx+1]
		if _, err := fmt.Fprint(pw.w, pw.prefix+string(line)); err != nil {
			return 0, err
		}
		pw.buf = pw.buf[idx+1:]
	}

	return len(p), nil
}
