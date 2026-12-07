package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/server"
	"github.com/crstian19/sealbox/internal/store"
)

// The tests run the commands against the real API: server.New with the
// in-memory store, exactly like the server tests do, so the CLI talks to the
// real huma handlers, the real token scheme and the real uniform 404.

// realClock is a plain clock for the in-memory stores.
type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// spaStub keeps every non-API path out of the way.
var spaStub = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})

// testServer is one instance of the real stack behind httptest.
type testServer struct {
	*httptest.Server
	// puts counts every PUT the CLI sends, so a test can prove that a
	// tampered request link sends nothing.
	puts atomic.Int64
	// requests counts every API call.
	requests atomic.Int64
}

// newTestServer mounts server.New with the memory stores and the spec limits.
func newTestServer(t *testing.T) *testServer {
	t.Helper()
	clock := realClock{}
	secretCfg := &secret.Config{
		MaxTextBytes:  65536,
		DefaultViews:  1,
		MaxViews:      100,
		DefaultExpiry: 24 * time.Hour,
		MaxExpiry:     7 * 24 * time.Hour,
	}
	requestCfg := &secret.RequestConfig{
		MaxTextBytes: 65536,
		DefaultTTL:   7 * 24 * time.Hour,
		MaxTTL:       30 * 24 * time.Hour,
	}
	h := server.New(server.Deps{
		Logger:        slog.New(slog.NewJSONHandler(io.Discard, nil)),
		SPA:           spaStub,
		Store:         store.NewMemory(clock),
		SecretConfig:  secretCfg,
		RequestStore:  store.NewRequestMemory(clock),
		RequestConfig: requestCfg,
	})

	ts := &testServer{}
	counter := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ts.requests.Add(1)
		if r.Method == http.MethodPut {
			ts.puts.Add(1)
		}
		h.Public.ServeHTTP(w, r)
	})
	ts.Server = httptest.NewServer(counter)
	t.Cleanup(ts.Close)
	return ts
}

// testEnv runs commands with buffers instead of the process streams.
type testEnv struct {
	t      *testing.T
	server *testServer
	// password is handed to --password or to a password prompt. The
	// passwordPrompts counter proves the prompt only appears when needed.
	password        string
	passwordPrompts int
	// env is what Getenv answers.
	env map[string]string
	// client, when set, replaces the HTTP client (transport tests).
	client *http.Client
}

// newTestEnv builds an env against a fresh real server.
func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return &testEnv{t: t, server: newTestServer(t), env: map[string]string{}}
}

// result is one command run.
type result struct {
	stdout string
	stderr string
	err    error
}

// run executes the CLI with stdin and args and returns what it printed.
func (e *testEnv) run(stdin string, args ...string) result {
	e.t.Helper()
	var stdout, stderr bytes.Buffer
	opts := Options{
		Stdin:  strings.NewReader(stdin),
		Stdout: &stdout,
		Stderr: &stderr,
		Getenv: func(key string) string { return e.env[key] },
		Client: e.client,
	}
	opts.ReadPassword = func(string) (string, error) {
		e.passwordPrompts++
		return e.password, nil
	}
	err := Execute(context.Background(), "test", args, opts)
	return result{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

// runOK runs the CLI and fails the test when it returns an error.
func (e *testEnv) runOK(stdin string, args ...string) result {
	e.t.Helper()
	res := e.run(stdin, args...)
	if res.err != nil {
		e.t.Fatalf("sealbox-cli %s: %v\nstderr:\n%s", strings.Join(args, " "), res.err, res.stderr)
	}
	return res
}

// share creates a secret and returns its link.
func (e *testEnv) share(text string, extra ...string) string {
	e.t.Helper()
	args := append([]string{"share", "--server", e.server.URL, "--text", text}, extra...)
	res := e.runOK("", args...)
	return strings.TrimSuffix(res.stdout, "\n")
}

// wantsNotFound fails the test unless res is the uniform not found: the one
// error every 404 maps to (§5), printed on stderr with nothing on stdout.
func (e *testEnv) wantsNotFound(res result, what string) {
	e.t.Helper()
	if !errors.Is(res.err, errNotFound) {
		e.t.Fatalf("%s error = %v, want the uniform not found", what, res.err)
	}
	if !strings.Contains(strings.ToLower(res.stderr), "not found") {
		e.t.Fatalf("%s stderr = %q, want the uniform message", what, res.stderr)
	}
	if res.stdout != "" {
		e.t.Fatalf("%s stdout = %q, want nothing on a failure", what, res.stdout)
	}
}

// requestLinks creates a request and returns the public link printed on
// stdout and the private link printed on stderr, labelled.
func (e *testEnv) requestLinks(extra ...string) (public, private, stderr string) {
	e.t.Helper()
	args := append([]string{"request", "--server", e.server.URL}, extra...)
	res := e.runOK("", args...)
	public = strings.TrimSuffix(res.stdout, "\n")
	for _, l := range strings.Split(res.stderr, "\n") {
		if l = strings.TrimSpace(l); strings.Contains(l, "/open#2.") {
			private = l
		}
	}
	if public == "" || private == "" {
		e.t.Fatalf("request printed public %q and private %q (stderr %q)", public, private, res.stderr)
	}
	return public, private, res.stderr
}

// getStatus calls the status endpoint with a raw manage token, so a test can
// prove that a printed manage link carries the real token.
func (e *testEnv) getStatus(path, manageToken string) string {
	e.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, e.server.URL+"/api"+path, nil)
	if err != nil {
		e.t.Fatalf("build the status request: %v", err)
	}
	req.Header.Set("Authorization", "Sealbox "+manageToken)
	resp, err := e.server.Client().Do(req)
	if err != nil {
		e.t.Fatalf("status request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read the status: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}
	return string(body)
}
