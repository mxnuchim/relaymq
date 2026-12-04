package ui

import (
	"io/fs"
	"net/http/httptest"
	"strings"
	"testing"
)

// firstAsset returns the path of one embedded asset with the given
// extension. Asset names carry content hashes, so tests look them up rather
// than hard-coding them.
func firstAsset(t *testing.T, ext string) string {
	t.Helper()
	entries, err := fs.ReadDir(embedded, "dist/assets")
	if err != nil {
		t.Fatalf("the embedded bundle has no assets directory: %v (run `make ui-build`)", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ext) {
			return "/assets/" + e.Name()
		}
	}
	t.Fatalf("the embedded bundle has no %s asset", ext)
	return ""
}

func TestHandlerServesTheApp(t *testing.T) {
	h := Handler()
	js := firstAsset(t, ".js")
	font := firstAsset(t, ".woff2")

	tests := []struct {
		name, method, path string
		wantStatus         int
		wantType           string
		wantCache          string
		wantBody           string // a substring, when set
		wantCSP            bool
	}{
		{name: "the root serves the app shell", method: "GET", path: "/", wantStatus: 200, wantType: "text/html; charset=utf-8", wantCache: "no-cache", wantBody: `<div id="root">`, wantCSP: true},
		{name: "index.html is the same shell", method: "GET", path: "/index.html", wantStatus: 200, wantType: "text/html; charset=utf-8", wantCache: "no-cache", wantBody: `<div id="root">`, wantCSP: true},
		{name: "a hashed script is cached forever", method: "GET", path: js, wantStatus: 200, wantType: "text/javascript; charset=utf-8", wantCache: "public, max-age=31536000, immutable"},
		{name: "a bundled font has its own type", method: "GET", path: font, wantStatus: 200, wantType: "font/woff2", wantCache: "public, max-age=31536000, immutable"},
		{name: "HEAD works like GET without a body", method: "HEAD", path: "/", wantStatus: 200, wantType: "text/html; charset=utf-8", wantCache: "no-cache"},
		{name: "a missing asset is a 404, not the app", method: "GET", path: "/assets/nope.js", wantStatus: 404},
		{name: "an unknown path is a 404, not the app", method: "GET", path: "/queues/emails", wantStatus: 404},
		{name: "a path climbing out of dist stays inside it", method: "GET", path: "/../ui.go", wantStatus: 404},
		{name: "the UI refuses writes", method: "POST", path: "/", wantStatus: 405},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			res := rec.Result()

			if res.StatusCode != tt.wantStatus {
				t.Fatalf("%s %s answered %d, want %d", tt.method, tt.path, res.StatusCode, tt.wantStatus)
			}
			if tt.wantType != "" {
				if got := res.Header.Get("Content-Type"); got != tt.wantType {
					t.Errorf("Content-Type is %q, want %q", got, tt.wantType)
				}
			}
			if tt.wantCache != "" {
				if got := res.Header.Get("Cache-Control"); got != tt.wantCache {
					t.Errorf("Cache-Control is %q, want %q", got, tt.wantCache)
				}
			}
			if tt.wantBody != "" && !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("the body does not contain %q", tt.wantBody)
			}
			if tt.method == "HEAD" && rec.Body.Len() != 0 {
				t.Errorf("HEAD returned a %d-byte body, want none", rec.Body.Len())
			}
			csp := res.Header.Get("Content-Security-Policy")
			if tt.wantCSP && !strings.Contains(csp, "connect-src 'self'") {
				t.Errorf("Content-Security-Policy is %q, want it to allow connections to the broker only", csp)
			}
		})
	}
}

// The policy is what holds the UI to "no network calls except to the
// broker": if a dependency ever tried to reach a CDN, the browser would
// refuse. This pins that nothing outside 'self' is allowed.
func TestContentSecurityPolicyAllowsOnlyTheBroker(t *testing.T) {
	for _, directive := range strings.Split(contentSecurityPolicy, ";") {
		for _, source := range strings.Fields(directive)[1:] {
			switch source {
			case "'self'", "'none'", "data:":
			default:
				t.Errorf("directive %q allows %s, want only 'self', 'none' or data:", strings.TrimSpace(directive), source)
			}
		}
	}
}
