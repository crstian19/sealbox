//go:build integration

package secret

// The rate limits with the production limiter: the counters live in the same
// Valkey as the store, so two servers behind one address share one count, the
// 429 keeps saying nothing about whether an id exists, and a Valkey that went
// away answers the uniform 503 instead of letting the request through
//.

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crstian19/sealbox/internal/ratelimit/valkeylimit"
	"github.com/crstian19/sealbox/internal/store"
)

// TestValkeyLimiterSharesCountsAcrossServers is the replica case through the
// HTTP API: the same client, split over two servers that share one Valkey,
// gets the limit once.
func TestValkeyLimiterSharesCountsAcrossServers(t *testing.T) {
	client := newQuotaValkey(t)
	clk := quotaClock()
	rlCfg := RateLimitConfig{CreatePerIP: 3}

	a := bothFlowsServer(store.NewMemory(clk), nil, valkeylimit.New(client, clk), rlCfg)
	b := bothFlowsServer(store.NewMemory(clk), nil, valkeylimit.New(client, clk), rlCfg)

	// Two creates land on the first server, one on the second: three, the
	// limit for both together.
	for i := range 2 {
		if rec := doFrom(a, "198.51.100.60", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("create %d on the first server: %d, want 200; body %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if rec := doFrom(b, "198.51.100.60", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("third create on the second server: %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	// The fourth is over the limit whichever server takes it.
	assert429(t, doFrom(b, "198.51.100.60", http.MethodPost, "/api/secrets", `{}`, nil))
	assert429(t, doFrom(a, "198.51.100.60", http.MethodPost, "/api/secrets", `{}`, nil))
}

// TestValkeyLimiter429ByteIdentical checks that the Valkey limiter keeps the
// 429 uniform: an existing id and an unknown one answer the same bytes, so a
// limit never reveals whether a secret exists (§9).
func TestValkeyLimiter429ByteIdentical(t *testing.T) {
	client := newQuotaValkey(t)
	clk := quotaClock()
	h := testServerWithLimiter(t, clk, valkeylimit.New(client, clk), RateLimitConfig{FailedReadsPerMinute: 1})
	sec := setupReady(t, clk, h, 1)
	bad := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	lockAndRead := func(id []byte) *httptest.ResponseRecorder {
		path := "/api/secrets/" + encode(id) + "/read"
		doFrom(h, "198.51.100.61", http.MethodPost, path, "", bad)
		return doFrom(h, "198.51.100.61", http.MethodPost, path, "", bad)
	}
	a, b := lockAndRead(sec.id), lockAndRead(randomID())
	assert429(t, a)
	assert429(t, b)
	if a.Body.String() != b.Body.String() || a.Header().Get("Content-Type") != b.Header().Get("Content-Type") {
		t.Fatalf("429 differs:\nexisting: %s\nunknown:  %s", a.Body.String(), b.Body.String())
	}
}

// TestValkeyLimiterIDCeilingNeverBlocksTheRightToken is the review item M2 case
// on the production limiter: the per-id counter lives in Valkey, and it is
// counted with Hit and peeked only after the store answered not found, so the
// right token still reads while the ceiling is full.
func TestValkeyLimiterIDCeilingNeverBlocksTheRightToken(t *testing.T) {
	client := newQuotaValkey(t)
	clk := quotaClock()
	h := testServerWithLimiter(t, clk, valkeylimit.New(client, clk), ceilingLimits)
	sec := setupReady(t, clk, h, 2)
	good := map[string]string{"Authorization": "Sealbox " + encode(sec.readToken)}
	bad := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	path := "/api/secrets/" + encode(sec.id) + "/read"

	fillIDCeiling(t, h, http.MethodPost, path, bad)
	assert429(t, doFrom(h, "198.51.100.64", http.MethodPost, path, "", bad))
	if rec := doFrom(h, "198.51.100.65", http.MethodPost, path, "", good); rec.Code != http.StatusOK {
		t.Fatalf("recipient read with the per-id ceiling full: %d, want 200; body %s", rec.Code, rec.Body.String())
	}
}

// TestValkeyLimiterFaultIs503 closes the client, so every limit check fails
// the way a down Valkey does: the request answers the same 503 as a store
// fault, never a 429 and never a pass.
func TestValkeyLimiterFaultIs503(t *testing.T) {
	client := newQuotaValkey(t)
	clk := quotaClock()
	h := quotaSecretServer(t, clk, valkeylimit.New(client, clk), RateLimitConfig{CreatePerIP: 5})
	client.Close()

	down := doFrom(h, "198.51.100.62", http.MethodPost, "/api/secrets", `{}`, nil)
	if down.Code != http.StatusServiceUnavailable {
		t.Fatalf("create with Valkey down: %d, want 503; body %s", down.Code, down.Body.String())
	}
	if down.Header().Get("Retry-After") != "" {
		t.Error("a 503 carries Retry-After, only a 429 may")
	}

	storeFault := testServerWithStore(t, &faultStore{Store: store.NewMemory(clk), err: errors.New("disk on fire")}, clk, defaultTestConfig)
	want := do(storeFault, http.MethodPost, "/api/secrets", strings.NewReader(`{"views":1}`), nil)
	if want.Code != http.StatusServiceUnavailable {
		t.Fatalf("store fault: %d, want 503", want.Code)
	}
	if down.Body.String() != want.Body.String() {
		t.Fatalf("limiter fault body %s, want the store-fault body %s", down.Body.String(), want.Body.String())
	}
}
