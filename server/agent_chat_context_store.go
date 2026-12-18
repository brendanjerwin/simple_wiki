package server

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// BackgroundActivityMax is the maximum number of background-activity entries
// retained per page. The list is a ring buffer; older entries drop when the
// cap is exceeded so the chat preamble stays bounded.
const BackgroundActivityMax = 50

const agentChatContextKey = "chat_context"

// SystemdScheduleIDPrefix is the prefix that marks a schedule_id as belonging
// to a systemd one-shot task rather than a wiki-native cron schedule.
// Callers using this prefix bypass the existing-entry lookup and create a new
// activity entry directly, since systemd tasks have no wiki-managed RUNNING
// transition to seed an entry beforehand.
const SystemdScheduleIDPrefix = "systemd:"

// SummaryTargetNotFoundError is returned by AppendBackgroundActivitySummary
// when no recent background-activity entry matches the supplied schedule_id.
// Indicates the agent called the summary tool out of order (e.g. before the
// schedule fired) or after the entry rolled out of the ring buffer.
type SummaryTargetNotFoundError struct {
	Page       string
	ScheduleID string
}

// Error implements error.
func (e *SummaryTargetNotFoundError) Error() string {
	return fmt.Sprintf("no recent background-activity entry for schedule %q on page %q", e.ScheduleID, e.Page)
}

// AgentChatContextStore owns reads and writes of the agent.chat_context
// subtree on each page. Like AgentScheduleStore, it is the only legal
// write-path for that namespace; the generic Frontmatter API rejects writes.
//
// All mutating methods use ModifyFrontMatterAndMarkdown so the read, mutation,
// and write-back happen under the page's canonical lock. This closes the
// read-modify-write race described in issue #1420.
type AgentChatContextStore struct {
	pages agentChatContextPagesStore
}

// NewAgentChatContextStore constructs a chat-context store on top of the
// supplied page accessor.
func NewAgentChatContextStore(pages agentChatContextPagesStore) *AgentChatContextStore {
	return &AgentChatContextStore{pages: pages}
}

// Read returns the stored ChatContext for a page. A page with no chat context
// returns an empty (non-nil) ChatContext and no error so callers can always
// dereference fields safely.
func (s *AgentChatContextStore) Read(page string) (*apiv1.ChatContext, error) {
	_, fm, err := s.pages.ReadFrontMatter(wikipage.PageIdentifier(page))
	if err != nil {
		return nil, fmt.Errorf(errReadFrontmatterFmt, page, err)
	}
	return decodeChatContext(fm)
}

// UpdateMerge deep-merges the supplied ChatContext into the stored one and
// returns the merged result.
//
// Merge semantics:
//   - Scalar string fields (last_conversation_summary, key_context) replace
//     when the update sets them; an empty update string leaves the prior
//     value alone.
//   - Repeated string fields (user_goals, pending_items) are unioned; the
//     order of first appearance is preserved.
//   - background_activity is a ring buffer managed by the
//     AppendBackgroundActivity* helpers and is NOT touched by UpdateMerge.
//   - last_updated is server-stamped on every call.
func (s *AgentChatContextStore) UpdateMerge(page string, update *apiv1.ChatContext) (*apiv1.ChatContext, error) {
	return s.update(page, update, unionArrays)
}

// ReplaceArrays behaves like UpdateMerge for scalar fields, but replaces the
// stored repeated string fields (user_goals, pending_items) with the incoming
// values verbatim instead of unioning them. An empty incoming slice clears the
// stored field, which is how stale entries get pruned.
//
// background_activity is a ring buffer managed by the AppendBackgroundActivity*
// helpers and is NOT touched. last_updated is server-stamped on every call.
func (s *AgentChatContextStore) ReplaceArrays(page string, update *apiv1.ChatContext) (*apiv1.ChatContext, error) {
	return s.update(page, update, replaceArrays)
}

// update applies mergeChatContext inside a frontmatter-modify transaction,
// combining the stored repeated fields with the incoming ones according to
// arrays. Callers reach it through UpdateMerge or ReplaceArrays, which name the
// policy they want; a policy function rather than a boolean keeps the call site
// stating its intent instead of passing a control flag.
func (s *AgentChatContextStore) update(page string, update *apiv1.ChatContext, arrays arrayPolicy) (*apiv1.ChatContext, error) {
	if update == nil {
		return nil, errors.New("update is required")
	}

	var merged *apiv1.ChatContext
	err := s.pages.ModifyFrontMatterAndMarkdown(wikipage.PageIdentifier(page), func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		existing, decErr := decodeChatContext(fm)
		if decErr != nil {
			return nil, md, decErr
		}
		merged = mergeChatContext(existing, update, arrays)
		merged.LastUpdated = timestamppb.New(time.Now().UTC())
		if wErr := writeChatContext(fm, merged); wErr != nil {
			return nil, md, wErr
		}
		return fm, md, nil
	}, wikipage.AnonymousIdentity)
	if err != nil {
		return nil, fmt.Errorf(errWriteFrontmatterFmt, page, err)
	}
	return merged, nil
}

// AppendBackgroundActivityAutomatic adds a new BackgroundActivityEntry to the
// page's chat context. The list is capped at BackgroundActivityMax; older
// entries (front of the slice) drop when the cap is exceeded.
//
// Called by the schedule store on every terminal status transition; the agent
// itself calls AppendBackgroundActivitySummary later to attach a one-sentence
// summary to the entry it just produced.
func (s *AgentChatContextStore) AppendBackgroundActivityAutomatic(page string, entry *apiv1.BackgroundActivityEntry) error {
	if entry == nil {
		return errors.New("entry is required")
	}
	err := s.pages.ModifyFrontMatterAndMarkdown(wikipage.PageIdentifier(page), func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		existing, decErr := decodeChatContext(fm)
		if decErr != nil {
			return nil, md, decErr
		}
		existing.BackgroundActivity = append(existing.BackgroundActivity, entry)
		if len(existing.BackgroundActivity) > BackgroundActivityMax {
			drop := len(existing.BackgroundActivity) - BackgroundActivityMax
			existing.BackgroundActivity = existing.BackgroundActivity[drop:]
		}
		if wErr := writeChatContext(fm, existing); wErr != nil {
			return nil, md, wErr
		}
		return fm, md, nil
	}, wikipage.AnonymousIdentity)
	if err != nil {
		return fmt.Errorf(errWriteFrontmatterFmt, page, err)
	}
	return nil
}

// AppendBackgroundActivitySummary attaches summary to the running
// background-activity entry whose schedule_id matches scheduleID. Returns a
// SummaryTargetNotFoundError when no running entry exists (e.g. the agent
// called the summary tool out of order or after the entry rolled out of the
// ring buffer).
//
// Special case: when scheduleID starts with SystemdScheduleIDPrefix ("systemd:")
// there is no wiki-native schedule that seeds a RUNNING entry beforehand. In
// that case a new activity entry is created directly with status OK and the
// supplied summary, reusing the same ring-buffer path.
func (s *AgentChatContextStore) AppendBackgroundActivitySummary(page, scheduleID, summary string) (*apiv1.BackgroundActivityEntry, error) {
	var result *apiv1.BackgroundActivityEntry
	err := s.pages.ModifyFrontMatterAndMarkdown(wikipage.PageIdentifier(page), func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		existing, decErr := decodeChatContext(fm)
		if decErr != nil {
			return nil, md, decErr
		}

		// systemd one-shot tasks have no wiki-native schedule entry to attach to.
		// Create a new activity entry with the summary directly.
		if strings.HasPrefix(scheduleID, SystemdScheduleIDPrefix) {
			entry := &apiv1.BackgroundActivityEntry{
				Timestamp:  timestamppb.New(time.Now().UTC()),
				ScheduleId: scheduleID,
				Status:     apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
				Summary:    summary,
			}
			existing.BackgroundActivity = append(existing.BackgroundActivity, entry)
			if len(existing.BackgroundActivity) > BackgroundActivityMax {
				drop := len(existing.BackgroundActivity) - BackgroundActivityMax
				existing.BackgroundActivity = existing.BackgroundActivity[drop:]
			}
			if wErr := writeChatContext(fm, existing); wErr != nil {
				return nil, md, wErr
			}
			result = proto.CloneOf(entry)
			return fm, md, nil
		}

		target := findNewestRunningBackgroundActivity(existing.BackgroundActivity, scheduleID)
		if target == -1 {
			// Fallback: accept the most recent entry for this schedule_id within
			// summaryRecencyWindow, regardless of its current status or whether it
			// already carries a summary. This covers two cases:
			//   • #1172: scheduler transitioned the entry terminal (TIMEOUT/etc.)
			//     before the agent attached its first summary.
			//   • #1270: a close-out (second) append for the same run — the entry
			//     already has an early-receipt summary; upsert semantics apply
			//     rather than falling through to a stale historical entry.
			// Entries older than summaryRecencyWindow are never write targets.
			target = findNewestBackgroundActivityInWindow(existing.BackgroundActivity, scheduleID, summaryRecencyWindow)
		}
		if target == -1 {
			return nil, md, &SummaryTargetNotFoundError{Page: page, ScheduleID: scheduleID}
		}

		existing.BackgroundActivity[target].Summary = summary
		// NOTE: deliberately NOT rewriting a terminal WARN here. WARN has more
		// than one provenance — synthesized from an OK run missing its summary
		// (CompleteBackgroundActivity) and emitted for a background-task drain
		// timeout (cmd/wiki-cli/scheduled_turn.go) — and the stored entry carries
		// no field to tell them apart. Overwriting would silently erase a real
		// drain warning, so the recorded status is left untouched.
		if wErr := writeChatContext(fm, existing); wErr != nil {
			return nil, md, wErr
		}
		result = proto.CloneOf(existing.BackgroundActivity[target])
		return fm, md, nil
	}, wikipage.AnonymousIdentity)
	if err != nil {
		// SummaryTargetNotFoundError is a domain error (not a store failure);
		// return it unwrapped so callers and the gRPC layer can inspect the type.
		var notFound *SummaryTargetNotFoundError
		if errors.As(err, &notFound) {
			return nil, notFound
		}
		return nil, fmt.Errorf(errWriteFrontmatterFmt, page, err)
	}
	return result, nil
}

// CompleteBackgroundActivity updates the most recent entry for scheduleID with
// the terminal status. If an OK turn did not attach a summary first, it is
// recorded as WARN so operators can distinguish "work may have happened, but
// the audit trail is missing" from a clean success.
func (s *AgentChatContextStore) AttachFallbackSummaryIfMissing(page, scheduleID, summary string) error {
	trimmed := strings.Join(strings.Fields(summary), " ")
	if trimmed == "" {
		return nil
	}
	const maxFallbackSummaryRunes = 280
	runes := []rune(trimmed)
	if len(runes) > maxFallbackSummaryRunes {
		trimmed = string(runes[:maxFallbackSummaryRunes]) + "…"
	}
	err := s.pages.ModifyFrontMatterAndMarkdown(wikipage.PageIdentifier(page), func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		existing, decErr := decodeChatContext(fm)
		if decErr != nil {
			return nil, md, decErr
		}
		target := findNewestRunningBackgroundActivity(existing.BackgroundActivity, scheduleID)
		if target == -1 || existing.BackgroundActivity[target].GetSummary() != "" {
			return fm, md, nil
		}
		existing.BackgroundActivity[target].Summary = trimmed
		if wErr := writeChatContext(fm, existing); wErr != nil {
			return nil, md, wErr
		}
		return fm, md, nil
	}, wikipage.AnonymousIdentity)
	if err != nil {
		return fmt.Errorf(errWriteFrontmatterFmt, page, err)
	}
	return nil
}

// CompleteBackgroundActivity updates the most recent entry for scheduleID with
// the terminal status. If an OK turn did not attach a summary first, it is
// recorded as WARN so operators can distinguish "work may have happened, but
// the audit trail is missing" from a clean success.
func (s *AgentChatContextStore) CompleteBackgroundActivity(page, scheduleID string, status apiv1.ScheduleStatus) (apiv1.ScheduleStatus, error) {
	finalStatus := status
	err := s.pages.ModifyFrontMatterAndMarkdown(wikipage.PageIdentifier(page), func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		existing, decErr := decodeChatContext(fm)
		if decErr != nil {
			return nil, md, decErr
		}

		target := findNewestRunningBackgroundActivity(existing.BackgroundActivity, scheduleID)
		if target == -1 {
			entry := &apiv1.BackgroundActivityEntry{
				Timestamp:  timestamppb.New(time.Now().UTC()),
				ScheduleId: scheduleID,
				Status:     status,
			}
			existing.BackgroundActivity = append(existing.BackgroundActivity, entry)
			target = len(existing.BackgroundActivity) - 1
		}

		finalStatus = status
		if status == apiv1.ScheduleStatus_SCHEDULE_STATUS_OK && existing.BackgroundActivity[target].GetSummary() == "" {
			finalStatus = apiv1.ScheduleStatus_SCHEDULE_STATUS_WARN
		}
		existing.BackgroundActivity[target].Status = finalStatus
		existing.BackgroundActivity[target].Timestamp = timestamppb.New(time.Now().UTC())
		if len(existing.BackgroundActivity) > BackgroundActivityMax {
			drop := len(existing.BackgroundActivity) - BackgroundActivityMax
			existing.BackgroundActivity = existing.BackgroundActivity[drop:]
		}

		if wErr := writeChatContext(fm, existing); wErr != nil {
			return nil, md, wErr
		}
		return fm, md, nil
	}, wikipage.AnonymousIdentity)
	if err != nil {
		return status, fmt.Errorf(errWriteFrontmatterFmt, page, err)
	}
	return finalStatus, nil
}

// AmendBackgroundActivity finds the most recent background-activity entry for
// scheduleID whose status equals fromStatus and updates it to toStatus. Used
// for terminal→terminal corrections (e.g. late TIMEOUT→MAX_TURNS) so the
// existing entry is corrected in place rather than a duplicate being appended.
// Returns nil without modifying anything when no matching entry is found, since
// amendment is best-effort (the original entry may have rolled off the ring buffer).
func (s *AgentChatContextStore) AmendBackgroundActivity(page, scheduleID string, fromStatus, toStatus apiv1.ScheduleStatus) error {
	err := s.pages.ModifyFrontMatterAndMarkdown(wikipage.PageIdentifier(page), func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		existing, decErr := decodeChatContext(fm)
		if decErr != nil {
			return nil, md, decErr
		}

		target := findNewestBackgroundActivityWithStatus(existing.BackgroundActivity, scheduleID, fromStatus)
		if target == -1 {
			// No matching entry; amendment is best-effort, return unchanged.
			return fm, md, nil
		}

		existing.BackgroundActivity[target].Status = toStatus
		existing.BackgroundActivity[target].Timestamp = timestamppb.New(time.Now().UTC())

		if wErr := writeChatContext(fm, existing); wErr != nil {
			return nil, md, wErr
		}
		return fm, md, nil
	}, wikipage.AnonymousIdentity)
	if err != nil {
		return fmt.Errorf(errWriteFrontmatterFmt, page, err)
	}
	return nil
}

func findNewestRunningBackgroundActivity(entries []*apiv1.BackgroundActivityEntry, scheduleID string) int {
	return findNewestBackgroundActivityWithStatus(entries, scheduleID, apiv1.ScheduleStatus_SCHEDULE_STATUS_RUNNING)
}

func findNewestBackgroundActivityWithStatus(entries []*apiv1.BackgroundActivityEntry, scheduleID string, status apiv1.ScheduleStatus) int {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].GetScheduleId() == scheduleID && entries[i].GetStatus() == status {
			return i
		}
	}
	return -1
}

// summaryRecencyWindow caps how far back AppendBackgroundActivitySummary will
// scan when falling back to a non-RUNNING entry. Entries whose timestamp is
// older than this are never write targets, preventing a close-out append from
// landing on a stale historical record (issue #1270).
const summaryRecencyWindow = 60 * time.Minute

// findNewestBackgroundActivityInWindow returns the index of the most recent
// entry whose schedule_id matches and whose timestamp falls within window of
// time.Now(). Entries with a nil timestamp are treated as outside the window.
// Used as the fallback in AppendBackgroundActivitySummary after no RUNNING
// entry is found; accepts entries regardless of status or existing summary so
// that a second append within the same run applies upsert semantics.
func findNewestBackgroundActivityInWindow(entries []*apiv1.BackgroundActivityEntry, scheduleID string, window time.Duration) int {
	cutoff := time.Now().UTC().Add(-window)
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		if entry.GetScheduleId() != scheduleID {
			continue
		}
		ts := entry.GetTimestamp()
		if ts == nil || ts.AsTime().Before(cutoff) {
			continue
		}
		return i
	}
	return -1
}

// decodeChatContext extracts agent.chat_context out of a frontmatter map and
// returns a typed ChatContext. Returns an empty ChatContext when missing.
//
// Defensive against malformed timestamp strings (e.g. a date-only
// "2026-04-23" instead of RFC3339): scrubs unparseable values from known
// google.protobuf.Timestamp slots before protojson.Unmarshal so a single bad
// field on disk cannot brick chat for the page. The server re-stamps
// last_updated on every UpdateMerge and last_run/timestamp on every
// terminal status transition, so a scrubbed value will be replaced on the
// next legitimate write. See issue #973.
func decodeChatContext(fm wikipage.FrontMatter) (*apiv1.ChatContext, error) {
	agent, ok := fm[AgentNamespaceKey].(map[string]any)
	if !ok {
		return &apiv1.ChatContext{}, nil
	}
	raw, ok := agent[agentChatContextKey]
	if !ok {
		return &apiv1.ChatContext{}, nil
	}
	rawMap, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("agent.chat_context has unexpected type %T", raw)
	}
	scrubChatContextTimestamps(rawMap)
	bytes, err := mapToJSONBytes(rawMap)
	if err != nil {
		return nil, err
	}
	out := &apiv1.ChatContext{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(bytes, out); err != nil {
		return nil, err
	}
	return out, nil
}

// scrubChatContextTimestamps walks the supplied chat_context map and removes
// any value at a known google.protobuf.Timestamp slot that is not a valid
// RFC3339 string (or that we can't even tentatively coerce). The known slots
// are last_updated at the top level, and timestamp inside each
// background_activity entry. Removed fields will be re-stamped by the server
// on the next UpdateMerge or terminal status transition.
func scrubChatContextTimestamps(ctx map[string]any) {
	if ctx == nil {
		return
	}
	if !isValidRFC3339(ctx["last_updated"]) {
		delete(ctx, "last_updated")
	}
	entries, ok := ctx["background_activity"].([]any)
	if !ok {
		return
	}
	for _, raw := range entries {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if !isValidRFC3339(entry["timestamp"]) {
			delete(entry, "timestamp")
		}
	}
}

// isValidRFC3339 returns true when v is absent, nil, or a string that parses
// as RFC3339. Returning true for absent/nil keeps "no value" untouched —
// only positively-malformed strings get scrubbed.
func isValidRFC3339(v any) bool {
	if v == nil {
		return true
	}
	s, ok := v.(string)
	if !ok {
		// Anything non-string at a Timestamp slot is unparseable; scrub it.
		return false
	}
	if s == "" {
		return true
	}
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

// writeChatContext replaces agent.chat_context in fm with the supplied
// ChatContext. Other top-level keys are left untouched.
func writeChatContext(fm wikipage.FrontMatter, ctx *apiv1.ChatContext) error {
	bytes, err := protojson.MarshalOptions{
		UseProtoNames:   true,
		EmitUnpopulated: false,
	}.Marshal(ctx)
	if err != nil {
		return err
	}
	rawMap, err := jsonBytesToMap(bytes)
	if err != nil {
		return err
	}

	agent, ok := fm[AgentNamespaceKey].(map[string]any)
	if !ok {
		agent = map[string]any{}
	}
	agent[agentChatContextKey] = rawMap
	fm[AgentNamespaceKey] = agent
	return nil
}

// mergeChatContext combines an existing context with an update, applying the
// merge rules documented on UpdateMerge.
//
// Repeated string fields are combined by arrays; the two callers of this
// function (UpdateMerge and ReplaceArrays) each pass the policy matching their
// contract.
func mergeChatContext(existing, update *apiv1.ChatContext, arrays arrayPolicy) *apiv1.ChatContext {
	if existing == nil {
		existing = &apiv1.ChatContext{}
	}
	merged := &apiv1.ChatContext{
		LastConversationSummary: existing.GetLastConversationSummary(),
		UserGoals:               append([]string{}, existing.GetUserGoals()...),
		PendingItems:            append([]string{}, existing.GetPendingItems()...),
		KeyContext:              existing.GetKeyContext(),
		LastUpdated:             existing.GetLastUpdated(),
		// background_activity is preserved verbatim; it is not part of the
		// merge contract.
		BackgroundActivity: existing.GetBackgroundActivity(),
	}

	if update.GetLastConversationSummary() != "" {
		merged.LastConversationSummary = update.GetLastConversationSummary()
	}
	if update.GetKeyContext() != "" {
		merged.KeyContext = update.GetKeyContext()
	}
	merged.UserGoals = arrays(merged.UserGoals, update.GetUserGoals())
	merged.PendingItems = arrays(merged.PendingItems, update.GetPendingItems())
	return merged
}

// unionStrings appends elements from add that are not already in base. Order
// of first appearance is preserved.
func unionStrings(base, add []string) []string {
	seen := map[string]struct{}{}
	for _, s := range base {
		seen[s] = struct{}{}
	}
	out := append([]string{}, base...)
	for _, s := range add {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// arrayPolicy combines a stored repeated field with the incoming one.
type arrayPolicy func(stored, incoming []string) []string

// unionArrays keeps every stored value and appends incoming values not already
// present; the order of first appearance is preserved.
func unionArrays(stored, incoming []string) []string {
	return unionStrings(stored, incoming)
}

// replaceArrays discards the stored values so the incoming slice becomes the
// whole field — an empty incoming slice clears it.
func replaceArrays(_, incoming []string) []string {
	return append([]string{}, incoming...)
}
