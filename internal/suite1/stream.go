package suite1

import (
	"bufio"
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

// chunkSize is the plaintext chunk size used by the encryptor and the
// decryptor. It equals ChunkSize in production; tests lower it to exercise
// multi-chunk padding cheaply. It is a package-level hook so
// both sides of a round trip see the same size.
var chunkSize = ChunkSize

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

// ErrStreamMissingLast is returned when the stream ends before the number of
// chunks the declared size implies (§3.6).
var ErrStreamMissingLast = errors.New("suite1: stream ends before the last chunk")

// ErrStreamTrailingData is returned when the stream carries data after the
// last chunk (§3.6).
var ErrStreamTrailingData = errors.New("suite1: stream has data after the last chunk")

// ErrStreamAuth is returned when a chunk fails AES-GCM authentication (§3.6).
var ErrStreamAuth = errors.New("suite1: stream chunk failed authentication")

// ErrStreamBadPadding is returned when the padding of the last chunk is
// malformed (§3.4). It is ErrInvalidPadding, kept distinct for readability.
var ErrStreamBadPadding = ErrInvalidPadding

// ErrStreamBadResume is returned when a resumed read asks for a chunk index
// outside the stream implied by the declared size (§3.6).
var ErrStreamBadResume = errors.New("suite1: resume chunk out of range")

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
// returned offset is the resume point of a Range request for chunk k. It
// rejects a negative index and an index whose offset would overflow int64.
func ChunkOffset(k int64) (int64, error) {
	if k < 0 {
		return 0, errors.New("suite1: negative chunk index")
	}
	off := fileNonceSize + k*(ChunkSize+TagSize)
	if off < fileNonceSize { // overflow
		return 0, errors.New("suite1: chunk offset overflow")
	}
	return off, nil
}

// chunkCount returns the number of chunks the padded length of fileLen
// produces at the given chunk size (§3.6).
func chunkCount(fileLen int64, size int64) (int64, error) {
	if fileLen < 0 || fileLen > maxPayloadLen {
		return 0, errors.New("suite1: file length out of range")
	}
	padded, err := PaddedLen(int(fileLen))
	if err != nil {
		return 0, err
	}
	return int64((padded + int(size) - 1) / int(size)), nil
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

// StreamParams carries the two per-file inputs of a STREAM blob (§3.6): how
// the AES-256 key follows from the 16-byte file nonce, and the constant AAD.
// Suite 1 builds it from FileKey and the secret AAD; suite 2 builds it from
// suite2.FileKey and the request AAD (§4.3). The chunk rules themselves are
// shared by both suites, so there is exactly one implementation of them.
type StreamParams struct {
	// FileKey derives the 32-byte AES-256-GCM key from the 16-byte file
	// nonce. It is called once per stream, after the nonce is read.
	FileKey func(fileNonce []byte) ([]byte, error)
	// AAD is the constant per-file AAD of every chunk. It must not be empty.
	AAD []byte
}

// validate rejects an unusable StreamParams before any byte is written or
// read, so a wiring mistake is an error and never a stream with a wrong key.
func (p StreamParams) validate() error {
	if p.FileKey == nil {
		return errors.New("suite1: stream params: nil file key function")
	}
	if len(p.AAD) == 0 {
		return errors.New("suite1: stream params: empty aad")
	}
	return nil
}

// suite1Params builds the STREAM parameters of one suite 1 file (§3.3,
// §3.6): the file key from root || srv and the secret AAD.
func suite1Params(root, srv, secretID, fileID []byte) (StreamParams, error) {
	aad, err := fileAAD(secretID, fileID)
	if err != nil {
		return StreamParams{}, err
	}
	return StreamParams{
		FileKey: func(fileNonce []byte) ([]byte, error) {
			return FileKey(root, srv, fileNonce, fileID)
		},
		AAD: aad,
	}, nil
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
// The encryptor keeps O(chunkSize) memory: it encrypts and writes each
// 2^20-byte chunk as it fills up, and pads at Close, writing the padding chunk
// by chunk. The file nonce is drawn from crypto/rand and written as the
// 16-byte blob header.
func NewFileEncryptor(root, srv, secretID, fileID []byte, w io.Writer, fileLen int64) (io.WriteCloser, error) {
	p, err := suite1Params(root, srv, secretID, fileID)
	if err != nil {
		return nil, err
	}
	return NewStreamEncryptor(p, w, fileLen)
}

// NewStreamEncryptor returns an io.WriteCloser that encrypts one STREAM blob
// (§3.6) to w with the given per-file parameters. It is the shared engine of
// suite 1 and suite 2: the caller supplies the key derivation and the AAD.
//
// fileLen is the declared plaintext length; the encryptor pads exactly that
// many bytes and rejects every other count. The file nonce is drawn from
// crypto/rand and written as the 16-byte blob header. Memory stays
// O(chunkSize): each full chunk is encrypted and written as it fills, and the
// padding is emitted chunk by chunk at Close.
func NewStreamEncryptor(p StreamParams, w io.Writer, fileLen int64) (io.WriteCloser, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	nonce := make([]byte, fileNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("suite1: file nonce: %w", err)
	}
	return newStreamEncryptor(p, nonce, w, fileLen)
}

// newFileEncryptor is the deterministic suite 1 core: the nonce is
// caller-provided so test vectors are reproducible. Production code must use
// NewFileEncryptor, which draws the nonce itself.
func newFileEncryptor(root, srv, secretID, fileID, nonce []byte, w io.Writer, fileLen int64) (io.WriteCloser, error) {
	p, err := suite1Params(root, srv, secretID, fileID)
	if err != nil {
		return nil, err
	}
	return newStreamEncryptor(p, nonce, w, fileLen)
}

// NewStreamEncryptorWithNonce is the deterministic core of
// NewStreamEncryptor: the nonce is caller-provided, so the blob is
// reproducible for test vectors. Production code must use NewStreamEncryptor,
// which draws a fresh nonce from crypto/rand; reusing a nonce under the same
// file key breaks AES-GCM (§3.6).
func NewStreamEncryptorWithNonce(p StreamParams, nonce []byte, w io.Writer, fileLen int64) (io.WriteCloser, error) {
	return newStreamEncryptor(p, nonce, w, fileLen)
}

// newStreamEncryptor is the deterministic core of NewStreamEncryptor: the
// nonce is caller-provided so test vectors are reproducible.
func newStreamEncryptor(p StreamParams, nonce []byte, w io.Writer, fileLen int64) (io.WriteCloser, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	if len(nonce) != fileNonceSize {
		return nil, ErrInvalidLength
	}
	if fileLen < 0 || fileLen > maxPayloadLen {
		return nil, errors.New("suite1: file length out of range")
	}
	key, err := p.FileKey(nonce)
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
		aad:       p.AAD,
		fileLen:   fileLen,
		paddedLen: int64(paddedLen),
		buf:       make([]byte, 0, chunkSize),
		zeros:     make([]byte, chunkSize),
		scratch:   make([]byte, 0, chunkSize),
	}
	// The file nonce is the 16-byte blob header (§3.6).
	if _, err := w.Write(nonce); err != nil {
		return nil, fmt.Errorf("suite1: write header: %w", err)
	}
	return enc, nil
}

// fileEncryptor is the io.WriteCloser returned by NewFileEncryptor. It buffers
// at most chunkSize plaintext bytes and encrypts each full chunk as soon as it
// fills; the padded remainder goes out at Close, chunk by chunk. After any
// write or flush error the encryptor is failed (err) and every later Write and
// Close returns that error without writing again.
type fileEncryptor struct {
	w         io.Writer
	gcm       cipher.AEAD
	aad       []byte
	fileLen   int64
	written   int64
	paddedLen int64
	buf       []byte // pending plaintext, never longer than chunkSize
	chunk     uint64 // index of the next chunk to flush
	closed    bool
	err       error  // sticky first error
	zeros     []byte // chunkSize zero bytes, reused for padding
	scratch   []byte // reused buffer for one outgoing chunk
}

// Write buffers p and encrypts a chunk whenever the buffer reaches chunkSize.
// It returns an error if the caller writes more bytes than declared (§3.6) or
// if the encryptor has already failed.
func (e *fileEncryptor) Write(p []byte) (int, error) {
	if e.err != nil {
		return 0, e.err
	}
	if e.closed {
		e.err = errors.New("suite1: write on closed file encryptor")
		return 0, e.err
	}
	if e.written+int64(len(p)) > e.fileLen {
		e.err = fmt.Errorf("%w: %d bytes written, %d declared",
			ErrFileLengthMismatch, e.written+int64(len(p)), e.fileLen)
		return 0, e.err
	}
	written := len(p)
	for len(p) > 0 {
		space := int(chunkSize) - len(e.buf)
		n := min(len(p), space)
		e.buf = append(e.buf, p[:n]...)
		p = p[n:]
		if int64(len(e.buf)) == chunkSize {
			if err := e.flushChunk(false); err != nil {
				e.err = err
				return written - len(p), err
			}
		}
	}
	e.written += int64(written)
	return written, nil
}

// Close pads the remaining plaintext (§3.4), encrypts it as the last chunk(s)
// with last_flag 0x01 on the final chunk and writes it, chunk by chunk so the
// padding never costs more than one chunk of memory. It errors
// if fewer bytes than declared were written, and it is sticky: after any
// error, Write and Close keep returning it.
func (e *fileEncryptor) Close() error {
	if e.err != nil {
		return e.err
	}
	if e.closed {
		e.err = errors.New("suite1: close on closed file encryptor")
		return e.err
	}
	e.closed = true
	if e.written != e.fileLen {
		e.err = fmt.Errorf("%w: %d bytes written, %d declared",
			ErrFileLengthMismatch, e.written, e.fileLen)
		return e.err
	}

	// The padded stream is plaintext[0:fileLen] || 0x80 || zeros up to
	// paddedLen. `flushed` bytes already went out as full chunks; e.buf holds
	// the plaintext remainder [flushed, fileLen). Emit the rest chunk by chunk.
	pos := e.written - int64(len(e.buf)) // overall position in the padded stream
	for pos < e.paddedLen {
		n := min(chunkSize, e.paddedLen-pos)
		chunk := e.scratch[:0]
		for int64(len(chunk)) < n {
			p := pos + int64(len(chunk))
			switch {
			case p < e.fileLen:
				chunk = append(chunk, e.buf[0])
				e.buf = e.buf[1:]
			case p == e.fileLen:
				chunk = append(chunk, 0x80)
			default:
				chunk = append(chunk, 0x00)
			}
		}
		pos += n
		last := pos == e.paddedLen
		if err := e.flushBytes(chunk, last); err != nil {
			e.err = err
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

// flushBytes encrypts the given plaintext as chunk e.chunk and writes
// ciphertext + tag. It is used by Close to emit the padding chunk by chunk.
func (e *fileEncryptor) flushBytes(plain []byte, last bool) error {
	out := e.gcm.Seal(nil, chunkNonce(e.chunk, last), plain, e.aad)
	if _, err := e.w.Write(out); err != nil {
		return fmt.Errorf("suite1: write chunk: %w", err)
	}
	e.chunk++
	return nil
}

// NewFileDecryptor returns an io.Reader that decrypts a STREAM blob (§3.6)
// from r. The file nonce is read from the 16-byte header, the file key is
// derived and each chunk is decrypted and authenticated before its plaintext
// is released.
//
// fileLen is the declared plaintext length taken from the decrypted manifest
// (§3.4). The reader releases at most fileLen bytes and validates that every
// byte after them is the 0x80 marker followed by zeros, even when the padding
// spans several chunks. The total padded length must equal
// PaddedLen(fileLen).
//
// The reader releases the plaintext of chunk j only after chunk j verifies, so
// a caller may write chunks to disk as they arrive. But the output is
// **untrusted until Read returns io.EOF**: any error after some plaintext was
// handed out means the file is incomplete or tampered with, and the caller
// must not offer it as complete (§3.6). After the first error every later Read
// returns the same error and no bytes.
func NewFileDecryptor(root, srv, secretID, fileID []byte, fileLen int64, r io.Reader) (io.Reader, error) {
	p, err := suite1Params(root, srv, secretID, fileID)
	if err != nil {
		return nil, err
	}
	return NewStreamDecryptor(p, fileLen, r)
}

// NewStreamDecryptor returns an io.Reader that decrypts one STREAM blob (§3.6)
// with the given per-file parameters. It is the shared engine of suite 1 and
// suite 2: the caller supplies the key derivation and the AAD.
//
// fileLen is the declared plaintext length from the decrypted manifest (§3.4).
// The reader releases at most fileLen bytes and validates the 0x80 marker and
// the zeros after it, even when the padding spans several chunks. The output
// is untrusted until Read returns io.EOF (§3.6), and the first error is
// sticky.
func NewStreamDecryptor(p StreamParams, fileLen int64, r io.Reader) (io.Reader, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	if fileLen < 0 || fileLen > maxPayloadLen {
		return nil, errors.New("suite1: file length out of range")
	}
	paddedLen, err := PaddedLen(int(fileLen))
	if err != nil {
		return nil, err
	}
	cc, err := chunkCount(fileLen, chunkSize)
	if err != nil {
		return nil, err
	}
	return &fileDecryptor{
		r:          r,
		params:     p,
		fileLen:    fileLen,
		paddedLen:  int64(paddedLen),
		chunkCount: cc,
		size:       chunkSize,
		ctBuf:      make([]byte, 0, chunkSize+TagSize),
		br:         bufio.NewReader(r),
	}, nil
}

// NewFileDecryptorAt returns an io.Reader that decrypts a resumed STREAM read
// (§3.6): the blob starts at ChunkOffset(firstChunk) and carries no file
// nonce header, because the caller resumes the download with HTTP Range. The
// caller already has the file nonce from the start of the blob, so it passes
// it here, along with the original file length so the padding can be
// validated (§3.4) and the chunk index is derived from the actual position,
// not from firstChunk*ChunkSize. The same untrusted-until-EOF
// and sticky-error rules apply.
func NewFileDecryptorAt(root, srv, secretID, fileID, fileNonce []byte, fileLen int64, firstChunk int64, r io.Reader) (io.Reader, error) {
	p, err := suite1Params(root, srv, secretID, fileID)
	if err != nil {
		return nil, err
	}
	return NewStreamDecryptorAt(p, fileNonce, fileLen, firstChunk, r)
}

// NewStreamDecryptorAt returns an io.Reader that decrypts a resumed STREAM
// read (§3.6): the blob starts at ChunkOffset(firstChunk) and carries no file
// nonce header, because the caller resumes the download with HTTP Range. The
// caller passes the file nonce it already has, the original file length so the
// padding can be validated (§3.4) and the chunk index at which the resume
// starts. The untrusted-until-EOF and sticky-error rules apply.
func NewStreamDecryptorAt(p StreamParams, fileNonce []byte, fileLen int64, firstChunk int64, r io.Reader) (io.Reader, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	if len(fileNonce) != fileNonceSize {
		return nil, ErrInvalidLength
	}
	if fileLen < 0 || fileLen > maxPayloadLen {
		return nil, errors.New("suite1: file length out of range")
	}
	if firstChunk < 0 {
		return nil, ErrStreamBadResume
	}
	paddedLen, err := PaddedLen(int(fileLen))
	if err != nil {
		return nil, err
	}
	cc, err := chunkCount(fileLen, chunkSize)
	if err != nil {
		return nil, err
	}
	if firstChunk >= cc {
		return nil, ErrStreamBadResume
	}
	nonce := make([]byte, fileNonceSize)
	copy(nonce, fileNonce)
	return &fileDecryptor{
		r:          r,
		params:     p,
		fileNonce:  nonce,
		fileLen:    fileLen,
		paddedLen:  int64(paddedLen),
		chunkCount: cc,
		firstChunk: firstChunk,
		size:       chunkSize,
		br:         bufio.NewReader(r),
		started:    true,
		offset:     firstChunk * chunkSize,
		index:      uint64(firstChunk), //nolint:gosec // firstChunk validated >= 0 and < chunkCount
		ctBuf:      make([]byte, 0, chunkSize+TagSize),
	}, nil
}

// fileDecryptor decrypts a STREAM blob chunk by chunk. It releases the
// plaintext of chunk j only after chunk j verifies (§3.6), enforces the
// structural rules (a full last chunk, no data after it, strict padding), and
// validates the padding against the declared fileLen even when it spans
// several chunks. Buffers are reused across chunks and the first error is sticky.
type fileDecryptor struct {
	r          io.Reader
	br         *bufio.Reader
	params     StreamParams
	fileNonce  []byte // nil until the header is read
	fileLen    int64
	paddedLen  int64
	chunkCount int64
	firstChunk int64
	size       int64 // chunk size in use (chunkSize hook)
	started    bool

	gcm   cipher.AEAD
	aad   []byte
	index uint64 // counter of the next chunk
	seen  bool   // set once the last chunk verified
	done  bool   // set once the stream ended cleanly
	err   error  // sticky first error

	ctBuf    []byte // reused ciphertext+tag scratch
	plainBuf []byte // chunk-size plaintext buffer, pre-allocated
	plainN   int    // valid bytes in plain
	plainP   int    // read position into plain
	offset   int64  // overall plaintext offset of plain[plainP]
	padDone  bool   // padding fully validated
}

// Read returns the next decrypted plaintext bytes. It releases the plaintext
// of chunk j only after chunk j verifies (§3.6): a caller may receive chunk 0's
// bytes and then an error if chunk 1 fails, but never chunk 1's bytes. It
// never releases a byte at offset >= fileLen. On any
// structural or authentication error it returns the error; bytes already
// handed to the caller before the error are untrusted (§3.6). After the first
// error every later Read returns the same error and no bytes.
func (d *fileDecryptor) Read(p []byte) (int, error) {
	if d.err != nil {
		return 0, d.err
	}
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
		d.fail(err)
		return 0, err
	}

	// Serve the current chunk's buffered plaintext first.
	if d.plainP < d.plainN {
		n := min(len(p), d.plainN-d.plainP)
		copy(p, d.plainBuf[d.plainP:d.plainP+n])
		d.plainP += n
		if d.plainP == d.plainN {
			d.plainP, d.plainN = 0, 0
		}
		return n, nil
	}

	// Load the next chunk until we have releasable bytes or the stream ends.
	for {
		if d.seen {
			// All chunks verified. Ensure no trailing data, then EOF.
			if err := d.finish(); err != nil {
				d.fail(err)
				return 0, err
			}
			d.done = true
			return 0, io.EOF
		}
		if err := d.nextChunk(); err != nil {
			d.fail(err)
			return 0, err
		}
		if d.plainP < d.plainN {
			n := min(len(p), d.plainN-d.plainP)
			copy(p, d.plainBuf[d.plainP:d.plainP+n])
			d.plainP += n
			if d.plainP == d.plainN {
				d.plainP, d.plainN = 0, 0
			}
			return n, nil
		}
		// This chunk held only padding (offset >= fileLen); loop to load more
		// or finish.
	}
}

// fail records the first error and clears any buffered plaintext so a failed
// stream never releases bytes again.
func (d *fileDecryptor) fail(err error) {
	if d.err == nil {
		d.err = err
	}
	d.plainP, d.plainN = 0, 0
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
	key, err := d.params.FileKey(d.fileNonce)
	if err != nil {
		return err
	}
	d.aad = d.params.AAD
	block, err := aes.NewCipher(key)
	if err != nil {
		return fmt.Errorf("suite1: aes: %w", err)
	}
	d.gcm, err = cipher.NewGCM(block)
	if err != nil {
		return fmt.Errorf("suite1: gcm: %w", err)
	}
	d.started = true
	if d.ctBuf == nil {
		d.ctBuf = make([]byte, 0, d.size+TagSize)
	}
	return nil
}

// nextChunk reads and authenticates the next chunk. The plaintext is buffered
// only after the GCM tag verifies (§3.6), so a caller never sees plaintext
// from a chunk that later fails. The last-chunk flag is decided by position:
// after a full-size chunk, one byte is peeked; EOF means this is the last
// chunk, otherwise it is a middle chunk. A short read can only
// be the last chunk. Buffers are reused across chunks.
func (d *fileDecryptor) nextChunk() error {
	// Read ciphertext + tag. All but the last chunk hold exactly
	// size + TagSize bytes; the last chunk is shorter because of padding
	// (§3.6). Use the pre-allocated ctBuf.
	d.ctBuf = d.ctBuf[:0]
	n, err := io.ReadFull(d.br, d.ctBuf[:cap(d.ctBuf)])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return err
	}
	d.ctBuf = d.ctBuf[:max(n, 0)]
	if n == 0 {
		return ErrStreamMissingLast
	}

	short := int64(n) < d.size+TagSize
	var last bool
	if short {
		last = true
	} else {
		// Full-size chunk: peek one byte to decide the flag by position.
		hasMore, err := d.hasMore()
		if err != nil {
			return err
		}
		last = !hasMore
		// If we read all expected chunks, this must be the last. Otherwise
		// the stream is missing chunks.
		if last && int64(d.index)+1 != d.chunkCount { //nolint:gosec // d.index bounded by chunkCount
			return ErrStreamMissingLast
		}
		if !last && int64(d.index)+1 == d.chunkCount { //nolint:gosec // d.index bounded by chunkCount
			// Stream has trailing data after the expected last chunk.
			return ErrStreamTrailingData
		}
	}

	// Decrypt into the pre-allocated plaintext buffer.
	if d.plainBuf == nil {
		d.plainBuf = make([]byte, 0, d.size)
	}
	plain, err := d.gcm.Open(d.plainBuf[:0], chunkNonce(d.index, last), d.ctBuf, d.aad)
	if err != nil {
		return ErrStreamAuth
	}
	d.plainBuf = plain

	// Truncate to fileLen: only plaintext bytes are releasable.
	releasable := d.fileLen - d.offset
	if releasable < 0 {
		releasable = 0
	}
	d.plainN = min(len(plain), int(releasable))
	d.plainP = 0

	// Validate the padding portion of this chunk against fileLen.
	// The chunk covers overall offsets [d.offset, d.offset+len(plain)).
	if err := d.validateChunkPadding(); err != nil {
		return err
	}

	d.offset += int64(len(plain))
	d.index++
	if last {
		d.seen = true
	}
	return nil
}

// hasMore reports whether the underlying reader has at least one more byte.
func (d *fileDecryptor) hasMore() (bool, error) {
	for { //nolint:staticcheck // loops until a real result or error
		b, err := d.br.Peek(1)
		if err == nil {
			_ = b
			return true, nil
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		return false, err //nolint:staticcheck // unreachable in practice, but needed for completeness
	}
}

// validateChunkPadding checks the bytes of the current chunk that lie at
// offset >= fileLen: the first must be the 0x80 marker and every later byte
// 0x00 (§3.4). It streams chunk by chunk, buffering nothing.
func (d *fileDecryptor) validateChunkPadding() error {
	// Bytes of this chunk at overall offset [chunkStart, chunkStart+len).
	// chunkStart = offset before adding this chunk's length.
	chunkStart := d.offset
	length := int64(len(d.plainBuf))
	// The padding region starts at fileLen.
	if chunkStart >= d.fileLen {
		// Whole chunk is padding; start from the beginning.
		return d.checkPaddingBytes(d.plainBuf, chunkStart)
	}
	if chunkStart+length <= d.fileLen {
		// Whole chunk is plaintext; nothing to validate.
		return nil
	}
	// Mixed: release plaintext [0, fileLen-chunkStart), validate padding after.
	split := int(d.fileLen - chunkStart)
	return d.checkPaddingBytes(d.plainBuf[split:], chunkStart+int64(split))
}

// checkPaddingBytes validates that b starts with the 0x80 marker (when it
// reaches offset fileLen) and continues with 0x00. absOffset is the overall
// plaintext offset of b[0].
func (d *fileDecryptor) checkPaddingBytes(b []byte, absOffset int64) error {
	for i := range len(b) {
		off := absOffset + int64(i)
		if off == d.fileLen {
			if b[i] != 0x80 {
				return ErrStreamBadPadding
			}
			d.padDone = true
			continue
		}
		if off > d.fileLen {
			if b[i] != 0x00 {
				return ErrStreamBadPadding
			}
			continue
		}
		// off < fileLen should never reach here for padding bytes.
		return ErrStreamBadPadding
	}
	return nil
}

// finish verifies the stream ended exactly at the padded length with no
// trailing data.
func (d *fileDecryptor) finish() error {
	// No trailing data after the last chunk.
	hasMore, err := d.hasMore()
	if err != nil {
		return err
	}
	if hasMore {
		return ErrStreamTrailingData
	}
	if d.offset != d.paddedLen {
		return ErrStreamBadPadding
	}
	if !d.padDone {
		return ErrStreamBadPadding
	}
	return nil
}
