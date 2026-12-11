#!/usr/bin/env bash
# Runs web-test-runner with LCOV coverage enabled for @simple-wiki/frontend.
# Invoked by Nx `@simple-wiki/frontend:coverage-js` so CI can restore cached
# trunk LCOV output on PRs that do not touch static/js/.
set -euo pipefail

PROJECT_ROOT="$PWD"
CHROMIUM_BIN="${CHROMIUM_BIN:-$(PROJECT_ROOT="$PROJECT_ROOT" "$PROJECT_ROOT/scripts/resolve_chromium.sh")}"
export CHROMIUM_BIN
export CI_COVERAGE="true"

"$PROJECT_ROOT/scripts/ensure_bun_install.sh"
cd "$PROJECT_ROOT/static/js"
timeout 600 bun run test:wtr --coverage
