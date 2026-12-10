//revive:disable:dot-imports
package bootstrap_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/grpcreflect/v2"
	"connectrpc.com/vanguard/vanguardgrpc"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/gen/go/api/v1/apiv1connect"
	"github.com/brendanjerwin/simple_wiki/internal/bootstrap"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
)

// Connect handler service coverage guard
//
// Ensures every service registered by v1.Server.RegisterWithServer is mounted
// on the Connect v2 HTTP handler and reachable via Connect HTTP/JSON (and does
// not fall through to the Gin 404 handler).
var _ = Describe("BuildConnectHandler service coverage", func() {
	var (
		connectServer *connect.Server
		handler       http.Handler
	)

	BeforeEach(func() {
		connectServer = connect.NewServer()
		registrar := vanguardgrpc.NewServiceRegistrar(connectServer)

		// Register pure Unimplemented* stubs so dispatching a request returns
		// UNIMPLEMENTED cleanly rather than dereferencing nil dependencies.
		// The parity test below ensures this list matches production wiring.
		apiv1.RegisterAgentInventoryServiceServer(registrar, apiv1.UnimplementedAgentInventoryServiceServer{})
		apiv1.RegisterAgentMetadataServiceServer(registrar, apiv1.UnimplementedAgentMetadataServiceServer{})
		apiv1.RegisterPageAppServiceServer(registrar, apiv1.UnimplementedPageAppServiceServer{})
		apiv1.RegisterPageAppStateServiceServer(registrar, apiv1.UnimplementedPageAppStateServiceServer{})
		apiv1.RegisterChatServiceServer(registrar, apiv1.UnimplementedChatServiceServer{})
		apiv1.RegisterChecklistServiceServer(registrar, apiv1.UnimplementedChecklistServiceServer{})
		apiv1.RegisterConnectorServiceServer(registrar, apiv1.UnimplementedConnectorServiceServer{})
		apiv1.RegisterFileStorageServiceServer(registrar, apiv1.UnimplementedFileStorageServiceServer{})
		apiv1.RegisterFrontmatterServer(registrar, apiv1.UnimplementedFrontmatterServer{})
		apiv1.RegisterPageHistoryServiceServer(registrar, apiv1.UnimplementedPageHistoryServiceServer{})
		apiv1.RegisterInventoryManagementServiceServer(registrar, apiv1.UnimplementedInventoryManagementServiceServer{})
		apiv1.RegisterMapServiceServer(registrar, apiv1.UnimplementedMapServiceServer{})
		apiv1.RegisterPageImportServiceServer(registrar, apiv1.UnimplementedPageImportServiceServer{})
		apiv1.RegisterPageManagementServiceServer(registrar, apiv1.UnimplementedPageManagementServiceServer{})
		apiv1.RegisterScheduledTurnServiceServer(registrar, apiv1.UnimplementedScheduledTurnServiceServer{})
		apiv1.RegisterSearchServiceServer(registrar, apiv1.UnimplementedSearchServiceServer{})
		apiv1.RegisterSurveyServiceServer(registrar, apiv1.UnimplementedSurveyServiceServer{})
		apiv1.RegisterSystemInfoServiceServer(registrar, apiv1.UnimplementedSystemInfoServiceServer{})

		// Fall-through handler returns 404 — our marker for "handler didn't
		// route this request to Connect". Any non-404 response (including 501
		// from an Unimplemented handler) means routing worked.
		ginRouter := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.NotFound(w, &http.Request{})
		})

		handler = bootstrap.BuildConnectHandler(connectServer, ginRouter)
	})

	Describe("fixture parity with production wiring", func() {
		It("should register the same service set that v1.Server.RegisterWithServer registers", func() {
			fixtureNames := registeredServiceNames(connectServer)

			productionServer := connect.NewServer()
			(&v1.Server{}).RegisterWithServer(vanguardgrpc.NewServiceRegistrar(productionServer))
			productionNames := registeredServiceNames(productionServer)

			Expect(fixtureNames).To(Equal(productionNames),
				"Fixture coverage drifted from production. v1.Server.RegisterWithServer registers a service the fixture does not (or vice versa). Sync the fixture above with the RegisterWithServer call.")
		})
	})

	Describe("for every service registered with the connect.Server", func() {
		It("should route Connect requests to the registered service (not fall through to the 404 handler)", func() {
			firstProcedureByService := map[string]string{}
			for spec := range connectServer.Specs() {
				serviceName := serviceFromProcedure(spec.Procedure)
				if strings.HasPrefix(serviceName, "grpc.reflection.") {
					continue
				}
				if spec.StreamType != connect.StreamTypeUnary {
					continue
				}
				if _, seen := firstProcedureByService[serviceName]; !seen {
					firstProcedureByService[serviceName] = spec.Procedure
				}
			}

			Expect(firstProcedureByService).NotTo(BeEmpty())

			missingServices := []string{}
			for serviceName, procedure := range firstProcedureByService {
				req := httptest.NewRequest(http.MethodPost, procedure, strings.NewReader("{}"))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Connect-Protocol-Version", "1")
				resp := httptest.NewRecorder()
				handler.ServeHTTP(resp, req)
				if resp.Code == http.StatusNotFound {
					missingServices = append(missingServices, serviceName)
				}
			}
			Expect(missingServices).To(BeEmpty(),
				"these services are registered on connectServer but BuildConnectHandler did not route Connect requests to them: %v",
				missingServices)
		})
	})
})

var _ = Describe("BuildConnectHandler strict JSON codec", func() {
	var handler http.Handler

	BeforeEach(func() {
		connectServer := connect.NewServer()
		apiv1.RegisterChecklistServiceServer(
			vanguardgrpc.NewServiceRegistrar(connectServer),
			apiv1.UnimplementedChecklistServiceServer{},
		)

		ginRouter := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.NotFound(w, &http.Request{})
		})

		handler = bootstrap.BuildConnectHandler(connectServer, ginRouter)
	})

	Describe("ChecklistService/UpdateItem", func() {
		When("the request JSON contains an unknown field (e.g. item_uid instead of uid)", func() {
			var (
				resp *httptest.ResponseRecorder
				body string
			)

			BeforeEach(func() {
				req := httptest.NewRequest(http.MethodPost, "/api.v1.ChecklistService/UpdateItem",
					strings.NewReader(`{"page":"p","list_name":"l","item_uid":"01MFAKEUID000000000000000"}`))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Connect-Protocol-Version", "1")
				resp = httptest.NewRecorder()
				handler.ServeHTTP(resp, req)

				raw, err := io.ReadAll(resp.Body)
				Expect(err).NotTo(HaveOccurred())
				body = string(raw)
			})

			It("should return HTTP 400 (INVALID_ARGUMENT)", func() {
				Expect(resp.Code).To(Equal(http.StatusBadRequest))
			})

			It("should name the unknown field in the error response", func() {
				Expect(body).To(ContainSubstring("item_uid"))
			})
		})
	})
})

var _ = Describe("BuildConnectHandler multi-protocol support (Connect, gRPC-Web, gRPC, reflection)", func() {
	var serverURL string

	BeforeEach(func() {
		connectServer := connect.NewServer()
		apiv1.RegisterChecklistServiceServer(
			vanguardgrpc.NewServiceRegistrar(connectServer),
			apiv1.UnimplementedChecklistServiceServer{},
		)
		ginRouter := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.NotFound(w, &http.Request{})
		})

		handler := bootstrap.BuildConnectHandler(connectServer, ginRouter)

		// Serve HTTP/1.1 + cleartext HTTP/2 (h2c), matching production servers.
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		protocols.SetUnencryptedHTTP2(true)

		ts := httptest.NewUnstartedServer(handler)
		ts.Config.Protocols = protocols
		ts.Start()
		DeferCleanup(ts.Close)
		serverURL = ts.URL
	})

	newH2CClient := func() *http.Client {
		protocols := new(http.Protocols)
		protocols.SetUnencryptedHTTP2(true)
		return &http.Client{
			Transport: &http.Transport{Protocols: protocols},
		}
	}

	Describe("gRPC-Web client", func() {
		var err error

		BeforeEach(func() {
			client := apiv1connect.NewChecklistServiceClient(
				connect.NewClient(connecthttp.NewTransport(http.DefaultClient, serverURL, connecthttp.WithGRPCWeb())),
			)
			_, err = client.GetChecklists(context.Background(), &apiv1.GetChecklistsRequest{Page: "p"})
		})

		It("should route to the service and return CodeUnimplemented (not 404)", func() {
			Expect(connect.CodeOf(err)).To(Equal(connect.CodeUnimplemented))
		})
	})

	Describe("gRPC client over h2c", func() {
		var err error

		BeforeEach(func() {
			client := apiv1connect.NewChecklistServiceClient(
				connect.NewClient(connecthttp.NewTransport(newH2CClient(), serverURL, connecthttp.WithGRPC())),
			)
			_, err = client.GetChecklists(context.Background(), &apiv1.GetChecklistsRequest{Page: "p"})
		})

		It("should route to the service and return CodeUnimplemented", func() {
			Expect(connect.CodeOf(err)).To(Equal(connect.CodeUnimplemented))
		})
	})

	Describe("gRPC server reflection over h2c", func() {
		var (
			services []string
			err      error
		)

		BeforeEach(func() {
			reflectClient := grpcreflect.NewClient(
				connect.NewClient(connecthttp.NewTransport(newH2CClient(), serverURL, connecthttp.WithGRPC())),
			)
			stream := reflectClient.NewStream(context.Background())
			DeferCleanup(func() { _ = stream.Close() })

			names, listErr := stream.ListServices()
			err = listErr
			for _, n := range names {
				services = append(services, string(n))
			}
		})

		It("should succeed without error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should advertise the registered ChecklistService", func() {
			Expect(services).To(ContainElement("api.v1.ChecklistService"))
		})
	})
})

func serviceFromProcedure(procedure string) string {
	trimmed := strings.TrimPrefix(procedure, "/")
	if idx := strings.IndexByte(trimmed, '/'); idx >= 0 {
		return trimmed[:idx]
	}
	return trimmed
}

// registeredServiceNames returns the sorted set of fully-qualified service names
// registered on srv, excluding reflection and health meta-services.
func registeredServiceNames(srv *connect.Server) []string {
	seen := map[string]struct{}{}
	for spec := range srv.Specs() {
		name := serviceFromProcedure(spec.Procedure)
		if strings.HasPrefix(name, "grpc.reflection.") || strings.HasPrefix(name, "grpc.health.") {
			continue
		}
		seen[name] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
