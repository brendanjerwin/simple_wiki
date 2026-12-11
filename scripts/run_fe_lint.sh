#!/usr/bin/env bash

# This script runs frontend linting with logging.

set -e

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/fe_lint_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"
./scripts/print_fast_hint.sh "Running frontend lint directly (uncached). For cached/affected linting on your diff, use 'devbox run affected:lint' or 'devbox run nx -- run @simple-wiki/frontend:lint'."

{
  ./scripts/ensure_bun_install.sh
  cd static/js || exit 1
  bun run -- eslint . --ext .ts --max-warnings 0
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit $exit_code
