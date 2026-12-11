package ratelimittest

import (
	"testing"

	"github.com/crstian19/sealbox/internal/ratelimit"
)

// TestMemConformance runs the shared suite against the in-memory limiter, the
// reference the Valkey limiter is measured against.
func TestMemConformance(t *testing.T) {
	Run(t, func(t *testing.T, clock ratelimit.Clock) ratelimit.Limiter {
		t.Helper()
		return ratelimit.NewMemLimiter(clock, 0)
	})
}
