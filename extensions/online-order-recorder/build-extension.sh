#!/usr/bin/env bash
# Build the Simple Wiki Companion browser extension for Chrome (MV3 .zip)
# and Firefox (unsigned MV3 .xpi).
# Called by go:generate from generate.go.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

OUT="../../static/extensions"
mkdir -p "$OUT"

# Install extension-specific dependencies
bun install

# Ensure static/js dependencies are installed (needed for generated Connect-ES clients)
(cd ../../static/js && bun install)

# Symlink Connect-ES packages from static/js (shared with main frontend).
# These are used by the generated protobuf code imported via relative paths.
mkdir -p node_modules/@bufbuild node_modules/@connectrpc
ln -sfn ../../../../static/js/node_modules/@bufbuild/protobuf node_modules/@bufbuild/protobuf
ln -sfn ../../../../static/js/node_modules/@connectrpc/connect node_modules/@connectrpc/connect
ln -sfn ../../../../static/js/node_modules/@connectrpc/connect-web node_modules/@connectrpc/connect-web

# Typecheck
bun run typecheck

# Build all entry points into dist/
rm -rf dist
bun run build

# Copy static assets into dist/ (Chrome MV3 ready to load unpacked directly)
cp manifest.json dist/
cp popup.html dist/
cp popup.css dist/
cp -r icons dist/

# Override version from environment if set (derived from git tag by build.sh)
if [[ -n "${EXTENSION_VERSION:-}" ]]; then
    echo "Setting extension version to $EXTENSION_VERSION (from git tag)"
    node -e "
        const fs = require('fs');
        const p = 'dist/manifest.json';
        const m = JSON.parse(fs.readFileSync(p, 'utf8'));
        m.version = process.argv[1];
        fs.writeFileSync(p, JSON.stringify(m, null, 2) + '\n');
    " "$EXTENSION_VERSION"
fi

# Package Chrome MV3 extension as .zip
(cd dist && zip -r -FS "$SCRIPT_DIR/$OUT/simple-wiki-companion-chrome.zip" . -x "*.map")

# Stage and package unsigned Firefox MV3 extension as .xpi
FIREFOX_STAGE="$(mktemp -d)"
trap 'rm -rf "$FIREFOX_STAGE"' EXIT
cp -r dist/. "$FIREFOX_STAGE/"
node -e "
    const fs = require('fs');
    const p = process.argv[1];
    const m = JSON.parse(fs.readFileSync(p, 'utf8'));
    m.browser_specific_settings = {
        gecko: {
            id: 'simple-wiki-companion@simple-wiki',
            strict_min_version: '115.0'
        }
    };
    m.background = {
        scripts: ['background.js']
    };
    fs.writeFileSync(p, JSON.stringify(m, null, 2) + '\n');
" "$FIREFOX_STAGE/manifest.json"
(cd "$FIREFOX_STAGE" && zip -r -FS "$SCRIPT_DIR/$OUT/simple-wiki-companion.xpi" . -x "*.map")

# Write version file for dynamic updates.json generation
VERSION=$(node -p "require('./dist/manifest.json').version")
echo "$VERSION" > "$OUT/version.txt"

echo "Done. Built simple-wiki-companion-chrome.zip and unsigned simple-wiki-companion.xpi (version ${VERSION})."
