package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/crstian19/sealbox/internal/audit"
)

// maxResponseSize is the limit for provider response bodies (1 MiB).
const maxResponseSize = 1 * 1024 * 1024

// Provider HTTP client policy: a login may follow at most three redirects,
// never downgrade to plain http outside dev, and never move credentials to
// another host.
const (
	loginHTTPTimeout  = 10 * time.Second
	maxLoginRedirects = 3
)

// loginHTTPClient is the HTTP client for OIDC discovery, JWKS, token exchange
// and GitHub API calls. The transport refuses plain http outside dev, and the
// redirect policy refuses a fourth redirect, a downgrade to http, and any hop
// to another host so credentials in headers or a POST body never leave the
// provider's host.
func loginHTTPClient(dev bool) *http.Client {
	return &http.Client{
		Timeout:   loginHTTPTimeout,
		Transport: loginTransport{next: http.DefaultTransport, dev: dev},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxLoginRedirects {
				return fmt.Errorf("provider refused: more than %d redirects", maxLoginRedirects)
			}
			if !dev && req.URL.Scheme != "https" {
				return fmt.Errorf("provider refused: redirect to non-https URL")
			}
			if req.URL.Host != via[0].URL.Host {
				return fmt.Errorf("provider refused: redirect from %s to another host %s", via[0].URL.Host, req.URL.Host)
			}
			return nil
		},
	}
}

// loginTransport enforces https on every provider request outside dev,
// including the first one.
type loginTransport struct {
	next http.RoundTripper
	dev  bool
}

func (t loginTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.dev && req.URL.Scheme != "https" {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, fmt.Errorf("provider request to %s is not https", req.URL.Host)
	}
	return t.next.RoundTrip(req)
}

// httpClient returns the provider HTTP client for this Auth configuration.
func (a *Auth) httpClient() *http.Client {
	return loginHTTPClient(a.Dev)
}

// Handlers registers the auth routes on the given mux. It must be called
// after the session store and auth config are set. logger receives the debug
// lines that explain a 403 without tokens or emails.
type Handlers struct {
	auth   *Auth
	logger *slog.Logger
	// aud records login, logout and denial events (§10). Never nil.
	aud audit.Auditor
}

// NewHandlers returns the HTTP handlers for the auth routes. logger may be
// nil, and then debug reasons are dropped; aud may be nil, and then the auth
// events (§10) are not recorded.
func NewHandlers(a *Auth, logger *slog.Logger, aud audit.Auditor) *Handlers {
	if aud == nil {
		aud = audit.Nop{}
	}
	return &Handlers{auth: a, logger: logger, aud: aud}
}

// emit records one auth event (§10). The actor is the session identity, or
// empty when nobody is logged in yet (a denied login).
func (h *Handlers) emit(ctx context.Context, name, outcome, actor string) {
	h.aud.Audit(ctx, audit.Event{Name: name, Actor: actor, Outcome: outcome})
}

// Login handles GET /auth/login?return_to=<path>. It redirects to the
// provider's authorization URL after storing the flow state in a signed cookie.
func (h *Handlers) Login(w http.ResponseWriter, r *http.Request) {
	returnTo := safeReturnTo(r.URL.Query().Get("return_to"))

	if h.auth.Mode == "oidc" {
		h.loginOIDC(w, r, returnTo)
	} else {
		h.loginGitHub(w, r, returnTo)
	}
}

func (h *Handlers) loginOIDC(w http.ResponseWriter, r *http.Request, returnTo string) {
	ctx := r.Context()
	prov, err := h.oidcProvider(ctx)
	if err != nil {
		http.Error(w, "OIDC configuration error", http.StatusInternalServerError)
		return
	}

	fs := newFlowState("oidc", returnTo)
	if err := setFlowCookie(w, h.auth.flowKey(), fs, h.auth.Dev); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	cfg := h.auth.OIDCConfig(prov)
	url := cfg.AuthCodeURL(fs.State, oauth2.S256ChallengeOption(fs.Verifier), oidc.Nonce(fs.Nonce))
	http.Redirect(w, r, url, http.StatusFound)
}

func (h *Handlers) loginGitHub(w http.ResponseWriter, r *http.Request, returnTo string) {
	fs := newFlowState("github", returnTo)
	if err := setFlowCookie(w, h.auth.flowKey(), fs, h.auth.Dev); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// PKCE: the challenge travels with the authorize URL and the verifier waits
	// in the signed flow cookie until the callback.
	cfg := h.auth.GitHubConfig()
	http.Redirect(w, r, cfg.AuthCodeURL(fs.State, oauth2.S256ChallengeOption(fs.Verifier)), http.StatusFound)
}

// Callback handles GET /auth/callback. It exchanges the authorization code,
// verifies the ID token (OIDC) or GitHub profile (GitHub), checks the domain
// allowlist and org membership, then creates a session.
func (h *Handlers) Callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	fs, err := readFlowCookie(r, h.auth.flowKey())
	if err != nil {
		h.deny(w, r, "missing or invalid flow cookie")
		return
	}

	// The state parameter must be the one this flow issued; compare it in
	// constant time.
	stateParam := r.URL.Query().Get("state")
	if subtle.ConstantTimeCompare([]byte(fs.State), []byte(stateParam)) != 1 {
		clearFlowCookie(w, h.auth.Dev)
		h.deny(w, r, "state mismatch")
		return
	}

	// Check flow age (10-minute window).
	if time.Since(fs.Created) > flowTTL {
		clearFlowCookie(w, h.auth.Dev)
		h.deny(w, r, "flow expired")
		return
	}

	clearFlowCookie(w, h.auth.Dev)

	var subject, email, login string
	if fs.Mode == "oidc" {
		subject, email, err = h.callbackOIDC(ctx, r, fs)
	} else {
		subject, email, login, err = h.callbackGitHub(ctx, r, fs)
	}
	if err != nil {
		h.deny(w, r, err.Error())
		return
	}

	// Create session (rotate id: no fixation).
	now := time.Now()
	sess := Session{
		Subject:  subject,
		Email:    email,
		Login:    login,
		Created:  now,
		LastSeen: now,
	}
	id, err := h.auth.SessionStore.Create(sess)
	if err != nil {
		h.deny(w, r, "session store error")
		return
	}

	setSessionCookie(w, h.auth.sessionKey(), id, h.auth.Dev)
	// §10: the login succeeded and a session exists; the event carries the
	// email or GitHub login, never the session id or the provider tokens.
	h.emit(ctx, audit.EventAuthLogin, audit.OutcomeSuccess, sess.Actor())
	http.Redirect(w, r, fs.ReturnTo, http.StatusFound)
}

func (h *Handlers) callbackOIDC(ctx context.Context, r *http.Request, fs *flowState) (subject, email string, err error) {
	prov, err := h.oidcProvider(ctx)
	if err != nil {
		return "", "", fmt.Errorf("oidc: provider: %w", err)
	}

	cfg := h.auth.OIDCConfig(prov)
	code := r.URL.Query().Get("code")
	if code == "" {
		return "", "", fmt.Errorf("oidc: missing code")
	}

	ctx = oidc.ClientContext(ctx, h.auth.httpClient())
	tok, err := cfg.Exchange(ctx, code, oauth2.SetAuthURLParam("code_verifier", fs.Verifier))
	if err != nil {
		return "", "", fmt.Errorf("oidc: exchange: %w", err)
	}

	rawIDToken, ok := tok.Extra("id_token").(string)
	if !ok {
		return "", "", fmt.Errorf("oidc: no id_token")
	}

	verifier := prov.Verifier(&oidc.Config{ClientID: h.auth.OidcClient})
	idToken, err := verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return "", "", fmt.Errorf("oidc: verify: %w", err)
	}

	var claims struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Nonce         string `json:"nonce"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return "", "", fmt.Errorf("oidc: claims: %w", err)
	}

	// Verify nonce.
	if subtle.ConstantTimeCompare([]byte(fs.Nonce), []byte(claims.Nonce)) != 1 {
		return "", "", fmt.Errorf("oidc: nonce mismatch")
	}

	// Require verified email.
	if !claims.EmailVerified {
		return "", "", fmt.Errorf("oidc: email not verified")
	}

	// Check domain allowlist.
	if !h.auth.isAllowedDomain(claims.Email) {
		return "", "", fmt.Errorf("oidc: domain not allowed")
	}

	return claims.Sub, claims.Email, nil
}

func (h *Handlers) callbackGitHub(ctx context.Context, r *http.Request, fs *flowState) (subject, email, login string, err error) {
	code := r.URL.Query().Get("code")
	if code == "" {
		return "", "", "", fmt.Errorf("github: missing code")
	}

	tok, err := h.exchangeGitHubCode(ctx, code, fs.Verifier)
	if err != nil {
		return "", "", "", fmt.Errorf("github: exchange: %w", err)
	}

	ghEmail, verified, numericID, ghLogin, err := h.auth.VerifyGitHub(ctx, tok)
	if err != nil {
		return "", "", "", fmt.Errorf("github: verify: %w", err)
	}

	// Issue 4: When AllowedDomains is set, require a verified primary email matching it.
	if h.auth.AllowedDomains != "" && !verified {
		return "", "", "", fmt.Errorf("github: no verified email")
	}
	if verified && !h.auth.isAllowedDomain(ghEmail) {
		return "", "", "", fmt.Errorf("github: domain not allowed")
	}

	// Check org membership (or allow-any).
	if !h.auth.isGitHubOrgMember(ctx, tok) {
		return "", "", "", fmt.Errorf("github: not a member of allowed orgs")
	}

	// Use the numeric GitHub user ID as the session subject.
	subject = fmt.Sprintf("%d", numericID)
	return subject, ghEmail, ghLogin, nil
}

func (h *Handlers) exchangeGitHubCode(ctx context.Context, code, codeVerifier string) (string, error) {
	// The provider client (and its timeout) comes through the context, as it
	// does for OIDC; the verifier is the one the flow cookie kept.
	tok, err := h.auth.GitHubConfig().Exchange(
		context.WithValue(ctx, oauth2.HTTPClient, h.auth.httpClient()),
		code, oauth2.VerifierOption(codeVerifier))
	if err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}

// Logout handles POST /auth/logout. It requires a same-origin Origin header
// (or Sec-Fetch-Site: same-origin), deletes the server session and clears the
// cookie, then 303 redirects to "/".
func (h *Handlers) Logout(w http.ResponseWriter, r *http.Request) {
	if !checkOrigin(r, h.auth.PublicURL) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	// Read the session first: the audit event needs the actor, and deleting
	// without it would leave "who logged out" unknown.
	actor := ""
	id, err := readSessionID(r, h.auth.sessionKey())
	if err == nil {
		if sess, err := h.auth.SessionStore.Get(id); err == nil {
			actor = sess.Actor()
		}
		_ = h.auth.SessionStore.Delete(id)
	}
	clearSessionCookie(w, h.auth.Dev)
	// §10: one logout event, with the actor when the session was still valid.
	h.emit(r.Context(), audit.EventAuthLogout, audit.OutcomeSuccess, actor)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// Me handles GET /api/v1/me. It always returns 200 with {authenticated,
// email, authMode}; when no valid session, authenticated is false.
func (h *Handlers) Me(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	out := MeOutput{AuthMode: h.auth.Mode}

	id, err := readSessionID(r, h.auth.sessionKey())
	if err != nil {
		_ = json.NewEncoder(w).Encode(out)
		return
	}

	sess, err := h.auth.SessionStore.Get(id)
	if err != nil {
		_ = json.NewEncoder(w).Encode(out)
		return
	}

	// Touch to refresh idle timeout.
	_ = h.auth.SessionStore.Touch(id)

	out.Authenticated = true
	out.Email = sess.Email
	_ = json.NewEncoder(w).Encode(out)
}

// Middleware returns a chi middleware that guards creation. When auth is on,
// POST /api/secrets and POST /api/requests (and their PUT completion) without
// a valid session return 401 problem+json. All other routes pass through
// unchanged: reading never requires login.
func (h *Handlers) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only guard creation routes when auth is on.
		if h.auth.Mode == "off" {
			next.ServeHTTP(w, r)
			return
		}

		// Check if this is a creation route.
		if !isCreationRoute(r) {
			// Not a write: a read, a burn, a meta. Reading never requires
			// login, so the session is resolved only when the request carries
			// one (a cookie miss is free): a logged-in reader is attributed in
			// the audit log, an anonymous one stays anonymous (§10).
			ctx := r.Context()
			if id, err := readSessionID(r, h.auth.sessionKey()); err == nil {
				if sess, err := h.auth.SessionStore.Get(id); err == nil {
					ctx = audit.WithActor(ctx, sess.Actor())
				}
			}
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}

		// Check for valid session.
		id, err := readSessionID(r, h.auth.sessionKey())
		if err != nil {
			h.emit(r.Context(), audit.EventAuthDenied, audit.OutcomeFailure, "")
			unauthorized(w)
			return
		}

		sess, err := h.auth.SessionStore.Get(id)
		if err != nil {
			h.emit(r.Context(), audit.EventAuthDenied, audit.OutcomeFailure, "")
			unauthorized(w)
			return
		}

		// Touch to refresh idle timeout on creation.
		_ = h.auth.SessionStore.Touch(id)

		// The audit actor travels in the context, so the handlers that emit
		// the creation event never look at the cookie themselves (§10).
		ctx := audit.WithActor(r.Context(), sess.Actor())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// isCreationRoute checks if the request creates a secret or a request. The
// middleware runs on the /api route, so it sees the full path including
// the /api prefix: /api/secrets, /api/secrets/{id}, /api/requests, etc.
func isCreationRoute(r *http.Request) bool {
	// Parse the path: /api/secrets → ["", "api", "secrets"]
	//                  /api/secrets/{id} → ["", "api", "secrets", "{id}"]
	//                  /api/secrets/{id}/read → ["", "api", "secrets", "{id}", "read"]
	parts := strings.Split(r.URL.Path, "/")
	// Must have at least ["", "api", "<surface>"] = 3 elements.
	if len(parts) < 3 || parts[0] != "" || parts[1] != "api" {
		return false
	}
	if parts[2] != "secrets" && parts[2] != "requests" {
		return false
	}

	// POST /api/<surface>: exactly ["", "api", "<surface>"] with no trailing slash.
	if r.Method == http.MethodPost && len(parts) == 3 {
		return true
	}
	// PUT /api/<surface>/{id}: exactly ["", "api", "<surface>", "{id}"].
	if r.Method == http.MethodPut && len(parts) == 4 && parts[3] != "" {
		return true
	}
	return false
}

// unauthorized writes a 401 problem+json response.
func unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusUnauthorized)
	body := map[string]any{
		"type":   "about:blank",
		"title":  "Unauthorized",
		"status": 401,
		"detail": "login required to create secrets",
	}
	_ = json.NewEncoder(w).Encode(body)
}

// deny writes the generic 403 page and logs the real reason at debug level
// (without tokens or emails).
func (h *Handlers) deny(w http.ResponseWriter, r *http.Request, reason string) {
	// The real reason goes to the debug log only, never to the client and
	// never with tokens or emails.
	if h.logger != nil {
		h.logger.Debug("auth: login denied", "reason", reason)
	}
	// §10: a denial is recorded without the reason and without the identity:
	// the reason can quote provider errors with tokens in them.
	h.emit(r.Context(), audit.EventAuthDenied, audit.OutcomeFailure, "")
	http.Error(w, "forbidden", http.StatusForbidden)
}

// oidcProvider returns the OIDC provider for the configured issuer,
// discovering it on first use. Logins run concurrently, so the cache is
// guarded; only a successful discovery is kept.
func (h *Handlers) oidcProvider(ctx context.Context) (*oidc.Provider, error) {
	h.auth.oidcMu.Lock()
	defer h.auth.oidcMu.Unlock()
	if h.auth.oidcProv != nil {
		return h.auth.oidcProv, nil
	}
	prov, err := oidc.NewProvider(oidc.ClientContext(ctx, h.auth.httpClient()), h.auth.OidcIssuer)
	if err != nil {
		return nil, fmt.Errorf("oidc: discover issuer: %w", err)
	}
	h.auth.oidcProv = prov
	return prov, nil
}
