#!/usr/bin/env bash
# Runs Go linting with logging.
# Locally (outside CI), executes per-package Go linting in parallel via Nx
# (cached per package in .nx/cache). In CI or when SW_NO_NX_CACHE=1, runs the
# direct workspace-wide linters cleanly without requiring Node/Bun.
set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/go_lint_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"
./scripts/print_fast_hint.sh "Running full Go lint across all packages (Nx-cached per package). For only affected packages on your diff, use 'devbox run affected:lint'."

# Ensure staticcheck, golangci-lint, and revive are available before parallel lint
. ./scripts/ensure_staticcheck.sh
. ./scripts/ensure_golangci_lint.sh
. ./scripts/ensure_revive.sh

{
  if [[ -z "${CI:-}" && -z "${NX_TASK_TARGET_PROJECT:-}" && -z "${SW_NO_NX_CACHE:-}" ]]; then
    ./scripts/ensure_bun_install.sh
    . ./scripts/nx_parallel.sh
    NX_DAEMON="${NX_DAEMON:-false}" ./node_modules/.bin/nx run-many -t lint --projects='tag:lang:go' --parallel="$NX_PARALLEL_DEFAULT"
  else
    echo "Running gofmt on first-party Go files..."
    first_party_go=$(git ls-files '*.go' | grep -vE '^(vendor|gen)/' | while read -r go_file; do
      if [ -f "$go_file" ]; then printf '%s\n' "$go_file"; fi
    done)
    if [ -n "$first_party_go" ]; then
      unformatted=$(printf '%s\n' "$first_party_go" | xargs gofmt -l)
      if [ -n "$unformatted" ]; then
        echo "The following first-party Go files are not gofmt-clean:"
        printf '%s\n' "$unformatted"
        echo "Fix with: printf '%s\\n' \"\$unformatted\" | xargs gofmt -w"
        exit 1
      fi
    fi
    echo ""
    echo "Running staticcheck..."
    staticcheck $(go list ./... | grep -v /gen/)
    echo ""
    echo "Running revive..."
    revive -config revive.toml -set_exit_status ./...
    echo ""
    echo "Running golangci-lint (godox for TODO detection)..."
    golangci-lint run
  fi
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
