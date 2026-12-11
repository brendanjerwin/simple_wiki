package pagestore

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/brendanjerwin/simple_wiki/pkg/ulid"
	"github.com/brendanjerwin/simple_wiki/utils/base32tools"
	"github.com/brendanjerwin/simple_wiki/wikiidentifiers"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// Store is the disk-backed storage primitive for wiki pages. Owns raw I/O,
// per-page locks, and the write-side canonicalization step. Reads stay
// pure (the CanonicalReader decorator wraps Store to add canonicalize-on-
// return for the read path).
//
// The write-side canonicalizer is injected as a dependency so the same
// Store type works with the noop default (Phase 3 wiring) or the real
// frontmatter canonicalizer (Phase 4 wiring) without behavior leaking
// out of pagestore.
type Store struct {
	pathToData    string
	canonicalizer FrontmatterCanonicalizer

	// versionIDs generates history version ULIDs. One shared generator per
	// Store is REQUIRED: the monotonic entropy that keeps same-millisecond
	// ULIDs sorted by creation order only works within a single generator
	// instance. Constructing a fresh generator per capture produces
	// out-of-order version IDs, which ListVersions then reads back
	// filename-descending — mis-ordering history and flaking the
	// DiffVersions test.
	versionIDs ulid.Generator

	// pageLocks holds one *sync.Mutex per page, keyed by CanonicalLockKey(id).
	pageLocks sync.Map

	// changeListeners receive notifications after a page's persisted state
	// changes (write, soft-delete, or restore). Listeners always run after
	// the per-page lock is released so they may safely read the page.
	changeListenersMu sync.RWMutex
	changeListeners   map[uint64]func(wikipage.PageIdentifier)
	nextListenerID    uint64
}

// SubscribePageChanges registers listener to be invoked after any page write,
// soft-delete, or restore succeeds. Listeners run after the per-page lock is
// released. Returns an unsubscribe function.
func (s *Store) SubscribePageChanges(listener func(wikipage.PageIdentifier)) func() {
	if listener == nil {
		return func() {
			// Nil listener was never registered; nothing to remove.
		}
	}
	s.changeListenersMu.Lock()
	if s.changeListeners == nil {
		s.changeListeners = make(map[uint64]func(wikipage.PageIdentifier))
	}
	s.nextListenerID++
	id := s.nextListenerID
	s.changeListeners[id] = listener
	s.changeListenersMu.Unlock()

	return func() {
		s.changeListenersMu.Lock()
		delete(s.changeListeners, id)
		s.changeListenersMu.Unlock()
	}
}

func (s *Store) notifyPageChanged(id wikipage.PageIdentifier) {
	s.changeListenersMu.RLock()
	if len(s.changeListeners) == 0 {
		s.changeListenersMu.RUnlock()
		return
	}
	listeners := make([]func(wikipage.PageIdentifier), 0, len(s.changeListeners))
	for _, fn := range s.changeListeners {
		listeners = append(listeners, fn)
	}
	s.changeListenersMu.RUnlock()

	for _, fn := range listeners {
		fn(id)
	}
}

// NewStore constructs a Store rooted at pathToData. The directory must
// already exist; Store does not create it. The store uses NoopCanonicalizer
// by default; call SetCanonicalizer (or use the Phase 4 wiring) to swap
// in the real frontmatter canonicalizer.
func NewStore(pathToData string) *Store {
	return &Store{
		pathToData:    pathToData,
		canonicalizer: NoopCanonicalizer{},
		versionIDs:    ulid.NewSystemGenerator(),
	}
}

// SetCanonicalizer swaps the canonicalizer used on the write path. Safe to
// call at Site-construction time before any concurrent writes. If c is nil,
// the canonicalizer reverts to NoopCanonicalizer so the store is always in
// a callable state.
func (s *Store) SetCanonicalizer(c FrontmatterCanonicalizer) {
	if c == nil {
		c = NoopCanonicalizer{}
	}
	s.canonicalizer = c
}

// PathToData returns the data directory the Store is reading from / writing
// to. Exported for consumers (eager-backfill jobs, debug tooling) that need
// to enumerate or sample the on-disk layout.
func (s *Store) PathToData() string {
	return s.pathToData
}

// lockPage acquires the per-page mutex for the given identifier and returns
// the release function. Mirrors checklistmutator/mutator.go:709's pattern.
// Records the lock wait and holder count metrics so a 16-deep queue (the
// production incident this package was extracted to fix) is visible in
// observability without touching the call sites.
func (s *Store) lockPage(id string) func() {
	key := CanonicalLockKey(id)
	v, _ := s.pageLocks.LoadOrStore(key, &sync.Mutex{})
	mu, ok := v.(*sync.Mutex)
	if !ok {
		// Defensive: every value in pageLocks is set as *sync.Mutex; a
		// wrong-type entry would be a programming bug. Fall back to a
		// fresh local mutex rather than panic.
		mu = &sync.Mutex{}
	}
	start := time.Now()
	mu.Lock()
	recordLockAcquired(time.Since(start))
	return func() {
		mu.Unlock()
		recordLockReleased()
	}
}

// getFilePaths returns the munged and original file paths for an identifier
// at the given extension. The munged path is the canonical on-disk form;
// the original path is the fallback for legacy pre-munge files.
func (s *Store) getFilePaths(identifier, extension string) (mungedPath, originalPath, mungedIdentifier string) {
	munged, err := wikiidentifiers.MungeIdentifier(identifier)
	if err != nil {
		// Fall back to using the original identifier if munging fails.
		munged = identifier
	}
	mungedPath = path.Join(s.pathToData, base32tools.EncodeToBase32(strings.ToLower(munged))+"."+extension)
	originalPath = path.Join(s.pathToData, base32tools.EncodeToBase32(strings.ToLower(identifier))+"."+extension)
	mungedIdentifier = munged
	return mungedPath, originalPath, mungedIdentifier
}

// readFileByIdentifier reads the .md file for the given identifier under
// the page's lock. Returns the actual identifier the file was found under
// (munged if the canonical file existed; raw if the legacy fallback path
// was used).
func (s *Store) readFileByIdentifier(identifier, extension string) (string, []byte, error) {
	unlock := s.lockPage(identifier)
	defer unlock()

	mungedPath, originalPath, mungedIdentifier := s.getFilePaths(identifier, extension)

	// First try with the munged identifier.
	b, err := os.ReadFile(mungedPath)
	if err == nil {
		return mungedIdentifier, b, nil
	}

	// Then try with the original identifier if that didn't work (older files).
	b, err = os.ReadFile(originalPath)
	if err == nil {
		return identifier, b, nil
	}

	return mungedIdentifier, nil, fmt.Errorf("failed to read file for identifier %s: %w", identifier, err)
}

// readRawTextLocked reads the raw .md file content for the given identifier
// without acquiring the lock. The caller must hold the page lock.
func (s *Store) readRawTextLocked(identifier string) (string, error) {
	mungedPath, originalPath, _ := s.getFilePaths(identifier, "md")
	if b, err := os.ReadFile(mungedPath); err == nil {
		return string(b), nil
	}
	b, err := os.ReadFile(originalPath)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// writeRawTextLocked writes the .md file content for the given identifier
// without acquiring the lock. The caller must hold the page lock.
//
// The canonicalizer runs over `text` before the bytes hit disk so every
// successful write produces canonical on-disk content. With the noop
// canonicalizer (Phase 3 default), input is unchanged; with the format
// canonicalizer (Phase 4 wiring), YAML→TOML conversion etc. happens here.
// A canonicalizer error fails the write — it's never silently dropped.
//
// The write path mirrors the read path: getFilePaths munges the identifier
// so that slug forms (e.g. "slop-bowls") and identifier forms (e.g.
// "slop_bowls") resolve to the same on-disk file. Without this, a write
// with the slug form would silently create a new orphan file and leave the
// existing page unchanged.
func (s *Store) writeRawTextLocked(identifier, text string) error {
	canonical, err := s.canonicalizer.Canonicalize([]byte(text))
	if err != nil {
		return fmt.Errorf("canonicalize page %s before write: %w", identifier, err)
	}
	mungedPath, _, _ := s.getFilePaths(identifier, mdExtension)
	if err := os.WriteFile(mungedPath, canonical, 0o644); err != nil {
		return fmt.Errorf("failed to save page %s: %w", identifier, err)
	}
	return nil
}

// ModifyOrCreatePage atomically reads, modifies, and writes a page's full
// raw text under the page's lock. If the page does not exist on disk, the
// modifier is called with an empty string (creating the page from scratch).
// Returns any error from read, modify, or write.
//
// The identity parameter is used for history attribution: when the page
// content changes, the prior content is captured as a version snapshot
// with author = identity.LoginName(), is_agent = identity.IsAgent().
//
// Indexing and other post-write side effects are the caller's responsibility
// — Store only owns disk I/O. The lock is released before this function
// returns.
func (s *Store) ModifyOrCreatePage(identifier string, identity wikipage.Identity, source string, modifier func(currentText string) (string, error)) error {
	changed := false
	// Registered BEFORE lockPage so LIFO defer order runs unlock() first and
	// notifies listeners after the per-page lock is released.
	defer func() {
		if changed {
			s.notifyPageChanged(wikipage.PageIdentifier(identifier))
		}
	}()

	unlock := s.lockPage(identifier)
	defer unlock()

	currentText, readErr := s.readRawTextLocked(identifier)
	if readErr != nil && !os.IsNotExist(readErr) {
		return fmt.Errorf("failed to read page %s for modification: %w", identifier, readErr)
	}
	// If readErr is os.ErrNotExist, currentText is "" — modifier creates from scratch.
	var err error
	changed, err = s.applyPageModificationLocked(identifier, currentText, identity, source, modifier)
	return err
}

// ModifyExistingPage atomically reads, modifies, and writes an existing page's
// full raw text under the page's lock. Returns os.ErrNotExist without invoking
// modifier or creating a file when the page does not exist on disk.
func (s *Store) ModifyExistingPage(identifier string, identity wikipage.Identity, source string, modifier func(currentText string) (string, error)) error {
	changed := false
	// Registered BEFORE lockPage so LIFO defer order runs unlock() first and
	// notifies listeners after the per-page lock is released.
	defer func() {
		if changed {
			s.notifyPageChanged(wikipage.PageIdentifier(identifier))
		}
	}()

	unlock := s.lockPage(identifier)
	defer unlock()

	currentText, readErr := s.readRawTextLocked(identifier)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return readErr
		}
		return fmt.Errorf("failed to read page %s for modification: %w", identifier, readErr)
	}
	var err error
	changed, err = s.applyPageModificationLocked(identifier, currentText, identity, source, modifier)
	return err
}

func (s *Store) applyPageModificationLocked(identifier, currentText string, identity wikipage.Identity, source string, modifier func(currentText string) (string, error)) (bool, error) {
	newText, modErr := modifier(currentText)
	if modErr != nil {
		return false, modErr
	}
	// Capture history: if the content changed and there was prior content,
	// and the page hasn't opted out of history via frontmatter, save the
	// outgoing state as a version snapshot before overwriting.
	if currentText != "" && currentText != newText && !shouldSkipHistoryCapture(currentText) {
		// History capture failure must not block the live write.
		// The write is the source of truth; history is best-effort.
		_ = s.captureVersionLockedWithSource(identifier, currentText, identity, source) //nolint:errcheck // nosemgrep: go.error-discarded-with-blank-identifier
	}

	if err := s.writeRawTextLocked(identifier, newText); err != nil {
		return false, err
	}
	return currentText != newText, nil
}

// --- Page-lock metrics. Lazy-initialized via sync.Once so the package can
// be imported without an OTel provider configured; tests that don't wire
// observability see nil instruments and the calls below quietly skip.

var (
	lockMetricsInitOnce sync.Once
	lockWaitSeconds     metric.Float64Histogram
	lockHolders         metric.Int64UpDownCounter
)

func initLockMetrics() {
	lockMetricsInitOnce.Do(func() {
		meter := otel.Meter("simple_wiki/pagestore")
		// Attempt each instrument independently: a failure in one must not
		// prevent the other from being available. Failure is rare (only
		// possible on malformed instrument names — ours are constants), but
		// observability shouldn't propagate brittleness.
		hist, histErr := meter.Float64Histogram(
			"wiki_page_lock_wait_seconds",
			metric.WithDescription("How long a caller waited to acquire a page lock"),
			metric.WithUnit("s"),
		)
		if histErr == nil {
			lockWaitSeconds = hist
		}
		gauge, gaugeErr := meter.Int64UpDownCounter(
			"wiki_page_lock_holders",
			metric.WithDescription("Number of page locks currently held"),
			metric.WithUnit("{lock}"),
		)
		if gaugeErr == nil {
			lockHolders = gauge
		}
	})
}

func recordLockAcquired(waitDuration time.Duration) {
	initLockMetrics()
	ctx := context.Background()
	if lockWaitSeconds != nil {
		lockWaitSeconds.Record(ctx, waitDuration.Seconds())
	}
	if lockHolders != nil {
		lockHolders.Add(ctx, 1)
	}
}

func recordLockReleased() {
	if lockHolders != nil {
		lockHolders.Add(context.Background(), -1)
	}
}
