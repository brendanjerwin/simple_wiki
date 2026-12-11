#!/usr/bin/env bash
# Fast E2E-only binary build:
#   1. Builds the frontend web-components bundle (static/js/dist/web-components.js)
#   2. Compiles the native Go server binary (simple_wiki-<os>-<arch>)
#
# Deliberately skips cross-compiling 4 wiki-cli binaries and Chrome/Firefox
# browser extension archives because zero Playwright E2E specs exercise them.
# Full release builds still use ./scripts/build.sh.
set -euo pipefail

PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$PROJECT_ROOT"

TARGET_OS="${1:-$(go env GOOS)}"
TARGET_ARCH="${2:-$(go env GOARCH)}"
BINARY_NAME="simple_wiki-${TARGET_OS}-${TARGET_ARCH}"

./scripts/ensure_bun_install.sh

echo "[build_e2e] Building frontend bundle..."
(cd static/js && bun run build)

COMMIT_HASH="$(git rev-parse --short HEAD 2>/dev/null || echo dev)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

echo "[build_e2e] Compiling ${BINARY_NAME} (fast E2E build)..."
GOOS="$TARGET_OS" GOARCH="$TARGET_ARCH" CGO_ENABLED=0 go build \
  -ldflags "-X 'main.commit=e2e-${COMMIT_HASH}' -X 'main.buildTime=${BUILD_TIME}'" \
  -o "$BINARY_NAME" .

echo "[build_e2e] Ready: ${BINARY_NAME} ($(du -h "$BINARY_NAME" | awk '{print $1}'))"
