// Package web embeds the operator UI and the overlay page.
package web

import "embed"

//go:embed index.html overlay.html assets
var FS embed.FS
