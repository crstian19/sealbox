package secret

// One customer can hold an IPv6 /48, which is 65,536 of the /64 buckets the
// per-address limits use. The /48 has its own bucket, ten times as large.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/crstian19/sealbox/internal/ratelimit"
)

func TestWideBucketBoundsOnePrefix(t *testing.T) {
	create := func(h http.Handler, ip string) *httptest.ResponseRecorder {
		return doFrom(h, ip, http.MethodPost, "/api/secrets", `{}`, nil)
	}
	for _, tc := range []struct {
		name  string
		rlCfg RateLimitConfig
		want  int // status of an allowed call
		call  func(h http.Handler, ip string) *httptest.ResponseRecorder
	}{
		{"creations", RateLimitConfig{CreatePerIP: 2}, http.StatusOK, create},
		{"upload bytes", RateLimitConfig{UploadBytesPerIPPerHour: 2 * int64(paddedUnit)}, http.StatusOK,
			func(h http.Handler, ip string) *httptest.ResponseRecorder { return reserveWithFile(h, ip, paddedUnit) }},
		{"calls", RateLimitConfig{CallsPerMinute: 2}, http.StatusNotFound,
			func(h http.Handler, ip string) *httptest.ResponseRecorder {
				return doFrom(h, ip, http.MethodGet, "/api/secrets/"+encode(randomID())+"/meta", "", nil)
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clk := quotaClock()
			rl := ratelimit.NewMemLimiter(clk, 0)
			h := quotaSecretServer(t, clk, rl, tc.rlCfg)

			// One /64 over its own limit must not spend its neighbours' share.
			for i := range 30 {
				rec := tc.call(h, "2001:db8:1:ffff::1")
				if i < 2 && rec.Code != tc.want {
					t.Fatalf("call %d of one /64: status %d", i, rec.Code)
				}
				if i >= 2 {
					assert429(t, rec)
				}
			}
			// 2 calls are spent; 18 more fit in the /48, each from a new /64.
			for i := range 18 {
				if rec := tc.call(h, fmt.Sprintf("2001:db8:1:%x::1", i)); rec.Code != tc.want {
					t.Fatalf("/64 number %d: status %d, body %s", i, rec.Code, rec.Body.String())
				}
			}
			assert429(t, tc.call(h, "2001:db8:1:aaaa::1"))
			// The next /48 is another customer, and IPv4 has no wide bucket.
			for _, ip := range []string{"2001:db8:2::1", "198.51.100.1", "198.51.100.2"} {
				if rec := tc.call(h, ip); rec.Code != tc.want {
					t.Fatalf("%s: status %d, body %s", ip, rec.Code, rec.Body.String())
				}
			}
		})
	}
}
