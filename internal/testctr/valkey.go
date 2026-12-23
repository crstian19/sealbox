package testctr

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// StartValkey starts the deployed Valkey image for one test and returns its
// host:port. args are extra server arguments, for a test that needs a setup
// the default one does not have. It skips the test when Docker is unavailable
// and fails when CI is set, since the suite must not pass without its store.
func StartValkey(t *testing.T, args ...string) string {
	t.Helper()
	ctx := t.Context()

	Pull(ctx, t, ValkeyImage)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        ValkeyImage,
			Cmd:          append([]string{"valkey-server"}, args...),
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
		// The test context is already cancelled when cleanups run. The data is
		// thrown away, so a server that cannot save it gets no time to retry.
		if err := container.Terminate(context.WithoutCancel(ctx), testcontainers.StopTimeout(time.Second)); err != nil {
			t.Logf("terminate container: %v", err)
		}
	})

	addr, err := container.PortEndpoint(ctx, "6379/tcp", "")
	if err != nil {
		t.Fatalf("container address: %v", err)
	}
	return addr
}
