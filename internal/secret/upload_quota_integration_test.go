//go:build integration

package secret

// The upload quota against the production store: the budget lives in the
// limiter, so the same reservation must be refused with Valkey behind it, and
// a refused reservation must leave no key in Valkey.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
	"github.com/crstian19/sealbox/internal/testctr"
)

// newQuotaValkey starts a Valkey container for the quota test. It skips the
// test when Docker is unavailable and fails when CI is set, like the store
// integration tests.
func newQuotaValkey(t *testing.T) valkey.Client {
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
	client, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{fmt.Sprintf("%s:%s", host, port.Port())}})
	if err != nil {
		t.Fatalf("valkey client: %v", err)
	}
	t.Cleanup(client.Close)
	return client
}

// countSecretKeys counts the keys under sb: in the test container.
func countSecretKeys(t *testing.T, client valkey.Client) int {
	t.Helper()
	ctx := t.Context()
	total := 0
	var cursor uint64
	for {
		scan, err := client.Do(ctx, client.B().Scan().Cursor(cursor).Match("sb:*").Count(100).Build()).AsScanEntry()
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		total += len(scan.Elements)
		cursor = scan.Cursor
		if cursor == 0 {
			return total
		}
	}
}

// TestUploadQuotaValkeyStore runs the quota against the Valkey-backed stores:
// the secret flow spends the budget, the over-quota reservation is refused
// before it writes anything, the request flow keeps its own budget, and the
// window frees it.
func TestUploadQuotaValkeyStore(t *testing.T) {
	client := newQuotaValkey(t)
	clk := quotaClock()
	h := bothFlowsServer(
		valkeystore.New(client, clk),
		valkeystore.NewRequests(client, clk),
		ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{UploadBytesPerIPPerHour: responseUnit},
	)

	// Under the budget: the reservation reaches the store.
	if rec := reserveWithFile(h, "198.51.100.20", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("under the budget: %d, body %s", rec.Code, rec.Body.String())
	}
	keysAfterFirst := countSecretKeys(t, client)
	if keysAfterFirst == 0 {
		t.Fatal("the accepted reservation wrote no key")
	}

	// Over the budget: the same client is refused, and the refusal writes
	// nothing.
	rec := reserveWithFile(h, "198.51.100.20", paddedUnit)
	assert429(t, rec)
	if got := countSecretKeys(t, client); got != keysAfterFirst {
		t.Fatalf("a refused reservation wrote keys: %d, want %d", got, keysAfterFirst)
	}

	// The request flow of another client has its own budget.
	first := setupOpenRequest(t, h, 0)
	declareResponse(t, h, first, []map[string]any{
		{"file_id": encode(randomID()), "padded_size": paddedUnit},
	})
	second := setupOpenRequest(t, h, 0)
	body := fmt.Sprintf(`{"files":[{"file_id":%q,"padded_size":%d}]}`, encode(randomID()), paddedUnit)
	assert429(t, do(h, http.MethodPost, "/api/requests/"+encode(second.id)+"/response", strings.NewReader(body),
		map[string]string{"Authorization": "Sealbox " + encode(second.respondToken)}))

	// The window frees the secret budget.
	clk.Advance(time.Hour)
	if rec := reserveWithFile(h, "198.51.100.20", paddedUnit); rec.Code != http.StatusOK {
		t.Fatalf("after the window: %d, body %s", rec.Code, rec.Body.String())
	}
}
