//revive:disable:dot-imports
package bootstrap

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/jcelliott/lumber"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("buildConnectInterceptors", func() {
	When("test identity metadata is trusted without a Tailscale resolver", func() {
		var (
			capturedIdentity tailscale.IdentityValue
			err              error
		)

		BeforeEach(func() {
			loggingInterceptor := func(next connect.ServerFunc) connect.ServerFunc {
				return next
			}
			interceptors, buildErr := buildConnectInterceptors(
				nil, identityMetadataOptions{TrustMetadata: true}, loggingInterceptor, nil, lumber.NewConsoleLogger(lumber.WARN),
			)
			Expect(buildErr).NotTo(HaveOccurred())
			Expect(interceptors).To(HaveLen(3))

			info := &connect.CallInfo{}
			info.RequestHeader().Set("tailscale-user-login", "e2e@example.com")
			info.RequestHeader().Set("tailscale-user-name", "E2E User")

			srv := connect.NewServer(interceptors...)
			srv.Register(connect.Method{
				Spec: connect.Spec{
					StreamType: connect.StreamTypeUnary,
					Procedure:  "/test.Svc/Ping",
				},
				Handler: func(ctx context.Context, _ connect.Spec, _ connect.ServerStream) error {
					capturedIdentity = tailscale.IdentityFromContext(ctx)
					return nil
				},
			})

			err = srv.Call(context.Background(), "/test.Svc/Ping", info, nil)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should extract identity from request headers", func() {
			Expect(capturedIdentity.IsAnonymous()).To(BeFalse())
			Expect(capturedIdentity.LoginName()).To(Equal("e2e@example.com"))
		})
	})

	When("test identity metadata is not trusted and there is no Tailscale resolver", func() {
		var interceptors []connect.ServerInterceptor

		BeforeEach(func() {
			loggingInterceptor := func(next connect.ServerFunc) connect.ServerFunc {
				return next
			}
			var err error
			interceptors, err = buildConnectInterceptors(
				nil, identityMetadataOptions{}, loggingInterceptor, nil, lumber.NewConsoleLogger(lumber.WARN),
			)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should only install instrumentation and logging", func() {
			Expect(interceptors).To(HaveLen(2))
		})
	})
})
