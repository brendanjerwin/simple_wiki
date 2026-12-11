#!/bin/sh

# Build and cache gremlins in .devbox/gobin so mutation testing avoids
# re-downloading/compiling gremlins via `go run` on every CI or local run.

GREMLINS_PIN="v0.6.0"

set -e

GOBIN_DIR="${DEVBOX_PROJECT_ROOT:-$PWD}/.devbox/gobin"
GREMLINS_BIN="$GOBIN_DIR/gremlins"
GREMLINS_VERSION_FILE="$GOBIN_DIR/.gremlins_version"

GO_VERSION=$(go version | awk '{print $3}')

NEED_REBUILD=false

if [ ! -x "$GREMLINS_BIN" ]; then
    echo "gremlins binary not found, building from source..."
    NEED_REBUILD=true
elif [ ! -f "$GREMLINS_VERSION_FILE" ]; then
    echo "gremlins version file not found, rebuilding..."
    NEED_REBUILD=true
elif [ "$(cat "$GREMLINS_VERSION_FILE")" != "$GO_VERSION $GREMLINS_PIN" ]; then
    echo "gremlins was built with $(cat "$GREMLINS_VERSION_FILE") but current Go/pin is $GO_VERSION $GREMLINS_PIN, rebuilding..."
    NEED_REBUILD=true
fi

if [ "$NEED_REBUILD" = true ]; then
    mkdir -p "$GOBIN_DIR"
    echo "Building gremlins $GREMLINS_PIN with $GO_VERSION..."
    GOBIN="$GOBIN_DIR" go install "github.com/go-gremlins/gremlins/cmd/gremlins@${GREMLINS_PIN}"
    echo "$GO_VERSION $GREMLINS_PIN" > "$GREMLINS_VERSION_FILE"
    echo "gremlins $GREMLINS_PIN built and cached in $GOBIN_DIR"
fi

case ":$PATH:" in
    *":$GOBIN_DIR:"*) ;;
    *) export PATH="$GOBIN_DIR:$PATH" ;;
esac
