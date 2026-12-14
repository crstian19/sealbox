package suite1

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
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

	// Corrupt the first byte of the second chunk: the nonce header, then one
	// full chunk of ciphertext plus its tag.
	corrupted := make([]byte, len(blob))
	copy(corrupted, blob)
	corrupted[int64(fileNonceSize)+ChunkSize+TagSize] ^= 0xFF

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
	// The first byte of the second chunk: the 16-byte nonce header, then one
	// full chunk of ciphertext plus its tag.
	corrupted[int64(fileNonceSize)+ChunkSize+TagSize] ^= 0xFF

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

// fuzzChunkSizes are the chunk sizes the file-decryptor target picks from.
// The chunk size is a package hook, so a small one puts the multi-chunk rules
// of §3.6 in reach of every exec — the chunk arithmetic, the short last chunk,
// padding that crosses a chunk boundary — while keeping one exec cheap. It is
// the same code at every size, and TestFileDecryptorCorruptSecondChunk pins
// the production 1 MiB layout.
var fuzzChunkSizes = [...]int64{64, 96, 128, 192, 256}

// fuzzMutationNames names the mutation of each kind, for failure messages.
var fuzzMutationNames = [...]string{"none", "bit flip", "cut", "reorder", "extend", "overwrite"}

// fuzzPick returns data[i%len(data)], or 0 for an empty input: every field the
// target reads has a default, so a short corpus entry cannot panic it.
func fuzzPick(data []byte, i int) byte {
	if len(data) == 0 {
		return 0
	}
	return data[i%len(data)]
}

// fuzzFileLen derives the declared plaintext length from the input. It starts
// at the marker offset the input picks and walks forward until the padded
// length spans at least two chunks and does not end on a chunk boundary, so
// nearly every exec carries several full chunks plus a short last one (§3.6).
// When the walk stops at once, because the 256-byte Padmé floor already leaves
// a short last chunk, the 0x80 marker sits inside the stream and the zeros
// after it cross chunk boundaries, which is the other half of §3.4.
func fuzzFileLen(seed byte, size int64) int64 {
	fileLen := int64(seed) % size
	for range 8 {
		padded, err := PaddedLen(int(fileLen))
		if err != nil {
			return fileLen
		}
		chunks, err := chunkCount(fileLen, size)
		if err != nil {
			return fileLen
		}
		if chunks >= 2 && int64(padded)%size != 0 {
			return fileLen
		}
		if chunks < 2 {
			fileLen += size
			continue
		}
		// The padded length is a whole number of chunks: jump to the end of the
		// bucket, which is the next one, so the walk leaves the boundary instead
		// of landing on the next multiple.
		fileLen = int64(padded)
	}
	return fileLen
}

// fuzzPlaintext is the plaintext the target declares and encrypts. It depends
// only on the input, so a failing entry reproduces byte for byte.
func fuzzPlaintext(fileLen int64, seed byte) []byte {
	plaintext := make([]byte, fileLen)
	b := seed
	for i := range plaintext {
		plaintext[i] = b
		b = b*33 + 7
	}
	return plaintext
}

// fuzzMutate applies one structural mutation to a valid blob. The kind and its
// position come from the input, so the fuzzer walks the flip, cut, reorder,
// extend and overwrite shapes of §3.6.
func fuzzMutate(kind byte, data, blob []byte, size int64, chunks int) []byte {
	out := append([]byte(nil), blob...)
	switch int(kind) % len(fuzzMutationNames) {
	case 0:
		return out
	case 1: // flip one bit, header and tags included
		pos := int(fuzzPick(data, 3)) % len(out)
		out[pos] ^= 1 << (fuzzPick(data, 4) % 8)
	case 2: // cut, from the empty blob to the whole one
		out = out[:int(fuzzPick(data, 3))%(len(out)+1)]
	case 3: // reorder: move one chunk body to another chunk position
		return fuzzReorder(data, blob, size, chunks)
	case 4: // extend with trailing bytes
		for i := 0; i < 1+int(fuzzPick(data, 3))%int(size); i++ {
			out = append(out, fuzzPick(data, 5+i))
		}
	case 5: // overwrite a run with input bytes
		pos := int(fuzzPick(data, 3)) % len(out)
		for i := 0; i < int(fuzzPick(data, 4)) && pos+i < len(out); i++ {
			out[pos+i] = fuzzPick(data, 5+i)
		}
	}
	return out
}

// fuzzDeclared derives the length the decryptor is told the file has. The
// declared length comes from the manifest and not from the blob, so a stream
// can be authentic and still be opened with a length that does not match it
// (§3.4). The input leaves it alone about a third of the time.
func fuzzDeclared(data []byte, fileLen int64) int64 {
	delta := int64(fuzzPick(data, 7))
	switch int(fuzzPick(data, 6)) % 3 {
	case 1:
		return fileLen + delta
	case 2:
		return max(fileLen-delta, 0)
	}
	return fileLen
}

// fuzzReorder rebuilds the blob with one chunk body moved to another chunk
// position. The 16-byte file nonce stays first and the length is unchanged, so
// the stream still parses as chunks and has to fail on the chunk counter and
// tag rather than on the length checks.
func fuzzReorder(data, blob []byte, size int64, chunks int) []byte {
	if chunks < 2 {
		return blob
	}
	from := int(fuzzPick(data, 3)) % chunks
	to := int(fuzzPick(data, 4)) % chunks
	offsets := make([]int, chunks+1)
	offsets[0] = fileNonceSize
	for j := 1; j < chunks; j++ {
		offsets[j] = offsets[j-1] + int(size) + TagSize
	}
	offsets[chunks] = len(blob)
	if offsets[chunks-1] > len(blob) {
		return blob
	}

	order := make([]int, 0, chunks)
	for j := range chunks {
		if j != from {
			order = append(order, j)
		}
	}
	at := min(to, len(order))
	order = append(order[:at], append([]int{from}, order[at:]...)...)

	out := append(make([]byte, 0, len(blob)), blob[:fileNonceSize]...)
	for _, j := range order {
		out = append(out, blob[offsets[j]:offsets[j+1]]...)
	}
	return out
}

// FuzzFileDecryptor hammers the STREAM decryptor with blobs it builds from the
// input: the chunk size, the declared length and one structural mutation all
// come from the fuzz data, so every exec carries several full chunks plus a
// short last one (§3.6). Decryption must return the exact plaintext or fail —
// never a wrong plaintext, never a byte of a chunk that did not authenticate,
// never a panic — and a wrong key must never release a byte.
func FuzzFileDecryptor(f *testing.F) {
	root, srv, secretID, fileID := testKeys()
	wrongRoot := bytes.Repeat([]byte{0xff}, KeySize)
	wrongSrv := bytes.Repeat([]byte{0xee}, KeySize)
	wrongSecretID := bytes.Repeat([]byte{0xdd}, IDSize)
	wrongFileID := bytes.Repeat([]byte{0xcc}, IDSize)

	// Seeds: an empty input (every field at its default, which already builds a
	// multi-chunk blob), one per mutation kind, two where the declared length
	// disagrees with the blob, and two boundary shapes (§3.4, §3.6): a file one
	// byte over the chunk size, whose first chunk is exactly full and whose
	// marker and padding open the second one, and one where the 0x80 marker is
	// the last byte of its chunk and the padding zeros cross the next boundary.
	f.Add([]byte{})
	f.Add([]byte{0, 40, 0, 1})
	f.Add([]byte{1, 90, 0, 7})
	f.Add([]byte{2, 11, 0, 3})
	f.Add([]byte{4, 250, 0, 5})
	f.Add([]byte{0, 40, 1, 12})
	f.Add([]byte{0, 40, 2, 30})
	f.Add([]byte{1, 90, 2, 100})
	f.Add([]byte{2, 11, 3, 4, 9})
	f.Add([]byte{3, 150, 3, 1, 0})
	f.Add([]byte{0, 40, 4, 6, 2, 200})
	f.Add([]byte{4, 250, 5, 12, 33, 1, 2, 3})
	f.Add([]byte{0, 40, 0, 1, 0, 0, 1, 5})
	f.Add([]byte{0, 40, 0, 1, 0, 0, 2, 3})
	// 256-byte chunks with a 257-byte file: one full chunk plus a second one
	// that opens with the last plaintext byte, the marker and the zeros.
	f.Add([]byte{4, 1, 0, 0, 0, 0, 0})
	// 96-byte chunks with a 95-byte file: the marker closes chunk 0 and the
	// padding zeros fill chunks 1 and 2.
	f.Add([]byte{1, 95, 0, 0, 0, 0, 0})

	f.Fuzz(func(t *testing.T, data []byte) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("FuzzFileDecryptor panicked: %v", r)
			}
		}()

		size := fuzzChunkSizes[int(fuzzPick(data, 0))%len(fuzzChunkSizes)]
		restore := setChunkSize(size)
		defer restore()

		fileLen := fuzzFileLen(fuzzPick(data, 1), size)
		chunks, err := chunkCount(fileLen, size)
		if err != nil {
			t.Fatalf("chunkCount(%d, %d): %v", fileLen, size, err)
		}
		plaintext := fuzzPlaintext(fileLen, fuzzPick(data, 1))

		// A deterministic file nonce keeps a failing entry reproducible.
		nonce := make([]byte, fileNonceSize)
		for i := range nonce {
			nonce[i] = fuzzPick(data, i+3) ^ byte(i)
		}
		var buf bytes.Buffer
		enc := encryptWithNonce(t, root, srv, secretID, fileID, nonce, &buf, fileLen)
		if _, err := enc.Write(plaintext); err != nil {
			t.Fatalf("Write: %v", err)
		}
		if err := enc.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		kind := int(fuzzPick(data, 2)) % len(fuzzMutationNames)
		mutated := fuzzMutate(fuzzPick(data, 2), data, buf.Bytes(), size, int(chunks))

		// The declared length is the manifest's claim, so it is checked on the
		// blob the encryptor produced: a length that does not match the padding
		// must be rejected, and a length that does must return exactly that many
		// authentic bytes (§3.4, §3.6).
		declared := fuzzDeclared(data, fileLen)
		if declared != fileLen {
			paddedStream, err := Pad(plaintext)
			if err != nil {
				t.Fatalf("Pad: %v", err)
			}
			dec, err := NewFileDecryptor(root, srv, secretID, fileID, declared, bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("NewFileDecryptor with declared length %d: %v", declared, err)
			}
			got, err := io.ReadAll(dec)
			if err == nil {
				if int64(len(got)) != declared || !bytes.HasPrefix(plaintext, got) {
					t.Fatalf("declared length %d for a %d-byte file was accepted with %d bytes",
						declared, fileLen, len(got))
				}
			} else if !bytes.HasPrefix(paddedStream, got) {
				t.Fatalf("declared length %d: released %d bytes outside the padded stream", declared, len(got))
			}
		}

		// Wrong key material must fail authentication on the first chunk and
		// release nothing, whatever the mutation did (§3.6).
		wrong, err := NewFileDecryptor(wrongRoot, wrongSrv, wrongSecretID, wrongFileID, fileLen, bytes.NewReader(mutated))
		if err != nil {
			t.Fatalf("NewFileDecryptor with wrong keys: %v", err)
		}
		leaked, readErr := io.ReadAll(wrong)
		if readErr == nil || len(leaked) != 0 {
			t.Fatalf("decryption with the wrong key returned %d bytes and %v", len(leaked), readErr)
		}

		dec, err := NewFileDecryptor(root, srv, secretID, fileID, fileLen, bytes.NewReader(mutated))
		if err != nil {
			t.Fatalf("NewFileDecryptor: %v", err)
		}
		got, err := io.ReadAll(dec)
		if err == nil {
			if !bytes.Equal(got, plaintext) {
				t.Fatalf("%s: decryption succeeded with %d bytes, want the %d plaintext bytes",
					fuzzMutationNames[kind], len(got), len(plaintext))
			}
			return
		}
		// An unmutated blob is the target's own ciphertext: rejecting it would
		// mean the multi-chunk path never works, which no mutated blob can show.
		if kind == 0 {
			t.Fatalf("the unmutated %d-chunk blob was rejected: %v", chunks, err)
		}
		// A rejection is always allowed, but the bytes handed out before it must
		// be authentic: §3.6 releases a chunk only once it verifies, so a failed
		// stream can only ever have released a prefix of the plaintext.
		if !bytes.HasPrefix(plaintext, got) {
			t.Fatalf("%s: decryption failed after releasing %d bytes that are not a prefix of the plaintext",
				fuzzMutationNames[kind], len(got))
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
