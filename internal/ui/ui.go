// Package ui serves RelayMQ's web interface from files embedded in the
// binary.
//
// The app is built from web/ by Vite into dist/, and dist/ is committed, so a
// plain `go build` produces the whole product with no Node installed (pillar
// 1; DECISIONS "The built bundle is committed and embedded"). `make ui-check`
// fails when the committed bundle is stale.
package ui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed all:dist
var embedded embed.FS

// contentSecurityPolicy enforces "local-first" in the browser: the page may
// load scripts, styles, fonts and images only from the broker itself, and
// may talk to nothing but the broker. There are no CDNs, no analytics and no
// telemetry to allow, so there is nothing to list.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; " +
	"font-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"

// contentTypes covers what the build emits. Go's built-in MIME table has no
// entry for .woff2, and falling back to the OS tables would make the answer
// depend on the machine, so every type the app uses is listed here.
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
	".png":   "image/png",
	".json":  "application/json",
}

// Handler serves the embedded app. Only GET and HEAD are allowed.
//
//   - "/" and "/index.html" serve the app shell, never cached, so a new
//     binary's UI is picked up on the next load.
//   - "/assets/..." are content-hashed by the build, so they are cached
//     forever.
//   - Anything else that is not a file is a 404. The app routes with the URL
//     hash (#/q/emails), so no path needs to fall back to index.html.
func Handler() http.Handler {
	dist, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic("ui: embedded dist missing: " + err.Error()) // a build mistake, not a runtime condition
	}
	return &handler{files: dist}
}

type handler struct {
	files fs.FS
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	data, err := fs.ReadFile(h.files, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	hdr := w.Header()
	if ct, ok := contentTypes[path.Ext(name)]; ok {
		hdr.Set("Content-Type", ct)
	}
	hdr.Set("X-Content-Type-Options", "nosniff")
	if strings.HasPrefix(name, "assets/") {
		hdr.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		hdr.Set("Cache-Control", "no-cache")
	}
	if name == "index.html" {
		hdr.Set("Content-Security-Policy", contentSecurityPolicy)
		hdr.Set("Referrer-Policy", "no-referrer")
	}
	// ServeContent handles HEAD, Range and If-Modified-Since. Embedded files
	// have no modification time, so the zero time disables that header.
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}
