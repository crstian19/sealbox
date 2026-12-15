package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

// fakeIssuer serves only the OIDC discovery document and counts how often it
// is fetched. failFirst makes the first n fetches answer 503.
func fakeIssuer(t *testing.T, failFirst int32) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		if n := hits.Add(1); n <= failFirst {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 srv.URL,
			"authorization_endpoint": srv.URL + "/authorize",
			"token_endpoint":         srv.URL + "/token",
			"jwks_uri":               srv.URL + "/keys",
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// TestOIDCProviderConcurrentFirstLogins asserts that many first logins at once
// share one discovered provider without a data race (run with -race: the old
// code wrote a plain map from every request and could crash the server).
func TestOIDCProviderConcurrentFirstLogins(t *testing.T) {
	srv, hits := fakeIssuer(t, 0)
	h := NewHandlers(&Auth{Mode: "oidc", OidcIssuer: srv.URL, Dev: true}, nil, nil)

	const logins = 32
	var wg sync.WaitGroup
	got := make([]any, logins)
	for i := range logins {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := h.oidcProvider(t.Context())
			if err != nil {
				t.Errorf("login %d: %v", i, err)
				return
			}
			got[i] = p
		}()
	}
	wg.Wait()
	for i := 1; i < logins; i++ {
		if got[i] != got[0] {
			t.Fatalf("login %d got a different provider", i)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("discovery fetched %d times, want 1", n)
	}
}

// TestOIDCProviderRetriesAfterFailure asserts that a failed discovery (issuer
// down at the first login) is not cached: the next login discovers again.
func TestOIDCProviderRetriesAfterFailure(t *testing.T) {
	srv, hits := fakeIssuer(t, 1)
	h := NewHandlers(&Auth{Mode: "oidc", OidcIssuer: srv.URL, Dev: true}, nil, nil)

	if _, err := h.oidcProvider(t.Context()); err == nil {
		t.Fatal("first discovery should fail while the issuer is down")
	}
	if _, err := h.oidcProvider(t.Context()); err != nil {
		t.Fatalf("second discovery should succeed: %v", err)
	}
	if n := hits.Load(); n != 2 {
		t.Fatalf("discovery fetched %d times, want 2", n)
	}
}
