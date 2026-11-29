package v1

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/templating"
	"github.com/brendanjerwin/simple_wiki/wikiidentifiers"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/pelletier/go-toml/v2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const trashEntryNotFoundErrFmt = "trash entry not found: %s"

// frontmatterChecklistsPath are the keys used to reach checklist lists in the
// frontmatter map: fm["wiki"]["checklists"][listName].
const (
	fmWikiKey       = "wiki"
	fmChecklistsKey = "checklists"
	fmEventsKey     = "events"
)

// frontmatterBackgroundActivityPath are the keys used to reach the
// background-activity list in the frontmatter map:
// fm["agent"]["chat_context"]["background_activity"].
const (
	fmAgentKey              = "agent"
	fmChatContextKey        = "chat_context"
	fmBackgroundActivityKey = "background_activity"
)

// computeBodyHash computes a SHA256 hash of the markdown body only, returned as
// a lowercase hex string. This is the token used for optimistic concurrency
// control on body-only writes (UpdatePageContent, WritePageSection) and in
// ReadPageOutline / ReadPageSection responses.
//
// Using body-only hash means metadata-only writes (frontmatter changes such as
// AppendBackgroundActivitySummary, checklist mutations, schedule stamps) do not
// move the token, so agents holding a valid body hash are not spuriously rejected
// with 409 when no body byte changed (issue #1440).
func computeBodyHash(markdown wikipage.Markdown) string {
	h := sha256.New()
	_, _ = h.Write([]byte(markdown))
	return hex.EncodeToString(h.Sum(nil))
}

// computePageHash computes a SHA256 hash covering both frontmatter and markdown,
// returned as a lowercase hex string. This is the token handed out by ReadPage
// and by whole-page write responses, and the OCC handle UpdateWholePage
// compares, so frontmatter-only edits stay visible to callers replacing the
// whole page (issue #1197). Nil or empty frontmatter contributes zero bytes.
//
// The wiki.page_app_state subtree is EXCLUDED (every caller, uniformly —
// watch hashes and OCC handles must agree or a state flush invalidates the
// next human edit's OCC write): artifact state writes flow through
// PageAppStateService with their own namespace-scoped
// state_expected_version_hash, and their presence in the page hash would
// make every state flush abort an unrelated page write and remount the
// composed view (issue #1272). The wiki.page_app subtree STAYS in the hash.
func computePageHash(frontmatter wikipage.FrontMatter, markdown wikipage.Markdown) string {
	h := sha256.New()
	if len(frontmatter) > 0 {
		fmBytes, err := toml.Marshal(fmWithoutArtifactState(frontmatter))
		if err == nil {
			_, _ = h.Write(fmBytes)
		}
	}
	_, _ = h.Write([]byte(markdown))
	return hex.EncodeToString(h.Sum(nil))
}

// contentVersionMismatchMessage is the Aborted message for a whole-page write
// whose token no longer matches the page.
const contentVersionMismatchMessage = "content version mismatch: page was modified since last read; re-read the page and retry"

// bodyVersionMismatchMessage is the Aborted message for a body-only write whose
// token no longer matches the body.
const bodyVersionMismatchMessage = "content version mismatch: body content was modified by a concurrent write; re-read the page and retry"

// matchesVersionHash reports whether two OCC tokens are byte-identical,
// compared in constant time so a mismatch does not leak token bytes.
func matchesVersionHash(currentHash, expectedHash string) bool {
	return subtle.ConstantTimeCompare([]byte(currentHash), []byte(expectedHash)) == 1
}

// checkContentVersionHash verifies that the current full page state
// (frontmatter + markdown) matches the expected version hash. Used by
// UpdateWholePage, which replaces the whole page and must notice
// frontmatter-only concurrent edits (issue #1197).
// Returns an error if there is a version mismatch; returns nil if expectedHash is nil.
func checkContentVersionHash(currentFrontMatter wikipage.FrontMatter, currentMarkdown wikipage.Markdown, expectedHash *string) error {
	if expectedHash == nil {
		return nil
	}

	if !matchesVersionHash(computePageHash(currentFrontMatter, currentMarkdown), *expectedHash) {
		return status.Error(codes.Aborted, contentVersionMismatchMessage)
	}
	return nil
}

// checkBodyWriteVersionHash verifies the OCC token of a body-only write
// (UpdatePageContent, WritePageSection). Two token shapes are accepted:
//
//   - the body-only token returned by ReadPageOutline, ReadPageSection and a
//     prior body write — the metadata-insensitive handle from issue #1440;
//   - the full-page token returned by ReadPage, accepted while it still matches,
//     i.e. nothing at all changed since that read.
//
// The second shape keeps the documented "pass the version_hash from a prior
// ReadPage" flow working even though ReadPage's handle covers the whole page.
// A metadata-only write moves the full-page hash but never the body hash, so a
// caller holding the body token still lands (issue #1440); a genuine concurrent
// body edit moves both, so it is still rejected.
//
// Returns an error if there is a mismatch; returns nil if expectedHash is nil.
func checkBodyWriteVersionHash(currentFrontMatter wikipage.FrontMatter, currentMarkdown wikipage.Markdown, expectedHash *string) error {
	if expectedHash == nil {
		return nil
	}

	if matchesVersionHash(computeBodyHash(currentMarkdown), *expectedHash) ||
		matchesVersionHash(computePageHash(currentFrontMatter, currentMarkdown), *expectedHash) {
		return nil
	}

	return status.Error(codes.Aborted, bodyVersionMismatchMessage)
}

// checkBodyVersionHashString verifies a caller-supplied token against the
// already-computed body hash. Used by ReadPageSection, a read that must not pay
// for a frontmatter-inclusive hash.
func checkBodyVersionHashString(currentBodyHash string, expectedHash *string) error {
	if expectedHash == nil {
		return nil
	}
	if !matchesVersionHash(currentBodyHash, *expectedHash) {
		return status.Error(codes.Aborted, bodyVersionMismatchMessage)
	}
	return nil
}

// snippetReplacementMaxRatio is the maximum allowed ratio of new_content_markdown
// to old_content_markdown in find-and-replace mode. A replacement more than
// this many times the size of the matched snippet almost certainly means the
// caller passed a whole-page body instead of just the replacement snippet.
const snippetReplacementMaxRatio = 3

// wholePageRewriteHint is the shared tail of the snippet and section write guard messages.
const wholePageRewriteHint = "For full-page rewrites, use UpdateWholePage with expected_version_hash."

// resolveMarkdownContent computes the markdown to write.
// When oldContentMarkdown is provided, performs a find-and-replace within originalMarkdown.
// Otherwise returns newContentMarkdown as the full replacement.
//
// Snippet replacement guards (issue #1339): when old_content_markdown is set, two checks
// reject writes that look like accidental full-page submissions:
//  1. Containment guard: if new_content_markdown contains old_content_markdown verbatim,
//     the replacement already includes the snippet it was supposed to replace — a strong
//     signal the caller passed the full page body. Rejected with InvalidArgument.
//  2. Size-ratio guard: if new_content_markdown is more than snippetReplacementMaxRatio×
//     the length of old_content_markdown, the replacement is far too large for a snippet
//     edit. Rejected with InvalidArgument.
func resolveMarkdownContent(originalMarkdown wikipage.Markdown, oldContentMarkdown *string, newContentMarkdown string) (wikipage.Markdown, error) {
	if oldContentMarkdown == nil {
		return wikipage.Markdown(newContentMarkdown), nil
	}

	if !strings.Contains(string(originalMarkdown), *oldContentMarkdown) {
		return "", status.Error(codes.NotFound, "old_content_markdown not found in current page content")
	}

	// Containment guard: if the replacement already contains the matched snippet, the caller
	// almost certainly passed the full page body instead of just the replacement text.
	if strings.Contains(newContentMarkdown, *oldContentMarkdown) {
		return "", status.Errorf(codes.InvalidArgument,
			"snippet replacement guard: new_content_markdown contains old_content_markdown verbatim — "+
				"this usually means the entire page body was passed as the replacement instead of just the snippet. "+
				"new_content_markdown must be ONLY the replacement for the matched snippet. "+
				"To append or prepend to a section, use WritePageSection (mode=append or mode=prepend) with expected_version_hash. "+
				wholePageRewriteHint)
	}

	// Size-ratio guard: a replacement far larger than the matched snippet is a strong
	// signal the caller sent a whole-page body instead of a focused snippet.
	oldLen := len(*oldContentMarkdown)
	newLen := len(newContentMarkdown)
	if oldLen > 0 && newLen > snippetReplacementMaxRatio*oldLen {
		return "", status.Errorf(codes.InvalidArgument,
			"snippet replacement guard: new_content_markdown (%d bytes) is more than %dx the size of "+
				"old_content_markdown (%d bytes) — new_content_markdown must be ONLY the replacement for the matched snippet, "+
				"not a full page body. To append or prepend to a section, use WritePageSection (mode=append or mode=prepend). "+
				wholePageRewriteHint,
			newLen, snippetReplacementMaxRatio, oldLen)
	}

	return wikipage.Markdown(strings.Replace(string(originalMarkdown), *oldContentMarkdown, newContentMarkdown, 1)), nil
}

// verifyStoredContent reads back the page after a write to confirm the content is non-empty.
// If the stored content is empty or unreadable, it attempts to restore the original content.
func (s *Server) verifyStoredContent(ctx context.Context, pageID wikipage.PageIdentifier, originalMarkdown wikipage.Markdown) (wikipage.Markdown, error) {
	_, storedMarkdown, readBackErr := s.pageReaderMutator.ReadMarkdown(pageID)
	if readBackErr != nil || strings.TrimSpace(string(storedMarkdown)) == "" {
		// Best-effort restore of the original content; the verification error is what we surface.
		// nosemgrep: go.error-discarded-with-blank-identifier
		_ = s.pageReaderMutator.WriteMarkdown(pageID, originalMarkdown, tailscale.IdentityFromContext(ctx))
		if readBackErr != nil {
			return "", status.Errorf(codes.Internal, "failed to verify stored content after write: %v", readBackErr)
		}
		return "", status.Error(codes.Internal, "invariant violation: write resulted in empty content; original content has been restored")
	}

	return storedMarkdown, nil
}

// loadTemplateFrontmatter loads and validates a template page's frontmatter.
func (s *Server) loadTemplateFrontmatter(templateIdentifier string) (map[string]any, error) {
	_, fm, err := s.pageReaderMutator.ReadFrontMatter(wikipage.PageIdentifier(templateIdentifier))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("template '%s' does not exist", templateIdentifier)
		}
		return nil, fmt.Errorf("failed to read template '%s': %w", templateIdentifier, err)
	}

	// Validate that the page is marked as a template
	if !wikipage.IsTemplatePage(fm) {
		return nil, fmt.Errorf("page '%s' is not a template (missing wiki.template = true)", templateIdentifier)
	}

	return fm, nil
}

// applyProvidedFrontmatter copies user-provided frontmatter keys to dest,
// excluding the identifier key.
func applyProvidedFrontmatter(dest map[string]any, frontmatter *structpb.Struct) {
	if frontmatter == nil {
		return
	}
	for k, v := range frontmatter.AsMap() {
		if k != identifierKey {
			dest[k] = v
		}
	}
}

// buildNewPageFrontmatter assembles frontmatter for a new page by merging
// template defaults with any explicitly provided frontmatter values.
func (s *Server) buildNewPageFrontmatter(identifier string, template *string, frontmatter *structpb.Struct) (map[string]any, error) {
	fm := map[string]any{identifierKey: identifier}

	if template != nil && *template != "" {
		templateFm, err := s.loadTemplateFrontmatter(*template)
		if err != nil {
			return nil, err
		}
		wikipage.ApplyTemplate(fm, templateFm)
	}

	applyProvidedFrontmatter(fm, frontmatter)
	return fm, nil
}

// checkIdentifierAvailability checks if an identifier is available and returns info about existing page if not.
func (s *Server) checkIdentifierAvailability(identifier string) (bool, *apiv1.ExistingPageInfo) {
	_, fm, err := s.pageReaderMutator.ReadFrontMatter(wikipage.PageIdentifier(identifier))
	if err != nil {
		// Page doesn't exist
		return true, nil
	}

	// Page exists, build info
	existingPage := &apiv1.ExistingPageInfo{
		Identifier: identifier,
	}

	// Get title from frontmatter
	if title, ok := fm["title"].(string); ok {
		existingPage.Title = title
	}

	// Get container from inventory.container
	if inv, ok := fm["inventory"].(map[string]any); ok {
		if container, ok := inv["container"].(string); ok {
			existingPage.Container = container
		}
	}

	return false, existingPage
}

// findUniqueIdentifier finds a unique identifier by adding numeric suffixes.
func (s *Server) findUniqueIdentifier(baseIdentifier string) string {
	// Try suffixes _1, _2, _3, etc.
	for i := 1; i < maxUniqueIdentifierAttempts; i++ {
		candidate := fmt.Sprintf("%s_%d", baseIdentifier, i)

		_, _, err := s.pageReaderMutator.ReadFrontMatter(wikipage.PageIdentifier(candidate))
		if err != nil {
			// Page doesn't exist, we found a unique identifier
			return candidate
		}
	}

	// Fallback: return with a high number
	return baseIdentifier + "_999"
}

// resolveCheckInterval returns the polling interval for WatchPage.
// Defaults to 1 second when not specified; enforces a 100ms minimum to protect the server.
func resolveCheckInterval(requestedIntervalMs int32) time.Duration {
	const defaultInterval = 1 * time.Second
	const minIntervalMs = 100

	interval := time.Duration(requestedIntervalMs) * time.Millisecond
	if interval == 0 {
		interval = defaultInterval
	}

	if interval < minIntervalMs*time.Millisecond {
		interval = minIntervalMs * time.Millisecond
	}

	return interval
}

// sendPageUpdateIfChanged checks whether the page content has changed since lastHash and,
// if so, sends a WatchPageResponse on the stream. Returns the current hash (updated or unchanged).
// On a transient read error it logs and returns the previous hash so the caller can retry.
func (s *Server) sendPageUpdateIfChanged(stream apiv1.PageManagementService_WatchPageServer, pageID wikipage.PageIdentifier, lastHash string) (string, error) {
	currentHash, currentModTime, err := s.readPageHashAndModTime(pageID)
	if err != nil {
		if os.IsNotExist(err) {
			return "", status.Errorf(codes.NotFound, "page deleted: %s", string(pageID))
		}
		s.logger.Warn("WatchPage: failed to read page content, continuing: %v", err)
		return lastHash, nil
	}

	if currentHash == lastHash {
		return lastHash, nil
	}

	if err := stream.Send(&apiv1.WatchPageResponse{
		VersionHash:  currentHash,
		LastModified: timestamppb.New(currentModTime),
	}); err != nil {
		return "", err
	}

	return currentHash, nil
}

// readPageHashAndModTime reads a page's whole-page hash (frontmatter + markdown) and file modification time.
// The hash uniformly excludes the wiki.page_app_state subtree (see
// computePageHash) so artifact state flushes never remount #rendered.
func (s *Server) readPageHashAndModTime(pageID wikipage.PageIdentifier) (string, time.Time, error) {
	page, err := s.pageOpener.ReadPage(pageID)
	if err != nil {
		return "", time.Time{}, err
	}
	if page.IsNew() {
		return "", time.Time{}, os.ErrNotExist
	}
	markdown, err := page.GetMarkdown()
	if err != nil {
		return "", time.Time{}, err
	}
	frontmatter, err := page.GetFrontMatter()
	if err != nil {
		return "", time.Time{}, err
	}
	return computePageHash(frontmatter, markdown), page.ModTime, nil
}

// fmWithoutArtifactState returns a shallow copy of fm without the
// wiki.page_app_state subtree (present → copy; absent → fm unchanged).
func fmWithoutArtifactState(fm wikipage.FrontMatter) wikipage.FrontMatter {
	wiki, ok := fm["wiki"].(map[string]any)
	if !ok {
		return fm
	}
	if _, hasState := wiki["page_app_state"]; !hasState {
		return fm
	}
	cp := make(wikipage.FrontMatter, len(fm))
	for k, v := range fm {
		cp[k] = v
	}
	wikiCp := make(map[string]any, len(wiki))
	for k, v := range wiki {
		if k == "page_app_state" {
			continue
		}
		wikiCp[k] = v
	}
	if len(wikiCp) == 0 {
		delete(cp, "wiki")
	} else {
		cp["wiki"] = wikiCp
	}
	return cp
}

// DeletePage implements the DeletePage RPC.
func (s *Server) DeletePage(ctx context.Context, req *apiv1.DeletePageRequest) (*apiv1.DeletePageResponse, error) {
	if guardErr := requireUserMutable(s.pageReaderMutator, wikipage.PageIdentifier(req.Page)); guardErr != nil {
		return nil, guardErr
	}
	if authErr := requireAuthorized(ctx, s.pageReaderMutator, wikipage.PageIdentifier(req.Page)); authErr != nil {
		return nil, authErr
	}
	identity := tailscale.IdentityFromContext(ctx)
	deletedBy := identity.ForLog()
	var err error
	if trashDeleter, ok := s.pageReaderMutator.(wikipage.PageTrashDeleter); ok {
		err = trashDeleter.DeletePageBy(wikipage.PageIdentifier(req.Page), deletedBy)
	} else {
		err = s.pageReaderMutator.DeletePage(wikipage.PageIdentifier(req.Page))
	}
	if err != nil {
		if os.IsNotExist(err) {
			return nil, status.Errorf(codes.NotFound, "page not found: %s", req.Page)
		}
		return nil, status.Errorf(codes.Internal, "failed to delete page: %v", err)
	}

	s.logger.Info("[AUDIT] delete | page: %q | user: %q", req.Page, identity.ForLog())

	return &apiv1.DeletePageResponse{
		Success: true,
		Error:   "",
	}, nil
}

func requireTrashReader(pageReaderMutator wikipage.PageReaderMutator) (wikipage.PageTrashReader, error) {
	trashReader, ok := pageReaderMutator.(wikipage.PageTrashReader)
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "trash listing is not available")
	}
	return trashReader, nil
}

func requireTrashRestorer(pageReaderMutator wikipage.PageReaderMutator) (wikipage.PageTrashRestorer, error) {
	trashRestorer, ok := pageReaderMutator.(wikipage.PageTrashRestorer)
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "trash restore is not available")
	}
	return trashRestorer, nil
}

func requireTrashPurger(pageReaderMutator wikipage.PageReaderMutator) (wikipage.PageTrashPurger, error) {
	trashPurger, ok := pageReaderMutator.(wikipage.PageTrashPurger)
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "trash purge is not available")
	}
	return trashPurger, nil
}

const hoursPerDay = 24

func trashDaysRemaining(purgesAt time.Time) int32 {
	remaining := time.Until(purgesAt)
	if remaining <= 0 {
		return 0
	}
	days := remaining / (hoursPerDay * time.Hour)
	if remaining%(hoursPerDay*time.Hour) != 0 {
		days++
	}
	return int32(days)
}

func toAPITrashEntry(entry wikipage.TrashEntry) *apiv1.TrashPageEntry {
	return &apiv1.TrashPageEntry{
		TrashId:       entry.TrashID,
		Identifier:    string(entry.Identifier),
		Title:         entry.Title,
		DeletedAt:     timestamppb.New(entry.DeletedAt),
		DeletedBy:     entry.DeletedBy,
		PurgesAt:      timestamppb.New(entry.PurgesAt),
		DaysRemaining: trashDaysRemaining(entry.PurgesAt),
	}
}

// ListTrash implements the ListTrash RPC.
func (s *Server) ListTrash(_ context.Context, _ *apiv1.ListTrashRequest) (*apiv1.ListTrashResponse, error) {
	trashReader, err := requireTrashReader(s.pageReaderMutator)
	if err != nil {
		return nil, err
	}
	entries, err := trashReader.ListTrash()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to list trash: %v", err)
	}

	pages := make([]*apiv1.TrashPageEntry, 0, len(entries))
	for _, entry := range entries {
		pages = append(pages, toAPITrashEntry(entry))
	}

	return &apiv1.ListTrashResponse{Pages: pages}, nil
}

func restoredIdentifierFromTrash(entries []wikipage.TrashEntry, trashID string) string {
	for _, entry := range entries {
		if entry.TrashID == trashID {
			return string(entry.Identifier)
		}
	}
	return ""
}

func trashEntriesByID(trashReader wikipage.PageTrashReader) (map[string]wikipage.TrashEntry, error) {
	entries, err := trashReader.ListTrash()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]wikipage.TrashEntry, len(entries))
	for _, entry := range entries {
		byID[entry.TrashID] = entry
	}
	return byID, nil
}

func requireAuthorizedTrashEntry(ctx context.Context, reader wikipage.PageReader, trashEntry wikipage.TrashEntry) error {
	return requireAuthorized(ctx, reader, trashEntry.Identifier)
}

// RestorePage implements the RestorePage RPC.
func (s *Server) RestorePage(ctx context.Context, req *apiv1.RestorePageRequest) (*apiv1.RestorePageResponse, error) {
	if req.TrashId == "" {
		return nil, status.Error(codes.InvalidArgument, "trash_id is required")
	}

	trashReader, err := requireTrashReader(s.pageReaderMutator)
	if err != nil {
		return nil, err
	}
	trashRestorer, err := requireTrashRestorer(s.pageReaderMutator)
	if err != nil {
		return nil, err
	}
	entries, err := trashReader.ListTrash()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to read trash before restore: %v", err)
	}
	restoredIdentifier := restoredIdentifierFromTrash(entries, req.TrashId)
	if restoredIdentifier == "" {
		return nil, status.Errorf(codes.NotFound, trashEntryNotFoundErrFmt, req.TrashId)
	}
	if authErr := requireAuthorized(ctx, s.pageReaderMutator, wikipage.PageIdentifier(restoredIdentifier)); authErr != nil {
		return nil, authErr
	}

	if err := trashRestorer.RestorePage(req.TrashId); err != nil {
		if os.IsNotExist(err) {
			return nil, status.Errorf(codes.NotFound, trashEntryNotFoundErrFmt, req.TrashId)
		}
		if errors.Is(err, wikipage.ErrPageRestoreConflict) {
			return nil, status.Errorf(codes.AlreadyExists, "cannot restore page: %v", err)
		}
		return nil, status.Errorf(codes.Internal, "failed to restore page: %v", err)
	}

	identity := tailscale.IdentityFromContext(ctx)
	s.logger.Info("[AUDIT] restore | trash: %q | page: %q | user: %q", req.TrashId, restoredIdentifier, identity.ForLog())
	return &apiv1.RestorePageResponse{
		Success:            true,
		RestoredIdentifier: restoredIdentifier,
	}, nil
}

// PurgePage implements the PurgePage RPC.
func (s *Server) PurgePage(ctx context.Context, req *apiv1.PurgePageRequest) (*apiv1.PurgePageResponse, error) {
	if req.TrashId == "" {
		return nil, status.Error(codes.InvalidArgument, "trash_id is required")
	}
	trashReader, err := requireTrashReader(s.pageReaderMutator)
	if err != nil {
		return nil, err
	}
	trashPurger, err := requireTrashPurger(s.pageReaderMutator)
	if err != nil {
		return nil, err
	}
	entriesByID, err := trashEntriesByID(trashReader)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to read trash before purge: %v", err)
	}
	trashEntry, ok := entriesByID[req.TrashId]
	if !ok {
		return nil, status.Errorf(codes.NotFound, trashEntryNotFoundErrFmt, req.TrashId)
	}
	if authErr := requireAuthorizedTrashEntry(ctx, s.pageReaderMutator, trashEntry); authErr != nil {
		return nil, authErr
	}
	if err := trashPurger.PurgePage(req.TrashId); err != nil {
		if os.IsNotExist(err) {
			return nil, status.Errorf(codes.NotFound, trashEntryNotFoundErrFmt, req.TrashId)
		}
		return nil, status.Errorf(codes.Internal, "failed to purge page: %v", err)
	}

	identity := tailscale.IdentityFromContext(ctx)
	s.logger.Info("[AUDIT] purge | trash: %q | user: %q", req.TrashId, identity.ForLog())
	return &apiv1.PurgePageResponse{Success: true}, nil
}

// EmptyTrash implements the EmptyTrash RPC.
func (s *Server) EmptyTrash(ctx context.Context, _ *apiv1.EmptyTrashRequest) (*apiv1.EmptyTrashResponse, error) {
	trashReader, err := requireTrashReader(s.pageReaderMutator)
	if err != nil {
		return nil, err
	}
	trashPurger, err := requireTrashPurger(s.pageReaderMutator)
	if err != nil {
		return nil, err
	}
	entries, err := trashReader.ListTrash()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to read trash before emptying: %v", err)
	}
	for _, entry := range entries {
		if authErr := requireAuthorizedTrashEntry(ctx, s.pageReaderMutator, entry); authErr != nil {
			return nil, authErr
		}
	}
	purgedCount, err := trashPurger.EmptyTrash()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to empty trash: %v", err)
	}

	identity := tailscale.IdentityFromContext(ctx)
	s.logger.Info("[AUDIT] empty-trash | count: %d | user: %q", purgedCount, identity.ForLog())
	return &apiv1.EmptyTrashResponse{Success: true, PurgedCount: int32(purgedCount)}, nil
}

// asMap retrieves the value at key from m and type-asserts it to map[string]any.
// Returns (nil, false) if the key is absent or the value is not a map[string]any.
func asMap(m map[string]any, key string) (map[string]any, bool) {
	v, ok := m[key]
	if !ok {
		return nil, false
	}
	result, ok := v.(map[string]any)
	return result, ok
}

// copyMapExcept returns a shallow copy of m with the keys listed in drop omitted.
// If drop is empty, it returns a full shallow copy.
func copyMapExcept(m map[string]any, drop ...string) map[string]any {
	dropSet := make(map[string]struct{}, len(drop))
	for _, k := range drop {
		dropSet[k] = struct{}{}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if _, dropped := dropSet[k]; !dropped {
			out[k] = v
		}
	}
	return out
}

// needsStrip reports whether any checklist entry in checklists contains an events key.
func needsStrip(checklists map[string]any) bool {
	for _, listAny := range checklists {
		list, ok := listAny.(map[string]any)
		if !ok {
			continue
		}
		if _, hasEvents := list[fmEventsKey]; hasEvents {
			return true
		}
	}
	return false
}

// stripChecklistEvents returns a shallow-copy of fm with the events slice
// removed from every wiki.checklists.<list> entry. Only the layers that
// contain events are deep-copied; unchanged subtrees and sibling keys share
// memory with the original. The original fm map is never mutated.
//
// If fm contains no wiki.checklists subtree, or no list inside it has an
// events key, the original map is returned unchanged (zero allocation path).
func stripChecklistEvents(fm map[string]any) map[string]any {
	if fm == nil {
		return nil
	}

	wiki, ok := asMap(fm, fmWikiKey)
	if !ok {
		return fm
	}

	checklists, ok := asMap(wiki, fmChecklistsKey)
	if !ok {
		return fm
	}

	if !needsStrip(checklists) {
		return fm
	}

	// Copy only the layers we need to modify to avoid mutating the original.
	newChecklists := copyMapExcept(checklists)
	for listName, listAny := range checklists {
		list, ok := listAny.(map[string]any)
		if !ok {
			continue
		}
		if _, hasEvents := list[fmEventsKey]; !hasEvents {
			continue
		}
		newChecklists[listName] = copyMapExcept(list, fmEventsKey)
	}

	newWiki := copyMapExcept(wiki)
	newWiki[fmChecklistsKey] = newChecklists

	out := copyMapExcept(fm)
	out[fmWikiKey] = newWiki

	return out
}

// stripBackgroundActivity returns a shallow-copy of fm with the
// agent.chat_context.background_activity slice removed. Only the layers that
// contain the key are deep-copied; unchanged subtrees and sibling keys share
// memory with the original. The original fm map is never mutated.
//
// If fm contains no agent.chat_context subtree, or no background_activity
// key inside it, the original map is returned unchanged (zero allocation path).
func stripBackgroundActivity(fm map[string]any) map[string]any {
	if fm == nil {
		return nil
	}

	agent, ok := asMap(fm, fmAgentKey)
	if !ok {
		return fm
	}

	chatCtx, ok := asMap(agent, fmChatContextKey)
	if !ok {
		return fm
	}

	if _, hasBG := chatCtx[fmBackgroundActivityKey]; !hasBG {
		return fm
	}

	newChatCtx := copyMapExcept(chatCtx, fmBackgroundActivityKey)
	newAgent := copyMapExcept(agent)
	newAgent[fmChatContextKey] = newChatCtx
	out := copyMapExcept(fm)
	out[fmAgentKey] = newAgent
	return out
}

// ReadPage implements the ReadPage RPC.
func (s *Server) ReadPage(ctx context.Context, req *apiv1.ReadPageRequest) (*apiv1.ReadPageResponse, error) {
	// page and identifier are mutually exclusive via oneof; exactly one must be set.
	pageName := req.GetPage()
	if pageName == "" {
		pageName = req.GetIdentifier()
	}
	if pageName == "" {
		return nil, status.Error(codes.InvalidArgument, "page or identifier is required")
	}

	if authErr := requireAuthorized(ctx, s.pageReaderMutator, wikipage.PageIdentifier(pageName)); authErr != nil {
		return nil, authErr
	}
	// Read the page markdown and frontmatter
	_, markdown, err := s.pageReaderMutator.ReadMarkdown(wikipage.PageIdentifier(pageName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, status.Errorf(codes.NotFound, pageNotFoundErrFmt, pageName)
		}
		return nil, status.Errorf(codes.Internal, failedToReadPageErrFmt, err)
	}

	_, frontmatter, err := s.pageReaderMutator.ReadFrontMatter(wikipage.PageIdentifier(pageName))
	if err != nil && !os.IsNotExist(err) {
		return nil, status.Errorf(codes.Internal, failedToReadFrontmatterErrFmt, err)
	}

	// Strip wiki.checklists.<list>.events from the response unless the caller
	// explicitly requested them. The op-log can grow to several MB on
	// long-lived checklist pages (issue #1419); excluding it by default keeps
	// the response proportional to current item state.
	frontmatterForResponse := frontmatter
	if !req.GetIncludeEvents() {
		frontmatterForResponse = stripChecklistEvents(map[string]any(frontmatter))
	}

	// Strip agent.chat_context.background_activity from the response unless
	// the caller explicitly requested it. The list is append-only and grows
	// monotonically with every heartbeat/reflection cycle (issue #1430);
	// excluding it by default keeps response size bounded.
	if !req.GetIncludeBackgroundActivity() {
		frontmatterForResponse = stripBackgroundActivity(map[string]any(frontmatterForResponse))
	}

	// Convert frontmatter to TOML
	frontmatterToml, err := toml.Marshal(frontmatterForResponse)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to marshal frontmatter: %v", err)
	}

	// version_hash covers frontmatter + markdown: the same handle also drives
	// UpdateWholePage, which must notice frontmatter-only edits (issue #1197).
	// Body-only writes accept it while it still matches, so the documented
	// "pass this to UpdatePageContent" flow keeps working.
	return &apiv1.ReadPageResponse{
		ContentMarkdown:         string(markdown),
		FrontMatterToml:         string(frontmatterToml),
		RenderedContentMarkdown: "",
		VersionHash:             computePageHash(frontmatter, markdown),
	}, nil
}

// RenderMarkdown implements the RenderMarkdown RPC.
// Renders arbitrary markdown content to HTML with chat-safe template macros.
func (s *Server) RenderMarkdown(ctx context.Context, req *apiv1.RenderMarkdownRequest) (*apiv1.RenderMarkdownResponse, error) {
	select {
	case <-ctx.Done():
		return nil, status.FromContextError(ctx.Err()).Err()
	default:
	}

	if req.Content == "" {
		return &apiv1.RenderMarkdownResponse{RenderedHtml: ""}, nil
	}

	if s.markdownRenderer == nil {
		return nil, status.Error(codes.FailedPrecondition, "markdown renderer is not available")
	}

	markdownBytes := []byte(req.Content)

	// Always execute chat-safe template macros, enriching with page frontmatter when available
	frontmatter := make(wikipage.FrontMatter)
	if req.Page != "" {
		_, pageFM, err := s.pageReaderMutator.ReadFrontMatter(wikipage.PageIdentifier(req.Page))
		if err != nil && !os.IsNotExist(err) {
			return nil, status.Errorf(codes.Internal, "failed to read page frontmatter: %v", err)
		}
		if err == nil {
			frontmatter = pageFM
		}
	}

	chatExecutor := server.ChatTemplateExecutor{}
	expanded, err := chatExecutor.ExecuteTemplate(string(markdownBytes), frontmatter, s.pageReaderMutator, s.frontmatterIndexQueryer)
	if err != nil {
		// Template execution failed — render the raw markdown without macros
		s.logger.Warn("chat template execution failed, rendering raw markdown: %v", err)
	} else {
		markdownBytes = expanded
	}

	renderedHTML, err := wikipage.RenderMarkdownToHTML(markdownBytes, s.markdownRenderer)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to render markdown: %v", err)
	}

	return &apiv1.RenderMarkdownResponse{RenderedHtml: string(renderedHTML)}, nil
}

// GenerateIdentifier implements the GenerateIdentifier RPC.
// Converts text to wiki identifier format and checks if it's available.
func (s *Server) GenerateIdentifier(_ context.Context, req *apiv1.GenerateIdentifierRequest) (*apiv1.GenerateIdentifierResponse, error) {
	if req.Text == "" {
		return nil, status.Error(codes.InvalidArgument, "text is required")
	}

	// Generate the base identifier
	identifier, err := wikiidentifiers.MungeIdentifier(req.Text)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "cannot generate identifier from text: %v", err)
	}

	// Check if page exists
	isUnique, existingPage := s.checkIdentifierAvailability(identifier)

	// If ensure_unique is requested and page exists, find a unique suffix
	if req.EnsureUnique && !isUnique {
		identifier = s.findUniqueIdentifier(identifier)
		isUnique = true
		existingPage = nil
	}

	return &apiv1.GenerateIdentifierResponse{
		Identifier:   identifier,
		IsUnique:     isUnique,
		ExistingPage: existingPage,
	}, nil
}

// CreatePage implements the CreatePage RPC.
// Creates a new wiki page with optional template support.
//
// CreatePage does NOT enforce wiki.authorization on the new identifier
// itself — the page does not yet exist, so there is no acl to enforce.
// The first creator effectively becomes the owner via whatever authorization
// they choose to stamp into req.Frontmatter.
func (s *Server) CreatePage(ctx context.Context, req *apiv1.CreatePageRequest) (*apiv1.CreatePageResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, pageNameRequiredErr)
	}

	identifier, err := wikiidentifiers.MungeIdentifier(req.Page)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid page name: %v", err)
	}

	_, existingFm, err := s.pageReaderMutator.ReadFrontMatter(wikipage.PageIdentifier(identifier))
	if err != nil && !os.IsNotExist(err) {
		return nil, status.Errorf(codes.Internal, "failed to check page existence: %v", err)
	}
	if existingFm != nil {
		return &apiv1.CreatePageResponse{
			Success: false,
			Error:   fmt.Sprintf("page already exists: %s", identifier),
		}, nil
	}

	fm, err := s.buildNewPageFrontmatter(identifier, req.Template, req.Frontmatter)
	if err != nil {
		return &apiv1.CreatePageResponse{
			Success: false,
			Error:   err.Error(),
		}, nil
	}

	markdown := req.ContentMarkdown
	if markdown == "" {
		markdown = wikipage.DefaultPageTemplate
	}

	if err := templating.ValidateTemplate(string(markdown)); err != nil {
		return &apiv1.CreatePageResponse{
			Success: false,
			Error:   fmt.Sprintf(invalidTemplateErrFmt, err),
		}, nil
	}

	// Artifact funnel (criterion 6): a page created with a wiki-page-app
	// fence validates before the write lands. There is no prior body, so
	// this is pure validation (no prose to guard).
	fmAny := wikipage.FrontMatter(fm)
	if err := validateChangedPageAppFence(fmAny, "", string(markdown), false); err != nil {
		return &apiv1.CreatePageResponse{
			Success: false,
			Error:   err.Error(),
		}, nil
	}

	if err := s.pageReaderMutator.WriteFrontMatter(wikipage.PageIdentifier(identifier), wikipage.FrontMatter(fm), tailscale.IdentityFromContext(ctx)); err != nil {
		return nil, status.Errorf(codes.Internal, failedToWriteFrontmatterErrFmt, err)
	}

	if err := s.pageReaderMutator.WriteMarkdown(wikipage.PageIdentifier(identifier), wikipage.Markdown(markdown), tailscale.IdentityFromContext(ctx)); err != nil {
		return nil, status.Errorf(codes.Internal, failedToWriteMarkdownErrFmt, err)
	}

	// Invariant check: read back the stored content to verify the write was not silently dropped.
	// If the stored content is empty after a successful write, attempt a best-effort re-write and
	// surface the error so the caller can retry rather than believing the page was created with content.
	if _, verifyErr := s.verifyStoredContent(ctx, wikipage.PageIdentifier(identifier), wikipage.Markdown(markdown)); verifyErr != nil {
		return nil, verifyErr
	}

	return &apiv1.CreatePageResponse{
		Success: true,
	}, nil
}

// UpdatePageContent implements the UpdatePageContent RPC.
// Updates only the markdown content of an existing page, preserving its frontmatter.
// If old_content_markdown is provided, performs a find-and-replace: locates the old content
// within the page and substitutes it with new_content_markdown, leaving the rest intact.
// If expected_version_hash is provided, the write will be rejected if the current content
// has changed since the hash was computed (optimistic concurrency control).
// Empty content is rejected; use ClearPageContent to explicitly clear a page's content.
func (s *Server) UpdatePageContent(ctx context.Context, req *apiv1.UpdatePageContentRequest) (*apiv1.UpdatePageContentResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, pageNameRequiredErr)
	}

	originalMarkdown, preErr := s.validateUpdatePageContentPrequest(ctx, req)
	if preErr != nil {
		return nil, preErr
	}

	// ModifyMarkdown holds the write lock for the entire hash-check + write cycle,
	// eliminating the TOCTOU race that existed when these were separate operations.
	// The modifier receives the current frontmatter so the version hash covers the
	// full page state — catching frontmatter-only concurrent edits as well.
	//
	// When the write changes the page's artifact fence, the atomic modifier
	// handles it (validation + placement guard + version restamp), so the
	// wiki.page_app frontmatter stays in sync with the body.
	var capturedFM wikipage.FrontMatter
	versionHash, pageByteSize, err := s.writeMarkdownAndVerify(
		ctx,
		wikipage.PageIdentifier(req.Page),
		originalMarkdown,
		req.GetAllowShrink(),
		updatePageContentModifier(req, &capturedFM),
		&capturedFM,
	)
	if err != nil {
		return nil, err
	}
	return &apiv1.UpdatePageContentResponse{
		Success:      true,
		VersionHash:  versionHash,
		PageByteSize: pageByteSize,
	}, nil
}

// writeMarkdownAndVerify applies a markdown modifier under the funnel's write
// lock, reads the stored content back to ensure the write did not blank the
// page (restoring originalMarkdown if it did), and returns the version hash and
// byte size of the page as written. capturedFM must be the pointer the modifier
// fills with the current frontmatter.
//
// allowShrink is forwarded to the page-app funnel: when true the prose guard
// is bypassed for a changed-fence write (mirrors the allow_shrink field on
// UpdatePageContent / WritePageSection / UpdateWholePage).
func (s *Server) writeMarkdownAndVerify(
	ctx context.Context,
	pageID wikipage.PageIdentifier,
	originalMarkdown wikipage.Markdown,
	allowShrink bool,
	modifier func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error),
	capturedFM *wikipage.FrontMatter,
) (string, int64, error) {
	funnelFM, modifyErr := s.modifyMarkdownWithPageAppFunnelCtx(ctx, pageID, allowShrink, modifier)
	if modifyErr != nil {
		if _, ok := status.FromError(modifyErr); ok {
			return "", 0, modifyErr
		}
		return "", 0, status.Errorf(codes.Internal, failedToWriteMarkdownErrFmt, modifyErr)
	}

	// Invariant check: read back the stored content to ensure the write did not blank the page.
	// If the content is missing or empty after a successful write, attempt to restore the
	// original content to prevent data loss.
	storedMarkdown, err := s.verifyStoredContent(ctx, pageID, originalMarkdown)
	if err != nil {
		return "", 0, err
	}

	// Response hash derives from the frontmatter the funnel actually wrote
	// (post artifact restamp), so the returned OCC handle matches disk.
	if funnelFM != nil {
		*capturedFM = funnelFM
	}

	// page_byte_size mirrors the history service's ByteSize unit (whole page),
	// and version_hash is body-only so the returned token chains into the next
	// body write without being invalidated by a metadata-only write (#1440).
	return computeBodySizeAndHash(*capturedFM, storedMarkdown)
}

// updatePageContentModifier builds the atomic modifier for UpdatePageContent:
// version-hash check, template validation, candidate resolution with
// find-and-replace, and the shrink circuit breaker (issue #1299) — all under
// the funnel's write lock. The capturedFM pointer receives the current
// frontmatter for the response hash.
func updatePageContentModifier(req *apiv1.UpdatePageContentRequest, capturedFM *wikipage.FrontMatter) func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
	return func(currentFM wikipage.FrontMatter, currentMarkdown wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		*capturedFM = currentFM

		// Full-page hash binding (issue #1342): when old_content_markdown is
		// absent the caller is replacing the entire body. Require
		// expected_version_hash so a stale whole-page replacement is rejected
		// instead of silently landing — the same guarantee UpdateWholePage
		// already provides.
		if req.OldContentMarkdown == nil && req.ExpectedVersionHash == nil {
			return nil, "", status.Error(codes.FailedPrecondition,
				"expected_version_hash is required for full-page writes (old_content_markdown not set); "+
					"pass the version_hash from a prior ReadPage or ReadPageOutline call to prevent "+
					"silently overwriting concurrent edits. "+
					"To force a full-page write without a version check, use UpdateWholePage.")
		}

		// OCC check is atomic with the write — no TOCTOU window.
		// UpdatePageContent only writes the markdown body and always preserves
		// frontmatter, so a metadata-only write (AppendBackgroundActivitySummary,
		// checklist mutations) must never reject it (issue #1440). A body token
		// from ReadPageOutline/ReadPageSection/this response is compared first;
		// a full-page token from ReadPage is accepted while it still matches.
		if err := checkBodyWriteVersionHash(currentFM, currentMarkdown, req.ExpectedVersionHash); err != nil {
			return nil, "", err
		}

		if err := templating.ValidateTemplate(req.NewContentMarkdown); err != nil {
			return nil, "", status.Errorf(codes.InvalidArgument, invalidTemplateErrFmt, err)
		}

		// Compute the markdown to write: find-and-replace when old_content_markdown is set,
		// otherwise replace the entire page content.
		candidate, err := resolveMarkdownContent(currentMarkdown, req.OldContentMarkdown, req.NewContentMarkdown)
		if err != nil {
			return nil, "", err
		}

		// Shrink circuit breaker (issue #1299): atomic with the write, so it
		// always evaluates against the funnel's current content — including a
		// concurrent edit that shrank the page after the caller's read.
		if err := checkShrinkBreaker(currentMarkdown, candidate, req.GetAllowShrink()); err != nil {
			return nil, "", err
		}
		return currentFM, candidate, nil
	}
}

// validateUpdatePageContentPrequest runs UpdatePageContent's pre-write
// checks (input sanity, system-page guard, ACL, page existence) and
// returns the current markdown for rollback data.
func (s *Server) validateUpdatePageContentPrequest(ctx context.Context, req *apiv1.UpdatePageContentRequest) (wikipage.Markdown, error) {
	if strings.TrimSpace(req.NewContentMarkdown) == "" {
		return "", status.Error(codes.InvalidArgument, "new_content_markdown cannot be empty; use ClearPageContent to explicitly clear page content")
	}

	if req.OldContentMarkdown != nil && strings.TrimSpace(*req.OldContentMarkdown) == "" {
		return "", status.Error(codes.InvalidArgument, "old_content_markdown cannot be empty when provided")
	}

	return s.guardAuthorizeAndReadMarkdown(ctx, wikipage.PageIdentifier(req.Page))
}

// guardAuthorizeAndReadMarkdown runs the system-page guard, ACL check and page
// existence check shared by the content-writing RPCs, returning the current
// markdown for the post-write rollback check.
func (s *Server) guardAuthorizeAndReadMarkdown(ctx context.Context, pageID wikipage.PageIdentifier) (wikipage.Markdown, error) {
	if guardErr := requireUserMutable(s.pageReaderMutator, pageID); guardErr != nil {
		return "", guardErr
	}
	if authErr := requireAuthorized(ctx, s.pageReaderMutator, pageID); authErr != nil {
		return "", authErr
	}

	// Read current content for: (1) page existence check, and (2) rollback data if the
	// post-write invariant check fails.
	_, originalMarkdown, err := s.pageReaderMutator.ReadMarkdown(pageID)
	if err != nil {
		if os.IsNotExist(err) {
			return "", status.Errorf(codes.NotFound, pageNotFoundErrFmt, pageID)
		}
		return "", status.Errorf(codes.Internal, "failed to read current content: %v", err)
	}
	return originalMarkdown, nil
}

// ClearPageContent implements the ClearPageContent RPC.
// Explicitly clears the markdown content of a page, preserving its frontmatter.
// confirm_clear must be true to prevent accidental data loss.
func (s *Server) ClearPageContent(ctx context.Context, req *apiv1.ClearPageContentRequest) (*apiv1.ClearPageContentResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, pageNameRequiredErr)
	}

	if !req.ConfirmClear {
		return nil, status.Error(codes.InvalidArgument, "confirm_clear must be true to clear page content")
	}

	if err := s.guardAndVerifyPageExists(ctx, wikipage.PageIdentifier(req.Page)); err != nil {
		return nil, err
	}

	if err := s.pageReaderMutator.WriteMarkdown(wikipage.PageIdentifier(req.Page), wikipage.Markdown(""), tailscale.IdentityFromContext(ctx)); err != nil {
		return nil, status.Errorf(codes.Internal, "failed to clear markdown: %v", err)
	}

	return &apiv1.ClearPageContentResponse{Success: true}, nil
}

// UpdatePage implements the UpdatePage RPC.
// Updates both frontmatter AND body together using separate fields.
// Writes frontmatter from new_front_matter_toml and body from new_content_markdown.
// Returns page_byte_size and version_hash so callers can immediately verify
// the write result.
func (s *Server) UpdatePage(ctx context.Context, req *apiv1.UpdatePageRequest) (*apiv1.UpdatePageResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, pageNameRequiredErr)
	}

	if guardErr := requireUserMutable(s.pageReaderMutator, wikipage.PageIdentifier(req.Page)); guardErr != nil {
		return nil, guardErr
	}
	if authErr := requireAuthorized(ctx, s.pageReaderMutator, wikipage.PageIdentifier(req.Page)); authErr != nil {
		return nil, authErr
	}

	if err := s.guardAndVerifyPageExists(ctx, wikipage.PageIdentifier(req.Page)); err != nil {
		return nil, err
	}

	identity := tailscale.IdentityFromContext(ctx)
	md := wikipage.Markdown(req.NewContentMarkdown)

	// Parse frontmatter from the provided TOML.
	var fm wikipage.FrontMatter
	if req.NewFrontMatterToml != "" {
		if err := toml.Unmarshal([]byte(req.NewFrontMatterToml), &fm); err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "failed to parse new_front_matter_toml: %v", err)
		}
	}
	if fm == nil {
		fm = make(wikipage.FrontMatter)
	}
	fm[identifierKey] = req.Page

	if err := s.pageReaderMutator.WriteFrontMatter(wikipage.PageIdentifier(req.Page), fm, identity); err != nil {
		return nil, status.Errorf(codes.Internal, failedToWriteFrontmatterErrFmt, err)
	}

	if err := s.pageReaderMutator.WriteMarkdown(wikipage.PageIdentifier(req.Page), md, identity); err != nil {
		return nil, status.Errorf(codes.Internal, failedToWriteMarkdownErrFmt, err)
	}

	versionHash, pageByteSize, sizeErr := computePageSizeAndHash(fm, md)
	if sizeErr != nil {
		return nil, sizeErr
	}

	s.logger.Info("[AUDIT] update-page | page: %q | user: %q", req.Page, identity.ForLog())

	return &apiv1.UpdatePageResponse{
		Success:      true,
		VersionHash:  versionHash,
		PageByteSize: pageByteSize,
	}, nil
}

// pageAtomicModifier supports atomic replacement of both frontmatter and markdown in a
// single write operation, preventing TOCTOU races between concurrent writers.
type pageAtomicModifier interface {
	ModifyFrontMatterAndMarkdown(identifier wikipage.PageIdentifier, modifier func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error), identity wikipage.Identity) error
}

func requirePageAtomicModifier(prm wikipage.PageReaderMutator) (pageAtomicModifier, error) {
	am, ok := prm.(pageAtomicModifier)
	if !ok {
		return nil, status.Error(codes.Internal, "atomic page modification not supported by store")
	}
	return am, nil
}

// guardAndVerifyPageExists runs the common write-path guards (user-mutable,
// authorized) and verifies the page exists via ReadFrontMatter, mapping
// not-found to the standard NotFound response.
func (s *Server) guardAndVerifyPageExists(ctx context.Context, identifier wikipage.PageIdentifier) error {
	if guardErr := requireUserMutable(s.pageReaderMutator, identifier); guardErr != nil {
		return guardErr
	}
	if authErr := requireAuthorized(ctx, s.pageReaderMutator, identifier); authErr != nil {
		return authErr
	}
	// Verify the page exists
	_, _, err := s.pageReaderMutator.ReadFrontMatter(identifier)
	return readFrontMatterErr(err, string(identifier))
}

// readFrontMatterErr maps a ReadFrontMatter error to the standard gRPC response
// for write paths: NotFound for missing pages, Internal otherwise.
func readFrontMatterErr(err error, page string) error {
	if err == nil {
		return nil
	}
	if os.IsNotExist(err) {
		return status.Errorf(codes.NotFound, pageNotFoundErrFmt, page)
	}
	return status.Errorf(codes.Internal, failedToReadFrontmatterErrFmt, err)
}

// validateUpdateWholePagePrequest runs UpdateWholePage's pre-write
// checks (guards, wipe guard, template validation, artifact fence
// validation) and returns the parsed new frontmatter/markdown with the
// identifier stamped.
func (s *Server) validateUpdateWholePagePrequest(ctx context.Context, req *apiv1.UpdateWholePageRequest) (wikipage.FrontMatter, wikipage.Markdown, error) {
	if err := s.guardAndVerifyPageExists(ctx, wikipage.PageIdentifier(req.Page)); err != nil {
		return nil, "", err
	}

	page := &wikipage.Page{
		Identifier: req.Page,
		Text:       req.NewWholeMarkdown,
	}

	fm, err := page.GetFrontMatter()
	if err != nil {
		return nil, "", status.Errorf(codes.InvalidArgument, "failed to parse frontmatter: %v", err)
	}

	md, err := page.GetMarkdown()
	if err != nil {
		return nil, "", status.Errorf(codes.InvalidArgument, "failed to parse markdown: %v", err)
	}

	if err := templating.ValidateTemplate(string(md)); err != nil {
		return nil, "", status.Errorf(codes.InvalidArgument, invalidTemplateErrFmt, err)
	}

	// Artifact funnel (criterion 6): a changed wiki-page-app fence in the
	// new content validates before the write lands.
	if _, currentMD, readErr := s.pageReaderMutator.ReadMarkdown(wikipage.PageIdentifier(req.Page)); readErr == nil {
		if err := validateChangedPageAppFence(fm, currentMD, req.NewWholeMarkdown, req.GetAllowShrink()); err != nil {
			return nil, "", err
		}
	}

	if fm == nil {
		fm = make(map[string]any)
	}
	fm[identifierKey] = req.Page

	if _, amErr := requirePageAtomicModifier(s.pageReaderMutator); amErr != nil {
		return nil, "", amErr
	}
	return fm, md, nil
}

// UpdateWholePage implements the UpdateWholePage RPC.
// Replaces the full content of an existing page, including its frontmatter.
// The new_whole_markdown field must contain the complete page text (frontmatter + markdown).
// If expected_version_hash is provided, the write is rejected with ABORTED on a version conflict.
// A shrink circuit breaker rejects whole-page writes that would reduce the page below
// 10% of its current size (current ≥ 1 KB) unless allow_shrink is set (issue #1299).
func (s *Server) UpdateWholePage(ctx context.Context, req *apiv1.UpdateWholePageRequest) (*apiv1.UpdateWholePageResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, pageNameRequiredErr)
	}

	if guardErr := requireUserMutable(s.pageReaderMutator, wikipage.PageIdentifier(req.Page)); guardErr != nil {
		return nil, guardErr
	}
	if authErr := requireAuthorized(ctx, s.pageReaderMutator, wikipage.PageIdentifier(req.Page)); authErr != nil {
		return nil, authErr
	}

	fm, md, preErr := s.validateUpdateWholePagePrequest(ctx, req)
	if preErr != nil {
		return nil, preErr
	}

	// The funnel callback is thin on purpose: the nested hash/shrink checks and
	// the reserved-subtree merge live in helpers below, keeping this method's
	// cognitive complexity within SonarCloud's limit.
	funnelFM, modifyErr := s.modifyMarkdownWithPageAppFunnelCtx(
		ctx,
		wikipage.PageIdentifier(req.Page),
		req.GetAllowShrink(),
		func(currentFM wikipage.FrontMatter, currentMarkdown wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
			if err := checkUpdateWholePageGuards(currentFM, currentMarkdown, md, req.ExpectedVersionHash, req.GetAllowShrink()); err != nil {
				return nil, "", err
			}
			return mergeReservedSubtrees(fm, currentFM), md, nil
		},
	)
	if modifyErr != nil {
		if _, ok := status.FromError(modifyErr); ok {
			return nil, modifyErr
		}
		return nil, status.Errorf(codes.Internal, "failed to write page: %v", modifyErr)
	}
	if funnelFM != nil {
		fm = funnelFM
	}
	resp, respErr := updateWholePageResponse(fm, md)
	if respErr != nil {
		return nil, respErr
	}
	return resp, nil
}

// checkUpdateWholePageGuards runs the two atomic-write guards for UpdateWholePage:
// version-hash binding (issue #1197, frontmatter + markdown together) and the
// shrink circuit breaker (issue #1299). Both must stay inside the funnel callback
// so they evaluate against the write's current content.
func checkUpdateWholePageGuards(currentFM wikipage.FrontMatter, currentMarkdown, md wikipage.Markdown, expectedHash *string, allowShrink bool) error {
	// Hash covers both frontmatter and markdown so frontmatter-only concurrent
	// edits are detected (issue #1197) — checked atomically inside the funnel's write.
	if err := checkContentVersionHash(currentFM, currentMarkdown, expectedHash); err != nil {
		return err
	}
	// Shrink circuit breaker (issue #1299): atomic with the write, so it always
	// evaluates against the funnel's current content. Supersedes the #1126
	// pre-request wipe guard, which raced between its read and the write.
	return checkShrinkBreaker(currentMarkdown, md, allowShrink)
}

// mergeReservedSubtrees builds the fm to write for a whole-page save. The
// client's fm replaces user keys wholesale, but reserved top-level subtrees the
// client did NOT send (page_app_state, checklists, …) must survive (ADR-0010's
// preserve rule) — AND reserved subtrees the client DID send (a new [maps.yard]
// the user just wrote via the editor) must be written, not silently dropped
// because they're reserved.
func mergeReservedSubtrees(fm, currentFM wikipage.FrontMatter) wikipage.FrontMatter {
	fmForWrite := make(wikipage.FrontMatter, len(fm)+1)
	for k, v := range fm {
		fmForWrite[k] = v
	}
	for _, k := range wikipage.ReservedTopLevelKeys() {
		if v, ok := currentFM[k]; ok {
			// Client omitted this reserved key: preserve current.
			if _, sent := fm[k]; !sent {
				fmForWrite[k] = v
			}
		}
	}
	return fmForWrite
}

// computePageSizeAndHash returns the whole-page byte size and full-page version
// hash (frontmatter + markdown). Used by UpdatePage and UpdateWholePage
// responses.
// page_byte_size mirrors the history service's ByteSize unit: the whole page
// text (frontmatter + markdown) as combined on disk, so agents can compare a
// write's outcome directly against PageHistoryService entries.
func computePageSizeAndHash(fm wikipage.FrontMatter, md wikipage.Markdown) (string, int64, error) {
	wholeText, err := wikipage.CombineFrontMatterAndMarkdown(fm, md)
	if err != nil {
		return "", 0, status.Errorf(codes.Internal, "failed to compute page byte size: %v", err)
	}
	return computePageHash(fm, md), int64(len(wholeText)), nil
}

// computeBodySizeAndHash returns the whole-page byte size together with the
// body-only version_hash (SHA256 of markdown only). Used by UpdatePageContent
// and WritePageSection responses, so the returned token chains into the next
// body write without being invalidated by an intervening metadata-only write
// (issue #1440).
func computeBodySizeAndHash(fm wikipage.FrontMatter, md wikipage.Markdown) (string, int64, error) {
	wholeText, err := wikipage.CombineFrontMatterAndMarkdown(fm, md)
	if err != nil {
		return "", 0, status.Errorf(codes.Internal, "failed to compute page byte size: %v", err)
	}
	return computeBodyHash(md), int64(len(wholeText)), nil
}

// updateWholePageResponse builds the success response for UpdateWholePage.
func updateWholePageResponse(fm wikipage.FrontMatter, md wikipage.Markdown) (*apiv1.UpdateWholePageResponse, error) {
	versionHash, pageByteSize, err := computePageSizeAndHash(fm, md)
	if err != nil {
		return nil, err
	}
	return &apiv1.UpdateWholePageResponse{
		Success:      true,
		VersionHash:  versionHash,
		PageByteSize: pageByteSize,
	}, nil
}

// checkShrinkBreaker is the shrink circuit breaker (issue #1299): it rejects a
// write whose candidate markdown would leave the page under 10% of its current
// size (current ≥ minExistingSizeBytes), returning FailedPrecondition naming
// both sizes, the override flag, and safer alternatives. The 1KB floor avoids
// blocking legitimate edits on short pages. allowShrink bypasses the check for
// callers that intend the drastic shrink. Runs inside the atomic write funnel
// so it always sees the funnel's current content; supersedes the #1126
// pre-request wipe guard, which raced between its read and the write.
//
// Writes that touch the page-app shape are skipped: the page-app prose guard
// owns that failure mode with a more specific message, and a breaker trip here
// would shadow it.
// The bool IS the caller's allow_shrink request field; bypass-vs-guard is the
// whole point of this function.
// revive:disable-next-line:flag-parameter
func checkShrinkBreaker(currentContent, candidateContent wikipage.Markdown, allowShrink bool) error {
	const (
		minExistingSizeBytes = 1024
		shrinkThreshold      = 10
	)

	_, _, oldFound := splitPageAppBody(string(currentContent))
	_, _, newFound := splitPageAppBody(string(candidateContent))
	if oldFound || newFound {
		return nil
	}

	if allowShrink || len(currentContent) < minExistingSizeBytes {
		return nil
	}
	newSize := len(candidateContent)
	currentSize := len(currentContent)
	if newSize > 0 && newSize*shrinkThreshold < currentSize {
		return status.Errorf(codes.FailedPrecondition,
			"shrink circuit breaker: new content (%d bytes) is only %.1f%% of current page size (%d bytes); "+
				"this would silently drop most of the page. "+
				"For partial edits, use UpdatePageContent (surgical body patches with version hash), "+
				"MergeFrontmatter (merge specific frontmatter keys), or "+
				"ClearPageContent (explicit body clear with confirm_clear). "+
				"If the drastic shrink is intended, re-send with allow_shrink=true.",
			newSize, float64(newSize)/float64(currentSize)*100, currentSize)
	}
	return nil
}

// ListTemplates implements the ListTemplates RPC.
// Returns all pages marked as templates (with template: true frontmatter).
func (s *Server) ListTemplates(_ context.Context, req *apiv1.ListTemplatesRequest) (*apiv1.ListTemplatesResponse, error) {
	// Build exclusion set
	excludeSet := make(map[string]bool)
	for _, id := range req.ExcludeIdentifiers {
		excludeSet[id] = true
	}

	// Query pages with wiki.template = true. Per the #997 namespace
	// migration, the canonical flag location is wiki.template; pages still
	// carrying the legacy top-level template key get rewritten by the
	// eager system_template_namespace_migration on startup, so the index
	// converges on the new location shortly after process start.
	templatePages := s.frontmatterIndexQueryer.QueryExactMatch("wiki.template", "true")

	templates := make([]*apiv1.TemplateInfo, 0, len(templatePages))
	for _, pageID := range templatePages {
		// Skip excluded identifiers
		if excludeSet[string(pageID)] {
			continue
		}

		// Read frontmatter to get title and description
		_, fm, err := s.pageReaderMutator.ReadFrontMatter(pageID)
		if err != nil {
			// Skip pages that can't be read
			continue
		}

		template := &apiv1.TemplateInfo{
			Identifier: string(pageID),
		}

		// Get title
		if title, ok := fm["title"].(string); ok {
			template.Title = title
		}

		// Get description
		if desc, ok := fm["description"].(string); ok {
			template.Description = desc
		}

		templates = append(templates, template)
	}

	return &apiv1.ListTemplatesResponse{
		Templates: templates,
	}, nil
}

// WatchPage implements the WatchPage RPC for real-time page content change notifications.
// It streams the current version_hash of the page content when it changes.
func (s *Server) WatchPage(req *apiv1.WatchPageRequest, stream apiv1.PageManagementService_WatchPageServer) error {
	if req.Page == "" {
		return status.Error(codes.InvalidArgument, pageNameRequiredErr)
	}

	pageID := wikipage.PageIdentifier(req.Page)
	if authErr := requireAuthorized(stream.Context(), s.pageReaderMutator, pageID); authErr != nil {
		return authErr
	}
	interval := resolveCheckInterval(req.GetCheckIntervalMs())

	// Read initial content hash and mod time
	hash, modTime, err := s.readPageHashAndModTime(pageID)
	if err != nil {
		if os.IsNotExist(err) {
			return status.Errorf(codes.NotFound, pageNotFoundErrFmt, req.Page)
		}
		return status.Errorf(codes.Internal, failedToReadPageErrFmt, err)
	}

	lastHash := hash

	// Send initial hash and mod time immediately
	if err := stream.Send(&apiv1.WatchPageResponse{
		VersionHash:  lastHash,
		LastModified: timestamppb.New(modTime),
	}); err != nil {
		return err
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Stream updates when content changes
	for {
		select {
		case <-ticker.C:
			newHash, err := s.sendPageUpdateIfChanged(stream, pageID, lastHash)
			if err != nil {
				return err
			}
			lastHash = newHash

		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

// ReadPageOutline implements the ReadPageOutline RPC.
func (s *Server) ReadPageOutline(ctx context.Context, req *apiv1.ReadPageOutlineRequest) (*apiv1.ReadPageOutlineResponse, error) {
	if authErr := requireAuthorized(ctx, s.pageReaderMutator, wikipage.PageIdentifier(req.Page)); authErr != nil {
		return nil, authErr
	}

	markdown, _, err := s.readMarkdownAndFrontMatter(string(req.Page))
	if err != nil {
		return nil, err
	}

	return &apiv1.ReadPageOutlineResponse{
		Headings:    parseHeadings(string(markdown)),
		TotalBytes:  int64(len(markdown)),
		VersionHash: computeBodyHash(markdown),
	}, nil
}

// readMarkdownAndFrontMatter reads both artifacts for the read-path RPCs
// (outline, section): markdown with not-found mapped to the standard NotFound
// response and other failures to Internal, frontmatter tolerating NotExist
// (no frontmatter file = zero fm), and any other frontmatter read failure
// mapped to Internal.
func (s *Server) readMarkdownAndFrontMatter(page string) (wikipage.Markdown, wikipage.FrontMatter, error) {
	_, markdown, err := s.pageReaderMutator.ReadMarkdown(wikipage.PageIdentifier(page))
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, status.Errorf(codes.NotFound, pageNotFoundErrFmt, page)
		}
		return "", nil, status.Errorf(codes.Internal, failedToReadPageErrFmt, err)
	}
	_, frontmatter, fmErr := s.pageReaderMutator.ReadFrontMatter(wikipage.PageIdentifier(page))
	if fmErr != nil && !os.IsNotExist(fmErr) {
		return "", nil, status.Errorf(codes.Internal, failedToReadFrontmatterErrFmt, fmErr)
	}
	return markdown, frontmatter, nil
}

// ReadPageSection implements the ReadPageSection RPC.
func (s *Server) ReadPageSection(ctx context.Context, req *apiv1.ReadPageSectionRequest) (*apiv1.ReadPageSectionResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, "page is required")
	}

	if authErr := requireAuthorized(ctx, s.pageReaderMutator, wikipage.PageIdentifier(req.Page)); authErr != nil {
		return nil, authErr
	}

	markdown, _, err := s.readMarkdownAndFrontMatter(string(req.Page))
	if err != nil {
		return nil, err
	}

	versionHash := computeBodyHash(markdown)
	if err := checkBodyVersionHashString(versionHash, req.ExpectedVersionHash); err != nil {
		return nil, err
	}

	totalBytes := int64(len(markdown))
	section, err := slicePageSection(string(markdown), req.ByteOffset, req.ByteLength, totalBytes)
	if err != nil {
		return nil, err
	}

	return &apiv1.ReadPageSectionResponse{
		ContentMarkdown: section,
		ByteOffset:      req.ByteOffset,
		ByteLength:      req.ByteLength,
		TotalBytes:      totalBytes,
		VersionHash:     versionHash,
	}, nil
}

// slicePageSection validates a byte-range request against the page's total size,
// then slices the requested section at UTF-8 boundaries. All InvalidArgument /
// Internal responses for ReadPageSection's range logic originate here, keeping
// the RPC handler free of nested range validations.
func slicePageSection(markdown string, byteOffsetBytes, byteLengthBytes, totalBytes int64) (string, error) {
	if byteOffsetBytes < 0 {
		return "", status.Error(codes.InvalidArgument, "byte_offset must be non-negative")
	}
	if byteLengthBytes < 0 {
		return "", status.Error(codes.InvalidArgument, "byte_length must be non-negative")
	}
	if byteLengthBytes == 0 && totalBytes > 0 {
		return "", status.Errorf(codes.InvalidArgument,
			"byte_length is required: page has %d bytes; use ReadPageOutline to get valid byte_offset and byte_length values for a specific section",
			totalBytes)
	}
	if byteOffsetBytes > totalBytes || byteLengthBytes > totalBytes-byteOffsetBytes {
		return "", status.Errorf(codes.InvalidArgument, "byte range exceeds page length: offset %d length %d total %d", byteOffsetBytes, byteLengthBytes, totalBytes)
	}

	start := int(byteOffsetBytes)
	end := int(byteOffsetBytes + byteLengthBytes)
	if !isUTF8Boundary(markdown, start) || !isUTF8Boundary(markdown, end) {
		return "", status.Error(codes.InvalidArgument, "byte range must align to UTF-8 character boundaries")
	}

	section := markdown[start:end]
	if !utf8.ValidString(section) {
		return "", status.Error(codes.Internal, "page section is not valid UTF-8")
	}
	return section, nil
}

func isUTF8Boundary(content string, index int) bool {
	if index == 0 || index == len(content) {
		return true
	}

	return index > 0 && index < len(content) && utf8.RuneStart(content[index])
}

// writePageSectionMaxAddedBytes caps the text a single WritePageSection
// append/prepend may add, so one call cannot balloon a page unnoticed.
const writePageSectionMaxAddedBytes = 64 * 1024

// WritePageSection implements the WritePageSection RPC.
// It addresses a byte range exactly like ReadPageSection and replaces, appends
// to, or prepends to that range. expected_version_hash is mandatory.
func (s *Server) WritePageSection(ctx context.Context, req *apiv1.WritePageSectionRequest) (*apiv1.WritePageSectionResponse, error) {
	if req.Page == "" {
		return nil, status.Error(codes.InvalidArgument, pageNameRequiredErr)
	}
	if req.ExpectedVersionHash == "" {
		return nil, status.Error(codes.FailedPrecondition,
			"expected_version_hash is required for WritePageSection; pass the version_hash from a prior ReadPageOutline or ReadPageSection call")
	}
	if req.Mode == apiv1.WritePageSectionMode_WRITE_PAGE_SECTION_MODE_UNSPECIFIED {
		return nil, status.Error(codes.InvalidArgument, "mode is required: replace, append, or prepend")
	}
	if strings.TrimSpace(req.ContentMarkdown) == "" {
		return nil, status.Error(codes.InvalidArgument, "content_markdown cannot be empty")
	}
	if err := templating.ValidateTemplate(req.ContentMarkdown); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, invalidTemplateErrFmt, err)
	}

	originalMarkdown, preErr := s.guardAuthorizeAndReadMarkdown(ctx, wikipage.PageIdentifier(req.Page))
	if preErr != nil {
		return nil, preErr
	}

	var capturedFM wikipage.FrontMatter
	versionHash, pageByteSize, err := s.writeMarkdownAndVerify(
		ctx,
		wikipage.PageIdentifier(req.Page),
		originalMarkdown,
		req.GetAllowShrink(),
		writePageSectionModifier(req, &capturedFM),
		&capturedFM,
	)
	if err != nil {
		return nil, err
	}
	return &apiv1.WritePageSectionResponse{
		Success:      true,
		VersionHash:  versionHash,
		PageByteSize: pageByteSize,
	}, nil
}

// writePageSectionModifier builds the atomic modifier for WritePageSection:
// version-hash check, range validation, mode application and the shrink
// circuit breaker, all under the funnel's write lock.
func writePageSectionModifier(req *apiv1.WritePageSectionRequest, capturedFM *wikipage.FrontMatter) func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
	return func(currentFM wikipage.FrontMatter, currentMarkdown wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		*capturedFM = currentFM

		// Body-write OCC check: WritePageSection writes only the body, so a
		// metadata-only write must not cause a spurious rejection (issue #1440).
		if err := checkBodyWriteVersionHash(currentFM, currentMarkdown, &req.ExpectedVersionHash); err != nil {
			return nil, "", err
		}

		candidate, err := applyPageSectionWrite(string(currentMarkdown), req)
		if err != nil {
			return nil, "", err
		}

		if err := checkShrinkBreaker(currentMarkdown, candidate, req.AllowShrink); err != nil {
			return nil, "", err
		}
		return currentFM, candidate, nil
	}
}

// applyPageSectionWrite validates the requested byte range and applies the
// write mode, enforcing the size guards for each mode.
func applyPageSectionWrite(markdown string, req *apiv1.WritePageSectionRequest) (wikipage.Markdown, error) {
	if err := validatePageSectionWriteRange(markdown, req); err != nil {
		return "", err
	}
	start := int(req.ByteOffset)
	end := int(req.ByteOffset + req.ByteLength)
	addedLen := len(req.ContentMarkdown)

	switch req.Mode {
	case apiv1.WritePageSectionMode_WRITE_PAGE_SECTION_MODE_REPLACE:
		sectionLen := end - start
		if addedLen > snippetReplacementMaxRatio*sectionLen {
			return "", status.Errorf(codes.InvalidArgument,
				"section write guard: content_markdown (%d bytes) is more than %dx the size of the addressed section (%d bytes) — "+
					"content_markdown must be ONLY the replacement for that section, not a full page body. "+
					"To add text without restating the section, use mode=append or mode=prepend. "+
					wholePageRewriteHint,
				addedLen, snippetReplacementMaxRatio, sectionLen)
		}
		const (
			minSectionSizeBytes    = 1024
			sectionShrinkThreshold = 10
		)
		if sectionLen >= minSectionSizeBytes && addedLen*sectionShrinkThreshold < sectionLen && !req.AllowShrink {
			return "", status.Errorf(codes.FailedPrecondition,
				"section shrink circuit breaker: replacement content (%d bytes) is only %.1f%% of the addressed section (%d bytes); "+
					"this would silently drop most of the section. Re-send with allow_shrink=true if the drastic shrink is intended.",
				addedLen, float64(addedLen)*100.0/float64(sectionLen), sectionLen)
		}
		return wikipage.Markdown(markdown[:start] + req.ContentMarkdown + markdown[end:]), nil
	case apiv1.WritePageSectionMode_WRITE_PAGE_SECTION_MODE_APPEND, apiv1.WritePageSectionMode_WRITE_PAGE_SECTION_MODE_PREPEND:
		if addedLen > writePageSectionMaxAddedBytes {
			return "", status.Errorf(codes.InvalidArgument,
				"section write guard: content_markdown (%d bytes) exceeds the %d byte limit for append/prepend; "+
					"split the addition across several calls",
				addedLen, writePageSectionMaxAddedBytes)
		}
		if req.Mode == apiv1.WritePageSectionMode_WRITE_PAGE_SECTION_MODE_APPEND {
			return wikipage.Markdown(markdown[:end] + req.ContentMarkdown + markdown[end:]), nil
		}
		return wikipage.Markdown(markdown[:start] + req.ContentMarkdown + markdown[start:]), nil
	default:
		return "", status.Errorf(codes.InvalidArgument, "unsupported mode %v", req.Mode)
	}
}

// validatePageSectionWriteRange validates the addressed byte range. REPLACE
// genuinely slices the range, so it gets the strict ReadPageSection checks.
// APPEND/PREPEND only use an offset, so an empty section (byte_length 0, e.g. a
// final heading with nothing under it yet) is allowed.
func validatePageSectionWriteRange(markdown string, req *apiv1.WritePageSectionRequest) error {
	totalBytes := int64(len(markdown))
	isInsertion := req.Mode == apiv1.WritePageSectionMode_WRITE_PAGE_SECTION_MODE_APPEND ||
		req.Mode == apiv1.WritePageSectionMode_WRITE_PAGE_SECTION_MODE_PREPEND
	if req.Mode == apiv1.WritePageSectionMode_WRITE_PAGE_SECTION_MODE_REPLACE && req.ByteLength == 0 {
		return status.Error(codes.InvalidArgument,
			"section write guard: mode=replace needs a non-empty addressed section (byte_length > 0); "+
				"to add text to an empty section, use mode=append or mode=prepend")
	}
	if !isInsertion || req.ByteLength != 0 {
		_, err := slicePageSection(markdown, req.ByteOffset, req.ByteLength, totalBytes)
		return err
	}
	if req.ByteOffset < 0 {
		return status.Error(codes.InvalidArgument, "byte_offset must be non-negative")
	}
	if req.ByteOffset > totalBytes {
		return status.Errorf(codes.InvalidArgument, "byte range exceeds page length: offset %d length 0 total %d", req.ByteOffset, totalBytes)
	}
	if !isUTF8Boundary(markdown, int(req.ByteOffset)) {
		return status.Error(codes.InvalidArgument, "byte range must align to UTF-8 character boundaries")
	}
	return nil
}
