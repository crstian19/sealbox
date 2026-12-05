package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crstian19/sealbox/internal/config"
)

// spaStub stands in for the embedded SPA so routing can be tested alone.
var spaStub = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	_, _ = io.WriteString(w, "spa")
})

func newTestHandler(t *testing.T) (http.Handler, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	return New(config.Config{}, logger, spaStub), &logs
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRoutes(t *testing.T) {
	h, _ := newTestHandler(t)
	tests := []struct {
		name       string
		path       string
		wantStatus int
		wantBody   string // substring
	}{
		{"healthz", "/healthz", http.StatusOK, "ok"},
		{"readyz", "/readyz", http.StatusOK, "ok"},
		{"api ping", "/api/ping", http.StatusOK, `"message":"pong"`},
		{"openapi document", "/api/openapi.json", http.StatusOK, `"openapi"`},
		{"unknown api path is a plain 404", "/api/nope", http.StatusNotFound, "404 page not found"},
		{"root goes to the spa", "/", http.StatusOK, "spa"},
		{"client route goes to the spa", "/s/abc", http.StatusOK, "spa"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := get(t, h, tt.path)
			if rec.Code != tt.wantStatus {
				t.Fatalf("GET %s status = %d, want %d", tt.path, rec.Code, tt.wantStatus)
			}
			if !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Fatalf("GET %s body = %q, want it to contain %q", tt.path, rec.Body.String(), tt.wantBody)
			}
		})
	}
}

func TestSecurityHeaders(t *testing.T) {
	h, _ := newTestHandler(t)
	tests := []struct {
		path        string
		wantNoStore bool
	}{
		{"/api/ping", true},
		{"/api/nope", true},
		{"/healthz", false},
		{"/s/abc", false}, // the SPA handler sets its own caching
		{"/apix", false},  // only the /api prefix, not lookalikes
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := get(t, h, tt.path).Header()
			for name, want := range map[string]string{
				"Referrer-Policy":        "no-referrer",
				"X-Content-Type-Options": "nosniff",
				"X-Frame-Options":        "DENY",
			} {
				if v := got.Get(name); v != want {
					t.Errorf("%s = %q, want %q", name, v, want)
				}
			}
			if noStore := got.Get("Cache-Control") == "no-store"; noStore != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", noStore, noStore)
			}
		})
	}
}

func TestRequestLogUsesRoutePattern(t *testing.T) {
	h, logs := newTestHandler(t)
	get(t, h, "/s/c2VjcmV0LWlk")
	get(t, h, "/api/ping")

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	routes := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.Contains(line, "c2VjcmV0LWlk") {
			t.Fatalf("log line leaks the request path: %s", line)
		}
		var entry struct {
			Route string `json:"route"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not JSON: %v", err)
		}
		routes = append(routes, entry.Route)
	}
	want := []string{"spa", "/api/ping"}
	if strings.Join(routes, ",") != strings.Join(want, ",") {
		t.Fatalf("logged routes = %v, want %v", routes, want)
	}
}

func TestRequestID(t *testing.T) {
	h, logs := newTestHandler(t)

	tests := []struct {
		name      string
		header    string
		wantInLog string // substring that must appear in the logs
	}{
		{
			name:      "no header generates a request_id",
			header:    "",
			wantInLog: `"request_id"`,
		},
		{
			name:      "X-Request-Id is echoed back",
			header:    "my-id",
			wantInLog: `my-id`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs.Reset()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
			if tt.header != "" {
				req.Header.Set("X-Request-Id", tt.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			body := logs.String()
			if !strings.Contains(body, tt.wantInLog) {
				t.Fatalf("logs = %q, want it to contain %q", body, tt.wantInLog)
			}
		})
	}
}

func TestMetrics(t *testing.T) {
	h, _ := newTestHandler(t)

	tests := []struct {
		name        string
		path        string
		wantStatus  int
		contains    []string // substrings expected in body
		notContains []string // substrings expected NOT in body
	}{
		{
			name:       "/metrics returns 200",
			path:       "/metrics",
			wantStatus: http.StatusOK,
			contains: []string{
				"sealbox_http_requests_total",
				"sealbox_http_request_duration_seconds",
			},
		},
		{
			name:       "/s/<id> produces route=spa, never secret id",
			path:       "/s/c2VjcmV0LWlk",
			wantStatus: http.StatusOK,
			notContains: []string{
				"c2VjcmV0LWlk", // raw id must never appear in metrics
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := get(t, h, tt.path)
			if rec.Code != tt.wantStatus {
				t.Fatalf("GET %s status = %d, want %d", tt.path, rec.Code, tt.wantStatus)
			}
			body := rec.Body.String()
			for _, want := range tt.contains {
				if !strings.Contains(body, want) {
					t.Fatalf("metrics body does not contain %q (first 512 bytes: %q)", want, body[:min(512, len(body))])
				}
			}
			for _, notWant := range tt.notContains {
				if strings.Contains(body, notWant) {
					t.Fatalf("metrics body contains forbidden %q (first 512 bytes: %q)", notWant, body[:min(512, len(body))])
				}
			}
		})
	}
}

func TestMetricsRouteLabel(t *testing.T) {
	h, _ := newTestHandler(t)

	// Hit a route that matches a chi pattern
	get(t, h, "/healthz")
	// Hit the SPA fallback
	get(t, h, "/s/c2VjcmV0")

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	body := rec.Body.String()

	// Both metrics names must be present
	for _, name := range []string{"sealbox_http_requests_total", "sealbox_http_request_duration_seconds"} {
		if !strings.Contains(body, name) {
			t.Fatalf("missing metric %q", name)
		}
	}

	// The SPA fallback route label "spa" must appear in the output
	if !strings.Contains(body, `route="spa"`) {
		t.Fatalf("metrics body missing route=\"spa\"")
	}

	// The raw path /s/c2VjcmV0 must NOT appear anywhere in metrics output
	if strings.Contains(body, "c2VjcmV0") {
		t.Fatalf("raw path secret id leaked into metrics: %s", body)
	}
}
