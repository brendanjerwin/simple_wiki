package tailscale

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/jcelliott/lumber"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// WikiIsAgentHeader is the gRPC metadata header a caller sets to assert
// it should be classified as an automated agent for attribution purposes.
// The value "true" (case-insensitive) marks the request as agent-driven.
// This is informational, not a security boundary — anonymous callers can
// set it freely. Used by wiki-cli (default-on, opt out via
// WIKI_CLI_HUMAN=1) and by any non-Tailscale automation that wants
// correct attribution.
const WikiIsAgentHeader = "x-wiki-is-agent"

// ConnectIdentityInterceptor creates a Connect v2 server interceptor that
// extracts Tailscale identity from request headers (Tailscale Serve/Funnel) or
// via WhoIs using the peer address. Works uniformly for unary and streaming RPCs.
func ConnectIdentityInterceptor(resolver IdentityResolver, logger *lumber.ConsoleLogger) (connect.ServerInterceptor, error) {
	if logger == nil {
		return nil, errors.New("logger is required")
	}

	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			ctx = resolveConnectIdentityToContext(ctx, resolver, logger)
			return next(ctx, spec, stream)
		}
	}, nil
}

// resolveConnectIdentityToContext extracts Tailscale identity from Connect
// server CallInfo headers or peer WhoIs and stores it on ctx.
func resolveConnectIdentityToContext(ctx context.Context, resolver IdentityResolver, logger *lumber.ConsoleLogger) context.Context {
	identity := Anonymous
	info, hasInfo := connect.CallInfoForServerContext(ctx)

	if hasInfo {
		reqHeader := info.RequestHeader()
		if loginName := reqHeader.Get("tailscale-user-login"); loginName != "" {
			displayName := reqHeader.Get("tailscale-user-name")
			identity = NewIdentity(loginName, displayName, "")
		}

		if identity.IsAnonymous() && resolver != nil && info.PeerAddr != "" {
			var err error
			identity, err = resolver.WhoIs(ctx, info.PeerAddr)
			if err != nil {
				logger.Debug("WhoIs lookup failed for RPC: %v", err)
			}
		}

		if assertsAgentHeader(reqHeader) {
			identity = upgradeToAgent(identity)
		}
	}

	return ContextWithIdentity(ctx, identity)
}

func assertsAgentHeader(header *connect.Header) bool {
	for _, v := range header.Values(WikiIsAgentHeader) {
		if strings.EqualFold(v, "true") {
			return true
		}
	}
	return false
}

// IdentityInterceptor creates a gRPC unary interceptor that extracts Tailscale identity.
// Identity is extracted from gRPC metadata (headers from Tailscale Serve) or via WhoIs.
// If identity cannot be resolved, the request continues with Anonymous identity (graceful fallback).
//
// The resolver parameter may be nil. When nil, only metadata-based identity extraction is attempted.
// This is useful when Tailscale Serve handles all requests, so WhoIs lookups are unnecessary.
func IdentityInterceptor(resolver IdentityResolver, logger *lumber.ConsoleLogger) (grpc.UnaryServerInterceptor, error) {
	if logger == nil {
		return nil, errors.New("logger is required")
	}

	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		ctx = resolveIdentityToContext(ctx, resolver, logger)
		return handler(ctx, req)
	}, nil
}

// IdentityStreamInterceptor creates a gRPC stream interceptor that extracts Tailscale identity.
// Identity is extracted from gRPC metadata (headers from Tailscale Serve) or via WhoIs.
// If identity cannot be resolved, the request continues with Anonymous identity (graceful fallback).
//
// The resolver parameter may be nil. When nil, only metadata-based identity extraction is attempted.
// This is useful when Tailscale Serve handles all requests, so WhoIs lookups are unnecessary.
func IdentityStreamInterceptor(resolver IdentityResolver, logger *lumber.ConsoleLogger) (grpc.StreamServerInterceptor, error) {
	if logger == nil {
		return nil, errors.New("logger is required")
	}

	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx := resolveIdentityToContext(ss.Context(), resolver, logger)
		wrappedStream := &serverStreamWithContext{
			ServerStream: ss,
			ctxFunc:      func() context.Context { return ctx },
		}
		return handler(srv, wrappedStream)
	}, nil
}

// serverStreamWithContext wraps a grpc.ServerStream to provide a custom context.
type serverStreamWithContext struct {
	grpc.ServerStream
	ctxFunc func() context.Context
}

// Context returns the wrapped context with identity.
func (s *serverStreamWithContext) Context() context.Context {
	return s.ctxFunc()
}

// resolveIdentityToContext extracts Tailscale identity and returns a context with it.
func resolveIdentityToContext(ctx context.Context, resolver IdentityResolver, logger *lumber.ConsoleLogger) context.Context {
	var identity = Anonymous

	// Method 1: Check gRPC metadata for Tailscale headers (set by Tailscale Serve/Funnel)
	//
	// Note: Tailscale Serve only provides Tailscale-User-Login and Tailscale-User-Name headers.
	// The node name is not available when using Tailscale Serve; NodeName will be empty.
	// To get the node name, the WhoIs fallback must be used (direct tailnet access).
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if loginNames := md.Get("tailscale-user-login"); len(loginNames) > 0 {
			var displayName string
			if names := md.Get("tailscale-user-name"); len(names) > 0 {
				displayName = names[0]
			}
			identity = NewIdentity(loginNames[0], displayName, "")
		}
	}

	// Method 2: Try WhoIs lookup (works for direct tailnet connections)
	if identity.IsAnonymous() && resolver != nil {
		p, ok := peer.FromContext(ctx)
		if ok && p.Addr != nil {
			var err error
			identity, err = resolver.WhoIs(ctx, p.Addr.String())
			if err != nil {
				logger.Debug("WhoIs lookup failed for gRPC: %v", err)
			}
		}
	}

	// Honor the x-wiki-is-agent self-claim header. This layers on top of
	// any identity already resolved — a tagged Tailscale node already has
	// IsAgent=true, but a regular Tailscale user (or an anonymous caller)
	// can also assert agent-ness for attribution purposes.
	if assertsAgent(ctx) {
		identity = upgradeToAgent(identity)
	}

	// Always store identity in context (Anonymous is valid)
	return ContextWithIdentity(ctx, identity)
}

// assertsAgent reports whether the request's incoming gRPC metadata
// includes a true-valued WikiIsAgentHeader.
func assertsAgent(ctx context.Context) bool {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return false
	}
	for _, v := range md.Get(WikiIsAgentHeader) {
		if strings.EqualFold(v, "true") {
			return true
		}
	}
	return false
}

// upgradeToAgent returns an identity that reports IsAgent() == true,
// preserving any name fields. If the input already reports IsAgent()
// it is returned unchanged.
func upgradeToAgent(id IdentityValue) IdentityValue {
	if id.IsAgent() {
		return id
	}
	return NewAgentIdentity(id.LoginName(), id.DisplayName(), id.NodeName())
}
