package agui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/chatattachment"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	defaultHarnessMemoryLimit            = 5
	defaultHarnessMemoryMaxChunksPerPage = 2
	defaultHarnessMemoryAttemptTimeout   = 3 * time.Second
	defaultHarnessMemoryOverallBudget    = 5 * time.Second
	defaultHarnessMemoryBaseBackoff      = 150 * time.Millisecond
	defaultHarnessMemoryMaxBackoff       = 300 * time.Millisecond
	defaultHarnessMemoryMaxAttempts      = 2
	maxHarnessMemoryErrorRunes           = 2000

	maxHarnessAttachmentsPerMessage = 5
	maxHarnessAttachmentBytes       = 5 * 1024 * 1024 // 5 MiB per image

	harnessMemoriesHeading = "## Injected Wiki Memories"
	harnessMemoriesIntro   = "The wiki harness automatically searched the wiki for context relevant to this user message and inserted the top matching chunks below:"
	harnessHeadingPathSep  = " › "
	markdownParagraphBreak = "\n\n"
)

var harnessAttachmentURLPattern = regexp.MustCompile(`/api/chat-attachments/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`)

// SemanticSearcher runs in-process semantic search respecting caller identity in ctx.
type SemanticSearcher interface {
	SemanticSearch(ctx context.Context, req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error)
}

// AttachmentGetter fetches transiently stored chat attachments by UUID.
type AttachmentGetter interface {
	Get(id string) (*chatattachment.Attachment, error)
}

// ChatContextReader reads persisted agent.chat_context for a page.
type ChatContextReader interface {
	Read(page string) (*apiv1.ChatContext, error)
}

func chatContextToSnapshot(chatCtx *apiv1.ChatContext) map[string]any {
	out := make(map[string]any)
	if chatCtx.LastConversationSummary != "" {
		out["last_conversation_summary"] = chatCtx.LastConversationSummary
	}
	if len(chatCtx.UserGoals) > 0 {
		out["user_goals"] = chatCtx.UserGoals
	}
	if len(chatCtx.PendingItems) > 0 {
		out["pending_items"] = chatCtx.PendingItems
	}
	if chatCtx.KeyContext != "" {
		out["key_context"] = chatCtx.KeyContext
	}
	return out
}

// InjectedMemoryChunk is one ranked wiki chunk inserted into a turn before inference.
type InjectedMemoryChunk struct {
	Rank         int      `json:"rank"`
	Identifier   string   `json:"identifier"`
	Title        string   `json:"title"`
	Score        float64  `json:"score"`
	ChunkText    string   `json:"chunkText"`
	HeadingPath  []string `json:"headingPath,omitempty"`
	HeadingSlug  string   `json:"headingSlug,omitempty"`
	ChunkOrdinal int      `json:"chunkOrdinal,omitempty"`
	ChunkCount   int      `json:"chunkCount,omitempty"`
}

// InjectedMemoriesPayload is the canonical single source of truth for one
// interactive turn's harness-inserted memories (both prompt injection and the
// AG-UI ACTIVITY_SNAPSHOT "memories_injected" disclosure derive from it).
type InjectedMemoriesPayload struct {
	Query      string                `json:"query"`
	Chunks     []InjectedMemoryChunk `json:"chunks"`
	IndexReady *bool                 `json:"indexReady,omitempty"`
	IsError    bool                  `json:"isError"`
	Error      string                `json:"error,omitempty"`
}

// ToActivityContent returns the JSON-serializable AG-UI ACTIVITY_SNAPSHOT
// content map for activityType "memories_injected".
func (p *InjectedMemoriesPayload) ToActivityContent() map[string]any {
	chunks := p.Chunks
	if chunks == nil {
		chunks = []InjectedMemoryChunk{}
	}
	content := map[string]any{
		"query":   p.Query,
		"chunks":  chunks,
		"isError": p.IsError,
	}
	if p.IndexReady != nil {
		content["indexReady"] = *p.IndexReady
	}
	if p.Error != "" {
		content["error"] = p.Error
	}
	return content
}

// FormatPromptBlock renders the exact harness-inserted memories as a compact
// markdown section. Returns "" when retrieval failed or returned zero chunks.
func (p *InjectedMemoriesPayload) FormatPromptBlock() string {
	if p == nil || p.IsError || len(p.Chunks) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(harnessMemoriesHeading)
	sb.WriteString(markdownParagraphBreak)
	sb.WriteString(harnessMemoriesIntro)

	for _, chunk := range p.Chunks {
		sb.WriteString(markdownParagraphBreak)
		title := chunk.Title
		if title == "" {
			title = chunk.Identifier
		}
		_, _ = fmt.Fprintf(&sb, "### %d. %s", chunk.Rank, title)
		if chunk.Identifier != "" {
			_, _ = fmt.Fprintf(&sb, " (`%s`)", chunk.Identifier)
		}
		if len(chunk.HeadingPath) > 0 {
			sb.WriteString(" — ")
			sb.WriteString(strings.Join(chunk.HeadingPath, harnessHeadingPathSep))
		}
		sb.WriteString(markdownParagraphBreak)
		sb.WriteString(chunk.ChunkText)
	}
	return sb.String()
}

// TurnHarness builds pre-inference AG-UI run context directly in-process inside
// simple_wiki: pre-inference SemanticSearch memories under the sending user's
// identity, page continuity notes (agent.chat_context), transcript handoff, and
// multimodal image attachment resolution.
type TurnHarness struct {
	searcher       SemanticSearcher
	contextReader  ChatContextReader
	attachments    AttachmentGetter
	searchSchedule RetrySchedule
	limit          int
	maxPerPage     int
}

// NewTurnHarness constructs a TurnHarness. All dependencies are optional (nil
// disables that enrichment cleanly without failing turns).
func NewTurnHarness(
	searcher SemanticSearcher,
	contextReader ChatContextReader,
	attachments AttachmentGetter,
) *TurnHarness {
	return &TurnHarness{
		searcher:      searcher,
		contextReader: contextReader,
		attachments:   attachments,
		searchSchedule: RetrySchedule{
			AttemptTimeout:  defaultHarnessMemoryAttemptTimeout,
			OverallDeadline: defaultHarnessMemoryOverallBudget,
			BaseBackoff:     defaultHarnessMemoryBaseBackoff,
			MaxBackoff:      defaultHarnessMemoryMaxBackoff,
			MaxAttempts:     defaultHarnessMemoryMaxAttempts,
		},
		limit:      defaultHarnessMemoryLimit,
		maxPerPage: defaultHarnessMemoryMaxChunksPerPage,
	}
}

// SearchMemories executes pre-inference SemanticSearch using the caller's ctx
// (preserving Tailscale user identity for live wiki.authorization checks).
// Returns nil when semantic search is unwired or query is blank; errors never
// abort the turn and instead yield an errored payload for transparent disclosure.
func (h *TurnHarness) SearchMemories(ctx context.Context, query string) *InjectedMemoriesPayload {
	if h == nil || h.searcher == nil || strings.TrimSpace(query) == "" {
		return nil
	}

	var resp *apiv1.SemanticSearchResponse
	err := h.searchSchedule.Run(ctx, isRetryableSemanticSearchErr, func(attemptCtx context.Context) error {
		r, callErr := h.searcher.SemanticSearch(attemptCtx, &apiv1.SemanticSearchRequest{
			Query:            query,
			Limit:            int32(h.limit),
			MaxChunksPerPage: int32(h.maxPerPage),
		})
		if callErr != nil {
			return callErr
		}
		resp = r
		return nil
	})
	if err != nil {
		return &InjectedMemoriesPayload{
			Query:   query,
			Chunks:  []InjectedMemoryChunk{},
			IsError: true,
			Error:   truncateRunes(err.Error(), maxHarnessMemoryErrorRunes),
		}
	}

	return normalizeMemoriesResponse(query, resp, h.limit, h.maxPerPage)
}

func isRetryableSemanticSearchErr(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if st, ok := status.FromError(err); ok {
		switch st.Code() {
		case codes.InvalidArgument,
			codes.FailedPrecondition,
			codes.PermissionDenied,
			codes.Unauthenticated,
			codes.Unimplemented,
			codes.NotFound:
			return false
		default:
			return true
		}
	}
	return true
}

func normalizeMemoriesResponse(query string, resp *apiv1.SemanticSearchResponse, maxResults, maxPerPage int) *InjectedMemoriesPayload {
	selected := make([]InjectedMemoryChunk, 0, min(len(resp.GetResults()), maxResults))
	perPage := make(map[string]int)

	for _, r := range resp.GetResults() {
		if r == nil || len(selected) >= maxResults {
			break
		}
		id := r.GetIdentifier()
		if id != "" && perPage[id] >= maxPerPage {
			continue
		}
		if id != "" {
			perPage[id]++
		}
		title := r.GetTitle()
		if title == "" {
			title = id
		}
		selected = append(selected, InjectedMemoryChunk{
			Rank:         len(selected) + 1,
			Identifier:   id,
			Title:        title,
			Score:        float64(r.GetScore()),
			ChunkText:    r.GetChunkText(),
			HeadingPath:  append([]string(nil), r.GetHeadingPath()...),
			HeadingSlug:  r.GetHeadingSlug(),
			ChunkOrdinal: int(r.GetChunkOrdinal()),
			ChunkCount:   int(r.GetChunkCount()),
		})
	}

	var indexReady *bool
	if resp != nil {
		ready := resp.GetIndexReady()
		indexReady = &ready
	}
	return &InjectedMemoriesPayload{
		Query:      query,
		Chunks:     selected,
		IndexReady: indexReady,
		IsError:    false,
	}
}

// ReadContinuityNotes reads the page's persisted agent.chat_context and formats
// it as a compact markdown block for turn-1 session continuity. Returns "" when
// no continuity notes exist or contextReader is unwired.
func (h *TurnHarness) ReadContinuityNotes(page string) string {
	if h == nil || h.contextReader == nil {
		return ""
	}
	return formatPageContinuityContext(h.contextReader, page)
}

// ReadStateSnapshot reads the page's persisted agent.chat_context into a
// JSON-serializable map for AG-UI STATE_SNAPSHOT events. Returns nil when empty.
func (h *TurnHarness) ReadStateSnapshot(page string) map[string]any {
	if h == nil || h.contextReader == nil {
		return nil
	}
	chatCtx, err := h.contextReader.Read(page)
	if err != nil || chatCtx == nil {
		return nil
	}
	snapshot := chatContextToSnapshot(chatCtx)
	if len(snapshot) == 0 {
		return nil
	}
	return snapshot
}

// BuildContextItems builds the AG-UI RunAgentInput.Context items for a turn:
// multiplayer instructions, optional turn-1 page continuity notes, optional
// agent-switch transcript handoff, and per-turn harness memories.
func (*TurnHarness) BuildContextItems(
	page string,
	continuityNotes string,
	handoffTranscript string,
	memories *InjectedMemoriesPayload,
) []agui.ContextItem {
	items := []agui.ContextItem{
		{
			Description: "Wiki Interactive Multiplayer Chat",
			Value: fmt.Sprintf(
				"You are in an interactive multiplayer chat session on wiki page %q. "+
					"Each user message is prefixed with [Name]: to identify the speaker. "+
					"Multiple distinct humans may participate; address users by name and keep responses concise and conversational.",
				page,
			),
		},
	}

	if strings.TrimSpace(handoffTranscript) != "" {
		items = append(items, agui.ContextItem{
			Description: "Recent chat transcript (handed off from previous agent on this page)",
			Value:       handoffTranscript,
		})
	}

	if strings.TrimSpace(continuityNotes) != "" {
		items = append(items, agui.ContextItem{
			Description: "Page Continuity Notes (agent.chat_context)",
			Value:       continuityNotes,
		})
	}

	if memBlock := memories.FormatPromptBlock(); memBlock != "" {
		items = append(items, agui.ContextItem{
			Description: "Injected Wiki Memories",
			Value:       memBlock,
		})
	}

	return items
}

func formatPageContinuityContext(reader ChatContextReader, page string) string {
	ctxData, err := reader.Read(page)
	if err != nil {
		slog.Warn("agui harness: failed reading page chat_context", "page", page, "error", err)
		return ""
	}
	if ctxData == nil {
		return ""
	}
	hasSummary := ctxData.GetLastConversationSummary() != "" ||
		len(ctxData.GetUserGoals()) > 0 ||
		len(ctxData.GetPendingItems()) > 0 ||
		ctxData.GetKeyContext() != ""

	var sb strings.Builder
	if hasSummary {
		raw, mErr := json.MarshalIndent(struct {
			LastConversationSummary string   `json:"last_conversation_summary,omitempty"`
			UserGoals               []string `json:"user_goals,omitempty"`
			PendingItems            []string `json:"pending_items,omitempty"`
			KeyContext              string   `json:"key_context,omitempty"`
		}{
			LastConversationSummary: ctxData.GetLastConversationSummary(),
			UserGoals:               ctxData.GetUserGoals(),
			PendingItems:            ctxData.GetPendingItems(),
			KeyContext:              ctxData.GetKeyContext(),
		}, "", "  ")
		if mErr == nil {
			sb.WriteString("```json\n")
			sb.WriteString(string(raw))
			sb.WriteString("\n```")
		}
	}

	entries := ctxData.GetBackgroundActivity()
	if len(entries) > 0 {
		if sb.Len() > 0 {
			sb.WriteString(markdownParagraphBreak)
		}
		sb.WriteString("### Recent Background Activity\n")
		for i := len(entries) - 1; i >= 0; i-- {
			e := entries[i]
			ts := ""
			if e.GetTimestamp() != nil {
				ts = e.GetTimestamp().AsTime().Format("2006-01-02 15:04 MST")
			}
			_, _ = fmt.Fprintf(&sb, "- **%s** [%s] %s — %s\n", e.GetScheduleId(), e.GetStatus().String(), ts, e.GetSummary())
		}
	}
	return sb.String()
}

// BuildUserMessage constructs an AG-UI user Message, attaching up to 5 image
// attachments referenced by /api/chat-attachments/<uuid> as multimodal binary
// content parts directly from the in-process ChatAttachmentStore.
func (h *TurnHarness) BuildUserMessage(msgID, senderName, content string) agui.Message {
	msg := agui.Message{
		ID:      msgID,
		Role:    agui.RoleUser,
		Content: content,
		Name:    senderName,
	}
	if h == nil || h.attachments == nil {
		return msg
	}

	matches := harnessAttachmentURLPattern.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return msg
	}
	if len(matches) > maxHarnessAttachmentsPerMessage {
		matches = matches[:maxHarnessAttachmentsPerMessage]
	}

	var imageParts []agui.ContentPart
	for _, m := range matches {
		att, err := h.attachments.Get(m[1])
		if err != nil {
			slog.Warn("agui harness: skipping unreadable attachment", "attachment_id", m[1], "error", err)
			continue
		}
		if len(att.Data) > maxHarnessAttachmentBytes || !strings.HasPrefix(att.MIMEType, "image/") {
			continue
		}
		imageParts = append(imageParts, agui.ContentPart{
			Type:     agui.ContentPartTypeBinary,
			MimeType: att.MIMEType,
			Data:     base64.StdEncoding.EncodeToString(att.Data),
			Filename: att.Filename,
		})
	}
	if len(imageParts) == 0 {
		return msg
	}

	parts := make([]agui.ContentPart, 0, 1+len(imageParts))
	parts = append(parts, agui.ContentPart{
		Type: agui.ContentPartTypeText,
		Text: content,
	})
	parts = append(parts, imageParts...)
	msg.ContentParts = parts
	return msg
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
