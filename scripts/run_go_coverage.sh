#!/usr/bin/env bash

# This script runs Go test coverage with logging.

set -e

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/go_coverage_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"
./scripts/print_fast_hint.sh "Running full Go coverage from scratch. For Nx-cached per-package coverage (replaying unchanged packages from .nx/cache), run 'devbox run nx -- run-many -t coverage-go --parallel=4 && ./scripts/merge_go_coverage.sh'."

{
  go list ./... | grep -v "/gen/" | xargs go test -coverprofile=coverage.out
  go tool cover -func=coverage.out | tail -1
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit $exit_code
