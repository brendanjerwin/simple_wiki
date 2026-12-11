#!/usr/bin/env bash

# This script runs Go tests with logging.

set -e

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/go_test_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"

{
  if [[ $# -gt 0 ]]; then
    go test "$@"
  else
    ./scripts/print_fast_hint.sh "Running all Go package tests. For faster cached/affected runs on your diff, use 'devbox run affected:test' (or 'devbox run go:test -- ./<pkg>/...'). See 'devbox run affected:plan'."
    go test ./...
  fi
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit $exit_code
