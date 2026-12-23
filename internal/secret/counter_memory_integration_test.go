//go:build integration

package secret

// The memory one address can take in Valkey with made-up ids and tokens (§9).

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/ratelimit/valkeylimit"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
)

func TestValkeyOneAddressCreatesABoundedNumberOfCounters(t *testing.T) {
	client := newQuotaValkey(t)
	clk := quotaClock()
	const calls = 300
	h := bothFlowsServer(valkeystore.New(client, clk), valkeystore.NewRequests(client, clk), valkeylimit.New(client, clk),
		RateLimitConfig{CallsPerMinute: calls, ReadPerMinute: 10, FailedReadsPerMinute: 5, FailedReadsPerIDPerMinute: 50, MetaPerMinute: 60})

	flood := func(ip string, n int) (refused int) {
		for range n {
			rec := doFrom(h, ip, http.MethodPost, "/api/secrets/"+encode(randomID())+"/read", "",
				map[string]string{"Authorization": "Sealbox " + encode(append(randomID(), randomID()...))})
			switch rec.Code {
			case http.StatusNotFound:
			case http.StatusTooManyRequests:
				refused++
			default:
				t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
			}
		}
		return refused
	}
	// The first address loads the scripts, so the second measures keys only.
	flood("198.51.100.1", 1)
	keys, used := countSecretKeys(t, client), apiFullUsedMemory(t, client)

	if got := flood("198.51.100.2", 3*calls); got != 2*calls {
		t.Fatalf("%d of %d calls refused, want %d", got, 3*calls, 2*calls)
	}
	// The address itself, and a token, an (id, address) and an id per call.
	if got := countSecretKeys(t, client) - keys; got != 1+3*calls {
		t.Fatalf("one address created %d keys, want %d", got, 1+3*calls)
	}
	t.Logf("one address: %d bytes", apiFullUsedMemory(t, client)-used)
}

// TestValkeyReadsSurviveACounterFlood spends every budget of new counters on a
// full Valkey. The recipient with the right token still reads, and a
// guess that cannot be counted answers the uniform 503, the same for an
// id that exists and one that does not.
func TestValkeyReadsSurviveACounterFlood(t *testing.T) {
	client := newQuotaValkey(t)
	clk := quotaClock()
	rl := valkeylimit.New(client, clk)
	h := bothFlowsServer(valkeystore.New(client, clk), valkeystore.NewRequests(client, clk), rl,
		RateLimitConfig{CallsPerMinute: 300, ReadPerMinute: 10, FailedReadsPerMinute: 5, FailedReadsPerIDPerMinute: 50, MetaPerMinute: 60})
	sec := setupReady(t, clk, h, 1)
	apiFullFill(t, client)

	// A call that finds a moment of free memory is counted the normal way and
	// spends no budget, so the flood is larger than the 10,000 of a budget.
	var wg sync.WaitGroup
	for w := range 50 {
		wg.Go(func() {
			for i := w; i < 12_000; i += 50 {
				key := fmt.Sprintf("flood:%d", i)
				for _, scope := range []string{ratelimit.ScopeCalls, ratelimit.ScopeRead, ratelimit.ScopeMeta, ratelimit.ScopeFailed} {
					if _, _, err := rl.AllowRead(t.Context(), ratelimit.ScopeKey(scope, key), 1, time.Minute); err != nil {
						t.Errorf("flood: %v", err)
						return
					}
				}
			}
		})
	}
	wg.Wait()

	wrong := map[string]string{"Authorization": "Sealbox " + encode(append(randomID(), randomID()...))}
	known := doFrom(h, "198.51.100.30", http.MethodPost, "/api/secrets/"+encode(sec.id)+"/read", "", wrong)
	unknown := doFrom(h, "198.51.100.30", http.MethodPost, "/api/secrets/"+encode(randomID())+"/read", "", wrong)
	if known.Code != http.StatusServiceUnavailable || unknown.Code != known.Code || unknown.Body.String() != known.Body.String() {
		t.Fatalf("uncounted guesses: existing id %d %q, unknown id %d %q", known.Code, known.Body.String(), unknown.Code, unknown.Body.String())
	}

	for _, step := range []struct{ method, path, token string }{
		{http.MethodGet, "/meta", encode(sec.lookupToken)},
		{http.MethodPost, "/read", encode(sec.readToken)},
	} {
		rec := doFrom(h, "198.51.100.31", step.method, "/api/secrets/"+encode(sec.id)+step.path, "", map[string]string{"Authorization": "Sealbox " + step.token})
		if rec.Code != http.StatusOK {
			t.Fatalf("%s during the flood: status %d, body %s", step.path, rec.Code, rec.Body.String())
		}
	}
}
