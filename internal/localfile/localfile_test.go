package localfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOpenValidatesDirectory(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		if _, err := Open(filepath.Join(t.TempDir(), "missing")); err == nil {
			t.Fatal("Open of a missing directory succeeded")
		}
	})

	t.Run("a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); err == nil {
			t.Fatal("Open of a regular file succeeded")
		}
	})

	t.Run("writable by group or others", func(t *testing.T) {
		for _, perm := range []os.FileMode{0o770, 0o707, 0o777, 0o720} {
			dir := t.TempDir()
			if err := os.Chmod(dir, perm); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(dir); err == nil {
				t.Fatalf("Open of mode %04o succeeded, want a refusal", perm)
			}
			_ = os.Chmod(dir, 0o700) //nolint:gosec // restore the private mode for TempDir cleanup
		}
	})

	t.Run("private directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // the test needs a private directory
			t.Fatal(err)
		}
		root, err := Open(dir)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = root.Close() }()
		if root.Dir() != dir {
			t.Fatalf("Dir = %q, want %q", root.Dir(), dir)
		}
	})
}

func TestNamesStayInsideTheRoot(t *testing.T) {
	root, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	good := []string{"file.txt", "sub/file.txt"}
	for _, name := range good {
		if _, err := root.Path(name); err != nil {
			t.Errorf("Path(%q) = %v, want ok", name, err)
		}
	}
	bad := []string{"", ".", "..", "../x", "a/../b", "/etc/passwd", "a//b", "./x", `..\x`, "a\\b"}
	for _, name := range bad {
		if _, err := root.Path(name); err == nil {
			t.Errorf("Path(%q) succeeded, want a refusal", name)
		}
		if _, err := root.Create(name); err == nil {
			t.Errorf("Create(%q) succeeded, want a refusal", name)
		}
	}
}

func TestCreateNeverOverwritesOrFollows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions differ on windows")
	}
	dir := t.TempDir()
	root, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	existing := filepath.Join(dir, "existing")
	if err := os.WriteFile(existing, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Create("existing"); err == nil {
		t.Fatal("Create of an existing file succeeded")
	}
	if got, err := os.ReadFile(existing); err != nil || string(got) != "keep me" { //nolint:gosec // test reads the file it created
		t.Fatalf("existing file = %q, %v; want it unchanged", got, err)
	}

	// A symlink in the directory is an existing entry too: O_EXCL refuses it
	// without touching its target.
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Create("link"); err == nil {
		t.Fatal("Create followed an existing symlink")
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "outside" { //nolint:gosec // test reads the file it created
		t.Fatalf("outside file = %q, %v; want it unchanged", got, err)
	}
}

func TestCreateCommitAndAbort(t *testing.T) {
	dir := t.TempDir()
	root, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	draft, err := root.Create("secret.txt")
	if err != nil {
		t.Fatal(err)
	}
	if draft.Path() != filepath.Join(dir, "secret.txt") {
		t.Fatalf("Path = %q", draft.Path())
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(draft.Path())
		if err != nil {
			t.Fatal(err)
		}
		if perm := st.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %04o, want 0600", perm)
		}
	}
	const text = "line one\nline two\n"
	n, err := draft.Commit(text)
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if n != len(text) {
		t.Fatalf("bytes = %d, want %d", n, len(text))
	}
	if got, err := os.ReadFile(draft.Path()); err != nil || string(got) != text {
		t.Fatalf("file = %q, %v", got, err)
	}

	aborted, err := root.Create("gone.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := aborted.Abort(); err != nil {
		t.Fatalf("Abort: %v", err)
	}
	if _, err := os.Stat(aborted.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("aborted file stat = %v, want not exist", err)
	}
}

func TestCommitFailureRemovesItsFile(t *testing.T) {
	dir := t.TempDir()
	root, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	draft, err := root.Create("broken.txt")
	if err != nil {
		t.Fatal(err)
	}
	// Break the descriptor so the write fails after the file exists.
	if err := draft.file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := draft.Commit("secret content"); err == nil {
		t.Fatal("Commit on a closed descriptor succeeded")
	}
	if _, err := os.Stat(draft.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("failed file stat = %v, want not exist", err)
	}
}

func TestReadTextStaysInsideRootAndCapsSize(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions differ on windows")
	}
	dir := t.TempDir()
	root, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := root.ReadText("note.txt")
	if err != nil || string(got) != "hello" {
		t.Fatalf("ReadText = %q, %v", got, err)
	}

	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := root.ReadText("escape"); err == nil {
		t.Fatal("ReadText followed a symlink out of the root")
	}

	big := make([]byte, MaxTextBytes+1)
	for i := range big {
		big[i] = 'a'
	}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := root.ReadText("big.txt"); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("ReadText of an oversized file = %v, want a size error", err)
	}
}

func TestCreatePathIsExclusive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.txt")
	draft, err := CreatePath(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := draft.Commit("data"); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if _, err := CreatePath(path); err == nil {
		t.Fatal("CreatePath overwrote an existing file")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "data" { //nolint:gosec // test reads the file it created
		t.Fatalf("file = %q, %v", got, err)
	}
}

func TestReserveClaimsRoomAndCommitTruncates(t *testing.T) {
	dir := t.TempDir()
	root, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	draft, err := root.Create("reserved.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := draft.Reserve(); err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	st, err := os.Stat(draft.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != MaxTextBytes {
		t.Fatalf("reserved size = %d, want %d", st.Size(), MaxTextBytes)
	}
	const content = "short content"
	n, err := draft.Commit(content)
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if n != len(content) {
		t.Fatalf("bytes = %d, want %d", n, len(content))
	}
	got, err := os.ReadFile(draft.Path()) //nolint:gosec // test reads the file it created
	if err != nil || string(got) != content {
		t.Fatalf("file = %q, %v; want %q", got, err, content)
	}
	st, err = os.Stat(draft.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != int64(len(content)) {
		t.Fatalf("final size = %d, want %d: padding stayed behind", st.Size(), len(content))
	}
}

func TestReserveFailureRemovesFile(t *testing.T) {
	dir := t.TempDir()
	root, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	draft, err := root.Create("nospace.txt")
	if err != nil {
		t.Fatal(err)
	}
	draft.write = func([]byte) error { return errors.New("injected disk full") }
	if err := draft.Reserve(); err == nil || !strings.Contains(err.Error(), "injected disk full") {
		t.Fatalf("Reserve error = %v, want the injected write failure", err)
	}
	if _, err := os.Stat(draft.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reserve failure left %q behind: %v", draft.Path(), err)
	}
	if err := draft.Abort(); err != nil {
		t.Fatalf("Abort after a failed Reserve: %v", err)
	}
}

func TestCommitFailureAfterReserveRemovesFile(t *testing.T) {
	dir := t.TempDir()
	root, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	draft, err := root.Create("broken-after-reserve.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := draft.Reserve(); err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	draft.writeAt = func([]byte) error { return errors.New("injected disk full on commit") }
	if _, err := draft.Commit("secret content"); err == nil || !strings.Contains(err.Error(), "injected disk full") {
		t.Fatalf("Commit error = %v, want the injected write failure", err)
	}
	if _, err := os.Stat(draft.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("failed commit left %q behind: %v", draft.Path(), err)
	}
}
