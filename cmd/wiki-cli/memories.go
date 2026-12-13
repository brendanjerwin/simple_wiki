package main

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	acp "github.com/coder/acp-go-sdk"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
)

const (
	defaultMemoriesNotifyAttemptTimeout  = 5 * time.Second
	defaultMemoriesNotifyOverallDeadline = 15 * time.Second
	defaultMemoriesNotifyBaseBackoff     = 200 * time.Millisecond
	defaultMemoriesNotifyMaxBackoff      = 2 * time.Second
	defaultMemoriesNotifyMaxAttempts     = 4
	maxMemoryErrorRunes                  = 2000
	aguiActivityTypeMemoriesInjected     = "memories_injected"
)

// isSemanticSearchToolName reports whether a tool name refers to the wiki
// SearchService.SemanticSearch MCP tool under any canonical, server-prefixed,
// or omp-normalized naming scheme (e.g. "api_v1_SearchService_SemanticSearch",
// "wiki_api_v1_SearchService_SemanticSearch",
// "mcp__wiki_api_v_searchservice_semanticsearch",
// "xd://mcp__wiki_api_v1_searchservice_semanticsearch").
func isSemanticSearchToolName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	return lower == "semanticsearch" ||
		strings.HasSuffix(lower, "searchservice_semanticsearch") ||
		strings.HasSuffix(lower, "searchservice.semanticsearch") ||
		strings.HasSuffix(lower, "searchservice/semanticsearch")
}

type ompContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type ompResultDetails struct {
	MCPToolName string `json:"mcpToolName"`
	ServerName  string `json:"serverName"`
	IsError     *bool  `json:"isError"`
}

// ompToolResultEnvelope mirrors the JSON structure Pi/omp places in
// tool_execution_end.result (forwarded as ACP rawOutput by pi-acp).
type ompToolResultEnvelope struct {
	Content []ompContentBlock `json:"content"`
	Details *ompResultDetails `json:"details"`
}

func extractRawOutputText(rawOutput json.RawMessage) (text string, mcpToolName string, detailsIsErr bool) {
	if len(rawOutput) == 0 {
		return "", "", false
	}
	var env ompToolResultEnvelope
	if err := json.Unmarshal(rawOutput, &env); err == nil && (env.Content != nil || env.Details != nil) {
		if env.Details != nil {
			mcpToolName = env.Details.MCPToolName
			detailsIsErr = env.Details.IsError != nil && *env.Details.IsError
		}
		var parts []string
		for _, block := range env.Content {
			if block.Type == "text" {
				parts = append(parts, block.Text)
			}
		}
		return strings.Join(parts, "\n"), mcpToolName, detailsIsErr
	}
	var s string
	if err := json.Unmarshal(rawOutput, &s); err == nil {
		return s, "", false
	}
	trimmed := strings.TrimSpace(string(rawOutput))
	if trimmed == "" || trimmed == "null" {
		return "", "", false
	}
	return trimmed, "", false
}

func joinACPContentText(content []acp.ToolCallContent) string {
	var parts []string
	for _, block := range content {
		if block.Content != nil && block.Content.Content.Text != nil {
			parts = append(parts, block.Content.Content.Text.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// extractACPOutputText extracts the exact untruncated text handed to the model
// from an ACP tool call's rawOutput and content blocks, along with optional
// Pi/omp MCP metadata.
func extractACPOutputText(content []acp.ToolCallContent, rawOutput json.RawMessage) (text string, mcpToolName string, detailsIsErr bool) {
	text, mcpToolName, detailsIsErr = extractRawOutputText(rawOutput)
	if strings.TrimSpace(text) == "" && len(content) > 0 {
		text = joinACPContentText(content)
	}
	return text, mcpToolName, detailsIsErr
}

// extractQueryFromArgs extracts the "query" field from raw JSON tool arguments
// (which may be a JSON object or a JSON-encoded string containing an object).
func extractQueryFromArgs(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.Query != "" {
		return obj.Query
	}
	var encoded string
	if err := json.Unmarshal(raw, &encoded); err == nil && encoded != "" {
		if err := json.Unmarshal([]byte(encoded), &obj); err == nil {
			return obj.Query
		}
	}
	return ""
}

// extractMCPProxyCall parses a Pi-style `mcp` wrapper invocation
// ({"tool": "...SemanticSearch", "args": ...}) and reports whether it invokes
// SemanticSearch. Discovery calls ({"search": ...}, {"describe": ...}) return
// ok=false.
func extractMCPProxyCall(raw json.RawMessage) (tool string, query string, ok bool) {
	if len(raw) == 0 {
		return "", "", false
	}
	var proxy struct {
		Tool string          `json:"tool"`
		Args json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(raw, &proxy); err != nil {
		return "", "", false
	}
	if !isSemanticSearchToolName(proxy.Tool) {
		return "", "", false
	}
	return proxy.Tool, extractQueryFromArgs(proxy.Args), true
}

type semanticSearchResultWire struct {
	Identifier     string   `json:"identifier"`
	Title          string   `json:"title"`
	ChunkText      string   `json:"chunk_text"`
	ChunkTextCamel string   `json:"chunkText"`
	HeadingPath    []string `json:"heading_path"`
	HeadingPathCam []string `json:"headingPath"`
	HeadingSlug    string   `json:"heading_slug"`
	HeadingSlugCam string   `json:"headingSlug"`
	ChunkOrdinal   int      `json:"chunk_ordinal"`
	ChunkOrdCam    int      `json:"chunkOrdinal"`
	ChunkCount     int      `json:"chunk_count"`
	ChunkCountCam  int      `json:"chunkCount"`
	Score          float64  `json:"score"`
}

type semanticSearchResponseWire struct {
	Results         []semanticSearchResultWire `json:"results"`
	IndexReady      *bool                      `json:"index_ready"`
	IndexReadyCamel *bool                      `json:"indexReady"`
	Code            string                     `json:"code"`
	Message         string                     `json:"message"`
	Error           string                     `json:"error"`
}

// parseSemanticSearchPayload decodes the verbatim JSON text returned to the
// model by SearchService.SemanticSearch without truncating chunk text.
func parseSemanticSearchPayload(text string) ([]chatbuffer.MemorySearchResult, *bool, bool, string) {
	results := []chatbuffer.MemorySearchResult{}
	trimmed := strings.TrimSpace(text)

	if trimmed == "" {
		return results, nil, false, ""
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &top); err != nil {
		return results, nil, true, truncateRunes(trimmed, maxMemoryErrorRunes)
	}

	var wire semanticSearchResponseWire
	if err := json.Unmarshal([]byte(trimmed), &wire); err != nil {
		return results, nil, true, truncateRunes(trimmed, maxMemoryErrorRunes)
	}

	_, hasResults := top["results"]
	if !hasResults && (wire.Code != "" || wire.Message != "" || wire.Error != "") {
		return results, nil, true, formatMemoryError(trimmed)
	}

	results = make([]chatbuffer.MemorySearchResult, 0, len(wire.Results))
	for i, r := range wire.Results {
		chunkText := firstNonEmpty(r.ChunkText, r.ChunkTextCamel)
		title := firstNonEmpty(r.Title, r.Identifier)
		headingPath := r.HeadingPath
		if len(headingPath) == 0 {
			headingPath = r.HeadingPathCam
		}
		headingSlug := firstNonEmpty(r.HeadingSlug, r.HeadingSlugCam)
		chunkOrdinal := r.ChunkOrdinal
		if chunkOrdinal == 0 {
			chunkOrdinal = r.ChunkOrdCam
		}
		chunkCount := r.ChunkCount
		if chunkCount == 0 {
			chunkCount = r.ChunkCountCam
		}
		results = append(results, chatbuffer.MemorySearchResult{
			Rank:         i + 1,
			Identifier:   r.Identifier,
			Title:        title,
			Score:        r.Score,
			ChunkText:    chunkText,
			HeadingPath:  headingPath,
			HeadingSlug:  headingSlug,
			ChunkOrdinal: chunkOrdinal,
			ChunkCount:   chunkCount,
		})
	}

	indexReady := wire.IndexReady
	if indexReady == nil {
		indexReady = wire.IndexReadyCamel
	}
	return results, indexReady, false, ""
}

func firstNonEmpty(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}

func formatMemoryError(trimmed string) string {
	if trimmed == "" {
		return "SemanticSearch failed"
	}
	var errObj struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal([]byte(trimmed), &errObj); err == nil {
		switch {
		case errObj.Code != "" && errObj.Message != "":
			return errObj.Code + ": " + errObj.Message
		case errObj.Message != "":
			return errObj.Message
		case errObj.Error != "":
			return errObj.Error
		default:
			return truncateRunes(trimmed, maxMemoryErrorRunes)
		}
	}
	return truncateRunes(trimmed, maxMemoryErrorRunes)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

// extractMemorySearchCallFromACP checks whether a completed/failed ACP tool
// invocation was a SemanticSearch memory retrieval and returns its structured
// record without truncating chunk text.
func extractMemorySearchCallFromACP(
	toolCallID string,
	eventName string,
	trackedName string,
	rawArgs json.RawMessage,
	content []acp.ToolCallContent,
	rawOutput json.RawMessage,
	status acp.ToolCallStatus,
) (chatbuffer.MemorySearchCall, bool) {
	payloadText, mcpToolName, detailsIsErr := extractACPOutputText(content, rawOutput)
	failed := status == acp.ToolCallStatusFailed || detailsIsErr

	var matched bool
	var displayToolName string
	var query string

	if strings.EqualFold(strings.TrimSpace(eventName), "mcp") || strings.EqualFold(strings.TrimSpace(trackedName), "mcp") {
		if proxyTool, proxyQuery, ok := extractMCPProxyCall(rawArgs); ok {
			matched = true
			displayToolName = firstNonEmpty(mcpToolName, proxyTool)
			query = proxyQuery
		}
	}
	if !matched && (isSemanticSearchToolName(eventName) || isSemanticSearchToolName(trackedName) || isSemanticSearchToolName(mcpToolName)) {
		matched = true
		displayToolName = firstNonEmpty(mcpToolName, firstNonEmpty(eventName, trackedName))
		query = extractQueryFromArgs(rawArgs)
		if query == "" {
			if _, proxyQuery, ok := extractMCPProxyCall(rawArgs); ok {
				query = proxyQuery
			}
		}
	}

	if !matched {
		return chatbuffer.MemorySearchCall{}, false
	}

	if failed {
		return chatbuffer.MemorySearchCall{
			ToolCallID: toolCallID,
			ToolName:   displayToolName,
			Query:      query,
			Results:    []chatbuffer.MemorySearchResult{},
			IsError:    true,
			Error:      formatMemoryError(strings.TrimSpace(payloadText)),
		}, true
	}

	results, indexReady, errOut, errMsg := parseSemanticSearchPayload(payloadText)
	return chatbuffer.MemorySearchCall{
		ToolCallID: toolCallID,
		ToolName:   displayToolName,
		Query:      query,
		Results:    results,
		IndexReady: indexReady,
		IsError:    errOut,
		Error:      errMsg,
	}, true
}

// memorySearchCallsToProto converts chatbuffer MemorySearchCall values to proto.
func memorySearchCallsToProto(calls []chatbuffer.MemorySearchCall) []*apiv1.MemorySearchCall {
	out := make([]*apiv1.MemorySearchCall, len(calls))
	for i, c := range calls {
		results := make([]*apiv1.MemorySearchResult, len(c.Results))
		for j, r := range c.Results {
			results[j] = &apiv1.MemorySearchResult{
				Rank:         int32(r.Rank),
				Identifier:   r.Identifier,
				Title:        r.Title,
				Score:        r.Score,
				ChunkText:    r.ChunkText,
				HeadingPath:  append([]string(nil), r.HeadingPath...),
				HeadingSlug:  r.HeadingSlug,
				ChunkOrdinal: int32(r.ChunkOrdinal),
				ChunkCount:   int32(r.ChunkCount),
			}
		}
		var indexReady *bool
		if c.IndexReady != nil {
			v := *c.IndexReady
			indexReady = &v
		}
		out[i] = &apiv1.MemorySearchCall{
			ToolCallId: c.ToolCallID,
			ToolName:   c.ToolName,
			Query:      c.Query,
			Results:    results,
			IndexReady: indexReady,
			IsError:    c.IsError,
			Error:      c.Error,
		}
	}
	return out
}

// decodeAGUIMemoriesSnapshot parses an AG-UI ACTIVITY_SNAPSHOT content payload
// with activityType "memories_injected" into MemorySearchCall records.
func decodeAGUIMemoriesSnapshot(contentRaw json.RawMessage) ([]chatbuffer.MemorySearchCall, bool) {
	if len(contentRaw) == 0 {
		return nil, false
	}
	var payload struct {
		Calls []chatbuffer.MemorySearchCall `json:"calls"`
	}
	if err := json.Unmarshal(contentRaw, &payload); err != nil {
		return nil, false
	}
	return payload.Calls, true
}

// isRetryableMemoriesError reports whether err is a transient transport or
// server error worth retrying for SendMemoriesNotification.
func isRetryableMemoriesError(err error) bool {
	if err == nil {
		return false
	}
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		switch connectErr.Code() {
		case connect.CodeInvalidArgument,
			connect.CodeFailedPrecondition,
			connect.CodePermissionDenied,
			connect.CodeUnauthenticated,
			connect.CodeUnimplemented,
			connect.CodeNotFound,
			connect.CodeAlreadyExists:
			return false
		default:
			return true
		}
	}
	return true
}

func defaultSleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// retryMemoriesNotification invokes sendFn with an explicit per-attempt timeout,
// an overall deadline, and exponential-backoff retries with jitter.
func retryMemoriesNotification(
	parentCtx context.Context,
	sendFn func(context.Context) error,
	attemptTimeout time.Duration,
	overallDeadline time.Duration,
	baseBackoff time.Duration,
	maxBackoff time.Duration,
	maxAttempts int,
	jitterFn func() float64,
	sleepFn func(context.Context, time.Duration) error,
) error {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	if jitterFn == nil {
		jitterFn = rand.Float64
	}
	if sleepFn == nil {
		sleepFn = defaultSleepWithContext
	}

	overallCtx, overallCancel := context.WithTimeout(parentCtx, overallDeadline)
	defer overallCancel()

	var lastErr error
	backoff := baseBackoff
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if overallCtx.Err() != nil {
			if lastErr != nil {
				return lastErr
			}
			return overallCtx.Err()
		}

		attemptCtx, attemptCancel := context.WithTimeout(overallCtx, attemptTimeout)
		err := sendFn(attemptCtx)
		attemptCancel()
		if err == nil {
			return nil
		}
		lastErr = err

		if parentCtx.Err() != nil || overallCtx.Err() != nil || !isRetryableMemoriesError(err) {
			return err
		}
		if attempt == maxAttempts-1 {
			return err
		}

		// Equal jitter in [backoff/2, backoff] prevents thundering herds while
		// preserving monotonic exponential growth.
		j := jitterFn()
		if j < 0 {
			j = 0
		} else if j > 1 {
			j = 1
		}
		delay := time.Duration(float64(backoff) * (0.5 + 0.5*j))
		if sleepErr := sleepFn(overallCtx, delay); sleepErr != nil {
			return sleepErr
		}
		backoff *= 2
		if maxBackoff > 0 && backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
	return lastErr
}

// isNonEmptyJSONRaw reports whether raw contains meaningful non-empty JSON
// (not blank, null, or empty object/array).
func isNonEmptyJSONRaw(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	switch trimmed {
	case "", "null", "{}", "[]", `""`:
		return false
	default:
		return true
	}
}
