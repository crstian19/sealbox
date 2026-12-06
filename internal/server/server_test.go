package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

	"github.com/crstian19/sealbox/internal/config"
	"github.com/crstian19/sealbox/internal/secret"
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
	}, nil, nil, nil, nil, secret.RateLimitConfig{}, config.BrandConfig{})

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

func TestReadinessWithReadyHook(t *testing.T) {
	tests := []struct {
		name       string
		readyErr   error
		wantStatus int
	}{
		{"ready hook succeeds", nil, http.StatusOK},
		{"ready hook fails", fmt.Errorf("valkey down"), http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			h := New(Deps{
				Logger: logger,
				SPA:    spaStub,
				Store:  store.NewMemory(storetestClock{}),
				Ready:  func(context.Context) error { return tt.readyErr },
			})
			if got := get(t, h.Public, "/readyz").Code; got != tt.wantStatus {
				t.Fatalf("readyz = %d, want %d", got, tt.wantStatus)
			}
			if got := get(t, h.Public, "/healthz").Code; got != http.StatusOK {
				t.Fatalf("healthz = %d, want 200", got)
			}
		})
	}
}

func TestReadinessReadyHookTimeout(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	h := New(Deps{
		Logger: logger,
		SPA:    spaStub,
		Store:  store.NewMemory(storetestClock{}),
		Ready: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
	})
	if got := get(t, h.Public, "/readyz").Code; got != http.StatusServiceUnavailable {
		t.Fatalf("readyz with a timed-out hook = %d, want 503", got)
	}
}

func TestBrandRoutes(t *testing.T) {
	// PNG data: a valid 1×1 PNG.
	pngData := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB\x60\x82")
	// Valid SVG.
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32"/></svg>`)
	// Brand CSS.
	cssData := []byte(`:root { --brand: oklch(0.5 0.2 200); }`)

	h, _ := newSecretTestHandler(t, &secretTestClock{})

	// Branding JSON: defaults (no logo, no favicon, no footer links).
	rec := get(t, h, "/branding.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("branding.json status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("branding.json cache-control = %q, want no-cache", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("branding.json nosniff missing")
	}
	var bmap map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &bmap); err != nil {
		t.Fatalf("branding.json unmarshal: %v", err)
	}
	if bmap["name"] != "sealbox" || bmap["defaultLang"] != "en" || bmap["hasLogo"] != false || bmap["hasFavicon"] != false || bmap["footerLinks"] != nil {
		t.Errorf("branding.json body = %v", bmap)
	}

	// Logo/favicon not set: 404.
	for _, path := range []string{"/brand/logo", "/brand/favicon"} {
		rec := get(t, h, path)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", path, rec.Code)
		}
	}

	// CSS not set: 200 with empty body.
	rec = get(t, h, "/brand.css")
	if rec.Code != http.StatusOK {
		t.Fatalf("brand.css status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Errorf("brand.css content-type = %q", rec.Header().Get("Content-Type"))
	}
	if len(rec.Body.Bytes()) != 0 {
		t.Errorf("brand.css body should be empty, got %d bytes", len(rec.Body.Bytes()))
	}

	// Serve with a custom brand (logo PNG, favicon SVG, CSS, footer links).
	h2 := New(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		SPA:    spaStub,
		Store:  store.NewMemory(storetestClock{}),
		Brand: config.BrandConfig{
			Name:        "Acme",
			Logo:        pngData,
			LogoType:    "image/png",
			Favicon:     svgData,
			FaviconType: "image/svg+xml",
			CSS:         cssData,
			FooterLinks: []config.FooterLink{
				{Label: "Acme", URL: "https://acme.example"},
			},
		},
	})

	// branding.json with brand set.
	rec = get(t, h2.Public, "/branding.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("branding.json status = %d, want 200", rec.Code)
	}
	var brandOut brandingJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &brandOut); err != nil {
		t.Fatalf("branding.json unmarshal: %v", err)
	}
	if brandOut.Name != "Acme" || brandOut.DefaultLang != "en" || !brandOut.HasLogo || !brandOut.HasFavicon || len(brandOut.FooterLinks) != 1 {
		t.Errorf("branding.json = %+v", brandOut)
	}

	// Logo: 200, correct type, ETag, nosniff.
	rec = get(t, h2.Public, "/brand/logo")
	if rec.Code != http.StatusOK {
		t.Fatalf("brand/logo status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("brand/logo content-type = %q", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("ETag") == "" {
		t.Error("brand/logo missing ETag")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("brand/logo missing nosniff")
	}
	if !bytes.Equal(rec.Body.Bytes(), pngData) {
		t.Error("brand/logo body mismatch")
	}

	// Favicon SVG: 200, content-type, nosniff, CSP.
	rec = get(t, h2.Public, "/brand/favicon")
	if rec.Code != http.StatusOK {
		t.Fatalf("brand/favicon status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("brand/favicon content-type = %q", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("brand/favicon missing nosniff")
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("brand/favicon CSP missing sandbox: %q", csp)
	}

	// CSS: 200, correct type, ETag.
	rec = get(t, h2.Public, "/brand.css")
	if rec.Code != http.StatusOK {
		t.Fatalf("brand.css status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Errorf("brand.css content-type = %q", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("ETag") == "" {
		t.Error("brand.css missing ETag")
	}
	if !bytes.Equal(rec.Body.Bytes(), cssData) {
		t.Error("brand.css body mismatch")
	}
}

// --- Item 7: Tests on the real stack (server.New with SecretConfig) ---

// secretTestClock is a minimal injectable clock for tests.
type secretTestClock struct{ now time.Time }

func (c *secretTestClock) Now() time.Time          { return c.now }
func (c *secretTestClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

// secretTestConfig is the config used by the full-stack tests.
var secretTestConfig = secret.Config{
	MaxTextBytes:      65536,
	DefaultViews:      1,
	MaxViews:          store.MaxViews,
	DefaultExpiry:     24 * time.Hour,
	MaxExpiry:         store.MaxExpiry,
	MaxFailedAttempts: 3,
}

// newSecretTestHandler builds the full stack with secret endpoints.
func newSecretTestHandler(t *testing.T, clk *secretTestClock) (http.Handler, store.Store) { //nolint:unparam // store is used by reserveForTest callers
	t.Helper()
	s := store.NewMemory(clk)
	h := New(Deps{
		Logger:       slog.New(slog.NewJSONHandler(io.Discard, nil)),
		SPA:          spaStub,
		Store:        s,
		SecretConfig: &secretTestConfig,
	})
	return h.Public, s
}

// reserveForTest reserves a secret and returns the response body.
func reserveForTest(t *testing.T, h http.Handler, views int, expirySeconds int) map[string]any {
	t.Helper()
	body := fmt.Sprintf(`{"views":%d,"expiry_seconds":%d}`, views, expirySeconds)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("reserve: status = %d, body = %s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal reserve: %v", err)
	}
	return resp
}

// TestSecretFullStack exercises the secret endpoints on the real server.New stack.
func TestSecretFullStack(t *testing.T) {
	clk := &secretTestClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h, s := newSecretTestHandler(t, clk)

	// 1. Reserve a secret.
	res := reserveForTest(t, h, 2, 3600)
	id := res["id"].(string)
	creatorToken := res["creator_token"].(string)

	// 2. Meta before complete returns 404 (uniform).
	metaRec := httptest.NewRecorder()
	metaReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/secrets/"+id+"/meta", nil)
	metaReq.Header.Set("Authorization", "Sealbox "+creatorToken)
	h.ServeHTTP(metaRec, metaReq)
	if metaRec.Code != http.StatusNotFound {
		t.Errorf("meta before complete: status = %d, want %d", metaRec.Code, http.StatusNotFound)
	}

	// 3. Complete with empty body: store lookup fails for pending secret → 404.
	compRec := httptest.NewRecorder()
	compReq := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/secrets/"+id+"/complete", strings.NewReader(`{}`))
	compReq.Header.Set("Authorization", "Sealbox "+creatorToken)
	compReq.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(compRec, compReq)
	if compRec.Code != http.StatusNotFound {
		t.Errorf("complete empty body: status = %d, want %d", compRec.Code, http.StatusNotFound)
	}

	// 4. Burn with creator token on pending secret → 404 (uniform).
	burnRec := httptest.NewRecorder()
	burnReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets/"+id+"/burn", nil)
	burnReq.Header.Set("Authorization", "Sealbox "+creatorToken)
	h.ServeHTTP(burnRec, burnReq)
	if burnRec.Code != http.StatusNotFound {
		t.Errorf("burn pending: status = %d, want %d", burnRec.Code, http.StatusNotFound)
	}

	// 5. Unknown id returns uniform 404.
	unknownRec := httptest.NewRecorder()
	unknownReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/secrets/AAAAAAAAAAAAAAAAAAAAAA/meta", nil)
	unknownReq.Header.Set("Authorization", "Sealbox "+creatorToken)
	h.ServeHTTP(unknownRec, unknownReq)
	if unknownRec.Code != http.StatusNotFound {
		t.Errorf("unknown id meta: status = %d, want %d", unknownRec.Code, http.StatusNotFound)
	}

	// 6. Verify security headers on API responses.
	apiRec := httptest.NewRecorder()
	apiReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/secrets/"+id+"/meta", nil)
	apiReq.Header.Set("Authorization", "Sealbox "+creatorToken)
	h.ServeHTTP(apiRec, apiReq)
	for name, want := range map[string]string{
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
		"Content-Type":           "application/problem+json",
	} {
		if v := apiRec.Header().Get(name); v != want {
			t.Errorf("%s = %q, want %q", name, v, want)
		}
	}

	_ = s
}
