package cli

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestCreationNeedsTheWebLogin maps the 401 of an instance with auth on to a
// clear message: the CLI does not sign in (§5).
func TestCreationNeedsTheWebLogin(t *testing.T) {
	e := stubServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"status":401,"title":"Unauthorized","detail":"sign in first"}`)
	})
	for _, args := range [][]string{
		{"share", "--server", e.server.URL, "--text", "blocked"},
		{"request", "--server", e.server.URL},
	} {
		res := e.run("", args...)
		if !errors.Is(res.err, errLoginRequired) {
			t.Fatalf("%s error = %v, want the login-required error", args[0], res.err)
		}
		if !strings.Contains(res.err.Error(), "web UI") {
			t.Fatalf("error = %q, want it to point at the web UI", res.err)
		}
	}
}

// TestAPIErrorCarriesTheServerDetail keeps a validation message useful (the
// server never echoes secret data) and a broken server harmless.
func TestAPIErrorCarriesTheServerDetail(t *testing.T) {
	e := stubServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"status":400,"title":"Bad Request","detail":"views must be between 1 and 100"}`)
	})
	res := e.run("", "share", "--server", e.server.URL, "--text", "x")
	if res.err == nil || !strings.Contains(res.err.Error(), "views must be between 1 and 100") {
		t.Fatalf("error = %v, want the server detail", res.err)
	}

	// A detail far longer than a terminal is capped.
	e = stubServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"detail":"`+strings.Repeat("x", 4096)+`"}`)
	})
	res = e.run("", "share", "--server", e.server.URL, "--text", "x")
	if res.err == nil || len(res.err.Error()) > maxDetailLen+64 {
		t.Fatalf("error length = %d, want it capped", len(res.err.Error()))
	}
}

// TestResponseSizeCap refuses a body larger than the cap instead of buffering
// whatever a hostile server sends.
func TestResponseSizeCap(t *testing.T) {
	e := stubServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pad":"`))
		chunk := strings.Repeat("a", 64<<10)
		for i := 0; i < 20; i++ {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
	})
	res := e.run("", "share", "--server", e.server.URL, "--text", "x")
	if res.err == nil || !strings.Contains(res.err.Error(), "larger than") {
		t.Fatalf("error = %v, want the size cap", res.err)
	}
}

// TestNoCrossHostRedirect keeps the Authorization header on the server the
// user named.
func TestNoCrossHostRedirect(t *testing.T) {
	var reached atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached.Add(1)
	}))
	t.Cleanup(other.Close)

	e := stubServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/api/limits", http.StatusTemporaryRedirect)
	})
	res := e.run("", "share", "--server", e.server.URL, "--text", "x")
	if res.err == nil {
		t.Fatal("a cross-host redirect was followed")
	}
	if !strings.Contains(res.err.Error(), "redirect") {
		t.Fatalf("error = %q, want it to name the redirect", res.err)
	}
	if reached.Load() != 0 {
		t.Fatal("the request reached the redirect target")
	}
}

// TestNetworkErrorHidesTheID strips the URL from a transport error: the path
// carries the secret id and errors end up in bug reports.
func TestNetworkErrorHidesTheID(t *testing.T) {
	e := newTestEnv(t)
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	dead.Close()

	link := dead.URL + "/s/" + zerosID() + "#1." + b64u(make([]byte, 32))
	res := e.run("", "open", link)
	if res.err == nil {
		t.Fatal("open against a closed server succeeded")
	}
	if !strings.Contains(res.err.Error(), "cannot reach") {
		t.Fatalf("error = %q, want the connection failure", res.err)
	}
	if strings.Contains(res.err.Error(), zerosID()) {
		t.Fatalf("error = %q, want it to omit the secret id", res.err)
	}
}

// TestHTTPClientTimeoutsAndRedirects pins the transport limits.
func TestHTTPClientTimeoutsAndRedirects(t *testing.T) {
	c := newHTTPClient()
	if c.Timeout <= 0 {
		t.Fatal("the HTTP client has no total timeout")
	}
	if c.CheckRedirect == nil {
		t.Fatal("the HTTP client has no redirect policy")
	}
}

// TestRateLimitedMentionsTheRetry makes the 429 actionable.
func TestRateLimitedMentionsTheRetry(t *testing.T) {
	e := stubServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	res := e.run("", "share", "--server", e.server.URL, "--text", "x")
	var rl rateLimitedError
	if !errors.As(res.err, &rl) {
		t.Fatalf("error = %v, want the rate-limited error", res.err)
	}
	if rl.retryAfter.Seconds() != 30 {
		t.Fatalf("retryAfter = %v, want 30s", rl.retryAfter)
	}
	if !strings.Contains(res.err.Error(), "30s") {
		t.Fatalf("error = %q, want the retry delay", res.err)
	}
}
