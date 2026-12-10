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
})
