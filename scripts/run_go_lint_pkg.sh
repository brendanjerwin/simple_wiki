#!/usr/bin/env bash
# Fast package-scoped Go linter invoked by Nx `lint` targets.
# Usage: ./scripts/run_go_lint_pkg.sh <go-pkg-path> (e.g. ./server or .)
set -euo pipefail

PKG="${1:-.}"

. ./scripts/ensure_staticcheck.sh
. ./scripts/ensure_golangci_lint.sh
. ./scripts/ensure_revive.sh

# 1. gofmt check on first-party .go files directly in this package directory
PKG_DIR="${PKG#./}"
if [[ "$PKG_DIR" == "." ]]; then
  go_files=$(find . -maxdepth 1 -name '*.go' -type f)
else
  go_files=$(find "$PKG_DIR" -maxdepth 1 -name '*.go' -type f)
fi

if [[ -n "$go_files" ]]; then
  unformatted=$(printf '%s\n' "$go_files" | xargs gofmt -l)
  if [[ -n "$unformatted" ]]; then
    echo "The following Go files in $PKG are not gofmt-clean:"
    printf '%s\n' "$unformatted"
    echo "Fix with: printf '%s\\n' \"\$unformatted\" | xargs gofmt -w"
    exit 1
  fi
fi

# 2. go vet, staticcheck, revive, golangci-lint scoped to this package
# --allow-parallel-runners lets Nx lint multiple Go packages concurrently
# without colliding on golangci-lint's global lockfile.
go vet "$PKG"
staticcheck "$PKG"
revive -config revive.toml -set_exit_status "$PKG"
golangci-lint run --allow-parallel-runners "$PKG"
