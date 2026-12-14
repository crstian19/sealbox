package secret

// The per-id failed-read ceiling bounds guesses, never readers (§9). It is
// applied only after the store answered not found, so a distributed guesser
// still stops at the ceiling while the recipient holding the right token reads
// on, however many addresses are guessing (review item M2).

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// ceilingLimits is the pair these tests run with: two failures per (id, client)
// per minute and four per id, so two client addresses at their own limit fill
// the id-wide counter while neither address alone can trigger a 429.
var ceilingLimits = RateLimitConfig{FailedReadsPerMinute: 2, FailedReadsPerIDPerMinute: 4}

// TestFillIDCeilingStaysUnderThePerIPLimit pins the fixture the tests rely on:
// each address sends up to its full per-IP limit, and no address trips its own
// limiter. The id-wide counter fills to its limit of 4, so the shared ceiling
// answers the 429 on the fourth and fifth guesses while the second address
// stays under its own limit.
func TestFillIDCeilingStaysUnderThePerIPLimit(t *testing.T) {
	clk := quotaClock()
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), ceilingLimits)
	sec := setupReady(t, clk, h, 10)
	bad := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	path := "/api/secrets/" + encode(sec.id) + "/read"

	// The three first guesses are 404s: the shared counter is below its limit
	// and the first address is below its own.
	for i := range 2 {
		ip := "203.0.113." + strconv.Itoa(10+i)
		guesses := 2
		if i == 1 {
			guesses = 1
		}
		for range guesses {
			if rec := doFrom(h, ip, http.MethodPost, path, "", bad); rec.Code != http.StatusNotFound {
				t.Fatalf("address %s guess answered %d, want 404: %s", ip, rec.Code, rec.Body.String())
			}
		}
	}

	// The fourth guess fills the shared counter to its limit, and the fifth
	// is the uniform 429 the shared ceiling answers.
	assert429(t, doFrom(h, "203.0.113.11", http.MethodPost, path, "", bad))
	assert429(t, doFrom(h, "198.51.100.64", http.MethodPost, path, "", bad))
}

// fillIDCeiling sends ceilingLimits.FailedReadsPerIDPerMinute wrong guesses for
// one id: two addresses of 203.0.113.10./11, two guesses each, which is each
// address's full per-(id, IP) limit of 2. Together the four guesses fill the
// id-wide ceiling of 4. The status of these guesses is not asserted: once the
// counter is full the per-id answer becomes a 429, which is the behaviour under
// test.
func fillIDCeiling(t *testing.T, h http.Handler, method, path string, auth map[string]string) {
	t.Helper()
	for i := range 2 {
		ip := "203.0.113." + strconv.Itoa(10+i)
		for range 2 {
			doFrom(h, ip, method, path, "", auth)
		}
	}
}

// TestIDCeilingNeverBlocksTheRightToken is the regression for review item M2:
// a handful of addresses sending wrong tokens fill the per-id counter, and the
// recipient with the correct token was answered 429 for everyone. The ceiling
// must only bound guesses: a wrong token past it still gets the uniform 429,
// the right token reads and burns exactly one view.
func TestIDCeilingNeverBlocksTheRightToken(t *testing.T) {
	clk := quotaClock()
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), ceilingLimits)
	sec := setupReady(t, clk, h, 3)
	good := map[string]string{"Authorization": "Sealbox " + encode(sec.readToken)}
	bad := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	path := "/api/secrets/" + encode(sec.id) + "/read"

	// Two addresses, two wrong guesses each: no address is at its own limit,
	// and together they fill the id-wide ceiling.
	fillIDCeiling(t, h, http.MethodPost, path, bad)

	// A guesser reaching the id past its ceiling still gets the uniform 429.
	assert429(t, doFrom(h, "198.51.100.60", http.MethodPost, path, "", bad))

	// The recipient with the right token reads anyway.
	rec := doFrom(h, "198.51.100.61", http.MethodPost, path, "", good)
	if rec.Code != http.StatusOK {
		t.Fatalf("recipient read with the per-id ceiling full: %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ViewsLeft int `json:"views_left"`
	}
	decode(t, rec, &out)
	if out.ViewsLeft != 2 {
		t.Fatalf("views_left after one read = %d, want 2 (one view, not two)", out.ViewsLeft)
	}

	// And again from another address: the ceiling does not block readers for
	// the rest of the window.
	rec = doFrom(h, "198.51.100.62", http.MethodPost, path, "", good)
	if rec.Code != http.StatusOK {
		t.Fatalf("second recipient read with the per-id ceiling full: %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	decode(t, rec, &out)
	if out.ViewsLeft != 1 {
		t.Fatalf("views_left after two reads = %d, want 1", out.ViewsLeft)
	}
}

// TestIDCeiling429ByteIdentical checks that the post-store ceiling answers the
// same 429 whether or not the id exists, so the counter never reveals
// existence (§5, §9).
func TestIDCeiling429ByteIdentical(t *testing.T) {
	clk := quotaClock()
	h := testServerWithLimiter(t, clk, ratelimit.NewMemLimiter(clk, 0), ceilingLimits)
	sec := setupReady(t, clk, h, 1)
	bad := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	lockAndRead := func(id []byte) *httptest.ResponseRecorder {
		path := "/api/secrets/" + encode(id) + "/read"
		fillIDCeiling(t, h, http.MethodPost, path, bad)
		return doFrom(h, "198.51.100.63", http.MethodPost, path, "", bad)
	}
	a, b := lockAndRead(sec.id), lockAndRead(randomID())
	assert429(t, a)
	assert429(t, b)
	if a.Body.String() != b.Body.String() || a.Header().Get("Content-Type") != b.Header().Get("Content-Type") {
		t.Fatalf("ceiling 429 differs:\nexisting: %s\nunknown:  %s", a.Body.String(), b.Body.String())
	}
}

// TestIDCeilingNeverBlocksTheRightTokenRequests is the same regression for the
// request flow: every route that counts failed attempts (key, respond, read,
// the response reservation and its completion) must let the caller with the
// right token through while the per-id ceiling is full.
func TestIDCeilingNeverBlocksTheRightTokenRequests(t *testing.T) {
	clk := quotaClock()
	h := testRequestServer(t, clk, defaultRequestTestConfig, ratelimit.NewMemLimiter(clk, 0), ceilingLimits)
	wrong := map[string]string{"Authorization": "Sealbox " + encode(bytes.Repeat([]byte{0xCC}, store.TokenSize))}
	const fresh = "198.51.100.70"
	envelope := []byte{0x01, 0x02, 0x00, 0xAA}
	rawEnv, _ := json.Marshal(map[string]any{"envelope": encode(envelope)})

	// rightToken runs one correct call from a fresh address and requires it to
	// succeed while the id's ceiling is full.
	rightToken := func(t *testing.T, method, path, body string, token []byte, want int) {
		t.Helper()
		rec := doFrom(h, fresh, method, path, body, map[string]string{"Authorization": "Sealbox " + encode(token)})
		if rec.Code != want {
			t.Fatalf("right token with the ceiling full: %d, want %d; body %s", rec.Code, want, rec.Body.String())
		}
	}

	t.Run("key", func(t *testing.T) {
		req := setupOpenRequest(t, h, 0)
		path := "/api/requests/" + encode(req.id)
		fillIDCeiling(t, h, http.MethodGet, path, wrong)
		assert429(t, doFrom(h, fresh, http.MethodGet, path, "", wrong))
		rightToken(t, http.MethodGet, path, "", req.respondToken, http.StatusOK)
	})

	t.Run("respond", func(t *testing.T) {
		req := setupOpenRequest(t, h, 0)
		path := "/api/requests/" + encode(req.id) + "/response"
		fillIDCeiling(t, h, http.MethodGet, "/api/requests/"+encode(req.id), wrong)
		assert429(t, doFrom(h, fresh, http.MethodPut, path, string(rawEnv), wrong))
		rightToken(t, http.MethodPut, path, string(rawEnv), req.respondToken, http.StatusNoContent)
	})

	t.Run("reserveResponse", func(t *testing.T) {
		req := setupOpenRequest(t, h, 0)
		size, _ := fileSizes(t)
		raw, _ := json.Marshal(map[string]any{"files": []map[string]any{
			{"file_id": encode(bytes.Repeat([]byte{0x73}, store.IDSize)), "padded_size": size},
		}})
		path := "/api/requests/" + encode(req.id) + "/response"
		fillIDCeiling(t, h, http.MethodGet, "/api/requests/"+encode(req.id), wrong)
		assert429(t, doFrom(h, fresh, http.MethodPost, path, string(raw), wrong))
		rightToken(t, http.MethodPost, path, string(raw), req.respondToken, http.StatusOK)
	})

	t.Run("completeResponse", func(t *testing.T) {
		req := setupOpenRequest(t, h, 0)
		file := bytes.Repeat([]byte{0x74}, store.IDSize)
		size, _ := fileSizes(t)
		upload := declareResponse(t, h, req, []map[string]any{{"file_id": encode(file), "padded_size": size}})
		if rec := uploadResponseBlob(t, h, req, upload, file, size); rec.Code != http.StatusNoContent {
			t.Fatalf("upload: %d, want 204; body %s", rec.Code, rec.Body.String())
		}
		path := "/api/requests/" + encode(req.id) + "/response/complete"
		fillIDCeiling(t, h, http.MethodGet, "/api/requests/"+encode(req.id), wrong)
		assert429(t, doFrom(h, fresh, http.MethodPut, path, string(rawEnv), wrong))
		rightToken(t, http.MethodPut, path, string(rawEnv), decodeB64(upload), http.StatusNoContent)
	})

	t.Run("read", func(t *testing.T) {
		req := setupOpenRequest(t, h, 0)
		if rec := do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(rawEnv),
			map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)}); rec.Code != http.StatusNoContent {
			t.Fatalf("answer: %d, want 204; body %s", rec.Code, rec.Body.String())
		}
		path := "/api/requests/" + encode(req.id) + "/read"
		fillIDCeiling(t, h, http.MethodPost, path, wrong)
		assert429(t, doFrom(h, fresh, http.MethodPost, path, "", wrong))
		rightToken(t, http.MethodPost, path, "", req.readToken, http.StatusOK)
	})
}
