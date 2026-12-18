//revive:disable:dot-imports
package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cli "gopkg.in/urfave/cli.v1"
)

var _ = Describe("buildPoolCommand", func() {
	var cmd cli.Command

	BeforeEach(func() {
		cmd = buildPoolCommand(cli.StringFlag{
			Name:  "url, u",
			Value: "http://localhost:8050",
		})
	})

	It("should have name pool, usage, and action", func() {
		Expect(cmd.Name).To(Equal("pool"))
		Expect(cmd.Usage).NotTo(BeEmpty())
		Expect(cmd.Action).NotTo(BeNil())
	})

	When("inspecting the flags", func() {
		var flagNames []string

		BeforeEach(func() {
			flagNames = make([]string, 0, len(cmd.Flags))
			for _, f := range cmd.Flags {
				flagNames = append(flagNames, f.GetName())
			}
		})

		It("should include core pool and A2A flags", func() {
			Expect(flagNames).To(ContainElement("url, u"))
			Expect(flagNames).To(ContainElement("agent-path"))
			Expect(flagNames).To(ContainElement("no-systemd"))
			Expect(flagNames).To(ContainElement("a2a-port"))
		})

		It("should retain deprecated chat flags as hidden no-ops for systemd compatibility", func() {
			Expect(flagNames).To(ContainElement("max-instances"))
			Expect(flagNames).To(ContainElement("idle-timeout"))
			Expect(flagNames).To(ContainElement("max-instance-age"))
			Expect(flagNames).To(ContainElement("permission-pending-timeout"))
			Expect(flagNames).To(ContainElement("agui-agents-config"))
		})
	})

	When("invoked with invalid flags", func() {
		var app *cli.App

		BeforeEach(func() {
			app = cli.NewApp()
			app.Commands = []cli.Command{cmd}
		})

		It("should reject a missing --agent-path", func() {
			err := app.Run([]string{"wiki-cli", "pool", "--url", "http://localhost:8050"})
			Expect(err).To(MatchError(ContainSubstring("--agent-path is required")))
		})

		It("should reject an invalid --url", func() {
			err := app.Run([]string{"wiki-cli", "pool", "--url", "://bad-url", "--agent-path", "/bin/true"})
			Expect(err).To(MatchError(ContainSubstring("invalid base URL")))
		})

		It("should reject an invalid A2A config when --a2a-tls-cert is set without --a2a-tls-key", func() {
			err := app.Run([]string{"wiki-cli", "pool", "--url", "http://localhost:8050", "--agent-path", "/bin/true", "--a2a-port", "18099", "--a2a-tls-cert", "/tmp/only-cert"})
			Expect(err).To(MatchError(ContainSubstring("invalid a2a config")))
		})
	})
})

var _ = Describe("serverVersionMismatch", func() {
	var (
		server      *httptest.Server
		savedCommit string
		result      bool
	)

	BeforeEach(func() {
		savedCommit = commit
	})

	AfterEach(func() {
		commit = savedCommit
		if server != nil {
			server.Close()
			server = nil
		}
	})

	When("the server reports the same commit", func() {
		BeforeEach(func() {
			commit = "abc123def456abc123def456"
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"commit":"abc123def456abc123def456"}`))
			}))
			result = serverVersionMismatch(server.URL)
		})

		It("should report no mismatch", func() {
			Expect(result).To(BeFalse())
		})
	})

	When("the server reports a different commit", func() {
		BeforeEach(func() {
			commit = "abc123def456abc123def456"
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"commit":"ffffffffffffffffffffffff"}`))
			}))
			result = serverVersionMismatch(server.URL)
		})

		It("should report a mismatch", func() {
			Expect(result).To(BeTrue())
		})
	})

	When("this is a dev build", func() {
		BeforeEach(func() {
			commit = "dev"
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"commit":"ffffffffffffffffffffffff"}`))
			}))
			result = serverVersionMismatch(server.URL)
		})

		It("should never report a mismatch", func() {
			Expect(result).To(BeFalse())
		})
	})

	When("the server is unreachable", func() {
		BeforeEach(func() {
			commit = "abc123def456abc123def456"
			result = serverVersionMismatch("http://127.0.0.1:0")
		})

		It("should not report a mismatch (no spurious restart)", func() {
			Expect(result).To(BeFalse())
		})
	})
})

var _ = Describe("poolDaemon.watchVersion", func() {
	When("the version check reports a mismatch", func() {
		var (
			d         *poolDaemon
			cancelled bool
		)

		BeforeEach(func() {
			d = &poolDaemon{
				versionCheckInterval: time.Millisecond,
				versionMismatch:      func() bool { return true },
			}
			ctx, cancel := context.WithCancel(context.Background())
			recordingCancel := func() {
				cancelled = true
				cancel()
			}
			d.watchVersion(ctx, recordingCancel)
		})

		It("should request a restart and cancel the daemon context", func() {
			Expect(d.restartRequested.Load()).To(BeTrue())
			Expect(cancelled).To(BeTrue())
		})
	})

	When("the context is cancelled before any mismatch", func() {
		var d *poolDaemon

		BeforeEach(func() {
			d = &poolDaemon{
				versionCheckInterval: time.Hour,
				versionMismatch:      func() bool { return false },
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			d.watchVersion(ctx, cancel)
		})

		It("should not request a restart", func() {
			Expect(d.restartRequested.Load()).To(BeFalse())
		})
	})
})

var _ = Describe("poolDaemon.finishShutdown", func() {
	When("a restart was requested by the version watcher", func() {
		var err error

		BeforeEach(func() {
			d := &poolDaemon{}
			d.restartRequested.Store(true)
			err = d.finishShutdown()
		})

		It("should return an error containing 'version mismatch' for the bootstrapper", func() {
			Expect(err).To(MatchError(ContainSubstring("version mismatch")))
		})
	})

	When("no restart was requested", func() {
		var err error

		BeforeEach(func() {
			d := &poolDaemon{}
			err = d.finishShutdown()
		})

		It("should return nil", func() {
			Expect(err).NotTo(HaveOccurred())
		})
	})
})

var _ = Describe("poolDaemon.run", func() {
	When("the context is cancelled", func() {
		var runErr error

		BeforeEach(func() {
			d := &poolDaemon{
				wikiURL:              "http://127.0.0.1:0",
				versionCheckInterval: time.Hour,
				versionMismatch:      func() bool { return false },
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			runErr = d.run(ctx)
		})

		It("should exit cleanly without error", func() {
			Expect(runErr).NotTo(HaveOccurred())
		})
	})

	When("watchVersion triggers a self-update restart", func() {
		var runErr error

		BeforeEach(func() {
			d := &poolDaemon{
				wikiURL:              "http://127.0.0.1:0",
				versionCheckInterval: time.Millisecond,
				versionMismatch:      func() bool { return true },
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			runErr = d.run(ctx)
		})

		It("should exit with a version mismatch error", func() {
			Expect(runErr).To(MatchError(ContainSubstring("version mismatch")))
		})
	})

	When("an attached A2A server fails to bind", func() {
		var runErr error

		BeforeEach(func() {
			d := &poolDaemon{
				wikiURL:              "http://127.0.0.1:0",
				versionCheckInterval: time.Hour,
				versionMismatch:      func() bool { return false },
			}
			srv, err := newA2AServer(a2aServerConfig{
				Port:        1,
				Bind:        "256.256.256.256",
				BearerToken: "test-token",
			}, d)
			Expect(err).NotTo(HaveOccurred())
			d.a2a = srv

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			runErr = d.run(ctx)
		})

		It("should cancel the daemon and exit cleanly", func() {
			Expect(runErr).NotTo(HaveOccurred())
		})
	})
})
