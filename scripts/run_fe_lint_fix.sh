#!/usr/bin/env bash
# Runs frontend linting with --fix to auto-correct issues.
# Accepts optional file paths (e.g. `devbox run fe:lint:fix -- static/js/web-components/foo.ts`).
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/fe_lint_fix_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"

processed_paths=()
for p in "$@"; do
  processed_paths+=("${p#static/js/}")
done

{
  ./scripts/ensure_bun_install.sh
  cd static/js
  if [[ ${#processed_paths[@]} -gt 0 ]]; then
    bun run -- eslint "${processed_paths[@]}" --fix
  else
    bun run -- eslint . --ext .ts --fix
  fi
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
