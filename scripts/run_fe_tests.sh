#!/usr/bin/env bash

# This script runs frontend tests, handling path trimming for web-test-runner.

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/fe_test_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"
echo "Starting frontend tests at $(date)" | tee "$LOG_FILE"
echo "" | tee -a "$LOG_FILE"

# Collect and process paths, removing 'static/js/' prefix if present.
processed_paths=()
for p in "$@"; do
  processed_paths+=("${p#static/js/}")
done

PROJECT_ROOT="$(pwd)"

if [[ ${#processed_paths[@]} -eq 0 ]]; then
  "$PROJECT_ROOT/scripts/print_fast_hint.sh" "Running full frontend + extension test suite (Nx-cached per suite). For only affected tests on your diff, use 'devbox run affected:test' or 'devbox run fe:test -- <path_to_test.ts>'."
  if [[ -z "${CI:-}" && -z "${CI_COVERAGE:-}" && -z "${NX_TASK_TARGET_PROJECT:-}" && -z "${SW_NO_NX_CACHE:-}" ]]; then
    "$PROJECT_ROOT/scripts/ensure_bun_install.sh"
    NX_DAEMON="${NX_DAEMON:-false}" "$PROJECT_ROOT/node_modules/.bin/nx" run-many \
      -t test,test-eslint-rules \
      --projects=@simple-wiki/frontend,online-order-recorder \
      --parallel=3
    exit $?
  fi
fi

# Respect a caller-provided browser binary. Default to a working one — the
# devbox/Nix chromium crashes on GLIBC_2.43/2.44 on this host (#1282).
CHROMIUM_BIN="${CHROMIUM_BIN:-$(PROJECT_ROOT="$PROJECT_ROOT" "$PROJECT_ROOT/scripts/resolve_chromium.sh")}"
export CHROMIUM_BIN
cd static/js || exit 1

echo "Ensuring workspace dependencies..." | tee -a "$LOG_FILE"
PROJECT_ROOT="$PROJECT_ROOT" "$PROJECT_ROOT/scripts/ensure_bun_install.sh" 2>&1 | tee -a "$LOG_FILE"
install_exit=${PIPESTATUS[0]}
if [[ $install_exit -ne 0 ]]; then
  echo "bun install failed with exit code $install_exit" | tee -a "$LOG_FILE"
  echo "Log saved to: $LOG_FILE"
  exit $install_exit
fi

echo "" | tee -a "$LOG_FILE"
echo "Running tests with 10 minute timeout..." | tee -a "$LOG_FILE"
echo "" | tee -a "$LOG_FILE"

# Run tests with timeout, capturing both stdout and stderr
timeout 600 bun run test:wtr ${CI_COVERAGE:+--coverage} "${processed_paths[@]}" 2>&1 | tee -a "$LOG_FILE"
test_exit=${PIPESTATUS[0]}

echo "" | tee -a "$LOG_FILE"
if [[ $test_exit -eq 124 ]]; then
  echo "TIMEOUT: Tests exceeded 10 minute limit" | tee -a "$LOG_FILE"
elif [[ $test_exit -ne 0 ]]; then
  echo "Tests failed with exit code: $test_exit" | tee -a "$LOG_FILE"
else
  echo "Tests completed successfully" | tee -a "$LOG_FILE"
fi

# When running all tests directly (not via Nx `@simple-wiki/frontend:test`,
# where ESLint rule tests and extension tests have their own cached Nx targets),
# also run ESLint rule tests and extension tests.
if [[ ${#processed_paths[@]} -eq 0 && -z "${NX_TASK_TARGET_PROJECT:-}" ]]; then
  echo "" | tee -a "$LOG_FILE"
  echo "Running ESLint rule tests..." | tee -a "$LOG_FILE"
  echo "" | tee -a "$LOG_FILE"

  # Run ESLint rule unit tests via bun with coverage. The RuleTester-based
  # tests are Node-only and cannot run in the browser test runner.
  mkdir -p coverage/eslint-rules
  if [[ -n "${CI_COVERAGE}" ]]; then
    bun test --coverage --coverage-reporter=lcov --coverage-dir=coverage/eslint-rules \
      eslint-rules/no-string-error-on-litelement.test.js 2>&1 | tee -a "$LOG_FILE"
  else
    node eslint-rules/no-string-error-on-litelement.test.js 2>&1 | tee -a "$LOG_FILE"
  fi
  eslint_rule_exit=${PIPESTATUS[0]}

  if [[ $eslint_rule_exit -ne 0 ]]; then
    echo "ESLint rule tests failed with exit code: $eslint_rule_exit" | tee -a "$LOG_FILE"
  else
    echo "ESLint rule tests completed successfully" | tee -a "$LOG_FILE"
  fi

  if [[ $eslint_rule_exit -ne 0 && $test_exit -eq 0 ]]; then
    test_exit=$eslint_rule_exit
  fi

  echo "" | tee -a "$LOG_FILE"
  echo "Running extension tests..." | tee -a "$LOG_FILE"
  echo "" | tee -a "$LOG_FILE"

  cd "$PROJECT_ROOT/extensions/online-order-recorder" || exit 1

  timeout 300 bun run vitest run ${CI_COVERAGE:+--coverage} 2>&1 | tee -a "$LOG_FILE"
  ext_exit=${PIPESTATUS[0]}

  if [[ $ext_exit -eq 124 ]]; then
    echo "TIMEOUT: Extension tests exceeded 5 minute limit" | tee -a "$LOG_FILE"
  elif [[ $ext_exit -ne 0 ]]; then
    echo "Extension tests failed with exit code: $ext_exit" | tee -a "$LOG_FILE"
  else
    echo "Extension tests completed successfully" | tee -a "$LOG_FILE"
  fi

  # Use the worst exit code
  if [[ $ext_exit -ne 0 && $test_exit -eq 0 ]]; then
    test_exit=$ext_exit
  fi
fi

echo "Finished at $(date)" | tee -a "$LOG_FILE"
echo "" | tee -a "$LOG_FILE"
echo "Log saved to: $LOG_FILE"
exit $test_exit
