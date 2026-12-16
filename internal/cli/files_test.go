package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/client"
	"github.com/crstian19/sealbox/internal/client/clienttest"
	"github.com/crstian19/sealbox/internal/secret"
)

// newFilesEnv is newTestEnv on a server that accepts files.
func newFilesEnv(t *testing.T) *testEnv {
	t.Helper()
	api := clienttest.NewFilesHandler(t.TempDir(), secret.Config{MaxFiles: 3, MaxFileBytes: 4096, MaxUploadBytes: 10000})
	ts := &testServer{}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ts.requests.Add(1)
		if r.Method == http.MethodPut {
			ts.puts.Add(1)
		}
		if r.Method == http.MethodPost {
			ts.posts.Add(1)
		}
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return &testEnv{t: t, server: ts, env: map[string]string{client.EnvServer: ts.URL}}
}

// source writes a file to send and returns its path.
func source(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path) //nolint:gosec // test reads the file it saved
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v; want %q", path, got, err, want)
	}
}

func TestShareAndOpenFiles(t *testing.T) {
	e := newFilesEnv(t)
	e.password = "pw"
	a, b := source(t, "a.txt", "alpha"), source(t, "b.bin", "")
	res := e.runOK("ignored", "share", "--file", a, "--file", b, "--text", "a note", "--password")
	link := strings.TrimSpace(res.stdout)
	if !secretLinkPattern.MatchString(link) || !strings.Contains(res.stderr, "2, with a note") {
		t.Fatalf("stdout = %q, stderr = %q", res.stdout, res.stderr)
	}

	dir := t.TempDir()
	res = e.runOK("", "open", link, "--output-dir", dir)
	if res.stdout != "" {
		t.Fatalf("stdout = %q, want nothing", res.stdout)
	}
	for name, want := range map[string]string{"a.txt": "alpha", "b.bin": "", "note.txt": "a note"} {
		wantFile(t, filepath.Join(dir, name), want)
		if !strings.Contains(res.stderr, filepath.Join(dir, name)) {
			t.Errorf("stderr %q does not name %s", res.stderr, name)
		}
	}
}

func TestFilesJSON(t *testing.T) {
	e := newFilesEnv(t)
	path := source(t, "a.txt", "alpha")
	out := e.resultOf(e.runOK("", "share", "--json", "--file", path))
	files, _ := out["files"].([]any)
	if len(files) != 1 || out["note"] != false {
		t.Fatalf("share result = %v", out)
	}
	if f, _ := files[0].(map[string]any); f["name"] != "a.txt" || f["bytes"] != json.Number("5") {
		t.Fatalf("shared file = %v", f)
	}

	dir := t.TempDir()
	res := e.runOK("", "open", "--json", "--output-dir", dir, out["link"].(string))
	if strings.Contains(res.stdout, "alpha") {
		t.Fatalf("the result carries content: %s", res.stdout)
	}
	out = e.resultOf(res)
	files, _ = out["files"].([]any)
	if len(files) != 1 || out["views_left"] != json.Number("0") || out["note"] != nil || out["failed"] != nil {
		t.Fatalf("open result = %v", out)
	}
	f, _ := files[0].(map[string]any)
	if f["name"] != "a.txt" || f["path"] != filepath.Join(dir, "a.txt") || f["bytes"] != json.Number("5") {
		t.Fatalf("saved file = %v", f)
	}
}

// A partial failure is one object with both the error and what was saved.
func TestOpenFilesJSONPartialFailure(t *testing.T) {
	e := newFilesEnv(t)
	link := strings.TrimSpace(e.runOK("", "share", "--file", source(t, "a", "1"), "--file", source(t, "b", "2")).stdout)
	gets := 0
	e.client = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/files/") {
			if gets++; gets == 1 {
				return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Header: http.Header{}}, nil
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	dir := t.TempDir()
	res := e.run("", "open", "--json", "--output-dir", dir, link)
	e.failureOf(res, "error")
	out, _ := e.decodeJSON(res)["result"].(map[string]any)
	files, _ := out["files"].([]any)
	failed, _ := out["failed"].([]any)
	if len(files) != 1 || len(failed) != 1 || failed[0].(map[string]any)["name"] != "a" {
		t.Fatalf("result = %v, want b saved and a failed", out)
	}
	wantFile(t, filepath.Join(dir, "b"), "2")
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Everything the caller can fix is refused before the server hears of it, or
// at least before anything is reserved.
func TestShareFileRefusals(t *testing.T) {
	small := source(t, "small", "x")
	tests := []struct {
		name    string
		args    []string
		code    string
		message string
	}{
		{"missing", []string{"--file", filepath.Join(t.TempDir(), "nope")}, "usage", "no such file"},
		{"directory", []string{"--file", t.TempDir()}, "usage", "not a regular file"},
		{"same base name", []string{"--file", small, "--file", source(t, "small", "y")}, "usage", "rename one"},
		{"control character in the name", []string{"--file", source(t, "a\x1b[2Jb", "y")}, "usage", "rename it"},
		{"too large", []string{"--file", source(t, "large", strings.Repeat("x", 4097))}, "usage", "4096"},
		{"too many", []string{
			"--file", small, "--file", source(t, "b", ""), "--file", source(t, "c", ""), "--file", source(t, "d", ""),
		}, "usage", "at most 3"},
		{"too much together", []string{
			"--file", source(t, "b", strings.Repeat("x", 4096)), "--file", source(t, "c", strings.Repeat("x", 4096)),
			"--file", source(t, "d", strings.Repeat("x", 4096)),
		}, "usage", "10000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFilesEnv(t)
			res := e.run("", append([]string{"share", "--json"}, tt.args...)...)
			fail := e.failureOf(res, tt.code)
			msg, _ := fail["message"].(string)
			if !strings.Contains(msg, tt.message) || strings.Contains(msg, "\x1b") {
				t.Fatalf("message = %q, want %q", msg, tt.message)
			}
			// GET /limits is the only call allowed.
			if n := e.server.requests.Load(); n > 1 {
				t.Fatalf("%d requests, want nothing reserved", n)
			}
		})
	}
}

func TestShareFileOnATextOnlyServer(t *testing.T) {
	e := newTestEnv(t) // SEALBOX_MAX_FILES=0
	res := e.run("", "share", "--json", "--server", e.server.URL, "--file", source(t, "a", "x"))
	fail := e.failureOf(res, "refused")
	if msg, _ := fail["message"].(string); !strings.Contains(msg, "does not accept files") {
		t.Fatalf("message = %q", msg)
	}
	if e.server.requests.Load() != 1 {
		t.Fatal("the refused share reserved a record")
	}
}

// runWithin runs a command with the given stdin and fails when it hangs.
func (e *testEnv) runWithin(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	e.t.Helper()
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- Execute(ctx, "test", args, Options{
			Stdin: stdin, Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return e.env[k] },
		})
	}()
	select {
	case err := <-done:
		return strings.TrimSpace(stdout.String()), err
	case <-time.After(20 * time.Second):
		e.t.Fatal("the command waits for a stdin nobody closes")
		return "", nil
	}
}

// With --file stdin is the note only when --text-file - says so: a pipe that
// nobody closes must not block a share.
func TestShareFileStdin(t *testing.T) {
	e := newFilesEnv(t)
	ctx := context.Background()
	path := source(t, "a.txt", "alpha")
	open, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })

	link, err := e.runWithin(ctx, open, "share", "--file", path)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	e.runOK("", "open", link, "--output-dir", dir)
	if _, err := os.Stat(filepath.Join(dir, "note.txt")); !os.IsNotExist(err) {
		t.Fatalf("a note appeared from nowhere: %v", err)
	}

	link, err = e.runWithin(ctx, strings.NewReader("piped\n"), "share", "--file", path, "--text-file", "-")
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	e.runOK("", "open", link, "--output-dir", dir)
	wantFile(t, filepath.Join(dir, "note.txt"), "piped\n")

	// Asked for, stdin is read to its end, and a Ctrl+C still stops it.
	ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := e.runWithin(ctx, open, "share", "--file", path, "--text-file", "-"); !errors.Is(err, client.ErrInterrupted) {
		t.Fatalf("error = %v, want the interruption", err)
	}
}

// What can fail fails before the view: the same link opens afterwards.
func TestOpenFilesRefusalsKeepTheView(t *testing.T) {
	e := newFilesEnv(t)
	link := strings.TrimSpace(e.runOK("", "share", "--file", source(t, "a.txt", "alpha")).stdout)
	shared := t.TempDir()
	if err := os.Chmod(shared, 0o777); err != nil { //nolint:gosec // the point of the case
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		args    []string
		code    string
		message string
	}{
		{"no flag", nil, "refused", "--output-dir"},
		{"--output", []string{"--output", filepath.Join(t.TempDir(), "f")}, "refused", "--output-dir"},
		{"both flags", []string{"--output", "f", "--output-dir", t.TempDir()}, "usage", "exclusive"},
		{"empty", []string{"--output-dir", ""}, "usage", "empty"},
		{"missing directory", []string{"--output-dir", filepath.Join(t.TempDir(), "nope")}, "usage", "no such file"},
		{"a file", []string{"--output-dir", source(t, "f", "")}, "usage", "directory"},
		{"writable by others", []string{"--output-dir", shared}, "usage", "writable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e.t = t
			fail := e.failureOf(e.run("", append([]string{"open", "--json", link}, tt.args...)...), tt.code)
			if msg, _ := fail["message"].(string); !strings.Contains(msg, tt.message) {
				t.Fatalf("message = %q, want %q", msg, tt.message)
			}
		})
	}
	e.t = t
	dir := t.TempDir()
	e.runOK("", "open", link, "--output-dir", dir)
	wantFile(t, filepath.Join(dir, "a.txt"), "alpha")
}

// A missing or wrong password spends nothing and leaves no file.
func TestOpenFilesPasswordKeepsTheView(t *testing.T) {
	e := newFilesEnv(t)
	e.password = "right"
	link := strings.TrimSpace(e.runOK("", "share", "--password", "--file", source(t, "a.txt", "alpha")).stdout)
	dir := t.TempDir()
	e.failureOf(e.run("", "open", "--json", link, "--output-dir", dir), "no_prompt")
	e.password = "wrong"
	e.wantsNotFound(e.run("", "open", link, "--output-dir", dir), "a wrong password")
	if list, err := os.ReadDir(dir); err != nil || len(list) != 0 {
		t.Fatalf("directory = %v, %v; want it empty", list, err)
	}
	e.password = "right"
	e.runOK("", "open", link, "--output-dir", dir)
	wantFile(t, filepath.Join(dir, "a.txt"), "alpha")
}
