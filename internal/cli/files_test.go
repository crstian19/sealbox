package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
	ts := countCalls(t, api)
	return &testEnv{t: t, server: ts, env: map[string]string{client.EnvServer: ts.URL}}
}

// delivery is one way to send text and files from a command to another. Both
// ways share their code, so every test of a transfer runs on both.
type delivery struct {
	*testEnv
	sendCmd, readCmd string
	public, private  string // public is empty for a shared secret
}

// eachDelivery runs test on share and open, and on respond and answer.
func eachDelivery(t *testing.T, newEnv func(*testing.T) *testEnv, test func(t *testing.T, d *delivery)) {
	t.Helper()
	t.Run("secret", func(t *testing.T) {
		test(t, &delivery{testEnv: newEnv(t), sendCmd: "share", readCmd: "open"})
	})
	t.Run("request", func(t *testing.T) {
		d := &delivery{testEnv: newEnv(t), sendCmd: "respond", readCmd: "answer"}
		d.public, d.private, _ = d.requestLinks()
		test(t, d)
	})
}

// again starts another delivery on the same server.
func (d *delivery) again() *delivery {
	d.t.Helper()
	next := &delivery{testEnv: d.testEnv, sendCmd: d.sendCmd, readCmd: d.readCmd}
	if d.public != "" {
		next.public, next.private, _ = d.requestLinks()
	}
	return next
}

// sendArgs is the command that sends.
func (d *delivery) sendArgs(flags ...string) []string {
	args := append([]string{d.sendCmd, "--server", d.server.URL}, flags...)
	if d.public != "" {
		args = append(args, d.public)
	}
	return args
}

// sent takes the link that share prints. respond prints nothing.
func (d *delivery) sent(stdout string) {
	d.t.Helper()
	switch {
	case d.public == "":
		d.private = strings.TrimSpace(stdout)
		if !secretLinkPattern.MatchString(d.private) {
			d.t.Fatalf("share stdout = %q, want a link", stdout)
		}
	case stdout != "":
		d.t.Fatalf("respond stdout = %q, want nothing", stdout)
	}
}

// send runs the command that sends and returns what it printed.
func (d *delivery) send(flags ...string) result {
	d.t.Helper()
	res := d.runOK("ignored", d.sendArgs(flags...)...)
	d.sent(res.stdout)
	return res
}

// readArgs is the command that reads what was sent.
func (d *delivery) readArgs(flags ...string) []string {
	return append([]string{d.readCmd, d.private}, flags...)
}

// wantIntact fails unless what was sent can still be read as text.
func (d *delivery) wantIntact(text string) {
	d.t.Helper()
	if out := d.resultOf(d.runOK("", d.readArgs("--json")...)); out["text"] != text {
		d.t.Fatalf("%s = %v, want the text intact", d.readCmd, out)
	}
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

// wantEmpty fails unless nothing was saved in dir.
func wantEmpty(t *testing.T, dir string) {
	t.Helper()
	if list, err := os.ReadDir(dir); err != nil || len(list) != 0 {
		t.Fatalf("directory = %v, %v; want it empty", list, err)
	}
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path) //nolint:gosec // test reads the file it saved
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v; want %q", path, got, err, want)
	}
}

func TestSendAndSaveFiles(t *testing.T) {
	eachDelivery(t, newFilesEnv, func(t *testing.T, d *delivery) {
		res := d.send("--file", source(t, "a.txt", "alpha"), "--file", source(t, "b.bin", ""), "--text", "a note")
		if !strings.Contains(res.stderr, "2, with a note") {
			t.Fatalf("stderr = %q", res.stderr)
		}
		if d.public != "" && !strings.Contains(res.stderr, "Response sent") {
			t.Fatalf("stderr = %q, want the confirmation", res.stderr)
		}

		dir := t.TempDir()
		res = d.runOK("", d.readArgs("--output-dir", dir)...)
		if res.stdout != "" {
			t.Fatalf("stdout = %q, want nothing", res.stdout)
		}
		for name, want := range map[string]string{"a.txt": "alpha", "b.bin": "", "note.txt": "a note"} {
			wantFile(t, filepath.Join(dir, name), want)
			if !strings.Contains(res.stderr, filepath.Join(dir, name)) {
				t.Errorf("stderr %q does not name %s", res.stderr, name)
			}
		}
	})
}

func TestOutputDirTextOnly(t *testing.T) {
	eachDelivery(t, newFilesEnv, func(t *testing.T, d *delivery) {
		d.send("--text", "only text")
		dir := t.TempDir()
		if res := d.runOK("", d.readArgs("--output-dir", dir)...); res.stdout != "" {
			t.Fatalf("stdout = %q, want nothing", res.stdout)
		}
		wantFile(t, filepath.Join(dir, "note.txt"), "only text")
	})
}

func TestFilesJSON(t *testing.T) {
	eachDelivery(t, newFilesEnv, func(t *testing.T, d *delivery) {
		out := d.resultOf(d.runOK("", d.sendArgs("--json", "--file", source(t, "a.txt", "alpha"))...))
		files, _ := out["files"].([]any)
		if len(files) != 1 || out["note"] != false {
			t.Fatalf("%s result = %v", d.sendCmd, out)
		}
		if f, _ := files[0].(map[string]any); f["name"] != "a.txt" || f["bytes"] != json.Number("5") {
			t.Fatalf("sent file = %v", f)
		}
		if d.public == "" {
			d.private, _ = out["link"].(string)
		} else if out["sent"] != true {
			t.Fatalf("respond result = %v", out)
		}

		dir := t.TempDir()
		res := d.runOK("", d.readArgs("--json", "--output-dir", dir)...)
		if strings.Contains(res.stdout, "alpha") {
			t.Fatalf("the result carries content: %s", res.stdout)
		}
		out = d.resultOf(res)
		files, _ = out["files"].([]any)
		if len(files) != 1 || out["views_left"] != json.Number("0") || out["note"] != nil || out["failed"] != nil {
			t.Fatalf("%s result = %v", d.readCmd, out)
		}
		f, _ := files[0].(map[string]any)
		if f["name"] != "a.txt" || f["path"] != filepath.Join(dir, "a.txt") || f["bytes"] != json.Number("5") {
			t.Fatalf("saved file = %v", f)
		}
	})
}

// A partial failure is one object with both the error and what was saved.
func TestFilesJSONPartialFailure(t *testing.T) {
	eachDelivery(t, newFilesEnv, func(t *testing.T, d *delivery) {
		d.send("--file", source(t, "a", "1"), "--file", source(t, "b", "2"))
		gets := 0
		d.client = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/files/") {
				if gets++; gets == 1 {
					return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Header: http.Header{}}, nil
				}
			}
			return http.DefaultTransport.RoundTrip(r)
		})}
		dir := t.TempDir()
		res := d.run("", d.readArgs("--json", "--output-dir", dir)...)
		d.failureOf(res, "error")
		out, _ := d.decodeJSON(res)["result"].(map[string]any)
		files, _ := out["files"].([]any)
		failed, _ := out["failed"].([]any)
		if len(files) != 1 || len(failed) != 1 || failed[0].(map[string]any)["name"] != "a" {
			t.Fatalf("result = %v, want b saved and a failed", out)
		}
		wantFile(t, filepath.Join(dir, "b"), "2")
	})
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Everything the caller can fix is refused before anything is reserved.
func TestSendFileRefusals(t *testing.T) {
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
			eachDelivery(t, newFilesEnv, func(t *testing.T, d *delivery) {
				before := d.server.posts.Load()
				fail := d.failureOf(d.run("", d.sendArgs(append([]string{"--json"}, tt.args...)...)...), tt.code)
				msg, _ := fail["message"].(string)
				if !strings.Contains(msg, tt.message) || strings.Contains(msg, "\x1b") {
					t.Fatalf("message = %q, want %q", msg, tt.message)
				}
				if got := d.server.posts.Load(); got != before {
					t.Fatalf("%d POSTs, want %d: nothing must be reserved", got, before)
				}
			})
		})
	}
}

func TestSendFileToATextOnlyServer(t *testing.T) {
	eachDelivery(t, newTestEnv, func(t *testing.T, d *delivery) { // SEALBOX_MAX_FILES=0
		before := d.server.posts.Load()
		fail := d.failureOf(d.run("", d.sendArgs("--json", "--file", source(t, "a", "x"))...), "refused")
		if msg, _ := fail["message"].(string); !strings.Contains(msg, "does not accept files") {
			t.Fatalf("message = %q", msg)
		}
		if d.server.posts.Load() != before {
			t.Fatal("the refused files reserved a record")
		}
		// A request is still open for a text answer.
		d.send("--text", "still open")
		d.wantIntact("still open")
	})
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
// nobody closes must not block the command.
func TestSendFileStdin(t *testing.T) {
	eachDelivery(t, newFilesEnv, func(t *testing.T, d *delivery) {
		path := source(t, "a.txt", "alpha")
		open, w := io.Pipe()
		t.Cleanup(func() { _ = w.Close() })

		stdout, err := d.runWithin(t.Context(), open, d.sendArgs("--file", path)...)
		if err != nil {
			t.Fatal(err)
		}
		d.sent(stdout)
		dir := t.TempDir()
		d.runOK("", d.readArgs("--output-dir", dir)...)
		if _, err := os.Stat(filepath.Join(dir, "note.txt")); !os.IsNotExist(err) {
			t.Fatalf("a note appeared from nowhere: %v", err)
		}
		wantFile(t, filepath.Join(dir, "a.txt"), "alpha")

		d = d.again()
		stdout, err = d.runWithin(t.Context(), strings.NewReader("piped\n"), d.sendArgs("--file", path, "--text-file", "-")...)
		if err != nil {
			t.Fatal(err)
		}
		d.sent(stdout)
		dir = t.TempDir()
		d.runOK("", d.readArgs("--output-dir", dir)...)
		wantFile(t, filepath.Join(dir, "note.txt"), "piped\n")

		// Asked for, stdin is read to its end, and a Ctrl+C still stops it.
		d = d.again()
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if _, err := d.runWithin(ctx, open, d.sendArgs("--file", path, "--text-file", "-")...); !errors.Is(err, client.ErrInterrupted) {
			t.Fatalf("error = %v, want the interruption", err)
		}
	})
}

// What can fail fails before the view: the same link opens afterwards.
func TestSaveFilesRefusalsKeepTheView(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "f")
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
		{"--output", []string{"--output", outPath}, "refused", "--output-dir"},
		{"both flags", []string{"--output", "f", "--output-dir", t.TempDir()}, "usage", "exclusive"},
		{"empty", []string{"--output-dir", ""}, "usage", "empty"},
		{"missing directory", []string{"--output-dir", filepath.Join(t.TempDir(), "nope")}, "usage", "no such file"},
		{"a file", []string{"--output-dir", source(t, "f", "")}, "usage", "directory"},
		{"writable by others", []string{"--output-dir", shared}, "usage", "writable"},
	}
	eachDelivery(t, newFilesEnv, func(t *testing.T, d *delivery) {
		d.send("--file", source(t, "a.txt", "alpha"))
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				d.t = t
				fail := d.failureOf(d.run("", d.readArgs(append([]string{"--json"}, tt.args...)...)...), tt.code)
				if msg, _ := fail["message"].(string); !strings.Contains(msg, tt.message) {
					t.Fatalf("message = %q, want %q", msg, tt.message)
				}
			})
		}
		d.t = t
		if _, err := os.Stat(outPath); !os.IsNotExist(err) {
			t.Fatalf("a refused --output left %q behind: %v", outPath, err)
		}
		dir := t.TempDir()
		d.runOK("", d.readArgs("--output-dir", dir)...)
		wantFile(t, filepath.Join(dir, "a.txt"), "alpha")
	})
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
	wantEmpty(t, dir)
	e.password = "right"
	e.runOK("", "open", link, "--output-dir", dir)
	wantFile(t, filepath.Join(dir, "a.txt"), "alpha")
}
