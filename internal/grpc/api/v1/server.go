// Package v1 provides the implementation of gRPC services for version 1 of the API
package v1

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/brendanjerwin/simple_wiki/filestore"
	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/index/bleve"
	"github.com/brendanjerwin/simple_wiki/internal/connectors"
	"github.com/brendanjerwin/simple_wiki/internal/connectors/engine"
	"github.com/brendanjerwin/simple_wiki/internal/connectors/googlekeep"
	"github.com/brendanjerwin/simple_wiki/internal/connectors/googletasks"
	"github.com/brendanjerwin/simple_wiki/pkg/chatattachment"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/pkg/jobs"
	"github.com/brendanjerwin/simple_wiki/server/checklistmutator"
	"github.com/brendanjerwin/simple_wiki/server/mapmutator"
	"github.com/brendanjerwin/simple_wiki/server/surveymutator"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/jcelliott/lumber"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	identifierKey                  = "identifier"
	pageNotFoundErrFmt             = "page not found: %s"
	failedToReadPageErrFmt         = "failed to read page: %v"
	failedToReadFrontmatterErrFmt  = "failed to read frontmatter: %v"
	failedToWriteFrontmatterErrFmt = "failed to write frontmatter: %v"
	failedToWriteMarkdownErrFmt    = "failed to write markdown: %v"
	pageNameRequiredErr            = "page is required"
	maxUniqueIdentifierAttempts    = 1000
	invalidTemplateErrFmt          = "invalid template in page content: %v"
)

// ChatBufferManager defines the interface for managing chat message buffers.
type ChatBufferManager interface {
	AddUserMessage(page, content, senderName string) (string, error)
	AddAssistantMessage(page, content, replyToID, agentID, agentDisplayName string) (string, error)
	NotifyAgentChanged(page, agentID, agentDisplayName, switchedBy string)
	NotifyAgentAttached(page, agentID, agentDisplayName string)
	EffectiveAgent(page string) (agentID, agentDisplayName string)
	EditMessage(messageID, newContent string, streaming bool) error
	AddReaction(messageID, emoji, reactor string) error
	ClearPage(page string)
	GetMessages(page string) []*chatbuffer.Message
	SubscribeToPage(page string) (<-chan chatbuffer.Event, func())
	SubscribeToPageWithReplay(page string) ([]*chatbuffer.Message, <-chan chatbuffer.Event, func())
	SubscribeToPageChannel(page string) (<-chan *chatbuffer.Message, func())
	SubscribeToPageChannelWithReplay(page string) ([]*chatbuffer.Message, <-chan *chatbuffer.Message, func())
	HasPageChannelSubscriber(page string) bool
	RequestInstance(page string)
	SubscribeToInstanceRequests() (<-chan string, func())
	HasInstanceRequestSubscribers() bool
	IsInstanceRequested(page string) bool
	NotifyToolCall(page string, toolCall chatbuffer.ToolCallEvent)
	NotifyPlan(page string, plan chatbuffer.PlanEvent)
	NotifyInjectedMemories(page string, event chatbuffer.InjectedMemoriesEvent)
	NotifyBackgroundTask(page string, bgTask chatbuffer.BackgroundTaskEvent)
	NotifyTurnStatus(page string, active bool)
	CancelPage(page string) bool
	SubscribeToCancellation(page string) (<-chan struct{}, func())
	RequestPermission(ctx context.Context, page, requestID, title, description string, options []chatbuffer.PermissionOption) string
	RespondToPermission(requestID, selectedOptionID string)
	GetPendingPermissionsForPage(page string) []*chatbuffer.PermissionRequestEvent
}

// ChatAttachmentRetriever can retrieve a chat attachment by ID.
// It is a subset of chatattachment.AttachmentStore used by GetChatAttachment.
type ChatAttachmentRetriever interface {
	Get(id string) (*chatattachment.Attachment, error)
}

// BuildInfo contains version and build metadata for the server.
type BuildInfo struct {
	Commit    string
	BuildTime time.Time
}

// ScheduledTurnDispatcher abstracts the server-side scheduled-turn bridge so
// the gRPC layer does not depend on the concrete server package
// implementation.
type ScheduledTurnDispatcher interface {
	Subscribe() (<-chan *apiv1.ScheduledTurnRequest, func())
	Complete(req *apiv1.CompleteScheduledTurnRequest) error
}

// AgentScheduleStore is the contract the AgentMetadataService handlers use to
// read and mutate the agent.schedules subtree. The concrete type lives in the
// server package.
type AgentScheduleStore interface {
	List(page string) ([]*apiv1.AgentSchedule, error)
	Upsert(page string, schedule *apiv1.AgentSchedule) error
	Delete(page, scheduleID string) error
}

// AgentChatContextStore is the contract the AgentMetadataService handlers use
// to read and mutate the agent.chat_context subtree. The concrete type lives
// in the server package.
type AgentChatContextStore interface {
	Read(page string) (*apiv1.ChatContext, error)
	UpdateMerge(page string, update *apiv1.ChatContext) (*apiv1.ChatContext, error)
	ReplaceArrays(page string, update *apiv1.ChatContext) (*apiv1.ChatContext, error)
	AppendBackgroundActivitySummary(page, scheduleID, summary string) (*apiv1.BackgroundActivityEntry, error)
}

// PageChangeSubscriber notifies listeners whenever a page's persisted content
// or frontmatter changes in the backing store.
type PageChangeSubscriber interface {
	SubscribePageChanges(listener func(wikipage.PageIdentifier)) func()
}

// Server is the implementation of the gRPC services.
type Server struct {
	apiv1.UnimplementedSystemInfoServiceServer
	apiv1.UnimplementedFrontmatterServer
	apiv1.UnimplementedPageManagementServiceServer
	apiv1.UnimplementedSearchServiceServer
	apiv1.UnimplementedInventoryManagementServiceServer
	apiv1.UnimplementedPageImportServiceServer
	apiv1.UnimplementedFileStorageServiceServer
	apiv1.UnimplementedChatServiceServer
	apiv1.UnimplementedScheduledTurnServiceServer
	apiv1.UnimplementedAgentMetadataServiceServer
	apiv1.UnimplementedChecklistServiceServer
	apiv1.UnimplementedMapServiceServer
	apiv1.UnimplementedSurveyServiceServer
	apiv1.UnimplementedConnectorServiceServer
	apiv1.UnimplementedPageHistoryServiceServer
	apiv1.UnimplementedPageAppServiceServer
	apiv1.UnimplementedPageAppStateServiceServer
	apiv1.UnimplementedAgentInventoryServiceServer
	commit                   string
	buildTime                time.Time
	pageReaderMutator        wikipage.PageReaderMutator
	bleveIndexQueryer        bleve.BleveIndexQueryer
	jobQueueCoordinator      jobs.JobCoordinator
	logger                   *lumber.ConsoleLogger
	markdownRenderer         wikipage.MarkdownToHTMLRenderer
	templateExecutor         wikipage.TemplateExecutor
	frontmatterIndexQueryer  wikipage.IQueryFrontmatterIndex
	fileStorer               filestore.FileStorer
	chatBufferManager        ChatBufferManager
	pageOpener               wikipage.PageOpener
	scheduledTurnDispatcher  ScheduledTurnDispatcher
	agentScheduleStore       AgentScheduleStore
	agentTurnMaxTimeout      time.Duration
	ToolCallPromoter         *ToolCallPromotion
	agentChatContextStore    AgentChatContextStore
	checklistMutator         *checklistmutator.Mutator
	mapMutator               *mapmutator.Mutator
	surveyMutator            *surveymutator.Mutator
	pageAppMutator           *pageAppMutator
	pageAppMutatorOnce       sync.Once
	pageChangeUnsub          func()
	pageStoreNotifiesChanges bool

	// Connector runtimes contain the polymorphic engine-path wiring
	// used by ConnectorService. Per-kind auth collaborators remain
	// separate because the auth flows have different shapes.
	keepConnector           *connectorRuntime
	keepAuthVerifier        googlekeep.AuthVerifier
	tasksConnector          *connectorRuntime
	tasksAuthURLBuilder     TasksAuthURLBuilder
	historyReader           PageHistoryReader
	historySearcher         HistorySearcher
	pageRestoredIndexer     func(wikipage.PageIdentifier)
	semanticSearcher        SemanticSearcher
	agentInventory          AgentInventory
	agentPageBindingStore   AgentPageBindingStore
	chatAgentChangeNotifier ChatAgentChangeNotifier
	chatAttachmentStore     ChatAttachmentRetriever
}

// NewServer creates a new gRPC server with the given dependencies.
// Required dependencies: pageReaderMutator, bleveIndexQueryer, frontmatterIndexQueryer, logger, chatBufferManager, pageOpener.
// Optional dependencies can be set via WithJobQueueCoordinator, WithMarkdownRenderer, WithTemplateExecutor, WithFileStorer.
func NewServer(
	buildInfo BuildInfo,
	pageReaderMutator wikipage.PageReaderMutator,
	bleveIndexQueryer bleve.BleveIndexQueryer,
	frontmatterIndexQueryer wikipage.IQueryFrontmatterIndex,
	logger *lumber.ConsoleLogger,
	chatBufferManager ChatBufferManager,
	pageOpener wikipage.PageOpener,
) (*Server, error) {
	if pageReaderMutator == nil {
		return nil, errors.New("pageReaderMutator is required")
	}
	if bleveIndexQueryer == nil {
		return nil, errors.New("bleveIndexQueryer is required")
	}
	if frontmatterIndexQueryer == nil {
		return nil, errors.New("frontmatterIndexQueryer is required")
	}
	if logger == nil {
		return nil, errors.New("logger is required")
	}
	if chatBufferManager == nil {
		return nil, errors.New("chatBufferManager is required")
	}
	if pageOpener == nil {
		return nil, errors.New("pageOpener is required")
	}
	return &Server{
		commit:                  buildInfo.Commit,
		buildTime:               buildInfo.BuildTime,
		pageReaderMutator:       pageReaderMutator,
		bleveIndexQueryer:       bleveIndexQueryer,
		frontmatterIndexQueryer: frontmatterIndexQueryer,
		logger:                  logger,
		chatBufferManager:       chatBufferManager,
		pageOpener:              pageOpener,
		ToolCallPromoter:        NewToolCallPromotion(),
	}, nil
}

// WithJobQueueCoordinator sets the optional job queue coordinator and returns the server for chaining.
func (s *Server) WithJobQueueCoordinator(jqc jobs.JobCoordinator) *Server {
	s.jobQueueCoordinator = jqc
	return s
}

// WithMarkdownRenderer sets the optional markdown renderer and returns the server for chaining.
func (s *Server) WithMarkdownRenderer(r wikipage.MarkdownToHTMLRenderer) *Server {
	s.markdownRenderer = r
	return s
}

// WithTemplateExecutor sets the optional template executor and returns the server for chaining.
func (s *Server) WithTemplateExecutor(e wikipage.TemplateExecutor) *Server {
	s.templateExecutor = e
	return s
}

// WithFileStorer sets the optional file storer and returns the server for chaining.
func (s *Server) WithFileStorer(fs filestore.FileStorer) *Server {
	s.fileStorer = fs
	return s
}

// WithScheduledTurnDispatcher sets the optional scheduled-turn dispatcher.
func (s *Server) WithScheduledTurnDispatcher(d ScheduledTurnDispatcher) *Server {
	s.scheduledTurnDispatcher = d
	return s
}

// WithAgentScheduleStore sets the optional agent schedule store. Required for
// AgentMetadataService.{ListSchedules, UpsertSchedule, DeleteSchedule} to work.
func (s *Server) WithAgentScheduleStore(store AgentScheduleStore) *Server {
	s.agentScheduleStore = store
	return s
}

// WithAgentTurnMaxTimeout sets the upper bound on per-schedule timeout_seconds.
// UpsertSchedule rejects values above this. Zero means use the server default.
func (s *Server) WithAgentTurnMaxTimeout(d time.Duration) *Server {
	s.agentTurnMaxTimeout = d
	return s
}

// WithSemanticSearcher attaches the optional semantic vector searcher backing
// SearchService.SemanticSearch. Nil leaves semantic search disabled (returning FailedPrecondition).
func (s *Server) WithSemanticSearcher(searcher SemanticSearcher) *Server {
	s.semanticSearcher = searcher
	return s
}

// WithPageRestoredIndexer registers a callback invoked after RestorePageVersion
// writes a restored revision to disk so search indexes stay in sync.
func (s *Server) WithPageRestoredIndexer(fn func(wikipage.PageIdentifier)) *Server {
	s.pageRestoredIndexer = fn
	return s
}

// WithAgentChatContextStore sets the optional agent chat-context store.
// Required for AgentMetadataService.{GetChatContext, UpdateChatContext,
// AppendBackgroundActivitySummary} to work.
func (s *Server) WithAgentChatContextStore(store AgentChatContextStore) *Server {
	s.agentChatContextStore = store
	return s
}

// WithAgentInventory sets the agent inventory. Required for
// AgentInventoryService.ListAgents and the default-agent resolution in
// GetPageAgent/SetPageAgent.
func (s *Server) WithAgentInventory(inv AgentInventory) *Server {
	s.agentInventory = inv
	return s
}

// WithAgentPageBindingStore sets the per-page agent binding store. Required for
// AgentInventoryService.{GetPageAgent, SetPageAgent} to work.
func (s *Server) WithAgentPageBindingStore(store AgentPageBindingStore) *Server {
	s.agentPageBindingStore = store
	return s
}

// WithChatAgentChangeNotifier sets the sink that records agent-binding
// switches into the page's chat buffer (ChatAgentChanged events).
func (s *Server) WithChatAgentChangeNotifier(notifier ChatAgentChangeNotifier) *Server {
	s.chatAgentChangeNotifier = notifier
	return s
}

// WithChatAttachmentStore sets the attachment store used by GetChatAttachment.
// When unset, GetChatAttachment returns Unavailable.
func (s *Server) WithChatAttachmentStore(store ChatAttachmentRetriever) *Server {
	s.chatAttachmentStore = store
	return s
}

// WithChecklistMutator wires the checklistmutator funnel into the server.
// Required for ChecklistService handlers to function.
func (s *Server) WithChecklistMutator(m *checklistmutator.Mutator) *Server {
	s.checklistMutator = m
	return s
}

// WithMapMutator wires the mapmutator funnel into the server.
// Required for MapService handlers to function.
func (s *Server) WithMapMutator(m *mapmutator.Mutator) *Server {
	s.mapMutator = m
	return s
}

// WithSurveyMutator wires the surveymutator funnel into the server.
// Required for SurveyService handlers to function.
func (s *Server) WithSurveyMutator(m *surveymutator.Mutator) *Server {
	s.surveyMutator = m
	return s
}

// WithArtifactMutator wires the artifact mutation funnel into the server.
// Required for PageAppService and PageAppStateService handlers to
// function. When unset but pageReaderMutator is present, the artifact
// handlers construct a default funnel over the page store.
func (s *Server) WithArtifactMutator(a *pageAppMutator) *Server {
	s.pageAppMutator = a
	return s
}

// WithPageChangeSubscriber connects backing-store page change notifications to
// server-streaming watchers (WatchPageApp DATA_CHANGED and WatchPage push).
func (s *Server) WithPageChangeSubscriber(sub PageChangeSubscriber) *Server {
	if s.pageChangeUnsub != nil {
		s.pageChangeUnsub()
		s.pageChangeUnsub = nil
	}
	s.pageStoreNotifiesChanges = sameBackingStore(sub, s.pageReaderMutator)
	if sub != nil {
		s.pageChangeUnsub = sub.SubscribePageChanges(func(page wikipage.PageIdentifier) {
			s.notifyPageDataChanged(page)
		})
	}
	return s
}

func sameBackingStore(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() {
		return false
	}
	if va.Kind() == reflect.Pointer {
		if va.IsNil() || vb.IsNil() {
			return false
		}
		return va.Pointer() == vb.Pointer()
	}
	return va.Type().Comparable() && a == b
}

// WithKeepAuthVerifier wires the gpsoauth verifier used by
// CompleteAuth(GOOGLE_KEEP) to exchange the captured oauth_token for
// a master token + verify against the Keep API. Optional — without
// it, CompleteAuth(GOOGLE_KEEP) returns FailedPrecondition explaining
// the connector is not fully configured.
func (s *Server) WithKeepAuthVerifier(v googlekeep.AuthVerifier) *Server {
	s.keepAuthVerifier = v
	return s
}

// WithGoogleKeep wires the Google Keep engine path into the server.
// All four collaborators are required together — the gRPC handlers
// route Bind/Unbind/ForceFullResync/Resume through engine, list
// bindings + credentials via the binding store + credential store,
// and create remote Keep notes via the adapter. Optional as a group —
// without it, the GOOGLE_KEEP branches return a clear
// "not configured by this wiki's operator" error.
func (s *Server) WithGoogleKeep(
	eng *engine.Engine,
	adapter *googlekeep.KeepAdapter,
	bindingStore engine.BindingStore,
	credentialStore *googlekeep.FrontmatterCredentialStore,
) *Server {
	var credentials connectorCredentials
	if credentialStore != nil {
		credentials = &keepConnectorCredentials{store: credentialStore}
	}
	s.keepConnector = &connectorRuntime{
		protoKind:      apiv1.ConnectorKind_CONNECTOR_KIND_GOOGLE_KEEP,
		kind:           connectors.ConnectorKindGoogleKeep,
		engine:         eng,
		adapter:        adapter,
		bindingStore:   bindingStore,
		credentials:    credentials,
		mapErr:         mapKeepConnectorErr,
		bindingToProto: keepBindingToProto,
	}
	return s
}

// TasksAuthURLBuilder is the seam used by BeginAuth(GOOGLE_TASKS) to
// produce a fresh Google authorization URL for the calling profile.
// Implementations issue a state token via the OAuth state store, mint
// a PKCE pair, persist them, and assemble the redirect URL with the
// pinned scope.
//
// Defined here (rather than in the connector or oauth packages) so the
// gRPC server's only dependency on the OAuth subsystem is this single-
// method interface — keeps the package boundary clean and lets tests
// substitute a fake without dragging in net/http machinery.
type TasksAuthURLBuilder interface {
	BuildAuthURL(ctx context.Context, profileID, accountEmail string) (authURL, stateToken string, err error)
}

// WithGoogleTasks wires the Google Tasks engine path into the server.
// All four collaborators are required together — the gRPC handlers
// route Bind/Unbind/ForceFullResync/Resume through engine, list
// bindings + credentials via the binding store + credential store,
// and create remote tasklists via the adapter. Optional as a group —
// without it, the GOOGLE_TASKS branches return a clear
// "not configured by this wiki's operator" error.
func (s *Server) WithGoogleTasks(
	eng *engine.Engine,
	adapter *googletasks.TasksAdapter,
	bindingStore engine.BindingStore,
	credentialStore *googletasks.FrontmatterCredentialStore,
) *Server {
	var credentials connectorCredentials
	if credentialStore != nil {
		credentials = &tasksConnectorCredentials{store: credentialStore}
	}
	s.tasksConnector = &connectorRuntime{
		protoKind:      apiv1.ConnectorKind_CONNECTOR_KIND_GOOGLE_TASKS,
		kind:           connectors.ConnectorKindGoogleTasks,
		engine:         eng,
		adapter:        adapter,
		bindingStore:   bindingStore,
		credentials:    credentials,
		mapErr:         mapTasksConnectorErr,
		bindingToProto: tasksBindingToProto,
	}
	return s
}

// WithTasksAuthURLBuilder wires the URL builder used by BeginAuth's
// Tasks branch. Optional — without it, BeginAuth(GOOGLE_TASKS) returns
// FailedPrecondition explaining the OAuth client isn't configured.
func (s *Server) WithTasksAuthURLBuilder(b TasksAuthURLBuilder) *Server {
	s.tasksAuthURLBuilder = b
	return s
}

// RegisterWithServer registers the gRPC services with the given gRPC server.
// RegisterWithServer registers all API services with the given gRPC service
// registrar (e.g. a *grpc.Server or vanguardgrpc.NewServiceRegistrar(server)).
func (s *Server) RegisterWithServer(registrar grpc.ServiceRegistrar) {
	apiv1.RegisterSystemInfoServiceServer(registrar, s)
	apiv1.RegisterFrontmatterServer(registrar, s)
	apiv1.RegisterPageManagementServiceServer(registrar, s)
	apiv1.RegisterSearchServiceServer(registrar, s)
	apiv1.RegisterInventoryManagementServiceServer(registrar, s)
	apiv1.RegisterPageImportServiceServer(registrar, s)
	apiv1.RegisterFileStorageServiceServer(registrar, s)
	apiv1.RegisterChatServiceServer(registrar, s)
	apiv1.RegisterScheduledTurnServiceServer(registrar, s)
	apiv1.RegisterAgentMetadataServiceServer(registrar, s)
	apiv1.RegisterChecklistServiceServer(registrar, s)
	apiv1.RegisterMapServiceServer(registrar, s)
	apiv1.RegisterSurveyServiceServer(registrar, s)
	apiv1.RegisterConnectorServiceServer(registrar, s)
	apiv1.RegisterPageHistoryServiceServer(registrar, s)
	apiv1.RegisterPageAppServiceServer(registrar, s)
	apiv1.RegisterPageAppStateServiceServer(registrar, s)
	apiv1.RegisterAgentInventoryServiceServer(registrar, s)
}

// ConnectLoggingInterceptor returns a Connect v2 server interceptor for logging
// unary method calls in the same format as LoggingInterceptor.
func (s *Server) ConnectLoggingInterceptor() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if spec.StreamType != connect.StreamTypeUnary {
				return next(ctx, spec, stream)
			}
			start := time.Now()
			err := next(ctx, spec, stream)
			duration := time.Since(start)
			statusCode := codes.OK
			if err != nil {
				if st, ok := status.FromError(err); ok {
					statusCode = st.Code()
				} else if connectCode := connect.CodeOf(err); connectCode != 0 {
					statusCode = codes.Code(connectCode)
				}
			}

			identity := tailscale.IdentityFromContext(ctx)
			identityStr := "anonymous"
			if !identity.IsAnonymous() {
				identityStr = identity.ForLog()
			}

			if s.logger != nil {
				s.logger.Warn(
					"[GRPC] %s | %s | %v | %s",
					statusCode,
					duration,
					spec.Procedure,
					identityStr,
				)
			}

			return err
		}
	}
}

// LoggingInterceptor returns a gRPC unary interceptor for logging method calls.
func (s *Server) LoggingInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()

		// Call the method
		resp, err := handler(ctx, req)

		// Log the request in a format similar to Gin
		duration := time.Since(start)
		statusCode := codes.OK
		if err != nil {
			if st, ok := status.FromError(err); ok {
				statusCode = st.Code()
			}
		}

		// Get identity if available
		identity := tailscale.IdentityFromContext(ctx)
		identityStr := "anonymous"
		if !identity.IsAnonymous() {
			identityStr = identity.ForLog()
		}

		if s.logger != nil {
			s.logger.Warn(
				"[GRPC] %s | %s | %v | %s",
				statusCode,
				duration,
				info.FullMethod,
				identityStr,
			)
		}

		return resp, err
	}
}
