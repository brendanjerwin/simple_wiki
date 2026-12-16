//revive:disable:dot-imports
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/gen/go/api/v1/apiv1connect"
)

// delayedHeaderInstanceStreamer sends HTTP response headers immediately, then
// waits delay before delivering a page and closing cleanly. Used to prove
// ResponseHeaderTimeout bounds establishment only and does not kill healthy
// long-lived streams.
type delayedHeaderInstanceStreamer struct {
	apiv1connect.UnimplementedChatServiceHandler
	delay     time.Duration
	page      string
	delivered atomic.Bool
}

func (h *delayedHeaderInstanceStreamer) SubscribeInstanceRequests(
	ctx context.Context,
	_ *apiv1.SubscribeInstanceRequestsRequest,
	stream apiv1connect.ChatServiceSubscribeInstanceRequestsServerStream,
) error {
	if err := stream.SendHeaders(); err != nil {
		return err
	}
	timer := time.NewTimer(h.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	if err := stream.Send(&apiv1.InstanceRequest{Page: h.page}); err != nil {
		return err
	}
	h.delivered.Store(true)
	return nil
}

// neverRespondingInstanceStreamer accepts the HTTP request and blocks without
// sending response headers until the request context is cancelled (or the test
// releases it).
type neverRespondingInstanceStreamer struct {
	apiv1connect.UnimplementedChatServiceHandler
	attempts atomic.Int32
	release  chan struct{}
}

func (h *neverRespondingInstanceStreamer) SubscribeInstanceRequests(
	ctx context.Context,
	_ *apiv1.SubscribeInstanceRequestsRequest,
	_ apiv1connect.ChatServiceSubscribeInstanceRequestsServerStream,
) error {
	h.attempts.Add(1)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-h.release:
		return nil
	}
}

var _ = Describe("Pool stream establishment resilience", func() {
	Describe("applyEqualJitterMs", func() {
		When("computing jittered delays across boundary and interior inputs", func() {
			var results []int

			BeforeEach(func() {
				results = []int{
					applyEqualJitterMs(1000, 0.0),
					applyEqualJitterMs(1000, 0.5),
					applyEqualJitterMs(1000, 1.0),
					applyEqualJitterMs(1000, -0.5),
					applyEqualJitterMs(1000, 2.0),
					applyEqualJitterMs(0, 0.5),
					applyEqualJitterMs(1, 0.0),
				}
			})

			It("should clamp values within [delayMs/2, delayMs]", func() {
				Expect(results).To(Equal([]int{500, 750, 1000, 500, 1000, 0, 1}))
			})
		})
	})

	Describe("subscribeAndHandle against a never-responding server", func() {
		When("the server accepts the request and never sends response headers", func() {
			var (
				subErr        error
				elapsed       time.Duration
				logOutput     string
				inventoryFake *fakeAgentInventoryClient
			)

			BeforeEach(func() {
				release := make(chan struct{})
				handler := &neverRespondingInstanceStreamer{release: release}
				srv := newConnectTestServer(func(s *connect.Server) {
					apiv1connect.RegisterChatServiceHandler(s, handler)
				})
				DeferCleanup(func() {
					close(release)
					srv.Close()
				})

				var logBuf bytes.Buffer
				origLogger := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
				DeferCleanup(func() { slog.SetDefault(origLogger) })

				inventoryFake = &fakeAgentInventoryClient{}
				daemon := &poolDaemon{
					wikiURL:                        srv.URL,
					maxInstances:                   5,
					instances:                      make(map[string]*instanceEntry),
					inventoryClient:                inventoryFake,
					subscribeResponseHeaderTimeout: 120 * time.Millisecond,
				}

				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				DeferCleanup(cancel)

				start := time.Now()
				subErr = daemon.subscribeAndHandle(ctx)
				elapsed = time.Since(start)
				logOutput = logBuf.String()
			})

			It("should fail promptly within the response-header timeout bound", func() {
				Expect(subErr).To(MatchError(ContainSubstring("timeout awaiting response headers")))
				Expect(elapsed).To(BeNumerically("<", 1*time.Second))
			})

			It("should not log a false connected message", func() {
				Expect(logOutput).NotTo(ContainSubstring("connected to wiki, listening for instance requests"))
			})

			It("should not register stale pool agents before the stream is established", func() {
				Expect(inventoryFake.registerReq).To(BeNil())
			})
		})
	})

	Describe("poolDaemon.run reconnect loop against a never-responding server", func() {
		When("repeated establishment attempts time out waiting for response headers", func() {
			var (
				attempts    int32
				sleepDelays []time.Duration
				logOutput   string
				runErr      error
			)

			BeforeEach(func() {
				sleepDelays = nil
				release := make(chan struct{})
				handler := &neverRespondingInstanceStreamer{release: release}
				srv := newConnectTestServer(func(s *connect.Server) {
					apiv1connect.RegisterChatServiceHandler(s, handler)
				})
				DeferCleanup(func() {
					close(release)
					srv.Close()
				})

				var (
					logMu  sync.Mutex
					logBuf bytes.Buffer
				)
				origLogger := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&syncBuffer{mu: &logMu, buf: &logBuf}, nil)))
				DeferCleanup(func() { slog.SetDefault(origLogger) })

				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				DeferCleanup(cancel)

				daemon := &poolDaemon{
					wikiURL:                        srv.URL,
					maxInstances:                   5,
					idleTimeout:                    30 * time.Minute,
					instances:                      make(map[string]*instanceEntry),
					subscribeResponseHeaderTimeout: 80 * time.Millisecond,
					reconnectJitterFn:              func() float64 { return 0.5 }, // 75% of base delay
					reconnectSleepFn: func(_ context.Context, d time.Duration) error {
						sleepDelays = append(sleepDelays, d)
						if len(sleepDelays) >= 3 {
							cancel()
							return context.Canceled
						}
						return nil
					},
				}

				runErr = daemon.run(ctx)
				attempts = handler.attempts.Load()
				logMu.Lock()
				logOutput = logBuf.String()
				logMu.Unlock()
			})

			It("should exit cleanly once context cancels", func() {
				Expect(runErr).NotTo(HaveOccurred())
			})

			It("should retry multiple times instead of hanging on the first attempt", func() {
				Expect(attempts).To(BeNumerically(">=", 3))
			})

			It("should log reconnect warnings with the header timeout error", func() {
				Expect(logOutput).To(ContainSubstring("instance request subscription error, reconnecting"))
				Expect(logOutput).To(ContainSubstring("timeout awaiting response headers"))
			})

			It("should escalate exponential backoff with equal jitter across establishment failures", func() {
				Expect(sleepDelays).To(HaveLen(3))
				Expect(sleepDelays[0]).To(Equal(750 * time.Millisecond))
				Expect(sleepDelays[1]).To(Equal(1500 * time.Millisecond))
				Expect(sleepDelays[2]).To(Equal(3000 * time.Millisecond))
			})
		})
	})

	Describe("healthy established stream surviving beyond ResponseHeaderTimeout", func() {
		When("response headers arrive immediately and the first message arrives after ResponseHeaderTimeout", func() {
			var (
				subErr       error
				delivered    bool
				logOutput    string
				inventoryReg *apiv1.RegisterPoolAgentRequest
			)

			BeforeEach(func() {
				handler := &delayedHeaderInstanceStreamer{
					delay: 220 * time.Millisecond,
					page:  "delayed-page",
				}
				srv := newConnectTestServer(func(s *connect.Server) {
					apiv1connect.RegisterChatServiceHandler(s, handler)
				})
				DeferCleanup(srv.Close)

				var logBuf bytes.Buffer
				origLogger := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
				DeferCleanup(func() { slog.SetDefault(origLogger) })

				invFake := &fakeAgentInventoryClient{}
				daemon := &poolDaemon{
					wikiURL:                        srv.URL,
					agentPath:                      "/nonexistent-agent-binary",
					maxInstances:                   5,
					instances:                      make(map[string]*instanceEntry),
					inventoryClient:                invFake,
					poolAgentID:                    defaultPoolAgentID,
					poolAgentDisplayName:           "Dorium",
					subscribeResponseHeaderTimeout: 80 * time.Millisecond,
				}

				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				DeferCleanup(cancel)

				subErr = daemon.subscribeAndHandle(ctx)
				delivered = handler.delivered.Load()
				logOutput = logBuf.String()
				inventoryReg = invFake.registerReq
			})

			It("should stay alive past ResponseHeaderTimeout", func() {
				Expect(delivered).To(BeTrue())
				Expect(subErr).To(MatchError("stream closed by server"))
			})

			It("should log connection and the delayed instance request", func() {
				Expect(logOutput).To(ContainSubstring("connected to wiki, listening for instance requests"))
				Expect(logOutput).To(ContainSubstring("delayed-page"))
			})

			It("should register the pool agent with inventory after establishing the stream", func() {
				Expect(inventoryReg).NotTo(BeNil())
				Expect(inventoryReg.GetDisplayName()).To(Equal("Dorium"))
			})
		})
	})

	Describe("newStreamHTTPClient over HTTP/2 (h2c)", func() {
		When("an HTTP/2 server accepts a POST and never writes response headers", func() {
			var (
				doErr   error
				elapsed time.Duration
			)

			BeforeEach(func() {
				release := make(chan struct{})
				ts := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					select {
					case <-r.Context().Done():
					case <-release:
					}
				}))
				protocols := new(http.Protocols)
				protocols.SetUnencryptedHTTP2(true)
				ts.Config.Protocols = protocols
				ts.Start()
				DeferCleanup(func() {
					close(release)
					ts.Close()
				})

				client, tracker := newStreamHTTPClient(100 * time.Millisecond)
				if tr, ok := tracker.base.(*http.Transport); ok {
					tr.Protocols = protocols
				}

				frame := make([]byte, 7)
				binary.BigEndian.PutUint32(frame[1:5], 2)
				copy(frame[5:], "{}")

				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				DeferCleanup(cancel)
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api.v1.ChatService/SubscribeInstanceRequests", bytes.NewReader(frame))
				Expect(err).NotTo(HaveOccurred())
				req.Header.Set("Content-Type", "application/connect+json")
				req.Header.Set("Connect-Protocol-Version", "1")

				start := time.Now()
				resp, err := client.Do(req)
				elapsed = time.Since(start)
				doErr = err
				if resp != nil {
					_ = resp.Body.Close()
				}
			})

			It("should fail with an HTTP/2 response header timeout within the bound", func() {
				Expect(doErr).To(MatchError(ContainSubstring("timeout awaiting response headers")))
				Expect(elapsed).To(BeNumerically("<", 1*time.Second))
			})
		})
	})

	Describe("establishmentTrackingTransport across HTTP redirects", func() {
		When("an HTTP 307 redirect resolves to 200 OK", func() {
			var (
				doErr  error
				estErr error
			)

			BeforeEach(func() {
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/redirect" {
						http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
						return
					}
					w.WriteHeader(http.StatusOK)
				}))
				DeferCleanup(ts.Close)

				client, tracker := newStreamHTTPClient(time.Second)
				DeferCleanup(tracker.CloseIdleConnections)

				req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL+"/redirect", nil)
				Expect(err).NotTo(HaveOccurred())
				resp, err := client.Do(req)
				doErr = err
				if resp != nil {
					_ = resp.Body.Close()
				}
				estErr = tracker.establishmentErr()
			})

			It("should report nil establishment error after following the redirect", func() {
				Expect(doErr).NotTo(HaveOccurred())
				Expect(estErr).NotTo(HaveOccurred())
			})
		})
	})

	Describe("subscribeScheduledTurns against a never-responding server", func() {
		When("the scheduled-turn server never writes response headers", func() {
			var (
				subErr    error
				elapsed   time.Duration
				logOutput string
			)

			BeforeEach(func() {
				release := make(chan struct{})
				handler := &neverRespondingScheduledTurnStreamer{release: release}
				srv := newConnectTestServer(func(s *connect.Server) {
					apiv1connect.RegisterScheduledTurnServiceHandler(s, handler)
				})
				DeferCleanup(func() {
					close(release)
					srv.Close()
				})

				var logBuf bytes.Buffer
				origLogger := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
				DeferCleanup(func() { slog.SetDefault(origLogger) })

				daemon := &poolDaemon{
					wikiURL:                        srv.URL,
					subscribeResponseHeaderTimeout: 100 * time.Millisecond,
				}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				DeferCleanup(cancel)

				start := time.Now()
				subErr = daemon.subscribeScheduledTurns(ctx)
				elapsed = time.Since(start)
				logOutput = logBuf.String()
			})

			It("should fail within the response-header timeout bound", func() {
				Expect(subErr).To(MatchError(ContainSubstring("timeout awaiting response headers")))
				Expect(elapsed).To(BeNumerically("<", 1*time.Second))
			})

			It("should not log a false scheduled-turns connected message", func() {
				Expect(logOutput).NotTo(ContainSubstring("connected to wiki for scheduled turns"))
			})
		})
	})

	Describe("runMessageBridge against a never-responding server", func() {
		When("SubscribePageChatMessages never sends response headers", func() {
			var (
				sleepDelays []time.Duration
				logOutput   string
				finalState  InstanceState
			)

			BeforeEach(func() {
				sleepDelays = nil
				release := make(chan struct{})
				handler := &neverRespondingPageMessageStreamer{release: release}
				srv := newConnectTestServer(func(s *connect.Server) {
					apiv1connect.RegisterChatServiceHandler(s, handler)
					apiv1connect.RegisterFrontmatterHandler(s, &stubFrontmatterHandler{
						frontmatter: map[string]any{},
					})
				})
				DeferCleanup(func() {
					close(release)
					srv.Close()
				})

				var (
					logMu  sync.Mutex
					logBuf bytes.Buffer
				)
				origLogger := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&syncBuffer{mu: &logMu, buf: &logBuf}, nil)))
				DeferCleanup(func() { slog.SetDefault(origLogger) })

				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				DeferCleanup(cancel)

				daemon := &poolDaemon{
					wikiURL:                        srv.URL,
					instances:                      make(map[string]*instanceEntry),
					subscribeResponseHeaderTimeout: 80 * time.Millisecond,
					reconnectJitterFn:              func() float64 { return 0.5 },
					reconnectSleepFn: func(_ context.Context, d time.Duration) error {
						sleepDelays = append(sleepDelays, d)
						if len(sleepDelays) >= 2 {
							cancel()
							return context.Canceled
						}
						return nil
					},
				}

				entry := &instanceEntry{
					page:           "wedged-bridge-page",
					state:          StateInitializing,
					lastActive:     time.Now(),
					stateChangedAt: time.Now(),
					createdAt:      time.Now(),
					cancel:         func() {},
				}
				chatClient := &wikiChatClient{
					page:       "wedged-bridge-page",
					chatClient: &mockChatReplier{},
				}

				daemon.runMessageBridge(ctx, entry, chatClient)
				finalState = entry.State()
				logMu.Lock()
				logOutput = logBuf.String()
				logMu.Unlock()
			})

			It("should escalate jittered backoff without resetting on establishment timeouts", func() {
				Expect(sleepDelays).To(Equal([]time.Duration{
					750 * time.Millisecond,
					1500 * time.Millisecond,
				}))
			})

			It("should not log connected or transition to StateIdle before headers arrive", func() {
				Expect(logOutput).NotTo(ContainSubstring("message bridge connected"))
				Expect(finalState).To(Equal(StateBridgeConnecting))
			})
		})
	})
})

type neverRespondingScheduledTurnStreamer struct {
	apiv1connect.UnimplementedScheduledTurnServiceHandler
	release chan struct{}
}

func (h *neverRespondingScheduledTurnStreamer) SubscribeScheduledTurns(
	ctx context.Context,
	_ *apiv1.SubscribeScheduledTurnsRequest,
	_ apiv1connect.ScheduledTurnServiceSubscribeScheduledTurnsServerStream,
) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-h.release:
		return nil
	}
}

type neverRespondingPageMessageStreamer struct {
	apiv1connect.UnimplementedChatServiceHandler
	release chan struct{}
}

func (h *neverRespondingPageMessageStreamer) SubscribePageChatMessages(
	ctx context.Context,
	_ *apiv1.SubscribePageChatMessagesRequest,
	_ apiv1connect.ChatServiceSubscribePageChatMessagesServerStream,
) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-h.release:
		return nil
	}
}

type syncBuffer struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}
