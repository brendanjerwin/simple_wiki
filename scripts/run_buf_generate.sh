#!/usr/bin/env bash
set -euo pipefail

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
