// Package webapp holds the current (vanilla JS) Telegram Mini App frontend,
// embedded into the binary. internal/api serves it at / and provides the
// /api/v1 JSON API it calls. T08 replaces it with the React SPA.
package webapp

import (
	"embed"
	"io/fs"
)

//go:embed static
var staticFS embed.FS

// Static returns the Mini App files (index.html, app.js, style.css).
func Static() fs.FS {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
