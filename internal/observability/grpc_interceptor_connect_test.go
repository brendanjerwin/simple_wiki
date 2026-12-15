//revive:disable:dot-imports
package observability_test

import (
	"context"

	"connectrpc.com/connect/v2"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/brendanjerwin/simple_wiki/internal/observability"
)

var _ = Describe("GRPCInstrumentation.ConnectServerInterceptor", func() {
	var (
		counter     *mockGRPCCounter
		interceptor connect.ServerInterceptor
	)

	BeforeEach(func() {
		metrics, err := observability.NewGRPCMetrics()
		Expect(err).NotTo(HaveOccurred())
		counter = &mockGRPCCounter{}
		instrumentation := observability.NewGRPCInstrumentation(metrics, counter)
		interceptor = instrumentation.ConnectServerInterceptor()
	})

	When("a unary RPC succeeds", func() {
		var err error

		BeforeEach(func() {
			wrapped := interceptor(func(_ context.Context, _ connect.Spec, _ connect.ServerStream) error {
				return nil
			})
			err = wrapped(context.Background(), connect.Spec{
				StreamType: connect.StreamTypeUnary,
				Procedure:  "/api.v1.SystemInfoService/GetVersion",
			}, nil)
		})

		It("should return nil", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should increment the request counter", func() {
			Expect(counter.grpcRequests).To(Equal(1))
		})

		It("should not increment the error counter", func() {
			Expect(counter.grpcErrors).To(Equal(0))
		})
	})

	When("a unary RPC returns a gRPC status error", func() {
		var err error

		BeforeEach(func() {
			wrapped := interceptor(func(_ context.Context, _ connect.Spec, _ connect.ServerStream) error {
				return status.Error(codes.InvalidArgument, "bad input")
			})
			err = wrapped(context.Background(), connect.Spec{
				StreamType: connect.StreamTypeUnary,
				Procedure:  "/api.v1.ChecklistService/AddItem",
			}, nil)
		})

		It("should propagate the error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should increment the request counter", func() {
			Expect(counter.grpcRequests).To(Equal(1))
		})

		It("should increment the error counter", func() {
			Expect(counter.grpcErrors).To(Equal(1))
		})
	})

	When("a streaming RPC returns a Connect error", func() {
		var err error

		BeforeEach(func() {
			wrapped := interceptor(func(_ context.Context, _ connect.Spec, _ connect.ServerStream) error {
				return connect.NewError(connect.CodePermissionDenied, "denied")
			})
			err = wrapped(context.Background(), connect.Spec{
				StreamType: connect.StreamTypeServer,
				Procedure:  "/api.v1.PageAppService/WatchPageApp",
			}, nil)
		})

		It("should propagate the Connect error", func() {
			Expect(connect.CodeOf(err)).To(Equal(connect.CodePermissionDenied))
		})

		It("should increment the request counter", func() {
			Expect(counter.grpcRequests).To(Equal(1))
		})

		It("should increment the error counter", func() {
			Expect(counter.grpcErrors).To(Equal(1))
		})
	})
})
