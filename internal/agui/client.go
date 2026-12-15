package agui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/brendanjerwin/simple_wiki/pkg/agui"
)

const (
	defaultDialTimeout           = 5 * time.Second
	defaultKeepAliveInterval     = 30 * time.Second
	defaultTLSHandshakeTimeout   = 10 * time.Second
	defaultResponseHeaderTimeout = 30 * time.Second
	defaultConnectAttemptTimeout = 10 * time.Second
	defaultConnectOverallBudget  = 30 * time.Second
	defaultConnectBaseBackoff    = 250 * time.Millisecond
	defaultConnectMaxBackoff     = 2 * time.Second
	defaultConnectMaxAttempts    = 3

	defaultHealthAttemptTimeout = 3 * time.Second
	defaultHealthOverallBudget  = 8 * time.Second
	defaultHealthBaseBackoff    = 150 * time.Millisecond
	defaultHealthMaxBackoff     = 500 * time.Millisecond
	defaultHealthMaxAttempts    = 2

	defaultRunStreamDeadline = 15 * time.Minute
	maxErrorBodySnippetBytes = 512
)

// RetrySchedule bounds retry attempts for transient network calls with an
// explicit per-attempt timeout, overall deadline budget, and equal-jitter
// exponential backoff.
type RetrySchedule struct {
	AttemptTimeout  time.Duration
	OverallDeadline time.Duration
	BaseBackoff     time.Duration
	MaxBackoff      time.Duration
	MaxAttempts     int
	JitterFn        func() float64
	SleepFn         func(context.Context, time.Duration) error
}

// Run executes fn with per-attempt timeouts, an overall deadline budget, and
// equal-jitter exponential backoff whenever shouldRetry(err) returns true.
func (s RetrySchedule) Run(
	parentCtx context.Context,
	shouldRetry func(error) bool,
	fn func(context.Context) error,
) error {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	maxAttempts := s.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	jitterFn := s.JitterFn
	if jitterFn == nil {
		jitterFn = rand.Float64
	}
	sleepFn := s.SleepFn
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}

	overallCtx := parentCtx
	var overallCancel context.CancelFunc
	if s.OverallDeadline > 0 {
		overallCtx, overallCancel = context.WithTimeout(parentCtx, s.OverallDeadline)
		defer overallCancel()
	}

	var lastErr error
	backoff := s.BaseBackoff
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if overallCtx.Err() != nil {
			if lastErr != nil {
				return lastErr
			}
			return overallCtx.Err()
		}

		attemptCtx := overallCtx
		var attemptCancel context.CancelFunc
		if s.AttemptTimeout > 0 {
			attemptCtx, attemptCancel = context.WithTimeout(overallCtx, s.AttemptTimeout)
		}
		err := fn(attemptCtx)
		if attemptCancel != nil {
			attemptCancel()
		}
		if err == nil {
			return nil
		}
		lastErr = err

		if parentCtx.Err() != nil || overallCtx.Err() != nil || (shouldRetry != nil && !shouldRetry(err)) {
			return err
		}
		if attempt == maxAttempts-1 {
			return err
		}

		delay := jitteredBackoff(backoff, jitterFn())
		if sleepErr := sleepFn(overallCtx, delay); sleepErr != nil {
			return sleepErr
		}
		backoff *= 2
		if s.MaxBackoff > 0 && backoff > s.MaxBackoff {
			backoff = s.MaxBackoff
		}
	}
	return lastErr
}

func jitteredBackoff(backoff time.Duration, sample float64) time.Duration {
	if backoff <= 0 {
		return 0
	}
	if sample < 0 {
		sample = 0
	} else if sample > 1 {
		sample = 1
	}
	return time.Duration(float64(backoff) * (0.5 + 0.5*sample))
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// RunOutcome summarizes the terminal result of one outbound AG-UI SSE run.
type RunOutcome struct {
	Status     string
	Interrupts []agui.Interrupt
}

// RunError represents an explicit RUN_ERROR event emitted by an AG-UI agent.
type RunError struct {
	Code    string
	Message string
}

func (e *RunError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("agui run error [%s]: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("agui run error: %s", e.Message)
}

// ErrConnectTimeout is returned when opening an outbound AG-UI SSE stream
// exceeds its per-attempt or overall connect timeout budget while the caller's
// run context has not expired.
var ErrConnectTimeout = errors.New("agui client: connect timeout")

// HTTPStatusError represents a non-2xx HTTP response from an AG-UI endpoint.
type HTTPStatusError struct {
	StatusCode int
	Body       string
}

func (e *HTTPStatusError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("agui endpoint returned HTTP %d: %s", e.StatusCode, e.Body)
	}
	return fmt.Sprintf("agui endpoint returned HTTP %d", e.StatusCode)
}

func isTransientOutboundError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode == http.StatusBadGateway ||
			statusErr.StatusCode == http.StatusServiceUnavailable ||
			statusErr.StatusCode == http.StatusGatewayTimeout ||
			statusErr.StatusCode == http.StatusTooManyRequests
	}
	return true
}

// OutboundClient is simple_wiki's single AG-UI 1.0 HTTP+SSE client used to
// invoke any AG-UI agent backend (local ACP→AG-UI adapter, agent-host-ag-ui,
// or any remote AG-UI server).
type OutboundClient struct {
	httpClient      *http.Client
	connectSchedule RetrySchedule
	healthSchedule  RetrySchedule
	runDeadline     time.Duration
}

// NewOutboundClient constructs an OutboundClient with explicit transport
// timeouts, connect/health retry budgets with jittered backoff, and a bounded
// run-stream deadline. Pass nil for httpClient to use the default hardened
// transport.
func NewOutboundClient(httpClient *http.Client) *OutboundClient {
	if httpClient == nil {
		httpClient = &http.Client{
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout:   defaultDialTimeout,
					KeepAlive: defaultKeepAliveInterval,
				}).DialContext,
				TLSHandshakeTimeout:   defaultTLSHandshakeTimeout,
				ResponseHeaderTimeout: defaultResponseHeaderTimeout,
				ForceAttemptHTTP2:     true,
			},
		}
	}
	return &OutboundClient{
		httpClient: httpClient,
		connectSchedule: RetrySchedule{
			AttemptTimeout:  defaultConnectAttemptTimeout,
			OverallDeadline: defaultConnectOverallBudget,
			BaseBackoff:     defaultConnectBaseBackoff,
			MaxBackoff:      defaultConnectMaxBackoff,
			MaxAttempts:     defaultConnectMaxAttempts,
		},
		healthSchedule: RetrySchedule{
			AttemptTimeout:  defaultHealthAttemptTimeout,
			OverallDeadline: defaultHealthOverallBudget,
			BaseBackoff:     defaultHealthBaseBackoff,
			MaxBackoff:      defaultHealthMaxBackoff,
			MaxAttempts:     defaultHealthMaxAttempts,
		},
		runDeadline: defaultRunStreamDeadline,
	}
}

// WithConnectSchedule overrides the retry schedule used when opening an
// outbound AG-UI SSE run stream.
func (c *OutboundClient) WithConnectSchedule(schedule RetrySchedule) *OutboundClient {
	c.connectSchedule = schedule
	return c
}

// Run POSTs input to endpoint, retries transient pre-stream connection/5xx
// errors according to the connect retry schedule, and streams every parsed
// AG-UI SSE event to onEvent until RUN_FINISHED, RUN_ERROR, or stream EOF.
func (c *OutboundClient) Run(
	ctx context.Context,
	endpoint string,
	bearerToken string,
	input agui.RunAgentInput,
	onEvent func(agui.RawEvent) error,
) (*RunOutcome, error) {
	if strings.TrimSpace(endpoint) == "" {
		return nil, errors.New("agui client: endpoint is required")
	}

	payload, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("agui client: marshal RunAgentInput: %w", err)
	}

	runCtx := ctx
	var runCancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && c.runDeadline > 0 {
		runCtx, runCancel = context.WithTimeout(ctx, c.runDeadline)
		defer runCancel()
	}

	resp, err := c.openSSEStream(runCtx, endpoint, bearerToken, payload)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	return consumeOutboundSSE(runCtx, resp.Body, onEvent)
}

func (c *OutboundClient) openSSEStream(
	runCtx context.Context,
	endpoint string,
	bearerToken string,
	payload []byte,
) (*http.Response, error) {
	var opened *http.Response
	err := c.connectSchedule.Run(runCtx, isTransientOutboundError, func(attemptCtx context.Context) error {
		// Use runCtx for the underlying request lifetime so the response body
		// stays open after the connect attempt returns, while racing the dial +
		// response header wait against attemptCtx.
		reqCtx, reqCancel := context.WithCancel(runCtx)
		stopWatch := context.AfterFunc(attemptCtx, func() {
			reqCancel()
		})

		req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if reqErr != nil {
			stopWatch()
			reqCancel()
			return fmt.Errorf("agui client: build request: %w", reqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		if bearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+bearerToken)
		}

		resp, doErr := c.httpClient.Do(req)
		// Disarm attemptCtx cancellation as soon as response headers arrive;
		// if attemptCtx already fired, treat as a timeout error.
		stopped := stopWatch()
		if doErr != nil {
			reqCancel()
			if !stopped && attemptCtx.Err() != nil {
				return fmt.Errorf("%w: %w", ErrConnectTimeout, attemptCtx.Err())
			}
			return fmt.Errorf("agui client: post %s: %w", endpoint, doErr)
		}

		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			snippet := readBoundedSnippet(resp.Body)
			_ = resp.Body.Close()
			reqCancel()
			return &HTTPStatusError{
				StatusCode: resp.StatusCode,
				Body:       snippet,
			}
		}

		opened = &http.Response{
			Status:     resp.Status,
			StatusCode: resp.StatusCode,
			Header:     resp.Header,
			Body:       &cancelOnCloseReadCloser{ReadCloser: resp.Body, cancel: reqCancel},
		}
		return nil
	})
	if err != nil {
		if runCtx.Err() == nil && errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrConnectTimeout) {
			return nil, fmt.Errorf("%w: %w", ErrConnectTimeout, err)
		}
		return nil, err
	}
	return opened, nil
}

type cancelOnCloseReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnCloseReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

func consumeOutboundSSE(
	ctx context.Context,
	body io.Reader,
	onEvent func(agui.RawEvent) error,
) (*RunOutcome, error) {
	scanner := agui.NewSSEScanner(body)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return &RunOutcome{Status: agui.RunStatusCancelled}, ctx.Err()
		}
		evt, ok, parseErr := agui.ParseSSEDataLine(scanner.Text())
		if parseErr != nil {
			return nil, fmt.Errorf("agui client: parse SSE line: %w", parseErr)
		}
		if !ok {
			continue
		}
		outcome, terminal, err := dispatchOutboundEvent(evt, onEvent)
		if err != nil || terminal {
			return outcome, err
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return &RunOutcome{Status: agui.RunStatusCancelled}, ctx.Err()
		}
		return nil, fmt.Errorf("agui client: read SSE stream: %w", err)
	}
	return &RunOutcome{Status: agui.RunStatusSuccess}, nil
}

func dispatchOutboundEvent(evt agui.RawEvent, onEvent func(agui.RawEvent) error) (*RunOutcome, bool, error) {
	if onEvent != nil {
		if cbErr := onEvent(evt); cbErr != nil {
			return nil, true, cbErr
		}
	}
	switch evt.Type {
	case agui.EventTypeRunError:
		return nil, true, &RunError{
			Code:    evt.StringField("code"),
			Message: evt.StringField("message"),
		}
	case agui.EventTypeRunFinished:
		return parseOutboundRunFinished(evt), true, nil
	default:
		return nil, false, nil
	}
}

func parseOutboundRunFinished(evt agui.RawEvent) *RunOutcome {
	statusStr := evt.StringField("status")
	switch statusStr {
	case "", agui.RunStatusSuccess:
		return &RunOutcome{Status: agui.RunStatusSuccess}
	case agui.RunStatusCancelled:
		return &RunOutcome{Status: agui.RunStatusCancelled}
	case agui.RunStatusInterrupt:
		var interrupts []agui.Interrupt
		if raw, ok := evt.Fields["interrupts"]; ok {
			if err := json.Unmarshal(raw, &interrupts); err != nil {
				interrupts = nil
			}
		}
		return &RunOutcome{
			Status:     agui.RunStatusInterrupt,
			Interrupts: interrupts,
		}
	default:
		return &RunOutcome{Status: agui.RunStatusSuccess}
	}
}

// CheckHealth probes the /healthz endpoint derived from an AG-UI run URL using
// bounded per-attempt timeouts, an overall deadline budget, and jittered retries.
func (c *OutboundClient) CheckHealth(ctx context.Context, endpoint, bearerToken string) error {
	healthURL, err := deriveHealthURL(endpoint)
	if err != nil {
		return err
	}

	return c.healthSchedule.Run(ctx, isTransientOutboundError, func(attemptCtx context.Context) error {
		req, reqErr := http.NewRequestWithContext(attemptCtx, http.MethodGet, healthURL, nil)
		if reqErr != nil {
			return fmt.Errorf("agui client: build health request: %w", reqErr)
		}
		if bearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+bearerToken)
		}
		resp, doErr := c.httpClient.Do(req)
		if doErr != nil {
			return fmt.Errorf("agui client: health probe %s: %w", healthURL, doErr)
		}
		snippet := readBoundedSnippet(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			return &HTTPStatusError{
				StatusCode: resp.StatusCode,
				Body:       snippet,
			}
		}
		return nil
	})
}

func readBoundedSnippet(r io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(r, maxErrorBodySnippetBytes))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func deriveHealthURL(endpoint string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("agui client: invalid endpoint URL %q", endpoint)
	}
	parsed.Path = "/healthz"
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}
