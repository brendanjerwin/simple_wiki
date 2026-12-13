package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	acp "github.com/coder/acp-go-sdk"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
)

func mustMarshalFixture(v any) json.RawMessage {
	b, err := json.Marshal(v)
	Expect(err).NotTo(HaveOccurred())
	return json.RawMessage(b)
}

var _ = Describe("SemanticSearch memory extraction", func() {
	Describe("isSemanticSearchToolName", func() {
		DescribeTable("classifying tool names",
			func(name string, expected bool) {
				Expect(isSemanticSearchToolName(name)).To(Equal(expected))
			},
			Entry("canonical MCP tool name", "api_v1_SearchService_SemanticSearch", true),
			Entry("server-prefixed MCP name", "wiki_api_v1_SearchService_SemanticSearch", true),
			Entry("omp lowercased stripped v1 name", "mcp__wiki_api_v_searchservice_semanticsearch", true),
			Entry("omp xd scheme name", "xd://mcp__wiki_api_v1_searchservice_semanticsearch", true),
			Entry("dot-qualified service name", "api.v1.SearchService.SemanticSearch", true),
			Entry("slash-qualified RPC path", "/api.v1.SearchService/SemanticSearch", true),
			Entry("bare method name", "SemanticSearch", true),
			Entry("SearchContent is excluded", "api_v1_SearchService_SearchContent", false),
			Entry("ListPagesByFrontmatter is excluded", "api_v1_SearchService_ListPagesByFrontmatter", false),
			Entry("generic read tool is excluded", "read", false),
			Entry("empty name is excluded", "", false),
		)
	})

	Describe("extractMemorySearchCallFromACP", func() {
		When("a direct SemanticSearch call completes with an omp envelope exceeding 32 KiB", func() {
			var (
				longChunk string
				call      chatbuffer.MemorySearchCall
				matched   bool
			)

			BeforeEach(func() {
				longChunk = strings.Repeat("AA and AAA batteries live in the kitchen junk drawer. ", 400)
				innerResp := string(mustMarshalFixture(map[string]any{
					"results": []map[string]any{
						{
							"identifier":    "household_batteries",
							"title":         "Household Batteries",
							"chunk_text":    longChunk,
							"heading_path":  []string{"Storage", "Batteries"},
							"heading_slug":  "batteries",
							"chunk_ordinal": 0,
							"chunk_count":   2,
							"score":         0.8742,
						},
						{
							"identifier":    "garage_organizer",
							"title":         "Garage Organizer",
							"chunk_text":    "Spare 9V batteries are in bin B3 on the west shelf.",
							"heading_path":  []string{"Garage"},
							"heading_slug":  "garage",
							"chunk_ordinal": 1,
							"chunk_count":   3,
							"score":         0.612,
						},
					},
					"index_ready":        true,
					"embed_duration_ms":  42,
					"search_duration_ms": 11,
				}))
				rawOutput := mustMarshalFixture(map[string]any{
					"content": []map[string]any{{"type": "text", "text": innerResp}},
					"details": map[string]any{
						"serverName":  "wiki",
						"mcpToolName": "api_v1_SearchService_SemanticSearch",
						"isError":     false,
						"rawContent":  []map[string]any{{"type": "text", "text": innerResp}},
					},
				})
				Expect(len(rawOutput)).To(BeNumerically(">", 32000))

				rawInput := json.RawMessage(`{"query":"where are batteries","limit":5}`)
				call, matched = extractMemorySearchCallFromACP(
					"tc-sem-1",
					"api_v1_SearchService_SemanticSearch",
					"",
					rawInput,
					nil,
					rawOutput,
					acp.ToolCallStatusCompleted,
				)
			})

			It("should match as a SemanticSearch memory call", func() {
				Expect(matched).To(BeTrue())
			})

			It("should preserve call metadata and query", func() {
				Expect(call.ToolCallID).To(Equal("tc-sem-1"))
				Expect(call.ToolName).To(Equal("api_v1_SearchService_SemanticSearch"))
				Expect(call.Query).To(Equal("where are batteries"))
				Expect(call.IsError).To(BeFalse())
				Expect(call.Error).To(BeEmpty())
				Expect(call.IndexReady).NotTo(BeNil())
				Expect(*call.IndexReady).To(BeTrue())
			})

			It("should preserve the full untruncated chunk text and metadata", func() {
				Expect(call.Results).To(HaveLen(2))
				Expect(call.Results[0].Rank).To(Equal(1))
				Expect(call.Results[0].Identifier).To(Equal("household_batteries"))
				Expect(call.Results[0].Title).To(Equal("Household Batteries"))
				Expect(call.Results[0].Score).To(BeNumerically("~", 0.8742, 0.0001))
				Expect(call.Results[0].ChunkText).To(Equal(longChunk))
				Expect(call.Results[0].HeadingPath).To(Equal([]string{"Storage", "Batteries"}))
				Expect(call.Results[0].HeadingSlug).To(Equal("batteries"))
				Expect(call.Results[0].ChunkOrdinal).To(Equal(0))
				Expect(call.Results[0].ChunkCount).To(Equal(2))
				Expect(call.Results[1].Rank).To(Equal(2))
				Expect(call.Results[1].ChunkOrdinal).To(Equal(1))
				Expect(call.Results[1].ChunkCount).To(Equal(3))
			})
		})

		When("the tool is invoked via the Pi mcp proxy with JSON-string args", func() {
			var (
				call    chatbuffer.MemorySearchCall
				matched bool
			)

			BeforeEach(func() {
				okPayload := string(mustMarshalFixture(map[string]any{
					"results": []map[string]any{{
						"identifier":   "trash_schedule",
						"title":        "Trash Schedule",
						"chunkText":    "Curbside trash pickup is Tuesday morning.",
						"headingPath":  []string{"Weekly"},
						"headingSlug":  "weekly",
						"chunkOrdinal": 1,
						"chunkCount":   2,
						"score":        0.91,
					}},
					"indexReady": true,
				}))
				rawInput := json.RawMessage(`{"tool":"wiki_api_v1_SearchService_SemanticSearch","args":"{\"query\":\"when is trash day\"}"}`)
				rawOutput := mustMarshalFixture(map[string]any{
					"content": []map[string]any{{"type": "text", "text": okPayload}},
				})
				call, matched = extractMemorySearchCallFromACP("tc-proxy-str", "", "mcp", rawInput, nil, rawOutput, acp.ToolCallStatusCompleted)
			})

			It("should match and decode camelCase fields and query", func() {
				Expect(matched).To(BeTrue())
				Expect(call.ToolName).To(Equal("wiki_api_v1_SearchService_SemanticSearch"))
				Expect(call.Query).To(Equal("when is trash day"))
				Expect(call.IndexReady).NotTo(BeNil())
				Expect(*call.IndexReady).To(BeTrue())
				Expect(call.Results).To(HaveLen(1))
				Expect(call.Results[0].ChunkText).To(Equal("Curbside trash pickup is Tuesday morning."))
				Expect(call.Results[0].HeadingPath).To(Equal([]string{"Weekly"}))
				Expect(call.Results[0].HeadingSlug).To(Equal("weekly"))
				Expect(call.Results[0].ChunkOrdinal).To(Equal(1))
				Expect(call.Results[0].ChunkCount).To(Equal(2))
			})
		})

		When("the tool is invoked via the Pi mcp proxy with object args and ACP content fallback", func() {
			var (
				call    chatbuffer.MemorySearchCall
				matched bool
			)

			BeforeEach(func() {
				okPayload := `{"results":[{"identifier":"wifi_info","chunk_text":"Guest network is MapleGuest.","score":0.88}]}`
				rawInput := json.RawMessage(`{"tool":"wiki_api_v1_SearchService_SemanticSearch","args":{"query":"wifi password"}}`)
				content := []acp.ToolCallContent{
					{
						Content: &acp.ToolCallContentContent{
							Type: "content",
							Content: acp.ContentBlock{
								Text: &acp.ContentBlockText{Type: "text", Text: okPayload},
							},
						},
					},
				}
				call, matched = extractMemorySearchCallFromACP("tc-proxy-obj", "mcp", "", rawInput, content, nil, acp.ToolCallStatusCompleted)
			})

			It("should extract the result from ACP content blocks and fall back title to identifier", func() {
				Expect(matched).To(BeTrue())
				Expect(call.Query).To(Equal("wifi password"))
				Expect(call.IndexReady).To(BeNil())
				Expect(call.Results).To(HaveLen(1))
				Expect(call.Results[0].Title).To(Equal("wifi_info"))
				Expect(call.Results[0].ChunkText).To(Equal("Guest network is MapleGuest."))
			})
		})

		When("an omp-normalized tool name has details.mcpToolName", func() {
			var (
				call    chatbuffer.MemorySearchCall
				matched bool
			)

			BeforeEach(func() {
				rawInput := json.RawMessage(`{"query":"trash day"}`)
				rawOutput := mustMarshalFixture(map[string]any{
					"content": []map[string]any{{"type": "text", "text": `{"results":[],"index_ready":false}`}},
					"details": map[string]any{"mcpToolName": "api_v1_SearchService_SemanticSearch"},
				})
				call, matched = extractMemorySearchCallFromACP("tc-omp", "", "mcp__wiki_api_v_searchservice_semanticsearch", rawInput, nil, rawOutput, acp.ToolCallStatusCompleted)
			})

			It("should prefer details.mcpToolName and record empty results with index_ready false", func() {
				Expect(matched).To(BeTrue())
				Expect(call.ToolName).To(Equal("api_v1_SearchService_SemanticSearch"))
				Expect(call.Query).To(Equal("trash day"))
				Expect(call.IsError).To(BeFalse())
				Expect(call.Results).To(BeEmpty())
				Expect(call.IndexReady).NotTo(BeNil())
				Expect(*call.IndexReady).To(BeFalse())
			})
		})

		When("the MCP tool returns an error payload", func() {
			var (
				call    chatbuffer.MemorySearchCall
				matched bool
			)

			BeforeEach(func() {
				rawInput := json.RawMessage(`{"query":"anything"}`)
				rawOutput := mustMarshalFixture(map[string]any{
					"content": []map[string]any{{"type": "text", "text": `{"code":"FAILED_PRECONDITION","message":"semantic search is disabled"}`}},
					"details": map[string]any{"mcpToolName": "api_v1_SearchService_SemanticSearch", "isError": true},
				})
				call, matched = extractMemorySearchCallFromACP("tc-err", "api_v1_SearchService_SemanticSearch", "", rawInput, nil, rawOutput, acp.ToolCallStatusCompleted)
			})

			It("should record the structured error message with empty results", func() {
				Expect(matched).To(BeTrue())
				Expect(call.IsError).To(BeTrue())
				Expect(call.Error).To(Equal("FAILED_PRECONDITION: semantic search is disabled"))
				Expect(call.Results).To(BeEmpty())
			})
		})

		When("the MCP tool returns invalid JSON or a top-level error field without results", func() {
			var (
				invalidCall chatbuffer.MemorySearchCall
				invalidOk   bool
				errField    chatbuffer.MemorySearchCall
				errFieldOk  bool
			)

			BeforeEach(func() {
				rawIn := json.RawMessage(`{"query":"broken"}`)
				invalidOut := mustMarshalFixture(map[string]any{
					"content": []map[string]any{{"type": "text", "text": "not valid json"}},
				})
				errOut := mustMarshalFixture(map[string]any{
					"content": []map[string]any{{"type": "text", "text": `{"error":"qdrant unreachable"}`}},
				})
				invalidCall, invalidOk = extractMemorySearchCallFromACP("tc-inv", "api_v1_SearchService_SemanticSearch", "", rawIn, nil, invalidOut, acp.ToolCallStatusCompleted)
				errField, errFieldOk = extractMemorySearchCallFromACP("tc-errf", "api_v1_SearchService_SemanticSearch", "", rawIn, nil, errOut, acp.ToolCallStatusCompleted)
			})

			It("should surface both malformed payloads as errors", func() {
				Expect(invalidOk).To(BeTrue())
				Expect(invalidCall.IsError).To(BeTrue())
				Expect(invalidCall.Error).To(Equal("not valid json"))
				Expect(errFieldOk).To(BeTrue())
				Expect(errField.IsError).To(BeTrue())
				Expect(errField.Error).To(Equal("qdrant unreachable"))
			})
		})

		When("the tool is SearchContent or an mcp discovery call", func() {
			var (
				searchContentMatched bool
				proxyContentMatched  bool
				describeMatched      bool
				searchDiscoveryMatch bool
			)

			BeforeEach(func() {
				okOut := mustMarshalFixture(map[string]any{
					"content": []map[string]any{{"type": "text", "text": `{"results":[]}`}},
				})
				_, searchContentMatched = extractMemorySearchCallFromACP("tc-1", "api_v1_SearchService_SearchContent", "", json.RawMessage(`{"query":"trash"}`), nil, okOut, acp.ToolCallStatusCompleted)
				_, proxyContentMatched = extractMemorySearchCallFromACP("tc-2", "mcp", "", json.RawMessage(`{"tool":"wiki_api_v1_SearchService_SearchContent","args":"{\"query\":\"trash\"}"}`), nil, okOut, acp.ToolCallStatusCompleted)
				_, describeMatched = extractMemorySearchCallFromACP("tc-3", "mcp", "", json.RawMessage(`{"describe":"api_v1_SearchService_SemanticSearch"}`), nil, okOut, acp.ToolCallStatusCompleted)
				_, searchDiscoveryMatch = extractMemorySearchCallFromACP("tc-4", "mcp", "", json.RawMessage(`{"search":"SemanticSearch"}`), nil, okOut, acp.ToolCallStatusCompleted)
			})

			It("should ignore all non-SemanticSearch invocations", func() {
				Expect(searchContentMatched).To(BeFalse())
				Expect(proxyContentMatched).To(BeFalse())
				Expect(describeMatched).To(BeFalse())
				Expect(searchDiscoveryMatch).To(BeFalse())
			})
		})
	})

	Describe("retryMemoriesNotification", func() {
		When("a transient error occurs twice before succeeding", func() {
			var (
				attempts    int
				sleeps      []time.Duration
				sawDeadline []bool
				err         error
			)

			BeforeEach(func() {
				attempts = 0
				sleeps = nil
				sawDeadline = nil
				err = retryMemoriesNotification(
					context.Background(),
					func(attemptCtx context.Context) error {
						attempts++
						_, hasDeadline := attemptCtx.Deadline()
						sawDeadline = append(sawDeadline, hasDeadline)
						if attempts < 3 {
							return connect.NewError(connect.CodeUnavailable, "temporary outage")
						}
						return nil
					},
					50*time.Millisecond,
					500*time.Millisecond,
					10*time.Millisecond,
					100*time.Millisecond,
					4,
					func() float64 { return 0.5 },
					func(_ context.Context, d time.Duration) error {
						sleeps = append(sleeps, d)
						return nil
					},
				)
			})

			It("should succeed after retries", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(attempts).To(Equal(3))
			})

			It("should attach a deadline to every attempt context", func() {
				Expect(sawDeadline).To(Equal([]bool{true, true, true}))
			})

			It("should apply jittered exponential backoff between attempts", func() {
				Expect(sleeps).To(HaveLen(2))
				Expect(sleeps[0]).To(BeNumerically(">", 0))
				Expect(sleeps[1]).To(BeNumerically(">", sleeps[0]))
			})
		})

		When("a non-retryable InvalidArgument error occurs", func() {
			var (
				attempts int
				err      error
			)

			BeforeEach(func() {
				attempts = 0
				err = retryMemoriesNotification(
					context.Background(),
					func(_ context.Context) error {
						attempts++
						return connect.NewError(connect.CodeInvalidArgument, "bad page")
					},
					50*time.Millisecond,
					500*time.Millisecond,
					10*time.Millisecond,
					100*time.Millisecond,
					4,
					func() float64 { return 0.5 },
					func(_ context.Context, _ time.Duration) error { return nil },
				)
			})

			It("should fail immediately without retrying", func() {
				Expect(err).To(MatchError(ContainSubstring("bad page")))
				Expect(attempts).To(Equal(1))
			})
		})

		When("the overall deadline expires during retries", func() {
			var (
				attempts int
				err      error
			)

			BeforeEach(func() {
				attempts = 0
				err = retryMemoriesNotification(
					context.Background(),
					func(attemptCtx context.Context) error {
						attempts++
						<-attemptCtx.Done()
						return attemptCtx.Err()
					},
					20*time.Millisecond,
					35*time.Millisecond,
					50*time.Millisecond,
					100*time.Millisecond,
					5,
					func() float64 { return 1.0 },
					func(ctx context.Context, d time.Duration) error {
						timer := time.NewTimer(d)
						defer timer.Stop()
						select {
						case <-ctx.Done():
							return ctx.Err()
						case <-timer.C:
							return nil
						}
					},
				)
			})

			It("should stop bounded by the overall deadline", func() {
				Expect(err).To(MatchError(context.DeadlineExceeded))
				Expect(attempts).To(BeNumerically("<=", 2))
			})
		})

		When("the parent context is already canceled", func() {
			var (
				attempts int
				err      error
			)

			BeforeEach(func() {
				attempts = 0
				canceledCtx, cancel := context.WithCancel(context.Background())
				cancel()
				err = retryMemoriesNotification(
					canceledCtx,
					func(_ context.Context) error {
						attempts++
						return nil
					},
					50*time.Millisecond,
					500*time.Millisecond,
					10*time.Millisecond,
					100*time.Millisecond,
					4,
					func() float64 { return 0.5 },
					func(_ context.Context, _ time.Duration) error { return nil },
				)
			})

			It("should abort immediately without invoking sendFn", func() {
				Expect(err).To(MatchError(context.Canceled))
				Expect(attempts).To(Equal(0))
			})
		})
	})
})
