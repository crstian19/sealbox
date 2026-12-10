package valkeylimit

import (
	"strings"
	"testing"
	"time"
)

// TestKeyNamespace pins the "sb:rl:" prefix: operators scan it to account for
// the limiter keys, and the store uses "sb:" next to it without colliding.
func TestKeyNamespace(t *testing.T) {
	for _, key := range []string{windowKey("create|ip4:192.0.2.1"), slotKey("pending|ip4:192.0.2.1")} {
		if !strings.HasPrefix(key, "sb:rl:") {
			t.Errorf("key %q is outside the sb:rl: namespace", key)
		}
	}
	// The window of a key and its slot set must never be the same key.
	if windowKey("k") == slotKey("k") {
		t.Fatal("the window key and the slot key collide")
	}
}

// TestTTLMillis checks the TTL guard: a sub-millisecond window must still set
// a TTL, because PEXPIRE 0 would delete the key the script just wrote.
func TestTTLMillis(t *testing.T) {
	tests := []struct {
		name string
		in   time.Duration
		want int64
	}{
		{"a second", time.Second, 1000},
		{"a minute", time.Minute, 60_000},
		{"under a millisecond", 500 * time.Microsecond, 1},
		{"zero", 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ttlMillis(tt.in); got != tt.want {
				t.Fatalf("ttlMillis(%v) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}
