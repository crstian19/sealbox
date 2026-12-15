package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenOutputWritesFileWithoutContent(t *testing.T) {
	e := newTestEnv(t)
	const text = "open output secret\nsecond line"
	link := e.share(text)
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.txt")

	res := e.runOK("", "open", link, "--output", path, "--json")
	out := e.resultOf(res)
	if len(out) != 3 {
		t.Fatalf("open --output --json result = %v, want path, bytes and views_left", out)
	}
	if _, ok := out["text"]; ok {
		t.Fatal("open --output returned text")
	}
	if got := out["path"]; got != path {
		t.Fatalf("path = %v, want %q", got, path)
	}
	if bytes, _ := out["bytes"].(json.Number).Int64(); int(bytes) != len(text) {
		t.Fatalf("bytes = %v, want %d", out["bytes"], len(text))
	}
	if left, _ := out["views_left"].(json.Number).Int64(); left != 0 {
		t.Fatalf("views_left = %v, want 0", out["views_left"])
	}
	if strings.Contains(res.stdout, text) || strings.Contains(res.stderr, text) {
		t.Fatalf("output leaks the secret: stdout=%q stderr=%q", res.stdout, res.stderr)
	}
	got, err := os.ReadFile(path) //nolint:gosec // test reads the file it created or saved
	if err != nil || string(got) != text {
		t.Fatalf("file = %q, %v", got, err)
	}
	if st, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %04o, want 0600", perm)
	}
}

func TestOpenOutputHumanModeKeepsStdoutEmpty(t *testing.T) {
	e := newTestEnv(t)
	const text = "human output"
	link := e.share(text)
	path := filepath.Join(t.TempDir(), "out.txt")
	res := e.runOK("", "open", link, "--output", path)
	if res.stdout != "" {
		t.Fatalf("stdout = %q, want nothing", res.stdout)
	}
	if strings.Contains(res.stderr, text) {
		t.Fatalf("stderr leaks the secret: %q", res.stderr)
	}
	if !strings.Contains(res.stderr, path) {
		t.Fatalf("stderr = %q, want the saved path", res.stderr)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != text { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("file = %q, %v", got, err)
	}
}

func TestOpenOutputChecksTargetBeforeTheView(t *testing.T) {
	e := newTestEnv(t)
	const text = "must still be readable"
	link := e.share(text, "--views", "2")
	dir := t.TempDir()
	existing := filepath.Join(dir, "taken.txt")
	if err := os.WriteFile(existing, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := e.run("", "open", link, "--output", existing, "--json")
	e.failureOf(res, "usage")
	if got, err := os.ReadFile(existing); err != nil || string(got) != "keep me" { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("existing file = %q, %v; want it unchanged", got, err)
	}
	// The view was not spent, so the same link still opens.
	res = e.runOK("", "open", link, "--json")
	if out := e.resultOf(res); out["text"] != text {
		t.Fatalf("second open = %v, want the secret intact", out)
	}

	// Missing parent directory fails the same way and leaves no file.
	before := e.server.requests.Load()
	missing := filepath.Join(dir, "missing", "out.txt")
	res = e.run("", "open", link, "--output", missing, "--json")
	e.failureOf(res, "usage")
	if e.server.requests.Load() != before {
		t.Fatal("the refused output path still called the API")
	}
}

func TestOpenOutputRemovesFileOnReadFailure(t *testing.T) {
	e := newTestEnv(t)
	link := e.share("once")
	e.runOK("", "open", link)
	path := filepath.Join(t.TempDir(), "never.txt")
	res := e.run("", "open", link, "--output", path, "--json")
	e.failureOf(res, "not_found")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed open left %q behind: %v", path, err)
	}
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

func TestAnswerOutputWritesFileWithoutContent(t *testing.T) {
	e := newTestEnv(t)
	var text strings.Builder
	for range 2000 {
		text.WriteString("answer line\n")
	}
	public, private, _ := e.requestLinks()
	e.runOK(text.String(), "respond", public)
	path := filepath.Join(t.TempDir(), "answer.txt")

	res := e.runOK("", "answer", private, "--output", path, "--json")
	out := e.resultOf(res)
	if len(out) != 2 {
		t.Fatalf("answer --output --json result = %v, want path and bytes", out)
	}
	if _, ok := out["text"]; ok {
		t.Fatal("answer --output returned text")
	}
	if got := out["path"]; got != path {
		t.Fatalf("path = %v, want %q", got, path)
	}
	if bytes, _ := out["bytes"].(json.Number).Int64(); int(bytes) != text.Len() {
		t.Fatalf("bytes = %v, want %d", out["bytes"], text.Len())
	}
	if strings.Contains(res.stdout, "answer line") || strings.Contains(res.stderr, "answer line") {
		t.Fatalf("output leaks the answer: stdout=%q stderr=%q", res.stdout, res.stderr)
	}
	got, err := os.ReadFile(path) //nolint:gosec // test reads the file it created or saved
	if err != nil || string(got) != text.String() {
		t.Fatalf("file = %q, %v", got, err)
	}
	if st, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %04o, want 0600", perm)
	}
}

func TestAnswerOutputChecksTargetBeforeTheView(t *testing.T) {
	e := newTestEnv(t)
	public, private, _ := e.requestLinks()
	e.runOK("", "respond", public, "--text", "the answer")
	dir := t.TempDir()
	existing := filepath.Join(dir, "taken.txt")
	if err := os.WriteFile(existing, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := e.run("", "answer", private, "--output", existing, "--json")
	e.failureOf(res, "usage")
	if got, err := os.ReadFile(existing); err != nil || string(got) != "keep me" { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("existing file = %q, %v; want it unchanged", got, err)
	}
	// The response was not read, so a second attempt works.
	path := filepath.Join(dir, "answer.txt")
	res = e.runOK("", "answer", private, "--output", path, "--json")
	if out := e.resultOf(res); out["bytes"] == nil {
		t.Fatalf("second answer = %v", out)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "the answer" { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("answer file = %q, %v", got, err)
	}
}

func TestAnswerOutputRemovesFileOnReadFailure(t *testing.T) {
	e := newTestEnv(t)
	_, private, _ := e.requestLinks()
	path := filepath.Join(t.TempDir(), "never.txt")
	res := e.run("", "answer", private, "--output", path, "--json")
	e.failureOf(res, "not_found")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unanswered request left %q behind: %v", path, err)
	}

	// A spent private link fails too and leaves no output file.
	public2, private2, _ := e.requestLinks()
	e.runOK("", "respond", public2, "--text", "answer")
	if out := e.runOK("", "answer", private2, "--output", filepath.Join(t.TempDir(), "first.txt"), "--json"); out.err != nil {
		t.Fatal(out.err)
	}
	second := filepath.Join(t.TempDir(), "second.txt")
	res = e.run("", "answer", private2, "--output", second, "--json")
	e.failureOf(res, "not_found")
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Fatalf("spent answer left %q behind: %v", second, err)
	}
}

func TestAnswerOutputHumanModeKeepsStdoutEmpty(t *testing.T) {
	e := newTestEnv(t)
	public, private, _ := e.requestLinks()
	e.runOK("", "respond", public, "--text", "hidden answer")
	path := filepath.Join(t.TempDir(), "out.txt")
	res := e.runOK("", "answer", private, "--output", path)
	if res.stdout != "" {
		t.Fatalf("stdout = %q, want nothing", res.stdout)
	}
	if strings.Contains(res.stderr, "hidden answer") {
		t.Fatalf("stderr leaks the answer: %q", res.stderr)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "hidden answer" { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("file = %q, %v", got, err)
	}
}

func TestAnswerOutputBadLinkLeavesNoFile(t *testing.T) {
	e := newTestEnv(t)
	_, private, _ := e.requestLinks()
	path := filepath.Join(t.TempDir(), "never.txt")
	res := e.run("", "answer", private, "--output", path, "--json")
	e.failureOf(res, "not_found")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed answer left %q behind: %v", path, err)
	}
}
