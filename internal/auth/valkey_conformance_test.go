//go:build integration

package auth_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/auth"
	"github.com/crstian19/sealbox/internal/testctr"
)

// newTestValkeyClient starts a Valkey container and returns the raw client.
// It skips the test when Docker is unavailable, and fails when CI env is set.
func newTestValkeyClient(t *testing.T) valkey.Client {
	t.Helper()
	ctx := t.Context()

	testctr.Pull(ctx, t, testctr.ValkeyImage)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        testctr.ValkeyImage,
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

	client, err := valkey.NewClient(valkey.ClientOption{
		InitAddress: []string{fmt.Sprintf("%s:%s", host, port.Port())},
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
