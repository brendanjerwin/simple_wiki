package main

import (
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	subscribeDialTimeoutSeconds           = 5
	subscribeKeepAliveSeconds             = 30
	subscribeTLSHandshakeTimeoutSeconds   = 10
	subscribeResponseHeaderTimeoutSeconds = 15
	registerRPCDeadlineSeconds            = 15
)

// establishmentTrackingTransport wraps an http.RoundTripper to record the
// transport error or HTTP status code of the stream-opening request.
//
// Connect v2's duplexHTTPCall.sendUnary runs httpClient.Do synchronously during
// Subscribe*, but defers non-context transport errors (such as
// http.Transport.ResponseHeaderTimeout) and non-200 HTTP statuses until the
// first stream.Receive() call. Inspecting establishmentErr() right after
// Subscribe* returns lets callers detect failed establishment immediately —
// before logging "connected" or registering pool availability.
type establishmentTrackingTransport struct {
	base   http.RoundTripper
	mu     sync.Mutex
	sealed bool
	err    error
	code   int
}

// RoundTrip delegates to base and records the latest hop's outcome until
// establishmentErr seals it. Recording every hop before sealing ensures HTTP
// redirects (e.g. 307/308 -> 200 OK) reflect the final response rather than
// pinning the intermediate 3xx status.
func (t *establishmentTrackingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	t.mu.Lock()
	if !t.sealed {
		t.err = err
		if resp != nil {
			t.code = resp.StatusCode
		} else {
			t.code = 0
		}
	}
	t.mu.Unlock()
	return resp, err
}

// CloseIdleConnections forwards idle connection cleanup to the underlying
// transport so per-attempt stream clients do not leak pooled connections across
// reconnects.
func (t *establishmentTrackingTransport) CloseIdleConnections() {
	if closer, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

// establishmentErr seals the tracker and returns an error if the
// stream-opening HTTP exchange failed at the transport layer or returned a
// non-200 HTTP status.
func (t *establishmentTrackingTransport) establishmentErr() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sealed = true
	if t.err != nil {
		return t.err
	}
	if t.code != 0 && t.code != http.StatusOK {
		return fmt.Errorf("unexpected HTTP status %d", t.code)
	}
	return nil
}

// newStreamHTTPClient builds an *http.Client for long-lived Connect server
// streams. It clones http.DefaultTransport and sets DialContext,
// TLSHandshakeTimeout, and ResponseHeaderTimeout so a wedged server fails
// establishment promptly, while leaving http.Client.Timeout unset (0) so a
// healthy established stream is never killed by a whole-request deadline.
func newStreamHTTPClient(responseHeaderTimeout time.Duration) (*http.Client, *establishmentTrackingTransport) {
	if responseHeaderTimeout <= 0 {
		responseHeaderTimeout = subscribeResponseHeaderTimeoutSeconds * time.Second
	}

	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}

	dialer := &net.Dialer{
		Timeout:   subscribeDialTimeoutSeconds * time.Second,
		KeepAlive: subscribeKeepAliveSeconds * time.Second,
	}
	transport.DialContext = dialer.DialContext
	transport.TLSHandshakeTimeout = subscribeTLSHandshakeTimeoutSeconds * time.Second
	transport.ResponseHeaderTimeout = responseHeaderTimeout

	tracker := &establishmentTrackingTransport{base: transport}
	return &http.Client{Transport: tracker}, tracker
}

// applyEqualJitterMs applies equal jitter in [delayMs/2, delayMs] using
// randUnit in [0, 1]. Equal jitter guarantees a meaningful minimum floor
// (half the exponential backoff) while spreading concurrent reconnect storms.
func applyEqualJitterMs(delayMs int, randUnit float64) int {
	if delayMs <= 0 {
		return 0
	}
	if randUnit < 0 {
		randUnit = 0
	}
	if randUnit > 1 {
		randUnit = 1
	}
	half := delayMs / 2
	jittered := half + int(float64(delayMs-half)*randUnit)
	if jittered < 1 {
		return 1
	}
	return jittered
}
