package bootstrap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectproto"
	"connectrpc.com/grpcreflect/v2"
	"connectrpc.com/vanguard/vanguardgrpc"

	"github.com/brendanjerwin/simple_wiki/index"
	historyindex "github.com/brendanjerwin/simple_wiki/index/history"
	internalagui "github.com/brendanjerwin/simple_wiki/internal/agui"
	"github.com/brendanjerwin/simple_wiki/internal/caldav"
	"github.com/brendanjerwin/simple_wiki/internal/connectors"
	"github.com/brendanjerwin/simple_wiki/internal/connectors/engine"
	"github.com/brendanjerwin/simple_wiki/internal/connectors/googletasks"
	tasksgateway "github.com/brendanjerwin/simple_wiki/internal/connectors/googletasks/gateway"
	grpcapi "github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	wikimcp "github.com/brendanjerwin/simple_wiki/internal/mcp"
	"github.com/brendanjerwin/simple_wiki/internal/observability"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/pkg/jobs"
	"github.com/brendanjerwin/simple_wiki/pkg/ulid"
	"github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/server/checklistmutator"
	"github.com/brendanjerwin/simple_wiki/server/mapmutator"
	"github.com/brendanjerwin/simple_wiki/server/pagestore"
	"github.com/brendanjerwin/simple_wiki/server/surveymutator"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/gin-gonic/gin"
	"github.com/jcelliott/lumber"
)

// cleartextHTTP2Protocols returns the set of protocols that allow a server
// to accept both HTTP/1.x and unencrypted HTTP/2 (h2c) on the same listener.
// Replaces the deprecated golang.org/x/net/http2/h2c.NewHandler wrap; the
// stdlib server now handles cleartext HTTP/2 negotiation natively when
// http.Server.Protocols includes UnencryptedHTTP2.
func cleartextHTTP2Protocols() *http.Protocols {
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	return p
}

// newCleartextHTTP2Server constructs an *http.Server pre-wired for the
// HTTP/1 + cleartext HTTP/2 (h2c) shape used by every non-TLS listener in
// the bootstrap. Centralizing the literal keeps the migration off the
// deprecated h2c.NewHandler wrap consistent across call sites and gives
// the wiring a single unit-tested seam. Callers that need additional
// *http.Server fields (e.g. Addr on the FullTLS redirect server) set them
// on the returned value.
func newCleartextHTTP2Server(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:   handler,
		Protocols: cleartextHTTP2Protocols(),
	}
}

const (
	networkTCP = "tcp"

	// metricsFlushCronExpression schedules wiki metrics persistence.
	// Format: second minute hour day-of-month month day-of-week
	// This runs every minute to avoid crowding the page history and indexing queue.
	metricsFlushCronExpression = "0 * * * * *"

	errCreateHandlerFmt  = "failed to create handler: %w"
	errCreateListenerFmt = "failed to create HTTP listener: %w"

	// googleTasksRefreshTokenFrontmatterKey is the frontmatter key used
	// to probe whether a profile has Google Tasks connected. Extracted
	// to avoid the "string literal appears N times" linter finding.
	googleTasksRefreshTokenFrontmatterKey = "wiki.connectors.google_tasks.refresh_token"
)

// ServerResult holds the created server and listener.
type ServerResult struct {
	MainServer     *http.Server
	MainListener   net.Listener
	RedirectServer *http.Server // Optional: HTTP->HTTPS redirect server (ModeFullTLS only)
	Cleanup        func()       // Cleanup function to call on shutdown (e.g., persist final metrics)
}

type PlainHTTPOptions struct {
	TrustTestIdentityHeaders bool
}

// TailscaleHTTPConfig holds the shared configuration for Tailscale-aware HTTP
// setup functions (SetupTailscaleServe and SetupFullTLS).
type TailscaleHTTPConfig struct {
	HTTPAddr  string
	TSDNSName string
	// ForceRedirectToHTTPS redirects tailnet clients from HTTP to HTTPS.
	// Used by SetupTailscaleServe; ignored by SetupFullTLS.
	ForceRedirectToHTTPS bool
	// TLSPort is the HTTPS port for the TLS listener.
	// Used by SetupFullTLS; ignored by SetupTailscaleServe.
	TLSPort   int
	Site      *server.Site
	Logger    *lumber.ConsoleLogger
	Commit    string
	BuildTime time.Time
	AgentTags []string
}

type identityMetadataOptions struct {
	TrustMetadata bool
}

// DetermineServerMode determines the appropriate server mode based on Tailscale status.
//
//revive:disable-next-line:flag-parameter useTailscaleServe is a CLI configuration flag
func DetermineServerMode(tsStatus *tailscale.Status, useTailscaleServe bool) ServerMode {
	if tsStatus == nil || !tsStatus.Available || tsStatus.DNSName == "" {
		return ModePlainHTTP
	}
	if useTailscaleServe {
		return ModeTailscaleServe
	}
	return ModeFullTLS
}

// composeCleanup combines two cleanup functions into one. Either may be nil.
func composeCleanup(first, second func()) func() {
	return func() {
		if first != nil {
			first()
		}
		if second != nil {
			second()
		}
	}
}

// drainScheduledTurns returns a cleanup function that drains all in-flight
// scheduled turns before the process exits. Each pending AgentTurnJob receives
// an ERROR outcome so it can write a terminal status to the schedule's
// frontmatter. Without this, a binary-swap restart loses the pending-turn
// records and the next cron tick stamps SCHEDULE_STATUS_ERROR with no log trace.
//
// Must run BEFORE stopSiteCron so the cron job workers are still alive to
// process the terminal outcomes delivered to the completion channels.
func drainScheduledTurns(site *server.Site) func() {
	return func() {
		if site == nil || site.ScheduledTurnDispatcher == nil {
			return
		}
		n := site.ScheduledTurnDispatcher.DrainPending("process shutdown")
		if n > 0 {
			site.Logger.Info("Drained %d in-flight scheduled turn(s) on shutdown", n)
		}
	}
}

// stopSiteCron returns a cleanup function that stops the site's cron scheduler
// (waiting for in-flight jobs) so scheduled-agent turns terminate cleanly on
// shutdown. Returns a no-op when the scheduler is nil (defensive — can happen
// in unusual test setups).
func stopSiteCron(site *server.Site) func() {
	return func() {
		if site == nil || site.CronScheduler == nil {
			return
		}
		site.CronScheduler.Stop()
	}
}

// SetupPlainHTTP creates a plain HTTP server without Tailscale integration.
func SetupPlainHTTP(
	httpAddr string,
	site *server.Site,
	logger *lumber.ConsoleLogger,
	commit string,
	buildTime time.Time,
	options PlainHTTPOptions,
) (*ServerResult, error) {
	logger.Info("Tailscale not available. Running as plain HTTP on %s", httpAddr)
	logger.Info("For secure access with user identity, install Tailscale: https://tailscale.com/download")
	if options.TrustTestIdentityHeaders {
		logger.Warn("Trusting Tailscale identity headers in plain HTTP mode. This should only be used for tests.")
	}

	handler, metricsCleanup, err := createMultiplexedHandler(
		site, logger, commit, buildTime, ModePlainHTTP, nil,
		identityMetadataOptions{TrustMetadata: options.TrustTestIdentityHeaders},
	)
	if err != nil {
		return nil, fmt.Errorf(errCreateHandlerFmt, err)
	}

	httpListener, err := net.Listen(networkTCP, httpAddr)
	if err != nil {
		return nil, fmt.Errorf(errCreateListenerFmt, err)
	}

	return &ServerResult{
		MainServer:   newCleartextHTTP2Server(handler),
		MainListener: httpListener,
		Cleanup:      composeCleanup(metricsCleanup, composeCleanup(drainScheduledTurns(site), stopSiteCron(site))),
	}, nil
}

// SetupTailscaleServe creates an HTTP server with Tailscale identity support.
// Used when Tailscale Serve handles TLS termination externally.
func SetupTailscaleServe(cfg TailscaleHTTPConfig) (*ServerResult, error) {
	cfg.Logger.Info("Tailscale detected: %s", cfg.TSDNSName)
	cfg.Logger.Info("Tailscale Serve mode. Running HTTP on %s with identity support", cfg.HTTPAddr)

	identityResolver := tailscale.NewIdentityResolver(cfg.AgentTags)
	handler, metricsCleanup, err := createMultiplexedHandler(
		cfg.Site, cfg.Logger, cfg.Commit, cfg.BuildTime, ModeTailscaleServe, identityResolver, identityMetadataOptions{},
	)
	if err != nil {
		return nil, fmt.Errorf(errCreateHandlerFmt, err)
	}

	httpListener, err := net.Listen(networkTCP, cfg.HTTPAddr)
	if err != nil {
		return nil, fmt.Errorf(errCreateListenerFmt, err)
	}

	finalHandler := handler
	if cfg.ForceRedirectToHTTPS {
		cfg.Logger.Info("Tailnet clients will be redirected to HTTPS")
		redirector, err := tailscale.NewTailnetRedirector(cfg.TSDNSName, tailscale.DefaultHTTPSPort, identityResolver, finalHandler, true, cfg.Logger)
		if err != nil {
			return nil, fmt.Errorf("failed to create tailnet redirector: %w", err)
		}
		finalHandler = redirector
	}

	return &ServerResult{
		MainServer:   newCleartextHTTP2Server(finalHandler),
		MainListener: httpListener,
		Cleanup:      composeCleanup(metricsCleanup, composeCleanup(drainScheduledTurns(cfg.Site), stopSiteCron(cfg.Site))),
	}, nil
}

// SetupFullTLS creates both HTTPS and HTTP servers using Tailscale certificates.
// The HTTP server redirects tailnet clients to HTTPS.
func SetupFullTLS(cfg TailscaleHTTPConfig) (*ServerResult, error) {
	cfg.Logger.Info("Tailscale detected: %s", cfg.TSDNSName)

	identityResolver := tailscale.NewIdentityResolver(cfg.AgentTags)
	handler, metricsCleanup, err := createMultiplexedHandler(
		cfg.Site, cfg.Logger, cfg.Commit, cfg.BuildTime, ModeFullTLS, identityResolver, identityMetadataOptions{},
	)
	if err != nil {
		return nil, fmt.Errorf(errCreateHandlerFmt, err)
	}

	tlsListener, httpListener, redirectServer, err := startFullTLSListeners(cfg, handler, identityResolver)
	if err != nil {
		composeCleanup(metricsCleanup, nil)()
		return nil, err
	}

	result := &ServerResult{
		MainServer: &http.Server{
			Handler: handler,
		},
		MainListener:   tlsListener,
		Cleanup:        composeCleanup(metricsCleanup, composeCleanup(drainScheduledTurns(cfg.Site), stopSiteCron(cfg.Site))),
		RedirectServer: redirectServer,
	}
	// Start redirect server in background
	go func() {
		if err := result.RedirectServer.Serve(httpListener); err != nil && err != http.ErrServerClosed {
			cfg.Logger.Error("HTTP redirect server error: %v", err)
		}
	}()

	return result, nil
}

// startFullTLSListeners binds the TLS listener and the HTTP listener and builds
// the redirect server. The TLS listener is closed on every error return, so a
// failed setup never leaks a port; on success the caller owns both listeners.
func startFullTLSListeners(
	cfg TailscaleHTTPConfig,
	handler http.Handler,
	identityResolver tailscale.IdentityResolver,
) (tlsListener net.Listener, httpListener net.Listener, redirectServer *http.Server, err error) {
	// Parse host from cfg.HTTPAddr
	host := ""
	if idx := strings.LastIndex(cfg.HTTPAddr, ":"); idx != -1 {
		host = cfg.HTTPAddr[:idx]
	}

	tlsConfig := tailscale.NewTLSProvider().GetTLSConfig()
	httpsAddr := fmt.Sprintf("%s:%d", host, cfg.TLSPort)

	// Keep a local handle for the cleanup defer: the named results are zeroed
	// by any explicit `return nil, ...`, and deferred functions run AFTER those
	// assignments — closing through the named result would deref nil on every
	// error path.
	boundTLS, listenErr := tls.Listen(networkTCP, httpsAddr, tlsConfig)
	if listenErr != nil {
		return nil, nil, nil, fmt.Errorf("failed to create TLS listener: %w", listenErr)
	}
	tlsListener = boundTLS
	handedOff := false
	defer func() {
		if handedOff {
			return
		}
		if closeErr := boundTLS.Close(); closeErr != nil {
			cfg.Logger.Error("failed to close TLS listener: %v", closeErr)
		}
	}()

	// A TLSPort of 0 asks the OS for a free port; the redirector needs the real one.
	tlsPort := cfg.TLSPort
	if tcpAddr, ok := tlsListener.Addr().(*net.TCPAddr); ok {
		tlsPort = tcpAddr.Port
	}

	cfg.Logger.Info("HTTPS server listening on %s", tlsListener.Addr())

	// Create HTTP redirect server. The fallback handler is the bare app
	// handler; the redirect server itself enables cleartext HTTP/2 via
	// http.Server.Protocols below so non-tailnet HTTP callers that speak
	// h2c still get HTTP/2 service (replaces the deprecated h2c.NewHandler
	// wrap).
	redirector, err := tailscale.NewTailnetRedirector(cfg.TSDNSName, tlsPort, identityResolver, handler, false, cfg.Logger)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to create tailnet redirector: %w", err)
	}
	httpListener, err = net.Listen(networkTCP, cfg.HTTPAddr)
	if err != nil {
		return nil, nil, nil, fmt.Errorf(errCreateListenerFmt, err)
	}

	cfg.Logger.Info("HTTP server listening on %s (redirects tailnet, serves others)", cfg.HTTPAddr)

	redirectServer = newCleartextHTTP2Server(redirector)
	redirectServer.Addr = cfg.HTTPAddr
	handedOff = true

	return tlsListener, httpListener, redirectServer, nil
}

// createHTTPObservabilityMiddleware creates HTTP observability middleware.
func createHTTPObservabilityMiddleware(counters observability.RequestCounter, logger *lumber.ConsoleLogger) gin.HandlerFunc {
	httpMetrics, err := observability.NewHTTPMetrics()
	if err != nil {
		logger.Warn("Failed to create HTTP metrics, continuing without: %v", err)
	}
	httpInstrumentation := observability.NewHTTPInstrumentation(httpMetrics, counters)
	return httpInstrumentation.GinMiddleware()
}

// buildConnectInterceptors creates the Connect v2 server interceptor chain for
// observability, Tailscale identity, and request logging.
func buildConnectInterceptors(
	identityResolver tailscale.IdentityResolver,
	identityOptions identityMetadataOptions,
	loggingInterceptor connect.ServerInterceptor,
	counters observability.RequestCounter,
	logger *lumber.ConsoleLogger,
) ([]connect.ServerInterceptor, error) {
	var interceptors []connect.ServerInterceptor

	grpcMetrics, err := observability.NewGRPCMetrics()
	if err != nil {
		logger.Warn("Failed to create gRPC metrics, continuing without: %v", err)
	}
	grpcInstrumentation := observability.NewGRPCInstrumentation(grpcMetrics, counters)
	interceptors = append(interceptors, grpcInstrumentation.ConnectServerInterceptor())

	if identityResolver != nil || identityOptions.TrustMetadata {
		identityInterceptor, err := tailscale.ConnectIdentityInterceptor(identityResolver, logger)
		if err != nil {
			return nil, fmt.Errorf("failed to create identity interceptor: %w", err)
		}
		interceptors = append(interceptors, identityInterceptor)
	}
	interceptors = append(interceptors, loggingInterceptor)

	return interceptors, nil
}

func createMultiplexedHandler(
	site *server.Site,
	logger *lumber.ConsoleLogger,
	commit string,
	buildTime time.Time,
	mode ServerMode,
	identityResolver tailscale.IdentityResolver,
	identityOptions identityMetadataOptions,
) (http.Handler, func(), error) {
	// Create counters first so middleware can use them
	counters, metricsCleanup := setupWikiMetrics(site, logger)

	// Build middleware list to pass to GinRouter (added before routes)
	var middleware []gin.HandlerFunc
	middleware = append(middleware, createHTTPObservabilityMiddleware(counters, logger))

	if identityResolver != nil {
		// RequestCounter implements tailscale.MetricsRecorder since both now use observability types
		identityMW, err := tailscale.IdentityMiddlewareWithMetrics(identityResolver, logger, counters)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create identity middleware: %w", err)
		}
		middleware = append(middleware, identityMW)
	}

	// Create router with middleware already attached (before routes)
	ginRouter := site.GinRouter(middleware...)

	// Create chat buffer manager shared by gRPC ChatService and the AG-UI HTTP+SSE endpoint.
	chatBufferMgr := chatbuffer.NewManager()

	connectServer, grpcAPIServer, semanticCleanup, err := setupConnectServer(
		site, chatBufferMgr, commit, buildTime, identityResolver, identityOptions, counters, logger,
	)
	if err != nil {
		return nil, nil, err
	}
	cleanup := composeCleanup(metricsCleanup, semanticCleanup)

	rpcHandler := BuildConnectHandler(connectServer, ginRouter, buildConnectMountOptions(site.MaxUploadSize)...)

	aguiHandler, roomHub, err := buildAGUIHandler(site, chatBufferMgr, grpcAPIServer)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	grpcAPIServer.WithChatAgentChangeNotifier(compositeAgentChangeNotifier{
		notifiers: []grpcapi.ChatAgentChangeNotifier{chatBufferMgr, roomHub},
	})

	// Only Tailscale Serve proxies /mcp over loopback while preserving the
	// original Host header; mcp-go's DNS-rebinding guard would 403 every
	// such request (#1199). Plain HTTP and full TLS serve directly, so the
	// guard stays enabled there where it still has value.
	mcpHandler, serviceDescriptions, err := wikimcp.NewStreamableHTTPHandler(grpcAPIServer, commit, wikimcp.Options{
		BehindLoopbackProxy: mode == ModeTailscaleServe,
	})
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("failed to create MCP handler: %w", err)
	}

	// Wrap the MCP and AG-UI handlers with Tailscale identity middleware so that
	// callers receive the same identity context as Gin routes and gRPC requests.
	if identityResolver != nil || identityOptions.TrustMetadata {
		mcpHandler, aguiHandler, err = wrapHTTPHandlersWithIdentity(identityResolver, logger, counters, mcpHandler, aguiHandler)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
	}

	outerMux := http.NewServeMux()
	// NOTE: The /mcp and /api/agui/* endpoints inherit the same Tailscale
	// identity middleware posture as Gin and gRPC handlers.
	outerMux.Handle("/mcp", mcpHandler)
	outerMux.Handle("/mcp/catalog", wikimcp.NewServiceCatalogHandler(serviceDescriptions))
	outerMux.Handle("/api/agui/", aguiHandler)
	outerMux.Handle("/", rpcHandler)

	return outerMux, cleanup, nil
}

type pageAgentBinderAdapter struct {
	store *server.AgentPageBindingStore
}

func (a pageAgentBinderAdapter) BoundAgentID(page string) string {
	if a.store == nil {
		return ""
	}
	binding, err := a.store.GetBinding(page)
	if err != nil || binding == nil {
		return ""
	}
	return binding.AgentID
}

type compositeAgentChangeNotifier struct {
	notifiers []grpcapi.ChatAgentChangeNotifier
}

func (c compositeAgentChangeNotifier) NotifyAgentChanged(page, agentID, agentDisplayName, switchedBy string) {
	for _, n := range c.notifiers {
		if n != nil {
			n.NotifyAgentChanged(page, agentID, agentDisplayName, switchedBy)
		}
	}
}

func buildAGUIHandler(
	site *server.Site,
	chatBufferMgr *chatbuffer.Manager,
	grpcAPIServer *grpcapi.Server,
) (http.Handler, *internalagui.RoomHub, error) {
	var chatCtxReader internalagui.ChatContextReader
	if site.AgentChatContextStore != nil {
		chatCtxReader = site.AgentChatContextStore
	}
	legacyEndpoint, err := internalagui.NewAgentRunEndpoint(chatBufferMgr, chatBufferMgr, chatCtxReader)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create legacy AG-UI endpoint: %w", err)
	}

	var binder internalagui.PageAgentBinder
	if site.AgentPageBindingStore != nil {
		binder = pageAgentBinderAdapter{store: site.AgentPageBindingStore}
	}
	var attachments internalagui.AttachmentGetter
	if site.ChatAttachmentStore != nil {
		attachments = site.ChatAttachmentStore
	}
	harness := internalagui.NewTurnHarness(grpcAPIServer, chatCtxReader, attachments)
	roomHub := internalagui.NewRoomHub(site.AgentRegistry, binder, internalagui.NewOutboundClient(nil), harness)
	roomEndpoints, err := internalagui.NewRoomEndpoints(roomHub, legacyEndpoint)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create AG-UI room endpoints: %w", err)
	}
	return roomEndpoints, roomHub, nil
}

func wrapHTTPHandlersWithIdentity(
	identityResolver tailscale.IdentityResolver,
	logger *lumber.ConsoleLogger,
	counters observability.RequestCounter,
	mcpHandler http.Handler,
	aguiHandler http.Handler,
) (wrappedMCP http.Handler, wrappedAGUI http.Handler, err error) {
	wrappedMCP, err = tailscale.IdentityHTTPMiddlewareWithMetrics(identityResolver, logger, counters, mcpHandler)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create MCP identity middleware: %w", err)
	}
	wrappedAGUI, err = tailscale.IdentityHTTPMiddlewareWithMetrics(identityResolver, logger, counters, aguiHandler)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create AG-UI identity middleware: %w", err)
	}
	return wrappedMCP, wrappedAGUI, nil
}

// setupWikiMetrics creates and configures the wiki metrics recorder.
// Returns a non-nil RequestCounter and a cleanup function for shutdown.
// The cleanup function should be called during application shutdown to persist final metrics.
// Returns empty composite with no-op cleanup if recorder creation fails.
func setupWikiMetrics(site *server.Site, logger *lumber.ConsoleLogger) (observability.RequestCounter, func()) {
	wikiRecorder, err := observability.NewWikiMetricsRecorder(
		site, site, site.GetJobQueueCoordinator(), logger,
	)
	if err != nil {
		logger.Warn("Failed to create wiki metrics recorder, metrics disabled: %v", err)
		return observability.NewCompositeRequestCounter(), func() {
			// intentionally empty — no metrics to clean up when recorder creation fails
		}
	}

	counters := observability.NewCompositeRequestCounter(wikiRecorder)

	// Schedule periodic persistence
	_, schedErr := site.CronScheduler.Schedule(metricsFlushCronExpression, &metricsPersistJob{recorder: wikiRecorder})
	if schedErr != nil {
		logger.Warn("Failed to schedule metrics persistence: %v", schedErr)
	} else {
		logger.Info("Scheduled wiki metrics persistence every 60 seconds")
	}

	// Return cleanup function that persists final metrics
	cleanup := func() {
		if shutdownErr := wikiRecorder.Shutdown(); shutdownErr != nil {
			logger.Warn("Error persisting final metrics: %v", shutdownErr)
		}
	}

	return counters, cleanup
}

// BuildConnectHandler creates an http.Handler that multiplexes Connect, gRPC,
// gRPC-Web, gRPC server reflection, and regular HTTP traffic on a single mux.
// Reflection is registered directly on connectServer via grpcreflect/v2 so all
// registered procedures are reflected automatically. Non-RPC paths fall through
// to the Gin router with RFC 9110 section 9.3.2 HEAD-to-GET normalization.
func BuildConnectHandler(connectServer *connect.Server, ginRouter http.Handler, opts ...connecthttp.Option) http.Handler {
	grpcreflect.Register(connectServer)

	mountOpts := []connecthttp.Option{
		connecthttp.WithCodecs(connectproto.NewBinaryCodec(), newStrictJSONCodec()),
	}
	mountOpts = append(mountOpts, opts...)

	mux := http.NewServeMux()
	connecthttp.Mount(mux, connectServer, mountOpts...)

	// Non-RPC paths fall through to Gin. Gin matches routes per HTTP method and
	// never synthesizes HEAD from GET, so a HEAD probe of a GET-only route (the
	// "/" redirect, for instance) would 404 even though GET is served there.
	// RFC 9110 section 9.3.2 requires HEAD wherever GET is supported, returning
	// the same header fields with no content, so the method is normalized to
	// GET before routing; the HTTP server discards the body of the original
	// HEAD response, which leaves GET and HEAD responses indistinguishable but
	// for the content.
	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ginRouter.ServeHTTP(w, asGetRequest(r))
	})
	mux.Handle("/", fallback)

	return mux
}

// asGetRequest returns r unchanged unless it is a HEAD request, in which case
// it returns a shallow clone whose method is GET. RFC 9110 section 9.3.2
// defines HEAD as identical to GET except that no content is returned, so
// running the GET handler is the exact behavior — including handlers that
// branch on the method.
func asGetRequest(r *http.Request) *http.Request {
	if r.Method != http.MethodHead {
		return r
	}
	getRequest := r.Clone(r.Context())
	getRequest.Method = http.MethodGet
	return getRequest
}

// newStrictJSONCodec returns a Connect v2 protobuf JSON codec that rejects
// unknown JSON fields (DiscardUnknown: false) and emits default-valued fields
// (EmitUnpopulated: true). Rejecting unknown fields prevents callers from
// silently getting 200 OK when sending misnamed fields like "item_uid";
// connecthttp maps UnmarshalRead errors to INVALID_ARGUMENT (HTTP 400).
func newStrictJSONCodec() *connectproto.JSONCodec {
	codec := connectproto.NewJSONCodec()
	codec.MarshalOptions.EmitUnpopulated = true
	codec.UnmarshalOptions.DiscardUnknown = false
	return codec
}

// keepOutboundSyncQueueDepth bounds the per-worker queue for Keep
// outbound sync jobs. 256 is generous for household-scale workloads
// (a handful of bindings each ticking every 30s); we'd only hit it
// during sustained Keep unreachability and the metric would surface
// the backlog before it became a problem.
const keepOutboundSyncQueueDepth = 256

// googleTasksOutboundSyncQueueDepth bounds the per-worker queue for
// Google Tasks outbound sync jobs. Same rationale as Keep; Tasks's
// per-user write quota is well above what household-scale workloads
// produce.
const googleTasksOutboundSyncQueueDepth = 256

// googleTasksHTTPTimeoutSeconds is the timeout the Tasks HTTP client
// uses for both refresh-grant and Tasks REST v1 calls. 30s is generous
// enough for a slow consumer broadband round trip without letting a
// stuck connection wedge a sync worker forever.
const googleTasksHTTPTimeoutSeconds = 30

// historyReaderAdapter adapts the pagestore HistoryReader to the gRPC
// PageHistoryReader interface, converting the metadata shape without
// introducing a dependency from the storage layer to the API layer.
type historyReaderAdapter struct {
	reader pagestore.HistoryReader
}

func (a *historyReaderAdapter) ListVersions(identifier wikipage.PageIdentifier) ([]grpcapi.PageVersionMetadata, error) {
	versions, err := a.reader.ListVersions(identifier)
	if err != nil {
		return nil, err
	}
	result := make([]grpcapi.PageVersionMetadata, len(versions))
	for i, v := range versions {
		result[i] = grpcapi.PageVersionMetadata{
			VersionID: v.VersionID,
			CreatedAt: v.CreatedAt,
			Author:    v.Author,
			IsAgent:   v.IsAgent,
			Source:    v.Source,
			SHA256:    v.SHA256,
			ByteSize:  v.ByteSize,
		}
	}
	return result, nil
}

func (a *historyReaderAdapter) ReadVersion(identifier wikipage.PageIdentifier, versionID string) (string, error) {
	return a.reader.ReadVersion(identifier, versionID)
}

func (a *historyReaderAdapter) RestoreVersion(identifier wikipage.PageIdentifier, versionID string, identity wikipage.Identity) error {
	return a.reader.RestoreVersion(identifier, versionID, identity)
}

func (a *historyReaderAdapter) DiffVersions(identifier wikipage.PageIdentifier, oldID, newID string) (string, error) {
	return a.reader.DiffVersions(identifier, oldID, newID)
}

// historyIndexReaderAdapter bridges pagestore.HistoryReader to the
// historyindex.HistoryReader interface, converting VersionMetadata types.
type historyIndexReaderAdapter struct {
	reader pagestore.HistoryReader
}

func (a *historyIndexReaderAdapter) ListVersions(identifier wikipage.PageIdentifier) ([]historyindex.PageVersionMetadata, error) {
	versions, err := a.reader.ListVersions(identifier)
	if err != nil {
		return nil, err
	}
	result := make([]historyindex.PageVersionMetadata, len(versions))
	for i, v := range versions {
		result[i] = historyindex.PageVersionMetadata{
			VersionID:      v.VersionID,
			PageIdentifier: v.PageIdentifier,
			CreatedAt:      v.CreatedAt,
			Author:         v.Author,
			IsAgent:        v.IsAgent,
			Source:         v.Source,
			SHA256:         v.SHA256,
			ByteSize:       v.ByteSize,
		}
	}
	return result, nil
}

func (a *historyIndexReaderAdapter) ReadVersion(identifier wikipage.PageIdentifier, versionID string) (string, error) {
	return a.reader.ReadVersion(identifier, versionID)
}

// historySearcherAdapter adapts the index/history.Index to the gRPC
// HistorySearcher interface, converting types without introducing a
// dependency from the index layer to the API layer.
type historySearcherAdapter struct {
	index *historyindex.Index
}

func (a *historySearcherAdapter) SearchPageHistory(identifier wikipage.PageIdentifier, query string) ([]grpcapi.HistorySearchResult, error) {
	results, err := a.index.SearchPageHistory(identifier, query)
	if err != nil {
		return nil, err
	}
	adapted := make([]grpcapi.HistorySearchResult, len(results))
	for i, r := range results {
		adapted[i] = grpcapi.HistorySearchResult{
			Page: r.Page,
			Version: grpcapi.PageVersionMetadata{
				VersionID: r.Version.VersionID,
				CreatedAt: r.Version.CreatedAt,
				Author:    r.Version.Author,
				IsAgent:   r.Version.IsAgent,
				Source:    r.Version.Source,
				SHA256:    r.Version.SHA256,
				ByteSize:  r.Version.ByteSize,
			},
			Snippet: r.Snippet,
		}
	}
	return adapted, nil
}

func (a *historySearcherAdapter) SearchHistory(filter grpcapi.HistorySearchFilter) ([]grpcapi.HistorySearchResult, error) {
	results, err := a.index.SearchHistory(historyindex.HistorySearchFilter{
		Query:        filter.Query,
		PageFilter:   filter.PageFilter,
		AuthorFilter: filter.AuthorFilter,
		From:         filter.From,
		To:           filter.To,
	})
	if err != nil {
		return nil, err
	}
	adapted := make([]grpcapi.HistorySearchResult, len(results))
	for i, r := range results {
		adapted[i] = grpcapi.HistorySearchResult{
			Page: r.Page,
			Version: grpcapi.PageVersionMetadata{
				VersionID: r.Version.VersionID,
				CreatedAt: r.Version.CreatedAt,
				Author:    r.Version.Author,
				IsAgent:   r.Version.IsAgent,
				Source:    r.Version.Source,
				SHA256:    r.Version.SHA256,
				ByteSize:  r.Version.ByteSize,
			},
			Snippet: r.Snippet,
		}
	}
	return adapted, nil
}

// setupConnectServer creates and configures the Connect v2 server with
// interceptors and registers all API services via vanguardgrpc. It returns both
// the Connect server and the underlying API server for direct in-process calls.
//
//revive:disable-next-line:function-length
func setupConnectServer(
	site *server.Site,
	chatBufferMgr *chatbuffer.Manager,
	commit string,
	buildTime time.Time,
	identityResolver tailscale.IdentityResolver,
	identityOptions identityMetadataOptions,
	counters observability.RequestCounter,
	logger *lumber.ConsoleLogger,
) (*connect.Server, *grpcapi.Server, func(), error) {
	grpcAPIServer, err := grpcapi.NewServer(
		grpcapi.BuildInfo{Commit: commit, BuildTime: buildTime},
		site, site.BleveIndexQueryer, site.FrontmatterIndexQueryer,
		logger, chatBufferMgr, site,
	)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to create gRPC server: %w", err)
	}
	grpcAPIServer = grpcAPIServer.
		WithHistoryReader(&historyReaderAdapter{reader: site.HistoryReader()}).
		WithPageRestoredIndexer(func(id wikipage.PageIdentifier) {
			if site.IndexCoordinator != nil {
				if indexErr := site.IndexCoordinator.EnqueueIndexJob(id, index.Add); indexErr != nil {
					logger.Warn("Failed to enqueue re-index after RestorePageVersion for %q: %v", id, indexErr)
				}
			}
		})
	historyIndex, err := historyindex.NewIndex(&historyIndexReaderAdapter{reader: site.HistoryReader()})
	if err != nil {
		logger.Warn("Failed to create history search index: %v", err)
	} else {
		grpcAPIServer = grpcAPIServer.WithHistorySearcher(&historySearcherAdapter{index: historyIndex})
	}
	checklistMutator := checklistmutator.New(site, checklistmutator.SystemClock{}, ulid.NewSystemGenerator())
	mapMutator := mapmutator.New(site, mapmutator.SystemClock{}, ulid.NewSystemGenerator())
	surveyMutator := surveymutator.New(site, surveymutator.SystemClock{})

	// Cross-connector LeaseTable — the in-memory derived view of which
	// (page, list_name) is currently subscribed and by which connector.
	// Per ADR-0011 this is shared across ALL connectors (Keep, Tasks,
	// future iCloud) so the at-most-one-Subscription invariant holds
	// globally. SignalReady is deferred until after the boot-rebuild
	// fan-out scan below.
	leaseTable := connectors.NewLeaseTable()

	// Unified per-30s connector tick. The SyncScheduler walks every
	// registered connector's BindingLister on each fire and
	// enqueues a per-subscription sync job through that connector's
	// per-kind queue. Per-connector pause/rate-limit "skip-this-tick"
	// logic stays inside each Connector's Sync impl — the scheduler
	// doesn't second-guess.
	syncScheduler, err := connectors.NewSyncScheduler(site.GetJobQueueCoordinator(), logger)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create connector sync scheduler: %w", err)
	}

	// Google Keep engine path. Same shape as the Tasks engine path:
	// credential store + adapter + binding store + engine + debouncer
	// + scheduler registration. The legacy Keep connector orchestrator
	// has been deleted (Phase 5-B); only the engine path remains.
	keepWiring, err := setupGoogleKeep(site, syncScheduler, checklistMutator, leaseTable, logger)
	if err != nil {
		return nil, nil, nil, err
	}

	// Google Tasks engine path — env-var-conditional. The OAuth client id +
	// secret + redirect URI live in env so the secret never lands in
	// the data dir. If any are unset the engine stays unwired and
	// every Tasks-kind ConnectorService RPC returns FailedPrecondition
	// with a "set up Google Tasks on profile" message.
	tasksWiring, err := setupGoogleTasks(site, syncScheduler, checklistMutator, leaseTable, logger)
	if err != nil {
		return nil, nil, nil, err
	}

	// LeaseTable boot-rebuild: walk every profile that has a Keep or
	// Tasks connector configured, replay each persisted Binding onto
	// the LeaseTable, then signal ready. Per ADR-0011 the LeaseTable
	// is a derived view of the Binding records on profile pages; the
	// boot rebuild reconstitutes it after a process restart so cross-
	// connector existence checks see a consistent picture before any
	// RPC unblocks.
	if err := rebuildLeaseTable(leaseTable, site, keepWiring, tasksWiring, logger); err != nil {
		return nil, nil, nil, fmt.Errorf("rebuild lease table: %w", err)
	}
	leaseTable.SignalReady()

	if _, err := site.CronScheduler.Schedule("@every 30s", syncScheduler); err != nil {
		return nil, nil, nil, fmt.Errorf("schedule connector sync tick: %w", err)
	}

	// Wire the CalDAV server into the Site so its caldavGateway
	// middleware can dispatch CalDAV-shaped traffic. baseURL is left
	// empty here — defaultBackend uses it only to render the URL
	// property in VTODOs, and we'd rather honor X-Forwarded-Host
	// per-request than bake a fixed value at startup. Refining the
	// codec to derive baseURL from the request is a Phase 4 follow-up.
	caldavBackend := caldav.NewBackend(checklistMutator, "", time.Now)
	caldavServer := &caldav.Server{Backend: caldavBackend}
	site.SetCalDAVServer(caldavServer)

	// The AgentRegistry holds direct AG-UI endpoints from server config
	// (SetDirectAGUIAgents) alongside legacy pool registrations during cutover.
	site.AgentRegistry = server.NewAgentRegistry()
	if configuredAgents := server.LoadConfiguredAGUIAgents(site.AgentConfigPath); len(configuredAgents) > 0 {
		site.AgentRegistry.SetConfiguredAgents(configuredAgents)
	}
	if directEndpoints := server.LoadConfiguredAGUIEndpoints(site.AgentConfigPath); len(directEndpoints) > 0 {
		site.AgentRegistry.SetDirectAGUIAgents(directEndpoints, os.Getenv)
	}

	grpcAPIServer = grpcAPIServer.
		WithJobQueueCoordinator(site.GetJobQueueCoordinator()).
		WithMarkdownRenderer(site.MarkdownRenderer).
		WithTemplateExecutor(server.TemplateExecutor{}).
		WithFileStorer(site.FileStorer).
		WithScheduledTurnDispatcher(site.ScheduledTurnDispatcher).
		WithAgentScheduleStore(site.AgentScheduleStore).
		WithAgentTurnMaxTimeout(site.AgentTurnMaxTimeout).
		WithAgentChatContextStore(site.AgentChatContextStore).
		WithAgentInventory(site.AgentRegistry).
		WithAgentPageBindingStore(site.AgentPageBindingStore).
		WithChatAgentChangeNotifier(chatBufferMgr).
		WithChecklistMutator(checklistMutator).
		WithMapMutator(mapMutator).
		WithSurveyMutator(surveyMutator).
		WithChatAttachmentStore(site.ChatAttachmentStore).
		WithPageChangeSubscriber(site)

	if keepWiring != nil {
		grpcAPIServer = grpcAPIServer.
			WithGoogleKeep(
				keepWiring.engine,
				keepWiring.adapter,
				keepWiring.bindingStore,
				keepWiring.credentialStore,
			).
			WithKeepAuthVerifier(keepWiring.authVerifier)
	}

	if tasksWiring != nil {
		grpcAPIServer = grpcAPIServer.
			WithGoogleTasks(
				tasksWiring.engine,
				tasksWiring.adapter,
				tasksWiring.bindingStore,
				tasksWiring.credentialStore,
			).
			WithTasksAuthURLBuilder(tasksWiring.authURLBuilder)
	}

	semanticCleanup, err := setupSemanticSearch(site, grpcAPIServer, logger)
	if err != nil {
		return nil, nil, nil, err
	}

	interceptors, err := buildConnectInterceptors(
		identityResolver, identityOptions, grpcAPIServer.ConnectLoggingInterceptor(), counters, logger,
	)
	if err != nil {
		if semanticCleanup != nil {
			semanticCleanup()
		}
		return nil, nil, nil, err
	}

	connectServer := connect.NewServer(interceptors...)
	grpcAPIServer.RegisterWithServer(vanguardgrpc.NewServiceRegistrar(connectServer))

	return connectServer, grpcAPIServer, semanticCleanup, nil
}

// buildConnectMountOptions constructs the connecthttp.Option slice for mounting
// the Connect server. MaxUploadSize == 0 means no explicit read cap; otherwise
// WithReadMaxBytes limits incoming RPC message payloads to maxUploadSizeMB MiB.
func buildConnectMountOptions(maxUploadSizeMB uint) []connecthttp.Option {
	if maxUploadSizeMB == 0 {
		return nil
	}
	return []connecthttp.Option{
		connecthttp.WithReadMaxBytes(int(maxUploadSizeMB) * 1024 * 1024),
	}
}

// metricsPersistJob triggers async metrics persistence via the job queue.
type metricsPersistJob struct {
	recorder *observability.WikiMetricsRecorder
}

// GetName returns the job name for the cron scheduler.
func (*metricsPersistJob) GetName() string {
	return "wiki_metrics_persist_trigger"
}

// Execute enqueues the actual persistence job to the job queue.
func (j *metricsPersistJob) Execute() error {
	j.recorder.PersistAsync()
	return nil
}

// tasksProfileTokenStore adapts the engine's CredentialStore to the
// gateway's RefreshTokenStore contract. The gateway calls
// LoadRefreshToken on first refresh and SaveRefreshToken after each
// rotation; both round-trip through the per-profile frontmatter via
// the credential store's read/write helpers.
type tasksProfileTokenStore struct {
	store     *googletasks.FrontmatterCredentialStore
	profileID wikipage.PageIdentifier
}

func (t *tasksProfileTokenStore) LoadRefreshToken(ctx context.Context) (string, error) {
	tok, err := t.store.LoadRefreshToken(ctx, t.profileID)
	if err != nil {
		return "", fmt.Errorf("tasks bridge: load refresh token: %w", err)
	}
	return tok, nil
}

func (t *tasksProfileTokenStore) SaveRefreshToken(ctx context.Context, token string) error {
	if token == "" {
		return errors.New("tasks bridge: refresh token must not be empty")
	}
	// PersistRefreshToken stamps connected_at / last_verified_at and
	// fans out engine.Resume across paused bindings. Email is empty
	// here — the gateway's refresh path doesn't supply it; the
	// existing email on the bundle (if any) is preserved.
	return t.store.PersistRefreshToken(ctx, string(t.profileID), "", token)
}

// tasksAuthURLBuilder mints fresh Google authorization URLs for the
// BeginAuth(GOOGLE_TASKS) gRPC. Issues a state token + PKCE pair via
// the OAuth state store, then assembles the URL with the pinned
// scope set (openid + email + tasks read/write — see
// tasksgateway.RequestedScopes for why we ask for openid/email).
type tasksAuthURLBuilder struct {
	stateStore    server.OAuthStateStore
	authURL       string
	clientID      string
	redirectURI   string
	requiredScope string
}

func (b *tasksAuthURLBuilder) BuildAuthURL(ctx context.Context, profileID, _ string) (authURL string, stateToken string, err error) {
	verifier, err := tasksgateway.GeneratePKCEVerifier()
	if err != nil {
		return "", "", fmt.Errorf("generate PKCE verifier: %w", err)
	}
	stateToken, err = b.stateStore.Issue(ctx, profileID, verifier)
	if err != nil {
		return "", "", fmt.Errorf("issue OAuth state: %w", err)
	}
	challenge := tasksgateway.PKCEChallengeS256(verifier)
	authURL, err = tasksgateway.BuildAuthURL(b.authURL, b.clientID, b.redirectURI, b.requiredScope, stateToken, challenge)
	if err != nil {
		return "", "", fmt.Errorf("build auth URL: %w", err)
	}
	return authURL, stateToken, nil
}

// tasksWiring bundles the engine-path collaborators the Tasks gRPC
// handlers and lease-table boot rebuild need. setupGoogleTasks returns
// nil when the operator hasn't configured the OAuth env vars — that's
// the documented opt-out.
type tasksWiring struct {
	engine          *engine.Engine
	adapter         *googletasks.TasksAdapter
	bindingStore    engine.BindingStore
	credentialStore *googletasks.FrontmatterCredentialStore
	authURLBuilder  grpcapi.TasksAuthURLBuilder
}

// engineTasksClient is the engine-shaped TasksClient interface. Mirrors
// googletasks.TasksClient — declared here so the bootstrap doesn't
// depend on the adapter package's internal interface name.
type engineTasksClient = googletasks.TasksClient

// setupGoogleTasks wires the engine path for Google Tasks: credential
// store, adapter, engine, debouncer, scheduler registration, OAuth
// handler. Returns nil when the operator hasn't set the required env
// vars — every Tasks-kind ConnectorService RPC then returns
// FailedPrecondition with a "set up Google Tasks on profile" message.
//
// The leaseTable parameter is the cross-connector LeaseTable shared
// with Keep (and reserved for iCloud Reminders); its boot-rebuild
// fan-out scan + SignalReady is the caller's responsibility, NOT this
// function's.
//
//revive:disable-next-line:function-length
func setupGoogleTasks(
	site *server.Site,
	syncScheduler *connectors.SyncScheduler,
	checklistMutator *checklistmutator.Mutator,
	leaseTable *connectors.LeaseTable,
	logger *lumber.ConsoleLogger,
) (*tasksWiring, error) {
	clientID := os.Getenv("SIMPLE_WIKI_GOOGLE_TASKS_CLIENT_ID")
	clientSecret := os.Getenv("SIMPLE_WIKI_GOOGLE_TASKS_CLIENT_SECRET")
	redirectURI := os.Getenv("SIMPLE_WIKI_GOOGLE_TASKS_REDIRECT_URI")
	if clientID == "" || clientSecret == "" || redirectURI == "" {
		logger.Info("Google Tasks connector not configured (env vars unset); Tasks features disabled.")
		return nil, nil
	}

	// BindingStore (engine-owned). Reads/writes profile frontmatter
	// under wiki.connectors.google_tasks.bindings[] (with legacy
	// subscriptions[] dual-read until Phase 7 migrates).
	bindingStore, bsErr := engine.NewFrontmatterBindingStore(
		site,
		&frontmatterIndexProfileLister{index: site.FrontmatterIndexQueryer},
		logger,
	)
	if bsErr != nil {
		return nil, fmt.Errorf("build tasks binding store: %w", bsErr)
	}

	// CredentialStore: hooks for pause-on-disconnect / resume-on-
	// reconnect are wired AFTER the engine is constructed (we pass
	// nil hooks initially, then mutate the store via constructor —
	// done with a builder-style function below).
	httpClient := &http.Client{Timeout: googleTasksHTTPTimeoutSeconds * time.Second}

	// Forward-declared by closures: pause/resume hooks call into the
	// engine, which references the credential store via the per-profile
	// token store. Use late binding via *engine.Engine pointer that's
	// filled in below.
	var tasksEngine *engine.Engine
	pauseAll := func(ctx context.Context, profileID wikipage.PageIdentifier, reason string) error {
		if tasksEngine == nil {
			return nil
		}
		return pauseAllTasksBindings(ctx, tasksEngine, bindingStore, profileID, reason)
	}
	resumeAll := func(ctx context.Context, profileID wikipage.PageIdentifier) error {
		if tasksEngine == nil {
			return nil
		}
		return resumeAllTasksBindings(ctx, tasksEngine, bindingStore, profileID)
	}

	credentialStore, csErr := googletasks.NewFrontmatterCredentialStore(
		site,
		googletasks.SystemClock{},
		logger,
		pauseAll,
		resumeAll,
	)
	if csErr != nil {
		return nil, fmt.Errorf("build tasks credential store: %w", csErr)
	}

	// Per-profile gateway client factory: each call constructs a fresh
	// RefreshClient against the credential-store-backed token store,
	// then builds a TasksClient on top. The adapter calls this once
	// per primitive invocation; RefreshClient caches the access token
	// for the lifetime of that one call.
	tasksClientFactory := googletasks.TasksClientFactory(func(_ context.Context, profileID wikipage.PageIdentifier, _ string) (engineTasksClient, error) {
		tokenStore := &tasksProfileTokenStore{store: credentialStore, profileID: profileID}
		refreshClient, err := tasksgateway.NewRefreshClient(httpClient, tasksgateway.DefaultGoogleTokenURL, clientID, clientSecret, tokenStore)
		if err != nil {
			return nil, fmt.Errorf("build refresh client: %w", err)
		}
		client, err := tasksgateway.NewTasksClient(httpClient, tasksgateway.DefaultTasksBaseURL, refreshClient)
		if err != nil {
			return nil, fmt.Errorf("build tasks client: %w", err)
		}
		return client, nil
	})

	tasksAdapter, aerr := googletasks.NewTasksAdapter(credentialStore, tasksClientFactory, logger)
	if aerr != nil {
		return nil, fmt.Errorf("build tasks adapter: %w", aerr)
	}

	// Wiki-side bridge: wraps the wiki's checklistmutator subscriber
	// shape and the engine's SyncSuppressor / SyncDebouncer hookpoints
	// on the inbound apply path.
	bridge := newTasksMutatorBridge(logger)

	tasksEng, eerr := engine.NewEngine(
		tasksAdapter,
		leaseTable,
		checklistMutator,
		checklistMutator,
		bridge,
		logger,
		systemWallClock{},
		bindingStore,
	)
	if eerr != nil {
		return nil, fmt.Errorf("build tasks sync engine: %w", eerr)
	}
	tasksEngine = tasksEng // late-bound for the credential-store hooks

	// Engine-owned outbound debouncer. The wiki mutator notifies the
	// bridge on every successful checklist mutation; the bridge
	// forwards to the engine debouncer's OnChecklistMutated; on
	// debounceWindow expiry the engine fires Sync via the SyncFunc.
	syncFn := func(ctx context.Context, key engine.SyncDebouncerKey) error {
		return tasksEngine.Sync(ctx, connectors.BindingKey{
			ProfileID: key.ProfileID,
			Page:      key.Page,
			ListName:  key.ListName,
		})
	}
	debouncer, derr := engine.NewSyncDebouncer(
		systemWallClock{},
		realTimerScheduler{},
		syncFn,
		logger,
	)
	if derr != nil {
		return nil, fmt.Errorf("build tasks engine debouncer: %w", derr)
	}
	bridge.attachDebouncer(debouncer)
	checklistMutator.AddSubscriber(bridge)

	// Adaptive ticker: after every successful Sync, schedule a reactive
	// follow-up (5s after activity; decays 10s, 20s, then yields to
	// cron). Closes the "30s polling feels slow" gap when remote-side
	// edits land between cron ticks. See engine/adaptive_ticker.go.
	tasksAdaptiveSyncFn := func(ctx context.Context, key connectors.BindingKey) {
		if err := tasksEngine.Sync(ctx, key); err != nil {
			logger.Error("connectors/engine: adaptive_follow_up_sync_failed kind=google_tasks key=%s|%s|%s err=%v",
				key.ProfileID, key.Page, key.ListName, err)
		}
	}
	tasksAdaptive, taerr := engine.NewAdaptiveTicker(realTimerScheduler{}, tasksAdaptiveSyncFn, logger)
	if taerr != nil {
		return nil, fmt.Errorf("build tasks adaptive ticker: %w", taerr)
	}
	tasksEngine.SetAdaptiveTicker(tasksAdaptive)
	bridge.attachAdaptiveTicker(tasksAdaptive)

	tasksSubscriptionLister := func() []connectors.BindingKey {
		out := make([]connectors.BindingKey, 0, 8)
		// Probe by refresh_token (the canonical "is connected?" leaf).
		// Email may be absent on profiles connected via the OAuth
		// callback — refresh_token is set on every connect and cleared
		// by Disconnect.
		for _, p := range site.FrontmatterIndexQueryer.QueryKeyExistence(googleTasksRefreshTokenFrontmatterKey) {
			bindings, err := bindingStore.LoadBindings(p, connectors.ConnectorKindGoogleTasks)
			if err != nil {
				continue
			}
			for _, b := range bindings {
				out = append(out, connectors.BindingKey{
					ProfileID: string(p),
					Page:      b.Page,
					ListName:  b.ListName,
				})
			}
		}
		return out
	}

	if regErr := syncScheduler.Register(
		tasksEngine,
		tasksSubscriptionLister,
		func(c connectors.Connector, key connectors.BindingKey) jobs.Job {
			return &engineSyncJob{connector: c, key: key, queueName: tasksOutboundSyncJobName}
		},
	); regErr != nil {
		return nil, fmt.Errorf("register Tasks with sync scheduler: %w", regErr)
	}

	// Single-worker queue: outbound order matters (position deltas);
	// per-user write quota leaves room for a serialized worker.
	if err := site.GetJobQueueCoordinator().RegisterQueue(
		tasksOutboundSyncJobName, 1, googleTasksOutboundSyncQueueDepth,
	); err != nil {
		return nil, fmt.Errorf("register Tasks outbound sync queue: %w", err)
	}

	// OAuth callback handler — bootstrap installs the live wiring; the
	// callback verifies state/iss/PKCE, then calls TokenPersister
	// (= the credential store's PersistRefreshToken).
	oauthStateStore := server.NewInMemoryOAuthStateStore()
	server.SetOAuthGoogleHandler(&server.OAuthGoogleHandler{
		StateStore:     oauthStateStore,
		TokenPersister: credentialStore,
		HTTPClient:     httpClient,
		ClientID:       clientID,
		ClientSecret:   clientSecret,
		RedirectURI:    redirectURI,
		IssuerExpected: tasksgateway.GoogleIssuer,
		TokenEndpoint:  tasksgateway.DefaultGoogleTokenURL,
		RequiredScope:  tasksgateway.TasksScope,
		Logger:         log.Default(),
	})

	authURLBuilder := &tasksAuthURLBuilder{
		stateStore:    oauthStateStore,
		authURL:       tasksgateway.DefaultGoogleAuthURL,
		clientID:      clientID,
		redirectURI:   redirectURI,
		requiredScope: tasksgateway.RequestedScopes,
	}

	// Tombstone GC retention: when any Tasks binding on a checklist is
	// paused, retain its tombstones beyond the default 7-day TTL so the
	// deletion replay on resume isn't undone by GC.
	checklistMutator.SetPausedChecker(&tasksFannedOutPausedChecker{
		bindings: bindingStore,
		index:    site.FrontmatterIndexQueryer,
	})

	const clientIDTailLen = 4
	logger.Info("Google Tasks connector configured (client_id ends ...%s).",
		safeTail(clientID, clientIDTailLen))

	return &tasksWiring{
		engine:          tasksEngine,
		adapter:         tasksAdapter,
		bindingStore:    bindingStore,
		credentialStore: credentialStore,
		authURLBuilder:  authURLBuilder,
	}, nil
}

// tasksOutboundSyncJobName is the queue name for the Tasks outbound
// sync job. Mirrors the legacy taskssync.TasksOutboundSyncJobName so
// the queue identifier on disk is unchanged across the cutover.
const tasksOutboundSyncJobName = "GoogleTasksOutboundSync"

// pauseAllTasksBindings is the engine-side fan-out the credential
// store invokes from ClearCredentials. Walks every binding for the
// profile and transitions active ones to paused.
func pauseAllTasksBindings(ctx context.Context, eng *engine.Engine, store engine.BindingStore, profileID wikipage.PageIdentifier, reason string) error {
	_ = ctx // engine.TransitionToPaused has no context parameter (lock-bound work, no I/O).
	bindings, err := store.LoadBindings(profileID, connectors.ConnectorKindGoogleTasks)
	if err != nil {
		return fmt.Errorf("load bindings for %s: %w", profileID, err)
	}
	var firstErr error
	for _, b := range bindings {
		if b.IsPaused() {
			continue
		}
		if pauseErr := eng.TransitionToPaused(profileID, b.Page, b.ListName, reason); pauseErr != nil {
			if firstErr == nil {
				firstErr = pauseErr
			}
		}
	}
	return firstErr
}

// resumeAllTasksBindings is the engine-side fan-out the credential
// store invokes from PersistRefreshToken. Walks every binding for
// the profile and offers each to engine.Resume — engine.Resume is
// idempotent on active bindings, so the blanket walk is safe.
func resumeAllTasksBindings(ctx context.Context, eng *engine.Engine, store engine.BindingStore, profileID wikipage.PageIdentifier) error {
	bindings, err := store.LoadBindings(profileID, connectors.ConnectorKindGoogleTasks)
	if err != nil {
		return fmt.Errorf("load bindings for %s: %w", profileID, err)
	}
	var firstErr error
	for _, b := range bindings {
		if resumeErr := eng.Resume(ctx, profileID, b.Page, b.ListName); resumeErr != nil {
			if firstErr == nil {
				firstErr = resumeErr
			}
		}
	}
	return firstErr
}

// engineSyncJob is the production *connectors.Connector*-driven sync
// job for the engine path. Built per debouncer fire / scheduler tick;
// Execute() calls Connector.Sync (= Engine.Sync). One queue per kind
// serializes pushes per worker.
type engineSyncJob struct {
	connector connectors.Connector
	key       connectors.BindingKey
	queueName string
}

func (j *engineSyncJob) GetName() string { return j.queueName }
func (j *engineSyncJob) Execute() error {
	return j.connector.Sync(context.Background(), j.key)
}

// safeTail returns the last n chars of s, or all of s if shorter. Used
// for log lines that want to confirm "the right credential is loaded"
// without leaking the full client_id.
func safeTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// rebuildLeaseTable walks all profile pages with a configured Keep or
// Tasks connector and replays each persisted Binding onto the
// LeaseTable. Per ADR-0011 the LeaseTable is a derived view of the
// Binding records on profile pages; this fan-out scan is the
// authoritative reconstitution path on process start.
//
// Per the plan's "Single-Binding invariant" §"Derived view": the
// rebuild **fails loudly on parse errors** rather than silently
// dropping a profile. A profile whose state can't be decoded indicates
// data corruption that an operator must inspect before the wiki keeps
// running with a partially-consistent in-memory view.
//
// keepWiring / tasksWiring may be nil when the operator hasn't
// configured that connector — those branches are skipped silently.
func rebuildLeaseTable(
	leaseTable *connectors.LeaseTable,
	site *server.Site,
	keepWiring *keepWiring,
	tasksWiring *tasksWiring,
	logger *lumber.ConsoleLogger,
) error {
	keepCount := 0
	var err error
	if keepWiring != nil {
		keepCount, err = rebuildLeaseTableKeepFromBindings(leaseTable, site, keepWiring.bindingStore)
		if err != nil {
			return err
		}
	}
	tasksCount := 0
	if tasksWiring != nil {
		tasksCount, err = rebuildLeaseTableTasksFromBindings(leaseTable, site, tasksWiring.bindingStore)
		if err != nil {
			return err
		}
	}
	logger.Info("LeaseTable boot rebuild complete: %d Keep + %d Tasks bindings replayed.",
		keepCount, tasksCount)
	return nil
}

// rebuildLeaseTableKeepFromBindings walks every profile with a
// configured Keep connector and Takes a lease for each persisted
// Binding. Returns the count of leases taken.
func rebuildLeaseTableKeepFromBindings(
	leaseTable *connectors.LeaseTable,
	site *server.Site,
	bindings engine.BindingStore,
) (int, error) {
	count := 0
	// Probe by master_token (the canonical "is connected?" leaf for
	// Keep). Mirrors the Tasks rebuild's refresh_token probe.
	for _, profileID := range site.FrontmatterIndexQueryer.QueryKeyExistence("wiki.connectors.google_keep.master_token") {
		profileBindings, err := bindings.LoadBindings(profileID, connectors.ConnectorKindGoogleKeep)
		if err != nil {
			return count, fmt.Errorf("decode Keep bindings for %s: %w", profileID, err)
		}
		for _, b := range profileBindings {
			key := connectors.ChecklistKey{Page: b.Page, ListName: b.ListName}
			owner := connectors.LeaseOwner{
				Kind:      connectors.ConnectorKindGoogleKeep,
				ProfileID: string(profileID),
			}
			if err := leaseTable.Take(key, owner); err != nil {
				return count, fmt.Errorf("replay Keep lease %s/%s for %s: %w",
					b.Page, b.ListName, profileID, err)
			}
			count++
		}
	}
	return count, nil
}

// rebuildLeaseTableTasksFromBindings walks every profile with a
// configured Tasks connector and Takes a lease for each persisted
// Binding. Returns the count of leases taken.
func rebuildLeaseTableTasksFromBindings(
	leaseTable *connectors.LeaseTable,
	site *server.Site,
	bindings engine.BindingStore,
) (int, error) {
	count := 0
	// Probe by refresh_token, not email — Tasks profiles connected via
	// the OAuth callback have only refresh_token populated. Email
	// probing would skip them on boot rebuild and break cross-
	// connector LookupOwner until process restart re-ran with email
	// present.
	for _, profileID := range site.FrontmatterIndexQueryer.QueryKeyExistence(googleTasksRefreshTokenFrontmatterKey) {
		profileBindings, err := bindings.LoadBindings(profileID, connectors.ConnectorKindGoogleTasks)
		if err != nil {
			return count, fmt.Errorf("decode Tasks bindings for %s: %w", profileID, err)
		}
		for _, b := range profileBindings {
			key := connectors.ChecklistKey{Page: b.Page, ListName: b.ListName}
			owner := connectors.LeaseOwner{
				Kind:      connectors.ConnectorKindGoogleTasks,
				ProfileID: string(profileID),
			}
			if err := leaseTable.Take(key, owner); err != nil {
				return count, fmt.Errorf("replay Tasks lease %s/%s for %s: %w",
					b.Page, b.ListName, profileID, err)
			}
			count++
		}
	}
	return count, nil
}

// tasksFannedOutPausedChecker satisfies checklistmutator.PausedChecker
// by fanning out the per-profile binding-store query across every
// profile that has the Tasks connector configured. The fan-out is
// keyed off the frontmatter index (same probe the binding lister
// uses), so it picks up profiles connected since process start.
//
// Returns true if any binding on (page, listName) on any profile is
// currently paused. Per ADR-0011 a checklist has at most one owner
// at a time, so the OR-fan-out is conservative-correct.
type tasksFannedOutPausedChecker struct {
	bindings engine.BindingStore
	index    frontmatterKeyQueryer
}

// frontmatterKeyQueryer is the subset of the wiki's frontmatter
// index the paused checker uses. Stated as an interface here so the
// constructor can take site.FrontmatterIndexQueryer without dragging
// in the whole index package.
type frontmatterKeyQueryer interface {
	QueryKeyExistence(key string) []wikipage.PageIdentifier
}

// IsAnyChecklistBindingPaused fans out the per-profile pause
// check.
func (c *tasksFannedOutPausedChecker) IsAnyChecklistBindingPaused(page, listName string) bool {
	for _, profileID := range c.index.QueryKeyExistence(googleTasksRefreshTokenFrontmatterKey) {
		bindings, err := c.bindings.LoadBindings(profileID, connectors.ConnectorKindGoogleTasks)
		if err != nil {
			continue
		}
		for _, b := range bindings {
			if b.Page == page && b.ListName == listName && b.IsPaused() {
				return true
			}
		}
	}
	return false
}

// systemWallClock implements engine.Clocker against time.Now. Production
// wiring; tests substitute their own clocks.
type systemWallClock struct{}

// Now returns the current wall-clock time.
func (systemWallClock) Now() time.Time { return time.Now() }

// frontmatterIndexProfileLister adapts the wiki's IQueryFrontmatterIndex
// to the engine's ProfileLister contract. Engine's ProfileLister wants a
// ListProfilesWithKey(DottedKeyPath) []PageIdentifier method; the wiki's
// IQueryFrontmatterIndex exposes QueryKeyExistence with the same shape.
type frontmatterIndexProfileLister struct {
	index wikipage.IQueryFrontmatterIndex
}

// ListProfilesWithKey delegates to QueryKeyExistence.
func (l *frontmatterIndexProfileLister) ListProfilesWithKey(dottedKeyPath wikipage.DottedKeyPath) []wikipage.PageIdentifier {
	return l.index.QueryKeyExistence(dottedKeyPath)
}

// realTimerScheduler is the production engine.TimerScheduler. Wraps
// time.AfterFunc so the engine's SyncDebouncer can fire timers under
// real wall-clock time.
type realTimerScheduler struct{}

// AfterFunc schedules fn to run after d. The returned Timer's Stop()
// cancels the pending fire. Mirrors time.AfterFunc semantics; the
// returned *time.Timer satisfies engine.Timer because *time.Timer
// has a Stop() bool method with the same contract.
func (realTimerScheduler) AfterFunc(d time.Duration, fn func()) engine.Timer {
	return time.AfterFunc(d, fn)
}

// tasksMutatorBridge is the wiki-side glue between the checklistmutator
// notify shape and the engine's SyncDebouncer / SyncSuppressor.
// Phase 4-3 introduces this bridge to replace the legacy package's
// SyncDebouncer (which mixed wiki-side notify dispatch with the
// debounce algorithm itself).
//
// Implements:
//
//   - checklistmutator.Subscriber — receives mutation notifies; resolves
//     the calling identity to a profileID; forwards to the engine
//     debouncer's OnChecklistMutated.
//   - engine.SyncSuppressor — the engine's reconcile path calls
//     Suppress/Unsuppress around inbound apply so the inbound writes
//     don't loop back as outbound triggers.
//
// The bridge filters synthetic identities (system:tasks-sync,
// system:connector-sync, legacy system:keep-sync) so an inbound apply
// doesn't re-enqueue a sync against the same connector.
type tasksMutatorBridge struct {
	logger    *lumber.ConsoleLogger
	debouncer *engine.SyncDebouncer
	ticker    *engine.AdaptiveTicker

	mu         sync.Mutex
	suppressed map[string]int // refcount per "<profile>|<page>|<list>"
}

// newTasksMutatorBridge returns a fresh bridge. The engine debouncer is
// attached separately via attachDebouncer so the two collaborators can
// be constructed in either order.
func newTasksMutatorBridge(logger *lumber.ConsoleLogger) *tasksMutatorBridge {
	return &tasksMutatorBridge{
		logger:     logger,
		suppressed: map[string]int{},
	}
}

// attachDebouncer connects the bridge to the engine debouncer. Called
// once at bootstrap; the engine debouncer construction depends on the
// engine's Sync function, which requires the engine, which (in turn)
// requires this bridge — late binding via attachDebouncer breaks the
// circular dependency.
func (b *tasksMutatorBridge) attachDebouncer(d *engine.SyncDebouncer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.debouncer = d
}

// attachAdaptiveTicker connects the bridge to the engine's adaptive
// ticker. Mirrors keepMutatorBridge.attachAdaptiveTicker — every
// wiki-side mutation immediately resets the per-binding adaptive cycle
// via RecordTick(activity=true), scheduling a follow-up at the base
// delay (5s). The 1.5s debouncer continues to drive the actual outbound
// push.
func (b *tasksMutatorBridge) attachAdaptiveTicker(t *engine.AdaptiveTicker) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ticker = t
}

// Suppress implements engine.SyncSuppressor. Refcounts under a per-key
// mutex so nested apply windows compose cleanly.
func (b *tasksMutatorBridge) Suppress(profileID wikipage.PageIdentifier, page, listName string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.suppressed[bridgeKey(profileID, page, listName)]++
}

// Unsuppress implements engine.SyncSuppressor.
func (b *tasksMutatorBridge) Unsuppress(profileID wikipage.PageIdentifier, page, listName string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := bridgeKey(profileID, page, listName)
	b.suppressed[key]--
	if b.suppressed[key] <= 0 {
		delete(b.suppressed, key)
	}
}

// Synthetic identity strings that the bridge drops. These are the
// system:* identities the checklistmutator stamps on inbound apply
// writes; without filtering, every inbound apply would re-trigger the
// same connector's outbound debounce loop.
const (
	tasksSyncIdentityLogin      = "system:tasks-sync"
	connectorSyncIdentityLogin  = "system:connector-sync"
	legacyKeepSyncIdentityLogin = "system:keep-sync"
)

// OnChecklistMutated implements checklistmutator.Subscriber. The wiki
// mutator notifies after every successful checklist mutation; the
// bridge resolves the calling identity to a profileID and forwards
// to the engine debouncer.
func (b *tasksMutatorBridge) OnChecklistMutated(page, listName string, identity tailscale.IdentityValue) {
	if identity == nil {
		return
	}
	login := identity.LoginName()
	if login == "" {
		return
	}
	if login == tasksSyncIdentityLogin ||
		login == connectorSyncIdentityLogin ||
		login == legacyKeepSyncIdentityLogin {
		return
	}
	profileID, err := wikipage.ProfileIdentifierFor(login)
	if err != nil {
		if b.logger != nil {
			b.logger.Error("tasks bridge: resolve profile for login %q: %v", login, err)
		}
		return
	}

	b.mu.Lock()
	if b.suppressed[bridgeKey(profileID, page, listName)] > 0 {
		b.mu.Unlock()
		return
	}
	debouncer := b.debouncer
	ticker := b.ticker
	b.mu.Unlock()

	// Kick the adaptive cycle immediately at edit time. See
	// keepMutatorBridge.OnChecklistMutated for the rationale.
	if ticker != nil {
		ticker.RecordTick(connectors.BindingKey{
			ProfileID: string(profileID),
			Page:      page,
			ListName:  listName,
		}, true)
	}

	if debouncer == nil {
		return
	}
	debouncer.OnChecklistMutated(engine.SyncDebouncerKey{
		ProfileID: string(profileID),
		Page:      page,
		ListName:  listName,
	})
}

func bridgeKey(profileID wikipage.PageIdentifier, page, listName string) string {
	return fmt.Sprintf("%s|%s|%s", profileID, page, listName)
}
