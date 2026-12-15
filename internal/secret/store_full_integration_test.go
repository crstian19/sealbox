//go:build integration

package secret

// A Valkey at maxmemory with noeviction must keep the HTTP read surface
// working: meta, status, read (including the last view), envelope grants and
// burn answer as usual, the 404/429/503 bodies stay byte-identical, and the
// create surface keeps answering the uniform 503.

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/ratelimit/valkeylimit"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
)

func apiFullUsedMemory(t *testing.T, client valkey.Client) int64 {
	t.Helper()
	info, err := client.Do(t.Context(), client.B().Info().Section("memory").Build()).ToString()
	if err != nil {
		t.Fatalf("info memory: %v", err)
	}
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "used_memory:") {
			n, err := strconv.ParseInt(strings.TrimPrefix(line, "used_memory:"), 10, 64)
			if err != nil {
				t.Fatalf("parse %q: %v", line, err)
			}
			return n
		}
	}
	t.Fatalf("used_memory missing from INFO memory:\n%s", info)
	return 0
}

func apiFullSetMaxmemory(t *testing.T, client valkey.Client, bytes int64) {
	t.Helper()
	cmd := client.B().ConfigSet().ParameterValue().ParameterValue("maxmemory", strconv.FormatInt(bytes, 10)).Build()
	if err := client.Do(t.Context(), cmd).Error(); err != nil {
		t.Fatalf("config set maxmemory %d: %v", bytes, err)
	}
}

// apiFullFill puts the server at maxmemory and proves a write is refused.
func apiFullFill(t *testing.T, client valkey.Client) {
	t.Helper()
	used := apiFullUsedMemory(t, client)
	limit := used - 64
	for limit > 0 {
		apiFullSetMaxmemory(t, client, limit)
		err := client.Do(t.Context(), client.B().Set().Key("sb:__oom_probe").Value("1").Build()).Error()
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "oom") {
				t.Fatalf("probe write failed with %v, want an OOM error", err)
			}
			return
		}
		if err := client.Do(t.Context(), client.B().Del().Key("sb:__oom_probe").Build()).Error(); err != nil {
			t.Fatalf("delete probe key: %v", err)
		}
		limit -= 64
	}
	t.Fatal("could not put the server at maxmemory")
}

func TestValkeyAPIStoreFullReads(t *testing.T) {
	client := newQuotaValkey(t)
	clk := quotaClock()
	st := valkeystore.New(client, clk)
	reqs := valkeystore.NewRequests(client, clk)
	rlCfg := RateLimitConfig{
		CreatePerIP:               30,
		PendingPerIP:              5,
		ReadPerMinute:             1,
		FailedReadsPerMinute:      5,
		FailedReadsPerIDPerMinute: 50,
		MetaPerMinute:             60,
		UploadBytesPerIPPerHour:   1 << 30,
	}
	h := bothFlowsServer(st, reqs, valkeylimit.New(client, clk), rlCfg)

	// Ready secrets created before the store fills.
	readMe := setupReady(t, clk, h, 1)
	burnMe := setupReady(t, clk, h, 1)

	badAuth := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	badReadPath := "/api/secrets/" + encode(randomID()) + "/read"
	want404 := doFrom(h, "198.51.100.10", http.MethodPost, badReadPath, "", badAuth)
	if want404.Code != http.StatusNotFound {
		t.Fatalf("normal 404 setup: status %d, body %s", want404.Code, want404.Body.String())
	}
	// Same token and IP again: the read limit (1/min) answers 429, giving the
	// body every 429 must keep.
	want429 := doFrom(h, "198.51.100.10", http.MethodPost, badReadPath, "", badAuth)
	assert429(t, want429)

	// The uniform 503 body from a store fault, to compare the full-store
	// refusals against.
	faultH := testServerWithStore(t, &faultStore{Store: store.NewMemory(clk), err: errors.New("down")}, clk, defaultTestConfig)
	want503 := doFrom(faultH, "198.51.100.11", http.MethodPost, "/api/secrets", `{}`, nil)
	if want503.Code != http.StatusServiceUnavailable {
		t.Fatalf("normal 503 setup: status %d, body %s", want503.Code, want503.Body.String())
	}

	apiFullFill(t, client)

	assertBody := func(name string, rec *httptest.ResponseRecorder, code int, body string) {
		t.Helper()
		if rec.Code != code {
			t.Fatalf("%s: status %d, want %d; body %s", name, rec.Code, code, rec.Body.String())
		}
		if rec.Body.String() != body {
			t.Fatalf("%s: body %q, want %q", name, rec.Body.String(), body)
		}
	}

	// Meta and status pass the read-side limiter and the read scripts.
	metaRec := doFrom(h, "198.51.100.20", http.MethodGet, "/api/secrets/"+encode(readMe.id)+"/meta", "", map[string]string{
		"Authorization": "Sealbox " + encode(readMe.lookupToken),
	})
	if metaRec.Code != http.StatusOK {
		t.Fatalf("meta at maxmemory: status %d, body %s", metaRec.Code, metaRec.Body.String())
	}
	statusRec := doFrom(h, "198.51.100.20", http.MethodGet, "/api/secrets/"+encode(readMe.id)+"/status", "", map[string]string{
		"Authorization": "Sealbox " + encode(readMe.manageToken),
	})
	if statusRec.Code != http.StatusOK {
		t.Fatalf("status at maxmemory: status %d, body %s", statusRec.Code, statusRec.Body.String())
	}

	// A failed read at maxmemory still counts and answers the uniform 404;
	// the next call on the same read bucket answers the uniform 429.
	fail1 := doFrom(h, "198.51.100.21", http.MethodPost, badReadPath, "", badAuth)
	assertBody("failed read at maxmemory", fail1, http.StatusNotFound, want404.Body.String())
	fail2 := doFrom(h, "198.51.100.21", http.MethodPost, badReadPath, "", badAuth)
	assertBody("read limit at maxmemory", fail2, http.StatusTooManyRequests, want429.Body.String())
	if fail2.Header().Get("Retry-After") == "" {
		t.Fatal("429 at maxmemory carries no Retry-After")
	}

	// A successful read at maxmemory spends the only view and returns the
	// envelope and its grant.
	readRec := doFrom(h, "198.51.100.22", http.MethodPost, "/api/secrets/"+encode(readMe.id)+"/read", "", map[string]string{
		"Authorization": "Sealbox " + encode(readMe.readToken),
	})
	if readRec.Code != http.StatusOK {
		t.Fatalf("read at maxmemory: status %d, body %s", readRec.Code, readRec.Body.String())
	}
	var readBody readResponse
	decode(t, readRec, &readBody)
	if readBody.Envelope == "" || readBody.ViewsLeft != 0 {
		t.Fatalf("read at maxmemory: envelope empty=%v views_left=%d", readBody.Envelope == "", readBody.ViewsLeft)
	}
	envRec := doFrom(h, "198.51.100.23", http.MethodGet, "/api/secrets/"+encode(readMe.id)+"/envelope", "", map[string]string{
		"Authorization": "Sealbox " + encode(decodeB64(readBody.EnvelopeGrant.Token)),
	})
	if envRec.Code != http.StatusOK {
		t.Fatalf("envelope grant at maxmemory: status %d, body %s", envRec.Code, envRec.Body.String())
	}

	// Burn works at maxmemory.
	burnRec := doFrom(h, "198.51.100.24", http.MethodDelete, "/api/secrets/"+encode(burnMe.id), "", map[string]string{
		"Authorization": "Sealbox " + encode(burnMe.manageToken),
	})
	if burnRec.Code != http.StatusNoContent {
		t.Fatalf("burn at maxmemory: status %d, body %s", burnRec.Code, burnRec.Body.String())
	}

	// Create paths keep refusing with the uniform 503, limiter and store
	// alike: a new secret and a new request.
	createRec := doFrom(h, "198.51.100.25", http.MethodPost, "/api/secrets", `{}`, nil)
	assertBody("create at maxmemory", createRec, http.StatusServiceUnavailable, want503.Body.String())
	requestRec := doFrom(h, "198.51.100.26", http.MethodPost, "/api/requests", `{}`, nil)
	assertBody("request create at maxmemory", requestRec, http.StatusServiceUnavailable, want503.Body.String())
}
