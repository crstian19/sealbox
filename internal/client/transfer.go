package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/crstian19/sealbox/internal/suite1"
)

// This file moves one encrypted blob in either direction (§3.6). A blob can be
// 1 GiB, so the total timeout of the JSON calls does not apply: a transfer ends
// when no byte moves for stallTimeout, and in any case after fileTimeout.

const (
	// stallTimeout is how long a transfer may go without moving a byte, the
	// connection included. It does not cover the answer to an upload: a proxy
	// that buffers the body, or a slow store, works on after the last byte.
	stallTimeout = time.Minute
	// fileTimeout bounds one file, retries included. The server cuts a transfer
	// at 10 minutes and keeps a record with uploads for 15 (§9), so no file that
	// could still arrive is given up on.
	fileTimeout = 15 * time.Minute
	// maxRetries is how many times in a row a transfer that makes no progress
	// is tried again, waiting retryWait, then twice as long each time.
	maxRetries = 4
	retryWait  = time.Second
	// maxRetryAfter is the longest Retry-After worth waiting for: a longer one
	// outlives the record of an upload and most of a download grant.
	maxRetryAfter = time.Minute
	// sealedChunk is the size of one full chunk inside a blob, and blobHeader
	// what comes before the first: a Range may only start between chunks (§3.6).
	sealedChunk = suite1.ChunkSize + suite1.TagSize
	blobHeader  = suite1.IDSize
)

// Causes of a transfer this client cut itself.
var (
	errStalled     = errors.New("the transfer stalled")
	errFileTimeout = errors.New("the file took too long to transfer")
)

// watchdog cancels its context when no progress is reported for a while.
type watchdog struct {
	ctx    context.Context // the attempt's, whose cause says who ended it
	timer  *time.Timer
	stall  time.Duration
	cancel context.CancelCauseFunc
}

// watch starts the watchdog of one attempt.
func (c *Client) watch(ctx context.Context) (context.Context, *watchdog) {
	ctx, cancel := context.WithCancelCause(ctx)
	return ctx, &watchdog{
		ctx:    ctx,
		timer:  time.AfterFunc(c.stall, func() { cancel(errStalled) }),
		stall:  c.stall,
		cancel: cancel,
	}
}

func (w *watchdog) progress() { w.timer.Reset(w.stall) }

func (w *watchdog) stop() {
	w.timer.Stop()
	w.cancel(nil)
}

// watchedBody reports every byte read from an upload body to its watchdog, and
// ends the watch with the last one: from there only the file limit counts.
type watchedBody struct {
	io.ReadCloser
	w    *watchdog
	left int64
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	switch {
	case b.left <= 0:
		b.w.timer.Stop()
	case n > 0:
		b.w.progress()
	}
	return n, err
}

// send makes one blob request and returns the response only when its status is
// a 2xx. The caller closes the body.
func (c *Client) send(req *http.Request, token []byte) (*http.Response, error) {
	req.Header.Set("Authorization", authScheme+" "+b64u(token))
	resp, err := c.transfers.Do(req)
	if err != nil {
		return nil, c.cutError(req.Context(), err)
	}
	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := readCapped(resp.Body)
	if err != nil {
		data = nil // the status says enough
	}
	return nil, statusError(resp, data)
}

// cutError names what ended a transfer: the caller, one of this client's own
// limits, or the network.
func (c *Client) cutError(ctx context.Context, err error) error {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errStalled), errors.Is(cause, errFileTimeout):
		return newError(CodeUnreachable, 0, cause)
	case cause != nil:
		return ErrInterrupted
	}
	return c.transportError(err)
}

// pause runs after a failed attempt, the failures-th in a row. It waits and
// returns nil when another attempt is worth it, and the error to report when
// it is not.
func (c *Client) pause(ctx context.Context, failures int, err error) error {
	if ctx.Err() != nil {
		return c.cutError(ctx, ctx.Err())
	}
	if failures > maxRetries || !temporary(err) {
		return err
	}
	wait := c.retryWait << (failures - 1)
	if after, ok := RetryAfter(err); ok {
		if after > maxRetryAfter {
			return err
		}
		wait = max(wait, after)
	}
	select {
	case <-ctx.Done():
		return c.cutError(ctx, ctx.Err())
	case <-time.After(wait):
		return nil
	}
}

// temporary reports whether a transfer that failed with err can work later: the
// connection broke, or the server was busy. Every other answer is final.
func temporary(err error) bool {
	var api apiError
	if errors.As(err, &api) {
		return api.status >= http.StatusInternalServerError || api.status == http.StatusRequestTimeout
	}
	code, _ := Classify(err)
	return code == CodeUnreachable || code == CodeRateLimited
}

// upload is what the files of one creation share: the endpoint that receives
// each blob, the token that authorises it, and how to encrypt one file of that
// flow (§3.1 step 4, §4.3 step 2).
type upload struct {
	// filesURL is the full URL prefix of the flow's file route, ending in
	// "/files/"; the file id is appended.
	filesURL string
	token    []byte
	// newEncryptor builds the stream encryptor of one file under the flow's
	// key schedule. Every attempt calls it again, with a fresh nonce.
	newEncryptor func(w io.Writer, fileID []byte, size int64) (io.WriteCloser, error)
	// gone is the error of an upload the server no longer accepts because the
	// record gave up on it.
	gone error
}

// uploadFile encrypts and uploads one file (§3.1 step 4). Every attempt starts
// over with a fresh file nonce, hence a fresh key, so a retry never encrypts
// twice under one nonce.
func (c *Client) uploadFile(ctx context.Context, up upload, f ShareFile, d declaredFile) error {
	ctx, cancel := context.WithTimeoutCause(ctx, c.fileTimeout, errFileTimeout)
	defer cancel()
	for failures := 1; ; failures++ {
		err := c.putFile(ctx, up, f, d)
		if err == nil {
			return nil
		}
		if errors.Is(err, ErrNotFound) {
			if up.gone != nil {
				return up.gone
			}
			return errors.New("the server gave up on this secret before its files were complete")
		}
		if err := c.pause(ctx, failures, err); err != nil {
			return err
		}
	}
}

// putFile is one attempt. The encryptor writes into a pipe the request reads,
// so one chunk is in memory at a time.
func (c *Client) putFile(ctx context.Context, up upload, f ShareFile, d declaredFile) error {
	ctx, w := c.watch(ctx)
	defer w.stop()
	body, sink := io.Pipe()
	sealed := make(chan error, 1)
	go func() {
		err := sealFile(sink, up, f, d)
		_ = sink.CloseWithError(err) // nil is a clean end
		sealed <- err
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, up.filesURL+d.FileID, &watchedBody{body, w, d.PaddedSize})
	if err == nil {
		req.ContentLength = d.PaddedSize
		req.Header.Set("Content-Type", "application/octet-stream")
		var resp *http.Response
		if resp, err = c.send(req, up.token); err == nil {
			_ = resp.Body.Close()
		}
	}
	_ = body.Close()
	// A fault of the file explains the failed request, so it comes first. A
	// closed pipe only says that the request ended before the file did.
	if sealErr := <-sealed; sealErr != nil && !errors.Is(sealErr, io.ErrClosedPipe) {
		return sealErr
	}
	return err
}

// sealFile encrypts f into w. The last chunk goes out only after the whole file
// was read at the size it was declared with, so a file that changed size never
// becomes a complete blob.
func sealFile(w io.Writer, up upload, f ShareFile, d declaredFile) error {
	fileID, err := b64uDecode(d.FileID)
	if err != nil {
		return err
	}
	enc, err := up.newEncryptor(w, fileID, f.Size)
	if err != nil {
		return err
	}
	// One byte past the size is enough to see that the file grew.
	_, err = io.Copy(enc, io.NewSectionReader(f.File, 0, f.Size+1))
	if err == nil {
		st, statErr := f.File.Stat()
		switch {
		case statErr != nil:
			err = statErr
		case st.Size() != f.Size:
			err = suite1.ErrFileLengthMismatch
		default:
			err = enc.Close()
		}
	}
	if errors.Is(err, suite1.ErrFileLengthMismatch) {
		return errors.New("the file changed size while it was being read")
	}
	return err
}

// blobReader downloads one blob of exactly size bytes. When the connection
// drops it asks for the rest with the same grant, so a drop never costs a view
// (§3.6). It returns io.EOF only after every byte arrived, and no error it
// returns matches io.EOF or io.ErrUnexpectedEOF, which the decryptor would take
// for the end of the blob.
type blobReader struct {
	c     *Client
	ctx   context.Context
	url   string
	grant []byte
	size  int64

	off      int64
	body     io.ReadCloser
	w        *watchdog
	failures int
}

func (b *blobReader) Read(p []byte) (int, error) {
	for {
		// The decryptor looks for trailing data more than once.
		if b.body == nil && b.off == b.size {
			return 0, io.EOF
		}
		err := b.connect()
		if err == nil {
			var n int
			n, err = b.body.Read(p)
			b.off += int64(n)
			switch {
			case b.off > b.size:
				b.close()
				return 0, errBlobSize
			case n > 0:
				b.failures = 0
				b.w.progress()
				return n, nil
			case err == nil:
				continue
			case b.off == b.size:
				b.close()
				return 0, io.EOF
			}
			err = b.dropped(err)
			b.close()
		}
		if errors.Is(err, ErrNotFound) {
			return 0, errors.New("the server no longer offers it: the ten minutes to download it are over, or the secret was burned")
		}
		b.failures++
		if err := b.c.pause(b.ctx, b.failures, err); err != nil {
			code, _ := Classify(err)
			after, _ := RetryAfter(err)
			return 0, newError(code, after, errors.New(err.Error()))
		}
	}
}

// errBlobSize is a blob that is not as long as the manifest says. Asking again
// would not change it.
var errBlobSize = errors.New("the stored file does not have the declared size")

// dropped is the error of a body that ended early.
func (b *blobReader) dropped(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return Errorf(CodeUnreachable, "the connection dropped after %d of %d bytes", b.off, b.size)
	}
	return b.c.cutError(b.w.ctx, err)
}

// connect opens the body at the current offset, unless it is open already.
func (b *blobReader) connect() error {
	if b.body != nil {
		return nil
	}
	// A Range starts at a chunk, so up to one chunk arrives again.
	var start int64
	if b.off >= blobHeader {
		start = b.off - (b.off-blobHeader)%sealedChunk
	}
	ctx, w := b.c.watch(b.ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.url, nil)
	if err != nil {
		w.stop()
		return errors.New("build the download request")
	}
	// The transport must not undo a compression that would change the length.
	req.Header.Set("Accept-Encoding", "identity")
	if start > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
	}
	resp, err := b.c.send(req, b.grant) //nolint:bodyclose // blobReader.close closes it
	if err != nil {
		w.stop()
		return err
	}
	b.body, b.w = resp.Body, w
	if resp.StatusCode != http.StatusPartialContent {
		start = 0 // the whole blob: something on the way ignored the Range
	} else if !strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", start)) {
		b.close()
		return errors.New("the server answered with another part of the file")
	}
	if resp.ContentLength >= 0 && resp.ContentLength != b.size-start {
		b.close()
		return errBlobSize
	}
	for skip := b.off - start; skip > 0; {
		n, err := io.CopyN(io.Discard, b.body, min(skip, 32<<10))
		skip -= n
		if err != nil {
			err = b.dropped(err)
			b.close()
			return err
		}
		w.progress()
	}
	return nil
}

// close ends the current connection.
func (b *blobReader) close() {
	if b.body == nil {
		return
	}
	_ = b.body.Close()
	b.w.stop()
	b.body = nil
}
