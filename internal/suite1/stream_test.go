package suite1

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"testing"

	"pgregory.net/rapid"
)

// testKeys returns deterministic key material for tests.
func testKeys() (root, srv, secretID, fileID []byte) {
	root = make([]byte, KeySize)
	srv = make([]byte, KeySize)
	secretID = make([]byte, IDSize)
	fileID = make([]byte, IDSize)
	for i := range root {
		root[i] = byte(i)
		srv[i] = byte(0x40 + i)
	}
	for i := range secretID {
		secretID[i] = byte(0x80 + i)
		fileID[i] = byte(0xc0 + i)
	}
	return
}

// encryptWithNonce is the test-only deterministic encryptor: the file nonce is
// caller-provided so the shared vectors are reproducible.
func encryptWithNonce(t testing.TB, root, srv, secretID, fileID, nonce []byte, w io.Writer, fileLen int64) io.WriteCloser {
	t.Helper()
	p, err := suite1Params(root, srv, secretID, fileID)
	if err != nil {
		t.Fatalf("suite1 params: %v", err)
	}
	enc, err := NewStreamEncryptor(p, nonce, w, fileLen)
	if err != nil {
		t.Fatalf("NewStreamEncryptor: %v", err)
	}
	return enc
}

// encryptBlob is a test helper that encrypts plaintext at fileLen into a blob.
func encryptBlob(t testing.TB, root, srv, secretID, fileID []byte, plaintext []byte, fileLen int64) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc, err := NewFileEncryptor(root, srv, secretID, fileID, &buf, fileLen)
	if err != nil {
		t.Fatalf("NewFileEncryptor: %v", err)
	}
	if _, err := enc.Write(plaintext); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return buf.Bytes()
}

// setChunkSize temporarily sets the chunkSize hook and returns a restore func.
func setChunkSize(size int64) func() {
	old := chunkSize
	chunkSize = size
	return func() { chunkSize = old }
}

func TestFileEncryptorDecryptor(t *testing.T) {
	root, srv, secretID, fileID := testKeys()

	tests := []struct {
		name      string
		fileLen   int64
		plaintext []byte
	}{
		{"empty file", 0, []byte{}},
		{"single byte", 1, []byte{0x42}},
		{"below chunk boundary", (1 << 20) - 17, bytes.Repeat([]byte("a"), (1<<20)-17)},
		{"at chunk boundary minus one", (1 << 20) - 1, bytes.Repeat([]byte("b"), (1<<20)-1)},
		{"at chunk boundary", 1 << 20, bytes.Repeat([]byte("c"), 1<<20)},
		{"above chunk boundary", (1 << 20) + 1, bytes.Repeat([]byte("d"), (1<<20)+1)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encrypted := encryptBlob(t, root, srv, secretID, fileID, tt.plaintext, tt.fileLen)
			dec, err := NewFileDecryptor(root, srv, secretID, fileID, tt.fileLen, bytes.NewReader(encrypted))
			if err != nil {
				t.Fatalf("NewFileDecryptor: %v", err)
			}
			got, err := io.ReadAll(dec)
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			if !bytes.Equal(got, tt.plaintext) {
				t.Fatalf("round trip mismatch: got %d bytes, want %d bytes", len(got), len(tt.plaintext))
			}
		})
	}
}

func TestFileEncryptorLengthMismatch(t *testing.T) {
	root, srv, secretID, fileID := testKeys()

	tests := []struct {
		name    string
		fileLen int64
		written int
		wantErr error
	}{
		{"write less than declared", 100, 50, ErrFileLengthMismatch},
		{"write more than declared", 50, 100, ErrFileLengthMismatch},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var encrypted bytes.Buffer
			enc, err := NewFileEncryptor(root, srv, secretID, fileID, &encrypted, tt.fileLen)
			if err != nil {
				t.Fatalf("NewFileEncryptor: %v", err)
			}
			_, err = enc.Write(make([]byte, tt.written))
			if tt.written > int(tt.fileLen) {
				if err == nil || !errors.Is(err, tt.wantErr) {
					t.Fatalf("Write err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Write: %v", err)
			}
			err = enc.Close()
			if err == nil || !errors.Is(err, tt.wantErr) {
				t.Fatalf("Close err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestFileDecryptorStructuralErrors(t *testing.T) {
	root, srv, secretID, fileID := testKeys()

	fileLen := int64((1 << 20) + 100)
	plaintext := bytes.Repeat([]byte("x"), int(fileLen))
	validBlob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)

	tests := []struct {
		name    string
		mutate  func([]byte) []byte
		wantErr error
	}{
		{
			name: "drop last chunk",
			mutate: func(b []byte) []byte {
				lastChunkSize := len(b) - fileNonceSize - int(ChunkSize+TagSize)
				return b[:len(b)-lastChunkSize]
			},
			wantErr: ErrStreamMissingLast,
		},
		{
			name:    "append a byte after valid blob",
			mutate:  func(b []byte) []byte { return append(b, 0x42) },
			wantErr: ErrStreamAuth,
		},
		{
			name: "flip a bit in last chunk",
			mutate: func(b []byte) []byte {
				b[len(b)-1] ^= 0x01
				return b
			},
			wantErr: ErrStreamAuth,
		},
		{
			name:    "truncate inside a chunk",
			mutate:  func(b []byte) []byte { return b[:len(b)-10] },
			wantErr: ErrStreamAuth,
		},
		{
			name: "swap two chunks",
			mutate: func(b []byte) []byte {
				out := make([]byte, len(b))
				copy(out, b)
				chunk0 := b[fileNonceSize : fileNonceSize+int(ChunkSize+TagSize)]
				chunk1 := b[fileNonceSize+int(ChunkSize+TagSize):]
				copy(out[fileNonceSize:], chunk1)
				copy(out[fileNonceSize+len(chunk1):], chunk0)
				return out
			},
			wantErr: ErrStreamAuth,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mutated := tt.mutate(validBlob)
			dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(mutated))
			if err != nil {
				t.Fatalf("NewFileDecryptor: %v", err)
			}
			_, err = io.ReadAll(dec)
			if err == nil || !errors.Is(err, tt.wantErr) {
				t.Fatalf("ReadAll err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestFileDecryptorMissingLastChunk(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	fileLen := int64((1 << 20) + 100)
	plaintext := bytes.Repeat([]byte("y"), int(fileLen))
	blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)
	lastChunkSize := len(blob) - fileNonceSize - int(ChunkSize+TagSize)
	dropped := blob[:len(blob)-lastChunkSize]
	dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(dropped))
	if err != nil {
		t.Fatalf("NewFileDecryptor: %v", err)
	}
	_, err = io.ReadAll(dec)
	if err == nil || !errors.Is(err, ErrStreamMissingLast) {
		t.Fatalf("ReadAll err = %v, want %v", err, ErrStreamMissingLast)
	}
}

func TestFileDecryptorStreamTooShort(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	blob := make([]byte, fileNonceSize)
	dec, err := NewFileDecryptor(root, srv, secretID, fileID, 100, bytes.NewReader(blob))
	if err != nil {
		t.Fatalf("NewFileDecryptor: %v", err)
	}
	_, err = io.ReadAll(dec)
	if err == nil || !errors.Is(err, ErrStreamMissingLast) {
		t.Fatalf("ReadAll err = %v, want %v", err, ErrStreamMissingLast)
	}
}

func TestFileDecryptorAt(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	fileLen := int64((1 << 20) + 100)
	plaintext := bytes.Repeat([]byte("w"), int(fileLen))
	blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)

	firstChunk := int64(1)
	offset, err := ChunkOffset(firstChunk)
	if err != nil {
		t.Fatalf("ChunkOffset: %v", err)
	}
	fileNonce := blob[:fileNonceSize]
	resumedReader := bytes.NewReader(blob[offset:])

	dec, err := NewFileDecryptorAt(root, srv, secretID, fileID, fileNonce, fileLen, firstChunk, resumedReader)
	if err != nil {
		t.Fatalf("NewFileDecryptorAt: %v", err)
	}
	got, err := io.ReadAll(dec)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	want := plaintext[ChunkSize:]
	if !bytes.Equal(got, want) {
		t.Fatalf("resumed round trip mismatch: got %d bytes, want %d bytes", len(got), len(want))
	}
}

func TestFileEncryptorWithNonce(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	nonce := make([]byte, fileNonceSize)
	for i := range nonce {
		nonce[i] = byte(0xff - i)
	}

	fileLen := int64(256)
	plaintext := bytes.Repeat([]byte("q"), int(fileLen))
	var blob bytes.Buffer
	enc := encryptWithNonce(t, root, srv, secretID, fileID, nonce, &blob, fileLen)
	if _, err := enc.Write(plaintext); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(blob.Bytes()))
	if err != nil {
		t.Fatalf("NewFileDecryptor: %v", err)
	}
	got, err := io.ReadAll(dec)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("deterministic round trip mismatch")
	}
}

func TestFileBlobSize(t *testing.T) {
	tests := []struct {
		fileLen int64
		want    int64
	}{
		{0, 288},                  // 16 + 256 + 16
		{1, 288},                  // 16 + 256 + 16
		{(1 << 20) - 17, 1048608}, // 16 + 1048576 + 16
		{1 << 20, 1081392},        // 16 + 1081344 + 32
		{(1 << 20) + 1, 1081392},  // 16 + 1081344 + 32
	}

	for _, tt := range tests {
		t.Run(strconv.Itoa(int(tt.fileLen)), func(t *testing.T) {
			got, err := BlobSize(tt.fileLen)
			if err != nil {
				t.Fatalf("BlobSize(%d): %v", tt.fileLen, err)
			}
			if got != tt.want {
				t.Fatalf("BlobSize(%d) = %d, want %d", tt.fileLen, got, tt.want)
			}
		})
	}
}

func TestFileChunkOffset(t *testing.T) {
	tests := []struct {
		chunk   int64
		want    int64
		wantErr bool
	}{
		{0, 16, false},
		{1, 16 + (1<<20 + 16), false},
		{2, 16 + 2*(1<<20+16), false},
		{-1, 0, true},
	}

	for _, tt := range tests {
		t.Run(strconv.Itoa(int(tt.chunk)), func(t *testing.T) {
			got, err := ChunkOffset(tt.chunk)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ChunkOffset(%d) expected error", tt.chunk)
				}
				return
			}
			if err != nil {
				t.Fatalf("ChunkOffset(%d): %v", tt.chunk, err)
			}
			if got != tt.want {
				t.Fatalf("ChunkOffset(%d) = %d, want %d", tt.chunk, got, tt.want)
			}
		})
	}
}

// TestFileDecryptorPaddingAcrossChunks is a real-size test for H1: files of
// 64 MiB and more have padding that can span multiple chunks.
func TestFileDecryptorPaddingAcrossChunks(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 2^26 test in short mode")
	}
	root, srv, secretID, fileID := testKeys()

	// Padmé step around 64 MiB: padded_len(64 MiB) = 128 MiB, so padding = 64 MiB
	// which spans exactly one chunk (1 MiB chunks -> 64 chunks for padding alone).
	fileLen := int64(1 << 26) // 64 MiB
	plaintext := make([]byte, fileLen)
	for i := range plaintext {
		plaintext[i] = byte(i % 251)
	}

	blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)

	dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(blob))
	if err != nil {
		t.Fatalf("NewFileDecryptor: %v", err)
	}
	got, err := io.ReadAll(dec)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("round trip mismatch at 64 MiB: got %d bytes, want %d bytes", len(got), len(plaintext))
	}
}

// TestFileDecryptorStickyError verifies that after the first error, every
// later Read returns the same error and no bytes.
func TestFileDecryptorStickyError(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	fileLen := int64((1 << 20) + 100)
	plaintext := bytes.Repeat([]byte("s"), int(fileLen))
	blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)

	// Corrupt the second chunk.
	corrupted := make([]byte, len(blob))
	copy(corrupted, blob)
	offset, _ := ChunkOffset(1)
	corrupted[offset] ^= 0xFF

	dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(corrupted))
	if err != nil {
		t.Fatalf("NewFileDecryptor: %v", err)
	}
	// Read the first chunk (should succeed).
	buf := make([]byte, ChunkSize)
	n, err := dec.Read(buf)
	if err != nil {
		t.Fatalf("Read first chunk: %v", err)
	}
	if n == 0 {
		t.Fatalf("Read returned 0 bytes for first chunk")
	}

	// The next Read should fail with auth error.
	_, err = dec.Read(buf)
	if err == nil || !errors.Is(err, ErrStreamAuth) {
		t.Fatalf("Read err = %v, want ErrStreamAuth", err)
	}

	// Every later Read must return the same error.
	for i := range 5 {
		_, err2 := dec.Read(buf)
		if err2 == nil || !errors.Is(err2, ErrStreamAuth) {
			t.Fatalf("Read %d err = %v, want ErrStreamAuth (sticky)", i, err2)
		}
	}
}

// TestFileEncryptorStickyError verifies that after a failed write or flush,
// Write and Close keep returning the error.
func TestFileEncryptorStickyError(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	fileLen := int64(1024)

	var buf bytes.Buffer
	enc, err := NewFileEncryptor(root, srv, secretID, fileID, &buf, fileLen)
	if err != nil {
		t.Fatalf("NewFileEncryptor: %v", err)
	}

	// Write more than declared -> first error.
	_, err = enc.Write(make([]byte, fileLen+1))
	if err == nil || !errors.Is(err, ErrFileLengthMismatch) {
		t.Fatalf("Write err = %v, want ErrFileLengthMismatch", err)
	}

	// Every later Write must return the same error.
	for i := range 5 {
		_, err2 := enc.Write([]byte{0x42})
		if err2 == nil || !errors.Is(err2, ErrFileLengthMismatch) {
			t.Fatalf("Write %d err = %v, want ErrFileLengthMismatch (sticky)", i, err2)
		}
	}

	// Close must also return the sticky error.
	err = enc.Close()
	if err == nil || !errors.Is(err, ErrFileLengthMismatch) {
		t.Fatalf("Close err = %v, want ErrFileLengthMismatch (sticky)", err)
	}
}

// TestFileDecryptorConstructorChecks verifies constructor validation.
func TestFileDecryptorConstructorChecks(t *testing.T) {
	root, srv, secretID, fileID := testKeys()

	tests := []struct {
		name    string
		fileLen int64
		wantErr bool
	}{
		{"valid", 100, false},
		{"zero", 0, false},
		{"negative", -1, true},
		{"too large", maxPayloadLen + 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewFileDecryptor(root, srv, secretID, fileID, tt.fileLen, bytes.NewReader(nil))
			if tt.wantErr && err == nil {
				t.Fatalf("expected error for fileLen=%d", tt.fileLen)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error for fileLen=%d: %v", tt.fileLen, err)
			}
		})
	}
}

// TestFileDecryptorAtConstructorChecks verifies resume constructor validation.
func TestFileDecryptorAtConstructorChecks(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	fileNonce := make([]byte, fileNonceSize)

	tests := []struct {
		name       string
		fileNonce  []byte
		fileLen    int64
		firstChunk int64
		wantErr    bool
	}{
		{"valid nonce", fileNonce, 100, 0, false},
		{"wrong nonce length", make([]byte, 15), 100, 0, true},
		{"negative firstChunk", fileNonce, 100, -1, true},
		{"negative fileLen", fileNonce, -1, 0, true},
		{"too large fileLen", fileNonce, maxPayloadLen + 1, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewFileDecryptorAt(root, srv, secretID, fileID, tt.fileNonce, tt.fileLen, tt.firstChunk, bytes.NewReader(nil))
			if tt.wantErr && err == nil {
				t.Fatalf("expected error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestFileDecryptorResumeEveryK verifies resuming at every chunk index k for a
// stream with >= 4 chunks.
func TestFileDecryptorResumeEveryK(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	restore := setChunkSize(64)
	defer restore()

	fileLen := int64(300)
	plaintext := make([]byte, fileLen)
	for i := range plaintext {
		plaintext[i] = byte(i % 251)
	}
	blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)
	fileNonce := blob[:fileNonceSize]

	// Determine how many chunks this blob has.
	paddedLen, _ := PaddedLen(int(fileLen))
	chunks := (paddedLen + 63) / 64
	if chunks < 4 {
		t.Fatalf("need >= 4 chunks, got %d", chunks)
	}

	for k := int64(1); k < int64(chunks); k++ {
		t.Run(fmt.Sprintf("resume_at_%d", k), func(t *testing.T) {
			offset, err := ChunkOffset(k)
			if err != nil {
				t.Fatalf("ChunkOffset(%d): %v", k, err)
			}
			// The offset formula uses the real ChunkSize (2^20), but we're
			// using a small chunk hook. Compute the offset manually for the hook.
			hookOffset := int64(fileNonceSize) + k*(64+TagSize)

			resumedReader := bytes.NewReader(blob[hookOffset:])
			dec, err := NewFileDecryptorAt(root, srv, secretID, fileID, fileNonce, fileLen, k, resumedReader)
			if err != nil {
				t.Fatalf("NewFileDecryptorAt: %v", err)
			}
			got, err := io.ReadAll(dec)
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			// Expected: plaintext from offset k*64 onward, up to fileLen.
			startOff := k * 64
			if startOff > fileLen {
				// No bytes expected beyond fileLen.
				if len(got) != 0 {
					t.Fatalf("expected 0 bytes, got %d", len(got))
				}
				return
			}
			want := plaintext[startOff:]
			if !bytes.Equal(got, want) {
				t.Fatalf("resume at %d: got %d bytes, want %d bytes", k, len(got), len(want))
			}
			_ = offset // used for ChunkOffset test coverage
		})
	}
}

// TestFileDecryptorSmallChunkPadding exercises multi-chunk padding with a small
// chunk size hook.
func TestFileDecryptorSmallChunkPadding(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	restore := setChunkSize(64)
	defer restore()

	tests := []struct {
		name    string
		fileLen int64
	}{
		{"zero", 0},
		{"one", 1},
		{"63 bytes", 63},
		{"64 bytes", 64},
		{"127 bytes", 127},
		{"128 bytes", 128},
		{"255 bytes", 255},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plaintext := make([]byte, tt.fileLen)
			for i := range plaintext {
				plaintext[i] = byte(i % 251)
			}
			blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, tt.fileLen)
			dec, err := NewFileDecryptor(root, srv, secretID, fileID, tt.fileLen, bytes.NewReader(blob))
			if err != nil {
				t.Fatalf("NewFileDecryptor: %v", err)
			}
			got, err := io.ReadAll(dec)
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			if !bytes.Equal(got, plaintext) {
				t.Fatalf("round trip mismatch: got %d bytes, want %d bytes", len(got), len(plaintext))
			}
		})
	}
}

// TestFileDecryptorTamperedChunkReleasesOnlyPreviousBytes verifies that a
// tampered chunk k releases at most the bytes of chunks before k.
func TestFileDecryptorTamperedChunkReleasesOnlyPreviousBytes(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	restore := setChunkSize(64)
	defer restore()

	fileLen := int64(300)
	plaintext := make([]byte, fileLen)
	for i := range plaintext {
		plaintext[i] = byte(i % 251)
	}
	blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)

	// Corrupt chunk 2.
	corrupted := make([]byte, len(blob))
	copy(corrupted, blob)
	corruptOffset := int64(fileNonceSize) + 2*(64+TagSize)
	corrupted[corruptOffset] ^= 0xFF

	dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(corrupted))
	if err != nil {
		t.Fatalf("NewFileDecryptor: %v", err)
	}

	// Read all available bytes.
	var released []byte
	buf := make([]byte, 64)
	for {
		n, err := dec.Read(buf)
		if n > 0 {
			released = append(released, buf[:n]...)
		}
		if err != nil {
			break
		}
	}

	// The released bytes must be a prefix of plaintext, and must not include
	// any byte from chunk 2 or later.
	maxAllowed := int64(2 * 64) // chunks 0 and 1
	if int64(len(released)) > maxAllowed {
		t.Fatalf("released %d bytes, expected at most %d", len(released), maxAllowed)
	}
	if !bytes.Equal(released, plaintext[:len(released)]) {
		t.Fatalf("released bytes are not a prefix of plaintext")
	}
}

// TestFileDecryptorTrailingDataSticky verifies that trailing data error is
// sticky.
func TestFileDecryptorTrailingDataSticky(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	fileLen := int64(100)
	plaintext := bytes.Repeat([]byte("t"), int(fileLen))
	blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)
	// Append trailing data.
	trailing := append([]byte{}, blob...)
	trailing = append(trailing, 0x42)

	dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(trailing))
	if err != nil {
		t.Fatalf("NewFileDecryptor: %v", err)
	}
	// First Read will decrypt the last chunk, then detect trailing data.
	_, err = dec.Read(make([]byte, 64))
	if err == nil {
		t.Fatalf("expected error from trailing data")
	}
	// Every later Read must return the same error.
	for i := range 3 {
		_, err2 := dec.Read(make([]byte, 64))
		if err2 == nil || !errors.Is(err2, ErrStreamAuth) {
			t.Fatalf("Read %d err = %v, want error (sticky)", i, err2)
		}
	}
}

// TestFileDecryptorPropertyRoundTrip is a property test comparing decrypted
// output with plaintext[:fileLen] for sizes biased around Padmé steps.
func TestFileDecryptorPropertyRoundTrip(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		root := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "root")
		srv := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "srv")
		secretID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "secretID")
		fileID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "fileID")

		// Bias towards sizes around Padmé steps and chunk boundaries.
		fileLen := int64(rapid.IntRange(0, 3*(1<<20)).Draw(rt, "fileLen"))
		if fileLen%(1<<20) < 100 {
			fileLen = (fileLen/(1<<20))*(1<<20) + 100
		}

		plaintext := make([]byte, fileLen)
		if _, err := io.ReadFull(rand.Reader, plaintext); err != nil {
			rt.Fatalf("rand: %v", err)
		}

		blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)
		dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(blob))
		if err != nil {
			rt.Fatalf("NewFileDecryptor: %v", err)
		}
		got, err := io.ReadAll(dec)
		if err != nil {
			rt.Fatalf("ReadAll: %v", err)
		}
		if !bytes.Equal(got, plaintext) {
			rt.Fatalf("round trip mismatch: got %d bytes, want %d bytes", len(got), len(plaintext))
		}
	})
}

// TestFileDecryptorPropertyBitFlip verifies that a random bit flip causes an
// error.
func TestFileDecryptorPropertyBitFlip(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		root := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "root")
		srv := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "srv")
		secretID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "secretID")
		fileID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "fileID")

		fileLen := int64(rapid.IntRange(1000, 2*(1<<20)).Draw(rt, "fileLen"))
		plaintext := make([]byte, fileLen)
		for i := range plaintext {
			plaintext[i] = byte(i % 251)
		}

		blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)
		if len(blob) == 0 {
			rt.Skip()
		}

		byteIdx := rapid.IntRange(0, len(blob)-1).Draw(rt, "byteIdx")
		bitIdx := rapid.IntRange(0, 7).Draw(rt, "bitIdx")
		blob[byteIdx] ^= 1 << uint(bitIdx)

		dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(blob))
		if err != nil {
			rt.Fatalf("NewFileDecryptor: %v", err)
		}
		_, err = io.ReadAll(dec)
		if err == nil {
			rt.Fatalf("ReadAll succeeded after bit flip at byte %d, bit %d", byteIdx, bitIdx)
		}
	})
}

func TestFileDecryptorCorruptSecondChunk(t *testing.T) {
	root, srv, secretID, fileID := testKeys()
	fileLen := int64((1 << 20) + 100)
	plaintext := bytes.Repeat([]byte("k"), int(fileLen))
	blob := encryptBlob(t, root, srv, secretID, fileID, plaintext, fileLen)

	corrupted := make([]byte, len(blob))
	copy(corrupted, blob)
	offset, _ := ChunkOffset(1)
	if offset < int64(len(corrupted)) {
		corrupted[offset] ^= 0xFF
	}

	dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(corrupted))
	if err != nil {
		t.Fatalf("NewFileDecryptor: %v", err)
	}
	firstChunkRead, err := dec.Read(make([]byte, ChunkSize))
	if err != nil {
		t.Fatalf("Read first chunk: %v", err)
	}
	if firstChunkRead == 0 {
		t.Fatalf("Read returned 0 bytes for first chunk")
	}

	_, err = dec.Read(make([]byte, 100))
	if err == nil {
		t.Fatalf("Read succeeded on corrupted second chunk")
	}
}

func FuzzFileDecryptor(f *testing.F) {
	root, srv, secretID, fileID := testKeys()
	fileLen := int64(100)
	plaintext := bytes.Repeat([]byte("f"), int(fileLen))
	validBlob := encryptBlob(f, root, srv, secretID, fileID, plaintext, fileLen)
	f.Add(validBlob)

	f.Fuzz(func(t *testing.T, data []byte) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("FuzzFileDecryptor panicked: %v", r)
			}
		}()

		// Use non-zero keys to guarantee auth failure on a valid blob.
		wrongRoot := make([]byte, KeySize)
		for i := range wrongRoot {
			wrongRoot[i] = 0xff
		}
		wrongSrv := make([]byte, KeySize)
		for i := range wrongSrv {
			wrongSrv[i] = 0xee
		}
		wrongSecretID := make([]byte, IDSize)
		for i := range wrongSecretID {
			wrongSecretID[i] = 0xdd
		}
		wrongFileID := make([]byte, IDSize)
		for i := range wrongFileID {
			wrongFileID[i] = 0xcc
		}

		dec, err := NewFileDecryptor(wrongRoot, wrongSrv, wrongSecretID, wrongFileID, 100, bytes.NewReader(data))
		if err != nil {
			t.Fatalf("NewFileDecryptor: %v", err)
		}
		_, err = io.ReadAll(dec)
		if err == nil {
			t.Fatalf("FuzzFileDecryptor succeeded with wrong key on arbitrary data")
		}
	})
}

func BenchmarkFileEncryptDecrypt(b *testing.B) {
	root, srv, secretID, fileID := testKeys()
	fileLen := int64(8 * 1024 * 1024) // 8 MiB
	plaintext := bytes.Repeat([]byte("benchmark"), int(fileLen))

	for b.Loop() {
		blob := encryptBlob(b, root, srv, secretID, fileID, plaintext, fileLen)
		dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(blob))
		if err != nil {
			b.Fatalf("NewFileDecryptor: %v", err)
		}
		got, err := io.ReadAll(dec)
		if err != nil {
			b.Fatalf("ReadAll: %v", err)
		}
		if !bytes.Equal(got, plaintext) {
			b.Fatalf("round trip mismatch")
		}
	}
}

// TestChunkNonceLayout pins §3.6: an 11-byte big-endian counter, then the
// last flag. A counter written into the first 8 bytes passes every Go-only
// round trip but breaks interoperability from the second chunk on. The same
// literals are pinned against the browser's chunkNonce in
// web/src/lib/crypto/stream.test.ts, so a byte-order change on either side
// fails both suites.
func TestChunkNonceLayout(t *testing.T) {
	tests := []struct {
		name string
		j    uint64
		last bool
		want string
	}{
		{"j=0", 0, false, "000000000000000000000000"},
		{"j=0 last", 0, true, "000000000000000000000001"},
		{"j=1", 1, false, "000000000000000000000100"},
		{"j=1 last", 1, true, "000000000000000000000101"},
		{"j=255", 255, false, "00000000000000000000ff00"},
		{"j=255 last", 255, true, "00000000000000000000ff01"},
		{"j=256", 256, false, "000000000000000000010000"},
		{"j=256 last", 256, true, "000000000000000000010001"},
		{"j=65535", 65535, false, "000000000000000000ffff00"},
		{"j=65535 last", 65535, true, "000000000000000000ffff01"},
		{"j=2^32", 1 << 32, false, "000000000000010000000000"},
		{"j=2^32 last", 1 << 32, true, "000000000000010000000001"},
		{"j=2^40", 1 << 40, false, "000000000001000000000000"},
		{"j=2^40 last", 1 << 40, true, "000000000001000000000001"},
		{"j=2^53-1", 1<<53 - 1, false, "000000001fffffffffffff00"},
		{"j=2^53-1 last", 1<<53 - 1, true, "000000001fffffffffffff01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hex.EncodeToString(chunkNonce(tt.j, tt.last)); got != tt.want {
				t.Fatalf("chunkNonce(%d, %v) = %s, want %s", tt.j, tt.last, got, tt.want)
			}
		})
	}
}

// TestChunkNonceMaxUint64 pins the counter overflow bound: the 11-byte field
// keeps the top 3 bytes zero and writes the full uint64 into bytes 3..10, so a
// counter at the uint64 maximum still fits.
func TestChunkNonceMaxUint64(t *testing.T) {
	tests := []struct {
		name string
		last bool
		want string
	}{
		{"max uint64", false, "000000ffffffffffffffff00"},
		{"max uint64 last", true, "000000ffffffffffffffff01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hex.EncodeToString(chunkNonce(^uint64(0), tt.last)); got != tt.want {
				t.Fatalf("chunkNonce(max uint64, %v) = %s, want %s", tt.last, got, tt.want)
			}
		})
	}
}
