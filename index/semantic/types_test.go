//revive:disable:dot-imports
package semantic_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/index/semantic"
)

const (
	testVecDimTwo   = 2
	testVecDimThree = 3
)

var _ = Describe("Embedding types and similarity math", func() {
	Describe("Embedding.Dimension", func() {
		It("should return dense vector length in dense mode", func() {
			emb := semantic.Embedding{Mode: semantic.EmbeddingModeDense, Dense: []float32{1, 2, 3}}
			Expect(emb.Dimension()).To(Equal(testVecDimThree))
		})

		It("should return zero when multivector has no token vectors", func() {
			emb := semantic.Embedding{Mode: semantic.EmbeddingModeMultiVector}
			Expect(emb.Dimension()).To(Equal(0))
		})

		It("should return token vector dimensionality in multivector mode", func() {
			emb := semantic.Embedding{Mode: semantic.EmbeddingModeMultiVector, Multi: [][]float32{{1, 0}, {0, 1}}}
			Expect(emb.Dimension()).To(Equal(testVecDimTwo))
		})
	})

	Describe("Embedding.Validate", func() {
		DescribeTable("validates dense, multivector, and unknown modes",
			func(emb semantic.Embedding, expectedSubstr string) {
				err := emb.Validate()
				if expectedSubstr == "" {
					Expect(err).NotTo(HaveOccurred())
				} else {
					Expect(err).To(MatchError(ContainSubstring(expectedSubstr)))
				}
			},
			Entry("valid dense", semantic.Embedding{Mode: semantic.EmbeddingModeDense, Dense: []float32{1, 2}}, ""),
			Entry("empty dense", semantic.Embedding{Mode: semantic.EmbeddingModeDense}, "dense embedding is empty"),
			Entry("valid multivector", semantic.Embedding{Mode: semantic.EmbeddingModeMultiVector, Multi: [][]float32{{1, 0}, {0, 1}}}, ""),
			Entry("empty multivector", semantic.Embedding{Mode: semantic.EmbeddingModeMultiVector}, "zero token vectors"),
			Entry("empty multivector token", semantic.Embedding{Mode: semantic.EmbeddingModeMultiVector, Multi: [][]float32{{}}}, "token vector is empty"),
			Entry("inconsistent multivector dimensions", semantic.Embedding{Mode: semantic.EmbeddingModeMultiVector, Multi: [][]float32{{1, 0}, {1, 0, 0}}}, "inconsistent token vector dimensions"),
			Entry("unknown mode", semantic.Embedding{Mode: semantic.EmbeddingMode("sparse")}, "unknown embedding mode"),
		)
	})

	Describe("CosineSimilarity", func() {
		It("should return 0 for empty, mismatched, or zero-norm vectors", func() {
			Expect(semantic.CosineSimilarity(nil, nil)).To(Equal(float32(0)))
			Expect(semantic.CosineSimilarity([]float32{1}, []float32{1, 2})).To(Equal(float32(0)))
			Expect(semantic.CosineSimilarity([]float32{0, 0}, []float32{1, 0})).To(Equal(float32(0)))
		})

		It("should compute exact cosine similarity for parallel, orthogonal, and opposite vectors", func() {
			Expect(semantic.CosineSimilarity([]float32{1, 0}, []float32{2, 0})).To(BeNumerically("~", 1.0, 0.0001))
			Expect(semantic.CosineSimilarity([]float32{1, 0}, []float32{0, 1})).To(BeNumerically("~", 0.0, 0.0001))
			Expect(semantic.CosineSimilarity([]float32{1, 0}, []float32{-1, 0})).To(BeNumerically("~", -1.0, 0.0001))
		})
	})

	Describe("MaxSimScore", func() {
		It("should return 0 when query or document vectors are empty", func() {
			Expect(semantic.MaxSimScore(nil, [][]float32{{1, 0}})).To(Equal(float32(0)))
			Expect(semantic.MaxSimScore([][]float32{{1, 0}}, nil)).To(Equal(float32(0)))
		})

		It("should sum the maximum cosine similarity for each query token across document tokens", func() {
			query := [][]float32{{1, 0}, {0, 1}}
			doc := [][]float32{{1, 0}, {0, 1}}
			Expect(semantic.MaxSimScore(query, doc)).To(BeNumerically("~", 2.0, 0.0001))
		})
	})
})
