package agui_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/pkg/agui"
)

type failingWriter struct {
	err error
}

func (f failingWriter) Write(_ []byte) (int, error) {
	return 0, f.err
}

var _ = Describe("AG-UI SSE Codec", func() {
	Describe("WriteSSEHeaders", func() {
		var recorder *httptest.ResponseRecorder

		BeforeEach(func() {
			recorder = httptest.NewRecorder()
			agui.WriteSSEHeaders(recorder)
		})

		It("should set Content-Type to text/event-stream", func() {
			Expect(recorder.Header().Get("Content-Type")).To(Equal("text/event-stream"))
		})

		It("should set Cache-Control to no-cache", func() {
			Expect(recorder.Header().Get("Cache-Control")).To(Equal("no-cache"))
		})

		It("should set X-Accel-Buffering to no", func() {
			Expect(recorder.Header().Get("X-Accel-Buffering")).To(Equal("no"))
		})
	})

	Describe("NewSSEWriter", func() {
		When("given a nil writer", func() {
			var (
				writer *agui.SSEWriter
				err    error
			)

			BeforeEach(func() {
				writer, err = agui.NewSSEWriter(nil)
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should return a nil writer", func() {
				Expect(writer).To(BeNil())
			})
		})

		When("writing an event to an http.ResponseRecorder", func() {
			var (
				recorder *httptest.ResponseRecorder
				err      error
			)

			BeforeEach(func() {
				recorder = httptest.NewRecorder()
				writer, createErr := agui.NewSSEWriter(recorder)
				Expect(createErr).NotTo(HaveOccurred())
				err = writer.WriteEvent(agui.RunStartedEvent{
					Type:     agui.EventTypeRunStarted,
					ThreadID: "home",
					RunID:    "run-1",
				})
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should format the event as an SSE data frame", func() {
				body := recorder.Body.String()
				Expect(body).To(HavePrefix("data: "))
				Expect(body).To(HaveSuffix("\n\n"))
			})

			It("should flush the underlying http.Flusher", func() {
				Expect(recorder.Flushed).To(BeTrue())
			})

			It("should encode valid JSON with expected fields", func() {
				payload := strings.TrimSuffix(strings.TrimPrefix(recorder.Body.String(), "data: "), "\n\n")
				var decoded map[string]any
				Expect(json.Unmarshal([]byte(payload), &decoded)).To(Succeed())
				Expect(decoded["type"]).To(Equal(agui.EventTypeRunStarted))
				Expect(decoded["threadId"]).To(Equal("home"))
				Expect(decoded["runId"]).To(Equal("run-1"))
			})
		})

		When("writing a nil event", func() {
			var err error

			BeforeEach(func() {
				var buf bytes.Buffer
				writer, createErr := agui.NewSSEWriter(&buf)
				Expect(createErr).NotTo(HaveOccurred())
				err = writer.WriteEvent(nil)
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})
		})

		When("the underlying writer fails", func() {
			var err error

			BeforeEach(func() {
				writer, createErr := agui.NewSSEWriter(failingWriter{err: errors.New("broken pipe")})
				Expect(createErr).NotTo(HaveOccurred())
				err = writer.WriteEvent(agui.RunStartedEvent{Type: agui.EventTypeRunStarted})
			})

			It("should return the write error", func() {
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("broken pipe"))
			})
		})
	})

	Describe("ParseSSEDataLine", func() {
		When("the line is a comment or non-data line", func() {
			var (
				ok  bool
				err error
			)

			BeforeEach(func() {
				_, ok, err = agui.ParseSSEDataLine(": keep-alive")
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should report ok as false", func() {
				Expect(ok).To(BeFalse())
			})
		})

		When("the line is the [DONE] sentinel", func() {
			var (
				ok  bool
				err error
			)

			BeforeEach(func() {
				_, ok, err = agui.ParseSSEDataLine("data: [DONE]")
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should report ok as false", func() {
				Expect(ok).To(BeFalse())
			})
		})

		When("the line contains malformed JSON", func() {
			var (
				ok  bool
				err error
			)

			BeforeEach(func() {
				_, ok, err = agui.ParseSSEDataLine("data: {not-valid")
			})

			It("should return an error", func() {
				Expect(err).To(HaveOccurred())
			})

			It("should report ok as false", func() {
				Expect(ok).To(BeFalse())
			})
		})

		When("the line contains valid JSON without a type field", func() {
			var (
				ok  bool
				err error
			)

			BeforeEach(func() {
				_, ok, err = agui.ParseSSEDataLine(`data: {"foo":"bar"}`)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should report ok as false", func() {
				Expect(ok).To(BeFalse())
			})
		})

		When("the line contains a valid AG-UI event", func() {
			var (
				evt agui.RawEvent
				ok  bool
				err error
			)

			BeforeEach(func() {
				evt, ok, err = agui.ParseSSEDataLine(`data: {"type":"TOOL_CALL_RESULT","toolCallId":"tc-1","content":"ok","isError":true}`)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should report ok as true", func() {
				Expect(ok).To(BeTrue())
			})

			It("should extract the event type", func() {
				Expect(evt.Type).To(Equal(agui.EventTypeToolCallResult))
			})

			It("should extract string fields", func() {
				Expect(evt.StringField("toolCallId")).To(Equal("tc-1"))
				Expect(evt.StringField("content")).To(Equal("ok"))
			})

			It("should return default when string field is missing", func() {
				Expect(evt.StringFieldDefault("role", agui.RoleTool)).To(Equal(agui.RoleTool))
			})

			It("should extract boolean fields", func() {
				Expect(evt.BoolField("isError")).To(BeTrue())
				Expect(evt.BoolField("missing")).To(BeFalse())
			})
		})
	})

	Describe("NewSSEScanner", func() {
		When("reading a large SSE frame exceeding 64 KiB", func() {
			var (
				largePayload string
				scannedLine  string
				scanErr      error
			)

			BeforeEach(func() {
				largePayload = strings.Repeat("x", 128*1024)
				frame := `data: {"type":"TEXT_MESSAGE_CONTENT","delta":"` + largePayload + `"}` + "\n\n"
				scanner := agui.NewSSEScanner(strings.NewReader(frame))
				if scanner.Scan() {
					scannedLine = scanner.Text()
				}
				scanErr = scanner.Err()
			})

			It("should scan without error", func() {
				Expect(scanErr).NotTo(HaveOccurred())
			})

			It("should preserve the entire payload", func() {
				evt, ok, err := agui.ParseSSEDataLine(scannedLine)
				Expect(err).NotTo(HaveOccurred())
				Expect(ok).To(BeTrue())
				Expect(evt.StringField("delta")).To(Equal(largePayload))
			})
		})
	})

	Describe("WriteSSEHeaders with nil ResponseWriter", func() {
		It("should not panic", func() {
			Expect(func() {
				var nilWriter http.ResponseWriter
				agui.WriteSSEHeaders(nilWriter)
			}).NotTo(Panic())
		})
	})

	Describe("WriteComment", func() {
		When("writing a keepalive comment", func() {
			var (
				recorder *httptest.ResponseRecorder
				err      error
			)

			BeforeEach(func() {
				recorder = httptest.NewRecorder()
				writer, createErr := agui.NewSSEWriter(recorder)
				Expect(createErr).NotTo(HaveOccurred())
				err = writer.WriteComment("keepalive")
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should emit an SSE comment frame and flush", func() {
				Expect(recorder.Body.String()).To(Equal(": keepalive\n\n"))
				Expect(recorder.Flushed).To(BeTrue())
			})
		})
	})

	Describe("ParseSSEDataLine without space after data:", func() {
		When("the line uses bare data: prefix", func() {
			var (
				evt agui.RawEvent
				ok  bool
				err error
			)

			BeforeEach(func() {
				evt, ok, err = agui.ParseSSEDataLine(`data:{"type":"TOOL_CALL_START","toolCallId":"tc-9","timestamp":1700000000123}`)
			})

			It("should parse successfully", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(ok).To(BeTrue())
			})

			It("should extract type and int64 timestamp", func() {
				Expect(evt.Type).To(Equal(agui.EventTypeToolCallStart))
				Expect(evt.Int64Field("timestamp")).To(Equal(int64(1700000000123)))
				Expect(evt.Int64Field("missing")).To(Equal(int64(0)))
			})
		})
	})

	Describe("Multimodal Message JSON codec", func() {
		When("marshaling and unmarshaling a plain text message", func() {
			var (
				encoded []byte
				decoded agui.Message
				err     error
			)

			BeforeEach(func() {
				orig := agui.Message{
					ID:      "m-1",
					Role:    agui.RoleUser,
					Content: "hello",
					Name:    "Alice",
				}
				encoded, err = json.Marshal(orig)
				Expect(err).NotTo(HaveOccurred())
				err = json.Unmarshal(encoded, &decoded)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should encode content as a JSON string", func() {
				Expect(string(encoded)).To(ContainSubstring(`"content":"hello"`))
			})

			It("should preserve all fields and leave ContentParts empty", func() {
				Expect(decoded.ID).To(Equal("m-1"))
				Expect(decoded.Role).To(Equal(agui.RoleUser))
				Expect(decoded.Content).To(Equal("hello"))
				Expect(decoded.Name).To(Equal("Alice"))
				Expect(decoded.ContentParts).To(BeEmpty())
				Expect(decoded.BinaryParts()).To(BeEmpty())
			})
		})

		When("marshaling and unmarshaling a multimodal message with text and binary image parts", func() {
			var (
				encoded []byte
				decoded agui.Message
				err     error
			)

			BeforeEach(func() {
				orig := agui.Message{
					ID:   "m-2",
					Role: agui.RoleUser,
					Name: "Bob",
					ContentParts: []agui.ContentPart{
						{Type: agui.ContentPartTypeText, Text: "Look at this screenshot"},
						{Type: agui.ContentPartTypeBinary, MimeType: "image/png", Data: "iVBORw0KGgo=", Filename: "shot.png"},
					},
				}
				encoded, err = json.Marshal(orig)
				Expect(err).NotTo(HaveOccurred())
				err = json.Unmarshal(encoded, &decoded)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should populate Content from concatenated text parts", func() {
				Expect(decoded.Content).To(Equal("Look at this screenshot"))
			})

			It("should preserve all content parts and expose BinaryParts", func() {
				Expect(decoded.ContentParts).To(HaveLen(2))
				bins := decoded.BinaryParts()
				Expect(bins).To(HaveLen(1))
				Expect(bins[0].MimeType).To(Equal("image/png"))
				Expect(bins[0].Data).To(Equal("iVBORw0KGgo="))
			})
		})
	})

	Describe("Reasoning, MessagesSnapshot, and Custom event serialization", func() {
		When("encoding REASONING_MESSAGE_START, MESSAGES_SNAPSHOT, and CUSTOM events", func() {
			var (
				reasoningJSON string
				snapshotJSON  string
				customJSON    string
			)

			BeforeEach(func() {
				rBytes, err := json.Marshal(agui.ReasoningMessageStartEvent{
					Type:      agui.EventTypeReasoningMessageStart,
					MessageID: "r-1",
					Role:      agui.RoleReasoning,
					Timestamp: 1700000000000,
				})
				Expect(err).NotTo(HaveOccurred())
				reasoningJSON = string(rBytes)

				sBytes, err := json.Marshal(agui.MessagesSnapshotEvent{
					Type: agui.EventTypeMessagesSnapshot,
					Messages: []agui.SnapshotMessage{
						{
							ID:        "a-1",
							Role:      agui.RoleAssistant,
							Content:   "Done",
							Reasoning: "Thought carefully",
							ToolCalls: []agui.SnapshotToolCall{
								{
									ID:   "tc-1",
									Type: "function",
									Function: agui.SnapshotToolCallFunction{
										Name:      "ReadPage",
										Arguments: `{"page":"home"}`,
									},
									Status:      "completed",
									StartedAtMs: 1700000000000,
								},
							},
						},
					},
				})
				Expect(err).NotTo(HaveOccurred())
				snapshotJSON = string(sBytes)

				cBytes, err := json.Marshal(agui.CustomEvent{
					Type:  agui.EventTypeCustom,
					Name:  "chat_cleared",
					Value: map[string]any{"page": "home"},
				})
				Expect(err).NotTo(HaveOccurred())
				customJSON = string(cBytes)
			})

			It("should serialize reasoning start with role reasoning", func() {
				Expect(reasoningJSON).To(ContainSubstring(`"type":"REASONING_MESSAGE_START"`))
				Expect(reasoningJSON).To(ContainSubstring(`"role":"reasoning"`))
			})

			It("should serialize MESSAGES_SNAPSHOT with reasoning and toolCalls", func() {
				Expect(snapshotJSON).To(ContainSubstring(`"type":"MESSAGES_SNAPSHOT"`))
				Expect(snapshotJSON).To(ContainSubstring(`"reasoning":"Thought carefully"`))
				Expect(snapshotJSON).To(ContainSubstring(`"name":"ReadPage"`))
			})

			It("should serialize CUSTOM event with name and value", func() {
				Expect(customJSON).To(ContainSubstring(`"type":"CUSTOM"`))
				Expect(customJSON).To(ContainSubstring(`"name":"chat_cleared"`))
			})
		})
	})
})
