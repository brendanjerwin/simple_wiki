//revive:disable:dot-imports
package bootstrap_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/gen/go/api/v1/apiv1connect"
	internalagui "github.com/brendanjerwin/simple_wiki/internal/agui"
	"github.com/brendanjerwin/simple_wiki/internal/bootstrap"
	"github.com/brendanjerwin/simple_wiki/server"
)

var _ = Describe("AG-UI endpoint mounting", func() {
	var handler http.Handler

	BeforeEach(func() {
		tmpDir, err := os.MkdirTemp("", "simple_wiki_agui_mount_test")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

		logger := lumber.NewConsoleLogger(lumber.WARN)
		site, err := server.NewSite(tmpDir, "testpage", 0, "secret", logger)
		Expect(err).NotTo(HaveOccurred())

		res, err := bootstrap.SetupPlainHTTP("127.0.0.1:0", site, logger, "test", time.Now(), bootstrap.PlainHTTPOptions{})
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() {
			_ = res.MainListener.Close()
			if res.Cleanup != nil {
				res.Cleanup()
			}
		})

		handler = res.MainServer.Handler
	})

	When("sending GET /api/agui/run", func() {
		var rec *httptest.ResponseRecorder

		BeforeEach(func() {
			rec = httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/agui/run", nil)
			handler.ServeHTTP(rec, req)
		})

		It("should route to the AG-UI endpoint and reject GET with 405", func() {
			Expect(rec.Code).To(Equal(http.StatusMethodNotAllowed))
		})
	})

	When("sending POST /api/agui/run without threadId", func() {
		var rec *httptest.ResponseRecorder

		BeforeEach(func() {
			rec = httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(`{}`))
			handler.ServeHTTP(rec, req)
		})

		It("should return 400 Bad Request", func() {
			Expect(rec.Code).To(Equal(http.StatusBadRequest))
		})
	})

	When("sending GET /api/agui/threads/home/status", func() {
		var rec *httptest.ResponseRecorder

		BeforeEach(func() {
			rec = httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/agui/threads/home/status", nil)
			handler.ServeHTTP(rec, req)
		})

		It("should return 200 OK with thread status JSON", func() {
			Expect(rec.Code).To(Equal(http.StatusOK))
			Expect(rec.Body.String()).To(ContainSubstring(`"threadId":"home"`))
		})
	})

	When("sending DELETE /api/agui/threads/home", func() {
		var rec *httptest.ResponseRecorder

		BeforeEach(func() {
			rec = httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodDelete, "/api/agui/threads/home", nil)
			handler.ServeHTTP(rec, req)
		})

		It("should return 200 OK confirming thread clear", func() {
			Expect(rec.Code).To(Equal(http.StatusOK))
			Expect(rec.Body.String()).To(ContainSubstring(`"cleared":true`))
		})
	})

	When("a pool connects via SubscribeInstanceRequests over HTTP", func() {
		var (
			beforeStatus internalagui.RoomStatus
			duringStatus internalagui.RoomStatus
			afterStatus  internalagui.RoomStatus
			subscribeErr error
		)

		BeforeEach(func() {
			ts := httptest.NewServer(handler)
			DeferCleanup(ts.Close)

			fetchStatus := func() internalagui.RoomStatus {
				resp, err := ts.Client().Get(ts.URL + "/api/agui/threads/home/status")
				Expect(err).NotTo(HaveOccurred())
				var st internalagui.RoomStatus
				Expect(json.NewDecoder(resp.Body).Decode(&st)).NotTo(HaveOccurred())
				_ = resp.Body.Close()
				return st
			}

			beforeStatus = fetchStatus()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			DeferCleanup(cancel)

			httpClient := &http.Client{
				Transport: &http.Transport{
					ResponseHeaderTimeout: time.Second,
				},
			}
			chatClient := apiv1connect.NewChatServiceClient(
				connect.NewClient(connecthttp.NewTransport(httpClient, ts.URL)),
			)
			stream, err := chatClient.SubscribeInstanceRequests(ctx, &apiv1.SubscribeInstanceRequestsRequest{})
			subscribeErr = err
			if err != nil {
				return
			}

			duringStatus = fetchStatus()

			_ = stream.Close()
			cancel()

			Eventually(func() bool {
				afterStatus = fetchStatus()
				return afterStatus.Connected
			}, 2*time.Second, 20*time.Millisecond).Should(BeFalse())
		})

		It("should establish the subscription stream promptly", func() {
			Expect(subscribeErr).NotTo(HaveOccurred())
		})

		It("should report connected false before subscribe", func() {
			Expect(beforeStatus.Connected).To(BeFalse())
		})

		It("should report connected true with local-acp while subscribed", func() {
			Expect(duringStatus.Connected).To(BeTrue())
			Expect(duringStatus.AgentID).To(Equal(server.LocalACPAgentID))
		})

		It("should report connected false after disconnect", func() {
			Expect(afterStatus.Connected).To(BeFalse())
		})
	})

	When("sending POST /api/agui/run with no connected agent", func() {
		var rec *httptest.ResponseRecorder

		BeforeEach(func() {
			rec = httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/agui/run", strings.NewReader(`{"threadId":"home","messages":[{"id":"u1","role":"user","content":"hi"}]}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json")
			handler.ServeHTTP(rec, req)
		})

		It("should return 503 Service Unavailable", func() {
			Expect(rec.Code).To(Equal(http.StatusServiceUnavailable))
		})
	})
})
