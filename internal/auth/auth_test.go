package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"
)

// ── MemStore CRUD ────────────────────────────────────────────────────

func TestMemStoreCRUD(t *testing.T) {
	now := time.Now()
	nowF := func() time.Time { return now }
	store := NewMemStore(12*time.Hour, 0, nowF)

	sess := Session{Subject: "user1", Email: "user1@example.com", Created: now, LastSeen: now}
	id, err := store.Create(sess)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(id) != 32 {
		t.Fatalf("id length = %d, want 32", len(id))
	}

	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Subject != "user1" || got.Email != "user1@example.com" {
		t.Errorf("got %+v, want Subject=user1", got)
	}
}

func TestMemStoreNotFound(t *testing.T) {
	store := NewMemStore(12*time.Hour, 0, time.Now)
	_, err := store.Get(make([]byte, 32))
	if !errors.Is(err, ErrNoSession) {
		t.Fatalf("want ErrNoSession, got %v", err)
	}
}

func TestMemStoreAbsoluteTTL(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	nowF := func() time.Time { return now }
	store := NewMemStore(1*time.Hour, 0, nowF)

	id, err := store.Create(Session{Subject: "u", Email: "u@e.com", Created: now, LastSeen: now})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Within TTL.
	now = now.Add(30 * time.Minute)
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("within TTL: %v", err)
	}
	if got.Subject == "" {
		t.Fatal("expected session")
	}

	// Past TTL.
	now = now.Add(2 * time.Hour)
	_, err = store.Get(id)
	if !errors.Is(err, ErrNoSession) {
		t.Fatalf("past TTL: want ErrNoSession, got %v", err)
	}
}

func TestMemStoreIdleTimeout(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	nowF := func() time.Time { return now }
	store := NewMemStore(12*time.Hour, 2*time.Hour, nowF)

	id, err := store.Create(Session{Subject: "u", Email: "u@e.com", Created: now, LastSeen: now})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Within idle window.
	now = now.Add(30 * time.Minute)
	_, err = store.Get(id)
	if err != nil {
		t.Fatalf("within idle: %v", err)
	}

	// Past idle.
	now = now.Add(3 * time.Hour)
	_, err = store.Get(id)
	if !errors.Is(err, ErrNoSession) {
		t.Fatalf("past idle: want ErrNoSession, got %v", err)
	}
}

func TestMemStoreTouch(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	nowF := func() time.Time { return now }
	store := NewMemStore(12*time.Hour, 2*time.Hour, nowF)

	id, _ := store.Create(Session{Subject: "u", Created: now, LastSeen: now})

	// Touch and retrieve within idle.
	now = now.Add(30 * time.Minute)
	if err := store.Touch(id); err != nil {
		t.Fatalf("Touch: %v", err)
	}
	now = now.Add(30 * time.Minute)
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("after touch: %v", err)
	}
	if got.Subject != "u" {
		t.Errorf("got %+v", got)
	}
}

func TestMemStoreDelete(t *testing.T) {
	store := NewMemStore(12*time.Hour, 0, time.Now)
	id, _ := store.Create(Session{Subject: "u"})
	if err := store.Delete(id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	_, err := store.Get(id)
	if !errors.Is(err, ErrNoSession) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestMemStoreConcurrent(t *testing.T) {
	store := NewMemStore(12*time.Hour, 0, time.Now)
	done := make(chan struct{})
	for range 10 {
		go func() {
			defer func() { done <- struct{}{} }()
			id, err := store.Create(Session{Subject: "u"})
			if err != nil {
				t.Errorf("concurrent Create: %v", err)
				return
			}
			_, _ = store.Get(id)
			_ = store.Delete(id)
		}()
	}
	for range 10 {
		<-done
	}
}

// ── Cookie helpers ───────────────────────────────────────────────────

func TestSignAndVerifyCookie(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	val := []byte("hello")
	sig := signCookie(key, val)
	if len(sig) != sha256.Size {
		t.Fatalf("sig len = %d, want %d", len(sig), sha256.Size)
	}
	if !verifyCookie(key, val, sig) {
		t.Fatal("valid cookie should verify")
	}
	// Tampered value.
	if verifyCookie(key, []byte("world"), sig) {
		t.Fatal("tampered cookie should not verify")
	}
	// Wrong key.
	wrongKey := make([]byte, 32)
	rand.Read(wrongKey)
	if verifyCookie(wrongKey, val, sig) {
		t.Fatal("wrong key should not verify")
	}
}

func TestSessionCookieRoundTrip(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	id := make([]byte, 32)
	rand.Read(id)

	w := httptest.NewRecorder()
	setSessionCookie(w, key, id, false)

	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies", len(cookies))
	}
	c := cookies[0]
	if c.Name != cookieName {
		t.Fatalf("cookie name = %q", c.Name)
	}
	if !c.HttpOnly {
		t.Fatal("cookie should be HttpOnly")
	}
	if !c.Secure {
		t.Fatal("cookie should be Secure when dev=false")
	}
}

// ── Flow helpers ─────────────────────────────────────────────────────

func TestFlowRoundTrip(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	fs, err := newFlowState("oidc", "/dashboard")
	if err != nil {
		t.Fatalf("newFlowState: %v", err)
	}

	val, err := encodeFlow(key, fs)
	if err != nil {
		t.Fatalf("encodeFlow: %v", err)
	}

	dec, err := decodeFlow(key, val)
	if err != nil {
		t.Fatalf("decodeFlow: %v", err)
	}
	if diff := cmp.Diff(fs, dec, cmpopts.IgnoreFields(flowState{}, "Created")); diff != "" {
		t.Errorf("diff: %s", diff)
	}
}

func TestFlowBadSignature(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	badKey := make([]byte, 32)
	rand.Read(badKey)

	fs, _ := newFlowState("oidc", "/")
	val, _ := encodeFlow(key, fs)

	_, err := decodeFlow(badKey, val)
	if err == nil {
		t.Fatal("bad key should not verify")
	}
}

func TestFlowEmptyValue(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	_, err := decodeFlow(key, "")
	if err == nil {
		t.Fatal("empty should fail")
	}
}

func TestFlowMissingDot(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	_, err := decodeFlow(key, "payload")
	if err == nil {
		t.Fatal("no dot should fail")
	}
}

// ── safeReturnTo ─────────────────────────────────────────────────────

func TestSafeReturnTo(t *testing.T) {
	tests := []struct {
		name, input, want string
	}{
		{"empty is /", "", "/"},
		{"simple path", "/dashboard", "/dashboard"},
		{"nested path", "/secret/123/edit", "/secret/123/edit"},
		{"double slash rejected", "//evil.com", "/"},
		{"backslash after slash rejected", "/\\", "/"},
		{"scheme rejected", "http://evil.com", "/"},
		{"encoded slashes rejected", "/%2F%2F", "/"},
		{"percent-encoded control", "/%00", "/"},
		{"control chars rejected", "/page\n", "/"},
		{"query params allowed", "/search?q=test", "/search?q=test"},
		{"fragment allowed", "/page#section", "/page#section"},
		{"URL encoded forward slash rejected", "/%2Fdashboard", "/"},
		{"double-encoded rejected", "/%252F", "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := safeReturnTo(tt.input)
			if got != tt.want {
				t.Errorf("safeReturnTo(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// ── property test for safeReturnTo (rapid) ───────────────────────────

func TestPropertySafeReturnTo(t *testing.T) {
	// Biased generator: heavy weight on the sequences that historically
	// broke path guards ("//", "/\\", "%2F", "..", control chars, schemes).
	// Build strings from a mix of random runes and dangerous literals.
	dangerLiterals := []string{
		"/", "//", "/\\", "\\", ".", "..", "/.", "/./", "%", "%2F", "%2f",
		"\t", "\n", "\x00", ":", "http://evil.com", "https://evil.com",
		"javascript:alert(1)", "/a", "/a/b", "//evil.com/x",
	}

	rapid.Check(t, func(rt *rapid.T) {
		// Draw a random string, then optionally splice in dangerous literals.
		base := rapid.String().Draw(rt, "raw")
		raw := base
		// With 50% probability, inject a dangerous literal.
		if rapid.Bool().Draw(rt, "inject") {
			lit := dangerLiterals[rapid.IntRange(0, len(dangerLiterals)-1).Draw(rt, "litIdx")]
			pos := rapid.IntRange(0, len(raw)).Draw(rt, "pos")
			raw = raw[:pos] + lit + raw[pos:]
		}

		safe := safeReturnTo(raw)

		// Result must always start with "/".
		if !strings.HasPrefix(safe, "/") {
			rt.Fatalf("safeReturnTo(%q) does not start with /: got %q", raw, safe)
		}
		// Re-running on a safe value is idempotent.
		safe2 := safeReturnTo(safe)
		if safe2 != safe {
			t.Fatalf("not idempotent: %q -> %q -> %q", raw, safe, safe2)
		}
		// If the value starts with "//" it must be rejected.
		if strings.HasPrefix(raw, "//") && safe != "/" {
			rt.Fatalf("// prefix not rejected: %q -> %q", raw, safe)
		}
		// The returned value must never contain a backslash.
		if strings.Contains(safe, `\`) {
			rt.Fatalf("safeReturnTo(%q) returned %q which contains backslash", raw, safe)
		}
		// The Location header http.Redirect emits must be a same-origin
		// path: never "//host" or "/\host" (protocol-relative URLs).
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(rt.Context(), http.MethodGet, "/login", nil)
		http.Redirect(rec, req, safe, http.StatusFound)
		loc := rec.Header().Get("Location")
		if strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, "/\\") {
			rt.Fatalf("http.Redirect emits open-redirect Location %q for input %q", loc, raw)
		}
	})
}

// ── Me handler ───────────────────────────────────────────────────────

func TestMeHandler(t *testing.T) {
	now := time.Now()
	store := NewMemStore(12*time.Hour, 0, func() time.Time { return now })
	key := make([]byte, 32)
	rand.Read(key)

	auth := &Auth{
		Mode:         "oidc",
		SessionStore: store,
		SessionKey:   key,
	}
	h := NewHandlers(auth, nil)

	ts := httptest.NewServer(http.HandlerFunc(h.Me))
	defer ts.Close()

	// No session → authenticated=false.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/me", nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	rec, err := ts.Client().Do(req) //nolint:bodyclose
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if rec.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.StatusCode)
	}
	var out MeOutput
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Authenticated {
		t.Fatal("expected authenticated=false")
	}

	// With valid session.
	id, err := store.Create(Session{Subject: "u", Email: "u@e.com", Created: now, LastSeen: now})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	w := httptest.NewRecorder()
	setSessionCookie(w, auth.sessionKey(), id, true)

	req2 := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/me", nil)
	for _, c := range w.Result().Cookies() {
		req2.AddCookie(c)
	}
	rec2 := httptest.NewRecorder()
	h.Me(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("me with session: status = %d", rec2.Code)
	}
	out = MeOutput{}
	if err := json.NewDecoder(rec2.Body).Decode(&out); err != nil {
		t.Fatalf("decode2: %v", err)
	}
	if !out.Authenticated {
		t.Fatal("expected authenticated=true")
	}
	if out.Email != "u@e.com" {
		t.Fatalf("email = %q, want u@e.com", out.Email)
	}
}

// ── Logout handler ───────────────────────────────────────────────────

func TestLogoutHandler(t *testing.T) {
	now := time.Now()
	store := NewMemStore(12*time.Hour, 0, func() time.Time { return now })
	key := make([]byte, 32)
	rand.Read(key)

	auth := &Auth{
		Mode:         "oidc",
		SessionStore: store,
		SessionKey:   key,
		PublicURL:    "https://sealbox.example.com",
	}
	h := NewHandlers(auth, nil)

	id, _ := store.Create(Session{Subject: "u", Email: "u@e.com", Created: now, LastSeen: now})

	w := httptest.NewRecorder()
	setSessionCookie(w, auth.sessionKey(), id, true)

	req := httptest.NewRequestWithContext(t.Context(), "POST", "/auth/logout", nil)
	req.Header.Set("Origin", "https://sealbox.example.com")
	for _, c := range w.Result().Cookies() {
		req.AddCookie(c)
	}

	h.Logout(w, req)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("logout: status = %d, want 303", w.Code)
	}
}

func TestLogoutWithoutOrigin(t *testing.T) {
	store := NewMemStore(12*time.Hour, 0, time.Now)
	key := make([]byte, 32)
	rand.Read(key)

	auth := &Auth{
		Mode:         "oidc",
		SessionStore: store,
		SessionKey:   key,
		PublicURL:    "https://sealbox.example.com",
	}
	h := NewHandlers(auth, nil)

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/auth/logout", nil)
	// No Origin, no Sec-Fetch-Site.
	h.Logout(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("logout without origin: status = %d, want 403", w.Code)
	}
}

func TestSessionStoreConformanceMem(t *testing.T) {
	SessionStoreConformance(t, func(ttl, idle time.Duration, now func() time.Time) SessionStore {
		return NewMemStore(ttl, idle, now)
	})
}

func TestSessionCookieTampered(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	id := make([]byte, 32)
	rand.Read(id)

	// Forge a session cookie with a wrong signature.
	b64id := base64.RawURLEncoding.EncodeToString(id)
	fakeSig := base64.RawURLEncoding.EncodeToString(make([]byte, sha256.Size))
	_ = b64id + "." + fakeSig

	_, err := readSessionID(&http.Request{Header: make(http.Header)}, key)
	if err == nil {
		t.Fatal("forged session cookie should not verify")
	}

	// Verify the legitimate cookie works.
	w := httptest.NewRecorder()
	setSessionCookie(w, key, id, true)
	cookies := w.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no cookie set")
	}
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	req.AddCookie(cookies[0])
	gotID, err := readSessionID(req, key)
	if err != nil {
		t.Fatalf("legitimate cookie: %v", err)
	}
	if !bytes.Equal(gotID, id) {
		t.Fatal("cookie id mismatch")
	}
}

func TestExpiredSession(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store := NewMemStore(1*time.Hour, 0, func() time.Time { return now })

	id, err := store.Create(Session{Subject: "u", Created: now, LastSeen: now})
	if err != nil {
		t.Fatal(err)
	}

	now = now.Add(2 * time.Hour)
	if _, err := store.Get(id); !errors.Is(err, ErrNoSession) {
		t.Fatalf("expired session: expected ErrNoSession, got %v", err)
	}
}

// TestMiddlewareAllowsRead verifies that the read flow (meta, read, envelope, status, burn) bypasses the creation gate.
func TestMiddlewareAllowsRead(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	store := NewMemStore(12*time.Hour, 0, time.Now)
	a := &Auth{Mode: "oidc", SessionStore: store, SessionKey: key}
	h := NewHandlers(a, nil)

	tests := []struct {
		name, method, path string
		wantCode           int
	}{
		// Creation routes → must 401 without session
		{"POST create", http.MethodPost, "/api/secrets", http.StatusUnauthorized},
		{"PUT complete", http.MethodPut, "/api/secrets/abc123", http.StatusUnauthorized},

		// Read flow → must pass through (no 401)
		{"GET meta", http.MethodGet, "/api/secrets/abc123/meta", http.StatusOK},
		{"POST read", http.MethodPost, "/api/secrets/abc123/read", http.StatusOK},
		{"GET envelope", http.MethodGet, "/api/secrets/abc123/envelope", http.StatusOK},
		{"GET status", http.MethodGet, "/api/secrets/abc123/status", http.StatusOK},
		{"DELETE burn", http.MethodDelete, "/api/secrets/abc123", http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil)
			rec := httptest.NewRecorder()
			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
			})
			h.Middleware(handler).ServeHTTP(rec, req)

			got := rec.Code
			if got != tt.wantCode {
				t.Errorf("Middleware(%s %s) status = %d, want %d", tt.method, tt.path, got, tt.wantCode)
			}
		})
	}
}

// TestSafeReturnToBackslashEscapes verifies that returnTo rejects paths with backslash sequences.
func TestSafeReturnToBackslashEscapes(t *testing.T) {
	tests := []struct {
		name, input, want string
	}{
		{"backslash after slash", "/./\\evil.com", "/"},
		{"double backslash", "/\\\\\\\\evil.com", "/"},
		{"tab after dot", "/./\t\\evil", "/"},
		{"newline control char", "/./\\evil\n", "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := safeReturnTo(tt.input)
			if got != tt.want {
				t.Errorf("safeReturnTo(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// TestIsAllowedDomainRejectsBadEmail verifies strict email validation for domain checks.
func TestIsAllowedDomainRejectsBadEmail(t *testing.T) {
	a := &Auth{AllowedDomains: "example.com,test.org"}

	tests := []struct {
		name, email string
		want        bool
	}{
		{"valid", "user@example.com", true},
		{"no domain", "user", false},
		{"double at", "user@@example.com", false},
		{"empty domain", "user@", false},
		{"space in email", "user @example.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := a.isAllowedDomain(tt.email)
			if got != tt.want {
				t.Errorf("isAllowedDomain(%q) = %v, want %v", tt.email, got, tt.want)
			}
		})
	}
}

// TestSessionRejectsFlowCookie verifies that a valid flow cookie value cannot be used as a session cookie.
func TestSessionRejectsFlowCookie(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)

	// Create a valid flow cookie.
	fs, err := newFlowState("oidc", "/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	flowKey := deriveKey(key, flowPurpose)
	flowCookie, err := encodeFlow(flowKey, fs)
	if err != nil {
		t.Fatal(err)
	}

	// Try to use the flow cookie value as a session cookie.
	sessionKey := deriveKey(key, sessionPurpose)
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: flowCookie, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}) //nolint:gosec // test cookie

	_, err = readSessionID(req, sessionKey)
	if err == nil {
		t.Fatal("flow cookie should not be accepted as session cookie")
	}

	// Verify the flow cookie itself is valid with the flow key.
	req2 := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	req2.AddCookie(&http.Cookie{Name: flowCookieName, Value: flowCookie, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}) //nolint:gosec // test cookie
	_, err = readFlowCookie(req2, flowKey)
	if err != nil {
		t.Fatalf("flow cookie should be valid with flow key: %v", err)
	}
}
