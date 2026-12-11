# ADR 0018: Nx Polyglot Monorepo, Feature-Sliced E2E, and Build/Test Optimization

## Status

Accepted

## Context

As `simple_wiki` grew to 63 Go packages, ~100 frontend unit test files, a browser extension, a cross-compiled `wiki-cli`, and 76 Playwright E2E spec files, every change — even a documentation edit, a backend connector tweak, or a single web component edit — triggered the full test and build pipeline both locally and in CI:

- **End-to-End CI (`e2e.yml`)** took **14–23 minutes** on every PR: it disabled Devbox caching, compiled the full application twice (including 4 cross-compiled `wiki-cli` binaries and Chrome/Firefox extension archives that zero E2E specs use), and ran all 76 Playwright specs sequentially (`workers: 1`).
- **Go binary embedding (`static/embed.go`)** used `//go:embed **`, which walked and embedded `static/js/node_modules/`, `coverage/`, and `.ts` source files into the Go binary (ballooning local binaries to ~560 MB and invalidating Go's `./static` build cache on every `bun install` or test edit).
- **Devbox `init_hook`** compiled `staticcheck`, `golangci-lint`, and `protoc-gen-go-mcp` from Go source on every cold environment — even for frontend-only, E2E, and release CI jobs — and `.devbox/gobin` was not cached in CI.
- **Frontend tests (`web-test-runner`)** ran with `concurrency: 1` because `editor-toolbar-coordinator.test.ts` had an unstubbed `openDialog()` call and concurrent Chrome tabs in a single browser window starved `requestAnimationFrame`. `utils/*.test.ts` and `page-import/*.test.ts` were also accidentally omitted from the WTR glob.
- **Loopback Tailscale `WhoIs` lookups** in `tailscale/identity_resolver.go` and E2E runs on Tailscale workstations added 0.4–2.2s per localhost HTTP request.
- **JavaScript package management** was split across four separate `bun.lock` files with manual symlink hacks in `extensions/online-order-recorder/build-extension.sh`.

## Decision

### 1. In-Place Nx Polyglot Workspace + Unified Bun Workspaces

Adopt **Nx** (`nx.json`) and **Bun workspaces** (`package.json` + single root `bun.lock`) **in place** without moving existing Go or `static/js` directories. This preserves Go import paths, `//go:embed` layout, SonarCloud history, and compatibility with concurrent worktrees while giving full workspace orchestration and local/CI computation caching (`.nx/cache` + GitHub Actions cache, with `neverConnectToCloud: true` so no external SaaS or secrets are required).

Bun's default isolated workspace linker keeps `static/js` on TypeScript 6.x (required by `@typescript-eslint/parser` v8) while root, `e2e`, and `extensions/online-order-recorder` run TypeScript 7.x, and allows the browser extension to declare `@bufbuild/protobuf` and `@connectrpc/*` directly without symlink hacks.

### 2. Custom Local Nx Plugin (`tools/nx-plugin/`)

A strictly-typed, unit-tested local Nx plugin (`tools/nx-plugin/index.ts`) provides:

- **Automatic Go project discovery and dependency graph**: parses `go list -json ./...` to register every first-party Go package as a cached Nx project (`go-*`, `wiki-cli`, `eval`, `wiki-main`) with real Go import dependency edges — zero hand-maintained `project.json` files to drift out of sync.
- **Single-source-of-truth E2E feature slices (`tools/nx-plugin/slices.ts`)**: partitions all 76 `e2e/tests/*.spec.ts` files into **16 balanced, isolated E2E targets** (`e2e-page-app-core`, `e2e-page-app-components-a`, `e2e-page-app-components-b`, `e2e-chat`, `e2e-checklist`, `e2e-map`, `e2e-table`, `e2e-survey`, `e2e-inventory`, `e2e-blog`, `e2e-frontmatter`, `e2e-collapsible`, `e2e-confirmation`, `e2e-editor`, `e2e-core-a`, `e2e-core-b`), each with its own HTTP/TLS port (`8101`–`8116`), isolated `SW_E2E_DATA_DIR`, isolated `test-results/` output dir, and per-slice Nx `inputs`.
- **Affected Planner (`tools/nx-plugin/affected-planner.ts` & `cli.ts`)**: combines static TypeScript reverse-import analysis across `static/js/`, static Go reverse-import analysis, and `slices.ts` to compute the exact minimal Go packages, frontend test files, and E2E slices for any diff (including cold-cache CI runs).
- **Safety invariants**:
  - `tools/nx-plugin/slices.test.ts` asserts that 100% of `e2e/tests/*.spec.ts` files are assigned to exactly one slice and that all ports/dataDirs are unique.
  - Any unrecognized production file conservatively falls back to **all** E2E slices (never a false green).
  - Non-E2E paths (docs, `cmd/*`, `eval/*`, `extensions/*`, `internal/connectors/*`, `internal/caldav/*`, unit tests, stories) skip Playwright E2E cleanly.

### 3. Build, Test, and CI Supercharging

- **Explicit runtime-only `static/embed.go`**: embeds only `css`, `img`, `manifest.json`, `templates`, `text`, `vendor`, `all:js/dist`, `all:cli`, and `all:extensions` (anchored by `.gitkeep` files), excluding `node_modules`, `coverage`, and `.ts` sources. E2E binaries drop from ~560 MB to ~70 MB.
- **Fast E2E-only build (`scripts/build_e2e.sh`)**: builds only the frontend bundle and native Go binary (skipping 4x `wiki-cli` cross-compiles and extension archives) and sets `E2E_SKIP_BUILD=true` so Playwright never double-builds.
- **Isolated parallel WTR (`static/js/web-test-runner.config.mjs`)**: each concurrent worker page uses `browser.createBrowserContext()` for isolated `localStorage`, focus, and unthrottled `requestAnimationFrame`, unlocking 6x parallel browser execution and re-including `utils/*.test.ts` and `page-import/*.test.ts`.
- **Loopback Tailscale short-circuit**: `tailscale.LocalIdentityResolver.WhoIs` returns `(Anonymous, nil)` immediately for loopback addresses (`127.0.0.1`, `::1`), and `--trust-test-identity-headers` runs directly in `ModePlainHTTP`, cutting localhost E2E request latency from ~1–2s to <1ms on Tailscale-enabled hosts.
- **Lazy Go tool installation**: moved `ensure_staticcheck.sh`, `ensure_golangci_lint.sh`, and `ensure_protoc_gen_go_mcp.sh` out of `devbox.json`'s `init_hook` into their respective lint/generate scripts, added `scripts/ensure_revive.sh` (pinned `v1.11.0`), and cached `.devbox/gobin`, `~/.cache/go-build`, `~/.cache/staticcheck`, `~/.cache/golangci-lint`, and `.nx/cache` in CI.
- **Zero-Devbox GitHub Actions with Nx trunk-cached coverage parity**: removed `devbox-install-action` from all five hot-path CI workflows (`e2e.yml`, `frontend.yml`, `go.yml`, `release.yml`, `sonarcloud.yml`) in favor of direct `setup-go` + `setup-bun` + `setup-node` with split static (`go.sum`/`bun.lock`) vs rolling (`-${{ github.sha }}`) caches, added PR `concurrency` cancel-in-progress across all six CI workflows, folded planner jobs into build/matrix jobs to eliminate serial runner hops, scaled `e2e.yml` to up to 8 parallel shards × 2 concurrent slices, wired per-package Go (`coverage-go` + `scripts/merge_go_coverage.sh`) and per-workspace JS/TS (`coverage-js`, `coverage-eslint-rules`, `coverage-nx-plugin`) Nx coverage targets in `sonarcloud.yml` so PRs replay trunk `.nx/cache` coverage artifacts for untouched modules in milliseconds while re-running only affected modules and uploading 100% full repository coverage reports (verified by `test -s`), skipped redundant coverage work on Dependabot PRs, and kept all 11 required branch-protection check names unchanged.

## Consequences

### Positive

- Targeted local verification (`devbox run affected` / `./scripts/verify_before_push.sh`) runs in seconds rather than 10+ minutes, with sub-second Nx cache hits on unchanged targets.
- Docs, CLI, extension, and backend connector PRs skip Playwright E2E completely (~20s CI gate vs 14–23 minutes).
- Single-feature PRs run only their affected E2E slice(s) (~1–1.5m), and full global changes fan out across up to 8 parallel CI shards (~2m total across all 16 slices).
- SonarCloud coverage collection runs Go and Frontend/ESLint/Extension suites in parallel without Devbox overhead (~2m wall time vs ~7m, ~5s on Dependabot PRs) while uploading identical full coverage reports.
- Full local E2E runs (`devbox run e2e:test`) parallelize across isolated servers and cache per slice.
- Full frontend tests drop from ~2 minutes to ~45 seconds locally with zero concurrency flakiness.

### Trade-offs & Maintenance

- Whenever a new `.spec.ts` file is added under `e2e/tests/`, it must be registered in `tools/nx-plugin/slices.ts` (enforced immediately by `tools/nx-plugin/slices.test.ts`).
- `tools/nx-plugin/` is first-party build infrastructure maintained in the repo and covered by unit tests in CI.
