#!/usr/bin/env bash

# This script runs markdown linting with logging.

set -e

LOG_DIR="/tmp/simple_wiki_logs"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/lint_md_$(date +%Y%m%d_%H%M%S).log"
ln -sf "$LOG_FILE" "$LOG_DIR/current_task.log"

echo "Logging to: $LOG_FILE"

{
  if [[ $# -gt 0 ]]; then
    markdownlint --fix "$@"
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
exit $exit_code
