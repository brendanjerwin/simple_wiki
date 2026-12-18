//revive:disable:dot-imports
package v1_test

import (
	"context"

	"connectrpc.com/connect/v2"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/brendanjerwin/simple_wiki/tailscale"
)

var _ = Describe("ConnectLoggingInterceptor", func() {
	var interceptor connect.ServerInterceptor

	BeforeEach(func() {
		srv := mustNewServer(nil, nil, nil)
		interceptor = srv.ConnectLoggingInterceptor()
	})

	When("a unary RPC succeeds with an authenticated identity", func() {
		var (
			called bool
			err    error
		)

		BeforeEach(func() {
			called = false
			wrapped := interceptor(func(_ context.Context, _ connect.Spec, _ connect.ServerStream) error {
				called = true
				return nil
			})
			ctx := tailscale.ContextWithIdentity(context.Background(), tailscale.NewIdentity("alice@example.com", "Alice", ""))
			err = wrapped(ctx, connect.Spec{
				StreamType: connect.StreamTypeUnary,
				Procedure:  "/api.v1.SystemInfoService/GetVersion",
			}, nil)
		})

		It("should call next", func() {
			Expect(called).To(BeTrue())
		})

		It("should return nil", func() {
			Expect(err).NotTo(HaveOccurred())
		})
	})

	When("a unary RPC returns a gRPC status error", func() {
		var err error

		BeforeEach(func() {
			wrapped := interceptor(func(_ context.Context, _ connect.Spec, _ connect.ServerStream) error {
				return status.Error(codes.NotFound, "missing")
			})
			err = wrapped(context.Background(), connect.Spec{
				StreamType: connect.StreamTypeUnary,
				Procedure:  "/api.v1.PageManagementService/ReadPage",
			}, nil)
		})

		It("should return the original error", func() {
			Expect(status.Code(err)).To(Equal(codes.NotFound))
		})
	})

	When("a unary RPC returns a Connect error", func() {
		var err error

		BeforeEach(func() {
			wrapped := interceptor(func(_ context.Context, _ connect.Spec, _ connect.ServerStream) error {
				return connect.NewError(connect.CodeInvalidArgument, "bad arg")
			})
			err = wrapped(context.Background(), connect.Spec{
				StreamType: connect.StreamTypeUnary,
				Procedure:  "/api.v1.ChecklistService/AddItem",
			}, nil)
		})

		It("should return the Connect error", func() {
			Expect(connect.CodeOf(err)).To(Equal(connect.CodeInvalidArgument))
		})
	})

	When("handling a streaming RPC", func() {
		var (
			called bool
			err    error
		)

		BeforeEach(func() {
			called = false
			wrapped := interceptor(func(_ context.Context, _ connect.Spec, _ connect.ServerStream) error {
				called = true
				return nil
			})
			err = wrapped(context.Background(), connect.Spec{
				StreamType: connect.StreamTypeServer,
				Procedure:  "/api.v1.PageAppService/WatchPageApp",
			}, nil)
		})

		It("should pass straight through to next", func() {
			Expect(called).To(BeTrue())
			Expect(err).NotTo(HaveOccurred())
		})
	})
})
