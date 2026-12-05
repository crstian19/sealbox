package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net"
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
	h, logs := newTestHandlers(t)
	return h.Public, logs
}

func newTestHandlers(t *testing.T) (Handlers, *bytes.Buffer) {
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
		{"unknown api path is a json 404", "/api/nope", http.StatusNotFound, `"title":"Not Found"`},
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
				"Referrer-Policy":              "no-referrer",
				"X-Content-Type-Options":       "nosniff",
				"X-Frame-Options":              "DENY",
				"Cross-Origin-Opener-Policy":   "same-origin",
				"Cross-Origin-Resource-Policy": "same-origin",
				"Permissions-Policy":           "camera=(), microphone=(), geolocation=(), payment=(), usb=()",
			} {
				if v := got.Get(name); v != want {
					t.Errorf("%s = %q, want %q", name, v, want)
				}
			}
			if noStore := got.Get("Cache-Control") == "no-store"; noStore != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", noStore, tt.wantNoStore)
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
	seen := map[string]bool{}
	for _, inbound := range []string{"", "attacker\ninjected"} {
		logs.Reset()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
		if inbound != "" {
			req.Header.Set("X-Request-Id", inbound)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		var entry struct {
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
			t.Fatalf("log line is not JSON: %v", err)
		}
		if len(entry.RequestID) != 26 {
			t.Fatalf("request_id = %q, want a 26-char random id", entry.RequestID)
		}
		if got := rec.Header().Get("X-Request-Id"); got != entry.RequestID {
			t.Fatalf("X-Request-Id = %q, want the logged id %q", got, entry.RequestID)
		}
		if seen[entry.RequestID] {
			t.Fatalf("request_id %q repeated", entry.RequestID)
		}
		seen[entry.RequestID] = true
	}
}

func TestObservePanicIsLoggedAs500(t *testing.T) {
	panicRoute = "/healthz"
	t.Cleanup(func() { panicRoute = "" })

	h, logs := newTestHandler(t)
	h2, _ := newTestHandlers(t)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", rec.Code)
	}

	var entry struct {
		Msg    string `json:"msg"`
		Level  string `json:"level"`
		Status int    `json:"status"`
	}
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatalf("log line is not JSON: %v", err)
	}
	if entry.Msg != "request" || entry.Level != "INFO" || entry.Status != 500 {
		t.Fatalf("log entry = %+v, want msg=request level=INFO status=500", entry)
	}

	panicRoute = "/healthz"
	t.Cleanup(func() { panicRoute = "" })
	h2.Public.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil))

	body := get(t, h2.Metrics, "/metrics").Body.String()
	if !strings.Contains(body, `code="5xx"`) {
		t.Fatalf("metrics lack 5xx code class for panic: %s", body)
	}
}

func TestMetrics(t *testing.T) {
	h, _ := newTestHandlers(t)

	get(t, h.Public, "/healthz")
	get(t, h.Public, "/s/c2VjcmV0LWlk")
	req := httptest.NewRequestWithContext(t.Context(), "PROPFIND", "/healthz", nil)
	h.Public.ServeHTTP(httptest.NewRecorder(), req)

	rec := get(t, h.Metrics, "/metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`sealbox_http_requests_total{code="2xx",method="GET",route="/healthz"} 1`,
		`sealbox_http_requests_total{code="2xx",method="GET",route="spa"} 1`,
		`method="other"`,
		`sealbox_http_request_duration_seconds_bucket`,
		`go_goroutines`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output lacks %q", want)
		}
	}
	for _, leak := range []string{"c2VjcmV0LWlk", "PROPFIND"} {
		if strings.Contains(body, leak) {
			t.Errorf("metrics output contains %q", leak)
		}
	}
}

func TestMetricsNotOnPublicHandler(t *testing.T) {
	h, _ := newTestHandlers(t)
	if body := get(t, h.Public, "/metrics").Body.String(); body != "spa" {
		t.Fatalf("public /metrics = %q, want the SPA fallback", body)
	}
}

func TestMetricsAreIsolatedPerServer(t *testing.T) {
	a, _ := newTestHandlers(t)
	b, _ := newTestHandlers(t)
	get(t, a.Public, "/healthz")
	if strings.Contains(get(t, b.Metrics, "/metrics").Body.String(), `route="/healthz"`) {
		t.Fatal("a request on one server shows up in another server's metrics")
	}
}

func TestOversizedHeaderGets431(t *testing.T) {
	h, _ := newTestHandlers(t)
	srv := NewHTTPServer("127.0.0.1:0", h.Public, slog.Default())
	lc := net.ListenConfig{}
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv.Addr = ln.Addr().String()
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", srv.Addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()

	big := strings.Repeat("x", 32*1024)
	req := "GET /healthz HTTP/1.1\r\nHost: " + srv.Addr + "\r\nX-Big: " + big + "\r\nConnection: close\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatalf("write: %v", err)
	}

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("oversized header status = %d, want 431", resp.StatusCode)
	}
}

func TestReadiness(t *testing.T) {
	h, _ := newTestHandlers(t)

	if got := get(t, h.Public, "/readyz").Code; got != http.StatusOK {
		t.Fatalf("readyz = %d, want 200", got)
	}

	h.BeginShutdown()
	if got := get(t, h.Public, "/readyz").Code; got != http.StatusServiceUnavailable {
		t.Fatalf("readyz after BeginShutdown = %d, want 503", got)
	}

	if got := get(t, h.Public, "/healthz").Code; got != http.StatusOK {
		t.Fatalf("healthz still 200 after BeginShutdown, got %d", got)
	}
}
