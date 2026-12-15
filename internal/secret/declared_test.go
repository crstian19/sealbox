package secret

// Bytes that a client declared and did not upload (§9): a cap per client, and a
// declaration that dies two minutes after its last upload.

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// declaredServer is bothFlowsServer with room for exactly two files of unit
// bytes per client.
func declaredServer(clk *fakeClock, rlCfg RateLimitConfig) http.Handler {
	cfg := fileConfig()
	cfg.MaxUploadBytes = int64(paddedUnit)
	reqCfg := defaultRequestTestConfig
	reqCfg.MaxUploadBytes = int64(paddedUnit)
	return bothFlowsServerWith(store.NewMemory(clk), store.NewRequestMemory(clk), cfg, reqCfg, ratelimit.NewMemLimiter(clk, 0), rlCfg)
}

func TestDeclaredBytesPerClient(t *testing.T) {
	clk := quotaClock()
	h := declaredServer(clk, RateLimitConfig{PendingPerIP: 3, RateLimitExempt: exemptPrefixes(t, "10.0.0.0/8")})
	const ip = "198.51.100.1"
	reserve := func(ip string, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := reserveWithFile(h, ip, paddedUnit)
		if rec.Code != want {
			t.Fatalf("reserve from %s: %d %s, want %d", ip, rec.Code, rec.Body, want)
		}
		return rec
	}
	reserve(ip, http.StatusOK)
	reserve(ip, http.StatusOK)
	over := reserve(ip, http.StatusTooManyRequests)
	if over.Body.String() != uniform429 || over.Header().Get("Retry-After") != "120" {
		t.Fatalf("refusal = %q %v", over.Body, over.Header())
	}
	// The refusal took its record and its pending slot back: text still goes.
	if rec := doFrom(h, ip, http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("text secret after the refusal: %d %s", rec.Code, rec.Body)
	}
	reserve("198.51.100.2", http.StatusOK)
	for range 4 {
		reserve("10.0.0.1", http.StatusOK)
	}
	clk.Advance(store.UploadIdleTTL)
	if rec := doFrom(h, ip, http.MethodPost, "/api/secrets", `{}`, nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("setup: the pending slots should still be taken, got %d", rec.Code)
	}
	clk.Advance(store.PendingTTL)
	reserve(ip, http.StatusOK)
	reserve(ip, http.StatusOK)
}

// TestDeclaredBytesOfResponses: a response counts the same bytes.
func TestDeclaredBytesOfResponses(t *testing.T) {
	clk := quotaClock()
	h := declaredServer(clk, RateLimitConfig{})
	body := func() string {
		return fmt.Sprintf(`{"files":[{"file_id":%q,"padded_size":%d}]}`, encode(randomID()), paddedUnit)
	}
	claim := func(req openReq) *httptest.ResponseRecorder {
		return do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/response", strings.NewReader(body()),
			map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)})
	}
	for range 2 {
		if rec := claim(setupOpenRequest(t, h, 0)); rec.Code != http.StatusOK {
			t.Fatalf("claim: %d %s", rec.Code, rec.Body)
		}
	}
	third := setupOpenRequest(t, h, 0)
	assert429(t, claim(third))
	// Once the first two lapse, the sender who was refused gets in.
	clk.Advance(store.UploadIdleTTL)
	if rec := claim(third); rec.Code != http.StatusOK {
		t.Fatalf("claim after the idle window: %d %s", rec.Code, rec.Body)
	}
}

// TestCompletionFreesDeclaredBytes: files that arrived are not pending any
// more, so a person can share one after another.
func TestCompletionFreesDeclaredBytes(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	cfg := fileConfig()
	cfg.MaxUploadBytes = 288
	rl := ratelimit.NewMemLimiter(clk, 0)
	h := fileServerWithLimiter(t, store.NewMemory(clk), fsblob.New(t.TempDir()), cfg, rl)
	for i := range 5 {
		s := reserveFile(t, h)
		if rec := putBlob(t, s, generateBlob(t, s.secretID, s.fileID), s.creatorToken); rec.Code != http.StatusNoContent {
			t.Fatalf("upload %d: %d %s", i, rec.Code, rec.Body)
		}
		completeSecret(t, s)
	}
}

// TestSlowUploadKeepsItsDeclaration runs an upload far longer than the idle
// window: the declaration lives as long as it does, and the file is committed.
func TestSlowUploadKeepsItsDeclaration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := store.NewMemory(wallClock{})
		gated := newGatedBlob(t)
		h := uploadServer(st, gated, ratelimit.NewMemLimiter(wallClock{}, 0), RateLimitConfig{PendingPerIP: 5})
		d := declare(t, st, 1<<10)
		time.Sleep(store.UploadIdleTTL - time.Second)
		done := make(chan int, 1)
		go func() { done <- d.put(t.Context(), h, "198.51.100.1", d.bytes()).Code }()
		<-gated.entered
		time.Sleep(9 * time.Minute)
		close(gated.release)
		if code := <-done; code != http.StatusNoContent {
			t.Fatalf("upload of nine minutes: %d, want 204", code)
		}
	})
}

// TestUploadEndsWithItsRecord burns the secret during an upload: the server
// stops reading within one renewal instead of taking the whole body.
func TestUploadEndsWithItsRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := store.NewMemory(wallClock{})
		h := uploadServer(st, fsblob.New(t.TempDir()), ratelimit.NewMemLimiter(wallClock{}, 0), RateLimitConfig{})
		fid := randomID()
		const size = 64 << 20
		res, err := st.Reserve(t.Context(), store.Reservation{
			Views: 1, Expiry: time.Hour, Files: []store.DeclaredFile{{FileID: fid, PaddedSize: size}},
		})
		if err != nil {
			t.Fatal(err)
		}
		d := declared{path: "/secrets/" + encode(res.ID) + "/files/" + encode(fid), creator: res.CreatorToken, size: size}
		sent := 0
		chunk := bytes.Repeat([]byte{1}, 64<<10)
		start := time.Now()
		rec := d.put(t.Context(), h, "198.51.100.1", readerFunc(func(p []byte) (int, error) {
			if sent == 0 {
				if err := st.Burn(t.Context(), res.ID, res.ManageToken); err != nil {
					t.Errorf("burn: %v", err)
				}
			}
			if sent >= size {
				return 0, io.EOF
			}
			time.Sleep(time.Second)
			n := copy(p, chunk)
			sent += n
			return n, nil
		}))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("upload of a burned secret: %d %s, want 404", rec.Code, rec.Body)
		}
		if took := time.Since(start); took > holdRenew+5*time.Second {
			t.Fatalf("the server read the body for %s after the burn", took)
		}
	})
}
