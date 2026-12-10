//revive:disable:dot-imports
package server

import (
	"net/http"
	"net/http/httptest"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("serveExtensionFileFromFS", func() {
	var (
		router   *gin.Engine
		fsys     fstest.MapFS
		recorder *httptest.ResponseRecorder
	)

	BeforeEach(func() {
		gin.SetMode(gin.TestMode)
		fsys = fstest.MapFS{
			"extensions/simple-wiki-companion-chrome.zip": &fstest.MapFile{Data: []byte("PK-chrome-zip")},
			"extensions/simple-wiki-companion.xpi":        &fstest.MapFile{Data: []byte("PK-firefox-xpi")},
			"extensions/version.txt":                      &fstest.MapFile{Data: []byte("3.167.0\n")},
		}
		router = gin.New()
		router.GET("/extensions/:file", func(c *gin.Context) {
			serveExtensionFileFromFS(c, fsys)
		})
		recorder = httptest.NewRecorder()
	})

	Describe("when requesting the Chrome MV3 extension zip", func() {
		BeforeEach(func() {
			req := httptest.NewRequest(http.MethodGet, "/extensions/simple-wiki-companion-chrome.zip", nil)
			router.ServeHTTP(recorder, req)
		})

		It("should return HTTP 200", func() {
			Expect(recorder.Code).To(Equal(http.StatusOK))
		})

		It("should set application/zip content type", func() {
			Expect(recorder.Header().Get("Content-Type")).To(Equal("application/zip"))
		})

		It("should set attachment Content-Disposition header", func() {
			Expect(recorder.Header().Get("Content-Disposition")).To(Equal(`attachment; filename="simple-wiki-companion-chrome.zip"`))
		})

		It("should return the zip bytes", func() {
			Expect(recorder.Body.String()).To(Equal("PK-chrome-zip"))
		})
	})

	Describe("when requesting the Firefox extension xpi", func() {
		BeforeEach(func() {
			req := httptest.NewRequest(http.MethodGet, "/extensions/simple-wiki-companion.xpi", nil)
			router.ServeHTTP(recorder, req)
		})

		It("should return HTTP 200", func() {
			Expect(recorder.Code).To(Equal(http.StatusOK))
		})

		It("should set application/x-xpinstall content type", func() {
			Expect(recorder.Header().Get("Content-Type")).To(Equal("application/x-xpinstall"))
		})

		It("should set attachment Content-Disposition header", func() {
			Expect(recorder.Header().Get("Content-Disposition")).To(Equal(`attachment; filename="simple-wiki-companion.xpi"`))
		})

		It("should return the xpi bytes", func() {
			Expect(recorder.Body.String()).To(Equal("PK-firefox-xpi"))
		})
	})

	Describe("when requesting updates.json", func() {
		BeforeEach(func() {
			req := httptest.NewRequest(http.MethodGet, "http://wiki.local:8050/extensions/updates.json", nil)
			router.ServeHTTP(recorder, req)
		})

		It("should return HTTP 200", func() {
			Expect(recorder.Code).To(Equal(http.StatusOK))
		})

		It("should set application/json content type", func() {
			Expect(recorder.Header().Get("Content-Type")).To(Equal("application/json"))
		})

		It("should include trimmed version", func() {
			Expect(recorder.Body.String()).To(ContainSubstring(`"version": "3.167.0"`))
		})

		It("should include the update link", func() {
			Expect(recorder.Body.String()).To(ContainSubstring(`"update_link": "http://wiki.local:8050/extensions/simple-wiki-companion.xpi"`))
		})
	})

	Describe("when the extension file is missing from the embedded FS", func() {
		BeforeEach(func() {
			delete(fsys, "extensions/simple-wiki-companion-chrome.zip")
			req := httptest.NewRequest(http.MethodGet, "/extensions/simple-wiki-companion-chrome.zip", nil)
			router.ServeHTTP(recorder, req)
		})

		It("should return HTTP 404", func() {
			Expect(recorder.Code).To(Equal(http.StatusNotFound))
		})
	})

	Describe("when version.txt is missing for updates.json", func() {
		BeforeEach(func() {
			delete(fsys, "extensions/version.txt")
			req := httptest.NewRequest(http.MethodGet, "/extensions/updates.json", nil)
			router.ServeHTTP(recorder, req)
		})

		It("should return HTTP 404", func() {
			Expect(recorder.Code).To(Equal(http.StatusNotFound))
		})
	})

	Describe("when requesting an unknown extension filename", func() {
		BeforeEach(func() {
			req := httptest.NewRequest(http.MethodGet, "/extensions/unknown.zip", nil)
			router.ServeHTTP(recorder, req)
		})

		It("should return HTTP 404", func() {
			Expect(recorder.Code).To(Equal(http.StatusNotFound))
		})
	})
})
