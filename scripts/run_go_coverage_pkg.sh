#!/usr/bin/env bash
# Runs `go test -coverprofile` for a single Go package and writes its atomic
# coverage profile to the requested output path so Nx can cache per-package
# coverage profiles across trunk and PR runs.
# Usage: ./scripts/run_go_coverage_pkg.sh <pkg-arg> <output-file> [workdir]
set -euo pipefail

PKG="${1:?Usage: run_go_coverage_pkg.sh <pkg-arg> <output-file> [workdir]}"
OUT_FILE="${2:?Usage: run_go_coverage_pkg.sh <pkg-arg> <output-file> [workdir]}"
WORKDIR="${3:-.}"

ROOT_DIR="$PWD"
ABS_OUT="$ROOT_DIR/$OUT_FILE"
mkdir -p "$(dirname "$ABS_OUT")"

(
  cd "$WORKDIR"
  go test -coverprofile="$ABS_OUT" -covermode=atomic "$PKG"
)
