package cli

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestOutputWritesFileWithoutContent(t *testing.T) {
	text := strings.Repeat("a secret line\n", 2000) + "no newline at the end"
	eachDelivery(t, newTestEnv, func(t *testing.T, d *delivery) {
		d.send("--text", text)
		path := filepath.Join(t.TempDir(), "secret.txt")
		res := d.runOK("", d.readArgs("--output", path, "--json")...)
		out := d.resultOf(res)
		want := map[string]any{"path": path, "bytes": json.Number(strconv.Itoa(len(text)))}
		if d.public == "" { // an answer has a single view
			want["views_left"] = json.Number("0")
		}
		if !maps.Equal(out, want) {
			t.Fatalf("%s --output --json result = %v, want %v", d.readCmd, out, want)
		}
		if strings.Contains(res.stdout, "secret line") || strings.Contains(res.stderr, "secret line") {
			t.Fatalf("output leaks the text: stdout=%q stderr=%q", res.stdout, res.stderr)
		}
		wantFile(t, path, text)
		if st, err := os.Stat(path); err != nil {
			t.Fatal(err)
		} else if perm := st.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %04o, want 0600", perm)
		}
	})
}

func TestOutputHumanModeKeepsStdoutEmpty(t *testing.T) {
	eachDelivery(t, newTestEnv, func(t *testing.T, d *delivery) {
		const text = "human output"
		d.send("--text", text)
		path := filepath.Join(t.TempDir(), "out.txt")
		res := d.runOK("", d.readArgs("--output", path)...)
		if res.stdout != "" {
			t.Fatalf("stdout = %q, want nothing", res.stdout)
		}
		if strings.Contains(res.stderr, text) || !strings.Contains(res.stderr, path) {
			t.Fatalf("stderr = %q, want the saved path and not the text", res.stderr)
		}
		wantFile(t, path, text)
	})
}

func TestOutputChecksTargetBeforeTheView(t *testing.T) {
	eachDelivery(t, newTestEnv, func(t *testing.T, d *delivery) {
		d.send("--text", "must still be readable")
		dir := t.TempDir()
		existing := filepath.Join(dir, "taken.txt")
		if err := os.WriteFile(existing, []byte("keep me"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := d.server.requests.Load()
		for _, path := range []string{existing, filepath.Join(dir, "missing", "out.txt")} {
			d.failureOf(d.run("", d.readArgs("--output", path, "--json")...), "usage")
		}
		if d.server.requests.Load() != before {
			t.Fatal("a refused output path still called the API")
		}
		wantFile(t, existing, "keep me")
		// The only view was not spent.
		d.wantIntact("must still be readable")
	})
}

func TestOutputRemovesFileOnReadFailure(t *testing.T) {
	eachDelivery(t, newTestEnv, func(t *testing.T, d *delivery) {
		wantNoFile := func() {
			t.Helper()
			path := filepath.Join(t.TempDir(), "never.txt")
			d.failureOf(d.run("", d.readArgs("--output", path, "--json")...), "not_found")
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("the failed %s left %q behind: %v", d.readCmd, path, err)
			}
		}
		if d.public != "" {
			wantNoFile() // nobody has answered yet
		}
		d.send("--text", "once")
		d.wantIntact("once")
		wantNoFile() // the view is spent
	})
}

func TestOpenOutputNeverFollowsExistingSymlink(t *testing.T) {
	e := newTestEnv(t)
	link := e.share("secret")
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, linkPath); err != nil {
		t.Skipf("symlink: %v", err)
	}
	res := e.run("", "open", link, "--output", linkPath, "--json")
	e.failureOf(res, "usage")
	if got, err := os.ReadFile(target); err != nil || string(got) != "keep" { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("target = %q, %v; want it unchanged", got, err)
	}
}
