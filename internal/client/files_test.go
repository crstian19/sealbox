package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/client/clienttest"
	"github.com/crstian19/sealbox/internal/localfile"
	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/suite1"
)

const mib = 1 << 20

// filesEnv is a client against the real API with files on. intercept, when set,
// sees every request before the API and answers it by returning true.
type filesEnv struct {
	t         *testing.T
	c         *Client
	blobs     string
	reads     atomic.Int64
	intercept func(w http.ResponseWriter, r *http.Request, next http.Handler) bool
}

func newFilesEnv(t *testing.T) *filesEnv {
	t.Helper()
	e := &filesEnv{t: t, blobs: t.TempDir()}
	api := clienttest.NewFilesHandler(e.blobs, secret.Config{MaxFiles: 10, MaxFileBytes: 8 * mib, MaxUploadBytes: 16 * mib})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/read") {
			e.reads.Add(1)
		}
		if e.intercept == nil || !e.intercept(w, r, api) {
			api.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	c, err := New(ts.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.retryWait = time.Millisecond
	e.c = c
	return e
}

// file writes data to a temporary file and opens it for a share.
func (e *filesEnv) file(name string, data []byte) ShareFile {
	e.t.Helper()
	path := filepath.Join(e.t.TempDir(), "source")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		e.t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0) //nolint:gosec // the file made above
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = f.Close() })
	return ShareFile{Name: name, File: f, Size: int64(len(data))}
}

func (e *filesEnv) share(o ShareOptions) string {
	e.t.Helper()
	res, err := e.c.Share(context.Background(), o)
	if err != nil {
		e.t.Fatalf("share: %v", err)
	}
	return res.Link
}

// open saves the link in a fresh directory.
func (e *filesEnv) open(link string) (OpenDirResult, string, error) {
	e.t.Helper()
	root, err := localfile.Open(e.t.TempDir())
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	res, err := e.c.OpenToDir(context.Background(), OpenOptions{Link: link}, root)
	return res, root.Dir(), err
}

// wantDir checks the exact content of a directory.
func (e *filesEnv) wantDir(dir string, want map[string][]byte) {
	e.t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, entry := range list {
		data, ok := want[entry.Name()]
		if !ok {
			e.t.Errorf("unexpected entry %q", entry.Name())
			continue
		}
		got, err := os.ReadFile(filepath.Join(dir, entry.Name())) //nolint:gosec // the test's own directory
		if err != nil || !bytes.Equal(got, data) {
			e.t.Errorf("%q has %d bytes (%v), want the %d that were sent", entry.Name(), len(got), err, len(data))
		}
	}
	if len(list) != len(want) {
		e.t.Errorf("%d entries, want %d", len(list), len(want))
	}
}

// wantNoBlobs waits for the store to be empty. The server may still be leaving
// the request of a cut upload, and it removes the partial file on its way out.
func (e *filesEnv) wantNoBlobs() {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(e.storedBlobs()) != 0 {
		if time.Now().After(deadline) {
			e.t.Fatalf("blobs left behind: %q", e.storedBlobs())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// storedBlobs lists the blobs the server holds.
func (e *filesEnv) storedBlobs() []string {
	e.t.Helper()
	var out []string
	err := filepath.WalkDir(e.blobs, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, path)
		}
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestFilesRoundTrip(t *testing.T) {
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
			want := map[string][]byte{}
			o := ShareOptions{Text: tt.note}
			for name, size := range tt.sizes {
				want[name] = suite1.RandomBytes(size)
				o.Files = append(o.Files, e.file(name, want[name]))
			}
			if tt.note != "" {
				want[NoteName] = []byte(tt.note)
			}
			res, dir, err := e.open(e.share(o))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			if len(res.Files) != len(tt.sizes) || (res.Note != nil) != (tt.note != "") || res.ViewsLeft != 0 {
				t.Fatalf("result = %+v", res)
			}
			e.wantDir(dir, want)
		})
	}
}

func TestOpenToDirSavesATextSecret(t *testing.T) {
	e := newFilesEnv(t)
	_, dir, err := e.open(e.share(ShareOptions{Text: "only text"}))
	if err != nil {
		t.Fatal(err)
	}
	e.wantDir(dir, map[string][]byte{NoteName: []byte("only text")})
}

// A name in the manifest is the sender's: nothing it says can leave the
// directory, and equal names do not cost a file.
func TestOpenToDirWithHostileNames(t *testing.T) {
	e := newFilesEnv(t)
	names := []string{"../../up", "/etc/hosts", ".bashrc", "a\x1b]0;x\x07b", NoteName, NoteName}
	o := ShareOptions{Text: "the real note"}
	for i, name := range names {
		o.Files = append(o.Files, e.file(name, []byte{byte(i)}))
	}
	res, dir, err := e.open(e.share(o))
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
func TestDownloadResumesWithoutAnotherView(t *testing.T) {
	e := newFilesEnv(t)
	data := suite1.RandomBytes(4*mib + 99)
	link := e.share(ShareOptions{Files: []ShareFile{e.file("big", data)}})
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
	_, dir, err := e.open(link)
	if err != nil {
		t.Fatalf("open: %v", err)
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

// cutWriter stops a response after left bytes.
type cutWriter struct {
	http.ResponseWriter
	left int64
}

func (w *cutWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.left {
		n, _ := w.ResponseWriter.Write(p[:w.left])
		w.left = 0
		_ = http.NewResponseController(w.ResponseWriter).Flush()
		return n, errors.New("cut")
	}
	w.left -= int64(len(p))
	return w.ResponseWriter.Write(p)
}

// A file that does not verify leaves nothing behind, and the others stay.
func TestDamagedFileKeepsTheOthers(t *testing.T) {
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
			good := suite1.RandomBytes(100)
			link := e.share(ShareOptions{Text: "note", Files: []ShareFile{
				e.file("bad", suite1.RandomBytes(2*mib)), e.file("good", good),
			}})
			for _, path := range e.storedBlobs() {
				if st, err := os.Stat(path); err == nil && st.Size() > mib {
					tt.damage(t, path)
				}
			}
			res, dir, err := e.open(link)
			if err == nil || len(res.Failed) != 1 || res.Failed[0].Name != "bad" {
				t.Fatalf("open = %+v, %v; want only %q to fail", res, err, "bad")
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
// worth another one.
func TestUploadRetries(t *testing.T) {
	tests := []struct {
		name  string
		fail  func(w http.ResponseWriter, r *http.Request)
		puts  int64
		wants string // of the error; "" is a share that works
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
			var puts atomic.Int64
			e.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
				if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/files/") && puts.Add(1) == 1 {
					tt.fail(w, r)
					return true
				}
				return false
			}
			data := suite1.RandomBytes(2*mib + 5)
			res, err := e.c.Share(context.Background(), ShareOptions{Files: []ShareFile{e.file("f", data)}})
			if puts.Load() != tt.puts {
				t.Errorf("%d uploads, want %d", puts.Load(), tt.puts)
			}
			if tt.wants != "" {
				if err == nil || res.Link != "" || !strings.Contains(err.Error(), tt.wants) {
					t.Fatalf("share = %+v, %v; want %q and no link", res, err, tt.wants)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_, dir, err := e.open(res.Link)
			if err != nil {
				t.Fatal(err)
			}
			e.wantDir(dir, map[string][]byte{"f": data})
		})
	}
}

// A file that grows or shrinks completes nothing, and the record is burned.
func TestShareFailsWhenAFileChangesSize(t *testing.T) {
	for name, change := range map[string]func(f *os.File, size int64) error{
		"grows":   func(f *os.File, size int64) error { _, err := f.WriteAt([]byte("x"), size); return err },
		"shrinks": func(f *os.File, size int64) error { return f.Truncate(size - 1) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newFilesEnv(t)
			f := e.file("log", suite1.RandomBytes(3*mib))
			var burns, completes atomic.Int64
			e.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
				switch {
				case r.Method == http.MethodDelete:
					burns.Add(1)
				case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/files/"):
					// The upload is running, so the client has the file open.
					if err := change(f.File, f.Size); err != nil {
						t.Error(err)
					}
				case r.Method == http.MethodPut:
					completes.Add(1)
				}
				return false
			}
			res, err := e.c.Share(context.Background(), ShareOptions{Files: []ShareFile{f}})
			if err == nil || !strings.Contains(err.Error(), "changed size") || res.Link != "" {
				t.Fatalf("share = %+v, %v; want a refusal", res, err)
			}
			if burns.Load() != 1 || completes.Load() != 0 {
				t.Fatalf("burns = %d, completes = %d", burns.Load(), completes.Load())
			}
			e.wantNoBlobs()
		})
	}
}

// Transfers outlive the total timeout of the JSON calls but not a stall.
func TestTransferLimits(t *testing.T) {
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
		data := suite1.RandomBytes(mib)
		link := e.share(ShareOptions{Files: []ShareFile{e.file("f", data)}})
		e.c.http.Timeout = 500 * time.Millisecond // about 33 writes of 30 ms take longer
		slow(e, 30*time.Millisecond)
		_, dir, err := e.open(link)
		if err != nil {
			t.Fatal(err)
		}
		e.wantDir(dir, map[string][]byte{"f": data})
	})
	t.Run("a stalled download ends", func(t *testing.T) {
		e := newFilesEnv(t)
		link := e.share(ShareOptions{Files: []ShareFile{e.file("f", []byte("x"))}})
		e.c.stall = 20 * time.Millisecond
		slow(e, time.Hour)
		if _, _, err := e.open(link); err == nil || !strings.Contains(err.Error(), "stalled") {
			t.Fatalf("open = %v, want a stall", err)
		}
	})
	t.Run("a stalled upload ends", func(t *testing.T) {
		e := newFilesEnv(t)
		e.c.stall = 20 * time.Millisecond
		e.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method != http.MethodPut {
				return false
			}
			<-time.After(200 * time.Millisecond)
			return true
		}
		_, err := e.c.Share(context.Background(), ShareOptions{Files: []ShareFile{e.file("f", suite1.RandomBytes(6*mib))}})
		if code, _ := Classify(err); err == nil || code != CodeUnreachable || !strings.Contains(err.Error(), "stalled") {
			t.Fatalf("share = %v, want a stall", err)
		}
	})
	// A proxy or a slow store can work for long after the last byte.
	t.Run("a late answer to an upload passes", func(t *testing.T) {
		e := newFilesEnv(t)
		e.c.stall = 100 * time.Millisecond
		var puts atomic.Int64
		var seen time.Time
		e.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
			if r.Method != http.MethodPut || !strings.Contains(r.URL.Path, "/files/") {
				return false
			}
			puts.Add(1)
			seen = time.Now()
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			<-time.After(1200 * time.Millisecond)
			w.WriteHeader(rec.Code)
			return true
		}
		res, err := e.c.Share(context.Background(), ShareOptions{
			Expiry: time.Hour, Files: []ShareFile{e.file("f", suite1.RandomBytes(2*mib))},
		})
		if err != nil || puts.Load() != 1 {
			t.Fatalf("share = %v after %d uploads, want one", err, puts.Load())
		}
		// The server counts the expiry from the reservation, before the upload.
		if limit := seen.Add(time.Hour); res.ExpiresAt.After(limit) {
			t.Fatalf("expires at %v, want no later than %v", res.ExpiresAt, limit)
		}
	})
	t.Run("a file has a total limit", func(t *testing.T) {
		e := newFilesEnv(t)
		link := e.share(ShareOptions{Files: []ShareFile{e.file("f", suite1.RandomBytes(mib))}})
		e.c.fileTimeout = 100 * time.Millisecond
		slow(e, 30*time.Millisecond)
		if _, _, err := e.open(link); err == nil || !strings.Contains(err.Error(), "too long") {
			t.Fatalf("open = %v, want the total limit", err)
		}
	})
}

// slowWriter waits before every write.
type slowWriter struct {
	http.ResponseWriter
	ctx  context.Context
	wait time.Duration
}

func (w *slowWriter) Write(p []byte) (int, error) {
	select {
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	case <-time.After(w.wait):
	}
	n, err := w.ResponseWriter.Write(p)
	_ = http.NewResponseController(w.ResponseWriter).Flush()
	return n, err
}

// A cancelled transfer (Ctrl+C) stops at once and leaves nothing half done.
func TestCancelledTransfers(t *testing.T) {
	onFile := func(e *filesEnv, method string, cancel func()) *atomic.Int64 {
		var burns atomic.Int64
		e.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodDelete {
				burns.Add(1)
			}
			if r.Method != method || !strings.Contains(r.URL.Path, "/files/") {
				return false
			}
			cancel()
			<-time.After(50 * time.Millisecond)
			return true
		}
		return &burns
	}
	t.Run("share", func(t *testing.T) {
		e := newFilesEnv(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		burns := onFile(e, http.MethodPut, cancel)
		res, err := e.c.Share(ctx, ShareOptions{Files: []ShareFile{e.file("f", suite1.RandomBytes(6*mib))}})
		if !errors.Is(err, ErrInterrupted) || res.Link != "" || burns.Load() != 1 {
			t.Fatalf("share = %+v, %v with %d burns; want an interruption and one burn", res, err, burns.Load())
		}
	})
	t.Run("open", func(t *testing.T) {
		e := newFilesEnv(t)
		link := e.share(ShareOptions{Text: "kept", Files: []ShareFile{e.file("a", []byte("a")), e.file("b", []byte("b"))}})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		onFile(e, http.MethodGet, cancel)
		root, err := localfile.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = root.Close() }()
		res, err := e.c.OpenToDir(ctx, OpenOptions{Link: link}, root)
		if err == nil || len(res.Failed) != 2 || !strings.Contains(err.Error(), "interrupted") {
			t.Fatalf("open = %+v, %v; want both files interrupted", res, err)
		}
		e.wantDir(root.Dir(), map[string][]byte{NoteName: []byte("kept")})
	})
}

func TestDeclareFilesLimits(t *testing.T) {
	lim := limits{MaxFiles: 2, MaxFileBytes: 1000, MaxUploadBytes: 1500}
	tests := []struct {
		name  string
		lim   limits
		sizes []int64
		code  Code
	}{
		{"at every limit", lim, []int64{700, 700}, ""},
		{"text only server", limits{}, []int64{1}, CodeRefused},
		{"too many", lim, []int64{1, 1, 1}, CodeUsage},
		{"one too large", lim, []int64{1001}, CodeUsage},
		{"too much together", lim, []int64{900, 900}, CodeUsage},
		{"past the protocol", limits{MaxFiles: 1, MaxFileBytes: 1 << 40, MaxUploadBytes: 1 << 40}, []int64{1 << 31}, CodeUsage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := make([]ShareFile, len(tt.sizes))
			for i, n := range tt.sizes {
				files[i] = ShareFile{Name: "f", Size: n}
			}
			_, err := declareFiles(files, tt.lim)
			if code, _ := Classify(err); code != tt.code {
				t.Fatalf("declareFiles = %v (%q), want %q", err, code, tt.code)
			}
		})
	}
}

// The sizes of the metadata are the server's word: they cannot make the client
// fill a disk.
func TestCheckDeclared(t *testing.T) {
	for name, sizes := range map[string][]int64{
		"negative":       {-1},
		"one too large":  {1 << 31},
		"too many bytes": {1 << 30, 1 << 30, 1 << 30},
	} {
		if err := checkDeclared(sizes); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := checkDeclared([]int64{1 << 30, 1 << 20}); err != nil {
		t.Errorf("legal sizes: %v", err)
	}
}

// A bad key share loses the files, not the note: the view is already spent.
func TestOpenToDirKeepsTheNoteWithoutAKeyShare(t *testing.T) {
	e := newFilesEnv(t)
	link := e.share(ShareOptions{Text: "note", Files: []ShareFile{e.file("f", []byte("data"))}})
	e.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if !strings.HasSuffix(r.URL.Path, "/read") {
			return false
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Error(err)
		}
		body["srv"] = "short"
		_ = json.NewEncoder(w).Encode(body)
		return true
	}
	res, dir, err := e.open(link)
	if err == nil || len(res.Failed) != 1 || res.Note == nil {
		t.Fatalf("result = %+v, %v; want the note saved and one failed file", res, err)
	}
	e.wantDir(dir, map[string][]byte{NoteName: []byte("note")})
}
