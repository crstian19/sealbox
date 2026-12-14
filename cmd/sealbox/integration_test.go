//go:build integration

// Integration test: starts a Valkey container (same digest as compose.yaml),
// runs the server via run() against it, and exercises a full text-secret
// round trip over HTTP (reserve -> complete -> read -> open).
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/suite1"
	"github.com/crstian19/sealbox/internal/testctr"
)

// newValkeyAddr starts a Valkey container with the compose.yaml image digest
// and returns its host:port. It skips when Docker is unavailable, and fails
// when the CI env is set (integration must not silently pass without Valkey).
func newValkeyAddr(t *testing.T) string {
	t.Helper()
	return newValkeyAddrWithArgs(t)
}

// newValkeyAddrWithArgs starts a Valkey container with extra server arguments,
// for tests that need a configuration the default one does not have (an
// eviction policy, an ACL user that may not run CONFIG).
func newValkeyAddrWithArgs(t *testing.T, args ...string) string {
	t.Helper()
	ctx := t.Context()

	image := testctr.Mirror("valkey/valkey:9.1@sha256:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508")
	testctr.Pull(ctx, t, image)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        image,
			ExposedPorts: []string{"6379/tcp"},
			WaitingFor:   wait.ForLog("Ready to accept connections"),
			Cmd:          append([]string{"valkey-server"}, args...),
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
	return net.JoinHostPort(host, port.Port())
}

// limiterKeys returns every rate-limit counter key in Valkey.
func limiterKeys(t *testing.T, addr string) []string {
	t.Helper()
	client, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{addr}})
	if err != nil {
		t.Fatalf("valkey client: %v", err)
	}
	defer client.Close()
	ctx := t.Context()
	var keys []string
	var cursor uint64
	for {
		scan, err := client.Do(ctx, client.B().Scan().Cursor(cursor).Match("sb:rl:*").Count(100).Build()).AsScanEntry()
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		keys = append(keys, scan.Elements...)
		cursor = scan.Cursor
		if cursor == 0 {
			return keys
		}
	}
}

// freeAddr listens on 127.0.0.1:0, then closes the listener and returns the
// address. It is used to pick ports that run() will bind.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// reserveSecret calls POST /api/secrets and returns the id, creator token and
// manage token.
func reserveSecret(t *testing.T, baseURL string, client *http.Client) (string, string, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/api/secrets", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reserve status = %d body = %s", resp.StatusCode, string(body))
	}
	var out struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
		ManageToken  string `json:"manage_token"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("reserve JSON: %v body: %s", err, string(body))
	}
	return out.ID, out.CreatorToken, out.ManageToken
}

// completeSecret calls PUT /api/secrets/{id} with the creator token and the
// sealed envelope.
func completeSecret(t *testing.T, baseURL string, client *http.Client, id, creatorToken, lookupHash, readHash, envelope string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{
		"lookup_hash": lookupHash,
		"read_hash":   readHash,
		"envelope":    envelope,
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, baseURL+"/api/secrets/"+id, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Sealbox "+creatorToken)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete status = %d body = %s", resp.StatusCode, string(respBody))
	}
}

// readSecret calls POST /api/secrets/{id}/read with the read token and
func readSecret(t *testing.T, baseURL string, client *http.Client, id, readToken string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/api/secrets/"+id+"/read", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Sealbox "+readToken)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("read status = %d body = %s", resp.StatusCode, string(body))
	}
	var out struct {
		Envelope string `json:"envelope"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("read JSON: %v body: %s", err, string(body))
	}
	return out.Envelope
}

// TestRunAgainstValkeyRoundTrip runs the server against a real Valkey and
// pushes a random text payload through the full HTTP round trip.
func TestRunAgainstValkeyRoundTrip(t *testing.T) {
	valkeyAddr := newValkeyAddr(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	logs := &syncBuffer{}
	done := make(chan error, 1)

	appAddr := freeAddr(t)
	metricsAddr := freeAddr(t)

	go func() {
		done <- run(ctx, envOf(map[string]string{
			"SEALBOX_ADDR":           appAddr,
			"SEALBOX_METRICS_ADDR":   metricsAddr,
			"SEALBOX_SHUTDOWN_DRAIN": "0s",
			"SEALBOX_VALKEY_URL":     "redis://" + valkeyAddr + "/0",
		}), logs)
	}()

	// Wait for both "listening" lines.
	var addrs []string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var current []string
		for _, line := range strings.Split(logs.String(), "\n") {
			var e struct{ Msg, Addr string }
			if json.Unmarshal([]byte(line), &e) == nil && e.Msg == "listening" {
				current = append(current, e.Addr)
			}
		}
		if len(current) == 2 {
			addrs = current
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(addrs) != 2 {
		t.Fatalf("server did not start; logs:\n%s", logs.String())
	}

	baseURL := "http://" + addrs[0]
	client := &http.Client{Timeout: 10 * time.Second}

	// /readyz must be 200: Valkey is up and reachable.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/readyz", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("readyz = %d, want 200", resp.StatusCode)
	}

	// Full round trip with a random text payload.
	secretIDB64, creatorToken, manageToken := reserveSecret(t, baseURL, client)
	_ = manageToken

	// The rate-limit counters live in the same Valkey as the store: the
	// reserve above counted against a create key there, not in the process
	//.
	keys := limiterKeys(t, valkeyAddr)
	createKey := false
	for _, key := range keys {
		if strings.Contains(key, "create") {
			createKey = true
		}
	}
	if !createKey {
		t.Fatalf("no create counter in Valkey after a reserve; limiter keys: %v", keys)
	}

	secretID, err := base64.RawURLEncoding.DecodeString(secretIDB64)
	if err != nil {
		t.Fatalf("decode secret id: %v", err)
	}
	if len(secretID) != 16 {
		t.Fatalf("secret id length = %d, want 16", len(secretID))
	}

	K := randomBytes(t, 32)
	// Empty password: suite1.Root accepts len 0 or KeySize; zero KDFDesc means
	// no password in the envelope, so the read path never derives a password.
	pw := []byte{}

	lookupToken, err := suite1.LookupToken(K, secretID)
	if err != nil {
		t.Fatalf("LookupToken: %v", err)
	}
	root, err := suite1.Root(K, pw, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	readToken, err := suite1.ReadToken(root)
	if err != nil {
		t.Fatalf("ReadToken: %v", err)
	}
	encKey, err := suite1.EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}

	payload := randomBytes(t, 512)
	envelope, err := suite1.Seal(encKey, secretID, suite1.KDFDesc{}, payload)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	lookupHash := suite1.TokenHash(lookupToken)
	readHash := suite1.TokenHash(readToken)
	completeSecret(t, baseURL, client, secretIDB64, creatorToken,
		base64.RawURLEncoding.EncodeToString(lookupHash[:]),
		base64.RawURLEncoding.EncodeToString(readHash[:]),
		base64.RawURLEncoding.EncodeToString(envelope))

	readEnvelopeB64u := readSecret(t, baseURL, client, secretIDB64, base64.RawURLEncoding.EncodeToString(readToken))
	readEnvelope, err := base64.RawURLEncoding.DecodeString(readEnvelopeB64u)
	if err != nil {
		t.Fatalf("decode read envelope: %v", err)
	}

	got, err := suite1.Open(encKey, secretID, suite1.KDFDesc{}, readEnvelope)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(payload, got) {
		t.Fatalf("round-trip plaintext mismatch: got %d bytes, want %d", len(got), len(payload))
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run returned %v, want nil", err)
	}
}

// TestRunRefusesUnsafeEvictionPolicy starts the server against a Valkey whose
// maxmemory-policy can evict a key: the startup fails with the setting to
// change, and the process never serves (spec §6.1).
func TestRunRefusesUnsafeEvictionPolicy(t *testing.T) {
	valkeyAddr := newValkeyAddrWithArgs(t, "--maxmemory-policy", "allkeys-lru")
	logs := &syncBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, envOf(map[string]string{
			"SEALBOX_ADDR":           freeAddr(t),
			"SEALBOX_METRICS_ADDR":   freeAddr(t),
			"SEALBOX_SHUTDOWN_DRAIN": "0s",
			"SEALBOX_VALKEY_URL":     "redis://" + valkeyAddr + "/0",
		}), logs)
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("the server started against allkeys-lru; logs:\n%s", logs.String())
		}
		if !strings.Contains(err.Error(), "maxmemory-policy") || !strings.Contains(err.Error(), "noeviction") {
			t.Fatalf("error does not name the setting to change: %v", err)
		}
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatalf("the server kept serving against allkeys-lru; logs:\n%s", logs.String())
	}
}

// TestRunAllowsUnsafeEvictionPolicyWithOverride checks
// SEALBOX_VALKEY_ALLOW_EVICTION=true: the same policy starts the server with a
// warning instead of an error.
func TestRunAllowsUnsafeEvictionPolicyWithOverride(t *testing.T) {
	valkeyAddr := newValkeyAddrWithArgs(t, "--maxmemory-policy", "allkeys-lru")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logs := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, envOf(map[string]string{
			"SEALBOX_ADDR":                  freeAddr(t),
			"SEALBOX_METRICS_ADDR":          freeAddr(t),
			"SEALBOX_SHUTDOWN_DRAIN":        "0s",
			"SEALBOX_VALKEY_URL":            "redis://" + valkeyAddr + "/0",
			"SEALBOX_VALKEY_ALLOW_EVICTION": "true",
		}), logs)
	}()
	listeningAddrs(t, logs)
	if !strings.Contains(logs.String(), "SEALBOX_VALKEY_ALLOW_EVICTION") {
		t.Errorf("no warning about the accepted eviction policy; logs:\n%s", logs.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
}

// TestRunContinuesWhenConfigIsBlocked checks a managed Valkey that denies
// CONFIG: the server warns and keeps serving instead of refusing to start.
func TestRunContinuesWhenConfigIsBlocked(t *testing.T) {
	valkeyAddr := newValkeyAddrWithArgs(t, "--user", "noconfig", "on", ">pw", "~*", "+@all", "-config|get")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logs := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, envOf(map[string]string{
			"SEALBOX_ADDR":           freeAddr(t),
			"SEALBOX_METRICS_ADDR":   freeAddr(t),
			"SEALBOX_SHUTDOWN_DRAIN": "0s",
			"SEALBOX_VALKEY_URL":     "redis://noconfig:pw@" + valkeyAddr + "/0",
		}), logs)
	}()
	listeningAddrs(t, logs)
	if !strings.Contains(logs.String(), "cannot read the Valkey eviction policy") {
		t.Errorf("no warning about the unreadable policy; logs:\n%s", logs.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
}
