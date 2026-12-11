#!/usr/bin/env bash

set -euo pipefail

BASELINE_FILE="${MUTATION_BASELINE_FILE:-.mutation-baseline.json}"
BASE_REF="${MUTATION_BASE_REF:-origin/main}"
. ./scripts/nx_parallel.sh
WORKERS="${MUTATION_WORKERS:-$E2E_PARALLEL_DEFAULT}"
TEST_CPU="${MUTATION_TEST_CPU:-1}"
LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
OUTPUT_FILE="${MUTATION_OUTPUT_FILE:-$LOG_DIR/gremlins_$(date +%Y%m%d_%H%M%S).json}"

if [ ! -f "$BASELINE_FILE" ]; then
  echo "Mutation baseline not found: $BASELINE_FILE" >&2
  exit 1
fi

# Determine narrowest target directory containing changed non-test Go files so
# gremlins does not run initial full-module coverage across 60+ untouched
# packages when a PR only touches a single package or subtree.
compute_target_dir() {
  local base_ref="$1"
  local changed_dirs=()
  local file dir

  while IFS= read -r file; do
    [[ -n "$file" ]] || continue
    [[ "$file" == *.go ]] || continue
    [[ "$file" != *_test.go ]] || continue
    [[ "$file" != vendor/* && "$file" != gen/* ]] || continue
    [[ -f "$file" ]] || continue
    dir="$(dirname "$file")"
    changed_dirs+=("$dir")
  done < <(
    {
      git diff --name-only "${base_ref}...HEAD" 2>/dev/null || true
      git diff --name-only 2>/dev/null || true
      git diff --name-only --cached 2>/dev/null || true
    } | sort -u
  )

  if [[ ${#changed_dirs[@]} -eq 0 ]]; then
    echo "NONE"
    return 0
  fi

  local prefix="${changed_dirs[0]}"
  for dir in "${changed_dirs[@]:1}"; do
    while [[ "$prefix" != "." && "$dir" != "$prefix" && "$dir" != "$prefix"/* ]]; do
      prefix="$(dirname "$prefix")"
    done
  done

  if [[ "$prefix" == "." ]]; then
    echo "."
  else
    echo "./$prefix"
  fi
}

TARGET_DIR="."
if [[ $# -eq 0 ]]; then
  TARGET_DIR="$(compute_target_dir "$BASE_REF")"
  if [[ "$TARGET_DIR" == "NONE" ]]; then
    echo "No non-test production Go files changed vs $BASE_REF — skipping mutation testing cleanly."
    exit 0
  fi
fi

. ./scripts/ensure_gremlins.sh

THRESHOLD="${MUTATION_THRESHOLD_EFFICACY:-$(go run ./cmd/read-mutation-baseline "$BASELINE_FILE")}"

echo "Running gremlins mutation testing on $TARGET_DIR against $BASE_REF (workers=$WORKERS, test-cpu=$TEST_CPU)"
echo "Minimum patch efficacy: $THRESHOLD%"
echo "Gremlins output: $OUTPUT_FILE"

gremlins --silent unleash "$TARGET_DIR" \
  --diff "$BASE_REF" \
  --threshold-efficacy "$THRESHOLD" \
  --workers "$WORKERS" \
  --test-cpu "$TEST_CPU" \
  --exclude-files '^vendor/' \
  --exclude-files '^gen/' \
  --exclude-files '^\.semgrep/' \
  --output "$OUTPUT_FILE" \
  "$@"
