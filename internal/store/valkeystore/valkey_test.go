//go:build integration

package valkeystore_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/storetest"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
)

// TestValkeyStore runs the full conformance suite against a real Valkey
// container. It is skipped when Docker is unavailable.
func TestValkeyStore(t *testing.T) {
	ctx := context.Background()

	// Start a Valkey container. Skip if Docker is unavailable.
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "valkey/valkey:9.1@sha256:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508",
			ExposedPorts: []string{"6379/tcp"},
			WaitingFor:   wait.ForLog("Ready to accept connections"),
		},
		Started: true,
	})
	if err != nil {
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

	client, err := valkey.NewClient(valkey.ClientOption{
		InitAddress: []string{fmt.Sprintf("%s:%s", host, port.Port())},
	})
	if err != nil {
		t.Fatalf("valkey client: %v", err)
	}
	t.Cleanup(func() { client.Close() })

	storetest.Run(t, func(t *testing.T, clock store.Clock) store.Store {
		return valkeystore.New(client, clock)
	})
}
