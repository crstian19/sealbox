package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/client"
)

func TestRespondAndAnswerFiles(t *testing.T) {
	e := newFilesEnv(t)
	public, private, _ := e.requestLinks()
	a, b := source(t, "a.txt", "alpha"), source(t, "b.bin", "")
	res := e.runOK("ignored", "respond", "--file", a, "--file", b, "--text", "a note", public)
	if res.stdout != "" {
		t.Fatalf("respond stdout = %q, want nothing", res.stdout)
	}
	if !strings.Contains(res.stderr, "Response sent") || !strings.Contains(res.stderr, "2, with a note") {
		t.Fatalf("stderr = %q", res.stderr)
	}

	dir := t.TempDir()
	res = e.runOK("", "answer", private, "--output-dir", dir)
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

func TestRespondAndAnswerFilesJSON(t *testing.T) {
	e := newFilesEnv(t)
	public, private, _ := e.requestLinks()
	path := source(t, "a.txt", "alpha")
	out := e.resultOf(e.runOK("", "respond", "--json", "--file", path, public))
	files, _ := out["files"].([]any)
	if out["sent"] != true || len(files) != 1 || out["note"] != false {
		t.Fatalf("respond result = %v", out)
	}
	if f, _ := files[0].(map[string]any); f["name"] != "a.txt" || f["bytes"] != json.Number("5") {
		t.Fatalf("respond file = %v", f)
	}

	dir := t.TempDir()
	res := e.runOK("", "answer", "--json", "--output-dir", dir, private)
	if strings.Contains(res.stdout, "alpha") {
		t.Fatalf("the result carries content: %s", res.stdout)
	}
	out = e.resultOf(res)
	files, _ = out["files"].([]any)
	if len(files) != 1 || out["views_left"] != json.Number("0") || out["note"] != nil || out["failed"] != nil {
		t.Fatalf("answer result = %v", out)
	}
	f, _ := files[0].(map[string]any)
	if f["name"] != "a.txt" || f["path"] != filepath.Join(dir, "a.txt") || f["bytes"] != json.Number("5") {
		t.Fatalf("saved file = %v", f)
	}
}

func TestAnswerOutputDirTextOnly(t *testing.T) {
	e := newFilesEnv(t)
	public, private, _ := e.requestLinks()
	e.runOK("", "respond", public, "--text", "only text")
	dir := t.TempDir()
	res := e.runOK("", "answer", "--output-dir", dir, private)
	if res.stdout != "" {
		t.Fatalf("stdout = %q, want nothing", res.stdout)
	}
	wantFile(t, filepath.Join(dir, "note.txt"), "only text")
}

// A partial failure is one object with both the error and what was saved.
func TestAnswerFilesJSONPartialFailure(t *testing.T) {
	e := newFilesEnv(t)
	public, private, _ := e.requestLinks()
	e.runOK("", "respond", "--file", source(t, "a", "1"), "--file", source(t, "b", "2"), public)
	gets := 0
	e.client = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/response/files/") {
			if gets++; gets == 1 {
				return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Header: http.Header{}}, nil
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	dir := t.TempDir()
	res := e.run("", "answer", "--json", "--output-dir", dir, private)
	e.failureOf(res, "error")
	out, _ := e.decodeJSON(res)["result"].(map[string]any)
	files, _ := out["files"].([]any)
	failed, _ := out["failed"].([]any)
	if len(files) != 1 || len(failed) != 1 || failed[0].(map[string]any)["name"] != "a" {
		t.Fatalf("result = %v, want b saved and a failed", out)
	}
	wantFile(t, filepath.Join(dir, "b"), "2")
}

// Everything the caller can fix is refused before anything is declared.
func TestRespondFileRefusals(t *testing.T) {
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
			public, _, _ := e.requestLinks()
			before := e.server.posts.Load()
			args := append([]string{"respond", "--json"}, tt.args...)
			args = append(args, public)
			res := e.run("", args...)
			fail := e.failureOf(res, tt.code)
			msg, _ := fail["message"].(string)
			if !strings.Contains(msg, tt.message) || strings.Contains(msg, "\x1b") {
				t.Fatalf("message = %q, want %q", msg, tt.message)
			}
			if got := e.server.posts.Load(); got != before {
				t.Fatalf("POSTs = %d, want %d: nothing must be declared", got, before)
			}
		})
	}
}

func TestRespondFileOnATextOnlyServer(t *testing.T) {
	e := newTestEnv(t) // SEALBOX_MAX_FILES=0
	public, private, _ := e.requestLinks()
	before := e.server.posts.Load()
	res := e.run("", "respond", "--json", "--server", e.server.URL, "--file", source(t, "a", "x"), public)
	fail := e.failureOf(res, "refused")
	if msg, _ := fail["message"].(string); !strings.Contains(msg, "does not accept files") {
		t.Fatalf("message = %q", msg)
	}
	if got := e.server.posts.Load(); got != before {
		t.Fatal("the refused respond declared a response")
	}
	// The request is still open for a text answer.
	out := e.resultOf(e.runOK("", "respond", "--json", "--server", e.server.URL, "--text", "still open", public))
	if out["sent"] != true {
		t.Fatalf("text respond after refusal = %v", out)
	}
	if got := e.runOK("", "answer", private); got.stdout != "still open" {
		t.Fatalf("answer = %q", got.stdout)
	}
}

// With --file stdin is the note only when --text-file - says so: a pipe that
// nobody closes must not block a respond.
func TestRespondFileStdin(t *testing.T) {
	e := newFilesEnv(t)
	ctx := context.Background()
	path := source(t, "a.txt", "alpha")

	public, private, _ := e.requestLinks()
	open, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	if _, err := e.runWithin(ctx, open, "respond", "--file", path, public); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	e.runOK("", "answer", private, "--output-dir", dir)
	if _, err := os.Stat(filepath.Join(dir, "note.txt")); !os.IsNotExist(err) {
		t.Fatalf("a note appeared from nowhere: %v", err)
	}
	wantFile(t, filepath.Join(dir, "a.txt"), "alpha")

	public, private, _ = e.requestLinks()
	if _, err := e.runWithin(ctx, strings.NewReader("piped\n"), "respond", "--file", path, "--text-file", "-", public); err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	e.runOK("", "answer", private, "--output-dir", dir)
	wantFile(t, filepath.Join(dir, "note.txt"), "piped\n")

	// Asked for, stdin is read to its end, and a Ctrl+C still stops it.
	public, _, _ = e.requestLinks()
	ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := e.runWithin(ctx, open, "respond", "--file", path, "--text-file", "-", public); !errors.Is(err, client.ErrInterrupted) {
		t.Fatalf("error = %v, want the interruption", err)
	}
}

// What can fail fails before the view: the same link opens afterwards.
func TestAnswerFilesRefusalsKeepTheView(t *testing.T) {
	e := newFilesEnv(t)
	public, private, _ := e.requestLinks()
	e.runOK("", "respond", "--file", source(t, "a.txt", "alpha"), public)
	shared := t.TempDir()
	if err := os.Chmod(shared, 0o777); err != nil { //nolint:gosec // the point of the case
		t.Fatal(err)
	}
	outPath := filepath.Join(t.TempDir(), "f")
	tests := []struct {
		name    string
		args    []string
		code    string
		message string
	}{
		{"no flag", nil, "refused", "--output-dir"},
		{"--output", []string{"--output", outPath}, "refused", "--output-dir"},
		{"both flags", []string{"--output", "f", "--output-dir", t.TempDir()}, "usage", "exclusive"},
		{"empty", []string{"--output-dir", ""}, "usage", "empty"},
		{"missing directory", []string{"--output-dir", filepath.Join(t.TempDir(), "nope")}, "usage", "no such file"},
		{"a file", []string{"--output-dir", source(t, "f", "")}, "usage", "directory"},
		{"writable by others", []string{"--output-dir", shared}, "usage", "writable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e.t = t
			args := append([]string{"answer", "--json", private}, tt.args...)
			fail := e.failureOf(e.run("", args...), tt.code)
			if msg, _ := fail["message"].(string); !strings.Contains(msg, tt.message) {
				t.Fatalf("message = %q, want %q", msg, tt.message)
			}
		})
	}
	e.t = t
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatalf("a refused --output left %q behind: %v", outPath, err)
	}
	if n := e.server.requests.Load(); n == 0 {
		t.Fatal("no API calls at all")
	}
	dir := t.TempDir()
	e.runOK("", "answer", "--output-dir", dir, private)
	wantFile(t, filepath.Join(dir, "a.txt"), "alpha")
}

// A file that changes while it is uploaded answers nothing, and the error says
// the request opens again after the reservation lapses.
func TestRespondFileSizeChange(t *testing.T) {
	e := newFilesEnv(t)
	public, _, _ := e.requestLinks()
	path := source(t, "log", strings.Repeat("x", 4096))
	var completes, truncateErr atomic.Int64
	e.client = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/response/complete") {
			completes.Add(1)
		}
		if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/response/files/") && truncateErr.Add(1) == 1 {
			if err := os.Truncate(path, 10); err != nil {
				return nil, err
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	res := e.run("", "respond", "--json", "--file", path, public)
	fail := e.failureOf(res, "error")
	msg, _ := fail["message"].(string)
	for _, want := range []string{"changed size", "request opens again after the reservation lapses"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message = %q, want %q", msg, want)
		}
	}
	if completes.Load() != 0 {
		t.Fatalf("completes = %d, want none", completes.Load())
	}
}

// H(pk) is checked before the limits or a declaration: a tampered link with
// files sends nothing beyond the key fetch.
func TestRespondTamperedHPKWithFilesSendsNothing(t *testing.T) {
	e := newFilesEnv(t)
	public, _, _ := e.requestLinks()
	before := e.server.requests.Load()
	postsBefore := e.server.posts.Load()
	res := e.run("", "respond", "--json", "--file", source(t, "a", "x"), tamperHPK(t, public))
	e.failureOf(res, string(client.CodeKeyMismatch))
	if got := e.server.requests.Load() - before; got != 1 {
		t.Fatalf("%d API calls after a tampered link, want only the key fetch", got)
	}
	if got := e.server.posts.Load(); got != postsBefore {
		t.Fatalf("POSTs after a tampered link = %d, want %d", got, postsBefore)
	}
}
