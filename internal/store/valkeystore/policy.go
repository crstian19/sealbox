package valkeystore

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/valkey-io/valkey-go"
)

// EvictionPolicy is the part of the Valkey configuration that decides whether
// the server may drop a key when it reaches maxmemory (§6.1 of the spec).
type EvictionPolicy struct {
	// MaxmemoryPolicy is the lowercase maxmemory-policy value, e.g.
	// "noeviction" or "allkeys-lru".
	MaxmemoryPolicy string
	// Maxmemory is the configured memory limit in bytes; 0 means no limit.
	Maxmemory int64
}

// ReadEvictionPolicy reads maxmemory-policy and maxmemory with one CONFIG GET.
// Managed Valkey services often rename or block CONFIG; the error says which
// command failed and the caller warns and continues, because a deployment
// that cannot read the setting can still be safe.
func ReadEvictionPolicy(ctx context.Context, client valkey.Client) (EvictionPolicy, error) {
	vals, err := client.Do(ctx, client.B().ConfigGet().Parameter("maxmemory-policy", "maxmemory").Build()).AsStrMap()
	if err != nil {
		return EvictionPolicy{}, fmt.Errorf("valkey CONFIG GET maxmemory-policy: %w", err)
	}
	policy := strings.ToLower(strings.TrimSpace(vals["maxmemory-policy"]))
	if policy == "" {
		// A server that answers without the parameter (an old server replying
		// with a flat array) is as good as a blocked CONFIG: warn, never fail.
		return EvictionPolicy{}, fmt.Errorf("valkey CONFIG GET maxmemory-policy: no value in the reply")
	}
	p := EvictionPolicy{MaxmemoryPolicy: policy}
	if raw, ok := vals["maxmemory"]; ok {
		n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil {
			return EvictionPolicy{}, fmt.Errorf("valkey CONFIG GET maxmemory: %w", err)
		}
		p.Maxmemory = n
	}
	return p, nil
}

// Safe reports whether the policy can never drop a key sealbox wrote. Only
// noeviction qualifies. The store sets a TTL on every key it writes (§6.1),
// so a volatile-* policy sees every key as evictable and can drop a live
// secret, a receipt, a grant or the tombstone that keeps a burned id dead,
// exactly like an allkeys-* one.
func (p EvictionPolicy) Safe() bool { return p.MaxmemoryPolicy == "noeviction" }

// Check returns nil when the policy is safe or allowEviction is set, and
// otherwise an error naming the setting to change. It never decides to
// continue on its own: the caller either fails the startup or turns the error
// into a warning, and says so in the log.
func (p EvictionPolicy) Check(allowEviction bool) error {
	if p.Safe() || allowEviction {
		return nil
	}
	return fmt.Errorf(`valkey maxmemory-policy is %q (maxmemory %d bytes): it can evict a live secret, a grant or a burn marker, so a secret could vanish or a burned id come back. Set "maxmemory-policy noeviction" on the Valkey server, or SEALBOX_VALKEY_ALLOW_EVICTION=true to run anyway. Every sealbox key carries a TTL, so a volatile-* policy evicts live keys just like an allkeys-* one`, p.MaxmemoryPolicy, p.Maxmemory)
}
