#!/usr/bin/env bash
# Runs Go tests with logging.
#   - With explicit args (`devbox run go:test -- ./server/... -v`): passes straight to `go test`.
#   - With no args locally: runs all Go packages in parallel via Nx (cached per package in .nx/cache).
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/go_test_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"

{
  if [[ $# -gt 0 ]]; then
    go test "$@"
  else
    ./scripts/print_fast_hint.sh "Running all Go package tests (Nx-cached per package). For only affected packages on your diff, use 'devbox run affected:test' (or 'devbox run go:test -- ./<pkg>/...')."
    if [[ -z "${CI:-}" && -z "${NX_TASK_TARGET_PROJECT:-}" && -z "${SW_NO_NX_CACHE:-}" ]]; then
      ./scripts/ensure_bun_install.sh
      . ./scripts/nx_parallel.sh
      NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run-many -t test --projects='tag:lang:go' --parallel="$NX_PARALLEL_DEFAULT"
    else
      go test ./...
    fi
  fi
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
