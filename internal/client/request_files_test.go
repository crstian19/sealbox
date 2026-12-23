package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crstian19/sealbox/internal/localfile"
	"github.com/crstian19/sealbox/internal/suite1"
)

// An answer with files is refused by its metadata before the single view is
// spent, and the same link still saves later.
func TestAnswerRefusesFilesBeforeTheView(t *testing.T) {
	d := newRequest(t)
	d.send("note", d.file("a.txt", []byte("alpha")))
	if _, err := d.c.Answer(context.Background(), d.private); !errors.Is(err, ErrAnswerHasFiles) {
		t.Fatalf("answer = %v, want the attachments refusal", err)
	}
	if n := d.reads.Load(); n != 0 {
		t.Fatalf("%d reads, want none before the refusal", n)
	}
	d.wantSaved(map[string][]byte{"a.txt": []byte("alpha"), NoteName: []byte("note")})
}

// What fails before the declaration leaves the request open: no claim is made.
func TestRequestRespondChecksBeforeDeclaring(t *testing.T) {
	// The test server allows 8 MiB per file, 16 MiB together and 10 files.
	tests := []struct {
		name  string
		note  string
		files func(t *testing.T, d *delivery) []ShareFile
		wants string
	}{
		{"a file that already changed", "", func(t *testing.T, d *delivery) []ShareFile {
			f := d.file("log", suite1.RandomBytes(100))
			if err := f.File.Truncate(50); err != nil {
				t.Fatal(err)
			}
			return []ShareFile{f}
		}, "changed size"},
		{"too many files", "", func(*testing.T, *delivery) []ShareFile {
			return slices.Repeat([]ShareFile{{Name: "f", Size: 1}}, 11)
		}, "at most 10"},
		{"a file too large", "", func(*testing.T, *delivery) []ShareFile {
			return []ShareFile{{Name: "f", Size: 9 * mib}}
		}, "at most"},
		{"a note too long", strings.Repeat("x", 65537), func(*testing.T, *delivery) []ShareFile {
			return []ShareFile{{Name: "f", Size: 1}}
		}, "65536"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newRequest(t)
			var declares atomic.Int64
			d.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
				if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/response") {
					declares.Add(1)
				}
				return false
			}
			err := d.trySend(context.Background(), tt.note, tt.files(t, d)...)
			if err == nil || !strings.Contains(err.Error(), tt.wants) {
				t.Fatalf("respond = %v, want %q", err, tt.wants)
			}
			if n := declares.Load(); n != 0 {
				t.Fatalf("%d declarations, want none", n)
			}
		})
	}
}

// Metadata outside the protocol is refused before a view or disk room is used.
func TestAnswerToDirRejectsHostileMetaBeforeTheView(t *testing.T) {
	d := newRequest(t)
	d.send("text")
	d.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/response/meta") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"expires_at":"2030-01-01T00:00:00Z","files":[{"padded_size":-1}]}`))
			return true
		}
		return false
	}
	root, err := localfile.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if _, err := d.c.AnswerToDir(context.Background(), d.private, root); err == nil {
		t.Fatal("answer accepted a negative declared size")
	}
	if n := d.reads.Load(); n != 0 {
		t.Fatalf("%d reads, want none", n)
	}
	if entries, err := os.ReadDir(root.Dir()); err != nil || len(entries) != 0 {
		t.Fatalf("directory = %v, %v; want it empty", entries, err)
	}
}

// When the answer to the completion is lost the response may be in, so the
// message must not say that it was not sent.
func TestRequestRespondLostCompletion(t *testing.T) {
	d := newRequest(t)
	d.intercept = func(_ http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if r.Method != http.MethodPut || !strings.HasSuffix(r.URL.Path, "/response/complete") {
			return false
		}
		next.ServeHTTP(httptest.NewRecorder(), r)
		panic(http.ErrAbortHandler) // the server did its part, the client never hears
	}
	err := d.trySend(context.Background(), "", d.file("f", []byte("data")))
	if err == nil || !strings.Contains(err.Error(), "may have been sent") || strings.Contains(err.Error(), "was not sent") {
		t.Fatalf("error = %v, want one that does not claim either outcome", err)
	}
	d.wantSaved(map[string][]byte{"f": []byte("data")})
}
