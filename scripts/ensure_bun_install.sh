#!/usr/bin/env bash
# Ensures workspace Bun dependencies are installed once at the repository root,
# skipping redundant installs when node_modules is already newer than bun.lock.
# Uses flock when available so parallel devbox/Nx invocations never race on
# node_modules/.
set -euo pipefail

ROOT_DIR="${PROJECT_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"

needs_install() {
  [[ ! -d "$ROOT_DIR/node_modules" || "$ROOT_DIR/bun.lock" -nt "$ROOT_DIR/node_modules" ]]
}

run_install() {
  if ! needs_install; then
    return 0
  fi
  if [[ "${CI:-}" == "true" ]]; then
    (cd "$ROOT_DIR" && bun install --frozen-lockfile --ignore-scripts)
  else
    (cd "$ROOT_DIR" && bun install --ignore-scripts)
  fi
  touch "$ROOT_DIR/node_modules"
}

if ! needs_install; then
  exit 0
fi

if command -v flock >/dev/null 2>&1; then
  LOCK_FILE="$ROOT_DIR/.bun-install.lock"
  (
    flock 9
    run_install
  ) 9>"$LOCK_FILE"
else
  run_install
fi
