#!/usr/bin/env bash

# This script runs markdown linting with logging.

set -euo pipefail

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/lint_md_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"

filter_ignored_args() {
  local ignore_prefixes=()
  if [[ -f .markdownlintignore ]]; then
    while IFS= read -r line; do
      line="${line%%#*}"
      line="${line#"${line%%[![:space:]]*}"}"
      line="${line%"${line##*[![:space:]]}"}"
      [[ -n "$line" ]] && ignore_prefixes+=("$line")
    done < .markdownlintignore
  fi

  local arg norm prefix ignored
  local filtered=()
  local file_count=0
  for arg in "$@"; do
    if [[ "$arg" == -* ]]; then
      filtered+=("$arg")
      continue
    fi
    file_count=$((file_count + 1))
    norm="${arg#./}"
    ignored=false
    for prefix in "${ignore_prefixes[@]}"; do
      if [[ "$norm" == "$prefix"* ]]; then
        ignored=true
        break
      fi
    done
    if [[ "$ignored" == false ]]; then
      filtered+=("$arg")
    fi
  done

  if [[ "$file_count" -gt 0 && ${#filtered[@]} -eq 0 ]]; then
    echo "All specified Markdown files are ignored by .markdownlintignore — nothing to lint."
    return 0
  fi
  markdownlint --fix "${filtered[@]}"
}

{
  if [[ $# -gt 0 ]]; then
    filter_ignored_args "$@"
  else
    ./scripts/print_fast_hint.sh "Linting all Markdown files. For only changed files, use 'devbox run affected:lint' or 'devbox run lint:md -- <file.md>'."
    md_globs=('**/*.md')
    if [[ -d .agents ]]; then
      md_globs+=('.agents/**/*.md')
    fi
    markdownlint --fix "${md_globs[@]}" --ignore vendor --ignore node_modules --ignore .nx --ignore 'e2e/test-data*'
  fi
} 2>&1 | tee "$LOG_FILE"

exit_code=${PIPESTATUS[0]}
echo ""
echo "Log saved to: $LOG_FILE"
exit "$exit_code"
