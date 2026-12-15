package secret

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"golang.org/x/sync/semaphore"

	"github.com/crstian19/sealbox/internal/ratelimit"
)

// JSON body limits that no operator has a reason to change (§9).
const (
	// smallBody fits every JSON body without an envelope. The largest is the
	// declaration of 50 files, about 4 KiB.
	smallBody = 16 << 10
	// envelopeBodySlack is what an envelope body carries next to the envelope:
	// two hashes, the KDF parameters and the JSON around them.
	envelopeBodySlack = 4 << 10
	// maxBufferedBodies is how many body bytes one process buffers at a time.
	// Decoding copies a body a few times, so the worst case stays near half of
	// the 512 MiB the chart gives the server.
	maxBufferedBodies = 64 << 20
	// answerBodiesPerMinute is what one client may send besides its creations:
	// fifteen file responses a minute, at two bodies each.
	answerBodiesPerMinute = 30
)

// bufferedBodies is the process-wide budget of body bytes. It counts bytes, not
// requests, so held maximum-size bodies leave room for the usual small ones.
var bufferedBodies = semaphore.NewWeighted(maxBufferedBodies)

// envelopeBody is the body limit of a route whose envelope has at most n bytes
// before base64url.
func envelopeBody(n int) int64 {
	return int64(base64.RawURLEncoding.EncodedLen(n)) + envelopeBodySlack
}

// bodiesPerMinute bounds the JSON bodies one client may send. A creation takes
// two, and a client may spend its whole hourly allowance in one minute, so this
// limit never refuses what SEALBOX_CREATE_PER_IP allows. With the defaults it is
// 90, and 90 of the largest bodies do not fill the budget of a process.
func (c RateLimitConfig) bodiesPerMinute() int {
	return 2*c.CreatePerIP + answerBodiesPerMinute
}

// guardBody runs before huma buffers the body of an operation, so a request
// that cannot succeed costs no memory. In this order: a path id or a token with
// the wrong shape gets the uniform 404 (tokens only, when the route takes one),
// a body over the limit of the route gets a 413, a client over its rate the
// uniform 429, and a process at its budget the uniform 503 with Retry-After.
func guardBody(api huma.API, rl ratelimit.Limiter, rlCfg RateLimitConfig, takesToken bool) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if takesToken {
			_, idErr := parseID(ctx.Param("id"))
			_, tokErr := tokenFromHeader(ctx.Header("Authorization"))
			if idErr != nil || tokErr != nil {
				_ = huma.WriteErr(api, ctx, http.StatusNotFound, http.StatusText(http.StatusNotFound))
				return
			}
		}

		limit := ctx.Operation().MaxBodyBytes
		req, _ := humachi.Unwrap(ctx)
		size := req.ContentLength
		if size > limit {
			_ = huma.WriteErr(api, ctx, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body is too large limit=%d bytes", limit))
			return
		}
		if size < 0 {
			// Chunked: the length is unknown, so it counts as the largest.
			size = limit
		}

		if !limitsExempt(ctx.Context(), rlCfg.RateLimitExempt) {
			key := ratelimit.ScopeKey(ratelimit.ScopeBody, ratelimit.IPKey(ipFromCtx(ctx.Context())))
			if err := allowLimit(ctx.Context(), rl, key, rlCfg.bodiesPerMinute(), time.Minute); err != nil {
				writeHumaError(api, ctx, err)
				return
			}
		}

		if !bufferedBodies.TryAcquire(size) {
			ctx.SetHeader("Retry-After", retrySeconds(processBusyRetry))
			_ = huma.WriteErr(api, ctx, http.StatusServiceUnavailable, http.StatusText(http.StatusServiceUnavailable))
			return
		}
		defer bufferedBodies.Release(size)
		next(ctx)
	}
}

// writeHumaError answers a middleware's refusal with the bytes and the headers
// a handler that returned err would give.
func writeHumaError(api huma.API, ctx huma.Context, err error) {
	var headers huma.HeadersError
	if errors.As(err, &headers) {
		for name, values := range headers.GetHeaders() {
			for _, v := range values {
				ctx.AppendHeader(name, v)
			}
		}
	}
	status := http.StatusServiceUnavailable
	var coded huma.StatusError
	if errors.As(err, &coded) {
		status = coded.GetStatus()
	}
	_ = huma.WriteErr(api, ctx, status, http.StatusText(status))
}
