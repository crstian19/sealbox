package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/store"
)

// recordRoutes is every route that names a secret or a request, with a fresh
// random-looking id and token per call.
var recordRoutes = []struct{ method, path string }{
	{http.MethodPost, "/api/secrets/%s/read"},
	{http.MethodGet, "/api/secrets/%s/meta"},
	{http.MethodGet, "/api/secrets/%s/status"},
	{http.MethodGet, "/api/secrets/%s/envelope"},
	{http.MethodDelete, "/api/secrets/%s"},
	{http.MethodPut, "/api/secrets/%s"},
	{http.MethodGet, "/api/secrets/%s/files/AAAAAAAAAAAAAAAAAAAAAA"},
	{http.MethodPut, "/api/secrets/%s/files/AAAAAAAAAAAAAAAAAAAAAA"},
	{http.MethodGet, "/api/requests/%s"},
	{http.MethodPut, "/api/requests/%s"},
	{http.MethodPost, "/api/requests/%s/read"},
	{http.MethodPut, "/api/requests/%s/response"},
	{http.MethodPost, "/api/requests/%s/response"},
	{http.MethodGet, "/api/requests/%s/response/meta"},
	{http.MethodPut, "/api/requests/%s/response/complete"},
	{http.MethodGet, "/api/requests/%s/response/files/AAAAAAAAAAAAAAAAAAAAAA"},
	{http.MethodPut, "/api/requests/%s/response/files/AAAAAAAAAAAAAAAAAAAAAA"},
}

// callsHandler builds the production stack with both flows behind rl.
func callsHandler(t *testing.T, rl ratelimit.Limiter, rlCfg secret.RateLimitConfig) http.Handler {
	t.Helper()
	clk := &secretTestClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return New(Deps{
		Logger:          slog.New(slog.NewJSONHandler(io.Discard, nil)),
		SPA:             spaStub,
		Store:           store.NewMemory(clk),
		SecretConfig:    &secretTestConfig,
		RequestStore:    store.NewRequestMemory(clk),
		RequestConfig:   &secret.RequestConfig{MaxTextBytes: 65536, MaxTTL: 30 * 24 * time.Hour},
		BlobStore:       fsblob.New(t.TempDir()),
		RateLimiter:     rl,
		RateLimitConfig: rlCfg,
	}).Public
}

// callRoute calls route i of recordRoutes with an id and a token nobody used
// before.
func callRoute(t *testing.T, h http.Handler, ip string, i, n int) *httptest.ResponseRecorder {
	t.Helper()
	rt := recordRoutes[i%len(recordRoutes)]
	id := fmt.Sprintf("%021dA", n)
	req := httptest.NewRequestWithContext(t.Context(), rt.method, fmt.Sprintf(rt.path, id), strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Sealbox "+fmt.Sprintf("%042dA", n))
	req.RemoteAddr = ip + ":40000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestCallsLimitBoundsCounterKeys pins the order of the limits: a client that
// sends a new id and token every time is stopped on every route, and once it is
// stopped no counter named after what it sent is created.
func TestCallsLimitBoundsCounterKeys(t *testing.T) {
	clk := &secretTestClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rl := ratelimit.NewMemLimiter(clk, 0)
	h := callsHandler(t, rl, secret.RateLimitConfig{
		CallsPerMinute: 20, ReadPerMinute: 10, FailedReadsPerMinute: 5, FailedReadsPerIDPerMinute: 50, MetaPerMinute: 60,
	})

	for n := range 20 {
		if rec := callRoute(t, h, "198.51.100.1", n, n); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("call %d of 20 was refused", n)
		}
	}
	keys := rl.Len()
	var first string
	for i := range recordRoutes {
		rec := callRoute(t, h, "198.51.100.1", i, 1000+i)
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("%s %s over the limit: status %d, Retry-After %q", recordRoutes[i].method, recordRoutes[i].path, rec.Code, rec.Header().Get("Retry-After"))
		}
		if first == "" {
			first = rec.Body.String()
		}
		if rec.Body.String() != first {
			t.Fatalf("%s: 429 body %q, want %q", recordRoutes[i].path, rec.Body.String(), first)
		}
	}
	if got := rl.Len(); got != keys {
		t.Fatalf("refused calls created %d counter keys", got-keys)
	}
	// Another address has its own budget.
	if rec := callRoute(t, h, "198.51.100.2", 0, 5000); rec.Code != http.StatusNotFound {
		t.Fatalf("other address: status %d, want 404", rec.Code)
	}
	// Pages that name no record stay open.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/limits", nil)
	req.RemoteAddr = "198.51.100.1:40000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("limits: status %d, want 200", rec.Code)
	}
}

// TestCallsLimitSameBytes compares the refusals written before routing with the
// ones a handler returns: status, body and content type must be identical.
func TestCallsLimitSameBytes(t *testing.T) {
	clk := &secretTestClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	const metaRoute = 1
	second := func(rl ratelimit.Limiter, rlCfg secret.RateLimitConfig) *httptest.ResponseRecorder {
		h := callsHandler(t, rl, rlCfg)
		callRoute(t, h, "198.51.100.1", metaRoute, 1)
		return callRoute(t, h, "198.51.100.1", metaRoute, 2)
	}
	fault := faultyLimiter{errors.New("down")}
	for name, pair := range map[string][2]*httptest.ResponseRecorder{
		"429": {
			second(ratelimit.NewMemLimiter(clk, 0), secret.RateLimitConfig{CallsPerMinute: 1}),
			second(ratelimit.NewMemLimiter(clk, 0), secret.RateLimitConfig{MetaPerMinute: 1}),
		},
		"503": {
			second(fault, secret.RateLimitConfig{CallsPerMinute: 1}),
			second(fault, secret.RateLimitConfig{MetaPerMinute: 1}),
		},
	} {
		got, want := pair[0], pair[1]
		if fmt.Sprint(want.Code) != name {
			t.Fatalf("%s setup: status %d", name, want.Code)
		}
		if got.Code != want.Code || got.Body.String() != want.Body.String() ||
			got.Header().Get("Content-Type") != want.Header().Get("Content-Type") ||
			got.Header().Get("Retry-After") != want.Header().Get("Retry-After") ||
			got.Header().Get("Cache-Control") != want.Header().Get("Cache-Control") {
			t.Fatalf("%s differs:\ncalls: %d %v %q\nmeta:  %d %v %q", name,
				got.Code, got.Header(), got.Body.String(), want.Code, want.Header(), want.Body.String())
		}
	}
}

// faultyLimiter fails the read-side count, like a Valkey that went away.
type faultyLimiter struct{ err error }

func (f faultyLimiter) Allow(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

func (f faultyLimiter) AllowRead(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

func (f faultyLimiter) Peek(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

func (f faultyLimiter) Hit(context.Context, string, time.Duration) error { return f.err }

func (f faultyLimiter) Acquire(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

func (f faultyLimiter) Release(context.Context, string) error { return f.err }

func (f faultyLimiter) Spend(context.Context, string, int64, int64, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

// TestCallsLimitIsNeverExempt keeps the exemption list away from this limit: an
// exempt address could otherwise create counters without end.
func TestCallsLimitIsNeverExempt(t *testing.T) {
	clk := &secretTestClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	exempt, err := ratelimit.ParsePrefixes("10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	h := callsHandler(t, ratelimit.NewMemLimiter(clk, 0), secret.RateLimitConfig{CallsPerMinute: 2, RateLimitExempt: exempt})
	for n := range 2 {
		if rec := callRoute(t, h, "10.1.2.3", 0, n); rec.Code != http.StatusNotFound {
			t.Fatalf("call %d: status %d", n, rec.Code)
		}
	}
	if rec := callRoute(t, h, "10.1.2.3", 0, 3); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("exempt address over the limit: status %d, want 429", rec.Code)
	}
}

func (f faultyLimiter) Hold(context.Context, string, string, int64, int64, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}

func (f faultyLimiter) Drop(context.Context, string, string) error { return f.err }

func (f faultyLimiter) Draw(context.Context, string, int64, int64, time.Duration) (bool, time.Duration, error) {
	return false, 0, f.err
}
