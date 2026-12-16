// Package valkeylimit implements ratelimit.Limiter in Valkey, so a deployment
// with several replicas counts every client once instead of once per replica
// . The in-memory ratelimit.MemLimiter stays for dev and tests; no
// setting chooses between them, the store does.
//
// Every method is one Lua script: a counter is never read in Go and written
// back. Every key carries a TTL: the window hash dies when its window ends and
// the slot set dies with its last slot. A TTL alone does not bound a flood of
// distinct keys, so a full Valkey takes a fixed number of new ones a minute
// (readWindow). Keys are the ones the callers build (hashed ids
// and tokens, IPv6 grouped by /64, trusted proxies already applied); this
// package only namespaces them under "sb:rl:", like the store's "sb:".
//
// A fault is never a pass: every method returns the error and reports nothing
// as allowed, and the caller answers the uniform 503, the same one a down
// store gets.
package valkeylimit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/ratelimit"
)

// Backend implements ratelimit.Limiter with the counters in Valkey.
type Backend struct {
	client valkey.Client
	clock  ratelimit.Clock
}

// New returns a Limiter that keeps its counters in client. Pass the same clock
// the store uses, so one clock drives both in a test.
func New(client valkey.Client, clock ratelimit.Clock) *Backend {
	return &Backend{client: client, clock: clock}
}

// keyPrefix namespaces the limiter keys next to the store's "sb:" keys.
const keyPrefix = "sb:rl:"

// windowKey holds the count, the window reset and the byte budget of one
// limiter key. Allow, Peek, Hit and Spend share it, so a key has one window
// whatever method counts it.
func windowKey(key string) string { return keyPrefix + key }

// slotKey holds the pending slots of one limiter key as a sorted set scored by
// slot expiry: the oldest slot is the first to free up.
func slotKey(key string) string { return keyPrefix + key + ":slots" }

// Allow implements ratelimit.Limiter.
func (b *Backend) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return false, 0, ratelimit.ErrBadLimit
	}
	return b.window(ctx, "allow", key, int64(limit), 0, window)
}

// AllowRead implements ratelimit.Limiter. Read-side buckets keep counting on a
// full Valkey (readWindow); creation keeps using Allow and keeps refusing there.
// A call that found no room for its key passes uncounted: the client did
// nothing wrong, and refusing it would make existing records unreadable.
func (b *Backend) AllowRead(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return false, 0, ratelimit.ErrBadLimit
	}
	ok, retry, err := b.readWindow(ctx, "allow", key, int64(limit), window)
	if errors.Is(err, errNoRoom) {
		return true, 0, nil
	}
	return ok, retry, err
}

// Peek implements ratelimit.Limiter.
func (b *Backend) Peek(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return false, 0, ratelimit.ErrBadLimit
	}
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	res := peekScript.Exec(ctx, b.client, []string{windowKey(key)}, []string{
		b.now(),
		strconv.Itoa(limit),
	})
	return decision(res, "peek")
}

// Hit implements ratelimit.Limiter. It is only used by the failed-read
// counters, a read-side bucket, so it keeps counting on a full Valkey. A guess
// that found no room for its key is an error, never an uncounted 404.
func (b *Backend) Hit(ctx context.Context, key string, window time.Duration) error {
	if window <= 0 {
		return ratelimit.ErrBadLimit
	}
	_, _, err := b.readWindow(ctx, "hit", key, 0, window)
	return err
}

// Acquire implements ratelimit.Limiter.
func (b *Backend) Acquire(ctx context.Context, key string, limit int, ttl time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || ttl <= 0 {
		return false, 0, ratelimit.ErrBadLimit
	}
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	// A unique member per slot: two slots taken in the same millisecond, from
	// any replica, must both count. The score alone cannot tell them apart.
	member, err := slotMember()
	if err != nil {
		return false, 0, err
	}
	res := acquireScript.Exec(ctx, b.client, []string{slotKey(key)}, []string{
		b.now(),
		strconv.Itoa(limit),
		strconv.FormatInt(ttlMillis(ttl), 10),
		member,
	})
	return decision(res, "acquire")
}

// Release implements ratelimit.Limiter.
func (b *Backend) Release(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	res := releaseScript.Exec(ctx, b.client, []string{slotKey(key)}, nil)
	if err := res.Error(); err != nil {
		return fmt.Errorf("valkeylimit: release: %w", err)
	}
	if _, err := res.ToInt64(); err != nil {
		return fmt.Errorf("valkeylimit: release: %w", err)
	}
	return nil
}

// Spend implements ratelimit.Limiter.
func (b *Backend) Spend(ctx context.Context, key string, amount, limit int64, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 || amount < 0 {
		return false, 0, ratelimit.ErrBadLimit
	}
	return b.window(ctx, "spend", key, limit, amount, window)
}

// window runs the create-side window script in one of its three modes.
func (b *Backend) window(ctx context.Context, mode, key string, limit, amount int64, window time.Duration) (bool, time.Duration, error) {
	return b.windowWith(ctx, windowScript, mode, key, limit, amount, window)
}

// maxCountsWhenFull is how many calls a minute may create a key while Valkey is
// at maxmemory, for each scope. Clients choose ids and tokens, so without it
// the allow-oom script would grow past maxmemory until the server is killed and
// every secret is lost. Two windows of four scopes at about 200 bytes a key are
// 16 MB, a quarter of the 64 MiB the chart leaves above maxmemory.
const maxCountsWhenFull = 10_000

// errNoRoom reports a call that a full Valkey did not count.
var errNoRoom = errors.New("valkeylimit: no room for a new counter")

// readWindow counts one call of a read-side bucket. Below maxmemory it is the
// plain window script, which Valkey refuses at its first write when it is full.
// Then the call may create its key while the scope has budget left, and after
// that it counts only on a key that exists; errNoRoom means it was not counted.
// The budget is per scope, so a flood of made-up ids cannot use up the one of
// the per-address limits.
func (b *Backend) readWindow(ctx context.Context, mode, key string, limit int64, window time.Duration) (bool, time.Duration, error) {
	ok, retry, err := b.window(ctx, mode, key, limit, 0, window)
	if err == nil || !strings.Contains(err.Error(), "OOM command not allowed") {
		return ok, retry, err
	}
	scope, _, _ := strings.Cut(key, "|")
	room, _, err := b.windowWith(ctx, readWindowScript, "allow", "full|"+scope, maxCountsWhenFull, 0, time.Minute)
	if err != nil {
		return false, 0, err
	}
	script := knownWindowScript
	if room {
		script = readWindowScript
	}
	return b.windowWith(ctx, script, mode, key, limit, 0, window)
}

// windowWith runs one of the window scripts in its allow, hit or spend mode.
func (b *Backend) windowWith(ctx context.Context, script *valkey.Lua, mode, key string, limit, amount int64, window time.Duration) (bool, time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	res := script.Exec(ctx, b.client, []string{windowKey(key)}, []string{
		b.now(),
		strconv.FormatInt(ttlMillis(window), 10),
		mode,
		strconv.FormatInt(limit, 10),
		strconv.FormatInt(amount, 10),
	})
	return decision(res, mode)
}

// now is the injected clock in epoch milliseconds, the only time the scripts
// trust: server TTLs are relative, so a clock in the past cannot delete a key.
func (b *Backend) now() string { return strconv.FormatInt(b.clock.Now().UnixMilli(), 10) }

// ttlMillis returns a duration in whole milliseconds, truncated, and never less
// than 1: a TTL of 0 would delete the key the script just wrote, and a window
// under a millisecond still has to keep its key.
func ttlMillis(d time.Duration) int64 {
	n := d.Milliseconds()
	if n < 1 {
		return 1
	}
	return n
}

// slotMember returns a unique identifier for one pending slot.
func slotMember() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("valkeylimit: random: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// decision reads the {allowed, retryMs} reply of the window and slot scripts.
// A transport or script error is returned as is: a limit check that cannot run
// never reports the call as allowed.
func decision(res valkey.ValkeyResult, op string) (bool, time.Duration, error) {
	if err := res.Error(); err != nil {
		return false, 0, fmt.Errorf("valkeylimit: %s: %w", op, err)
	}
	vals, err := res.ToArray()
	if err != nil {
		return false, 0, fmt.Errorf("valkeylimit: %s: %w", op, err)
	}
	if len(vals) != 2 {
		return false, 0, fmt.Errorf("valkeylimit: %s: script returned %d values, want 2", op, len(vals))
	}
	allowed, err := vals[0].AsInt64()
	if err != nil {
		return false, 0, fmt.Errorf("valkeylimit: %s: %w", op, err)
	}
	retryMs, err := vals[1].AsInt64()
	if err != nil {
		return false, 0, fmt.Errorf("valkeylimit: %s: %w", op, err)
	}
	if allowed == -1 {
		return false, 0, errNoRoom
	}
	return allowed == 1, time.Duration(retryMs) * time.Millisecond, nil
}
