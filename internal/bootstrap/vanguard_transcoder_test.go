package bootstrap_test

import (
	"net/http"
	"net/http/httptest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/vanguard/vanguardgrpc"
	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/bootstrap"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("BuildConnectHandler", func() {
	var connectServer *connect.Server
	var ginRouter http.Handler

	BeforeEach(func() {
		connectServer = connect.NewServer()
		registrar := vanguardgrpc.NewServiceRegistrar(connectServer)
		apiv1.RegisterFileStorageServiceServer(registrar, apiv1.UnimplementedFileStorageServiceServer{})
		apiv1.RegisterFrontmatterServer(registrar, apiv1.UnimplementedFrontmatterServer{})
		apiv1.RegisterInventoryManagementServiceServer(registrar, apiv1.UnimplementedInventoryManagementServiceServer{})
		apiv1.RegisterPageImportServiceServer(registrar, apiv1.UnimplementedPageImportServiceServer{})
		apiv1.RegisterPageManagementServiceServer(registrar, apiv1.UnimplementedPageManagementServiceServer{})
		apiv1.RegisterSearchServiceServer(registrar, apiv1.UnimplementedSearchServiceServer{})
		apiv1.RegisterSystemInfoServiceServer(registrar, apiv1.UnimplementedSystemInfoServiceServer{})

		ginRouter = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
	})

	It("should create a non-nil handler", func() {
		handler := bootstrap.BuildConnectHandler(connectServer, ginRouter)

		Expect(handler).NotTo(BeNil())
	})

	When("receiving a reflection request", func() {
		var ginFallbackCalled bool

		BeforeEach(func() {
			ginFallbackCalled = false
			trackingRouter := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ginFallbackCalled = true
				w.WriteHeader(http.StatusOK)
			})

			handler := bootstrap.BuildConnectHandler(connectServer, trackingRouter)

			req := httptest.NewRequest(http.MethodPost, "/grpc.reflection.v1.ServerReflection/ServerReflectionInfo", nil)
			req.Header.Set("Content-Type", "application/proto")
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
		})

		It("should not fall through to the gin router", func() {
			Expect(ginFallbackCalled).To(BeFalse())
		})
	})

	When("receiving a non-RPC request", func() {
		var fallbackCalled bool
		var resp *httptest.ResponseRecorder

		BeforeEach(func() {
			fallbackCalled = false
			fallbackRouter := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fallbackCalled = true
				w.WriteHeader(http.StatusOK)
			})

			handler := bootstrap.BuildConnectHandler(connectServer, fallbackRouter)

			req := httptest.NewRequest(http.MethodGet, "/some/page", nil)
			resp = httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
		})

		It("should fall through to the gin router", func() {
			Expect(fallbackCalled).To(BeTrue())
		})

		It("should return 200", func() {
			Expect(resp.Code).To(Equal(http.StatusOK))
		})
	})
})
