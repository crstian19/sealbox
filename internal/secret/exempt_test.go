package secret

import (
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// exemptPrefixes parses CIDRs for the exemption tests.
func exemptPrefixes(t *testing.T, cidrs ...string) []netip.Prefix {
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

// TestCreateLimitExemptNetwork checks SEALBOX_RATELIMIT_EXEMPT_CIDRS on
// creation (spec §9): a client inside the list skips the per-IP creation
// limit and the pending quota, everyone else keeps them.
func TestCreateLimitExemptNetwork(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rlCfg := RateLimitConfig{
		CreatePerIP:     2,
		PendingPerIP:    100, // high, so only the creation limit can stop a client
		PendingTTL:      store.PendingTTL,
		RateLimitExempt: exemptPrefixes(t, "10.0.0.0/8", "2001:db8::/32"),
	}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), rlCfg)

	// Exempt clients are never limited: more creates than SEALBOX_CREATE_PER_IP
	// all pass, over IPv4 and IPv6.
	for _, ip := range []string{"10.1.2.3", "2001:db8::7"} {
		for i := range 4 {
			if rec := doFrom(h, ip, http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
				t.Fatalf("exempt client %s, create %d = %d, want 200; body %s", ip, i, rec.Code, rec.Body.String())
			}
		}
	}
	// A client outside the list keeps the limit: two creates, then 429.
	for range 2 {
		if rec := doFrom(h, "198.51.100.7", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("outside client create = %d, want 200", rec.Code)
		}
	}
	assert429(t, doFrom(h, "198.51.100.7", http.MethodPost, "/api/secrets", `{}`, nil))
}

// TestCreateExemptSkipsPendingQuota checks the concurrent pending quota, the
// other per-IP limit of creation (§9): an exempt client never fills it.
func TestCreateExemptSkipsPendingQuota(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rlCfg := RateLimitConfig{
		CreatePerIP:     1000,
		PendingPerIP:    1,
		PendingTTL:      store.PendingTTL,
		RateLimitExempt: exemptPrefixes(t, "10.0.0.0/8"),
	}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), rlCfg)

	// A non-exempt client holds the single pending slot after one create.
	if rec := doFrom(h, "198.51.100.8", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("first create: %d", rec.Code)
	}
	assert429(t, doFrom(h, "198.51.100.8", http.MethodPost, "/api/secrets", `{}`, nil))
	// An exempt client ignores the quota entirely.
	for i := range 3 {
		if rec := doFrom(h, "10.9.9.9", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("exempt create %d: %d", i, rec.Code)
		}
	}
}

// TestReadLimitExemptNetwork checks the per-(token, IP) read limit (§9): an
// exempt network reads without a 429, a client outside it does not.
func TestReadLimitExemptNetwork(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rlCfg := RateLimitConfig{
		ReadPerMinute:   2,
		RateLimitExempt: exemptPrefixes(t, "10.0.0.0/8"),
	}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), rlCfg)
	path := "/api/secrets/" + encode(randomID()) + "/read"
	auth := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}

	for range 4 {
		if rec := doFrom(h, "10.1.2.3", http.MethodPost, path, "", auth); rec.Code != http.StatusNotFound {
			t.Fatalf("exempt read = %d, want 404 (the read limit must not stop it)", rec.Code)
		}
	}
	// The same four reads from a non-exempt address trip the limit.
	for range 2 {
		if rec := doFrom(h, "198.51.100.9", http.MethodPost, path, "", auth); rec.Code != http.StatusNotFound {
			t.Fatalf("read = %d, want 404", rec.Code)
		}
	}
	assert429(t, doFrom(h, "198.51.100.9", http.MethodPost, path, "", auth))
}

// TestExemptStillBoundedOnFailedAttempts checks the limits the exemption never
// lifts (§9): wrong read tokens from an exempt address are still counted and
// still block, so guessing stays bounded for everyone.
func TestExemptStillBoundedOnFailedAttempts(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rlCfg := RateLimitConfig{
		ReadPerMinute:        1000,
		FailedReadsPerMinute: 2,
		RateLimitExempt:      exemptPrefixes(t, "10.0.0.0/8"),
	}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), rlCfg)
	path := "/api/secrets/" + encode(randomID()) + "/read"
	bad := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}

	for range 2 {
		if rec := doFrom(h, "10.1.2.3", http.MethodPost, path, "", bad); rec.Code != http.StatusNotFound {
			t.Fatalf("wrong read = %d, want 404", rec.Code)
		}
	}
	assert429(t, doFrom(h, "10.1.2.3", http.MethodPost, path, "", bad))
}

// TestExemptNotAppliedToMeta checks that the exemption covers creation and
// reads only: the per-IP meta limit still counts for an exempt client.
func TestExemptNotAppliedToMeta(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rlCfg := RateLimitConfig{
		MetaPerMinute:   2,
		RateLimitExempt: exemptPrefixes(t, "10.0.0.0/8"),
	}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), rlCfg)
	path := "/api/secrets/" + encode(randomID()) + "/meta"
	auth := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}

	for range 2 {
		if rec := doFrom(h, "10.1.2.3", http.MethodGet, path, "", auth); rec.Code != http.StatusNotFound {
			t.Fatalf("meta = %d, want 404", rec.Code)
		}
	}
	assert429(t, doFrom(h, "10.1.2.3", http.MethodGet, path, "", auth))
}

// TestRequestLimitsExemptNetwork checks the exemption on the request flow:
// POST /api/requests skips the creation limits and POST /api/requests/{id}/read
// skips the per-(token, IP) read limit.
func TestRequestLimitsExemptNetwork(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rlCfg := RateLimitConfig{
		CreatePerIP:     1,
		PendingPerIP:    100,
		PendingTTL:      store.PendingTTL,
		ReadPerMinute:   1,
		RateLimitExempt: exemptPrefixes(t, "10.0.0.0/8"),
	}
	h := testRequestServer(t, clk, defaultRequestTestConfig, ratelimit.NewMemLimiter(clk, 0), rlCfg)

	// Three reservations from the exempt network, none limited.
	for i := range 3 {
		if rec := doFrom(h, "10.1.2.3", http.MethodPost, "/api/requests", "", nil); rec.Code != http.StatusOK {
			t.Fatalf("exempt request reserve %d: %d; body %s", i, rec.Code, rec.Body.String())
		}
	}
	// The non-exempt client is limited after its single reservation.
	if rec := doFrom(h, "198.51.100.10", http.MethodPost, "/api/requests", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("reserve: %d", rec.Code)
	}
	assert429(t, doFrom(h, "198.51.100.10", http.MethodPost, "/api/requests", "", nil))

	// Reads: the exempt network is never stopped, the other client is.
	path := "/api/requests/" + encode(randomID()) + "/read"
	auth := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	for range 4 {
		if rec := doFrom(h, "10.1.2.3", http.MethodPost, path, "", auth); rec.Code != http.StatusNotFound {
			t.Fatalf("exempt request read = %d, want 404 (the read limit must not stop it)", rec.Code)
		}
	}
	if rec := doFrom(h, "198.51.100.11", http.MethodPost, path, "", auth); rec.Code != http.StatusNotFound {
		t.Fatalf("request read = %d, want 404", rec.Code)
	}
	assert429(t, doFrom(h, "198.51.100.11", http.MethodPost, path, "", auth))
}

// TestExemptUsesTrustedProxyClientIP checks the exemption reads the client
// address the rate limits read: X-Forwarded-For counts only from a trusted
// proxy, so a spoofed header cannot exempt a client.
func TestExemptUsesTrustedProxyClientIP(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rlCfg := RateLimitConfig{
		CreatePerIP:     1,
		PendingPerIP:    100,
		PendingTTL:      store.PendingTTL,
		RateLimitExempt: exemptPrefixes(t, "10.0.0.0/8"),
	}
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), rlCfg)

	// An untrusted peer spoofing the header is still counted under its own
	// address: the second create is limited.
	if rec := doFrom(h, "198.51.100.12", http.MethodPost, "/api/secrets", `{}`, map[string]string{"X-Forwarded-For": "10.1.2.3"}); rec.Code != http.StatusOK {
		t.Fatalf("first create: %d", rec.Code)
	}
	assert429(t, doFrom(h, "198.51.100.12", http.MethodPost, "/api/secrets", `{}`, map[string]string{"X-Forwarded-For": "10.1.2.3"}))

	// Behind a trusted proxy the client address comes from the header, so the
	// exemption applies to the real client, not to the proxy.
	rlCfg.TrustedProxies = exemptPrefixes(t, "192.0.2.0/24")
	h = testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), rlCfg)
	for i := range 3 {
		rec := doFrom(h, "192.0.2.5", http.MethodPost, "/api/secrets", `{}`, map[string]string{"X-Forwarded-For": "10.1.2.3"})
		if rec.Code != http.StatusOK {
			t.Fatalf("create %d behind the trusted proxy: %d", i, rec.Code)
		}
	}
}
