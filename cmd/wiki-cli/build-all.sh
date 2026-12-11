#!/usr/bin/env bash
# Cross-compile wiki-cli for all common platforms (in parallel locally),
# or for a single platform when GOOS and GOARCH are passed as arguments
# (used by CI to fan out per-platform runners with per-arch Go caches).
# Called by go:generate from generate.go.
set -euo pipefail

OUT="../../static/cli"
mkdir -p "$OUT"

# Embed the current git commit so the CLI can check version compatibility
# with the running wiki server at startup.
COMMIT=$(git rev-parse HEAD 2>/dev/null || echo "dev")
SHORT_COMMIT=$(git rev-parse --short HEAD 2>/dev/null || echo "unknown")
VERSION="dev-${SHORT_COMMIT}"
LDFLAGS="-s -w -X main.commit=${COMMIT} -X main.version=${VERSION}"

build_platform() {
  local goos="$1"
  local goarch="$2"
  local binary="wiki-cli-${goos}-${goarch}"
  echo "Building ${binary} (commit: ${COMMIT})..."
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -ldflags "${LDFLAGS}" -o "${OUT}/${binary}" .
}

if [[ $# -eq 2 ]]; then
  build_platform "$1" "$2"
  echo "Done. Built wiki-cli-$1-$2."
  exit 0
fi

platforms=(
  "linux/amd64"
  "linux/arm64"
  "darwin/amd64"
  "darwin/arm64"
)

pids=()
for platform in "${platforms[@]}"; do
  IFS='/' read -r goos goarch <<< "$platform"
  (build_platform "$goos" "$goarch") &
  pids+=($!)
done

failed=0
for pid in "${pids[@]}"; do
  if ! wait "$pid"; then
    failed=1
  fi
done
if [[ "$failed" -ne 0 ]]; then
  exit 1
fi

echo "Done. Built ${#platforms[@]} binaries."
