package secret

// What one client may hold while it uploads (§9): one upload per declared file,
// a few per client, a cap per process, and no body that stalls.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// wallClock is the real clock, which a synctest bubble fakes.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

const uniform429 = `{"title":"Too Many Requests","status":429,"detail":"Too Many Requests"}` + "\n"
const uniform503 = `{"title":"Service Unavailable","status":503,"detail":"Service Unavailable"}` + "\n"

// uploadServer mounts the file routes of a memory store.
func uploadServer(st store.Store, bs blob.Store, rl ratelimit.Limiter, rlCfg RateLimitConfig) http.Handler {
	r := chi.NewRouter()
	r.Use(WithClientIP(nil))
	MountFileRoutes(r, st, bs, fileConfig(), rl, rlCfg)
	return r
}

// declared is one pending secret with one declared file.
type declared struct {
	path    string
	creator []byte
	size    int64
}

func declare(t *testing.T, st store.Store, size int64) declared {
	t.Helper()
	fid := randomID()
	res, err := st.Reserve(t.Context(), store.Reservation{
		Views: 1, Expiry: time.Hour,
		Files: []store.DeclaredFile{{FileID: fid, PaddedSize: uint64(size)}}, //nolint:gosec // test size
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	return declared{path: "/secrets/" + encode(res.ID) + "/files/" + encode(fid), creator: res.CreatorToken, size: size}
}

func (d declared) put(ctx context.Context, h http.Handler, ip string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, http.MethodPut, d.path, body)
	req.RemoteAddr = net.JoinHostPort(ip, "1234")
	req.ContentLength = d.size
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Sealbox "+encode(d.creator))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func (d declared) bytes() io.Reader { return bytes.NewReader(make([]byte, d.size)) }

// diskUsage sums the bytes under dir, temp files included.
func diskUsage(t *testing.T, dir string) int64 {
	t.Helper()
	var total int64
	err := filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		fi, err := e.Info()
		if err == nil {
			total += fi.Size()
		}
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("walk: %v", err)
	}
	return total
}

// TestOneDeclarationHoldsItsOwnBytesOnly is the attack that filled the disk: 40
// connections send the same declared file and stop one byte short, so each one
// used to hold a whole temp file.
func TestOneDeclarationHoldsItsOwnBytesOnly(t *testing.T) {
	const size, conns = 1 << 20, 40
	dir := t.TempDir()
	clk := &fakeClock{now: time.Now()}
	st := store.NewMemory(clk)
	// No per-client limit: only the claim of the file may stop them.
	h := uploadServer(st, fsblob.New(dir), ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{})
	d := declare(t, st, size)

	release := make(chan struct{})
	var sent, done sync.WaitGroup
	sent.Add(conns)
	codes := make(chan int, conns)
	for range conns {
		done.Go(func() {
			var once sync.Once
			signal := func() { once.Do(sent.Done) }
			body := io.MultiReader(bytes.NewReader(make([]byte, size-1)), readerFunc(func([]byte) (int, error) {
				signal()
				<-release
				return 0, io.ErrUnexpectedEOF
			}))
			rec := d.put(t.Context(), h, "198.51.100.1", body)
			signal()
			codes <- rec.Code
		})
	}
	sent.Wait()
	used := diskUsage(t, dir)
	close(release)
	done.Wait()
	close(codes)

	if used > size {
		t.Fatalf("one declaration of %d bytes held %d on disk", size, used)
	}
	refused := 0
	for c := range codes {
		if c == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused != conns-1 {
		t.Fatalf("%d of %d connections refused, want all but one", refused, conns)
	}
	// The failed upload freed the claim, so the honest retry goes through.
	if rec := d.put(t.Context(), h, "198.51.100.1", d.bytes()); rec.Code != http.StatusNoContent {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
	if used := diskUsage(t, dir); used != size {
		t.Fatalf("disk after the retry = %d, want %d", used, size)
	}
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// TestCommittedFileIsNotReadAgain repeats the upload of a committed file: each
// one answers 204 and reads nothing.
func TestCommittedFileIsNotReadAgain(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	st := store.NewMemory(clk)
	h := uploadServer(st, fsblob.New(t.TempDir()), ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{PendingPerIP: 5})
	d := declare(t, st, 1<<20)
	if rec := d.put(t.Context(), h, "198.51.100.1", d.bytes()); rec.Code != http.StatusNoContent {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	for range 20 {
		body := readerFunc(func([]byte) (int, error) {
			t.Error("the body of a committed file was read")
			return 0, io.EOF
		})
		if rec := d.put(t.Context(), h, "198.51.100.1", body); rec.Code != http.StatusNoContent {
			t.Fatalf("repeat: %d %s", rec.Code, rec.Body)
		}
	}
}

// hangingUploads starts n uploads that send nothing and returns once all of
// them hold their place. stop ends them.
func hangingUploads(t *testing.T, h http.Handler, st store.Store, ip string, n int) (stop func()) {
	t.Helper()
	release := make(chan struct{})
	var started, done sync.WaitGroup
	for range n {
		d := declare(t, st, 1<<20)
		started.Add(1)
		done.Go(func() {
			var once sync.Once
			d.put(t.Context(), h, ip, readerFunc(func([]byte) (int, error) {
				once.Do(started.Done)
				<-release
				return 0, io.ErrUnexpectedEOF
			}))
		})
	}
	started.Wait()
	return func() { close(release); done.Wait() }
}

func TestConcurrentUploadsPerClient(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	st := store.NewMemory(clk)
	h := uploadServer(st, fsblob.New(t.TempDir()), ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{
		PendingPerIP: 3, RateLimitExempt: exemptPrefixes(t, "10.0.0.0/8"),
	})
	put := func(ip string) *httptest.ResponseRecorder {
		d := declare(t, st, 1<<10)
		return d.put(t.Context(), h, ip, d.bytes())
	}
	stop := hangingUploads(t, h, st, "198.51.100.1", 3)
	rec := put("198.51.100.1")
	if rec.Code != http.StatusTooManyRequests || rec.Body.String() != uniform429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("fourth upload: %d %q %v", rec.Code, rec.Body, rec.Header())
	}
	if rec := put("198.51.100.2"); rec.Code != http.StatusNoContent {
		t.Fatalf("another client: %d %s", rec.Code, rec.Body)
	}
	stopExempt := hangingUploads(t, h, st, "10.0.0.1", 4)
	stopExempt()
	stop()
	if rec := put("198.51.100.1"); rec.Code != http.StatusNoContent {
		t.Fatalf("after the others ended: %d %s", rec.Code, rec.Body)
	}
}

func TestConcurrentUploadsPerProcess(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	st := store.NewMemory(clk)
	h := uploadServer(st, fsblob.New(t.TempDir()), ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{})
	stop := hangingUploads(t, h, st, "198.51.100.1", maxProcessUploads)
	d := declare(t, st, 1<<10)
	rec := d.put(t.Context(), h, "198.51.100.2", d.bytes())
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != uniform503 || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("upload over the process cap: %d %q %v", rec.Code, rec.Body, rec.Header())
	}
	stop()
	if rec := d.put(t.Context(), h, "198.51.100.2", d.bytes()); rec.Code != http.StatusNoContent {
		t.Fatalf("after the others ended: %d %s", rec.Code, rec.Body)
	}
}

// TestUploadClaimIsRenewedAndExpires: a long upload keeps its file for as long
// as it runs, and a replica that died with one frees it within holdTTL.
func TestUploadClaimIsRenewedAndExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := store.NewMemory(wallClock{})
		rl := ratelimit.NewMemLimiter(wallClock{}, 0)
		gated := newGatedBlob(t)
		h := uploadServer(st, gated, rl, RateLimitConfig{PendingPerIP: 5})

		d := declare(t, st, 1<<10)
		first := make(chan int, 1)
		go func() { first <- d.put(t.Context(), h, "198.51.100.1", d.bytes()).Code }()
		<-gated.entered
		time.Sleep(3 * holdTTL)
		if rec := d.put(t.Context(), h, "198.51.100.1", d.bytes()); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("second upload while the first runs: %d, want 429", rec.Code)
		}
		close(gated.release)
		if code := <-first; code != http.StatusNoContent {
			t.Fatalf("first upload: %d", code)
		}

		// A replica took the claim and died: nothing renews it.
		d = declare(t, st, 1<<10)
		dead := uploads{rl: rl}.holds(t.Context(), pathID(t, d, 2), pathID(t, d, 4))
		if err := dead.take(t.Context()); err != nil {
			t.Fatal(err)
		}
		if rec := d.put(t.Context(), h, "198.51.100.1", d.bytes()); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("upload right after the crash: %d, want 429", rec.Code)
		}
		time.Sleep(holdTTL)
		if rec := d.put(t.Context(), h, "198.51.100.1", d.bytes()); rec.Code != http.StatusNoContent {
			t.Fatalf("upload once the claim ran out: %d, want 204", rec.Code)
		}
	})
}

func pathID(t *testing.T, d declared, part int) store.ID {
	t.Helper()
	id, err := parseID(string(bytes.Split([]byte(d.path), []byte("/"))[part]))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// TestUploadBodyPace runs bodies over a connection with deadlines, on a fake
// clock: every pace that could finish in time does, and a client that stops
// feeding the body is cut after the stall timeout.
func TestUploadBodyPace(t *testing.T) {
	const maxFile = 100 << 20
	tests := []struct {
		name string
		size int
		// chunk bytes are sent every gap.
		chunk int
		gap   time.Duration
		// storeLag is how long the blob store takes after each read.
		storeLag time.Duration
		cutAfter time.Duration // 0 means the body arrives whole
	}{
		{name: "largest file at the slowest pace that fits", size: maxFile, chunk: maxFile/60 + 1, gap: 9900 * time.Millisecond},
		{name: "silent for 25 s between bursts", size: 4 << 20, chunk: 256 << 10, gap: 25 * time.Second},
		{name: "2 KiB/s for a small file", size: 200 << 10, chunk: 2 << 10, gap: time.Second},
		{name: "a slow store is not the client's fault", size: 256 << 10, chunk: 64 << 10, storeLag: 45 * time.Second},
		{name: "nothing arrives", size: 1 << 20, chunk: 1 << 20, gap: time.Hour, cutAfter: defaultStallTimeout},
		{name: "one byte every five seconds", size: 1 << 20, chunk: 1, gap: 5 * time.Second, cutAfter: defaultStallTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, server := net.Pipe()
				go func() {
					buf := make([]byte, tt.chunk)
					for left := tt.size; left > 0; {
						select {
						case <-time.After(tt.gap):
						case <-t.Context().Done():
							return
						}
						n := min(left, tt.chunk)
						if _, err := client.Write(buf[:n]); err != nil {
							return
						}
						left -= n
					}
				}()
				start := time.Now()
				body := &uploadBody{
					ctx: t.Context(), r: io.LimitReader(server, int64(tt.size)), setDeadline: server.SetReadDeadline,
					end: start.Add(defaultTransferTimeout), stall: defaultStallTimeout,
				}
				buf := make([]byte, 64<<10)
				var got int
				var err error
				for err == nil {
					var n int
					n, err = body.Read(buf)
					got += n
					time.Sleep(tt.storeLag)
				}
				_ = server.Close()
				took := time.Since(start)
				if tt.cutAfter == 0 {
					if !errors.Is(err, io.EOF) || got != tt.size || body.err != nil {
						t.Fatalf("after %s: %d of %d bytes, %v", took, got, tt.size, err)
					}
					return
				}
				if !errors.Is(err, os.ErrDeadlineExceeded) || took > tt.cutAfter+time.Second {
					t.Fatalf("body cut after %s with %v, want %s", took, err, tt.cutAfter)
				}
			})
		})
	}
}

// TestStalledUploadFreesItsPlace stalls a real connection: the server answers
// 408, removes the temp file and takes the retry.
func TestStalledUploadFreesItsPlace(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{now: time.Now()}
	st := store.NewMemory(clk)
	cfg := fileConfig()
	cfg.StallTimeout = 200 * time.Millisecond
	r := chi.NewRouter()
	r.Use(WithClientIP(nil))
	MountFileRoutes(r, st, fsblob.New(dir), cfg, ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{PendingPerIP: 1})
	srv := httptest.NewServer(r)
	defer srv.Close()

	d := declare(t, st, 1<<20)
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	go func() { _, _ = pw.Write(make([]byte, 1000)) }()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL+d.path, pr)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = d.size
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Sealbox "+encode(d.creator))
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("stalled upload: %d, want 408", resp.StatusCode)
	}
	if used := diskUsage(t, dir); used != 0 {
		t.Fatalf("stalled upload left %d bytes", used)
	}
	if rec := d.put(t.Context(), r, "127.0.0.1", d.bytes()); rec.Code != http.StatusNoContent {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
}
