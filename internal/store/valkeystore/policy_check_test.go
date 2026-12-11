package valkeystore

import (
	"strings"
	"testing"
)

// TestEvictionPolicyCheck covers the decision on the policy value itself,
// without a server: only noeviction is safe, every volatile-* policy is as
// unsafe as an allkeys-* one because the store puts a TTL on every key, and
// the override accepts whatever the server runs.
func TestEvictionPolicyCheck(t *testing.T) {
	tests := []struct {
		policy string
		safe   bool
	}{
		{"noeviction", true},
		{"allkeys-lru", false},
		{"allkeys-lfu", false},
		{"allkeys-random", false},
		{"volatile-lru", false},
		{"volatile-lfu", false},
		{"volatile-random", false},
		{"volatile-ttl", false},
	}
	for _, tt := range tests {
		t.Run(tt.policy, func(t *testing.T) {
			p := EvictionPolicy{MaxmemoryPolicy: tt.policy, Maxmemory: 1 << 30}
			if got := p.Safe(); got != tt.safe {
				t.Fatalf("Safe(%q) = %v, want %v", tt.policy, got, tt.safe)
			}
			err := p.Check(false)
			if tt.safe && err != nil {
				t.Fatalf("Check(%q) = %v, want nil", tt.policy, err)
			}
			if !tt.safe {
				if err == nil {
					t.Fatalf("Check(%q) = nil, want the startup error", tt.policy)
				}
				// The error names the setting an operator has to change.
				if !strings.Contains(err.Error(), "maxmemory-policy noeviction") {
					t.Errorf("error does not name the setting to change: %v", err)
				}
				if !strings.Contains(err.Error(), "SEALBOX_VALKEY_ALLOW_EVICTION") {
					t.Errorf("error does not name the override: %v", err)
				}
			}
			// The override always passes, whatever the policy is.
			if err := p.Check(true); err != nil {
				t.Fatalf("Check(%q, allowEviction=true) = %v, want nil", tt.policy, err)
			}
		})
	}
}
