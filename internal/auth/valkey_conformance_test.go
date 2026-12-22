//go:build integration

package auth_test

import (
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/auth"
	"github.com/crstian19/sealbox/internal/testctr"
)

// newTestValkeyClient starts a Valkey container and returns the raw client.
// It skips the test when Docker is unavailable, and fails when CI env is set.
func newTestValkeyClient(t *testing.T) valkey.Client {
	t.Helper()
	client, err := valkey.NewClient(valkey.ClientOption{
		InitAddress: []string{testctr.StartValkey(t)},
	})
	if err != nil {
		t.Fatalf("valkey client: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

// TestSessionStoreConformanceValkey runs the shared session-store conformance
// suite against a real Valkey container. It is skipped when Docker is
// unavailable.
func TestSessionStoreConformanceValkey(t *testing.T) {
	client := newTestValkeyClient(t)
	auth.SessionStoreConformance(t, func(ttl, idle time.Duration, now func() time.Time) auth.SessionStore {
		return auth.NewValkeyStore(client, ttl, idle, now)
	})
}
