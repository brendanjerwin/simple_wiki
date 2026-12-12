package observability

import (
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brendanjerwin/simple_wiki/pkg/jobs"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

const (
	// ObservabilityMetricsPage is the identifier for the wiki page storing observability metrics.
	ObservabilityMetricsPage = "observability_metrics"

	// observabilityPrefix is the frontmatter key prefix for observability data.
	observabilityPrefix = "observability"

	// requiredDependencyCount is the number of persistence dependencies required.
	requiredDependencyCount = 3
)

// wikiMetricsPageModifier is the atomic modifier contract for Persist.
// Implemented by pagestore.Store but not by PageWriter, so it is accessed
// via type assertion in the constructor.
type wikiMetricsPageModifier interface {
	ModifyFrontMatterAndMarkdown(id wikipage.PageIdentifier, fn func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error), identity wikipage.Identity) error
}

// WikiMetricsRecorder provides lightweight metrics persistence to a wiki page.
// This allows tracking basic statistics even when OTEL is unavailable, and provides
// an audit trail directly within the wiki itself.
type WikiMetricsRecorder struct {
	pageWriter     wikipage.PageWriter
	pageReader     PageReader
	atomicModifier wikiMetricsPageModifier // non-nil when pageWriter supports atomic FM+MD writes
	logger         Logger
	jobQueue       *jobs.JobQueueCoordinator

	// In-memory counters (atomically updated)
	httpRequestsTotal   atomic.Int64
	httpErrorsTotal     atomic.Int64
	grpcRequestsTotal   atomic.Int64
	grpcErrorsTotal     atomic.Int64
	tailscaleLookups    atomic.Int64
	tailscaleSuccesses  atomic.Int64
	tailscaleFailures   atomic.Int64
	tailscaleNotTailnet atomic.Int64
	headerExtractions   atomic.Int64

	// Dirty flag - set when counters change, cleared after successful persist
	dirty atomic.Bool

	// Synchronization for persistence
	mu            sync.Mutex
	lastPersisted time.Time
}

// Logger is a minimal logging interface for the wiki metrics recorder.
type Logger interface {
	Info(format string, args ...any)
	Warn(format string, args ...any)
	Error(format string, args ...any)
}

// PageReader is a narrow interface for reading page content.
// This allows WikiMetricsRecorder to accept any type that can read pages,
// without requiring the full PageReaderMutator interface.
type PageReader interface {
	ReadFrontMatter(requestedIdentifier wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.FrontMatter, error)
	ReadMarkdown(requestedIdentifier wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.Markdown, error)
}

// NewWikiMetricsRecorder creates a new WikiMetricsRecorder.
// All dependencies must be provided together: pageWriter, pageReader, and jobQueue.
// If any are nil, all must be nil (metrics-only mode without persistence).
// If logger is nil, logging will be disabled.
func NewWikiMetricsRecorder(pageWriter wikipage.PageWriter, pageReader PageReader, jobQueue *jobs.JobQueueCoordinator, logger Logger) (*WikiMetricsRecorder, error) {
	// Validate that all persistence dependencies are provided together or not at all
	hasWriter := pageWriter != nil
	hasReader := pageReader != nil
	hasQueue := jobQueue != nil

	// Count how many are provided
	providedCount := 0
	if hasWriter {
		providedCount++
	}
	if hasReader {
		providedCount++
	}
	if hasQueue {
		providedCount++
	}

	// Either all three must be provided, or none
	if providedCount != 0 && providedCount != requiredDependencyCount {
		return nil, errors.New("pageWriter, pageReader, and jobQueue must all be provided together or all be nil")
	}

	r := &WikiMetricsRecorder{
		pageWriter:    pageWriter,
		pageReader:    pageReader,
		jobQueue:      jobQueue,
		logger:        logger,
		lastPersisted: time.Now(),
	}
	if m, ok := pageWriter.(wikiMetricsPageModifier); ok {
		r.atomicModifier = m
	}
	return r, nil
}

// RecordHTTPRequest increments the HTTP request counter.
func (r *WikiMetricsRecorder) RecordHTTPRequest() {
	r.httpRequestsTotal.Add(1)
	r.dirty.Store(true)
}

// RecordHTTPError increments the HTTP error counter.
func (r *WikiMetricsRecorder) RecordHTTPError() {
	r.httpErrorsTotal.Add(1)
	r.dirty.Store(true)
}

// RecordGRPCRequest increments the gRPC request counter.
func (r *WikiMetricsRecorder) RecordGRPCRequest() {
	r.grpcRequestsTotal.Add(1)
	r.dirty.Store(true)
}

// RecordGRPCError increments the gRPC error counter.
func (r *WikiMetricsRecorder) RecordGRPCError() {
	r.grpcErrorsTotal.Add(1)
	r.dirty.Store(true)
}

// RecordTailscaleLookup increments the Tailscale lookup counter.
func (r *WikiMetricsRecorder) RecordTailscaleLookup(result IdentityLookupResult) {
	r.tailscaleLookups.Add(1)
	r.dirty.Store(true)
	switch result {
	case ResultSuccess:
		r.tailscaleSuccesses.Add(1)
	case ResultFailure:
		r.tailscaleFailures.Add(1)
	case ResultNotTailnet:
		r.tailscaleNotTailnet.Add(1)
	default:
		// Unknown result type, just count the lookup
	}
}

// RecordHeaderExtraction increments the Tailscale header extraction counter.
func (r *WikiMetricsRecorder) RecordHeaderExtraction() {
	r.headerExtractions.Add(1)
	r.dirty.Store(true)
}

// GetStats returns a snapshot of the current statistics.
func (r *WikiMetricsRecorder) GetStats() WikiMetricsStats {
	return WikiMetricsStats{
		HTTPRequestsTotal:   r.httpRequestsTotal.Load(),
		HTTPErrorsTotal:     r.httpErrorsTotal.Load(),
		GRPCRequestsTotal:   r.grpcRequestsTotal.Load(),
		GRPCErrorsTotal:     r.grpcErrorsTotal.Load(),
		TailscaleLookups:    r.tailscaleLookups.Load(),
		TailscaleSuccesses:  r.tailscaleSuccesses.Load(),
		TailscaleFailures:   r.tailscaleFailures.Load(),
		TailscaleNotTailnet: r.tailscaleNotTailnet.Load(),
		HeaderExtractions:   r.headerExtractions.Load(),
	}
}

// WikiMetricsStats holds a snapshot of the metrics statistics.
type WikiMetricsStats struct {
	HTTPRequestsTotal   int64
	HTTPErrorsTotal     int64
	GRPCRequestsTotal   int64
	GRPCErrorsTotal     int64
	TailscaleLookups    int64
	TailscaleSuccesses  int64
	TailscaleFailures   int64
	TailscaleNotTailnet int64
	HeaderExtractions   int64
}

// hasPageAccess returns true if page access is configured.
func (r *WikiMetricsRecorder) hasPageAccess() bool {
	return r.pageWriter != nil && r.pageReader != nil
}

// Persist writes the current statistics to the wiki page frontmatter.
// If the page doesn't exist, it creates it with a markdown template that displays frontmatter data.
// If the page exists, it only updates the frontmatter without touching the markdown.
// Only persists if counters have changed since last persist (dirty flag).
//
// When the underlying store supports ModifyFrontMatterAndMarkdown, the entire
// read-modify-write is performed atomically under the page lock (persistAtomic).
// Otherwise the legacy separate-read-then-write path is used (persistLegacy).
//
// Note: There's a potential race between checking and clearing the dirty flag where new
// records could arrive. This is acceptable: data is never lost since counters are atomic,
// and the new data will be persisted on the next cycle when dirty is set again.
func (r *WikiMetricsRecorder) Persist() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.hasPageAccess() || !r.dirty.Load() {
		return nil
	}

	if r.atomicModifier != nil {
		return r.persistAtomic()
	}
	return r.persistLegacy()
}

// persistAtomic performs the read-modify-write under the page lock.
func (r *WikiMetricsRecorder) persistAtomic() error {
	var needsTemplateLog bool
	err := r.atomicModifier.ModifyFrontMatterAndMarkdown(ObservabilityMetricsPage, func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		if fm == nil {
			fm = make(wikipage.FrontMatter)
		}

		trimmedMD := strings.TrimSpace(string(md))
		trimmedDefault := strings.TrimSpace(wikipage.DefaultPageTemplate)
		needsTemplate := trimmedMD == "" || trimmedMD == trimmedDefault

		r.buildFrontmatter(fm)

		newMD := md
		if needsTemplate {
			newMD = wikipage.Markdown(r.buildMarkdownTemplate())
			needsTemplateLog = true
		}

		return fm, newMD, nil
	}, wikipage.AnonymousIdentity)

	if err != nil {
		if r.logger != nil {
			r.logger.Error("Failed to persist wiki metrics: %v", err)
		}
		return err
	}

	if needsTemplateLog && r.logger != nil {
		r.logger.Info("Created observability metrics page with template")
	}

	r.dirty.Store(false)
	r.lastPersisted = time.Now()
	if r.logger != nil {
		r.logger.Info("Persisted observability metrics to wiki page")
	}
	return nil
}

// persistLegacy is the original persistence path for stores that do not support
// ModifyFrontMatterAndMarkdown (e.g. test mocks). It reads and writes separately
// without holding a page lock.
func (r *WikiMetricsRecorder) persistLegacy() error {
	existingFM, needsTemplate, err := r.readExistingPage()
	if err != nil {
		return err
	}

	r.buildFrontmatter(existingFM)

	if needsTemplate {
		if err := r.writeTemplate(); err != nil {
			return err
		}
	}

	if err := r.writeFrontmatter(existingFM); err != nil {
		return err
	}

	r.dirty.Store(false)
	r.lastPersisted = time.Now()
	if r.logger != nil {
		r.logger.Info("Persisted observability metrics to wiki page")
	}
	return nil
}

// readExistingPage reads the existing page content and determines if a template is needed.
func (r *WikiMetricsRecorder) readExistingPage() (map[string]any, bool, error) {
	_, existingFM, err := r.pageReader.ReadFrontMatter(ObservabilityMetricsPage)
	if err != nil && !os.IsNotExist(err) {
		return nil, false, err
	}
	if existingFM == nil {
		existingFM = make(map[string]any)
	}

	_, existingMD, err := r.pageReader.ReadMarkdown(ObservabilityMetricsPage)
	if err != nil && !os.IsNotExist(err) {
		return nil, false, err
	}
	trimmedMD := strings.TrimSpace(string(existingMD))
	trimmedDefault := strings.TrimSpace(wikipage.DefaultPageTemplate)
	needsTemplate := trimmedMD == "" || trimmedMD == trimmedDefault

	return existingFM, needsTemplate, nil
}

// buildFrontmatter populates the frontmatter with current metrics data.
func (r *WikiMetricsRecorder) buildFrontmatter(fm map[string]any) {
	stats := r.GetStats()
	fm["identifier"] = ObservabilityMetricsPage
	fm["title"] = "Observability Metrics"
	// Opt out of version history — this page is written every 60 seconds
	// Merge the history opt-out into any existing wiki subtree rather
	// than replacing it, so authorization/system flags are preserved.
	wiki, _ := fm["wiki"].(map[string]any)
	if wiki == nil {
		wiki = map[string]any{}
	}
	history, _ := wiki["history"].(map[string]any)
	if history == nil {
		history = map[string]any{}
	}
	history["opt_out"] = true
	wiki["history"] = history
	semantic, _ := wiki["semantic"].(map[string]any)
	if semantic == nil {
		semantic = map[string]any{}
	}
	semantic["opt_out"] = true
	wiki["semantic"] = semantic
	fm["wiki"] = wiki
	fm[observabilityPrefix] = map[string]any{
		"http": map[string]any{
			"requests_total": stats.HTTPRequestsTotal,
			"errors_total":   stats.HTTPErrorsTotal,
		},
		"grpc": map[string]any{
			"requests_total": stats.GRPCRequestsTotal,
			"errors_total":   stats.GRPCErrorsTotal,
		},
		"tailscale": map[string]any{
			"lookups_total":            stats.TailscaleLookups,
			"successes_total":          stats.TailscaleSuccesses,
			"failures_total":           stats.TailscaleFailures,
			"not_tailnet_total":        stats.TailscaleNotTailnet,
			"header_extractions_total": stats.HeaderExtractions,
		},
		"last_updated": time.Now().Format(time.RFC3339),
	}
}

// writeTemplate writes the markdown template for the metrics page.
func (r *WikiMetricsRecorder) writeTemplate() error {
	if err := r.pageWriter.WriteMarkdown(ObservabilityMetricsPage, wikipage.Markdown(r.buildMarkdownTemplate()), wikipage.AnonymousIdentity); err != nil {
		if r.logger != nil {
			r.logger.Error("Failed to write metrics page template: %v", err)
		}
		return err
	}
	if r.logger != nil {
		r.logger.Info("Created observability metrics page with template")
	}
	return nil
}

// writeFrontmatter writes the frontmatter to the wiki page.
func (r *WikiMetricsRecorder) writeFrontmatter(fm map[string]any) error {
	if err := r.pageWriter.WriteFrontMatter(ObservabilityMetricsPage, wikipage.FrontMatter(fm), wikipage.AnonymousIdentity); err != nil {
		if r.logger != nil {
			r.logger.Error("Failed to persist wiki metrics: %v", err)
		}
		return err
	}
	return nil
}

// PersistAsync enqueues a job to persist metrics asynchronously via the job queue.
// Requires jobQueue to be configured in the constructor.
func (r *WikiMetricsRecorder) PersistAsync() {
	if r.jobQueue == nil {
		return // No persistence configured
	}

	if err := r.jobQueue.EnqueueJob(&metricsPersistJob{recorder: r}); err != nil {
		if r.logger != nil {
			r.logger.Error("Failed to enqueue metrics persist job: %v", err)
		}
	}
}

// Shutdown performs a final synchronous persist of any remaining metrics.
// Call this during application shutdown to ensure no data is lost.
// This is a synchronous operation that may block briefly.
func (r *WikiMetricsRecorder) Shutdown() error {
	if r.logger != nil {
		r.logger.Info("Persisting final metrics before shutdown...")
	}
	return r.Persist()
}

// metricsPersistJob is a job that persists wiki metrics.
type metricsPersistJob struct {
	recorder *WikiMetricsRecorder
}

// GetName returns the job name for queue routing.
func (*metricsPersistJob) GetName() string {
	return "observability_metrics_persist"
}

// Execute performs the metrics persistence.
func (j *metricsPersistJob) Execute() error {
	return j.recorder.Persist()
}

// buildMarkdownTemplate returns a markdown template that displays frontmatter data.
// This template is only written when creating a new page; existing pages keep their markdown.
// Frontmatter values are accessed via .Map in the TemplateContext.
func (*WikiMetricsRecorder) buildMarkdownTemplate() string {
	return `# Observability Metrics

*This page displays server observability statistics from frontmatter data.*

**Last Updated:** {{ .Map.observability.last_updated }}

## HTTP Metrics

| Metric | Value |
|--------|-------|
| Total Requests | {{ .Map.observability.http.requests_total }} |
| Total Errors | {{ .Map.observability.http.errors_total }} |

## gRPC Metrics

| Metric | Value |
|--------|-------|
| Total Requests | {{ .Map.observability.grpc.requests_total }} |
| Total Errors | {{ .Map.observability.grpc.errors_total }} |

## Tailscale Identity Metrics

| Metric | Value |
|--------|-------|
| Total Lookups | {{ .Map.observability.tailscale.lookups_total }} |
| Successful | {{ .Map.observability.tailscale.successes_total }} |
| Failed | {{ .Map.observability.tailscale.failures_total }} |
| Not Tailnet | {{ .Map.observability.tailscale.not_tailnet_total }} |
| Header Extractions | {{ .Map.observability.tailscale.header_extractions_total }} |
`
}
