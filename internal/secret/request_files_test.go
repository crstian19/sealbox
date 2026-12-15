package secret

// File responses of the request flow (§4.3): declare, upload, complete,
// read with grants and download. The crypto of the blobs is covered by
// internal/suite2; these tests check the API and the "first write wins"
// rules around it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/janitor"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// requestUploadResponse is the flat shape of POST /api/requests/{id}/response.
type requestUploadResponse struct {
	UploadToken string `json:"upload_token"`
	ExpiresAt   string `json:"expires_at"`
}

// requestResponseMeta is the flat shape of
// GET /api/requests/{id}/response/meta.
type requestResponseMeta struct {
	ExpiresAt string `json:"expires_at"`
	Files     []struct {
		PaddedSize int64 `json:"padded_size"`
	} `json:"files"`
}

// requestReadWithGrants is the flat shape of POST /api/requests/{id}/read
// for a response with files.
type requestReadWithGrants struct {
	Envelope   string `json:"envelope"`
	FileGrants []struct {
		Token  string `json:"token"`
		FileID string `json:"file_id"`
	} `json:"file_grants"`
}

// fileSizes returns the declared padded blob sizes of two test files.
func fileSizes(t *testing.T) (int64, int64) {
	t.Helper()
	b1, err := suite1.BlobSize(10)
	if err != nil {
		t.Fatalf("blob size: %v", err)
	}
	b2, err := suite1.BlobSize(200)
	if err != nil {
		t.Fatalf("blob size: %v", err)
	}
	return b1, b2
}

// declareResponse POSTs the file declaration with the respond token and
// returns the upload token.
func declareResponse(t *testing.T, h http.Handler, req openReq, files []map[string]any) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"files": files})
	rec := do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(raw),
		map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)})
	if rec.Code != http.StatusOK {
		t.Fatalf("declare response status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body requestUploadResponse
	decode(t, rec, &body)
	if body.UploadToken == "" {
		t.Fatal("declare response returned no upload token")
	}
	if _, err := time.Parse(time.RFC3339, body.ExpiresAt); err != nil {
		t.Fatalf("expires_at %q: %v", body.ExpiresAt, err)
	}
	return body.UploadToken
}

// uploadResponseBlob PUTs one exact-size blob with the upload token.
func uploadResponseBlob(t *testing.T, h http.Handler, req openReq, upload string, fileID []byte, size int64) *httptest.ResponseRecorder {
	t.Helper()
	body := make([]byte, size)
	for i := range body {
		body[i] = 0x5a
	}
	return do(h, http.MethodPut,
		"/api/requests/"+encode(req.id)+"/response/files/"+encode(fileID),
		bytes.NewReader(body),
		map[string]string{
			"Authorization": "Sealbox " + upload,
			"Content-Type":  "application/octet-stream",
		})
}

// TestRequestFileResponseHappyPath drives the whole file response through
// the API: declare, upload, complete, read the grants and download the blobs.
func TestRequestFileResponseHappyPath(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
	req := setupOpenRequest(t, h, 0)

	file1 := bytes.Repeat([]byte{0x71}, store.IDSize)
	file2 := bytes.Repeat([]byte{0x72}, store.IDSize)
	size1, size2 := fileSizes(t)
	upload := declareResponse(t, h, req, []map[string]any{
		{"file_id": encode(file1), "padded_size": size1},
		{"file_id": encode(file2), "padded_size": size2},
	})

	// No metadata and no completion before the response is complete.
	rec := do(h, http.MethodGet, "/api/requests/"+encode(req.id)+"/response/meta", nil,
		map[string]string{"Authorization": "Sealbox " + encode(req.readToken)})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("meta before complete = %d, want 404", rec.Code)
	}
	envelope := []byte{0x01, 0x02, 0xAA, 0xBB}
	rawEnv, _ := json.Marshal(map[string]any{"envelope": encode(envelope)})
	rec = do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response/complete", bytes.NewReader(rawEnv),
		map[string]string{"Authorization": "Sealbox " + upload})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("complete before uploads = %d, want 404", rec.Code)
	}

	for _, f := range []struct {
		id   []byte
		size int64
	}{{file1, size1}, {file2, size2}} {
		rec := uploadResponseBlob(t, h, req, upload, f.id, f.size)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("upload %x status = %d, want 204", f.id, rec.Code)
		}
	}

	rec = do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response/complete", bytes.NewReader(rawEnv),
		map[string]string{"Authorization": "Sealbox " + upload})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// The reader learns the padded sizes before spending the single view.
	rec = do(h, http.MethodGet, "/api/requests/"+encode(req.id)+"/response/meta", nil,
		map[string]string{"Authorization": "Sealbox " + encode(req.readToken)})
	if rec.Code != http.StatusOK {
		t.Fatalf("meta status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var meta requestResponseMeta
	decode(t, rec, &meta)
	if len(meta.Files) != 2 || meta.Files[0].PaddedSize != size1 || meta.Files[1].PaddedSize != size2 {
		t.Fatalf("meta files = %+v", meta.Files)
	}

	// The read returns the envelope and one grant per file.
	rec = do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/read", nil,
		map[string]string{"Authorization": "Sealbox " + encode(req.readToken)})
	if rec.Code != http.StatusOK {
		t.Fatalf("read status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var read requestReadWithGrants
	decode(t, rec, &read)
	if !bytes.Equal(decodeB64Text(t, read.Envelope), envelope) {
		t.Fatalf("envelope = %q, want %x", read.Envelope, envelope)
	}
	if len(read.FileGrants) != 2 {
		t.Fatalf("grants = %d, want 2", len(read.FileGrants))
	}

	// Download each blob with its grant and compare the bytes.
	for i, g := range read.FileGrants {
		rec = do(h, http.MethodGet,
			"/api/requests/"+encode(req.id)+"/response/files/"+g.FileID, nil,
			map[string]string{"Authorization": "Sealbox " + g.Token})
		if rec.Code != http.StatusOK {
			t.Fatalf("download %d status = %d, body = %s", i, rec.Code, rec.Body.String())
		}
		want := map[int]int64{0: size1, 1: size2}[i]
		if int64(rec.Body.Len()) != want {
			t.Fatalf("download %d = %d bytes, want %d", i, rec.Body.Len(), want)
		}
	}

	// One view: a second read and a second response are both gone.
	rec = do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/read", nil,
		map[string]string{"Authorization": "Sealbox " + encode(req.readToken)})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second read = %d, want 404", rec.Code)
	}
	raw, _ := json.Marshal(map[string]any{"files": []map[string]any{
		{"file_id": encode(file1), "padded_size": size1},
	}})
	rec = do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(raw),
		map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("response after read = %d, want 404", rec.Code)
	}
}

// decodeB64Text decodes a base64url body field, panicking on bad input is
// worse than a test failure, so it fails the test through t.
func decodeB64Text(t *testing.T, s string) []byte {
	t.Helper()
	b, err := b64u(s)
	if err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return b
}

// TestRequestFileResponseFirstWriteWins checks that a declaration locks the
// response: another declaration, a text response and a read all get 404.
func TestRequestFileResponseFirstWriteWins(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
	req := setupOpenRequest(t, h, 0)
	file1 := bytes.Repeat([]byte{0x71}, store.IDSize)
	size1, _ := fileSizes(t)
	files := []map[string]any{{"file_id": encode(file1), "padded_size": size1}}
	declareResponse(t, h, req, files)

	raw, _ := json.Marshal(map[string]any{"files": files})
	rec := do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(raw),
		map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second declaration = %d, want 404", rec.Code)
	}

	rawText, _ := json.Marshal(map[string]any{"envelope": encode([]byte{0x01, 0x02})})
	rec = do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(rawText),
		map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("text response after a file declaration = %d, want 404", rec.Code)
	}

	rec = do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/read", nil,
		map[string]string{"Authorization": "Sealbox " + encode(req.readToken)})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("read of an in-progress response = %d, want 404", rec.Code)
	}
}

// TestRequestFileResponseUniformNotFound checks that every new route answers
// the same 404 for unknown ids and wrong tokens.
func TestRequestFileResponseUniformNotFound(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
	req := setupOpenRequest(t, h, 0)
	file1 := bytes.Repeat([]byte{0x71}, store.IDSize)
	size1, _ := fileSizes(t)
	upload := declareResponse(t, h, req, []map[string]any{
		{"file_id": encode(file1), "padded_size": size1},
	})
	unknown := encode(bytes.Repeat([]byte{0xAA}, store.IDSize))
	wrong := encode(bytes.Repeat([]byte{0xEE}, store.TokenSize))
	pad := encode(file1)

	rawDecl, _ := json.Marshal(map[string]any{"files": []map[string]any{
		{"file_id": encode(file1), "padded_size": size1},
	}})
	rawEnv, _ := json.Marshal(map[string]any{"envelope": encode([]byte{0x01, 0x02})})

	cases := []struct {
		name   string
		method string
		path   string
		body   []byte
		auth   string
	}{
		{"declare unknown id", http.MethodPost, "/api/requests/" + unknown + "/response", rawDecl, "Sealbox " + encode(req.respondToken)},
		{"declare wrong token", http.MethodPost, "/api/requests/" + encode(req.id) + "/response", rawDecl, "Sealbox " + wrong},
		{"complete unknown id", http.MethodPut, "/api/requests/" + unknown + "/response/complete", rawEnv, "Sealbox " + upload},
		{"complete wrong token", http.MethodPut, "/api/requests/" + encode(req.id) + "/response/complete", rawEnv, "Sealbox " + wrong},
		{"complete with respond token", http.MethodPut, "/api/requests/" + encode(req.id) + "/response/complete", rawEnv, "Sealbox " + encode(req.respondToken)},
		{"meta unknown id", http.MethodGet, "/api/requests/" + unknown + "/response/meta", nil, "Sealbox " + encode(req.readToken)},
		{"meta wrong token", http.MethodGet, "/api/requests/" + encode(req.id) + "/response/meta", nil, "Sealbox " + wrong},
		{"upload unknown id", http.MethodPut, "/api/requests/" + unknown + "/response/files/" + pad, bytes.Repeat([]byte{1}, int(size1)), "Sealbox " + upload},
		{"upload wrong token", http.MethodPut, "/api/requests/" + encode(req.id) + "/response/files/" + pad, bytes.Repeat([]byte{1}, int(size1)), "Sealbox " + wrong},
		{"upload with respond token", http.MethodPut, "/api/requests/" + encode(req.id) + "/response/files/" + pad, bytes.Repeat([]byte{1}, int(size1)), "Sealbox " + encode(req.respondToken)},
		{"download unknown id", http.MethodGet, "/api/requests/" + unknown + "/response/files/" + pad, nil, "Sealbox " + wrong},
		{"download wrong grant", http.MethodGet, "/api/requests/" + encode(req.id) + "/response/files/" + pad, nil, "Sealbox " + wrong},
		{"missing header", http.MethodPost, "/api/requests/" + encode(req.id) + "/response", rawDecl, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body *bytes.Reader
			if tc.body != nil {
				body = bytes.NewReader(tc.body)
			} else {
				body = bytes.NewReader(nil)
			}
			headers := map[string]string{}
			if tc.auth != "" {
				headers["Authorization"] = tc.auth
			}
			if tc.method == http.MethodPut && bytes.Contains([]byte(tc.path), []byte("/response/files/")) {
				headers["Content-Type"] = "application/octet-stream"
			}
			rec := do(h, tc.method, tc.path, body, headers)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 (body %s)", rec.Code, rec.Body.String())
			}
			// Uniform body: the same fields every /api 404 carries, whichever
			// marshaller wrote them.
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("body %q: %v", rec.Body.String(), err)
			}
			if got["status"] != float64(404) || got["title"] != "Not Found" || got["detail"] != "Not Found" {
				t.Fatalf("body = %s, want the uniform 404", rec.Body.String())
			}
		})
	}
}

// TestRequestFileResponseValidation checks the 400s of the declaration and of
// the upload framing.
func TestRequestFileResponseValidation(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := testRequestServer(t, clk, defaultRequestTestConfig, nil, RateLimitConfig{})
	req := setupOpenRequest(t, h, 0)
	file1 := bytes.Repeat([]byte{0x71}, store.IDSize)
	size1, _ := fileSizes(t)

	cases := []struct {
		name string
		raw  string
	}{
		{"no files", `{"files":[]}`},
		{"short file id", `{"files":[{"file_id":"AAAA","padded_size":288}]}`},
		{"padded size too small", `{"files":[{"file_id":"` + encode(file1) + `","padded_size":1}]}`},
		{"padded size too large", `{"files":[{"file_id":"` + encode(file1) + `","padded_size":1099511648}]}`},
		{"duplicate file id", `{"files":[{"file_id":"` + encode(file1) + `","padded_size":288},{"file_id":"` + encode(file1) + `","padded_size":288}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/response",
				bytes.NewReader([]byte(tc.raw)),
				map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
		})
	}

	// A valid declaration, then the upload framing errors.
	upload := declareResponse(t, h, req, []map[string]any{
		{"file_id": encode(file1), "padded_size": size1},
	})
	rec := do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response/files/"+encode(file1),
		bytes.NewReader(make([]byte, size1)),
		map[string]string{"Authorization": "Sealbox " + upload, "Content-Type": "application/json"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong content type = %d, want 400", rec.Code)
	}
	rec = do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response/files/"+encode(file1),
		bytes.NewReader(make([]byte, size1+1)),
		map[string]string{"Authorization": "Sealbox " + upload, "Content-Type": "application/octet-stream"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("content-length mismatch = %d, want 400", rec.Code)
	}
}

// TestRequestResponseMaxFilesZero asserts that with files off a response
// declaring files gets the same 400 as too many files, while a text-only
// response still works.
func TestRequestResponseMaxFilesZero(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	cfg := defaultRequestTestConfig
	cfg.MaxFiles = 0
	h := testRequestServer(t, clk, cfg, nil, RateLimitConfig{})
	req := setupOpenRequest(t, h, 0)
	file1 := bytes.Repeat([]byte{0x71}, store.IDSize)
	size1, _ := fileSizes(t)
	raw, _ := json.Marshal(map[string]any{"files": []map[string]any{
		{"file_id": encode(file1), "padded_size": size1},
	}})
	rec := do(h, http.MethodPost, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(raw),
		map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("file declaration status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
	}
	var problem struct {
		Detail string `json:"detail"`
	}
	decode(t, rec, &problem)
	if problem.Detail != "too many files: max 0" {
		t.Errorf("detail = %q, want %q", problem.Detail, "too many files: max 0")
	}

	rawText, _ := json.Marshal(map[string]any{"envelope": encode([]byte{0x01, 0x02, 0xAA})})
	rec = do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response", bytes.NewReader(rawText),
		map[string]string{"Authorization": "Sealbox " + encode(req.respondToken)})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("text response status = %d, want 204 (body %s)", rec.Code, rec.Body.String())
	}
}

// recordAuditor keeps the audit events a handler emits.
type recordAuditor struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recordAuditor) Audit(_ context.Context, e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

// TestRequestFileResponseIsAudited asserts that completing a response with
// files records request.answered, like a text-only response does.
func TestRequestFileResponseIsAudited(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	aud := &recordAuditor{}
	cfg := defaultRequestTestConfig
	cfg.Auditor = aud
	h := testRequestServer(t, clk, cfg, nil, RateLimitConfig{})
	req := setupOpenRequest(t, h, 0)

	file := bytes.Repeat([]byte{0x73}, store.IDSize)
	size, _ := fileSizes(t)
	upload := declareResponse(t, h, req, []map[string]any{{"file_id": encode(file), "padded_size": size}})
	if rec := uploadResponseBlob(t, h, req, upload, file, size); rec.Code != http.StatusNoContent {
		t.Fatalf("upload status = %d", rec.Code)
	}
	rawEnv, _ := json.Marshal(map[string]any{"envelope": encode([]byte{0x01, 0x02, 0xAA})})
	rec := do(h, http.MethodPut, "/api/requests/"+encode(req.id)+"/response/complete", bytes.NewReader(rawEnv),
		map[string]string{"Authorization": "Sealbox " + upload})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("complete status = %d", rec.Code)
	}

	answered := 0
	for _, e := range aud.events {
		if e.Name == audit.EventRequestAnswered && e.Outcome == audit.OutcomeSuccess {
			answered++
		}
	}
	if answered != 1 {
		t.Fatalf("request.answered events = %d, want 1 (events: %+v)", answered, aud.events)
	}
}

// blobStored reports whether the blob of one response file exists.
func blobStored(t *testing.T, bs blob.Store, id, fileID []byte) bool {
	t.Helper()
	key, err := blob.NewKey(id, fileID)
	if err != nil {
		t.Fatalf("blob key: %v", err)
	}
	rc, _, err := bs.Get(t.Context(), key.String(), 0)
	if err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			return false
		}
		t.Fatalf("get blob: %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("close blob: %v", err)
	}
	return true
}

// TestRequestLapsedClaimBlobsAreCollected drives the abuse path the janitor
// closes (§4.3, §6.2): a holder of the public request link claims the
// response, uploads, lets the claim lapse and claims again. The sweep collects
// the abandoned blob once its grace window passed and keeps the live one, so a
// link holder cannot pile up blobs until the request TTL.
func TestRequestLapsedClaimBlobsAreCollected(t *testing.T) {
	ctx := t.Context()
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	cfg := defaultRequestTestConfig
	st, h, bs := testRequestServerStore(t, clk, cfg, nil, RateLimitConfig{})
	req := setupOpenRequest(t, h, 0)
	size, _ := fileSizes(t)

	// The first claim uploads one blob and never completes.
	oldFile := bytes.Repeat([]byte{0x61}, store.IDSize)
	oldUpload := declareResponse(t, h, req, []map[string]any{
		{"file_id": encode(oldFile), "padded_size": size},
	})
	if rec := uploadResponseBlob(t, h, req, oldUpload, oldFile, size); rec.Code != http.StatusNoContent {
		t.Fatalf("first upload status = %d, want 204", rec.Code)
	}

	// The reservation window ends without a completion: the request reopens.
	clk.Advance(store.PendingTTL)
	newFile := bytes.Repeat([]byte{0x62}, store.IDSize)
	newUpload := declareResponse(t, h, req, []map[string]any{
		{"file_id": encode(newFile), "padded_size": size},
	})
	if rec := uploadResponseBlob(t, h, req, newUpload, newFile, size); rec.Code != http.StatusNoContent {
		t.Fatalf("second upload status = %d, want 204", rec.Code)
	}

	j := janitor.New(bs, store.NewMemory(clk), st, time.Hour,
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Inside the grace window the abandoned blob is still protected: an
	// upload of the lapsed claim may still be streaming.
	j.Sweep(ctx)
	if !blobStored(t, bs, req.id, oldFile) {
		t.Fatal("blob of the lapsed claim was deleted inside the grace window")
	}
	if !blobStored(t, bs, req.id, newFile) {
		t.Fatal("blob of the live claim was deleted inside the grace window")
	}

	// Once it passed, the sweep collects the abandoned blob only.
	clk.Advance(store.LapseGrace)
	j.Sweep(ctx)
	if blobStored(t, bs, req.id, oldFile) {
		t.Fatal("blob of the lapsed claim survived the sweep")
	}
	if !blobStored(t, bs, req.id, newFile) {
		t.Fatal("blob of the live claim was deleted")
	}
}
