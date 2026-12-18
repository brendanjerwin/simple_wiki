//revive:disable:dot-imports
package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"

	acp "github.com/coder/acp-go-sdk"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func helperTextContent(text string) acp.ToolCallContent {
	return acp.ToolCallContent{
		Content: &acp.ToolCallContentContent{
			Content: acp.ContentBlock{
				Text: &acp.ContentBlockText{Text: text, Type: "text"},
			},
		},
	}
}

var _ = Describe("sanitizeUnitName", func() {
	When("given a simple identifier", func() {
		var result string

		BeforeEach(func() {
			result = sanitizeUnitName("my_page")
		})

		It("should replace underscores with hyphens", func() {
			Expect(result).To(Equal("my-page"))
		})
	})

	When("given an identifier with multiple special characters", func() {
		var result string

		BeforeEach(func() {
			result = sanitizeUnitName("page/with spaces!and@symbols")
		})

		It("should replace all non-alphanumeric sequences with a single hyphen", func() {
			Expect(result).To(Equal("page-with-spaces-and-symbols"))
		})
	})

	When("given a pure alphanumeric identifier", func() {
		var result string

		BeforeEach(func() {
			result = sanitizeUnitName("simplepage123")
		})

		It("should return it unchanged", func() {
			Expect(result).To(Equal("simplepage123"))
		})
	})
})

var _ = Describe("isPiAcpNotification", func() {
	It("should return true when _meta.piAcp.notify is populated", func() {
		meta := acp.Meta{"piAcp": json.RawMessage(`{"notify":{"message":"A2A adaptor initialized"}}`)}
		Expect(isPiAcpNotification(meta)).To(BeTrue())
	})

	It("should return false when meta is empty, malformed, or notify is null/absent", func() {
		Expect(isPiAcpNotification(nil)).To(BeFalse())
		Expect(isPiAcpNotification(acp.Meta{})).To(BeFalse())
		Expect(isPiAcpNotification(acp.Meta{"other": json.RawMessage(`{}`)})).To(BeFalse())
		Expect(isPiAcpNotification(acp.Meta{"piAcp": json.RawMessage(`not-json`)})).To(BeFalse())
		Expect(isPiAcpNotification(acp.Meta{"piAcp": json.RawMessage(`{"notify":null}`)})).To(BeFalse())
		Expect(isPiAcpNotification(acp.Meta{"piAcp": json.RawMessage(`{}`)})).To(BeFalse())
	})
})

var _ = Describe("prefixWriter", func() {
	When("writing a complete line", func() {
		var buf bytes.Buffer

		BeforeEach(func() {
			tmpFile, err := os.CreateTemp("", "prefix-test")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { _ = os.Remove(tmpFile.Name()) })

			pw := newPrefixWriter(tmpFile, "my-page")
			_, err = pw.Write([]byte("hello world\n"))
			Expect(err).NotTo(HaveOccurred())

			content, err := os.ReadFile(tmpFile.Name())
			Expect(err).NotTo(HaveOccurred())
			buf.Write(content)
		})

		It("should prefix the line with the page name", func() {
			Expect(buf.String()).To(Equal("[my-page] hello world\n"))
		})
	})

	When("writing multiple lines at once", func() {
		var buf bytes.Buffer

		BeforeEach(func() {
			tmpFile, err := os.CreateTemp("", "prefix-test")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { _ = os.Remove(tmpFile.Name()) })

			pw := newPrefixWriter(tmpFile, "pg")
			_, err = pw.Write([]byte("line1\nline2\n"))
			Expect(err).NotTo(HaveOccurred())

			content, err := os.ReadFile(tmpFile.Name())
			Expect(err).NotTo(HaveOccurred())
			buf.Write(content)
		})

		It("should prefix each line", func() {
			Expect(buf.String()).To(Equal("[pg] line1\n[pg] line2\n"))
		})
	})

	When("writing to a closed file", func() {
		var writeErr error

		BeforeEach(func() {
			tmpFile, err := os.CreateTemp("", "prefix-closed")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { _ = os.Remove(tmpFile.Name()) })
			Expect(tmpFile.Close()).To(Succeed())

			pw := newPrefixWriter(tmpFile, "pg")
			_, writeErr = pw.Write([]byte("boom\n"))
		})

		It("should return the underlying write error", func() {
			Expect(writeErr).To(HaveOccurred())
		})
	})
})

var _ = Describe("truncate", func() {
	It("should preserve strings at or below the limit and add ellipsis above", func() {
		Expect(truncate("hello", 10)).To(Equal("hello"))
		Expect(truncate("12345", 5)).To(Equal("12345"))
		Expect(truncate("hello world", 5)).To(Equal("hello..."))
		Expect(truncate("", 10)).To(BeEmpty())
		Expect(truncate("hello", 0)).To(Equal("..."))
	})
})

var _ = Describe("permission response builders", func() {
	It("should construct a Cancelled outcome", func() {
		resp := permissionCancelledResponse()
		Expect(resp.Outcome.Cancelled).NotTo(BeNil())
		Expect(resp.Outcome.Selected).To(BeNil())
	})

	It("should construct a Selected outcome with the option ID", func() {
		resp := permissionSelectedResponse("opt-42")
		Expect(resp.Outcome.Selected).NotTo(BeNil())
		Expect(resp.Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("opt-42")))
		Expect(resp.Outcome.Cancelled).To(BeNil())
	})
})

var _ = Describe("isAgentErrorStop", func() {
	Describe("known success stop reasons", func() {
		It("should return false for standard non-error stop reasons", func() {
			Expect(isAgentErrorStop(acp.StopReasonEndTurn)).To(BeFalse())
			Expect(isAgentErrorStop(acp.StopReasonMaxTokens)).To(BeFalse())
			Expect(isAgentErrorStop(acp.StopReasonMaxTurnRequests)).To(BeFalse())
			Expect(isAgentErrorStop(acp.StopReasonRefusal)).To(BeFalse())
			Expect(isAgentErrorStop(acp.StopReasonCancelled)).To(BeFalse())
			Expect(isAgentErrorStop("")).To(BeFalse())
		})
	})

	Describe("error stop reasons", func() {
		It("should return true for error and unknown stop reasons", func() {
			Expect(isAgentErrorStop("error")).To(BeTrue())
			Expect(isAgentErrorStop("unknown_future_reason")).To(BeTrue())
		})
	})
})

var _ = Describe("toolCallDetail", func() {
	It("should return empty string when all inputs are empty", func() {
		Expect(toolCallDetail(nil, nil, nil, nil)).To(BeEmpty())
	})

	It("should prioritize locations with optional line numbers", func() {
		Expect(toolCallDetail([]acp.ToolCallLocation{{Path: "a.go"}}, map[string]any{"command": "ignored"}, nil, nil)).To(Equal("a.go"))
		line := int64(42)
		Expect(toolCallDetail([]acp.ToolCallLocation{{Path: "cmd/wiki-cli/pool.go", Line: &line}}, nil, nil, nil)).To(Equal("cmd/wiki-cli/pool.go:42"))
	})

	It("should summarize pi-acp MCP envelopes and well-known input keys", func() {
		Expect(toolCallDetail(nil, map[string]any{"command": "journalctl --since today"}, nil, nil)).To(Equal("journalctl --since today"))
		Expect(toolCallDetail(nil, map[string]any{"tool": "api_v1_PageManagementService_ReadPage", "args": `{"page": "home"}`}, nil, nil)).To(Equal(`api_v1_PageManagementService_ReadPage {"page": "home"}`))
		Expect(toolCallDetail(nil, map[string]any{"tool": "api_v1_SearchService_SearchContent"}, nil, nil)).To(Equal("api_v1_SearchService_SearchContent"))
		Expect(toolCallDetail(nil, map[string]any{"search": "ReadPage"}, nil, nil)).To(Equal("search ReadPage"))
		Expect(toolCallDetail(nil, map[string]any{"query": "line one\nline two"}, nil, nil)).To(Equal("line one line two"))
		Expect(toolCallDetail(nil, map[string]any{"limit": float64(5)}, nil, nil)).To(Equal(`{"limit":5}`))
		Expect(toolCallDetail(nil, map[string]any{}, nil, nil)).To(BeEmpty())
		Expect(toolCallDetail(nil, "scalar-input", nil, nil)).To(Equal(`"scalar-input"`))
	})

	It("should fall back to text/diff content and compact raw output", func() {
		Expect(toolCallDetail(nil, nil, []acp.ToolCallContent{helperTextContent("found 3 results")}, nil)).To(Equal("found 3 results"))
		Expect(toolCallDetail(nil, nil, []acp.ToolCallContent{{Diff: &acp.ToolCallContentDiff{Path: "edited.md"}}}, nil)).To(Equal("edited.md"))
		Expect(toolCallDetail(nil, nil, nil, map[string]any{"matches": float64(2)})).To(Equal(`{"matches":2}`))
	})

	It("should cap long detail strings", func() {
		long := strings.Repeat("x", 500)
		result := toolCallDetail(nil, map[string]any{"command": long}, nil, nil)
		Expect(len(result)).To(BeNumerically("<=", toolDetailMaxLen+len("...")))
	})

	It("should ignore unmarshalable inputs cleanly", func() {
		Expect(toolCallDetail(nil, func() {}, nil, func() {})).To(BeEmpty())
	})
})

var _ = Describe("tool payload serialization helpers", func() {
	Describe("marshalBoundedToolPayload", func() {
		It("should handle nil, zero maxBytes, strings, json.RawMessage, containers, and truncation", func() {
			Expect(marshalBoundedToolPayload(nil, 100)).To(BeEmpty())
			Expect(marshalBoundedToolPayload("hello", 0)).To(BeEmpty())
			Expect(marshalBoundedToolPayload("  trimmed value  ", 100)).To(Equal("trimmed value"))
			Expect(marshalBoundedToolPayload(json.RawMessage(` {"a":1} `), 100)).To(Equal(`{"a":1}`))
			Expect(marshalBoundedToolPayload(map[string]any{}, 100)).To(BeEmpty())
			Expect(marshalBoundedToolPayload([]string{}, 100)).To(BeEmpty())
			Expect(marshalBoundedToolPayload(func() {}, 100)).To(BeEmpty())
			Expect(marshalBoundedToolPayload(map[string]any{"key": "abcdefghij"}, 10)).To(HaveSuffix("..."))
		})
	})

	Describe("extractToolResultText", func() {
		It("should prefer rawOutput and fall back to text blocks", func() {
			Expect(extractToolResultText(nil, map[string]any{"ok": true}, 100)).To(Equal(`{"ok":true}`))
			blocks := []acp.ToolCallContent{
				helperTextContent("line one"),
				helperTextContent("line two"),
			}
			Expect(extractToolResultText(blocks, nil, 100)).To(Equal("line one\nline two"))
			Expect(extractToolResultText(nil, nil, 100)).To(BeEmpty())
		})
	})
})
