#!/usr/bin/env bash
# Prints a non-intrusive discoverability hint pointing developers and AI agents
# to faster Nx affected / scoped commands when a full-suite runner is invoked
# directly. Automatically silenced in CI, inside Nx tasks, or when
# SW_QUIET_HINTS=1 is set.
set -euo pipefail

if [[ -z "${CI:-}" && -z "${NX_TASK_TARGET_PROJECT:-}" && -z "${SW_QUIET_HINTS:-}" ]]; then
  echo "[hint] $*"
fi
