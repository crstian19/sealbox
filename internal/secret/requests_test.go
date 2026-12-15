package secret

import (
	"bytes"
	"crypto/ecdh"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// defaultRequestTestConfig is the request config used by most tests. The
// response cap is the default derived from the default text limit.
var defaultRequestTestConfig = RequestConfig{
	MaxTextBytes:   65536,
	MaxTTL:         30 * 24 * time.Hour,
	MaxFileBytes:   100 << 20,
	MaxUploadBytes: 128 << 20,
	MaxFiles:       10,
}

// testRequestServer builds the stack for the request endpoints: store, chi
// router, huma, request routes. It mirrors server.New's /api middleware.
func testRequestServer(t *testing.T, clk *fakeClock, cfg RequestConfig, rl ratelimit.Limiter, rlCfg RateLimitConfig) http.Handler {
	t.Helper()
	_, h, _ := testRequestServerStore(t, clk, cfg, rl, rlCfg)
	return h
}

// testRequestServerStore builds the same stack and also returns the store and
// the blob store, for tests that inspect or fill them directly.
func testRequestServerStore(t *testing.T, clk *fakeClock, cfg RequestConfig, rl ratelimit.Limiter, rlCfg RateLimitConfig) (store.RequestStore, http.Handler, blob.Store) {
	t.Helper()
	return testRequestServerStoreWithBlob(t, clk, cfg, rl, rlCfg, fsblob.New(t.TempDir()))
}

// testRequestServerStoreWithBlob builds the same stack over the given blob
// store, so a test can wrap it (a gate on Put, a recording store).
func testRequestServerStoreWithBlob(t *testing.T, clk *fakeClock, cfg RequestConfig, rl ratelimit.Limiter, rlCfg RateLimitConfig, bs blob.Store) (store.RequestStore, http.Handler, blob.Store) {
	t.Helper()
	st := store.NewRequestMemory(clk)
	r := chi.NewRouter()
	r.Route("/api", func(api chi.Router) {
		api.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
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
		RegisterRequests(apiHuma, st, cfg, rl, rlCfg)
		MountRequestFileRoutes(api, st, bs, cfg, rl, rlCfg)
	})
	return st, r, bs
}

// newXWingPK returns a fresh, valid X-Wing public key: ML-KEM-768
// encapsulation key followed by the X25519 public key (§4.1).
func newXWingPK(t *testing.T) []byte {
	t.Helper()
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		t.Fatalf("mlkem key: %v", err)
	}
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("x25519 key: %v", err)
	}
	pk := make([]byte, 0, store.XWingPublicKeySize)
	pk = append(pk, dk.EncapsulationKey().Bytes()...)
	pk = append(pk, x.PublicKey().Bytes()...)
	return pk
}

// sha256Of returns the SHA-256 of raw bytes.
func sha256Of(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

// requestReserveResponse is the flat shape of POST /api/requests.
type requestReserveResponse struct {
	ID           string `json:"id"`
	CreatorToken string `json:"creator_token"`
	Limits       struct {
		DefaultTTLSeconds int `json:"default_ttl_seconds"`
		MaxTTLSeconds     int `json:"max_ttl_seconds"`
		MaxResponseBytes  int `json:"max_response_bytes"`
		MaxTextBytes      int `json:"max_text_bytes"`
	} `json:"limits"`
}

// requestKeyResponse is the flat shape of GET /api/requests/{id}.
type requestKeyResponse struct {
	PK string `json:"pk"`
}

// requestReadResponse is the flat shape of POST /api/requests/{id}/read.
type requestReadResponse struct {
	Envelope string `json:"envelope"`
}

// openReq is one reservation completed through the API.
type openReq struct {
	id           store.ID
	creatorToken []byte
	readToken    []byte
	respondToken []byte
	pk           []byte
}

// reserveRequest reserves a request and returns its id and creator token.
func reserveRequest(t *testing.T, h http.Handler) (requestReserveResponse, []byte) {
	t.Helper()
	rec := do(h, http.MethodPost, "/api/requests", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body requestReserveResponse
	decode(t, rec, &body)
	id := decodeB64(body.ID)
	creator := decodeB64(body.CreatorToken)
	if len(id) != store.IDSize {
		t.Fatalf("id length = %d, want %d", len(id), store.IDSize)
	}
	if len(creator) != store.TokenSize {
		t.Fatalf("creator token length = %d, want %d", len(creator), store.TokenSize)
	}
	return body, creator
}

// completeRequest PUTs the public key and token hashes with the creator token.
func completeRequest(t *testing.T, h http.Handler, id store.ID, creator []byte, pk []byte, read, respond []byte, ttlSeconds int) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{
		"pk":           encode(pk),
		"read_hash":    encode(sha256Of(read)),
		"respond_hash": encode(sha256Of(respond)),
	}
	if ttlSeconds != 0 {
		body["ttl_seconds"] = ttlSeconds
	}
	raw, _ := json.Marshal(body)
	return do(h, http.MethodPut, "/api/requests/"+encode(id), bytes.NewReader(raw), map[string]string{
		"Authorization": "Sealbox " + encode(creator),
	})
}

// setupOpenRequest reserves and completes a request through the API.
func setupOpenRequest(t *testing.T, h http.Handler, ttlSeconds int) openReq {
	t.Helper()
	resp, creator := reserveRequest(t, h)
	id := decodeB64(resp.ID)
	pk := newXWingPK(t)
	read := bytes.Repeat([]byte{0x11}, store.TokenSize)
	respond := bytes.Repeat([]byte{0x22}, store.TokenSize)
	rec := completeRequest(t, h, id, creator, pk, read, respond, ttlSeconds)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete status = %d, body = %s", rec.Code, rec.Body.String())
	}
	return openReq{id: id, creatorToken: creator, readToken: read, respondToken: respond, pk: pk}
}

// TestRequestHappyPath exercises all five request routes end to end.
func TestRequestHappyPath(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})

	// Reserve returns the id, creator token and the limits the client needs.
	rec := do(h, http.MethodPost, "/api/requests", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var reserveBody requestReserveResponse
	decode(t, rec, &reserveBody)
	if len(decodeB64(reserveBody.ID)) != store.IDSize {
		t.Fatalf("id = %q", reserveBody.ID)
	}
	if len(decodeB64(reserveBody.CreatorToken)) != store.TokenSize {
		t.Fatalf("creator token = %q", reserveBody.CreatorToken)
	}
	if reserveBody.Limits.DefaultTTLSeconds != int(DefaultRequestTTL.Seconds()) {
		t.Errorf("default_ttl_seconds = %d", reserveBody.Limits.DefaultTTLSeconds)
	}
	if reserveBody.Limits.MaxTTLSeconds != int(defaultRequestTestConfig.MaxTTL.Seconds()) {
		t.Errorf("max_ttl_seconds = %d", reserveBody.Limits.MaxTTLSeconds)
	}
	if reserveBody.Limits.MaxResponseBytes != MaxResponseEnvelopeBytes(defaultRequestTestConfig.MaxTextBytes, defaultRequestTestConfig.MaxFiles) {
		t.Errorf("max_response_bytes = %d, want %d", reserveBody.Limits.MaxResponseBytes, MaxResponseEnvelopeBytes(defaultRequestTestConfig.MaxTextBytes, defaultRequestTestConfig.MaxFiles))
	}
	if reserveBody.Limits.MaxResponseBytes != 144510 {
		t.Errorf("default max_response_bytes = %d, want 144510", reserveBody.Limits.MaxResponseBytes)
	}
	if reserveBody.Limits.MaxTextBytes != defaultRequestTestConfig.MaxTextBytes {
		t.Errorf("max_text_bytes = %d", reserveBody.Limits.MaxTextBytes)
	}

	id := decodeB64(reserveBody.ID)
	creator := decodeB64(reserveBody.CreatorToken)
	pk := newXWingPK(t)
	read := bytes.Repeat([]byte{0x11}, store.TokenSize)
	respond := bytes.Repeat([]byte{0x22}, store.TokenSize)

	rec = completeRequest(t, h, id, creator, pk, read, respond, 0)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// GET key with the respond token.
	rec = do(h, http.MethodGet, "/api/requests/"+encode(id), nil, map[string]string{
		"Authorization": "Sealbox " + encode(respond),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("key status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var keyBody requestKeyResponse
	decode(t, rec, &keyBody)
	if !bytes.Equal(decodeB64(keyBody.PK), pk) {
		t.Fatal("returned pk does not match the completed key")
	}

	// PUT response: first write wins.
	envelope := []byte{0x01, 0x02, 0x00, 0xAA}
	body, _ := json.Marshal(map[string]string{"envelope": encode(envelope)})
	rec = do(h, http.MethodPut, "/api/requests/"+encode(id)+"/response", bytes.NewReader(body), map[string]string{
		"Authorization": "Sealbox " + encode(respond),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("respond status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Answered: the key is gone and a second write loses.
	rec = do(h, http.MethodGet, "/api/requests/"+encode(id), nil, map[string]string{
		"Authorization": "Sealbox " + encode(respond),
	})
	if rec.Code != http.StatusNotFound {
		t.Errorf("key after answered: status = %d, want 404", rec.Code)
	}
	rec = do(h, http.MethodPut, "/api/requests/"+encode(id)+"/response", bytes.NewReader(body), map[string]string{
		"Authorization": "Sealbox " + encode(respond),
	})
	if rec.Code != http.StatusNotFound {
		t.Errorf("second respond: status = %d, want 404", rec.Code)
	}

	// POST read returns the envelope and burns it.
	rec = do(h, http.MethodPost, "/api/requests/"+encode(id)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(read),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("read status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var readBody requestReadResponse
	decode(t, rec, &readBody)
	if !bytes.Equal(decodeB64(readBody.Envelope), envelope) {
		t.Fatalf("envelope = %x, want %x", decodeB64(readBody.Envelope), envelope)
	}

	rec = do(h, http.MethodPost, "/api/requests/"+encode(id)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(read),
	})
	if rec.Code != http.StatusNotFound {
		t.Errorf("second read: status = %d, want 404", rec.Code)
	}
}

// TestRequestBadPK asserts a malformed public key is a 400 and leaves the
// record pending (a later valid completion still works).
func TestRequestBadPK(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})

	validPK := newXWingPK(t)
	brokenMLKEM := make([]byte, store.XWingPublicKeySize)
	for i := range brokenMLKEM {
		brokenMLKEM[i] = 0xFF
	}
	copy(brokenMLKEM[mlkem.EncapsulationKeySize768:], validPK[mlkem.EncapsulationKeySize768:])

	cases := []struct {
		name string
		pk   []byte
	}{
		{"short", validPK[:store.XWingPublicKeySize-1]},
		{"long", append(bytes.Clone(validPK), 0x00)},
		{"broken ml-kem part", brokenMLKEM},
		{"empty", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, creator := reserveRequest(t, h)
			id := decodeB64(resp.ID)
			read := bytes.Repeat([]byte{0x11}, store.TokenSize)
			respond := bytes.Repeat([]byte{0x22}, store.TokenSize)

			rec := completeRequest(t, h, id, creator, tc.pk, read, respond, 0)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
			// The failed completion must not consume the reservation.
			if rec := completeRequest(t, h, id, creator, validPK, read, respond, 0); rec.Code != http.StatusNoContent {
				t.Fatalf("valid completion after bad pk: status = %d, body = %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestRequestEnvelopeValidation asserts the response envelope rules: the
// 0x01 0x02 prefix and the MaxResponseBytes cap. A rejected envelope leaves
// the request open.
func TestRequestEnvelopeValidation(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
	maxBytes := MaxResponseEnvelopeBytes(defaultRequestTestConfig.MaxTextBytes, defaultRequestTestConfig.MaxFiles)

	atLimit := make([]byte, maxBytes)
	atLimit[0], atLimit[1] = 0x01, 0x02
	tooLarge := make([]byte, maxBytes+1)
	tooLarge[0], tooLarge[1] = 0x01, 0x02

	cases := []struct {
		name     string
		envelope []byte
	}{
		{"too large", tooLarge},
		{"wrong version", append([]byte{0x02, 0x02}, atLimit[2:]...)},
		{"wrong suite", append([]byte{0x01, 0x01}, atLimit[2:]...)},
		{"too short", []byte{0x01}},
		{"empty", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := setupOpenRequest(t, h, 0)
			body, _ := json.Marshal(map[string]string{"envelope": encode(tc.envelope)})
			rec := do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(body), map[string]string{
				"Authorization": "Sealbox " + encode(req.respondToken),
			})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
			// A rejected envelope must not consume the request.
			okBody, _ := json.Marshal(map[string]string{"envelope": encode([]byte{0x01, 0x02})})
			rec = do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(okBody), map[string]string{
				"Authorization": "Sealbox " + encode(req.respondToken),
			})
			if rec.Code != http.StatusNoContent {
				t.Fatalf("valid respond after rejected envelope: status = %d, body = %s", rec.Code, rec.Body.String())
			}
		})
	}

	t.Run("at the limit is accepted", func(t *testing.T) {
		req := setupOpenRequest(t, h, 0)
		body, _ := json.Marshal(map[string]string{"envelope": encode(atLimit)})
		rec := do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(body), map[string]string{
			"Authorization": "Sealbox " + encode(req.respondToken),
		})
		if rec.Code != http.StatusNoContent {
			t.Fatalf("at-limit envelope: status = %d, body = %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("not base64url", func(t *testing.T) {
		req := setupOpenRequest(t, h, 0)
		body, _ := json.Marshal(map[string]string{"envelope": "!!not-b64!!"})
		rec := do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(body), map[string]string{
			"Authorization": "Sealbox " + encode(req.respondToken),
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})
}

// TestRequestTTL asserts the 7-day default, a client-chosen lower TTL and the
// configured maximum.
func TestRequestTTL(t *testing.T) {
	t.Run("default ttl expires after 7 days", func(t *testing.T) {
		clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
		req := setupOpenRequest(t, h, 0)

		clk.Advance(7*24*time.Hour - time.Second)
		rec := do(h, http.MethodGet, "/api/requests/"+encode(req.id), nil, map[string]string{
			"Authorization": "Sealbox " + encode(req.respondToken),
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("key just before the default TTL: status = %d", rec.Code)
		}
		clk.Advance(time.Second)
		rec = do(h, http.MethodGet, "/api/requests/"+encode(req.id), nil, map[string]string{
			"Authorization": "Sealbox " + encode(req.respondToken),
		})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("key after the default TTL: status = %d, want 404", rec.Code)
		}
	})

	t.Run("custom ttl", func(t *testing.T) {
		clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
		req := setupOpenRequest(t, h, 60)
		clk.Advance(time.Minute)
		rec := do(h, http.MethodGet, "/api/requests/"+encode(req.id), nil, map[string]string{
			"Authorization": "Sealbox " + encode(req.respondToken),
		})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("key after the custom TTL: status = %d, want 404", rec.Code)
		}
	})

	t.Run("ttl over the maximum is rejected", func(t *testing.T) {
		clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
		resp, creator := reserveRequest(t, h)
		id := decodeB64(resp.ID)
		ttl := int(defaultRequestTestConfig.MaxTTL.Seconds()) + 1
		rec := completeRequest(t, h, id, creator, newXWingPK(t),
			bytes.Repeat([]byte{0x11}, store.TokenSize),
			bytes.Repeat([]byte{0x22}, store.TokenSize), ttl)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})
}

// TestRequestUniform404 asserts every client-triggerable failure produces a
// byte-identical 404: same status, Content-Type and body.
func TestRequestUniform404(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})

	baseline := do(h, http.MethodGet, "/api/nope", nil, nil)
	wantStatus := baseline.Code
	wantCT := baseline.Header().Get("Content-Type")
	wantBody := baseline.Body.Bytes()
	if wantStatus != http.StatusNotFound || wantCT != "application/problem+json" {
		t.Fatalf("baseline 404: status=%d ct=%q", wantStatus, wantCT)
	}

	req := setupOpenRequest(t, h, 0)
	unknown := store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize))
	wrongToken := bytes.Repeat([]byte{0xBB}, store.TokenSize)

	// A request that is answered, for the answered failure kinds.
	answered := setupOpenRequest(t, h, 0)
	body, _ := json.Marshal(map[string]string{"envelope": encode([]byte{0x01, 0x02})})
	if rec := do(h, http.MethodPut, "/api/requests/"+encode(answered.id)+"/response", bytes.NewReader(body), map[string]string{
		"Authorization": "Sealbox " + encode(answered.respondToken),
	}); rec.Code != http.StatusNoContent {
		t.Fatalf("respond for 404 test: status = %d", rec.Code)
	}

	cases := []struct {
		name   string
		method string
		path   string
		auth   string
	}{
		{"unknown id: key", http.MethodGet, "/api/requests/" + encode(unknown), "Sealbox " + encode(req.respondToken)},
		{"unknown id: respond", http.MethodPut, "/api/requests/" + encode(unknown) + "/response", "Sealbox " + encode(req.respondToken)},
		{"unknown id: read", http.MethodPost, "/api/requests/" + encode(unknown) + "/read", "Sealbox " + encode(req.readToken)},
		{"missing header: key", http.MethodGet, "/api/requests/" + encode(req.id), ""},
		{"missing header: respond", http.MethodPut, "/api/requests/" + encode(req.id) + "/response", ""},
		{"missing header: read", http.MethodPost, "/api/requests/" + encode(req.id) + "/read", ""},
		{"malformed header", http.MethodGet, "/api/requests/" + encode(req.id), "Sealbox <not-b64>!"},
		{"wrong scheme", http.MethodGet, "/api/requests/" + encode(req.id), "Bearer " + encode(req.respondToken)},
		{"wrong token: key (read token)", http.MethodGet, "/api/requests/" + encode(req.id), "Sealbox " + encode(req.readToken)},
		{"wrong token: key (random)", http.MethodGet, "/api/requests/" + encode(req.id), "Sealbox " + encode(wrongToken)},
		{"wrong token: respond (read token)", http.MethodPut, "/api/requests/" + encode(req.id) + "/response", "Sealbox " + encode(req.readToken)},
		{"wrong token: read (respond token)", http.MethodPost, "/api/requests/" + encode(req.id) + "/read", "Sealbox " + encode(req.respondToken)},
		{"key after answered", http.MethodGet, "/api/requests/" + encode(answered.id), "Sealbox " + encode(answered.respondToken)},
		{"respond after answered", http.MethodPut, "/api/requests/" + encode(answered.id) + "/response", "Sealbox " + encode(answered.respondToken)},
		{"read before answered", http.MethodPost, "/api/requests/" + encode(req.id) + "/read", "Sealbox " + encode(req.readToken)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := ""
			if tc.method == http.MethodPut {
				body = `{"envelope":"AQI"}`
			}
			rec := do(h, tc.method, tc.path, strings.NewReader(body), map[string]string{"Authorization": tc.auth})
			if rec.Code != wantStatus {
				t.Errorf("status = %d, want %d (body %s)", rec.Code, wantStatus, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); ct != wantCT {
				t.Errorf("Content-Type = %q, want %q", ct, wantCT)
			}
			if !bytes.Equal(rec.Body.Bytes(), wantBody) {
				t.Errorf("body = %q, want byte-identical %q", rec.Body.String(), string(wantBody))
			}
		})
	}

	// Expired request: the same 404.
	clk.Advance(8 * 24 * time.Hour)
	rec := do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(req.readToken),
	})
	if rec.Code != wantStatus || !bytes.Equal(rec.Body.Bytes(), wantBody) {
		t.Errorf("read expired: status = %d body = %q, want %d %q", rec.Code, rec.Body.String(), wantStatus, string(wantBody))
	}
}

// TestRequestCacheControl asserts every request route sets no-store, on
// success, 404 and 400 alike.
func TestRequestCacheControl(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
	req := setupOpenRequest(t, h, 0)

	reqs := []struct {
		method string
		path   string
		body   string
		auth   string
	}{
		{http.MethodPost, "/api/requests", "", ""},
		{http.MethodPut, "/api/requests/" + encode(req.id), `{"pk":"AA"}`, "Sealbox " + encode(req.creatorToken)},
		{http.MethodGet, "/api/requests/" + encode(req.id), "", "Sealbox " + encode(req.respondToken)},
		{http.MethodPut, "/api/requests/" + encode(req.id) + "/response", `{"envelope":"AQI"}`, "Sealbox " + encode(req.respondToken)},
		{http.MethodPost, "/api/requests/" + encode(req.id) + "/read", "", "Sealbox " + encode(req.readToken)},
		{http.MethodGet, "/api/requests/nope", "", ""},
	}
	for _, tc := range reqs {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := do(h, tc.method, tc.path, strings.NewReader(tc.body), map[string]string{"Authorization": tc.auth})
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
		})
	}
}

// TestRequestRateLimits asserts creation is limited per IP and that failed
// attempts are limited per id, uniformly whether or not the id exists.
func TestRequestRateLimits(t *testing.T) {
	t.Run("creation per IP", func(t *testing.T) {
		clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		rl := ratelimit.NewMemLimiter(clk, 0)
		h := testRequestServer(t, clk, defaultRequestTestConfig, rl, RateLimitConfig{CreatePerIP: 1})

		if rec := do(h, http.MethodPost, "/api/requests", nil, nil); rec.Code != http.StatusOK {
			t.Fatalf("first reserve: status = %d", rec.Code)
		}
		rec := do(h, http.MethodPost, "/api/requests", nil, nil)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("second reserve: status = %d, want 429", rec.Code)
		}
		if rec.Header().Get("Retry-After") == "" {
			t.Error("429 without Retry-After")
		}
	})

	t.Run("failed attempts per id", func(t *testing.T) {
		clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		rl := ratelimit.NewMemLimiter(clk, 0)
		h := testRequestServer(t, clk, defaultRequestTestConfig, rl, RateLimitConfig{FailedReadsPerMinute: 2})
		req := setupOpenRequest(t, h, 0)
		wrong := bytes.Repeat([]byte{0xCC}, store.TokenSize)
		wrongAuth := map[string]string{"Authorization": "Sealbox " + encode(wrong)}

		// The third wrong attempt from one IP is limited.
		for i := range 2 {
			rec := doFrom(h, "198.51.100.30", http.MethodGet, "/api/requests/"+encode(req.id), "", wrongAuth)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("wrong attempt %d: status = %d, want 404", i, rec.Code)
			}
		}
		limited := doFrom(h, "198.51.100.30", http.MethodGet, "/api/requests/"+encode(req.id), "", wrongAuth)
		if limited.Code != http.StatusTooManyRequests {
			t.Fatalf("third wrong attempt: status = %d, want 429", limited.Code)
		}
		// The requester (a different IP) still reads the public key: the
		// failed counter is per (id, IP), so one client's guesses do not lock
		// the requester out (§5, §9).
		if rec := doFrom(h, "198.51.100.31", http.MethodGet, "/api/requests/"+encode(req.id), "", map[string]string{
			"Authorization": "Sealbox " + encode(req.respondToken),
		}); rec.Code != http.StatusOK {
			t.Fatalf("right token from another IP during the failed-attempt window: status = %d, want 200", rec.Code)
		}

		// An unknown id gets the same 429 after the same number of attempts,
		// so the limit reveals nothing about existence.
		unknown := encode(bytes.Repeat([]byte{0xAB}, store.IDSize))
		for i := range 2 {
			rec := doFrom(h, "198.51.100.30", http.MethodGet, "/api/requests/"+unknown, "", wrongAuth)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("unknown id attempt %d: status = %d, want 404", i, rec.Code)
			}
		}
		rec := doFrom(h, "198.51.100.30", http.MethodGet, "/api/requests/"+unknown, "", wrongAuth)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("unknown id third attempt: status = %d, want 429", rec.Code)
		}
		if rec.Body.String() != limited.Body.String() {
			t.Errorf("429 body differs from the known-id one: %q vs %q", rec.Body.String(), limited.Body.String())
		}
	})
}

// TestRequestSenderCannotLockOutRequester asserts that failed attempts with
// the public link (repeated or wrong responses) do not rate-limit the
// requester's read: the two sides count failures separately.
func TestRequestSenderCannotLockOutRequester(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rl := ratelimit.NewMemLimiter(clk, 0)
	h := testRequestServer(t, clk, defaultRequestTestConfig, rl, RateLimitConfig{FailedReadsPerMinute: 2})
	req := setupOpenRequest(t, h, 0)
	auth := map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)}
	body, _ := json.Marshal(map[string]string{"envelope": encode([]byte{0x01, 0x02, 0x00, 0xAA})})

	rec := do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(body), auth)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("respond: status = %d", rec.Code)
	}
	// A public link holder keeps writing until the sender side is limited.
	for range 3 {
		do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(body), auth)
	}
	if rec := do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(body), auth); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("sender side: status = %d, want 429", rec.Code)
	}

	rec = do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/read", nil, map[string]string{
		"Authorization": "Sealbox " + encode(req.readToken),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("requester read after sender failures: status = %d, want 200", rec.Code)
	}
}

// TestRequestMaxResponseEnvelopeBytes pins the derived default, so a change
// to the text limit or the envelope layout cannot silently move it.
func TestRequestMaxResponseEnvelopeBytes(t *testing.T) {
	if got := MaxResponseEnvelopeBytes(65536, 10); got != 144510 {
		t.Fatalf("MaxResponseEnvelopeBytes(65536, 10) = %d, want 144510", got)
	}
	// A 64-byte payload is under the 256-byte padding floor: 1150 + 256.
	if got := MaxResponseEnvelopeBytes(0, 0); got != 1406 {
		t.Fatalf("MaxResponseEnvelopeBytes(0, 0) = %d, want 1406", got)
	}
}

// TestValidRequestPK checks the X-Wing layout check in isolation.
func TestValidRequestPK(t *testing.T) {
	valid := newXWingPK(t)
	if !validRequestPK(valid) {
		t.Fatal("valid X-Wing public key rejected")
	}
	if validRequestPK(valid[:len(valid)-1]) {
		t.Fatal("short public key accepted")
	}
	if validRequestPK(append(bytes.Clone(valid), 0x00)) {
		t.Fatal("long public key accepted")
	}
	broken := bytes.Repeat([]byte{0xFF}, store.XWingPublicKeySize)
	if validRequestPK(broken) {
		t.Fatal("broken ML-KEM part accepted")
	}
}

// TestReserveRequestRequiresJSONMediaType pins the same guard on the request
// flow: an empty form POST to /api/requests would otherwise reserve a pending
// request for a visitor who never asked for one.
func TestReserveRequestRequiresJSONMediaType(t *testing.T) {
	h := testRequestServer(t, &fakeClock{now: time.Now()}, defaultRequestTestConfig, nil, RateLimitConfig{})

	for _, ct := range []string{"", "application/x-www-form-urlencoded", "text/plain"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/requests", strings.NewReader(""))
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

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/requests", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want %d. body %s", rec.Code, http.StatusOK, rec.Body.String())
	}
}
