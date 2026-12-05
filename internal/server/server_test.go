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
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/go-cmp/cmp"

	"github.com/crstian19/sealbox/internal/store"
)

// storetestClock is a minimal real clock for tests that do not need time control.
type storetestClock struct{}

func (storetestClock) Now() time.Time { return time.Now() }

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
	return New(Deps{
		Logger: logger,
		SPA:    spaStub,
		Store:  store.NewMemory(storetestClock{}),
	}), &logs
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
		{"exactly /api is a json 404", "/api", http.StatusNotFound, `"title":"Not Found"`},
		{"head / is the shell", "/", http.StatusOK, "spa"},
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

func TestMethods(t *testing.T) {
	h, _ := newTestHandler(t)
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
	}{
		{"post to healthz is 405", http.MethodPost, "/healthz", http.StatusMethodNotAllowed},
		{"put to api ping is 405", http.MethodPut, "/api/ping", http.StatusMethodNotAllowed},
		{"head root is the shell", http.MethodHead, "/", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus {
				t.Fatalf("%s %s status = %d, want %d", tt.method, tt.path, rec.Code, tt.wantStatus)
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
	if diff := cmp.Diff(routes, want); diff != "" {
		t.Errorf("logged routes diff (-got +want):\n%s", diff)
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
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	h := newHandlers(logger, spaStub, func(r chi.Router) {
		r.Get("/boom", func(http.ResponseWriter, *http.Request) { panic("boom") })
	}, nil, nil)

	rec := get(t, h.Public, "/boom")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", rec.Code)
	}

	// Recoverer logs its own stack trace line; the request line is the last.
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	var entry struct {
		Msg    string `json:"msg"`
		Route  string `json:"route"`
		Status int    `json:"status"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &entry); err != nil {
		t.Fatalf("log line is not JSON: %v", err)
	}
	want := struct {
		Msg    string `json:"msg"`
		Route  string `json:"route"`
		Status int    `json:"status"`
	}{"request", "/boom", 500}
	if diff := cmp.Diff(want, entry); diff != "" {
		t.Fatalf("request log (-want +got):\n%s", diff)
	}

	body := get(t, h.Metrics, "/metrics").Body.String()
	if !strings.Contains(body, `sealbox_http_requests_total{code="5xx",method="GET",route="/boom"} 1`) {
		t.Fatalf("metrics lack the 5xx for the panic:\n%s", body)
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
