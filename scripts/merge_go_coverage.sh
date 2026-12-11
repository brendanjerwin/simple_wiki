#!/usr/bin/env bash
# Merges per-package Go atomic coverage profiles (cached by Nx from trunk for
# untouched packages and freshly generated for affected packages) into a single
# repo-wide coverage.txt file for SonarCloud.
# Usage: ./scripts/merge_go_coverage.sh [input-dir] [output-file]
set -euo pipefail

IN_DIR="${1:-coverage/go}"
OUT_FILE="${2:-coverage.txt}"

if [ ! -d "$IN_DIR" ]; then
  echo "Coverage directory not found: $IN_DIR" >&2
  exit 1
fi

mapfile -t files < <(find "$IN_DIR" -maxdepth 1 -name '*.cover' -type f | LC_ALL=C sort)
if [ "${#files[@]}" -eq 0 ]; then
  echo "No .cover files found in $IN_DIR" >&2
  exit 1
fi

tmp_out="${OUT_FILE}.tmp"
echo "mode: atomic" > "$tmp_out"
for f in "${files[@]}"; do
  if [ -s "$f" ]; then
    tail -n +2 "$f" >> "$tmp_out"
  fi
done
mv "$tmp_out" "$OUT_FILE"

line_count=$(wc -l < "$OUT_FILE")
if [ "$line_count" -le 1 ]; then
  echo "Merged coverage file $OUT_FILE has no coverage records" >&2
  exit 1
fi
echo "Merged ${#files[@]} Go coverage profiles into $OUT_FILE ($((line_count - 1)) records)"
