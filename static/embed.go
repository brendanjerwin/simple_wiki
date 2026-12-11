// Package static provides embedded static content.
package static

import (
	"embed"
)

//go:embed templates/index.tmpl
var IndexTemplate string // IndexTemplate is the main HTML template.

//go:embed templates/bare.tmpl
var BareTemplate string // BareTemplate is the bare app-mode HTML shell.

//go:generate bash -c "../scripts/ensure_bun_install.sh && cd js && bun run typecheck && bun run build"
//go:embed css img manifest.json templates text vendor all:js/dist all:cli all:extensions
var StaticContent embed.FS // StaticContent contains all embedded static files.
