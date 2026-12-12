package index

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brendanjerwin/simple_wiki/pkg/jobs"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

const (
	semanticQueueWorkers  = 1
	semanticQueueCapacity = 2048
)

// IndexCoordinator manages indexing across multiple index types using the job queue coordinator.
// It knows about all the different indexes and schedules jobs for them, so the Site doesn't need to.
type IndexCoordinator struct {
	coordinator      *jobs.JobQueueCoordinator
	frontmatterIndex IndexOperator
	bleveIndex       IndexOperator

	mu            sync.RWMutex
	semanticIndex IndexOperator
}

// NewIndexCoordinator creates a new IndexCoordinator.
func NewIndexCoordinator(coordinator *jobs.JobQueueCoordinator, frontmatterIndex, bleveIndex IndexOperator) *IndexCoordinator {
	return &IndexCoordinator{
		coordinator:      coordinator,
		frontmatterIndex: frontmatterIndex,
		bleveIndex:       bleveIndex,
	}
}

// SetSemanticIndex attaches (or clears, when nil) the optional third semantic index operator.
// When non-nil, it ensures the SemanticIndex queue is pre-registered with enough capacity for
// corpus backfills without hitting the 10-slot auto-registration default.
func (c *IndexCoordinator) SetSemanticIndex(semanticIndex IndexOperator) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.semanticIndex = semanticIndex
	if semanticIndex != nil && c.coordinator.GetQueueStats(SemanticIndexJobName) == nil {
		if err := c.coordinator.RegisterQueue(SemanticIndexJobName, semanticQueueWorkers, semanticQueueCapacity); err != nil {
			return err
		}
	}
	return nil
}

func (c *IndexCoordinator) getSemanticIndex() IndexOperator {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.semanticIndex
}

// EnqueueIndexJob enqueues indexing jobs to all relevant indexes for the given page and operation.
// Returns an error if any job could not be enqueued, without skipping sibling indexes on error.
func (c *IndexCoordinator) EnqueueIndexJob(pageIdentifier wikipage.PageIdentifier, operation Operation) error {
	var errs []error

	frontmatterJob := NewFrontmatterIndexJob(c.frontmatterIndex, pageIdentifier, operation)
	if err := c.coordinator.EnqueueJob(frontmatterJob); err != nil {
		errs = append(errs, err)
	}

	bleveJob := NewBleveIndexJob(c.bleveIndex, pageIdentifier, operation)
	if err := c.coordinator.EnqueueJob(bleveJob); err != nil {
		errs = append(errs, err)
	}

	if semanticIdx := c.getSemanticIndex(); semanticIdx != nil {
		semanticJob := NewSemanticIndexJob(semanticIdx, pageIdentifier, operation)
		if err := c.coordinator.EnqueueJob(semanticJob); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// EnqueueSemanticBackfill enqueues Add jobs exclusively for the semantic index operator and
// invokes onAllComplete once every backfill job finishes (or immediately if none are queued).
func (c *IndexCoordinator) EnqueueSemanticBackfill(pageIdentifiers []wikipage.PageIdentifier, onAllComplete func()) error {
	semanticIdx := c.getSemanticIndex()
	if semanticIdx == nil || len(pageIdentifiers) == 0 {
		if onAllComplete != nil {
			onAllComplete()
		}
		return nil
	}

	remaining := int32(len(pageIdentifiers))
	for _, pageID := range pageIdentifiers {
		pageID := pageID
		semanticJob := NewSemanticIndexJob(semanticIdx, pageID, Add)
		if err := c.coordinator.EnqueueJobWithCompletion(semanticJob, func(_ error) {
			if atomic.AddInt32(&remaining, -1) == 0 && onAllComplete != nil {
				onAllComplete()
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

// BulkEnqueuePages enqueues multiple pages for indexing across all indexes.
// Returns an error if any job could not be enqueued.
func (c *IndexCoordinator) BulkEnqueuePages(pageIdentifiers []wikipage.PageIdentifier, operation Operation) error {
	for _, pageID := range pageIdentifiers {
		if err := c.EnqueueIndexJob(pageID, operation); err != nil {
			return err
		}
	}
	return nil
}

// BulkEnqueuePagesWithCompletion enqueues multiple pages for indexing and calls the callback
// when all frontmatter indexing jobs complete. This allows dependent jobs to be scheduled
// after the frontmatter index is fully populated.
// Returns an error if any job could not be enqueued.
func (c *IndexCoordinator) BulkEnqueuePagesWithCompletion(
	pageIdentifiers []wikipage.PageIdentifier,
	operation Operation,
	onAllComplete func(),
) error {
	if len(pageIdentifiers) == 0 {
		if onAllComplete != nil {
			onAllComplete()
		}
		return nil
	}

	// Track completion of frontmatter jobs (the ones normalization depends on)
	remaining := int32(len(pageIdentifiers))

	for _, pageID := range pageIdentifiers {
		// Capture pageID for closure
		pageID := pageID

		// Enqueue frontmatter job with completion tracking
		frontmatterJob := NewFrontmatterIndexJob(c.frontmatterIndex, pageID, operation)
		if err := c.coordinator.EnqueueJobWithCompletion(frontmatterJob, func(_ error) {
			if atomic.AddInt32(&remaining, -1) == 0 && onAllComplete != nil {
				onAllComplete()
			}
		}); err != nil {
			return err
		}

		// Enqueue bleve job normally (normalization doesn't depend on it)
		bleveJob := NewBleveIndexJob(c.bleveIndex, pageID, operation)
		if err := c.coordinator.EnqueueJob(bleveJob); err != nil {
			return err
		}
	}
	return nil
}

// GetJobQueueCoordinator returns the underlying job queue coordinator for status monitoring.
func (c *IndexCoordinator) GetJobQueueCoordinator() *jobs.JobQueueCoordinator {
	return c.coordinator
}

// WaitForCompletionWithTimeout waits for all indexing jobs to complete or until timeout/cancellation.
// Returns (completed, timedOut) where:
// - completed=true, timedOut=false: all jobs completed successfully
// - completed=false, timedOut=true: timeout occurred
// - completed=false, timedOut=false: context was cancelled
func (c *IndexCoordinator) WaitForCompletionWithTimeout(ctx context.Context, timeout time.Duration) (completed bool, timedOut bool) {
	// Create timeout context
	timeoutCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-timeoutCtx.Done():
			// Check if it was timeout or context cancellation
			if timeoutCtx.Err() == context.DeadlineExceeded {
				return false, true // timeout
			}
			return false, false // context cancelled

		case <-ticker.C:
			// Check if all queues are idle
			activeQueues := c.coordinator.GetActiveQueues()
			if len(activeQueues) == 0 {
				return true, false // completed
			}
		}
	}
}
