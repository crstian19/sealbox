//go:build integration

package valkeystore_test

import (
	"strings"
	"testing"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store/valkeystore"
	"github.com/crstian19/sealbox/internal/testctr"
)

// setValkeyConfig runs CONFIG SET against the test container.
func setValkeyConfig(t *testing.T, client valkey.Client, param, value string) {
	t.Helper()
	if err := client.Do(t.Context(), client.B().Arbitrary("CONFIG", "SET", param, value).Build()).Error(); err != nil {
		t.Fatalf("CONFIG SET %s %s: %v", param, value, err)
	}
}

// TestValkeyEvictionPolicy covers the startup check against a real server:
// the image ships noeviction and passes, a policy that can drop a live key
// fails with an error that names the setting, the override passes, and both
// maxmemory-policy and maxmemory are read.
func TestValkeyEvictionPolicy(t *testing.T) {
	client := newTestValkeyClient(t, testctr.StartValkey(t), valkey.ClientOption{})
	ctx := t.Context()

	// Default configuration: noeviction and no memory limit.
	p, err := valkeystore.ReadEvictionPolicy(ctx, client)
	if err != nil {
		t.Fatalf("read the default policy: %v", err)
	}
	if p.MaxmemoryPolicy != "noeviction" {
		t.Fatalf("default maxmemory-policy = %q, want noeviction", p.MaxmemoryPolicy)
	}
	if p.Maxmemory != 0 {
		t.Fatalf("default maxmemory = %d, want 0 (no limit)", p.Maxmemory)
	}
	if err := p.Check(false); err != nil {
		t.Fatalf("noeviction failed the check: %v", err)
	}

	// maxmemory is read alongside the policy.
	setValkeyConfig(t, client, "maxmemory", "16mb")
	p, err = valkeystore.ReadEvictionPolicy(ctx, client)
	if err != nil {
		t.Fatalf("read the policy with maxmemory set: %v", err)
	}
	if p.Maxmemory != 16<<20 {
		t.Fatalf("maxmemory = %d, want %d", p.Maxmemory, 16<<20)
	}

	// A policy that can drop a live key fails the startup. Every sealbox key
	// carries a TTL, so the volatile-* family is as unsafe as allkeys-*.
	for _, policy := range []string{"allkeys-lru", "allkeys-random", "volatile-lru", "volatile-ttl"} {
		setValkeyConfig(t, client, "maxmemory-policy", policy)
		p, err := valkeystore.ReadEvictionPolicy(ctx, client)
		if err != nil {
			t.Fatalf("read %s: %v", policy, err)
		}
		if p.MaxmemoryPolicy != policy {
			t.Fatalf("maxmemory-policy = %q, want %q", p.MaxmemoryPolicy, policy)
		}
		checkErr := p.Check(false)
		if checkErr == nil {
			t.Fatalf("%s passed the startup check", policy)
		}
		if !strings.Contains(checkErr.Error(), "maxmemory-policy noeviction") {
			t.Errorf("%s error does not name the setting to change: %v", policy, checkErr)
		}
		// The documented override runs anyway.
		if err := p.Check(true); err != nil {
			t.Fatalf("%s with the override: %v", policy, err)
		}
	}

	// Back to the safe policy: the check passes again.
	setValkeyConfig(t, client, "maxmemory-policy", "noeviction")
	p, err = valkeystore.ReadEvictionPolicy(ctx, client)
	if err != nil {
		t.Fatalf("read noeviction: %v", err)
	}
	if err := p.Check(false); err != nil {
		t.Fatalf("noeviction after the round trip: %v", err)
	}
}

// TestValkeyEvictionPolicyBlockedConfig covers a managed service that denies
// CONFIG: the read fails, so the caller warns and keeps serving instead of
// refusing to start.
func TestValkeyEvictionPolicyBlockedConfig(t *testing.T) {
	addr := testctr.StartValkey(t)
	admin := newTestValkeyClient(t, addr, valkey.ClientOption{})
	ctx := t.Context()
	// A user that may run everything except CONFIG GET, like a managed
	// service that keeps the setting out of reach.
	if err := admin.Do(ctx, admin.B().Arbitrary("ACL", "SETUSER", "noconfig", "on", ">pw", "~*", "+@all", "-config|get").Build()).Error(); err != nil {
		t.Fatalf("ACL SETUSER: %v", err)
	}
	limited := newTestValkeyClient(t, addr, valkey.ClientOption{Username: "noconfig", Password: "pw"})

	_, err := valkeystore.ReadEvictionPolicy(ctx, limited)
	if err == nil {
		t.Fatal("CONFIG GET succeeded for a user without config|get: the blocked-CONFIG path is untested")
	}
	if !strings.Contains(err.Error(), "CONFIG GET") {
		t.Errorf("error does not say which command failed: %v", err)
	}
	// The connection itself is usable: only the policy check is impossible.
	if err := limited.Do(ctx, limited.B().Ping().Build()).Error(); err != nil {
		t.Fatalf("ping as the restricted user: %v", err)
	}
}
