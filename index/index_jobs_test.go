//revive:disable:dot-imports
package index_test

import (
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/index"
	"github.com/brendanjerwin/simple_wiki/pkg/jobs"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// MockIndexOperator is a test implementation of index.IndexOperator.
type MockIndexOperator struct {
	AddPageToIndexFunc      func(identifier wikipage.PageIdentifier) error
	RemovePageFromIndexFunc func(identifier wikipage.PageIdentifier) error
	addCalled               []wikipage.PageIdentifier
	removeCalled            []wikipage.PageIdentifier
}

func (m *MockIndexOperator) AddPageToIndex(identifier wikipage.PageIdentifier) error {
	m.addCalled = append(m.addCalled, identifier)
	if m.AddPageToIndexFunc != nil {
		return m.AddPageToIndexFunc(identifier)
	}
	return nil
}

func (m *MockIndexOperator) RemovePageFromIndex(identifier wikipage.PageIdentifier) error {
	m.removeCalled = append(m.removeCalled, identifier)
	if m.RemovePageFromIndexFunc != nil {
		return m.RemovePageFromIndexFunc(identifier)
	}
	return nil
}

var _ = Describe("FrontmatterIndexJob", func() {
	var (
		mockIndex *MockIndexOperator
		job       *index.FrontmatterIndexJob
	)

	BeforeEach(func() {
		mockIndex = &MockIndexOperator{}
	})

	Describe("Job interface compliance", func() {
		var job *index.FrontmatterIndexJob
		var jobInterface jobs.Job

		BeforeEach(func() {
			job = index.NewFrontmatterIndexJob(mockIndex, "test-page", index.Add)
			jobInterface = job
		})

		It("should have GetName method", func() {
			Expect(jobInterface.GetName()).To(Equal("FrontmatterIndex"))
		})

		It("should have Execute method", func() {
			Expect(jobInterface.Execute).NotTo(BeNil())
		})
	})

	Describe("GetName", func() {
		BeforeEach(func() {
			job = index.NewFrontmatterIndexJob(mockIndex, "test-page", index.Add)
		})

		It("should return FrontmatterIndex", func() {
			Expect(job.GetName()).To(Equal("FrontmatterIndex"))
		})
	})

	Describe("Execute", func() {
		Describe("when operation is Add", func() {
			BeforeEach(func() {
				job = index.NewFrontmatterIndexJob(mockIndex, "test-page", index.Add)
				_ = job.Execute()
			})

			It("should call AddPageToIndex on the index", func() {
				Expect(mockIndex.addCalled).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})

			It("should not call RemovePageFromIndex", func() {
				Expect(mockIndex.removeCalled).To(BeEmpty())
			})
		})

		Describe("when operation is Remove", func() {
			BeforeEach(func() {
				job = index.NewFrontmatterIndexJob(mockIndex, "test-page", index.Remove)
				_ = job.Execute()
			})

			It("should call RemovePageFromIndex on the index", func() {
				Expect(mockIndex.removeCalled).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})

			It("should not call AddPageToIndex", func() {
				Expect(mockIndex.addCalled).To(BeEmpty())
			})
		})

		Describe("when AddPageToIndex returns an error", func() {
			var (
				indexError error
				execError  error
			)

			BeforeEach(func() {
				indexError = errors.New("failed to add page to frontmatter index")
				mockIndex.AddPageToIndexFunc = func(identifier wikipage.PageIdentifier) error {
					return indexError
				}
				job = index.NewFrontmatterIndexJob(mockIndex, "test-page", index.Add)
				execError = job.Execute()
			})

			It("should return the error", func() {
				Expect(execError).To(MatchError("failed to add page to frontmatter index"))
			})
		})

		Describe("when RemovePageFromIndex returns an error", func() {
			var (
				indexError error
				execError  error
			)

			BeforeEach(func() {
				indexError = errors.New("failed to remove page from frontmatter index")
				mockIndex.RemovePageFromIndexFunc = func(identifier wikipage.PageIdentifier) error {
					return indexError
				}
				job = index.NewFrontmatterIndexJob(mockIndex, "test-page", index.Remove)
				execError = job.Execute()
			})

			It("should return the error", func() {
				Expect(execError).To(MatchError("failed to remove page from frontmatter index"))
			})
		})

		Describe("when operation type is invalid", func() {
			var (
				execError error
				job       *index.FrontmatterIndexJob
			)

			BeforeEach(func() {
				// We can't directly create a job with an invalid operation using the constructor,
				// so we'll create a valid job and test that the constructor validates properly
				job = index.NewFrontmatterIndexJob(mockIndex, "test-page", index.Operation(999))
				execError = job.Execute()
			})

			It("should return an error", func() {
				Expect(execError).To(MatchError("unknown operation type: 999"))
			})

			It("should not call any index methods", func() {
				Expect(mockIndex.addCalled).To(BeEmpty())
				Expect(mockIndex.removeCalled).To(BeEmpty())
			})
		})
	})
})

var _ = Describe("BleveIndexJob", func() {
	var (
		mockIndex *MockIndexOperator
		job       *index.BleveIndexJob
	)

	BeforeEach(func() {
		mockIndex = &MockIndexOperator{}
	})

	Describe("Job interface compliance", func() {
		var job *index.BleveIndexJob
		var jobInterface jobs.Job

		BeforeEach(func() {
			job = index.NewBleveIndexJob(mockIndex, "test-page", index.Add)
			jobInterface = job
		})

		It("should have GetName method", func() {
			Expect(jobInterface.GetName()).To(Equal("BleveIndex"))
		})

		It("should have Execute method", func() {
			Expect(jobInterface.Execute).NotTo(BeNil())
		})
	})

	Describe("GetName", func() {
		BeforeEach(func() {
			job = index.NewBleveIndexJob(mockIndex, "test-page", index.Add)
		})

		It("should return BleveIndex", func() {
			Expect(job.GetName()).To(Equal("BleveIndex"))
		})
	})

	Describe("Execute", func() {
		Describe("when operation is Add", func() {
			BeforeEach(func() {
				job = index.NewBleveIndexJob(mockIndex, "test-page", index.Add)
				_ = job.Execute()
			})

			It("should call AddPageToIndex on the index", func() {
				Expect(mockIndex.addCalled).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})

			It("should not call RemovePageFromIndex", func() {
				Expect(mockIndex.removeCalled).To(BeEmpty())
			})
		})

		Describe("when operation is Remove", func() {
			BeforeEach(func() {
				job = index.NewBleveIndexJob(mockIndex, "test-page", index.Remove)
				_ = job.Execute()
			})

			It("should call RemovePageFromIndex on the index", func() {
				Expect(mockIndex.removeCalled).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})

			It("should not call AddPageToIndex", func() {
				Expect(mockIndex.addCalled).To(BeEmpty())
			})
		})

		Describe("when AddPageToIndex returns an error", func() {
			var (
				indexError error
				execError  error
			)

			BeforeEach(func() {
				indexError = errors.New("failed to add page to bleve index")
				mockIndex.AddPageToIndexFunc = func(identifier wikipage.PageIdentifier) error {
					return indexError
				}
				job = index.NewBleveIndexJob(mockIndex, "test-page", index.Add)
				execError = job.Execute()
			})

			It("should return the error", func() {
				Expect(execError).To(MatchError("failed to add page to bleve index"))
			})
		})

		Describe("when RemovePageFromIndex returns an error", func() {
			var (
				indexError error
				execError  error
			)

			BeforeEach(func() {
				indexError = errors.New("failed to remove page from bleve index")
				mockIndex.RemovePageFromIndexFunc = func(identifier wikipage.PageIdentifier) error {
					return indexError
				}
				job = index.NewBleveIndexJob(mockIndex, "test-page", index.Remove)
				execError = job.Execute()
			})

			It("should return the error", func() {
				Expect(execError).To(MatchError("failed to remove page from bleve index"))
			})
		})

		Describe("when operation type is invalid", func() {
			var (
				execError error
				job       *index.BleveIndexJob
			)

			BeforeEach(func() {
				// We can't directly create a job with an invalid operation using the constructor,
				// so we'll create a valid job and test that the constructor validates properly
				job = index.NewBleveIndexJob(mockIndex, "test-page", index.Operation(999))
				execError = job.Execute()
			})

			It("should return an error", func() {
				Expect(execError).To(MatchError("unknown operation type: 999"))
			})

			It("should not call any index methods", func() {
				Expect(mockIndex.addCalled).To(BeEmpty())
				Expect(mockIndex.removeCalled).To(BeEmpty())
			})
		})
	})
})

var _ = Describe("SemanticIndexJob", func() {
	var (
		mockIndex *MockIndexOperator
		job       *index.SemanticIndexJob
	)

	BeforeEach(func() {
		mockIndex = &MockIndexOperator{}
	})

	Describe("GetName", func() {
		BeforeEach(func() {
			job = index.NewSemanticIndexJob(mockIndex, "test-page", index.Add)
		})

		It("should return SemanticIndex", func() {
			Expect(job.GetName()).To(Equal(index.SemanticIndexJobName))
		})
	})

	Describe("Execute", func() {
		When("operation is Add", func() {
			var err error

			BeforeEach(func() {
				job = index.NewSemanticIndexJob(mockIndex, "test-page", index.Add)
				err = job.Execute()
			})

			It("should call AddPageToIndex without error", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(mockIndex.addCalled).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})
		})

		When("operation is Remove", func() {
			var err error

			BeforeEach(func() {
				job = index.NewSemanticIndexJob(mockIndex, "test-page", index.Remove)
				err = job.Execute()
			})

			It("should call RemovePageFromIndex without error", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(mockIndex.removeCalled).To(ContainElement(wikipage.PageIdentifier("test-page")))
			})
		})

		When("operation is invalid", func() {
			var err error

			BeforeEach(func() {
				job = index.NewSemanticIndexJob(mockIndex, "test-page", index.Operation(42))
				err = job.Execute()
			})

			It("should return an unknown operation error", func() {
				Expect(err).To(MatchError("unknown operation type: 42"))
			})
		})
	})
})
