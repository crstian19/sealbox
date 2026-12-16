package mcp

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crstian19/sealbox/internal/client/clienttest"
)

// buildCLI builds the real command into a temporary directory, so the test
// exercises the binary over stdio, not the in-process server.
func buildCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "sealbox-cli")
	cmd := exec.CommandContext(context.Background(), "go", "build", "-o", bin, "./cmd/sealbox-cli") //nolint:gosec // the test builds the binary under test
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build sealbox-cli: %v\n%s", err, out)
	}
	return bin
}

// TestRealBinaryOverStdio runs sealbox-cli mcp over stdio against the real API:
// initialize, list the tools, share a secret, read its status, save it with
// --files-dir, and burn it.
func TestRealBinaryOverStdio(t *testing.T) {
	ts := httptest.NewServer(clienttest.NewHandler())
	t.Cleanup(ts.Close)
	bin := buildCLI(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // the files directory is private by design
		t.Fatal(err)
	}

	ctx := context.Background()
	cmd := exec.CommandContext(ctx, bin, "mcp", "--server", ts.URL, "--files-dir", dir) //nolint:gosec // the test runs the binary it built
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "stdio-test", Version: "test"}, nil).
		Connect(ctx, &sdkmcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connect over stdio: %v (stderr: %s)", err, stderr.String())
	}
	t.Cleanup(func() { _ = cs.Close() })
	if init := cs.InitializeResult(); init == nil || strings.TrimSpace(init.Instructions) == "" {
		t.Fatalf("initialize result = %+v, want server instructions", init)
	}

	s := &session{t: t, cs: cs}
	have := s.tools()
	for _, name := range []string{"share_secret", "secret_status", "burn_secret", "save_secret", "save_answer"} {
		if _, ok := have[name]; !ok {
			t.Fatalf("tool %q is missing over stdio: %v", name, keys(have))
		}
	}

	shared := s.ok("share_secret", map[string]any{"text": "stdio secret", "views": "2"})
	link, _ := shared["link"].(string)
	manage, _ := shared["manage_link"].(string)
	if !strings.HasPrefix(link, ts.URL+"/s/") || !strings.Contains(manage, "/manage#1.") {
		t.Fatalf("links = %q, %q", link, manage)
	}
	if status := s.ok("secret_status", map[string]any{"manage_link": manage}); status["state"] != "ready" {
		t.Fatalf("state = %v, want ready", status["state"])
	}

	saved := s.ok("save_secret", map[string]any{"link": link, "name": "saved.txt"})
	path, _ := saved["path"].(string)
	if path != filepath.Join(dir, "saved.txt") {
		t.Fatalf("path = %q, want %q", path, filepath.Join(dir, "saved.txt"))
	}
	if _, ok := saved["text"]; ok {
		t.Fatalf("save_secret returned the content: %v", saved)
	}
	got, err := os.ReadFile(path) //nolint:gosec // test reads the file it just saved
	if err != nil || string(got) != "stdio secret" {
		t.Fatalf("saved file = %q, %v; want the secret", got, err)
	}

	burned := s.ok("burn_secret", map[string]any{"manage_link": manage})
	if burned["burned"] != true || burned["already_read"] != true {
		t.Fatalf("burn result = %v, want burned and already_read", burned)
	}
	if status := s.ok("secret_status", map[string]any{"manage_link": manage}); status["state"] != "burned" {
		t.Fatalf("state after burn = %v, want burned", status["state"])
	}
}
