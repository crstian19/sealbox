package secret

// The per-client upload quota (§9): the declared padded bytes of every
// reservation count against an hourly budget, checked before anything is
// stored. A refusal is the same 429 as every other limit, an exempt network
// skips it, and the secret and request flows spend the same budget.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// paddedUnit is the smallest valid padded blob size (BlobSize(0)), used as
// the unit of the quota tests so a budget is an exact number of files.
var paddedUnit = func() int {
	n, err := suite1.BlobSize(0)
	if err != nil {
		panic(err)
	}
	return int(n)
}()

// quotaUnit is what one reservation of one paddedUnit file spends: the file and
// the room for its envelope.
var quotaUnit = int64(paddedUnit + MaxEnvelopeBytes(fileConfig().MaxTextBytes, fileConfig().MaxFiles))

// responseUnit is quotaUnit for a response, whose envelope is a little larger.
var responseUnit = int64(paddedUnit + MaxResponseEnvelopeBytes(defaultRequestTestConfig.MaxTextBytes, defaultRequestTestConfig.MaxFiles))

// quotaClock starts every quota test at a fixed instant.
func quotaClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

// reserveWithFile POSTs a secret reservation that declares one file of
// padded bytes from ip.
func reserveWithFile(h http.Handler, ip string, padded int) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"files":[{"file_id":%q,"padded_size":%d}]}`, encode(randomID()), padded)
	return doFrom(h, ip, http.MethodPost, "/api/secrets", body, nil)
}

// quotaSecretServer builds the secret stack with the file limits of the file
// tests and a limiter, so a reservation may declare files.
func quotaSecretServer(t *testing.T, clk *fakeClock, rl ratelimit.Limiter, rlCfg RateLimitConfig) http.Handler {
	t.Helper()
	return bothFlowsServer(store.NewMemory(clk), nil, rl, rlCfg)
}

// bothFlowsServer builds one /api stack with the secret routes and, when
// reqSt is not nil, the request routes behind one limiter, so both flows
// spend the same per-client budget. It takes the stores so the same test runs
// on the in-memory backend and, with the integration tag, on Valkey.
func bothFlowsServer(st store.Store, reqSt store.RequestStore, rl ratelimit.Limiter, rlCfg RateLimitConfig) http.Handler {
	return bothFlowsServerWith(st, reqSt, fileConfig(), defaultRequestTestConfig, rl, rlCfg)
}

// bothFlowsServerWith is bothFlowsServer with the limits of the test.
func bothFlowsServerWith(st store.Store, reqSt store.RequestStore, cfg Config, reqCfg RequestConfig, rl ratelimit.Limiter, rlCfg RateLimitConfig) http.Handler {
	r := chi.NewRouter()
	r.Route("/api", func(api chi.Router) {
		api.Use(WithClientIP(rlCfg.TrustedProxies))
		api.Use(LimitCalls(rl, rlCfg))
		hc := huma.DefaultConfig("sealbox", "test")
		hc.OpenAPIPath = "/openapi"
		hc.DocsPath = ""
		hc.SchemasPath = ""
		hc.CreateHooks = nil
		apiHuma := humachi.New(api, hc)
		Register(apiHuma, st, nil, cfg, rl, rlCfg)
		if reqSt != nil {
			RegisterRequests(apiHuma, reqSt, reqCfg, rl, rlCfg)
		}
	})
	return r
}

// TestUploadQuotaUnderAtOver reserves the largest number of padded bytes the
// budget holds, then one file too many: under and at the budget pass, over it
// answers 429 with a Retry-After like every other limit.
func TestUploadQuotaUnderAtOver(t *testing.T) {
	clk := quotaClock()
	h := quotaSecretServer(t, clk, ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{UploadBytesPerIPPerHour: 2 * quotaUnit})

	// Under the budget: one file of two.
	if rec := reserveWithFile(h, "198.51.100.1", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("under the budget: %d, body %s", rec.Code, rec.Body.String())
	}
	// Exactly at the budget: the second file fills it.
	if rec := reserveWithFile(h, "198.51.100.1", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("at the budget: %d, body %s", rec.Code, rec.Body.String())
	}
	// Over it: no room for a third file.
	assert429(t, reserveWithFile(h, "198.51.100.1", paddedUnit))
	// Another client has its own budget.
	if rec := reserveWithFile(h, "198.51.100.2", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("other client: %d, body %s", rec.Code, rec.Body.String())
	}
	// A text secret spends the room of its envelope, so it does not fit either.
	assert429(t, doFrom(h, "198.51.100.1", http.MethodPost, "/api/secrets", `{}`, nil))
}

// TestUploadQuotaWindowReset checks that the hourly window frees the budget.
func TestUploadQuotaWindowReset(t *testing.T) {
	clk := quotaClock()
	h := quotaSecretServer(t, clk, ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{UploadBytesPerIPPerHour: quotaUnit})

	if rec := reserveWithFile(h, "198.51.100.3", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("first reservation: %d", rec.Code)
	}
	assert429(t, reserveWithFile(h, "198.51.100.3", paddedUnit))
	// One second short of the window: still refused.
	clk.Advance(time.Hour - time.Second)
	assert429(t, reserveWithFile(h, "198.51.100.3", paddedUnit))
	// The window is over: the budget is whole again.
	clk.Advance(time.Second)
	if rec := reserveWithFile(h, "198.51.100.3", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("after the window: %d, body %s", rec.Code, rec.Body.String())
	}
}

// TestUploadQuotaExemptNetwork checks SEALBOX_RATELIMIT_EXEMPT_CIDRS: an
// exempt client skips the budget, everyone else keeps it.
func TestUploadQuotaExemptNetwork(t *testing.T) {
	clk := quotaClock()
	rlCfg := RateLimitConfig{
		UploadBytesPerIPPerHour: quotaUnit,
		RateLimitExempt:         exemptPrefixes(t, "10.0.0.0/8", "2001:db8::/32"),
	}
	h := quotaSecretServer(t, clk, ratelimit.NewMemLimiter(clk, 0), rlCfg)

	for _, ip := range []string{"10.1.2.3", "2001:db8::7"} {
		for i := range 3 {
			if rec := reserveWithFile(h, ip, paddedUnit); rec.Code != http.StatusOK {
				t.Fatalf("exempt client %s, reservation %d: %d, body %s", ip, i, rec.Code, rec.Body.String())
			}
		}
	}
	// A client outside the list keeps the budget.
	if rec := reserveWithFile(h, "198.51.100.4", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("outside client first reservation: %d", rec.Code)
	}
	assert429(t, reserveWithFile(h, "198.51.100.4", paddedUnit))
}

// TestUploadQuotaRequestResponse checks the request flow: the padded bytes a
// response declares spend the same budget, before the declaration claims the
// request.
func TestUploadQuotaRequestResponse(t *testing.T) {
	clk := quotaClock()
	h := testRequestServer(t, clk, defaultRequestTestConfig, ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{UploadBytesPerIPPerHour: responseUnit})

	fileID := randomID()
	first := setupOpenRequest(t, h, 0)
	declareResponse(t, h, first, []map[string]any{
		{"file_id": encode(fileID), "padded_size": paddedUnit},
	})

	// A second response declares one more file: over the budget.
	second := setupOpenRequest(t, h, 0)
	body := fmt.Sprintf(`{"files":[{"file_id":%q,"padded_size":%d}]}`, encode(fileID), paddedUnit)
	rec := do(h, http.MethodPost, "/api/requests/"+encode(second.id)+"/response", strings.NewReader(body),
		map[string]string{"Authorization": "Sealbox " + encode(second.respondToken)})
	assert429(t, rec)

	// The refused declaration did not claim the request: the sender can
	// declare a smaller response, or the one file once the window resets.
	clk.Advance(time.Hour)
	if rec := do(h, http.MethodPost, "/api/requests/"+encode(second.id)+"/response", strings.NewReader(body),
		map[string]string{"Authorization": "Sealbox " + encode(second.respondToken)}); rec.Code != http.StatusOK {
		t.Fatalf("declaration after the window: %d, body %s", rec.Code, rec.Body.String())
	}
}

// TestUploadQuotaBothFlowsShareBudget checks that a secret reservation and a
// response declaration spend the same per-client budget.
func TestUploadQuotaBothFlowsShareBudget(t *testing.T) {
	clk := quotaClock()
	h := bothFlowsServer(store.NewMemory(clk), store.NewRequestMemory(clk),
		ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{UploadBytesPerIPPerHour: quotaUnit + responseUnit})

	// One unit from the secret flow, from the address the request helpers use.
	if rec := reserveWithFile(h, "192.0.2.1", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("secret reservation: %d, body %s", rec.Code, rec.Body.String())
	}
	// The request flow can still spend the remaining unit...
	first := setupOpenRequest(t, h, 0)
	declareResponse(t, h, first, []map[string]any{
		{"file_id": encode(randomID()), "padded_size": paddedUnit},
	})
	// ...but a second declaration finds the budget spent by both flows.
	second := setupOpenRequest(t, h, 0)
	body := fmt.Sprintf(`{"files":[{"file_id":%q,"padded_size":%d}]}`, encode(randomID()), paddedUnit)
	rec := do(h, http.MethodPost, "/api/requests/"+encode(second.id)+"/response", strings.NewReader(body),
		map[string]string{"Authorization": "Sealbox " + encode(second.respondToken)})
	assert429(t, rec)
}

// TestUploadQuota429ByteIdentical checks that a quota refusal is the same
// response a rate-limit refusal is: the client cannot tell the two apart, and
// neither body carries an id or a size.
func TestUploadQuota429ByteIdentical(t *testing.T) {
	clk := quotaClock()
	h := quotaSecretServer(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{
		CreatePerIP:             1,
		UploadBytesPerIPPerHour: quotaUnit,
	})

	// The create limit refuses the second reservation from this client.
	if rec := doFrom(h, "198.51.100.5", http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("first create: %d", rec.Code)
	}
	limited := doFrom(h, "198.51.100.5", http.MethodPost, "/api/secrets", `{}`, nil)
	assert429(t, limited)

	// This client spends its whole budget with one file, then exceeds it.
	if rec := reserveWithFile(h, "198.51.100.6", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("first file: %d", rec.Code)
	}
	overQuota := reserveWithFile(h, "198.51.100.6", paddedUnit)
	assert429(t, overQuota)

	if limited.Body.String() != overQuota.Body.String() {
		t.Fatalf("429 bodies differ:\nrate limit: %s\nquota:      %s", limited.Body.String(), overQuota.Body.String())
	}
	if got, want := overQuota.Header().Get("Content-Type"), limited.Header().Get("Content-Type"); got != want {
		t.Fatalf("content type = %q, want %q", got, want)
	}
}

// TestUploadQuotaCountsTextResponses checks that a text response spends the
// sender's budget with the bytes of its envelope, before it claims the request.
func TestUploadQuotaCountsTextResponses(t *testing.T) {
	clk := quotaClock()
	const size = 1000
	h := testRequestServer(t, clk, defaultRequestTestConfig, ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{UploadBytesPerIPPerHour: 2*size + size/2})
	envelope := make([]byte, size)
	envelope[0], envelope[1] = requestEnvelopeVersion, requestEnvelopeSuite
	respond := func(rec openReq) *httptest.ResponseRecorder {
		return do(h, http.MethodPut, "/api/requests/"+encode(rec.id)+"/response",
			strings.NewReader(fmt.Sprintf(`{"envelope":%q}`, encode(envelope))),
			map[string]string{"Authorization": "Sealbox " + encode(rec.respondToken)})
	}
	for range 2 {
		if rec := respond(setupOpenRequest(t, h, 0)); rec.Code != http.StatusNoContent {
			t.Fatalf("response within the budget: %d, body %s", rec.Code, rec.Body.String())
		}
	}
	third := setupOpenRequest(t, h, 0)
	assert429(t, respond(third))
	// The refusal left the request open.
	clk.Advance(time.Hour)
	if rec := respond(third); rec.Code != http.StatusNoContent {
		t.Fatalf("response after the window: %d, body %s", rec.Code, rec.Body.String())
	}
}

// TestUploadQuotaOff checks that 0 turns the budget off.
func TestUploadQuotaOff(t *testing.T) {
	clk := quotaClock()
	h := quotaSecretServer(t, clk, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{})

	for i := range 5 {
		if rec := reserveWithFile(h, "198.51.100.9", paddedUnit); rec.Code != http.StatusOK {
			t.Fatalf("reservation %d with the quota off: %d, body %s", i, rec.Code, rec.Body.String())
		}
	}
}

// TestUploadQuotaRefusalHasNoBody keeps the quota check ahead of the store: a
// refused reservation never answers with an id.
func TestUploadQuotaRefusalHasNoBody(t *testing.T) {
	clk := quotaClock()
	h := quotaSecretServer(t, clk, ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{UploadBytesPerIPPerHour: quotaUnit})

	if rec := reserveWithFile(h, "198.51.100.10", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("first reservation: %d", rec.Code)
	}
	rec := reserveWithFile(h, "198.51.100.10", paddedUnit)
	assert429(t, rec)
	var body struct {
		ID string `json:"id"`
	}
	decode(t, rec, &body)
	if body.ID != "" {
		t.Fatalf("a refused reservation returned an id: %q", body.ID)
	}
}
