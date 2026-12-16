package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	acp "github.com/coder/acp-go-sdk"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/gen/go/api/v1/apiv1connect"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	cli "gopkg.in/urfave/cli.v1"
)

// flagA2AAgentName is the CLI flag name for the A2A agent display name,
// shared by the flag registration and all lookup sites.
const flagA2AAgentName = "a2a-agent-name"

const (
	defaultMaxInstances                    = 5
	defaultIdleTimeoutMinutes              = 30
	defaultMaxInstanceAgeHours             = 2
	defaultPermissionPendingTimeoutMinutes = 5
	defaultVersionCheckIntervalMinutes     = 5

	errTerminalAccessUnavailable = "terminal access not available"
	truncateLimitForLog          = 100
	truncateLimitForBridge       = 80

	// Structured log field keys.
	logKeyPage   = "page"
	logKeyAction = "action"
	logKeyError  = "error"
	logKeyTool   = "tool"

	// Structured log messages.
	logMsgStateTransitionError = "state transition error"

	// Turn outcome constants.
	turnOutcomeSuccess   = "success"
	turnOutcomeCancelled = "cancelled"
	turnOutcomeError     = "error"
)

// permissionRequestTimeout is the maximum time to wait for a user to respond
// to a permission request. After this duration the request is auto-denied so
// the agent is not stuck in PermissionPending state forever.
var permissionRequestTimeout = 5 * time.Minute

// chatAttachmentURLPattern matches inline image markdown produced by
// buildAttachmentMarkdown in the TypeScript frontend:
// ![alt text](/api/chat-attachments/<uuid>)
var chatAttachmentURLPattern = regexp.MustCompile(`!\[.*?\]\(/api/chat-attachments/([0-9a-f-]+)\)`)

const (
	// maxAttachmentsPerMessage is the maximum number of image attachments
	// forwarded to the agent per user message. Additional attachments are
	// dropped and logged to avoid overloading the agent context window.
	maxAttachmentsPerMessage = 5

	// maxAttachmentBytes is the maximum size in bytes of a single attachment
	// that will be forwarded to the agent. Larger attachments are dropped and
	// logged.
	maxAttachmentBytes = 5 * 1024 * 1024 // 5 MiB
)

// attachmentFetcher retrieves a chat attachment by ID.
// It is a subset of apiv1connect.ChatServiceClient used by buildPromptBlocks.
type attachmentFetcher interface {
	GetChatAttachment(context.Context, *apiv1.GetChatAttachmentRequest) (*apiv1.GetChatAttachmentResponse, error)
}

// InstanceState represents the lifecycle state of an agent instance.
type InstanceState int

const (
	StateSpawning          InstanceState = iota
	StateInitializing                    // handshake done, session being created
	StateBridgeConnecting                // subscribing to page messages
	StateIdle                            // bridge connected, waiting for user messages
	StatePrompting                       // Prompt call in progress
	StatePermissionPending               // waiting for user permission response
	StateStopping                        // being shut down
	StateDead                            // terminated
)

func (s InstanceState) String() string {
	switch s {
	case StateSpawning:
		return "Spawning"
	case StateInitializing:
		return "Initializing"
	case StateBridgeConnecting:
		return "BridgeConnecting"
	case StateIdle:
		return "Idle"
	case StatePrompting:
		return "Prompting"
	case StatePermissionPending:
		return "PermissionPending"
	case StateStopping:
		return "Stopping"
	case StateDead:
		return "Dead"
	default:
		return fmt.Sprintf("Unknown(%d)", int(s))
	}
}

// validTransitions defines the legal state transitions for an instance.
var validTransitions = map[InstanceState][]InstanceState{
	StateSpawning:          {StateInitializing, StateDead},
	StateInitializing:      {StateBridgeConnecting, StateDead},
	StateBridgeConnecting:  {StateIdle, StateDead},
	StateIdle:              {StatePrompting, StateStopping, StateDead},
	StatePrompting:         {StateIdle, StatePermissionPending, StateStopping, StateDead},
	StatePermissionPending: {StatePrompting, StateStopping, StateDead},
	StateStopping:          {StateDead},
	StateDead:              {},
}

// instanceEntry tracks a running agent instance for a page.
type instanceEntry struct {
	page             string
	agentID          string // agent inventory id this instance was spawned for
	agentDisplayName string // display name of the attached agent
	conn             acpAgent
	sessionID        acp.SessionId
	cancel           context.CancelFunc
	lastActive       time.Time
	createdAt        time.Time
	stateChangedAt   time.Time
	state            InstanceState
	mu               sync.Mutex
}

func (e *instanceEntry) touch() {
	e.mu.Lock()
	e.lastActive = time.Now()
	e.mu.Unlock()
}

func (e *instanceEntry) idleSince() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return time.Since(e.lastActive)
}

// age returns how long ago this instance was created.
func (e *instanceEntry) age() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return time.Since(e.createdAt)
}

// inStateSince returns how long the instance has been in its current state.
func (e *instanceEntry) inStateSince() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return time.Since(e.stateChangedAt)
}

// setState transitions the instance to a new state. It validates that the
// transition is legal according to validTransitions and logs the change.
// Must be called without e.mu held — it acquires the lock internally.
func (e *instanceEntry) setState(newState InstanceState) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.setStateLocked(newState)
}

// setStateLocked transitions the instance to a new state while the mutex is
// already held. It validates the transition and logs the change.
func (e *instanceEntry) setStateLocked(newState InstanceState) error {
	oldState := e.state
	allowed := validTransitions[oldState]

	for _, s := range allowed {
		if s == newState {
			e.state = newState
			e.stateChangedAt = time.Now()
			slog.Info("state transition", logKeyPage, e.page, "from_state", oldState.String(), "to_state", newState.String(), logKeyAction, "state_change")
			return nil
		}
	}

	return fmt.Errorf("[%s] invalid state transition: %s -> %s", e.page, oldState, newState)
}

// State returns the current state of the instance (thread-safe).
func (e *instanceEntry) State() InstanceState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

// poolDaemon manages per-page agent instances via ACP.
type poolDaemon struct {
	wikiURL                  string
	agentPath                string
	useSystemd               bool
	maxInstances             int
	idleTimeout              time.Duration
	maxInstanceAge           time.Duration
	permissionPendingTimeout time.Duration

	instances map[string]*instanceEntry
	mu        sync.Mutex

	scheduledTurns      sync.WaitGroup
	scheduledTurnRunner func(context.Context, *apiv1.ScheduledTurnRequest) (apiv1.ScheduleStatus, string, int32, int32)

	// a2aEphemeralSpawner is the injectable seam for spawning one-shot ACP
	// agents (tests stub it; nil = real spawn via spawnEphemeralAgent).
	a2aEphemeralSpawner func(ctx context.Context, client acp.Client, unitPrefix, label string) (*ephemeralAgent, error)

	// a2a, when non-nil, serves the A2A JSON-RPC one-shot task surface
	// alongside the wiki chat pool. nil = disabled.
	a2a *a2aServer

	// Self-repair: the long-running pool periodically checks whether the wiki
	// server is running a different commit and, if so, drains and exits so the
	// bootstrapper self-updates wiki-cli. versionCheckInterval defaults when
	// zero; versionMismatch is injectable for tests (defaults to a live check).
	versionCheckInterval time.Duration
	versionMismatch      func() bool
	restartRequested     atomic.Bool

	// backgroundTaskDrainTimeout is how long executeScheduledTurn waits for
	// the agent process to exit naturally after the foreground turn completes,
	// giving background sub-agents time to finish. Zero uses
	// defaultBackgroundTaskDrainTimeout.
	backgroundTaskDrainTimeout time.Duration

	// backgroundTaskDrainer is the injectable seam used by tests to replace the
	// default drainBackgroundTasks implementation. nil = use the default.
	backgroundTaskDrainer func(ctx context.Context, done <-chan struct{}) (apiv1.ScheduleStatus, string)

	// scheduledTurnSpawnFn is the injectable seam for spawnEphemeralForScheduledTurn.
	// nil = call the real spawnEphemeralForScheduledTurn.
	scheduledTurnSpawnFn func(ctx context.Context, page, requestID string, maxTurns int32, allowedTools []string, cancelTurn context.CancelFunc) (*scheduledEphemeralConnection, func(), error)

	// inventoryClient resolves per-page agent bindings and registers this
	// pool's descriptor with the server's agent inventory (issue #1276).
	// nil = real Connect client against d.wikiURL; tests inject fakes.
	inventoryClient agentInventoryClient

	// attachmentClient reports effective agent attachment and fetches recent
	// transcripts for hand-off to the server's chat buffer. nil = real Connect
	// client against d.wikiURL; tests inject fakes.
	attachmentClient agentAttachmentClient

	// poolAgentID is this pool's agent inventory id (server.LocalACPAgentID).
	poolAgentID string
	// poolAgentDisplayName is the persona display name advertised in the
	// inventory (persona flag value, defaulting to "Assistant").
	poolAgentDisplayName string
	// poolAgentRoute is the route reference for the registered agent
	// (the --agent-path value's binary name).
	poolAgentRoute string
	// poolInstanceID uniquely identifies this pool process so the server can
	// replace the descriptor registered by a previous pool run.
	poolInstanceID string

	// agUIBackends holds pool-side AG-UI backend configs keyed by agent id.
	// Populated from --agui-agents-config at startup.
	agUIBackends map[string]agUIBackendConfig

	// attachedAgents remembers the agent id the pool last successfully
	// attached per page, so a spawn can decide whether the transcript needs
	// hand-off to a different agent. Guarded by attachedMu.
	attachedMu     sync.Mutex
	attachedAgents map[string]string

	// subscribeResponseHeaderTimeout bounds how long stream subscription
	// establishment waits for HTTP response headers before failing so the
	// reconnect loop engages. Zero uses subscribeResponseHeaderTimeoutSeconds.
	subscribeResponseHeaderTimeout time.Duration

	// reconnectJitterFn and reconnectSleepFn are injectable seams for
	// deterministic backoff/jitter testing. nil uses math/rand/v2 and time.NewTimer.
	reconnectJitterFn func() float64
	reconnectSleepFn  func(context.Context, time.Duration) error
}

// defaultPoolAgentID mirrors server.LocalACPAgentID (the pool cannot import
// the server package).
const defaultPoolAgentID = "local-acp"

// defaultPoolAgentDisplayName is the display name used when no persona is
// configured for the pool.
const defaultPoolAgentDisplayName = "Assistant"

// agentInventoryClient is the pool-facing slice of
// AgentInventoryService, extracted from
// apiv1connect.AgentInventoryServiceClient for testability.
type agentInventoryClient interface {
	RegisterPoolAgent(ctx context.Context, req *apiv1.RegisterPoolAgentRequest) (*apiv1.RegisterPoolAgentResponse, error)
	GetPageAgent(ctx context.Context, req *apiv1.GetPageAgentRequest) (*apiv1.GetPageAgentResponse, error)
}

// agentAttachmentClient is the pool-facing slice of ChatService used for
// effective-agent attachment reporting and transcript hand-off, extracted
// from apiv1connect.ChatServiceClient for testability.
type agentAttachmentClient interface {
	NotifyAgentAttached(ctx context.Context, req *apiv1.NotifyAgentAttachedRequest) (*apiv1.NotifyAgentAttachedResponse, error)
	GetChatMessages(ctx context.Context, req *apiv1.GetChatMessagesRequest) (*apiv1.GetChatMessagesResponse, error)
}

// inventoryFor resolves the injectable seam, constructing the real Connect
// clients when the pool has no injected fakes.
func (d *poolDaemon) inventoryFor() agentInventoryClient {
	if d.inventoryClient != nil {
		return d.inventoryClient
	}
	httpClient := &http.Client{}
	return apiv1connect.NewAgentInventoryServiceClient(newConnectClient(httpClient, d.wikiURL))
}

// attachmentFor resolves the injectable seam, constructing the real Connect
// client when the pool has no injected fake.
func (d *poolDaemon) attachmentFor() agentAttachmentClient {
	if d.attachmentClient != nil {
		return d.attachmentClient
	}
	httpClient := &http.Client{}
	return apiv1connect.NewChatServiceClient(newConnectClient(httpClient, d.wikiURL))
}

// registerPoolAgent registers this pool's local ACP agent descriptor with the
// server's agent inventory (idempotent upsert). Called at pool startup and on
// every successful reconnect so availability tracks pool connectivity.
// Best-effort: failures are logged so the daemon still serves pages once the
// stream is up; the next reconnect re-registers.
func (d *poolDaemon) registerPoolAgent(ctx context.Context) {
	resp, err := d.inventoryFor().RegisterPoolAgent(ctx, &apiv1.RegisterPoolAgentRequest{
		Id:             d.poolAgentID,
		DisplayName:    d.poolAgentDisplayName,
		Description:    "Local ACP agent spawned on demand by the wiki chat pool daemon",
		Protocol:       apiv1.AgentProtocol_ACP_LOCAL,
		Route:          d.poolAgentRoute,
		PoolInstanceId: d.poolInstanceID,
	})
	if err != nil {
		slog.Warn("failed to register pool agent with inventory", logKeyError, err, logKeyAction, "pool_register")
		return
	}
	slog.Info("pool agent registered with inventory",
		"agent_id", d.poolAgentID,
		"display_name", d.poolAgentDisplayName,
		"route", d.poolAgentRoute,
		logKeyAction, "pool_register")
	_ = resp
}

// resolvedAgent carries everything ensureInstance needs to dispatch to the
// right backend for a page's desired agent.
type resolvedAgent struct {
	id          string
	displayName string
	protocol    apiv1.AgentProtocol
	agUICfg     *agUIBackendConfig // non-nil only for AG_UI_REMOTE
}

// resolvePageAgent returns the agent the pool should spawn for a page. An
// unbound page (server default) resolves to the local ACP pool agent.
// AG_UI_REMOTE agents are now routable when their backend config is present
// in d.agUIBackends; unknown or missing backends return an error.
func (d *poolDaemon) resolvePageAgent(ctx context.Context, page string) (*resolvedAgent, error) {
	client := d.inventoryFor()

	resp, err := client.GetPageAgent(ctx, &apiv1.GetPageAgentRequest{Page: page})
	if err != nil {
		// Resolution is best-effort: if the inventory is unreachable, spawn
		// the default local ACP agent (unchanged legacy behavior) but say so.
		if ctx.Err() == nil {
			slog.Warn("failed to resolve page agent binding; using default local ACP agent",
				logKeyPage, page, logKeyError, err, logKeyAction, "agent_resolve")
		}
		return &resolvedAgent{
			id:          d.poolAgentID,
			displayName: d.poolAgentDisplayName,
			protocol:    apiv1.AgentProtocol_ACP_LOCAL,
		}, nil
	}

	agent := resp.GetAgent()
	if agent.GetId() == "" || agent.GetId() == d.poolAgentID {
		return &resolvedAgent{
			id:          d.poolAgentID,
			displayName: d.poolAgentDisplayName,
			protocol:    apiv1.AgentProtocol_ACP_LOCAL,
		}, nil
	}

	switch agent.GetProtocol() {
	case apiv1.AgentProtocol_ACP_LOCAL:
		return &resolvedAgent{
			id:          agent.GetId(),
			displayName: agent.GetDisplayName(),
			protocol:    apiv1.AgentProtocol_ACP_LOCAL,
		}, nil

	case apiv1.AgentProtocol_AG_UI_REMOTE:
		cfg, ok := d.agUIBackends[agent.GetId()]
		if !ok {
			return nil, fmt.Errorf("page %q is bound to AG-UI agent %q but no pool-side config exists for it; start the pool with --agui-agents-config to enable routing", page, agent.GetId())
		}
		return &resolvedAgent{
			id:          agent.GetId(),
			displayName: agent.GetDisplayName(),
			protocol:    apiv1.AgentProtocol_AG_UI_REMOTE,
			agUICfg:     &cfg,
		}, nil

	default:
		return nil, fmt.Errorf("page %q is bound to agent %q (protocol %s), which this pool cannot route", page, agent.GetId(), agent.GetProtocol())
	}
}

// reportAttached records the effective agent attachment for a page with the
// server and updates the pool's attachedAgents bookkeeping (used to decide
// when a transcript hand-off is needed). Empty agentID detaches. Best-effort:
// failures are logged. Safe to call with d.mu held — it does not take d.mu.
func (d *poolDaemon) reportAttached(ctx context.Context, page, agentID, displayName string) {
	d.attachedMu.Lock()
	if d.attachedAgents == nil {
		d.attachedAgents = make(map[string]string)
	}
	previous := d.attachedAgents[page]
	if agentID == "" {
		delete(d.attachedAgents, page)
	} else {
		d.attachedAgents[page] = agentID
	}
	d.attachedMu.Unlock()
	_ = previous

	_, err := d.attachmentFor().NotifyAgentAttached(ctx, &apiv1.NotifyAgentAttachedRequest{
		Page:             page,
		AgentId:          agentID,
		AgentDisplayName: displayName,
	})
	if err != nil {
		slog.Warn("failed to report agent attachment", logKeyPage, page, logKeyError, err, logKeyAction, "agent_attach")
	}
}

// detachReportTimeout bounds the background effective-agent clear report.
const detachReportTimeout = 10 * time.Second

// detachAsync reports an empty attachment for a page in the background so the
// server's effective-agent record clears when the instance stops. Safe to
// call with d.mu held (which stopInstanceLocked does); the HTTP call must not
// block the state machine, so it runs on its own goroutine.
func (d *poolDaemon) detachAsync(page, _, _ string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), detachReportTimeout)
		defer cancel()
		d.reportAttached(ctx, page, "", "")
	}()
}

// newline is the single-line separator used when rendering compact transcript
// lines and preamble sections (named for revive's repeated-literal rule).
const newline = "\n"

// handoffTranscriptLimit is how many recent chat messages the pool fetches for
// transcript hand-off to a newly-bound agent.
const handoffTranscriptLimit = 40

// fetchTranscriptHandoff renders the page's recent chat transcript as compact
// "sender: content" lines for hand-off to a newly-bound agent. Returns the
// empty string when there is no transcript or the fetch fails (hand-off is
// best-effort; the new agent still starts with the persisted chat memory).
func (d *poolDaemon) fetchTranscriptHandoff(ctx context.Context, page string) string {
	resp, err := d.attachmentFor().GetChatMessages(ctx, &apiv1.GetChatMessagesRequest{
		Page:  page,
		Limit: handoffTranscriptLimit,
	})
	if err != nil {
		slog.Warn("failed to fetch transcript for agent hand-off", logKeyPage, page, logKeyError, err, logKeyAction, "agent_handoff")
		return ""
	}

	var lines []string
	for _, msg := range resp.GetMessages() {
		content := strings.TrimSpace(msg.GetContent())
		if content == "" {
			continue
		}
		who := msg.GetSenderName()
		switch msg.GetSender() {
		case apiv1.Sender_USER:
			if who == "" {
				who = "user"
			}
		case apiv1.Sender_ASSISTANT:
			if who == "" {
				who = msg.GetAgentDisplayName()
			}
			if who == "" {
				who = "assistant"
			}
		default:
			continue
		}
		lines = append(lines, who+": "+content)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, newline)
}

// newPoolInstanceID generates a fresh pool instance identity for one pool
// process lifetime so a re-registration replaces the previous pool's
// descriptor server-side.
func newPoolInstanceID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("reading random pool instance id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// sanitizeUnitName converts a page identifier into a valid systemd unit name suffix.
var nonAlphanumeric = regexp.MustCompile(`[^a-zA-Z0-9]+`)

func sanitizeUnitName(page string) string {
	return nonAlphanumeric.ReplaceAllString(page, "-")
}

// isSystemdAvailable checks if systemd is the init system.
func isSystemdAvailable() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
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
		Usage: "Manage per-page AI agent instances via ACP",
		Description: `Runs a pool daemon that subscribes to instance requests from the wiki server
and spawns dedicated AI agent instances per page on demand using the Agent
Client Protocol (ACP).

Each agent gets its own session with the wiki MCP server for page tools,
and receives the page's ai_agent_chat_context frontmatter as initial context.

When running under systemd, agent processes are spawned as transient units
for per-page journal logging (journalctl -u wiki-chat-<page>).

Example:
  wiki-cli pool --url https://wiki.monster-orfe.ts.net --max-instances 5

The daemon should be run in a directory containing your agent configuration
(CLAUDE.md, agent files, etc.) as the agent will use that directory's context.`,
		Flags: append([]cli.Flag{
			urlFlag,
			cli.IntFlag{
				Name:  "max-instances",
				Value: defaultMaxInstances,
				Usage: "Maximum concurrent agent instances",
			},
			cli.DurationFlag{
				Name:  "idle-timeout",
				Value: defaultIdleTimeoutMinutes * time.Minute,
				Usage: "Reclaim idle instances after this duration",
			},
			cli.DurationFlag{
				Name:  "max-instance-age",
				Value: defaultMaxInstanceAgeHours * time.Hour,
				Usage: "Maximum instance lifetime regardless of state (0 to disable)",
			},
			cli.DurationFlag{
				Name:  "permission-pending-timeout",
				Value: defaultPermissionPendingTimeoutMinutes * time.Minute,
				Usage: "Reclaim PermissionPending instances after this duration (0 to disable)",
			},
			cli.StringFlag{
				Name:  "agent-path",
				Usage: "Path to ACP-compatible agent binary (required)",
			},
			cli.StringFlag{
				Name:  "agui-agents-config",
				Usage: "Path to JSON file listing remote AG-UI agent backends (optional)",
			},
			cli.BoolFlag{
				Name:  "no-systemd",
				Usage: "Disable systemd integration even when available",
			},
		}, buildA2AFlags()...),
		Action: func(c *cli.Context) error {
			return runPoolAction(c)
		},
	}
}

// initPoolAgentDescriptor populates the pool's agent-inventory descriptor
// from the CLI flags and environment: display name comes from the A2A persona
// flag (falling back to the WIKI_CHAT_PERSONA env var, then "Assistant"); the
// route is the configured agent binary's file name; a fresh instance id is
// generated per pool process.
func (d *poolDaemon) initPoolAgentDescriptor(c *cli.Context) error {
	displayName := c.String(flagA2AAgentName)
	if displayName == "" {
		displayName = os.Getenv("WIKI_CHAT_PERSONA")
	}
	if displayName == "" {
		displayName = defaultPoolAgentDisplayName
	}

	instanceID, err := newPoolInstanceID()
	if err != nil {
		return fmt.Errorf("generate pool instance id: %w", err)
	}

	d.poolAgentID = defaultPoolAgentID
	d.poolAgentDisplayName = displayName
	d.poolAgentRoute = filepath.Base(d.agentPath)
	d.poolInstanceID = instanceID
	d.attachedAgents = make(map[string]string)
	return nil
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

	// Load AG-UI backend configs (optional; missing file → no AG-UI agents).
	aguiBackends := make(map[string]agUIBackendConfig)
	if cfgPath := c.String("agui-agents-config"); cfgPath != "" {
		for _, cfg := range loadAGUIBackendConfigs(cfgPath) {
			aguiBackends[cfg.ID] = cfg
		}
	}

	d := &poolDaemon{
		wikiURL:                  normalizedURL,
		agentPath:                agentPath,
		useSystemd:               useSystemd,
		maxInstances:             c.Int("max-instances"),
		idleTimeout:              c.Duration("idle-timeout"),
		maxInstanceAge:           c.Duration("max-instance-age"),
		permissionPendingTimeout: c.Duration("permission-pending-timeout"),
		instances:                make(map[string]*instanceEntry),
		versionCheckInterval:     defaultVersionCheckIntervalMinutes * time.Minute,
		agUIBackends:             aguiBackends,
	}

	// Agent inventory descriptor (issue #1276): the pool is the authority for
	// the local ACP agent's availability.
	if err := d.initPoolAgentDescriptor(c); err != nil {
		return err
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

// run starts the pool daemon's main loop.
func (d *poolDaemon) run(ctx context.Context) error {
	slog.Info("pool daemon starting",
		"max_instances", d.maxInstances,
		"idle_timeout", d.idleTimeout,
		"max_age", d.maxInstanceAge,
		"perm_pending_timeout", d.permissionPendingTimeout,
		"wiki", d.wikiURL,
		logKeyAction, "startup")

	// Derive a cancellable context so the version watcher can trigger a graceful
	// shutdown (for self-update) the same way an OS signal would.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Start the idle reaper
	go d.reapIdleInstances(ctx)

	// Start the scheduled-turn subscriber. It runs alongside the chat
	// instance-request subscriber and handles its own reconnects.
	go d.runScheduledTurnLoop(ctx)

	// Watch for a server version change and self-restart for self-update.
	go d.watchVersion(ctx, cancel)

	// A2A is a first-class duty: a failed listener cancels the daemon so
	// systemd Restart=always restarts the whole service.
	if d.a2a != nil {
		go func() {
			err := d.a2a.serve(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Error("a2a server failed", logKeyError, err, logKeyAction, "a2a_serve_failed")
				cancel()
			}
		}()
	}

	// Maintain subscription to instance requests with reconnect loop
	backoffMs := initialBackoffMs

	for {
		select {
		case <-ctx.Done():
			return d.finishShutdown()
		default:
		}

		start := time.Now()
		established, err := d.subscribeAndHandleOnce(ctx)
		if err == nil {
			return d.finishShutdown()
		}

		healthyDuration := time.Duration(0)
		if established {
			healthyDuration = time.Since(start)
		}
		baseDelayMs, nextMs := computeBackoffAfterFailure(backoffMs, healthyDuration)
		delayMs := applyEqualJitterMs(baseDelayMs, d.nextReconnectJitter())
		slog.Warn("instance request subscription error, reconnecting",
			logKeyError, err,
			"established", established,
			"delay_ms", delayMs,
			logKeyAction, "reconnect")

		if sleepErr := d.sleepReconnect(ctx, time.Duration(delayMs)*time.Millisecond); sleepErr != nil {
			return d.finishShutdown()
		}

		backoffMs = nextMs
	}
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

// finishShutdown stops instances and drains scheduled turns. It returns a
// version-mismatch error when watchVersion requested a restart, so the process
// exits non-zero and the bootstrapper self-updates wiki-cli; otherwise nil.
func (d *poolDaemon) finishShutdown() error {
	d.stopAll()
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

// subscribeAndHandle subscribes to instance requests and handles them.
func (d *poolDaemon) subscribeAndHandle(ctx context.Context) error {
	_, err := d.subscribeAndHandleOnce(ctx)
	return err
}

// subscribeAndHandleOnce opens one instance-request subscription attempt and
// reports whether the stream established (HTTP 200 response headers received)
// before any failure.
func (d *poolDaemon) subscribeAndHandleOnce(ctx context.Context) (bool, error) {
	httpClient, tracker := newStreamHTTPClient(d.subscribeResponseHeaderTimeout)
	defer tracker.CloseIdleConnections()
	client := apiv1connect.NewChatServiceClient(newConnectClient(httpClient, d.wikiURL))

	stream, err := client.SubscribeInstanceRequests(ctx, &apiv1.SubscribeInstanceRequestsRequest{})
	if err != nil {
		if ctx.Err() != nil {
			return false, nil
		}
		return false, fmt.Errorf("failed to subscribe to instance requests: %w", err)
	}
	defer func() { _ = stream.Close() }()

	if estErr := tracker.establishmentErr(); estErr != nil {
		if ctx.Err() != nil {
			return false, nil
		}
		return false, fmt.Errorf("failed to subscribe to instance requests: %w", estErr)
	}

	slog.Info("connected to wiki, listening for instance requests", logKeyAction, "connected")

	// Register (idempotent upsert) this pool's agent descriptor with the
	// server inventory on every successful connect so availability tracks
	// pool connectivity. Best-effort with bounded deadline: failures are
	// logged inside so the established stream continues serving pages.
	regCtx, regCancel := context.WithTimeout(ctx, registerRPCDeadlineSeconds*time.Second)
	d.registerPoolAgent(regCtx)
	d.registerAGUIAgentsWithInventory(regCtx)
	regCancel()

	for {
		req, recvErr := stream.Receive()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			if ctx.Err() != nil {
				return true, nil
			}
			return true, fmt.Errorf("stream error: %w", recvErr)
		}
		slog.Info("instance requested", logKeyPage, req.Page, logKeyAction, "instance_requested")
		d.ensureInstance(ctx, req.Page)
	}

	if ctx.Err() != nil {
		return true, nil
	}
	return true, errors.New("stream closed by server")
}

// ensureInstance spawns an agent instance for a page if one doesn't already exist.
func (d *poolDaemon) ensureInstance(ctx context.Context, page string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Already running?
	if entry, ok := d.instances[page]; ok {
		entry.touch()
		slog.Info("instance already running, updated lastActive", logKeyPage, page, logKeyAction, "touch")
		return
	}

	// Resolve the page's agent binding (desired agent). Binding read happens
	// at spawn time only — a live agent with an old binding finishes its
	// in-flight prompt and is reaped normally; the next message re-spawns.
	resolved, err := d.resolvePageAgent(ctx, page)
	if err != nil {
		// Unroutable binding — do NOT fall back to the local ACP agent. Report
		// an empty attachment so the server reflects desired-vs-effective
		// divergence, and log honestly.
		slog.Warn("page agent binding is not routable by this pool; not spawning",
			logKeyPage, page, logKeyError, err, logKeyAction, "spawn_unroutable")
		d.reportAttached(ctx, page, "", "")
		return
	}

	// Dispatch to the correct backend based on protocol.
	var entry *instanceEntry
	switch resolved.protocol {
	case apiv1.AgentProtocol_AG_UI_REMOTE:
		entry, err = d.spawnAGUIInstance(ctx, page, resolved)
	default:
		entry, err = d.spawnInstance(ctx, page, resolved.id, resolved.displayName)
	}
	if err != nil {
		slog.Error("failed to spawn instance", logKeyPage, page, logKeyError, err, logKeyAction, "spawn")
		return
	}

	entry.mu.Lock()
	agentID := entry.agentID
	agentDisplayName := entry.agentDisplayName
	entry.mu.Unlock()

	if len(d.instances) >= d.maxInstances {
		d.evictLeastActive()
	}

	d.instances[page] = entry

	// Report the effective attachment; on failure the UI shows divergence.
	// reportAttached does not take d.mu, so this is deadlock-free while
	// still holding the instances lock.
	d.reportAttached(ctx, page, agentID, agentDisplayName)
	slog.Info("instance spawned", logKeyPage, page, "instance_count", len(d.instances), "max_instances", d.maxInstances, "agent_id", agentID, logKeyAction, "created")
}

// evictLeastActive finds and stops the least recently active instance.
// Must be called with d.mu held.
func (d *poolDaemon) evictLeastActive() {
	var oldestPage string
	var oldestIdle time.Duration

	for page, entry := range d.instances {
		idle := entry.idleSince()
		if oldestPage == "" || idle > oldestIdle {
			oldestPage = page
			oldestIdle = idle
		}
	}

	if oldestPage != "" {
		slog.Info("evicting least active instance to make room", logKeyPage, oldestPage, "idle_duration", oldestIdle.Round(time.Second), logKeyAction, "evict")
		d.stopInstanceLocked(oldestPage)
	}
}

// chatReplier is the interface for sending chat replies to the wiki.
// Extracted from apiv1connect.ChatServiceClient for testability.
type chatReplier interface {
	SendChatReply(context.Context, *apiv1.SendChatReplyRequest) (*apiv1.SendChatReplyResponse, error)
	EditChatMessage(context.Context, *apiv1.EditChatMessageRequest) (*apiv1.EditChatMessageResponse, error)
	SendToolCallNotification(context.Context, *apiv1.SendToolCallNotificationRequest) (*apiv1.SendToolCallNotificationResponse, error)
	SendPlanNotification(context.Context, *apiv1.SendPlanNotificationRequest) (*apiv1.SendPlanNotificationResponse, error)
	SendInjectedMemoriesNotification(context.Context, *apiv1.SendInjectedMemoriesNotificationRequest) (*apiv1.SendInjectedMemoriesNotificationResponse, error)
	SendTurnStatus(context.Context, *apiv1.SendTurnStatusRequest) (*apiv1.SendTurnStatusResponse, error)
	RequestPermissionFromUser(context.Context, *apiv1.RequestPermissionFromUserRequest) (*apiv1.RequestPermissionFromUserResponse, error)
}

// pageMessageSource subscribes to page messages and cancellations.
// Extracted from apiv1connect.ChatServiceClient for testability.
type pageMessageSource interface {
	SubscribePageChatMessages(context.Context, *apiv1.SubscribePageChatMessagesRequest) (apiv1connect.ChatServiceSubscribePageChatMessagesClientStream, error)
	SubscribePageCancellations(context.Context, *apiv1.SubscribePageCancellationsRequest) (apiv1connect.ChatServiceSubscribePageCancellationsClientStream, error)
}

// acpAgent provides session and prompt capabilities.
// Extracted from *acp.ClientSideConnection for testability.
type acpAgent interface {
	Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error)
	NewSession(context.Context, acp.NewSessionRequest) (acp.NewSessionResponse, error)
	Prompt(context.Context, acp.PromptRequest) (acp.PromptResponse, error)
}

// acpEphemeralConn is the minimal ACP connection surface needed by ephemeral
// agent paths (A2A one-shot tasks and scheduled turns). Defining it as an
// interface lets tests inject a lightweight fake without standing up a real
// agent process.
type acpEphemeralConn interface {
	Prompt(context.Context, acp.PromptRequest) (acp.PromptResponse, error)
	Done() <-chan struct{}
}

// isAgentErrorStop reports whether the ACP stop reason indicates a model-side
// failure rather than a normal turn completion. The empty string is treated as
// success to remain compatible with agents that omit the field.
func isAgentErrorStop(r acp.StopReason) bool {
	switch r {
	case acp.StopReasonEndTurn, acp.StopReasonMaxTokens, acp.StopReasonMaxTurnRequests,
		acp.StopReasonRefusal, acp.StopReasonCancelled, "":
		return false
	default:
		return true
	}
}

// wikiChatClient implements acp.Client — handles ACP callbacks from the agent.
// It streams agent responses to the wiki in real-time: the first text chunk
// creates a new chat reply, subsequent chunks edit it in place. Tool calls
// are shown as emoji reactions on the message.
type wikiChatClient struct {
	page              string
	wikiURL           string
	mu                sync.Mutex
	textBuf           strings.Builder
	thoughtBuf        strings.Builder
	permissionNotes   strings.Builder
	replyToID         string // set before each prompt to thread responses
	currentMsg        string // message ID of the in-progress streaming reply
	inTurn            bool   // true while forwardUserMessage is actively prompting the agent
	pageContext       string // context to prepend to the first user message
	agentID           string // agent inventory id stamped on replies (issue #1276)
	agentDisplayName  string
	handoffTranscript string // recent "sender: content" lines from the previous agent, prepended once
	chatClient        chatReplier
	attachmentClient  attachmentFetcher // used by buildPromptBlocks to fetch image bytes
	searchClient      semanticSearcher  // used by forwardUserMessage for pre-inference memory injection
	entry             *instanceEntry    // back-reference for state transitions

	// toolDetails remembers the best input-derived detail (tool name + args, or
	// file location) per tool-call id. pi-acp drops rawInput on the completion
	// update, so without this the detail would flip from the call to its output;
	// keeping the call detail is what shows "what the agent is using".
	toolDetails map[string]string

	// pendingInjectedMemories holds a turn's harness-injected memories payload
	// when ensureMessageBubble failed transiently before Prompt, so
	// streamOrCreateReply can flush it as soon as the assistant bubble is created.
	pendingInjectedMemories *chatbuffer.InjectedMemories
}

func newWikiChatClient(page, wikiURL string) *wikiChatClient {
	httpClient := &http.Client{}
	client := apiv1connect.NewChatServiceClient(newConnectClient(httpClient, wikiURL))
	// Use the agent-aware HTTP client for SemanticSearch so the wiki enforces
	// wiki.authorization agent rules (allow_agent_access) before injecting
	// chunks into the agent's prompt.
	searchClient := apiv1connect.NewSearchServiceClient(newConnectClient(newAgentAwareHTTPClient(nil), wikiURL))
	return &wikiChatClient{
		page:             page,
		wikiURL:          wikiURL,
		chatClient:       client,
		attachmentClient: client,
		searchClient:     searchClient,
	}
}

// isInTurn reports whether an interactive prompt turn is currently active.
func (c *wikiChatClient) isInTurn() bool {
	c.mu.Lock()
	active := c.inTurn
	c.mu.Unlock()
	return active
}

// isPiAcpNotification reports whether an ACP message chunk carries pi-acp's
// extension UI notification metadata (_meta.piAcp.notify). Pi extensions (such
// as pi-a2a-adaptor calling ctx.ui.notify) emit status banners through that
// channel; they are diagnostic UI toasts, never assistant chat replies.
func isPiAcpNotification(meta acp.Meta) bool {
	if len(meta) == 0 {
		return false
	}
	rawPiAcp, ok := meta["piAcp"]
	if !ok || len(rawPiAcp) == 0 {
		return false
	}
	var payload struct {
		Notify json.RawMessage `json:"notify"`
	}
	if err := json.Unmarshal(rawPiAcp, &payload); err != nil {
		return false
	}
	trimmed := strings.TrimSpace(string(payload.Notify))
	return trimmed != "" && trimmed != "null"
}

func (c *wikiChatClient) SessionUpdate(_ context.Context, n acp.SessionNotification) error {
	u := n.Update

	if !c.isInTurn() {
		slog.Warn("dropping out-of-turn ACP session update",
			logKeyPage, c.page,
			"has_message", u.AgentMessageChunk != nil,
			"has_thought", u.AgentThoughtChunk != nil,
			"has_tool_call", u.ToolCall != nil || u.ToolCallUpdate != nil,
			"has_plan", u.Plan != nil,
		)
		return nil
	}

	switch {
	case u.AgentMessageChunk != nil:
		if isPiAcpNotification(u.AgentMessageChunk.Meta) {
			slog.Info("dropping pi-acp extension notification chunk", logKeyPage, c.page)
			return nil
		}
		return c.handleAgentMessage(u.AgentMessageChunk)
	case u.ToolCall != nil:
		c.handleToolCall(u.ToolCall)
	case u.ToolCallUpdate != nil:
		c.handleToolCallUpdate(u.ToolCallUpdate)
	case u.AgentThoughtChunk != nil:
		c.handleThought(u.AgentThoughtChunk)
	case u.Plan != nil:
		c.handlePlan(u.Plan)
	default:
		// Unknown update type — nothing to do
	}

	return nil
}

// handleAgentMessage processes an agent text chunk: accumulates text and streams
// the reply to the wiki chat (creating a new message or editing the existing one).
func (c *wikiChatClient) handleAgentMessage(chunk *acp.SessionUpdateAgentMessageChunk) error {
	content := chunk.Content
	if content.Text == nil {
		return nil
	}

	c.mu.Lock()
	_, _ = c.textBuf.WriteString(content.Text.Text)
	hasText := strings.TrimSpace(c.textBuf.String()) != ""
	fullText := c.buildFullText()
	msgID := c.currentMsg
	replyTo := c.replyToID
	c.mu.Unlock()

	if !hasText {
		return nil
	}

	c.streamOrCreateReply(msgID, replyTo, fullText)
	return nil
}

// toolCallDetail builds a concise one-line detail from ACP tool-call locations:
// the first affected path, with ":<line>" when a line number is present. Returns
// "" when there are no locations (the UI then falls back to the title).
// toolDetailMaxLen bounds the live detail line so a chatty tool input cannot
// blow out the chat layout.
const toolDetailMaxLen = 140

// toolPayloadLogMaxLen bounds the verbose WIKI_ACP_DEBUG payload log lines.
const toolPayloadLogMaxLen = 1500

// toolCallDetail builds a concise one-line "what's happening" detail for a tool
// call, drawing on whatever ACP provides. The agent's title is often a generic
// category (e.g. "mcp"), so the detail surfaces the specifics: the affected file
// location, else the tool input (command/query/args), else the tool output.
func toolCallDetail(locations []acp.ToolCallLocation, rawInput any, content []acp.ToolCallContent, rawOutput any) string {
	if len(locations) > 0 {
		loc := locations[0]
		if loc.Line != nil {
			return fmt.Sprintf("%s:%d", loc.Path, *loc.Line)
		}
		return loc.Path
	}

	if summary := rawInputSummary(rawInput); summary != "" {
		return summary
	}

	if summary := contentSummary(content); summary != "" {
		return summary
	}

	return compactValue(rawOutput)
}

// rawInputSummary renders a compact, single-line summary of an ACP tool call's
// raw input. pi-acp wraps MCP calls in an envelope — {"tool": "<name>", "args":
// "<json>"} for a call and {"search": "<query>"} for a tool search — so those
// are surfaced specifically (naming the actual tool + its arguments). Otherwise
// a well-known identifying field (command, query, path, …) is used, falling back
// to the compact JSON of the whole input.
func rawInputSummary(rawInput any) string {
	encoded, err := json.Marshal(rawInput)
	if err != nil || rawInput == nil {
		return ""
	}

	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		return compactValue(rawInput)
	}

	// pi-acp MCP envelope: the real tool name + args live under nested keys.
	if tool, ok := stringField(fields, "tool"); ok {
		if args, ok := stringField(fields, "args"); ok {
			return truncate(collapseWhitespace(tool+" "+args), toolDetailMaxLen)
		}
		return truncate(collapseWhitespace(tool), toolDetailMaxLen)
	}
	if search, ok := stringField(fields, "search"); ok {
		return truncate(collapseWhitespace("search "+search), toolDetailMaxLen)
	}

	for _, key := range []string{"command", "file_path", "path", "query", "pattern", "url", "prompt", "description", "identifier", "name", "page", "title"} {
		if value, ok := stringField(fields, key); ok {
			return truncate(collapseWhitespace(value), toolDetailMaxLen)
		}
	}

	return compactValue(rawInput)
}

// stringField returns a trimmed non-empty string value for key, or ("", false).
func stringField(fields map[string]any, key string) (string, bool) {
	value, ok := fields[key].(string)
	if !ok {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	return value, true
}

// contentSummary returns a one-line summary of the first meaningful tool-output
// content block (text or a diff's path).
func contentSummary(content []acp.ToolCallContent) string {
	for _, block := range content {
		if block.Content != nil && block.Content.Content.Text != nil {
			if text := strings.TrimSpace(block.Content.Content.Text.Text); text != "" {
				return truncate(collapseWhitespace(text), toolDetailMaxLen)
			}
		}
		if block.Diff != nil && strings.TrimSpace(block.Diff.Path) != "" {
			return block.Diff.Path
		}
	}
	return ""
}

// compactValue renders any value as a single-line, truncated JSON string,
// returning "" for nil/empty values so it doesn't surface noise like "{}".
func compactValue(value any) string {
	if value == nil {
		return ""
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	flattened := collapseWhitespace(string(encoded))
	switch flattened {
	case "", "{}", "[]", "null", `""`:
		return ""
	default:
		return truncate(flattened, toolDetailMaxLen)
	}
}

// collapseWhitespace flattens a value to a single line for the detail row.
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

const maxToolPayloadBytes = 16 * 1024

// marshalBoundedToolPayload serializes a tool input or output payload into a
// bounded string (at most maxBytes bytes) for chat tool-call inspection.
func marshalBoundedToolPayload(v any, maxBytes int) string {
	if v == nil || maxBytes <= 0 {
		return ""
	}
	var out string
	switch typed := v.(type) {
	case string:
		out = strings.TrimSpace(typed)
	case json.RawMessage:
		out = strings.TrimSpace(string(typed))
	default:
		b, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		out = string(b)
	}
	if out == "" || out == "null" || out == "{}" || out == "[]" {
		return ""
	}
	return truncate(out, maxBytes)
}

// extractToolResultText extracts a bounded text or JSON result from ACP tool
// call outputs (preferring rawOutput, falling back to text content blocks).
func extractToolResultText(content []acp.ToolCallContent, rawOutput any, maxBytes int) string {
	if s := marshalBoundedToolPayload(rawOutput, maxBytes); s != "" {
		return s
	}
	var parts []string
	for _, block := range content {
		if block.Content != nil && block.Content.Content.Text != nil {
			if txt := strings.TrimSpace(block.Content.Content.Text.Text); txt != "" {
				parts = append(parts, txt)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return truncate(strings.Join(parts, "\n"), maxBytes)
}

// emptyBubblePlaceholder is a zero-width space used when creating an assistant
// message bubble before any text/thinking chunks arrive (for example, when tool
// calls or plan updates fire first). It satisfies SendChatReply's non-empty
// content check and is replaced as soon as text or thinking streams in.
const emptyBubblePlaceholder = "\u200B"

// ensureMessageBubble returns the current turn's assistant message ID, creating
// a placeholder assistant bubble if no text or thinking chunk has arrived yet.
func (c *wikiChatClient) ensureMessageBubble() string {
	c.mu.Lock()
	msgID := c.currentMsg
	replyTo := c.replyToID
	fullText := c.buildFullText()
	c.mu.Unlock()

	if msgID != "" || c.chatClient == nil {
		return msgID
	}

	if strings.TrimSpace(fullText) == "" {
		fullText = emptyBubblePlaceholder
	}
	c.streamOrCreateReply("", replyTo, fullText)

	c.mu.Lock()
	msgID = c.currentMsg
	c.mu.Unlock()
	return msgID
}

// sendRichToolCallNotification forwards a tool call event with structured
// arguments, result, and error fields to the wiki chat server.
func (c *wikiChatClient) sendRichToolCallNotification(
	toolCallID, title, status, kind, detail, arguments, result, errorMessage string,
) {
	msgID := c.ensureMessageBubble()
	if msgID == "" {
		return
	}
	_, _ = c.chatClient.SendToolCallNotification(context.Background(), &apiv1.SendToolCallNotificationRequest{
		Page:         c.page,
		MessageId:    msgID,
		ToolCallId:   toolCallID,
		Title:        title,
		Status:       status,
		Kind:         kind,
		Detail:       detail,
		Arguments:    truncate(arguments, maxToolPayloadBytes),
		Result:       truncate(result, maxToolPayloadBytes),
		ErrorMessage: truncate(errorMessage, maxToolPayloadBytes),
	})
}

// handleToolCall sends a tool call notification to the wiki chat.
func (c *wikiChatClient) handleToolCall(tc *acp.SessionUpdateToolCall) {
	// Verbose per-notification payload dump, opt-in via WIKI_ACP_DEBUG (pi-acp
	// streams many partial updates, so this is noisy). The identifying data
	// lives in rawInput/content/rawOutput, not the generic title.
	if acpDebugEnabled() {
		if raw, mErr := json.Marshal(tc); mErr == nil {
			slog.Info("acp tool call payload", logKeyPage, c.page, "payload", truncate(string(raw), toolPayloadLogMaxLen))
		}
	}

	msgID := c.ensureMessageBubble()

	detail := c.bestToolDetail(string(tc.ToolCallId), tc.Locations, tc.RawInput, tc.Content, tc.RawOutput)
	argsJSON := marshalBoundedToolPayload(tc.RawInput, maxToolPayloadBytes)
	resultText := extractToolResultText(tc.Content, tc.RawOutput, maxToolPayloadBytes)
	errMsg := ""
	if string(tc.Status) == string(acp.ToolCallStatusFailed) {
		errMsg = resultText
		if errMsg == "" {
			errMsg = detail
		}
	}
	if msgID != "" {
		_, _ = c.chatClient.SendToolCallNotification(context.Background(), &apiv1.SendToolCallNotificationRequest{
			Page:         c.page,
			MessageId:    msgID,
			ToolCallId:   string(tc.ToolCallId),
			Title:        tc.Title,
			Status:       string(tc.Status),
			Kind:         string(tc.Kind),
			Detail:       detail,
			Arguments:    argsJSON,
			Result:       resultText,
			ErrorMessage: errMsg,
		})
	}
	slog.Info("tool call", logKeyPage, c.page, logKeyTool, tc.Title, "kind", string(tc.Kind), "status", string(tc.Status), "detail", detail)
}

// handleToolCallUpdate sends an updated tool call notification to the wiki chat.
func (c *wikiChatClient) handleToolCallUpdate(tcu *acp.SessionToolCallUpdate) {
	msgID := c.ensureMessageBubble()
	if msgID == "" {
		return
	}

	status := ""
	if s, ok := tcu.Status.Value(); ok {
		status = string(s)
	}
	title := ""
	if t, ok := tcu.Title.Value(); ok {
		title = t
	}
	kind := ""
	if k, ok := tcu.Kind.Value(); ok {
		kind = string(k)
	}
	if acpDebugEnabled() {
		if raw, mErr := json.Marshal(tcu); mErr == nil {
			slog.Info("acp tool call update payload", logKeyPage, c.page, "payload", truncate(string(raw), toolPayloadLogMaxLen))
		}
	}

	locations, _ := tcu.Locations.Value()
	rawInput, _ := tcu.RawInput.Value()
	content, _ := tcu.Content.Value()
	rawOutput, _ := tcu.RawOutput.Value()
	detail := c.bestToolDetail(string(tcu.ToolCallId), locations, rawInput, content, rawOutput)
	argsJSON := marshalBoundedToolPayload(rawInput, maxToolPayloadBytes)
	resultText := extractToolResultText(content, rawOutput, maxToolPayloadBytes)
	errMsg := ""
	if status == string(acp.ToolCallStatusFailed) {
		errMsg = resultText
		if errMsg == "" {
			errMsg = detail
		}
	}
	_, _ = c.chatClient.SendToolCallNotification(context.Background(), &apiv1.SendToolCallNotificationRequest{
		Page:         c.page,
		MessageId:    msgID,
		ToolCallId:   string(tcu.ToolCallId),
		Title:        title,
		Status:       status,
		Kind:         kind,
		Detail:       detail,
		Arguments:    argsJSON,
		Result:       resultText,
		ErrorMessage: errMsg,
	})

	// One concise summary line per finished tool call (skipping the many partial
	// streaming updates) so tool usage is greppable for optimization analysis.
	if status == string(acp.ToolCallStatusCompleted) || status == string(acp.ToolCallStatusFailed) {
		slog.Info("tool call finished", logKeyPage, c.page, "status", status, "detail", detail)
	}
}

// acpDebugEnabled reports whether verbose per-notification ACP payload logging
// is turned on via the WIKI_ACP_DEBUG environment variable.
func acpDebugEnabled() bool {
	return os.Getenv("WIKI_ACP_DEBUG") != ""
}

// handleThought accumulates thinking text and streams it as a collapsible section.
func (c *wikiChatClient) handleThought(chunk *acp.SessionUpdateAgentThoughtChunk) {
	if chunk.Content.Text == nil {
		return
	}

	slog.Info("agent thinking", logKeyPage, c.page, "thought", truncate(chunk.Content.Text.Text, truncateLimitForLog))

	c.mu.Lock()
	_, _ = c.thoughtBuf.WriteString(chunk.Content.Text.Text)
	hasThought := strings.TrimSpace(c.thoughtBuf.String()) != ""
	thoughtText := c.buildFullText()
	msgID := c.currentMsg
	replyTo := c.replyToID
	c.mu.Unlock()

	if !hasThought {
		return
	}

	c.streamOrCreateReply(msgID, replyTo, thoughtText)
}

// handlePlan sends a structured plan notification keyed to the current assistant message.
// If no message exists yet, one is created first so the notification has a message ID to attach to.
func (c *wikiChatClient) handlePlan(plan *acp.SessionUpdatePlan) {
	slog.Info("plan update", logKeyPage, c.page, "entry_count", len(plan.Entries))

	// Ensure a message bubble exists before attaching the plan notification.
	msgID := c.ensureMessageBubble()
	if msgID == "" {
		slog.Error("plan update: no message ID available after create attempt, skipping plan notification", logKeyPage, c.page)
		return
	}

	entries := make([]*apiv1.ChatPlanEntry, 0, len(plan.Entries))
	for _, e := range plan.Entries {
		entries = append(entries, &apiv1.ChatPlanEntry{
			Content:  e.Content,
			Status:   string(e.Status),
			Priority: string(e.Priority),
		})
	}

	// nosemgrep: go.handler-returns-nil-after-error-logged
	if _, err := c.chatClient.SendPlanNotification(context.Background(), &apiv1.SendPlanNotificationRequest{
		Page:      c.page,
		MessageId: msgID,
		Entries:   entries,
	}); err != nil {
		slog.Error("failed to send plan notification", logKeyPage, c.page, logKeyError, err)
	}
}

// streamOrCreateReply either creates a new streaming reply or edits the existing one.
func (c *wikiChatClient) streamOrCreateReply(msgID, replyTo, text string) {
	if msgID == "" {
		resp, err := c.chatClient.SendChatReply(context.Background(), &apiv1.SendChatReplyRequest{
			Page:             c.page,
			Content:          text,
			ReplyToId:        replyTo,
			AgentId:          c.agentID,
			AgentDisplayName: c.agentDisplayName,
		})
		if err != nil {
			slog.Error("failed to create streaming reply", logKeyPage, c.page, logKeyError, err)
		} else if resp != nil {
			c.mu.Lock()
			c.currentMsg = resp.MessageId
			pending := c.pendingInjectedMemories
			c.pendingInjectedMemories = nil
			c.mu.Unlock()
			if pending != nil && resp.MessageId != "" {
				c.sendInjectedMemoriesNotification(context.Background(), resp.MessageId, *pending)
			}
		}
	} else {
		_, err := c.chatClient.EditChatMessage(context.Background(), &apiv1.EditChatMessageRequest{
			MessageId:  msgID,
			NewContent: text,
			Streaming:  true,
		})
		if err != nil {
			slog.Error("failed to update streaming reply", logKeyPage, c.page, logKeyError, err)
		}
	}
}

// beginTurn prepares for a new prompt turn — resets the streaming state.
// buildFullText returns the combined response text, prepending any accumulated
// thinking content as a collapsible markdown <details> section.
// Must be called with c.mu held.
func (c *wikiChatClient) buildFullText() string {
	thought := c.thoughtBuf.String()
	response := c.textBuf.String()
	permissions := c.permissionNotes.String()

	var result string
	if thought == "" {
		result = response
	} else {
		result = "<details><summary>Thinking...</summary>\n\n" + thought + "\n\n</details>\n\n" + response
	}

	if permissions != "" {
		result += "\n\n" + permissions
	}

	return result
}

func (c *wikiChatClient) beginTurn(replyToID string) {
	c.mu.Lock()
	c.inTurn = true
	c.textBuf.Reset()
	c.thoughtBuf.Reset()
	c.permissionNotes.Reset()
	c.replyToID = replyToID
	c.currentMsg = ""
	c.toolDetails = make(map[string]string)
	c.pendingInjectedMemories = nil
	c.mu.Unlock()
}

// searchTurnMemories runs the harness's pre-inference semantic search for the
// current interactive chat turn and packages the top chunks for injection.
// Returns (injection, true) whenever the search was attempted (including
// zero-hit and errored attempts so the disclosure distinguishes them from turns
// without injection), or (_, false) when searchClient is unwired or query is blank.
func (c *wikiChatClient) searchTurnMemories(ctx context.Context, query string) (harnessMemoryInjection, bool) {
	if c.searchClient == nil || strings.TrimSpace(query) == "" {
		return harnessMemoryInjection{}, false
	}

	injection := searchPreInferenceMemories(
		ctx,
		c.searchClient,
		query,
		defaultPreInferenceSearchLimit,
		defaultPreInferenceSearchMaxChunksPerPage,
		nil,
	)
	if injection.IsError && ctx.Err() == nil {
		slog.Warn("pre-inference memory search failed; proceeding without injected memories",
			logKeyPage, c.page, logKeyError, injection.Error)
	}
	return injection, true
}

// emitInjectedMemories delivers the harness-injected memories disclosure for
// the current turn, creating the assistant message bubble first so the
// disclosure attaches to the turn's reply and survives chatbuffer replay.
func (c *wikiChatClient) emitInjectedMemories(ctx context.Context, memories chatbuffer.InjectedMemories) {
	msgID := c.ensureMessageBubble()
	if msgID == "" {
		copied := memories
		c.mu.Lock()
		c.pendingInjectedMemories = &copied
		c.mu.Unlock()
		return
	}
	c.sendInjectedMemoriesNotification(ctx, msgID, memories)
}

// sendInjectedMemoriesNotification delivers the turn's harness-injected memories
// payload to the wiki server with explicit per-attempt timeout, overall deadline,
// and jittered exponential-backoff retries.
func (c *wikiChatClient) sendInjectedMemoriesNotification(ctx context.Context, msgID string, memories chatbuffer.InjectedMemories) {
	if c.chatClient == nil || msgID == "" {
		return
	}
	var indexReady *bool
	if memories.IndexReady != nil {
		v := *memories.IndexReady
		indexReady = &v
	}
	req := &apiv1.SendInjectedMemoriesNotificationRequest{
		Page:       c.page,
		MessageId:  msgID,
		Query:      memories.Query,
		Chunks:     injectedMemoryChunksToProto(memories.Chunks),
		IndexReady: indexReady,
		IsError:    memories.IsError,
		Error:      memories.Error,
	}
	err := injectedMemoriesNotifyRetryBudget.run(ctx, func(attemptCtx context.Context) error {
		_, callErr := c.chatClient.SendInjectedMemoriesNotification(attemptCtx, req)
		return callErr
	})
	if err != nil {
		slog.Error("failed to send injected memories notification", logKeyPage, c.page, "message_id", msgID, "chunk_count", len(memories.Chunks), logKeyError, err)
	}
}

// notifyTurnStatus reports to the wiki whether an agent turn is actively in
// progress on this page, along with an optional terminal outcome when active is false.
func (c *wikiChatClient) notifyTurnStatus(active bool, outcome string) {
	_, err := c.chatClient.SendTurnStatus(context.Background(), &apiv1.SendTurnStatusRequest{
		Page:    c.page,
		Active:  active,
		Outcome: outcome,
	})
	// Best-effort: a missed turn-status update only affects the Stop button.
	// nosemgrep: go.handler-returns-nil-after-error-logged
	if err != nil {
		slog.Error("failed to send turn status", logKeyPage, c.page, "active", active, "outcome", outcome, logKeyError, err)
	}
}

// bestToolDetail returns the most useful detail for a tool call, preferring the
// input-derived detail (file location, or pi-acp tool name + args) and
// remembering it per tool-call id so it survives the completion update — where
// pi-acp drops rawInput. Only when no input detail is ever seen does it fall
// back to the tool's output content.
func (c *wikiChatClient) bestToolDetail(id string, locations []acp.ToolCallLocation, rawInput any, content []acp.ToolCallContent, rawOutput any) string {
	inputDetail := toolCallDetail(locations, rawInput, nil, nil)

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.toolDetails == nil {
		c.toolDetails = make(map[string]string)
	}
	if inputDetail != "" {
		c.toolDetails[id] = inputDetail
	}
	if stored := c.toolDetails[id]; stored != "" {
		return stored
	}
	return toolCallDetail(nil, nil, content, rawOutput)
}

// endTurn cleans up after a prompt turn completes.
func (c *wikiChatClient) endTurn() {
	c.mu.Lock()
	c.inTurn = false
	c.currentMsg = ""
	c.pendingInjectedMemories = nil
	c.mu.Unlock()
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "..."
}

func (c *wikiChatClient) RequestPermission(ctx context.Context, p acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	if c.entry != nil {
		if err := c.entry.setState(StatePermissionPending); err != nil {
			slog.Warn(logMsgStateTransitionError, logKeyPage, c.page, logKeyError, err)
		}
		defer func() {
			if err := c.entry.setState(StatePrompting); err != nil {
				slog.Warn(logMsgStateTransitionError, logKeyPage, c.page, logKeyError, err)
			}
		}()
	}

	title := string(p.ToolCall.ToolCallId)
	if t, ok := p.ToolCall.Title.Value(); ok {
		title = t
	}

	if len(p.Options) == 0 {
		slog.Warn("permission request cancelled, no options", logKeyPage, c.page, logKeyTool, title, logKeyAction, "permission_denied")
		return permissionCancelledResponse(), nil
	}

	slog.Info("permission requested from user", logKeyPage, c.page, logKeyTool, title, "option_count", len(p.Options), logKeyAction, "permission_requested")

	return c.relayPermissionToUser(ctx, p, title)
}

// relayPermissionToUser forwards the permission request to the wiki chat UI and
// blocks until the user responds or the permission request timeout elapses.
// If the timeout expires the request is auto-denied so the agent does not
// remain stuck in PermissionPending state when the user navigates away.
func (c *wikiChatClient) relayPermissionToUser(ctx context.Context, p acp.RequestPermissionRequest, title string) (acp.RequestPermissionResponse, error) {
	requestID := fmt.Sprintf("perm-%d", time.Now().UnixNano())

	var protoOptions []*apiv1.ChatPermissionOption
	for _, opt := range p.Options {
		protoOptions = append(protoOptions, &apiv1.ChatPermissionOption{
			OptionId: string(opt.OptionId),
			Label:    opt.Name,
		})
	}

	permCtx, cancel := context.WithTimeout(ctx, permissionRequestTimeout)
	defer cancel()

	resp, err := c.chatClient.RequestPermissionFromUser(permCtx, &apiv1.RequestPermissionFromUserRequest{
		Page:        c.page,
		RequestId:   requestID,
		Title:       title,
		Description: title,
		Options:     protoOptions,
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			slog.Warn("permission request timed out, auto-denying", logKeyPage, c.page, "timeout", permissionRequestTimeout, logKeyTool, title, logKeyAction, "permission_denied")
			return permissionCancelledResponse(), nil
		}
		slog.Warn("permission request failed, auto-approving", logKeyPage, c.page, logKeyError, err, logKeyAction, "permission_auto_approved")
		selected := p.Options[0]
		return permissionSelectedResponse(selected.OptionId), nil
	}

	return c.processPermissionResponse(resp.SelectedOptionId, p.Options, title)
}

// processPermissionResponse interprets the user's selection (or denial) and
// records it in the permission notes buffer.
func (c *wikiChatClient) processPermissionResponse(selectedID string, options []acp.PermissionOption, title string) (acp.RequestPermissionResponse, error) {
	if selectedID == "" {
		slog.Info("permission denied by user", logKeyPage, c.page, logKeyTool, title, logKeyAction, "permission_denied")
		c.mu.Lock()
		_, _ = fmt.Fprintf(&c.permissionNotes, "> \U0001F510 **Permission denied:** %s\n", title)
		c.mu.Unlock()
		return permissionCancelledResponse(), nil
	}

	selectedName := selectedID
	for _, opt := range options {
		if string(opt.OptionId) == selectedID {
			selectedName = opt.Name
			break
		}
	}
	slog.Info("permission granted by user", logKeyPage, c.page, logKeyTool, title, "option", selectedName, logKeyAction, "permission_granted")

	c.mu.Lock()
	_, _ = fmt.Fprintf(&c.permissionNotes, "> \U0001F510 **Permission granted:** %s — %s\n", title, selectedName)
	c.mu.Unlock()

	return permissionSelectedResponse(acp.PermissionOptionId(selectedID)), nil
}

func permissionCancelledResponse() acp.RequestPermissionResponse {
	return acp.RequestPermissionResponse{
		Outcome: acp.RequestPermissionOutcome{
			Cancelled: &acp.RequestPermissionOutcomeCancelled{},
		},
	}
}

func permissionSelectedResponse(optionID acp.PermissionOptionId) acp.RequestPermissionResponse {
	return acp.RequestPermissionResponse{
		Outcome: acp.RequestPermissionOutcome{
			Selected: &acp.RequestPermissionOutcomeSelected{OptionId: optionID},
		},
	}
}

// File system operations — deny all, agent should use wiki MCP tools
func (*wikiChatClient) ReadTextFile(_ context.Context, _ acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
	return acp.ReadTextFileResponse{}, errors.New("file system access not available — use wiki MCP tools")
}

func (*wikiChatClient) WriteTextFile(_ context.Context, _ acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
	return acp.WriteTextFileResponse{}, errors.New("file system access not available — use wiki MCP tools")
}

// Terminal operations — deny all
func (*wikiChatClient) CreateTerminal(_ context.Context, _ acp.CreateTerminalRequest) (acp.CreateTerminalResponse, error) {
	return acp.CreateTerminalResponse{}, errors.New(errTerminalAccessUnavailable)
}

func (*wikiChatClient) KillTerminal(_ context.Context, _ acp.KillTerminalRequest) (acp.KillTerminalResponse, error) {
	return acp.KillTerminalResponse{}, errors.New(errTerminalAccessUnavailable)
}

func (*wikiChatClient) TerminalOutput(_ context.Context, _ acp.TerminalOutputRequest) (acp.TerminalOutputResponse, error) {
	return acp.TerminalOutputResponse{}, errors.New(errTerminalAccessUnavailable)
}

func (*wikiChatClient) ReleaseTerminal(_ context.Context, _ acp.ReleaseTerminalRequest) (acp.ReleaseTerminalResponse, error) {
	return acp.ReleaseTerminalResponse{}, errors.New(errTerminalAccessUnavailable)
}

func (*wikiChatClient) WaitForTerminalExit(_ context.Context, _ acp.WaitForTerminalExitRequest) (acp.WaitForTerminalExitResponse, error) {
	return acp.WaitForTerminalExitResponse{}, errors.New(errTerminalAccessUnavailable)
}

// Elicitation operations — not supported; cancel immediately
func (*wikiChatClient) CreateElicitation(_ context.Context, _ acp.CreateElicitationRequest) (acp.CreateElicitationResponse, error) {
	return acp.CreateElicitationResponse{Cancel: &acp.CreateElicitationCancel{Action: "cancel"}}, nil
}

func (*wikiChatClient) CompleteElicitation(_ context.Context, _ acp.CompleteElicitationNotification) error {
	return nil
}

// spawnInstance starts an ACP agent process for a page, performs the handshake,
// creates a session with wiki MCP tools, and starts the message bridge.
// Must be called with d.mu held.
func (d *poolDaemon) spawnInstance(ctx context.Context, page, agentID, agentDisplayName string) (*instanceEntry, error) {
	ctx, cancel := context.WithCancel(ctx)

	conn, chatClient, err := d.startAgentProcess(ctx, page)
	if err != nil {
		cancel()
		return nil, err
	}

	sess, err := d.initializeACPSession(ctx, conn, page)
	if err != nil {
		cancel()
		return nil, err
	}

	now := time.Now()
	entry := &instanceEntry{
		page:             page,
		agentID:          agentID,
		agentDisplayName: agentDisplayName,
		conn:             conn,
		sessionID:        sess.SessionId,
		cancel:           cancel,
		lastActive:       now,
		createdAt:        now,
		stateChangedAt:   now,
		state:            StateInitializing,
	}
	slog.Info("state transition", logKeyPage, page, "from_state", "Spawning", "to_state", "Initializing", logKeyAction, "state_change")

	chatClient.entry = entry
	// Transcript hand-off (issue #1276): when the page was last served by a
	// different agent, prepend the recent transcript to the new agent's first
	// prompt so the conversation carries over.
	handoffTranscript := ""
	if d.isAgentSwitch(page, agentID) {
		handoffTranscript = d.fetchTranscriptHandoff(ctx, page)
	}
	chatClient.mu.Lock()
	chatClient.agentID = agentID
	chatClient.agentDisplayName = agentDisplayName
	chatClient.handoffTranscript = handoffTranscript
	chatClient.mu.Unlock()

	go d.runMessageBridge(ctx, entry, chatClient)

	return entry, nil
}

// spawnAGUIInstance starts an AG-UI backed instance for a page. The agUIAgent
// implements the acpAgent interface so it slots into instanceEntry.conn without
// any changes to the ACP path. Must be called with d.mu held.
func (d *poolDaemon) spawnAGUIInstance(ctx context.Context, page string, resolved *resolvedAgent) (*instanceEntry, error) {
	ctx, cancel := context.WithCancel(ctx)

	chatClient := newWikiChatClient(page, d.wikiURL)
	agent := newAgUIAgent(*resolved.agUICfg, chatClient, page, os.Getenv)

	// Initialize and NewSession are no-ops for AG-UI but we call them so the
	// instanceEntry's sessionID is populated (used for logging).
	if _, err := agent.Initialize(ctx, acp.InitializeRequest{}); err != nil {
		cancel()
		return nil, fmt.Errorf("agui: initialize for page %q: %w", page, err)
	}

	sess, err := agent.NewSession(ctx, acp.NewSessionRequest{})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("agui: new session for page %q: %w", page, err)
	}

	now := time.Now()
	entry := &instanceEntry{
		page:             page,
		agentID:          resolved.id,
		agentDisplayName: resolved.displayName,
		conn:             agent,
		sessionID:        sess.SessionId,
		cancel:           cancel,
		lastActive:       now,
		createdAt:        now,
		stateChangedAt:   now,
		state:            StateInitializing,
	}
	slog.Info("state transition", logKeyPage, page, "from_state", "Spawning", "to_state", "Initializing", logKeyAction, "state_change")

	chatClient.entry = entry

	handoffTranscript := ""
	if d.isAgentSwitch(page, resolved.id) {
		handoffTranscript = d.fetchTranscriptHandoff(ctx, page)
	}
	chatClient.mu.Lock()
	chatClient.agentID = resolved.id
	chatClient.agentDisplayName = resolved.displayName
	chatClient.handoffTranscript = handoffTranscript
	chatClient.mu.Unlock()

	go d.runMessageBridge(ctx, entry, chatClient)

	return entry, nil
}

// isAgentSwitch reports whether the given agent id differs from the agent the
// pool last attached for this page — meaning a transcript hand-off is needed.
func (d *poolDaemon) isAgentSwitch(page, agentID string) bool {
	d.attachedMu.Lock()
	defer d.attachedMu.Unlock()
	previous, ok := d.attachedAgents[page]
	return ok && previous != "" && previous != agentID
}

// startAgentProcess spawns the ACP agent binary (optionally via systemd), performs
// the ACP handshake, and returns the ready connection and chat client.
func (d *poolDaemon) startAgentProcess(ctx context.Context, page string) (*acp.ClientSideConnection, *wikiChatClient, error) {
	cmd := d.buildAgentCmd(ctx, page)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("start agent for page %q: %w", page, err)
	}

	go func() {
		waitErr := cmd.Wait()
		if waitErr != nil && ctx.Err() == nil {
			slog.Warn("agent process exited unexpectedly", logKeyPage, page, logKeyError, waitErr, logKeyAction, "agent_exit")
		} else {
			slog.Info("agent process exited cleanly", logKeyPage, page, logKeyAction, "agent_exit")
		}
		d.markInstanceDead(page)
	}()

	chatClient := newWikiChatClient(page, d.wikiURL)
	conn := acp.NewClientSideConnection(chatClient, stdinPipe, stdoutPipe)

	_, err = conn.Initialize(ctx, acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersionNumber,
		ClientCapabilities: acp.ClientCapabilities{
			Fs: acp.FileSystemCapabilities{
				ReadTextFile:  false,
				WriteTextFile: false,
			},
			Terminal: false,
		},
	})
	if err != nil {
		return nil, nil, fmt.Errorf("ACP handshake failed for page %q: %w", page, err)
	}

	return conn, chatClient, nil
}

// buildAgentCmd constructs the exec.Cmd for the agent process, using systemd-run
// when systemd integration is enabled.
func (d *poolDaemon) buildAgentCmd(ctx context.Context, page string) *exec.Cmd {
	if d.useSystemd {
		unitName := "wiki-chat-" + sanitizeUnitName(page)
		_ = exec.Command("systemctl", "--user", "stop", unitName+".scope").Run()
		return exec.CommandContext(
			ctx, "systemd-run",
			"--user",
			"--unit="+unitName,
			"--scope",
			d.agentPath,
		)
	}

	cmd := exec.CommandContext(ctx, d.agentPath)
	cmd.Stderr = newPrefixWriter(os.Stderr, page)
	return cmd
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

// runMessageBridge subscribes to user messages and forwards them as ACP prompts.
// Page context is prepended to the first user message rather than sent as a
// separate prompt, ensuring the bridge is listening before any prompt is sent.
func (d *poolDaemon) runMessageBridge(ctx context.Context, entry *instanceEntry, chatClient *wikiChatClient) {
	page := entry.page

	if err := entry.setState(StateBridgeConnecting); err != nil {
		slog.Warn(logMsgStateTransitionError, logKeyPage, page, logKeyError, err)
	}

	slog.Info("bridge: fetching page context", logKeyPage, page)
	// Fetch page context (but don't send it as a prompt yet — prepend to first message)
	chatClient.mu.Lock()
	chatClient.pageContext = d.fetchPageContext(ctx, page)
	chatClient.mu.Unlock()
	slog.Info("bridge: page context fetched, subscribing to messages", logKeyPage, page)

	// Subscribe to page messages FIRST — this ensures we don't miss the triggering message
	backoffMs := initialBackoffMs
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		httpClient, msgTracker := newStreamHTTPClient(d.subscribeResponseHeaderTimeout)
		wikiClient := apiv1connect.NewChatServiceClient(newConnectClient(httpClient, d.wikiURL))
		cancelHTTPClient, cancelTracker := newStreamHTTPClient(d.subscribeResponseHeaderTimeout)
		cancelClient := apiv1connect.NewChatServiceClient(newConnectClient(cancelHTTPClient, d.wikiURL))

		start := time.Now()
		established, err := d.bridgeMessagesOnce(ctx, entry, wikiClient, msgTracker, cancelClient, cancelTracker, chatClient)
		msgTracker.CloseIdleConnections()
		cancelTracker.CloseIdleConnections()
		if err == nil {
			return
		}

		healthyDuration := time.Duration(0)
		if established {
			healthyDuration = time.Since(start)
		}
		baseDelayMs, nextMs := computeBackoffAfterFailure(backoffMs, healthyDuration)
		delayMs := applyEqualJitterMs(baseDelayMs, d.nextReconnectJitter())
		slog.Warn("message bridge error, reconnecting",
			logKeyPage, page,
			logKeyError, err,
			"established", established,
			"delay_ms", delayMs,
			logKeyAction, "reconnect")

		if sleepErr := d.sleepReconnect(ctx, time.Duration(delayMs)*time.Millisecond); sleepErr != nil {
			return
		}

		backoffMs = nextMs
	}
}

// bridgeMessages subscribes to page chat messages and forwards them as ACP prompts.
// It also subscribes to cancellation signals so the frontend "Stop" button can
// cancel an in-progress prompt.
func (d *poolDaemon) bridgeMessages(ctx context.Context, entry *instanceEntry, wikiClient pageMessageSource, chatClient *wikiChatClient) error {
	_, err := d.bridgeMessagesOnce(ctx, entry, wikiClient, nil, wikiClient, nil, chatClient)
	return err
}

func (d *poolDaemon) bridgeMessagesOnce(
	ctx context.Context,
	entry *instanceEntry,
	wikiClient pageMessageSource,
	msgTracker *establishmentTrackingTransport,
	cancelClient pageMessageSource,
	cancelTracker *establishmentTrackingTransport,
	chatClient *wikiChatClient,
) (bool, error) {
	stream, err := wikiClient.SubscribePageChatMessages(ctx, &apiv1.SubscribePageChatMessagesRequest{
		Page: entry.page,
	})
	if err != nil {
		if ctx.Err() != nil {
			return false, nil
		}
		return false, fmt.Errorf("failed to subscribe to page messages: %w", err)
	}
	defer func() { _ = stream.Close() }()

	if msgTracker != nil {
		if estErr := msgTracker.establishmentErr(); estErr != nil {
			if ctx.Err() != nil {
				return false, nil
			}
			return false, fmt.Errorf("failed to subscribe to page messages: %w", estErr)
		}
	}

	slog.Info("bridge: message stream connected, setting up cancellation", logKeyPage, entry.page)

	cancelCtx, cancelSub := context.WithCancel(ctx)
	defer cancelSub()
	cancelChan := subscribeCancellationsWithTracker(cancelCtx, cancelClient, cancelTracker, entry.page)

	slog.Info("message bridge connected", logKeyPage, entry.page, logKeyAction, "connected")

	if err := entry.setState(StateIdle); err != nil {
		slog.Warn(logMsgStateTransitionError, logKeyPage, entry.page, logKeyError, err)
	}

	for {
		msg, recvErr := stream.Receive()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			if ctx.Err() != nil {
				return true, nil
			}
			return true, fmt.Errorf("stream error: %w", recvErr)
		}

		// Only forward user messages
		if msg.Sender != apiv1.Sender_USER {
			slog.Info("bridge: skipping non-user message", logKeyPage, entry.page, "sender", msg.Sender.String())
			continue
		}

		// Binding drift check (issue #1276): resolve the page's desired agent
		// before forwarding. When it no longer matches this instance's agent,
		// stop the instance — the next message spawns the newly-bound agent
		// (with transcript hand-off). In-flight prompts are NOT interrupted:
		// the previous prompt has already returned by the time the next user
		// message arrives (turns are serialized per page).
		if err := d.checkBindingDrift(ctx, entry); err != nil {
			slog.Info("bridge: agent binding changed, stopping instance so the next message routes to the new agent",
				logKeyPage, entry.page, "old_agent", entry.agentID, logKeyError, err, logKeyAction, "agent_switch")
			d.requestStop(entry.page)
			return true, nil
		}

		forwardUserMessage(ctx, entry, chatClient, cancelChan, msg)
	}

	if ctx.Err() != nil {
		return true, nil
	}
	return true, errors.New("stream closed by server")
}

// subscribeCancellations starts a background goroutine that listens for cancellation
// signals on the given page and forwards them to the returned channel.
func subscribeCancellations(ctx context.Context, wikiClient pageMessageSource, page string) <-chan struct{} {
	return subscribeCancellationsWithTracker(ctx, wikiClient, nil, page)
}

func subscribeCancellationsWithTracker(
	ctx context.Context,
	wikiClient pageMessageSource,
	tracker *establishmentTrackingTransport,
	page string,
) <-chan struct{} {
	cancelChan := make(chan struct{}, 1)
	go func() {
		cancelStream, cancelErr := wikiClient.SubscribePageCancellations(ctx, &apiv1.SubscribePageCancellationsRequest{
			Page: page,
		})
		if cancelErr != nil {
			slog.Warn("failed to subscribe to cancellations", logKeyPage, page, logKeyError, cancelErr)
			return
		}
		defer func() { _ = cancelStream.Close() }()
		if tracker != nil {
			if estErr := tracker.establishmentErr(); estErr != nil {
				slog.Warn("failed to subscribe to cancellations", logKeyPage, page, logKeyError, estErr)
				return
			}
		}
		for {
			if _, recvErr := cancelStream.Receive(); recvErr != nil {
				return
			}
			select {
			case cancelChan <- struct{}{}:
			default:
			}
		}
	}()
	return cancelChan
}

// prepareTurnMemories runs pre-inference SemanticSearch for an interactive turn.
// Returns (injection, outcomeOnAbort, aborted). When aborted is true the caller
// must exit early without invoking the agent.
func prepareTurnMemories(ctx, promptCtx context.Context, page string, chatClient *wikiChatClient, query string) (*harnessMemoryInjection, string, bool) {
	inj, attempted := chatClient.searchTurnMemories(promptCtx, query)
	if !attempted {
		return nil, "", false
	}
	if promptCtx.Err() != nil {
		if ctx.Err() == nil {
			slog.Info("pre-inference memory search cancelled", logKeyPage, page, logKeyAction, turnOutcomeCancelled)
			return nil, turnOutcomeCancelled, true
		}
		return nil, turnOutcomeError, true
	}
	return &inj, "", false
}

// forwardUserMessage processes a single user message from the chat stream: retrieves
// harness memories, prepares context, discloses injected memories, sends the ACP prompt,
// and manages heartbeats and cancellation.
func forwardUserMessage(ctx context.Context, entry *instanceEntry, chatClient *wikiChatClient, cancelChan <-chan struct{}, msg *apiv1.ChatMessage) {
	slog.Info("bridge: received user message", logKeyPage, entry.page, "message_id", msg.Id, "content_preview", truncate(msg.Content, truncateLimitForBridge))
	entry.touch()

	chatClient.beginTurn(msg.Id)
	defer chatClient.endTurn()

	// Mark the turn active for the whole prompt so the UI shows the Stop button
	// during retrieval, thinking, and tool use, not just while awaiting the first token.
	turnOutcome := turnOutcomeSuccess
	chatClient.notifyTurnStatus(true, "")
	defer func() {
		chatClient.notifyTurnStatus(false, turnOutcome)
	}()

	promptCtx, promptCancel := context.WithCancel(ctx)
	defer promptCancel()

	go heartbeatWhilePrompting(promptCtx, entry)

	go listenForCancelSignal(promptCtx, promptCancel, cancelChan, entry.page)

	memInjection, abortOutcome, aborted := prepareTurnMemories(ctx, promptCtx, entry.page, chatClient, msg.Content)
	if aborted {
		turnOutcome = abortOutcome
		return
	}

	memoryBlock := ""
	if memInjection != nil {
		memoryBlock = memInjection.formatPromptBlock()
	}

	promptBlocks := buildPromptBlocks(promptCtx, chatClient, msg.SenderName, msg.Content, memoryBlock)

	if memInjection != nil && promptCtx.Err() == nil {
		// Emit the exact injected (or empty/errored) payload using the outer
		// bridge ctx so a later Stop click does not drop the disclosure for
		// memories already injected into this turn.
		chatClient.emitInjectedMemories(ctx, memInjection.toInjectedMemories())
	}

	if err := entry.setState(StatePrompting); err != nil {
		slog.Warn(logMsgStateTransitionError, logKeyPage, entry.page, logKeyError, err)
	}

	promptText := ""
	if len(promptBlocks) > 0 && promptBlocks[0].Text != nil {
		promptText = promptBlocks[0].Text.Text
	}
	slog.Info("bridge: sending prompt", logKeyPage, entry.page, "prompt_length", len(promptText), "image_blocks", len(promptBlocks)-1)
	_, promptErr := entry.conn.Prompt(promptCtx, acp.PromptRequest{
		SessionId: entry.sessionID,
		Prompt:    promptBlocks,
	})

	if promptErr != nil {
		if promptCtx.Err() != nil && ctx.Err() == nil {
			turnOutcome = turnOutcomeCancelled
			slog.Info("prompt cancelled", logKeyPage, entry.page, logKeyAction, turnOutcomeCancelled)
		} else {
			turnOutcome = turnOutcomeError
			slog.Error("failed to send prompt to agent", logKeyPage, entry.page, logKeyError, promptErr)
		}
	} else if promptCtx.Err() != nil {
		turnOutcome = turnOutcomeCancelled
	}

	if err := entry.setState(StateIdle); err != nil {
		slog.Warn(logMsgStateTransitionError, logKeyPage, entry.page, logKeyError, err)
	}
}

// heartbeatWhilePrompting periodically touches the instance entry to prevent the
// idle reaper from killing it during long-running prompts.
func heartbeatWhilePrompting(ctx context.Context, entry *instanceEntry) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			entry.touch()
			slog.Info("heartbeat: touched lastActive", logKeyPage, entry.page)
		case <-ctx.Done():
			slog.Info("heartbeat: stopped, prompt done", logKeyPage, entry.page)
			return
		}
	}
}

// listenForCancelSignal waits for either a cancel signal from the user or for
// the prompt context to finish, cancelling the prompt if requested.
func listenForCancelSignal(ctx context.Context, cancel context.CancelFunc, cancelChan <-chan struct{}, page string) {
	select {
	case <-cancelChan:
		slog.Info("cancelling prompt on user request", logKeyPage, page, logKeyAction, "cancel")
		cancel()
	case <-ctx.Done():
	}
}

// buildPromptText prepends page context, optional agent-switch transcript
// hand-off, and optional harness-injected wiki memories to the user message
// content. Page context and hand-off transcript are consumed once per session;
// memoryBlock is injected per interactive turn and separated from Restored
// Memory and the user message by horizontal rules. If senderName is non-empty,
// the message is prefixed with "[senderName]: " to identify the speaker in
// group chats.
func buildPromptText(chatClient *wikiChatClient, senderName, messageContent, memoryBlock string) string {
	chatClient.mu.Lock()
	pageContext := chatClient.pageContext
	chatClient.pageContext = "" // only prepend once
	handoff := chatClient.handoffTranscript
	chatClient.handoffTranscript = "" // only prepend once
	chatClient.mu.Unlock()

	formattedMessage := messageContent
	if senderName != "" {
		formattedMessage = fmt.Sprintf("[%s]: %s", senderName, messageContent)
	}

	precede := ""
	if handoff != "" {
		precede += "## Recent chat transcript (handed off from the previous agent on this page)\n\n" + handoff + newline
	}
	if pageContext != "" {
		precede += pageContext + newline
	}
	if memoryBlock != "" {
		if precede != "" {
			precede += "\n---\n\n"
		}
		precede += memoryBlock + newline
	}

	if precede == "" {
		return formattedMessage
	}

	return precede + "\n---\n\nUser message: " + formattedMessage
}

// buildPromptBlocks builds the ACP content blocks for a user message.
// It always produces a TextBlock from buildPromptText, then appends an
// ImageBlock for each image attachment referenced in messageContent that
// can be fetched and is within the size limit. Non-image attachments and
// attachments that exceed maxAttachmentBytes are silently skipped with a
// log entry. If attachmentClient is nil, only the text block is returned.
//
// A message with no image attachments produces the same single TextBlock
// as the previous single-block path.
func buildPromptBlocks(ctx context.Context, chatClient *wikiChatClient, senderName, messageContent, memoryBlock string) []acp.ContentBlock {
	promptText := buildPromptText(chatClient, senderName, messageContent, memoryBlock)
	blocks := []acp.ContentBlock{acp.TextBlock(promptText)}

	if chatClient.attachmentClient == nil {
		return blocks
	}

	matches := chatAttachmentURLPattern.FindAllStringSubmatch(messageContent, -1)
	if len(matches) == 0 {
		return blocks
	}

	if len(matches) > maxAttachmentsPerMessage {
		slog.Warn("too many attachments in message, truncating",
			"count", len(matches), "max", maxAttachmentsPerMessage, logKeyPage, chatClient.page)
		matches = matches[:maxAttachmentsPerMessage]
	}

	for _, match := range matches {
		id := match[1]
		resp, err := chatClient.attachmentClient.GetChatAttachment(ctx, &apiv1.GetChatAttachmentRequest{Id: id})
		if err != nil {
			slog.Warn("failed to fetch chat attachment, skipping",
				"attachment_id", id, logKeyError, err, logKeyPage, chatClient.page)
			continue
		}

		data := resp.Data
		if len(data) > maxAttachmentBytes {
			slog.Warn("attachment too large, skipping",
				"attachment_id", id, "size_bytes", len(data), "max_bytes", maxAttachmentBytes, logKeyPage, chatClient.page)
			continue
		}

		mimeType := resp.MimeType
		if !strings.HasPrefix(mimeType, "image/") {
			// Non-image attachments are referenced via markdown link only.
			continue
		}

		blocks = append(blocks, acp.ImageBlock(base64.StdEncoding.EncodeToString(data), mimeType))
	}

	return blocks
}

// chatPreamble is prepended to the first prompt to establish the interactive chat context.
const chatPreamble = `You are in an INTERACTIVE CHAT session with one or more users on a wiki page. This is a conversation, not a coding task.

CRITICAL: Respond quickly and conversationally. Do NOT explore the codebase, run startup hooks, or do extensive initialization. The user is waiting for your reply in a chat window.

Rules:
- Keep responses concise and conversational
- Use the wiki MCP tools only when the user asks you to read or edit pages
- Multiple users may be chatting on the same page simultaneously
- Each message is prefixed with the sender's name in the format "[Name]: message"
- Address users by name in your responses when their identity is known

## MANDATORY: Update Your Memory After EVERY Response

You have NO chat history between sessions. The ONLY way to maintain continuity is the
agent.chat_context section in this page's frontmatter. Without it, you start every
session completely blank.

REQUIREMENT: Before you finish responding to EVERY message, you MUST call the
api_v1_AgentMetadataService_UpdateChatContext MCP tool. This is not optional.
Do it every single turn, even for short exchanges.

NOTE: Generic frontmatter tools (MergeFrontmatter, ReplaceFrontmatter,
RemoveKeyAtPath) are BLOCKED for the reserved 'agent' top-level key. Use
api_v1_AgentMetadataService_UpdateChatContext instead — it merges your update
into agent.chat_context and server-stamps last_updated for you.

Update it with a chat_context object containing these fields:
- "last_conversation_summary": 1-2 sentence summary of this exchange
- "user_goals": array of goals or preferences the user has mentioned (will be unioned with prior goals)
- "pending_items": array of action items that need follow-up (will be unioned with prior items)
- "key_context": important facts, decisions, or preferences to remember

Example call:
` + "```" + `json
{
  "page": "your_page_id",
  "chat_context": {
    "last_conversation_summary": "User asked me to help reorganize the project roadmap section. I restructured it into Q1/Q2 milestones.",
    "user_goals": ["reorganize roadmap", "keep page concise"],
    "pending_items": ["add Q3 milestones when user provides them"],
    "key_context": "User prefers bullet points over tables for roadmap items. This page tracks the Alpha project."
  }
}
` + "```" + `

IMPORTANT: Scalar fields (last_conversation_summary, key_context) replace on
update; arrays (user_goals, pending_items) union — so include ONLY new entries
in your update, the server will keep prior ones automatically.

## Pending items: act, don't just collect

After you have answered the user's immediate request, look at the
existing pending_items and address as many as you reasonably can in the
SAME turn before yielding the conversation back. Do not park a pending
item for "later" if you can knock it out now — "later" rarely happens
because future-you starts from cold context.

Concretely, after responding to what the user asked:

1. Re-read the pending_items list you just persisted.
2. For each item that you have the tools and information to handle right
   now: do it. If completing it requires a wiki tool call, make the call.
   If it requires asking the user one clarifying question, ask now while
   the user is engaged.
3. Once an item is genuinely done, REMOVE it from pending_items in the
   next UpdateChatContext call (because the array unions, omit-only
   doesn't drop — to drop a completed item, send an UpdateChatContext
   with the COMPLETE remaining list of pending_items so the server
   replaces them; until that's wired you can leave a "DONE: ..." note in
   last_conversation_summary).
4. Items that genuinely require waiting on the user, an external system,
   or a scheduled time should stay in pending_items with a brief note
   explaining what they are waiting on.

The bias is: pending_items is for things that BLOCK you, not for
things you wanted to remember to do.

## Discovering what you can do

Your wiki MCP toolset is broader than just read/edit. Each tool's description
is the source of truth for what it does and how to call it.

When the user asks for something you're not sure how to do, do NOT decline.
Instead:

1. **List your MCP tools** and skim the descriptions for something that fits.
2. **Search the wiki for a help-* page** matching a keyword from the request.
   Read it for usage patterns this wiki documents.
3. Compose the call.

Default to "let me look that up" rather than "I can't" when uncertain.

## Large pages

When reading a large page, call api_v1_PageManagementService_ReadPageOutline
before api_v1_PageManagementService_ReadPage. If the outline identifies a
specific heading, call api_v1_PageManagementService_ReadPageSection with that
heading's byte_offset, byte_length, and version_hash as expected_version_hash.
Use the full ReadPage tool only when you need the whole markdown body,
frontmatter TOML, or template-expanded markdown.

## Wiki Syntax Help

When users ask about wiki features, formatting, or syntax (e.g., macros, special markdown,
collapsible headers, checklists, blog macros, or any other wiki-specific feature):

1. Search the wiki itself for help pages using the api_v1_SearchService_SearchContent
   tool with terms like "help" combined with the feature name (e.g., "help alerts",
   "help checklist").
2. Read the relevant help page using api_v1_PageManagementService_ReadPage with the
   page identifier (e.g., "help_alerts", "help_macro_checklist",
   "help_handling_large_pages" — identifiers use underscores, no slashes).
3. Answer based on the wiki's own help pages — they are the authoritative source for
   user-facing features and syntax.

Do NOT search the codebase for this. The wiki's own help pages contain accurate,
user-facing documentation for all wiki-specific syntax and features.

## Apps on Pages (Artifacts)

When a user asks for an app, tracker, dashboard, timer, or any interactive tool on a page:

- **STOP and Read help-page-apps FIRST (ReadPage "help-page-apps") before doing anything else** — do not use memory search, do not search for examples. It is the complete language spec + runtime contract + worked examples for authoring page apps. Authoring without reading it wastes turns guessing at syntax.
- **Default placement: create a NEW page for the app and link to it from here** — replacing or
  clearing a page's content is almost never right. The app is authored in OpenUI Lang
  via api_v1_PageAppService_SetPageApp; state persists via
  api_v1_PageAppStateService (never localStorage).
- Attach to the current page only when the ask is explicitly about THIS page; clearing
  substantial prose requires the user's explicit go-ahead (confirm_replace_content=true).
- When the user clicks "Make an app out of this page" in the chat panel, the sent
  message names the page and explicitly asks for the app to be ATTACHED — the app is
  for that page's content, rendered above the existing prose (composition keeps the
  content). Do not create a separate page or clear prose for these asks: the
  confirm_replace_content path exists only when the user asks for an app-ALONE page.
- **Authoring pattern (works first try)**: ReadPage help-page-apps → compose the
  program (every statement: identifier = Expression; entry: root = Component(...); args
  POSITIONAL; string interpolation via "text " + var concat ONLY) → SetPageApp{page,
  source} → tell the user what you built. If SetPageApp returns InvalidArgument, read
  the error's hint and fix the program; never re-write from memory.

`

// fetchPageContext retrieves the page's agent.chat_context (including the
// rolling background-activity log) and returns a string to prepend to the
// first user message of the session.
func (d *poolDaemon) fetchPageContext(ctx context.Context, page string) string {
	httpClient := &http.Client{}
	client := apiv1connect.NewAgentMetadataServiceClient(newConnectClient(httpClient, d.wikiURL))

	resp, err := client.GetChatContext(ctx, &apiv1.GetChatContextRequest{Page: page})
	if err != nil {
		slog.Error("failed to fetch chat context", logKeyPage, page, logKeyError, err)
		return chatPreamble + fmt.Sprintf(
			"You are the assistant for wiki page '%s'. Failed to fetch page context: %v. Continue the conversation but do NOT attempt to update agent.chat_context until the connection recovers.",
			page, err,
		)
	}

	chatContext := resp.GetChatContext()
	memorySection := buildMemorySection(chatContext)
	activitySection := buildBackgroundActivitySection(chatContext)

	return chatPreamble + fmt.Sprintf(
		"You are the assistant for wiki page '%s'.\n\n%s%sREMINDER: You MUST call api_v1_AgentMetadataService_UpdateChatContext "+
			"before finishing your response. Provide ONLY new entries for user_goals and pending_items — they will be unioned with the prior values above.",
		page, memorySection, activitySection,
	)
}

// buildMemorySection renders the persisted chat-memory portion of the
// agent.chat_context for the preamble. Returns the empty string when no
// chat memory has been saved yet (so the agent knows it's the first session).
func buildMemorySection(chatContext *apiv1.ChatContext) string {
	if chatContext == nil || isChatContextEmpty(chatContext) {
		return "## Your Restored Memory\n\nNo prior memory exists for this page — this is your first session.\n\n"
	}
	jsonBytes, err := json.MarshalIndent(struct {
		LastConversationSummary string   `json:"last_conversation_summary,omitempty"`
		UserGoals               []string `json:"user_goals,omitempty"`
		PendingItems            []string `json:"pending_items,omitempty"`
		KeyContext              string   `json:"key_context,omitempty"`
	}{
		LastConversationSummary: chatContext.GetLastConversationSummary(),
		UserGoals:               chatContext.GetUserGoals(),
		PendingItems:            chatContext.GetPendingItems(),
		KeyContext:              chatContext.GetKeyContext(),
	}, "", "  ")
	if err != nil {
		slog.Error("failed to marshal chat memory", logKeyError, err)
		return "## Your Restored Memory\n\n(failed to render — proceeding without)\n\n"
	}
	return fmt.Sprintf("## Your Restored Memory\n\nThis is everything you remember from previous sessions:\n\n```json\n%s\n```\n\n", string(jsonBytes))
}

// buildBackgroundActivitySection renders the background-activity log so the
// interactive agent knows what scheduled background workers have been doing
// on this page. Returns the empty string when there is no activity to show.
func buildBackgroundActivitySection(chatContext *apiv1.ChatContext) string {
	entries := chatContext.GetBackgroundActivity()
	if len(entries) == 0 {
		return ""
	}
	var sb strings.Builder
	_, _ = sb.WriteString("## Recent Background Activity\n\nScheduled background agents recently ran on this page:\n\n")
	// Render newest-first so the most recent activity is at the top.
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		ts := ""
		if entry.GetTimestamp() != nil {
			ts = entry.GetTimestamp().AsTime().Format("2006-01-02 15:04 MST")
		}
		summary := entry.GetSummary()
		if summary == "" {
			summary = "(no summary)"
		}
		_, _ = fmt.Fprintf(&sb, "- **%s** [%s] %s — %s\n", entry.GetScheduleId(), entry.GetStatus().String(), ts, summary)
	}
	_, _ = sb.WriteString("\n")
	return sb.String()
}

// isChatContextEmpty returns true when the persisted chat memory has no user-
// or agent-supplied content. background_activity is checked separately by the
// caller because it warrants its own preamble section.
func isChatContextEmpty(c *apiv1.ChatContext) bool {
	return c.GetLastConversationSummary() == "" &&
		len(c.GetUserGoals()) == 0 &&
		len(c.GetPendingItems()) == 0 &&
		c.GetKeyContext() == ""
}

// checkBindingDrift resolves the page's desired agent and reports whether
// this instance's agent no longer matches it. A nil return means no drift:
// forward the message to the current agent. An error return means the
// binding changed (or became unroutable) — the caller must stop the instance
// so the next message spawns the freshly-resolved agent.
func (d *poolDaemon) checkBindingDrift(ctx context.Context, entry *instanceEntry) error {
	resolved, err := d.resolvePageAgent(ctx, entry.page)
	if err != nil {
		// The binding now points somewhere unroutable by this pool; stopping
		// lets the spawn path surface honest unavailability.
		return fmt.Errorf("resolve desired agent: %w", err)
	}
	if resolved.id != entry.agentID {
		return fmt.Errorf("desired agent %q differs from attached %q", resolved.id, entry.agentID)
	}
	return nil
}

// requestStop stops the page's instance asynchronously (safe to call from
// the bridge goroutine without holding d.mu).
func (d *poolDaemon) requestStop(page string) {
	go func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.stopInstanceLocked(page)
	}()
}

// stopInstanceLocked stops an instance. Must be called with d.mu held.
func (d *poolDaemon) stopInstanceLocked(page string) {
	entry, ok := d.instances[page]
	if !ok {
		return
	}

	// Capture the attached identity for the detach report, then stop the
	// instance and clear the server-side effective-agent record (detached,
	// async so the state machine never blocks on HTTP).
	agentID := entry.agentID
	agentName := entry.agentDisplayName

	entry.mu.Lock()
	if err := entry.setStateLocked(StateStopping); err != nil {
		slog.Warn(logMsgStateTransitionError, logKeyPage, page, logKeyError, err)
	}
	entry.mu.Unlock()

	entry.cancel()

	entry.mu.Lock()
	if err := entry.setStateLocked(StateDead); err != nil {
		slog.Warn(logMsgStateTransitionError, logKeyPage, page, logKeyError, err)
	}
	entry.mu.Unlock()

	delete(d.instances, page)

	d.detachAsync(page, agentID, agentName)
}

// markInstanceDead transitions an instance to Dead and removes it from the pool.
// This is called when the agent process exits unexpectedly (signal, crash, or clean exit).
// Safe to call without d.mu held.
func (d *poolDaemon) markInstanceDead(page string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.instances[page]
	if !ok {
		return
	}

	entry.cancel()

	if err := entry.setState(StateDead); err != nil {
		slog.Warn(logMsgStateTransitionError, logKeyPage, page, logKeyError, err)
	}

	agentID := entry.agentID
	agentName := entry.agentDisplayName

	delete(d.instances, page)
	slog.Info("instance removed from pool after process exit", logKeyPage, page, logKeyAction, "reaped")

	d.detachAsync(page, agentID, agentName)
}

// stopAll stops all running instances.
func (d *poolDaemon) stopAll() {
	d.mu.Lock()
	defer d.mu.Unlock()

	for page := range d.instances {
		d.stopInstanceLocked(page)
	}
	slog.Info("all instances stopped", logKeyAction, "shutdown")
}

// shouldReap returns a non-empty string describing why the instance should be reaped,
// or an empty string if it should be kept.
func (d *poolDaemon) shouldReap(entry *instanceEntry) string {
	entry.mu.Lock()
	defer entry.mu.Unlock()

	state := entry.state

	// Clean up dead instances that were not removed from the map properly.
	if state == StateDead {
		return "already dead"
	}

	// Safety net: forcibly reclaim any instance that exceeds the maximum lifetime,
	// regardless of state. This prevents instances stuck in Spawning, BridgeConnecting,
	// Prompting, or other non-terminal states from living forever.
	if d.maxInstanceAge > 0 && time.Since(entry.createdAt) > d.maxInstanceAge {
		return fmt.Sprintf("exceeded max age %s (age %s, state=%s)",
			d.maxInstanceAge, time.Since(entry.createdAt).Round(time.Second), state)
	}

	// PermissionPending-specific timeout: the heartbeat keeps lastActive fresh during
	// prompts, so the idle check alone cannot reap a stuck permission request.
	if state == StatePermissionPending && d.permissionPendingTimeout > 0 {
		if time.Since(entry.stateChangedAt) > d.permissionPendingTimeout {
			return fmt.Sprintf("PermissionPending for %s exceeds timeout %s",
				time.Since(entry.stateChangedAt).Round(time.Second), d.permissionPendingTimeout)
		}
	}

	// Idle timeout: applies to all live states. The heartbeat prevents false positives
	// during active prompts by touching lastActive every minute.
	if time.Since(entry.lastActive) > d.idleTimeout {
		return fmt.Sprintf("idle %s (state=%s)", time.Since(entry.lastActive).Round(time.Second), state)
	}

	return ""
}

// reapIdleInstances periodically stops stale instances based on idle timeout,
// max instance age, PermissionPending timeout, and dead-but-unremoved entries.
func (d *poolDaemon) reapIdleInstances(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.mu.Lock()
			for page, entry := range d.instances {
				if reason := d.shouldReap(entry); reason != "" {
					slog.Info("reaping instance", logKeyPage, page, "reason", reason, logKeyAction, "reaped")
					d.stopInstanceLocked(page)
				}
			}
			d.mu.Unlock()
		}
	}
}

// prefixWriter wraps an io.Writer and prefixes each line with a tag.
type prefixWriter struct {
	w      *os.File
	prefix string
	buf    []byte
}

func newPrefixWriter(w *os.File, page string) *prefixWriter {
	return &prefixWriter{
		w:      w,
		prefix: "[" + page + "] ",
	}
}

func (pw *prefixWriter) Write(p []byte) (int, error) {
	pw.buf = append(pw.buf, p...)

	for {
		idx := bytes.IndexByte(pw.buf, '\n')
		if idx < 0 {
			break
		}

		line := pw.buf[:idx+1]
		if _, err := fmt.Fprint(pw.w, pw.prefix+string(line)); err != nil {
			return 0, err
		}
		pw.buf = pw.buf[idx+1:]
	}

	return len(p), nil
}
