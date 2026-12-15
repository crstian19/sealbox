package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crstian19/sealbox/internal/client"
)

func TestFileToolsAreOffByDefault(t *testing.T) {
	fileTools := []string{"save_answer", "save_secret", "share_file"}

	t.Run("without --files-dir", func(t *testing.T) {
		s := connect(t, true)
		have := s.tools()
		for _, name := range fileTools {
			if _, ok := have[name]; ok {
				t.Fatalf("file tool %q is registered without --files-dir", name)
			}
		}
		for _, name := range fileTools {
			if _, err := s.cs.CallTool(context.Background(), &sdkmcp.CallToolParams{
				Name: name, Arguments: map[string]any{"name": "x"},
			}); err == nil {
				t.Fatalf("%s answered without --files-dir", name)
			}
		}
	})

	t.Run("with --files-dir", func(t *testing.T) {
		dir := t.TempDir()
		s := connectFiles(t, false, dir)
		have := s.tools()
		for _, name := range fileTools {
			tool, ok := have[name]
			if !ok {
				t.Fatalf("file tool %q is missing with --files-dir: %v", name, keys(have))
			}
			if tool.InputSchema == nil || tool.OutputSchema == nil {
				t.Fatalf("%s has no input or output schema", name)
			}
			if !strings.Contains(tool.Description, "file") && !strings.Contains(tool.Description, "secret") {
				t.Fatalf("%s does not describe what it does: %q", name, tool.Description)
			}
		}
	})
}

func TestFilesDirMustBeDedicatedAndPrivate(t *testing.T) {
	base := t.TempDir()
	missing := filepath.Join(base, "missing")
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o777); err != nil { //nolint:gosec // the test needs an unsafe directory
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o777); err != nil { //nolint:gosec // the test needs an unsafe directory
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"missing": missing, "file": file, "open": open} {
		t.Run(name, func(t *testing.T) {
			if _, err := New(Config{FilesDir: dir, Version: "test"}); err == nil {
				t.Fatal("New accepted an invalid files directory")
			} else if code, _ := client.Classify(err); code != client.CodeUsage {
				t.Fatalf("code = %s, want usage (%v)", code, err)
			}
		})
	}
}

func TestSaveAnswerWritesFileAndSpendsTheView(t *testing.T) {
	dir := t.TempDir()
	s := connectFiles(t, false, dir)
	created := s.ok("create_request", map[string]any{"ttl": "48h"})
	public := created["public_link"].(string)
	private := created["private_link"].(string)
	if out := s.ok("respond_request", map[string]any{"public_link": public, "text": "the answer text\n"}); out["sent"] != true {
		t.Fatalf("sent = %v", out["sent"])
	}

	out := s.ok("save_answer", map[string]any{"private_link": private, "name": "answer.txt"})
	if len(out) != 2 {
		t.Fatalf("save_answer result has %d fields, want only path and bytes: %v", len(out), out)
	}
	path, _ := out["path"].(string)
	if path != filepath.Join(dir, "answer.txt") {
		t.Fatalf("path = %q, want %q", path, filepath.Join(dir, "answer.txt"))
	}
	if bytes, _ := out["bytes"].(float64); int(bytes) != len("the answer text\n") {
		t.Fatalf("bytes = %v", out["bytes"])
	}
	if _, ok := out["text"]; ok {
		t.Fatal("save_answer returned the content")
	}
	if _, ok := out["hash"]; ok {
		t.Fatal("save_answer returned a content hash")
	}
	got, err := os.ReadFile(path) //nolint:gosec // test reads the file it just saved
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "the answer text\n" {
		t.Fatalf("file = %q", got)
	}
	if st, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %04o, want 0600", perm)
	}

	// The answer has one view and it was spent.
	s.fails("save_answer", map[string]any{"private_link": private, "name": "again.txt"}, client.CodeNotFound)
	if _, err := os.Stat(filepath.Join(dir, "again.txt")); err == nil {
		t.Fatal("a failed save_answer left an empty file behind")
	}
}

func TestSaveSecretWritesFileWithoutContent(t *testing.T) {
	dir := t.TempDir()
	s := connectFiles(t, false, dir)
	shared := s.ok("share_secret", map[string]any{"text": "db-password", "views": 2})
	link := shared["link"].(string)

	out := s.ok("save_secret", map[string]any{"link": link, "name": "cred.txt"})
	if len(out) != 2 {
		t.Fatalf("save_secret result has %d fields, want only path and bytes: %v", len(out), out)
	}
	path := out["path"].(string)
	if path != filepath.Join(dir, "cred.txt") {
		t.Fatalf("path = %q", path)
	}
	if bytes, _ := out["bytes"].(float64); int(bytes) != len("db-password") {
		t.Fatalf("bytes = %v", out["bytes"])
	}
	got, err := os.ReadFile(path) //nolint:gosec // test reads the file it just saved
	if err != nil || string(got) != "db-password" {
		t.Fatalf("file = %q, %v", got, err)
	}

	// With a password the secret is only written when the password is right.
	protected := s.ok("share_secret", map[string]any{"text": "guarded", "password": "pw"})
	s.fails("save_secret", map[string]any{"link": protected["link"], "name": "guarded.txt"}, client.CodeNoPrompt)
	if _, err := os.Stat(filepath.Join(dir, "guarded.txt")); err == nil {
		t.Fatal("a failed save_secret left an empty file behind")
	}
	out = s.ok("save_secret", map[string]any{"link": protected["link"], "password": "pw", "name": "guarded.txt"})
	got, err = os.ReadFile(out["path"].(string)) //nolint:gosec // test reads the file it created or saved
	if err != nil || string(got) != "guarded" {
		t.Fatalf("guarded file = %q, %v", got, err)
	}
}

func TestSaveChecksTargetBeforeSpendingTheView(t *testing.T) {
	dir := t.TempDir()
	s := connectFiles(t, false, dir)
	existing := filepath.Join(dir, "taken.txt")
	if err := os.WriteFile(existing, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}

	created := s.ok("create_request", map[string]any{"ttl": "48h"})
	public := created["public_link"].(string)
	private := created["private_link"].(string)
	s.ok("respond_request", map[string]any{"public_link": public, "text": "answer"})

	s.fails("save_answer", map[string]any{"private_link": private, "name": "taken.txt"}, client.CodeUsage)
	if got, err := os.ReadFile(existing); err != nil || string(got) != "keep me" { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("existing file = %q, %v; want it unchanged", got, err)
	}
	// The view is still there because the target was refused first.
	out := s.ok("save_answer", map[string]any{"private_link": private, "name": "free.txt"})
	if got, err := os.ReadFile(out["path"].(string)); err != nil || string(got) != "answer" { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("answer file = %q, %v", got, err)
	}

	shared := s.ok("share_secret", map[string]any{"text": "secret"})
	s.fails("save_secret", map[string]any{"link": shared["link"], "name": "taken.txt"}, client.CodeUsage)
	out = s.ok("save_secret", map[string]any{"link": shared["link"], "name": "free-secret.txt"})
	if got, err := os.ReadFile(out["path"].(string)); err != nil || string(got) != "secret" { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("secret file = %q, %v", got, err)
	}
}

func TestFileToolsRefusePathsOutsideTheDir(t *testing.T) {
	dir := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside content"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := connectFiles(t, true, dir)
	shared := s.ok("share_secret", map[string]any{"text": "inside", "views": 5})
	link := shared["link"].(string)

	badNames := []string{"../outside.txt", "/etc/passwd", filepath.Join(outsideDir, "new.txt"), "a/../../b"}
	for _, name := range badNames {
		t.Run("name/"+name, func(t *testing.T) {
			out := s.fails("share_file", map[string]any{"name": name}, client.CodeUsage)
			if msg, _ := out["message"].(string); strings.Contains(msg, "outside content") {
				t.Fatalf("error = %q, leaks content", msg)
			}
			s.fails("save_secret", map[string]any{"link": link, "name": name}, client.CodeUsage)
		})
	}

	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	out := s.fails("share_file", map[string]any{"name": "escape"}, client.CodeUsage)
	if msg, _ := out["message"].(string); strings.Contains(msg, "outside content") {
		t.Fatalf("error = %q, leaks content", msg)
	}
	s.fails("save_secret", map[string]any{"link": link, "name": "escape"}, client.CodeUsage)
	if got, err := os.ReadFile(outside); err != nil || string(got) != "outside content" { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("outside file = %q, %v; want it untouched", got, err)
	}
}

func TestShareFileSealsTextWithoutContentInContext(t *testing.T) {
	dir := t.TempDir()
	text := "user: admin\npass: s3cr3t\n"
	if err := os.WriteFile(filepath.Join(dir, "cred.txt"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s := connectFiles(t, false, dir)
	out := s.ok("share_file", map[string]any{"name": "cred.txt", "views": 2})
	for _, v := range out {
		if str, ok := v.(string); ok && strings.Contains(str, "s3cr3t") {
			t.Fatalf("share_file result leaks the content: %v", out)
		}
	}
	link, _ := out["link"].(string)
	manage, _ := out["manage_link"].(string)
	if !strings.Contains(link, "#1.") || !strings.Contains(manage, "/manage#1.") {
		t.Fatalf("link = %q, manage = %q", link, manage)
	}
	saved := s.ok("save_secret", map[string]any{"link": link, "name": "out.txt"})
	got, err := os.ReadFile(saved["path"].(string)) //nolint:gosec // test reads the file it created or saved
	if err != nil || string(got) != text {
		t.Fatalf("sealed text = %q, %v, want %q", got, err, text)
	}

	// Password protection works through save_secret.
	protected := s.ok("share_file", map[string]any{"name": "cred.txt", "password": "pw"})
	s.fails("save_secret", map[string]any{"link": protected["link"], "name": "no-pw.txt"}, client.CodeNoPrompt)
	pwOut := s.ok("save_secret", map[string]any{"link": protected["link"], "password": "pw", "name": "pw.txt"})
	if got, err := os.ReadFile(pwOut["path"].(string)); err != nil || string(got) != text { //nolint:gosec // test reads the file it created or saved
		t.Fatalf("password file = %q, %v", got, err)
	}
}

func TestShareFileRefusesNonUTF8AndOverLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.bin"), []byte{0xff, 0xfe, 0x00}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat("a", 65537)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "empty.txt"), []byte("   \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := connectFiles(t, false, dir)

	out := s.fails("share_file", map[string]any{"name": "bad.bin"}, client.CodeUsage)
	if msg, _ := out["message"].(string); !strings.Contains(msg, "UTF-8") {
		t.Fatalf("message = %q, want it to name UTF-8", msg)
	}
	out = s.fails("share_file", map[string]any{"name": "big.txt"}, client.CodeUsage)
	if msg, _ := out["message"].(string); !strings.Contains(msg, "65536") {
		t.Fatalf("message = %q, want the server text limit", msg)
	}
	out = s.fails("share_file", map[string]any{"name": "empty.txt"}, client.CodeUsage)
	if msg, _ := out["message"].(string); !strings.Contains(msg, "empty") {
		t.Fatalf("message = %q, want it to say the file is empty", msg)
	}
}

func TestFileErrorsCarryNoContent(t *testing.T) {
	dir := t.TempDir()
	s := connectFiles(t, false, dir)
	const content = "top-secret-value-123"
	shared := s.ok("share_secret", map[string]any{"text": content})
	target := filepath.Join(dir, "taken.txt")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := s.fails("save_secret", map[string]any{"link": shared["link"], "name": "taken.txt"}, client.CodeUsage)
	msg, _ := out["message"].(string)
	if strings.Contains(msg, content) {
		t.Fatalf("error leaks content: %q", msg)
	}
	if strings.Contains(msg, "#1.") {
		t.Fatalf("error leaks the link key: %q", msg)
	}
}
