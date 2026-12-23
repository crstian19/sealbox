package secret

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/errtype"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// Upload limits that no operator has a reason to change (§9).
const (
	// maxProcessUploads caps the uploads one process streams at a time. With an
	// S3 store each one buffers a 5 MiB part, so 48 of them take at most
	// 240 MiB of the 512 MiB the chart gives the server.
	maxProcessUploads = 48
	// processBusyRetry is the Retry-After of a process at a cap of its own.
	processBusyRetry = 5 * time.Second
	// uploadStep bytes must arrive in every defaultStallTimeout of waiting for
	// the client: 1.1 KiB/s, slower than any link that could finish a file in
	// the transfer timeout, and enough to cut a body that stalls or drips one
	// byte at a time. A body shorter than one step has the same time in total.
	uploadStep = 32 << 10
	// defaultStallTimeout rides out a change of network or a lossy minute with
	// some traffic in it.
	defaultStallTimeout = 30 * time.Second
)

// uploadSlots is the process-wide cap, shared by the secret and the request
// routes.
var uploadSlots = semaphore.NewWeighted(maxProcessUploads)

// blobUploader is the store side of one blob upload: the secret flow
// authorises a blob with the creator token, the request flow with its upload
// token, and the two differ in nothing else.
type blobUploader interface {
	// pending returns what was declared for one file, checking the token and
	// that the record still waits for it or already committed it (§3.1, §4.3).
	pending(ctx context.Context, id store.ID, token, fileID []byte) (store.PendingUpload, error)
	// extend is pending for an upload that runs: it keeps the declaration
	// alive for one more idle window (store.UploadIdleTTL).
	extend(ctx context.Context, id store.ID, token, fileID []byte) (store.PendingUpload, error)
	// markUploaded commits the file once its blob is stored.
	markUploaded(ctx context.Context, id store.ID, token, fileID []byte) error
}

// secretBlobs adapts the secret store: creator token, pending record.
type secretBlobs struct{ st store.Store }

func (b secretBlobs) pending(ctx context.Context, id store.ID, token, fileID []byte) (store.PendingUpload, error) {
	return b.st.PendingUpload(ctx, id, token, fileID)
}

func (b secretBlobs) extend(ctx context.Context, id store.ID, token, fileID []byte) (store.PendingUpload, error) {
	return b.st.ExtendUpload(ctx, id, token, fileID)
}

func (b secretBlobs) markUploaded(ctx context.Context, id store.ID, token, fileID []byte) error {
	return b.st.MarkFileUploaded(ctx, id, token, fileID)
}

// requestBlobs adapts the request store: response upload token.
type requestBlobs struct{ st store.RequestStore }

func (b requestBlobs) pending(ctx context.Context, id store.ID, token, fileID []byte) (store.PendingUpload, error) {
	return b.st.PendingResponseUpload(ctx, id, token, fileID)
}

func (b requestBlobs) extend(ctx context.Context, id store.ID, token, fileID []byte) (store.PendingUpload, error) {
	return b.st.ExtendResponseUpload(ctx, id, token, fileID)
}

func (b requestBlobs) markUploaded(ctx context.Context, id store.ID, token, fileID []byte) error {
	return b.st.MarkResponseFileUploaded(ctx, id, token, fileID)
}

// uploads serves the PUT of a blob body for one of the two file flows. label
// names the surface in the log lines.
type uploads struct {
	label string
	bs    blob.Store
	files blobUploader
	rl    ratelimit.Limiter
	rlCfg RateLimitConfig
	// maxRecordBytes is the most one creation of this flow may declare.
	maxRecordBytes  int64
	transferTimeout time.Duration
	stallTimeout    time.Duration
}

// serve runs the same steps in the same order for both flows (§3.1 steps 3-4,
// §4.3):
//
//  1. the two path ids and the token,
//  2. the declaration, which also checks the token and the record; a committed
//     file answers 204 here, without reading the body,
//  3. Content-Type: application/octet-stream and Content-Length == declared,
//  4. the limits: one upload per file, a few per client, a cap per process,
//  5. blob.Put (stream the body) under the §9 deadlines,
//  6. files.markUploaded.
func (u uploads) serve(w http.ResponseWriter, req *http.Request) {
	if u.bs == nil {
		// Files are off and no blob backend was configured: the route stays
		// mounted so every failure keeps the uniform 404.
		WriteNotFound(w)
		return
	}
	sid, err := parseID(req.PathValue("id"))
	if err != nil {
		WriteNotFound(w)
		return
	}
	fid, err := parseID(req.PathValue("file_id"))
	if err != nil {
		WriteNotFound(w)
		return
	}
	tok, err := tokenFromRequest(req)
	if err != nil {
		WriteNotFound(w)
		return
	}

	declared, err := withStoreTimeout(req.Context(), func(ctx context.Context) (store.PendingUpload, error) {
		return u.files.pending(ctx, sid, tok, fid)
	})
	if err != nil {
		writeFileStoreError(w, u.label+": upload check failed", err)
		return
	}
	if declared.Committed {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if req.Header.Get("Content-Type") != "application/octet-stream" {
		writeUniform400(w, "unsupported media type")
		return
	}
	// A negative or missing Content-Length is rejected too: chunked uploads of
	// an exact-size blob are not supported (§9).
	size := int64(declared.PaddedSize) //nolint:gosec // bounded by MaxUploadBytes (int64-safe)
	if req.ContentLength != size {
		writeUniform400(w, "content-length mismatch")
		return
	}
	key, err := blob.NewKey(sid, fid)
	if err != nil {
		WriteNotFound(w)
		return
	}

	// Nothing is keyed by a path id before the store accepted the token, so a
	// stranger cannot create limiter keys or block somebody's file.
	if !uploadSlots.TryAcquire(1) {
		writeBusy(w)
		return
	}
	defer uploadSlots.Release(1)
	held := u.holds(req.Context(), sid, fid)
	defer held.drop(req.Context())
	if err := held.take(req.Context()); err != nil {
		writeHoldError(w, u.label+": upload limit failed", err)
		return
	}
	keep := func(ctx context.Context) error {
		return holdDeclared(ctx, u.rl, u.rlCfg, u.maxRecordBytes, sid, declared.Declared)
	}
	if err := keep(req.Context()); err != nil {
		writeHoldError(w, u.label+": declared bytes limit failed", err)
		return
	}
	extend := func(ctx context.Context) (store.PendingUpload, error) {
		return withStoreTimeout(ctx, func(ctx context.Context) (store.PendingUpload, error) {
			return u.files.extend(ctx, sid, tok, fid)
		})
	}
	// The upload that held the claim until now may have committed the file.
	latest, err := extend(req.Context())
	if err != nil {
		writeFileStoreError(w, u.label+": upload check failed", err)
		return
	}
	if latest.Committed {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	ctx, cancel := context.WithCancelCause(req.Context())
	defer cancel(nil)
	stop := everyRenewal(ctx, func(ctx context.Context) {
		// A fault proves nothing and the next renewal tries again. A refused
		// hold means another upload took this place, and a record that is not
		// found any more has no use for the rest of the body: both end it.
		var over overLimit
		if err := held.take(ctx); errors.As(err, &over) {
			cancel(over)
		}
		_ = keep(ctx)
		if _, err := extend(ctx); errors.Is(err, store.ErrNotFound) {
			cancel(store.ErrNotFound)
		}
	})
	body := u.body(ctx, w, req)
	err = u.bs.Put(ctx, key.String(), body, size)
	stop()
	if err != nil {
		u.writePutError(ctx, w, body, err)
		return
	}

	// The store returns ErrNotFound for every refusal that depends on the
	// record or its state, so nothing points at the blob: delete it and answer
	// the uniform 404. A backend fault leaves the outcome unknown, because a
	// lost reply can still have committed the mark, so the blob stays: deleting
	// it could lose a committed file, and the janitor collects it when the
	// record dies.
	markCtx, cancelMark := context.WithTimeout(req.Context(), fileStoreTimeout)
	defer cancelMark()
	if err := u.files.markUploaded(markCtx, sid, tok, fid); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			_ = u.bs.Delete(req.Context(), key.String())
		}
		writeFileStoreError(w, u.label+": mark uploaded failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// withStoreTimeout runs one store call of an upload with its deadline.
func withStoreTimeout(ctx context.Context, call func(ctx context.Context) (store.PendingUpload, error)) (store.PendingUpload, error) {
	ctx, cancel := context.WithTimeout(ctx, fileStoreTimeout)
	defer cancel()
	return call(ctx)
}

// holds lists what an upload holds while it runs: the claim of its file, across
// every replica, and one of the client's concurrent uploads. A client sends the
// files of one creation one at a time, so it never needs more uploads than the
// creations it may have open (PendingPerIP). Exempt networks skip the second.
func (u uploads) holds(ctx context.Context, sid, fid store.ID) *holds {
	h := &holds{rl: u.rl}
	holder := holderID()
	if u.rlCfg.PendingPerIP > 0 && !limitsExempt(ctx, u.rlCfg.RateLimitExempt) {
		ip := ratelimit.IPKey(ipFromCtx(ctx))
		h.add(ratelimit.ScopeKey(ratelimit.ScopeUploading, ip), holder, 1, int64(u.rlCfg.PendingPerIP))
	}
	h.add(ratelimit.ScopeKey(ratelimit.ScopeUploading, ratelimit.IDKey(sid), ratelimit.IDKey(fid)), holder, 1, 1)
	return h
}

// body wraps the request body with the transfer deadlines of §9.
func (u uploads) body(ctx context.Context, w http.ResponseWriter, req *http.Request) *uploadBody {
	rc := http.NewResponseController(w)
	end := time.Now().Add(u.transferTimeout)
	_ = rc.SetWriteDeadline(end)
	return &uploadBody{ctx: ctx, r: req.Body, setDeadline: rc.SetReadDeadline, end: end, stall: u.stallTimeout}
}

// writePutError answers an upload whose blob was not stored.
func (u uploads) writePutError(ctx context.Context, w http.ResponseWriter, body *uploadBody, err error) {
	var over overLimit
	switch {
	case errors.As(context.Cause(ctx), &over):
		writeUniform429(w, over.retryAfter)
	case errors.Is(context.Cause(ctx), store.ErrNotFound):
		WriteNotFound(w)
	case errors.Is(err, blob.ErrSizeMismatch):
		// The earlier good blob, if any, is untouched: Put only writes a whole
		// one.
		writeUniform400(w, "size does not match the declared size")
	case errors.Is(err, blob.ErrNotFound) || errors.Is(err, blob.ErrInvalid):
		writeUniform400(w, "invalid blob input")
	case body.err != nil:
		// The client stalled or left: not a fault of the store.
		writeProblem(w, http.StatusRequestTimeout, http.StatusText(http.StatusRequestTimeout))
	default:
		slog.Error(u.label+": blob put failed", "error_type", errtype.Of(err))
		writeUniform503(w)
	}
}

// writeBusy answers the uniform 503 of a process at a cap of its own.
func writeBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", retrySeconds(processBusyRetry))
	writeUniform503(w)
}

// uploadBody reads an upload and cuts it when the client stops feeding it:
// every uploadStep bytes may take at most stall of waiting, and the whole
// transfer ends at end. Only the time spent waiting for the client counts, so a
// slow blob store never cuts an honest upload.
type uploadBody struct {
	//nolint:containedctx // the reader is the only place that can end a Put on time
	ctx         context.Context
	r           io.Reader
	setDeadline func(time.Time) error
	end         time.Time
	stall       time.Duration

	waited time.Duration
	got    int64
	// err is what stopped the body before its end, nil after a whole one.
	err error
}

func (b *uploadBody) Read(p []byte) (int, error) {
	if b.ctx.Err() != nil {
		b.err = context.Cause(b.ctx)
		return 0, b.err
	}
	start := time.Now()
	deadline := start.Add(b.stall - b.waited)
	if b.end.Before(deadline) {
		deadline = b.end
	}
	_ = b.setDeadline(deadline)
	n, err := b.r.Read(p)
	b.waited += time.Since(start)
	b.got += int64(n)
	if b.got >= uploadStep {
		b.got, b.waited = 0, 0
	}
	if errors.Is(err, io.EOF) {
		// The server keeps reading the connection to notice a client that
		// leaves; the stall deadline must not end that.
		_ = b.setDeadline(b.end)
	} else if err != nil {
		b.err = err
	}
	return n, err
}
