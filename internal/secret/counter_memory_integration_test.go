//go:build integration

package secret

// The memory one address can take in Valkey with made-up ids and tokens (§9).

import (
	"net/http"
	"testing"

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
