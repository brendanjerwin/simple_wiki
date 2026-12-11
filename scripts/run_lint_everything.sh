#!/usr/bin/env bash
# Runs all linters, typechecks, unit tests, and builds across the repository
# using Nx caching and full CPU parallelism.
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/lint_everything_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"
./scripts/print_fast_hint.sh "Running full workspace lint and tests (Nx-cached). For only checks affected by your diff, use 'devbox run affected' or './scripts/verify_before_push.sh'."

# Warm Go linters sequentially once before parallel Nx lint
. ./scripts/ensure_staticcheck.sh
. ./scripts/ensure_golangci_lint.sh
. ./scripts/ensure_revive.sh

{
  ./scripts/ensure_bun_install.sh
  . ./scripts/nx_parallel.sh
  PARALLEL="$NX_PARALLEL_DEFAULT"
  export SW_QUIET_HINTS="1"

  # Only run buf generate if there are changes in api/proto
  if git status --porcelain api/proto | grep -q '.'; then
    ./scripts/run_buf_generate.sh
  else
    echo 'No changes in api/proto, skipping buf generate.'
  fi

  # Prefer caller-provided binary; default to a working one (#1282).
  if [[ -z "${CHROMIUM_BIN:-}" ]]; then
    CHROMIUM_BIN="$(./scripts/resolve_chromium.sh)"
    export CHROMIUM_BIN
  fi

  go mod tidy
  md_globs=('**/*.md')
  if [[ -d .agents ]]; then
    md_globs+=('.agents/**/*.md')
  fi
  markdownlint --fix "${md_globs[@]}" --ignore vendor --ignore 'e2e/test-data*' --ignore node_modules --ignore .nx

  # Run all Go lint + Go tests + Opengrep + Nx plugin + FE + Extension + E2E unit
  # checks in parallel with full Nx computation caching.
  NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run-many \
    -t lint,test,typecheck,build,lint-opengrep,test-eslint-rules,test-unit \
    --projects='tag:lang:go,@simple-wiki/frontend,online-order-recorder,nx-plugin,simple-wiki-e2e-tests' \
    --parallel="$PARALLEL"

  go run golang.org/x/tools/cmd/deadcode@latest . || true
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
