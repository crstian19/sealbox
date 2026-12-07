// File streams of the request flow (§4.3).
//
// The response carries files exactly as a secret does (§3.6), with two
// differences fixed by the spec:
//
//	file_key_i = HKDF(ikm = root, salt = file_nonce_i,
//	                  info = "sealbox/v1/request/file" || file_id_i, 32)
//	aad        = "sealbox/v1/request/file" || request_id || file_id_i
//
// The chunk framing, the padding and every structural rule are the suite 1
// ones: this package builds the per-file StreamParams and lets
// internal/suite1 do the stream, so there is exactly one implementation of
// the chunk rules in Go.

package suite2

import (
	"io"

	"github.com/crstian19/sealbox/internal/suite1"
)

// fileAADPrefix is the fixed AAD prefix of a request file chunk (§4.3). It
// differs from the suite 1 prefix on purpose, so a blob of one flow can never
// authenticate in the other even with a colliding id.
const fileAADPrefix = InfoFile

// streamParams builds the STREAM parameters of one request file (§4.3): the
// file key from root and the request AAD with the request id.
func streamParams(root, requestID, fileID []byte) (suite1.StreamParams, error) {
	if len(root) != KeySize {
		return suite1.StreamParams{}, ErrInvalidLength
	}
	if len(requestID) != IDSize || len(fileID) != IDSize {
		return suite1.StreamParams{}, ErrInvalidLength
	}
	aad := make([]byte, 0, len(fileAADPrefix)+2*IDSize)
	aad = append(aad, fileAADPrefix...)
	aad = append(aad, requestID...)
	aad = append(aad, fileID...)
	return suite1.StreamParams{
		FileKey: func(fileNonce []byte) ([]byte, error) {
			return FileKey(root, fileNonce, fileID)
		},
		AAD: aad,
	}, nil
}

// NewFileEncryptor returns an io.WriteCloser that encrypts one response file
// with the file key derived from root (§4.3) and writes the STREAM blob
// (§3.6) to w. The file nonce is drawn from crypto/rand and written as the
// 16-byte blob header. fileLen is the declared plaintext length, so the
// padding is exact; writing more or fewer bytes fails at Write or Close.
func NewFileEncryptor(root, requestID, fileID []byte, w io.Writer, fileLen int64) (io.WriteCloser, error) {
	p, err := streamParams(root, requestID, fileID)
	if err != nil {
		return nil, err
	}
	return suite1.NewStreamEncryptor(p, w, fileLen)
}

// NewFileDecryptor returns an io.Reader that decrypts one response file
// (§3.6) with the key derived from root (§4.3). fileLen is the declared
// plaintext length from the decrypted manifest (§3.4). The output is
// untrusted until Read returns io.EOF, exactly as in suite 1.
func NewFileDecryptor(root, requestID, fileID []byte, fileLen int64, r io.Reader) (io.Reader, error) {
	p, err := streamParams(root, requestID, fileID)
	if err != nil {
		return nil, err
	}
	return suite1.NewStreamDecryptor(p, fileLen, r)
}

// NewFileDecryptorAt returns an io.Reader that decrypts a resumed response
// file read (§3.6): the blob starts at ChunkOffset(firstChunk) and carries no
// file nonce header, because the caller resumes the download with HTTP Range.
func NewFileDecryptorAt(root, requestID, fileID, fileNonce []byte, fileLen int64, firstChunk int64, r io.Reader) (io.Reader, error) {
	p, err := streamParams(root, requestID, fileID)
	if err != nil {
		return nil, err
	}
	return suite1.NewStreamDecryptorAt(p, fileNonce, fileLen, firstChunk, r)
}

// newFileEncryptor is the deterministic core used by the vector tests: the
// nonce is caller-provided so the blob is reproducible. Production code must
// use NewFileEncryptor, which draws the nonce itself.
func newFileEncryptor(root, requestID, fileID, fileNonce []byte, w io.Writer, fileLen int64) (io.WriteCloser, error) {
	p, err := streamParams(root, requestID, fileID)
	if err != nil {
		return nil, err
	}
	if len(fileNonce) != IDSize {
		return nil, ErrInvalidLength
	}
	return suite1.NewStreamEncryptorWithNonce(p, fileNonce, w, fileLen)
}
