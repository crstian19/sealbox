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

// withFileSizeLimit lowers RLIMIT_FSIZE so the draft reservation fails with a
// disk-full-like error before any view is spent. It returns a restore function.
func withFileSizeLimit(t *testing.T, limit uint64) func() {
	t.Helper()
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Skipf("getrlimit: %v", err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	low := syscall.Rlimit{Cur: limit, Max: old.Max}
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
	restore := withFileSizeLimit(t, 4096)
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
	restore := withFileSizeLimit(t, 4096)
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
