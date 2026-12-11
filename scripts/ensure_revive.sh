#!/bin/sh

# Ensure revive is available without requiring Devbox/Nix on CI runners.
# If revive is already on PATH (e.g. inside `devbox shell`), use it directly.
# Otherwise install the pinned version into .devbox/gobin (cached in CI).
REVIVE_PIN="v1.11.0"

set -e

if command -v revive >/dev/null 2>&1; then
    return 0 2>/dev/null || exit 0
fi

GOBIN_DIR="${DEVBOX_PROJECT_ROOT:-$PWD}/.devbox/gobin"
REVIVE_BIN="$GOBIN_DIR/revive"
REVIVE_VERSION_FILE="$GOBIN_DIR/.revive_version"
GO_VERSION=$(go version | awk '{print $3}')

NEED_REBUILD=false
if [ ! -x "$REVIVE_BIN" ]; then
    NEED_REBUILD=true
elif [ ! -f "$REVIVE_VERSION_FILE" ] || [ "$(cat "$REVIVE_VERSION_FILE")" != "$GO_VERSION $REVIVE_PIN" ]; then
    NEED_REBUILD=true
fi

if [ "$NEED_REBUILD" = true ]; then
    mkdir -p "$GOBIN_DIR"
    echo "Installing revive $REVIVE_PIN with $GO_VERSION..."
    GOBIN="$GOBIN_DIR" go install github.com/mgechev/revive@"$REVIVE_PIN"
    echo "$GO_VERSION $REVIVE_PIN" > "$REVIVE_VERSION_FILE"
    echo "revive $REVIVE_PIN cached in $GOBIN_DIR"
fi

case ":$PATH:" in
    *":$GOBIN_DIR:"*) ;;
    *) export PATH="$GOBIN_DIR:$PATH" ;;
esac
