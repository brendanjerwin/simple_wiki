//revive:disable:dot-imports
package index_test

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/index"
	"github.com/brendanjerwin/simple_wiki/pkg/jobs"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// MockCoordinatorIndexOperator is a test implementation of index.IndexOperator for coordinator tests.
type MockCoordinatorIndexOperator struct {
	AddPageToIndexFunc      func(identifier wikipage.PageIdentifier) error
	RemovePageFromIndexFunc func(identifier wikipage.PageIdentifier) error
	mu                      sync.Mutex
	addCalled               []wikipage.PageIdentifier
	removeCalled            []wikipage.PageIdentifier
}

func (m *MockCoordinatorIndexOperator) AddPageToIndex(identifier wikipage.PageIdentifier) error {
	m.mu.Lock()
	m.addCalled = append(m.addCalled, identifier)
	m.mu.Unlock()
	if m.AddPageToIndexFunc != nil {
		return m.AddPageToIndexFunc(identifier)
	}
	return nil
}

func (m *MockCoordinatorIndexOperator) RemovePageFromIndex(identifier wikipage.PageIdentifier) error {
	m.mu.Lock()
	m.removeCalled = append(m.removeCalled, identifier)
	m.mu.Unlock()
	if m.RemovePageFromIndexFunc != nil {
		return m.RemovePageFromIndexFunc(identifier)
	}
	return nil
}

func (m *MockCoordinatorIndexOperator) AddCalled() []wikipage.PageIdentifier {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.addCalled)
}

func (m *MockCoordinatorIndexOperator) RemoveCalled() []wikipage.PageIdentifier {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.removeCalled)
}

var _ = Describe("IndexCoordinator", func() {
	var (
		coordinator      *jobs.JobQueueCoordinator
		frontmatterMock  *MockCoordinatorIndexOperator
		bleveMock        *MockCoordinatorIndexOperator
		indexCoordinator *index.IndexCoordinator
	)

	BeforeEach(func() {
		logger := lumber.NewConsoleLogger(lumber.WARN) // Quiet logger for tests
		coordinator = jobs.NewJobQueueCoordinator(logger)
		frontmatterMock = &MockCoordinatorIndexOperator{}
		bleveMock = &MockCoordinatorIndexOperator{}
		indexCoordinator = index.NewIndexCoordinator(coordinator, frontmatterMock, bleveMock)
	})

	It("should exist", func() {
		Expect(indexCoordinator).NotTo(BeNil())
	})

	Describe("EnqueueIndexJob", func() {
		Describe("when enqueuing add job", func() {
			var enqueueErr error

			BeforeEach(func() {
				enqueueErr = indexCoordinator.EnqueueIndexJob("test-page", index.Add)
				// Allow time for job execution
				time.Sleep(100 * time.Millisecond)
			})

			It("should not return an error", func() {
				Expect(enqueueErr).NotTo(HaveOccurred())
			})

			It("should call AddPageToIndex on frontmatter index", func() {
				Expect(frontmatterMock.AddCalled()).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})

			It("should call AddPageToIndex on bleve index", func() {
				Expect(bleveMock.AddCalled()).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})

			It("should not call remove methods", func() {
				Expect(frontmatterMock.RemoveCalled()).To(BeEmpty())
				Expect(bleveMock.RemoveCalled()).To(BeEmpty())
			})
		})

		Describe("when enqueuing remove job", func() {
			var enqueueErr error

			BeforeEach(func() {
				enqueueErr = indexCoordinator.EnqueueIndexJob("test-page", index.Remove)
				// Allow time for job execution
				time.Sleep(100 * time.Millisecond)
			})

			It("should not return an error", func() {
				Expect(enqueueErr).NotTo(HaveOccurred())
			})

			It("should call RemovePageFromIndex on frontmatter index", func() {
				Expect(frontmatterMock.RemoveCalled()).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})

			It("should call RemovePageFromIndex on bleve index", func() {
				Expect(bleveMock.RemoveCalled()).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})

			It("should not call add methods", func() {
				Expect(frontmatterMock.AddCalled()).To(BeEmpty())
				Expect(bleveMock.AddCalled()).To(BeEmpty())
			})
		})
	})

	Describe("GetJobQueueCoordinator", func() {
		var returnedCoordinator *jobs.JobQueueCoordinator

		BeforeEach(func() {
			returnedCoordinator = indexCoordinator.GetJobQueueCoordinator()
		})

		It("should return the coordinator", func() {
			Expect(returnedCoordinator).To(Equal(coordinator))
		})
	})

	Describe("BulkEnqueuePages", func() {
		var pageIdentifiers []wikipage.PageIdentifier

		BeforeEach(func() {
			pageIdentifiers = []wikipage.PageIdentifier{"page1", "page2", "page3"}
		})

		Describe("when enqueuing add jobs", func() {
			var enqueueErr error

			BeforeEach(func() {
				enqueueErr = indexCoordinator.BulkEnqueuePages(pageIdentifiers, index.Add)
				// Allow time for job execution
				time.Sleep(200 * time.Millisecond)
			})

			It("should not return an error", func() {
				Expect(enqueueErr).NotTo(HaveOccurred())
			})

			It("should call AddPageToIndex for all pages on frontmatter index", func() {
				Expect(frontmatterMock.AddCalled()).To(ContainElements(wikipage.PageIdentifier("page1"), wikipage.PageIdentifier("page2"), wikipage.PageIdentifier("page3")))
			})

			It("should call AddPageToIndex for all pages on bleve index", func() {
				Expect(bleveMock.AddCalled()).To(ContainElements(wikipage.PageIdentifier("page1"), wikipage.PageIdentifier("page2"), wikipage.PageIdentifier("page3")))
			})
		})
	})

	Describe("WaitForCompletionWithTimeout", func() {
		Describe("when jobs complete quickly", func() {
			var completed bool
			var timedOut bool

			BeforeEach(func() {
				// Enqueue jobs that will complete quickly
				Expect(indexCoordinator.EnqueueIndexJob("fast-page", index.Add)).To(Succeed())

				completed, timedOut = indexCoordinator.WaitForCompletionWithTimeout(context.Background(), 1*time.Second)
			})

			It("should complete without timeout", func() {
				Expect(completed).To(BeTrue())
				Expect(timedOut).To(BeFalse())
			})
		})

		Describe("when context is cancelled", func() {
			var completed bool
			var timedOut bool
			var ctx context.Context
			var cancel context.CancelFunc

			BeforeEach(func() {
				// Create context that will be cancelled immediately
				ctx, cancel = context.WithCancel(context.Background())
				cancel() // Cancel immediately

				Expect(indexCoordinator.EnqueueIndexJob("slow-page", index.Add)).To(Succeed())
				completed, timedOut = indexCoordinator.WaitForCompletionWithTimeout(ctx, 1*time.Second)
			})

			It("should not complete and should indicate context cancellation", func() {
				Expect(completed).To(BeFalse())
				Expect(timedOut).To(BeFalse()) // Not a timeout, but context cancellation
			})
		})

		Describe("when timeout occurs", func() {
			var completed bool
			var timedOut bool

			BeforeEach(func() {
				// Mock slow operations
				frontmatterMock.AddPageToIndexFunc = func(identifier wikipage.PageIdentifier) error {
					time.Sleep(200 * time.Millisecond)
					return nil
				}
				bleveMock.AddPageToIndexFunc = func(identifier wikipage.PageIdentifier) error {
					time.Sleep(200 * time.Millisecond)
					return nil
				}

				Expect(indexCoordinator.EnqueueIndexJob("slow-page", index.Add)).To(Succeed())
				completed, timedOut = indexCoordinator.WaitForCompletionWithTimeout(context.Background(), 50*time.Millisecond)
			})

			It("should timeout", func() {
				Expect(completed).To(BeFalse())
				Expect(timedOut).To(BeTrue())
			})
		})
	})

	Describe("Semantic index operator fan-out and backfill", func() {
		When("a semantic index operator is attached", func() {
			var (
				semanticMock *MockCoordinatorIndexOperator
				enqueueErr   error
			)

			BeforeEach(func() {
				semanticMock = &MockCoordinatorIndexOperator{}
				Expect(indexCoordinator.SetSemanticIndex(semanticMock)).To(Succeed())

				enqueueErr = indexCoordinator.EnqueueIndexJob("agent-note", index.Add)
				completed, timedOut := indexCoordinator.WaitForCompletionWithTimeout(context.Background(), time.Second)
				Expect(completed).To(BeTrue())
				Expect(timedOut).To(BeFalse())
			})

			It("should not return an error", func() {
				Expect(enqueueErr).NotTo(HaveOccurred())
			})

			It("should fan out Add to frontmatter, bleve, and semantic indexes", func() {
				Expect(frontmatterMock.AddCalled()).To(ContainElement(wikipage.PageIdentifier("agent-note")))
				Expect(bleveMock.AddCalled()).To(ContainElement(wikipage.PageIdentifier("agent-note")))
				Expect(semanticMock.AddCalled()).To(ContainElement(wikipage.PageIdentifier("agent-note")))
			})
		})

		When("running EnqueueSemanticBackfill", func() {
			var (
				semanticMock *MockCoordinatorIndexOperator
				doneCh       chan struct{}
				backfillErr  error
			)

			BeforeEach(func() {
				semanticMock = &MockCoordinatorIndexOperator{}
				Expect(indexCoordinator.SetSemanticIndex(semanticMock)).To(Succeed())
				doneCh = make(chan struct{})

				backfillErr = indexCoordinator.EnqueueSemanticBackfill(
					[]wikipage.PageIdentifier{"alpha", "beta"},
					func() { close(doneCh) },
				)
				Eventually(doneCh).Should(BeClosed())
			})

			It("should succeed and index only the semantic operator", func() {
				Expect(backfillErr).NotTo(HaveOccurred())
				Expect(semanticMock.AddCalled()).To(ConsistOf(wikipage.PageIdentifier("alpha"), wikipage.PageIdentifier("beta")))
				Expect(frontmatterMock.AddCalled()).To(BeEmpty())
				Expect(bleveMock.AddCalled()).To(BeEmpty())
			})
		})

		When("removing a page with a semantic index operator attached and then detaching it", func() {
			var (
				semanticMock *MockCoordinatorIndexOperator
				removeErr    error
				detachErr    error
			)

			BeforeEach(func() {
				semanticMock = &MockCoordinatorIndexOperator{}
				Expect(indexCoordinator.SetSemanticIndex(semanticMock)).To(Succeed())

				removeErr = indexCoordinator.EnqueueIndexJob("stale-note", index.Remove)
				completed, timedOut := indexCoordinator.WaitForCompletionWithTimeout(context.Background(), time.Second)
				Expect(completed).To(BeTrue())
				Expect(timedOut).To(BeFalse())

				detachErr = indexCoordinator.SetSemanticIndex(nil)
				Expect(indexCoordinator.EnqueueIndexJob("after-detach", index.Add)).To(Succeed())
				completed, timedOut = indexCoordinator.WaitForCompletionWithTimeout(context.Background(), time.Second)
				Expect(completed).To(BeTrue())
				Expect(timedOut).To(BeFalse())
			})

			It("should fan out Remove while attached and stop fanning out after detaching", func() {
				Expect(removeErr).NotTo(HaveOccurred())
				Expect(detachErr).NotTo(HaveOccurred())
				Expect(semanticMock.RemoveCalled()).To(ContainElement(wikipage.PageIdentifier("stale-note")))
				Expect(semanticMock.AddCalled()).NotTo(ContainElement(wikipage.PageIdentifier("after-detach")))
			})
		})

		When("EnqueueSemanticBackfill is called with no operator or an empty page list", func() {
			var (
				nilOpErr      error
				emptyListErr  error
				nilOpDone     bool
				emptyListDone bool
			)

			BeforeEach(func() {
				nilOpDone = false
				nilOpErr = indexCoordinator.EnqueueSemanticBackfill([]wikipage.PageIdentifier{"p1"}, func() {
					nilOpDone = true
				})

				semanticMock := &MockCoordinatorIndexOperator{}
				Expect(indexCoordinator.SetSemanticIndex(semanticMock)).To(Succeed())
				emptyListDone = false
				emptyListErr = indexCoordinator.EnqueueSemanticBackfill(nil, func() {
					emptyListDone = true
				})
			})

			It("should complete cleanly and invoke completion callback for both nil operator and empty page list", func() {
				Expect(nilOpErr).NotTo(HaveOccurred())
				Expect(nilOpDone).To(BeTrue())
				Expect(emptyListErr).NotTo(HaveOccurred())
				Expect(emptyListDone).To(BeTrue())
			})
		})

		When("BulkEnqueuePagesWithCompletion runs while semantic operator is attached", func() {
			var (
				semanticMock *MockCoordinatorIndexOperator
				doneCh       chan struct{}
				bulkErr      error
			)

			BeforeEach(func() {
				semanticMock = &MockCoordinatorIndexOperator{}
				Expect(indexCoordinator.SetSemanticIndex(semanticMock)).To(Succeed())
				doneCh = make(chan struct{})
				bulkErr = indexCoordinator.BulkEnqueuePagesWithCompletion(
					[]wikipage.PageIdentifier{"b1", "b2"},
					index.Add,
					func() { close(doneCh) },
				)
				Eventually(doneCh).Should(BeClosed())
			})

			It("should index frontmatter and bleve without blindly re-embedding semantic pages", func() {
				Expect(bulkErr).NotTo(HaveOccurred())
				Expect(frontmatterMock.AddCalled()).To(ConsistOf(wikipage.PageIdentifier("b1"), wikipage.PageIdentifier("b2")))
				// The completion callback tracks the frontmatter queue only: the bleve jobs
				// are enqueued alongside it and can still be pending when doneCh closes, so
				// wait on the bleve queue rather than sampling it once.
				Eventually(bleveMock.AddCalled).Should(ConsistOf(wikipage.PageIdentifier("b1"), wikipage.PageIdentifier("b2")))
				Expect(semanticMock.AddCalled()).To(BeEmpty())
			})
		})
	})
})
