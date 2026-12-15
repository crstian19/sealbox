package ratelimittest

import (
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/ratelimit"
)

// testHold covers the life of a hold: taken, refused to others, renewed by its
// holder, freed by a drop or by not renewing.
func testHold(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	ctx := t.Context()
	key := h.key(t, "file")
	const ttl = 30 * time.Second

	take := func(holder string, weight int64, want bool) time.Duration {
		t.Helper()
		ok, retry, err := l.Hold(ctx, key, holder, weight, 10, ttl)
		if err != nil || ok != want {
			t.Fatalf("hold %s of %d: ok=%v err=%v, want %v", holder, weight, ok, err, want)
		}
		return retry
	}
	take("a", 6, true)
	clk.advance(10 * time.Second)
	take("b", 4, true)
	// Full: the wait is until the oldest hold runs out.
	if retry := take("c", 1, false); retry != 20*time.Second {
		t.Fatalf("retry = %s, want 20s", retry)
	}
	// A renewal is not a second hold, and it may change its weight.
	take("a", 6, true)
	take("a", 5, true)
	take("c", 1, true)
	take("a", 6, false)

	// A drop frees only its own holder, and an unknown holder frees nothing.
	for _, holder := range []string{"nobody", "b"} {
		if err := l.Drop(ctx, key, holder); err != nil {
			t.Fatalf("drop %s: %v", holder, err)
		}
	}
	take("d", 5, false)
	take("d", 4, true)

	// Holders that stop renewing are gone after one ttl: this is what a crashed
	// replica leaves behind.
	clk.advance(ttl - time.Millisecond)
	take("e", 10, false)
	clk.advance(time.Millisecond)
	take("e", 10, true)
	// A lapsed holder cannot take its place back while it is occupied.
	take("a", 1, false)
	take("f", 11, false)
}

func testHoldBadArguments(t *testing.T, h *harness) {
	l := h.newLimiter(t, newClock())
	for _, tc := range []struct {
		weight, limit int64
		ttl           time.Duration
	}{{0, 1, time.Second}, {1, 0, time.Second}, {1, 1, 0}} {
		if _, _, err := l.Hold(t.Context(), h.key(t, "bad"), "a", tc.weight, tc.limit, tc.ttl); !errors.Is(err, ratelimit.ErrBadLimit) {
			t.Fatalf("hold %+v: %v, want ErrBadLimit", tc, err)
		}
	}
}

func testHoldAtomicUnderConcurrency(t *testing.T, h *harness) {
	l := h.newLimiter(t, newClock())
	key := h.key(t, "race")
	var won atomic.Int64
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			ok, _, err := l.Hold(t.Context(), key, strconv.Itoa(i), 1, 3, time.Minute)
			if err != nil {
				t.Errorf("hold: %v", err)
			}
			if ok {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 3 {
		t.Fatalf("%d holders won, want 3", won.Load())
	}
}

// testDraw covers a byte budget: refused draws take nothing, unused bytes come
// back, and a refund never grows a budget past its limit.
func testDraw(t *testing.T, h *harness) {
	clk := newClock()
	l := h.newLimiter(t, clk)
	key := h.key(t, "grant")
	const gib = 1 << 30
	draw := func(amount int64, want bool) time.Duration {
		t.Helper()
		ok, retry, err := l.Draw(t.Context(), key, amount, 5*gib, 10*time.Minute)
		if err != nil || ok != want {
			t.Fatalf("draw %d: ok=%v err=%v, want %v", amount, ok, err, want)
		}
		return retry
	}
	draw(4*gib, true)
	clk.advance(time.Minute)
	if retry := draw(gib+1, false); retry != 9*time.Minute {
		t.Fatalf("retry = %s, want 9m", retry)
	}
	draw(gib, true)
	draw(1, false)
	draw(-gib, true)
	draw(gib, true)
	draw(1, false)
	draw(-50*gib, true)
	draw(5*gib+1, false)
	draw(5*gib, true)
	// A refund after the window is over is worth nothing.
	clk.advance(10 * time.Minute)
	draw(-gib, true)
	draw(5*gib, true)
	draw(1, false)
	if _, _, err := l.Draw(t.Context(), key, 1, 0, time.Minute); !errors.Is(err, ratelimit.ErrBadLimit) {
		t.Fatalf("draw without a limit: %v, want ErrBadLimit", err)
	}
}

func testDrawAtomicUnderConcurrency(t *testing.T, h *harness) {
	l := h.newLimiter(t, newClock())
	key := h.key(t, "race")
	var drawn atomic.Int64
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			ok, _, err := l.Draw(t.Context(), key, 10, 100, time.Minute)
			if err != nil {
				t.Errorf("draw: %v", err)
			}
			if ok {
				drawn.Add(10)
			}
		})
	}
	wg.Wait()
	if drawn.Load() != 100 {
		t.Fatalf("drew %d from a budget of 100", drawn.Load())
	}
}
