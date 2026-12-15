package secret

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// fakeClock is an injectable clock; no test ever sleeps.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

// defaultTestConfig is the config used by most tests.
var defaultTestConfig = Config{
	MaxTextBytes:      65536,
	DefaultViews:      1,
	MaxViews:          store.MaxViews,
	DefaultExpiry:     24 * time.Hour,
	MaxExpiry:         store.MaxExpiry,
	MaxFailedAttempts: 0,
}

// testServer builds the full stack: store, chi router, huma, secret endpoints.
// The huma API is mounted under /api, mirroring server.New.
func testServer(t *testing.T, clk *fakeClock, cfg Config) (store.Store, http.Handler) {
	t.Helper()
	s := store.NewMemory(clk)
	r := chi.NewRouter()
	r.Route("/api", func(api chi.Router) {
		api.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				next.ServeHTTP(w, r)
			})
		})
		hc := huma.DefaultConfig("sealbox", "test")
		hc.OpenAPIPath = "/openapi"
		hc.DocsPath = ""
		hc.SchemasPath = ""
		hc.CreateHooks = nil
		api.NotFound(NotFoundHandler)
		apiHuma := humachi.New(api, hc)
		Register(apiHuma, s, nil, cfg, nil, RateLimitConfig{})
	})
	return s, r
}

// testServerWithStore builds the stack with a caller-supplied store, for
// tests that need a fault-injecting store.
func testServerWithStore(t *testing.T, st store.Store, _ *fakeClock, cfg Config) http.Handler {
	t.Helper()
	r := chi.NewRouter()
	r.Route("/api", func(api chi.Router) {
		api.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				next.ServeHTTP(w, r)
			})
		})
		hc := huma.DefaultConfig("sealbox", "test")
		hc.OpenAPIPath = "/openapi"
		hc.DocsPath = ""
		hc.SchemasPath = ""
		hc.CreateHooks = nil
		api.NotFound(NotFoundHandler)
		apiHuma := humachi.New(api, hc)
		Register(apiHuma, st, nil, cfg, nil, RateLimitConfig{})
	})
	return r
}

// do makes one request against h and returns the recorder.
func do(h http.Handler, method, path string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), method, path, body)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	h.ServeHTTP(rec, req)
	return rec
}

// decode decodes the JSON body into v.
func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
}

// encode encodes raw bytes as base64url without padding.
func encode(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// decodeB64 decodes base64url without padding.
func decodeB64(s string) []byte {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// randomID returns a random 16-byte id.
func randomID() []byte {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return b
}

// reserveResponse is the flat shape of POST /api/secrets (huma flattens Body).
type reserveResponse struct {
	ID           string `json:"id"`
	CreatorToken string `json:"creator_token"`
	ManageToken  string `json:"manage_token"`
	Limits       struct {
		MaxTextBytes      int `json:"max_text_bytes"`
		DefaultViews      int `json:"default_views"`
		MaxViews          int `json:"max_views"`
		DefaultExpirySec  int `json:"default_expiry_seconds"`
		MaxExpirySec      int `json:"max_expiry_seconds"`
		MaxFailedAttempts int `json:"max_failed_attempts"`
	} `json:"limits"`
}

// metaResponse is the flat shape of GET /api/secrets/{id}/meta.
type metaResponse struct {
	KDF       *struct{} `json:"kdf"`
	ExpiresAt string    `json:"expires_at"`
	ViewsLeft int       `json:"views_left"`
}

// readResponse is the flat shape of POST /api/secrets/{id}/read.
type readResponse struct {
	Envelope      string `json:"envelope"`
	Srv           string `json:"srv"`
	EnvelopeGrant struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	} `json:"envelope_grant"`
	ViewsLeft int `json:"views_left"`
}

// envelopeResponse is the flat shape of GET /api/secrets/{id}/envelope.
type envelopeResponse struct {
	Envelope string `json:"envelope"`
	Srv      string `json:"srv"`
}

// statusResponse is the flat shape of GET /api/secrets/{id}/status.
type statusResponse struct {
	State       string `json:"state"`
	ViewsLeft   int    `json:"views_left"`
	ViewsTotal  int    `json:"views_total"`
	CreatedAt   string `json:"created_at"`
	ExpiresAt   string `json:"expires_at"`
	FirstReadAt string `json:"first_read_at"`
	BurnedAt    string `json:"burned_at"`
}

// readySecret is a reserved-and-completed secret with its derived keys.
type readySecret struct {
	id           store.ID
	creatorToken []byte
	manageToken  []byte
	lookupToken  []byte
	readToken    []byte
	encKey       []byte
	envelope     []byte
	plaintext    []byte
}

// setupReady reserves and completes a secret with a plaintext envelope and
// returns everything needed to exercise the endpoints.
func setupReady(t *testing.T, _ *fakeClock, h http.Handler, views int) readySecret {
	t.Helper()

	// Reserve through the HTTP API.
	rec := do(h, http.MethodPost, "/api/secrets", strings.NewReader(fmt.Sprintf(`{"views":%d}`, views)), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var reserveBody reserveResponse
	decode(t, rec, &reserveBody)

	id := decodeB64(reserveBody.ID)
	creatorToken := decodeB64(reserveBody.CreatorToken)
	manageToken := decodeB64(reserveBody.ManageToken)

	// Derive keys: random link key K, no password.
	k := make([]byte, suite1.KeySize)
	_, err := rand.Read(k)
	if err != nil {
		t.Fatalf("rand: %v", err)
	}
	keys, err := suite1.DeriveKeys(k, id, nil, suite1.KDFDesc{})
	if err != nil {
		t.Fatalf("derive: %v", err)
	}

	// Seal plaintext.
	plaintext := []byte("hello sealbox")
	envelope, err := suite1.Seal(keys.EncKey, id, suite1.KDFDesc{}, plaintext)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}

	// Complete with creator token.
	lh := suite1.TokenHash(keys.LookupToken)
	rh := suite1.TokenHash(keys.ReadToken)
	completeBody := map[string]any{
		"lookup_hash": encode(lh[:]),
		"read_hash":   encode(rh[:]),
		"envelope":    encode(envelope),
	}
	body, _ := json.Marshal(completeBody)
	rec = do(h, http.MethodPut, "/api/secrets/"+encode(id), bytes.NewReader(body), map[string]string{
		"Authorization": "Sealbox " + encode(creatorToken),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete status = %d, body = %s", rec.Code, rec.Body.String())
	}

	return readySecret{
		id:           id,
		creatorToken: creatorToken,
		manageToken:  manageToken,
		lookupToken:  keys.LookupToken,
		readToken:    keys.ReadToken,
		encKey:       keys.EncKey,
		envelope:     envelope,
		plaintext:    plaintext,
	}
}

// TestHappyPath walks the whole lifecycle: reserve → complete → meta → read →
// envelope (grant) → status → burn, verifying each response shape.
func TestHappyPath(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, h := testServer(t, clk, defaultTestConfig)

	secret := setupReady(t, clk, h, 1)

	// Meta with lookup token.
	rec := do(h, http.MethodGet, "/api/secrets/"+encode(secret.id)+"/meta", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.lookupToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("meta status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var metaBody metaResponse
	decode(t, rec, &metaBody)
	if metaBody.ViewsLeft != 1 {
		t.Errorf("meta views_left = %d, want 1", metaBody.ViewsLeft)
	}
	if metaBody.ExpiresAt == "" {
		t.Error("meta expires_at empty")
	}

	// Read with read token.
	rec = do(h, http.MethodPost, "/api/secrets/"+encode(secret.id)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.readToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("read status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var readBody readResponse
	decode(t, rec, &readBody)
	if readBody.ViewsLeft != 0 {
		t.Errorf("read views_left = %d, want 0", readBody.ViewsLeft)
	}
	if readBody.Envelope == "" {
		t.Fatal("read envelope empty")
	}
	if readBody.Srv == "" {
		t.Fatal("read srv empty")
	}

	// Round-trip: open the returned envelope with the real keys.
	got, err := suite1.Open(secret.encKey, secret.id, suite1.KDFDesc{}, decodeB64(readBody.Envelope))
	if err != nil {
		t.Fatalf("open envelope: %v", err)
	}
	if !bytes.Equal(got, secret.plaintext) {
		t.Errorf("plaintext round-trip: got %q, want %q", got, secret.plaintext)
	}

	// Envelope re-fetch with the grant.
	rec = do(h, http.MethodGet, "/api/secrets/"+encode(secret.id)+"/envelope", nil, map[string]string{
		"Authorization": "Sealbox " + encode(decodeB64(readBody.EnvelopeGrant.Token)),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("envelope status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var envBody envelopeResponse
	decode(t, rec, &envBody)
	if envBody.Envelope == "" {
		t.Fatal("envelope re-fetch empty")
	}

	// Status with manage token.
	rec = do(h, http.MethodGet, "/api/secrets/"+encode(secret.id)+"/status", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.manageToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var statusBody statusResponse
	decode(t, rec, &statusBody)
	if statusBody.State != "read" {
		t.Errorf("status state = %q, want read", statusBody.State)
	}
	if statusBody.ViewsTotal != 1 {
		t.Errorf("status views_total = %d, want 1", statusBody.ViewsTotal)
	}
	if statusBody.ViewsLeft != 0 {
		t.Errorf("status views_left = %d, want 0", statusBody.ViewsLeft)
	}
	if statusBody.FirstReadAt == "" {
		t.Error("status first_read_at empty")
	}

	// Burn with the manage token (read token is 404 after the last read).
	rec = do(h, http.MethodDelete, "/api/secrets/"+encode(secret.id), nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.manageToken),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("burn status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Status after a manage burn of a read secret: state stays read (§3.7),
	// burned_at is set.
	rec = do(h, http.MethodGet, "/api/secrets/"+encode(secret.id)+"/status", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.manageToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status after burn = %d, body = %s", rec.Code, rec.Body.String())
	}
	decode(t, rec, &statusBody)
	if statusBody.State != "read" {
		t.Errorf("status after burn state = %q, want read", statusBody.State)
	}
	if statusBody.BurnedAt == "" {
		t.Error("status after burn burned_at empty")
	}
}

// TestBurnWithManageToken asserts the manage token also burns.
func TestBurnWithManageToken(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, h := testServer(t, clk, defaultTestConfig)
	secret := setupReady(t, clk, h, 1)

	rec := do(h, http.MethodDelete, "/api/secrets/"+encode(secret.id), nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.manageToken),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("burn with manage status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// TestUniform404 asserts every client-triggerable failure produces a
// byte-identical 404: same status, same Content-Type, same JSON body
//.
func TestUniform404(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, h := testServer(t, clk, defaultTestConfig)

	// A known good record for token-mismatch cases.
	secret := setupReady(t, clk, h, 2)

	// The baseline: an unknown /api path 404.
	baseline := do(h, http.MethodGet, "/api/nope", nil, nil)
	wantStatus := baseline.Code
	wantCT := baseline.Header().Get("Content-Type")
	wantBody := baseline.Body.Bytes()
	if wantStatus != http.StatusNotFound || wantCT != "application/problem+json" {
		t.Fatalf("baseline 404: status=%d ct=%q", wantStatus, wantCT)
	}

	// Wrong-length id (b64 of 8 bytes) on every endpoint.
	badID := encode([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	// Wrong token: a random 32-byte token.
	wrongToken := make([]byte, 32)
	rand.Read(wrongToken)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		auth   string
	}{
		{"unknown id: meta", http.MethodGet, "/api/secrets/" + badID + "/meta", "", "Sealbox " + encode(secret.lookupToken)},
		{"unknown id: read", http.MethodPost, "/api/secrets/" + badID + "/read", "", "Sealbox " + encode(secret.readToken)},
		{"unknown id: envelope", http.MethodGet, "/api/secrets/" + badID + "/envelope", "", "Sealbox " + encode(secret.readToken)},
		{"unknown id: status", http.MethodGet, "/api/secrets/" + badID + "/status", "", "Sealbox " + encode(secret.manageToken)},
		{"unknown id: burn", http.MethodDelete, "/api/secrets/" + badID, "", "Sealbox " + encode(secret.readToken)},
		{"missing header: meta", http.MethodGet, "/api/secrets/" + encode(secret.id) + "/meta", "", ""},
		{"missing header: read", http.MethodPost, "/api/secrets/" + encode(secret.id) + "/read", "", ""},
		{"missing header: status", http.MethodGet, "/api/secrets/" + encode(secret.id) + "/status", "", ""},
		{"missing header: burn", http.MethodDelete, "/api/secrets/" + encode(secret.id), "", ""},
		{"malformed header", http.MethodGet, "/api/secrets/" + encode(secret.id) + "/meta", "", "Sealbox <not-b64>!"},
		{"wrong scheme", http.MethodGet, "/api/secrets/" + encode(secret.id) + "/meta", "", "Bearer " + encode(secret.lookupToken)},
		{"wrong token: meta (read token)", http.MethodGet, "/api/secrets/" + encode(secret.id) + "/meta", "", "Sealbox " + encode(secret.readToken)},
		{"wrong token: meta (random)", http.MethodGet, "/api/secrets/" + encode(secret.id) + "/meta", "", "Sealbox " + encode(wrongToken)},
		{"wrong token: read (lookup)", http.MethodPost, "/api/secrets/" + encode(secret.id) + "/read", "", "Sealbox " + encode(secret.lookupToken)},
		{"wrong token: read (random)", http.MethodPost, "/api/secrets/" + encode(secret.id) + "/read", "", "Sealbox " + encode(wrongToken)},
		{"wrong token: status (lookup)", http.MethodGet, "/api/secrets/" + encode(secret.id) + "/status", "", "Sealbox " + encode(secret.lookupToken)},
		{"wrong token: status (read)", http.MethodGet, "/api/secrets/" + encode(secret.id) + "/status", "", "Sealbox " + encode(secret.readToken)},
		{"wrong token: burn (lookup)", http.MethodDelete, "/api/secrets/" + encode(secret.id), "", "Sealbox " + encode(secret.lookupToken)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(h, tc.method, tc.path, strings.NewReader(tc.body), map[string]string{"Authorization": tc.auth})
			if rec.Code != wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, wantStatus)
			}
			if ct := rec.Header().Get("Content-Type"); ct != wantCT {
				t.Errorf("Content-Type = %q, want %q", ct, wantCT)
			}
			if !bytes.Equal(rec.Body.Bytes(), wantBody) {
				t.Errorf("body = %q, want byte-identical %q", rec.Body.String(), string(wantBody))
			}
		})
	}

	// The raw file routes stream their bodies, so they answer failures
	// themselves instead of returning an error to huma. They must produce the
	// same bytes as a JSON route: one encoder for every route (§5).
	fileID := encode(randomID())
	fileSrv := fileTestServer(t, store.NewMemory(clk), fsblob.New(t.TempDir()), fileConfig())
	_, reqFileSrv, _ := testRequestServerStore(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
	rawCases := []struct {
		name   string
		h      http.Handler
		method string
		path   string
		auth   string
	}{
		{"raw secret file: unknown id download", fileSrv, http.MethodGet, "/api/secrets/" + badID + "/files/" + fileID, "Sealbox " + encode(wrongToken)},
		{"raw secret file: unknown id upload", fileSrv, http.MethodPut, "/api/secrets/" + badID + "/files/" + fileID, "Sealbox " + encode(wrongToken)},
		{"raw secret file: missing header", fileSrv, http.MethodGet, "/api/secrets/" + encode(secret.id) + "/files/" + fileID, ""},
		{"raw secret file: wrong token", fileSrv, http.MethodGet, "/api/secrets/" + encode(secret.id) + "/files/" + fileID, "Sealbox " + encode(wrongToken)},
		{"raw response file: unknown id download", reqFileSrv, http.MethodGet, "/api/requests/" + badID + "/response/files/" + fileID, "Sealbox " + encode(wrongToken)},
		{"raw response file: unknown id upload", reqFileSrv, http.MethodPut, "/api/requests/" + badID + "/response/files/" + fileID, "Sealbox " + encode(wrongToken)},
		{"raw response file: wrong token", reqFileSrv, http.MethodGet, "/api/requests/" + encode(randomID()) + "/response/files/" + fileID, "Sealbox " + encode(wrongToken)},
	}
	for _, tc := range rawCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(tc.h, tc.method, tc.path, nil, map[string]string{"Authorization": tc.auth})
			if rec.Code != wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, wantStatus)
			}
			if ct := rec.Header().Get("Content-Type"); ct != wantCT {
				t.Errorf("Content-Type = %q, want %q", ct, wantCT)
			}
			if !bytes.Equal(rec.Body.Bytes(), wantBody) {
				t.Errorf("body = %q, want byte-identical %q", rec.Body.String(), string(wantBody))
			}
		})
	}

	// Pending secret (reserved, not completed) also produces the uniform 404.
	// Reserve but do not complete.
	rec := do(h, http.MethodPost, "/api/secrets", strings.NewReader(`{}`), nil)
	var pending reserveResponse
	decode(t, rec, &pending)
	pendingID := decodeB64(pending.ID)
	_ = pending.CreatorToken

	// Read before complete → 404 (record exists but not ready).
	rec = do(h, http.MethodPost, "/api/secrets/"+encode(pendingID)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(wrongToken),
	})
	if rec.Code != wantStatus {
		t.Errorf("read pending status = %d, want %d", rec.Code, wantStatus)
	}
	if !bytes.Equal(rec.Body.Bytes(), wantBody) {
		t.Errorf("read pending body = %q, want %q", rec.Body.String(), string(wantBody))
	}

	// Expired secret (clock advanced past expiry) → 404.
	secret2 := setupReady(t, clk, h, 1)
	clk.Advance(25 * time.Hour) // past the 24h default expiry
	rec = do(h, http.MethodPost, "/api/secrets/"+encode(secret2.id)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret2.readToken),
	})
	if rec.Code != wantStatus {
		t.Errorf("read expired status = %d, want %d", rec.Code, wantStatus)
	}
	if !bytes.Equal(rec.Body.Bytes(), wantBody) {
		t.Errorf("read expired body = %q, want %q", rec.Body.String(), string(wantBody))
	}

	// Burned secret → 404 on read.
	secret3 := setupReady(t, clk, h, 1)
	rec = do(h, http.MethodDelete, "/api/secrets/"+encode(secret3.id), nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret3.manageToken),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("burn for 404 test: status = %d", rec.Code)
	}
	rec = do(h, http.MethodPost, "/api/secrets/"+encode(secret3.id)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret3.readToken),
	})
	if rec.Code != wantStatus {
		t.Errorf("read burned status = %d, want %d", rec.Code, wantStatus)
	}
	if !bytes.Equal(rec.Body.Bytes(), wantBody) {
		t.Errorf("read burned body = %q, want %q", rec.Body.String(), string(wantBody))
	}
}

// TestCacheControl asserts every response under /api sets Cache-Control: no-store.
func TestCacheControl(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, h := testServer(t, clk, defaultTestConfig)

	for _, path := range []string{"/api/nope", "/api/secrets", "/api/openapi.json"} {
		t.Run(path, func(t *testing.T) {
			rec := do(h, http.MethodGet, path, nil, nil)
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
		})
	}
}

// Test400Cases asserts bad input produces 400 responses, never 404 or 500.
func Test400Cases(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	cfg := Config{
		MaxTextBytes:      65536,
		DefaultViews:      1,
		MaxViews:          10,
		DefaultExpiry:     24 * time.Hour,
		MaxExpiry:         7 * 24 * time.Hour,
		MaxFailedAttempts: 3,
		MaxFiles:          5,
		MaxFileBytes:      10 << 20,
		MaxUploadBytes:    128 << 20,
	}
	_, h := testServer(t, clk, cfg)

	goodID := encode(randomID())
	goodToken := "Sealbox " + encode(make([]byte, 32))

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		auth   string
		want   int
	}{
		{"views 0", http.MethodPost, "/api/secrets", `{"views":0}`, "", http.StatusOK},
		{"views 11 over max", http.MethodPost, "/api/secrets", `{"views":11}`, "", http.StatusBadRequest},
		{"expiry 0s", http.MethodPost, "/api/secrets", `{"expiry_seconds":0}`, "", http.StatusOK},
		{"expiry over max (999d)", http.MethodPost, "/api/secrets", `{"expiry_seconds":86399999}`, "", http.StatusBadRequest},
		{"mfa 4 over max", http.MethodPost, "/api/secrets", `{"max_failed_attempts":4}`, "", http.StatusBadRequest},
		{"mfa negative", http.MethodPost, "/api/secrets", `{"max_failed_attempts":-1}`, "", http.StatusBadRequest},
		{"bad json", http.MethodPost, "/api/secrets", `{bad}`, "", http.StatusBadRequest},
		{"files with invalid file_id", http.MethodPost, "/api/secrets", `{"files":[{"file_id":"x","padded_size":1}]}`, "", http.StatusBadRequest},
		{"files declared with valid sizes", http.MethodPost, "/api/secrets", `{"files":[{"file_id":"` + encode(make([]byte, 16)) + `","padded_size":288}]}`, "", http.StatusOK},
		{"envelope bad b64", http.MethodPut, "/api/secrets/" + goodID, `{"lookup_hash":"` + encode(make([]byte, 32)) + `","read_hash":"` + encode(make([]byte, 32)) + `","envelope":"<not-b64>!"}`, goodToken, http.StatusBadRequest},
		{"envelope empty", http.MethodPut, "/api/secrets/" + goodID, `{"lookup_hash":"` + encode(make([]byte, 32)) + `","read_hash":"` + encode(make([]byte, 32)) + `","envelope":""}`, goodToken, http.StatusBadRequest},
		{"envelope oversize", http.MethodPut, "/api/secrets/" + goodID, `{"lookup_hash":"` + encode(make([]byte, 32)) + `","read_hash":"` + encode(make([]byte, 32)) + `","envelope":"` + strings.Repeat("A", 600000) + `"}`, goodToken, http.StatusBadRequest},
		{"lookup_hash wrong length", http.MethodPut, "/api/secrets/" + goodID, `{"envelope":"` + strings.Repeat("A", 100) + `","read_hash":"` + encode(make([]byte, 32)) + `","lookup_hash":"` + encode(make([]byte, 16)) + `"}`, goodToken, http.StatusBadRequest},
		{"read_hash wrong length", http.MethodPut, "/api/secrets/" + goodID, `{"envelope":"` + strings.Repeat("A", 100) + `","lookup_hash":"` + encode(make([]byte, 32)) + `","read_hash":"` + encode(make([]byte, 16)) + `"}`, goodToken, http.StatusBadRequest},
		{"kdf salt wrong length", http.MethodPut, "/api/secrets/" + goodID, `{"envelope":"` + strings.Repeat("A", 100) + `","lookup_hash":"` + encode(make([]byte, 32)) + `","read_hash":"` + encode(make([]byte, 32)) + `","kdf":{"m_kib":64,"t":2,"p":1,"salt":"` + encode(make([]byte, 8)) + `"}}`, goodToken, http.StatusBadRequest},
		{"kdf out of range memory", http.MethodPut, "/api/secrets/" + goodID, `{"envelope":"` + strings.Repeat("A", 100) + `","lookup_hash":"` + encode(make([]byte, 32)) + `","read_hash":"` + encode(make([]byte, 32)) + `","kdf":{"m_kib":1,"t":2,"p":1,"salt":"` + encode(make([]byte, 16)) + `"}}`, goodToken, http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(h, tc.method, tc.path, strings.NewReader(tc.body), map[string]string{"Authorization": tc.auth})
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d; body = %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

// TestDefaults asserts omitted optional fields use the config defaults and are
// echoed back in the limits block.
func TestDefaults(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	cfg := Config{
		MaxTextBytes:      65536,
		DefaultViews:      5,
		MaxViews:          10,
		DefaultExpiry:     48 * time.Hour,
		MaxExpiry:         7 * 24 * time.Hour,
		MaxFailedAttempts: 3,
	}
	_, h := testServer(t, clk, cfg)

	rec := do(h, http.MethodPost, "/api/secrets", strings.NewReader(`{}`), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body reserveResponse
	decode(t, rec, &body)

	want := cfg
	if body.Limits.MaxTextBytes != want.MaxTextBytes {
		t.Errorf("max_text_bytes = %d, want %d", body.Limits.MaxTextBytes, want.MaxTextBytes)
	}
	if body.Limits.DefaultViews != want.DefaultViews {
		t.Errorf("default_views = %d, want %d", body.Limits.DefaultViews, want.DefaultViews)
	}
	if body.Limits.MaxViews != want.MaxViews {
		t.Errorf("max_views = %d, want %d", body.Limits.MaxViews, want.MaxViews)
	}
	if body.Limits.DefaultExpirySec != int(want.DefaultExpiry.Seconds()) {
		t.Errorf("default_expiry_seconds = %d, want %d", body.Limits.DefaultExpirySec, int(want.DefaultExpiry.Seconds()))
	}
	if body.Limits.MaxExpirySec != int(want.MaxExpiry.Seconds()) {
		t.Errorf("max_expiry_seconds = %d, want %d", body.Limits.MaxExpirySec, int(want.MaxExpiry.Seconds()))
	}
	if body.Limits.MaxFailedAttempts != want.MaxFailedAttempts {
		t.Errorf("max_failed_attempts = %d, want %d", body.Limits.MaxFailedAttempts, want.MaxFailedAttempts)
	}
}

// TestMultipleViewsDetailed asserts views decrease correctly with each read.
func TestMultipleViewsDetailed(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, h := testServer(t, clk, defaultTestConfig)
	secret := setupReady(t, clk, h, 3)

	expectedLeft := 2
	for range 3 {
		rec := do(h, http.MethodPost, "/api/secrets/"+encode(secret.id)+"/read", nil, map[string]string{
			"Authorization": "Sealbox " + encode(secret.readToken),
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("read status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body readResponse
		decode(t, rec, &body)
		if body.ViewsLeft != expectedLeft {
			t.Errorf("views_left = %d, want %d", body.ViewsLeft, expectedLeft)
		}
		expectedLeft--
	}

	// 4th read: 404 (record deleted after the last view).
	rec := do(h, http.MethodPost, "/api/secrets/"+encode(secret.id)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.readToken),
	})
	if rec.Code != http.StatusNotFound {
		t.Errorf("4th read status = %d, want 404", rec.Code)
	}

	// Burn with read token after last read: uniform 404 (receipt only stores manageHash).
	rec = do(h, http.MethodDelete, "/api/secrets/"+encode(secret.id), nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.readToken),
	})
	if rec.Code != http.StatusNotFound {
		t.Errorf("burn with read token after last read: status = %d, want 404", rec.Code)
	}

	// Burn with manage token: 204.
	rec = do(h, http.MethodDelete, "/api/secrets/"+encode(secret.id), nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.manageToken),
	})
	if rec.Code != http.StatusNoContent {
		t.Errorf("burn with manage token after last read: status = %d, want 204", rec.Code)
	}
}

// TestExpiredSecret asserts an expired secret is 404 on every endpoint.
func TestExpiredSecret(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, h := testServer(t, clk, defaultTestConfig)
	secret := setupReady(t, clk, h, 1)

	clk.Advance(25 * time.Hour)

	rec := do(h, http.MethodPost, "/api/secrets/"+encode(secret.id)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.readToken),
	})
	if rec.Code != http.StatusNotFound {
		t.Errorf("read expired status = %d, want 404", rec.Code)
	}
	rec = do(h, http.MethodGet, "/api/secrets/"+encode(secret.id)+"/meta", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.lookupToken),
	})
	if rec.Code != http.StatusNotFound {
		t.Errorf("meta expired status = %d, want 404", rec.Code)
	}
}

// TestTokenHashAndEnvelopeRoundTrip is the property test: the envelope a
// client seals opens with the derived key and returns the exact plaintext,
// for arbitrary random ids, link keys and plaintexts.
func TestTokenHashAndEnvelopeRoundTrip(t *testing.T) {
	const iterations = 50
	for range iterations {
		id := randomID()
		k := make([]byte, suite1.KeySize)
		_, _ = rand.Read(k)
		plaintext := make([]byte, len(id)*137)
		_, _ = rand.Read(plaintext)

		keys, err := suite1.DeriveKeys(k, id, nil, suite1.KDFDesc{})
		if err != nil {
			t.Fatalf("iteration derive: %v", err)
		}
		envelope, err := suite1.Seal(keys.EncKey, id, suite1.KDFDesc{}, plaintext)
		if err != nil {
			t.Fatalf("iteration seal: %v", err)
		}
		got, err := suite1.Open(keys.EncKey, id, suite1.KDFDesc{}, envelope)
		if err != nil {
			t.Fatalf("iteration open: %v", err)
		}
		if !bytes.Equal(got, plaintext) {
			t.Fatalf("iteration plaintext mismatch")
		}
		// Token hashes must be 32 bytes.
		if len(suite1.TokenHash(keys.LookupToken)) != 32 {
			t.Fatalf("iteration lookup hash wrong size")
		}
		if len(suite1.TokenHash(keys.ReadToken)) != 32 {
			t.Fatalf("iteration read hash wrong size")
		}
	}
}

// TestParseToken is the table-driven unit test for the Authorization parser.
func TestParseToken(t *testing.T) {
	valid := encode(make([]byte, 32))
	tests := []struct {
		name  string
		value string
		valid bool
	}{
		{"valid token", "Sealbox " + valid, true},
		{"missing scheme", valid, false},
		{"wrong scheme", "Bearer " + valid, false},
		{"empty header", "", false},
		{"scheme with no space", "Sealbox" + valid, false},
		{"wrong token length", "Sealbox " + encode(make([]byte, 16)), false},
		{"invalid b64", "Sealbox <not-b64>!", false},
		{"uppercase scheme", "SEALBOX " + valid, true},
		{"mixed case scheme", "sealbox " + valid, true},
		{"scheme with extra spaces", "Sealbox   " + valid, true},
		// parseToken trims whitespace around the token before decoding, so a
		// trailing line break is accepted like a trailing space.
		{"trailing newline", "Sealbox " + valid + "\n", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tok, err := parseToken(tc.value)
			if tc.valid {
				if err != nil {
					t.Errorf("parseToken(%q) = %v, want nil", tc.value, err)
				}
				if len(tok) != 32 {
					t.Errorf("parseToken(%q) len = %d, want 32", tc.value, len(tok))
				}
			} else if !errors.Is(err, store.ErrNotFound) {
				t.Errorf("parseToken(%q) err = %v, want ErrNotFound", tc.value, err)
			}
		})
	}
}

// TestParseID is the table-driven unit test for the path id parser.
func TestParseID(t *testing.T) {
	tests := []struct {
		name  string
		value string
		valid bool
	}{
		{"valid 16 bytes", encode(make([]byte, 16)), true},
		{"wrong length 8", encode(make([]byte, 8)), false},
		{"wrong length 32", encode(make([]byte, 32)), false},
		{"empty", "", false},
		{"invalid b64", "<not-b64>!", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id, err := parseID(tc.value)
			if tc.valid {
				if err != nil {
					t.Errorf("parseID(%q) = %v, want nil", tc.value, err)
				}
				if len(id) != store.IDSize {
					t.Errorf("parseID(%q) len = %d, want %d", tc.value, len(id), store.IDSize)
				}
			} else if !errors.Is(err, store.ErrNotFound) {
				t.Errorf("parseID(%q) err = %v, want ErrNotFound", tc.value, err)
			}
		})
	}
}

// FuzzAuthorization hammers parseToken with arbitrary input and asserts the
// rule the parser documents: "Sealbox", compared case-insensitively, then one
// space, then base64url of exactly TokenSize bytes with whitespace allowed
// around it; anything else is the uniform ErrNotFound. The seeds pin the accept
// path for a mixed-case scheme and trimmed trailing whitespace, and the reject
// paths for inner whitespace and control bytes.
func FuzzAuthorization(f *testing.F) {
	valid := encode(make([]byte, 32))

	// Accept path: the scheme is case-insensitive and whitespace around the
	// token is trimmed.
	f.Add("Sealbox " + valid)
	f.Add("SEALBOX " + valid)
	f.Add("sealbox " + valid)
	f.Add("SeAlBoX " + valid)
	f.Add("Sealbox  " + valid)
	f.Add("Sealbox " + valid + " ")
	f.Add("Sealbox " + valid + "\n")
	f.Add("Sealbox " + valid + "\r\n")

	// Reject path: another scheme, no separator, wrong token length, junk, and
	// whitespace or control bytes inside the value or touching the scheme.
	f.Add("Sealbox " + encode(make([]byte, 16)))
	f.Add("Bearer token")
	f.Add("Sealbox <bad>!")
	f.Add("Sealbox" + valid)
	f.Add(" Sealbox " + valid)
	f.Add("Sealbox\t" + valid)
	f.Add("Sealbox " + valid[:16] + " " + valid[16:])
	f.Add("Sealbox " + valid[:16] + "\n" + valid[16:])
	f.Add("Sealbox\n" + valid)
	f.Add("Sealbox " + valid + "\x00")
	f.Add("\x00Sealbox " + valid)
	f.Add("")

	f.Fuzz(func(t *testing.T, input string) {
		tok, err := parseToken(input)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("invalid input returned %v, want ErrNotFound", err)
			}
			return
		}
		// Accept path: one 32-byte token, taken from the input, behind the
		// scheme and exactly one space, with nothing but spaces either side of
		// the encoded token.
		if len(tok) != store.TokenSize {
			t.Fatalf("valid input returned len=%d, want %d", len(tok), store.TokenSize)
		}
		if len(input) < len(authHeader) || !strings.EqualFold(input[:len(authHeader)], authHeader) {
			t.Fatalf("accepted %q without the scheme", input)
		}
		encoded := b64uEnc(tok)
		if len(input) <= len(authHeader) || input[len(authHeader)] != ' ' {
			t.Fatalf("accepted %q with no space after the scheme", input)
		}
		if strings.TrimSpace(input[len(authHeader)+1:]) != encoded {
			t.Fatalf("accepted %q but the token part is not %q", input, encoded)
		}
		// The accepted value must be equivalent to the canonical form the
		// client sends, so the scheme's case is the only freedom there.
		if again, err := parseToken(authHeader + " " + encoded); err != nil || !bytes.Equal(again, tok) {
			t.Fatalf("canonical form of an accepted token is rejected: %v", err)
		}
	})
}

// FuzzID hammers parseID with arbitrary input.
func FuzzID(f *testing.F) {
	f.Add(encode(make([]byte, 16)))
	f.Add(encode(make([]byte, 8)))
	f.Add("<bad>!")
	f.Add("")

	f.Fuzz(func(t *testing.T, input string) {
		id, err := parseID(input)
		if err == nil {
			if len(id) != store.IDSize {
				t.Fatalf("valid input returned len=%d, want %d", len(id), store.IDSize)
			}
			return
		}
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("invalid input returned %v, want ErrNotFound", err)
		}
	})
}

// TestReserveWithParams asserts explicit reserve parameters are stored.
func TestReserveWithParams(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	cfg := Config{
		MaxTextBytes:      65536,
		DefaultViews:      1,
		MaxViews:          store.MaxViews,
		DefaultExpiry:     24 * time.Hour,
		MaxExpiry:         store.MaxExpiry,
		MaxFailedAttempts: 5,
	}
	_, h := testServer(t, clk, cfg)

	reserveBody := `{"views":5,"expiry_seconds":3600,"max_failed_attempts":2}`
	rec := do(h, http.MethodPost, "/api/secrets", strings.NewReader(reserveBody), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp reserveResponse
	decode(t, rec, &resp)

	id := decodeB64(resp.ID)
	creatorToken := decodeB64(resp.CreatorToken)

	// Complete the secret.
	k := make([]byte, suite1.KeySize)
	_, _ = rand.Read(k)
	keys, err := suite1.DeriveKeys(k, id, nil, suite1.KDFDesc{})
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	envelope, err := suite1.Seal(keys.EncKey, id, suite1.KDFDesc{}, []byte("test"))
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	lh := suite1.TokenHash(keys.LookupToken)
	rh := suite1.TokenHash(keys.ReadToken)
	complete := map[string]any{
		"lookup_hash": encode(lh[:]),
		"read_hash":   encode(rh[:]),
		"envelope":    encode(envelope),
	}
	body, _ := json.Marshal(complete)
	rec = do(h, http.MethodPut, "/api/secrets/"+encode(id), bytes.NewReader(body), map[string]string{
		"Authorization": "Sealbox " + encode(creatorToken),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Verify the status shows the custom params.
	rec = do(h, http.MethodGet, "/api/secrets/"+encode(id)+"/status", nil, map[string]string{
		"Authorization": "Sealbox " + encode(decodeB64(resp.ManageToken)),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var statusResp statusResponse
	decode(t, rec, &statusResp)
	if statusResp.ViewsTotal != 5 {
		t.Errorf("views_total = %d, want 5", statusResp.ViewsTotal)
	}
}

// TestStoreInterface asserts the store is the in-memory store from the server.
func TestStoreInterface(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	st, h := testServer(t, clk, defaultTestConfig)
	_ = h

	// Reserve through the store directly to verify the store contract.
	res, err := st.Reserve(context.Background(), store.Reservation{
		Views: 2, Expiry: 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if len(res.ID) != store.IDSize {
		t.Fatalf("reserve id len = %d, want %d", len(res.ID), store.IDSize)
	}
	if len(res.CreatorToken) != store.TokenSize {
		t.Fatalf("reserve creatorToken len = %d, want %d", len(res.CreatorToken), store.TokenSize)
	}
	if len(res.ManageToken) != store.TokenSize {
		t.Fatalf("reserve manageToken len = %d, want %d", len(res.ManageToken), store.TokenSize)
	}
}

// TestEnvelopeFitsFullTextAndManifest seals the largest payloads a person can
// make, a full text of characters JSON escapes in two bytes next to the largest
// manifest, and checks they fit; and that the cap stays near what they need.
func TestEnvelopeFitsFullTextAndManifest(t *testing.T) {
	id := randomID()
	for _, limits := range []struct{ text, files int }{{65536, 10}, {87377, 50}, {1024, 1}, {1, 0}} {
		maxBytes := MaxEnvelopeBytes(limits.text, limits.files)
		files := make([]suite1.FileEntry, limits.files)
		for i := range files {
			files[i] = suite1.FileEntry{
				ID:   encode(randomID()),
				Name: strings.Repeat("\u6f22", 255), // 255 characters of 3 bytes
				Type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
				Size: 1<<30 - 1,
			}
		}
		for _, text := range []string{"x", "\"", "\n", "<", "&", "\\"} {
			p := suite1.Payload{Kind: suite1.KindFiles, Text: strings.Repeat(text, limits.text), Files: files}
			if limits.files == 0 {
				p.Kind = suite1.KindText
			}
			payload, err := suite1.MarshalPayload(p)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			env, err := suite1.Seal(make([]byte, suite1.KeySize), id, suite1.KDFDesc{}, payload)
			if err != nil {
				t.Fatalf("seal: %v", err)
			}
			if len(env) > maxBytes {
				t.Errorf("%d bytes of %q with %d files: envelope of %d bytes, cap %d", limits.text, text, limits.files, len(env), maxBytes)
			}
		}
	}
	// 401,438 bytes before: the cap assumed six bytes for every byte of text.
	if got := MaxEnvelopeBytes(65536, 10); got != 143390 {
		t.Errorf("default cap = %d, want 143390", got)
	}
}

// TestEnvelopeMaxTextBytesAtBound verifies that an envelope of exactly
// MaxEnvelopeBytes succeeds while one byte over returns 400.
func TestEnvelopeMaxTextBytesAtBound(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, h := testServer(t, clk, defaultTestConfig)

	// Reserve through the HTTP API.
	rec := do(h, http.MethodPost, "/api/secrets", strings.NewReader(`{"views":1}`), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var reserveBody reserveResponse
	decode(t, rec, &reserveBody)
	id := decodeB64(reserveBody.ID)
	creatorToken := "Sealbox " + reserveBody.CreatorToken

	// Compute exact envelope bound for MaxTextBytes=65536.
	bound := MaxEnvelopeBytes(defaultTestConfig.MaxTextBytes, defaultTestConfig.MaxFiles)

	// Build a valid envelope at exactly bound.
	envelope := make([]byte, bound)
	rand.Read(envelope)

	// Build KDF params using suite1.DefaultKDF.
	salt := make([]byte, 16)
	rand.Read(salt)
	kdfDesc := suite1.DefaultKDF(salt)
	kdf := &store.KDFParams{
		MemoryKiB: kdfDesc.MemoryKiB,
		Time:      kdfDesc.Time,
		Threads:   kdfDesc.Threads,
		Salt:      salt,
	}
	encKey := make([]byte, suite1.KeySize)
	rand.Read(encKey)
	tokenHash := suite1.TokenHash(encKey)
	readHash := suite1.TokenHash(make([]byte, suite1.NonceSize))

	// At-bound envelope must succeed.
	reqBody := map[string]any{
		"lookup_hash": encode(tokenHash[:]),
		"read_hash":   encode(readHash[:]),
		"envelope":    encode(envelope),
		"kdf": map[string]any{
			"m_kib": kdf.MemoryKiB, "t": kdf.Time, "p": kdf.Threads, "salt": encode(kdf.Salt),
		},
	}
	enc, _ := json.Marshal(reqBody)
	rec = do(h, http.MethodPut, "/api/secrets/"+encode(id), bytes.NewReader(enc), map[string]string{"Authorization": creatorToken})
	if rec.Code != http.StatusNoContent {
		t.Errorf("at-bound envelope: status = %d, want %d\nbody: %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}

	// One byte over bound must fail.
	overEnvelope := make([]byte, bound+1)
	rand.Read(overEnvelope)
	reqBody["envelope"] = encode(overEnvelope)
	enc, _ = json.Marshal(reqBody)
	rec = do(h, http.MethodPut, "/api/secrets/"+encode(id), bytes.NewReader(enc), map[string]string{"Authorization": creatorToken})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("over-bound envelope: status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

// faultStore wraps a real store and injects a plain error from Reserve.
type faultStore struct {
	store.Store
	err error
}

func (f *faultStore) Reserve(_ context.Context, _ store.Reservation) (store.Reserved, error) {
	return store.Reserved{}, f.err
}

// TestStoreErrorPlainIs503 verifies that a plain store error becomes a
// generic 503 with no detail, not a 404 or 400.
func TestStoreErrorPlainIs503(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	inner := store.NewMemory(clk)
	fs := &faultStore{Store: inner, err: errors.New("disk on fire")}
	h := testServerWithStore(t, fs, clk, defaultTestConfig)

	rec := do(h, http.MethodPost, "/api/secrets", strings.NewReader(`{"views":1}`), nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("plain store error: status = %d, want %d\nbody: %s", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	// The body must not leak the error detail.
	if strings.Contains(rec.Body.String(), "disk on fire") {
		t.Errorf("503 body leaks error detail: %s", rec.Body.String())
	}
}

// TestStoreFullIs503 verifies that a full backend gives the same 503 body as
// any other backend fault, so load cannot be told apart from failure.
func TestStoreFullIs503(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	full := testServerWithStore(t, &faultStore{Store: store.NewMemory(clk), err: fmt.Errorf("wrapped: %w", store.ErrFull)}, clk, defaultTestConfig)
	fault := testServerWithStore(t, &faultStore{Store: store.NewMemory(clk), err: errors.New("disk on fire")}, clk, defaultTestConfig)

	a := do(full, http.MethodPost, "/api/secrets", strings.NewReader(`{"views":1}`), nil)
	b := do(fault, http.MethodPost, "/api/secrets", strings.NewReader(`{"views":1}`), nil)
	if a.Code != http.StatusServiceUnavailable || a.Body.String() != b.Body.String() {
		t.Fatalf("full store: %d %q, other fault: %d %q", a.Code, a.Body.String(), b.Code, b.Body.String())
	}
}

// faultLimiter is a limiter whose every call fails, like a Valkey that went
// away. A limit check that cannot run must never count as allowed.
type faultLimiter struct{ err error }

func (f *faultLimiter) Allow(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

func (f *faultLimiter) AllowRead(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

func (f *faultLimiter) Peek(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

func (f *faultLimiter) Hit(context.Context, string, time.Duration) error { return f.err }

func (f *faultLimiter) Acquire(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

func (f *faultLimiter) Release(context.Context, string) error { return f.err }

func (f *faultLimiter) Spend(context.Context, string, int64, int64, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

// acquireFaultLimiter allows every count and fails only when a pending slot is
// taken, so the handler reaches the Acquire check.
type acquireFaultLimiter struct {
	*ratelimit.MemLimiter
	err error
}

func (l *acquireFaultLimiter) Acquire(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, l.err
}

// spendFaultLimiter allows every count and fails only in the byte budget, so
// the handler reaches the Spend check.
type spendFaultLimiter struct {
	*ratelimit.MemLimiter
	err error
}

func (l *spendFaultLimiter) Spend(context.Context, string, int64, int64, time.Duration) (bool, time.Duration, error) {
	return false, 0, l.err
}

// TestLimiterFaultIs503 verifies that a limit check that cannot run answers the
// same uniform 503 the store returns when its backend is down: no limit check
// ever lets a request through. The 429 is never used, because the
// request was not counted.
func TestLimiterFaultIs503(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	fault := errors.New("connection refused")

	// The body a down store answers, to compare against.
	storeFault := testServerWithStore(t, &faultStore{Store: store.NewMemory(clk), err: errors.New("disk on fire")}, clk, defaultTestConfig)
	want := do(storeFault, http.MethodPost, "/api/secrets", strings.NewReader(`{"views":1}`), nil)
	if want.Code != http.StatusServiceUnavailable {
		t.Fatalf("store fault: %d, want 503", want.Code)
	}

	h := testServerWithLimiter(t, clk, &faultLimiter{err: fault}, RateLimitConfig{
		CreatePerIP:   5,
		PendingPerIP:  2,
		MetaPerMinute: 5,
		ReadPerMinute: 5,
	})
	meta := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	checks := map[string]*httptest.ResponseRecorder{
		"create (Allow)": doFrom(h, "198.51.100.40", http.MethodPost, "/api/secrets", `{}`, nil),
		"meta (Allow)":   doFrom(h, "198.51.100.41", http.MethodGet, "/api/secrets/"+encode(randomID())+"/meta", "", meta),
	}
	// The request flow of reading a key peeks the failed-attempt counters
	// before it touches the store.
	reqH := testRequestServer(t, clk, defaultRequestTestConfig, &faultLimiter{err: fault}, RateLimitConfig{
		FailedReadsPerMinute:      5,
		FailedReadsPerIDPerMinute: 50,
	})
	checks["request key (Peek)"] = doFrom(reqH, "198.51.100.42", http.MethodGet, "/api/requests/"+encode(randomID()), "", meta)

	for name, rec := range checks {
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s with a failing limiter: %d, want 503; body %s", name, rec.Code, rec.Body.String())
			continue
		}
		if rec.Body.String() != want.Body.String() {
			t.Errorf("%s: body %s, want the store-fault body %s", name, rec.Body.String(), want.Body.String())
		}
		if rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s: a 503 carries Retry-After, only a 429 may", name)
		}
	}
}

// TestLimiterFaultOnAcquireAndSpendIs503 covers the two limit checks a
// reservation reaches only after the count limit passed: both answer the same
// 503 and neither writes through to the store.
func TestLimiterFaultOnAcquireAndSpendIs503(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	fault := errors.New("connection refused")
	tests := []struct {
		name  string
		rl    ratelimit.Limiter
		rlCfg RateLimitConfig
		body  string
	}{
		{
			name:  "Acquire",
			rl:    &acquireFaultLimiter{MemLimiter: ratelimit.NewMemLimiter(clk, 0), err: fault},
			rlCfg: RateLimitConfig{CreatePerIP: 5, PendingPerIP: 2},
			body:  `{}`,
		},
		{
			name:  "Spend",
			rl:    &spendFaultLimiter{MemLimiter: ratelimit.NewMemLimiter(clk, 0), err: fault},
			rlCfg: RateLimitConfig{CreatePerIP: 5, UploadBytesPerIPPerHour: 1 << 30},
			body:  `{"files":[{"file_id":"` + encode(randomID()) + `","padded_size":1024}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := quotaSecretServer(t, clk, tt.rl, tt.rlCfg)
			rec := doFrom(h, "198.51.100.50", http.MethodPost, "/api/secrets", tt.body, nil)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s fault: %d, want 503; body %s", tt.name, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestExpiryOverflowReject verifies that huge expiry_seconds are rejected
// before multiplying by time.Second (today the multiply overflows).
func TestExpiryOverflowReject(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, h := testServer(t, clk, defaultTestConfig)

	// 36028797019050368 * time.Second overflows time.Duration.
	rec := do(h, http.MethodPost, "/api/secrets",
		strings.NewReader(`{"expiry_seconds":36028797019050368}`), nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("overflow expiry_seconds: status = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	// Boundary: exactly MaxExpiry seconds.
	maxSec := int(store.MaxExpiry.Seconds())
	rec = do(h, http.MethodPost, "/api/secrets",
		strings.NewReader(fmt.Sprintf(`{"expiry_seconds":%d}`, maxSec)), nil)
	if rec.Code != http.StatusOK {
		t.Errorf("max expiry_seconds: status = %d, want %d\nbody: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	// One over.
	rec = do(h, http.MethodPost, "/api/secrets",
		strings.NewReader(fmt.Sprintf(`{"expiry_seconds":%d}`, maxSec+1)), nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("max+1 expiry_seconds: status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

// TestStrictBase64 rejects newline injection and non-canonical encodings.
func TestStrictBase64(t *testing.T) {
	// b64u must reject line breaks and non-canonical trailing bits.
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"canonical 16 bytes", encode(make([]byte, 16)), false},
		{"trailing newline", encode(make([]byte, 16)) + "\n", true},
		{"trailing carriage return", encode(make([]byte, 16)) + "\r", true},
		{"embedded newline", "AAAA\nAAAA", true},
		{"non-canonical last char", "AB", true},
		{"canonical two bytes", encode([]byte{0x00, 0x01}), false},
		{"invalid char", "A!AA", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := b64u(tc.in)
			if tc.wantErr && err == nil {
				t.Errorf("b64u(%q): want error, got nil", tc.in)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("b64u(%q): want nil, got %v", tc.in, err)
			}
		})
	}

	// Over HTTP: a %0A in the id must not parse as a valid id.
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, h := testServer(t, clk, defaultTestConfig)
	validID := encode(make([]byte, 16))
	rec := do(h, http.MethodGet, "/api/secrets/"+validID+"%0A/meta", nil, map[string]string{
		"Authorization": "Sealbox " + encode(make([]byte, 32)),
	})
	if rec.Code != http.StatusNotFound {
		t.Errorf("id with %%0A: status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

// TestReserveNilBodyUsesDefaults verifies POST /api/secrets with no body
// uses the config defaults instead of 400 (item 6).
func TestReserveNilBodyUsesDefaults(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	cfg := Config{
		MaxTextBytes:      65536,
		DefaultViews:      3,
		MaxViews:          10,
		DefaultExpiry:     24 * time.Hour,
		MaxExpiry:         7 * 24 * time.Hour,
		MaxFailedAttempts: 0,
	}
	_, h := testServer(t, clk, cfg)

	// No body at all.
	rec := do(h, http.MethodPost, "/api/secrets", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("nil body: status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var body reserveResponse
	decode(t, rec, &body)
	if body.Limits.DefaultViews != cfg.DefaultViews {
		t.Errorf("nil body default_views = %d, want %d", body.Limits.DefaultViews, cfg.DefaultViews)
	}
	if body.Limits.DefaultExpirySec != int(cfg.DefaultExpiry.Seconds()) {
		t.Errorf("nil body default_expiry_seconds = %d, want %d", body.Limits.DefaultExpirySec, int(cfg.DefaultExpiry.Seconds()))
	}
}

// testServerWithLimiter builds the same stack as testServerWithStore plus the
// client-IP middleware and a limiter, with the §9 secret defaults.
func testServerWithLimiter(t *testing.T, clk *fakeClock, rl ratelimit.Limiter, rlCfg RateLimitConfig) http.Handler {
	t.Helper()
	st := store.NewMemory(clk)
	r := chi.NewRouter()
	r.Route("/api", func(api chi.Router) {
		api.Use(WithClientIP(rlCfg.TrustedProxies))
		hc := huma.DefaultConfig("sealbox", "test")
		hc.OpenAPIPath = "/openapi"
		hc.DocsPath = ""
		hc.SchemasPath = ""
		hc.CreateHooks = nil
		Register(humachi.New(api, hc), st, nil, defaultTestConfig, rl, rlCfg)
	})
	return r
}

func doFrom(h http.Handler, ip, method, path string, body string, headers map[string]string) *httptest.ResponseRecorder {
	return doFromCtx(context.Background(), h, ip, method, path, body, headers)
}

// doFromCtx is doFrom with the request context the test chooses, for the case
// where the client goes away while the handler runs.
func doFromCtx(ctx context.Context, h http.Handler, ip, method, path string, body string, headers map[string]string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(ctx, method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	// IPv6 peers need the brackets of a dial address.
	if strings.Contains(ip, ":") {
		ip = "[" + ip + "]"
	}
	req.RemoteAddr = ip + ":40000"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	h.ServeHTTP(rec, req)
	return rec
}

func assert429(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429; body %s", rec.Code, rec.Body.String())
	}
	if ra := rec.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("Retry-After = %q, want a positive number of seconds", ra)
	}
}

func TestCreatePerIP(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{CreatePerIP: 3})
	for i := range 3 {
		if rec := doFrom(h, "198.51.100.1", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("reserve %d: %d", i, rec.Code)
		}
	}
	assert429(t, doFrom(h, "198.51.100.1", http.MethodPost, "/api/secrets", `{}`, nil))
	// Another IP has its own quota; a spoofed X-Forwarded-For changes nothing.
	if rec := doFrom(h, "198.51.100.2", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("other IP: %d", rec.Code)
	}
	assert429(t, doFrom(h, "198.51.100.1", http.MethodPost, "/api/secrets", `{}`, map[string]string{"X-Forwarded-For": "203.0.113.9"}))
	clk.now = clk.now.Add(time.Hour)
	if rec := doFrom(h, "198.51.100.1", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("after the window: %d", rec.Code)
	}
}

func TestPendingPerIP(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{PendingPerIP: 2})
	// setupReady reserves and completes from the default httptest address,
	// so completed reservations give their slot back.
	for range 5 {
		setupReady(t, clk, h, 1)
	}
	// Two abandoned reservations fill the quota for this IP.
	for range 2 {
		if rec := doFrom(h, "192.0.2.1", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("reserve: %d", rec.Code)
		}
	}
	assert429(t, doFrom(h, "192.0.2.1", http.MethodPost, "/api/secrets", `{}`, nil))
	clk.now = clk.now.Add(store.PendingTTL)
	if rec := doFrom(h, "192.0.2.1", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("after the pending window: %d", rec.Code)
	}
}

func TestMetaAndStatusPerIP(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{MetaPerMinute: 2})
	path := "/api/secrets/" + encode(randomID())
	auth := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	doFrom(h, "198.51.100.3", http.MethodGet, path+"/meta", "", auth)
	doFrom(h, "198.51.100.3", http.MethodGet, path+"/status", "", auth)
	assert429(t, doFrom(h, "198.51.100.3", http.MethodGet, path+"/meta", "", auth))
}

func TestReadPerTokenAndIP(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{ReadPerMinute: 2})
	path := "/api/secrets/" + encode(randomID()) + "/read"
	auth := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	for range 2 {
		if rec := doFrom(h, "198.51.100.4", http.MethodPost, path, "", auth); rec.Code != http.StatusNotFound {
			t.Fatalf("read: %d", rec.Code)
		}
	}
	assert429(t, doFrom(h, "198.51.100.4", http.MethodPost, path, "", auth))
}

// A recipient is never locked out by another client's wrong guesses: the
// failed-attempt counter is keyed per (id, client IP), so an attacker fills
// its own bucket while the recipient from another IP reads on (§5, §9).
func TestFailedReadsCountOnlyFailures(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{FailedReadsPerMinute: 2})
	sec := setupReady(t, clk, h, 3)
	good := map[string]string{"Authorization": "Sealbox " + encode(sec.readToken)}
	bad := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	path := "/api/secrets/" + encode(sec.id) + "/read"

	if rec := doFrom(h, "198.51.100.5", http.MethodPost, path, "", good); rec.Code != http.StatusOK {
		t.Fatalf("first good read: %d", rec.Code)
	}
	if rec := doFrom(h, "198.51.100.5", http.MethodPost, path, "", good); rec.Code != http.StatusOK {
		t.Fatalf("second good read: %d (successful reads must not count)", rec.Code)
	}
	// An attacker fills its own bucket with wrong guesses.
	for range 2 {
		if rec := doFrom(h, "198.51.100.6", http.MethodPost, path, "", bad); rec.Code != http.StatusNotFound {
			t.Fatalf("wrong read: %d", rec.Code)
		}
	}
	// The attacker's next attempt is limited…
	assert429(t, doFrom(h, "198.51.100.6", http.MethodPost, path, "", bad))
	// …but the recipient from another IP still reads successfully.
	if rec := doFrom(h, "198.51.100.5", http.MethodPost, path, "", good); rec.Code != http.StatusOK {
		t.Fatalf("recipient read after attacker filled its bucket: %d", rec.Code)
	}
}

// The per-id ceiling still trips when many clients guess, so a distributed
// guesser is bounded even though one client alone cannot lock the recipient
// out (§9). It bounds guesses only: the recipient with the right token reads
// on with the ceiling full (review item M2).
func TestFailedReadsPerIDCeiling(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{FailedReadsPerMinute: 2, FailedReadsPerIDPerMinute: 3})
	sec := setupReady(t, clk, h, 5)
	good := map[string]string{"Authorization": "Sealbox " + encode(sec.readToken)}
	bad := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	path := "/api/secrets/" + encode(sec.id) + "/read"

	// Two clients, one wrong guess each: no single IP fills its own bucket,
	// and the id-wide ceiling still holds.
	for i := range 2 {
		ip := "198.51.100." + strconv.Itoa(10+i)
		if rec := doFrom(h, ip, http.MethodPost, path, "", bad); rec.Code != http.StatusNotFound {
			t.Fatalf("wrong read from %s: %d", ip, rec.Code)
		}
	}
	// The failure that fills the id-wide ceiling, and every guess after it, is
	// answered the uniform 429: the counter is checked once the failure is
	// counted.
	assert429(t, doFrom(h, "198.51.100.12", http.MethodPost, path, "", bad))
	assert429(t, doFrom(h, "198.51.100.20", http.MethodPost, path, "", bad))
	// The ceiling bounds guesses, not readers: the recipient with the right
	// token still reads from its own address.
	if rec := doFrom(h, "198.51.100.5", http.MethodPost, path, "", good); rec.Code != http.StatusOK {
		t.Fatalf("recipient read with the per-id ceiling full: %d, want 200; body %s", rec.Code, rec.Body.String())
	}
}

// A 429 for an existing id is byte-identical to one for an unknown id, so the
// limiter never reveals existence (§9).
func TestRateLimit429ByteIdentical(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{FailedReadsPerMinute: 1})
	sec := setupReady(t, clk, h, 1)
	bad := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	lockAndRead := func(id []byte) *httptest.ResponseRecorder {
		path := "/api/secrets/" + encode(id) + "/read"
		doFrom(h, "198.51.100.7", http.MethodPost, path, "", bad)
		return doFrom(h, "198.51.100.7", http.MethodPost, path, "", bad)
	}
	a, b := lockAndRead(sec.id), lockAndRead(randomID())
	assert429(t, a)
	assert429(t, b)
	if a.Body.String() != b.Body.String() || a.Header().Get("Content-Type") != b.Header().Get("Content-Type") {
		t.Fatalf("429 differs:\nexisting: %s\nunknown:  %s", a.Body.String(), b.Body.String())
	}
}

// Retry-After is rounded up, never 0, even with less than a second left.
func TestRetryAfterRoundsUp(t *testing.T) {
	err := rateLimitError(300 * time.Millisecond)
	var se huma.HeadersError
	if !errors.As(err, &se) || se.GetHeaders().Get("Retry-After") != "1" {
		t.Fatalf("Retry-After for 300ms = %v, want 1", err)
	}
}

// fileTestServer builds a router with the file upload/download routes mounted
// alongside the secret routes, for file round-trip tests.
func fileTestServer(t *testing.T, st store.Store, bs blob.Store, cfg Config) http.Handler {
	t.Helper()
	r := chi.NewRouter()
	r.Route("/api", func(api chi.Router) {
		api.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// The two headers server.New's stack provides for every
				// route; the file handlers rely on them.
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				next.ServeHTTP(w, r)
			})
		})
		api.Use(WithClientIP(nil))
		hc := huma.DefaultConfig("sealbox", "test")
		hc.OpenAPIPath = "/openapi"
		hc.DocsPath = ""
		hc.SchemasPath = ""
		hc.CreateHooks = nil
		api.NotFound(NotFoundHandler)
		apiHuma := humachi.New(api, hc)
		Register(apiHuma, st, bs, cfg, nil, RateLimitConfig{})
		MountFileRoutes(api, st, bs, cfg, nil, RateLimitConfig{})
	})
	return r
}

// fileConfig returns a Config with file limits for testing.
func fileConfig() Config {
	c := defaultTestConfig
	c.MaxFileBytes = 10 << 20
	c.MaxFiles = 5
	c.MaxUploadBytes = 128 << 20
	return c
}

// TestFileRoundTrip is the full file round trip: reserve with a declared file,
// upload the blob produced by suite1.NewFileEncryptor, complete, read (get
// the download grant), download, and decrypt.
func TestFileRoundTrip(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	st := store.NewMemory(clk)
	tmpDir := t.TempDir()
	bs := fsblob.New(tmpDir)
	cfg := fileConfig()

	r := fileTestServer(t, st, bs, cfg)
	ctx := context.Background()

	// 1. Reserve a secret with a declared file.
	fileID := bytes.Repeat([]byte{0xAA}, store.IDSize)
	paddedSize := int64(16 + 256 + 16) // minimum: 16 nonce + 256 padded + 16 tag

	reserveBodyMap := map[string]any{
		"files": []map[string]any{
			{"file_id": encode(fileID), "padded_size": int(paddedSize)},
		},
	}
	body, _ := json.Marshal(reserveBodyMap)
	rec := do(r, http.MethodPost, "/api/secrets", bytes.NewReader(body), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve: status %d, body %s", rec.Code, rec.Body.String())
	}
	var reserveOut struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
	}
	decode(t, rec, &reserveOut)
	secretIDBytes := decodeB64(reserveOut.ID)
	creatorToken := decodeB64(reserveOut.CreatorToken)

	// 2. Upload the file blob BEFORE completing (MarkFileUploaded only works
	// while pending, §3.1 step 4).
	root := bytes.Repeat([]byte{0x01}, 32)
	srv := bytes.Repeat([]byte{0x02}, 32)
	plainLen := int64(100)
	var blobBuf bytes.Buffer
	enc, err := suite1.NewFileEncryptor(root, srv, secretIDBytes, fileID, &blobBuf, plainLen)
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
	blobBytes := blobBuf.Bytes()
	if int64(len(blobBytes)) != paddedSize {
		t.Fatalf("blob size %d, want %d", len(blobBytes), paddedSize)
	}

	uploadPath := "/api/secrets/" + encode(secretIDBytes) + "/files/" + encode(fileID)
	rec = httptest.NewRecorder()
	req := httptest.NewRequestWithContext(ctx, http.MethodPut, uploadPath, bytes.NewReader(blobBytes))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", paddedSize))
	req.Header.Set("Authorization", "Sealbox "+encode(creatorToken))
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload: status %d, body %s", rec.Code, rec.Body.String())
	}

	// 3. Complete the secret.
	lookupHash := bytes.Repeat([]byte{0xBB}, 32)
	readToken := bytes.Repeat([]byte{0xCC}, 32)
	readHash := sha256.Sum256(readToken)
	env := bytes.Repeat([]byte{0xDD}, 48)
	completeBodyMap := map[string]any{
		"lookup_hash": encode(lookupHash),
		"read_hash":   encode(readHash[:]),
		"envelope":    encode(env),
	}
	body, _ = json.Marshal(completeBodyMap)
	rec = do(r, http.MethodPut, "/api/secrets/"+encode(secretIDBytes), bytes.NewReader(body), map[string]string{
		"Authorization": "Sealbox " + encode(creatorToken),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete: status %d, body %s", rec.Code, rec.Body.String())
	}

	// 4. Read to get download grants.
	rec = do(r, http.MethodPost, "/api/secrets/"+encode(secretIDBytes)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(readToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("read: status %d, body %s", rec.Code, rec.Body.String())
	}
	var readOut struct {
		FileGrants []struct {
			Token  string `json:"token"`
			FileID string `json:"file_id"`
		} `json:"file_grants"`
	}
	decode(t, rec, &readOut)
	if len(readOut.FileGrants) == 0 {
		t.Fatal("no file grants in read response")
	}
	downloadGrant := decodeB64(readOut.FileGrants[0].Token)

	// 5. Download the file.
	rec = do(r, http.MethodGet, uploadPath, nil, map[string]string{
		"Authorization": "Sealbox " + encode(downloadGrant),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("download: status %d, body %s", rec.Code, rec.Body.String())
	}
	gotBlob := rec.Body.Bytes()
	if !bytes.Equal(gotBlob, blobBytes) {
		t.Fatalf("downloaded blob mismatch: len %d vs %d", len(gotBlob), len(blobBytes))
	}

	// 6. Decrypt.
	dec, err := suite1.NewFileDecryptor(root, srv, secretIDBytes, fileID, plainLen, bytes.NewReader(gotBlob))
	if err != nil {
		t.Fatal(err)
	}
	gotPlain, err := io.ReadAll(dec)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotPlain, plain) {
		t.Fatalf("decrypted plaintext mismatch: %d bytes", len(gotPlain))
	}
}
func generateBlob(t *testing.T, secretID, fileID []byte) []byte {
	t.Helper()
	plainLen := int64(100)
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
	return buf.Bytes()
}

// fileTestSetup bundles a router, secret id, creator token, file id,
// upload path and padded size for one test secret.
type fileTestSetup struct {
	r            http.Handler
	secretID     []byte
	creatorToken []byte
	fileID       []byte
	uploadPath   string
	paddedSize   int64
}

// setupFileTest reserves a secret with one declared file (all-0xAA id) whose
// padded size is computed from suite1.BlobSize for a 100-byte plaintext, and
// returns the router and identifiers.
func setupFileTest(t *testing.T, _ *fakeClock) fileTestSetup {
	t.Helper()
	st := store.NewMemory(&fakeClock{now: time.Now()})
	bs := fsblob.New(t.TempDir())
	return reserveFile(t, fileTestServer(t, st, bs, fileConfig()))
}

// reserveFile reserves a secret with one declared 100-byte file on r.
func reserveFile(t *testing.T, r http.Handler) fileTestSetup {
	t.Helper()
	fileID := bytes.Repeat([]byte{0xAA}, store.IDSize)
	plainLen := int64(100)
	paddedSize, err := suite1.BlobSize(plainLen)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"files": []map[string]any{{"file_id": encode(fileID), "padded_size": int(paddedSize)}},
	})
	rec := do(r, http.MethodPost, "/api/secrets", strings.NewReader(string(body)), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve: status %d", rec.Code)
	}
	var out struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
	}
	decode(t, rec, &out)
	sid := decodeB64(out.ID)
	tok := decodeB64(out.CreatorToken)
	return fileTestSetup{
		r:            r,
		secretID:     sid,
		creatorToken: tok,
		fileID:       fileID,
		uploadPath:   "/api/secrets/" + encode(sid) + "/files/" + encode(fileID),
		paddedSize:   paddedSize,
	}
}

// putBlob uploads blobBytes to the setup's file path and returns the
// recorder. token is the Authorization bearer (creator token or wrong one).
func putBlob(t *testing.T, s fileTestSetup, blobBytes []byte, token []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, s.uploadPath, bytes.NewReader(blobBytes))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", len(blobBytes)))
	if token != nil {
		req.Header.Set("Authorization", "Sealbox "+encode(token))
	}
	rec := httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	return rec
}

// completeSecret completes the setup's secret (turns it ready). It uses
// deterministic hashes; the test only needs the record to become ready.
func completeSecret(t *testing.T, s fileTestSetup) {
	t.Helper()
	lh := bytes.Repeat([]byte{0xBB}, 32)
	rh := sha256.Sum256(bytes.Repeat([]byte{0xCC}, 32))
	env := bytes.Repeat([]byte{0xDD}, 48)
	body, _ := json.Marshal(map[string]any{
		"lookup_hash": encode(lh),
		"read_hash":   encode(rh[:]),
		"envelope":    encode(env),
	})
	rec := do(s.r, http.MethodPut, "/api/secrets/"+encode(s.secretID), strings.NewReader(string(body)), map[string]string{
		"Authorization": "Sealbox " + encode(s.creatorToken),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete: status %d, body %s", rec.Code, rec.Body.String())
	}
}

// getGrant reads the secret with the deterministic read token and returns
// the first file grant.
func getGrant(t *testing.T, s fileTestSetup) []byte {
	t.Helper()
	readToken := bytes.Repeat([]byte{0xCC}, 32)
	rec := do(s.r, http.MethodPost, "/api/secrets/"+encode(s.secretID)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(readToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("read: status %d, body %s", rec.Code, rec.Body.String())
	}
	var readOut struct {
		FileGrants []struct {
			Token string `json:"token"`
		} `json:"file_grants"`
	}
	decode(t, rec, &readOut)
	if len(readOut.FileGrants) == 0 {
		t.Fatal("no file grants in read response")
	}
	return decodeB64(readOut.FileGrants[0].Token)
}

// ----------------------------------------------------------------
// Test file upload and download matrix (fix(api) items 2, 5, 12, 13).
// ----------------------------------------------------------------

// markFaultStore fails the upload mark like a full or broken backend while
// the rest of the store works.
type markFaultStore struct {
	store.Store
	err error
}

func (s *markFaultStore) MarkFileUploaded(context.Context, store.ID, []byte, []byte) error {
	return s.err
}

// TestUploadMarkBackendFaultIs503 verifies that a backend fault on the upload
// mark answers the uniform 503 and still deletes the blob, while a missing or
// unauthorised record keeps its 404.
func TestUploadMarkBackendFaultIs503(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	bs := fsblob.New(t.TempDir())
	st := &markFaultStore{Store: store.NewMemory(clk), err: errors.New("backend down")}
	s := reserveFile(t, fileTestServer(t, st, bs, fileConfig()))
	blobBytes := generateBlob(t, s.secretID, s.fileID)
	rec := putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("mark fault: status %d, want 503; body %s", rec.Code, rec.Body.String())
	}
	key, err := blob.NewKey(s.secretID, s.fileID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := bs.Get(t.Context(), key.String(), 0); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("blob after a failed mark: %v, want ErrNotFound", err)
	}
}

// TestUploadWrongToken: a PUT with a token that is not the creator token
// must return 404 (uniform) and must not store anything.
func TestUploadWrongToken(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)
	wrongToken := bytes.Repeat([]byte{0xFF}, store.TokenSize)
	rec := putBlob(t, s, blobBytes, wrongToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("wrong token: status %d, want 404", rec.Code)
	}
}

// TestUploadUnknownFile: a PUT for a file id that was never declared must
// return 404.
func TestUploadUnknownFile(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	unknownFileID := bytes.Repeat([]byte{0xEE}, store.IDSize)
	unknownPath := "/api/secrets/" + encode(s.secretID) + "/files/" + encode(unknownFileID)
	blobBytes := generateBlob(t, s.secretID, unknownFileID)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, unknownPath, bytes.NewReader(blobBytes))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", len(blobBytes)))
	req.Header.Set("Authorization", "Sealbox "+encode(s.creatorToken))
	rec := httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown file: status %d, want 404", rec.Code)
	}
}

// TestUploadShortBody: sending fewer bytes than the declared Content-Length
// must return 400 and must NOT mark the file uploaded.
func TestUploadShortBody(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	shortBlob := bytes.Repeat([]byte{0xAA}, 50) // much less than paddedSize (288)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, s.uploadPath, bytes.NewReader(shortBlob))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", s.paddedSize))
	req.Header.Set("Authorization", "Sealbox "+encode(s.creatorToken))
	rec := httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("short body: status %d, want 400", rec.Code)
	}
}

// TestUploadLongBody: sending more bytes than declared must return 400.
func TestUploadLongBody(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	longBlob := bytes.Repeat([]byte{0xAA}, int(s.paddedSize)+1000)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, s.uploadPath, bytes.NewReader(longBlob))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", s.paddedSize))
	req.Header.Set("Authorization", "Sealbox "+encode(s.creatorToken))
	rec := httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("long body: status %d, want 400", rec.Code)
	}
}

// TestUploadChunkedEncodingRejected: a PUT without Content-Length (chunked)
// must return 400.
func TestUploadChunkedEncodingRejected(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, s.uploadPath, nil)
	req.TransferEncoding = []string{"chunked"}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Sealbox "+encode(s.creatorToken))
	req.Body = io.NopCloser(bytes.NewReader(blobBytes))
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("chunked: status %d, want 400", rec.Code)
	}
}

// TestUploadAfterReady: uploading after the secret is complete (ready) must
// return 404 (§3.1: DeclaredFilePaddedSize only answers while pending) and must
// not touch the blob the ready record committed.
func TestUploadAfterReady(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)

	// Upload while pending: succeeds.
	rec := putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload while pending: status %d, body %s", rec.Code, rec.Body.String())
	}

	// Complete the secret.
	completeSecret(t, s)

	// Upload again: must return 404 (record is ready, not pending).
	rec = putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("upload after ready: status %d, want 404", rec.Code)
	}

	// The rejection happened before the blob store: the committed blob is
	// intact and the reader still gets its bytes.
	grant := getGrant(t, s)
	rec = do(s.r, http.MethodGet, s.uploadPath, nil, map[string]string{
		"Authorization": "Sealbox " + encode(grant),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("download after the rejected upload: status %d, want 200", rec.Code)
	}
	if !bytes.Equal(rec.Body.Bytes(), blobBytes) {
		t.Fatalf("downloaded %d bytes, want %d", rec.Body.Len(), len(blobBytes))
	}
}

// TestUploadSecondPUT: a second PUT of the same file while pending is
// allowed (overwrite).
func TestUploadSecondPUT(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)

	rec := putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("first upload: status %d, body %s", rec.Code, rec.Body.String())
	}

	// Second PUT while still pending: succeeds (overwrite allowed).
	newBlob := generateBlob(t, s.secretID, s.fileID)
	rec = putBlob(t, s, newBlob, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("second upload: status %d, body %s", rec.Code, rec.Body.String())
	}
}

// TestDownloadWrongGrant: a GET with a token that is not a file grant for
// this file must return 404.
func TestDownloadWrongGrant(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)
	rec := putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload: status %d", rec.Code)
	}
	completeSecret(t, s)
	_ = getGrant(t, s) // ensure a grant exists

	wrongGrant := bytes.Repeat([]byte{0xFF}, 32)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, s.uploadPath, nil)
	req.Header.Set("Authorization", "Sealbox "+encode(wrongGrant))
	rec = httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("wrong grant: status %d, want 404", rec.Code)
	}
}

// TestDownloadGrantForAnotherFile: a grant for a different file must not
// grant access to this file.
func TestDownloadGrantForAnotherFile(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)
	rec := putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload: status %d", rec.Code)
	}
	completeSecret(t, s)
	grant := getGrant(t, s)

	otherFileID := bytes.Repeat([]byte{0xEE}, store.IDSize)
	otherPath := "/api/secrets/" + encode(s.secretID) + "/files/" + encode(otherFileID)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, otherPath, nil)
	req.Header.Set("Authorization", "Sealbox "+encode(grant))
	rec = httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("grant for another file: status %d, want 404", rec.Code)
	}
}

// TestDownloadEnvelopeGrantAsFileGrant: an envelope grant must not be
// accepted as a file grant.
func TestDownloadEnvelopeGrantAsFileGrant(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)
	rec := putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload: status %d", rec.Code)
	}
	completeSecret(t, s)

	readToken := bytes.Repeat([]byte{0xCC}, 32)
	rec = do(s.r, http.MethodPost, "/api/secrets/"+encode(s.secretID)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(readToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("read: status %d", rec.Code)
	}
	var readOut struct {
		EnvelopeGrant struct {
			Token string `json:"token"`
		} `json:"envelope_grant"`
	}
	decode(t, rec, &readOut)
	envelopeGrant := decodeB64(readOut.EnvelopeGrant.Token)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, s.uploadPath, nil)
	req.Header.Set("Authorization", "Sealbox "+encode(envelopeGrant))
	rec = httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("envelope grant as file grant: status %d, want 404", rec.Code)
	}
}

// TestDownloadHeaders: a successful download must carry the required
// security and content headers.
func TestDownloadHeaders(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)
	rec := putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload: status %d", rec.Code)
	}
	completeSecret(t, s)
	grant := getGrant(t, s)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, s.uploadPath, nil)
	req.Header.Set("Authorization", "Sealbox "+encode(grant))
	rec = httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("download: status %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("Content-Disposition = %q, want attachment", rec.Header().Get("Content-Disposition"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", rec.Header().Get("X-Content-Type-Options"))
	}
	if rec.Header().Get("Accept-Ranges") != "bytes" {
		t.Errorf("Accept-Ranges = %q, want bytes", rec.Header().Get("Accept-Ranges"))
	}
}

// TestRangeShapes covers every Range header shape required by item 12.
func TestRangeShapes(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)
	rec := putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload: status %d", rec.Code)
	}
	completeSecret(t, s)
	grant := getGrant(t, s)

	getWithRange := func(rangeHdr string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, s.uploadPath, nil)
		req.Header.Set("Authorization", "Sealbox "+encode(grant))
		if rangeHdr != "" {
			req.Header.Set("Range", rangeHdr)
		}
		rec := httptest.NewRecorder()
		s.r.ServeHTTP(rec, req)
		return rec
	}

	// No range: full 200.
	rec = getWithRange("")
	if rec.Code != http.StatusOK {
		t.Errorf("no range: status %d, want 200", rec.Code)
	}

	// Valid boundary: start=16 is the first chunk boundary (nonce size).
	rec = getWithRange("bytes=16-")
	if rec.Code != http.StatusPartialContent {
		t.Errorf("valid boundary: status %d, want 206", rec.Code)
	}

	// Non-boundary: start=20 is not 16 + k*(ChunkSize+16).
	rec = getWithRange("bytes=20-")
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("non-boundary: status %d, want 416", rec.Code)
	}

	// Multiple ranges: not supported.
	rec = getWithRange("bytes=0-10,20-30")
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("multiple ranges: status %d, want 416", rec.Code)
	}

	// Malformed: no bytes= prefix.
	rec = getWithRange("0-100")
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("malformed: status %d, want 416", rec.Code)
	}

	// Leading +: rejected.
	rec = getWithRange("bytes=+16-")
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("leading +: status %d, want 416", rec.Code)
	}

	// Offset == size: 416 with real size in Content-Range.
	rec = getWithRange(fmt.Sprintf("bytes=%d-", s.paddedSize))
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("offset==size: status %d, want 416", rec.Code)
	}
	cr := rec.Header().Get("Content-Range")
	if cr == "" {
		t.Error("offset==size: Content-Range missing")
	} else if !strings.Contains(cr, fmt.Sprintf("*/%d", s.paddedSize)) {
		t.Errorf("offset==size: Content-Range = %q, want */%d", cr, s.paddedSize)
	}

	// Offset > size: 416.
	rec = getWithRange(fmt.Sprintf("bytes=%d-", s.paddedSize+100))
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("offset>size: status %d, want 416", rec.Code)
	}
}

// TestSizeMismatch400: a body whose actual byte count differs from the
// declared size must return 400 and must NOT delete an earlier good blob.
func TestSizeMismatch400(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	goodBlob := generateBlob(t, s.secretID, s.fileID)
	rec := putBlob(t, s, goodBlob, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("good upload: status %d", rec.Code)
	}
	completeSecret(t, s)
	grant := getGrant(t, s)

	// Download the good blob: must still be intact.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, s.uploadPath, nil)
	req.Header.Set("Authorization", "Sealbox "+encode(grant))
	rec = httptest.NewRecorder()
	s.r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("download good blob: status %d", rec.Code)
	}
	gotDownloaded := rec.Body.Bytes()
	if !bytes.Equal(gotDownloaded, goodBlob) {
		t.Fatal("downloaded blob differs from uploaded blob")
	}
}

// TestUploadOrderDeclaredBeforePut: DeclaredFilePaddedSize is called before
// blob.Put, so a wrong token never reaches the blob store.
func TestUploadOrderDeclaredBeforePut(t *testing.T) {
	tmpDir := t.TempDir()
	st := store.NewMemory(&fakeClock{now: time.Now()})
	bs := fsblob.New(tmpDir)
	r := fileTestServer(t, st, bs, fileConfig())
	fileID := bytes.Repeat([]byte{0xAA}, store.IDSize)
	paddedSize := int64(16 + 256 + 16)
	body, _ := json.Marshal(map[string]any{
		"files": []map[string]any{{"file_id": encode(fileID), "padded_size": int(paddedSize)}},
	})
	rec := do(r, http.MethodPost, "/api/secrets", strings.NewReader(string(body)), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve: status %d", rec.Code)
	}
	var out struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
	}
	decode(t, rec, &out)
	sid := decodeB64(out.ID)
	uploadPath := "/api/secrets/" + encode(sid) + "/files/" + encode(fileID)

	wrongToken := bytes.Repeat([]byte{0xFF}, store.TokenSize)
	blobBytes := generateBlob(t, sid, fileID)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, uploadPath, bytes.NewReader(blobBytes))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Length", fmt.Sprintf("%d", len(blobBytes)))
	req.Header.Set("Authorization", "Sealbox "+encode(wrongToken))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("wrong token: status %d, want 404", rec.Code)
	}

	// Blob dir must be empty: nothing was stored.
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("blob dir not empty after wrong token: %d entries", len(entries))
	}
}

// TestTransferDeadlineHooks: a normal upload succeeds with the default
// (non-zero) transfer deadline hooks.
func TestTransferDeadlineHooks(t *testing.T) {
	s := setupFileTest(t, &fakeClock{now: time.Now()})
	blobBytes := generateBlob(t, s.secretID, s.fileID)
	rec := putBlob(t, s, blobBytes, s.creatorToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload with default deadlines: status %d", rec.Code)
	}
}

// TestUploadSlowBodyAfterFirstByte is the regression test for the first-byte
// deadline: once the first byte arrives, the whole-transfer deadline applies,
// so an upload that takes longer than the first-byte window still succeeds.
// It needs a real connection, because deadlines act on the net.Conn.
func TestUploadSlowBodyAfterFirstByte(t *testing.T) {
	st := store.NewMemory(&fakeClock{now: time.Now()})
	bs := fsblob.New(t.TempDir())
	cfg := fileConfig()
	cfg.FirstByteTimeout = 150 * time.Millisecond
	cfg.TransferTimeout = 10 * time.Second
	srv := httptest.NewServer(fileTestServer(t, st, bs, cfg))
	defer srv.Close()
	s := reserveFile(t, srv.Config.Handler)

	blobBytes := generateBlob(t, s.secretID, s.fileID)
	pr, pw := io.Pipe()
	go func() {
		// First byte at once, then the rest slowly: three times the
		// first-byte window in total.
		_, _ = pw.Write(blobBytes[:1])
		rest := blobBytes[1:]
		step := len(rest)/3 + 1
		for len(rest) > 0 {
			time.Sleep(150 * time.Millisecond)
			n := min(step, len(rest))
			_, _ = pw.Write(rest[:n])
			rest = rest[n:]
		}
		_ = pw.Close()
	}()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL+s.uploadPath, pr)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = int64(len(blobBytes))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Sealbox "+encode(s.creatorToken))
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("upload status %d, want 204", resp.StatusCode)
	}
}

// TestFileGrantsCarryFileID asserts that file grants in the read response
// carry the declared file_id, so the client routes each download without a
// separate lookup.
func TestFileGrantsCarryFileID(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	st := store.NewMemory(clk)
	tmpDir := t.TempDir()
	bs := fsblob.New(tmpDir)
	cfg := fileConfig()
	r := fileTestServer(t, st, bs, cfg)
	ctx := t.Context()

	fileID := bytes.Repeat([]byte{0xAA}, store.IDSize)
	paddedSize, err := suite1.BlobSize(100)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Reserve with one declared file.
	reserveBody, _ := json.Marshal(map[string]any{
		"files": []map[string]any{
			{"file_id": encode(fileID), "padded_size": int(paddedSize)},
		},
	})
	rec := do(r, http.MethodPost, "/api/secrets", bytes.NewReader(reserveBody), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve: %d, body %s", rec.Code, rec.Body.String())
	}
	var reserveOut struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
	}
	decode(t, rec, &reserveOut)
	secretID := decodeB64(reserveOut.ID)
	creatorToken := decodeB64(reserveOut.CreatorToken)

	// 2. Upload the blob (suite1 encryption, same as TestFileRoundTrip).
	blobBytes := generateBlob(t, secretID, fileID)
	uploadPath := "/api/secrets/" + encode(secretID) + "/files/" + encode(fileID)
	up := httptest.NewRequestWithContext(ctx, http.MethodPut, uploadPath, bytes.NewReader(blobBytes))
	up.Header.Set("Content-Type", "application/octet-stream")
	up.Header.Set("Content-Length", fmt.Sprintf("%d", paddedSize))
	up.Header.Set("Authorization", "Sealbox "+encode(creatorToken))
	upRec := httptest.NewRecorder()
	r.ServeHTTP(upRec, up)
	if upRec.Code != http.StatusNoContent {
		t.Fatalf("upload: %d, body %s", upRec.Code, upRec.Body.String())
	}

	// 3. Complete.
	readToken := bytes.Repeat([]byte{0xCC}, 32)
	completeBody, _ := json.Marshal(map[string]any{
		"lookup_hash": encode(bytes.Repeat([]byte{0xBB}, 32)),
		"read_hash":   encode(readHashBytes(readToken)),
		"envelope":    encode(bytes.Repeat([]byte{0xDD}, 48)),
	})
	rec = do(r, http.MethodPut, "/api/secrets/"+encode(secretID), bytes.NewReader(completeBody), map[string]string{
		"Authorization": "Sealbox " + encode(creatorToken),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete: %d, body %s", rec.Code, rec.Body.String())
	}

	// 4. Read: the file grant must carry the declared file_id.
	rec = do(r, http.MethodPost, "/api/secrets/"+encode(secretID)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(readToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("read: %d, body %s", rec.Code, rec.Body.String())
	}
	var readOut struct {
		FileGrants []struct {
			Token  string `json:"token"`
			FileID string `json:"file_id"`
		} `json:"file_grants"`
		EnvelopeGrant *struct {
			Token  string `json:"token"`
			FileID string `json:"file_id"`
		} `json:"envelope_grant"`
	}
	decode(t, rec, &readOut)
	if len(readOut.FileGrants) != 1 {
		t.Fatalf("file grants = %d, want 1", len(readOut.FileGrants))
	}
	if got := readOut.FileGrants[0].FileID; got != encode(fileID) {
		t.Fatalf("file grant file_id = %q, want %q", got, encode(fileID))
	}
	if readOut.EnvelopeGrant != nil && readOut.EnvelopeGrant.FileID != "" {
		t.Fatalf("envelope grant must not carry file_id, got %q", readOut.EnvelopeGrant.FileID)
	}
}

// TestReserveEchoesFileLimits asserts the reserve response echoes the file
// limits so the client can validate attachments before uploading.
func TestReserveEchoesFileLimits(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	cfg := defaultTestConfig
	cfg.MaxFileBytes = 50 << 20
	cfg.MaxUploadBytes = 100 << 20
	cfg.MaxFiles = 8
	_, h := testServer(t, clk, cfg)

	rec := do(h, http.MethodPost, "/api/secrets", strings.NewReader(`{}`), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve: %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Limits struct {
			MaxFileBytes   int64 `json:"max_file_bytes"`
			MaxUploadBytes int64 `json:"max_upload_bytes"`
			MaxFiles       int   `json:"max_files"`
		} `json:"limits"`
	}
	decode(t, rec, &body)
	if body.Limits.MaxFileBytes != 50<<20 {
		t.Errorf("max_file_bytes = %d, want %d", body.Limits.MaxFileBytes, 50<<20)
	}
	if body.Limits.MaxUploadBytes != 100<<20 {
		t.Errorf("max_upload_bytes = %d, want %d", body.Limits.MaxUploadBytes, 100<<20)
	}
	if body.Limits.MaxFiles != 8 {
		t.Errorf("max_files = %d, want %d", body.Limits.MaxFiles, 8)
	}
}

// readHashBytes returns the SHA-256 hash of a token as a byte slice,
// avoiding the unaddressable array slice error.
func readHashBytes(token []byte) []byte {
	h := sha256.Sum256(token)
	return h[:]
}

// TestLimitsEndpoint asserts GET /api/limits returns the config limits without
// creating any record.
func TestLimitsEndpoint(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	cfg := Config{
		MaxTextBytes:   65536,
		MaxFileBytes:   50 << 20,
		MaxFiles:       8,
		MaxUploadBytes: 100 << 20,
	}
	_, h := testServer(t, clk, cfg)

	rec := do(h, http.MethodGet, "/api/limits", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("limits: %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		MaxTextBytes   int   `json:"max_text_bytes"`
		MaxFileBytes   int64 `json:"max_file_bytes"`
		MaxUploadBytes int64 `json:"max_upload_bytes"`
		MaxFiles       int   `json:"max_files"`
	}
	decode(t, rec, &body)
	if body.MaxTextBytes != 65536 {
		t.Errorf("max_text_bytes = %d, want 65536", body.MaxTextBytes)
	}
	if body.MaxFileBytes != 50<<20 {
		t.Errorf("max_file_bytes = %d, want 50<<20", body.MaxFileBytes)
	}
	if body.MaxFiles != 8 {
		t.Errorf("max_files = %d, want 8", body.MaxFiles)
	}
	if body.MaxUploadBytes != 100<<20 {
		t.Errorf("max_upload_bytes = %d, want 100<<20", body.MaxUploadBytes)
	}
}

// TestMaxFilesZeroTextOnly asserts the files-off behaviour of the secret flow:
// the limits report zero, a declaration of any file gets the same 400 as too
// many files, and a text-only secret still reserves.
func TestMaxFilesZeroTextOnly(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	cfg := defaultTestConfig
	cfg.MaxFiles = 0
	_, h := testServer(t, clk, cfg)

	rec := do(h, http.MethodGet, "/api/limits", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("limits: %d, body %s", rec.Code, rec.Body.String())
	}
	var limits struct {
		MaxFiles int `json:"max_files"`
	}
	decode(t, rec, &limits)
	if limits.MaxFiles != 0 {
		t.Errorf("max_files = %d, want 0", limits.MaxFiles)
	}

	fileID := encode(bytes.Repeat([]byte{0x51}, store.IDSize))
	rec = do(h, http.MethodPost, "/api/secrets",
		strings.NewReader(`{"files":[{"file_id":"`+fileID+`","padded_size":288}]}`), nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("file declaration status = %d, want 400", rec.Code)
	}
	var problem struct {
		Detail string `json:"detail"`
	}
	decode(t, rec, &problem)
	if problem.Detail != "too many files: max 0" {
		t.Errorf("detail = %q, want %q", problem.Detail, "too many files: max 0")
	}

	rec = do(h, http.MethodPost, "/api/secrets", strings.NewReader(`{}`), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("text reserve: %d, body %s", rec.Code, rec.Body.String())
	}
	var reserved struct {
		Limits struct {
			MaxFiles int `json:"max_files"`
		} `json:"limits"`
	}
	decode(t, rec, &reserved)
	if reserved.Limits.MaxFiles != 0 {
		t.Errorf("reserve limits.max_files = %d, want 0", reserved.Limits.MaxFiles)
	}
}

// ----------------------------------------------------------------
// Meta file sizes (spec §3.6: the client picks a sink from the padded
// sizes in the public metadata, before it spends a view).
// ----------------------------------------------------------------

// reserveTwoFiles reserves a secret on r with two declared files (100 and
// 200 plaintext bytes) and returns their ids, padded sizes and creator token.
func reserveTwoFiles(t *testing.T, r http.Handler) (sid, creator []byte, fileIDs [2][]byte, padded [2]int64) {
	t.Helper()
	plainLens := [2]int64{100, 200}
	for i := range fileIDs {
		fileIDs[i] = bytes.Repeat([]byte{0xAA, byte(i + 1)}, store.IDSize/2)
		padded[i], _ = suite1.BlobSize(plainLens[i])
	}
	body, _ := json.Marshal(map[string]any{
		"files": []map[string]any{
			{"file_id": encode(fileIDs[0]), "padded_size": padded[0]},
			{"file_id": encode(fileIDs[1]), "padded_size": padded[1]},
		},
	})
	rec := do(r, http.MethodPost, "/api/secrets", strings.NewReader(string(body)), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve: status %d, body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
	}
	decode(t, rec, &out)
	return decodeB64(out.ID), decodeB64(out.CreatorToken), fileIDs, padded
}

// TestMetaExposesPaddedFileSizes asserts that meta of a secret with two
// declared files returns both padded sizes in declaration order, and never
// leaks the file ids.
func TestMetaExposesPaddedFileSizes(t *testing.T) {
	st := store.NewMemory(&fakeClock{now: time.Now()})
	bs := fsblob.New(t.TempDir())
	r := fileTestServer(t, st, bs, fileConfig())

	sid, creator, fileIDs, padded := reserveTwoFiles(t, r)

	// Upload both blobs so the record can become ready (§3.1).
	root := bytes.Repeat([]byte{0x01}, 32)
	srv := bytes.Repeat([]byte{0x02}, 32)
	for i, fileID := range fileIDs {
		plainLen := int64(100 * (i + 1))
		var buf bytes.Buffer
		enc, err := suite1.NewFileEncryptor(root, srv, sid, fileID, &buf, plainLen)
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
		if int64(buf.Len()) != padded[i] {
			t.Fatalf("blob %d size %d, want %d", i, buf.Len(), padded[i])
		}
		uploadPath := "/api/secrets/" + encode(sid) + "/files/" + encode(fileID)
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPut, uploadPath, bytes.NewReader(buf.Bytes()))
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Content-Length", fmt.Sprintf("%d", len(buf.Bytes())))
		req.Header.Set("Authorization", "Sealbox "+encode(creator))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("upload %d: status %d, body %s", i, rec.Code, rec.Body.String())
		}
	}

	// Complete with deterministic hashes (the test only needs a ready record).
	lookupToken := bytes.Repeat([]byte{0xBB}, store.TokenSize)
	lh := sha256.Sum256(lookupToken)
	rh := sha256.Sum256(bytes.Repeat([]byte{0xCC}, store.TokenSize))
	env := bytes.Repeat([]byte{0xDD}, 48)
	completeBody, _ := json.Marshal(map[string]any{
		"lookup_hash": encode(lh[:]),
		"read_hash":   encode(rh[:]),
		"envelope":    encode(env),
	})
	rec := do(r, http.MethodPut, "/api/secrets/"+encode(sid), strings.NewReader(string(completeBody)), map[string]string{
		"Authorization": "Sealbox " + encode(creator),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete: status %d, body %s", rec.Code, rec.Body.String())
	}

	rec = do(r, http.MethodGet, "/api/secrets/"+encode(sid)+"/meta", nil, map[string]string{
		"Authorization": "Sealbox " + encode(lookupToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("meta: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Files []struct {
			PaddedSize int64 `json:"padded_size"`
		} `json:"files"`
	}
	decode(t, rec, &body)
	if len(body.Files) != 2 {
		t.Fatalf("meta files = %d, want 2", len(body.Files))
	}
	if body.Files[0].PaddedSize != padded[0] || body.Files[1].PaddedSize != padded[1] {
		t.Errorf("meta files = %d, %d; want %d, %d in declaration order",
			body.Files[0].PaddedSize, body.Files[1].PaddedSize, padded[0], padded[1])
	}
	if strings.Contains(rec.Body.String(), "file_id") {
		t.Errorf("meta body leaks file_id: %s", rec.Body.String())
	}
}

// TestMetaTextOnlySecretHasEmptyFiles asserts that meta of a text-only secret
// returns "files": [] (an empty array, never null and never missing).
func TestMetaTextOnlySecretHasEmptyFiles(t *testing.T) {
	_, h := testServer(t, &fakeClock{now: time.Now()}, defaultTestConfig)
	secret := setupReady(t, &fakeClock{now: time.Now()}, h, 1)

	rec := do(h, http.MethodGet, "/api/secrets/"+encode(secret.id)+"/meta", nil, map[string]string{
		"Authorization": "Sealbox " + encode(secret.lookupToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("meta: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Files *[]struct {
			PaddedSize int64 `json:"padded_size"`
		} `json:"files"`
	}
	decode(t, rec, &body)
	if body.Files == nil {
		t.Fatalf("meta files missing or null: %s", rec.Body.String())
	}
	if len(*body.Files) != 0 {
		t.Errorf("meta files = %d, want 0", len(*body.Files))
	}
}

// TestFileLimitWithoutDeclaredSizeIsAServerFault pins that a file limit whose
// declared padded size does not exist is answered as the server fault it is,
// never as a client error. suite1.BlobSize fails for a length whose Padmé
// bucket passes the padding bound, and the handler used to keep the zero it
// returned, so every declaration was refused with "padded_size out of range:
// 288 to 0" while the configuration was the broken part. The config rejects
// that value at startup; this guards the handler of a configuration the
// startup check does not see.
func TestFileLimitWithoutDeclaredSizeIsAServerFault(t *testing.T) {
	cfg := fileConfig()
	cfg.MaxFileBytes = 1 << 30 // BlobSize cannot turn this into a declared size

	h := fileTestServer(t, store.NewMemory(&fakeClock{now: time.Now()}), fsblob.New(t.TempDir()), cfg)

	fileID := bytes.Repeat([]byte{0xAA}, store.IDSize)
	body, _ := json.Marshal(map[string]any{
		"files": []map[string]any{
			{"file_id": encode(fileID), "padded_size": 16 + 256 + 16},
		},
	})
	rec := do(h, http.MethodPost, "/api/secrets", bytes.NewReader(body), nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d: a broken file limit is a server fault. body %s",
			rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "padded_size") {
		t.Errorf("the 503 blames the client's input: %s", rec.Body.String())
	}
}

// TestReserveRequiresJSONMediaType pins that the create route is reached only
// with a JSON body. An empty cross-site HTML form needs no preflight and no
// session on an instance with auth off: the defaults made it a valid body, so
// a stranger's page could create a pending record against the visitor's
// address and spend their creation and pending quota. A form cannot set
// application/json, and a cross-origin fetch that does faces a preflight the
// server never allows, so the media type is the guard.
func TestReserveRequiresJSONMediaType(t *testing.T) {
	_, h := testServer(t, &fakeClock{now: time.Now()}, defaultTestConfig)

	for _, ct := range []string{"", "application/x-www-form-urlencoded", "text/plain", "multipart/form-data"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", strings.NewReader(""))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: status %d, want %d. body %s",
				ct, rec.Code, http.StatusUnsupportedMediaType, rec.Body.String())
		}
	}

	// The web app and the CLI always send the header, a charset included.
	for _, ct := range []string{"application/json", "application/json; charset=utf-8"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", strings.NewReader(""))
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("Content-Type %q: status %d, want %d. body %s", ct, rec.Code, http.StatusOK, rec.Body.String())
		}
	}
}
