//go:build integration

package secret

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/ratelimit/valkeylimit"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
	"github.com/crstian19/sealbox/internal/testctr"
)

// TestValkeyFileLimits runs the file routes on the production store: an upload
// and its repeat, the budget of a grant, and a download at maxmemory, which
// must work because its secret exists already.
func TestValkeyFileLimits(t *testing.T) {
	client := newQuotaValkey(t)
	st := valkeystore.NewWithMaxStoredBytes(client, wallClock{}, 1<<30)
	rl := valkeylimit.New(client, wallClock{})
	rlCfg := RateLimitConfig{PendingPerIP: 5}

	h := uploadServer(st, fsblob.New(t.TempDir()), rl, rlCfg)
	d := declare(t, st, 1<<20)
	for i := range 2 {
		if rec := d.put(t.Context(), h, "198.51.100.1", d.bytes()); rec.Code != http.StatusNoContent {
			t.Fatalf("upload %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}

	s := shareFile(t, st, rl, rlCfg)
	full := shareFile(t, st, rl, rlCfg)
	for i := range downloadsPerGrant {
		if w := s.get("198.51.100.1", "", 0); w.Code != http.StatusOK {
			t.Fatalf("download %d: %d %s", i+1, w.Code, w.Body)
		}
	}
	if w := s.get("198.51.100.1", "", 0); w.Code != http.StatusTooManyRequests || w.Body.String() != uniform429 {
		t.Fatalf("over the budget: %d %s", w.Code, w.Body)
	}

	testctr.SetMaxmemory(t, client, 1)
	if w := full.get("198.51.100.2", "", 0); w.Code != http.StatusOK || w.Body.Len() != len(full.data) {
		t.Fatalf("download at maxmemory: %d, %d bytes", w.Code, w.Body.Len())
	}
}

// TestValkeyOutageAnswers503 stops the store under the file routes. The client
// retries a dead connection until its context ends, so only the deadline of the
// routes answers.
func TestValkeyOutageAnswers503(t *testing.T) {
	client := newQuotaValkey(t)
	st := valkeystore.New(client, wallClock{})
	s := shareFile(t, st, valkeylimit.New(client, wallClock{}), RateLimitConfig{})
	d := declare(t, st, 1<<10)
	if err := client.Do(t.Context(), client.B().ClientPause().Timeout(20000).All().Build()).Error(); err != nil {
		t.Fatalf("client pause: %v", err)
	}
	var wg sync.WaitGroup
	for name, call := range map[string]func() (int, string){
		"download": func() (int, string) { w := s.get("198.51.100.1", "", 0); return w.Code, w.Body.String() },
		"upload": func() (int, string) {
			rec := d.put(t.Context(), s.h, "198.51.100.1", d.bytes())
			return rec.Code, rec.Body.String()
		},
	} {
		// Side by side: each one waits for the whole deadline of its route.
		wg.Go(func() {
			start := time.Now()
			code, body := call()
			if took := time.Since(start); code != http.StatusServiceUnavailable || body != uniform503 || took > 8*time.Second {
				t.Errorf("%s during an outage: %d %q after %s", name, code, body, took)
			}
		})
	}
	wg.Wait()
}
