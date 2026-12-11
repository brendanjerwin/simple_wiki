#!/usr/bin/env bash
# Runs E2E tests with logging.
#   - With explicit Playwright arguments (e.g. `devbox run e2e:test -- tests/search.spec.ts`):
#     ensures the fast E2E binary via Nx cache (skips rebuild when Go/FE are unchanged)
#     and runs Playwright directly with E2E_SKIP_BUILD=true.
#   - With no arguments (`devbox run e2e:test`):
#     runs all 16 isolated E2E slices in parallel via Nx (cached per slice!).
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/e2e_test_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"

{
  PROJECT_ROOT="$(pwd)"
  ./scripts/ensure_bun_install.sh

  if [[ -z "${CHROMIUM_BIN:-}" ]]; then
    CHROMIUM_BIN="$(PROJECT_ROOT="$PROJECT_ROOT" ./scripts/resolve_chromium.sh)"
    export CHROMIUM_BIN
  fi

  if [[ $# -eq 0 ]]; then
    ./scripts/print_fast_hint.sh "Running all 16 E2E slices (Nx-cached per slice). For faster feedback on your diff, use 'devbox run affected:e2e' (or 'devbox run nx -- run simple-wiki-e2e-tests:<slice>' / 'devbox run e2e:test -- tests/<spec>.spec.ts')."
    . ./scripts/nx_parallel.sh
    PARALLEL="$E2E_PARALLEL_DEFAULT"
    echo "Running all 16 E2E slices in parallel via Nx (--parallel=${PARALLEL})..."
    NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run simple-wiki-e2e-tests:e2e-all --parallel="$PARALLEL"
  else
    if [[ -z "${SW_NO_NX_CACHE:-}" ]]; then
      NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run wiki-main:build-e2e
    else
      ./scripts/build_e2e.sh
    fi
    if [[ -z "${SW_E2E_PORT:-}" ]]; then
      SW_E2E_PORT="$(./scripts/pick_free_port.sh 8200)"
      export SW_E2E_PORT
      export SW_E2E_TLS_PORT="$((SW_E2E_PORT + 10002))"
    fi
    if [[ -z "${SW_E2E_DATA_DIR:-}" ]]; then
      export SW_E2E_DATA_DIR="test-data-adhoc-$$"
    fi
    export E2E_SKIP_BUILD="true"
    cd e2e
    bunx playwright test "$@"
  fi
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
