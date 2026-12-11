#!/usr/bin/env bash
# Builds Storybook with logging (Nx-cached in .nx/cache when invoked directly).
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/storybook_build_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"

{
  ./scripts/ensure_bun_install.sh
  if [[ -z "${CI:-}" && -z "${NX_TASK_TARGET_PROJECT:-}" && -z "${SW_NO_NX_CACHE:-}" ]]; then
    NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run @simple-wiki/frontend:storybook-build
  else
    cd static/js
    bun run build-storybook
  fi
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
