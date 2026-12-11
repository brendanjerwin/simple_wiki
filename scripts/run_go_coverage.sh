#!/usr/bin/env bash
# Runs Go test coverage with logging using Nx-cached per-package profiles
# (replaying unchanged packages from .nx/cache) merged into coverage.out.
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/go_coverage_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"
./scripts/print_fast_hint.sh "Running Go coverage via Nx-cached per-package targets (unchanged packages replay from .nx/cache)."

{
  if [[ -z "${SW_NO_NX_CACHE:-}" ]]; then
    ./scripts/ensure_bun_install.sh
    . ./scripts/nx_parallel.sh
    NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run-many -t coverage-go --exclude=go-tools --parallel="$NX_PARALLEL_DEFAULT"
    rm -f coverage/go/go-tools.cover
    ./scripts/merge_go_coverage.sh coverage/go coverage.out
  else
    go list ./... | grep -v "/gen/" | xargs go test -coverprofile=coverage.out -covermode=atomic
  fi
  go tool cover -func=coverage.out | tail -1
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
