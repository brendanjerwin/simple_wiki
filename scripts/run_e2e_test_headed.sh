#!/usr/bin/env bash
# Runs E2E tests in headed mode with logging, reusing the Nx-cached fast E2E binary.
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/e2e_test_headed_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"

{
  ./scripts/ensure_bun_install.sh
  if [[ -z "${SW_NO_NX_CACHE:-}" ]]; then
    NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run wiki-main:build-e2e
  else
    ./scripts/build_e2e.sh
  fi
  # Prefer caller-provided binary; default to a working one (#1282).
  if [[ -z "${CHROMIUM_BIN:-}" ]]; then
    CHROMIUM_BIN="$(./scripts/resolve_chromium.sh)"
    export CHROMIUM_BIN
  fi
  if [[ -z "${SW_E2E_PORT:-}" ]]; then
    SW_E2E_PORT="$(./scripts/pick_free_port.sh 8200)"
    export SW_E2E_PORT
    export SW_E2E_TLS_PORT="$((SW_E2E_PORT + 10002))"
  fi
  if [[ -z "${SW_E2E_DATA_DIR:-}" ]]; then
    export SW_E2E_DATA_DIR="test-data-headed-$$"
  fi
  export E2E_SKIP_BUILD="true"
  cd e2e
  bun run test:e2e:headed "$@"
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
