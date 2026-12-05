package suite1

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// ChunkSize is the plaintext chunk size of the file stream (§3.6): 2^20
// bytes (1 MiB).
const ChunkSize int64 = 1 << 20

// fileNonceSize is the size of the random file nonce in the blob header (§2).
const fileNonceSize = IDSize

// chunkNonceSize is the size of a STREAM chunk nonce: an 11-byte big-endian
// counter plus a 1-byte last-chunk flag (§3.6).
const chunkNonceSize = 12

// fileAADPrefix is the fixed AAD prefix before secret_id and file_id in every
// chunk (§3.6).
const fileAADPrefix = "sealbox/v1/file"

// ErrFileLengthMismatch is returned when the declared file length and the
// number of bytes written through a file encryptor differ.
var ErrFileLengthMismatch = errors.New("suite1: file length does not match the declared length")

// ErrStreamTooShort is returned when a blob is shorter than the 16-byte file
// nonce header.
var ErrStreamTooShort = errors.New("suite1: stream too short")

// ErrStreamTruncated is returned when the stream ends in the middle of a
// chunk or its tag.
var ErrStreamTruncated = errors.New("suite1: stream truncated")

// ErrStreamMissingLast is returned when the stream ends after a chunk that is
// not marked as the last one (§3.6).
var ErrStreamMissingLast = errors.New("suite1: stream ends before the last chunk")

// ErrStreamTrailingData is returned when the stream carries data after the
// last chunk (§3.6).
var ErrStreamTrailingData = errors.New("suite1: stream has data after the last chunk")

// ErrStreamAuth is returned when a chunk fails AES-GCM authentication (§3.6).
var ErrStreamAuth = errors.New("suite1: stream chunk failed authentication")

// ErrStreamBadPadding is returned when the padding of the last chunk is
// malformed (§3.4). It is ErrInvalidPadding, kept distinct for readability.
var ErrStreamBadPadding = ErrInvalidPadding

// BlobSize returns the size of the blob that stores a file of fileLen
// plaintext bytes: 16 (file nonce) + padded_len + 16 × chunks, where chunks is
// the number of 2^20-byte chunks the padded length produces (§3.6).
func BlobSize(fileLen int64) (int64, error) {
	if fileLen < 0 || fileLen > maxPayloadLen {
		return 0, errors.New("suite1: file length out of range")
	}
	padded, err := PaddedLen(int(fileLen))
	if err != nil {
		return 0, err
	}
	chunks := int64((padded + int(ChunkSize) - 1) / int(ChunkSize))
	return fileNonceSize + int64(padded) + TagSize*chunks, nil
}

// ChunkOffset returns the blob offset at which chunk k starts (§3.6). Chunk k
// occupies ChunkSize + TagSize bytes: the ciphertext plus the GCM tag. The
// returned offset is the resume point of a Range request for chunk k.
func ChunkOffset(k int64) int64 {
	if k < 0 {
		return fileNonceSize
	}
	return fileNonceSize + k*(ChunkSize+TagSize)
}

// fileAAD builds the per-chunk AAD (§3.6): "sealbox/v1/file" || secret_id ||
// file_id. It is constant per file, so it is built once per stream.
func fileAAD(secretID, fileID []byte) ([]byte, error) {
	if len(secretID) != IDSize || len(fileID) != IDSize {
		return nil, ErrInvalidLength
	}
	aad := make([]byte, 0, len(fileAADPrefix)+2*IDSize)
	aad = append(aad, fileAADPrefix...)
	aad = append(aad, secretID...)
	aad = append(aad, fileID...)
	return aad, nil
}

// chunkNonce builds the nonce of chunk j (§3.6): an 11-byte big-endian counter
// followed by the last-chunk flag (0x01 on the last chunk, 0x00 otherwise).
func chunkNonce(j uint64, last bool) []byte {
	nonce := make([]byte, chunkNonceSize)
	// 11-byte big-endian counter: the uint64 fills the low 8 bytes, the top 3 stay zero.
	binary.BigEndian.PutUint64(nonce[chunkNonceSize-1-8:chunkNonceSize-1], j)
	if last {
		nonce[chunkNonceSize-1] = 0x01
	}
	return nonce
}

// NewFileEncryptor returns an io.WriteCloser that encrypts the file it
// receives with the file key of (root, srv, secretID, fileID) and writes the
// STREAM blob (§3.6) to w.
//
// fileLen is the length of the plaintext the caller will write; it must be
// declared up front because the padding of §3.4 depends on it. The encryptor
// pads exactly fileLen bytes and rejects every other count, so writing more or
// less than declared fails at Write or Close.
//
// The encryptor keeps O(ChunkSize) memory: it encrypts and writes each
// 2^20-byte chunk as it fills up, and pads at Close. The file nonce is drawn
// from crypto/rand and written as the 16-byte blob header.
func NewFileEncryptor(root, srv, secretID, fileID []byte, w io.Writer, fileLen int64) (io.WriteCloser, error) {
	nonce := make([]byte, fileNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("suite1: file nonce: %w", err)
	}
	return newFileEncryptor(root, srv, secretID, fileID, nonce, w, fileLen)
}

// newFileEncryptor is the deterministic core of NewFileEncryptor: the nonce is
// caller-provided so test vectors are reproducible. Production code must use
// NewFileEncryptor, which draws the nonce itself.
func newFileEncryptor(root, srv, secretID, fileID, nonce []byte, w io.Writer, fileLen int64) (io.WriteCloser, error) {
	if fileLen < 0 || fileLen > maxPayloadLen {
		return nil, errors.New("suite1: file length out of range")
	}
	key, err := FileKey(root, srv, nonce, fileID)
	if err != nil {
		return nil, err
	}
	aad, err := fileAAD(secretID, fileID)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("suite1: aes: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("suite1: gcm: %w", err)
	}
	paddedLen, err := PaddedLen(int(fileLen))
	if err != nil {
		return nil, err
	}
	enc := &fileEncryptor{
		w:         w,
		gcm:       gcm,
		aad:       aad,
		fileLen:   fileLen,
		paddedLen: int64(paddedLen),
		buf:       make([]byte, 0, ChunkSize),
	}
	// The file nonce is the 16-byte blob header (§3.6).
	if _, err := w.Write(nonce); err != nil {
		return nil, fmt.Errorf("suite1: write header: %w", err)
	}
	return enc, nil
}

// fileEncryptor is the io.WriteCloser returned by NewFileEncryptor. It buffers
// at most ChunkSize plaintext bytes and encrypts each full chunk as soon as it
// fills; the padded remainder goes out at Close.
type fileEncryptor struct {
	w         io.Writer
	gcm       cipher.AEAD
	aad       []byte
	fileLen   int64
	written   int64
	paddedLen int64
	buf       []byte // pending plaintext, never longer than ChunkSize
	chunk     uint64 // index of the next chunk to flush
	closed    bool
}

// Write buffers p and encrypts a chunk whenever the buffer reaches ChunkSize.
// It returns an error if the caller writes more bytes than declared (§3.6).
func (e *fileEncryptor) Write(p []byte) (int, error) {
	if e.closed {
		return 0, errors.New("suite1: write on closed file encryptor")
	}
	if e.written+int64(len(p)) > e.fileLen {
		return 0, fmt.Errorf("%w: %d bytes written, %d declared",
			ErrFileLengthMismatch, e.written+int64(len(p)), e.fileLen)
	}
	written := len(p)
	for len(p) > 0 {
		space := int(ChunkSize) - len(e.buf)
		n := min(len(p), space)
		e.buf = append(e.buf, p[:n]...)
		p = p[n:]
		if len(e.buf) == int(ChunkSize) {
			if err := e.flushChunk(false); err != nil {
				return written - len(p), err
			}
		}
	}
	e.written += int64(written)
	return written, nil
}

// Close pads the remaining plaintext (§3.4), encrypts it as the last chunk
// with last_flag 0x01 and writes it. It errors if fewer bytes than declared
// were written.
func (e *fileEncryptor) Close() error {
	if e.closed {
		return errors.New("suite1: close on closed file encryptor")
	}
	e.closed = true
	if e.written != e.fileLen {
		return fmt.Errorf("%w: %d bytes written, %d declared",
			ErrFileLengthMismatch, e.written, e.fileLen)
	}
	// Compute how many plaintext bytes remain unflushed in the buffer.
	// These are the bytes at positions [flushed, fileLen) in the padded stream,
	// where flushed = e.written - len(e.buf) is the count of bytes already
	// encrypted as full chunks by Write().
	flushed := e.written - int64(len(e.buf))

	// Append the 0x80 marker immediately after the remaining plaintext (§3.4).
	// The marker sits at position fileLen in the overall padded stream.
	if int64(len(e.buf)) > e.fileLen-flushed {
		return fmt.Errorf("%w: buffer %d bytes exceeds remaining %d",
			ErrFileLengthMismatch, len(e.buf), e.fileLen-flushed)
	}
	// Fill any gap between current buffer end and the marker position.
	// This handles the case where Write didn't completely fill the buffer
	// but the marker still needs to go at position fileLen.
	gap := e.fileLen - flushed - int64(len(e.buf))
	if gap > 0 {
		e.buf = append(e.buf, make([]byte, gap)...)
	}
	e.buf = append(e.buf, 0x80)

	// Zero-pad to paddedLen. The total padded stream is paddedLen bytes;
	// we've already flushed `flushed` bytes and now have len(e.buf) bytes
	// in the buffer. Pad until total equals paddedLen.
	zeros := e.paddedLen - flushed - int64(len(e.buf))
	if zeros > 0 {
		e.buf = append(e.buf, make([]byte, zeros)...)
	}

	// Flush the padded data in chunks of at most ChunkSize bytes each.
	// Every chunk except the last gets last_flag=0x00; the final remainder
	// gets last_flag=0x01 (§3.6).
	for int64(len(e.buf)) > ChunkSize {
		full := e.buf
		e.buf = e.buf[:ChunkSize]
		if err := e.flushChunk(false); err != nil {
			return err
		}
		e.buf = full[ChunkSize:]
	}
	if len(e.buf) > 0 {
		if err := e.flushChunk(true); err != nil {
			return err
		}
	}
	return nil
}

// flushChunk encrypts the buffered plaintext as chunk e.chunk and writes
// ciphertext + tag. last sets the last-chunk flag of the nonce (§3.6).
func (e *fileEncryptor) flushChunk(last bool) error {
	if len(e.buf) == 0 && !last {
		return nil
	}
	out := e.gcm.Seal(nil, chunkNonce(e.chunk, last), e.buf, e.aad)
	if _, err := e.w.Write(out); err != nil {
		return fmt.Errorf("suite1: write chunk: %w", err)
	}
	e.buf = e.buf[:0]
	e.chunk++
	return nil
}

// NewFileDecryptor returns an io.Reader that decrypts a STREAM blob (§3.6)
// from r. The file nonce is read from the 16-byte header, the file key is
// derived and each chunk is decrypted and authenticated before its plaintext
// is released.
//
// The reader releases the plaintext of chunk j only after chunk j verifies, so
// a caller may write chunks to disk as they arrive. But the output is
// **untrusted until Read returns io.EOF**: any error after some plaintext was
// handed out means the file is incomplete or tampered with, and the caller
// must not offer it as complete (§3.6).
func NewFileDecryptor(root, srv, secretID, fileID []byte, r io.Reader) io.Reader {
	return &fileDecryptor{r: r, root: root, srv: srv, secretID: secretID, fileID: fileID}
}

// NewFileDecryptorAt returns an io.Reader that decrypts a resumed STREAM read
// (§3.6): the blob starts at ChunkOffset(firstChunk) and carries no file
// nonce header, because the caller resumes the download with HTTP Range. The
// caller already has the file nonce from the start of the blob, so it passes
// it here, along with the original file length so the padding can be
// validated (§3.4). The same untrusted-until-EOF rule applies.
func NewFileDecryptorAt(root, srv, secretID, fileID, fileNonce []byte, r io.Reader, firstChunk, fileLen int64) io.Reader {
	return &fileDecryptor{
		r:          r,
		root:       root,
		srv:        srv,
		secretID:   secretID,
		fileID:     fileID,
		fileNonce:  fileNonce,
		firstChunk: firstChunk,
		fileLen:    fileLen,
		started:    true,
	}
}

// fileDecryptor decrypts a STREAM blob chunk by chunk. It releases the
// plaintext of chunk j only after chunk j verifies (§3.6), and enforces the
// structural rules: a full last chunk, no data after it and strict padding.
type fileDecryptor struct {
	r          io.Reader
	root       []byte
	srv        []byte
	secretID   []byte
	fileID     []byte
	fileNonce  []byte // nil until the header is read
	firstChunk int64
	started    bool
	fileLen    int64 // original file length, for resumed reads (§3.4)

	gcm         cipher.AEAD
	aad         []byte
	index       uint64 // counter of the next chunk
	seen        bool   // set once the last chunk verified
	done        bool   // set once the stream ended cleanly
	buf         []byte // decrypted plaintext of the current chunk, released as read
	paddedTotal int64  // total plaintext bytes from all verified chunks (§3.4)
}

// Read returns the next decrypted plaintext bytes. It releases the plaintext
// of chunk j only after chunk j verifies (§3.6): a caller may receive chunk 0's
// bytes and then an error if chunk 1 fails, but never chunk 1's bytes. On any
// structural or authentication error it returns the error; bytes already
// handed to the caller before the error are untrusted (§3.6).
func (d *fileDecryptor) Read(p []byte) (int, error) {
	if len(p) == 0 {
		if d.done {
			return 0, io.EOF
		}
		return 0, nil
	}
	if d.done {
		return 0, io.EOF
	}
	if err := d.ensureKey(); err != nil {
		return 0, err
	}

	// Serve the current chunk's buffered plaintext first.
	if len(d.buf) > 0 {
		n := min(len(p), len(d.buf))
		copy(p, d.buf[:n])
		d.buf = d.buf[n:]
		return n, nil
	}

	// If we haven't seen the last chunk yet, read the next one.
	if !d.seen {
		if err := d.nextChunk(); err != nil {
			return 0, err
		}
		if d.seen {
			// Last chunk verified. Check for trailing data.
			if hasMore, err := d.peek(); err != nil {
				return 0, err
			} else if hasMore {
				return 0, ErrStreamTrailingData
			}
			// Strip padding from the last chunk.
			if err := d.unpadLastChunk(); err != nil {
				return 0, err
			}
		}
		// If buf is empty (e.g., empty file), check for trailing data and
		// return EOF.
		if len(d.buf) == 0 {
			if hasMore, err := d.peek(); err != nil {
				return 0, err
			} else if hasMore {
				return 0, ErrStreamTrailingData
			}
			d.done = true
			return 0, io.EOF
		}
		return d.Read(p)
	}

	// All chunks verified and buf is empty. Check for trailing data.
	if hasMore, err := d.peek(); err != nil {
		return 0, err
	} else if hasMore {
		return 0, ErrStreamTrailingData
	}
	d.done = true
	return 0, io.EOF
}

// ensureKey reads the 16-byte header (unless the caller resumed mid-blob) and
// derives the file key and AAD.
func (d *fileDecryptor) ensureKey() error {
	if d.gcm != nil {
		return nil
	}
	// Derive the file key. If the caller resumed mid-blob, the nonce was
	// provided; otherwise read the 16-byte header (§3.6).
	if d.fileNonce == nil {
		nonce := make([]byte, fileNonceSize)
		if _, err := io.ReadFull(d.r, nonce); err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
				return ErrStreamTooShort
			}
			return err
		}
		d.fileNonce = nonce
	}
	key, err := FileKey(d.root, d.srv, d.fileNonce, d.fileID)
	if err != nil {
		return err
	}
	d.aad, err = fileAAD(d.secretID, d.fileID)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return fmt.Errorf("suite1: aes: %w", err)
	}
	d.gcm, err = cipher.NewGCM(block)
	if err != nil {
		return fmt.Errorf("suite1: gcm: %w", err)
	}
	d.started = true
	// firstChunk comes from ChunkOffset arithmetic and is always >= 0.
	d.index = uint64(max(d.firstChunk, 0)) //nolint:gosec // non-negative by construction
	return nil
}

// nextChunk reads and authenticates the next chunk. The plaintext is buffered
// only after the GCM tag verifies (§3.6), so a caller never sees plaintext
// from a chunk that later fails.
func (d *fileDecryptor) nextChunk() error {
	// Read the ciphertext + tag. All but the last chunk hold exactly
	// ChunkSize + TagSize bytes; the last chunk is shorter because of padding
	// (§3.6). ReadFull fills up to ChunkSize+TagSize and returns the short
	// read as ErrUnexpectedEOF, so keep the bytes actually read.
	ct := make([]byte, ChunkSize+TagSize)
	n, err := io.ReadFull(d.r, ct)
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			// A short read is only valid as the last chunk: it must be at
			// least one full plaintext byte plus the tag, and the stream must
			// end right there.
			if n == 0 || int64(n) < TagSize+1 || n > int(ChunkSize+TagSize) {
				return ErrStreamTruncated
			}
			if has, err := d.peek(); err != nil {
				return err
			} else if has {
				// Data after a short read: the short chunk was not the last.
				return ErrStreamTrailingData
			}
			return d.openChunk(ct[:n], true)
		}
		if errors.Is(err, io.EOF) {
			// No bytes at all: the stream ended after a non-last chunk.
			return ErrStreamMissingLast
		}
		return err
	}
	// A full-size read: the chunk is a full last chunk or a middle one. Try
	// last_flag 0x01 first: a full-size last chunk authenticates with the flag
	// set (§3.6), and a middle chunk cannot (the flag is part of the nonce).
	// At most one flag authenticates.
	if err := d.openChunk(ct, true); err == nil {
		return nil
	}
	return d.openChunk(ct, false)
}

// openChunk authenticates ct under chunkNonce(d.index, last) and buffers the
// plaintext in d.buf. The plaintext of chunk j is released to the caller only
// after chunk j verifies (§3.6), so a failed chunk never reaches the caller.
// d.buf is reset per chunk: the caller consumes each chunk's plaintext before
// the next chunk is read.
func (d *fileDecryptor) openChunk(ct []byte, last bool) error {
	plain, err := d.gcm.Open(nil, chunkNonce(d.index, last), ct, d.aad)
	if err != nil {
		return ErrStreamAuth
	}
	d.buf = plain
	d.paddedTotal += int64(len(plain))
	if last {
		d.seen = true
	}
	d.index++
	return nil
}

// peek reports whether the underlying reader has at least one more byte.
func (d *fileDecryptor) peek() (bool, error) {
	var b [1]byte
	n, err := d.r.Read(b[:])
	if n > 0 {
		return true, nil
	}
	if err == io.EOF {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil // n == 0 and no error: assume more data
}

// unpadLastChunk strips the padding from the last chunk's plaintext (§3.4)
// before it is released to the caller. d.buf holds only the last chunk's
// plaintext. For a full stream (firstChunk == 0), paddedTotal is the full
// padded length; for a resumed read (firstChunk > 0), the caller already holds
// the earlier chunks, so paddedTotal is only the tail and fileLen is known.
func (d *fileDecryptor) unpadLastChunk() error {
	// For a resumed read, we know fileLen from the caller; validate the tail.
	if d.firstChunk > 0 {
		start := d.firstChunk * ChunkSize
		if start > d.fileLen {
			return ErrStreamBadPadding
		}
		markerPos := int(d.fileLen - start)
		if markerPos < 0 || markerPos > len(d.buf) {
			return ErrStreamBadPadding
		}
		if d.buf[markerPos] != 0x80 {
			return ErrStreamBadPadding
		}
		for _, b := range d.buf[markerPos+1:] {
			if b != 0x00 {
				return ErrStreamBadPadding
			}
		}
		d.buf = d.buf[:markerPos]
		return nil
	}

	// Full stream: the last chunk's plaintext is the tail of the padded
	// stream. The marker is the last non-zero byte in d.buf; all bytes after
	// must be 0x00. fileLen is the marker's position in the full padded
	// stream = paddedTotal - len(d.buf) + markerPos_in_buf.
	i := len(d.buf) - 1
	for i >= 0 && d.buf[i] == 0x00 {
		i--
	}
	if i < 0 || d.buf[i] != 0x80 {
		return ErrStreamBadPadding
	}
	fileLen := d.paddedTotal - int64(len(d.buf)) + int64(i)
	padded, err := PaddedLen(int(fileLen))
	if err != nil {
		return ErrStreamBadPadding
	}
	if int64(padded) != d.paddedTotal {
		return ErrStreamBadPadding
	}
	d.buf = d.buf[:i]
	return nil
}
