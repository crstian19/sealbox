//go:build integration

package valkeylimit_test

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/ratelimit/ratelimittest"
	"github.com/crstian19/sealbox/internal/ratelimit/valkeylimit"
	"github.com/crstian19/sealbox/internal/testctr"
)

// newValkeyClient starts a Valkey container on the pinned image and returns a
// client for it. It skips the test when Docker is unavailable, and fails when
// the CI env is set (integration must not silently pass without Valkey). cmd
// replaces the image's default command.
func newValkeyClient(t *testing.T, cmd ...string) valkey.Client {
	t.Helper()
	ctx := t.Context()

	testctr.Pull(ctx, t, testctr.ValkeyImage)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        testctr.ValkeyImage,
			Cmd:          cmd,
			ExposedPorts: []string{"6379/tcp"},
			WaitingFor:   wait.ForLog("Ready to accept connections"),
		},
		Started: true,
	})
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("Docker not available in CI: %v", err)
		}
		t.Skipf("Docker not available: %v", err)
	}
	t.Cleanup(func() {
		// The test context is already cancelled when cleanups run.
		if err := container.Terminate(context.WithoutCancel(ctx)); err != nil {
			t.Logf("terminate container: %v", err)
		}
	})
	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "6379")
	if err != nil {
		t.Fatalf("container port: %v", err)
	}
	client, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{fmt.Sprintf("%s:%s", host, port.Port())}})
	if err != nil {
		t.Fatalf("valkey client: %v", err)
	}
	t.Cleanup(client.Close)
	return client
}

// fakeClock is the injectable clock of the tests that manipulate time.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// TestValkeyConformance runs the shared suite every limiter backend must pass
// against a real Valkey (spec §9).
func TestValkeyConformance(t *testing.T) {
	client := newValkeyClient(t)
	ratelimittest.Run(t, func(t *testing.T, clock ratelimit.Clock) ratelimit.Limiter {
		t.Helper()
		return valkeylimit.New(client, clock)
	})
}

// TestValkeySharesCounters is the replica case: two limiters on the same
// Valkey see one count, one byte budget and one set of pending slots, so N
// replicas allow the limit once, not N times.
func TestValkeySharesCounters(t *testing.T) {
	client := newValkeyClient(t)
	ratelimittest.RunShared(t, func(t *testing.T, clock ratelimit.Clock) ratelimit.Limiter {
		t.Helper()
		return valkeylimit.New(client, clock)
	})
}

// TestValkeyEveryKeyHasATTL checks that no method leaves a key without an
// expiry: a flood of distinct keys must expire instead of filling Valkey.
func TestValkeyEveryKeyHasATTL(t *testing.T) {
	client := newValkeyClient(t)
	l := valkeylimit.New(client, newClock())
	ctx := t.Context()

	// Every method that writes a key, each on a distinct limiter key.
	for i := range 50 {
		if _, _, err := l.Allow(ctx, fmt.Sprintf("flood|%d", i), 1, time.Hour); err != nil {
			t.Fatalf("allow: %v", err)
		}
	}
	if err := l.Hit(ctx, "hits", time.Hour); err != nil {
		t.Fatalf("hit: %v", err)
	}
	if _, _, err := l.Spend(ctx, "bytes", 10, 100, time.Hour); err != nil {
		t.Fatalf("spend: %v", err)
	}
	if _, _, err := l.Acquire(ctx, "pending", 2, 15*time.Minute); err != nil {
		t.Fatalf("acquire: %v", err)
	}

	keys := scanLimiterKeys(t, client)
	if len(keys) != 53 {
		t.Fatalf("limiter keys = %d, want 53 (50 windows, 1 hit, 1 budget, 1 slot set)", len(keys))
	}
	for _, key := range keys {
		ttl, err := client.Do(ctx, client.B().Pttl().Key(key).Build()).ToInt64()
		if err != nil {
			t.Fatalf("pttl %q: %v", key, err)
		}
		if ttl <= 0 {
			t.Errorf("key %q has no TTL (pttl %d): a flood of distinct keys would fill Valkey", key, ttl)
		}
		if ttl > time.Hour.Milliseconds() {
			t.Errorf("key %q TTL = %d ms, longer than the window", key, ttl)
		}
	}
}

// TestValkeyFailureNeverAllows breaks the connection and checks that every
// method reports the fault instead of counting the call: the caller then
// answers the uniform 503.
func TestValkeyFailureNeverAllows(t *testing.T) {
	client := newValkeyClient(t)
	l := valkeylimit.New(client, newClock())
	ctx := t.Context()

	// Warm the script cache so a failure below is the connection, not a
	// missing script.
	if _, _, err := l.Allow(ctx, "warm", 1, time.Minute); err != nil {
		t.Fatalf("warmup: %v", err)
	}
	client.Close()

	decisions := []struct {
		name string
		call func() (bool, time.Duration, error)
	}{
		{"Allow", func() (bool, time.Duration, error) { return l.Allow(ctx, "k", 1, time.Minute) }},
		{"Peek", func() (bool, time.Duration, error) { return l.Peek(ctx, "k", 1, time.Minute) }},
		{"Acquire", func() (bool, time.Duration, error) { return l.Acquire(ctx, "k", 1, time.Minute) }},
		{"Spend", func() (bool, time.Duration, error) { return l.Spend(ctx, "k", 1, 100, time.Minute) }},
	}
	for _, d := range decisions {
		ok, _, err := d.call()
		if err == nil {
			t.Errorf("%s with a closed client: no error, want one", d.name)
		}
		if ok {
			t.Errorf("%s with a closed client: allowed, a fault must never let the call through", d.name)
		}
	}
	if err := l.Hit(ctx, "k", time.Minute); err == nil {
		t.Error("Hit with a closed client: no error, want one")
	}
	if err := l.Release(ctx, "k"); err == nil {
		t.Error("Release with a closed client: no error, want one")
	}
}

// scanLimiterKeys returns every key of the limiter namespace.
func scanLimiterKeys(t *testing.T, client valkey.Client) []string {
	t.Helper()
	ctx := t.Context()
	var keys []string
	var cursor uint64
	for {
		scan, err := client.Do(ctx, client.B().Scan().Cursor(cursor).Match("sb:rl:*").Count(100).Build()).AsScanEntry()
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		keys = append(keys, scan.Elements...)
		cursor = scan.Cursor
		if cursor == 0 {
			return keys
		}
	}
}

// TestValkeyPeekAfterFailedSave puts the server in the state a failed
// background save leaves it in (MISCONF, every write refused): Peek only reads,
// so it must answer, while a count is a limiter fault and never a pass.
func TestValkeyPeekAfterFailedSave(t *testing.T) {
	// The server user cannot write to /, so the save fails.
	client := newValkeyClient(t, "valkey-server", "--dir", "/", "--save", "3600 1")
	l := valkeylimit.New(client, newClock())
	ctx := t.Context()

	if ok, _, err := l.Allow(ctx, "peeked", 1, time.Minute); err != nil || !ok {
		t.Fatalf("allow before the failed save = %v, %v", ok, err)
	}
	if err := client.Do(ctx, client.B().Bgsave().Build()).Error(); err != nil {
		t.Fatalf("bgsave: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := client.Do(ctx, client.B().Set().Key("probe").Value("1").Build()).Error()
		if err != nil {
			if !strings.Contains(err.Error(), "MISCONF") {
				t.Fatalf("probe write: %v, want MISCONF", err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the failed save never blocked writes")
		}
		time.Sleep(50 * time.Millisecond)
	}

	if ok, _, err := l.Peek(ctx, "peeked", 1, time.Minute); err != nil || ok {
		t.Fatalf("peek of a full key = %v, %v, want refused without an error", ok, err)
	}
	if ok, _, err := l.AllowRead(ctx, "counted", 1, time.Minute); err == nil || ok {
		t.Fatalf("count that cannot be written = %v, %v, want an error", ok, err)
	}
}

// TestValkeyFullCreatesABoundedNumberOfKeys floods a Valkey at maxmemory with
// keys a client can make up. The read-side scripts may grow past maxmemory, so
// only this bound keeps the server below its container limit, where the kernel
// kills it and every secret is lost.
func TestValkeyFullCreatesABoundedNumberOfKeys(t *testing.T) {
	client := newValkeyClient(t)
	l := valkeylimit.New(client, newClock())
	ctx := t.Context()
	const budget, flood, workers = 10_000, 12_000, 50

	if ok, _, err := l.AllowRead(ctx, "read|known", 2, time.Minute); err != nil || !ok {
		t.Fatalf("allow read below maxmemory = %v, %v", ok, err)
	}
	if err := client.Do(ctx, client.B().ConfigSet().ParameterValue().ParameterValue("maxmemory", "1").Build()).Error(); err != nil {
		t.Fatalf("set maxmemory: %v", err)
	}
	before := usedMemory(t, client)

	var refusedHits, refusedReads atomic.Int64
	run := func(call func(i int)) {
		var wg sync.WaitGroup
		for w := range workers {
			wg.Go(func() {
				for i := w; i < flood; i += workers {
					call(i)
				}
			})
		}
		wg.Wait()
	}
	run(func(i int) {
		if err := l.Hit(ctx, fmt.Sprintf("failed|%040d", i), time.Minute); err != nil {
			refusedHits.Add(1)
		}
	})
	run(func(i int) {
		if ok, _, err := l.AllowRead(ctx, fmt.Sprintf("read|%040d", i), 2, time.Minute); err != nil || !ok {
			refusedReads.Add(1)
		}
	})

	// Every scope has its own budget, plus the known key and the two budgets.
	keys, err := client.Do(ctx, client.B().Dbsize().Build()).ToInt64()
	if err != nil {
		t.Fatalf("dbsize: %v", err)
	}
	if want := int64(2*budget + 3); keys != want {
		t.Fatalf("%d keys after the flood, want %d", keys, want)
	}
	// A failed read that could not be counted is a fault, never a pass; a read
	// that could not be counted passes, so existing records stay readable.
	if got := refusedHits.Load(); got != flood-budget {
		t.Fatalf("%d failed reads reported as not counted, want %d", got, flood-budget)
	}
	if got := refusedReads.Load(); got != 0 {
		t.Fatalf("%d reads refused on a full server, want 0", got)
	}
	growth := usedMemory(t, client) - before
	t.Logf("growth past maxmemory: %d bytes for %d keys (%d per key)", growth, keys, growth/keys)
	if perWindow := growth / 2; 2*4*perWindow > 32<<20 {
		t.Fatalf("four scopes over two windows would take %d bytes, more than half of the 64 MiB headroom", 8*perWindow)
	}

	// A key that exists keeps its limit with the budget spent.
	if ok, _, err := l.AllowRead(ctx, "read|known", 2, time.Minute); err != nil || !ok {
		t.Fatalf("second read of a known key = %v, %v, want allowed", ok, err)
	}
	if ok, retry, err := l.AllowRead(ctx, "read|known", 2, time.Minute); err != nil || ok || retry <= 0 {
		t.Fatalf("third read of a known key = %v, %v, %v, want refused", ok, retry, err)
	}
	// The per-address scope still counts: the flood did not touch its budget.
	for i := range 3 {
		ok, _, err := l.AllowRead(ctx, "calls|ip4:198.51.100.1", 2, time.Minute)
		if err != nil || ok != (i < 2) {
			t.Fatalf("call %d of an address = %v, %v", i, ok, err)
		}
	}
	// Creation stays refused.
	if ok, _, err := l.Allow(ctx, "create|ip4:198.51.100.1", 2, time.Minute); err == nil || ok {
		t.Fatalf("create on a full server = %v, %v, want an error", ok, err)
	}
}

// usedMemory returns Valkey's used_memory in bytes.
func usedMemory(t *testing.T, client valkey.Client) int64 {
	t.Helper()
	info, err := client.Do(t.Context(), client.B().Info().Section("memory").Build()).ToString()
	if err != nil {
		t.Fatalf("info memory: %v", err)
	}
	for line := range strings.SplitSeq(info, "\r\n") {
		if v, ok := strings.CutPrefix(line, "used_memory:"); ok {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatalf("parse %q: %v", line, err)
			}
			return n
		}
	}
	t.Fatal("used_memory missing from INFO memory")
	return 0
}
