package secret

// Duplicate uploads of one file (§3.1 steps 4-5, §4.3). A file PUT is a blob
// write followed by a mark on the record, and the mark deletes the blob when it
// fails. A retry of the same file must therefore never delete the blob the
// other writer committed, not even when the first write made the record ready
// (or answered, in the request flow) before the second one got to mark it.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/store"
)

// gatedBlob blocks the first Put until the test releases it, so two uploads of
// the same file can be ordered: the first is inside the blob store while the
// second runs to completion.
type gatedBlob struct {
	blob.Store
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newGatedBlob(t *testing.T) *gatedBlob {
	t.Helper()
	return &gatedBlob{
		Store:   fsblob.New(t.TempDir()),
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
}

// Put signals the test when the first upload reaches the store and waits for
// its release before writing, so the second upload can commit the same key.
func (g *gatedBlob) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	first := false
	g.once.Do(func() { first = true })
	if first {
		close(g.entered)
		select {
		case <-g.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return g.Store.Put(ctx, key, r, size)
}

// waitEntered waits until the first upload is inside Put.
func (g *gatedBlob) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-g.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the first upload never reached the blob store")
	}
}

// TestDuplicateUploadOfTheLastFileKeepsTheBlob reproduces the race that lost a
// committed blob: two uploads of the last declared file are in flight, the
// second one commits it and the creator completes, and the first one then marks
// the file on a ready record. It must answer 204 and leave the blob in place,
// so the recipient can still download it.
func TestDuplicateUploadOfTheLastFileKeepsTheBlob(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	gated := newGatedBlob(t)
	s := reserveFile(t, fileTestServer(t, store.NewMemory(clk), gated, fileConfig()))
	blobBytes := generateBlob(t, s.secretID, s.fileID)

	// A: the first upload. It passes the pending check and blocks in Put.
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- putBlob(t, s, blobBytes, s.creatorToken) }()
	gated.waitEntered(t)

	// B: the retry of the same file. It writes the blob and marks the file, and
	// the creator completes the secret, so the record turns ready.
	if rec := putBlob(t, s, blobBytes, s.creatorToken); rec.Code != http.StatusNoContent {
		t.Fatalf("retry upload: status %d, body %s", rec.Code, rec.Body.String())
	}
	completeSecret(t, s)

	// A resumes: its bytes overwrote the same key and its mark finds the file
	// already committed. It answers 204 and must not delete the blob.
	close(gated.release)
	rec := <-first
	if rec.Code != http.StatusNoContent {
		t.Fatalf("first upload after the record turned ready: status %d, want 204", rec.Code)
	}

	// The committed blob is still there: the reader gets a grant and the bytes.
	grant := getGrant(t, s)
	rec = do(s.r, http.MethodGet, s.uploadPath, nil, map[string]string{
		"Authorization": "Sealbox " + encode(grant),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("download after the duplicate upload: status %d, body %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), blobBytes) {
		t.Fatalf("downloaded %d bytes, want %d", rec.Body.Len(), len(blobBytes))
	}
}

// TestDuplicateResponseUploadOfTheLastFileKeepsTheBlob is the same race in the
// request flow: the second upload is followed by a complete that answers the
// response, and the first upload then marks the file on an answered record.
func TestDuplicateResponseUploadOfTheLastFileKeepsTheBlob(t *testing.T) {
	clk := &fakeClock{now: time.Now()}
	gated := newGatedBlob(t)
	_, h, _ := testRequestServerStoreWithBlob(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{}, gated)
	req := setupOpenRequest(t, h, 0)
	size, _ := fileSizes(t)
	fileID := bytes.Repeat([]byte{0x71}, store.IDSize)
	upload := declareResponse(t, h, req, []map[string]any{
		{"file_id": encode(fileID), "padded_size": size},
	})

	// A: the first upload. It passes the responding check and blocks in Put.
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- uploadResponseBlob(t, h, req, upload, fileID, size) }()
	gated.waitEntered(t)

	// B: the retry commits the file, and the sender completes the response.
	if rec := uploadResponseBlob(t, h, req, upload, fileID, size); rec.Code != http.StatusNoContent {
		t.Fatalf("retry upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rawEnv, _ := json.Marshal(map[string]any{"envelope": encode([]byte{0x01, 0x02})})
	if rec := do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response/complete", bytes.NewReader(rawEnv),
		map[string]string{"Authorization": "Sealbox " + upload}); rec.Code != http.StatusNoContent {
		t.Fatalf("complete status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// A resumes: the response is answered, but its file is committed, so the
	// mark answers 204 and the blob stays.
	close(gated.release)
	rec := <-first
	if rec.Code != http.StatusNoContent {
		t.Fatalf("first upload after the response was answered: status %d, want 204", rec.Code)
	}

	// The reader gets the grant and the committed bytes.
	rec = do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/read", nil,
		map[string]string{"Authorization": "Sealbox " + encode(req.readToken)})
	if rec.Code != http.StatusOK {
		t.Fatalf("read status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var read requestReadWithGrants
	decode(t, rec, &read)
	if len(read.FileGrants) != 1 {
		t.Fatalf("grants = %d, want 1", len(read.FileGrants))
	}
	rec = do(h, http.MethodGet,
		"/api/requests/"+encode(req.id)+"/response/files/"+read.FileGrants[0].FileID, nil,
		map[string]string{"Authorization": "Sealbox " + read.FileGrants[0].Token})
	if rec.Code != http.StatusOK {
		t.Fatalf("download after the duplicate upload: status %d, body %s", rec.Code, rec.Body.String())
	}
	if int64(rec.Body.Len()) != size {
		t.Fatalf("downloaded %d bytes, want %d", rec.Body.Len(), size)
	}
}
