---
name: testing-conventions
description: >-
  Project TDD workflow and testing conventions for Go (Ginkgo/Gomega), frontend
  TypeScript (web-test-runner, Lit fixtures, Sinon), and Playwright E2E specs.
  Use when writing, modifying, debugging, or reviewing any test file (`*_test.go`,
  `*.test.ts`, `e2e/tests/*.spec.ts`), or when planning test structure. Do not use
  for Storybook visual stories (use `frontend-lit-storybook`).
---

# Testing Conventions

## Core Rules

- **Never remove or skip tests without asking the user first.** Prefer fixing the underlying code or abstracting it for testability rather than deleting or skipping failing tests.
- **Always run tests via Devbox scripts and default to Nx affected commands** (never raw `go test`, `bun`, `bunx`, `npx`, or `playwright`):
  - Inspect affected targets: `devbox run affected:plan` (or `devbox run nx -- graph`)
  - Run all affected checks (lint, typecheck, unit, E2E — cached & parallel): `devbox run affected` or `./scripts/verify_before_push.sh [base_ref]` (set `WVP_FULL_E2E=1` for all 16 E2E slices or `WVP_FULL=1` for full workspace)
  - Individual affected phases: `devbox run affected:lint`, `devbox run affected:typecheck`, `devbox run affected:test`, `devbox run affected:e2e`
  - Go (scoped or full): `devbox run go:test -- ./server/...` or `devbox run go:test`
  - Frontend (single file, `static/js/` prefix optional, or full — runs concurrently in isolated Chrome BrowserContexts): `devbox run fe:test -- web-components/error-display.test.ts` or `devbox run fe:test`
  - E2E (affected, single slice, single spec, or full 16 slices in parallel): `devbox run affected:e2e`, `devbox run nx -- run simple-wiki-e2e-tests:<slice>`, `devbox run e2e:test -- tests/page-chat-panel.spec.ts`, or `devbox run e2e:test`
  - Find E2E specs for a component: `grep -rl 'wiki-checklist' e2e/tests/*.spec.ts`
- **Document new patterns:** When you discover an important project testing principle, add it to this skill.

## TDD Workflow (Skeleton -> Red -> Green -> Refactor)

When adding any new function, method, or component:

1. **Skeleton:** Add the signature with a no-op implementation so callers compile.
2. **Red:** Write a failing test defining the desired behavior and confirm it fails.
3. **Green:** Write the minimal implementation to make the test pass.
4. **Refactor:** Clean up while keeping tests green.

```go
// 1. Skeleton
func Sum(a, b int) int { return 0 }

// 2. Red (in sum_test.go)
Describe("Sum", func() {
    When("adding two integers", func() {
        var result int

        BeforeEach(func() {
            result = Sum(2, 3)
        })

        It("should return their sum", func() {
            Expect(result).To(Equal(5))
        })
    })
})

// 3. Green
func Sum(a, b int) int { return a + b }
```

## Context-Specification Structure (Go and TypeScript)

- **Go:** Prefer Ginkgo/Gomega. Include a blank line between all `Describe`, `When`, `BeforeEach`, and `It` blocks.
- **Nesting:** Start with `Describe`/`describe` for the unit or component, then nest `When` (Go) or `describe("when ...")` (TS) for scenarios. Do not use `context` blocks. Everything except basic `It("should exist")` belongs inside scenario blocks.
- **Use "when" only for scenarios/conditions, never in `it` descriptions or for features:**
  - Bad: `it("should close when clicking outside", ...)`
  - Bad: `describe("when preserving original error stack", ...)` (describes a feature, not a condition)
  - Good: `describe("when clicking outside", () => { ... it("should close the popover", ...) })`
  - Good: `describe("when the source Error has a stack", ...)` / `describe("delegating to original error properties", ...)`

## Strict Assertion Hygiene

- **No actions or setup in `It`/`it` blocks** (enforced by opengrep `go.no-actions-in-ginkgo-it` and `ts.no-actions-in-it-blocks`): Put all **Arrange** and **Act** in `BeforeEach`/`beforeEach`. `It`/`it` blocks contain **Assert** only so context is reusable across assertions.
- **Capture derived test data in `BeforeEach`:** Capture outputs like `logBuffer.String()` or response bodies in `BeforeEach` right after the action into an outer-scoped variable, not inside `It`.
- **One behavior per `It`/`it`:** If a test description contains `"and"`, split it into separate `It`/`it` blocks sharing the same `BeforeEach`.
- **Keep `It`/`it` descriptions terse:** Do not restate the `describe`/`When` context in `it(...)` (e.g., inside `describe("when handling rejection events")`, write `it("should not throw")` rather than `it("should handle rejection events without throwing")`).
- **Specific error assertions** (enforced by opengrep `go.no-bare-haveoccurred`): Assert the specific error type or message (`Expect(err).To(MatchError("..."))` / `errors.Is`), never bare `Expect(err).To(HaveOccurred())`.

```go
Describe("a component", func() {
    When("action is performed", func() {
        var (
            logOutput string
            err       error
        )

        BeforeEach(func() {
            err = component.DoSomething()
            logOutput = logBuffer.String()
        })

        It("should not return an error", func() {
            Expect(err).NotTo(HaveOccurred())
        })

        It("should log the result", func() {
            Expect(logOutput).To(ContainSubstring("completed"))
        })
    })
})
```

## Frontend TypeScript & Async Testing

Frontend tests live alongside source files as `*.test.ts` under `static/js/` and run via `web-test-runner`.

### 1. Stub Network and API Calls

Prevent test hangs from `connectedCallback` fetches by stubbing with `sinon` before creating the fixture, and always restore in `afterEach`:

```typescript
import { stub, SinonStub } from "sinon";

describe("MyComponent", () => {
  let fetchStub: SinonStub;

  beforeEach(async () => {
    fetchStub = stub(window, "fetch");
    fetchStub.resolves(new Response(JSON.stringify({ id: 1, name: "Test" })));
    el = await fixture(html`<my-component></my-component>`);
  });

  afterEach(() => {
    fetchStub.restore();
  });
});
```

### 2. Control Time with Fake Timers

Never sleep in real time for `setTimeout`/`setInterval`. Use `sinon.useFakeTimers()`, advance with `await clock.tickAsync(ms)`, and always `clock.restore()` in `afterEach`.

### 3. Explicit Async Setup Timeouts (`Promise.race`)

When debugging hanging fixtures, race setup against an explicit timeout helper:

```typescript
function timeout(ms: number, message: string): Promise<never> {
  return new Promise((_, reject) => setTimeout(() => reject(new Error(message)), ms));
}

beforeEach(async () => {
  el = await Promise.race([
    fixture(html`<frontmatter-editor-dialog></frontmatter-editor-dialog>`),
    timeout(3000, "Component fixture timed out"),
  ]);
});
```

### 4. Web Component Coverage Rules

- **Event handler wiring tests:** For components that add/remove DOM or window listeners in `connectedCallback`/`disconnectedCallback`, spy on `addEventListener` and `removeEventListener` to verify the exact event name and bound handler reference (prevents leaks).
- **Test user-facing behavior end to end:** Verify observable user outcomes (e.g., results view becomes visible), not only internal state mutations.
- **No CSS-only testing:** Do not assert `getComputedStyle(el).property` unless verifying functional behavior (e.g., visibility toggling).
- **Avoid double-entry testing:** Don't assert static declarations that merely mirror code; assert behavior that depends on those values (e.g., `getIconString(augmented.icon)` rather than just echoing an enum assignment).

## Playwright E2E Testing

- E2E specs live in `e2e/tests/*.spec.ts` and are organized into **16 isolated, parallelizable feature slices** in `tools/nx-plugin/slices.ts` (each with its own port and `SW_E2E_DATA_DIR`). Whenever you add a new `.spec.ts` file, **register it in `tools/nx-plugin/slices.ts`** and verify `devbox run -- bun test tools/nx-plugin`.
- Read the relevant spec **before** changing any component it tests — component interaction invariants (serial `beforeAll`, test seeding, focus restoration) are documented in the specs themselves.
- Default to `devbox run affected:e2e` or a single slice (`devbox run nx -- run simple-wiki-e2e-tests:<slice>`) or spec (`devbox run e2e:test -- tests/<spec>.spec.ts`). When running in a concurrent worktree, pass `SW_E2E_PORT=<port> SW_E2E_DATA_DIR=test-data-<branch>` so worktrees never collide on `:8090`.
- If an untouched spec fails, rerun it in isolation before concluding your change caused it. Never push with a failing touched spec — fix it, or if explicitly approved by the user, mark the skip with a tracking issue number in the commit message.
