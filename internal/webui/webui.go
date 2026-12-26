// Package webui serves the React SPA (web/) embedded into the binary.
//
// `make web` (or the Docker node stage) builds web/ into internal/webui/dist,
// which is embedded here. Only dist/.gitkeep is committed, so a plain
// `go build` works without Node; it then serves a short "not built" page.
//
// Routing: real files are served as-is — hashed /assets/* with a one-year
// immutable cache; every other non-/api path falls back to index.html (no-cache)
// so client-side routes like /watches/5 survive a reload.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var dist embed.FS

const notBuilt = `<!doctype html><meta charset="utf-8"><title>Train Watch</title>
<p style="font-family:sans-serif;padding:2rem">The web UI is not built into this binary — run <code>make web</code> and rebuild.</p>`

// Handler serves the SPA.
func Handler() http.Handler {
	root, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return handler(root)
}

func handler(root fs.FS) http.Handler {
	files := http.FileServerFS(root)
	index, _ := fs.ReadFile(root, "index.html")
	serveIndex := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if len(index) == 0 {
			_, _ = w.Write([]byte(notBuilt))
			return
		}
		_, _ = w.Write(index)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p == "" || p == "index.html" {
			serveIndex(w)
			return
		}
		if st, err := fs.Stat(root, p); err == nil && !st.IsDir() && !strings.HasPrefix(path.Base(p), ".") {
			if strings.HasPrefix(p, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			}
			files.ServeHTTP(w, r)
			return
		}
		// A missing file that looks like an asset is a real 404, not a route.
		if strings.HasPrefix(p, "assets/") || path.Ext(p) != "" {
			http.NotFound(w, r)
			return
		}
		serveIndex(w)
	})
}
