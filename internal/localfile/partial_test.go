package localfile

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"unicode"
	"unicode/utf8"

	"pgregory.net/rapid"
)

func TestSafeName(t *testing.T) {
	long := strings.Repeat("a", 300)
	tests := []struct{ name, in, want string }{
		{"plain", "report.pdf", "report.pdf"},
		{"spaces and accents", "informe año 1.pdf", "informe año 1.pdf"},
		{"relative path", "../../etc/passwd", "passwd"},
		{"absolute path", "/etc/cron.d/job", "job"},
		{"windows path", `C:\Windows\system32\evil.dll`, "evil.dll"},
		{"dots only", "..", "attachment"},
		{"one dot", ".", "attachment"},
		{"ends in a separator", "dir/", "attachment"},
		{"empty", "", "attachment"},
		{"blank", " \t ", "attachment"},
		{"hidden file", ".bashrc", "_.bashrc"},
		{"hidden after a space", "  .profile", "_.profile"},
		{"hidden after a control character", "\x00.profile", "_.profile"},
		{"option", "--checkpoint-action=exec=sh", "_--checkpoint-action=exec=sh"},
		{"terminal escape", "a\x1b[2Jb.txt", "a[2Jb.txt"},
		{"c1 escape", "a\u009b2Jb.txt", "a2Jb.txt"},
		{"newline", "a\nb.txt", "ab.txt"},
		{"right-to-left override", "invoice\u202efdp.exe", "invoicefdp.exe"},
		{"zero width", "pay\u200broll.txt", "payroll.txt"},
		{"trailing dots and spaces", "a.txt. . ", "a.txt"},
		{"too long keeps the extension", long + ".pdf", long[:251] + ".pdf"},
		{"too long multibyte", strings.Repeat("ñ", 200), strings.Repeat("ñ", 127)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SafeName(tt.in); got != tt.want {
				t.Fatalf("SafeName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// hostileName draws names biased towards what breaks a path or a terminal.
func hostileName() *rapid.Generator[string] {
	piece := rapid.OneOf(
		rapid.SampledFrom([]string{
			"/", `\`, "..", ".", "-", " ", "\x00", "\x1b[31m", "\u009b", "\u202e", "\u2028",
			"~", ":", "ñ", "🦭", "a.txt", strings.Repeat("x", 254), "CON", "note.txt",
		}),
		rapid.String(),
	)
	return rapid.Custom(func(t *rapid.T) string {
		return strings.Join(rapid.SliceOfN(piece, 0, 6).Draw(t, "pieces"), "")
	})
}

// TestSafeNameProperty: whatever the sender writes, the name is one visible,
// legal element of the directory, for every number it can get.
func TestSafeNameProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		safe := SafeName(hostileName().Draw(t, "name"))
		for _, name := range []string{safe, numbered(safe, rapid.IntRange(1, 1<<20).Draw(t, "n"))} {
			if name == "" || len(name) > maxNameBytes || !utf8.ValidString(name) {
				t.Fatalf("name %q has %d bytes or is not text", name, len(name))
			}
			if strings.ContainsAny(name, "/\\\x00") || !filepath.IsLocal(name) {
				t.Fatalf("name %q leaves the directory", name)
			}
			if name[0] == '.' || name[0] == '-' || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
				t.Fatalf("name %q is hidden, an option, or changes on Windows", name)
			}
			if i := strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }); i >= 0 {
				t.Fatalf("name %q carries a control character at %d", name, i)
			}
		}
	})
}

// openTemp opens a fresh private directory.
func openTemp(t *testing.T) *Root {
	t.Helper()
	root, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

// partial returns a draft with some room reserved.
func partial(t *testing.T, root *Root) *Draft {
	t.Helper()
	d, err := root.CreatePartial()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ReserveSize(context.Background(), reserveBlock+10); err != nil {
		t.Fatal(err)
	}
	return d
}

// entries lists the directory.
func entries(t *testing.T, root *Root) []string {
	t.Helper()
	list, err := os.ReadDir(root.Dir())
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(list))
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names
}

func TestSaveAsNeverReplacesAnEntry(t *testing.T) {
	root := openTemp(t)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(filepath.Join(root.Dir(), "a.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A dangling link: following it would create the file outside.
	if err := os.Symlink(outside, filepath.Join(root.Dir(), "a (1).txt")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root.Dir(), "a (2).txt"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a (3).txt", "a (4).txt"} {
		path, n, err := root.SaveAs(partial(t, root), "../a.txt", strings.NewReader("theirs"))
		if err != nil || n != 6 || path != filepath.Join(root.Dir(), want) {
			t.Fatalf("SaveAs = %q, %d, %v; want %q", path, n, err, want)
		}
		got, err := os.ReadFile(path) //nolint:gosec // the test reads what it saved
		if err != nil || string(got) != "theirs" {
			t.Fatalf("%s = %q, %v", want, got, err)
		}
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("stat %s = %v, %v; want mode 0600", want, st, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(root.Dir(), "a.txt")); err != nil || string(got) != "mine" {
		t.Fatalf("existing file = %q, %v; want it untouched", got, err)
	}
	if _, err := os.Lstat(outside); !os.IsNotExist(err) {
		t.Fatalf("the link was followed: %v", err)
	}
	if got := entries(t, root); len(got) != 5 {
		t.Fatalf("entries = %q, want no temporary file", got)
	}
}

func TestSaveAsLeavesNothingOnAFailure(t *testing.T) {
	root := openTemp(t)
	broken := errors.New("broken")
	content := io.MultiReader(strings.NewReader("half"), iotest.ErrReader(broken))
	if _, _, err := root.SaveAs(partial(t, root), "a.txt", content); !errors.Is(err, broken) {
		t.Fatalf("SaveAs = %v, want the read error", err)
	}
	if got := entries(t, root); len(got) != 0 {
		t.Fatalf("entries = %q, want an empty directory", got)
	}
}

// The final name must not exist while the content is still arriving.
func TestSaveAsNamesTheFileLast(t *testing.T) {
	root := openTemp(t)
	seen := []string(nil)
	content := io.MultiReader(strings.NewReader("data"), readerFunc(func([]byte) (int, error) {
		seen = entries(t, root)
		return 0, io.EOF
	}))
	if _, _, err := root.SaveAs(partial(t, root), "a.txt", content); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || !strings.HasPrefix(seen[0], ".sealbox-") {
		t.Fatalf("entries before the end = %q, want only the temporary file", seen)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestReserveSizeStopsWithTheContext(t *testing.T) {
	root := openTemp(t)
	d, err := root.CreatePartial()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := d.ReserveSize(ctx, 1<<40); !errors.Is(err, context.Canceled) {
		t.Fatalf("ReserveSize = %v, want the cancellation", err)
	}
	if got := entries(t, root); len(got) != 0 {
		t.Fatalf("entries = %q, want an empty directory", got)
	}
}
