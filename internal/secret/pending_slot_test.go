package secret

// The pending slot of a creation (§9) is held only by a record that exists: an
// invalid request never takes one, and every refusal after it was taken gives
// it back. Otherwise a few refused requests lock an address, and everyone
// behind the same NAT, out of creating for the pending window.

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// flakyStore refuses the next failures reservations with err.
type flakyStore struct {
	store.Store
	failures int
	err      error
}

func (s *flakyStore) Reserve(ctx context.Context, r store.Reservation) (store.Reserved, error) {
	if s.failures > 0 {
		s.failures--
		return store.Reserved{}, s.err
	}
	return s.Store.Reserve(ctx, r)
}

// flakyRequestStore is flakyStore for the request flow.
type flakyRequestStore struct {
	store.RequestStore
	failures int
	err      error
}

func (s *flakyRequestStore) ReserveRequest(ctx context.Context) (store.RequestReserved, error) {
	if s.failures > 0 {
		s.failures--
		return store.RequestReserved{}, s.err
	}
	return s.RequestStore.ReserveRequest(ctx)
}

func TestInvalidCreateTakesNoPendingSlot(t *testing.T) {
	clk := quotaClock()
	h := quotaSecretServer(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{CreatePerIP: 1, PendingPerIP: 1})

	for name, body := range map[string]string{
		"views":               `{"views":100000}`,
		"expiry":              `{"expiry_seconds":-1}`,
		"max failed attempts": `{"max_failed_attempts":99}`,
		"files":               `{"files":[{"file_id":"x","padded_size":1}]}`,
	} {
		if rec := doFrom(h, "198.51.100.1", http.MethodPost, "/api/secrets", body, nil); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400; body %s", name, rec.Code, rec.Body.String())
		}
	}
	if rec := doFrom(h, "198.51.100.1", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("valid create after invalid ones: status %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestRefusedCreateReleasesPendingSlot(t *testing.T) {
	const ip = "198.51.100.1"

	t.Run("byte budget", func(t *testing.T) {
		clk := quotaClock()
		h := quotaSecretServer(t, clk, ratelimit.NewMemLimiter(clk, 0),
			RateLimitConfig{PendingPerIP: 1, UploadBytesPerIPPerHour: 1 << 20})
		for range 3 {
			assert429(t, reserveWithFile(h, ip, 2<<20))
		}
		if rec := doFrom(h, ip, http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("create after refusals: status %d, body %s", rec.Code, rec.Body.String())
		}
	})

	for name, tc := range map[string]struct {
		err  error
		code int
	}{
		"stored-bytes cap": {store.ErrStoredBytesFull, http.StatusTooManyRequests},
		"store fault":      {errors.New("down"), http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			clk := quotaClock()
			st := &flakyStore{Store: store.NewMemory(clk), failures: 3, err: tc.err}
			reqs := &flakyRequestStore{RequestStore: store.NewRequestMemory(clk), failures: 3, err: tc.err}
			h := bothFlowsServer(st, reqs, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{PendingPerIP: 1})
			for i, path := range []string{"/api/secrets", "/api/requests"} {
				addr := []string{ip, "198.51.100.2"}[i]
				for range 3 {
					if rec := doFrom(h, addr, http.MethodPost, path, `{}`, nil); rec.Code != tc.code {
						t.Fatalf("%s: status %d, want %d", path, rec.Code, tc.code)
					}
				}
				if rec := doFrom(h, addr, http.MethodPost, path, `{}`, nil); rec.Code != http.StatusOK {
					t.Fatalf("%s after refusals: status %d, body %s", path, rec.Code, rec.Body.String())
				}
				// The record that exists does hold the slot.
				assert429(t, doFrom(h, addr, http.MethodPost, path, `{}`, nil))
			}
		})
	}
}
