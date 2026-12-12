package semantic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/brendanjerwin/simple_wiki/internal/observability"
	"github.com/cenkalti/backoff/v7"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
)

const (
	omniRouteDensePath       = "/v1/embeddings"
	omniRouteMultiVectorPath = "/v1/multimodal-embeddings"
	semanticTracerName       = "simple_wiki/semantic"
	omniRouteHTTPErrorFormat = "%w: omniroute HTTP %d (%s)"

	defaultQueryTimeout               = 2 * time.Second
	defaultIndexTimeout               = 30 * time.Second
	defaultIndexMaxBackoff            = 15 * time.Second
	defaultBackoffInitialInterval     = 200 * time.Millisecond
	defaultBackoffRandomizationFactor = 0.5
	defaultPerCallIndexTimeout        = 10 * time.Second
	maxIndexAttempts                  = 4
	maxErrorBodyBytes                 = 8192
	maxErrorSummaryChars              = 200
)

// OmniRouteEmbedder sends all embedding requests exclusively to OmniRoute using a
// configured model alias (e.g., wiki-embed). It never calls upstream providers directly.
type OmniRouteEmbedder struct {
	baseURL         string
	apiKey          string
	modelAlias      string
	mode            EmbeddingMode
	queryTimeout    time.Duration
	indexTimeout    time.Duration
	indexMaxBackoff time.Duration
	httpClient      *http.Client
}

// NewOmniRouteEmbedder constructs an OmniRouteEmbedder with validated explicit parameters.
func NewOmniRouteEmbedder(
	baseURL string,
	apiKey string,
	modelAlias string,
	mode EmbeddingMode,
	queryTimeout time.Duration,
	indexTimeout time.Duration,
	indexMaxBackoff time.Duration,
	httpClient *http.Client,
) (*OmniRouteEmbedder, error) {
	trimmedURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmedURL == "" {
		return nil, fmt.Errorf("%w: omniroute base URL is required", ErrInvalidInput)
	}
	trimmedModel := strings.TrimSpace(modelAlias)
	if trimmedModel == "" {
		return nil, fmt.Errorf("%w: omniroute model alias is required", ErrInvalidInput)
	}
	if mode != EmbeddingModeMultiVector && mode != EmbeddingModeDense {
		return nil, fmt.Errorf("%w: unsupported embedding mode %q", ErrInvalidInput, mode)
	}
	if queryTimeout <= 0 {
		queryTimeout = defaultQueryTimeout
	}
	if indexTimeout <= 0 {
		indexTimeout = defaultIndexTimeout
	}
	if indexMaxBackoff <= 0 {
		indexMaxBackoff = defaultIndexMaxBackoff
	}
	if httpClient == nil {
		httpClient = &http.Client{}
	}

	return &OmniRouteEmbedder{
		baseURL:         trimmedURL,
		apiKey:          apiKey,
		modelAlias:      trimmedModel,
		mode:            mode,
		queryTimeout:    queryTimeout,
		indexTimeout:    indexTimeout,
		indexMaxBackoff: indexMaxBackoff,
		httpClient:      httpClient,
	}, nil
}

// Mode returns the configured embedding mode (multivector or dense).
func (e *OmniRouteEmbedder) Mode() EmbeddingMode {
	return e.mode
}

// ModelAlias returns the configured OmniRoute model alias.
func (e *OmniRouteEmbedder) ModelAlias() string {
	return e.modelAlias
}

// Embed requests embeddings for texts from OmniRoute with inputType ("document" or "query").
// Query calls fail fast within queryTimeout; indexing calls retry transient errors using
// exponential backoff with jitter within indexTimeout.
func (e *OmniRouteEmbedder) Embed(ctx context.Context, inputType InputType, texts []string) ([]Embedding, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if inputType != InputTypeDocument && inputType != InputTypeQuery {
		return nil, fmt.Errorf("%w: invalid input_type %q", ErrInvalidInput, inputType)
	}

	tracer := observability.Tracer(semanticTracerName)
	ctx, span := tracer.Start(ctx, "semantic.embed")
	defer span.End()

	span.SetAttributes(
		attribute.String("semantic.model_alias", e.modelAlias),
		attribute.String("semantic.mode", string(e.mode)),
		attribute.String("semantic.input_type", string(inputType)),
		attribute.Int("semantic.batch_size", len(texts)),
	)

	var (
		out []Embedding
		err error
	)
	if inputType == InputTypeQuery {
		callCtx, cancel := context.WithTimeout(ctx, e.queryTimeout)
		defer cancel()
		out, err = e.embedOnce(callCtx, inputType, texts)
	} else {
		out, err = e.embedWithRetry(ctx, inputType, texts)
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	return out, nil
}

func (e *OmniRouteEmbedder) embedWithRetry(ctx context.Context, inputType InputType, texts []string) ([]Embedding, error) {
	overallCtx, cancelOverall := context.WithTimeout(ctx, e.indexTimeout)
	defer cancelOverall()

	expBackoff := backoff.NewExponentialBackOff()
	expBackoff.InitialInterval = defaultBackoffInitialInterval
	expBackoff.MaxInterval = e.indexMaxBackoff
	expBackoff.RandomizationFactor = defaultBackoffRandomizationFactor

	var lastErr error
	for attempt := range maxIndexAttempts {
		if overallCtx.Err() != nil {
			return nil, fmt.Errorf("%w: %w", ErrDeadlineExceeded, overallCtx.Err())
		}

		perCallTimeout := min(e.indexTimeout/2, defaultPerCallIndexTimeout)
		if perCallTimeout <= 0 {
			perCallTimeout = e.indexTimeout
		}
		callCtx, cancelCall := context.WithTimeout(overallCtx, perCallTimeout)
		embeddings, err := e.embedOnce(callCtx, inputType, texts)
		cancelCall()
		if err == nil {
			return embeddings, nil
		}
		lastErr = err
		if !isRetryableEmbedError(err) || attempt == maxIndexAttempts-1 {
			break
		}

		waitDur := retryDelayForError(err, expBackoff.NextBackOff())
		timer := time.NewTimer(waitDur)
		select {
		case <-overallCtx.Done():
			timer.Stop()
			return nil, fmt.Errorf("%w: %w", ErrDeadlineExceeded, overallCtx.Err())
		case <-timer.C:
		}
	}

	return nil, lastErr
}

type retryAfterError struct {
	retryAfter time.Duration
	err        error
}

func (r *retryAfterError) Error() string { return r.err.Error() }
func (r *retryAfterError) Unwrap() error { return r.err }

type nonRetryableEmbedError struct {
	err error
}

func (n *nonRetryableEmbedError) Error() string { return n.err.Error() }
func (n *nonRetryableEmbedError) Unwrap() error { return n.err }

func isRetryableEmbedError(err error) bool {
	var nonRetryable *nonRetryableEmbedError
	if errors.As(err, &nonRetryable) {
		return false
	}
	return errors.Is(err, ErrUpstreamUnavailable) || errors.Is(err, ErrRateLimited) || errors.Is(err, ErrDeadlineExceeded)
}

func retryDelayForError(err error, fallback time.Duration) time.Duration {
	var ra *retryAfterError
	if errors.As(err, &ra) && ra.retryAfter > 0 {
		return ra.retryAfter
	}
	if fallback <= 0 {
		return defaultBackoffInitialInterval
	}
	return fallback
}

type omniRouteMultiRequest struct {
	Model     string   `json:"model"`
	Input     []string `json:"input"`
	InputType string   `json:"input_type"`
}

type omniRouteDenseRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type omniRouteErrorDetail struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    any    `json:"code"`
}

type omniRouteErrorEnvelope struct {
	Error  omniRouteErrorDetail `json:"error"`
	Detail string               `json:"detail"`
}

type omniRouteResponseItem struct {
	Index      int             `json:"index"`
	Embedding  json.RawMessage `json:"embedding"`
	Embeddings json.RawMessage `json:"embeddings"`
}

type omniRouteResponse struct {
	Data []omniRouteResponseItem `json:"data"`
}

func (e *OmniRouteEmbedder) embedOnce(ctx context.Context, inputType InputType, texts []string) ([]Embedding, error) {
	endpoint := e.baseURL + omniRouteMultiVectorPath
	var payloadBytes []byte
	var marshalErr error

	if e.mode == EmbeddingModeDense {
		endpoint = e.baseURL + omniRouteDensePath
		payloadBytes, marshalErr = json.Marshal(omniRouteDenseRequest{
			Model: e.modelAlias,
			Input: texts,
		})
	} else {
		payloadBytes, marshalErr = json.Marshal(omniRouteMultiRequest{
			Model:     e.modelAlias,
			Input:     texts,
			InputType: string(inputType),
		})
	}
	if marshalErr != nil {
		return nil, fmt.Errorf("marshal omniroute request: %w", marshalErr)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, fmt.Errorf("create omniroute request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if e.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.apiKey)
	}
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))

	resp, err := e.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: omniroute request timed out: %w", ErrDeadlineExceeded, err)
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return nil, fmt.Errorf("omniroute request cancelled: %w", err)
		}
		return nil, fmt.Errorf("%w: omniroute transport error: %w", ErrUpstreamUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, classifyOmniRouteHTTPError(resp)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%w: read omniroute response: %w", ErrUpstreamUnavailable, err)
	}

	return e.decodeEmbeddingsResponse(body, len(texts))
}

func classifyOmniRouteHTTPError(resp *http.Response) error {
	bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	errSummary := extractOmniRouteErrorSummary(bodyBytes, readErr)

	switch {
	case resp.StatusCode == http.StatusTooManyRequests || strings.Contains(strings.ToLower(errSummary), "rate_limit"):
		baseErr := fmt.Errorf(omniRouteHTTPErrorFormat, ErrRateLimited, resp.StatusCode, errSummary)
		if ra := parseRetryAfterHeader(resp.Header.Get("Retry-After")); ra > 0 {
			return &retryAfterError{retryAfter: ra, err: baseErr}
		}
		return baseErr
	case resp.StatusCode >= http.StatusInternalServerError:
		return fmt.Errorf(omniRouteHTTPErrorFormat, ErrUpstreamUnavailable, resp.StatusCode, errSummary)
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity:
		return fmt.Errorf(omniRouteHTTPErrorFormat, ErrInvalidInput, resp.StatusCode, errSummary)
	case resp.StatusCode >= http.StatusBadRequest && resp.StatusCode < http.StatusInternalServerError:
		return &nonRetryableEmbedError{
			err: fmt.Errorf(omniRouteHTTPErrorFormat, ErrUpstreamUnavailable, resp.StatusCode, errSummary),
		}
	default:
		return fmt.Errorf(omniRouteHTTPErrorFormat, ErrUpstreamUnavailable, resp.StatusCode, errSummary)
	}
}

func extractOmniRouteErrorSummary(bodyBytes []byte, readErr error) string {
	if readErr != nil {
		return "unreadable error body"
	}
	var env omniRouteErrorEnvelope
	if unmarshalErr := json.Unmarshal(bodyBytes, &env); unmarshalErr == nil {
		if env.Error.Message != "" {
			if env.Error.Type != "" {
				return fmt.Sprintf("%s: %s", env.Error.Type, env.Error.Message)
			}
			return env.Error.Message
		}
		if env.Detail != "" {
			return env.Detail
		}
	}
	trimmed := strings.TrimSpace(string(bodyBytes))
	if trimmed == "" {
		return "empty error body"
	}
	if len(trimmed) > maxErrorSummaryChars {
		return trimmed[:maxErrorSummaryChars]
	}
	return trimmed
}

func parseRetryAfterHeader(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return 0
}

func (e *OmniRouteEmbedder) decodeEmbeddingsResponse(body []byte, expectedCount int) ([]Embedding, error) {
	var parsed omniRouteResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("%w: decode omniroute response JSON: %w", ErrUpstreamUnavailable, err)
	}
	if len(parsed.Data) != expectedCount {
		return nil, fmt.Errorf("%w: omniroute returned %d embeddings, expected %d", ErrUpstreamUnavailable, len(parsed.Data), expectedCount)
	}

	items := make([]omniRouteResponseItem, len(parsed.Data))
	copy(items, parsed.Data)
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].Index < items[j].Index
	})

	embeddings := make([]Embedding, len(items))
	for i, item := range items {
		rawVec := item.Embedding
		if len(rawVec) == 0 || string(rawVec) == "null" {
			rawVec = item.Embeddings
		}
		if len(rawVec) == 0 || string(rawVec) == "null" {
			return nil, fmt.Errorf("%w: omniroute item %d missing embedding payload", ErrUpstreamUnavailable, i)
		}

		emb, err := decodeSingleEmbedding(e.mode, rawVec)
		if err != nil {
			return nil, fmt.Errorf("%w: omniroute item %d: %w", ErrUpstreamUnavailable, i, err)
		}
		if err := emb.Validate(); err != nil {
			return nil, fmt.Errorf("%w: omniroute item %d invalid: %w", ErrUpstreamUnavailable, i, err)
		}
		embeddings[i] = emb
	}

	return embeddings, nil
}

func decodeSingleEmbedding(mode EmbeddingMode, raw json.RawMessage) (Embedding, error) {
	if mode == EmbeddingModeDense {
		var vec []float32
		if err := json.Unmarshal(raw, &vec); err != nil {
			return Embedding{}, fmt.Errorf("expected dense float32 array: %w", err)
		}
		return Embedding{Mode: EmbeddingModeDense, Dense: vec}, nil
	}

	var multi [][]float32
	if err := json.Unmarshal(raw, &multi); err != nil {
		return Embedding{}, fmt.Errorf("expected multi-vector [][]float32 array: %w", err)
	}
	return Embedding{Mode: EmbeddingModeMultiVector, Multi: multi}, nil
}
