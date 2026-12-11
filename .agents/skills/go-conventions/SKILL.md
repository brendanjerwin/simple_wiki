---
name: go-conventions
description: >-
  Go architecture, naming, dependency injection, code generation, and
  OpenTelemetry observability conventions for simple_wiki. Use when designing,
  writing, or refactoring Go packages, interfaces, constructors, or adding
  metrics and traces. Do not use for Go error wrapping or test structure (use
  `error-handling` and `testing-conventions`).
---

# Go Architecture and Conventions

## Idioms, Types, and Dependencies

- Write modern, idiomatic Go and apply the Boy Scout Rule when touching existing code.
- **Type clarity:** Use `any` instead of `interface{}` (enforced by revive and opengrep `go.no-interface-empty`).
- **Inversion of Control:** Define small `*-er` interfaces for dependencies rather than coupling to concrete types.
- **Code generation:** Use `go:generate` via `devbox run go:generate`. Always **commit generated files** so contributors and CI can build and test without regenerating locally.

## Avoid Parameter Objects and Config Structs

Do not bundle unrelated parameters into `Options`, `Config`, `Settings`, or `Dependencies` structs — they grow into implicit global bags that couple unrelated concerns. Pass explicit parameters instead; if a function needs too many parameters, split it into smaller focused functions.

```go
// Bad: unrelated concerns accumulated in an Options bag
type Options struct {
    Host    string
    Port    int
    Debug   bool
    Timeout time.Duration
}
func SetupServer(opts Options) { /* ... */ }

// Good: explicit, focused parameters
func SetupServer(host string, port int) { /* ... */ }
func SetupServerWithTLS(host string, port int, tlsPort int, tlsConfig *tls.Config) { /* ... */ }
```

## Avoid Meaningless Names

Avoid vague suffixes like `Manager`, `Handler`, `Processor`, `Service`, `Util`, or `Helper` unless they genuinely name the exact responsibility.

| Bad (Vague) | Good (Specific) |
| --- | --- |
| `PageManager` | `PageReaderMutator` |
| `DataProcessor` | `DataValidator` |
| `RequestHandler` | `RequestRouter` |
| `UserService` | `UserAuthenticator` |

## Package-Specific Architectural Invariants (Enforced by Opengrep)

- **Page writes (`server/`):** Always write wiki `.md` files through `*pagestore.Store` so per-page locking and write-side canonicalization run (`go.no-md-write-outside-pagestore`).
- **Connector engine RPCs (`internal/connectors/engine/`):** Always wrap `ctx` with `e.withRPCDeadline` before invoking `e.adapter.*` I/O primitives (`go.engine-adapter-call-needs-deadline`).
- **Connector routing (`internal/grpc/api/v1/connector_service.go`):** Route through `connectorFor` rather than switching on `connector_kind` (`go.connector-service-no-request-kind-switch`).

## Observability (OpenTelemetry)

See `docs/adrs/0007-observability-architecture.md` and `internal/observability/doc.go` for full architecture details.

### Metrics

Create metric instruments with `observability.Meter("simple_wiki/<component>")` and explicit units:

```go
meter := observability.Meter("simple_wiki/yourcomponent")
requestCounter, err := meter.Int64Counter(
    "yourcomponent_requests_total",
    metric.WithDescription("Total number of requests"),
    metric.WithUnit("{request}"),
)
```

### Traces

Create spans with `observability.Tracer("simple_wiki/<component>")`:

```go
tracer := observability.Tracer("simple_wiki/yourcomponent")
ctx, span := tracer.Start(ctx, "operation-name")
defer span.End()
```
