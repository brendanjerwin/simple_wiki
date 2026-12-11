---
name: error-handling
description: >-
  Go and TypeScript error-handling architecture, wrapping, boundary handling,
  no-panic policy, selective exception handling, and UI error propagation rules.
  Use when writing, refactoring, or debugging error paths, HTTP/gRPC boundaries,
  Go constructors, or TypeScript/Lit error states.
---

# Error Handling Conventions

## Go Error Handling

### 1. In Functions (Service / Repo): Wrap and Return

Wrap with `%w` to preserve the error chain and add context. **Never log** inside non-boundary functions (enforced by opengrep `go.error-wrapped-with-percent-v` and `go.handler-returns-nil-after-error-logged`):

```go
return fmt.Errorf("reading frontmatter for %s: %w", page, err)
```

### 2. At Boundaries (`main`, HTTP / gRPC Handlers): Check, Act, Log Once

- **Sentinel errors:** `if errors.Is(err, ErrNotFound) { ... }`
- **Typed errors:** `if errors.As(err, &myErr) { ... }` (always pass `&target` — enforced by opengrep `go.errors-As-without-target-pointer`)
- **Log once at the boundary** with `%v` to emit the full wrapped chain: `log.Printf("error: %v", err)`.
- **Do not discard errors with `_ =`:** Enforced by opengrep `go.error-discarded-with-blank-identifier` (outside `_ = x.Close()`). Genuine best-effort cleanups require `// nosemgrep: go.error-discarded-with-blank-identifier` with a justification.

### 3. No Panics and No `recover()`

- **Never call `panic()` in library, service, or handler code** (enforced by opengrep `go.no-bare-panic`). Functions and constructors that validate dependencies must return `(*T, error)` instead of panicking.
- **Allowed exceptions:**
  1. Truly unrecoverable startup failures in `main.go` (or CLI tools under `tools/`).
  2. Internal programming-bug invariant assertions explicitly annotated with `// INVARIANT ASSERTION:`:

```go
// INVARIANT ASSERTION: Caller must hold c.mu.
if c.mu.TryLock() {
    c.mu.Unlock()
    panic("function called without holding mu lock - programming bug")
}
```

- **Never use `recover()` to hide panics** (enforced by opengrep `go.no-recover`). Prevent panics defensively (e.g., nil checks, precondition validation) so bugs crash loudly during development.

### 4. Do Not Obfuscate Errors

Inspect the returned error instead of mapping all failures to a generic guess (and inspect HTTP response bodies rather than classifying by status code alone — see opengrep `go.error-classified-by-status-code-only`):

```go
// Bad: assumes every error means NotFound
if err != nil {
    return nil, status.Errorf(codes.NotFound, "page not found: %s", req.Page)
}

// Good: discriminate expected errors from internal failures
if err != nil {
    if os.IsNotExist(err) {
        return nil, status.Errorf(codes.NotFound, "page not found: %s", req.Page)
    }
    return nil, status.Errorf(codes.Internal, "failed to read frontmatter: %v", err)
}
```

## Cross-Language Error Guidelines

### 1. Explicit Error State and Input Validation

- **Set error-path state explicitly:** Even when a variable defaults to `false` or empty, assign it explicitly on the error branch (`success = false`) so both paths are unambiguous.
- **Fix invalid parameters at the receiver too:** When fixing a bug caused by an invalid caller argument, also add defensive input validation in the receiving function/method so invalid inputs fail clearly for future callers.

### 2. Never Branch Logic on Error Messages

Error messages are for humans and may change. In both Go and TypeScript, branch on sentinel errors (`errors.Is`), typed errors (`errors.As`), or structured error codes (`ConnectError` + `Code`) — never string matching on `.Error()` / `.message`:

```typescript
import { ConnectError, Code } from "@connectrpc/connect";

if (err instanceof ConnectError) {
  switch (err.code) {
    case Code.Unavailable: /* ... */ break;
    case Code.PermissionDenied: /* ... */ break;
  }
}
```

### 3. Never Hide Broken Functionality

- **No misleading fallback data or fake placeholders:** Never return fake values like `"Unknown"` or `"Invalid date"` when data is invalid or services fail. Return explicit errors or appropriate empty/zero/`nil` values where absence is legitimate. UI components should remain blank or display clear error states rather than fallback data that looks like real data.
- **Avoid nullable function parameters (`param?: Type`):** Require valid inputs inside helpers and handle null/undefined checks at the call site.
- **Fail fast on uninitialized components:** Throw an explicit error if required component inputs (e.g., `this.augmentedError`) are missing rather than rendering fallback icons or text.
- **Do not sprinkle default fallbacks throughout the system:** Enforce proper initialization so misconfiguration surfaces immediately.

## TypeScript and Frontend Error Handling

### 1. Selective Exception Handling

Only catch exceptions you can meaningfully handle or recover from. All unrecoverable errors must bubble up to the **Global Error Handler** (which displays the kernel-panic screen and offers restart).

| Catch | Do Not Catch |
| --- | --- |
| User feedback + retry mechanism | Just logging (`console.error`) without UX feedback |
| Graceful degradation of non-critical UX | Hiding programming bugs |
| Automatic recovery | Catching when no meaningful recovery exists |

### 2. Keep Errors as Objects Until the UI Edge

- **Never just log errors** (enforced by opengrep `ts.no-console-error-only`): `console.error` / `console.warn` alone hides failures from users. For cleanup paths where UI feedback is impossible, let errors propagate or handle silently without console-logging compromises.
- **Never invent opaque error strings** (enforced by opengrep `ts.no-opaque-catch-error-strings`): Do not write `this.error = "Search failed"`. Preserve the original error.
- **Type component error properties as `AugmentedError | null` (or `Error | null`), never `string`** (enforced by ESLint `no-string-error-on-litelement` and opengrep `ts.no-string-error-property`):

```typescript
@state()
declare error: AugmentedError | null;

async loadData(): Promise<void> {
  try {
    this.loading = true;
    this.error = null;
    await this.client.getData();
  } catch (err: unknown) {
    this.error = AugmentErrorService.augmentError(err, "load data");
  } finally {
    this.loading = false;
  }
}

render() {
  return html`<error-display .augmentedError=${this.error}></error-display>`;
}
```

For lower-level helpers not using `AugmentedError`, preserve `Error | null` (`err instanceof Error ? err : new Error(String(err))`) and extract `.message` only inside templates.
