// Package checklistmutator owns every mutation to checklist data and the
// wiki-managed metadata that shadows it under wiki.checklists.*.
//
// Per ADR-0009 and ADR-0010, checklist mutations must funnel through this
// package so that per-item created_at/updated_at, completed_at/completed_by,
// per-list sync_token, and tombstones advance correctly. ChecklistService
// gRPC handlers, web UI form handlers, future CalDAV PUT/DELETE handlers,
// and the migration job are all expected callers.
//
// The package never accepts wiki-managed fields from input — they are
// derived from the caller's tailscale.IdentityValue and the injected
// Clock + ULID generator. Concurrent mutations are serialized through a
// per-page mutex.
package checklistmutator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/ulid"
	"github.com/brendanjerwin/simple_wiki/server/pagestore"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// Clocker returns the current time. Production uses time.Now via SystemClock;
// tests inject a deterministic clock for predictable timestamps.
type Clocker interface {
	Now() time.Time
}

// SystemClock returns time.Now wrapped in a Clocker.
type SystemClock struct{}

// Now returns the current wall-clock time.
func (SystemClock) Now() time.Time { return time.Now() }

// TombstoneTTL is the minimum lifetime of a deletion tombstone before it
// becomes eligible for lazy GC. Per ADR-0009, GC runs on the next
// mutation/read of the affected list — so the actual lifetime is "at least
// 7 days, in practice possibly more depending on activity."
const TombstoneTTL = 7 * 24 * time.Hour

// SortOrderStep is the conventional spacing between adjacent items'
// sort_order values when AddItem appends to the end of a list. Sparse
// integer ordering lets ReorderItem bisect new positions without
// re-densifying the entire list.
const SortOrderStep int64 = 1000

// errUIDRequiredMsg is the InvalidArgument message returned when a
// mutator method is called with an empty uid. Pulled out so the
// repeated literal doesn't trip the "string literal appears N times"
// linter and so the wording stays consistent.
const errUIDRequiredMsg = "uid is required"

const doubleQuoteString = `"`

// errListNameRequired is the InvalidArgument message returned when a
// mutator method is called with an empty list_name. Pulled out so the
// repeated literal doesn't trip the "string literal appears N times"
// linter and so the wording stays consistent.
const errListNameRequired = "list_name is required"

// Subscriber receives a notification after every successful checklist
// mutation. Optional — set via Mutator.SetSubscriber. The Keep bridge's
// SyncDebouncer is the production subscriber; tests typically leave it
// unset.
//
// The mutator calls OnChecklistMutated synchronously after the write
// has committed but before returning to the caller, so subscribers
// must be cheap (debounce + enqueue is fine; doing real I/O here
// would slow every wiki edit).
type Subscriber interface {
	OnChecklistMutated(page, listName string, identity tailscale.IdentityValue)
}

// PausedChecker reports whether any connector subscription on the
// given checklist is currently paused. Used by the tombstone GC walker
// to extend retention beyond the default TTL when a subscription is
// paused — otherwise a long pause (auth_failed → reconnect after
// >7 days) would lose the deletion replay because the tombstone got
// collected on a wiki edit during the pause window.
//
// The bootstrap fan-out implementation queries every configured
// connector (Tasks, Keep when it gains a paused state); the per-
// connector check is `Connector.IsChecklistPaused(profileID, page,
// listName)` and the fan-out aggregates with OR.
//
// Optional: callers that don't wire a checker get the default TTL
// behavior, which is the right answer for systems without paused-
// subscription support.
type PausedChecker interface {
	// IsAnyChecklistBindingPaused returns true if at least one
	// active subscription on (page, listName) is in the paused state
	// across all configured connectors.
	IsAnyChecklistBindingPaused(page, listName string) bool
}

// Mutator is the single funnel for checklist mutations. Construct one per
// process via New; share across handlers.
type Mutator struct {
	pages wikipage.PageReaderMutator
	clock Clocker
	ulids ulid.Generator

	// pageMu is a sync.Map keyed by page identifier whose values are
	// *sync.Mutex serializing concurrent mutations on that page. The
	// map grows monotonically; its size is bounded by the number of
	// distinct pages with checklists ever mutated by this process,
	// which is finite in practice. Each entry costs one *sync.Mutex
	// (8 bytes pointer + ~24 byte mutex on 64-bit), well below
	// observable RAM pressure for any realistic wiki.
	pageMu sync.Map

	// subMu protects subscribers. We use atomic.Value-style "set once,
	// read many" — the mutex only serializes SetSubscriber/AddSubscriber
	// callers against each other; readers (notify) take a brief read
	// of the slice header.
	//
	// Multiple subscribers (slice, not single pointer) so each
	// connector — Keep, Tasks, future iCloud — receives every
	// post-mutation notify. A single-slot subscriber meant the
	// last-registered connector was the only one whose debouncer
	// got triggered, which was the user-reported "Tasks never
	// receives outbound triggers from the wiki UI" bug.
	subMu       sync.RWMutex
	subscribers []Subscriber

	// pausedCheckerMu + pausedChecker: optional hook used by the GC
	// walker to retain tombstones when a connector subscription on
	// (page, listName) is paused. Set via SetPausedChecker; the
	// default (nil) behaves as "no subscription is paused", i.e.
	// the legacy 7-day TTL.
	pausedCheckerMu sync.RWMutex
	pausedChecker   PausedChecker
}

// SetSubscriber replaces the subscriber list with exactly the given
// subscriber. Pass nil to detach all subscribers. Prefer AddSubscriber
// in production code where multiple connectors must receive notifies.
//
// Safe to call concurrently with mutations; the next mutation observes
// the new subscriber set.
func (m *Mutator) SetSubscriber(sub Subscriber) {
	m.subMu.Lock()
	defer m.subMu.Unlock()
	if sub == nil {
		m.subscribers = nil
		return
	}
	m.subscribers = []Subscriber{sub}
}

// AddSubscriber appends a subscriber to the fan-out list. Every
// subsequent mutation calls OnChecklistMutated on each registered
// subscriber in registration order. Use this when multiple connectors
// (Keep, Tasks, …) all need to react to wiki-side checklist edits.
//
// Safe to call concurrently with mutations; the next mutation observes
// the appended subscriber.
func (m *Mutator) AddSubscriber(sub Subscriber) {
	if sub == nil {
		return
	}
	m.subMu.Lock()
	defer m.subMu.Unlock()
	m.subscribers = append(m.subscribers, sub)
}

// notify fires every registered subscriber. Called at the tail of
// every successful mutating method. Subscriber hooks are expected to
// be cheap (debounce/enqueue) — slow work in OnChecklistMutated would
// drag every wiki edit. Any error from a subscriber is its own
// problem to log; the mutation has already committed.
func (m *Mutator) notify(page, listName string, identity tailscale.IdentityValue) {
	m.subMu.RLock()
	// Snapshot the slice header so we don't hold the read lock across
	// subscriber callbacks (which could deadlock if a subscriber
	// re-enters the mutator).
	subs := make([]Subscriber, len(m.subscribers))
	copy(subs, m.subscribers)
	m.subMu.RUnlock()
	for _, sub := range subs {
		sub.OnChecklistMutated(page, listName, identity)
	}
}

// New constructs a Mutator with the given dependencies.
//
// pages: the page-store backing the wiki (typically server.Site).
// clock: SystemClock in production; a fake in tests.
// ulids: ulid.NewSystemGenerator() in production; a SequenceGenerator/
// FixedGenerator in tests.
func New(pages wikipage.PageReaderMutator, clock Clocker, ulids ulid.Generator) *Mutator {
	return &Mutator{
		pages: pages,
		clock: clock,
		ulids: ulids,
	}
}

// AddItemArgs carries the user-mutable fields a caller may set when
// creating an item. Fields beyond Text are optional.
type AddItemArgs struct {
	Text         string
	Tags         []string
	Description  *string
	Due          *time.Time
	SortOrder    *int64
	AlarmPayload *string
}

// UpdateItemArgs carries the user-mutable fields a caller may set when
// updating an item. Nil-pointer fields mean "leave unchanged"; an empty-
// string pointer means "clear" only for the optional fields.
type UpdateItemArgs struct {
	Text            *string
	Tags            []string // when non-nil, replaces; nil means "leave unchanged"
	TagsSet         bool     // explicit "tags were provided" flag, since nil and empty-slice are distinguishable
	Description     *string
	DescriptionSet  bool
	Due             *time.Time
	DueSet          bool
	AlarmPayload    *string
	AlarmPayloadSet bool
}

// DeduplicateScope names which item states are eligible for bulk duplicate
// compaction.
type DeduplicateScope int

const (
	DeduplicateOpenItems DeduplicateScope = iota
	DeduplicateAllItems
)

// Errors returned by the mutator. RPC handlers map these to gRPC codes.
var (
	// ErrItemNotFound is returned when the requested uid does not exist on
	// the named checklist.
	ErrItemNotFound = errors.New("checklist item not found")
	// ErrListNotFound is returned when the requested checklist does not
	// exist on the page.
	ErrListNotFound = errors.New("checklist not found")
	// ErrPageNotFound is returned when the requested page does not exist.
	ErrPageNotFound = errors.New("page not found")
	// ErrDuplicateOpenItem is returned when an add would create a second
	// unchecked item with the same user-visible text in the same checklist.
	ErrDuplicateOpenItem = errors.New("duplicate open checklist item")
	// ErrListAlreadyExists is returned when a rename would overwrite an
	// existing checklist on the page.
	ErrListAlreadyExists = errors.New("checklist already exists")
	// errNoChange lets an atomic-modifier callback abandon the write when the
	// requested mutation turned out to be a no-op.
	errNoChange = errors.New("checklist unchanged")
)

type frontMatterAndMarkdownModifier interface {
	ModifyFrontMatterAndMarkdown(
		wikipage.PageIdentifier,
		func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error),
		wikipage.Identity,
	) error
}

type existingFrontMatterAndMarkdownModifier interface {
	ModifyExistingFrontMatterAndMarkdown(
		wikipage.PageIdentifier,
		func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error),
		wikipage.Identity,
	) error
}

// AddItem appends a new item to the named checklist on page. The wiki
// generates the uid and stamps created_at = updated_at = clock.Now().
// automated is derived from identity.IsAgent(); completed_by is left
// unset (the new item is not checked yet).
//
// The event log entry is attributed via UserSource(identity.LoginName()).
// Connectors' inbound applies should call addItemImpl directly with
// ConnectorSource(...) instead — see sync_helpers.go.
func (m *Mutator) AddItem(ctx context.Context, page, listName string, args AddItemArgs, identity tailscale.IdentityValue) (*apiv1.ChecklistItem, *apiv1.Checklist, error) {
	return m.addItemImpl(ctx, page, listName, args, identity, UserSource(identity.LoginName()))
}

// addItemImpl is the source-aware internal entry point. AddItem (public,
// user-driven) and AddItemForSync (connector-driven) both delegate here
// after computing their respective Source. Per ADR-0015, the source
// drives the event-log attribution used by the engine's causal merge
// rule.
func (m *Mutator) addItemImpl(_ context.Context, page, listName string, args AddItemArgs, identity tailscale.IdentityValue, source Source) (*apiv1.ChecklistItem, *apiv1.Checklist, error) {
	listName = wikipage.NormalizeListName(listName)
	if listName == "" {
		return nil, nil, status.Error(codes.InvalidArgument, errListNameRequired)
	}
	if strings.TrimSpace(args.Text) == "" {
		return nil, nil, status.Error(codes.InvalidArgument, "text is required")
	}

	var item *apiv1.ChecklistItem
	checklist, err := m.mutateChecklist(page, identity, listName, nil, func(checklist *apiv1.Checklist) error {
		if hasOpenItemWithText(checklist, args.Text) {
			return fmt.Errorf("%w: %q", ErrDuplicateOpenItem, args.Text)
		}

		now := m.clock.Now()
		item = &apiv1.ChecklistItem{
			Uid:          m.ulids.NewULID(),
			Text:         args.Text,
			Tags:         append([]string(nil), args.Tags...),
			SortOrder:    nextSortOrder(checklist.Items),
			Description:  args.Description,
			AlarmPayload: args.AlarmPayload,
			CreatedAt:    timestamppb.New(now),
			UpdatedAt:    timestamppb.New(now),
			Automated:    identity.IsAgent(),
		}
		if args.SortOrder != nil {
			item.SortOrder = *args.SortOrder
		}
		if args.Due != nil {
			item.Due = timestamppb.New(*args.Due)
		}

		checklist.Items = append(checklist.Items, item)
		sortItems(checklist.Items)
		bumpSyncToken(checklist, now)
		m.pruneTombstones(page, listName, checklist, now)

		// Emit event AFTER mutation, BEFORE the write, while we still hold
		// the lock. Per ADR-0015: seq monotonicity is the engine's causal
		// authority and must not race.
		appendEvent(checklist, addEventForItem(item, source), now)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	m.notify(page, listName, identity)
	return item, checklist, nil
}

func addEventForItem(item *apiv1.ChecklistItem, source Source) *apiv1.ChecklistEvent {
	textCopy := item.Text
	checkedCopy := item.Checked
	sortOrderCopy := item.SortOrder
	ev := &apiv1.ChecklistEvent{
		Src:       source.String(),
		Op:        "add",
		Uid:       item.Uid,
		Text:      &textCopy,
		Checked:   &checkedCopy,
		Tags:      append([]string(nil), item.Tags...),
		TagsSet:   true,
		SortOrder: &sortOrderCopy,
	}
	if item.Description != nil {
		descCopy := *item.Description
		ev.Description = &descCopy
	}
	if item.Due != nil {
		ev.Due = item.Due
	}
	return ev
}

func hasOpenItemWithText(checklist *apiv1.Checklist, text string) bool {
	normalizedText := strings.TrimSpace(text)
	for _, item := range checklist.GetItems() {
		if item.GetChecked() {
			continue
		}
		if strings.TrimSpace(item.GetText()) == normalizedText {
			return true
		}
	}
	return false
}

// applyUserMutableFields applies the user-mutable fields from args to item,
// returning whether anything actually changed. Wiki-managed fields on item
// (created_at, updated_at, completed_at, completed_by, automated) are not
// touched here — callers are responsible for stamping those after a true
// return. Used by both UpdateItem and UpsertFromCalDAV so the per-field
// comparison logic stays in one place.
func applyUserMutableFields(item *apiv1.ChecklistItem, args UpdateItemArgs) bool {
	changed := false
	if args.Text != nil && *args.Text != item.Text {
		item.Text = *args.Text
		changed = true
	}
	if args.TagsSet && !slicesEqual(args.Tags, item.Tags) {
		item.Tags = append([]string(nil), args.Tags...)
		changed = true
	}
	if args.DescriptionSet && !stringPtrEqual(args.Description, item.Description) {
		item.Description = args.Description
		changed = true
	}
	if args.DueSet && !timeAndTimestampEqual(args.Due, item.Due) {
		if args.Due == nil {
			item.Due = nil
		} else {
			item.Due = timestamppb.New(*args.Due)
		}
		changed = true
	}
	if args.AlarmPayloadSet && !stringPtrEqual(args.AlarmPayload, item.AlarmPayload) {
		item.AlarmPayload = args.AlarmPayload
		changed = true
	}
	return changed
}

// UpdateItem mutates user-mutable fields of an existing item. Wiki-managed
// fields on the request are ignored; updated_at is server-stamped.
func (m *Mutator) UpdateItem(_ context.Context, page, listName, uid string, args UpdateItemArgs, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue) (*apiv1.ChecklistItem, *apiv1.Checklist, error) {
	return m.updateItemImpl(page, listName, uid, args, expectedUpdatedAt, identity, UserSource(identity.LoginName()))
}

// itemUpdateEvent describes only the fields that actually changed, so engine
// readers see deltas (Text/Tags/Due/…) rather than the "bulk_update" op alone.
func itemUpdateEvent(item *apiv1.ChecklistItem, args UpdateItemArgs, source Source) *apiv1.ChecklistEvent {
	ev := &apiv1.ChecklistEvent{
		Src: source.String(),
		Op:  "bulk_update",
		Uid: item.Uid,
	}
	if args.Text != nil {
		textCopy := *args.Text
		ev.Text = &textCopy
	}
	if args.TagsSet {
		ev.Tags = append([]string(nil), item.Tags...)
		ev.TagsSet = true
	}
	if args.DescriptionSet && item.Description != nil {
		descCopy := *item.Description
		ev.Description = &descCopy
	}
	if args.DueSet {
		ev.Due = item.Due
	}
	return ev
}

// updateItemImpl is the source-aware internal entry point.
func (m *Mutator) updateItemImpl(page, listName, uid string, args UpdateItemArgs, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue, source Source) (*apiv1.ChecklistItem, *apiv1.Checklist, error) {
	listName = wikipage.NormalizeListName(listName)
	if uid == "" {
		return nil, nil, status.Error(codes.InvalidArgument, errUIDRequiredMsg)
	}

	var item *apiv1.ChecklistItem
	checklist, err := m.mutateChecklist(page, identity, listName, expectedUpdatedAt, func(checklist *apiv1.Checklist) error {
		idx, found, err := requireItem(checklist, uid)
		if err != nil {
			return err
		}
		item = found

		changed := applyUserMutableFields(item, args)

		now := m.clock.Now()
		if changed {
			item.UpdatedAt = timestamppb.New(now)
			bumpSyncToken(checklist, now)
			appendEvent(checklist, itemUpdateEvent(item, args, source), now)
		}
		m.pruneTombstones(page, listName, checklist, now)
		checklist.Items[idx] = item
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	m.notify(page, listName, identity)
	return item, checklist, nil
}

// ToggleItem flips the checked field. False→true sets completed_at and
// completed_by; true→false clears both.
func (m *Mutator) ToggleItem(ctx context.Context, page, listName, uid string, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue) (*apiv1.ChecklistItem, *apiv1.Checklist, error) {
	return m.toggleItemImpl(ctx, page, listName, uid, expectedUpdatedAt, identity, UserSource(identity.LoginName()))
}

// toggleItemImpl is the source-aware internal entry point.
func (m *Mutator) toggleItemImpl(_ context.Context, page, listName, uid string, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue, source Source) (*apiv1.ChecklistItem, *apiv1.Checklist, error) {
	listName = wikipage.NormalizeListName(listName)
	if uid == "" {
		return nil, nil, status.Error(codes.InvalidArgument, errUIDRequiredMsg)
	}

	var item *apiv1.ChecklistItem
	checklist, err := m.mutateChecklist(page, identity, listName, expectedUpdatedAt, func(checklist *apiv1.Checklist) error {
		idx, found, err := requireItem(checklist, uid)
		if err != nil {
			return err
		}
		item = found

		now := m.clock.Now()
		item.Checked = !item.Checked
		if item.Checked {
			item.CompletedAt = timestamppb.New(now)
			name := identity.Name()
			item.CompletedBy = &name
		} else {
			item.CompletedAt = nil
			item.CompletedBy = nil
		}
		item.UpdatedAt = timestamppb.New(now)
		item.Automated = identity.IsAgent()
		bumpSyncToken(checklist, now)
		checkedCopy := item.Checked
		appendEvent(checklist, &apiv1.ChecklistEvent{
			Src:     source.String(),
			Op:      "toggle",
			Uid:     item.Uid,
			Checked: &checkedCopy,
		}, now)
		m.pruneTombstones(page, listName, checklist, now)
		checklist.Items[idx] = item
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	m.notify(page, listName, identity)
	return item, checklist, nil
}

// DeleteItem removes uid from the named checklist and writes a tombstone.
func (m *Mutator) DeleteItem(ctx context.Context, page, listName, uid string, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue) (*apiv1.Checklist, error) {
	return m.deleteItemImpl(ctx, page, listName, uid, expectedUpdatedAt, identity, UserSource(identity.LoginName()))
}

// deleteItemImpl is the source-aware internal entry point.
func (m *Mutator) deleteItemImpl(_ context.Context, page, listName, uid string, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue, source Source) (*apiv1.Checklist, error) {
	listName = wikipage.NormalizeListName(listName)
	if listName == "" {
		return nil, status.Error(codes.InvalidArgument, errListNameRequired)
	}
	if uid == "" {
		return nil, status.Error(codes.InvalidArgument, errUIDRequiredMsg)
	}

	checklist, err := m.mutateChecklist(page, identity, listName, expectedUpdatedAt, func(checklist *apiv1.Checklist) error {
		idx, item, err := requireItem(checklist, uid)
		if err != nil {
			return err
		}

		now := m.clock.Now()
		if deadlineTag, ok := futureDeadlineTag(item.Tags, now); ok {
			return status.Errorf(codes.FailedPrecondition, "Item has a future deadline tag (%s). Cannot delete before that date.", deadlineTag)
		}
		checklist.Items = append(checklist.Items[:idx], checklist.Items[idx+1:]...)
		bumpSyncToken(checklist, now)
		recordDeletedChecklistItem(checklist, uid, now, source)
		m.pruneTombstones(page, listName, checklist, now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.notify(page, listName, identity)
	return checklist, nil
}

// DeleteItems removes every uid in uids from the named checklist in a single
// atomic mutation, writing a tombstone and delete event per removed item and
// advancing sync_token once.
func (m *Mutator) DeleteItems(ctx context.Context, page, listName string, uids []string, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue) (int, *apiv1.Checklist, error) {
	return m.deleteItemsImpl(ctx, page, listName, uids, expectedUpdatedAt, identity, UserSource(identity.LoginName()))
}

func (m *Mutator) deleteItemsImpl(_ context.Context, page, listName string, uids []string, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue, source Source) (int, *apiv1.Checklist, error) {
	listName = wikipage.NormalizeListName(listName)
	if listName == "" {
		return 0, nil, status.Error(codes.InvalidArgument, errListNameRequired)
	}
	uniqueUIDs, targetSet, err := normalizeDeleteUIDs(uids)
	if err != nil {
		return 0, nil, err
	}

	deletedCount := 0
	checklist, err := m.mutateChecklist(page, identity, listName, expectedUpdatedAt, func(checklist *apiv1.Checklist) error {
		now := m.clock.Now()
		if err := validateBatchDeleteTargets(checklist, uniqueUIDs, now); err != nil {
			return err
		}

		kept := make([]*apiv1.ChecklistItem, 0, len(checklist.Items)-len(uniqueUIDs))
		for _, item := range checklist.Items {
			if _, remove := targetSet[item.Uid]; !remove {
				kept = append(kept, item)
			}
		}
		checklist.Items = kept

		bumpSyncToken(checklist, now)
		for _, uid := range uniqueUIDs {
			recordDeletedChecklistItem(checklist, uid, now, source)
		}
		m.pruneTombstones(page, listName, checklist, now)
		deletedCount = len(uniqueUIDs)
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	m.notify(page, listName, identity)
	return deletedCount, checklist, nil
}

func normalizeDeleteUIDs(uids []string) ([]string, map[string]struct{}, error) {
	if len(uids) == 0 {
		return nil, nil, status.Error(codes.InvalidArgument, "at least one uid is required")
	}
	targetSet := make(map[string]struct{}, len(uids))
	uniqueUIDs := make([]string, 0, len(uids))
	for _, uid := range uids {
		if uid == "" {
			return nil, nil, status.Error(codes.InvalidArgument, errUIDRequiredMsg)
		}
		if _, seen := targetSet[uid]; seen {
			continue
		}
		targetSet[uid] = struct{}{}
		uniqueUIDs = append(uniqueUIDs, uid)
	}
	return uniqueUIDs, targetSet, nil
}

func validateBatchDeleteTargets(checklist *apiv1.Checklist, uniqueUIDs []string, now time.Time) error {
	byUID := make(map[string]*apiv1.ChecklistItem, len(checklist.Items))
	for _, item := range checklist.Items {
		byUID[item.Uid] = item
	}
	for _, uid := range uniqueUIDs {
		item, ok := byUID[uid]
		if !ok {
			return ErrItemNotFound
		}
		if deadlineTag, blocked := futureDeadlineTag(item.Tags, now); blocked {
			return status.Errorf(codes.FailedPrecondition, "Item has a future deadline tag (%s). Cannot delete before that date.", deadlineTag)
		}
	}
	return nil
}

// DeduplicateItems removes duplicate checklist items by trimmed text. The
// earliest item in the current sort order is kept for each text value.
func (m *Mutator) DeduplicateItems(_ context.Context, page, listName string, scope DeduplicateScope, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue) (int, *apiv1.Checklist, error) {
	listName = wikipage.NormalizeListName(listName)
	if listName == "" {
		return 0, nil, status.Error(codes.InvalidArgument, errListNameRequired)
	}

	removed := 0
	checklist, err := m.mutateChecklist(page, identity, listName, expectedUpdatedAt, func(checklist *apiv1.Checklist) error {
		removedItems := deduplicateChecklistItems(checklist, scope)
		if len(removedItems) == 0 {
			return errNoChange
		}

		now := m.clock.Now()
		bumpSyncToken(checklist, now)
		source := UserSource(identity.LoginName())
		for _, item := range removedItems {
			recordDeletedChecklistItem(checklist, item.GetUid(), now, source)
		}
		appendEvent(checklist, &apiv1.ChecklistEvent{
			Src: source.String(),
			Op:  "bulk_dedupe",
		}, now)
		m.pruneTombstones(page, listName, checklist, now)
		removed = len(removedItems)
		return nil
	})
	if err != nil {
		if errors.Is(err, errNoChange) {
			return 0, checklist, nil
		}
		return 0, nil, err
	}
	m.notify(page, listName, identity)
	return removed, checklist, nil
}

func deduplicateChecklistItems(checklist *apiv1.Checklist, scope DeduplicateScope) []*apiv1.ChecklistItem {
	seen := map[string]struct{}{}
	deduped := make([]*apiv1.ChecklistItem, 0, len(checklist.GetItems()))
	removed := make([]*apiv1.ChecklistItem, 0)
	for _, item := range checklist.GetItems() {
		key := strings.TrimSpace(item.GetText())
		if item.GetChecked() && scope != DeduplicateAllItems {
			deduped = append(deduped, item)
			continue
		}
		if _, exists := seen[key]; exists {
			removed = append(removed, item)
			continue
		}
		seen[key] = struct{}{}
		deduped = append(deduped, item)
	}
	checklist.Items = deduped
	return removed
}

func recordDeletedChecklistItem(checklist *apiv1.Checklist, uid string, now time.Time, source Source) {
	checklist.Tombstones = append(checklist.Tombstones, &apiv1.Tombstone{
		Uid:       uid,
		DeletedAt: timestamppb.New(now),
		GcAfter:   timestamppb.New(now.Add(TombstoneTTL)),
		SyncToken: checklist.SyncToken,
	})
	appendEvent(checklist, &apiv1.ChecklistEvent{
		Src: source.String(),
		Op:  "delete",
		Uid: uid,
	}, now)
}

// ReorderItem updates an item's sort_order. When the requested value
// would collide with another item, the mutator re-densifies adjacent
// values just enough to make room.
func (m *Mutator) ReorderItem(_ context.Context, page, listName, uid string, newSortOrder int64, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue) (*apiv1.Checklist, error) {
	listName = wikipage.NormalizeListName(listName)
	if uid == "" {
		return nil, status.Error(codes.InvalidArgument, errUIDRequiredMsg)
	}

	checklist, err := m.mutateChecklist(page, identity, listName, expectedUpdatedAt, func(checklist *apiv1.Checklist) error {
		idx, item, err := requireItem(checklist, uid)
		if err != nil {
			return err
		}

		now := m.clock.Now()
		if item.SortOrder != newSortOrder {
			item.SortOrder = newSortOrder
			item.UpdatedAt = timestamppb.New(now)
			// Resolve any collision by re-densifying adjacent items only.
			densifyAroundSortOrder(checklist.Items, idx)
			sortItems(checklist.Items)
			bumpSyncToken(checklist, now)
			sortOrderCopy := item.SortOrder
			appendEvent(checklist, &apiv1.ChecklistEvent{
				Src:       UserSource(identity.LoginName()).String(),
				Op:        "set_sort_order",
				Uid:       item.Uid,
				SortOrder: &sortOrderCopy,
			}, now)
		}
		m.pruneTombstones(page, listName, checklist, now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.notify(page, listName, identity)
	return checklist, nil
}

// RenameChecklist renames a checklist, preserving items and wiki-managed
// metadata while rewriting supported markdown references in the same page write.
func (m *Mutator) RenameChecklist(_ context.Context, page, oldName, newName string, expectedUpdatedAt *time.Time, identity tailscale.IdentityValue) (*apiv1.Checklist, error) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" {
		return nil, status.Error(codes.InvalidArgument, "old_name is required")
	}
	if newName == "" {
		return nil, status.Error(codes.InvalidArgument, "new_name is required")
	}
	if normalized := wikipage.NormalizeListName(newName); normalized != newName {
		return nil, status.Errorf(codes.InvalidArgument, "new_name must be URL-safe: use %q", normalized)
	}

	modifier, ok := m.pages.(frontMatterAndMarkdownModifier)
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "page store does not support atomic frontmatter and markdown modification")
	}

	unlock := m.lockPage(page)
	defer unlock()

	var renamed *apiv1.Checklist
	var actualOldName string
	err := modifier.ModifyFrontMatterAndMarkdown(wikipage.PageIdentifier(page), func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		if fm == nil {
			fm = make(wikipage.FrontMatter)
		}

		var exists bool
		actualOldName, exists = resolveExistingChecklistName(fm, oldName)
		if !exists {
			return nil, "", ErrListNotFound
		}
		if actualOldName == newName {
			return nil, "", status.Error(codes.InvalidArgument, "old_name and new_name must differ")
		}
		if checklistNameExists(fm, newName) {
			return nil, "", ErrListAlreadyExists
		}

		checklist := m.readChecklistForMutation(fm, actualOldName)
		if err := checkExpectedUpdatedAt(checklist, expectedUpdatedAt); err != nil {
			return nil, "", err
		}

		now := m.clock.Now()
		checklist.Name = newName
		bumpSyncToken(checklist, now)
		appendEvent(checklist, &apiv1.ChecklistEvent{
			Src: UserSource(identity.LoginName()).String(),
			Op:  "rename",
		}, now)
		m.pruneTombstones(page, newName, checklist, now)

		encodeChecklist(fm, newName, checklist)
		deleteChecklistName(fm, actualOldName)
		newMarkdown := rewriteChecklistReferences(md, oldName, actualOldName, newName)
		renamed = checklist
		return fm, newMarkdown, nil
	}, identity)
	if err != nil {
		return nil, err
	}

	m.notify(page, actualOldName, identity)
	m.notify(page, newName, identity)
	return renamed, nil
}

func rewriteChecklistReferences(markdown wikipage.Markdown, requestedOldName, storedOldName, newName string) wikipage.Markdown {
	result := string(markdown)
	for _, oldName := range uniqueNonEmptyStrings(requestedOldName, storedOldName) {
		result = rewriteChecklistMacroReferences(result, oldName, newName)
		result = rewriteChecklistElementReferences(result, oldName, newName)
	}
	return wikipage.Markdown(result)
}

func uniqueNonEmptyStrings(values ...string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func rewriteChecklistMacroReferences(markdown, oldName, newName string) string {
	pattern := regexp.MustCompile(`\{\{\s*Checklist\s+("([^"\\]|\\.)*"|'([^'\\]|\\.)*')\s*\}\}`)
	return pattern.ReplaceAllStringFunc(markdown, func(match string) string {
		quoted := regexp.MustCompile(`("([^"\\]|\\.)*"|'([^'\\]|\\.)*')`).FindString(match)
		if quoted == "" || unquoteChecklistAttributeValue(quoted) != oldName {
			return match
		}
		return strings.Replace(match, quoted, quoteChecklistMacroName(newName, quoted[0]), 1)
	})
}

func rewriteChecklistElementReferences(markdown, oldName, newName string) string {
	pattern := regexp.MustCompile(`list-name\s*=\s*("([^"\\]|\\.)*"|'([^'\\]|\\.)*')`)
	return pattern.ReplaceAllStringFunc(markdown, func(match string) string {
		quoted := regexp.MustCompile(`("([^"\\]|\\.)*"|'([^'\\]|\\.)*')`).FindString(match)
		if quoted == "" || unquoteChecklistAttributeValue(quoted) != oldName {
			return match
		}
		return strings.Replace(match, quoted, quoteChecklistMacroName(newName, quoted[0]), 1)
	})
}

func quoteChecklistMacroName(name string, quote byte) string {
	escaped := strings.ReplaceAll(name, `\`, `\\`)
	if quote == '\'' {
		escaped = strings.ReplaceAll(escaped, `'`, `\'`)
		return "'" + escaped + "'"
	}
	escaped = strings.ReplaceAll(escaped, doubleQuoteString, `\"`)
	return doubleQuoteString + escaped + doubleQuoteString
}

func unquoteChecklistAttributeValue(quoted string) string {
	if len(quoted) < 2 {
		return quoted
	}
	body := quoted[1 : len(quoted)-1]
	body = strings.ReplaceAll(body, `\\`, `\`)
	if quoted[0] == '\'' {
		return strings.ReplaceAll(body, `\'`, `'`)
	}
	return strings.ReplaceAll(body, `\"`, doubleQuoteString)
}

// ListItems returns the named checklist with all items and any
// surviving tombstones. Read-only — does not write back.
func (m *Mutator) ListItems(_ context.Context, page, listName string) (*apiv1.Checklist, error) {
	listName = wikipage.NormalizeListName(listName)
	unlock := m.lockPage(page)
	defer unlock()

	fm, err := m.readFrontMatter(page)
	if err != nil {
		return nil, err
	}

	checklist := decodeChecklist(fm, listName, m.clock)
	return checklist, nil
}

// GetChecklists enumerates every checklist on the page.
func (m *Mutator) GetChecklists(_ context.Context, page string) ([]*apiv1.Checklist, error) {
	unlock := m.lockPage(page)
	defer unlock()

	fm, err := m.readFrontMatter(page)
	if err != nil {
		return nil, err
	}

	names := listChecklistNames(fm)
	out := make([]*apiv1.Checklist, 0, len(names))
	for _, name := range names {
		out = append(out, decodeChecklist(fm, name, m.clock))
	}
	return out, nil
}

// readChecklistForMutation decodes the named checklist and promotes any
// legacy items lacking a uid by assigning a fresh ULID and stamping
// created_at = updated_at = now. This handles two cases:
//
//   - Pages whose checklists were last touched by a raw MergeFrontmatter
//     (where checklists.* user data is still mutable, but the caller has
//     no way to mint ULIDs).
//   - Pages created post-startup that the eager migration job did not
//     see; the next mutation through the funnel cleans them up.
//
// Mutating callers use this; ListItems / GetChecklists do not (they are
// read-only and would otherwise leak fresh uids to the wire on every
// poll).
func (m *Mutator) readChecklistForMutation(fm wikipage.FrontMatter, listName string) *apiv1.Checklist {
	checklist := decodeChecklist(fm, listName, m.clock)
	now := timestamppb.New(m.clock.Now())
	for _, item := range checklist.Items {
		if item.Uid == "" {
			item.Uid = m.ulids.NewULID()
			// The codec synthesized created_at/updated_at if the item had
			// no wiki-managed metadata, but the timestamps were keyed by
			// the empty uid in storage. Reset them with the real uid so
			// the next persist writes them under the correct key.
			if item.CreatedAt == nil {
				item.CreatedAt = now
			}
			if item.UpdatedAt == nil {
				item.UpdatedAt = now
			}
		}
	}
	return checklist
}

// readFrontMatter reads the page's frontmatter, mapping not-found into
// ErrPageNotFound. An empty page (no frontmatter) returns an empty map
// rather than an error so callers can lazy-create checklists.
func (m *Mutator) readFrontMatter(page string) (wikipage.FrontMatter, error) {
	id := wikipage.PageIdentifier(page)
	_, fm, err := m.pages.ReadFrontMatter(id)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrPageNotFound
		}
		return nil, fmt.Errorf("read frontmatter: %w", err)
	}
	if fm == nil {
		fm = make(wikipage.FrontMatter)
	}
	return fm, nil
}

// modifyFrontMatter runs mutate against the page's current frontmatter inside a
// single store-level read-modify-write, so a concurrent writer that changes an
// unrelated key on the same page cannot be silently reverted by a stale
// snapshot. The store's atomic modifier creates missing pages, so existence is
// checked first: that preserves both the ErrPageNotFound contract and the
// "read frontmatter: …" error wrapping callers depend on.
func (m *Mutator) modifyFrontMatter(page string, identity wikipage.Identity, mutate func(fm wikipage.FrontMatter) error) error {
	apply := func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		if fm == nil {
			fm = make(wikipage.FrontMatter)
		}
		if err := mutate(fm); err != nil {
			return nil, "", err
		}
		return fm, md, nil
	}

	// Fast path: when the store supports existing-page atomic modification,
	// existence is verified under the store lock without a redundant pre-read
	// and full TOML parse of the page.
	if existingModifier, ok := m.pages.(existingFrontMatterAndMarkdownModifier); ok {
		err := existingModifier.ModifyExistingFrontMatterAndMarkdown(wikipage.PageIdentifier(page), apply, identity)
		if err != nil {
			if os.IsNotExist(err) {
				return ErrPageNotFound
			}
			return err
		}
		return nil
	}

	if _, err := m.readFrontMatter(page); err != nil {
		return err
	}
	modifier, ok := m.pages.(frontMatterAndMarkdownModifier)
	if !ok {
		return status.Error(codes.FailedPrecondition, "page store does not support atomic frontmatter and markdown modification")
	}
	return modifier.ModifyFrontMatterAndMarkdown(wikipage.PageIdentifier(page), apply, identity)
}

// mutateChecklist runs mutate against the named checklist inside a single
// store-level read-modify-write, then encodes the result back into the same
// frontmatter snapshot. Decode, the expected_updated_at precondition, the
// mutation and the encode all happen under the store lock, so a concurrent
// writer touching an unrelated frontmatter key cannot be reverted (#1411).
//
// The decoded checklist is returned even when err is non-nil, because a
// no-op mutation reports itself through an error and its caller still needs
// the decoded value.
func (m *Mutator) mutateChecklist(page string, identity wikipage.Identity, listName string, expected *time.Time, mutate func(checklist *apiv1.Checklist) error) (*apiv1.Checklist, error) {
	var checklist *apiv1.Checklist
	err := m.modifyFrontMatter(page, identity, func(fm wikipage.FrontMatter) error {
		checklist = m.readChecklistForMutation(fm, listName)
		if err := checkExpectedUpdatedAt(checklist, expected); err != nil {
			return err
		}
		if err := mutate(checklist); err != nil {
			return err
		}
		encodeChecklist(fm, listName, checklist)
		return nil
	})
	return checklist, err
}

// requireItem resolves uid to its index and item, mapping a miss to
// ErrItemNotFound. Shared by every single-item mutation.
func requireItem(checklist *apiv1.Checklist, uid string) (int, *apiv1.ChecklistItem, error) {
	idx, item := findItem(checklist, uid)
	if item == nil {
		return -1, nil, ErrItemNotFound
	}
	return idx, item, nil
}

// lockPage acquires the per-page mutex and returns a release function.
// Uses sync.Map.LoadOrStore so concurrent first-touches of the same page
// share one mutex without a global lock.
func (m *Mutator) lockPage(page string) func() {
	v, _ := m.pageMu.LoadOrStore(pagestore.CanonicalLockKey(page), &sync.Mutex{})
	mu, ok := v.(*sync.Mutex)
	if !ok {
		// Belt-and-braces: every value in pageMu is set as *sync.Mutex.
		// Treat a wrong-type entry as a programming bug and create a
		// fresh local lock so the caller still gets serialized access.
		mu = &sync.Mutex{}
	}
	mu.Lock()
	return mu.Unlock
}

// checkExpectedUpdatedAt enforces optimistic concurrency. nil means
// "no precondition specified" — caller did not opt in.
func checkExpectedUpdatedAt(checklist *apiv1.Checklist, expected *time.Time) error {
	if expected == nil {
		return nil
	}
	if checklist.UpdatedAt == nil {
		// New checklist — caller's expectation is moot.
		return status.Error(codes.FailedPrecondition, "expected_updated_at mismatch: list has no recorded updated_at")
	}
	if !checklist.UpdatedAt.AsTime().Equal(*expected) {
		return status.Errorf(codes.FailedPrecondition, "expected_updated_at mismatch: server has %s", checklist.UpdatedAt.AsTime().Format(time.RFC3339Nano))
	}
	return nil
}

func futureDeadlineTag(tags []string, now time.Time) (string, bool) {
	today := truncateUTCDate(now)
	for _, tag := range tags {
		dateText, ok := strings.CutPrefix(tag, "deadline:")
		if !ok {
			continue
		}
		deadline, err := time.Parse(time.DateOnly, dateText)
		if err != nil {
			continue
		}
		if deadline.After(today) {
			return tag, true
		}
	}
	return "", false
}

func truncateUTCDate(t time.Time) time.Time {
	utc := t.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
}

// findItem returns (index, item) or (-1, nil) when uid is not found.
func findItem(checklist *apiv1.Checklist, uid string) (int, *apiv1.ChecklistItem) {
	for i, it := range checklist.Items {
		if it.Uid == uid {
			return i, it
		}
	}
	return -1, nil
}

// sortItems orders items by SortOrder ascending, with ULID as tiebreaker
// for deterministic ordering.
func sortItems(items []*apiv1.ChecklistItem) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].SortOrder != items[j].SortOrder {
			return items[i].SortOrder < items[j].SortOrder
		}
		return items[i].Uid < items[j].Uid
	})
}

// nextSortOrder returns max-existing(items.SortOrder) + SortOrderStep,
// or SortOrderStep when items is empty.
func nextSortOrder(items []*apiv1.ChecklistItem) int64 {
	var maxOrder int64
	for _, it := range items {
		if it.SortOrder > maxOrder {
			maxOrder = it.SortOrder
		}
	}
	return maxOrder + SortOrderStep
}

// densifyAroundSortOrder resolves a sort_order collision at items[movedIdx]
// by walking sort_order ascending, bumping any later item up far enough
// to clear the previous one. Handles cascades like A=1000, B=1001
// (after the moved item lands at 1000) by making B=1002.
func densifyAroundSortOrder(items []*apiv1.ChecklistItem, movedIdx int) {
	movedUID := items[movedIdx].Uid
	// Sort by (SortOrder, Uid), with the moved item placed deterministically
	// at the head of any collision tie so the cascade only walks forward.
	sortedIdx := make([]int, len(items))
	for i := range items {
		sortedIdx[i] = i
	}
	sort.SliceStable(sortedIdx, func(a, b int) bool {
		ia, ib := items[sortedIdx[a]], items[sortedIdx[b]]
		if ia.SortOrder != ib.SortOrder {
			return ia.SortOrder < ib.SortOrder
		}
		// Tie-break: moved item first; otherwise stable on uid.
		if ia.Uid == movedUID {
			return true
		}
		if ib.Uid == movedUID {
			return false
		}
		return ia.Uid < ib.Uid
	})

	for i := 1; i < len(sortedIdx); i++ {
		prev := items[sortedIdx[i-1]]
		cur := items[sortedIdx[i]]
		if cur.SortOrder <= prev.SortOrder {
			cur.SortOrder = prev.SortOrder + 1
		}
	}
}

// bumpSyncToken advances the per-list sync token and records the most
// recent updated_at.
func bumpSyncToken(checklist *apiv1.Checklist, now time.Time) {
	checklist.SyncToken++
	checklist.UpdatedAt = timestamppb.New(now)
}

// pruneTombstones drops tombstones whose gc_after has passed unless a
// connector subscription on (page, listName) is currently paused, in
// which case retention extends until the subscription resumes — see
// PausedChecker for why.
func (m *Mutator) pruneTombstones(page, listName string, checklist *apiv1.Checklist, now time.Time) {
	if !hasExpiredTombstone(checklist.Tombstones, now) {
		return
	}
	if m.isChecklistSubscriptionPaused(page, listName) {
		// Pause retention: leave every tombstone in place. A paused
		// subscription will replay deletions on resume; collecting the
		// tombstones now would silently un-delete those items on the
		// remote side.
		return
	}
	kept := checklist.Tombstones[:0]
	for _, t := range checklist.Tombstones {
		if t.GcAfter == nil || t.GcAfter.AsTime().After(now) {
			kept = append(kept, t)
		}
	}
	checklist.Tombstones = kept
}

func hasExpiredTombstone(tombstones []*apiv1.Tombstone, now time.Time) bool {
	for _, t := range tombstones {
		if t.GcAfter != nil && !t.GcAfter.AsTime().After(now) {
			return true
		}
	}
	return false
}

// SetPausedChecker installs (or replaces) the paused-subscription
// checker used by the tombstone GC walker. Pass nil to detach (the
// walker reverts to the default TTL behavior).
func (m *Mutator) SetPausedChecker(c PausedChecker) {
	m.pausedCheckerMu.Lock()
	m.pausedChecker = c
	m.pausedCheckerMu.Unlock()
}

func (m *Mutator) isChecklistSubscriptionPaused(page, listName string) bool {
	m.pausedCheckerMu.RLock()
	c := m.pausedChecker
	m.pausedCheckerMu.RUnlock()
	if c == nil {
		return false
	}
	return c.IsAnyChecklistBindingPaused(page, listName)
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func stringPtrEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func timeAndTimestampEqual(a *time.Time, b *timestamppb.Timestamp) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(b.AsTime())
}
