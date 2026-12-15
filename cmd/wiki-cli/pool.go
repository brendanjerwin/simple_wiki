package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	mathrand "math/rand/v2"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	acp "github.com/coder/acp-go-sdk"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	cli "gopkg.in/urfave/cli.v1"
)

// flagA2AAgentName is the CLI flag name for the A2A agent display name,
// shared by the flag registration and all lookup sites.
const flagA2AAgentName = "a2a-agent-name"

const (
	defaultVersionCheckIntervalMinutes = 5
)

// poolDaemon hosts the scheduled-turn worker loop and optional inbound A2A
// JSON-RPC gateway until those workloads migrate to direct AG-UI in Step 6.
// Interactive page chat has moved exclusively to `wiki-cli acp-adapter` + the
// server's AG-UI RoomHub.
type poolDaemon struct {
	wikiURL    string
	agentPath  string
	useSystemd bool

	scheduledTurns      sync.WaitGroup
	scheduledTurnRunner func(context.Context, *apiv1.ScheduledTurnRequest) (apiv1.ScheduleStatus, string, int32, int32)

	// a2aEphemeralSpawner is the injectable seam for spawning one-shot ACP
	// agents (tests stub it; nil = real spawn via spawnEphemeralAgent).
	a2aEphemeralSpawner func(ctx context.Context, client acp.Client, unitPrefix, label string) (*ephemeralAgent, error)

	// a2a, when non-nil, serves the A2A JSON-RPC one-shot task surface.
	// nil = disabled.
	a2a *a2aServer

	// Self-repair: periodically checks whether the wiki server is running a
	// different commit and, if so, drains and exits so the bootstrapper
	// self-updates wiki-cli.
	versionCheckInterval time.Duration
	versionMismatch      func() bool
	restartRequested     atomic.Bool

	// backgroundTaskDrainTimeout is how long executeScheduledTurn waits for
	// the agent process to exit naturally after the foreground turn completes.
	backgroundTaskDrainTimeout time.Duration

	// backgroundTaskDrainer is the injectable seam used by tests to replace the
	// default drainBackgroundTasks implementation.
	backgroundTaskDrainer func(ctx context.Context, done <-chan struct{}) (apiv1.ScheduleStatus, string)

	// scheduledTurnSpawnFn is the injectable seam for spawnEphemeralForScheduledTurn.
	scheduledTurnSpawnFn func(ctx context.Context, page, requestID string, maxTurns int32, allowedTools []string, cancelTurn context.CancelFunc) (*scheduledEphemeralConnection, func(), error)

	// subscribeResponseHeaderTimeout bounds how long stream subscription
	// establishment waits for HTTP response headers before failing so the
	// reconnect loop engages. Zero uses subscribeResponseHeaderTimeoutSeconds.
	subscribeResponseHeaderTimeout time.Duration

	// reconnectJitterFn and reconnectSleepFn are injectable seams for
	// deterministic backoff/jitter testing. nil uses math/rand/v2 and time.NewTimer.
	reconnectJitterFn func() float64
	reconnectSleepFn  func(context.Context, time.Duration) error
}

// buildA2AFlags returns the --a2a-* flags for the pool command.
func buildA2AFlags() []cli.Flag {
	return []cli.Flag{
		cli.IntFlag{
			Name:  "a2a-port",
			Value: 0,
			Usage: "Serve A2A one-shot tasks on this port (0 disables the A2A server)",
		},
		cli.StringFlag{
			Name:  "a2a-bind",
			Value: "0.0.0.0",
			Usage: "Bind address for the A2A server",
		},
		cli.StringFlag{
			Name:  "a2a-public-url",
			Usage: "Public A2A URL advertised in the agent card (e.g. gateway route URL)",
		},
		cli.StringFlag{
			Name:  flagA2AAgentName,
			Usage: "Agent name for the A2A card and skill ids (deployment config; never hard-code a personal assistant's name in code)",
		},
		cli.StringFlag{
			Name:  "a2a-trusted-proxy-header",
			Value: trustedProxySecretHeader,
			Usage: "Header a trusted reverse proxy sets with the shared secret (must match the proxy CR's identity.secretHeader)",
		},
		cli.StringFlag{
			Name:   "a2a-state-path",
			EnvVar: "WIKI_CLI_A2A_STATE_PATH",
			Usage:  "JSON file persisting A2A task results across restarts (e.g. <binary dir>/a2a-tasks.json; empty = memory-only)",
		},
		cli.StringFlag{
			Name:  "a2a-tls-cert",
			Usage: "TLS certificate for the A2A server (empty = plain HTTP; requires --a2a-tls-key)",
		},
		cli.StringFlag{
			Name:  "a2a-tls-key",
			Usage: "TLS key for the A2A server (empty = plain HTTP; requires --a2a-tls-cert)",
		},
		cli.DurationFlag{
			Name:  "a2a-task-timeout",
			Value: defaultA2ATaskTimeout,
			Usage: "Maximum wall-clock time for one A2A task",
		},
		cli.DurationFlag{
			Name:  "a2a-max-task-timeout",
			Value: defaultA2AMaxTaskTimeout,
			Usage: "Ceiling for per-task metadata timeout overrides (a2a_task_timeout_seconds)",
		},
		cli.IntFlag{
			Name:  "a2a-max-tasks",
			Value: defaultA2AMaxTasks,
			Usage: "Maximum in-memory A2A tasks before evicting oldest terminal tasks",
		},
	}
}

func buildPoolCommand(urlFlag cli.StringFlag) cli.Command {
	return cli.Command{
		Name:  "pool",
		Usage: "Run the scheduled-turn worker and optional A2A gateway via ACP",
		Description: `Runs the background worker daemon for scheduled wiki agent turns and the
optional inbound A2A JSON-RPC gateway using the Agent Client Protocol (ACP).

Interactive page chat is served directly over AG-UI via 'wiki-cli acp-adapter'.`,
		Flags: append([]cli.Flag{
			urlFlag,
			cli.StringFlag{
				Name:  "agent-path",
				Usage: "Path to ACP-compatible agent binary (required)",
			},
			cli.BoolFlag{
				Name:  "no-systemd",
				Usage: "Disable systemd integration even when available",
			},
			// Deprecated interactive-chat flags accepted as no-ops so existing
			// systemd unit files continue starting cleanly during the transition.
			cli.IntFlag{Name: "max-instances", Hidden: true},
			cli.DurationFlag{Name: "idle-timeout", Hidden: true},
			cli.DurationFlag{Name: "max-instance-age", Hidden: true},
			cli.DurationFlag{Name: "permission-pending-timeout", Hidden: true},
			cli.StringFlag{Name: "agui-agents-config", Hidden: true},
		}, buildA2AFlags()...),
		Action: func(c *cli.Context) error {
			return runPoolAction(c)
		},
	}
}

func runPoolAction(c *cli.Context) error {
	normalizedURL, err := normalizeBaseURL(c.String("url"))
	if err != nil {
		return fmt.Errorf("invalid base URL: %w", err)
	}

	useSystemd := isSystemdAvailable() && !c.Bool("no-systemd")
	if useSystemd {
		slog.Info("systemd detected, agent processes will be spawned as transient units", logKeyAction, "startup")
	} else {
		slog.Info("systemd not available or disabled, using direct process management", logKeyAction, "startup")
	}

	agentPath := c.String("agent-path")
	if agentPath == "" {
		return errors.New("--agent-path is required: provide the path to an ACP-compatible agent binary")
	}

	d := &poolDaemon{
		wikiURL:              normalizedURL,
		agentPath:            agentPath,
		useSystemd:           useSystemd,
		versionCheckInterval: defaultVersionCheckIntervalMinutes * time.Minute,
	}

	if port := c.Int("a2a-port"); port > 0 {
		cfg := a2aServerConfig{
			Port:           port,
			Bind:           c.String("a2a-bind"),
			PublicURL:      c.String("a2a-public-url"),
			AgentName:      c.String(flagA2AAgentName),
			ChatPersona:    os.Getenv("WIKI_CHAT_PERSONA"),
			BearerToken:    os.Getenv("WIKI_CLI_A2A_BEARER_TOKEN"),
			ProxySecret:    os.Getenv("WIKI_CLI_A2A_TRUSTED_PROXY_SECRET"),
			ProxyHeader:    c.String("a2a-trusted-proxy-header"),
			StatePath:      c.String("a2a-state-path"),
			TLSCertPath:    c.String("a2a-tls-cert"),
			TLSKeyPath:     c.String("a2a-tls-key"),
			TaskTimeout:    c.Duration("a2a-task-timeout"),
			MaxTaskTimeout: c.Duration("a2a-max-task-timeout"),
			MaxTasks:       c.Int("a2a-max-tasks"),
		}
		server, err := newA2AServer(cfg, d)
		if err != nil {
			return fmt.Errorf("invalid a2a config: %w", err)
		}
		d.a2a = server
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return d.run(ctx)
}

// run starts the scheduled-turn subscriber, version watcher, and optional A2A
// server, then waits for context cancellation and drains cleanly.
func (d *poolDaemon) run(ctx context.Context) error {
	slog.Info("pool daemon starting (scheduled turns + A2A)",
		"wiki", d.wikiURL,
		logKeyAction, "startup")

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	go d.runScheduledTurnLoop(ctx)
	go d.watchVersion(ctx, cancel)

	if d.a2a != nil {
		go func() {
			err := d.a2a.serve(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Error("a2a server failed", logKeyError, err, logKeyAction, "a2a_serve_failed")
				cancel()
			}
		}()
	}

	<-ctx.Done()
	return d.finishShutdown()
}

func (d *poolDaemon) nextReconnectJitter() float64 {
	if d.reconnectJitterFn != nil {
		return d.reconnectJitterFn()
	}
	return mathrand.Float64()
}

func (d *poolDaemon) sleepReconnect(ctx context.Context, delay time.Duration) error {
	if d.reconnectSleepFn != nil {
		return d.reconnectSleepFn(ctx, delay)
	}
	return sleepWithTimer(ctx, delay)
}

func sleepWithTimer(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// finishShutdown drains scheduled turns and returns a version-mismatch error
// when watchVersion requested a restart so the bootstrapper self-updates
// wiki-cli; otherwise nil.
func (d *poolDaemon) finishShutdown() error {
	d.waitForScheduledTurns()
	if d.restartRequested.Load() {
		// Text contains "version mismatch" so the wiki-cli bootstrapper's
		// self-update path re-downloads the latest binary on exit.
		return errors.New("version mismatch: wiki server updated; exiting for self-update")
	}
	return nil
}

// watchVersion periodically checks whether the wiki server reports a different
// commit than this binary. On a confirmed mismatch it records a restart request
// and cancels the daemon context so run() drains and exits for self-update.
func (d *poolDaemon) watchVersion(ctx context.Context, cancel context.CancelFunc) {
	interval := d.versionCheckInterval
	if interval <= 0 {
		interval = defaultVersionCheckIntervalMinutes * time.Minute
	}

	check := d.versionMismatch
	if check == nil {
		check = func() bool { return serverVersionMismatch(d.wikiURL) }
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if check() {
				slog.Warn("pool: wiki server version changed; draining and exiting for self-update (version mismatch)",
					logKeyAction, "version_restart")
				d.restartRequested.Store(true)
				cancel()
				return
			}
		}
	}
}

// initializeACPSession creates an ACP session with the wiki MCP server configured.
func (d *poolDaemon) initializeACPSession(ctx context.Context, conn *acp.ClientSideConnection, page string) (acp.NewSessionResponse, error) {
	wikiCLIBin, execErr := os.Executable()
	if execErr != nil {
		return acp.NewSessionResponse{}, fmt.Errorf("failed to find wiki-cli binary: %w", execErr)
	}

	cwd, _ := os.Getwd()

	sess, err := conn.NewSession(ctx, acp.NewSessionRequest{
		Cwd: cwd,
		McpServers: []acp.McpServer{{
			Stdio: &acp.McpServerStdio{
				Name:    "wiki",
				Command: wikiCLIBin,
				Args:    []string{"mcp", "--url", d.wikiURL},
				Env:     []acp.EnvVariable{},
			},
		}},
	})
	if err != nil {
		return acp.NewSessionResponse{}, fmt.Errorf("ACP session creation failed for page %q: %w", page, err)
	}

	return sess, nil
}
