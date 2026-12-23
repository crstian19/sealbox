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
	burns     atomic.Int64
	completes atomic.Int64
	intercept func(w http.ResponseWriter, r *http.Request, next http.Handler) bool
}

func newFilesEnv(t *testing.T) *filesEnv {
	t.Helper()
	e := &filesEnv{t: t, blobs: t.TempDir()}
	api := clienttest.NewFilesHandler(e.blobs, secret.Config{MaxFiles: 10, MaxFileBytes: 8 * mib, MaxUploadBytes: 16 * mib})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/read"):
			e.reads.Add(1)
		case r.Method == http.MethodDelete:
			e.burns.Add(1)
		case r.Method == http.MethodPut && !onFiles(r):
			e.completes.Add(1)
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

// onFiles tells whether a request carries the bytes of a file.
func onFiles(r *http.Request) bool { return strings.Contains(r.URL.Path, "/files/") }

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

// delivery carries files from one side to the other. Both ways use the same
// transfer code on different routes, so every test of a transfer runs on both.
type delivery struct {
	*filesEnv
	public, private string // public is empty for a shared secret
	expires         time.Time
}

// eachDelivery runs test on a shared secret and on the answer to a request.
func eachDelivery(t *testing.T, test func(t *testing.T, d *delivery)) {
	t.Helper()
	t.Run("secret", func(t *testing.T) {
		test(t, &delivery{filesEnv: newFilesEnv(t)})
	})
	t.Run("request", func(t *testing.T) { test(t, newRequest(t)) })
}

// newRequest creates a request that nobody has answered.
func newRequest(t *testing.T) *delivery {
	t.Helper()
	e := newFilesEnv(t)
	req, err := e.c.Request(context.Background(), RequestOptions{})
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	e.completes.Store(0) // creating the request publishes its key with a PUT
	return &delivery{filesEnv: e, public: req.PublicLink, private: req.PrivateLink}
}

// trySend shares the files, or answers the request with them.
func (d *delivery) trySend(ctx context.Context, note string, files ...ShareFile) error {
	d.t.Helper()
	if d.public != "" {
		return d.c.Respond(ctx, d.public, note, files...)
	}
	res, err := d.c.Share(ctx, ShareOptions{Text: note, Files: files, Expiry: time.Hour})
	if err != nil && res.Link != "" {
		d.t.Errorf("a failed share returned the link %q", res.Link)
	}
	d.private, d.expires = res.Link, res.ExpiresAt
	return err
}

func (d *delivery) send(note string, files ...ShareFile) {
	d.t.Helper()
	if err := d.trySend(context.Background(), note, files...); err != nil {
		d.t.Fatalf("send: %v", err)
	}
}

// save writes what was sent to a fresh directory.
func (d *delivery) save(ctx context.Context) (OpenDirResult, string, error) {
	d.t.Helper()
	root, err := localfile.Open(d.t.TempDir())
	if err != nil {
		d.t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	var res OpenDirResult
	if d.public != "" {
		res, err = d.c.AnswerToDir(ctx, d.private, root)
	} else {
		res, err = d.c.OpenToDir(ctx, OpenOptions{Link: d.private}, root)
	}
	return res, root.Dir(), err
}

// wantSaved saves what was sent and checks the exact content.
func (d *delivery) wantSaved(want map[string][]byte) OpenDirResult {
	d.t.Helper()
	res, dir, err := d.save(context.Background())
	if err != nil {
		d.t.Fatalf("save: %v", err)
	}
	d.wantDir(dir, want)
	return res
}

// wantAbandoned checks what a send that failed with err leaves: nothing
// completed, and a burned secret or a request that opens again by itself.
func (d *delivery) wantAbandoned(err error) {
	d.t.Helper()
	if n := d.completes.Load(); n != 0 {
		d.t.Errorf("%d completions, want none", n)
	}
	if d.public == "" {
		if n := d.burns.Load(); n != 1 {
			d.t.Errorf("%d burns, want one", n)
		}
	} else if !errors.Is(err, ErrInterrupted) && !strings.Contains(err.Error(), "request opens again after the reservation lapses") {
		d.t.Errorf("error %q does not say that the request opens again", err)
	}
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
			eachDelivery(t, func(t *testing.T, d *delivery) {
				want := map[string][]byte{}
				var files []ShareFile
				for name, size := range tt.sizes {
					want[name] = suite1.RandomBytes(size)
					files = append(files, d.file(name, want[name]))
				}
				if tt.note != "" {
					want[NoteName] = []byte(tt.note)
				}
				d.send(tt.note, files...)
				res := d.wantSaved(want)
				if len(res.Files) != len(tt.sizes) || (res.Note != nil) != (tt.note != "") || res.ViewsLeft != 0 {
					t.Fatalf("result = %+v", res)
				}
			})
		})
	}
}

func TestSaveToDirATextWithoutFiles(t *testing.T) {
	eachDelivery(t, func(_ *testing.T, d *delivery) {
		d.send("only text")
		d.wantSaved(map[string][]byte{NoteName: []byte("only text")})
	})
}

// A name in the manifest is the sender's: nothing it says can leave the
// directory, and equal names do not cost a file.
func TestSaveToDirWithHostileNames(t *testing.T) {
	eachDelivery(t, func(t *testing.T, d *delivery) {
		names := []string{"../../up", "/etc/hosts", ".bashrc", "a\x1b]0;x\x07b", NoteName, NoteName}
		files := make([]ShareFile, 0, len(names))
		for i, name := range names {
			files = append(files, d.file(name, []byte{byte(i)}))
		}
		d.send("the real note", files...)
		res := d.wantSaved(map[string][]byte{
			NoteName: []byte("the real note"), "up": {0}, "hosts": {1}, "_.bashrc": {2}, "a]0;xb": {3},
			"note (1).txt": {4}, "note (2).txt": {5},
		})
		for _, f := range res.Files {
			if strings.ContainsAny(f.Name+f.Path, "\x1b\x07") {
				t.Errorf("the result carries an escape sequence: %+v", f)
			}
		}
	})
}

// A drop in the middle resumes from the last chunk with the same grant.
func TestDownloadResumesWithoutAnotherView(t *testing.T) {
	eachDelivery(t, func(t *testing.T, d *delivery) {
		data := suite1.RandomBytes(4*mib + 99)
		d.send("", d.file("big", data))
		// Where each connection breaks: inside the header, inside a chunk, and
		// on the boundary between two.
		cuts := []int64{7, blobHeader + sealedChunk + 1000, blobHeader + 2*sealedChunk}
		var ranges []string
		d.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
			if r.Method != http.MethodGet || !onFiles(r) {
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
		d.wantSaved(map[string][]byte{"big": data})
		want := []string{"", "", "bytes=1048608-", "bytes=2097200-"}
		if strings.Join(ranges, ",") != strings.Join(want, ",") {
			t.Fatalf("ranges = %q, want %q", ranges, want)
		}
		if n := d.reads.Load(); n != 1 {
			t.Fatalf("%d reads, want one", n)
		}
	})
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
			eachDelivery(t, func(t *testing.T, d *delivery) {
				good := suite1.RandomBytes(100)
				d.send("note", d.file("bad", suite1.RandomBytes(2*mib)), d.file("good", good))
				for _, path := range d.storedBlobs() {
					if st, err := os.Stat(path); err == nil && st.Size() > mib {
						tt.damage(t, path)
					}
				}
				res, dir, err := d.save(context.Background())
				if err == nil || len(res.Failed) != 1 || res.Failed[0].Name != "bad" {
					t.Fatalf("save = %+v, %v; want only %q to fail", res, err, "bad")
				}
				for _, part := range []string{tt.reason, `"bad"`, filepath.Join(dir, "good"), "view was spent"} {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error %q does not say %q", err, part)
					}
				}
				d.wantDir(dir, map[string][]byte{"good": good, NoteName: []byte("note")})
			})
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
		wants string // of the error; "" is a send that works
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
			eachDelivery(t, func(t *testing.T, d *delivery) {
				var puts atomic.Int64
				d.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
					if r.Method == http.MethodPut && onFiles(r) && puts.Add(1) == 1 {
						tt.fail(w, r)
						return true
					}
					return false
				}
				data := suite1.RandomBytes(2*mib + 5)
				err := d.trySend(context.Background(), "", d.file("f", data))
				if puts.Load() != tt.puts {
					t.Errorf("%d uploads, want %d", puts.Load(), tt.puts)
				}
				if tt.wants != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wants) {
						t.Fatalf("send = %v; want %q", err, tt.wants)
					}
					d.wantAbandoned(err)
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				d.wantSaved(map[string][]byte{"f": data})
			})
		})
	}
}

// A file that grows or shrinks during its upload completes nothing.
func TestSendFailsWhenAFileChangesSize(t *testing.T) {
	for name, change := range map[string]func(f *os.File, size int64) error{
		"grows":   func(f *os.File, size int64) error { _, err := f.WriteAt([]byte("x"), size); return err },
		"shrinks": func(f *os.File, size int64) error { return f.Truncate(size - 1) },
	} {
		t.Run(name, func(t *testing.T) {
			eachDelivery(t, func(t *testing.T, d *delivery) {
				f := d.file("log", suite1.RandomBytes(3*mib))
				d.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
					if r.Method == http.MethodPut && onFiles(r) {
						// The upload is running, so the client has the file open.
						if err := change(f.File, f.Size); err != nil {
							t.Error(err)
						}
					}
					return false
				}
				err := d.trySend(context.Background(), "", f)
				if err == nil || !strings.Contains(err.Error(), "changed size") {
					t.Fatalf("send = %v; want a refusal", err)
				}
				d.wantAbandoned(err)
				d.wantNoBlobs()
			})
		})
	}
}

// Transfers outlive the total timeout of the JSON calls but not a stall.
func TestTransferLimits(t *testing.T) {
	slow := func(d *delivery, wait time.Duration) {
		d.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
			if r.Method != http.MethodGet || !onFiles(r) {
				return false
			}
			next.ServeHTTP(&slowWriter{ResponseWriter: w, ctx: r.Context(), wait: wait}, r)
			return true
		}
	}
	tests := []struct {
		name string
		test func(t *testing.T, d *delivery)
	}{
		{"a slow transfer passes", func(_ *testing.T, d *delivery) {
			data := suite1.RandomBytes(mib)
			d.send("", d.file("f", data))
			d.c.http.Timeout = 500 * time.Millisecond // about 33 writes of 30 ms take longer
			slow(d, 30*time.Millisecond)
			d.wantSaved(map[string][]byte{"f": data})
		}},
		{"a stalled download ends", func(t *testing.T, d *delivery) {
			d.send("", d.file("f", []byte("x")))
			d.c.stall = 20 * time.Millisecond
			slow(d, time.Hour)
			if _, _, err := d.save(context.Background()); err == nil || !strings.Contains(err.Error(), "stalled") {
				t.Fatalf("save = %v, want a stall", err)
			}
		}},
		{"a stalled upload ends", func(t *testing.T, d *delivery) {
			d.c.stall = 20 * time.Millisecond
			d.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
				if r.Method != http.MethodPut || !onFiles(r) {
					return false
				}
				<-time.After(200 * time.Millisecond)
				return true
			}
			err := d.trySend(context.Background(), "", d.file("f", suite1.RandomBytes(6*mib)))
			if code, _ := Classify(err); err == nil || code != CodeUnreachable || !strings.Contains(err.Error(), "stalled") {
				t.Fatalf("send = %v, want a stall", err)
			}
		}},
		// A proxy or a slow store can work for long after the last byte.
		{"a late answer to an upload passes", func(t *testing.T, d *delivery) {
			d.c.stall = 100 * time.Millisecond
			var puts atomic.Int64
			var seen time.Time
			d.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
				if r.Method != http.MethodPut || !onFiles(r) {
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
			data := suite1.RandomBytes(2 * mib)
			if err := d.trySend(context.Background(), "", d.file("f", data)); err != nil || puts.Load() != 1 {
				t.Fatalf("send = %v after %d uploads, want one", err, puts.Load())
			}
			// The server counts the expiry from the reservation, before the
			// upload. An answer has no expiry of its own.
			if limit := seen.Add(time.Hour); d.expires.After(limit) {
				t.Fatalf("expires at %v, want no later than %v", d.expires, limit)
			}
			d.wantSaved(map[string][]byte{"f": data})
		}},
		{"a file has a total limit", func(t *testing.T, d *delivery) {
			d.send("", d.file("f", suite1.RandomBytes(mib)))
			d.c.fileTimeout = 100 * time.Millisecond
			slow(d, 30*time.Millisecond)
			if _, _, err := d.save(context.Background()); err == nil || !strings.Contains(err.Error(), "too long") {
				t.Fatalf("save = %v, want the total limit", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { eachDelivery(t, tt.test) })
	}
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
	cancelOn := func(t *testing.T, d *delivery, method string) context.Context {
		ctx, cancel := context.WithCancel(t.Context())
		d.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method != method || !onFiles(r) {
				return false
			}
			cancel()
			<-time.After(50 * time.Millisecond)
			return true
		}
		return ctx
	}
	t.Run("send", func(t *testing.T) {
		eachDelivery(t, func(t *testing.T, d *delivery) {
			err := d.trySend(cancelOn(t, d, http.MethodPut), "", d.file("f", suite1.RandomBytes(6*mib)))
			if !errors.Is(err, ErrInterrupted) {
				t.Fatalf("send = %v; want an interruption", err)
			}
			d.wantAbandoned(err)
		})
	})
	t.Run("save", func(t *testing.T) {
		eachDelivery(t, func(t *testing.T, d *delivery) {
			d.send("kept", d.file("a", []byte("a")), d.file("b", []byte("b")))
			res, dir, err := d.save(cancelOn(t, d, http.MethodGet))
			if err == nil || len(res.Failed) != 2 || !strings.Contains(err.Error(), "interrupted") {
				t.Fatalf("save = %+v, %v; want both files interrupted", res, err)
			}
			d.wantDir(dir, map[string][]byte{NoteName: []byte("kept")})
		})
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
	d := &delivery{filesEnv: newFilesEnv(t)}
	d.send("note", d.file("f", []byte("data")))
	d.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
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
	res, dir, err := d.save(context.Background())
	if err == nil || len(res.Failed) != 1 || res.Note == nil {
		t.Fatalf("result = %+v, %v; want the note saved and one failed file", res, err)
	}
	d.wantDir(dir, map[string][]byte{NoteName: []byte("note")})
}
