package secret

// What one grant and one client may download (§9): a byte budget per grant that
// counts only what was sent, and a cap on concurrent downloads per client.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// shared is one file of three chunks behind one grant.
type shared struct {
	h     http.Handler
	path  string
	grant []byte
	data  []byte
}

// shareFile stores a ready secret with one file and spends its view.
func shareFile(t *testing.T, st store.Store, rl ratelimit.Limiter, rlCfg RateLimitConfig) shared {
	t.Helper()
	dir := t.TempDir()
	bs := fsblob.New(dir)
	size, err := suite1.BlobSize(2*suite1.ChunkSize + 1)
	if err != nil {
		t.Fatal(err)
	}
	fid := randomID()
	res, err := st.Reserve(t.Context(), store.Reservation{
		Views: 1, Expiry: time.Hour, Files: []store.DeclaredFile{{FileID: fid, PaddedSize: uint64(size)}}, //nolint:gosec // test size
	})
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte{0xA5}, int(size))
	key, err := blob.NewKey(res.ID, fid)
	if err != nil {
		t.Fatal(err)
	}
	if err := bs.Put(t.Context(), key.String(), bytes.NewReader(data), size); err != nil {
		t.Fatal(err)
	}
	token := bytes.Repeat([]byte{7}, store.TokenSize)
	if err := st.MarkFileUploaded(t.Context(), res.ID, res.CreatorToken, fid); err != nil {
		t.Fatal(err)
	}
	if err := st.Complete(t.Context(), res.ID, res.CreatorToken, store.Completion{
		LookupHash: readHashBytes(token), ReadHash: readHashBytes(token), Envelope: []byte{1, 1},
	}); err != nil {
		t.Fatal(err)
	}
	read, err := st.Read(t.Context(), res.ID, token)
	if err != nil {
		t.Fatal(err)
	}
	return shared{
		h: uploadServer(st, bs, rl, rlCfg), grant: read.FileGrants[0].Grant.Token, data: data,
		path: "/secrets/" + encode(res.ID) + "/files/" + encode(fid),
	}
}

// brokenLink is a client that goes away after limit bytes, 0 for never.
type brokenLink struct {
	*httptest.ResponseRecorder
	limit   int
	onWrite func()
}

func (b *brokenLink) Write(p []byte) (int, error) {
	if b.onWrite != nil {
		b.onWrite()
	}
	if b.limit > 0 && b.Body.Len()+len(p) > b.limit {
		n, _ := b.ResponseRecorder.Write(p[:b.limit-b.Body.Len()])
		return n, errors.New("connection reset by peer")
	}
	return b.ResponseRecorder.Write(p)
}

func (s shared) get(ip, rng string, limit int) *brokenLink {
	return s.getWith(ip, rng, &brokenLink{ResponseRecorder: httptest.NewRecorder(), limit: limit})
}

func (s shared) getWith(ip, rng string, w *brokenLink) *brokenLink {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, s.path, nil)
	req.RemoteAddr = net.JoinHostPort(ip, "1234")
	req.Header.Set("Authorization", "Sealbox "+encode(s.grant))
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	s.h.ServeHTTP(w, req)
	return w
}

// TestDownloadBudgetOfAGrant is the free file hosting: one grant used to serve
// the file without end.
func TestDownloadBudgetOfAGrant(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	s := shareFile(t, store.NewMemory(clk), ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{})
	served := 0
	var last *brokenLink
	for i := range 200 {
		// From a new address each time: the budget belongs to the grant.
		last = s.get(fmt.Sprintf("198.51.100.%d", i), "", 0)
		if last.Code == http.StatusOK {
			served += last.Body.Len()
		}
	}
	if want := 5 * len(s.data); served != want {
		t.Fatalf("one grant served %d bytes, want %d", served, want)
	}
	if last.Code != http.StatusTooManyRequests || last.Body.String() != uniform429 || last.Header().Get("Retry-After") == "" {
		t.Fatalf("over the budget: %d %q %v", last.Code, last.Body, last.Header())
	}
}

// TestBadConnectionStillFinishes: what never left the server is not charged.
func TestBadConnectionStillFinishes(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	const chunk = int(suite1.ChunkSize + 16)
	t.Run("starting over", func(t *testing.T) {
		s := shareFile(t, store.NewMemory(clk), ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{})
		for i := range 8 {
			if w := s.get("198.51.100.1", "", len(s.data)/2); w.Code != http.StatusOK {
				t.Fatalf("attempt %d: %d", i+1, w.Code)
			}
		}
		if w := s.get("198.51.100.1", "", 0); w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), s.data) {
			t.Fatalf("the attempt that holds: %d, %d bytes", w.Code, w.Body.Len())
		}
	})
	t.Run("resuming", func(t *testing.T) {
		s := shareFile(t, store.NewMemory(clk), ratelimit.NewMemLimiter(clk, 0), RateLimitConfig{})
		// Eight drops after one chunk each: more than five files if every
		// request were charged to its end.
		for i := range 4 {
			for c := range 2 {
				rng := fmt.Sprintf("bytes=%d-", 16+c*chunk)
				if w := s.get("198.51.100.1", rng, chunk); w.Code != http.StatusPartialContent {
					t.Fatalf("resume %d of round %d: %d %s", c, i, w.Code, w.Body)
				}
			}
		}
		rng := fmt.Sprintf("bytes=%d-", 16+2*chunk)
		w := s.get("198.51.100.1", rng, 0)
		if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), s.data[16+2*chunk:]) {
			t.Fatalf("last chunk: %d, %d bytes", w.Code, w.Body.Len())
		}
	})
}

func TestConcurrentDownloadsPerClient(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	st := store.NewMemory(clk)
	rl := ratelimit.NewMemLimiter(clk, 0)
	rlCfg := RateLimitConfig{RateLimitExempt: exemptPrefixes(t, "10.0.0.0/8")}
	release := make(chan struct{})
	var started, done sync.WaitGroup
	for range maxClientDownloads {
		s := shareFile(t, st, rl, rlCfg)
		started.Add(1)
		done.Go(func() {
			var once sync.Once
			s.getWith("198.51.100.1", "", &brokenLink{ResponseRecorder: httptest.NewRecorder(), onWrite: func() {
				once.Do(started.Done)
				<-release
			}})
		})
	}
	started.Wait()
	s := shareFile(t, st, rl, rlCfg)
	if w := s.get("198.51.100.1", "", 0); w.Code != http.StatusTooManyRequests || w.Body.String() != uniform429 {
		t.Errorf("one download too many: %d %q", w.Code, w.Body)
	}
	if w := s.get("198.51.100.2", "", 0); w.Code != http.StatusOK {
		t.Errorf("another client: %d %q", w.Code, w.Body)
	}
	if w := s.get("10.0.0.1", "", 0); w.Code != http.StatusOK {
		t.Errorf("exempt client: %d %q", w.Code, w.Body)
	}
	close(release)
	done.Wait()
	if w := s.get("198.51.100.1", "", 0); w.Code != http.StatusOK {
		t.Fatalf("after the others ended: %d %q", w.Code, w.Body)
	}
}

// TestDownloadLimiterFaultIs503: a limit that cannot be checked is a backend
// fault, never "allowed" and never "gone".
func TestDownloadLimiterFaultIs503(t *testing.T) {
	st := store.NewMemory(&fakeClock{now: time.Now()})
	s := shareFile(t, st, &faultLimiter{err: errors.New("down")}, RateLimitConfig{})
	if w := s.get("198.51.100.1", "", 0); w.Code != http.StatusServiceUnavailable || w.Body.String() != uniform503 {
		t.Fatalf("limiter down: %d %q", w.Code, w.Body)
	}
}
