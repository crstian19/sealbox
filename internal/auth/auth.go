// Package auth implements the optional "login to create" gate (plan.md phase
// 3): generic OIDC and GitHub OAuth2, signed session cookies and session
// storage, and the middleware that guards secret creation. Reading never
// requires login and is untouched by this package.
//
// Error discipline: every login failure returns the same generic 403 page;
// the real reason is only logged at debug level and never includes tokens or
// emails.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/valkey-io/valkey-go"
	"golang.org/x/oauth2"
)

// ErrNoSession is returned when a request carries no valid session.
var ErrNoSession = errors.New("auth: no valid session")

// Session is the server-side record of one logged-in user. It holds no
// secret material beyond the subject, email and login: enough to authorise
// creation and to display "logged in as".
type Session struct {
	// Subject identifies the user at the provider (OIDC sub, GitHub login).
	Subject string
	// Email is the verified email of the user (empty for GitHub when no
	// public email is set).
	Email string
	// Login is the GitHub login when the session came from GitHub, empty for
	// OIDC. It is the audit actor when the provider returns no email (§10).
	Login string
	// Created is when the session was established.
	Created time.Time
	// LastSeen is the last time the session was used; idle timeout applies.
	LastSeen time.Time
}

// Actor is the identity the audit log records for this session (§10): the
// verified email, or the GitHub login when the provider returns no email.
// Empty when neither is known.
func (s Session) Actor() string {
	if s.Email != "" {
		return s.Email
	}
	return s.Login
}

// SessionStore persists sessions. The key is the session id (32 random
// bytes); the value is the Session. Implementations must be safe for
// concurrent use.
type SessionStore interface {
	// Create stores a new session and returns its id.
	Create(s Session) (id []byte, err error)
	// Get returns the session for id, or ErrNoSession when unknown, expired
	// (absolute TTL or idle timeout) or absent.
	Get(id []byte) (Session, error)
	// Touch refreshes LastSeen for id (idle timeout restarts).
	Touch(id []byte) error
	// Delete removes the session for id. Unknown ids are not an error.
	Delete(id []byte) error
}

// cookieName is the name of the session cookie.
const cookieName = "__Host-sealbox_session"

// flowCookieName is the name of the short-lived cookie that carries the login
// flow state (state, PKCE verifier, nonce, return_to) between /auth/login and
// /auth/callback.
const flowCookieName = "__Host-sealbox_flow"

// flowTTL is how long the login flow cookie lives: ten minutes.
const flowTTL = 10 * time.Minute

// deriveKey derives a purpose-specific key from the master session key by
// computing HMAC(master, purpose). Flow and session cookies sign with
// different keys, so a valid flow cookie value can never pass as a session
// cookie (cross-protocol reuse is impossible even with the same master key).
func deriveKey(master []byte, purpose string) []byte {
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte(purpose))
	return mac.Sum(nil)
}

const (
	flowPurpose    = "sealbox flow cookie"
	sessionPurpose = "sealbox session cookie"
)

// signCookie computes the HMAC-SHA256 of value with key and returns the
// signature as raw bytes. The cookie value is base64url(value) + "." + base64url(sig).
func signCookie(key, value []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(value)
	return mac.Sum(nil)
}

// verifyCookie checks that signed == base64url(value) + "." + base64url(sig)
// with the given key, in constant time.
func verifyCookie(key, value, signed []byte) bool {
	if len(signed) == 0 {
		return false
	}
	sig := signCookie(key, value)
	return hmac.Equal(sig, signed)
}

// memSession is one stored session: the Session plus its absolute expiry.
type memSession struct {
	sess    Session
	expires time.Time
}

// MemStore is the in-memory SessionStore. It is the default for dev and tests;
// the Valkey store is the production backend.
type MemStore struct {
	mu       sync.Mutex
	sessions map[string]memSession
	ttl      time.Duration
	idle     time.Duration
	now      func() time.Time
}

// NewMemStore returns an in-memory SessionStore with the given absolute TTL
// and idle timeout. now injects the clock for tests.
func NewMemStore(ttl, idle time.Duration, now func() time.Time) *MemStore {
	if now == nil {
		now = time.Now
	}
	return &MemStore{
		sessions: make(map[string]memSession),
		ttl:      ttl,
		idle:     idle,
		now:      now,
	}
}

// Create stores a new session and returns its 32-byte id.
func (m *MemStore) Create(s Session) ([]byte, error) {
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[string(id)] = memSession{
		sess:    s,
		expires: m.now().Add(m.ttl),
	}
	return id, nil
}

// Get returns the session for id, or ErrNoSession when unknown, expired
// (absolute TTL or idle timeout) or absent.
func (m *MemStore) Get(id []byte) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	ms, ok := m.sessions[string(id)]
	if !ok {
		return Session{}, ErrNoSession
	}
	if now.After(ms.expires) {
		delete(m.sessions, string(id))
		return Session{}, ErrNoSession
	}
	if m.idle > 0 && now.Sub(ms.sess.LastSeen) > m.idle {
		delete(m.sessions, string(id))
		return Session{}, ErrNoSession
	}
	return ms.sess, nil
}

// Touch refreshes LastSeen for id (idle timeout restarts).
func (m *MemStore) Touch(id []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.sessions[string(id)]
	if !ok {
		return ErrNoSession
	}
	ms.sess.LastSeen = m.now()
	m.sessions[string(id)] = ms
	return nil
}

// Delete removes the session for id. Unknown ids are not an error.
func (m *MemStore) Delete(id []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, string(id))
	return nil
}

// flowState is the per-login flow state carried in the __Host-sealbox_flow
// cookie between /auth/login and /auth/callback. It is signed with the session
// key so a forged cookie is rejected.
type flowState struct {
	// State is the CSRF state parameter (32 random bytes, base64url).
	State string
	// Verifier is the PKCE code verifier (S256).
	Verifier string
	// CodeChallenge is the S256 challenge derived from Verifier.
	CodeChallenge string
	// Nonce is the OIDC nonce claim (32 random bytes, base64url).
	Nonce string
	// ReturnTo is the sanitized same-origin path to return to after login.
	ReturnTo string
	// Mode is "oidc" or "github".
	Mode string
	// Created is when the flow started (used for the 10-minute window).
	Created time.Time
}

// newFlowState builds a fresh flow state with random state, PKCE verifier and
// nonce. The verifier is 32 random bytes base64url-encoded (43 chars), which
// satisfies the PKCE S256 requirement (43-128 chars).
func newFlowState(mode, returnTo string) (*flowState, error) {
	state := make([]byte, 32)
	if _, err := rand.Read(state); err != nil {
		return nil, err
	}
	verifier := make([]byte, 32)
	if _, err := rand.Read(verifier); err != nil {
		return nil, err
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}

	// Compute S256 challenge from verifier (base64url-encoded).
	verifierB64 := base64.RawURLEncoding.EncodeToString(verifier)
	challenge := sha256.Sum256([]byte(verifierB64))
	challengeB64 := base64.RawURLEncoding.EncodeToString(challenge[:])

	return &flowState{
		State:         base64.RawURLEncoding.EncodeToString(state),
		Verifier:      verifierB64,
		CodeChallenge: challengeB64,
		Nonce:         base64.RawURLEncoding.EncodeToString(nonce),
		ReturnTo:      returnTo,
		Mode:          mode,
		Created:       time.Now(),
	}, nil
}

// encodeFlow serialises the flow state as base64url(json) + "." + sig, where
// sig is HMAC-SHA256(key, base64url(json)).
func encodeFlow(key []byte, fs *flowState) (string, error) {
	b, err := json.Marshal(fs)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(b)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	sig := mac.Sum(nil)
	return payload + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// decodeFlow parses and verifies a signed flow cookie value.
func decodeFlow(key []byte, raw string) (*flowState, error) {
	payload, sig, ok := strings.Cut(raw, ".")
	if !ok {
		return nil, errors.New("auth: malformed flow cookie")
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil, errors.New("auth: malformed flow cookie payload")
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return nil, errors.New("auth: malformed flow cookie signature")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	want := mac.Sum(nil)
	if subtle.ConstantTimeCompare(want, sigBytes) != 1 {
		return nil, errors.New("auth: flow cookie signature mismatch")
	}
	var fs flowState
	if err := json.Unmarshal(b, &fs); err != nil {
		return nil, errors.New("auth: malformed flow cookie body")
	}
	return &fs, nil
}

// setFlowCookie writes the signed flow cookie. It is short-lived (10 min),
// HttpOnly, Secure (unless dev), SameSite=Lax, Path=/.
func setFlowCookie(w http.ResponseWriter, key []byte, fs *flowState, secure bool) error {
	val, err := encodeFlow(key, fs)
	if err != nil {
		return err
	}
	name := flowCookieName
	if !secure {
		name = "sealbox_flow"
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec
		Name:     name,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(flowTTL),
		MaxAge:   int(flowTTL.Seconds()),
	})
	return nil
}

func clearFlowCookie(w http.ResponseWriter, secure bool) {
	name := flowCookieName
	if !secure {
		name = "sealbox_flow"
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec
		Name:     name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// readFlowCookie reads and verifies the flow cookie from the request.
func readFlowCookie(r *http.Request, key []byte) (*flowState, error) {
	var c *http.Cookie
	var err error
	if c, err = r.Cookie(flowCookieName); err != nil {
		c, err = r.Cookie("sealbox_flow")
	}
	if err != nil {
		return nil, ErrNoSession
	}
	return decodeFlow(key, c.Value)
}

// verifyState compares the state parameter from the callback query against the
// stored state in constant time.
func verifyState(want, got string) bool {
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// ErrReturnTo is returned when return_to is not a safe same-origin path.
var ErrReturnTo = errors.New("auth: unsafe return_to")

// safeReturnTo validates return_to: only same-origin relative paths starting
// with a single "/" are allowed. "//", "/\", schemes, control chars and
// encoded variants are rejected. The default is "/".
func safeReturnTo(raw string) string {
	if raw == "" {
		return "/"
	}
	// Reject backslash anywhere — it escapes the next character in Redirect.
	if strings.Contains(raw, `\`) {
		return "/"
	}
	// Must start with exactly one "/".
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	// Reject control characters (0x00-0x1F, 0x7F).
	for _, r := range raw {
		if r < 0x20 || r == 0x7F {
			return "/"
		}
	}
	// Reject percent-encoded variants of dangerous sequences.
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return "/"
	}
	if decoded != raw {
		// If decoding changed anything, it was encoded; reject.
		return "/"
	}
	// Clean the path and re-validate: ./ or /./ sequences can produce //
	// after path.Clean, which http.Redirect turns into an absolute URL.
	cleaned := path.Clean(raw)
	if !strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "//") {
		return "/"
	}
	// Parse to ensure it's a valid relative path (no scheme, no host).
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" {
		return "/"
	}
	return cleaned
}

// OIDCProvider provides a cached OIDC provider per issuer URL.
type OIDCProvider struct {
	mu     sync.Mutex
	cached map[string]*oidc.Provider
	ctx    context.Context
}

// NewOIDCProvider returns an OIDC provider cache. ctx is used for discovery.
func NewOIDCProvider(ctx context.Context) *OIDCProvider {
	return &OIDCProvider{
		cached: make(map[string]*oidc.Provider),
		ctx:    ctx,
	}
}

// GetProvider returns the cached or discovered provider for issuer.
func (p *OIDCProvider) GetProvider(issuer string) (*oidc.Provider, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pc, ok := p.cached[issuer]; ok {
		return pc, nil
	}
	prov, err := oidc.NewProvider(p.ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc: discover issuer: %w", err)
	}
	p.cached[issuer] = prov
	return prov, nil
}

// redirectURL builds the redirect_uri for OAuth2/OIDC: it is the public URL
// with path /auth/callback.
func redirectURL(publicURL string) string {
	parsed, _ := url.Parse(publicURL)
	if parsed.Hostname() == "" {
		// Fallback when publicURL is not fully specified (tests).
		return "https://localhost/auth/callback"
	}
	parsed.Path = "/auth/callback"
	return parsed.String()
}

// checkOrigin validates the Origin header (or Sec-Fetch-Site) for CSRF
// protection. A POST /auth/logout requires a same-origin Origin or
// Sec-Fetch-Site=same-origin.
func checkOrigin(r *http.Request, publicURL string) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		// Also accept Sec-Fetch-Site: same-origin.
		return r.Header.Get("Sec-Fetch-Site") == "same-origin"
	}
	originURL, err := url.Parse(origin)
	if err != nil {
		return false
	}
	publicURLParsed, err := url.Parse(publicURL)
	if err != nil {
		return false
	}
	return originURL.Scheme == publicURLParsed.Scheme && originURL.Host == publicURLParsed.Host
}

// setSessionCookie writes the signed session cookie. Format: base64url(id)+"."+base64url(sig).
func setSessionCookie(w http.ResponseWriter, key []byte, id []byte, dev bool) {
	b64id := base64.RawURLEncoding.EncodeToString(id)
	sig := signCookie(key, []byte(b64id))
	b64sig := base64.RawURLEncoding.EncodeToString(sig)
	val := b64id + "." + b64sig
	name := cookieName
	if dev {
		// __Host- prefix requires Secure; in dev use names without the prefix
		name = "sealbox_session"
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec
		Name:     name,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		Secure:   !dev,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, dev bool) {
	name := cookieName
	if dev {
		name = "sealbox_session"
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec
		Name:     name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   !dev,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// readSessionID reads and verifies the session cookie, returning the raw id.
func readSessionID(r *http.Request, key []byte) ([]byte, error) {
	// Try both cookie names (dev and production).
	var c *http.Cookie
	var err error
	if c, err = r.Cookie(cookieName); err != nil {
		c, err = r.Cookie("sealbox_session")
	}
	if err != nil {
		return nil, ErrNoSession
	}
	b64id, b64sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return nil, ErrNoSession
	}
	sig, err := base64.RawURLEncoding.DecodeString(b64sig)
	if err != nil {
		return nil, ErrNoSession
	}
	id, err := base64.RawURLEncoding.DecodeString(b64id)
	if err != nil {
		return nil, ErrNoSession
	}
	if !verifyCookie(key, []byte(b64id), sig) {
		return nil, ErrNoSession
	}
	return id, nil
}

// ValkeyStore is the Valkey-backed SessionStore. Sessions are stored under
// the key "sbs:{<hash>}" where hash is hex(sha256(id)), with a JSON value and
// a PEXPIRE equal to the absolute TTL. The idle timeout is enforced on Get by
// comparing LastSeen.
type ValkeyStore struct {
	client valkey.Client
	ttl    time.Duration
	idle   time.Duration
	now    func() time.Time
}

// NewValkeyStore returns a Valkey-backed SessionStore.
func NewValkeyStore(client valkey.Client, ttl, idle time.Duration, now func() time.Time) *ValkeyStore {
	if now == nil {
		now = time.Now
	}
	return &ValkeyStore{client: client, ttl: ttl, idle: idle, now: now}
}

// sessionKey returns the Valkey key for a session id.
func sessionKey(id []byte) string {
	h := sha256.Sum256(id)
	return "sbs:{" + hex.EncodeToString(h[:]) + "}"
}

// Create stores a new session and returns its 32-byte id.
func (v *ValkeyStore) Create(s Session) ([]byte, error) {
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	key := sessionKey(id)
	val, err := marshalSession(s)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	err = v.client.Do(ctx, v.client.B().Set().Key(key).Value(val).Px(v.ttl).Build()).Error()
	if err != nil {
		return nil, fmt.Errorf("valkey store: %w", err)
	}
	return id, nil
}

// Get returns the session for id, or ErrNoSession when unknown, expired
// (absolute TTL or idle timeout) or absent.
func (v *ValkeyStore) Get(id []byte) (Session, error) {
	key := sessionKey(id)
	ctx := context.Background()
	res := v.client.Do(ctx, v.client.B().Get().Key(key).Build())
	val, err := res.ToString()
	if err != nil {
		if errors.Is(err, valkey.Nil) {
			return Session{}, ErrNoSession
		}
		return Session{}, fmt.Errorf("valkey store get: %w", err)
	}
	s, err := unmarshalSession(val)
	if err != nil {
		return Session{}, ErrNoSession
	}
	// Enforce both TTLs client-side so an injected clock works in tests and
	// the store does not depend on Valkey's server-side clock alone.
	now := v.now()
	if v.ttl > 0 && now.Sub(s.Created) > v.ttl {
		_ = v.client.Do(ctx, v.client.B().Del().Key(key).Build()).Error()
		return Session{}, ErrNoSession
	}
	if v.idle > 0 && now.Sub(s.LastSeen) > v.idle {
		// Idle timeout: delete and report no session.
		_ = v.client.Do(ctx, v.client.B().Del().Key(key).Build()).Error()
		return Session{}, ErrNoSession
	}
	return s, nil
}

// touchScriptSrc is a Lua script that updates LastSeen only if the session still
// exists. Returns 1 on success, 0 if the key was deleted between Get and Set.
const touchScriptSrc = `
if redis.call('EXISTS', KEYS[1]) == 0 then
    return 0
end
redis.call('SET', KEYS[1], ARGV[1])
redis.call('PEXPIRE', KEYS[1], ARGV[2])
return 1
`

// touchScript is pre-compiled once at package init.
var touchScript = valkey.NewLuaScript(touchScriptSrc)

// Touch refreshes LastSeen for id and re-arms the PEXPIRE.
// Uses a Lua script to prevent resurrecting deleted sessions:
// EXISTS + SET/PEXPIRE is atomic inside Lua.
func (v *ValkeyStore) Touch(id []byte) error {
	key := sessionKey(id)
	ctx := context.Background()
	res := v.client.Do(ctx, v.client.B().Get().Key(key).Build())
	val, err := res.ToString()
	if err != nil {
		if errors.Is(err, valkey.Nil) {
			return ErrNoSession
		}
		return fmt.Errorf("valkey store touch get: %w", err)
	}
	s, err := unmarshalSession(val)
	if err != nil {
		return ErrNoSession
	}
	s.LastSeen = v.now()
	newVal, err := marshalSession(s)
	if err != nil {
		return err
	}
	n, err := touchScript.Exec(ctx, v.client, []string{key}, []string{newVal, fmt.Sprintf("%d", v.ttl.Milliseconds())}).ToInt64()
	if err != nil {
		return fmt.Errorf("valkey store touch: %w", err)
	}
	if n == 0 {
		return ErrNoSession
	}
	return nil
}

// Delete removes the session for id. Unknown ids are not an error.
func (v *ValkeyStore) Delete(id []byte) error {
	key := sessionKey(id)
	ctx := context.Background()
	return v.client.Do(ctx, v.client.B().Del().Key(key).Build()).Error()
}

// sessionJSON is the wire format of a stored session.
type sessionJSON struct {
	Subject  string `json:"subject"`
	Email    string `json:"email"`
	Login    string `json:"login,omitempty"`
	Created  string `json:"created"`
	LastSeen string `json:"last_seen"`
}

func marshalSession(s Session) (string, error) {
	j := sessionJSON{
		Subject:  s.Subject,
		Email:    s.Email,
		Login:    s.Login,
		Created:  s.Created.UTC().Format(time.RFC3339Nano),
		LastSeen: s.LastSeen.UTC().Format(time.RFC3339Nano),
	}
	b, err := json.Marshal(j)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func unmarshalSession(val string) (Session, error) {
	var j sessionJSON
	if err := json.Unmarshal([]byte(val), &j); err != nil {
		return Session{}, err
	}
	created, err := time.Parse(time.RFC3339Nano, j.Created)
	if err != nil {
		return Session{}, err
	}
	lastSeen, err := time.Parse(time.RFC3339Nano, j.LastSeen)
	if err != nil {
		return Session{}, err
	}
	return Session{Subject: j.Subject, Email: j.Email, Login: j.Login, Created: created, LastSeen: lastSeen}, nil
}

// Auth holds the runtime auth configuration and dependencies.
type Auth struct {
	Mode         string
	OidcIssuer   string
	OidcClient   string
	OidcSecret   string
	OidcScopes   string
	PublicURL    string
	SessionKey   []byte
	SessionTTL   time.Duration
	SessionIdle  time.Duration
	SessionStore SessionStore
	GitHubID     string
	GitHubSecret string
	// GitHubURL is the base URL of the GitHub web service (authorize and
	// token exchange endpoints, default https://github.com). Dev-only
	// override, fed from config.GitHubURL.
	GitHubURL string
	// GitHubAPIURL is the base URL of the GitHub REST API (/user, /user/emails,
	// /user/memberships/orgs/{org}, default https://api.github.com).
	GitHubAPIURL   string
	GitHubOrgs     string
	GitHubAllowAny bool
	AllowedDomains string
	Dev            bool

	// oidcProviderCache caches the discovered OIDC provider per issuer.
	// It is built once at startup, not per request.
	oidcProviderCache map[string]*oidc.Provider
}

// flowKey returns the purpose-specific key for flow cookies.
func (a *Auth) flowKey() []byte {
	return deriveKey(a.SessionKey, flowPurpose)
}

// sessionKey returns the purpose-specific key for session cookies.
func (a *Auth) sessionKey() []byte {
	return deriveKey(a.SessionKey, sessionPurpose)
}

// isAllowedDomain checks whether email's domain is in the allowlist.
func (a *Auth) isAllowedDomain(email string) bool {
	if a.AllowedDomains == "" {
		return true
	}
	// Strict: exactly one "@", non-empty local and domain parts.
	idx := strings.Index(email, "@")
	if idx < 0 || strings.Contains(email[idx+1:], "@") {
		return false
	}
	localPart := email[:idx]
	domainPart := strings.ToLower(email[idx+1:])
	if localPart == "" || domainPart == "" {
		return false
	}
	// No whitespace allowed.
	if strings.ContainsAny(email, " \t") {
		return false
	}
	// Build cleaned domain list (drop empty entries).
	var allowed []string
	for _, d := range strings.Split(a.AllowedDomains, ",") {
		d = strings.TrimSpace(d)
		if d != "" {
			allowed = append(allowed, d)
		}
	}
	for _, d := range allowed {
		if d == domainPart {
			return true
		}
	}
	return false
}

// isGitHubOrgMember checks if user is a member of any of the allowed orgs
// by calling GET /user/memberships/orgs/{org} with the user's access token
// and requiring state == "active".
func (a *Auth) isGitHubOrgMember(ctx context.Context, token string) bool {
	if a.GitHubOrgs == "" {
		return a.GitHubAllowAny
	}
	for _, org := range strings.Split(a.GitHubOrgs, ",") {
		org = strings.TrimSpace(org)
		if org == "" {
			continue
		}
		if a.isGitHubMember(ctx, token, org) {
			return true
		}
	}
	return false
}

// isGitHubMember checks if the user is a member of the given org using the
// user's access token. GET /user/memberships/orgs/{org} returns 200 with
// state=active for members, 404 for non-members.
func (a *Auth) isGitHubMember(ctx context.Context, token, org string) bool {
	u := fmt.Sprintf("%s/user/memberships/orgs/%s", a.GitHubAPIURL, url.PathEscape(org))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "sealbox")
	resp, err := httpClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return false
	}
	// Parse the membership and verify state == "active".
	var membership struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseSize)).Decode(&membership); err != nil {
		return false
	}
	return membership.State == "active"
}

// GitHubEmail is the structure returned by /user/emails.
type GitHubEmail struct {
	Email    string `json:"email"`
	Primary  bool   `json:"primary"`
	Verified bool   `json:"verified"`
}

// GitHubUserInfo is the user object returned by GET /user.
type GitHubUserInfo struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
}

// VerifyGitHub verifies a GitHub OAuth2 token, returning (email, emailVerified, numericID, login).
// The numeric ID is used as the session subject (stable, unique). A non-2xx
// answer from either REST call (expired token, rate limit, outage) is an
// error, so the caller denies the login with its generic page instead of
// trusting a body that is not a user profile.
func (a *Auth) VerifyGitHub(ctx context.Context, token string) (email string, emailVerified bool, numericID int64, login string, err error) {
	// Get user info.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.GitHubAPIURL+"/user", nil)
	if err != nil {
		return "", false, 0, "", fmt.Errorf("github: build user request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "sealbox")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", false, 0, "", fmt.Errorf("github: user: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false, 0, "", fmt.Errorf("github: user status %d", resp.StatusCode)
	}
	var ghUser GitHubUserInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseSize)).Decode(&ghUser); err != nil {
		return "", false, 0, "", fmt.Errorf("github: parse user: %w", err)
	}

	// Get verified emails.
	emailsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, a.GitHubAPIURL+"/user/emails", nil)
	if err != nil {
		return "", false, 0, "", fmt.Errorf("github: build emails request: %w", err)
	}
	emailsReq.Header.Set("Authorization", "Bearer "+token)
	emailsReq.Header.Set("User-Agent", "sealbox")
	emailsResp, err := httpClient.Do(emailsReq)
	if err != nil {
		return "", false, 0, "", fmt.Errorf("github: emails: %w", err)
	}
	defer emailsResp.Body.Close() //nolint:errcheck
	if emailsResp.StatusCode < 200 || emailsResp.StatusCode >= 300 {
		return "", false, 0, "", fmt.Errorf("github: emails status %d", emailsResp.StatusCode)
	}

	var emails []GitHubEmail
	if err := json.NewDecoder(io.LimitReader(emailsResp.Body, maxResponseSize)).Decode(&emails); err != nil {
		return "", false, 0, "", fmt.Errorf("github: parse emails: %w", err)
	}

	// Find a verified primary email.
	var verifiedEmail string
	for _, e := range emails {
		if e.Primary && e.Verified {
			verifiedEmail = e.Email
			break
		}
	}

	return verifiedEmail, verifiedEmail != "", ghUser.ID, ghUser.Login, nil
}

// OIDCConfig builds the OAuth2 config for OIDC.
func (a *Auth) OIDCConfig(provider *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     a.OidcClient,
		ClientSecret: a.OidcSecret,
		Endpoint:     provider.Endpoint(),
		RedirectURL:  redirectURL(a.PublicURL),
		Scopes:       strings.Fields(a.OidcScopes),
	}
}

// MeOutput is the JSON body of GET /api/v1/me.
type MeOutput struct {
	Authenticated bool   `json:"authenticated"`
	Email         string `json:"email,omitempty"`
	AuthMode      string `json:"authMode,omitempty"`
}
