package agui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/brendanjerwin/simple_wiki/pkg/agui"
)

const (
	routeRunPath           = "/api/agui/run"
	routeThreadsPrefix     = "/api/agui/threads/"
	suffixEvents           = "/events"
	suffixCancel           = "/cancel"
	suffixStatus           = "/status"
	defaultKeepaliveEvery  = 25 * time.Second
	headerContentTypeJSON  = "application/json"
	headerAllow            = "Allow"
	errMsgMethodNotAllowed = "method not allowed"
)

// RoomEndpoints exposes simple_wiki's AG-UI 1.0 HTTP+SSE endpoints:
//   - POST /api/agui/run (streaming SSE for external clients, 202 JSON for multiplayer browsers)
//   - GET  /api/agui/threads/{page}/events (persistent multiplayer SSE + snapshot replay)
//   - POST /api/agui/threads/{page}/cancel
//   - DELETE /api/agui/threads/{page}
//   - GET  /api/agui/threads/{page}/status
//
// When a page's bound/default agent has no direct AG-UI endpoint configured,
// POST /api/agui/run transparently delegates to legacyFallback (if provided).
type RoomEndpoints struct {
	hub            *RoomHub
	legacyFallback http.Handler
	keepaliveEvery time.Duration
}

// NewRoomEndpoints constructs RoomEndpoints backed by hub and an optional
// legacy POST /api/agui/run fallback handler.
func NewRoomEndpoints(hub *RoomHub, legacyFallback http.Handler) (*RoomEndpoints, error) {
	if hub == nil {
		return nil, errors.New("agui http: room hub cannot be nil")
	}
	return &RoomEndpoints{
		hub:            hub,
		legacyFallback: legacyFallback,
		keepaliveEvery: defaultKeepaliveEvery,
	}, nil
}

// ServeHTTP dispatches /api/agui/run and /api/agui/threads/{page}/... requests.
func (e *RoomEndpoints) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == routeRunPath {
		e.serveRun(w, r)
		return
	}
	if strings.HasPrefix(path, routeThreadsPrefix) {
		e.serveThreadRoute(w, r)
		return
	}
	http.NotFound(w, r)
}

func (e *RoomEndpoints) serveRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		rejectMethod(w, http.MethodPost)
		return
	}

	rawBody, input, ok := readAndDecodeRunInput(w, r)
	if !ok {
		return
	}

	if !e.hub.CanRouteThread(input.ThreadID, input.Resume) {
		if e.legacyFallback != nil {
			cloned := r.Clone(r.Context())
			cloned.Body = io.NopCloser(bytes.NewReader(rawBody))
			cloned.ContentLength = int64(len(rawBody))
			e.legacyFallback.ServeHTTP(w, cloned)
			return
		}
		http.Error(w, "no AG-UI agent configured for thread", http.StatusServiceUnavailable)
		return
	}

	senderName := identityNameFromContext(r.Context())
	if wantsJSONResponse(r.Header.Get("Accept")) {
		e.serveAsyncRun(w, r, input, senderName)
		return
	}
	e.serveStreamingRun(w, r, input, senderName)
}

func (e *RoomEndpoints) serveAsyncRun(
	w http.ResponseWriter,
	r *http.Request,
	input agui.RunAgentInput,
	senderName string,
) {
	res, err := e.hub.StartAsyncRun(r.Context(), input, senderName)
	if err != nil {
		writeRunLaunchError(w, err)
		return
	}
	statusCode := http.StatusAccepted
	if res.AlreadyResolved {
		statusCode = http.StatusOK
	}
	writeJSONResponse(w, statusCode, res)
}

func (e *RoomEndpoints) serveStreamingRun(
	w http.ResponseWriter,
	r *http.Request,
	input agui.RunAgentInput,
	senderName string,
) {
	res, streamCh, unsub, err := e.hub.StartStreamingRun(r.Context(), input, senderName)
	if err != nil {
		writeRunLaunchError(w, err)
		return
	}
	if unsub != nil {
		defer unsub()
	}

	agui.WriteSSEHeaders(w)
	sse, err := agui.NewSSEWriter(w)
	if err != nil {
		return
	}

	if res.AlreadyResolved || streamCh == nil {
		if writeErr := sse.WriteEvent(agui.RunStartedEvent{
			Type:     agui.EventTypeRunStarted,
			ThreadID: res.ThreadID,
			RunID:    res.RunID,
		}); writeErr != nil {
			return
		}
		if writeErr := sse.WriteEvent(agui.RunFinishedEvent{
			Type:     agui.EventTypeRunFinished,
			ThreadID: res.ThreadID,
			RunID:    res.RunID,
			Status:   agui.RunStatusSuccess,
		}); writeErr != nil {
			return
		}
		return
	}

	e.drainSSEStream(r, sse, streamCh)
}

func (e *RoomEndpoints) serveThreadRoute(w http.ResponseWriter, r *http.Request) {
	escapedPath := r.URL.EscapedPath()
	if !strings.HasPrefix(escapedPath, routeThreadsPrefix) {
		escapedPath = r.URL.Path
	}
	rest := strings.TrimPrefix(escapedPath, routeThreadsPrefix)

	switch {
	case strings.HasSuffix(rest, suffixEvents):
		page, ok := decodeThreadPage(w, strings.TrimSuffix(rest, suffixEvents))
		if !ok {
			return
		}
		e.serveThreadEvents(w, r, page)

	case strings.HasSuffix(rest, suffixCancel):
		page, ok := decodeThreadPage(w, strings.TrimSuffix(rest, suffixCancel))
		if !ok {
			return
		}
		e.serveThreadCancel(w, r, page)

	case strings.HasSuffix(rest, suffixStatus):
		page, ok := decodeThreadPage(w, strings.TrimSuffix(rest, suffixStatus))
		if !ok {
			return
		}
		e.serveThreadStatus(w, r, page)

	default:
		page, ok := decodeThreadPage(w, strings.TrimSuffix(rest, "/"))
		if !ok {
			return
		}
		e.serveThreadDelete(w, r, page)
	}
}

func (e *RoomEndpoints) serveThreadEvents(w http.ResponseWriter, r *http.Request, page string) {
	if r.Method != http.MethodGet {
		rejectMethod(w, http.MethodGet)
		return
	}

	snapshot, live, unsub := e.hub.Subscribe(page)
	defer unsub()

	agui.WriteSSEHeaders(w)
	sse, err := agui.NewSSEWriter(w)
	if err != nil {
		return
	}
	for _, evt := range snapshot {
		if writeErr := sse.WriteEvent(evt); writeErr != nil {
			return
		}
	}
	e.drainSSEStream(r, sse, live)
}

func (e *RoomEndpoints) serveThreadCancel(w http.ResponseWriter, r *http.Request, page string) {
	if r.Method != http.MethodPost {
		rejectMethod(w, http.MethodPost)
		return
	}
	cancelled := e.hub.CancelThread(page)
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"threadId":  page,
		"cancelled": cancelled,
	})
}

func (e *RoomEndpoints) serveThreadDelete(w http.ResponseWriter, r *http.Request, page string) {
	if r.Method != http.MethodDelete {
		rejectMethod(w, http.MethodDelete)
		return
	}
	e.hub.ClearThread(page)
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"threadId": page,
		"cleared":  true,
	})
}

func (e *RoomEndpoints) serveThreadStatus(w http.ResponseWriter, r *http.Request, page string) {
	if r.Method != http.MethodGet {
		rejectMethod(w, http.MethodGet)
		return
	}
	var status RoomStatus
	if r.URL.Query().Get("probe") == "1" {
		status = e.hub.ProbeThreadStatus(r.Context(), page)
	} else {
		status = e.hub.ThreadStatus(page)
	}
	writeJSONResponse(w, http.StatusOK, status)
}

func (e *RoomEndpoints) drainSSEStream(r *http.Request, sse *agui.SSEWriter, ch <-chan any) {
	var ticker *time.Ticker
	var tickCh <-chan time.Time
	if e.keepaliveEvery > 0 {
		ticker = time.NewTicker(e.keepaliveEvery)
		defer ticker.Stop()
		tickCh = ticker.C
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			if err := sse.WriteEvent(evt); err != nil {
				return
			}
		case <-tickCh:
			if err := sse.WriteComment("keepalive"); err != nil {
				return
			}
		}
	}
}

func readAndDecodeRunInput(w http.ResponseWriter, r *http.Request) ([]byte, agui.RunAgentInput, bool) {
	limited := http.MaxBytesReader(w, r.Body, maxRunInputBytes)
	rawBody, err := io.ReadAll(limited)
	if err != nil {
		http.Error(w, "failed to read AG-UI RunAgentInput body", http.StatusBadRequest)
		return nil, agui.RunAgentInput{}, false
	}
	var input agui.RunAgentInput
	if err := json.Unmarshal(rawBody, &input); err != nil {
		http.Error(w, "invalid AG-UI RunAgentInput JSON", http.StatusBadRequest)
		return nil, agui.RunAgentInput{}, false
	}
	if strings.TrimSpace(input.ThreadID) == "" {
		http.Error(w, "threadId is required", http.StatusBadRequest)
		return nil, agui.RunAgentInput{}, false
	}
	return rawBody, input, true
}

func wantsJSONResponse(acceptHeader string) bool {
	lower := strings.ToLower(acceptHeader)
	return strings.Contains(lower, headerContentTypeJSON) && !strings.Contains(lower, "text/event-stream")
}

func writeRunLaunchError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNoDirectAgent) {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	http.Error(w, err.Error(), http.StatusBadRequest)
}

func decodeThreadPage(w http.ResponseWriter, raw string) (string, bool) {
	unescaped, err := url.PathUnescape(raw)
	if err != nil || strings.TrimSpace(unescaped) == "" {
		http.Error(w, "thread page identifier is required", http.StatusBadRequest)
		return "", false
	}
	return unescaped, true
}

func rejectMethod(w http.ResponseWriter, allowed string) {
	w.Header().Set(headerAllow, allowed)
	http.Error(w, errMsgMethodNotAllowed, http.StatusMethodNotAllowed)
}

func writeJSONResponse(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", headerContentTypeJSON)
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Warn("agui http: failed encoding JSON response", "error", err)
	}
}
