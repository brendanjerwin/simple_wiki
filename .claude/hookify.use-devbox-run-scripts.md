---
name: use-devbox-run-scripts
enabled: true
event: bash
action: warn
conditions:
  - field: command
    operator: regex_match
    pattern: ^(go\s+test|go\s+build|go\s+generate|go\s+vet|bun\s+(run\s+)?(test|build|lint|typecheck)|bun\s+run\s+storybook|eslint|revive|staticcheck|markdownlint|playwright\s+test|gh\s+workflow\s+run\s+deploy)
  - field: command
    operator: not_contains
    pattern: devbox
---

# Use Devbox + Nx Affected Scripts

This project uses Devbox scripts backed by **Nx affected** caching so you only run checks touched by your diff.

**Preferred fast commands (use first):**

| Instead of... | Use... |
| --- | --- |
| `go test ./...` | `devbox run affected:test` (or `devbox run go:test -- ./pkg/...`) |
| `go build` | `devbox run build:e2e` (or `devbox run build` for full release artifacts) |
| `go generate ./...` | `devbox run go:generate` |
| `go vet` / `revive` / `staticcheck` | `devbox run affected:lint` |
| `bun run test` | `devbox run affected:test` (or `devbox run fe:test -- <file.test.ts>`) |
| `eslint` / `bun run lint` | `devbox run affected:lint` |
| `bun run typecheck` | `devbox run affected:typecheck` |
| `markdownlint` | `devbox run affected:lint` (or `devbox run lint:md -- <file.md>`) |
| `playwright test` | `devbox run affected:e2e` (or `devbox run e2e:test -- tests/<spec>.spec.ts`) |
| `bun run storybook` | `devbox run storybook` |
| `gh workflow run deploy.yml` | `devbox run deploy` |

**Pre-push validation:** `./scripts/verify_before_push.sh` (or `devbox run affected`).

**Reminder:** Always put `--` before script arguments (e.g. `devbox run go:test -- ./pkg/...`), and use `devbox run -- <cmd>` (never `devbox shell -- <cmd>`) for ad-hoc commands.
