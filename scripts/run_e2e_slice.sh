#!/usr/bin/env bash
# Runs a single isolated Playwright E2E slice against its own port and data dir.
# Invoked by Nx targets (`nx run simple-wiki-e2e-tests:e2e-<table>`, etc.).
#
# Usage: ./scripts/run_e2e_slice.sh <slice-name> <port> <data-dir> <spec1> [spec2 ...]
set -euo pipefail

if [[ $# -lt 4 ]]; then
  echo "Usage: $0 <slice-name> <port> <data-dir> <spec1> [spec2 ...]" >&2
  exit 1
fi

SLICE_NAME="$1"
PORT="$2"
DATA_DIR="$3"
shift 3

PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$PROJECT_ROOT"

./scripts/ensure_bun_install.sh

if [[ -z "${CHROMIUM_BIN:-}" ]]; then
  CHROMIUM_BIN="$(PROJECT_ROOT="$PROJECT_ROOT" ./scripts/resolve_chromium.sh)"
  export CHROMIUM_BIN
fi

FREE_PORT="$("./scripts/pick_free_port.sh" "$PORT")"
export SW_E2E_PORT="$FREE_PORT"
export SW_E2E_TLS_PORT="$((FREE_PORT + 10002))"
export SW_E2E_DATA_DIR="$DATA_DIR"
# Binary is built once by the prerequisite Nx target `wiki-main:build-e2e`
# (or downloaded in CI), so global-setup must not rebuild it redundantly.
export E2E_SKIP_BUILD="true"

echo "[${SLICE_NAME}] Running $# specs on port ${SW_E2E_PORT} (data: e2e/${SW_E2E_DATA_DIR})..."
cd e2e
exec bunx playwright test "$@"
