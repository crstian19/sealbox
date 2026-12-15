// Package ratelimittest holds the conformance suite every ratelimit.Limiter
// backend must pass, so the in-memory limiter and the Valkey limiter cannot
// drift apart (§9). One suite, two backends, as storetest does for the
// stores.
package ratelimittest

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/ratelimit"
)

// Factory builds a limiter that reads the given clock. Each call returns a
// limiter independent from the previous one, except in a shared backend where
// every instance is expected to share the counters (see RunShared).
type Factory func(t *testing.T, clock ratelimit.Clock) ratelimit.Limiter

// harness carries the factory and a run-scoped key prefix. A shared backend
// (Valkey in a container) outlives one subtest and even one rerun, so each run
// namespaces its keys: a test never inherits a counter from another one.
type harness struct {
	newLimiter Factory
	prefix     string
}

func newHarness(t *testing.T, newLimiter Factory) *harness {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("random prefix: %v", err)
	}
	return &harness{newLimiter: newLimiter, prefix: hex.EncodeToString(b[:])}
}

// key namespaces one limiter key with the run prefix and the test name, so no
// two tests share a counter even when they restart the clock.
func (h *harness) key(t *testing.T, name string) string {
	return h.prefix + "|" + t.Name() + "|" + name
}

// Run runs the backend-neutral conformance tests: the window, the limits, the
// retry-after, the pending slots and the byte budget, with the edge cases
// MemLimiter defines.
func Run(t *testing.T, newLimiter Factory) {
	t.Helper()
	h := newHarness(t, newLimiter)
	tests := []struct {
		name string
		run  func(t *testing.T, h *harness)
	}{
		{"AllowCountsPerWindow", testAllowCountsPerWindow},
		{"AllowReadCountsPerWindow", testAllowReadCountsPerWindow},
		{"AllowKeysAreIndependent", testAllowKeysAreIndependent},
		{"AllowIsAtomicUnderConcurrency", testAllowAtomicUnderConcurrency},
		{"PeekDoesNotCount", testPeekDoesNotCount},
		{"HitCounts", testHitCounts},
		{"BadArguments", testBadArguments},
		{"AcquireRelease", testAcquireRelease},
		{"AcquireRetryAfterIsTheOldestSlot", testAcquireRetryAfterIsTheOldestSlot},
		{"AcquireSlotsExpire", testAcquireSlotsExpire},
		{"Spend", testSpend},
		{"SpendRejectedOnAFreshWindowStartsIt", testSpendRejectedOnAFreshWindowStartsIt},
		{"SpendIsAtomicUnderConcurrency", testSpendAtomicUnderConcurrency},
		{"Hold", testHold},
		{"HoldBadArguments", testHoldBadArguments},
		{"HoldIsAtomicUnderConcurrency", testHoldAtomicUnderConcurrency},
		{"Draw", testDraw},
		{"DrawIsAtomicUnderConcurrency", testDrawAtomicUnderConcurrency},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t, h)
		})
	}
}

// RunShared runs the tests only a backend shared by every replica can pass:
// two limiters built by the same factory see one count, one budget and one set
// of pending slots. The in-memory limiter cannot pass them by design, which is
// why the Valkey integration test calls this and the unit test does not.
func RunShared(t *testing.T, newLimiter Factory) {
	t.Helper()
	h := newHarness(t, newLimiter)
	t.Run("OneCountForEveryInstance", func(t *testing.T) {
		clk := newClock()
		a := h.newLimiter(t, clk)
		b := h.newLimiter(t, clk)
		ctx := t.Context()

		// The limit is three calls per minute in total, not per instance.
		for _, l := range []ratelimit.Limiter{a, b, a} {
			if ok, _, err := l.Allow(ctx, h.key(t, "shared"), 3, time.Minute); err != nil || !ok {
				t.Fatalf("call under the limit: ok=%v err=%v, want allowed", ok, err)
			}
		}
		if ok, retry, err := b.Allow(ctx, h.key(t, "shared"), 3, time.Minute); err != nil || ok || retry <= 0 {
			t.Fatalf("fourth call on the other instance: ok=%v retry=%v err=%v, want denied", ok, retry, err)
		}
	})

	t.Run("OneReadCountForEveryInstance", func(t *testing.T) {
		clk := newClock()
		a := h.newLimiter(t, clk)
		b := h.newLimiter(t, clk)
		ctx := t.Context()

		for _, l := range []ratelimit.Limiter{a, b} {
			if ok, _, err := l.AllowRead(ctx, h.key(t, "shared-read"), 2, time.Minute); err != nil || !ok {
				t.Fatalf("read call under the limit: ok=%v err=%v, want allowed", ok, err)
			}
		}
		if ok, retry, err := a.AllowRead(ctx, h.key(t, "shared-read"), 2, time.Minute); err != nil || ok || retry <= 0 {
			t.Fatalf("third read call: ok=%v retry=%v err=%v, want denied", ok, retry, err)
		}
	})

	t.Run("OneBudgetForEveryInstance", func(t *testing.T) {
		clk := newClock()
		a := h.newLimiter(t, clk)
		b := h.newLimiter(t, clk)
		ctx := t.Context()

		if ok, _, err := a.Spend(ctx, h.key(t, "bytes"), 60, 100, time.Hour); err != nil || !ok {
			t.Fatalf("first spend: ok=%v err=%v, want allowed", ok, err)
		}
		if ok, _, err := b.Spend(ctx, h.key(t, "bytes"), 40, 100, time.Hour); err != nil || !ok {
			t.Fatalf("second spend on the other instance: ok=%v err=%v, want allowed", ok, err)
		}
		if ok, _, err := b.Spend(ctx, h.key(t, "bytes"), 1, 100, time.Hour); err != nil || ok {
			t.Fatalf("spend over the shared budget: ok=%v err=%v, want denied", ok, err)
		}
	})

	t.Run("OneSlotSetForEveryInstance", func(t *testing.T) {
		clk := newClock()
		a := h.newLimiter(t, clk)
		b := h.newLimiter(t, clk)
		ctx := t.Context()

		for _, l := range []ratelimit.Limiter{a, b} {
			if ok, _, err := l.Acquire(ctx, h.key(t, "pending"), 2, 15*time.Minute); err != nil || !ok {
				t.Fatalf("slot under the limit: ok=%v err=%v, want allowed", ok, err)
			}
		}
		if ok, retry, err := a.Acquire(ctx, h.key(t, "pending"), 2, 15*time.Minute); err != nil || ok || retry <= 0 {
			t.Fatalf("third slot on the first instance: ok=%v retry=%v err=%v, want denied", ok, retry, err)
		}
		// The release from one instance frees the oldest slot for the other.
		if err := b.Release(ctx, h.key(t, "pending")); err != nil {
			t.Fatalf("release: %v", err)
		}
		if ok, _, err := a.Acquire(ctx, h.key(t, "pending"), 2, 15*time.Minute); err != nil || !ok {
			t.Fatalf("slot after the release: ok=%v err=%v, want allowed", ok, err)
		}
	})
}

// clock is the injected time of the suite, so every backend runs the same
// timeline without sleeping.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock {
	return &clock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func testAllowCountsPerWindow(t *testing.T, h *harness) {
	tests := []struct {
		name   string
		limit  int
		window time.Duration
	}{
		{"one per minute", 1, time.Minute},
		{"ten per minute", 10, time.Minute},
		{"thirty per hour", 30, time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := newClock()
			l := h.newLimiter(t, clk)
			for i := range tt.limit {
				ok, _, err := l.Allow(t.Context(), h.key(t, "k"), tt.limit, tt.window)
				if err != nil || !ok {
					t.Fatalf("request %d: ok=%v err=%v, want allowed", i+1, ok, err)
				}
			}
			ok, retry, err := l.Allow(t.Context(), h.key(t, "k"), tt.limit, tt.window)
			if err != nil || ok {
				t.Fatalf("over the limit: ok=%v err=%v, want denied", ok, err)
			}
			if retry <= 0 || retry > tt.window {
				t.Fatalf("retryAfter = %v, want in (0, %v]", retry, tt.window)
			}
			clk.advance(tt.window)
			if ok, _, _ := l.Allow(t.Context(), h.key(t, "k"), tt.limit, tt.window); !ok {
				t.Fatal("not allowed again after the window")
			}
		})
	}
}

// testAllowReadCountsPerWindow keeps the read-side limit on the same window
// and retry-after contract as Allow, including expiry and isolation.
func testAllowReadCountsPerWindow(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	key := h.key(t, "read")
	for i := range 2 {
		if ok, _, err := l.AllowRead(t.Context(), key, 2, time.Minute); err != nil || !ok {
			t.Fatalf("read request %d: ok=%v err=%v, want allowed", i+1, ok, err)
		}
	}
	ok, retry, err := l.AllowRead(t.Context(), key, 2, time.Minute)
	if err != nil || ok || retry <= 0 {
		t.Fatalf("over the read limit: ok=%v retry=%v err=%v, want denied", ok, retry, err)
	}
	clk.advance(time.Minute)
	if ok, _, err := l.AllowRead(t.Context(), key, 2, time.Minute); err != nil || !ok {
		t.Fatalf("after the read window: ok=%v err=%v, want allowed", ok, err)
	}
}

func testAllowKeysAreIndependent(t *testing.T, h *harness) {
	l := h.newLimiter(t, newClock())
	if ok, _, _ := l.Allow(t.Context(), h.key(t, "a"), 1, time.Minute); !ok {
		t.Fatal("a denied")
	}
	if ok, _, _ := l.Allow(t.Context(), h.key(t, "b"), 1, time.Minute); !ok {
		t.Fatal("b denied after a used its quota")
	}
}

// testAllowAtomicUnderConcurrency checks that concurrent callers never get
// more than the limit: checking and counting is one operation.
func testAllowAtomicUnderConcurrency(t *testing.T, h *harness) {
	l := h.newLimiter(t, newClock())
	const (
		limit     = 100
		workers   = 32
		perWorker = 50
	)
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range perWorker {
				if ok, _, err := l.Allow(t.Context(), h.key(t, "shared"), limit, time.Hour); err == nil && ok {
					allowed.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if got := allowed.Load(); got != limit {
		t.Fatalf("allowed = %d, want exactly %d", got, limit)
	}
}

func testPeekDoesNotCount(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	for i := range 3 {
		ok, _, err := l.Peek(t.Context(), h.key(t, "f"), 3, time.Minute)
		if err != nil || !ok {
			t.Fatalf("peek %d denied before 3 hits", i)
		}
		if err := l.Hit(t.Context(), h.key(t, "f"), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if ok, retry, _ := l.Peek(t.Context(), h.key(t, "f"), 3, time.Minute); ok || retry <= 0 || retry > time.Minute {
		t.Fatalf("peek after 3 hits: ok=%v retry=%v, want denied", ok, retry)
	}
	// Peek never counts.
	clk.advance(time.Minute)
	for range 10 {
		if ok, _, _ := l.Peek(t.Context(), h.key(t, "f"), 3, time.Minute); !ok {
			t.Fatal("peek counted as a hit")
		}
	}
	// An unknown key is under every limit.
	if ok, _, _ := l.Peek(t.Context(), h.key(t, "unknown"), 1, time.Minute); !ok {
		t.Fatal("peek on an unknown key denied")
	}
}

func testHitCounts(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	ctx := t.Context()
	for range 5 {
		if err := l.Hit(ctx, h.key(t, "h"), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if ok, _, _ := l.Allow(ctx, h.key(t, "h"), 5, time.Minute); ok {
		t.Fatal("Allow ignored the five hits")
	}
	clk.advance(time.Minute)
	if ok, _, err := l.Allow(ctx, h.key(t, "h"), 5, time.Minute); err != nil || !ok {
		t.Fatalf("after the window: ok=%v err=%v, want allowed", ok, err)
	}
}

func testBadArguments(t *testing.T, h *harness) {
	ctx := t.Context()
	tests := []struct {
		name string
		call func(l ratelimit.Limiter) error
	}{
		{"Allow limit 0", func(l ratelimit.Limiter) error { _, _, err := l.Allow(ctx, h.key(t, "k"), 0, time.Minute); return err }},
		{"Allow window 0", func(l ratelimit.Limiter) error { _, _, err := l.Allow(ctx, h.key(t, "k"), 1, 0); return err }},
		{"Allow negative limit", func(l ratelimit.Limiter) error { _, _, err := l.Allow(ctx, h.key(t, "k"), -1, time.Minute); return err }},
		{"Peek limit 0", func(l ratelimit.Limiter) error { _, _, err := l.Peek(ctx, h.key(t, "k"), 0, time.Minute); return err }},
		{"Peek window 0", func(l ratelimit.Limiter) error { _, _, err := l.Peek(ctx, h.key(t, "k"), 1, 0); return err }},
		{"Hit window 0", func(l ratelimit.Limiter) error { return l.Hit(ctx, h.key(t, "k"), 0) }},
		{"Acquire limit 0", func(l ratelimit.Limiter) error {
			_, _, err := l.Acquire(ctx, h.key(t, "k"), 0, time.Minute)
			return err
		}},
		{"Acquire ttl 0", func(l ratelimit.Limiter) error { _, _, err := l.Acquire(ctx, h.key(t, "k"), 1, 0); return err }},
		{"Spend limit 0", func(l ratelimit.Limiter) error { _, _, err := l.Spend(ctx, h.key(t, "k"), 1, 0, time.Hour); return err }},
		{"Spend window 0", func(l ratelimit.Limiter) error { _, _, err := l.Spend(ctx, h.key(t, "k"), 1, 100, 0); return err }},
		{"Spend negative amount", func(l ratelimit.Limiter) error {
			_, _, err := l.Spend(ctx, h.key(t, "k"), -1, 100, time.Hour)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(h.newLimiter(t, newClock()))
			if !errors.Is(err, ratelimit.ErrBadLimit) {
				t.Fatalf("err = %v, want ratelimit.ErrBadLimit", err)
			}
		})
	}
}

func testAcquireRelease(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	ctx := t.Context()
	for range 2 {
		if ok, _, err := l.Acquire(ctx, h.key(t, "p"), 2, 15*time.Minute); err != nil || !ok {
			t.Fatalf("slot under the limit: ok=%v err=%v, want allowed", ok, err)
		}
	}
	if ok, retry, err := l.Acquire(ctx, h.key(t, "p"), 2, 15*time.Minute); err != nil || ok || retry != 15*time.Minute {
		t.Fatalf("third slot: ok=%v retry=%v err=%v, want denied with 15m", ok, retry, err)
	}
	if err := l.Release(ctx, h.key(t, "p")); err != nil {
		t.Fatal(err)
	}
	if ok, _, err := l.Acquire(ctx, h.key(t, "p"), 2, 15*time.Minute); err != nil || !ok {
		t.Fatalf("slot after a release: ok=%v err=%v, want allowed", ok, err)
	}
	// Release on an unknown key is harmless.
	if err := l.Release(ctx, h.key(t, "nobody")); err != nil {
		t.Fatal(err)
	}
}

// testAcquireRetryAfterIsTheOldestSlot pins the retry-after to the first slot
// that frees up, so a client waits the shortest time that helps.
func testAcquireRetryAfterIsTheOldestSlot(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	ctx := t.Context()
	if ok, _, err := l.Acquire(ctx, h.key(t, "p"), 2, 15*time.Minute); err != nil || !ok {
		t.Fatalf("first slot: ok=%v err=%v", ok, err)
	}
	clk.advance(5 * time.Minute)
	if ok, _, err := l.Acquire(ctx, h.key(t, "p"), 2, 15*time.Minute); err != nil || !ok {
		t.Fatalf("second slot: ok=%v err=%v", ok, err)
	}
	// The first slot expires 10 minutes from now, the second one in 15.
	ok, retry, err := l.Acquire(ctx, h.key(t, "p"), 2, 15*time.Minute)
	if err != nil || ok || retry != 10*time.Minute {
		t.Fatalf("third slot: ok=%v retry=%v err=%v, want denied with 10m", ok, retry, err)
	}
}

func testAcquireSlotsExpire(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	ctx := t.Context()
	for range 2 {
		if ok, _, _ := l.Acquire(ctx, h.key(t, "p"), 2, 15*time.Minute); !ok {
			t.Fatal("slot denied under the limit")
		}
	}
	if ok, _, _ := l.Acquire(ctx, h.key(t, "p"), 2, 15*time.Minute); ok {
		t.Fatal("third slot allowed over the limit")
	}
	clk.advance(15 * time.Minute)
	for i := range 2 {
		if ok, _, err := l.Acquire(ctx, h.key(t, "p"), 2, 15*time.Minute); err != nil || !ok {
			t.Fatalf("slot %d after the ttl: ok=%v err=%v, slots did not expire", i, ok, err)
		}
	}
}

func testSpend(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	ctx := t.Context()
	const limit = 1000

	// Under the budget.
	if ok, _, err := l.Spend(ctx, h.key(t, "k"), 400, limit, time.Hour); err != nil || !ok {
		t.Fatalf("spend 400: ok=%v err=%v, want allowed", ok, err)
	}
	// Exactly at the budget.
	if ok, _, err := l.Spend(ctx, h.key(t, "k"), 600, limit, time.Hour); err != nil || !ok {
		t.Fatalf("spend 600: ok=%v err=%v, want allowed", ok, err)
	}
	// One byte over: refused, with a Retry-After inside the window.
	ok, retry, err := l.Spend(ctx, h.key(t, "k"), 1, limit, time.Hour)
	if err != nil || ok {
		t.Fatalf("spend over the budget: ok=%v err=%v, want denied", ok, err)
	}
	if retry <= 0 || retry > time.Hour {
		t.Fatalf("retryAfter = %v, want in (0, %v]", retry, time.Hour)
	}
	// The refused spend left the budget untouched: a zero-byte spend still
	// fits at the limit.
	if ok, _, err := l.Spend(ctx, h.key(t, "k"), 0, limit, time.Hour); err != nil || !ok {
		t.Fatalf("spend 0 at the budget: ok=%v err=%v, want allowed", ok, err)
	}
	// Another key has its own budget.
	if ok, _, err := l.Spend(ctx, h.key(t, "other"), limit, limit, time.Hour); err != nil || !ok {
		t.Fatalf("other key: ok=%v err=%v, want allowed", ok, err)
	}

	// The window reset frees the whole budget.
	clk.advance(time.Hour)
	if ok, _, err := l.Spend(ctx, h.key(t, "k"), limit, limit, time.Hour); err != nil || !ok {
		t.Fatalf("after the window: ok=%v err=%v, want allowed", ok, err)
	}
}

// testSpendRejectedOnAFreshWindowStartsIt pins that a spend refused on a window
// that has not started yet still starts it, so the next window begins when the
// refusal happened and not when the first spend that fits arrives.
func testSpendRejectedOnAFreshWindowStartsIt(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	ctx := t.Context()
	const (
		limit  = 100
		window = time.Hour
	)
	key := h.key(t, "k")

	// Nothing fits at all, so the spend is refused with a whole window left.
	ok, retry, err := l.Spend(ctx, key, limit+1, limit, window)
	if err != nil || ok || retry != window {
		t.Fatalf("spend over the whole budget on a fresh window: ok=%v retry=%v err=%v, want denied with %v", ok, retry, err, window)
	}
	// Half a window later exactly the budget fits: the refusal opened it.
	clk.advance(window / 2)
	if ok, _, err := l.Spend(ctx, key, limit, limit, window); err != nil || !ok {
		t.Fatalf("whole budget after the refusal: ok=%v err=%v, want allowed", ok, err)
	}
	// One window after the refusal the budget is whole again. Had the refusal
	// left no window behind, this window would only begin now and the budget
	// would still be spent.
	clk.advance(window / 2)
	if ok, _, err := l.Spend(ctx, key, 1, limit, window); err != nil || !ok {
		t.Fatalf("spend at the end of the window the refusal started: ok=%v err=%v, want allowed", ok, err)
	}
}

// testSpendAtomicUnderConcurrency checks that concurrent spends never let the
// total pass the limit.
func testSpendAtomicUnderConcurrency(t *testing.T, h *harness) {
	l := h.newLimiter(t, newClock())
	const (
		limit  = 1000
		amount = 10
		// Twice the number of spends the budget allows.
		workers = 200
	)
	var wg sync.WaitGroup
	var accepted atomic.Int64
	for range workers {
		wg.Go(func() {
			ok, _, err := l.Spend(t.Context(), h.key(t, "k"), amount, limit, time.Hour)
			if err != nil {
				t.Errorf("spend: %v", err)
				return
			}
			if ok {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if got := accepted.Load(); got != limit/amount {
		t.Fatalf("accepted spends = %d, want %d", got, limit/amount)
	}
}
