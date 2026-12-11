#!/usr/bin/env bash
# Pre-push verify: runs ONLY the checks affected by your changes using Nx
# caching, parallel phases, scoped FE test caching, and the polyglot dependency
# graph (Go + TS import graph + E2E slices).
#
# Usage: ./scripts/verify_before_push.sh [base_ref]
#   base_ref defaults to origin/main
#   Set WVP_FULL_E2E=1 to run all 16 E2E slices (parallelized & cached via Nx).
#   Set WVP_FULL=1 to run the complete workspace suite instead of affected-only.
#   Set NX_PARALLEL=<n> / E2E_PARALLEL=<n> to override auto-tuned concurrency.
set -euo pipefail

# Automatically enter Devbox when invoked from a host shell so tool versions
# (go, bun, node, markdownlint, revive) always match devbox.json.
if [[ -z "${DEVBOX_SHELL_ENABLED:-}" && -z "${CI:-}" ]] && command -v devbox >/dev/null 2>&1; then
  exec devbox run -- ./scripts/verify_before_push.sh "$@"
fi

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/verify_before_push_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"
echo "Logging to: $LOG_FILE"

BASE_REF="${1:-origin/main}"
. ./scripts/nx_parallel.sh
PARALLEL="$NX_PARALLEL_DEFAULT"
E2E_PAR="$E2E_PARALLEL_DEFAULT"
export SW_QUIET_HINTS="1"

{
  ./scripts/ensure_bun_install.sh

  if [[ "${WVP_FULL:-0}" == "1" ]]; then
    echo "=== Running FULL workspace verification via Nx (parallel=${PARALLEL}, e2e=${E2E_PAR}) ==="
    bun run tools/nx-plugin/cli.ts affected --all --target=all --parallel="$PARALLEL" --e2e-parallel="$E2E_PAR"
  elif [[ "${WVP_FULL_E2E:-0}" == "1" ]]; then
    echo "=== Running affected verification vs ${BASE_REF} + ALL 16 E2E slices via Nx (parallel=${PARALLEL}, e2e=${E2E_PAR}) ==="
    bun run tools/nx-plugin/cli.ts affected --base="$BASE_REF" --target=all --skip-e2e --parallel="$PARALLEL"
    NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run simple-wiki-e2e-tests:e2e-all --parallel="$E2E_PAR"
  else
    echo "=== Running affected verification vs ${BASE_REF} via Nx (parallel=${PARALLEL}, e2e=${E2E_PAR}) ==="
    bun run tools/nx-plugin/cli.ts affected --base="$BASE_REF" --target=all --parallel="$PARALLEL" --e2e-parallel="$E2E_PAR"
  fi
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
