//revive:disable:dot-imports
package bootstrap_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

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
