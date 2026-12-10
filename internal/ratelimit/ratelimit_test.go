package ratelimit

import (
	"fmt"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func TestAllow(t *testing.T) {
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
			l := NewMemLimiter(clk, 0)
			for i := range tt.limit {
				ok, _, err := l.Allow(t.Context(), "k", tt.limit, tt.window)
				if err != nil || !ok {
					t.Fatalf("request %d: ok=%v err=%v, want allowed", i+1, ok, err)
				}
			}
			ok, retry, err := l.Allow(t.Context(), "k", tt.limit, tt.window)
			if err != nil || ok {
				t.Fatalf("over the limit: ok=%v err=%v, want denied", ok, err)
			}
			if retry <= 0 || retry > tt.window {
				t.Fatalf("retryAfter = %v, want in (0, %v]", retry, tt.window)
			}
			clk.Advance(tt.window)
			if ok, _, _ := l.Allow(t.Context(), "k", tt.limit, tt.window); !ok {
				t.Fatal("not allowed again after the window")
			}
		})
	}
}

func TestKeysAreIndependent(t *testing.T) {
	l := NewMemLimiter(newClock(), 0)
	if ok, _, _ := l.Allow(t.Context(), "a", 1, time.Minute); !ok {
		t.Fatal("a denied")
	}
	if ok, _, _ := l.Allow(t.Context(), "b", 1, time.Minute); !ok {
		t.Fatal("b denied after a used its quota")
	}
}

func TestPeekAndHit(t *testing.T) {
	clk := newClock()
	l := NewMemLimiter(clk, 0)
	for i := range 3 {
		ok, _, err := l.Peek(t.Context(), "f", 3, time.Minute)
		if err != nil || !ok {
			t.Fatalf("peek %d denied before 3 hits", i)
		}
		if err := l.Hit(t.Context(), "f", time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if ok, retry, _ := l.Peek(t.Context(), "f", 3, time.Minute); ok || retry <= 0 {
		t.Fatalf("peek after 3 hits: ok=%v retry=%v, want denied", ok, retry)
	}
	// Peek never counts.
	clk.Advance(time.Minute)
	for range 10 {
		if ok, _, _ := l.Peek(t.Context(), "f", 3, time.Minute); !ok {
			t.Fatal("peek counted as a hit")
		}
	}
}

func TestAcquireRelease(t *testing.T) {
	clk := newClock()
	l := NewMemLimiter(clk, 0)
	for range 2 {
		if ok, _, _ := l.Acquire(t.Context(), "p", 2, 15*time.Minute); !ok {
			t.Fatal("slot denied under the limit")
		}
	}
	if ok, retry, _ := l.Acquire(t.Context(), "p", 2, 15*time.Minute); ok || retry != 15*time.Minute {
		t.Fatalf("third slot: ok=%v retry=%v, want denied with 15m", ok, retry)
	}
	if err := l.Release(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	if ok, _, _ := l.Acquire(t.Context(), "p", 2, 15*time.Minute); !ok {
		t.Fatal("slot denied after a release")
	}
	clk.Advance(15 * time.Minute)
	for range 2 {
		if ok, _, _ := l.Acquire(t.Context(), "p", 2, 15*time.Minute); !ok {
			t.Fatal("slots did not expire")
		}
	}
	// Release on an unknown key is harmless.
	if err := l.Release(t.Context(), "nobody"); err != nil {
		t.Fatal(err)
	}
}

func TestBadLimits(t *testing.T) {
	l := NewMemLimiter(newClock(), 0)
	if _, _, err := l.Allow(t.Context(), "k", 0, time.Minute); err == nil {
		t.Error("Allow with limit 0: no error")
	}
	if _, _, err := l.Peek(t.Context(), "k", 1, 0); err == nil {
		t.Error("Peek with window 0: no error")
	}
	if _, _, err := l.Acquire(t.Context(), "k", 1, 0); err == nil {
		t.Error("Acquire with ttl 0: no error")
	}
}

// A flood of distinct keys never grows the limiter past its cap, and stays
// cheap: eviction is O(1), so a million keys run in well under a second.
func TestMemoryBound(t *testing.T) {
	l := NewMemLimiter(newClock(), 1000)
	start := time.Now()
	for i := range 1_000_000 {
		if _, _, err := l.Allow(t.Context(), fmt.Sprintf("k%d", i), 1, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	if n := l.Len(); n != 1000 {
		t.Fatalf("tracked keys = %d, want the cap 1000", n)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("1M distinct keys took %v; eviction is not O(1)", d)
	}
}

func TestLRUKeepsActiveKeys(t *testing.T) {
	l := NewMemLimiter(newClock(), 2)
	_, _, _ = l.Allow(t.Context(), "hot", 1, time.Hour) // hot is now at its limit
	_, _, _ = l.Allow(t.Context(), "cold", 1, time.Hour)
	_, _, _ = l.Peek(t.Context(), "hot", 1, time.Hour)  // Peek does not refresh
	_, _, _ = l.Allow(t.Context(), "hot", 1, time.Hour) // denied, but refreshes hot
	_, _, _ = l.Allow(t.Context(), "new", 1, time.Hour) // evicts cold, not hot
	if ok, _, _ := l.Allow(t.Context(), "hot", 1, time.Hour); ok {
		t.Fatal("the active key was evicted, resetting its limit")
	}
}

func TestConcurrentAllow(t *testing.T) {
	l := NewMemLimiter(newClock(), 0)
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() {
			for range 100 {
				if ok, _, _ := l.Allow(t.Context(), "shared", 500, time.Hour); ok {
					allowed.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if allowed.Load() != 500 {
		t.Fatalf("allowed = %d, want exactly 500", allowed.Load())
	}
}

func TestKeysHideIDsAndTokens(t *testing.T) {
	id := []byte("0123456789abcdef")
	tok := []byte(strings.Repeat("t", 32))
	for _, k := range []string{IDKey(id), TokenKey(tok)} {
		if strings.Contains(k, string(id)) || strings.Contains(k, string(tok)) {
			t.Fatalf("key %q contains the raw value", k)
		}
	}
	if IDKey(id) == IDKey([]byte("0123456789abcdeX")) {
		t.Fatal("different ids share a key")
	}
}

func TestIPKey(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		same bool
	}{
		{"same IPv4", "192.0.2.1", "192.0.2.1", true},
		{"different IPv4", "192.0.2.1", "192.0.2.2", false},
		{"same IPv6 /64", "2001:db8:1:2::1", "2001:db8:1:2:ffff::9", true},
		{"different IPv6 /64", "2001:db8:1:2::1", "2001:db8:1:3::1", false},
		{"IPv4-mapped IPv6 is IPv4", "::ffff:192.0.2.1", "192.0.2.1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IPKey(tt.a) == IPKey(tt.b); got != tt.same {
				t.Fatalf("IPKey(%s) == IPKey(%s) is %v, want %v", tt.a, tt.b, got, tt.same)
			}
		})
	}
}

func TestClientIP(t *testing.T) {
	proxies, err := ParseTrustedProxies("10.0.0.0/8, 2001:db8:ffff::/48")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		peer    string
		xff     string
		trusted []netip.Prefix
		want    string
	}{
		{"no proxies: peer, XFF ignored", "203.0.113.7:4000", "1.2.3.4", nil, "203.0.113.7"},
		{"untrusted peer spoofing XFF", "203.0.113.7:4000", "1.2.3.4", proxies, "203.0.113.7"},
		{"trusted proxy: right-most untrusted", "10.0.0.5:4000", "1.2.3.4, 198.51.100.9", proxies, "198.51.100.9"},
		{"skips trusted hops", "10.0.0.5:4000", "198.51.100.9, 10.1.1.1, 10.2.2.2", proxies, "198.51.100.9"},
		{"client-injected left value is not used", "10.0.0.5:4000", "6.6.6.6, 198.51.100.9", proxies, "198.51.100.9"},
		{"garbage in the chain falls back to the peer", "10.0.0.5:4000", "198.51.100.9, not-an-ip", proxies, "10.0.0.5"},
		{"all hops trusted: peer", "10.0.0.5:4000", "10.9.9.9", proxies, "10.0.0.5"},
		{"no XFF from trusted proxy: peer", "10.0.0.5:4000", "", proxies, "10.0.0.5"},
		{"IPv6 trusted proxy", "[2001:db8:ffff::1]:4000", "2001:db8:1::5", proxies, "2001:db8:1::5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
			r.RemoteAddr = tt.peer
			if tt.xff != "" {
				r.Header.Set("X-Forwarded-For", tt.xff)
			}
			if got := ClientIP(r, tt.trusted); got != tt.want {
				t.Fatalf("ClientIP = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseTrustedProxies(t *testing.T) {
	if _, err := ParseTrustedProxies("10.0.0.0/8,nope"); err == nil {
		t.Fatal("invalid CIDR accepted")
	}
	got, err := ParseTrustedProxies(" 10.1.2.3/8 , ")
	if err != nil || len(got) != 1 || got[0].String() != "10.0.0.0/8" {
		t.Fatalf("got %v, %v; want [10.0.0.0/8]", got, err)
	}
}

// TestParsePrefixes covers the parser the network lists share: CIDRs and bare
// addresses, IPv4 and IPv6, masking, and an error for anything else.
func TestParsePrefixes(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		want  []string
		isErr bool
	}{
		{name: "empty", in: "", want: nil},
		{name: "only separators", in: " , ,", want: nil},
		{name: "IPv4 CIDR", in: "10.0.0.0/8", want: []string{"10.0.0.0/8"}},
		{name: "IPv6 CIDR", in: "2001:db8::/32", want: []string{"2001:db8::/32"}},
		{name: "bare IPv4 is a /32", in: "203.0.113.7", want: []string{"203.0.113.7/32"}},
		{name: "bare IPv6 is a /128", in: "2001:db8::5", want: []string{"2001:db8::5/128"}},
		{name: "masked", in: "10.1.2.3/8", want: []string{"10.0.0.0/8"}},
		{name: "surrounding spaces", in: " 10.0.0.0/8 , 192.168.0.0/16 ", want: []string{"10.0.0.0/8", "192.168.0.0/16"}},
		{name: "hostname is not an address", in: "office", isErr: true},
		{name: "prefix too long", in: "10.0.0.0/33", isErr: true},
		{name: "bad CIDR", in: "10.0.0.0/8/8", isErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePrefixes(tt.in)
			if (err != nil) != tt.isErr {
				t.Fatalf("ParsePrefixes(%q) err = %v, want error %v", tt.in, err, tt.isErr)
			}
			if tt.isErr {
				return
			}
			gotText := make([]string, len(got))
			for i, p := range got {
				gotText[i] = p.String()
			}
			if len(gotText) != len(tt.want) {
				t.Fatalf("ParsePrefixes(%q) = %v, want %v", tt.in, gotText, tt.want)
			}
			for i := range tt.want {
				if gotText[i] != tt.want[i] {
					t.Fatalf("ParsePrefixes(%q) = %v, want %v", tt.in, gotText, tt.want)
				}
			}
		})
	}
}

// TestContains covers the membership check of the network lists: IPv4, IPv6,
// the IPv4-mapped form, an empty list and an unparsable address.
func TestContains(t *testing.T) {
	list, err := ParsePrefixes("10.0.0.0/8,2001:db8::/32,192.0.2.10")
	if err != nil {
		t.Fatalf("ParsePrefixes: %v", err)
	}
	tests := []struct {
		ip   string
		want bool
	}{
		{"10.1.2.3", true},
		{"2001:db8::1", true},
		{"192.0.2.10", true},
		{"192.0.2.11", false},
		{"11.0.0.1", false},
		{"2001:db9::1", false},
		{"::ffff:10.1.2.3", true}, // IPv4-mapped form of an IPv4 in the list
		{"not-an-ip", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := Contains(list, tt.ip); got != tt.want {
			t.Errorf("Contains(%q) = %v, want %v", tt.ip, got, tt.want)
		}
	}
	if Contains(nil, "10.1.2.3") {
		t.Error("an empty list must contain nothing")
	}
}

// TestSpend covers the byte budget of the upload quota (§9): a spend exactly
// at the limit passes, the next byte does not, a refused spend costs nothing,
// and the window resets the total.
func TestSpend(t *testing.T) {
	clk := newClock()
	l := NewMemLimiter(clk, 0)
	ctx := t.Context()
	const limit = 1000

	// Under the budget.
	if ok, _, err := l.Spend(ctx, "k", 400, limit, time.Hour); err != nil || !ok {
		t.Fatalf("spend 400: ok=%v err=%v, want allowed", ok, err)
	}
	// Exactly at the budget.
	if ok, _, err := l.Spend(ctx, "k", 600, limit, time.Hour); err != nil || !ok {
		t.Fatalf("spend 600: ok=%v err=%v, want allowed", ok, err)
	}
	// One byte over: refused, with a Retry-After inside the window.
	ok, retry, err := l.Spend(ctx, "k", 1, limit, time.Hour)
	if err != nil || ok {
		t.Fatalf("spend over the budget: ok=%v err=%v, want denied", ok, err)
	}
	if retry <= 0 || retry > time.Hour {
		t.Fatalf("retryAfter = %v, want in (0, %v]", retry, time.Hour)
	}
	// The refused spend left the budget untouched: a zero-byte spend still
	// fits at the limit.
	if ok, _, err := l.Spend(ctx, "k", 0, limit, time.Hour); err != nil || !ok {
		t.Fatalf("spend 0 at the budget: ok=%v err=%v, want allowed", ok, err)
	}
	// Another key has its own budget.
	if ok, _, err := l.Spend(ctx, "other", limit, limit, time.Hour); err != nil || !ok {
		t.Fatalf("other key: ok=%v err=%v, want allowed", ok, err)
	}

	// The window reset frees the whole budget.
	clk.Advance(time.Hour)
	if ok, _, err := l.Spend(ctx, "k", limit, limit, time.Hour); err != nil || !ok {
		t.Fatalf("after the window: ok=%v err=%v, want allowed", ok, err)
	}
}

// TestSpendBadArgs checks the argument guard of the budget.
func TestSpendBadArgs(t *testing.T) {
	l := NewMemLimiter(newClock(), 0)
	ctx := t.Context()
	tests := []struct {
		name   string
		amount int64
		limit  int64
		window time.Duration
	}{
		{"zero limit", 1, 0, time.Hour},
		{"negative limit", 1, -1, time.Hour},
		{"zero window", 1, 100, 0},
		{"negative amount", -1, 100, time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if ok, _, err := l.Spend(ctx, "k", tt.amount, tt.limit, tt.window); err == nil || ok {
				t.Fatalf("Spend(amount=%d limit=%d window=%v) = ok=%v err=%v, want an error", tt.amount, tt.limit, tt.window, ok, err)
			}
		})
	}
}

// TestSpendConcurrent checks that concurrent spends never let the total pass
// the limit: the budget is checked and taken under the same lock.
func TestSpendConcurrent(t *testing.T) {
	l := NewMemLimiter(newClock(), 0)
	ctx := t.Context()
	const (
		limit = 1000
		spend = 10
		// 2x the number of spends the budget allows.
		workers = 200
	)
	var wg sync.WaitGroup
	var accepted atomic.Int64
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, _, err := l.Spend(ctx, "k", spend, limit, time.Hour)
			if err != nil {
				t.Errorf("spend: %v", err)
				return
			}
			if ok {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := accepted.Load(); got != limit/spend {
		t.Fatalf("accepted spends = %d, want %d", got, limit/spend)
	}
}
