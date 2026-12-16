//go:build linux

package cli

import (
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// belowReservation is under the 1 MiB a draft reserves, and over what the test
// binary writes to its own log while the limit is on.
const belowReservation = 512 << 10

// withFileSizeLimit lowers RLIMIT_FSIZE so the draft reservation fails with a
// disk-full-like error before any view is spent. It returns a restore function.
func withFileSizeLimit(t *testing.T) func() {
	t.Helper()
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Skipf("getrlimit: %v", err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	low := syscall.Rlimit{Cur: belowReservation, Max: old.Max}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &low); err != nil {
		signal.Reset(syscall.SIGXFSZ)
		t.Skipf("setrlimit: %v", err)
	}
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old)
		signal.Reset(syscall.SIGXFSZ)
	}
	t.Cleanup(restore)
	return restore
}

func TestOpenOutputReserveFailureBeforeTheView(t *testing.T) {
	e := newTestEnv(t)
	const text = "reserved before read"
	link := e.share(text, "--views", "2")
	path := filepath.Join(t.TempDir(), "out.txt")
	restore := withFileSizeLimit(t)
	res := e.run("", "open", link, "--output", path, "--json")
	restore()
	if res.err == nil {
		t.Fatal("open --output succeeded with a file size limit below the reservation")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed reservation left %q behind: %v", path, err)
	}
	if strings.Contains(res.stderr, text) || strings.Contains(res.stdout, text) {
		t.Fatalf("reservation error leaks the secret: stdout=%q stderr=%q", res.stdout, res.stderr)
	}
	// The view was not spent: the link still opens and yields the secret.
	if out := e.resultOf(e.runOK("", "open", link, "--json")); out["text"] != text {
		t.Fatalf("open after a failed reservation = %v, want the secret intact", out)
	}
}

func TestAnswerOutputReserveFailureBeforeTheView(t *testing.T) {
	e := newTestEnv(t)
	const answer = "reserved answer"
	public, private, _ := e.requestLinks()
	e.runOK("", "respond", public, "--text", answer)
	path := filepath.Join(t.TempDir(), "answer.txt")
	restore := withFileSizeLimit(t)
	res := e.run("", "answer", private, "--output", path, "--json")
	restore()
	if res.err == nil {
		t.Fatal("answer --output succeeded with a file size limit below the reservation")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed reservation left %q behind: %v", path, err)
	}
	if out := e.resultOf(e.runOK("", "answer", private, "--json")); out["text"] != answer {
		t.Fatalf("answer after a failed reservation = %v, want the answer intact", out)
	}
}

// A disk without room for the declared sizes costs no view.
func TestOpenOutputDirReserveFailureBeforeTheView(t *testing.T) {
	e := newFilesEnv(t)
	link := strings.TrimSpace(e.runOK("", "share", "--file", source(t, "a.txt", "alpha")).stdout)
	dir := t.TempDir()
	restore := withFileSizeLimit(t)
	res := e.run("", "open", link, "--output-dir", dir, "--json")
	restore()
	fail := e.failureOf(res, "error")
	if msg, _ := fail["message"].(string); !strings.Contains(msg, "no view was spent") {
		t.Fatalf("message = %q", msg)
	}
	if list, err := os.ReadDir(dir); err != nil || len(list) != 0 {
		t.Fatalf("directory = %v, %v; want it empty", list, err)
	}
	e.runOK("", "open", link, "--output-dir", dir)
	wantFile(t, filepath.Join(dir, "a.txt"), "alpha")
}

// A disk without room for the declared response sizes costs no view.
func TestAnswerOutputDirReserveFailureBeforeTheView(t *testing.T) {
	e := newFilesEnv(t)
	public, private, _ := e.requestLinks()
	e.runOK("", "respond", "--file", source(t, "a.txt", "alpha"), public)
	dir := t.TempDir()
	restore := withFileSizeLimit(t)
	res := e.run("", "answer", "--output-dir", dir, "--json", private)
	restore()
	fail := e.failureOf(res, "error")
	if msg, _ := fail["message"].(string); !strings.Contains(msg, "no view was spent") {
		t.Fatalf("message = %q", msg)
	}
	if list, err := os.ReadDir(dir); err != nil || len(list) != 0 {
		t.Fatalf("directory = %v, %v; want it empty", list, err)
	}
	e.runOK("", "answer", "--output-dir", dir, private)
	wantFile(t, filepath.Join(dir, "a.txt"), "alpha")
}

// A named pipe would block the open until somebody writes to it.
func TestShareFileRefusesANamedPipe(t *testing.T) {
	e := newFilesEnv(t)
	path := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if _, err := e.runWithin(t.Context(), strings.NewReader(""), "share", "--file", path); err == nil ||
		!strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("error = %v, want a refusal", err)
	}
}
