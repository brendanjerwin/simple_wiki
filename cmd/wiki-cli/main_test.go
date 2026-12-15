package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const expectedVersionPath = "/api.v1.SystemInfoService/GetVersion"

func TestWikiCLI(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "wiki-cli Suite")
}

var _ = Describe("shouldSkipVersionCheck", func() {
	When("the first arg is 'mcp'", func() {
		var result bool

		BeforeEach(func() {
			result = shouldSkipVersionCheck("mcp")
		})

		It("should return true", func() {
			Expect(result).To(BeTrue())
		})
	})

	When("the first arg is 'a2a' or 'acp-adapter'", func() {
		It("should return true", func() {
			Expect(shouldSkipVersionCheck("a2a")).To(BeTrue())
			Expect(shouldSkipVersionCheck("acp-adapter")).To(BeTrue())
		})
	})

	When("the first arg is 'call'", func() {
		var result bool

		BeforeEach(func() {
			result = shouldSkipVersionCheck("call")
		})

		It("should return false", func() {
			Expect(result).To(BeFalse())
		})
	})

	When("the first arg is empty (no args)", func() {
		var result bool

		BeforeEach(func() {
			result = shouldSkipVersionCheck("")
		})

		It("should return false", func() {
			Expect(result).To(BeFalse())
		})
	})
})

var _ = Describe("commitsMatch", func() {
	When("the server reports a raw hash matching the CLI commit", func() {
		var result bool

		BeforeEach(func() {
			result = commitsMatch("adbef9d2abc123", "adbef9d2abc123")
		})

		It("should return true", func() {
			Expect(result).To(BeTrue())
		})
	})

	When("the server reports a tagged format like 'v3.5.0 (adbef9d)'", func() {
		var result bool

		BeforeEach(func() {
			result = commitsMatch("adbef9d2abc123def456", "v3.5.0 (adbef9d)")
		})

		It("should return true", func() {
			Expect(result).To(BeTrue())
		})
	})

	When("the server reports a short hash that is a prefix of the CLI commit", func() {
		var result bool

		BeforeEach(func() {
			result = commitsMatch("adbef9d2abc123def456", "adbef9d2")
		})

		It("should return true", func() {
			Expect(result).To(BeTrue())
		})
	})

	When("the CLI commit is shorter than the server hash", func() {
		var result bool

		BeforeEach(func() {
			result = commitsMatch("adbef9d2", "adbef9d2abc123def456")
		})

		It("should return true", func() {
			Expect(result).To(BeTrue())
		})
	})

	When("the commits do not match at all", func() {
		var result bool

		BeforeEach(func() {
			result = commitsMatch("adbef9d2abc123", "ffff1234567890")
		})

		It("should return false", func() {
			Expect(result).To(BeFalse())
		})
	})

	When("the server reports a tagged format with a non-matching hash", func() {
		var result bool

		BeforeEach(func() {
			result = commitsMatch("adbef9d2abc123", "v3.5.0 (ffff123)")
		})

		It("should return false", func() {
			Expect(result).To(BeFalse())
		})
	})

	When("the server reports a tagged format with no closing parenthesis", func() {
		var result bool

		BeforeEach(func() {
			result = commitsMatch("adbef9d2abc123", "v3.5.0 (adbef9d")
		})

		It("should fall back to full string comparison and return false", func() {
			Expect(result).To(BeFalse())
		})
	})
})

// versionHandler creates an httptest handler that validates the request method
// and path, then responds with the given versionResponse as JSON.
func versionHandler(resp versionResponse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		Expect(r.Method).To(Equal(http.MethodPost))
		Expect(r.URL.Path).To(Equal(expectedVersionPath))

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}
}

var _ = Describe("checkVersionCompatibility", func() {
	var originalCommit string

	BeforeEach(func() {
		originalCommit = commit
	})

	AfterEach(func() {
		commit = originalCommit
	})

	When("commit is 'dev'", func() {
		var err error

		BeforeEach(func() {
			commit = "dev"
			err = checkVersionCompatibility("http://localhost:99999")
		})

		It("should skip the check and return nil", func() {
			Expect(err).NotTo(HaveOccurred())
		})
	})

	When("the server returns a matching commit", func() {
		var err error
		var server *httptest.Server

		BeforeEach(func() {
			commit = "adbef9d2abc123def456"
			server = httptest.NewServer(versionHandler(versionResponse{Commit: "v3.5.1 (adbef9d)"}))

			err = checkVersionCompatibility(server.URL)
		})

		AfterEach(func() {
			server.Close()
		})

		It("should return nil", func() {
			Expect(err).NotTo(HaveOccurred())
		})
	})

	When("the server returns a mismatched commit", func() {
		var err error
		var server *httptest.Server

		BeforeEach(func() {
			commit = "adbef9d2abc123def456"
			server = httptest.NewServer(versionHandler(versionResponse{Commit: "ffff1234567890"}))

			err = checkVersionCompatibility(server.URL)
		})

		AfterEach(func() {
			server.Close()
		})

		It("should return a VERSION MISMATCH error", func() {
			Expect(err).To(MatchError(ContainSubstring("VERSION MISMATCH")))
		})
	})

	When("the server returns an empty commit", func() {
		var err error
		var server *httptest.Server

		BeforeEach(func() {
			commit = "adbef9d2abc123def456"
			server = httptest.NewServer(versionHandler(versionResponse{Commit: ""}))

			err = checkVersionCompatibility(server.URL)
		})

		AfterEach(func() {
			server.Close()
		})

		It("should return nil (skip comparison)", func() {
			Expect(err).NotTo(HaveOccurred())
		})
	})

	When("the server is unreachable", func() {
		var err error
		var closedServerURL string

		BeforeEach(func() {
			commit = "adbef9d2abc123def456"
			server := httptest.NewServer(nil)
			closedServerURL = server.URL
			server.Close()

			err = checkVersionCompatibility(closedServerURL)
		})

		It("should return an UNREACHABLE error", func() {
			Expect(err).To(MatchError(ContainSubstring("UNREACHABLE")))
		})
	})

	When("the server returns a non-200 status", func() {
		var err error
		var server *httptest.Server

		BeforeEach(func() {
			commit = "adbef9d2abc123def456"
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Method).To(Equal(http.MethodPost))
				Expect(r.URL.Path).To(Equal(expectedVersionPath))

				w.WriteHeader(http.StatusInternalServerError)
			}))

			err = checkVersionCompatibility(server.URL)
		})

		AfterEach(func() {
			server.Close()
		})

		It("should return an UNREACHABLE error with the status code", func() {
			Expect(err).To(MatchError(And(
				ContainSubstring("UNREACHABLE"),
				ContainSubstring(fmt.Sprintf("HTTP %d", http.StatusInternalServerError)),
			)))
		})
	})

	When("the server returns invalid JSON", func() {
		var err error
		var server *httptest.Server

		BeforeEach(func() {
			commit = "adbef9d2abc123def456"
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Method).To(Equal(http.MethodPost))
				Expect(r.URL.Path).To(Equal(expectedVersionPath))

				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte("not json"))
			}))

			err = checkVersionCompatibility(server.URL)
		})

		AfterEach(func() {
			server.Close()
		})

		It("should return an UNREACHABLE error about invalid response", func() {
			Expect(err).To(MatchError(And(
				ContainSubstring("UNREACHABLE"),
				ContainSubstring("invalid version response"),
			)))
		})
	})
})

var _ = Describe("printResponseBody", func() {
	var (
		savedStdout *os.File
		pipeReader  *os.File
		pipeWriter  *os.File
	)

	BeforeEach(func() {
		var pipeErr error
		pipeReader, pipeWriter, pipeErr = os.Pipe()
		Expect(pipeErr).NotTo(HaveOccurred())
		savedStdout = os.Stdout
		os.Stdout = pipeWriter
	})

	AfterEach(func() {
		os.Stdout = savedStdout
		_ = pipeWriter.Close()
		_ = pipeReader.Close()
	})

	captureAndClose := func() string {
		_ = pipeWriter.Close()
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, pipeReader)
		return buf.String()
	}

	When("the body is valid JSON", func() {
		var returnErr error
		var output string

		BeforeEach(func() {
			returnErr = printResponseBody([]byte(`{"key":"value"}`))
			output = captureAndClose()
		})

		It("should return nil", func() {
			Expect(returnErr).NotTo(HaveOccurred())
		})

		It("should pretty-print the JSON", func() {
			Expect(output).To(ContainSubstring(`"key": "value"`))
		})
	})

	When("the body is not valid JSON", func() {
		var returnErr error
		var output string

		BeforeEach(func() {
			returnErr = printResponseBody([]byte("plain text response"))
			output = captureAndClose()
		})

		It("should return nil", func() {
			Expect(returnErr).NotTo(HaveOccurred())
		})

		It("should print the raw text", func() {
			Expect(output).To(ContainSubstring("plain text response"))
		})
	})
})
