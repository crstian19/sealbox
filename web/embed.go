// Package web embeds the SvelteKit build output and serves it as an SPA.
//
// `just build` runs the web build before `go build`. Without it, build/
// only holds .gitkeep and every page answers 503, so the Go code still
// compiles, lints and tests on a fresh checkout.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:build
var buildFS embed.FS

// Handler serves the embedded SPA build.
func Handler() http.Handler {
	sub, err := fs.Sub(buildFS, "build")
	if err != nil {
		panic("web: embedded build directory missing: " + err.Error())
	}
	return NewHandler(sub)
}

// NewHandler serves the files in fsys. Paths that are not regular files get
// index.html, so the client router handles /s/<id> and friends. Directories
// are never listed.
func NewHandler(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(r.URL.Path, "/")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(fsys, name); err == nil && info.Mode().IsRegular() {
				if strings.HasPrefix(name, "_app/immutable/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else if name == "_app/version.json" {
					w.Header().Set("Cache-Control", "no-cache")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		// Paths under _app/ that do not exist are asset misses, not client
		// routes: serve a plain 404 so the SPA shell never leaks into them.
		if strings.HasPrefix(name, "_app/") {
			http.NotFound(w, r)
			return
		}
		serveIndex(w, fsys)
	})
}

// trustedTypesCSP is the Trusted Types half of the CSP.
//
// It travels as a header on the shell, next to the hashed policy SvelteKit
// bakes into the meta tag; both apply, and this one adds the two directives
// below. A header is the only channel that can carry the report-only variant
// used to list the sinks, and the server is what knows which response is the
// document.
//
// svelte-trusted-html is the policy Svelte 5 creates for its own compiled
// templates, and every innerHTML in the bundle goes through it. The app owns
// no policy and no sink of its own, so no other name is allowed here. There is
// no 'allow-duplicates': the framework creates the policy once per document,
// and a build that created it twice must fail loudly instead of keeping the
// second one without a word.
const trustedTypesCSP = "require-trusted-types-for 'script'; trusted-types svelte-trusted-html"

// serveIndex writes the SPA shell. It is never cached: secret, request and
// manage pages are all this document, and it is the only
// response that carries the Trusted Types policy.
func serveIndex(w http.ResponseWriter, fsys fs.FS) {
	index, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		http.Error(w, "web UI not built", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", trustedTypesCSP)
	_, _ = w.Write(index)
}
