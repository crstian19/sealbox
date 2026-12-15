package secret

// The API shape of the global stored-bytes cap (§9 SEALBOX_MAX_STORED_BYTES):
// a reservation the cap cannot hold answers the uniform 429 every limit
// answers, with the same bytes, before anything is stored.

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// capServer builds the secret stack with the file limits and a store the test
// controls, so a cap or a limiter can be the reason a reservation fails.
func capServer(t *testing.T, st store.Store, rl ratelimit.Limiter, rlCfg RateLimitConfig) http.Handler {
	t.Helper()
	r := chi.NewRouter()
	r.Route("/api", func(api chi.Router) {
		api.Use(WithClientIP(rlCfg.TrustedProxies))
		hc := huma.DefaultConfig("sealbox", "test")
		hc.OpenAPIPath = "/openapi"
		hc.DocsPath = ""
		hc.SchemasPath = ""
		hc.CreateHooks = nil
		Register(humachi.New(api, hc), st, nil, fileConfig(), rl, rlCfg)
	})
	return r
}

// TestStoredBytesCapIsUniform429 pins that a reservation refused by the global
// stored-bytes cap answers the same 429 bytes as every other limit: the body
// says nothing about the store and the id it would have created never exists.
func TestStoredBytesCapIsUniform429(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}

	// The cap holds exactly one secret with one minimum-size file.
	capBytes := uint64(quotaUnit) //nolint:gosec // a positive size
	st := store.NewMemoryWithStoredBytes(clk, store.NewStoredBytes(capBytes))
	capped := capServer(t, st, nil, RateLimitConfig{})
	body := func() string {
		return fmt.Sprintf(`{"files":[{"file_id":%q,"padded_size":%d}]}`, encode(randomID()), paddedUnit)
	}
	if rec := do(capped, http.MethodPost, "/api/secrets", strings.NewReader(body()), nil); rec.Code != http.StatusOK {
		t.Fatalf("reservation at the cap: %d, body %s", rec.Code, rec.Body.String())
	}
	over := do(capped, http.MethodPost, "/api/secrets", strings.NewReader(body()), nil)
	assert429(t, over)

	// The same bytes a plain rate limit answers: one create per IP.
	limited := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{CreatePerIP: 1})
	if rec := do(limited, http.MethodPost, "/api/secrets", strings.NewReader(`{}`), nil); rec.Code != http.StatusOK {
		t.Fatalf("first reservation: %d, body %s", rec.Code, rec.Body.String())
	}
	limit := do(limited, http.MethodPost, "/api/secrets", strings.NewReader(`{}`), nil)
	assert429(t, limit)

	if over.Body.String() != limit.Body.String() || over.Header().Get("Content-Type") != limit.Header().Get("Content-Type") {
		t.Fatalf("cap 429 differs from limit 429:\ncap:   %s\nlimit: %s", over.Body.String(), limit.Body.String())
	}
}

// TestStoredBytesCapCountsTextSecrets pins that a secret without files takes
// its envelope from the global cap, and gives it back when it is burned.
func TestStoredBytesCapCountsTextSecrets(t *testing.T) {
	clk := quotaClock()
	room := uint64(MaxEnvelopeBytes(fileConfig().MaxTextBytes, fileConfig().MaxFiles)) //nolint:gosec // a positive size
	h := capServer(t, store.NewMemoryWithStoredBytes(clk, store.NewStoredBytes(room)), nil, RateLimitConfig{})

	sec := setupReady(t, clk, h, 1)
	assert429(t, do(h, http.MethodPost, "/api/secrets", strings.NewReader(`{}`), nil))
	if rec := do(h, http.MethodDelete, "/api/secrets/"+encode(sec.id), nil,
		map[string]string{"Authorization": "Sealbox " + encode(sec.manageToken)}); rec.Code != http.StatusNoContent {
		t.Fatalf("burn: %d", rec.Code)
	}
	setupReady(t, clk, h, 1)
}
