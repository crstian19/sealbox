package secret

// The respond page resends a file it has no confirmation for, under the same
// claim and encrypted again with a fresh nonce (§4.3). These are the two ways
// that meets the first upload: after it, when only its reply was lost, and
// during it, when the client gave up on a connection the server still reads.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// responseClaim is one claimed response with one declared file.
type responseClaim struct {
	t      *testing.T
	h      http.Handler
	req    openReq
	upload string
	fileID []byte
}

func (c responseClaim) put(body []byte) *httptest.ResponseRecorder {
	return do(c.h, http.MethodPut, c.path(encode(c.fileID)), bytes.NewReader(body), map[string]string{
		"Authorization": "Sealbox " + c.upload, "Content-Type": "application/octet-stream",
	})
}

func (c responseClaim) path(file string) string {
	return "/api/requests/" + encode(c.req.id) + "/response/files/" + file
}

// finish completes the response and returns the bytes the requester downloads.
func (c responseClaim) finish() []byte {
	c.t.Helper()
	env, _ := json.Marshal(map[string]any{"envelope": encode([]byte{0x01, 0x02})})
	if rec := do(c.h, http.MethodPut, "/api/requests/"+encode(c.req.id)+"/response/complete", bytes.NewReader(env),
		map[string]string{"Authorization": "Sealbox " + c.upload}); rec.Code != http.StatusNoContent {
		c.t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}
	rec := do(c.h, http.MethodPost, "/api/requests/"+encode(c.req.id)+"/read", nil,
		map[string]string{"Authorization": "Sealbox " + encode(c.req.readToken)})
	var read requestReadWithGrants
	decode(c.t, rec, &read)
	rec = do(c.h, http.MethodGet, c.path(read.FileGrants[0].FileID), nil,
		map[string]string{"Authorization": "Sealbox " + read.FileGrants[0].Token})
	if rec.Code != http.StatusOK {
		c.t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	return rec.Body.Bytes()
}

// TestResponseRetryAfterALostReply: the retry answers 204 and the blob stays
// the first one, whole. It decrypts, because each blob carries its own nonce
// and both derive from the root of the claim.
func TestResponseRetryAfterALostReply(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	_, h, _ := testRequestServerStoreWithBlob(t, clk, defaultRequestTestConfig, ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{PendingPerIP: 5}, fsblob.New(t.TempDir()))
	size, _ := fileSizes(t)
	c := responseClaim{t: t, h: h, req: setupOpenRequest(t, h, 0), fileID: randomID()}
	c.upload = declareResponse(t, h, c.req, []map[string]any{{"file_id": encode(c.fileID), "padded_size": size}})

	first, again := bytes.Repeat([]byte{0xA1}, int(size)), bytes.Repeat([]byte{0xB2}, int(size))
	for i, body := range [][]byte{first, again} {
		if rec := c.put(body); rec.Code != http.StatusNoContent {
			t.Fatalf("upload %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	if got := c.finish(); !bytes.Equal(got, first) {
		t.Fatalf("downloaded %x..., want the committed blob", got[:4])
	}
}

// TestResponseRetryDuringTheFirstUpload: the retry is told to wait, never that
// the claim is gone, and goes through once the first upload ended.
func TestResponseRetryDuringTheFirstUpload(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	gated := newGatedBlob(t)
	_, h, _ := testRequestServerStoreWithBlob(t, clk, defaultRequestTestConfig, ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{PendingPerIP: 5}, gated)
	size, _ := fileSizes(t)
	c := responseClaim{t: t, h: h, req: setupOpenRequest(t, h, 0), fileID: randomID()}
	c.upload = declareResponse(t, h, c.req, []map[string]any{{"file_id": encode(c.fileID), "padded_size": size}})

	first := bytes.Repeat([]byte{0xA1}, int(size))
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- c.put(first) }()
	gated.waitEntered(t)

	again := bytes.Repeat([]byte{0xB2}, int(size))
	rec := c.put(again)
	wait, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if rec.Code != http.StatusTooManyRequests || err != nil || wait > int(holdTTL/time.Second) {
		t.Fatalf("retry during the first upload: %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	close(gated.release)
	if rec := <-done; rec.Code != http.StatusNoContent {
		t.Fatalf("first upload: %d %s", rec.Code, rec.Body)
	}
	if rec := c.put(again); rec.Code != http.StatusNoContent {
		t.Fatalf("retry after the first upload: %d %s", rec.Code, rec.Body)
	}
	if got := c.finish(); !bytes.Equal(got, first) {
		t.Fatalf("downloaded %x..., want the committed blob", got[:4])
	}
}

// TestResponseResumesUnderItsClaim: a sender whose second file failed has two
// minutes to try again without sending the first one again.
func TestResponseResumesUnderItsClaim(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	_, h, _ := testRequestServerStoreWithBlob(t, clk, defaultRequestTestConfig, ratelimit.NewMemLimiter(clk, 0),
		RateLimitConfig{PendingPerIP: 5}, fsblob.New(t.TempDir()))
	size, _ := fileSizes(t)
	c := responseClaim{t: t, h: h, req: setupOpenRequest(t, h, 0), fileID: randomID()}
	second := randomID()
	c.upload = declareResponse(t, h, c.req, []map[string]any{
		{"file_id": encode(c.fileID), "padded_size": size}, {"file_id": encode(second), "padded_size": size},
	})
	clk.Advance(store.UploadIdleTTL - time.Second)
	first := bytes.Repeat([]byte{0xA1}, int(size))
	if rec := c.put(first); rec.Code != http.StatusNoContent {
		t.Fatalf("first file: %d %s", rec.Code, rec.Body)
	}
	clk.Advance(store.UploadIdleTTL - time.Second)
	other := c
	other.fileID = second
	if rec := other.put(first); rec.Code != http.StatusNoContent {
		t.Fatalf("second file, two minutes later: %d %s", rec.Code, rec.Body)
	}
	if got := c.finish(); !bytes.Equal(got, first) {
		t.Fatal("the first file changed")
	}
}
