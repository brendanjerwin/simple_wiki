package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/brendanjerwin/simple_wiki/internal/bootstrap"
	"github.com/brendanjerwin/simple_wiki/internal/observability"
	"github.com/brendanjerwin/simple_wiki/internal/syspage"
	"github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/jcelliott/lumber"

	cli "gopkg.in/urfave/cli.v1"
)

var (
	commit    = "n/a"
	buildTime = ""
	logger    *lumber.ConsoleLogger
	telemetry *observability.TelemetryProvider
)

// getCommitHash retrieves the current git commit hash.
// If git is not available or not in a git repository, returns the default commit value.
func getCommitHash() string {
	if commit != "n/a" {
		// If commit was set at build time, use that
		return commit
	}

	// Try to get commit from git
	gitPath, err := exec.LookPath("git")
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "git not found, using 'dev' as commit hash: %v\n", err)
		return "dev"
	}

	cmd := exec.Command(gitPath, "rev-parse", "HEAD")
	output, err := cmd.Output()
	if err != nil {
		return "dev"
	}

	return strings.TrimSpace(string(output))
}

// getBuildTime returns the build time.
// If running in development (via go run), returns the current time.
// Otherwise, returns the compiled time set via ldflags.
func getBuildTime() time.Time {
	if buildTime != "" {
		// If buildTime was set at build time, parse and use that
		if t, err := time.Parse(time.RFC3339, buildTime); err == nil {
			return t
		}
	}

	// Fallback to current time (development mode)
	return time.Now()
}

var app *cli.App

// generateRandomCookieSecret generates a cryptographically random 32-byte secret
// encoded as a hex string. reader is the source of randomness; pass rand.Reader
// in production code.
func generateRandomCookieSecret(reader io.Reader) (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(reader, b); err != nil {
		return "", fmt.Errorf("failed to generate random cookie secret: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// resolveCookieSecret returns the provided secret unchanged when non-empty.
// When provided is empty it generates a random secret using crypto/rand and
// returns generated=true.
func resolveCookieSecret(provided string) (secret string, generated bool, err error) {
	if provided != "" {
		return provided, false, nil
	}
	secret, err = generateRandomCookieSecret(rand.Reader)
	if err != nil {
		return "", false, err
	}
	return secret, true, nil
}

func createSite(c *cli.Context) (*server.Site, error) {
	pathToData := c.GlobalString("data")
	if err := os.MkdirAll(pathToData, 0o755); err != nil {
		return nil, err
	}

	if c.GlobalBool("debug") {
		logger = makeDebugLogger()
	} else {
		logger = makeProductionLogger()
	}

	logger.Info("Starting simple_wiki server...")

	cookieSecret, generated, err := resolveCookieSecret(c.GlobalString("cookie-secret"))
	if err != nil {
		return nil, err
	}
	if generated {
		logger.Warn("No --cookie-secret provided; a random secret was generated. Sessions will not persist across restarts. Set --cookie-secret to a persistent value to maintain sessions across restarts.")
	}

	site, err := server.NewSite(
		pathToData,
		c.GlobalString("default-page"),
		c.GlobalInt("debounce"),
		cookieSecret,
		logger,
	)
	if err != nil {
		return nil, err
	}

	if err := site.LoadCustomCSS(c.GlobalString("css")); err != nil {
		return nil, err
	}

	site.Fileuploads = !c.GlobalBool("block-file-uploads")
	site.MaxUploadSize = c.GlobalUint("max-upload-mb")
	site.MaxDocumentSize = c.GlobalUint("max-document-length")
	site.ChatPersona = c.GlobalString("chat-persona")
	site.AgentConfigPath = c.GlobalString("agent-config")
	site.AgentScheduleConcurrency = c.GlobalInt("agent-schedule-concurrency")
	site.AgentScheduleQueueCap = c.GlobalInt("agent-schedule-queue-capacity")
	site.AgentTurnHardTimeout = c.GlobalDuration("agent-turn-hard-timeout")
	site.AgentTurnMaxTimeout = c.GlobalDuration("agent-turn-max-timeout")

	// Now that the CLI-supplied agent-schedule sizing is on the site, register
	// the AgentTurn queue and construct the AgentScheduler. LoadAll() runs
	// once initial indexing completes; the index-completion callback in
	// InitializeIndexing checks AgentScheduler != nil before invoking it.
	site.InitializeAgentScheduling()
	if err := site.AgentScheduler.LoadAll(); err != nil {
		logger.Warn("Failed to load agent schedules at startup: %v", err)
	}

	if err := syspage.Sync(site, logger); err != nil {
		logger.Warn("Failed to sync embedded system pages: %v", err)
	}

	return site, nil
}

func detectTailscale(ctx context.Context) *tailscale.Status {
	detector := tailscale.NewDetector()
	tsStatus, err := detector.Detect(ctx)
	if err != nil {
		logger.Warn("Error detecting Tailscale: %v", err)
		return &tailscale.Status{Available: false}
	}
	return tsStatus
}

// detectTailscaleFn is the function used by setupServer to probe Tailscale.
// Replaced in tests to exercise the Tailscale-aware code paths without a
// real Tailscale daemon.
var detectTailscaleFn = detectTailscale

func initializeTelemetry(actualCommit string) func() {
	var err error
	telemetry, err = observability.Initialize(context.Background(), actualCommit)
	if err != nil {
		logger.Warn("Failed to initialize OpenTelemetry: %v", err)
	} else if telemetry.IsEnabled() {
		logger.Info("OpenTelemetry instrumentation enabled")
	}

	// Return cleanup function
	return func() {
		if telemetry != nil && telemetry.IsEnabled() {
			logger.Info("Shutting down OpenTelemetry...")
			if shutdownErr := telemetry.Shutdown(context.Background()); shutdownErr != nil {
				logger.Warn("Error shutting down OpenTelemetry: %v", shutdownErr)
			}
		}
	}
}

const trustTestIdentityHeadersFlag = "trust-test-identity-headers"

func resolveTailscaleStatus(ctx context.Context, c *cli.Context) *tailscale.Status {
	if c.GlobalBool(trustTestIdentityHeadersFlag) {
		// E2E test mode always uses plain HTTP so --trust-test-identity-headers
		// is honored and tests never block on a host Tailscale daemon or bind TLS.
		return &tailscale.Status{Available: false}
	}
	return detectTailscaleFn(ctx)
}

func setupServer(c *cli.Context) (*bootstrap.ServerResult, func(), error) {
	site, err := createSite(c)
	if err != nil {
		return nil, nil, err
	}

	actualCommit := getCommitHash()

	// Initialize OpenTelemetry
	telemetryCleanup := initializeTelemetry(actualCommit)

	host := c.GlobalString("host")
	if host == "" {
		host = "0.0.0.0"
	}

	port := c.GlobalInt("port")
	tlsPort := c.GlobalInt("tls-port")
	if tlsPort == 0 {
		tlsPort = port + 1 // Default to adjacent port
	}

	tsStatus := resolveTailscaleStatus(context.Background(), c)
	mode := bootstrap.DetermineServerMode(tsStatus, c.GlobalBool("tailscale-serve"))

	logger.Info("Running simple_wiki server (commit %s)", actualCommit)

	httpAddr := fmt.Sprintf("%s:%d", host, port)
	buildTime := getBuildTime()
	agentTags := c.GlobalStringSlice("agent-tag")
	if len(agentTags) > 0 {
		logger.Info("Agent classification: callers from nodes with any of these Tailscale tags will be marked IsAgent=true: %v", agentTags)
	}

	var result *bootstrap.ServerResult
	switch mode {
	case bootstrap.ModePlainHTTP:
		result, err = bootstrap.SetupPlainHTTP(
			httpAddr, site, logger, actualCommit, buildTime,
			bootstrap.PlainHTTPOptions{
				TrustTestIdentityHeaders: c.GlobalBool(trustTestIdentityHeadersFlag),
			},
		)
	case bootstrap.ModeTailscaleServe:
		result, err = bootstrap.SetupTailscaleServe(bootstrap.TailscaleHTTPConfig{
			HTTPAddr:             httpAddr,
			TSDNSName:            tsStatus.DNSName,
			ForceRedirectToHTTPS: c.GlobalBool("force-redirect-tailnet-https"),
			Site:                 site,
			Logger:               logger,
			Commit:               actualCommit,
			BuildTime:            buildTime,
			AgentTags:            agentTags,
		})
	case bootstrap.ModeFullTLS:
		result, err = bootstrap.SetupFullTLS(bootstrap.TailscaleHTTPConfig{
			HTTPAddr:  httpAddr,
			TLSPort:   tlsPort,
			TSDNSName: tsStatus.DNSName,
			Site:      site,
			Logger:    logger,
			Commit:    actualCommit,
			BuildTime: buildTime,
			AgentTags: agentTags,
		})
	default:
		err = fmt.Errorf("unknown server mode: %v", mode)
	}

	if err != nil {
		telemetryCleanup()
		return nil, nil, err
	}

	return result, telemetryCleanup, nil
}

func main() {
	app = cli.NewApp()
	app.Name = "simple_wiki"
	app.Usage = "a simple wiki"
	app.Version = getCommitHash()
	app.Compiled = time.Now()
	app.Action = func(c *cli.Context) error {
		config, telemetryCleanup, err := setupServer(c)
		if err != nil {
			return err
		}
		defer telemetryCleanup()

		// Start the main server in a goroutine
		serverErr := make(chan error, 1)
		go func() {
			serverErr <- config.MainServer.Serve(config.MainListener)
		}()

		// Wait for shutdown signal or server error
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

		select {
		case err := <-serverErr:
			return err
		case sig := <-quit:
			logger.Info("Received signal %v, shutting down gracefully...", sig)
		}

		// Always run cleanup on exit, regardless of whether Shutdown times out.
		// Previously the cleanup was skipped when MainServer.Shutdown returned
		// context.DeadlineExceeded (the 30-second graceful-shutdown window),
		// which meant DrainPending never fired and scheduled-turn pending records
		// were lost on binary-swap restarts.
		if config.Cleanup != nil {
			defer config.Cleanup()
		}

		// Graceful shutdown with timeout
		ctx, cancel := context.WithTimeout(context.Background(), gracefulShutdownTimeout)
		defer cancel()

		// Shutdown redirect server first if it exists
		if config.RedirectServer != nil {
			if err := config.RedirectServer.Shutdown(ctx); err != nil {
				logger.Error("Error shutting down redirect server: %v", err)
			}
		}

		// Shutdown main server
		if err := config.MainServer.Shutdown(ctx); err != nil {
			logger.Error("Error shutting down main server: %v", err)
			return err
		}

		logger.Info("Server shutdown complete")
		return nil
	}
	app.Flags = getFlags()

	if err := app.Run(os.Args); err != nil {
		if logger != nil {
			logger.Error("Error running app: %v", err)
		} else {
			_, _ = fmt.Fprintf(os.Stderr, "Error running app: %v\n", err)
		}
		os.Exit(1)
	}
}

const (
	defaultHTTPPort                   = 8050
	defaultDebounce                   = 500
	defaultMaxUploadMB                = 100
	defaultMaxDocumentLength          = 100000000
	defaultAgentScheduleConcurrency   = 2
	defaultAgentScheduleQueueCapacity = 256

	// gracefulShutdownTimeout bounds the HTTP server's drains on shutdown.
	gracefulShutdownTimeout = 30 * time.Second
)

func getFlags() []cli.Flag {
	flags := []cli.Flag{
		cli.StringFlag{
			Name:  "data",
			Value: "data",
			Usage: "data folder to use",
		},
		cli.StringFlag{
			Name:  "host",
			Value: "",
			Usage: "host to use",
		},
		cli.IntFlag{
			Name:  "port,p",
			Value: defaultHTTPPort,
			Usage: "HTTP port to use",
		},
		cli.IntFlag{
			Name:  "tls-port",
			Value: 0,
			Usage: "TLS port for HTTPS when Tailscale is available (0 = auto: port+1)",
		},
		cli.BoolFlag{
			Name:  "tailscale-serve",
			Usage: "Let Tailscale Serve handle HTTPS (no local TLS listener)",
		},
		cli.BoolFlag{
			Name:  "force-redirect-tailnet-https",
			Usage: "Force redirect tailnet clients to HTTPS on the tailnet hostname",
		},
		cli.StringFlag{
			Name:  "css",
			Value: "",
			Usage: "use a custom CSS file",
		},
		cli.StringFlag{
			Name:  "default-page",
			Value: "home",
			Usage: "show default-page/read instead of editing (default: show random editing)",
		},
		cli.IntFlag{
			Name:  "debounce",
			Value: defaultDebounce,
			Usage: "debounce time for saving data, in milliseconds",
		},
		cli.StringFlag{
			Name:   "chat-persona",
			EnvVar: "WIKI_CHAT_PERSONA",
			Value:  "Assistant",
			Usage:  "display name for the chat AI persona (deployment config; instance-specific names come from env, not code)",
		},
		cli.StringFlag{
			Name:   "agent-config",
			EnvVar: "WIKI_AGENT_CONFIG",
			Value:  "",
			Usage:  "path to a JSON file listing AG-UI remote agents for the available-agents inventory (see issue #1276); missing file yields an inventory without remote agents",
		},
		cli.BoolFlag{
			Name:  "debug, d",
			Usage: "turn on debugging",
		},
		cli.StringFlag{
			Name:  "cookie-secret",
			Value: "",
			Usage: "random data to use for cookies; changing it will invalidate all sessions (if empty, a random secret is generated per startup)",
		},
		cli.BoolFlag{
			Name:  trustTestIdentityHeadersFlag,
			Usage: "trust Tailscale identity headers while running plain HTTP tests",
		},
	}
	flags = append(flags, uploadLimitFlags()...)
	flags = append(flags, agentScheduleFlags()...)
	flags = append(flags, identityFlags()...)
	return flags
}

// identityFlags returns flags that configure how callers are classified
// as agents vs humans for attribution purposes. See ChecklistService and
// ADR-0009 for context.
func identityFlags() []cli.Flag {
	return []cli.Flag{
		cli.StringSliceFlag{
			Name:  "agent-tag",
			Usage: "Tailscale node tag (e.g. 'tag:agent') whose nodes are classified as automated callers; repeatable",
		},
	}
}

// uploadLimitFlags returns the flags that govern upload size limits.
func uploadLimitFlags() []cli.Flag {
	return []cli.Flag{
		cli.BoolFlag{
			Name:  "block-file-uploads",
			Usage: "Block file uploads",
		},
		cli.UintFlag{
			Name:  "max-upload-mb",
			Value: defaultMaxUploadMB,
			Usage: "Largest file upload (in mb) allowed",
		},
		cli.UintFlag{
			Name:  "max-document-length",
			Value: defaultMaxDocumentLength,
			Usage: "Largest wiki page (in characters) allowed",
		},
	}
}

// agentScheduleFlags returns the flags that tune the scheduled-agent-turn
// machinery. Hoisted out of getFlags so that function stays under the linter's
// 75-line limit.
func agentScheduleFlags() []cli.Flag {
	return []cli.Flag{
		cli.IntFlag{
			Name:  "agent-schedule-concurrency",
			Value: defaultAgentScheduleConcurrency,
			Usage: "max concurrent scheduled-agent turns",
		},
		cli.IntFlag{
			Name:  "agent-schedule-queue-capacity",
			Value: defaultAgentScheduleQueueCapacity,
			Usage: "backlog capacity for scheduled-agent turns (queue is backpressure, not skip trigger)",
		},
		cli.DurationFlag{
			Name:  "agent-turn-hard-timeout",
			Value: server.DefaultAgentTurnHardTimeout,
			Usage: "wall-clock timeout for a scheduled-agent turn before the wiki records TIMEOUT",
		},
		cli.DurationFlag{
			Name:  "agent-turn-max-timeout",
			Value: server.DefaultAgentTurnMaxTimeout,
			Usage: "upper bound on per-schedule timeout_seconds; UpsertSchedule rejects values above this",
		},
	}
}

func makeDebugLogger() *lumber.ConsoleLogger {
	return lumber.NewConsoleLogger(lumber.TRACE)
}

func makeProductionLogger() *lumber.ConsoleLogger {
	return lumber.NewConsoleLogger(lumber.INFO)
}
