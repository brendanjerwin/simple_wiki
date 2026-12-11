#!/usr/bin/env bash
# Run opengrep with project-specific rules from .semgrep/rules.yml.
# Locally (outside CI and outside Nx), routes through Nx `wiki-main:lint-opengrep`
# so unchanged trees replay from .nx/cache in milliseconds.
set -euo pipefail

if [[ -z "${CI:-}" && -z "${NX_TASK_TARGET_PROJECT:-}" && -z "${SW_NO_NX_CACHE:-}" ]]; then
  ./scripts/ensure_bun_install.sh
  exec env NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run wiki-main:lint-opengrep
fi

# Ensure opengrep binary is available
. ./scripts/ensure_opengrep.sh

echo "Running opengrep convention checks..."
opengrep scan --config .semgrep/rules.yml --error --exclude='gen' --exclude='vendor' --exclude='node_modules' --exclude='.devbox' --exclude='.semgrep/tests' .

echo "Running opengrep rule tests..."
# Validates that the error-mishandling rules in .semgrep/rules.yml still
# fire on the documented anti-patterns and don't fire on the documented
# correct alternatives. The fixture is .semgrep/tests/error_rules.go and
# the test-only rule subset is .semgrep/tests/error_rules.yaml.
opengrep test --config .semgrep/tests/error_rules.yaml .semgrep/tests/error_rules.go

echo "opengrep: all convention checks passed."
