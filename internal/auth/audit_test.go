package auth

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/audit"
)

// fakeGitHubAuth is a minimal GitHub OAuth service and API: authorize, token
// exchange, /user, /user/emails and one org membership. The integration build
// has a richer one; this one is enough to reach the audit events.
func fakeGitHubAuth(t *testing.T, email string, emailVerified bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		redirect := r.URL.Query().Get("redirect_uri")
		state := r.URL.Query().Get("state")
		//nolint:gosec // the fake hands the browser straight back to the callback it was given.
		http.Redirect(w, r, redirect+"?code=gh-code&state="+state, http.StatusFound)
	})
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"gh-token"}`))
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"login":"alice","id":1001}`))
	})
	mux.HandleFunc("/user/emails", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if emailVerified {
			_, _ = w.Write([]byte(`[{"email":"` + email + `","primary":true,"verified":true}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"email":"` + email + `","primary":false,"verified":false}]`))
	})
	mux.HandleFunc("/user/memberships/orgs/acme", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":"active"}`))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// auditTestHandlers builds GitHub auth against the fake, recording the events.
func auditTestHandlers(t *testing.T, fake *httptest.Server, events *[]audit.Event) *Handlers {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("key: %v", err)
	}
	return NewHandlers(&Auth{
		Mode:         "github",
		Dev:          true,
		GitHubID:     "gh-id",
		GitHubSecret: "gh-secret",
		GitHubURL:    fake.URL,
		GitHubAPIURL: fake.URL,
		GitHubOrgs:   "acme",
		PublicURL:    "https://sealbox.example.com",
		SessionKey:   key,
		SessionStore: NewMemStore(12*time.Hour, 0, time.Now),
	}, nil, audit.Func(func(_ context.Context, e audit.Event) {
		*events = append(*events, e)
	}))
}

// login drives /auth/login and /auth/callback through the fake provider and
// returns the session cookie the callback set.
func login(t *testing.T, h *Handlers) *http.Cookie {
	t.Helper()
	loginRec := httptest.NewRecorder()
	h.Login(loginRec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/login?return_to=/", nil))
	if loginRec.Code != http.StatusFound {
		t.Fatalf("login: status = %d", loginRec.Code)
	}
	flowCookies := loginRec.Result().Cookies()
	if len(flowCookies) == 0 {
		t.Fatal("login: no flow cookie")
	}

	// Follow the authorize redirect by hand: the fake answers with the
	// callback URL carrying the code and the state.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	authorizeReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, loginRec.Header().Get("Location"), nil)
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	resp, err := client.Do(authorizeReq)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	callbackURL, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("callback url: %v", err)
	}

	callbackRec := httptest.NewRecorder()
	callbackReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/callback?"+callbackURL.RawQuery, nil)
	for _, c := range flowCookies {
		callbackReq.AddCookie(c)
	}
	h.Callback(callbackRec, callbackReq)
	if callbackRec.Code != http.StatusFound {
		t.Fatalf("callback: status = %d, want 302", callbackRec.Code)
	}
	for _, c := range callbackRec.Result().Cookies() {
		if c.Name == cookieName || c.Name == "sealbox_session" {
			return c
		}
	}
	t.Fatal("callback: no session cookie")
	return nil
}

// TestAuditLoginEvent checks the login event carries the verified email, or
// the GitHub login when the provider returns no email (§10).
func TestAuditLoginEvent(t *testing.T) {
	for _, tt := range []struct {
		name          string
		email         string
		emailVerified bool
		wantActor     string
	}{
		{name: "verified email", email: "alice@example.com", emailVerified: true, wantActor: "alice@example.com"},
		{name: "no verified email falls back to the login", email: "hidden@example.com", emailVerified: false, wantActor: "alice"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var events []audit.Event
			h := auditTestHandlers(t, fakeGitHubAuth(t, tt.email, tt.emailVerified), &events)
			login(t, h)

			if len(events) != 1 {
				t.Fatalf("events = %+v, want one auth.login", events)
			}
			got := events[0]
			if got.Name != audit.EventAuthLogin || got.Outcome != audit.OutcomeSuccess {
				t.Errorf("event = %s/%s, want %s/success", got.Name, got.Outcome, audit.EventAuthLogin)
			}
			if got.Actor != tt.wantActor {
				t.Errorf("actor = %q, want %q", got.Actor, tt.wantActor)
			}
		})
	}
}

// TestAuditLogoutEvent checks logout is recorded with the actor of the session
// it destroyed.
func TestAuditLogoutEvent(t *testing.T) {
	var events []audit.Event
	h := auditTestHandlers(t, fakeGitHubAuth(t, "alice@example.com", true), &events)
	cookie := login(t, h)
	events = nil

	logoutRec := httptest.NewRecorder()
	logoutReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/auth/logout", nil)
	logoutReq.AddCookie(cookie)
	logoutReq.Header.Set("Origin", h.auth.PublicURL)
	h.Logout(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusSeeOther {
		t.Fatalf("logout: status = %d, want 303", logoutRec.Code)
	}
	if len(events) != 1 || events[0].Name != audit.EventAuthLogout {
		t.Fatalf("events = %+v, want one auth.logout", events)
	}
	if events[0].Actor != "alice@example.com" {
		t.Errorf("actor = %q, want the session email", events[0].Actor)
	}
}

// TestAuditDeniedEvents checks a rejected login and a creation without a
// session are both recorded, with no actor: nobody was authenticated.
func TestAuditDeniedEvents(t *testing.T) {
	t.Run("callback without a flow cookie", func(t *testing.T) {
		var events []audit.Event
		h := auditTestHandlers(t, fakeGitHubAuth(t, "alice@example.com", true), &events)

		rec := httptest.NewRecorder()
		h.Callback(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/callback?code=c&state=s", nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if len(events) != 1 || events[0].Name != audit.EventAuthDenied || events[0].Outcome != audit.OutcomeFailure {
			t.Fatalf("events = %+v, want one failed auth.denied", events)
		}
		if events[0].Actor != "" {
			t.Errorf("actor = %q, want empty", events[0].Actor)
		}
	})

	t.Run("creation without a session", func(t *testing.T) {
		var events []audit.Event
		h := auditTestHandlers(t, fakeGitHubAuth(t, "alice@example.com", true), &events)

		var reached bool
		guarded := h.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
		rec := httptest.NewRecorder()
		guarded.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", nil))
		if rec.Code != http.StatusUnauthorized || reached {
			t.Fatalf("status = %d, reached = %v", rec.Code, reached)
		}
		if len(events) != 1 || events[0].Name != audit.EventAuthDenied {
			t.Fatalf("events = %+v, want one auth.denied", events)
		}
	})
}

// TestAuditMiddlewareActor checks the middleware hands the session identity to
// the handlers: for a creation it is required, for a read it is optional and
// still attributed when the reader carries a session.
func TestAuditMiddlewareActor(t *testing.T) {
	h := auditTestHandlers(t, fakeGitHubAuth(t, "alice@example.com", true), &[]audit.Event{})
	cookie := login(t, h)

	for _, tt := range []struct {
		name    string
		method  string
		path    string
		session bool
		want    string
	}{
		{name: "creation with a session", method: http.MethodPost, path: "/api/secrets", session: true, want: "alice@example.com"},
		{name: "read with a session", method: http.MethodPost, path: "/api/secrets/abc/read", session: true, want: "alice@example.com"},
		{name: "read without a session stays anonymous", method: http.MethodPost, path: "/api/secrets/abc/read", session: false, want: ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			var seen bool
			next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				seen = true
				got = audit.ActorFromContext(r.Context())
			})
			req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil)
			if tt.session {
				req.AddCookie(cookie)
			}
			h.Middleware(next).ServeHTTP(httptest.NewRecorder(), req)
			if !seen {
				t.Fatal("the middleware blocked the request")
			}
			if got != tt.want {
				t.Errorf("actor = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSessionActor checks the actor rule: the email wins, the GitHub login is
// the fallback, and an empty session has no actor at all.
func TestSessionActor(t *testing.T) {
	tests := []struct {
		name string
		sess Session
		want string
	}{
		{name: "email", sess: Session{Email: "a@b.c", Login: "a"}, want: "a@b.c"},
		{name: "login only", sess: Session{Login: "alice"}, want: "alice"},
		{name: "nothing", sess: Session{}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.sess.Actor(); got != tt.want {
				t.Errorf("Actor() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSessionLoginRoundTrip checks the GitHub login survives the Valkey wire
// format, so an audit event after a restart still names the user.
func TestSessionLoginRoundTrip(t *testing.T) {
	want := Session{Subject: "1001", Login: "alice", Created: time.Now().UTC(), LastSeen: time.Now().UTC()}
	encoded, err := marshalSession(want)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got, err := unmarshalSession(encoded)
	if err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Login != want.Login || got.Subject != want.Subject {
		t.Errorf("got = %+v, want %+v", got, want)
	}
}
