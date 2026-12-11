#!/usr/bin/env bash
# Runs all linters, typechecks, unit tests, and builds across the repository
# with Nx caching & parallelism.
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/lint_everything_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"
./scripts/print_fast_hint.sh "Running full workspace lint and tests. For faster cached/affected checks on your diff, use 'devbox run affected' or './scripts/verify_before_push.sh'."

# Ensure staticcheck and golangci-lint are available
. ./scripts/ensure_staticcheck.sh
. ./scripts/ensure_golangci_lint.sh

{
  ./scripts/ensure_bun_install.sh

  # Only run buf generate if there are changes in api/proto
  if git status --porcelain api/proto | grep -q '.'; then
    ./scripts/run_buf_generate.sh
  else
    echo 'No changes in api/proto, skipping buf generate.'
  fi

  # Project convention checks (CLAUDE.md rules enforced via opengrep)
  . ./scripts/ensure_opengrep.sh
  ./scripts/run_opengrep_lint.sh

  # Nx plugin & affected-planner integrity tests (ensures 100% E2E slice coverage)
  bun test tools/nx-plugin/

  go mod tidy
  go vet $(go list ./... | grep -v /gen/)
  staticcheck $(go list ./... | grep -v /gen/)
  revive -config revive.toml -set_exit_status ./...
  golangci-lint run
  go test ./...
  go run golang.org/x/tools/cmd/deadcode@latest . || true
  markdownlint --fix '**/*.md' --ignore vendor --ignore 'e2e/test-data*' --ignore node_modules --ignore .nx

  # Prefer caller-provided binary; default to a working one (#1282).
  if [[ -z "${CHROMIUM_BIN:-}" ]]; then
    CHROMIUM_BIN="$(./scripts/resolve_chromium.sh)"
    export CHROMIUM_BIN
  fi

  NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run-many \
    -t build,typecheck,lint,test,test-eslint-rules,test-unit \
    --projects=@simple-wiki/frontend,online-order-recorder,simple-wiki-e2e-tests \
    --parallel="${NX_PARALLEL:-4}"
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
