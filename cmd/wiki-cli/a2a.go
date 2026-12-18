package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	cli "gopkg.in/urfave/cli.v1"

	internalagui "github.com/brendanjerwin/simple_wiki/internal/agui"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
)

// flagA2APort and flagA2AAgentName are CLI flag names shared across flag
// registration and lookup sites.
const (
	flagA2APort      = "a2a-port"
	flagA2AAgentName = "a2a-agent-name"
)

// a2aPart is one content part of an A2A message (v0.3 wire shape).
type a2aPart struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// a2aMessage is an A2A message (v0.3 wire shape).
type a2aMessage struct {
	Role      string    `json:"role"`
	Parts     []a2aPart `json:"parts"`
	TaskID    string    `json:"taskId,omitempty"`
	ContextID string    `json:"contextId,omitempty"`
}

// a2aStatus is an A2A task status snapshot.
type a2aStatus struct {
	State     string      `json:"state"`
	Message   *a2aMessage `json:"message,omitempty"`
	Progress  string      `json:"progress,omitempty"` // in-flight agent text while state=working
	Timestamp string      `json:"timestamp"`          // RFC3339
}

// a2aArtifact is an A2A task artifact.
type a2aArtifact struct {
	Parts []a2aPart `json:"parts"`
}

// a2aTaskJSON is the task object returned over the wire (v0.3, camelCase —
// the pi-a2a-adaptor normalizes on contextId presence).
type a2aTaskJSON struct {
	ID        string        `json:"id"`
	ContextID string        `json:"contextId"`
	Status    a2aStatus     `json:"status"`
	Artifacts []a2aArtifact `json:"artifacts,omitempty"`
	History   []a2aMessage  `json:"history,omitempty"`
}

// a2aServerConfig configures the A2A server. Secrets are env-only so they
// never appear in `ps` output.
type a2aServerConfig struct {
	Port           int           // flag --a2a-port, 0 = disabled (default 0)
	Bind           string        // flag --a2a-bind, default "0.0.0.0"
	PublicURL      string        // flag --a2a-public-url (card.url; gateway path in prod)
	AgentName      string        // flag --a2a-agent-name (agent card name/skill naming)
	ChatPersona    string        // display name of the chat AI persona (preamble identity)
	BearerToken    string        // env WIKI_CLI_A2A_BEARER_TOKEN
	ProxySecret    string        // env WIKI_CLI_A2A_TRUSTED_PROXY_SECRET
	ProxyHeader    string        // flag --a2a-trusted-proxy-header, default X-A2A-Trusted-Proxy-Secret
	StatePath      string        // flag --a2a-state-path: JSON file for persisted task results (empty = memory-only)
	TLSCertPath    string        // flag --a2a-tls-cert (empty = plain HTTP)
	TLSKeyPath     string        // flag --a2a-tls-key
	TaskTimeout    time.Duration // flag --a2a-task-timeout, default 30m
	MaxTaskTimeout time.Duration // flag --a2a-max-task-timeout, default 60m

	MaxTasks     int    // flag --a2a-max-tasks, default 128
	AGUIEndpoint string // AG-UI 1.0 POST /run endpoint backing task execution
	AGUIToken    string // optional bearer token for AGUIEndpoint
}

// trustedProxySecretHeader is the default shared-secret header a trusted
// reverse proxy (e.g. the mcp-gateway) sets when forwarding authenticated
// A2A traffic to this server. Configurable via --a2a-trusted-proxy-header.
const trustedProxySecretHeader = "X-A2A-Trusted-Proxy-Secret"

// a2aCaller is the resolved identity of whoever dispatched the task, so the
// agent (and the journal) know who is delegating.
type a2aCaller struct {
	Login      string // verified human identity (email), gateway path only
	ClientID   string // gateway client_id (e.g. gwmcp-1a2b…), gateway path only
	ClientName string // human-readable client name (e.g. "Mars", "claude.ai"), gateway path only
}

// describe renders a human-readable one-line caller identity.
func (c a2aCaller) describe() string {
	var who string
	switch {
	case c.ClientName != "" && c.ClientID != "":
		who = fmt.Sprintf("%s (%s)", c.ClientName, c.ClientID)
	case c.ClientName != "":
		who = c.ClientName
	case c.ClientID != "":
		who = c.ClientID
	default:
		who = "unknown caller"
	}
	if c.Login != "" {
		return fmt.Sprintf("%s authorized by %s", who, c.Login)
	}
	switch c.ClientName {
	case a2aCallerPIAgent:
		return "pi-agent (shared tailnet bearer)"
	case a2aCallerTailnet:
		return "tailnet caller (no credentials)"
	default:
	}
	return who
}

// a2aTask is the internal in-memory task record.
type a2aTask struct {
	ID        string
	ContextID string
	UserText  string
	FinalText string
	// ProgressText is the agent's in-flight output for a working task,
	// mirrored live from the session's message-chunk collector. Empty
	// until the agent streams its first visible text. Rendered on
	// tasks/get as status.progress so pollers see liveness mid-run.
	ProgressText string
	Caller       a2aCaller
	State        string // "working" | "completed" | "failed" | "canceled"
	CreatedAt    time.Time
	cancel       context.CancelFunc
	// reqIDKey is the canonical string form of the JSON-RPC request id from the
	// originating message/send call. Used to clean up the server's requestToTask
	// map when this task is pruned. Empty when the caller did not supply an id.
	reqIDKey string
}

func (t *a2aTask) terminal() bool {
	return t.State == "completed" || t.State == "failed" || t.State == "canceled"
}

// a2aConfig is the message/send configuration block.
type a2aConfig struct {
	AcceptedOutputModes []string `json:"acceptedOutputModes"`
	Blocking            bool     `json:"blocking"`
}

// a2aParams is the JSON-RPC params object.
type a2aParams struct {
	Message       *a2aMessage     `json:"message"`
	Configuration a2aConfig       `json:"configuration"`
	Metadata      map[string]any  `json:"metadata"`
	ID            string          `json:"id"`
	ContextID     string          `json:"contextId"`
	RequestID     json.RawMessage `json:"requestId"` // $/cancel_request notification
}

// a2aJSONRPCRequest is an inbound JSON-RPC 2.0 request. The id is echoed
// verbatim (number or string).
type a2aRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	ID      json.RawMessage `json:"id,omitempty"`
	Params  a2aParams       `json:"params"`
}

type a2aResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  *a2aTaskJSON    `json:"result,omitempty"`
	Error   *a2aError       `json:"error,omitempty"`
}

type a2aError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// JSON-RPC error codes.
const (
	a2aErrParse          = -32700
	a2aErrInvalidRequest = -32600
	a2aErrMethodNotFound = -32601
	a2aErrInvalidParams  = -32602
	a2aErrTaskNotFound   = -32001
)

// a2a tunables and wire literals.
const (
	defaultA2ATaskTimeout    = 30 * time.Minute
	defaultA2AMaxTaskTimeout = 60 * time.Minute
	// a2aMetadataTimeoutKey lets callers override the per-task deadline via
	// message/send metadata (number of seconds). Clamped to [1s, cfg.MaxTaskTimeout].
	a2aMetadataTimeoutKey = "a2a_task_timeout_seconds"
	defaultA2AMaxTasks    = 128

	a2aIDRandomBytes = 16 // 128-bit task ids
	a2aCtxRandomHex  = 8  // context ids: "ctx-" + 8 hex bytes

	a2aHeaderReadTimeout  = 10 * time.Second
	a2aReadTimeout        = 30 * time.Second
	a2aWriteTimeout       = 30 * time.Second
	a2aIdleTimeout        = 120 * time.Second
	a2aMaxRequestBodyByte = 1 << 20 // 1 MiB JSON-RPC body cap

	a2aTaskIDPrefix = "a2a-"
	a2aCtxIDPrefix  = "ctx-"

	a2aPartKindText   = "text"
	a2aModeText       = "text/plain"
	a2aRoleAgent      = "agent"
	a2aRoleUser       = "user"
	a2aStateWorking   = "working"
	a2aStateCanceled  = "canceled"
	a2aStateCompleted = "completed"
	a2aStateFailed    = "failed"
	a2aCallerPIAgent  = "pi-agent"
	a2aCallerTailnet  = "tailnet caller"

	logKeyTaskID = "task_id"
	logKeyCtxID  = "context_id"
	logKeyCaller = "caller"

	headerContentType   = "Content-Type"
	headerAuthorization = "Authorization"
	contentTypeJSON     = "application/json"
)

// a2aPreamble is prepended to every A2A task prompt (with the persona name
// and caller identity interpolated). Tells the agent it is executing a
// delegated one-shot task, not an interactive chat.
const a2aPreamble = `You are %s, a household AI assistant, executing a delegated task received via the A2A protocol. This is NOT an interactive wiki chat: no user is watching a chat page, you cannot ask clarifying questions, and permission requests are auto-denied. Use your normal tools to complete the task. Your final message is returned verbatim to the calling agent as the task result, so end with a complete, self-contained answer. Requesting party: %s.

## Task

%s`

// taskRunner is the test seam for task execution. nil = real execution.
type taskRunner func(ctx context.Context, task *a2aTask, caller a2aCaller) (string, error)

// a2aServer serves the A2A JSON-RPC surface for delegated tasks backed by an
// AG-UI 1.0 HTTP+SSE agent endpoint (e.g. wiki-cli acp-adapter or AgentOS).
type a2aServer struct {
	cfg        a2aServerConfig
	aguiRunner internalagui.OutboundRunner

	// taskRunner, when non-nil, replaces real task execution (tests).
	taskRunner taskRunner

	mu    sync.Mutex
	tasks map[string]*a2aTask

	// requestToTask maps the canonical JSON-RPC request-id string of a
	// message/send call to the resulting A2A task ID, so that
	// $/cancel_request notifications (which carry the original request id)
	// can cancel the right task. Protected by mu.
	requestToTask map[string]string

	// persistPath, when non-empty, persists terminal task records to a JSON
	// file so tasks/get keeps returning results across service restarts and
	// deploys. Empty = memory-only (tests).
	persistPath string

	// contextLocks serializes concurrent message/send turns on the same
	// contextId, and startedContexts tracks whether turn 1 has already sent
	// a2aPreamble so follow-up messages send bare continuation text.
	contextLocks    map[string]*sync.Mutex
	startedContexts map[string]bool
}

// buildA2AFlags returns the --a2a-* flags shared by `wiki-cli a2a` and
// `wiki-cli acp-adapter`.
func buildA2AFlags() []cli.Flag {
	return []cli.Flag{
		cli.IntFlag{
			Name:  flagA2APort,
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

func a2aConfigFromCLI(c *cli.Context, aguiEndpoint, aguiToken string) a2aServerConfig {
	return a2aServerConfig{
		Port:           c.Int(flagA2APort),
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
		AGUIEndpoint:   aguiEndpoint,
		AGUIToken:      aguiToken,
	}
}

func buildA2ACommand() cli.Command {
	return cli.Command{
		Name:  "a2a",
		Usage: "Serve inbound A2A JSON-RPC tasks backed by an AG-UI endpoint",
		Description: `Runs a standalone A2A v0.3 JSON-RPC gateway that executes delegated tasks
against any AG-UI 1.0 HTTP+SSE endpoint (such as 'wiki-cli acp-adapter' or an
AgentOS host). Alternatively, pass --a2a-port directly to 'wiki-cli acp-adapter'
to co-host both in one process.`,
		Flags: append([]cli.Flag{
			cli.StringFlag{
				Name:   "agui-endpoint",
				EnvVar: "WIKI_CLI_A2A_AGUI_ENDPOINT",
				Usage:  "AG-UI 1.0 POST /run endpoint URL (required)",
			},
			cli.StringFlag{
				Name:   "agui-token-env",
				EnvVar: "WIKI_CLI_A2A_AGUI_TOKEN_ENV",
				Usage:  "Name of environment variable holding optional bearer token for --agui-endpoint",
			},
		}, buildA2AFlags()...),
		Action: runA2ACommand,
	}
}

func runA2ACommand(c *cli.Context) error {
	endpoint := strings.TrimSpace(c.String("agui-endpoint"))
	if endpoint == "" {
		return errors.New("a2a: --agui-endpoint is required")
	}
	if c.Int(flagA2APort) <= 0 {
		return errors.New("a2a: --a2a-port must be > 0")
	}
	aguiToken := ""
	if tokenEnv := strings.TrimSpace(c.String("agui-token-env")); tokenEnv != "" {
		aguiToken = os.Getenv(tokenEnv)
	}
	srv, err := newA2AServer(a2aConfigFromCLI(c, endpoint, aguiToken))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.serve(ctx)
}

// newA2AServer validates config and constructs the server. Trust model
// (Brendan's 2026-09-27 final directive): every dispatch requires a
// credential (trusted-proxy secret or bearer), same as every other MCP
// route — fail-closed. A deployment MUST configure at least one.
func newA2AServer(cfg a2aServerConfig) (*a2aServer, error) {
	if cfg.Bind == "" {
		cfg.Bind = "0.0.0.0"
	}
	if cfg.ProxyHeader == "" {
		cfg.ProxyHeader = trustedProxySecretHeader
	}
	if cfg.AgentName == "" {
		cfg.AgentName = "wiki-chat-agent"
	}
	if cfg.TaskTimeout <= 0 {
		cfg.TaskTimeout = defaultA2ATaskTimeout
	}
	if cfg.MaxTaskTimeout <= 0 {
		cfg.MaxTaskTimeout = defaultA2AMaxTaskTimeout
	}
	if cfg.MaxTaskTimeout < cfg.TaskTimeout {
		return nil, fmt.Errorf("a2a: --a2a-max-task-timeout (%s) must be >= --a2a-task-timeout (%s)", cfg.MaxTaskTimeout, cfg.TaskTimeout)
	}
	if cfg.MaxTasks <= 0 {
		cfg.MaxTasks = defaultA2AMaxTasks
	}
	if cfg.BearerToken == "" && cfg.ProxySecret == "" {
		return nil, errors.New("a2a: refusing to start without credentials: set WIKI_CLI_A2A_BEARER_TOKEN and/or WIKI_CLI_A2A_TRUSTED_PROXY_SECRET")
	}
	if (cfg.TLSCertPath == "") != (cfg.TLSKeyPath == "") {
		return nil, errors.New("a2a: --a2a-tls-cert and --a2a-tls-key must be set together")
	}
	if cfg.TLSCertPath == "" && cfg.Bind != "127.0.0.1" && cfg.Bind != "localhost" && cfg.Bind != "::1" {
		slog.Warn("a2a: TLS disabled and bind is not loopback; traffic is unencrypted", "bind", cfg.Bind)
	}
	s := &a2aServer{
		cfg:             cfg,
		aguiRunner:      internalagui.NewOutboundClient(nil),
		tasks:           make(map[string]*a2aTask),
		requestToTask:   make(map[string]string),
		contextLocks:    make(map[string]*sync.Mutex),
		startedContexts: make(map[string]bool),
	}
	if cfg.StatePath != "" {
		s.persistPath = cfg.StatePath
		if err := s.loadPersistedTasks(); err != nil {
			slog.Warn("a2a: could not load persisted task records; starting fresh", "path", cfg.StatePath, "error", err)
		}
	}
	return s, nil
}

// persistedTaskRecord is the on-disk shape of a terminal task.
type persistedTaskRecord struct {
	ID        string    `json:"id"`
	ContextID string    `json:"contextId"`
	UserText  string    `json:"userText"`
	FinalText string    `json:"finalText"`
	State     string    `json:"state"`
	Caller    a2aCaller `json:"caller"`
	CreatedAt time.Time `json:"createdAt"`
}

// loadPersistedTasks reads terminal task records from the state file into
// memory, and sweeps any persisted non-terminal (i.e. in-flight-at-crash)
// tasks to failed with a truthful reason — clients polling those ids get a
// terminal state instead of task-not-found. Malformed state files start
// fresh (the file is best-effort bookkeeping, not a database).
func (s *a2aServer) loadPersistedTasks() error {
	data, err := os.ReadFile(s.cfg.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil // first boot with persistence; nothing to load
	}
	if err != nil {
		return err
	}
	var records []persistedTaskRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return err
	}
	for _, r := range records {
		task := &a2aTask{
			ID:        r.ID,
			ContextID: r.ContextID,
			UserText:  r.UserText,
			FinalText: r.FinalText,
			Caller:    r.Caller,
			State:     r.State,
			CreatedAt: r.CreatedAt,
		}
		if !task.terminal() {
			// In-flight at shutdown: sweep to a truthful terminal state.
			task.State = a2aStateFailed
			task.FinalText = "service restarted while task was in flight"
			slog.Info("a2a swept in-flight task on startup",
				logKeyTaskID, task.ID,
				logKeyAction, "a2a_task_swept")
		}
		task.cancel = func() {
			// terminal task; no-op cancel
		}
		s.tasks[task.ID] = task
	}
	slog.Info("a2a loaded persisted task records",
		"count", len(records),
		logKeyAction, "a2a_tasks_loaded")
	return nil
}

// persistTaskRecords writes every in-memory task record to the state file.
// Tasks in `working` state are persisted too — a crash mid-flight must
// leave a durable row so the next startup can sweep it to a truthful
// terminal state (otherwise clients get -32001 instead of "restarted").
// Best-effort: persistence failures are logged, not fatal — the in-memory
// record remains authoritative for the life of the process.
func (s *a2aServer) persistTaskRecords() {
	if s.persistPath == "" {
		return
	}
	s.mu.Lock()
	records := make([]persistedTaskRecord, 0, len(s.tasks))
	for _, t := range s.tasks {
		records = append(records, persistedTaskRecord{
			ID: t.ID, ContextID: t.ContextID, UserText: t.UserText,
			FinalText: t.FinalText, State: t.State, Caller: t.Caller,
			CreatedAt: t.CreatedAt,
		})
	}
	s.mu.Unlock()

	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		slog.Error("a2a: marshal task records failed", logKeyError, err)
		return
	}
	// Atomic write: temp file + rename.
	tmp := s.persistPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		slog.Error("a2a: persist task records failed", "path", s.persistPath, logKeyError, err)
		return
	}
	if err := os.Rename(tmp, s.persistPath); err != nil {
		slog.Error("a2a: persist task records failed", "path", s.persistPath, logKeyError, err)
	}
}

// serve runs the HTTP server until ctx is done.
func (s *a2aServer) serve(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/agent-card.json", s.handleCard)
	mux.HandleFunc("POST /{$}", s.handleDispatch)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	srv := &http.Server{
		Addr:              net.JoinHostPort(s.cfg.Bind, strconv.Itoa(s.cfg.Port)),
		Handler:           mux,
		ReadHeaderTimeout: a2aHeaderReadTimeout,
		ReadTimeout:       a2aReadTimeout,
		WriteTimeout:      a2aWriteTimeout,
		IdleTimeout:       a2aIdleTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		var err error
		if s.cfg.TLSCertPath != "" {
			err = srv.ListenAndServeTLS(s.cfg.TLSCertPath, s.cfg.TLSKeyPath)
		} else {
			err = srv.ListenAndServe()
		}
		errCh <- err
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("a2a: server error: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		<-errCh
		return nil
	}
}

// agentCard renders the public AgentCard for this server. The agent name is
// deployment config (cfg.AgentName) — this repo ships a generic wiki-chat
// agent and never hard-codes a personal assistant's name.
func (s *a2aServer) agentCard() map[string]any {
	url := s.cfg.PublicURL
	name := s.cfg.AgentName
	displayName := s.cfg.ChatPersona
	if displayName == "" {
		displayName = name
	}
	return map[string]any{
		"name":        name,
		"description": displayName + " household AI assistant (wiki-chat agent). Executes delegated one-shot tasks and returns the final answer as task text.",
		"version":     version,
		"url":         url,
		"provider":    map[string]any{"organization": "home_lab"},
		"capabilities": map[string]any{
			"streaming":         false,
			"pushNotifications": false,
		},
		// Bearer is the documented credential shape (trusted-proxy secret or
		// shared bearer token, per deployment).
		"securitySchemes": map[string]any{
			"bearer": map[string]any{
				"httpAuthSecurityScheme": map[string]any{
					"scheme":       "Bearer",
					"bearerFormat": "string",
				},
			},
		},
		"defaultInputModes":  []string{a2aModeText},
		"defaultOutputModes": []string{a2aModeText},
		"supportedInterfaces": []map[string]any{{
			"url":             url,
			"protocolBinding": "JSONRPC",
			"protocolVersion": "0.3",
			"tenant":          "",
		}},
		"skills": []map[string]any{{
			"id":          name + "-delegate",
			"name":        displayName + " Delegated Task",
			"description": "Run a one-shot task through " + displayName + ". The agent completes the task non-interactively (permission requests are auto-denied) and its final message is returned verbatim as the task result.",
			"tags":        []string{name, "delegation", "household", "wiki"},
			"examples":    []string{"Summarize this week's chore chart", "Check the dinner plan and list missing groceries"},
			"inputModes":  []string{a2aModeText},
			"outputModes": []string{a2aModeText},
		}},
	}
}

func (s *a2aServer) handleCard(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set(headerContentType, contentTypeJSON)
	_ = json.NewEncoder(w).Encode(s.agentCard())
}

// authorize resolves the caller identity from the request. Dispatch-only;
// the card is public.
//
// Trust model (Brendan's 2026-09-27 final directive): the listener requires
// a credential on EVERY dispatch, same as every other MCP route — no
// token-free exceptions. Fail-closed: no valid credential → 401. Accepted
// credentials:
//   - The configured trusted-proxy header + secret (constant-time compared)
//     — this is how the mcp-gateway forwards authenticated traffic.
//   - A matching Bearer token — programmatic callers (pi-adaptor).
//
// A present-but-wrong proxy secret is a spoofing attempt: fail closed.
func (s *a2aServer) authorize(r *http.Request) (a2aCaller, bool) {
	if proxySecret := r.Header.Get(s.cfg.ProxyHeader); proxySecret != "" {
		expected := s.cfg.ProxySecret
		if expected != "" && subtle.ConstantTimeCompare([]byte(proxySecret), []byte(expected)) == 1 {
			return a2aCaller{
				Login:      r.Header.Get("Tailscale-User-Login"),
				ClientID:   r.Header.Get("X-Gateway-Client-ID"),
				ClientName: r.Header.Get("X-Gateway-Client-Name"),
			}, true
		}
		// Present-but-wrong secret: spoofing attempt, fail closed.
		return a2aCaller{}, false
	}

	if auth := r.Header.Get(headerAuthorization); auth != "" {
		const prefix = "Bearer "
		if strings.HasPrefix(auth, prefix) {
			token := auth[len(prefix):]
			if s.cfg.BearerToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.BearerToken)) == 1 {
				return a2aCaller{ClientName: a2aCallerPIAgent}, true
			}
		}
	}
	// No credential or non-matching credential: unauthorized.
	return a2aCaller{}, false
}

func (s *a2aServer) handleDispatch(w http.ResponseWriter, r *http.Request) {
	// Fail-closed: no valid credential → 401. No WWW-Authenticate challenge
	// (the credential shapes are documented out-of-band, not negotiated).
	caller, ok := s.authorize(r)
	if !ok {
		w.Header().Set(headerContentType, contentTypeJSON)
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		s.writeError(w, nil, a2aErrInvalidRequest, fmt.Sprintf("read body: %v", err))
		return
	}

	// Single JSON object only — batch/array bodies are not supported (v0.3
	// single-request dialect).
	var probe any
	if err := json.Unmarshal(body, &probe); err != nil {
		s.writeError(w, nil, a2aErrParse, fmt.Sprintf("invalid JSON: %v", err))
		return
	}
	if _, ok := probe.(map[string]any); !ok {
		s.writeError(w, nil, a2aErrInvalidRequest, "single JSON object request expected")
		return
	}

	var req a2aRequest
	if err := json.Unmarshal(body, &req); err != nil {
		s.writeError(w, nil, a2aErrParse, fmt.Sprintf("invalid JSON: %v", err))
		return
	}
	if req.JSONRPC != "2.0" {
		s.writeError(w, req.ID, a2aErrInvalidRequest, "jsonrpc must be \"2.0\"")
		return
	}

	switch req.Method {
	case "message/send":
		s.handleMessageSend(w, r, req, caller)
	case "tasks/get":
		s.handleTaskGet(w, req)
	case "tasks/cancel":
		s.handleTaskCancel(w, req)
	case "tasks/list":
		s.handleTaskList(w, req)
	case "$/cancel_request":
		s.handleCancelNotification(w, req, caller)
	default:
		s.writeError(w, req.ID, a2aErrMethodNotFound, fmt.Sprintf("unknown method: %s", req.Method))
	}
}

func (s *a2aServer) handleMessageSend(w http.ResponseWriter, _ *http.Request, req a2aRequest, caller a2aCaller) {
	if req.Params.Message == nil {
		s.writeError(w, req.ID, a2aErrInvalidParams, "params.message is required")
		return
	}
	text := extractA2AText(req.Params.Message.Parts)
	if strings.TrimSpace(text) == "" {
		s.writeError(w, req.ID, a2aErrInvalidParams, "message must contain non-empty text part")
		return
	}
	taskTimeout := s.taskTimeoutFromMetadata(req.Params.Metadata)
	if taskTimeout < 0 {
		s.writeError(w, req.ID, a2aErrInvalidParams, taskTimeoutMetadataErr)
		return
	}

	task := &a2aTask{
		ID:        a2aTaskIDPrefix + randomHex(a2aIDRandomBytes),
		ContextID: req.Params.Message.ContextID,
		UserText:  text,
		Caller:    caller,
		State:     a2aStateWorking,
		CreatedAt: time.Now(),
	}
	if task.ContextID == "" {
		task.ContextID = a2aCtxIDPrefix + randomHex(a2aCtxRandomHex)
	}

	taskCtx, cancel := context.WithCancel(context.Background())
	task.cancel = cancel

	s.mu.Lock()
	s.pruneLocked()
	s.tasks[task.ID] = task
	if len(req.ID) > 0 {
		key := callerReqKey(caller, req.ID)
		task.reqIDKey = key
		s.requestToTask[key] = task.ID
	}
	snap := s.snapshot(task)
	s.mu.Unlock()

	slog.Info("a2a task started",
		logKeyTaskID, task.ID,
		logKeyCtxID, task.ContextID,
		logKeyCaller, caller.describe(),
		logKeyAction, "a2a_task_start")

	// Persist the `working` row immediately: if the service dies mid-flight,
	// the next startup sweeps this id to a truthful terminal state instead
	// of the client polling into -32001.
	s.persistTaskRecords()

	go s.executeA2ATask(taskCtx, task, taskTimeout)

	s.writeResult(w, req.ID, snap)
}

func extractA2AText(parts []a2aPart) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Kind == a2aPartKindText {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// taskTimeoutMetadataErr is the rejection message for a malformed
// metadata timeout override ("metadata.a2a_task_timeout_seconds").
const taskTimeoutMetadataErr = "metadata.a2a_task_timeout_seconds must be a positive number of seconds; values above the server's max task timeout are clamped to the max"

// a2aTimeoutParseFloatBits is the bit size for parsing the metadata
// timeout override as a decimal floating-point number of seconds.
const a2aTimeoutParseFloatBits = 64

// taskTimeoutFromMetadata resolves the per-task deadline override. Returns
// s.cfg.TaskTimeout when the key is absent. Returns -1 for a malformed
// value (caller rejects the dispatch). Valid values are clamped to
// [1s, cfg.MaxTaskTimeout]; accepted types: number (seconds, JSON decodes
// as float64), numeric string, or json.Number.
func (s *a2aServer) taskTimeoutFromMetadata(metadata map[string]any) time.Duration {
	raw, ok := metadata[a2aMetadataTimeoutKey]
	if !ok || raw == nil {
		return s.cfg.TaskTimeout
	}
	var seconds float64
	switch v := raw.(type) {
	case float64:
		seconds = v
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), a2aTimeoutParseFloatBits)
		if err != nil {
			return -1
		}
		seconds = f
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return -1
		}
		seconds = f
	default:
		return -1
	}
	if seconds <= 0 {
		return -1
	}
	d := time.Duration(seconds * float64(time.Second))
	if d < time.Second {
		return -1
	}
	if d > s.cfg.MaxTaskTimeout {
		d = s.cfg.MaxTaskTimeout
	}
	return d
}

// a2aProgressMaxRunes caps the mirrored in-flight progress text: long
// turns stream megabytes of accumulated chunks, and the mirror only needs
// a tail window for tasks/get liveness. Grows are dropped, not buffered.
const a2aProgressMaxRunes = 400

// truncateProgress keeps at most a2aProgressMaxRunes runes of s: an
// ellipsis marker plus the trailing window. Total length is capped.
func truncateProgress(s string) string {
	r := []rune(s)
	if len(r) <= a2aProgressMaxRunes {
		return s
	}
	return "…" + string(r[len(r)-(a2aProgressMaxRunes-1):])
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failing means the OS entropy source is broken; failing
		// loudly here is safer than issuing predictable task IDs.
		panic(fmt.Sprintf("a2a: crypto/rand read failed: %v", err))
	}
	return hex.EncodeToString(b)
}

// callerReqKey returns the requestToTask map key for a given caller and
// JSON-RPC request id. The caller identity is included so two authenticated
// gateway clients using the same numeric request id cannot cancel each
// other's tasks.
func callerReqKey(caller a2aCaller, reqID json.RawMessage) string {
	return caller.ClientID + ":" + caller.Login + ":" + string(reqID)
}

// tasksCount returns the number of in-memory tasks (test helper).
func (s *a2aServer) tasksCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.tasks)
}

// pruneLocked evicts the oldest terminal tasks when the store exceeds
// MaxTasks. Never evicts non-terminal tasks. Must be called with s.mu held.
func (s *a2aServer) pruneLocked() {
	if len(s.tasks) < s.cfg.MaxTasks {
		return
	}
	ids := make([]string, 0, len(s.tasks))
	for id := range s.tasks {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		ti, tj := s.tasks[ids[i]], s.tasks[ids[j]]
		// Terminal-first, then oldest-first.
		if ti.terminal() != tj.terminal() {
			return ti.terminal()
		}
		return ti.CreatedAt.Before(tj.CreatedAt)
	})
	for _, id := range ids {
		if len(s.tasks) < s.cfg.MaxTasks {
			break
		}
		t := s.tasks[id]
		if !t.terminal() {
			break
		}
		if t.reqIDKey != "" && s.requestToTask[t.reqIDKey] == t.ID {
			delete(s.requestToTask, t.reqIDKey)
		}
		delete(s.tasks, id)
	}
}

// snapshot renders the wire-shape task object. Must be called with s.mu held
// OR on a task whose goroutine no longer mutates it.
func (*a2aServer) snapshot(t *a2aTask) *a2aTaskJSON {
	status := a2aStatus{
		State:     t.State,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	out := &a2aTaskJSON{
		ID:        t.ID,
		ContextID: t.ContextID,
		Status:    status,
	}
	if t.terminal() {
		msg := &a2aMessage{
			Role:      a2aRoleAgent,
			Parts:     []a2aPart{{Kind: a2aPartKindText, Text: t.FinalText}},
			TaskID:    t.ID,
			ContextID: t.ContextID,
		}
		status.Message = msg
		out.Status = status
		out.Artifacts = []a2aArtifact{{Parts: []a2aPart{{Kind: a2aPartKindText, Text: t.FinalText}}}}
		userMsg := a2aMessage{Role: a2aRoleUser, Parts: []a2aPart{{Kind: a2aPartKindText, Text: t.UserText}}, TaskID: t.ID, ContextID: t.ContextID}
		out.History = []a2aMessage{userMsg, *msg}
	} else if t.ProgressText != "" {
		// Working task with in-flight agent output: expose it so pollers
		// can show liveness and sequence while the task runs.
		status.Progress = t.ProgressText
		out.Status = status
	}
	return out
}

func (s *a2aServer) handleTaskGet(w http.ResponseWriter, req a2aRequest) {
	if req.Params.ID == "" {
		s.writeError(w, req.ID, a2aErrInvalidParams, "params.id is required")
		return
	}
	s.mu.Lock()
	task, ok := s.tasks[req.Params.ID]
	if !ok {
		s.mu.Unlock()
		s.writeError(w, req.ID, a2aErrTaskNotFound, fmt.Sprintf("task not found: %s", req.Params.ID))
		return
	}
	snap := s.snapshot(task)
	s.mu.Unlock()
	s.writeResult(w, req.ID, snap)
}

func (s *a2aServer) handleTaskCancel(w http.ResponseWriter, req a2aRequest) {
	if req.Params.ID == "" {
		s.writeError(w, req.ID, a2aErrInvalidParams, "params.id is required")
		return
	}
	s.mu.Lock()
	task, ok := s.tasks[req.Params.ID]
	if ok && !task.terminal() {
		task.cancel()
		task.State = a2aStateCanceled
		slog.Info("a2a task canceled", logKeyTaskID, task.ID, logKeyAction, "a2a_task_cancel")
	}
	if !ok {
		s.mu.Unlock()
		s.writeError(w, req.ID, a2aErrTaskNotFound, fmt.Sprintf("task not found: %s", req.Params.ID))
		return
	}
	snap := s.snapshot(task)
	s.mu.Unlock()
	s.writeResult(w, req.ID, snap)
}

// handleCancelNotification handles the $/cancel_request JSON-RPC notification
// sent by A2A callers wishing to cancel an in-flight message/send. The
// requestId in the params corresponds to the JSON-RPC id of the originating
// message/send call. Per JSON-RPC 2.0 spec, notifications must not produce a
// response object — the server returns an empty 200 OK body.
func (s *a2aServer) handleCancelNotification(w http.ResponseWriter, req a2aRequest, caller a2aCaller) {
	// Notifications must not produce a JSON-RPC response body (spec §4).
	w.WriteHeader(http.StatusOK)

	requestID := req.Params.RequestID
	if len(requestID) == 0 {
		slog.Debug("a2a $/cancel_request without requestId; ignoring",
			logKeyAction, "a2a_cancel_notification")
		return
	}

	reqKey := callerReqKey(caller, requestID)

	s.mu.Lock()
	taskID, ok := s.requestToTask[reqKey]
	if !ok {
		s.mu.Unlock()
		slog.Debug("a2a $/cancel_request: no task for request id",
			"requestId", string(requestID),
			logKeyAction, "a2a_cancel_notification")
		return
	}
	task, ok := s.tasks[taskID]
	if !ok || task.terminal() {
		s.mu.Unlock()
		return
	}
	task.cancel()
	task.State = a2aStateCanceled
	s.mu.Unlock()

	slog.Info("a2a task canceled via $/cancel_request",
		logKeyTaskID, taskID,
		"requestId", string(requestID),
		logKeyAction, "a2a_task_cancel")
}

func (s *a2aServer) handleTaskList(w http.ResponseWriter, req a2aRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.tasks))
	for id := range s.tasks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*a2aTaskJSON, 0, len(s.tasks))
	for _, id := range ids {
		t := s.tasks[id]
		if req.Params.ContextID != "" && t.ContextID != req.Params.ContextID {
			continue
		}
		out = append(out, s.snapshot(t))
	}
	w.Header().Set(headerContentType, contentTypeJSON)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      req.ID,
		"result":  map[string]any{"tasks": out},
	})
}

// executeA2ATask runs the task to completion in the background, updating the
// task record as it goes.
func (s *a2aServer) executeA2ATask(taskCtx context.Context, task *a2aTask, timeout time.Duration) {
	runner := s.taskRunner
	if runner == nil {
		runner = s.runTaskViaAGUI
	}

	timeoutCtx, cancelTimeout := context.WithTimeout(taskCtx, timeout)
	defer cancelTimeout()

	finalText, err := runner(timeoutCtx, task, task.Caller)

	s.mu.Lock()
	// tasks/cancel may already have flipped the state; never resurrect a task.
	if task.State != a2aStateCanceled {
		switch {
		case err != nil && (timeoutCtx.Err() != nil || (errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, internalagui.ErrConnectTimeout))) && taskCtx.Err() == nil:
			// Deadline fired (mine, not shutdown, and not an outbound connect
			// timeout before the task deadline elapsed). Check both timeoutCtx
			// and DeadlineExceeded so wrapped deadline errors still classify
			// accurately.
			task.State = a2aStateFailed
			task.FinalText = fmt.Sprintf("task deadline exceeded (%s)", timeout)
		case err != nil && taskCtx.Err() != nil:
			task.State = a2aStateCanceled
			task.FinalText = "server shutting down"
		case err != nil:
			task.State = a2aStateFailed
			task.FinalText = fmt.Sprintf("prompt failed: %v", err)
		default:
			task.State = a2aStateCompleted
			task.FinalText = finalText
		}
	}
	s.mu.Unlock()

	slog.Info("a2a task finished",
		logKeyTaskID, task.ID,
		"state", task.State,
		logKeyCaller, task.Caller.describe(),
		logKeyAction, "a2a_task_finish")

	// Persist AFTER the critical section: persistTerminalTask takes s.mu
	// itself (persist the record whether canceled, failed, or completed —
	// and `working` rows were persisted at task creation so a crash
	// mid-flight sweeps to a truthful terminal state at next startup).
	s.persistTaskRecords()
}

// runTaskViaAGUI executes one A2A task against the configured AG-UI 1.0
// POST /run endpoint. Every A2A contextId maps deterministically to
// threadId = "a2a-<contextId>" so follow-up messages continue the same
// conversation on the adapter/host (A2A spec §3.4.3) without a2aServer
// managing any ACP subprocesses directly.
func (s *a2aServer) runTaskViaAGUI(ctx context.Context, task *a2aTask, caller a2aCaller) (string, error) {
	if strings.TrimSpace(s.cfg.AGUIEndpoint) == "" {
		return "", errors.New("a2a: AG-UI endpoint is not configured")
	}

	ctxLock := s.contextMutex(task.ContextID)
	ctxLock.Lock()
	defer ctxLock.Unlock()

	input := s.buildAGUIRunInput(task, caller)
	var textBuf strings.Builder
	var tail a2aProgressTail

	runner := s.aguiRunner
	if runner == nil {
		runner = internalagui.NewOutboundClient(nil)
	}

	outcome, err := runner.Run(ctx, s.cfg.AGUIEndpoint, s.cfg.AGUIToken, input, func(evt agui.RawEvent) error {
		if evt.Type != agui.EventTypeTextMessageContent && evt.Type != agui.EventTypeTextMessageChunk {
			return nil
		}
		delta := evt.StringField("delta")
		if delta == "" {
			return nil
		}
		textBuf.WriteString(delta)
		progress := tail.append(delta)
		s.mu.Lock()
		task.ProgressText = progress
		s.mu.Unlock()
		return nil
	})
	if err != nil {
		if ctx.Err() == nil {
			s.clearContextStarted(task.ContextID)
		}
		return "", err
	}
	if outcome != nil && outcome.Status == agui.RunStatusInterrupt {
		s.clearContextStarted(task.ContextID)
		return "", errors.New("a2a: agent requested interactive approval during headless task")
	}

	s.mu.Lock()
	s.startedContexts[task.ContextID] = true
	s.mu.Unlock()

	return textBuf.String(), nil
}

func (s *a2aServer) buildAGUIRunInput(task *a2aTask, caller a2aCaller) agui.RunAgentInput {
	s.mu.Lock()
	firstTurn := !s.startedContexts[task.ContextID]
	s.mu.Unlock()

	promptText := task.UserText
	if firstTurn {
		persona := s.cfg.ChatPersona
		if persona == "" {
			persona = s.cfg.AgentName
		}
		promptText = fmt.Sprintf(a2aPreamble, persona, caller.describe(), task.UserText)
	}

	return agui.RunAgentInput{
		ThreadID: "a2a-" + task.ContextID,
		RunID:    task.ID,
		Messages: []agui.Message{{
			ID:      task.ID,
			Role:    agui.RoleUser,
			Content: promptText,
		}},
		ForwardedProps: map[string]any{
			"headless": true,
		},
	}
}

func (s *a2aServer) clearContextStarted(contextID string) {
	s.mu.Lock()
	delete(s.startedContexts, contextID)
	s.mu.Unlock()
}

func (s *a2aServer) contextMutex(contextID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.contextLocks[contextID]
	if !ok {
		m = &sync.Mutex{}
		s.contextLocks[contextID] = m
	}
	return m
}

// a2aProgressTail maintains a bounded rolling rune tail (capped at
// a2aProgressMaxRunes) without O(n²) copies of accumulated turn text.
type a2aProgressTail struct {
	raw       string
	truncated bool
}

func (t *a2aProgressTail) append(delta string) string {
	combined := t.raw + delta
	runes := []rune(combined)
	const maxRaw = a2aProgressMaxRunes - 1
	if len(runes) > maxRaw {
		t.truncated = true
		t.raw = string(runes[len(runes)-maxRaw:])
	} else {
		t.raw = combined
	}
	if t.truncated {
		return "…" + t.raw
	}
	return t.raw
}

func (*a2aServer) writeResult(w http.ResponseWriter, id json.RawMessage, result *a2aTaskJSON) {
	w.Header().Set(headerContentType, contentTypeJSON)
	_ = json.NewEncoder(w).Encode(a2aResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func (*a2aServer) writeError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	w.Header().Set(headerContentType, contentTypeJSON)
	_ = json.NewEncoder(w).Encode(a2aResponse{JSONRPC: "2.0", ID: id, Error: &a2aError{Code: code, Message: message}})
}
