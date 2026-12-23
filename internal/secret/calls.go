package secret

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/crstian19/sealbox/internal/ratelimit"
)

// wideFactor is how many times the limit of one address the /48 around an IPv6
// address may use. It leaves room for an office or a carrier that spreads its
// users over a /48, while one customer who holds the whole block gets ten
// addresses' worth instead of 65,536.
const wideFactor = 10

// LimitCalls counts every /api call that names a secret or a request against
// one per-address limit (§9). It runs before routing, so it is ahead of every
// counter named after an id or a token: the client chooses those, and only this
// limit bounds how many of them one address can create. Nobody is exempt.
func LimitCalls(rl ratelimit.Limiter, rlCfg RateLimitConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if rl != nil && namesRecord(r.URL.Path) {
				// The client of the limiter retries a dead connection until its
				// context ends, and this check comes before every other one.
				ctx, cancel := context.WithTimeout(r.Context(), fileStoreTimeout)
				err := allowAddress(ctx, rl, rl.AllowRead, ratelimit.ScopeCalls, rlCfg.CallsPerMinute, time.Minute)
				timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
				cancel()
				if err != nil && timedOut {
					// Our deadline, so a backend fault and not a client that left.
					// storeError logs no context error, so it is logged here.
					slog.Error("store: no answer in time", "timeout", fileStoreTimeout)
					writeUniform503(w)
					return
				}
				if err != nil {
					writeLimitError(w, err)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// namesRecord reports whether an /api path carries an id.
func namesRecord(path string) bool {
	return strings.HasPrefix(path, "/api/secrets/") || strings.HasPrefix(path, "/api/requests/")
}

// allowAddress counts one call of the client address with count (Allow or
// AllowRead), on its own bucket and, for IPv6, on the /48 around it. The /48 is
// peeked first, so a full one creates no more /64 keys, and counted last, so a
// client over its own limit does not spend its neighbours'.
func allowAddress(
	ctx context.Context,
	rl ratelimit.Limiter,
	count func(context.Context, string, int, time.Duration) (bool, time.Duration, error),
	scope string, limit int, window time.Duration,
) error {
	if limit <= 0 {
		return nil
	}
	ip := ipFromCtx(ctx)
	wide := ratelimit.WideIPKey(ip)
	if wide != "" {
		wide = ratelimit.ScopeKey(scope, wide)
		if err := limitResult(rl.Peek(ctx, wide, wideFactor*limit, window)); err != nil {
			return err
		}
	}
	if err := limitResult(count(ctx, ratelimit.ScopeKey(scope, ratelimit.IPKey(ip)), limit, window)); err != nil || wide == "" {
		return err
	}
	return limitResult(count(ctx, wide, wideFactor*limit, window))
}

// spendUpload charges amount against the client's hourly byte budget (§9), on
// its own bucket and, for IPv6, on the /48 around it. It runs before anything is
// stored, so a client over its budget gets the same 429 as every other limit and
// leaves no record behind. An exempt network skips it.
func spendUpload(ctx context.Context, rl ratelimit.Limiter, rlCfg RateLimitConfig, amount int64) error {
	limit := rlCfg.UploadBytesPerIPPerHour
	if rl == nil || limit <= 0 || limitsExempt(ctx, rlCfg.RateLimitExempt) {
		return nil
	}
	ip := ipFromCtx(ctx)
	if err := limitResult(rl.Spend(ctx, ratelimit.ScopeKey(ratelimit.ScopeUpload, ratelimit.IPKey(ip)), amount, limit, time.Hour)); err != nil {
		return err
	}
	wide := ratelimit.WideIPKey(ip)
	if wide == "" {
		return nil
	}
	return limitResult(rl.Spend(ctx, ratelimit.ScopeKey(ratelimit.ScopeUpload, wide), amount, wideFactor*limit, time.Hour))
}

// limitResult maps a limiter answer to the error a handler returns: nil when
// allowed, the uniform 429 when refused, the backend fault otherwise.
func limitResult(ok bool, retry time.Duration, err error) error {
	if err != nil {
		return storeError(err)
	}
	if !ok {
		return rateLimitError(retry)
	}
	return nil
}

// writeLimitError writes a limit error outside huma, byte-identical to the one
// a huma handler returns.
func writeLimitError(w http.ResponseWriter, err error) {
	if he, ok := errors.AsType[huma.HeadersError](err); ok {
		for k, v := range he.GetHeaders() {
			w.Header()[k] = v
		}
	}
	status := http.StatusServiceUnavailable
	if se, ok := errors.AsType[huma.StatusError](err); ok {
		status = se.GetStatus()
	}
	writeProblem(w, status, http.StatusText(status))
}
