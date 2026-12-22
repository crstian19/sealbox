package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/go-cmp/cmp"

	"github.com/crstian19/sealbox/internal/auth"
	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/config"
	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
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
		{"put to the openapi document is 405", http.MethodPut, "/api/openapi.json", http.StatusMethodNotAllowed},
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
		{"/api/openapi.json", true},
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

// TestHSTS checks the Strict-Transport-Security header: present only when the
// instance knows its public URL is https and dev is off, without
// includeSubDomains or preload.
func TestHSTS(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		dev       bool
		want      string
	}{
		{name: "https public url outside dev", publicURL: "https://sealbox.example", dev: false, want: "max-age=31536000"},
		{name: "https public url in dev", publicURL: "https://sealbox.example", dev: true, want: ""},
		{name: "http public url in dev", publicURL: "http://127.0.0.1:8080", dev: true, want: ""},
		{name: "http public url outside dev", publicURL: "http://sealbox.example", dev: false, want: ""},
		{name: "no public url", publicURL: "", dev: false, want: ""},
	}
	paths := []string{"/healthz", "/api/openapi.json", "/api/nope", "/s/abc", "/branding.json"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := New(Deps{
				Logger:    slog.New(slog.NewJSONHandler(io.Discard, nil)),
				SPA:       spaStub,
				Store:     store.NewMemory(storetestClock{}),
				PublicURL: tt.publicURL,
				Dev:       tt.dev,
			})
			for _, path := range paths {
				got := get(t, h.Public, path).Header().Get("Strict-Transport-Security")
				if got != tt.want {
					t.Errorf("%s: Strict-Transport-Security = %q, want %q", path, got, tt.want)
				}
			}
		})
	}
}

func TestRequestLogUsesRoutePattern(t *testing.T) {
	h, logs := newTestHandler(t)
	get(t, h, "/s/c2VjcmV0LWlk")
	get(t, h, "/api/openapi.json")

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
	want := []string{"spa", "/api/openapi.json"}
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
	h := newHandlers(Deps{Logger: logger, SPA: spaStub}, func(r chi.Router) {
		r.Get("/boom", func(http.ResponseWriter, *http.Request) { panic("boom") })
	})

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
	if !strings.Contains(body, `sealbox_http_requests_total{code="5xx",method="GET",route="/boom",status="500"} 1`) {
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
	// A bubble, so the two seconds of the deadline pass at once.
	synctest.Test(t, func(t *testing.T) {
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
	})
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
	if bmap["name"] != "sealbox" || bmap["defaultLang"] != "en" || bmap["brandPreset"] != "terminal" || bmap["hasBrandCSS"] != false || bmap["hasLogo"] != false || bmap["hasFavicon"] != false || bmap["footerLinks"] != nil || bmap["themePicker"] != true || bmap["themeStyle"] != "neutral" || bmap["intro"] != "short" {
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
			ThemePicker: true,
			ThemeStyle:  "material",
			Intro:       "full",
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
	if brandOut.Name != "Acme" || brandOut.DefaultLang != "en" || brandOut.BrandPreset != "terminal" || brandOut.ThemeStyle != "material" || brandOut.Intro != "full" || !brandOut.HasBrandCSS || !brandOut.HasLogo || !brandOut.HasFavicon || !brandOut.ThemePicker || len(brandOut.FooterLinks) != 1 {
		t.Errorf("branding.json = %+v", brandOut)
	}

	// The picker is part of the branding: an operator turns it off with
	// SEALBOX_THEME_PICKER=false and the UI stops offering other palettes.
	h3 := New(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		SPA:    spaStub,
		Store:  store.NewMemory(storetestClock{}),
		Brand:  config.BrandConfig{Name: "Fixed", DefaultLang: "en", ThemePicker: false},
	})
	rec = get(t, h3.Public, "/branding.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("branding.json status = %d, want 200", rec.Code)
	}
	var fixedOut brandingJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &fixedOut); err != nil {
		t.Fatalf("branding.json unmarshal: %v", err)
	}
	if fixedOut.ThemePicker {
		t.Error("branding.json themePicker = true, want false with SEALBOX_THEME_PICKER=false")
	}
	if fixedOut.ThemeStyle != "neutral" {
		t.Errorf("branding.json themeStyle = %q, want neutral by default", fixedOut.ThemeStyle)
	}
	if fixedOut.Intro != "short" {
		t.Errorf("branding.json intro = %q, want short by default", fixedOut.Intro)
	}

	// The instance preset travels in branding.json, and the static favicon
	// kit follows it: the header mark is inline, the icons stay on the env
	// preset because an icon file cannot follow a per-browser choice.
	h4 := New(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		SPA:    spaStub,
		Store:  store.NewMemory(storetestClock{}),
		Brand:  config.BrandConfig{Name: "Lacre", DefaultLang: "en", BrandPreset: "lacre", ThemePicker: true},
	})
	rec = get(t, h4.Public, "/branding.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("branding.json status = %d, want 200", rec.Code)
	}
	var presetOut brandingJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &presetOut); err != nil {
		t.Fatalf("branding.json unmarshal: %v", err)
	}
	if presetOut.BrandPreset != "lacre" {
		t.Errorf("branding.json brandPreset = %q, want lacre", presetOut.BrandPreset)
	}
	for _, path := range []string{"/favicon.svg", "/favicon.ico", "/favicon.png", "/apple-touch-icon.png", "/icon-192.png", "/icon-512.png", "/maskable-512.png", "/site.webmanifest"} {
		rec := get(t, h4.Public, path)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s status = %d, body = %d bytes", path, rec.Code, rec.Body.Len())
		}
	}
	terminalIcon := get(t, h, "/favicon.svg").Body.Bytes()
	lacreIcon := get(t, h4.Public, "/favicon.svg").Body.Bytes()
	if bytes.Equal(terminalIcon, lacreIcon) {
		t.Error("lacre favicon.svg is identical to terminal: the instance preset was not applied")
	}
	if !bytes.Contains(lacreIcon, []byte("#E0412F")) {
		t.Error("lacre favicon.svg does not carry the lacre accent")
	}

	// The preset kit serves its SVG under the sandbox CSP, the same header
	// the /brand/favicon route sets: an icon file navigated to directly must
	// not run scripts.
	rec = get(t, h4.Public, "/favicon.svg")
	if rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("/favicon.svg content-type = %q", rec.Header().Get("Content-Type"))
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("/favicon.svg CSP missing sandbox: %q", csp)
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

// --- Item 1: File routes mounted in server.New (production stack) ---

// newFileTestHandler builds the full stack with secret endpoints and a blob
// store, so file upload/download routes are mounted via server.New.
func newFileTestHandler(t *testing.T, clk *secretTestClock, bs blob.Store) (http.Handler, store.Store) {
	t.Helper()
	s := store.NewMemory(clk)
	cfg := secretTestConfig
	cfg.MaxFileBytes = 10 << 20
	cfg.MaxFiles = 5
	cfg.MaxUploadBytes = 128 << 20
	h := New(Deps{
		Logger:       slog.New(slog.NewJSONHandler(io.Discard, nil)),
		SPA:          spaStub,
		Store:        s,
		SecretConfig: &cfg,
		BlobStore:    bs,
	})
	return h.Public, s
}

// TestFileRoutesMounted verifies the file upload and download routes are
// reachable through server.New (not a hand-made router), inheriting the
// /api middleware stack: no-store, request-id and the uniform 404.
func TestFileRoutesMounted(t *testing.T) {
	clk := &secretTestClock{now: time.Now()}
	bs := fsblob.New(t.TempDir())
	h, s := newFileTestHandler(t, clk, bs)

	// Reserve a secret with one declared file.
	fileID := bytes.Repeat([]byte{0xAA}, store.IDSize)
	paddedSize, err := suite1.BlobSize(100)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"files": []map[string]any{{"file_id": base64.RawURLEncoding.EncodeToString(fileID), "padded_size": int(paddedSize)}},
	})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve: status %d, body %s", rec.Code, rec.Body.String())
	}
	var reserveOut struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reserveOut); err != nil {
		t.Fatal(err)
	}
	sid, err := base64.RawURLEncoding.DecodeString(reserveOut.ID)
	if err != nil {
		t.Fatal(err)
	}
	creatorToken, err := base64.RawURLEncoding.DecodeString(reserveOut.CreatorToken)
	if err != nil {
		t.Fatal(err)
	}

	// Upload a blob: the route must be reachable and return 204.
	blobBytes, _ := generateTestBlob(t, sid, fileID, 100)
	uploadPath := "/api/secrets/" + base64.RawURLEncoding.EncodeToString(sid) + "/files/" + base64.RawURLEncoding.EncodeToString(fileID)
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPut, uploadPath, bytes.NewReader(blobBytes))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", len(blobBytes)))
	req.Header.Set("Authorization", "Sealbox "+base64.RawURLEncoding.EncodeToString(creatorToken))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload: status %d, body %s", rec.Code, rec.Body.String())
	}

	// Complete the secret so a download grant can be obtained.
	readToken := bytes.Repeat([]byte{0xCC}, 32)
	lh := bytes.Repeat([]byte{0xBB}, 32)
	rh := sha256.Sum256(readToken)
	env := bytes.Repeat([]byte{0xDD}, 48)
	completeBody, _ := json.Marshal(map[string]any{
		"lookup_hash": base64.RawURLEncoding.EncodeToString(lh),
		"read_hash":   base64.RawURLEncoding.EncodeToString(rh[:]),
		"envelope":    base64.RawURLEncoding.EncodeToString(env),
	})
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/secrets/"+base64.RawURLEncoding.EncodeToString(sid), bytes.NewReader(completeBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Sealbox "+base64.RawURLEncoding.EncodeToString(creatorToken))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete: status %d, body %s", rec.Code, rec.Body.String())
	}

	// Read to get a file grant.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets/"+base64.RawURLEncoding.EncodeToString(sid)+"/read", nil)
	req.Header.Set("Authorization", "Sealbox "+base64.RawURLEncoding.EncodeToString(readToken))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("read: status %d, body %s", rec.Code, rec.Body.String())
	}
	var readOut struct {
		FileGrants []struct {
			Token string `json:"token"`
		} `json:"file_grants"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &readOut); err != nil {
		t.Fatal(err)
	}
	if len(readOut.FileGrants) == 0 {
		t.Fatal("no file grants")
	}
	grant, err := base64.RawURLEncoding.DecodeString(readOut.FileGrants[0].Token)
	if err != nil {
		t.Fatal(err)
	}

	// Download: must return 200 with the required headers.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, uploadPath, nil)
	req.Header.Set("Authorization", "Sealbox "+base64.RawURLEncoding.EncodeToString(grant))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("download: status %d, body %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("Accept-Ranges") != "bytes" {
		t.Errorf("Accept-Ranges = %q, want bytes", rec.Header().Get("Accept-Ranges"))
	}
	if !bytes.Equal(rec.Body.Bytes(), blobBytes) {
		t.Error("downloaded blob differs from uploaded blob")
	}

	// Uniform 404: unknown file id under the same route must be a JSON 404.
	unknownFileID := bytes.Repeat([]byte{0xEE}, store.IDSize)
	unknownPath := "/api/secrets/" + base64.RawURLEncoding.EncodeToString(sid) + "/files/" + base64.RawURLEncoding.EncodeToString(unknownFileID)
	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, unknownPath, nil)
	req.Header.Set("Authorization", "Sealbox "+base64.RawURLEncoding.EncodeToString(grant))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown file: status %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}

	_ = s
}

// generateTestBlob produces encrypted blob bytes for a file of plainLen
// plaintext bytes (server test helper).
func generateTestBlob(t *testing.T, secretID, fileID []byte, plainLen int64) ([]byte, int64) {
	t.Helper()
	paddedSize, err := suite1.BlobSize(plainLen)
	if err != nil {
		t.Fatal(err)
	}
	root := bytes.Repeat([]byte{0x01}, 32)
	srv := bytes.Repeat([]byte{0x02}, 32)
	var buf bytes.Buffer
	enc, err := suite1.NewFileEncryptor(root, srv, secretID, fileID, &buf, plainLen)
	if err != nil {
		t.Fatal(err)
	}
	plain := bytes.Repeat([]byte("X"), int(plainLen))
	if _, err := enc.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	if int64(buf.Len()) != paddedSize {
		t.Fatalf("blob size %d, want %d", buf.Len(), paddedSize)
	}
	return buf.Bytes(), paddedSize
}

// TestAuthGuardsCreation verifies that when auth is on, POST /api/secrets
// without a valid session returns 401 problem+json, while read routes work.
func TestAuthGuardsCreation(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	key := make([]byte, 32)
	rand.Read(key)
	sessionStore := auth.NewMemStore(12*time.Hour, 0, time.Now)
	authCfg := &auth.Auth{
		Mode:         "oidc",
		OidcIssuer:   "https://id.example.com",
		OidcClient:   "client-id",
		OidcSecret:   "secret",
		OidcScopes:   "openid email profile",
		PublicURL:    "https://sealbox.example.com",
		SessionKey:   key,
		SessionStore: sessionStore,
	}
	h := New(Deps{
		Logger:        logger,
		SPA:           spaStub,
		Store:         store.NewMemory(storetestClock{}),
		SecretConfig:  &secret.Config{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour},
		RequestStore:  store.NewRequestMemory(storetestClock{}),
		RequestConfig: &secret.RequestConfig{MaxTextBytes: 65536, MaxTTL: 30 * 24 * time.Hour},
		Auth:          authCfg,
	})

	// POST /api/secrets without session → 401.
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", nil)
	h.Public.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/secrets without session: status = %d, want 401", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}

	// Creating a request is the same kind of write: both the reservation and
	// the completion need a session when auth is on.
	for _, rt := range []struct{ method, path string }{
		{http.MethodPost, "/api/requests"},
		{http.MethodPut, "/api/requests/" + "AAAAAAAAAAAAAAAAAAAAAA"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.path, nil)
		h.Public.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without session: status = %d, want 401", rt.method, rt.path, rec.Code)
		}
	}

	// Read route (GET /api/secrets/{id}/meta) works without session.
	// It will 404 (unknown id) but not 401.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/secrets/AAAAAA/meta", nil)
	h.Public.ServeHTTP(rec2, req2)
	if rec2.Code == http.StatusUnauthorized {
		t.Fatal("read route should not require a session")
	}

	// Every reader route stays open: reading, the envelope, status, burn and
	// file download answer without a session (404 for an unknown id, never 401).
	id := "AAAAAAAAAAAAAAAAAAAAAA"
	for _, rt := range []struct{ method, path string }{
		{http.MethodPost, "/api/secrets/" + id + "/read"},
		{http.MethodGet, "/api/secrets/" + id + "/envelope"},
		{http.MethodGet, "/api/secrets/" + id + "/status"},
		{http.MethodDelete, "/api/secrets/" + id},
		{http.MethodGet, "/api/secrets/" + id + "/files/" + id},
		{http.MethodGet, "/api/requests/" + id},
		{http.MethodPut, "/api/requests/" + id + "/response"},
		{http.MethodPost, "/api/requests/" + id + "/read"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.path, nil)
		h.Public.ServeHTTP(rec, req)
		if rec.Code == http.StatusUnauthorized {
			t.Errorf("%s %s: 401 without a session; reading must never need login", rt.method, rt.path)
		}
	}
}

// TestBrandIconKits checks every preset kit file by file: each preset serves
// a complete icon set (all 8 canonical routes, non-empty body, correct
// content type and ETag), and its SVG answers under the sandbox CSP the
// other SVG route sets. The default and the fallback (unknown preset) serve
// the terminal kit.
func TestBrandIconKits(t *testing.T) {
	kitFiles, err := brandIconFS.ReadDir("brandicons/terminal")
	if err != nil {
		t.Fatalf("read brandicons/terminal: %v", err)
	}

	for _, preset := range []string{"", "terminal", "lacre", "ciruela"} {
		wantPreset := preset
		if wantPreset == "" || (wantPreset != "lacre" && wantPreset != "ciruela") {
			wantPreset = "terminal"
		}
		h := New(Deps{
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			SPA:    spaStub,
			Store:  store.NewMemory(storetestClock{}),
			Brand:  config.BrandConfig{Name: "Preset", DefaultLang: "en", BrandPreset: preset},
		})

		// Every canonical route serves a non-empty body with the expected
		// content type and an ETag.
		for path, route := range brandIconRoutes {
			rec := get(t, h.Public, path)
			if rec.Code != http.StatusOK {
				t.Errorf("%s (%s): status = %d, want 200", preset, path, rec.Code)
				continue
			}
			if rec.Body.Len() == 0 {
				t.Errorf("%s %s: empty body", preset, path)
			}
			if got := rec.Header().Get("Content-Type"); got != route.contentType {
				t.Errorf("%s %s: content-type = %q, want %q", preset, path, got, route.contentType)
			}
			if rec.Header().Get("ETag") == "" {
				t.Errorf("%s %s: missing ETag", preset, path)
			}
			if route.contentType == "image/svg+xml" {
				csp := rec.Header().Get("Content-Security-Policy")
				if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
					t.Errorf("%s %s: CSP missing sandbox: %q", preset, path, csp)
				}
			}
		}

		// The served kit is complete: the embedded files match the routes
		// one by one, and the bodies match the embedded content of the
		// intended preset.
		if len(brandIconRoutes) != len(kitFiles) {
			t.Errorf("preset %s: %d routes for %d embedded files", preset, len(brandIconRoutes), len(kitFiles))
		}
		for path, route := range brandIconRoutes {
			want, err := brandIconFS.ReadFile("brandicons/" + wantPreset + "/" + route.file)
			if err != nil {
				t.Errorf("%s: embedded file %s: %v", preset, route.file, err)
				continue
			}
			rec := get(t, h.Public, path)
			if got := rec.Body.Bytes(); !bytes.Equal(got, want) {
				t.Errorf("%s %s: body does not match the embedded %s kit file", preset, path, wantPreset)
			}
			sum := sha256.Sum256(want)
			wantETag := `"` + hex.EncodeToString(sum[:8]) + `"`
			if got := rec.Header().Get("ETag"); got != wantETag {
				t.Errorf("%s %s: ETag = %s, want %s", preset, path, got, wantETag)
			}
		}
	}
}
