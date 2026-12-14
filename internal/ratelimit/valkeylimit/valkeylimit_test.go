//go:build integration

package valkeylimit_test

import (
	"fmt"
	"os"
	"sync"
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
// the CI env is set (integration must not silently pass without Valkey).
func newValkeyClient(t *testing.T) valkey.Client {
	t.Helper()
	ctx := t.Context()

	image := testctr.Mirror("valkey/valkey:9.1@sha256:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508")
	testctr.Pull(ctx, t, image)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        image,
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
		if err := container.Terminate(ctx); err != nil {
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
