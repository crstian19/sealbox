package auth

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// prefixes parses a CIDR list for a table test.
func prefixes(t *testing.T, cidrs ...string) []netip.Prefix {
	t.Helper()
	out := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		p, err := netip.ParsePrefix(c)
		if err != nil {
			t.Fatalf("ParsePrefix(%q): %v", c, err)
		}
		out[i] = p.Masked()
	}
	return out
}

// remoteAddr builds the RemoteAddr of a test request, bracketing IPv6.
func remoteAddr(ip string) string {
	if strings.Contains(ip, ":") {
		return "[" + ip + "]:40000"
	}
	return ip + ":40000"
}

// guardServer mounts the creation-network gate over a handler that answers
// 200, so a test only has to look at the status code.
func guardServer(allowed, trusted []netip.Prefix) http.Handler {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	return CreateNetworkGuard(allowed, trusted)(ok)
}

// TestCreateNetworkGuard is the create gate of spec §5: inside the ranges
// creation passes, outside it answers the 403 problem+json, the client address
// resolution is the one of the rate limits, and nothing else is gated.
func TestCreateNetworkGuard(t *testing.T) {
	office := prefixes(t, "10.0.0.0/8", "2001:db8:100::/48")
	proxy := prefixes(t, "192.0.2.10/32")

	tests := []struct {
		name    string
		method  string
		path    string
		peer    string
		xff     string
		want    int
		wantHas string // substring the 403 body must carry
	}{
		// Inside and outside the allowed ranges.
		{"POST /api/secrets inside IPv4", http.MethodPost, "/api/secrets", "10.1.2.3", "", http.StatusOK, ""},
		{"POST /api/secrets outside IPv4", http.MethodPost, "/api/secrets", "203.0.113.7", "", http.StatusForbidden, "restricted"},
		{"POST /api/requests inside IPv4", http.MethodPost, "/api/requests", "10.1.2.3", "", http.StatusOK, ""},
		{"POST /api/requests outside IPv4", http.MethodPost, "/api/requests", "203.0.113.7", "", http.StatusForbidden, "restricted"},
		{"PUT completion inside", http.MethodPut, "/api/secrets/abc123", "10.9.9.9", "", http.StatusOK, ""},
		{"PUT completion outside", http.MethodPut, "/api/secrets/abc123", "203.0.113.7", "", http.StatusForbidden, "restricted"},
		{"PUT request completion outside", http.MethodPut, "/api/requests/abc123", "203.0.113.7", "", http.StatusForbidden, "restricted"},

		// IPv6 clients are matched as addresses, not as one grouped bucket.
		{"IPv6 inside", http.MethodPost, "/api/secrets", "2001:db8:100::5", "", http.StatusOK, ""},
		{"IPv6 outside", http.MethodPost, "/api/secrets", "2001:db8:200::5", "", http.StatusForbidden, "restricted"},

		// X-Forwarded-For counts only from a trusted proxy.
		{"trusted proxy, client inside", http.MethodPost, "/api/secrets", "192.0.2.10", "10.4.5.6", http.StatusOK, ""},
		{"trusted proxy, client outside", http.MethodPost, "/api/secrets", "192.0.2.10", "203.0.113.7", http.StatusForbidden, "restricted"},
		{"trusted proxy, IPv6 client inside", http.MethodPost, "/api/secrets", "192.0.2.10", "2001:db8:100::9", http.StatusOK, ""},

		// An untrusted peer cannot bypass the gate by spoofing the header.
		{"untrusted spoofed XFF", http.MethodPost, "/api/secrets", "203.0.113.7", "10.1.2.3", http.StatusForbidden, "restricted"},
		{"untrusted spoofed XFF chain", http.MethodPost, "/api/secrets", "203.0.113.7", "203.0.113.7, 10.1.2.3", http.StatusForbidden, "restricted"},
		// A malformed entry stops the walk and keeps the peer address.
		{"trusted proxy with malformed XFF", http.MethodPost, "/api/secrets", "192.0.2.10", "10.1.2.3, not-an-ip", http.StatusForbidden, "restricted"},

		// A client that sends its own line before the proxy's is still resolved
		// from the line the proxy wrote.
		{"trusted proxy with a second XFF line", http.MethodPost, "/api/secrets", "192.0.2.10", "10.1.2.3\n203.0.113.7", http.StatusForbidden, "restricted"},

		// Reading, responding, managing and burning are never gated: a
		// recipient outside the office must still open the link.
		{"meta outside", http.MethodGet, "/api/secrets/abc123/meta", "203.0.113.7", "", http.StatusOK, ""},
		{"read outside", http.MethodPost, "/api/secrets/abc123/read", "203.0.113.7", "", http.StatusOK, ""},
		{"envelope outside", http.MethodGet, "/api/secrets/abc123/envelope", "203.0.113.7", "", http.StatusOK, ""},
		{"status outside", http.MethodGet, "/api/secrets/abc123/status", "203.0.113.7", "", http.StatusOK, ""},
		{"burn outside", http.MethodDelete, "/api/secrets/abc123", "203.0.113.7", "", http.StatusOK, ""},
		{"request key outside", http.MethodGet, "/api/requests/abc123", "203.0.113.7", "", http.StatusOK, ""},
		{"request read outside", http.MethodPost, "/api/requests/abc123/read", "203.0.113.7", "", http.StatusOK, ""},
		{"request respond outside", http.MethodPut, "/api/requests/abc123/response", "203.0.113.7", "", http.StatusOK, ""},
		{"limits outside", http.MethodGet, "/api/limits", "203.0.113.7", "", http.StatusOK, ""},
		{"health outside", http.MethodGet, "/healthz", "203.0.113.7", "", http.StatusOK, ""},
	}

	h := guardServer(office, proxy)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil)
			req.RemoteAddr = remoteAddr(tt.peer)
			if tt.xff != "" {
				for line := range strings.SplitSeq(tt.xff, "\n") {
					req.Header.Add("X-Forwarded-For", line)
				}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Fatalf("%s %s from %s (xff %q): status = %d, want %d; body = %s",
					tt.method, tt.path, tt.peer, tt.xff, rec.Code, tt.want, rec.Body.String())
			}
			if tt.want != http.StatusForbidden {
				return
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
				t.Errorf("Content-Type = %q, want application/problem+json", ct)
			}
			var body struct {
				Title  string `json:"title"`
				Status int    `json:"status"`
				Detail string `json:"detail"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("403 body is not JSON: %v (%s)", err, rec.Body.String())
			}
			if body.Status != http.StatusForbidden || body.Title != "Forbidden" {
				t.Errorf("403 body = %+v, want status 403 and title Forbidden", body)
			}
			if !bytes.Contains([]byte(body.Detail), []byte(tt.wantHas)) {
				t.Errorf("403 detail = %q, want it to mention %q", body.Detail, tt.wantHas)
			}
			// The ranges are never sent to the client.
			for _, leak := range []string{"10.0.0.0/8", "2001:db8:100::", "192.0.2.10"} {
				if bytes.Contains(rec.Body.Bytes(), []byte(leak)) {
					t.Errorf("403 body leaks the range %q: %s", leak, rec.Body.String())
				}
			}
		})
	}
}

// TestCreateNetworkGuardEmptyAllowsAll checks the default: an instance that
// does not set SEALBOX_CREATE_ALLOWED_CIDRS lets every client create, and the
// middleware is the identity function.
func TestCreateNetworkGuardEmptyAllowsAll(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	guarded := CreateNetworkGuard(nil, nil)(next)
	if guarded == nil {
		t.Fatal("CreateNetworkGuard(nil) returned nil")
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", nil)
	req.RemoteAddr = remoteAddr("203.0.113.7")
	rec := httptest.NewRecorder()
	guarded.ServeHTTP(rec, req)
	if rec.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want the wrapped handler's %d", rec.Code, http.StatusTeapot)
	}
}

// TestCreateNetworkGuardAndLoginBothRequired checks that the two creation
// gates combine (spec §5): inside the ranges without a session is 401, outside
// the ranges with a valid session is 403, and only both together create.
func TestCreateNetworkGuardAndLoginBothRequired(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	sessions := NewMemStore(12*time.Hour, 0, time.Now)
	a := &Auth{Mode: "oidc", SessionStore: sessions, SessionKey: key}
	h := NewHandlers(a, nil, nil)

	sessionID, err := sessions.Create(Session{Subject: "alice", Email: "alice@example.com", Created: time.Now(), LastSeen: time.Now()})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	// The cookie the browser would send back.
	cookieRec := httptest.NewRecorder()
	setSessionCookie(cookieRec, a.sessionKey(), sessionID, true)
	cookie := cookieRec.Result().Cookies()[0]

	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	// Same order as server.New: network gate first, then the login gate.
	handler := CreateNetworkGuard(prefixes(t, "10.0.0.0/8"), nil)(h.Middleware(ok))

	tests := []struct {
		name    string
		peer    string
		session bool
		want    int
	}{
		{"inside with a session", "10.1.2.3", true, http.StatusOK},
		{"inside without a session", "10.1.2.3", false, http.StatusUnauthorized},
		{"outside with a session", "203.0.113.7", true, http.StatusForbidden},
		{"outside without a session", "203.0.113.7", false, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", nil)
			req.RemoteAddr = remoteAddr(tt.peer)
			if tt.session {
				req.AddCookie(cookie)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}
