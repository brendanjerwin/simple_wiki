#!/usr/bin/env bash
# Ensures workspace Bun dependencies are installed once at the repository root,
# skipping redundant installs when node_modules is already newer than bun.lock.
set -euo pipefail

ROOT_DIR="${PROJECT_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"

if [[ ! -d "$ROOT_DIR/node_modules" || "$ROOT_DIR/bun.lock" -nt "$ROOT_DIR/node_modules" ]]; then
  if [[ "${CI:-}" == "true" ]]; then
    (cd "$ROOT_DIR" && bun install --frozen-lockfile --ignore-scripts)
  else
    (cd "$ROOT_DIR" && bun install --ignore-scripts)
  fi
  touch "$ROOT_DIR/node_modules"
fi
