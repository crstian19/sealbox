//go:build integration

package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// fakeOIDC builds a minimal OIDC provider with real JWT signing. The nonce
// of each authorize request is what ends up in the ID token; the parameter
// exists so callers can document their intent and stays unused.
func fakeOIDC(t *testing.T, email string, emailVerified bool, _ string) *httptest.Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	codeStore := make(map[string]struct{ redirect, nonce string })

	mux := http.NewServeMux()

	// The handler builds the discovery document from the request's own host,
	// so it always matches whatever URL the server is actually listening on.
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                  base,
			"authorization_endpoint":  base + "/authorize",
			"token_endpoint":          base + "/token",
			"jwks_uri":                base + "/jwks.json",
			"subject_types_supported": []string{"public"},
			"id_token_signing_alg":    []string{"RS256"},
			"scopes_supported":        []string{"openid", "email", "profile"},
		})
	})

	mux.HandleFunc("/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		pub := key.PublicKey
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{
			{"kty": "RSA", "alg": "RS256", "kid": "test-key", "n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(bigIntToBytes(pub.E))},
		}})
	})

	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		code := r.FormValue("code")
		clientID := r.FormValue("client_id")
		if clientID == "" {
			// oauth2 auto-detect sends credentials as Basic auth first.
			if user, _, ok := r.BasicAuth(); ok {
				clientID = user
			}
		}
		if clientID == "" {
			http.Error(w, "missing client_id", http.StatusBadRequest)
			return
		}

		entry, ok := codeStore[code]
		if !ok {
			http.Error(w, "invalid code", http.StatusUnauthorized)
			return
		}
		if r.FormValue("redirect_uri") != entry.redirect {
			http.Error(w, "redirect_uri mismatch", http.StatusUnauthorized)
			return
		}
		if r.FormValue("code_verifier") == "" {
			http.Error(w, "missing code_verifier", http.StatusUnauthorized)
			return
		}

		now := time.Now()
		claims := map[string]any{
			"iss":            "http://" + r.Host,
			"sub":            "test-sub",
			"aud":            "test-client",
			"exp":            now.Add(time.Hour).Unix(),
			"iat":            now.Unix(),
			"email":          email,
			"email_verified": emailVerified,
			"nonce":          entry.nonce,
		}

		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "test-key"))
		if err != nil {
			http.Error(w, "signer: "+err.Error(), http.StatusInternalServerError)
			return
		}
		jws, err := jwt.Signed(signer).Claims(claims).Serialize()
		if err != nil {
			http.Error(w, "sign: "+err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "fake-access-token",
			"id_token":     jws,
			"token_type":   "Bearer",
		})
	})

	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		state := r.URL.Query().Get("state")
		redirect := r.URL.Query().Get("redirect_uri")
		nonce := r.URL.Query().Get("nonce")
		if state == "" || redirect == "" {
			http.Error(w, "missing state or redirect_uri", http.StatusBadRequest)
			return
		}
		u, err := url.Parse(redirect)
		if err != nil {
			http.Error(w, "bad redirect_uri", http.StatusBadRequest)
			return
		}
		code := "code-" + state
		codeStore[code] = struct{ redirect, nonce string }{redirect: redirect, nonce: nonce}
		// The target is rebuilt from the parsed redirect_uri into a fresh
		// url.URL so the query taint stops here; the fake only ever echoes
		// back the redirect_uri the sealbox itself sent in the authorize
		// request (a local fake, never production code).
		out := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawQuery: "code=" + code + "&state=" + state}
		http.Redirect(w, r, out.String(), http.StatusFound)
	})

	s := httptest.NewServer(mux)
	t.Cleanup(func() { s.Close() })
	return s
}

// fakeGitHubServer mocks the GitHub API.
type fakeGitHubServer struct {
	server        *httptest.Server
	login         string
	email         string
	emailVerified bool
	orgMembers    map[string]bool
	// userStatus is the status code of GET /user (200 when zero).
	userStatus int
}

func fakeGitHub(t *testing.T, login, email string, emailVerified bool, orgMembers map[string]bool) *httptest.Server {
	t.Helper()
	return fakeGitHubStatus(t, login, email, emailVerified, orgMembers, http.StatusOK)
}

// fakeGitHubStatus is fakeGitHub with a chosen status code for GET /user, to
// exercise the REST trust boundary (expired token, rate limit, outage).
func fakeGitHubStatus(t *testing.T, login, email string, emailVerified bool, orgMembers map[string]bool, userStatus int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	s := &fakeGitHubServer{login: login, email: email, emailVerified: emailVerified, orgMembers: orgMembers, userStatus: userStatus}

	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if s.userStatus != 0 && s.userStatus != http.StatusOK {
			// Shaped like a user object on purpose: only the status code can
			// reject this answer.
			w.WriteHeader(s.userStatus)
			_ = json.NewEncoder(w).Encode(map[string]any{"login": login, "id": float64(1001)})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"login": login, "id": float64(1001)})
	})

	mux.HandleFunc("/user/emails", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"email": email, "primary": emailVerified, "verified": emailVerified},
		})
	})

	mux.HandleFunc("/user/memberships/orgs/", func(w http.ResponseWriter, r *http.Request) {
		// Path: /user/memberships/orgs/{org}; the caller is identified by its
		// Bearer token, not the path.
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) < 5 || parts[1] != "user" || parts[2] != "memberships" {
			http.NotFound(w, r)
			return
		}
		org := parts[4]
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if s.orgMembers[org] {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "active"})
		} else {
			http.NotFound(w, r)
		}
	})

	// Authorize: mint a code bound to the redirect_uri and send the browser
	// back to the sealbox callback with code + state.
	codeStore := make(map[string]string)
	mux.HandleFunc("/login/oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		state := r.URL.Query().Get("state")
		redirect := r.URL.Query().Get("redirect_uri")
		if state == "" || redirect == "" {
			http.Error(w, "missing state or redirect_uri", http.StatusBadRequest)
			return
		}
		u, err := url.Parse(redirect)
		if err != nil {
			http.Error(w, "bad redirect_uri", http.StatusBadRequest)
			return
		}
		code := "gh-code-" + state
		codeStore[code] = redirect
		// Rebuilt into a fresh url.URL from the parsed redirect_uri, for the
		// same reason as the OIDC authorize handler above.
		out := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawQuery: "code=" + code + "&state=" + state}
		http.Redirect(w, r, out.String(), http.StatusFound)
	})

	// Token exchange: the sealbox posts the OAuth2 form, client secret
	// included, as GitHub's token endpoint expects.
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if r.PostForm.Get("client_id") != "gh-id" || r.PostForm.Get("client_secret") != "gh-secret" {
			http.Error(w, "invalid client", http.StatusUnauthorized)
			return
		}
		code := r.PostForm.Get("code")
		if codeStore[code] != r.PostForm.Get("redirect_uri") {
			http.Error(w, "invalid code", http.StatusUnauthorized)
			return
		}
		if r.PostForm.Get("code_verifier") == "" {
			http.Error(w, "missing code_verifier", http.StatusUnauthorized)
			return
		}
		delete(codeStore, code)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "gh-token-1", "token_type": "Bearer"})
	})

	ts := httptest.NewServer(mux)
	t.Cleanup(func() { ts.Close() })
	s.server = ts
	return ts
}

// ── OIDC integration tests ───────────────────────────────────────────

func TestOIDCHappyPath(t *testing.T) {
	fake := fakeOIDC(t, "user@example.com", true, "nonce")
	key := randomTestKey(t)
	store := NewMemStore(12*time.Hour, 0, time.Now)

	auth := &Auth{
		Mode:         "oidc",
		Dev:          true,
		OidcIssuer:   fake.URL,
		OidcClient:   "test-client",
		OidcSecret:   "secret",
		OidcScopes:   "openid email profile",
		PublicURL:    "https://sealbox.example.com",
		SessionKey:   key,
		SessionStore: store,
	}
	h := NewHandlers(auth, nil, nil)

	// Login → flow cookie + redirect to fake provider.
	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequestWithContext(t.Context(), "GET", "/auth/login?return_to=/dashboard", nil)
	h.Login(loginRec, loginReq)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("login status = %d", loginRec.Code)
	}

	// Extract redirect URL and follow it.
	location := loginRec.Header().Get("Location")
	redirectURL, _ := url.Parse(location)

	// Authorization: fake provider generates code and redirects to callback.
	// Use a custom client that does NOT follow redirects, so we can read the
	// Location header (which contains code + state) instead of hitting the
	// sealbox.example.com URL that doesn't exist in tests.
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	authReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, redirectURL.String(), nil)
	resp, err := noRedirect.Do(authReq)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	// Parse the callback redirect from auth provider (code + state).
	callback := resp.Header.Get("Location")
	query, _ := url.ParseQuery(strings.Split(callback, "?")[1])
	code := query.Get("code")
	state := query.Get("state")

	// Callback: code → token → ID token → session.
	callbackRec := httptest.NewRecorder()
	callbackReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("/auth/callback?code=%s&state=%s", code, state), nil)
	for _, c := range loginRec.Result().Cookies() {
		callbackReq.AddCookie(c)
	}
	h.Callback(callbackRec, callbackReq)

	if callbackRec.Code != http.StatusFound && callbackRec.Code != http.StatusSeeOther {
		t.Fatalf("callback: status=%d body=%s", callbackRec.Code, callbackRec.Body.String())
	}

	// Verify session cookie was set.
	for _, c := range callbackRec.Result().Cookies() {
		if c.Name == cookieNameFor(cookieName, auth.Dev) {
			return
		}
	}
	t.Fatal("no session cookie set")
}

func TestOIDCBadState(t *testing.T) {
	fake := fakeOIDC(t, "user@example.com", true, "nonce")
	key := randomTestKey(t)
	store := NewMemStore(12*time.Hour, 0, time.Now)

	auth := &Auth{
		Mode:         "oidc",
		Dev:          true,
		OidcIssuer:   fake.URL,
		OidcClient:   "test-client",
		OidcSecret:   "secret",
		OidcScopes:   "openid email profile",
		PublicURL:    "https://sealbox.example.com",
		SessionKey:   key,
		SessionStore: store,
	}
	h := NewHandlers(auth, nil, nil)

	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequestWithContext(t.Context(), "GET", "/auth/login?return_to=/dashboard", nil)
	h.Login(loginRec, loginReq)
	flowCookies := loginRec.Result().Cookies()
	if len(flowCookies) == 0 {
		t.Fatal("no flow cookie")
	}

	// Callback with wrong state.
	callbackRec := httptest.NewRecorder()
	callbackReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/callback?code=whatever&state=WRONG-STATE", nil)
	for _, c := range flowCookies {
		callbackReq.AddCookie(c)
	}
	h.Callback(callbackRec, callbackReq)

	if callbackRec.Code != http.StatusForbidden {
		t.Fatalf("bad state: expected 403, got %d", callbackRec.Code)
	}
}

func TestOIDCEmailNotVerified(t *testing.T) {
	fake := fakeOIDC(t, "user@example.com", false, "nonce")
	key := randomTestKey(t)
	store := NewMemStore(12*time.Hour, 0, time.Now)

	auth := &Auth{
		Mode:         "oidc",
		Dev:          true,
		OidcIssuer:   fake.URL,
		OidcClient:   "test-client",
		OidcSecret:   "secret",
		OidcScopes:   "openid email profile",
		PublicURL:    "https://sealbox.example.com",
		SessionKey:   key,
		SessionStore: store,
	}
	h := NewHandlers(auth, nil, nil)

	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequestWithContext(t.Context(), "GET", "/auth/login?return_to=/dashboard", nil)
	h.Login(loginRec, loginReq)
	flowCookies := loginRec.Result().Cookies()
	if len(flowCookies) == 0 {
		t.Fatal("no flow cookie")
	}

	location := loginRec.Header().Get("Location")
	authReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, location, nil)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Do(authReq)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	callback := resp.Header.Get("Location")
	query, _ := url.ParseQuery(strings.Split(callback, "?")[1])

	callbackRec := httptest.NewRecorder()
	callbackReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("/auth/callback?code=%s&state=%s", query.Get("code"), query.Get("state")), nil)
	for _, c := range flowCookies {
		callbackReq.AddCookie(c)
	}
	h.Callback(callbackRec, callbackReq)

	if callbackRec.Code != http.StatusForbidden {
		t.Fatalf("email not verified: expected 403, got %d", callbackRec.Code)
	}
}

func TestOIDCDomainNotAllowed(t *testing.T) {
	fake := fakeOIDC(t, "user@notallowed.com", true, "nonce")
	key := randomTestKey(t)
	store := NewMemStore(12*time.Hour, 0, time.Now)

	auth := &Auth{
		Mode:           "oidc",
		Dev:            true,
		OidcIssuer:     fake.URL,
		OidcClient:     "test-client",
		OidcSecret:     "secret",
		OidcScopes:     "openid email profile",
		PublicURL:      "https://sealbox.example.com",
		SessionKey:     key,
		SessionStore:   store,
		AllowedDomains: "allowed.com",
	}
	h := NewHandlers(auth, nil, nil)

	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequestWithContext(t.Context(), "GET", "/auth/login?return_to=/dashboard", nil)
	h.Login(loginRec, loginReq)
	flowCookies := loginRec.Result().Cookies()
	if len(flowCookies) == 0 {
		t.Fatal("no flow cookie")
	}

	location := loginRec.Header().Get("Location")
	authReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, location, nil)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Do(authReq)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	callback := resp.Header.Get("Location")
	query, _ := url.ParseQuery(strings.Split(callback, "?")[1])

	callbackRec := httptest.NewRecorder()
	callbackReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("/auth/callback?code=%s&state=%s", query.Get("code"), query.Get("state")), nil)
	for _, c := range flowCookies {
		callbackReq.AddCookie(c)
	}
	h.Callback(callbackRec, callbackReq)

	if callbackRec.Code != http.StatusForbidden {
		t.Fatalf("domain not allowed: expected 403, got %d", callbackRec.Code)
	}
}

func TestOIDCExpiredToken(t *testing.T) {
	t.Skip("requires a separate expired-token fake provider")
}

func TestOIDCWrongAudience(t *testing.T) {
	fake := fakeOIDC(t, "user@example.com", true, "nonce")
	key := randomTestKey(t)
	store := NewMemStore(12*time.Hour, 0, time.Now)

	auth := &Auth{
		Mode:         "oidc",
		Dev:          true,
		OidcIssuer:   fake.URL,
		OidcClient:   "wrong-client",
		OidcSecret:   "secret",
		OidcScopes:   "openid email profile",
		PublicURL:    "https://sealbox.example.com",
		SessionKey:   key,
		SessionStore: store,
	}
	h := NewHandlers(auth, nil, nil)

	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequestWithContext(t.Context(), "GET", "/auth/login?return_to=/dashboard", nil)
	h.Login(loginRec, loginReq)
	flowCookies := loginRec.Result().Cookies()
	if len(flowCookies) == 0 {
		t.Fatal("no flow cookie")
	}

	location := loginRec.Header().Get("Location")
	authReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, location, nil)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Do(authReq)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	callback := resp.Header.Get("Location")
	query, _ := url.ParseQuery(strings.Split(callback, "?")[1])

	callbackRec := httptest.NewRecorder()
	callbackReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("/auth/callback?code=%s&state=%s", query.Get("code"), query.Get("state")), nil)
	for _, c := range flowCookies {
		callbackReq.AddCookie(c)
	}
	h.Callback(callbackRec, callbackReq)

	if callbackRec.Code != http.StatusForbidden {
		t.Fatalf("wrong audience: expected 403, got %d", callbackRec.Code)
	}
}

// ── GitHub integration tests ─────────────────────────────────────────

// githubTestAuth builds the Auth config pointing GitHub at the given fake
// (both the web service and the API base share the fake's URL), with the
// "acme" org as the allowlist every test asserts against.
func githubTestAuth(fake *httptest.Server, key []byte, store SessionStore) *Auth {
	return &Auth{
		Mode:         "github",
		Dev:          true,
		GitHubURL:    fake.URL,
		GitHubAPIURL: fake.URL,
		GitHubID:     "gh-id",
		GitHubSecret: "gh-secret",
		GitHubOrgs:   "acme",
		PublicURL:    "https://sealbox.example.com",
		SessionKey:   key,
		SessionStore: store,
	}
}

// randomTestKey returns 32 random bytes for a session key, failing the test
// when the reader fails.
func randomTestKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("session key: %v", err)
	}
	return key
}

// runGitHubFlow drives login → fake authorize → callback and returns the
// callback recorder, so callers assert on its status and cookies.
func runGitHubFlow(t *testing.T, h *Handlers) *httptest.ResponseRecorder {
	t.Helper()
	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequestWithContext(t.Context(), "GET", "/auth/login?return_to=/dashboard", nil)
	h.Login(loginRec, loginReq)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("login status = %d", loginRec.Code)
	}
	flowCookies := loginRec.Result().Cookies()
	if len(flowCookies) == 0 {
		t.Fatal("no flow cookie")
	}

	// Follow the authorize redirect on the fake provider without following
	// its redirect back to the callback URL.
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	authReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, loginRec.Header().Get("Location"), nil)
	resp, err := noRedirect.Do(authReq)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	callback := resp.Header.Get("Location")

	callbackRec := httptest.NewRecorder()
	callbackReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, callback, nil)
	for _, c := range flowCookies {
		callbackReq.AddCookie(c)
	}
	h.Callback(callbackRec, callbackReq)
	return callbackRec
}

func TestGitHubOrgMember(t *testing.T) {
	fake := fakeGitHub(t, "ghuser", "user@example.com", true, map[string]bool{"acme": true})
	key := randomTestKey(t)
	store := NewMemStore(12*time.Hour, 0, time.Now)
	h := NewHandlers(githubTestAuth(fake, key, store), nil, nil)

	rec := runGitHubFlow(t, h)
	if rec.Code != http.StatusFound {
		t.Fatalf("callback: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var sessionCookie bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == cookieName || c.Name == "sealbox_session" {
			sessionCookie = true
		}
	}
	if !sessionCookie {
		t.Fatal("no session cookie set")
	}
}

func TestGitHubNotMember(t *testing.T) {
	fake := fakeGitHub(t, "ghuser", "user@example.com", true, map[string]bool{"otherorg": true})
	key := randomTestKey(t)
	store := NewMemStore(12*time.Hour, 0, time.Now)
	h := NewHandlers(githubTestAuth(fake, key, store), nil, nil)

	rec := runGitHubFlow(t, h)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("callback: expected 403, got %d", rec.Code)
	}
}

func TestGitHubNoVerifiedEmail(t *testing.T) {
	fake := fakeGitHub(t, "ghuser", "user@example.com", false, map[string]bool{"acme": true})
	key := randomTestKey(t)
	store := NewMemStore(12*time.Hour, 0, time.Now)
	auth := githubTestAuth(fake, key, store)
	// Without an allowlist an unverified email is accepted (empty email);
	// with one it must be rejected.
	auth.AllowedDomains = "example.com"
	h := NewHandlers(auth, nil, nil)

	rec := runGitHubFlow(t, h)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("callback: expected 403, got %d", rec.Code)
	}
}

// TestGitHubUserStatusErrorDenies drives the whole login flow against a fake
// whose GET /user answers a non-2xx status: the caller must get the generic
// denial and no session, never a session built from an error body.
func TestGitHubUserStatusErrorDenies(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			fake := fakeGitHubStatus(t, "ghuser", "user@example.com", true, map[string]bool{"acme": true}, status)
			key := randomTestKey(t)
			store := NewMemStore(12*time.Hour, 0, time.Now)
			h := NewHandlers(githubTestAuth(fake, key, store), nil, nil)

			rec := runGitHubFlow(t, h)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("callback: status = %d, want the generic 403", rec.Code)
			}
			if body := rec.Body.String(); body != "forbidden\n" {
				t.Errorf("callback body = %q, want the generic denial", body)
			}
			for _, c := range rec.Result().Cookies() {
				if c.Name == cookieName || c.Name == "sealbox_session" {
					t.Fatalf("callback set a session cookie %q on a denied login", c.Name)
				}
			}
		})
	}
}

// maxExponent bounds the RSA public exponent bigIntToBytes encodes.
const maxExponent = 0xFFFFFF

// bigIntToBytes encodes e (<= maxExponent) as 3 big-endian bytes and trims
// the leading zeros. The panic guards the conversions gosec's overflow rule
// looks at: an RSA exponent never reaches 0x1000000, so it is unreachable.
func bigIntToBytes(e int) []byte {
	if e > maxExponent {
		panic("bigIntToBytes: exponent does not fit in 3 bytes")
	}
	b := make([]byte, 3)
	b[0] = byte(e >> 16 & 0xFF)
	b[1] = byte(e >> 8 & 0xFF)
	b[2] = byte(e & 0xFF)
	// Trim leading zeros
	i := 0
	for i < len(b)-1 && b[i] == 0 {
		i++
	}
	return b[i:]
}
