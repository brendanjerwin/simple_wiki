//revive:disable:dot-imports
package semantic_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/index/semantic"
)

var _ = Describe("OmniRouteEmbedder", func() {
	Describe("NewOmniRouteEmbedder", func() {
		When("base URL is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = semantic.NewOmniRouteEmbedder("", "key", "wiki-embed", semantic.EmbeddingModeMultiVector, 0, 0, 0, nil)
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})

		When("model alias is empty", func() {
			var err error

			BeforeEach(func() {
				_, err = semantic.NewOmniRouteEmbedder("http://omniroute.local", "key", "", semantic.EmbeddingModeMultiVector, 0, 0, 0, nil)
			})

			It("should return ErrInvalidInput", func() {
				Expect(err).To(MatchError(semantic.ErrInvalidInput))
			})
		})
	})

	Describe("multi-vector embedding via /v1/multimodal-embeddings", func() {
		When("OmniRoute returns nested per-token float arrays", func() {
			var (
				server       *httptest.Server
				receivedPath string
				receivedAuth string
				receivedBody map[string]any
				embeddings   []semantic.Embedding
				err          error
			)

			BeforeEach(func() {
				server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					receivedPath = r.URL.Path
					receivedAuth = r.Header.Get("Authorization")
					Expect(json.NewDecoder(r.Body).Decode(&receivedBody)).To(Succeed())

					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{
						"data": [
							{"index": 1, "embedding": [[0.5, 0.5], [0.2, 0.8], [0.9, 0.1]]},
							{"index": 0, "embedding": [[1.0, 0.0], [0.0, 1.0]]}
						]
					}`))
				}))

				embedder, createErr := semantic.NewOmniRouteEmbedder(
					server.URL, "secret-token", "wiki-embed", semantic.EmbeddingModeMultiVector,
					2*time.Second, 5*time.Second, 50*time.Millisecond, server.Client(),
				)
				Expect(createErr).NotTo(HaveOccurred())

				embeddings, err = embedder.Embed(context.Background(), semantic.InputTypeDocument, []string{"doc zero", "doc one"})
			})

			AfterEach(func() {
				server.Close()
			})

			It("should succeed without error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should call /v1/multimodal-embeddings with Bearer auth, alias, and input_type", func() {
				Expect(receivedPath).To(Equal("/v1/multimodal-embeddings"))
				Expect(receivedAuth).To(Equal("Bearer secret-token"))
				Expect(receivedBody["model"]).To(Equal("wiki-embed"))
				Expect(receivedBody["input_type"]).To(Equal("document"))
			})

			It("should order variable-token multi-vectors by index without assuming fixed token count", func() {
				Expect(embeddings).To(HaveLen(2))
				Expect(embeddings[0].Multi).To(HaveLen(2))
				Expect(embeddings[0].Dimension()).To(Equal(2))
				Expect(embeddings[1].Multi).To(HaveLen(3))
				Expect(embeddings[1].Dimension()).To(Equal(2))
			})
		})

		When("OmniRoute returns alternate embeddings field name", func() {
			var (
				server     *httptest.Server
				embeddings []semantic.Embedding
				err        error
			)

			BeforeEach(func() {
				server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"data": [{"index": 0, "embeddings": [[0.3, 0.7]]}]}`))
				}))

				embedder, createErr := semantic.NewOmniRouteEmbedder(
					server.URL, "", "wiki-embed", semantic.EmbeddingModeMultiVector,
					2*time.Second, 5*time.Second, 50*time.Millisecond, server.Client(),
				)
				Expect(createErr).NotTo(HaveOccurred())

				embeddings, err = embedder.Embed(context.Background(), semantic.InputTypeQuery, []string{"that auth thing"})
			})

			AfterEach(func() {
				server.Close()
			})

			It("should decode the alternate field shape cleanly", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(embeddings).To(HaveLen(1))
				Expect(embeddings[0].Multi).To(Equal([][]float32{{0.3, 0.7}}))
			})
		})
	})

	Describe("dense embedding via /v1/embeddings", func() {
		When("OmniRoute returns a single-vector dense embedding", func() {
			var (
				server       *httptest.Server
				receivedPath string
				embeddings   []semantic.Embedding
				err          error
			)

			BeforeEach(func() {
				server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					receivedPath = r.URL.Path
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"data": [{"index": 0, "embedding": [0.1, 0.2, 0.3]}]}`))
				}))

				embedder, createErr := semantic.NewOmniRouteEmbedder(
					server.URL, "", "wiki-embed", semantic.EmbeddingModeDense,
					2*time.Second, 5*time.Second, 50*time.Millisecond, server.Client(),
				)
				Expect(createErr).NotTo(HaveOccurred())

				embeddings, err = embedder.Embed(context.Background(), semantic.InputTypeQuery, []string{"test"})
			})

			AfterEach(func() {
				server.Close()
			})

			It("should call /v1/embeddings and decode the dense vector", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(receivedPath).To(Equal("/v1/embeddings"))
				Expect(embeddings).To(HaveLen(1))
				Expect(embeddings[0].Dense).To(Equal([]float32{0.1, 0.2, 0.3}))
			})
		})
	})

	Describe("retry and error classification", func() {
		When("indexing hits a transient 503 then succeeds", func() {
			var (
				server     *httptest.Server
				attempts   atomic.Int32
				embeddings []semantic.Embedding
				err        error
			)

			BeforeEach(func() {
				server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					if attempts.Add(1) == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
						_, _ = w.Write([]byte(`{"error":{"type":"server_error","message":"warming up"}}`))
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[[1,0]]}]}`))
				}))

				embedder, createErr := semantic.NewOmniRouteEmbedder(
					server.URL, "", "wiki-embed", semantic.EmbeddingModeMultiVector,
					time.Second, 5*time.Second, 20*time.Millisecond, server.Client(),
				)
				Expect(createErr).NotTo(HaveOccurred())

				embeddings, err = embedder.Embed(context.Background(), semantic.InputTypeDocument, []string{"retry me"})
			})

			AfterEach(func() {
				server.Close()
			})

			It("should retry and succeed", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(attempts.Load()).To(Equal(int32(2)))
				Expect(embeddings).To(HaveLen(1))
			})
		})

		When("query encounters HTTP 429 rate limit", func() {
			var (
				server   *httptest.Server
				attempts atomic.Int32
				err      error
			)

			BeforeEach(func() {
				server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					attempts.Add(1)
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte(`{"error":{"type":"rate_limit_error","message":"too many requests"}}`))
				}))

				embedder, createErr := semantic.NewOmniRouteEmbedder(
					server.URL, "", "wiki-embed", semantic.EmbeddingModeMultiVector,
					time.Second, 5*time.Second, 20*time.Millisecond, server.Client(),
				)
				Expect(createErr).NotTo(HaveOccurred())

				_, err = embedder.Embed(context.Background(), semantic.InputTypeQuery, []string{"fast fail"})
			})

			AfterEach(func() {
				server.Close()
			})

			It("should fail fast with ErrRateLimited without retrying", func() {
				Expect(err).To(MatchError(semantic.ErrRateLimited))
				Expect(attempts.Load()).To(Equal(int32(1)))
			})
		})

		When("document indexing receives HTTP 401 Unauthorized", func() {
			var (
				server   *httptest.Server
				attempts atomic.Int32
				err      error
			)

			BeforeEach(func() {
				server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					attempts.Add(1)
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":{"type":"auth_error","message":"invalid api key"}}`))
				}))

				embedder, createErr := semantic.NewOmniRouteEmbedder(
					server.URL, "bad-key", "wiki-embed", semantic.EmbeddingModeMultiVector,
					time.Second, 5*time.Second, 20*time.Millisecond, server.Client(),
				)
				Expect(createErr).NotTo(HaveOccurred())

				_, err = embedder.Embed(context.Background(), semantic.InputTypeDocument, []string{"do not retry 401"})
			})

			AfterEach(func() {
				server.Close()
			})

			It("should fail immediately in a single attempt without retrying", func() {
				Expect(err).To(MatchError(semantic.ErrUpstreamUnavailable))
				Expect(attempts.Load()).To(Equal(int32(1)))
			})
		})

		When("query exceeds its timeout", func() {
			var (
				server *httptest.Server
				err    error
			)

			BeforeEach(func() {
				server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					select {
					case <-time.After(500 * time.Millisecond):
						w.WriteHeader(http.StatusOK)
					case <-r.Context().Done():
					}
				}))

				embedder, createErr := semantic.NewOmniRouteEmbedder(
					server.URL, "", "wiki-embed", semantic.EmbeddingModeMultiVector,
					50*time.Millisecond, time.Second, 20*time.Millisecond, server.Client(),
				)
				Expect(createErr).NotTo(HaveOccurred())

				_, err = embedder.Embed(context.Background(), semantic.InputTypeQuery, []string{"slow"})
			})

			AfterEach(func() {
				server.Close()
			})

			It("should return ErrDeadlineExceeded", func() {
				Expect(err).To(MatchError(semantic.ErrDeadlineExceeded))
			})
		})
	})
})
