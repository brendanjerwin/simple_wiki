package agui

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	// DefaultMaxSSELineBytes is the maximum length of a single SSE line supported
	// by NewSSEScanner (1 MiB), preventing truncation on large STATE_SNAPSHOT or
	// TOOL_CALL_RESULT frames.
	DefaultMaxSSELineBytes = 1024 * 1024

	initialSSEBufBytes = 64 * 1024
	sseDataPrefix      = "data: "
	sseDoneSentinel    = "[DONE]"
	sseTypeKey         = "type"
)

// SSEWriter writes AG-UI events formatted as Server-Sent Events (data: <json>\n\n)
// and flushes after every event when the underlying writer implements http.Flusher.
type SSEWriter struct {
	w       io.Writer
	flusher http.Flusher
}

// WriteSSEHeaders configures standard Server-Sent Events response headers.
func WriteSSEHeaders(w http.ResponseWriter) {
	if w == nil {
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
}

// NewSSEWriter constructs an SSEWriter backed by w.
func NewSSEWriter(w io.Writer) (*SSEWriter, error) {
	if w == nil {
		return nil, errors.New("agui: SSE writer cannot be nil")
	}
	flusher, _ := w.(http.Flusher)
	return &SSEWriter{
		w:       w,
		flusher: flusher,
	}, nil
}

// WriteEvent JSON-encodes event and writes it as an SSE data frame, flushing if supported.
func (s *SSEWriter) WriteEvent(event any) error {
	if event == nil {
		return errors.New("agui: event cannot be nil")
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("agui: marshal SSE event: %w", err)
	}
	if _, err := fmt.Fprintf(s.w, "%s%s\n\n", sseDataPrefix, payload); err != nil {
		return fmt.Errorf("agui: write SSE event: %w", err)
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return nil
}

// NewSSEScanner constructs a *bufio.Scanner configured with a 1 MiB line buffer
// suitable for reading AG-UI SSE streams.
func NewSSEScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, initialSSEBufBytes), DefaultMaxSSELineBytes)
	return scanner
}

// ParseSSEDataLine parses a single SSE line.
// Non-data lines, empty payloads, and "[DONE]" return ok=false, err=nil.
// Valid AG-UI JSON objects with a non-empty "type" field return the parsed RawEvent and ok=true.
func ParseSSEDataLine(line string) (RawEvent, bool, error) {
	if !strings.HasPrefix(line, sseDataPrefix) {
		return RawEvent{}, false, nil
	}
	data := strings.TrimPrefix(line, sseDataPrefix)
	if data == "" || data == sseDoneSentinel {
		return RawEvent{}, false, nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(data), &fields); err != nil {
		return RawEvent{}, false, fmt.Errorf("agui: decode SSE JSON: %w", err)
	}

	evt := RawEvent{Fields: fields}
	evt.Type = evt.StringField(sseTypeKey)
	if evt.Type == "" {
		return RawEvent{}, false, nil
	}
	return evt, true, nil
}
