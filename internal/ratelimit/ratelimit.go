// Package ratelimit implements the request limits of spec §9: a
// backend-neutral Limiter, an in-memory implementation with bounded memory
// for dev and tests, key helpers that never put raw secret ids or tokens into
// a key, and client IP resolution that only trusts X-Forwarded-For from
// configured proxies. The production implementation is package valkeylimit:
// it keeps the counters in the same Valkey as the store, so every replica
// counts against one set of limits.
package ratelimit

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Limiter is the rate limiting contract (§9). Every method is safe for
// concurrent use. Keys come from the helpers below.
type Limiter interface {
	// Allow counts one request for key and reports whether it is within
	// limit per window. retryAfter is how long until the window frees up. It
	// guards create-side buckets: a backend that cannot add bytes refuses it.
	Allow(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
	// AllowRead counts one request for a read-side bucket (calls, reads, meta
	// and status). It has the same semantics as Allow, but a backend that is
	// full still answers it, so existing records stay readable while a full
	// server keeps refusing creation. A full backend creates a bounded number
	// of new keys; past it a key it does not hold is allowed without counting.
	AllowRead(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
	// Peek reports whether key is still under limit without counting.
	// Used for failed reads: the per-(id, IP) counter is peeked before the
	// store call and counted on failure; the per-id ceiling is peeked after
	// that count, so it bounds guesses and never a reader.
	Peek(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
	// Hit counts one event for key without checking a limit. A full backend
	// with no room for one more key returns an error, never a silent skip.
	Hit(ctx context.Context, key string, window time.Duration) error
	// Acquire takes one of limit slots for key, each held for ttl or until
	// Release. Used for concurrent pending reservations per IP.
	Acquire(ctx context.Context, key string, limit int, ttl time.Duration) (allowed bool, retryAfter time.Duration, err error)
	// Release frees the oldest slot held for key, if any.
	Release(ctx context.Context, key string) error
	// Spend adds amount to the byte budget of key for the current window
	// and reports whether the total stays at or under limit. A refused
	// spend leaves the budget untouched, so a failed reservation costs
	// nothing. It is what the per-client upload quota uses (§9).
	Spend(ctx context.Context, key string, amount, limit int64, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
	// Hold takes or renews what holder has under key: weight units for ttl,
	// when every other live holder plus weight stays at or under limit. The
	// same call renews, so a holder that lost its place to an expiry gets it
	// back only while there is room. A holder that stops renewing (a crashed
	// replica) frees its units after ttl. A full backend still answers it,
	// because downloads of existing secrets need it.
	Hold(ctx context.Context, key, holder string, weight, limit int64, ttl time.Duration) (allowed bool, retryAfter time.Duration, err error)
	// Drop frees what holder has under key, and nothing of anyone else.
	Drop(ctx context.Context, key, holder string) error
	// Draw takes amount from the budget of key, which starts whole and lives
	// window from its first use, and reports whether it fits under limit. A
	// refused draw takes nothing, and a negative amount gives back what a
	// caller drew and did not use. It is Spend for downloads: a full backend
	// still answers it.
	Draw(ctx context.Context, key string, amount, limit int64, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
}

// Clock injects time. Same shape as store.Clock, so one clock drives both.
type Clock interface {
	Now() time.Time
}

// Key scopes keep the limits independent of each other.
const (
	// ScopeCalls counts every call that names a secret or a request, by
	// client address only.
	ScopeCalls   = "calls"
	ScopeCreate  = "create"
	ScopePending = "pending"
	ScopeRead    = "read"
	ScopeFailed  = "failed"
	ScopeMeta    = "meta"
	// ScopeUpload scopes the byte budget of the upload quota. It is a
	// budget, not a request count, so it never shares a key with Allow.
	ScopeUpload = "upload"
	// ScopeUploading scopes what an upload in flight holds: the claim of one
	// declared file, and one of the client's concurrent uploads.
	ScopeUploading = "uploading"
	// ScopeDeclared scopes the bytes a client declared and has not uploaded.
	ScopeDeclared = "declared"
	// ScopeDownload scopes what a download uses: one of the client's concurrent
	// downloads, and the byte budget of its grant.
	ScopeDownload = "download"
)

// IDKey is the key part for a secret id: a hash, so a limiter key (in
// memory, in Valkey or in a debug dump) never reveals the id (threat T2).
func IDKey(id []byte) string { return "id:" + hashB64(id) }

// TokenKey is the key part for a token, hashed for the same reason.
func TokenKey(tok []byte) string { return "tok:" + hashB64(tok) }

// IPKey is the key part for a client address. IPv6 clients are grouped by
// their /64, the smallest block an ISP hands out, so one client cannot
// dodge a per-IP limit by rotating addresses inside its own prefix.
func IPKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "ip:" + ip
	}
	addr = addr.Unmap()
	if addr.Is6() {
		p, _ := addr.Prefix(64)
		return "ip6:" + p.String()
	}
	return "ip4:" + addr.String()
}

// WideIPKey is the key part for the /48 around an IPv6 address, and "" for
// IPv4. One customer can hold a whole /48, which is 65,536 of the /64 buckets
// of IPKey, so the per-address limits also count this coarser bucket.
func WideIPKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Unmap().Is6() {
		return ""
	}
	p, _ := addr.Prefix(48)
	return "ip6:" + p.String()
}

// ScopeKey joins a scope and key parts.
func ScopeKey(scope string, parts ...string) string {
	return scope + "|" + strings.Join(parts, "|")
}

func hashB64(b []byte) string {
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// defaultMaxKeys bounds the in-memory limiter when the caller passes no cap.
const defaultMaxKeys = 100_000

// MemLimiter is the in-memory Limiter: fixed windows per key, an LRU list
// that caps memory at maxKeys entries with O(1) eviction, so a flood of
// distinct keys costs a bounded amount of memory and time per request.
type MemLimiter struct {
	mu      sync.Mutex
	clock   Clock
	maxKeys int
	lru     *list.List // front = most recently used; values are *entry
	byKey   map[string]*list.Element
}

type entry struct {
	key string
	// Window counter (Allow, Peek, Hit).
	count int
	reset time.Time
	// Held slots (Acquire, Release): expiry of each slot, oldest first.
	slots []time.Time
	// Bytes spent in the window (Spend).
	spent int64
	// Units held right now (Hold, Drop), by holder.
	holds map[string]hold
}

// NewMemLimiter returns an in-memory limiter. maxKeys <= 0 keeps
// defaultMaxKeys; clock must not be nil.
func NewMemLimiter(clock Clock, maxKeys int) *MemLimiter {
	if maxKeys <= 0 {
		maxKeys = defaultMaxKeys
	}
	return &MemLimiter{clock: clock, maxKeys: maxKeys, lru: list.New(), byKey: make(map[string]*list.Element)}
}

// ErrBadLimit is returned by every implementation for a limit, a window or a
// byte amount that cannot be enforced. It is a caller bug, not a backend
// fault, so it never reaches a client as a 429.
var ErrBadLimit = errors.New("ratelimit: limit, window and ttl must be positive, amount must not be negative")

// get returns the entry for key, creating it (and evicting the least
// recently used entry when full). Called with mu held.
func (l *MemLimiter) get(key string) *entry {
	if el, ok := l.byKey[key]; ok {
		l.lru.MoveToFront(el)
		e, _ := el.Value.(*entry)
		return e
	}
	e := &entry{key: key}
	l.byKey[key] = l.lru.PushFront(e)
	for l.lru.Len() > l.maxKeys {
		oldest := l.lru.Back()
		old, _ := oldest.Value.(*entry)
		delete(l.byKey, old.key)
		l.lru.Remove(oldest)
	}
	return e
}

// window resets an expired window. Called with mu held.
func (e *entry) window(now time.Time, window time.Duration) {
	if !now.Before(e.reset) {
		e.count = 0
		e.spent = 0
		e.reset = now.Add(window)
	}
}

// Allow implements Limiter.
func (l *MemLimiter) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return false, 0, ErrBadLimit
	}
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.get(key)
	e.window(now, window)
	if e.count >= limit {
		return false, e.reset.Sub(now), nil
	}
	e.count++
	return true, 0, nil
}

// AllowRead implements Limiter. The in-memory limiter has no memory refusal
// to relax, so it counts exactly like Allow.
func (l *MemLimiter) AllowRead(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	return l.Allow(ctx, key, limit, window)
}

// Peek implements Limiter.
func (l *MemLimiter) Peek(_ context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return false, 0, ErrBadLimit
	}
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	el, ok := l.byKey[key]
	if !ok {
		return true, 0, nil
	}
	e, _ := el.Value.(*entry)
	if !now.Before(e.reset) || e.count < limit {
		return true, 0, nil
	}
	return false, e.reset.Sub(now), nil
}

// Hit implements Limiter.
func (l *MemLimiter) Hit(_ context.Context, key string, window time.Duration) error {
	if window <= 0 {
		return ErrBadLimit
	}
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.get(key)
	e.window(now, window)
	e.count++
	return nil
}

// Acquire implements Limiter.
func (l *MemLimiter) Acquire(_ context.Context, key string, limit int, ttl time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || ttl <= 0 {
		return false, 0, ErrBadLimit
	}
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.get(key)
	live := e.slots[:0]
	for _, exp := range e.slots {
		if now.Before(exp) {
			live = append(live, exp)
		}
	}
	e.slots = live
	if len(e.slots) >= limit {
		return false, e.slots[0].Sub(now), nil
	}
	e.slots = append(e.slots, now.Add(ttl))
	return true, 0, nil
}

// Release implements Limiter.
func (l *MemLimiter) Release(_ context.Context, key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.byKey[key]; ok {
		if e, _ := el.Value.(*entry); len(e.slots) > 0 {
			e.slots = e.slots[1:]
		}
	}
	return nil
}

// Spend implements Limiter.
func (l *MemLimiter) Spend(_ context.Context, key string, amount, limit int64, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 || amount < 0 {
		return false, 0, ErrBadLimit
	}
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.get(key)
	e.window(now, window)
	// amount <= limit, so limit-amount does not overflow; e.spent is never
	// below zero and never above limit.
	if amount > limit || e.spent > limit-amount {
		return false, e.reset.Sub(now), nil
	}
	e.spent += amount
	return true, 0, nil
}

// Len reports how many keys are tracked (tests and metrics).
func (l *MemLimiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lru.Len()
}

// ClientIP returns the client address for r. X-Forwarded-For is read only
// when the TCP peer is a trusted proxy; it is walked right to left, skipping
// trusted hops, and the first address that is not trusted is the client. A
// malformed entry stops the walk and the peer address is used, so a client
// cannot inject a value that a proxy did not write.
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	peer := peerIP(r)
	if len(trusted) == 0 || !Contains(trusted, peer) {
		return peer
	}
	// A proxy may add its own header line instead of appending to the client's,
	// and the lines are one list in order (RFC 9110 §5.3).
	parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		s := strings.TrimSpace(parts[i])
		if s == "" {
			continue
		}
		addr, err := netip.ParseAddr(s)
		if err != nil {
			return peer
		}
		if !Contains(trusted, addr.String()) {
			return addr.Unmap().String()
		}
	}
	return peer
}

func peerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ParsePrefixes parses a comma-separated list of CIDR prefixes. IPv4 and IPv6
// are accepted, and a bare address is read as its single-address prefix (/32
// or /128). Every prefix is masked, so 10.1.2.3/8 becomes 10.0.0.0/8, and an
// invalid entry is an error: a typo never silently disables or widens a
// network rule. An empty or all-empty-entries string yields an empty list.
func ParsePrefixes(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			addr, err := netip.ParseAddr(part)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR or IP %q: %w", part, err)
			}
			addr = addr.Unmap()
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", part, err)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// Contains reports whether the address ip (an IP string, optional port-free)
// falls inside one of the prefixes. An empty list contains nothing, and an
// unparsable address is never inside: a caller that gets false errs on the
// strict side.
func Contains(prefixes []netip.Prefix, ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
