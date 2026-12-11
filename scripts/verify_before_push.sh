#!/usr/bin/env bash
# Pre-push verify: runs ONLY the checks affected by your changes using Nx
# caching and the polyglot dependency graph (Go + TS import graph + E2E slices).
#
# Usage: ./scripts/verify_before_push.sh [base_ref]
#   base_ref defaults to origin/main
#   Set WVP_FULL_E2E=1 to run all 16 E2E slices (parallelized via Nx).
#   Set WVP_FULL=1 to run the complete workspace suite instead of affected-only.
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/verify_before_push_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"
echo "Logging to: $LOG_FILE"

BASE_REF="${1:-origin/main}"
PARALLEL="${NX_PARALLEL:-4}"

{
  ./scripts/ensure_bun_install.sh

  if [[ "${WVP_FULL:-0}" == "1" ]]; then
    echo "=== Running FULL workspace verification via Nx ==="
    bun run tools/nx-plugin/cli.ts affected --all --target=all --parallel="$PARALLEL"
  else
    echo "=== Running affected verification vs ${BASE_REF} via Nx ==="
    bun run tools/nx-plugin/cli.ts affected --base="$BASE_REF" --target=all --parallel="$PARALLEL"
    if [[ "${WVP_FULL_E2E:-0}" == "1" ]]; then
      echo "=== WVP_FULL_E2E=1: running all 16 E2E slices in parallel ==="
      NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run simple-wiki-e2e-tests:e2e-all --parallel="$PARALLEL"
    fi
  fi
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
