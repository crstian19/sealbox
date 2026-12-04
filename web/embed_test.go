package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestNewHandler(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":                  {Data: []byte("<!doctype html>shell")},
		"robots.txt":                  {Data: []byte("User-agent: *")},
		"_app/immutable/chunks/a.js":  {Data: []byte("js")},
		"_app/version.json":           {Data: []byte("{}")},
		"_app/immutable/chunks/b.css": {Data: []byte("css")},
	}
	h := NewHandler(fsys)

	tests := []struct {
		name      string
		method    string
		path      string
		status    int
		body      string
		cache     string
		wantAllow bool
	}{
		{"root is the shell", http.MethodGet, "/", 200, "<!doctype html>shell", "no-store", false},
		{"index.html is the shell, no redirect", http.MethodGet, "/index.html", 200, "<!doctype html>shell", "no-store", false},
		{"client route is the shell", http.MethodGet, "/s/abc", 200, "<!doctype html>shell", "no-store", false},
		{"missing asset is the shell", http.MethodGet, "/_app/immutable/chunks/nope.js", 200, "<!doctype html>shell", "no-store", false},
		{"directory is never listed", http.MethodGet, "/_app/immutable/chunks/", 200, "<!doctype html>shell", "no-store", false},
		{"traversal stays inside", http.MethodGet, "/../../etc/passwd", 200, "<!doctype html>shell", "no-store", false},
		{"plain file", http.MethodGet, "/robots.txt", 200, "User-agent: *", "", false},
		{"immutable asset is cached", http.MethodGet, "/_app/immutable/chunks/a.js", 200, "js", "public, max-age=31536000, immutable", false},
		{"mutable app file is not marked immutable", http.MethodGet, "/_app/version.json", 200, "{}", "", false},
		{"post is rejected", http.MethodPost, "/", 405, "Method Not Allowed\n", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), tt.method, tt.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if got := rec.Body.String(); got != tt.body {
				t.Fatalf("body = %q, want %q", got, tt.body)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.cache {
				t.Fatalf("Cache-Control = %q, want %q", got, tt.cache)
			}
			if (rec.Header().Get("Allow") != "") != tt.wantAllow {
				t.Fatalf("Allow header = %q", rec.Header().Get("Allow"))
			}
		})
	}
}

func TestNewHandlerWithoutBuild(t *testing.T) {
	h := NewHandler(fstest.MapFS{".gitkeep": {}})
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 when the web UI is not built", rec.Code)
	}
}
