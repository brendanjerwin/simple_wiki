//revive:disable:dot-imports
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brendanjerwin/simple_wiki/internal/bootstrap"
	wikiserver "github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cli "gopkg.in/urfave/cli.v1"
)

func TestGenerateCookieSecret(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Main Suite")
}

var _ = Describe("generateRandomCookieSecret", func() {
	It("should encode bytes from the reader as a lowercase hex string", func() {
		// All-zeros reader → deterministic output of 64 '0' characters.
		reader := bytes.NewReader(make([]byte, 32))
		secret, err := generateRandomCookieSecret(reader)
		Expect(err).NotTo(HaveOccurred())
		Expect(secret).To(Equal("0000000000000000000000000000000000000000000000000000000000000000"))
	})

	It("should return different secrets on two successive calls with crypto/rand", func() {
		secret1, err := generateRandomCookieSecret(rand.Reader)
		Expect(err).NotTo(HaveOccurred())

		secret2, err := generateRandomCookieSecret(rand.Reader)
		Expect(err).NotTo(HaveOccurred())

		Expect(secret1).NotTo(Equal(secret2))
	})

	It("should propagate an error from the reader", func() {
		errReader := &errorReader{err: errors.New("simulated read failure")}
		_, err := generateRandomCookieSecret(errReader)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("failed to generate random cookie secret"))
	})
})

// errorReader is an io.Reader that always returns an error.
type errorReader struct{ err error }

func (e *errorReader) Read(_ []byte) (int, error) { return 0, e.err }

var _ = Describe("resolveCookieSecret", func() {
	When("a non-empty secret is provided", func() {
		It("should return the provided secret unchanged and generated=false", func() {
			secret, generated, err := resolveCookieSecret("my-explicit-secret")
			Expect(err).NotTo(HaveOccurred())
			Expect(secret).To(Equal("my-explicit-secret"))
			Expect(generated).To(BeFalse())
		})
	})

	When("an empty secret is provided", func() {
		It("should return a valid random secret and generated=true", func() {
			secret, generated, err := resolveCookieSecret("")
			Expect(err).NotTo(HaveOccurred())
			Expect(secret).To(MatchRegexp(`^[0-9a-f]{64}$`))
			Expect(generated).To(BeTrue())
		})
	})
})

var _ = Describe("getFlags", func() {
	It("should include a cookie-secret flag with an empty default value", func() {
		flags := getFlags()
		var foundFlag cli.StringFlag
		foundOk := false
		for _, f := range flags {
			if sf, ok := f.(cli.StringFlag); ok && sf.Name == "cookie-secret" {
				foundFlag = sf
				foundOk = true
				break
			}
		}
		Expect(foundOk).To(BeTrue(), "cookie-secret flag not found")
		Expect(foundFlag.Value).To(Equal(""), "cookie-secret default should be empty, not 'secret'")
	})

	When("the app is parsed with no arguments", func() {
		var (
			concurrency   int
			queueCapacity int
			hardTimeout   time.Duration
		)

		BeforeEach(func() {
			app := cli.NewApp()
			app.Flags = getFlags()
			app.Action = func(c *cli.Context) error {
				concurrency = c.GlobalInt("agent-schedule-concurrency")
				queueCapacity = c.GlobalInt("agent-schedule-queue-capacity")
				hardTimeout = c.GlobalDuration("agent-turn-hard-timeout")
				return nil
			}

			Expect(app.Run([]string{"simple_wiki"})).To(Succeed())
		})

		It("should default agent-schedule-concurrency to defaultAgentScheduleConcurrency", func() {
			Expect(concurrency).To(Equal(defaultAgentScheduleConcurrency))
		})

		It("should default agent-schedule-queue-capacity to defaultAgentScheduleQueueCapacity", func() {
			Expect(queueCapacity).To(Equal(defaultAgentScheduleQueueCapacity))
		})

		It("should default agent-turn-hard-timeout to defaultAgentTurnHardTimeout", func() {
			Expect(hardTimeout).To(Equal(wikiserver.DefaultAgentTurnHardTimeout))
		})
	})
})

var _ = Describe("createSite", func() {
	var tmpDir string

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "simple_wiki_createsite_test")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		_ = os.RemoveAll(tmpDir)
	})

	newContext := func(cookieSecret string) *cli.Context {
		flagSet := flag.NewFlagSet("test", flag.ContinueOnError)
		flagSet.String("data", tmpDir, "")
		flagSet.String("cookie-secret", cookieSecret, "")
		flagSet.String("css", "", "")
		flagSet.String("default-page", "home", "")
		flagSet.Int("debounce", 0, "")
		flagSet.Bool("debug", false, "")
		flagSet.Bool("block-file-uploads", false, "")
		flagSet.Uint("max-upload-mb", 10, "")
		flagSet.Uint("max-document-length", 10000, "")
		flagSet.Duration("agent-turn-hard-timeout", 25*time.Minute, "")
		return cli.NewContext(nil, flagSet, nil)
	}

	When("no cookie-secret is provided", func() {
		It("should create a site with a generated random secret", func() {
			site, err := createSite(newContext(""))
			Expect(err).NotTo(HaveOccurred())
			Expect(site).NotTo(BeNil())
			Expect(site.SessionStore).NotTo(BeNil())
			Expect(site.PathToData).To(Equal(tmpDir))
		})
	})

	When("an explicit cookie-secret is provided", func() {
		It("should create a site using that secret", func() {
			site, err := createSite(newContext("explicit-test-secret"))
			Expect(err).NotTo(HaveOccurred())
			Expect(site).NotTo(BeNil())
			Expect(site.SessionStore).NotTo(BeNil())
			Expect(site.PathToData).To(Equal(tmpDir))
		})
	})

	When("the CSS file does not exist", func() {
		var err error

		BeforeEach(func() {
			flagSet := flag.NewFlagSet("test", flag.ContinueOnError)
			flagSet.String("data", tmpDir, "")
			flagSet.String("cookie-secret", "test-secret", "")
			flagSet.String("css", "/nonexistent/path/custom.css", "")
			flagSet.String("default-page", "home", "")
			flagSet.Int("debounce", 0, "")
			flagSet.Bool("debug", false, "")
			flagSet.Bool("block-file-uploads", false, "")
			flagSet.Uint("max-upload-mb", 10, "")
			flagSet.Uint("max-document-length", 10000, "")
			ctx := cli.NewContext(nil, flagSet, nil)
			_, err = createSite(ctx)
		})

		It("should return an error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should mention the CSS file in the error", func() {
			Expect(err.Error()).To(ContainSubstring("custom.css"))
		})
	})
})

var _ = Describe("getCommitHash", func() {
	var savedCommit string

	BeforeEach(func() {
		savedCommit = commit
		DeferCleanup(func() { commit = savedCommit })
	})

	setPath := func(newPath string) {
		original := os.Getenv("PATH")
		Expect(os.Setenv("PATH", newPath)).To(Succeed())
		DeferCleanup(func() { Expect(os.Setenv("PATH", original)).To(Succeed()) })
	}

	When("commit was set at build time (not 'n/a')", func() {
		BeforeEach(func() {
			commit = "deadbeef1234"
		})

		It("should return the build-time commit value without invoking git", func() {
			Expect(getCommitHash()).To(Equal("deadbeef1234"))
		})
	})

	When("commit is 'n/a' and git is not in PATH", func() {
		BeforeEach(func() {
			commit = "n/a"
			setPath("")
		})

		It("should return 'dev'", func() {
			Expect(getCommitHash()).To(Equal("dev"))
		})
	})

	When("commit is 'n/a' and git is found but rev-parse fails", func() {
		var tmpDir string

		BeforeEach(func() {
			commit = "n/a"
			var err error
			tmpDir, err = os.MkdirTemp("", "git_test_*")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { Expect(os.RemoveAll(tmpDir)).To(Succeed()) })

			fakeGit := filepath.Join(tmpDir, "git")
			err = os.WriteFile(fakeGit, []byte("#!/bin/sh\nexit 1\n"), 0755)
			Expect(err).NotTo(HaveOccurred())

			setPath(tmpDir)
		})

		It("should return 'dev'", func() {
			Expect(getCommitHash()).To(Equal("dev"))
		})
	})

	When("commit is 'n/a' and git rev-parse succeeds", func() {
		var tmpDir string

		BeforeEach(func() {
			commit = "n/a"
			var err error
			tmpDir, err = os.MkdirTemp("", "git_test_*")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { Expect(os.RemoveAll(tmpDir)).To(Succeed()) })

			fakeGit := filepath.Join(tmpDir, "git")
			err = os.WriteFile(fakeGit, []byte("#!/bin/sh\necho 'abcdef1234567890abcdef1234567890abcdef12'\n"), 0755)
			Expect(err).NotTo(HaveOccurred())

			setPath(tmpDir)
		})

		It("should return the trimmed output from git", func() {
			Expect(getCommitHash()).To(Equal("abcdef1234567890abcdef1234567890abcdef12"))
		})
	})
})

var _ = Describe("setupServer", func() {
	var tmpDir string
	var origDetectFn func(context.Context) *tailscale.Status

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "simple_wiki_setupserver_test")
		Expect(err).NotTo(HaveOccurred())
		origDetectFn = detectTailscaleFn
	})

	AfterEach(func() {
		detectTailscaleFn = origDetectFn
		_ = os.RemoveAll(tmpDir)
	})

	// newSetupServerContext builds a cli.Context with all flags that setupServer
	// and createSite access.  tailscaleServe selects ModeTailscaleServe vs
	// ModeFullTLS; tlsPort is only meaningful for ModeFullTLS.
	newSetupServerContext := func(tailscaleServe bool, tlsPort int) *cli.Context {
		flagSet := flag.NewFlagSet("test", flag.ContinueOnError)
		// createSite flags
		flagSet.String("data", tmpDir, "")
		flagSet.String("cookie-secret", "test-secret", "")
		flagSet.String("css", "", "")
		flagSet.String("default-page", "home", "")
		flagSet.Int("debounce", 0, "")
		flagSet.Bool("debug", false, "")
		flagSet.Bool("block-file-uploads", false, "")
		flagSet.Uint("max-upload-mb", 10, "")
		flagSet.Uint("max-document-length", 10000, "")
		flagSet.Duration("agent-turn-hard-timeout", 25*time.Minute, "")
		flagSet.Int("agent-schedule-concurrency", 2, "")
		flagSet.Int("agent-schedule-queue-capacity", 256, "")
		flagSet.String("chat-persona", "Assistant", "")
		// setupServer-specific flags
		flagSet.String("host", "127.0.0.1", "")
		flagSet.Int("port", 0, "")
		flagSet.Int("tls-port", tlsPort, "")
		flagSet.Bool("tailscale-serve", tailscaleServe, "")
		flagSet.Bool("force-redirect-tailnet-https", false, "")
		flagSet.Bool("trust-test-identity-headers", false, "")
		flagSet.Var(&cli.StringSlice{}, "agent-tag", "")
		return cli.NewContext(nil, flagSet, nil)
	}

	closeTailscaleResult := func(result *bootstrap.ServerResult, telemetryCleanup func()) {
		if telemetryCleanup != nil {
			telemetryCleanup()
		}
		if result == nil {
			return
		}
		if result.Cleanup != nil {
			result.Cleanup()
		}
		if result.RedirectServer != nil {
			_ = result.RedirectServer.Close()
		}
		if result.MainListener != nil {
			_ = result.MainListener.Close()
		}
	}

	When("Tailscale is available and tailscale-serve=true (ModeTailscaleServe)", func() {
		var result *bootstrap.ServerResult
		var telemetryCleanup func()

		BeforeEach(func() {
			detectTailscaleFn = func(_ context.Context) *tailscale.Status {
				return &tailscale.Status{Available: true, DNSName: "wiki.fake.ts.net"}
			}
			var err error
			result, telemetryCleanup, err = setupServer(newSetupServerContext(true, 0))
			Expect(err).NotTo(HaveOccurred())
		})

		AfterEach(func() { closeTailscaleResult(result, telemetryCleanup) })

		It("returns a non-nil ServerResult", func() {
			Expect(result).NotTo(BeNil())
		})

		It("returns a non-nil MainListener", func() {
			Expect(result.MainListener).NotTo(BeNil())
		})
	})

	When("Tailscale is available and tailscale-serve=false (ModeFullTLS)", func() {
		var result *bootstrap.ServerResult
		var telemetryCleanup func()

		BeforeEach(func() {
			detectTailscaleFn = func(_ context.Context) *tailscale.Status {
				return &tailscale.Status{Available: true, DNSName: "wiki.fake.ts.net"}
			}
			var err error
			result, telemetryCleanup, err = setupServer(newSetupServerContext(false, 44444))
			Expect(err).NotTo(HaveOccurred())
		})

		AfterEach(func() { closeTailscaleResult(result, telemetryCleanup) })

		It("returns a non-nil ServerResult with a redirect server", func() {
			Expect(result).NotTo(BeNil())
			Expect(result.RedirectServer).NotTo(BeNil())
		})

		It("returns a non-nil MainListener", func() {
			Expect(result.MainListener).NotTo(BeNil())
		})
	})

	When("trust-test-identity-headers=true even when Tailscale is available", func() {
		var result *bootstrap.ServerResult
		var telemetryCleanup func()
		var detectCalled bool

		BeforeEach(func() {
			detectCalled = false
			detectTailscaleFn = func(_ context.Context) *tailscale.Status {
				detectCalled = true
				return &tailscale.Status{Available: true, DNSName: "wiki.fake.ts.net"}
			}
			ctx := newSetupServerContext(false, 44445)
			Expect(ctx.GlobalSet("trust-test-identity-headers", "true")).To(Succeed())
			var err error
			result, telemetryCleanup, err = setupServer(ctx)
			Expect(err).NotTo(HaveOccurred())
		})

		AfterEach(func() { closeTailscaleResult(result, telemetryCleanup) })

		It("should not probe Tailscale", func() {
			Expect(detectCalled).To(BeFalse())
		})

		It("should run in plain HTTP mode without a redirect server", func() {
			Expect(result.RedirectServer).To(BeNil())
		})
	})
})
