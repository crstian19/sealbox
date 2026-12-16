package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/localfile"
	"github.com/crstian19/sealbox/internal/suite1"
)

// requestIssues creates a request and returns its public and private links.
func (e *filesEnv) requestIssues() (public, private string) {
	e.t.Helper()
	req, err := e.c.Request(context.Background(), RequestOptions{})
	if err != nil {
		e.t.Fatalf("request: %v", err)
	}
	return req.PublicLink, req.PrivateLink
}

// answerToDir answers a private link into a fresh directory.
func (e *filesEnv) answerToDir(private string) (OpenDirResult, string, error) {
	e.t.Helper()
	root, err := localfile.Open(e.t.TempDir())
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	res, err := e.c.AnswerToDir(context.Background(), private, root)
	return res, root.Dir(), err
}

func TestRequestFilesRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		sizes map[string]int
		note  string
	}{
		{name: "empty file", sizes: map[string]int{"empty": 0}},
		{name: "one byte", sizes: map[string]int{"one": 1}},
		{name: "around one chunk", sizes: map[string]int{"below": mib - 1, "chunk": mib, "above": mib + 1}},
		{name: "several chunks and a note", sizes: map[string]int{"big.bin": 3*mib + 17, "small.txt": 5}, note: "a note\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFilesEnv(t)
			public, private := e.requestIssues()
			want := map[string][]byte{}
			var files []ShareFile
			for name, size := range tt.sizes {
				want[name] = suite1.RandomBytes(size)
				files = append(files, e.file(name, want[name]))
			}
			if tt.note != "" {
				want[NoteName] = []byte(tt.note)
			}
			if err := e.c.Respond(context.Background(), public, tt.note, files...); err != nil {
				t.Fatalf("respond: %v", err)
			}
			res, dir, err := e.answerToDir(private)
			if err != nil {
				t.Fatalf("answer: %v", err)
			}
			if len(res.Files) != len(tt.sizes) || (res.Note != nil) != (tt.note != "") || res.ViewsLeft != 0 {
				t.Fatalf("result = %+v", res)
			}
			e.wantDir(dir, want)
		})
	}
}

func TestAnswerToDirSavesATextAnswer(t *testing.T) {
	e := newFilesEnv(t)
	public, private := e.requestIssues()
	if err := e.c.Respond(context.Background(), public, "only text"); err != nil {
		t.Fatal(err)
	}
	_, dir, err := e.answerToDir(private)
	if err != nil {
		t.Fatal(err)
	}
	e.wantDir(dir, map[string][]byte{NoteName: []byte("only text")})
}

// An answer with files is refused by its metadata before the single view is
// spent, and the same link still saves later.
func TestAnswerRefusesFilesBeforeTheView(t *testing.T) {
	e := newFilesEnv(t)
	public, private := e.requestIssues()
	if err := e.c.Respond(context.Background(), public, "note", e.file("a.txt", []byte("alpha"))); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.Answer(context.Background(), private); !errors.Is(err, ErrAnswerHasFiles) {
		t.Fatalf("answer = %v, want the attachments refusal", err)
	}
	if n := e.reads.Load(); n != 0 {
		t.Fatalf("%d reads, want none before the refusal", n)
	}
	res, dir, err := e.answerToDir(private)
	if err != nil || len(res.Files) != 1 {
		t.Fatalf("answer to dir after refusal = %+v, %v", res, err)
	}
	e.wantDir(dir, map[string][]byte{"a.txt": []byte("alpha"), NoteName: []byte("note")})
}

// A name in the manifest is the sender's: nothing it says can leave the
// directory, and equal names do not cost a file.
func TestAnswerToDirWithHostileNames(t *testing.T) {
	e := newFilesEnv(t)
	public, private := e.requestIssues()
	names := []string{"../../up", "/etc/hosts", ".bashrc", "a\x1b]0;x\x07b", NoteName, NoteName}
	files := make([]ShareFile, 0, len(names))
	for i, name := range names {
		files = append(files, e.file(name, []byte{byte(i)}))
	}
	if err := e.c.Respond(context.Background(), public, "the real note", files...); err != nil {
		t.Fatal(err)
	}
	res, dir, err := e.answerToDir(private)
	if err != nil {
		t.Fatal(err)
	}
	e.wantDir(dir, map[string][]byte{
		NoteName: []byte("the real note"), "up": {0}, "hosts": {1}, "_.bashrc": {2}, "a]0;xb": {3},
		"note (1).txt": {4}, "note (2).txt": {5},
	})
	for _, f := range res.Files {
		if strings.ContainsAny(f.Name+f.Path, "\x1b\x07") {
			t.Errorf("the result carries an escape sequence: %+v", f)
		}
	}
}

// A drop in the middle resumes from the last chunk with the same grant.
func TestRequestDownloadResumesWithoutAnotherView(t *testing.T) {
	e := newFilesEnv(t)
	public, private := e.requestIssues()
	data := suite1.RandomBytes(4*mib + 99)
	if err := e.c.Respond(context.Background(), public, "", e.file("big", data)); err != nil {
		t.Fatal(err)
	}
	// Where each connection breaks: inside the header, inside a chunk, and on
	// the boundary between two.
	cuts := []int64{7, blobHeader + sealedChunk + 1000, blobHeader + 2*sealedChunk}
	var ranges []string
	e.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if r.Method != http.MethodGet || !strings.Contains(r.URL.Path, "/files/") {
			return false
		}
		ranges = append(ranges, r.Header.Get("Range"))
		if len(ranges) > len(cuts) {
			return false
		}
		var start int64
		if len(ranges) == 3 {
			start = blobHeader + sealedChunk
		}
		next.ServeHTTP(&cutWriter{ResponseWriter: w, left: cuts[len(ranges)-1] - start}, r)
		panic(http.ErrAbortHandler)
	}
	_, dir, err := e.answerToDir(private)
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	e.wantDir(dir, map[string][]byte{"big": data})
	want := []string{"", "", "bytes=1048608-", "bytes=2097200-"}
	if strings.Join(ranges, ",") != strings.Join(want, ",") {
		t.Fatalf("ranges = %q, want %q", ranges, want)
	}
	if n := e.reads.Load(); n != 1 {
		t.Fatalf("%d reads, want one", n)
	}
}

// A file that does not verify leaves nothing behind, and the others stay.
func TestRequestDamagedFileKeepsTheOthers(t *testing.T) {
	tests := []struct {
		name   string
		damage func(t *testing.T, path string)
		reason string
	}{
		{"tampered last chunk", func(t *testing.T, path string) {
			data, err := os.ReadFile(path) //nolint:gosec // the test's own blob
			if err != nil {
				t.Fatal(err)
			}
			data[len(data)-1] ^= 1
			if err := os.WriteFile(path, data, 0o600); err != nil { //nolint:gosec // the same blob
				t.Fatal(err)
			}
		}, "verification"},
		{"truncated", func(t *testing.T, path string) {
			if err := os.Truncate(path, blobHeader+sealedChunk); err != nil {
				t.Fatal(err)
			}
		}, "declared size"},
		{"gone", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}, "no longer offers"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFilesEnv(t)
			public, private := e.requestIssues()
			good := suite1.RandomBytes(100)
			if err := e.c.Respond(context.Background(), public, "note",
				e.file("bad", suite1.RandomBytes(2*mib)), e.file("good", good)); err != nil {
				t.Fatal(err)
			}
			for _, path := range e.storedBlobs() {
				if st, err := os.Stat(path); err == nil && st.Size() > mib {
					tt.damage(t, path)
				}
			}
			res, dir, err := e.answerToDir(private)
			if err == nil || len(res.Failed) != 1 || res.Failed[0].Name != "bad" {
				t.Fatalf("answer = %+v, %v; want only %q to fail", res, err, "bad")
			}
			for _, part := range []string{tt.reason, `"bad"`, filepath.Join(dir, "good"), "view was spent"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not say %q", err, part)
				}
			}
			e.wantDir(dir, map[string][]byte{"good": good, NoteName: []byte("note")})
		})
	}
}

// Every attempt of an upload starts over, and only a broken or busy server is
// worth another one. A failed upload never completes the response and says the
// request opens again when the reservation lapses.
func TestRequestUploadRetries(t *testing.T) {
	tests := []struct {
		name  string
		fail  func(w http.ResponseWriter, r *http.Request)
		puts  int64
		wants string // of the error; "" is a response that works
	}{
		{"dropped connection", func(_ http.ResponseWriter, r *http.Request) {
			_, _ = r.Body.Read(make([]byte, 1000))
			panic(http.ErrAbortHandler)
		}, 2, ""},
		{"busy", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}, 2, ""},
		{"refused", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
		}, 1, "400"},
		{"lapsed", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}, 1, "gave up"},
		{"long wait", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusTooManyRequests)
		}, 1, "rate limited"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFilesEnv(t)
			public, private := e.requestIssues()
			var puts atomic.Int64
			e.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
				if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/response/files/") && puts.Add(1) == 1 {
					tt.fail(w, r)
					return true
				}
				return false
			}
			data := suite1.RandomBytes(2*mib + 5)
			err := e.c.Respond(context.Background(), public, "", e.file("f", data))
			if puts.Load() != tt.puts {
				t.Errorf("%d uploads, want %d", puts.Load(), tt.puts)
			}
			if tt.wants != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wants) {
					t.Fatalf("respond = %v; want %q", err, tt.wants)
				}
				if !strings.Contains(err.Error(), "request opens again after the reservation lapses") {
					t.Fatalf("respond error = %q, want the lapse explanation", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_, dir, err := e.answerToDir(private)
			if err != nil {
				t.Fatal(err)
			}
			e.wantDir(dir, map[string][]byte{"f": data})
		})
	}
}

// A file that grows or shrinks during an upload completes nothing, and the
// failure says the request opens again after the reservation lapses.
func TestRequestRespondFailsWhenAFileChangesSize(t *testing.T) {
	for name, change := range map[string]func(f *os.File, size int64) error{
		"grows":   func(f *os.File, size int64) error { _, err := f.WriteAt([]byte("x"), size); return err },
		"shrinks": func(f *os.File, size int64) error { return f.Truncate(size - 1) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newFilesEnv(t)
			public, _ := e.requestIssues()
			f := e.file("log", suite1.RandomBytes(3*mib))
			var completes atomic.Int64
			e.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
				switch {
				case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/response/complete"):
					completes.Add(1)
				case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/response/files/"):
					// The upload is running, so the client has the file open.
					if err := change(f.File, f.Size); err != nil {
						t.Error(err)
					}
				}
				return false
			}
			err := e.c.Respond(context.Background(), public, "", f)
			if err == nil || !strings.Contains(err.Error(), "changed size") {
				t.Fatalf("respond = %v; want a refusal", err)
			}
			if !strings.Contains(err.Error(), "request opens again after the reservation lapses") {
				t.Fatalf("respond error = %q, want the lapse explanation", err)
			}
			if completes.Load() != 0 {
				t.Fatalf("completes = %d, want none", completes.Load())
			}
			e.wantNoBlobs()
		})
	}
}

// What fails before the declaration leaves the request open: no claim is made.
func TestRequestRespondChecksBeforeDeclaring(t *testing.T) {
	lim := limits{MaxFiles: 2, MaxFileBytes: 1000, MaxUploadBytes: 1500}
	if _, err := declareFiles([]ShareFile{{Name: "a", Size: 1}, {Name: "b", Size: 1}, {Name: "c", Size: 1}}, lim); err == nil {
		t.Fatal("declareFiles accepted more files than the limit")
	} else if code, _ := Classify(err); code != CodeUsage {
		t.Fatalf("too many code = %s, want %s", code, CodeUsage)
	}
	t.Run("file changed before declare", func(t *testing.T) {
		e := newFilesEnv(t)
		public, _ := e.requestIssues()
		f := e.file("log", suite1.RandomBytes(100))
		if err := f.File.Truncate(50); err != nil {
			t.Fatal(err)
		}
		var declares atomic.Int64
		e.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/response") {
				declares.Add(1)
			}
			return false
		}
		err := e.c.Respond(context.Background(), public, "", f)
		if err == nil || !strings.Contains(err.Error(), "changed size") {
			t.Fatalf("respond = %v, want the size refusal", err)
		}
		if declares.Load() != 0 {
			t.Fatalf("declares = %d, want none", declares.Load())
		}
	})
	t.Run("limits before declare", func(t *testing.T) {
		e := newFilesEnv(t)
		public, _ := e.requestIssues()
		var declares atomic.Int64
		e.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/response") {
				declares.Add(1)
			}
			return false
		}
		// The test server allows 8 MiB per file, 16 MiB together and 10 files.
		files := make([]ShareFile, 0, 11)
		for range 11 {
			files = append(files, ShareFile{Name: "f", Size: 1})
		}
		if err := e.c.Respond(context.Background(), public, "", files...); err == nil || !strings.Contains(err.Error(), "at most 10") {
			t.Fatalf("too many respond = %v", err)
		}
		if err := e.c.Respond(context.Background(), public, "", ShareFile{Name: "f", Size: 9 * mib}); err == nil || !strings.Contains(err.Error(), "at most") {
			t.Fatalf("too large respond = %v", err)
		}
		if declares.Load() != 0 {
			t.Fatalf("declares = %d, want none", declares.Load())
		}
	})
	t.Run("note before declare", func(t *testing.T) {
		e := newFilesEnv(t)
		public, _ := e.requestIssues()
		var declares atomic.Int64
		e.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/response") {
				declares.Add(1)
			}
			return false
		}
		big := strings.Repeat("x", 65537)
		if err := e.c.Respond(context.Background(), public, big, ShareFile{Name: "f", Size: 1}); err == nil || !strings.Contains(err.Error(), "65536") {
			t.Fatalf("long note respond = %v", err)
		}
		if declares.Load() != 0 {
			t.Fatalf("declares = %d, want none", declares.Load())
		}
	})
}

// Metadata outside the protocol is refused before a view or disk room is used.
func TestAnswerToDirRejectsHostileMetaBeforeTheView(t *testing.T) {
	e := newFilesEnv(t)
	public, private := e.requestIssues()
	if err := e.c.Respond(context.Background(), public, "text"); err != nil {
		t.Fatal(err)
	}
	e.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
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
	if _, err := e.c.AnswerToDir(context.Background(), private, root); err == nil {
		t.Fatal("answer accepted a negative declared size")
	}
	if n := e.reads.Load(); n != 0 {
		t.Fatalf("%d reads, want none", n)
	}
	if entries, err := os.ReadDir(root.Dir()); err != nil || len(entries) != 0 {
		t.Fatalf("directory = %v, %v; want it empty", entries, err)
	}
}

// Transfers outlive the total timeout of the JSON calls but not a stall.
func TestRequestTransferLimits(t *testing.T) {
	slow := func(e *filesEnv, wait time.Duration) {
		e.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
			if r.Method != http.MethodGet || !strings.Contains(r.URL.Path, "/files/") {
				return false
			}
			next.ServeHTTP(&slowWriter{ResponseWriter: w, ctx: r.Context(), wait: wait}, r)
			return true
		}
	}
	t.Run("a slow transfer passes", func(t *testing.T) {
		e := newFilesEnv(t)
		public, private := e.requestIssues()
		data := suite1.RandomBytes(mib)
		if err := e.c.Respond(context.Background(), public, "", e.file("f", data)); err != nil {
			t.Fatal(err)
		}
		e.c.http.Timeout = 500 * time.Millisecond
		slow(e, 30*time.Millisecond)
		_, dir, err := e.answerToDir(private)
		if err != nil {
			t.Fatal(err)
		}
		e.wantDir(dir, map[string][]byte{"f": data})
	})
	t.Run("a stalled download ends", func(t *testing.T) {
		e := newFilesEnv(t)
		public, private := e.requestIssues()
		if err := e.c.Respond(context.Background(), public, "", e.file("f", []byte("x"))); err != nil {
			t.Fatal(err)
		}
		e.c.stall = 20 * time.Millisecond
		slow(e, time.Hour)
		if _, _, err := e.answerToDir(private); err == nil || !strings.Contains(err.Error(), "stalled") {
			t.Fatalf("answer = %v, want a stall", err)
		}
	})
	t.Run("a stalled upload ends", func(t *testing.T) {
		e := newFilesEnv(t)
		public, _ := e.requestIssues()
		e.c.stall = 20 * time.Millisecond
		e.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method != http.MethodPut || !strings.Contains(r.URL.Path, "/response/files/") {
				return false
			}
			<-time.After(200 * time.Millisecond)
			return true
		}
		err := e.c.Respond(context.Background(), public, "", e.file("f", suite1.RandomBytes(6*mib)))
		if code, _ := Classify(err); err == nil || code != CodeUnreachable || !strings.Contains(err.Error(), "stalled") {
			t.Fatalf("respond = %v, want a stall", err)
		}
	})
	// A proxy or a slow store can work for long after the last byte.
	t.Run("a late answer to an upload passes", func(t *testing.T) {
		e := newFilesEnv(t)
		public, private := e.requestIssues()
		e.c.stall = 100 * time.Millisecond
		var puts atomic.Int64
		e.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
			if r.Method != http.MethodPut || !strings.Contains(r.URL.Path, "/response/files/") {
				return false
			}
			puts.Add(1)
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			<-time.After(1200 * time.Millisecond)
			w.WriteHeader(rec.Code)
			return true
		}
		data := suite1.RandomBytes(2 * mib)
		if err := e.c.Respond(context.Background(), public, "", e.file("f", data)); err != nil || puts.Load() != 1 {
			t.Fatalf("respond = %v after %d uploads, want one", err, puts.Load())
		}
		_, dir, err := e.answerToDir(private)
		if err != nil {
			t.Fatal(err)
		}
		e.wantDir(dir, map[string][]byte{"f": data})
	})
	t.Run("a file has a total limit", func(t *testing.T) {
		e := newFilesEnv(t)
		public, private := e.requestIssues()
		if err := e.c.Respond(context.Background(), public, "", e.file("f", suite1.RandomBytes(mib))); err != nil {
			t.Fatal(err)
		}
		e.c.fileTimeout = 100 * time.Millisecond
		slow(e, 30*time.Millisecond)
		if _, _, err := e.answerToDir(private); err == nil || !strings.Contains(err.Error(), "too long") {
			t.Fatalf("answer = %v, want the total limit", err)
		}
	})
}

// A cancelled transfer (Ctrl+C) stops at once and leaves nothing half done.
func TestRequestCancelledTransfers(t *testing.T) {
	onFile := func(e *filesEnv, method string, cancel func()) *atomic.Int64 {
		var completes atomic.Int64
		e.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/response/complete") {
				completes.Add(1)
			}
			if r.Method != method || !strings.Contains(r.URL.Path, "/files/") {
				return false
			}
			cancel()
			<-time.After(50 * time.Millisecond)
			return true
		}
		return &completes
	}
	t.Run("respond", func(t *testing.T) {
		e := newFilesEnv(t)
		public, _ := e.requestIssues()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		completes := onFile(e, http.MethodPut, cancel)
		err := e.c.Respond(ctx, public, "", e.file("f", suite1.RandomBytes(6*mib)))
		if !errors.Is(err, ErrInterrupted) || completes.Load() != 0 {
			t.Fatalf("respond = %v with %d completes; want an interruption", err, completes.Load())
		}
	})
	t.Run("answer", func(t *testing.T) {
		e := newFilesEnv(t)
		public, private := e.requestIssues()
		if err := e.c.Respond(context.Background(), public, "kept",
			e.file("a", []byte("a")), e.file("b", []byte("b"))); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		onFile(e, http.MethodGet, cancel)
		root, err := localfile.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = root.Close() }()
		res, err := e.c.AnswerToDir(ctx, private, root)
		if err == nil || len(res.Failed) != 2 || !strings.Contains(err.Error(), "interrupted") {
			t.Fatalf("answer = %+v, %v; want both files interrupted", res, err)
		}
		e.wantDir(root.Dir(), map[string][]byte{NoteName: []byte("kept")})
	})
}

// When the answer to the completion is lost the response may be in, so the
// message must not say that it was not sent.
func TestRequestRespondLostCompletion(t *testing.T) {
	e := newFilesEnv(t)
	public, private := e.requestIssues()
	e.intercept = func(_ http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if r.Method != http.MethodPut || !strings.HasSuffix(r.URL.Path, "/response/complete") {
			return false
		}
		next.ServeHTTP(httptest.NewRecorder(), r)
		panic(http.ErrAbortHandler) // the server did its part, the client never hears
	}
	err := e.c.Respond(context.Background(), public, "", e.file("f", []byte("data")))
	if err == nil || !strings.Contains(err.Error(), "may have been sent") || strings.Contains(err.Error(), "was not sent") {
		t.Fatalf("error = %v, want one that does not claim either outcome", err)
	}
	_, dir, err := e.answerToDir(private)
	if err != nil {
		t.Fatal(err)
	}
	e.wantDir(dir, map[string][]byte{"f": []byte("data")})
}
