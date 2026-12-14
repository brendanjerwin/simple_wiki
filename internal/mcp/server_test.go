//revive:disable:dot-imports
package mcp_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	grpcapi "github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	wikimcp "github.com/brendanjerwin/simple_wiki/internal/mcp"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/index/bleve"
)

// noOpPageReaderMutator satisfies wikipage.PageReaderMutator for tests.
type noOpPageReaderMutator struct{}

func (noOpPageReaderMutator) ReadFrontMatter(wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.FrontMatter, error) {
	return "", nil, os.ErrNotExist
}

func (noOpPageReaderMutator) WriteFrontMatter(wikipage.PageIdentifier, wikipage.FrontMatter, wikipage.Identity) error {
	return nil
}

func (noOpPageReaderMutator) ReadMarkdown(wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.Markdown, error) {
	return "", "", os.ErrNotExist
}

func (noOpPageReaderMutator) WriteMarkdown(wikipage.PageIdentifier, wikipage.Markdown, wikipage.Identity) error {
	return nil
}
func (noOpPageReaderMutator) DeletePage(wikipage.PageIdentifier) error { return nil }
func (noOpPageReaderMutator) ModifyMarkdown(_ wikipage.PageIdentifier, modifier func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.Markdown, error), _ wikipage.Identity) error {
	_, err := modifier(nil, "")
	return err
}

// ModifyFrontMatterAndMarkdown makes the stub atomic-capable: the frontmatter
// handlers require the atomic modifier (issue #1404), and these tests only care
// that the tool call round-trips.
func (noOpPageReaderMutator) ModifyFrontMatterAndMarkdown(_ wikipage.PageIdentifier, modifier func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error), _ wikipage.Identity) error {
	_, _, err := modifier(nil, "")
	return err
}

// noOpPageOpener satisfies wikipage.PageOpener for tests.
type noOpPageOpener struct{}

func (noOpPageOpener) ReadPage(wikipage.PageIdentifier) (*wikipage.Page, error) {
	return &wikipage.Page{}, nil
}

// noOpBleveIndexQueryer satisfies bleve.BleveIndexQueryer for tests.
type noOpBleveIndexQueryer struct{}

func (noOpBleveIndexQueryer) Query(string) ([]bleve.SearchResult, error) { return nil, nil }
func (noOpBleveIndexQueryer) QueryWithTags(string, []string, []string) ([]bleve.SearchResult, error) {
	return nil, nil
}

// noOpFrontmatterIndexQueryer satisfies wikipage.IQueryFrontmatterIndex for tests.
type noOpFrontmatterIndexQueryer struct{}

func (noOpFrontmatterIndexQueryer) QueryExactMatch(wikipage.DottedKeyPath, wikipage.Value) []wikipage.PageIdentifier {
	return nil
}

func (noOpFrontmatterIndexQueryer) QueryKeyExistence(wikipage.DottedKeyPath) []wikipage.PageIdentifier {
	return nil
}

func (noOpFrontmatterIndexQueryer) QueryPrefixMatch(wikipage.DottedKeyPath, string) []wikipage.PageIdentifier {
	return nil
}

func (noOpFrontmatterIndexQueryer) GetValue(wikipage.PageIdentifier, wikipage.DottedKeyPath) wikipage.Value {
	return ""
}

func (noOpFrontmatterIndexQueryer) QueryExactMatchSortedBy(wikipage.DottedKeyPath, wikipage.Value, wikipage.DottedKeyPath, bool, int) []wikipage.PageIdentifier {
	return nil
}

// noOpChatBufferManager satisfies grpcapi.ChatBufferManager for tests.
type noOpChatBufferManager struct{}

// noopUnsubscribe is a no-op unsubscribe function returned by mock subscription methods.
func noopUnsubscribe() {
	// No-op — intentionally empty test stub.
}

func (noOpChatBufferManager) AddUserMessage(string, string, string) (string, error) {
	return "", nil
}

func (noOpChatBufferManager) AddAssistantMessage(string, string, string, string, string) (string, error) {
	return "", nil
}

func (noOpChatBufferManager) NotifyAgentChanged(string, string, string, string) {}

func (noOpChatBufferManager) NotifyAgentAttached(string, string, string) {}

func (noOpChatBufferManager) EffectiveAgent(string) (agentID string, displayName string) {
	return "", ""
}

func (noOpChatBufferManager) EditMessage(string, string, bool) error {
	return nil
}

func (noOpChatBufferManager) AddReaction(string, string, string) error {
	return nil
}

func (noOpChatBufferManager) ClearPage(string) {
	// no-op: satisfies interface; this implementation ignores chat clear requests
}

func (noOpChatBufferManager) GetMessages(string) []*chatbuffer.Message {
	return nil
}

func (noOpChatBufferManager) SubscribeToPage(string) (<-chan chatbuffer.Event, func()) {
	ch := make(chan chatbuffer.Event)
	close(ch)
	return ch, noopUnsubscribe
}

func (noOpChatBufferManager) SubscribeToPageWithReplay(string) ([]*chatbuffer.Message, <-chan chatbuffer.Event, func()) {
	ch := make(chan chatbuffer.Event)
	close(ch)
	return nil, ch, noopUnsubscribe
}

func (noOpChatBufferManager) SubscribeToPageChannelWithReplay(string) ([]*chatbuffer.Message, <-chan *chatbuffer.Message, func()) {
	ch := make(chan *chatbuffer.Message)
	close(ch)
	return nil, ch, func() {
		// no-op: nothing to unsubscribe from a closed channel
	}
}

func (noOpChatBufferManager) SubscribeToPageChannel(string) (<-chan *chatbuffer.Message, func()) {
	ch := make(chan *chatbuffer.Message)
	close(ch)
	return ch, func() {
		// no-op: nothing to unsubscribe from a closed channel
	}
}

func (noOpChatBufferManager) HasPageChannelSubscriber(string) bool {
	return false
}

func (noOpChatBufferManager) RequestInstance(string) {
	// no-op: satisfies interface; this implementation ignores instance requests
}

func (noOpChatBufferManager) SubscribeToInstanceRequests() (<-chan string, func()) {
	ch := make(chan string)
	close(ch)
	return ch, func() {
		// no-op: nothing to unsubscribe from a closed channel
	}
}

func (noOpChatBufferManager) HasInstanceRequestSubscribers() bool {
	return false
}

func (noOpChatBufferManager) IsInstanceRequested(string) bool {
	return false
}

func (noOpChatBufferManager) NotifyToolCall(string, chatbuffer.ToolCallEvent) {
	// no-op: satisfies interface; this implementation ignores tool call notifications
}

func (noOpChatBufferManager) NotifyBackgroundTask(string, chatbuffer.BackgroundTaskEvent) {
	// no-op: satisfies interface
}

func (noOpChatBufferManager) NotifyPlan(string, chatbuffer.PlanEvent) {
	// no-op: satisfies interface; this implementation ignores plan notifications
}

func (noOpChatBufferManager) NotifyInjectedMemories(string, chatbuffer.InjectedMemoriesEvent) {
	// no-op: satisfies interface; this implementation ignores injected memories notifications
}

func (noOpChatBufferManager) NotifyTurnStatus(string, bool) {
	// no-op: satisfies interface; this implementation ignores turn status
}

func (noOpChatBufferManager) CancelPage(string) bool {
	return false
}

func (noOpChatBufferManager) SubscribeToCancellation(string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	return ch, func() {
		// no-op: nothing to unsubscribe from this mock cancellation channel
	}
}

func (noOpChatBufferManager) EmitPermissionRequest(string, *chatbuffer.PermissionRequestEvent) {
	// no-op: satisfies interface; this implementation ignores permission request emissions
}

func (noOpChatBufferManager) RespondToPermission(string, string) {
	// no-op: satisfies interface; this implementation ignores permission responses
}

// contentStubPageReaderMutator returns fixed markdown content for any page read.
// Used by MCP E2E tests that need the page to exist with actual bytes.
type contentStubPageReaderMutator struct {
	content string
}

func (contentStubPageReaderMutator) ReadFrontMatter(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.FrontMatter, error) {
	return id, wikipage.FrontMatter{}, nil
}

func (contentStubPageReaderMutator) WriteFrontMatter(wikipage.PageIdentifier, wikipage.FrontMatter, wikipage.Identity) error {
	return nil
}

func (s contentStubPageReaderMutator) ReadMarkdown(id wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.Markdown, error) {
	return id, wikipage.Markdown(s.content), nil
}

func (contentStubPageReaderMutator) WriteMarkdown(wikipage.PageIdentifier, wikipage.Markdown, wikipage.Identity) error {
	return nil
}

func (contentStubPageReaderMutator) DeletePage(wikipage.PageIdentifier) error { return nil }

// ModifyFrontMatterAndMarkdown makes the stub atomic-capable. The frontmatter
// handlers require the atomic modifier (issue #1404), and these tests only care
// that the tool call round-trips.
func (s contentStubPageReaderMutator) ModifyFrontMatterAndMarkdown(_ wikipage.PageIdentifier, modifier func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error), _ wikipage.Identity) error {
	_, _, err := modifier(nil, wikipage.Markdown(s.content))
	return err
}

func (contentStubPageReaderMutator) ModifyMarkdown(_ wikipage.PageIdentifier, modifier func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.Markdown, error), _ wikipage.Identity) error {
	_, err := modifier(nil, "")
	return err
}

func mustNewAPIServer() *grpcapi.Server {
	srv, err := grpcapi.NewServer(
		grpcapi.BuildInfo{Commit: "test-commit", BuildTime: time.Now()},
		noOpPageReaderMutator{},
		noOpBleveIndexQueryer{},
		noOpFrontmatterIndexQueryer{},
		lumber.NewConsoleLogger(lumber.WARN),
		noOpChatBufferManager{},
		noOpPageOpener{},
	)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return srv
}

func mustNewAPIServerWithContent(content string) *grpcapi.Server {
	srv, err := grpcapi.NewServer(
		grpcapi.BuildInfo{Commit: "test-commit", BuildTime: time.Now()},
		contentStubPageReaderMutator{content: content},
		noOpBleveIndexQueryer{},
		noOpFrontmatterIndexQueryer{},
		lumber.NewConsoleLogger(lumber.WARN),
		noOpChatBufferManager{},
		noOpPageOpener{},
	)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return srv
}

var _ = Describe("NewStreamableHTTPHandler", func() {
	var apiServer *grpcapi.Server

	BeforeEach(func() {
		apiServer = mustNewAPIServer()
	})

	It("returns a non-nil handler without error", func() {
		handler, _, err := wikimcp.NewStreamableHTTPHandler(apiServer, "test-version", wikimcp.Options{})

		Expect(err).NotTo(HaveOccurred())
		Expect(handler).NotTo(BeNil())
	})

	Describe("HTTP handler behaviour", func() {
		var handler http.Handler

		BeforeEach(func() {
			var err error
			handler, _, err = wikimcp.NewStreamableHTTPHandler(apiServer, "test-version", wikimcp.Options{})
			Expect(err).NotTo(HaveOccurred())
		})

		When("receiving an MCP initialize request", func() {
			var resp *httptest.ResponseRecorder

			BeforeEach(func() {
				body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				resp = httptest.NewRecorder()
				handler.ServeHTTP(resp, req)
			})

			It("returns HTTP 200", func() {
				Expect(resp.Code).To(Equal(http.StatusOK))
			})

			It("returns a JSON-RPC response with serverInfo", func() {
				var result map[string]any
				Expect(json.Unmarshal(resp.Body.Bytes(), &result)).To(Succeed())
				Expect(result).To(HaveKey("result"))
				resultMap, ok := result["result"].(map[string]any)
				Expect(ok).To(BeTrue())
				Expect(resultMap).To(HaveKey("serverInfo"))
			})
		})

		// Regression test for #1199: Tailscale Serve proxies every request
		// over loopback while preserving the original Host header. mcp-go's
		// DNS-rebinding guard rejects that (loopback local addr + non-loopback
		// Host) with 403 "invalid Host header", which broke all production /mcp
		// traffic after the mcp-go 0.56.0 bump (#1139).
		//
		// Both paths are covered: the Tailscale Serve mode (guard disabled)
		// must accept the proxied request, and the direct-serving modes
		// (plain HTTP / full TLS, guard enabled) must keep rejecting it so
		// the upstream DNS-rebinding protection is not lost.
		When("receiving an MCP initialize request via a loopback proxy with the original Host header", func() {
			var resp *httptest.ResponseRecorder

			loopbackInit := func(opts wikimcp.Options) *httptest.ResponseRecorder {
				h, _, err := wikimcp.NewStreamableHTTPHandler(apiServer, "test-version", opts)
				Expect(err).NotTo(HaveOccurred())
				body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				req := httptest.NewRequest(http.MethodPost, "https://wiki.monster-orfe.ts.net/mcp", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				// Simulate the loopback connection made by Tailscale Serve.
				loopback := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 443}
				req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, loopback))
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				return rec
			}

			When("the handler is configured BehindLoopbackProxy (Tailscale Serve mode)", func() {
				BeforeEach(func() {
					resp = loopbackInit(wikimcp.Options{BehindLoopbackProxy: true})
				})

				It("does not reject the request with 403", func() {
					Expect(resp.Code).NotTo(Equal(http.StatusForbidden))
				})

				It("returns HTTP 200", func() {
					Expect(resp.Code).To(Equal(http.StatusOK))
				})
			})

			When("the handler serves directly (plain HTTP or full TLS mode)", func() {
				BeforeEach(func() {
					resp = loopbackInit(wikimcp.Options{})
				})

				It("still rejects the non-loopback Host with 403 (DNS-rebinding guard retained)", func() {
					Expect(resp.Code).To(Equal(http.StatusForbidden))
					Expect(resp.Body.String()).To(ContainSubstring("invalid Host header"))
				})
			})
		})

		When("invoking the api_v1_Frontmatter_ReplaceFrontmatter tool with frontmatter as a JSON object", func() {
			var callResp *httptest.ResponseRecorder
			var callResult map[string]any

			BeforeEach(func() {
				// Initialize to get a session
				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				handler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				// Call the tool with frontmatter as a JSON object
				callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api_v1_Frontmatter_ReplaceFrontmatter","arguments":{"page":"test-page","frontmatter":{"title":"Test Page","tags":["alpha","beta"]}}}}`
				callReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(callBody))
				callReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					callReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				callResp = httptest.NewRecorder()
				handler.ServeHTTP(callResp, callReq)

				Expect(json.Unmarshal(callResp.Body.Bytes(), &callResult)).To(Succeed())
			})

			It("returns HTTP 200", func() {
				Expect(callResp.Code).To(Equal(http.StatusOK))
			})

			It("returns a JSON-RPC result without error", func() {
				Expect(callResult).NotTo(HaveKey("error"), "unexpected JSON-RPC error: %v", callResult["error"])
				Expect(callResult).To(HaveKey("result"))
			})

			It("returns a non-error tool result", func() {
				resultMap, ok := callResult["result"].(map[string]any)
				Expect(ok).To(BeTrue(), "result should be a map, got: %T", callResult["result"])
				Expect(resultMap["isError"]).NotTo(Equal(true), "tool result isError should be false, content: %v", resultMap["content"])
			})
		})

		// The server now uses the standard handler, which advertises frontmatter as
		// "type": "object". String-encoded frontmatter is no longer accepted — clients
		// that send a JSON-encoded string instead of an object will receive a JSON-RPC error.
		// This intentional change eliminates the fragile FixOpenAI conversion step that
		// silently failed with complex/large frontmatter (e.g. ai_agent_chat_context),
		// causing intermittent "proto: syntax error" failures (issue #956).
		When("invoking the api_v1_Frontmatter_ReplaceFrontmatter tool with frontmatter as a JSON-encoded string", func() {
			var callResp *httptest.ResponseRecorder
			var callResult map[string]any

			BeforeEach(func() {
				// Initialize to get a session
				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				handler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				// Send frontmatter as a JSON-encoded string. The standard handler does not
				// apply FixOpenAI, so this results in a JSON-RPC error (not a tool success).
				callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api_v1_Frontmatter_ReplaceFrontmatter","arguments":{"page":"test-page","frontmatter":"{\"title\":\"Test Page\",\"tags\":[\"alpha\",\"beta\"]}"}}}`
				callReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(callBody))
				callReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					callReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				callResp = httptest.NewRecorder()
				handler.ServeHTTP(callResp, callReq)

				Expect(json.Unmarshal(callResp.Body.Bytes(), &callResult)).To(Succeed())
			})

			It("returns HTTP 200", func() {
				Expect(callResp.Code).To(Equal(http.StatusOK))
			})

			It("returns a JSON-RPC error because the standard handler requires objects not strings", func() {
				Expect(callResult).To(HaveKey("error"), "expected a JSON-RPC error for string-encoded frontmatter")
			})
		})

		// Regression test for issue #956: ReplaceFrontmatter intermittently failed with
		// "proto: syntax error" when the frontmatter contained deeply nested structures
		// (e.g. ai_agent_chat_context written by the wiki-chat daemon). The fix switches
		// from the OpenAI-compatible handler (which required frontmatter as a JSON-encoded
		// string) to the standard handler (which accepts frontmatter as a JSON object),
		// eliminating the fragile FixOpenAI string-decoding step.
		When("invoking the api_v1_Frontmatter_ReplaceFrontmatter tool with deeply nested frontmatter as a JSON object", func() {
			var callResp *httptest.ResponseRecorder
			var callResult map[string]any

			BeforeEach(func() {
				// Initialize to get a session
				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				handler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				// Send deeply nested frontmatter as a JSON object, mirroring the
				// ai_agent_chat_context structure that triggered issue #956.
				callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api_v1_Frontmatter_ReplaceFrontmatter","arguments":{"page":"ai_assistant","frontmatter":{"title":"AI Assistant","ai_agent_chat_context":{"session_id":"abc123","messages":[{"role":"user","content":"Hello, can you help me?"},{"role":"assistant","content":"Sure! What do you need?"}],"metadata":{"model":"claude-sonnet","temperature":0.7,"nested":{"deep":{"deeper":{"deepest":"value with \"quotes\" and special chars"}}}}}}}}}`
				callReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(callBody))
				callReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					callReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				callResp = httptest.NewRecorder()
				handler.ServeHTTP(callResp, callReq)

				Expect(json.Unmarshal(callResp.Body.Bytes(), &callResult)).To(Succeed())
			})

			It("returns HTTP 200", func() {
				Expect(callResp.Code).To(Equal(http.StatusOK))
			})

			It("returns a JSON-RPC result without proto syntax error", func() {
				Expect(callResult).NotTo(HaveKey("error"), "unexpected JSON-RPC error (proto syntax error?): %v", callResult["error"])
				Expect(callResult).To(HaveKey("result"))
			})

			It("returns a non-error tool result", func() {
				resultMap, ok := callResult["result"].(map[string]any)
				Expect(ok).To(BeTrue(), "result should be a map, got: %T", callResult["result"])
				Expect(resultMap["isError"]).NotTo(Equal(true), "tool result isError should be false, content: %v", resultMap["content"])
			})
		})

		When("invoking the api_v1_Frontmatter_MergeFrontmatter tool", func() {
			var callResp *httptest.ResponseRecorder
			var callResult map[string]any

			BeforeEach(func() {
				// Initialize to get a session
				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				handler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				// Call the tool
				callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api_v1_Frontmatter_MergeFrontmatter","arguments":{"page":"test-page","frontmatter":{"title":"Test Page","tags":["alpha","beta"]}}}}`
				callReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(callBody))
				callReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					callReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				callResp = httptest.NewRecorder()
				handler.ServeHTTP(callResp, callReq)

				Expect(json.Unmarshal(callResp.Body.Bytes(), &callResult)).To(Succeed())
			})

			It("returns HTTP 200", func() {
				Expect(callResp.Code).To(Equal(http.StatusOK))
			})

			It("returns a JSON-RPC result without error", func() {
				Expect(callResult).NotTo(HaveKey("error"), "unexpected JSON-RPC error: %v", callResult["error"])
				Expect(callResult).To(HaveKey("result"))
			})

			It("returns a non-error tool result", func() {
				resultMap, ok := callResult["result"].(map[string]any)
				Expect(ok).To(BeTrue(), "result should be a map, got: %T", callResult["result"])
				Expect(resultMap["isError"]).NotTo(Equal(true), "tool result isError should be false, content: %v", resultMap["content"])
			})
		})

		When("invoking the api_v1_PageManagementService_ReadPage tool with the identifier parameter", func() {
			var callResp *httptest.ResponseRecorder
			var callResult map[string]any

			BeforeEach(func() {
				// Initialize to get a session
				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				handler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				// Call the tool using "identifier" instead of "page" (MCP compatibility alias)
				callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api_v1_PageManagementService_ReadPage","arguments":{"identifier":"nonexistent-test-page"}}}`
				callReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(callBody))
				callReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					callReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				callResp = httptest.NewRecorder()
				handler.ServeHTTP(callResp, callReq)

				Expect(json.Unmarshal(callResp.Body.Bytes(), &callResult)).To(Succeed())
			})

			It("returns HTTP 200", func() {
				Expect(callResp.Code).To(Equal(http.StatusOK))
			})

			It("returns a JSON-RPC result (not a JSON-RPC error)", func() {
				Expect(callResult).NotTo(HaveKey("error"), "should not produce a JSON-RPC error (which would indicate the identifier was silently dropped): %v", callResult["error"])
				Expect(callResult).To(HaveKey("result"))
			})

			It("returns an isError tool result for the nonexistent page (not empty content)", func() {
				resultMap, ok := callResult["result"].(map[string]any)
				Expect(ok).To(BeTrue(), "result should be a map, got: %T", callResult["result"])
				Expect(resultMap["isError"]).To(Equal(true), "tool should return isError=true (page not found), not silent empty content; content: %v", resultMap["content"])
			})
		})

		// Regression test for issue #1203: ReadPageSection returned an empty success
		// (content_markdown: "", byte_offset: 0, byte_length: 0) when byte_offset/byte_length
		// were omitted and the page had content. Agents interpreted this as an empty section
		// rather than a parameter error, leading to false "does not exist" conclusions.
		When("invoking api_v1_PageManagementService_ReadPageSection without byte_offset/byte_length on a page with content", func() {
			var callResp *httptest.ResponseRecorder
			var callResult map[string]any

			BeforeEach(func() {
				localAPIServer := mustNewAPIServerWithContent("# Section\n\nsome body text here\n")
				localHandler, _, err := wikimcp.NewStreamableHTTPHandler(localAPIServer, "test-version", wikimcp.Options{})
				Expect(err).NotTo(HaveOccurred())

				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				localHandler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api_v1_PageManagementService_ReadPageSection","arguments":{"page":"test-page"}}}`
				callReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(callBody))
				callReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					callReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				callResp = httptest.NewRecorder()
				localHandler.ServeHTTP(callResp, callReq)

				Expect(json.Unmarshal(callResp.Body.Bytes(), &callResult)).To(Succeed())
			})

			It("returns HTTP 200", func() {
				Expect(callResp.Code).To(Equal(http.StatusOK))
			})

			It("returns a JSON-RPC result (not a JSON-RPC protocol error)", func() {
				Expect(callResult).NotTo(HaveKey("error"), "unexpected JSON-RPC protocol error: %v", callResult["error"])
				Expect(callResult).To(HaveKey("result"))
			})

			It("returns isError=true instead of a silent empty-content success", func() {
				resultMap, ok := callResult["result"].(map[string]any)
				Expect(ok).To(BeTrue(), "result should be a map, got: %T", callResult["result"])
				Expect(resultMap["isError"]).To(Equal(true),
					"tool must return isError=true when byte_length is omitted on a non-empty page; "+
						"silent empty-content success is indistinguishable from a genuinely empty section; "+
						"content: %v", resultMap["content"])
			})
		})

		When("invoking the api_v1_ConnectorService_GetChecklistBindingState tool", func() {
			var callResp *httptest.ResponseRecorder
			var callResult map[string]any

			BeforeEach(func() {
				// Initialize to get a session
				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				handler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				// Call GetChecklistBindingState for a non-existent binding
				callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api_v1_ConnectorService_GetChecklistBindingState","arguments":{"page":"test-page","list_name":"test-list"}}}`
				callReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(callBody))
				callReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					callReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				callResp = httptest.NewRecorder()
				handler.ServeHTTP(callResp, callReq)

				Expect(json.Unmarshal(callResp.Body.Bytes(), &callResult)).To(Succeed())
			})

			It("returns HTTP 200", func() {
				Expect(callResp.Code).To(Equal(http.StatusOK))
			})

			It("returns a JSON-RPC result (not a JSON-RPC protocol error)", func() {
				Expect(callResult).NotTo(HaveKey("error"), "unexpected JSON-RPC protocol error: %v", callResult["error"])
				Expect(callResult).To(HaveKey("result"))
			})
		})

		When("invoking the api_v1_SurveyService_GetSurvey tool", func() {
			var callResp *httptest.ResponseRecorder
			var callResult map[string]any

			BeforeEach(func() {
				// Initialize to get a session
				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				handler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				// Call GetSurvey for a non-existent survey
				callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api_v1_SurveyService_GetSurvey","arguments":{"page":"test-page","name":"test-survey"}}}`
				callReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(callBody))
				callReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					callReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				callResp = httptest.NewRecorder()
				handler.ServeHTTP(callResp, callReq)

				Expect(json.Unmarshal(callResp.Body.Bytes(), &callResult)).To(Succeed())
			})

			It("returns HTTP 200", func() {
				Expect(callResp.Code).To(Equal(http.StatusOK))
			})

			It("returns a JSON-RPC result (not a JSON-RPC protocol error)", func() {
				Expect(callResult).NotTo(HaveKey("error"), "unexpected JSON-RPC protocol error: %v", callResult["error"])
				Expect(callResult).To(HaveKey("result"))
			})
		})

		When("receiving an MCP tools/list request", func() {
			var toolNames []string

			BeforeEach(func() {
				// First initialize to get a session
				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				handler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				// Send tools/list
				listBody := `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
				listReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(listBody))
				listReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					listReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				listResp := httptest.NewRecorder()
				handler.ServeHTTP(listResp, listReq)

				var result map[string]any
				Expect(json.Unmarshal(listResp.Body.Bytes(), &result)).To(Succeed())
				resultMap, ok := result["result"].(map[string]any)
				Expect(ok).To(BeTrue(), "expected result to be a map")
				toolList, ok := resultMap["tools"].([]any)
				Expect(ok).To(BeTrue(), "expected tools to be a list")
				for _, t := range toolList {
					toolMap, ok := t.(map[string]any)
					Expect(ok).To(BeTrue(), "expected tool to be a map")
					name, ok := toolMap["name"].(string)
					Expect(ok).To(BeTrue(), "expected tool name to be a string")
					toolNames = append(toolNames, name)
				}
			})

			It("includes the expected gRPC-derived tool names", func() {
				Expect(toolNames).To(ContainElements(
					"api_v1_Frontmatter_GetFrontmatter",
					"api_v1_Frontmatter_MergeFrontmatter",
					"api_v1_Frontmatter_ReplaceFrontmatter",
					"api_v1_Frontmatter_RemoveKeyAtPath",
					"api_v1_InventoryManagementService_CreateInventoryItem",
					"api_v1_InventoryManagementService_MoveInventoryItem",
					"api_v1_InventoryManagementService_ListContainerContents",
					"api_v1_InventoryManagementService_FindItemLocation",
					"api_v1_PageImportService_ParseCSVPreview",
					"api_v1_PageImportService_StartPageImportJob",
					"api_v1_PageManagementService_CreatePage",
					"api_v1_PageManagementService_ReadPage",
					"api_v1_PageManagementService_ReadPageOutline",
					"api_v1_PageManagementService_ReadPageSection",
					"api_v1_PageManagementService_DeletePage",
					"api_v1_PageManagementService_UpdatePageContent",
					"api_v1_PageManagementService_UpdateWholePage",
					"api_v1_PageManagementService_GenerateIdentifier",
					"api_v1_PageManagementService_ListTemplates",
					"api_v1_SearchService_SearchContent",
					"api_v1_SystemInfoService_GetVersion",
					"api_v1_SystemInfoService_GetJobStatus",
					"api_v1_SurveyService_GetSurvey",
					"api_v1_SurveyService_UpsertSurvey",
					"api_v1_SurveyService_AddField",
					"api_v1_SurveyService_UpdateField",
					"api_v1_SurveyService_RemoveField",
					"api_v1_SurveyService_ReorderField",
					"api_v1_SurveyService_SubmitResponse",
					"api_v1_SurveyService_ListResponses",
					"api_v1_SurveyService_DeleteResponse",
					"api_v1_ConnectorService_BeginAuth",
					"api_v1_ConnectorService_CompleteAuth",
					"api_v1_ConnectorService_Disconnect",
					"api_v1_ConnectorService_GetState",
					"api_v1_ConnectorService_ListRemoteLists",
					"api_v1_ConnectorService_ListMyBindings",
					"api_v1_ConnectorService_Bind",
					"api_v1_ConnectorService_Unbind",
					"api_v1_ConnectorService_SyncNow",
					"api_v1_ConnectorService_GetChecklistBindingState",
					"api_v1_ConnectorService_ListDeadLetters",
					"api_v1_ConnectorService_ClearDeadLetter",
				))
			})
		})

		When("inspecting tool descriptions from tools/list", func() {
			var toolDescriptions map[string]string

			BeforeEach(func() {
				// Initialize to get a session
				initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.0.1"}}}`
				initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
				initReq.Header.Set("Content-Type", "application/json")
				initResp := httptest.NewRecorder()
				handler.ServeHTTP(initResp, initReq)
				sessionID := initResp.Header().Get("Mcp-Session-Id")

				// Send tools/list
				listBody := `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
				listReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(listBody))
				listReq.Header.Set("Content-Type", "application/json")
				if sessionID != "" {
					listReq.Header.Set("Mcp-Session-Id", sessionID)
				}
				listResp := httptest.NewRecorder()
				handler.ServeHTTP(listResp, listReq)

				var result map[string]any
				Expect(json.Unmarshal(listResp.Body.Bytes(), &result)).To(Succeed())
				resultMap, ok := result["result"].(map[string]any)
				Expect(ok).To(BeTrue(), "expected result to be a map")
				toolList, ok := resultMap["tools"].([]any)
				Expect(ok).To(BeTrue(), "expected tools to be a list")
				toolDescriptions = make(map[string]string, len(toolList))
				for _, t := range toolList {
					toolMap, ok := t.(map[string]any)
					Expect(ok).To(BeTrue(), "expected tool to be a map")
					name, _ := toolMap["name"].(string)
					desc, _ := toolMap["description"].(string)
					toolDescriptions[name] = desc
				}
			})

			It("leaves no tool surfacing the proto-comment stub", func() {
				for name, desc := range toolDescriptions {
					Expect(desc).NotTo(ContainSubstring("see (api.v1.description)"),
						"tool %q surfaces the proto-comment stub — the mcpdocs decorator was not applied", name)
				}
			})

			It("leaves no tool with an empty description", func() {
				for name, desc := range toolDescriptions {
					Expect(strings.TrimSpace(desc)).NotTo(BeEmpty(),
						"tool %q has an empty description", name)
				}
			})

			It("leaves no tool surfacing the service_description stub", func() {
				for name, desc := range toolDescriptions {
					Expect(desc).NotTo(ContainSubstring("see (api.v1.service_description)"),
						"tool %q surfaces a service_description stub", name)
				}
			})

			It("does not expose ScheduledTurnService tools (pool-only bridge)", func() {
				Expect(toolDescriptions).NotTo(HaveKey("api_v1_ScheduledTurnService_CompleteScheduledTurn"))
			})

			It("does not expose pool-only or frontend-only ChatService tools", func() {
				// These RPCs are annotated (api.v1.exclude_from_mcp) because
				// they are only meaningful to the pool daemon or the browser
				// frontend; an LLM calling them would be a misuse.
				excluded := []string{
					"api_v1_ChatService_SendChatReply",
					"api_v1_ChatService_EditChatMessage",
					"api_v1_ChatService_ReactToMessage",
					"api_v1_ChatService_SendToolCallNotification",
					"api_v1_ChatService_SendPlanNotification",
					"api_v1_ChatService_SendInjectedMemoriesNotification",
					"api_v1_ChatService_SendTurnStatus",
					"api_v1_ChatService_RespondToPermission",
					"api_v1_ChatService_RequestPermissionFromUser",
				}
				for _, name := range excluded {
					Expect(toolDescriptions).NotTo(HaveKey(name),
						"pool/frontend-only tool %q should have been excluded from MCP", name)
				}
			})

			It("still exposes agent-applicable ChatService tools", func() {
				Expect(toolDescriptions).To(HaveKey("api_v1_ChatService_SendMessage"))
				Expect(toolDescriptions).To(HaveKey("api_v1_ChatService_GetChatStatus"))
				Expect(toolDescriptions).To(HaveKey("api_v1_ChatService_CancelAgentPrompt"))
			})
		})

		When("requesting the MCP service catalog", func() {
			var catalogResp *httptest.ResponseRecorder
			var catalog []map[string]any

			BeforeEach(func() {
				_, descs, err := wikimcp.NewStreamableHTTPHandler(apiServer, "test-version", wikimcp.Options{})
				Expect(err).NotTo(HaveOccurred())
				catalogHandler := wikimcp.NewServiceCatalogHandler(descs)
				catalogReq := httptest.NewRequest(http.MethodGet, "/mcp/catalog", nil)
				catalogResp = httptest.NewRecorder()
				catalogHandler.ServeHTTP(catalogResp, catalogReq)
				Expect(json.Unmarshal(catalogResp.Body.Bytes(), &catalog)).To(Succeed())
			})

			It("returns HTTP 200 with JSON content type", func() {
				Expect(catalogResp.Code).To(Equal(http.StatusOK))
				Expect(catalogResp.Header().Get("Content-Type")).To(ContainSubstring("application/json"))
			})

			It("includes services that declare service_description", func() {
				names := make([]string, 0, len(catalog))
				for _, entry := range catalog {
					if s, ok := entry["Service"].(string); ok {
						names = append(names, s)
					}
				}
				Expect(names).To(ContainElement("api.v1.PageManagementService"))
				Expect(names).To(ContainElement("api.v1.SearchService"))
				Expect(names).To(ContainElement("api.v1.SurveyService"))
			})

			It("does not include services without service_description", func() {
				names := make([]string, 0, len(catalog))
				for _, entry := range catalog {
					if s, ok := entry["Service"].(string); ok {
						names = append(names, s)
					}
				}
				Expect(names).NotTo(ContainElement("api.v1.ChatService"))
				Expect(names).NotTo(ContainElement("api.v1.ScheduledTurnService"))
			})
		})
	})
})

func (noOpChatBufferManager) RequestPermission(_ context.Context, _, _, _, _ string, _ []chatbuffer.PermissionOption) string {
	return ""
}

func (noOpChatBufferManager) GetPendingPermissionsForPage(string) []*chatbuffer.PermissionRequestEvent {
	return nil
}
