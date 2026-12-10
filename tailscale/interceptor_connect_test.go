//revive:disable:dot-imports
package tailscale_test

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/tailscale"
)

type stubConnectResolver struct {
	identity   tailscale.IdentityValue
	err        error
	calledAddr string
}

func (r *stubConnectResolver) WhoIs(_ context.Context, addr string) (tailscale.IdentityValue, error) {
	r.calledAddr = addr
	return r.identity, r.err
}

var _ = Describe("ConnectIdentityInterceptor", func() {
	Describe("constructor validation", func() {
		When("logger is nil", func() {
			var err error

			BeforeEach(func() {
				_, err = tailscale.ConnectIdentityInterceptor(nil, nil)
			})

			It("should return an error", func() {
				Expect(err).To(MatchError("logger is required"))
			})
		})
	})

	Describe("resolving identity on Connect calls", func() {
		invoke := func(resolver tailscale.IdentityResolver, info *connect.CallInfo) (tailscale.IdentityValue, error) {
			interceptor, err := tailscale.ConnectIdentityInterceptor(resolver, testLogger())
			Expect(err).NotTo(HaveOccurred())

			var captured tailscale.IdentityValue
			srv := connect.NewServer(interceptor)
			srv.Register(connect.Method{
				Spec: connect.Spec{
					StreamType: connect.StreamTypeUnary,
					Procedure:  "/test.Svc/Ping",
				},
				Handler: func(ctx context.Context, _ connect.Spec, _ connect.ServerStream) error {
					captured = tailscale.IdentityFromContext(ctx)
					return nil
				},
			})

			callErr := srv.Call(context.Background(), "/test.Svc/Ping", info, nil)
			return captured, callErr
		}

		When("Tailscale-User-Login and Tailscale-User-Name headers are present", func() {
			var (
				captured tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				info := &connect.CallInfo{}
				info.RequestHeader().Set("Tailscale-User-Login", "alice@example.com")
				info.RequestHeader().Set("Tailscale-User-Name", "Alice")
				captured, err = invoke(nil, info)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should populate LoginName from header", func() {
				Expect(captured.LoginName()).To(Equal("alice@example.com"))
			})

			It("should populate DisplayName from header", func() {
				Expect(captured.DisplayName()).To(Equal("Alice"))
			})

			It("should not mark identity as agent", func() {
				Expect(captured.IsAgent()).To(BeFalse())
			})
		})

		When("headers are absent and WhoIs succeeds using PeerAddr", func() {
			var (
				resolver *stubConnectResolver
				captured tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				resolver = &stubConnectResolver{
					identity: tailscale.NewIdentity("bob@example.com", "Bob", "bob-laptop"),
				}
				info := &connect.CallInfo{PeerAddr: "100.64.0.10:54321"}
				captured, err = invoke(resolver, info)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should pass PeerAddr to WhoIs", func() {
				Expect(resolver.calledAddr).To(Equal("100.64.0.10:54321"))
			})

			It("should use the WhoIs identity", func() {
				Expect(captured.LoginName()).To(Equal("bob@example.com"))
				Expect(captured.NodeName()).To(Equal("bob-laptop"))
			})
		})

		When("WhoIs returns an error", func() {
			var (
				captured tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				resolver := &stubConnectResolver{
					identity: tailscale.Anonymous,
					err:      errors.New("tailscaled unavailable"),
				}
				info := &connect.CallInfo{PeerAddr: "100.64.0.10:54321"}
				captured, err = invoke(resolver, info)
			})

			It("should continue without failing the RPC", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should fall back to Anonymous", func() {
				Expect(captured.IsAnonymous()).To(BeTrue())
			})
		})

		When("x-wiki-is-agent header is true", func() {
			var (
				captured tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				info := &connect.CallInfo{}
				info.RequestHeader().Set("Tailscale-User-Login", "alice@example.com")
				info.RequestHeader().Set(tailscale.WikiIsAgentHeader, "TRUE")
				captured, err = invoke(nil, info)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should mark the identity as agent", func() {
				Expect(captured.IsAgent()).To(BeTrue())
			})

			It("should preserve the login name", func() {
				Expect(captured.LoginName()).To(Equal("alice@example.com"))
			})
		})

		When("x-wiki-is-agent header is false", func() {
			var (
				captured tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				info := &connect.CallInfo{}
				info.RequestHeader().Set(tailscale.WikiIsAgentHeader, "false")
				captured, err = invoke(nil, info)
			})

			It("should not mark identity as agent", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(captured.IsAgent()).To(BeFalse())
			})
		})

		When("no CallInfo is present on context", func() {
			var (
				captured tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				interceptor, iErr := tailscale.ConnectIdentityInterceptor(nil, testLogger())
				Expect(iErr).NotTo(HaveOccurred())
				wrapped := interceptor(func(ctx context.Context, _ connect.Spec, _ connect.ServerStream) error {
					captured = tailscale.IdentityFromContext(ctx)
					return nil
				})
				err = wrapped(context.Background(), connect.Spec{Procedure: "/test.Svc/Ping"}, nil)
			})

			It("should fall back to Anonymous", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(captured.IsAnonymous()).To(BeTrue())
			})
		})
	})
})
