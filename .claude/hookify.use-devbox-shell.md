---
name: use-devbox-shell
enabled: true
event: bash
action: warn
conditions:
  - field: command
    operator: regex_match
    pattern: (^|&&\s*)(go|ginkgo|buf|bun|bunx|npm|npx|markdownlint|evans|grpcurl|revive|staticcheck|playwright)\s
  - field: command
    operator: not_contains
    pattern: devbox
---

# Direct Tool Invocation Detected

This project uses **devbox** to manage tool versions and **Nx affected** scripts to avoid running unrelated checks.

## 1. Prefer Nx affected scripts first (fastest, cached)

```bash
devbox run affected:plan       # See what your diff touches
devbox run affected:lint       # Only affected Go / FE / MD / Opengrep linters
devbox run affected:typecheck  # Only affected TS projects
devbox run affected:test       # Only affected Go + FE + extension unit tests
devbox run affected:e2e        # Only affected E2E slices
./scripts/verify_before_push.sh
```

## 2. Scoped Devbox scripts (always include `--` before arguments)

```bash
devbox run go:test -- ./internal/syspage/...
devbox run fe:test -- web-components/error-display.test.ts
devbox run e2e:test -- tests/page-chat-panel.spec.ts
devbox run lint:md -- AGENTS.md
```

## 3. Ad-hoc commands inside Devbox (use `devbox run --`, never `devbox shell --`)

```bash
devbox run -- go test ./internal/syspage/...
devbox run -- markdownlint AGENTS.md
devbox run -- bun install
```

Run `devbox run` to see all available scripts.
