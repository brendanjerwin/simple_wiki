package tailscale_test

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"

	"github.com/brendanjerwin/simple_wiki/tailscale"
)

// mockWhoIsQuerier implements WhoIsQuerier for testing.
type mockWhoIsQuerier struct {
	response *apitype.WhoIsResponse
	err      error
	called   bool
}

func (m *mockWhoIsQuerier) WhoIs(_ context.Context, _ string) (*apitype.WhoIsResponse, error) {
	m.called = true
	return m.response, m.err
}

var _ = Describe("LocalIdentityResolver", func() {
	Describe("NewIdentityResolver", func() {
		When("creating a new identity resolver", func() {
			var resolver *tailscale.LocalIdentityResolver

			BeforeEach(func() {
				resolver = tailscale.NewIdentityResolver(nil)
			})

			It("should not be nil", func() {
				Expect(resolver).NotTo(BeNil())
			})
		})
	})

	Describe("NewIdentityResolverWithClient", func() {
		When("creating with a custom client", func() {
			var resolver *tailscale.LocalIdentityResolver

			BeforeEach(func() {
				client := &mockWhoIsQuerier{}
				resolver = tailscale.NewIdentityResolverWithClient(client, nil)
			})

			It("should not be nil", func() {
				Expect(resolver).NotTo(BeNil())
			})
		})
	})

	Describe("WhoIs", func() {
		When("client returns an error", func() {
			var (
				resolver *tailscale.LocalIdentityResolver
				identity tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				client := &mockWhoIsQuerier{
					response: nil,
					err:      errors.New("connection refused"),
				}
				resolver = tailscale.NewIdentityResolverWithClient(client, nil)
				identity, err = resolver.WhoIs(context.Background(), "100.64.0.1:12345")
			})

			It("should return ErrTailscaleUnavailable", func() {
				Expect(err).To(MatchError(tailscale.ErrTailscaleUnavailable))
			})

			It("should return Anonymous identity", func() {
				Expect(identity.IsAnonymous()).To(BeTrue())
			})
		})

		When("client returns a valid response with user profile", func() {
			var (
				resolver *tailscale.LocalIdentityResolver
				identity tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				client := &mockWhoIsQuerier{
					response: &apitype.WhoIsResponse{
						UserProfile: &tailcfg.UserProfile{
							LoginName:   "user@example.com",
							DisplayName: "Test User",
						},
						Node: &tailcfg.Node{
							ComputedName: "my-laptop",
						},
					},
					err: nil,
				}
				resolver = tailscale.NewIdentityResolverWithClient(client, nil)
				identity, err = resolver.WhoIs(context.Background(), "100.64.0.1:12345")
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should not be anonymous", func() {
				Expect(identity.IsAnonymous()).To(BeFalse())
			})

			It("should have the correct login name", func() {
				Expect(identity.LoginName()).To(Equal("user@example.com"))
			})

			It("should have the correct display name", func() {
				Expect(identity.DisplayName()).To(Equal("Test User"))
			})

			It("should have the correct node name", func() {
				Expect(identity.NodeName()).To(Equal("my-laptop"))
			})
		})

		When("client returns response without user profile", func() {
			var (
				resolver *tailscale.LocalIdentityResolver
				identity tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				client := &mockWhoIsQuerier{
					response: &apitype.WhoIsResponse{
						UserProfile: nil,
						Node: &tailcfg.Node{
							ComputedName: "my-laptop",
						},
					},
					err: nil,
				}
				resolver = tailscale.NewIdentityResolverWithClient(client, nil)
				identity, err = resolver.WhoIs(context.Background(), "100.64.0.1:12345")
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return Anonymous identity", func() {
				Expect(identity.IsAnonymous()).To(BeTrue())
			})
		})

		When("client returns response without node", func() {
			var (
				resolver *tailscale.LocalIdentityResolver
				identity tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				client := &mockWhoIsQuerier{
					response: &apitype.WhoIsResponse{
						UserProfile: &tailcfg.UserProfile{
							LoginName:   "user@example.com",
							DisplayName: "Test User",
						},
						Node: nil,
					},
					err: nil,
				}
				resolver = tailscale.NewIdentityResolverWithClient(client, nil)
				identity, err = resolver.WhoIs(context.Background(), "100.64.0.1:12345")
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should not be anonymous", func() {
				Expect(identity.IsAnonymous()).To(BeFalse())
			})

			It("should have empty node name", func() {
				Expect(identity.NodeName()).To(BeEmpty())
			})

			It("should have the correct login name", func() {
				Expect(identity.LoginName()).To(Equal("user@example.com"))
			})
		})

		When("client returns empty response", func() {
			var (
				resolver *tailscale.LocalIdentityResolver
				identity tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				client := &mockWhoIsQuerier{
					response: &apitype.WhoIsResponse{},
					err:      nil,
				}
				resolver = tailscale.NewIdentityResolverWithClient(client, nil)
				identity, err = resolver.WhoIs(context.Background(), "100.64.0.1:12345")
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return Anonymous identity", func() {
				Expect(identity.IsAnonymous()).To(BeTrue())
			})
		})
	})

	Describe("agent-tag classification", func() {
		When("the responding node carries a configured agent tag", func() {
			var (
				resolver *tailscale.LocalIdentityResolver
				identity tailscale.IdentityValue
			)

			BeforeEach(func() {
				client := &mockWhoIsQuerier{
					response: &apitype.WhoIsResponse{
						UserProfile: &tailcfg.UserProfile{
							LoginName:   "user@example.com",
							DisplayName: "Test User",
						},
						Node: &tailcfg.Node{
							ComputedName: "agent-bot",
							Tags:         []string{"tag:agent"},
						},
					},
				}
				resolver = tailscale.NewIdentityResolverWithClient(client, []string{"tag:agent"})
				identity, _ = resolver.WhoIs(context.Background(), "100.64.0.1:12345")
			})

			It("should classify the identity as an agent", func() {
				Expect(identity.IsAgent()).To(BeTrue())
			})

			It("should preserve the login name", func() {
				Expect(identity.LoginName()).To(Equal("user@example.com"))
			})
		})

		When("the responding node has tags but none are configured as agent tags", func() {
			var (
				resolver *tailscale.LocalIdentityResolver
				identity tailscale.IdentityValue
			)

			BeforeEach(func() {
				client := &mockWhoIsQuerier{
					response: &apitype.WhoIsResponse{
						UserProfile: &tailcfg.UserProfile{
							LoginName:   "user@example.com",
							DisplayName: "Test User",
						},
						Node: &tailcfg.Node{
							ComputedName: "user-laptop",
							Tags:         []string{"tag:human"},
						},
					},
				}
				resolver = tailscale.NewIdentityResolverWithClient(client, []string{"tag:agent"})
				identity, _ = resolver.WhoIs(context.Background(), "100.64.0.1:12345")
			})

			It("should not classify the identity as an agent", func() {
				Expect(identity.IsAgent()).To(BeFalse())
			})
		})

		When("the resolver was constructed with an empty agent-tag set", func() {
			var (
				resolver *tailscale.LocalIdentityResolver
				identity tailscale.IdentityValue
			)

			BeforeEach(func() {
				client := &mockWhoIsQuerier{
					response: &apitype.WhoIsResponse{
						UserProfile: &tailcfg.UserProfile{
							LoginName:   "user@example.com",
							DisplayName: "Test User",
						},
						Node: &tailcfg.Node{
							ComputedName: "agent-bot",
							Tags:         []string{"tag:agent"},
						},
					},
				}
				resolver = tailscale.NewIdentityResolverWithClient(client, nil)
				identity, _ = resolver.WhoIs(context.Background(), "100.64.0.1:12345")
			})

			It("should not classify any identity as an agent", func() {
				Expect(identity.IsAgent()).To(BeFalse())
			})
		})

		When("multiple node tags overlap the configured agent-tag set", func() {
			var (
				resolver *tailscale.LocalIdentityResolver
				identity tailscale.IdentityValue
			)

			BeforeEach(func() {
				client := &mockWhoIsQuerier{
					response: &apitype.WhoIsResponse{
						UserProfile: &tailcfg.UserProfile{
							LoginName: "agent@example.com",
						},
						Node: &tailcfg.Node{
							ComputedName: "scheduler",
							Tags:         []string{"tag:scheduled", "tag:agent"},
						},
					},
				}
				resolver = tailscale.NewIdentityResolverWithClient(client, []string{"tag:agent", "tag:bot"})
				identity, _ = resolver.WhoIs(context.Background(), "100.64.0.1:12345")
			})

			It("should classify as agent on the first matching tag", func() {
				Expect(identity.IsAgent()).To(BeTrue())
			})
		})

		When("remoteAddr is an IPv4 loopback address", func() {
			var (
				client   *mockWhoIsQuerier
				identity tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				client = &mockWhoIsQuerier{
					err: errors.New("should not be called"),
				}
				resolver := tailscale.NewIdentityResolverWithClient(client, nil)
				identity, err = resolver.WhoIs(context.Background(), "127.0.0.1:12345")
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return Anonymous identity", func() {
				Expect(identity.IsAnonymous()).To(BeTrue())
			})

			It("should not call the underlying Tailscale client", func() {
				Expect(client.called).To(BeFalse())
			})
		})

		When("remoteAddr is an IPv6 loopback address", func() {
			var (
				client   *mockWhoIsQuerier
				identity tailscale.IdentityValue
				err      error
			)

			BeforeEach(func() {
				client = &mockWhoIsQuerier{
					err: errors.New("should not be called"),
				}
				resolver := tailscale.NewIdentityResolverWithClient(client, nil)
				identity, err = resolver.WhoIs(context.Background(), "[::1]:54321")
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should return Anonymous identity", func() {
				Expect(identity.IsAnonymous()).To(BeTrue())
			})

			It("should not call the underlying Tailscale client", func() {
				Expect(client.called).To(BeFalse())
			})
		})
	})

	Describe("interface compliance", func() {
		It("should implement IdentityResolver", func() {
			var _ tailscale.IdentityResolver = (*tailscale.LocalIdentityResolver)(nil)
		})
	})
})
