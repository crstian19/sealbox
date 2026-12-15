package auth

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLoginHTTPClientMaxRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/hop/"))
		if err != nil {
			http.Error(w, "bad hop", http.StatusBadRequest)
			return
		}
		if n == 0 {
			_, _ = io.WriteString(w, "done")
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/hop/%d", n-1), http.StatusFound)
	}))
	t.Cleanup(srv.Close)

	c := loginHTTPClient(true)
	tests := []struct {
		name    string
		hops    int
		wantErr bool
	}{
		{name: "three redirects are followed", hops: 3, wantErr: false},
		{name: "a fourth redirect is refused", hops: 4, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("%s/hop/%d", srv.URL, tt.hops), nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := c.Do(req)
			if err != nil {
				if !tt.wantErr {
					t.Fatalf("Get: %v", err)
				}
				return
			}
			defer func() { _ = resp.Body.Close() }()
			if tt.wantErr {
				t.Fatalf("status = %d, want a redirect error", resp.StatusCode)
			}
			body, _ := io.ReadAll(resp.Body)
			if string(body) != "done" {
				t.Fatalf("body = %q, want done", body)
			}
		})
	}
}

func TestLoginHTTPClientRefusesCrossHostRedirect(t *testing.T) {
	tests := []struct {
		name   string
		method string
		status int
	}{
		{name: "GET 302", method: http.MethodGet, status: http.StatusFound},
		{name: "POST 307 keeps the body", method: http.MethodPost, status: http.StatusTemporaryRedirect},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var otherHits atomic.Int32
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				otherHits.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(other.Close)

			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, other.URL+"/stolen", tt.status)
			}))
			t.Cleanup(first.Close)

			var body io.Reader
			if tt.method == http.MethodPost {
				body = strings.NewReader("client_secret=top-secret")
			}
			req, err := http.NewRequestWithContext(t.Context(), tt.method, first.URL+"/start", body)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer top-secret")
			resp, err := loginHTTPClient(true).Do(req)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatal("cross-host redirect followed, want a refusal")
			}
			if otherHits.Load() != 0 {
				t.Fatalf("other host got %d requests, want none", otherHits.Load())
			}
			if strings.Contains(err.Error(), "top-secret") {
				t.Fatalf("error leaks the credential: %v", err)
			}
		})
	}
}

func TestLoginHTTPClientHTTPSOnlyOutsideDev(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := loginHTTPClient(false).Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("plain http request outside dev succeeded, want a refusal")
	}
	if hits.Load() != 0 {
		t.Fatalf("plain http server got %d requests outside dev, want none", hits.Load())
	}

	req, err = http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := loginHTTPClient(true).Do(req)
	if err != nil {
		t.Fatalf("plain http request in dev: %v", err)
	}
	_ = resp.Body.Close()
	if hits.Load() != 1 {
		t.Fatalf("plain http server got %d requests in dev, want 1", hits.Load())
	}
}

func TestLoginHTTPClientRedirectSchemeAndHost(t *testing.T) {
	c := loginHTTPClient(false)
	httpsStart := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://issuer.example/start", nil)
	via := []*http.Request{httpsStart}

	tests := []struct {
		name    string
		target  string
		wantErr bool
	}{
		{name: "https same host is allowed", target: "https://issuer.example/next", wantErr: false},
		{name: "http downgrade is refused", target: "http://issuer.example/next", wantErr: true},
		{name: "https another host is refused", target: "https://other.example/next", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.target, nil)
			err := c.CheckRedirect(req, via)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CheckRedirect(%s) error = %v, wantErr %v", tt.target, err, tt.wantErr)
			}
		})
	}
}

// TestVerifyGitHubRefusesCrossHostRedirect checks that the provider HTTP
// client policy is wired into the GitHub API calls.
func TestVerifyGitHubRefusesCrossHostRedirect(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		otherHits.Add(1)
		_, _ = io.WriteString(w, `{"login":"stolen","id":1}`)
	}))
	t.Cleanup(other.Close)

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/user", http.StatusFound)
	}))
	t.Cleanup(api.Close)

	a := &Auth{GitHubAPIURL: api.URL, Dev: true}
	if _, _, _, _, err := a.VerifyGitHub(context.Background(), "gh-token"); err == nil {
		t.Fatal("VerifyGitHub followed a cross-host redirect, want an error")
	}
	if otherHits.Load() != 0 {
		t.Fatalf("other host got %d requests, want none", otherHits.Load())
	}
}

// TestOIDCProviderRefusesPlainHTTPOutsideDev checks that discovery uses the
// same provider client policy.
func TestOIDCProviderRefusesPlainHTTPOutsideDev(t *testing.T) {
	srv, hits := fakeIssuer(t, 0)
	h := NewHandlers(&Auth{Mode: "oidc", OidcIssuer: srv.URL}, nil, nil)
	if _, err := h.oidcProvider(t.Context()); err == nil {
		t.Fatal("oidc discovery over plain http outside dev succeeded, want an error")
	}
	if hits.Load() != 0 {
		t.Fatalf("issuer got %d requests outside dev, want none", hits.Load())
	}
}
