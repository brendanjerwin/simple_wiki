#!/usr/bin/env bash

# This script runs frontend TypeScript type checking with logging.

set -e

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/fe_typecheck_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"
./scripts/print_fast_hint.sh "Running frontend typecheck directly (uncached). For cached/affected typechecking on your diff, use 'devbox run affected:typecheck' or 'devbox run nx -- run @simple-wiki/frontend:typecheck'."

{
  ./scripts/ensure_bun_install.sh
  cd static/js || exit 1
  bun run typecheck
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit $exit_code
