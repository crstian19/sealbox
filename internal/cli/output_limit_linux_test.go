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

func TestOutputReserveFailureBeforeTheView(t *testing.T) {
	eachDelivery(t, newTestEnv, func(t *testing.T, d *delivery) {
		const text = "reserved before read"
		d.send("--text", text)
		path := filepath.Join(t.TempDir(), "out.txt")
		restore := withFileSizeLimit(t)
		res := d.run("", d.readArgs("--output", path, "--json")...)
		restore()
		if res.err == nil {
			t.Fatalf("%s --output succeeded with a file size limit below the reservation", d.readCmd)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("failed reservation left %q behind: %v", path, err)
		}
		if strings.Contains(res.stderr, text) || strings.Contains(res.stdout, text) {
			t.Fatalf("reservation error leaks the text: stdout=%q stderr=%q", res.stdout, res.stderr)
		}
		d.wantIntact(text)
	})
}

// A disk without room for the declared sizes costs no view.
func TestOutputDirReserveFailureBeforeTheView(t *testing.T) {
	eachDelivery(t, newFilesEnv, func(t *testing.T, d *delivery) {
		d.send("--file", source(t, "a.txt", "alpha"))
		dir := t.TempDir()
		restore := withFileSizeLimit(t)
		res := d.run("", d.readArgs("--output-dir", dir, "--json")...)
		restore()
		fail := d.failureOf(res, "error")
		if msg, _ := fail["message"].(string); !strings.Contains(msg, "no view was spent") {
			t.Fatalf("message = %q", msg)
		}
		wantEmpty(t, dir)
		d.runOK("", d.readArgs("--output-dir", dir)...)
		wantFile(t, filepath.Join(dir, "a.txt"), "alpha")
	})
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
