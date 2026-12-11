#!/usr/bin/env bash
set -euo pipefail

# Ensure protoc-gen-go-mcp is built and on PATH lazily (moved out of devbox
# init_hook so non-proto commands don't compile it on cold environments).
. ./scripts/ensure_protoc_gen_go_mcp.sh
export PATH="${DEVBOX_PROJECT_ROOT:-$PWD}/.devbox/gobin:$PATH"

buf generate

# Go 1.27 aliases encoding/json.RawMessage = jsontext.Value, causing
# protoc-gen-go-mcp's %#v formatting to emit unqualified jsontext.Value
# literals without importing encoding/json/jsontext. Rewrite them back
# to json.RawMessage (which is imported and type-identical).
for f in gen/go/api/v1/apiv1mcp/*.pb.mcp.go; do
  [ -f "$f" ] || continue
  sed -i.bak 's/jsontext\.Value/json.RawMessage/g' "$f"
  rm -f "$f.bak"
done
