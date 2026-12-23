package secret

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/errtype"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// Download limits that no operator has a reason to change (§9).
const (
	// downloadsPerGrant is the byte budget of one grant, in file sizes. Only
	// the bytes sent count, so a resumed download costs one file in total and
	// a client that starts over can lose half of the file eight times and still
	// finish. A grant lives ten minutes, so a slow client runs out of time long
	// before it runs out of budget.
	downloadsPerGrant = 5
	// maxClientDownloads is how many downloads one client runs at a time: two
	// people behind one address, each saving the ten files of a secret at once.
	maxClientDownloads = 20
)

// downloads serves the GET of a blob for one of the two file flows. label names
// the surface in the log lines.
type downloads struct {
	label string
	bs    blob.Store
	// checkGrant is nil for a live download grant of exactly this file.
	checkGrant      func(ctx context.Context, id store.ID, fileID, grant []byte) error
	rl              ratelimit.Limiter
	rlCfg           RateLimitConfig
	transferTimeout time.Duration
}

// serve streams one blob, whole or from the chunk a Range names (§3.6). The
// security headers are the ones the /api middleware stack set.
func (d downloads) serve(w http.ResponseWriter, req *http.Request) {
	if d.bs == nil {
		// Files are off and no blob backend was configured: the route stays
		// mounted so every failure keeps the uniform 404.
		WriteNotFound(w)
		return
	}
	ctx := req.Context()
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
	grant, err := tokenFromRequest(req)
	if err != nil {
		WriteNotFound(w)
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, fileStoreTimeout)
	err = d.checkGrant(checkCtx, sid, fid, grant)
	cancel()
	if err != nil {
		writeFileStoreError(w, d.label+": download check failed", err)
		return
	}
	key, err := blob.NewKey(sid, fid)
	if err != nil {
		WriteNotFound(w)
		return
	}

	if !limitsExempt(ctx, d.rlCfg.RateLimitExempt) {
		held := &holds{rl: d.rl}
		held.add(ratelimit.ScopeKey(ratelimit.ScopeDownload, ratelimit.IPKey(ipFromCtx(ctx))), holderID(), 1, maxClientDownloads)
		defer held.drop(ctx)
		if err := held.take(ctx); err != nil {
			writeHoldError(w, d.label+": download limit failed", err)
			return
		}
		// A renewal that fails never cuts a download that is running: the view
		// may be spent already.
		defer everyRenewal(ctx, func(ctx context.Context) { _ = held.take(ctx) })()
	}

	start, ok := rangeStart(req.Header.Get("Range"))
	if !ok {
		writeRange416(w, 0)
		return
	}
	// One open serves the whole request: the reader reports the complete size,
	// which the boundary check and the 416 body need, and reads from the
	// requested offset.
	r, size, err := d.bs.Get(ctx, key.String(), max(start, 0))
	if err != nil {
		switch {
		case errors.Is(err, blob.ErrNotFound):
			WriteNotFound(w)
		case errors.Is(err, blob.ErrInvalid):
			// The offset is past the end. The 416 still carries the real size,
			// so read it from a range at the start.
			writeRange416(w, blobSize(ctx, d.bs, key))
		default:
			slog.Error(d.label+": blob get failed", "error_type", errtype.Of(err))
			writeUniform503(w)
		}
		return
	}
	defer func() { _ = r.Close() }()

	status := http.StatusOK
	length := size
	if start >= 0 {
		// Chunk boundary (§3.6): start must be 16 + k*(ChunkSize+16), and
		// before the end.
		if start == size || start < 16 || (start-16)%(suite1.ChunkSize+16) != 0 {
			writeRange416(w, size)
			return
		}
		status = http.StatusPartialContent
		length = size - start
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, size-1, size))
	}

	// The whole answer is drawn before the first byte, so two downloads cannot
	// share the same budget and none starts that could not finish; what was not
	// sent goes back at the end.
	if err := d.draw(ctx, grant, length, size); err != nil {
		w.Header().Del("Content-Range")
		writeHoldError(w, d.label+": download budget failed", err)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d.transferTimeout))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Accept-Ranges", "bytes")
	w.WriteHeader(status)
	sent, _ := io.Copy(w, r)
	if sent < length {
		_ = d.draw(context.WithoutCancel(ctx), grant, sent-length, size)
	}
}

// draw takes amount bytes from the budget of a grant, or gives them back when
// amount is negative. Exempt networks have the budget too: it belongs to the
// grant, not to an address.
func (d downloads) draw(ctx context.Context, grant []byte, amount, size int64) error {
	if d.rl == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, fileStoreTimeout)
	defer cancel()
	key := ratelimit.ScopeKey(ratelimit.ScopeDownload, ratelimit.TokenKey(grant))
	ok, retry, err := d.rl.Draw(ctx, key, amount, downloadsPerGrant*size, store.GrantTTL)
	if err != nil {
		return fmt.Errorf("draw: %w", err)
	}
	if !ok {
		return overLimit{retryAfter: retry}
	}
	return nil
}

// rangeStart parses a Range header: -1 without one, and the offset of a single
// open-ended range, "bytes=<start>-", the only form a resume needs (§3.6).
// Anything else is not ok. A leading "+" is a client bug that ParseInt would
// accept.
func rangeStart(header string) (int64, bool) {
	if header == "" {
		return -1, true
	}
	spec, ok := strings.CutPrefix(header, "bytes=")
	from, to, dash := strings.Cut(spec, "-")
	start, err := strconv.ParseInt(from, 10, 64)
	if !ok || !dash || to != "" || err != nil || start < 0 || strings.HasPrefix(from, "+") {
		return 0, false
	}
	return start, true
}

// blobSize returns the complete size of a blob, or 0 when it cannot be read:
// it is only used to fill the Content-Range of a response that is already a
// 416.
func blobSize(ctx context.Context, bs blob.Store, key blob.Key) int64 {
	r, size, err := bs.Get(ctx, key.String(), 0)
	if err != nil {
		return 0
	}
	_ = r.Close()
	return size
}

// writeRange416 writes a 416 response with the real blob size in the
// Content-Range header. size is 0 when the blob size is unknown.
func writeRange416(w http.ResponseWriter, size int64) {
	w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
	w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
}
