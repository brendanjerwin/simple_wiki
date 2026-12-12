//revive:disable:dot-imports
package semantic_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/qdrant/go-client/qdrant"

	"github.com/brendanjerwin/simple_wiki/index/semantic"
)

var _ = Describe("QdrantStore helpers", func() {
	Describe("ParseQdrantAddr", func() {
		When("given host and port for a LAN ingress endpoint", func() {
			var (
				host string
				port int
				err  error
			)

			BeforeEach(func() {
				host, port, err = semantic.ParseQdrantAddr("qdrant.lan.home:6334")
			})

			It("should parse host and port without error", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(host).To(Equal("qdrant.lan.home"))
				Expect(port).To(Equal(6334))
			})
		})

		When("given a bare hostname without port", func() {
			var (
				host string
				port int
				err  error
			)

			BeforeEach(func() {
				host, port, err = semantic.ParseQdrantAddr("qdrant.lan.home")
			})

			It("should default to port 6334", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(host).To(Equal("qdrant.lan.home"))
				Expect(port).To(Equal(6334))
			})
		})

		When("given an address with an http URL scheme", func() {
			var err error

			BeforeEach(func() {
				_, _, err = semantic.ParseQdrantAddr("http://qdrant.lan.home:6334")
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("given an invalid port", func() {
			var err error

			BeforeEach(func() {
				_, _, err = semantic.ParseQdrantAddr("qdrant.lan.home:99999")
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})
	})

	Describe("ValidateQdrantCollectionSchema", func() {
		When("existing collection matches multivector MaxSim dimension", func() {
			var err error

			BeforeEach(func() {
				info := &qdrant.CollectionInfo{
					Config: &qdrant.CollectionConfig{
						Params: &qdrant.CollectionParams{
							VectorsConfig: qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{
								"tokens": {
									Size:     128,
									Distance: qdrant.Distance_Cosine,
									MultivectorConfig: &qdrant.MultiVectorConfig{
										Comparator: qdrant.MultiVectorComparator_MaxSim,
									},
								},
							}),
						},
					},
				}
				err = semantic.ValidateQdrantCollectionSchema("wiki_chunks", info, semantic.EmbeddingModeMultiVector, 128)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("existing collection has a mismatched dimension", func() {
			var err error

			BeforeEach(func() {
				info := &qdrant.CollectionInfo{
					Config: &qdrant.CollectionConfig{
						Params: &qdrant.CollectionParams{
							VectorsConfig: qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{
								"tokens": {
									Size:     96,
									Distance: qdrant.Distance_Cosine,
									MultivectorConfig: &qdrant.MultiVectorConfig{
										Comparator: qdrant.MultiVectorComparator_MaxSim,
									},
								},
							}),
						},
					},
				}
				err = semantic.ValidateQdrantCollectionSchema("wiki_chunks", info, semantic.EmbeddingModeMultiVector, 128)
			})

			It("should return ErrSchemaMismatch", func() {
				Expect(err).To(MatchError(semantic.ErrSchemaMismatch))
			})
		})
	})

	Describe("SplitUpsertBatches", func() {
		When("multi-vector chunks exceed maxBatchBytes", func() {
			var batches [][]semantic.StoredChunk

			BeforeEach(func() {
				makeChunk := func(id string) semantic.StoredChunk {
					// 100 tokens * 10 floats * 4 bytes = 4000 bytes + overhead
					vecs := make([][]float32, 100)
					for i := range vecs {
						vecs[i] = make([]float32, 10)
					}
					return semantic.StoredChunk{
						Chunk:     semantic.Chunk{PointID: id, Text: "chunk"},
						Embedding: semantic.Embedding{Mode: semantic.EmbeddingModeMultiVector, Multi: vecs},
					}
				}
				chunks := []semantic.StoredChunk{makeChunk("a"), makeChunk("b"), makeChunk("c")}
				batches = semantic.SplitUpsertBatches(chunks, 5000)
			})

			It("should split into one chunk per sub-batch", func() {
				Expect(batches).To(HaveLen(3))
			})
		})
	})
})
