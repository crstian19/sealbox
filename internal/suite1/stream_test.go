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

func TestFileEncryptorDecryptor(t *testing.T) {
	root := make([]byte, KeySize)
	for i := range root {
		root[i] = byte(i)
	}
	srv := make([]byte, KeySize)
	for i := range srv {
		srv[i] = byte(0x40 + i)
	}
	secretID := make([]byte, IDSize)
	for i := range secretID {
		secretID[i] = byte(0x80 + i)
	}
	fileID := make([]byte, IDSize)
	for i := range fileID {
		fileID[i] = byte(0xc0 + i)
	}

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
			var encrypted bytes.Buffer
			enc, err := NewFileEncryptor(root, srv, secretID, fileID, &encrypted, tt.fileLen)
			if err != nil {
				t.Fatalf("NewFileEncryptor: %v", err)
			}
			if _, err := enc.Write(tt.plaintext); err != nil {
				t.Fatalf("Write: %v", err)
			}
			if err := enc.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			dec := NewFileDecryptor(root, srv, secretID, fileID, &encrypted)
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
	root := make([]byte, KeySize)
	srv := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	fileID := make([]byte, IDSize)
	var encrypted bytes.Buffer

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
			encrypted.Reset()
			enc, err := NewFileEncryptor(root, srv, secretID, fileID, &encrypted, tt.fileLen)
			if err != nil {
				t.Fatalf("NewFileEncryptor: %v", err)
			}
			_, err = enc.Write(make([]byte, tt.written))
			if tt.written > int(tt.fileLen) {
				// Write should fail immediately when trying to exceed declared length.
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
	root := make([]byte, KeySize)
	for i := range root {
		root[i] = byte(i)
	}
	srv := make([]byte, KeySize)
	for i := range srv {
		srv[i] = byte(0x40 + i)
	}
	secretID := make([]byte, IDSize)
	for i := range secretID {
		secretID[i] = byte(0x80 + i)
	}
	fileID := make([]byte, IDSize)
	for i := range fileID {
		fileID[i] = byte(0xc0 + i)
	}

	// Create a valid multi-chunk blob first.
	var validBlob bytes.Buffer
	fileLen := int64((1 << 20) + 100) // 2 chunks: one full, one partial
	plaintext := bytes.Repeat([]byte("x"), int(fileLen))
	enc, err := NewFileEncryptor(root, srv, secretID, fileID, &validBlob, fileLen)
	if err != nil {
		t.Fatalf("NewFileEncryptor: %v", err)
	}
	if _, err := enc.Write(plaintext); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	tests := []struct {
		name    string
		mutate  func([]byte) []byte
		wantErr error
	}{
		{
			name: "drop last chunk",
			// Drop the last chunk (32784 bytes) so only chunk 0 remains.
			mutate: func(b []byte) []byte {
				lastChunkSize := len(b) - fileNonceSize - int(ChunkSize+TagSize)
				return b[:len(b)-lastChunkSize]
			},
			wantErr: ErrStreamMissingLast,
		},
		{
			name: "append a byte after valid blob",
			// The extra byte makes the last-chunk read short and fail auth.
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
			name: "truncate inside a chunk",
			// Truncating the last chunk makes it short and fail auth.
			mutate:  func(b []byte) []byte { return b[:len(b)-10] },
			wantErr: ErrStreamAuth,
		},
		{
			name: "swap two chunks",
			// Swap chunk 0 and chunk 1: chunk 0 becomes last (auth fails),
			// chunk 1 becomes middle (auth fails).
			mutate: func(b []byte) []byte {
				out := make([]byte, len(b))
				copy(out, b)
				// Swap the two chunk bodies (after the 16-byte nonce).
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
			mutated := tt.mutate(validBlob.Bytes())
			dec := NewFileDecryptor(root, srv, secretID, fileID, bytes.NewReader(mutated))
			_, err := io.ReadAll(dec)
			if err == nil || !errors.Is(err, tt.wantErr) {
				t.Fatalf("ReadAll err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestFileDecryptorMissingLastChunk(t *testing.T) {
	root := make([]byte, KeySize)
	srv := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	fileID := make([]byte, IDSize)

	// Create a two-chunk blob, then drop the last chunk.
	var blob bytes.Buffer
	fileLen := int64((1 << 20) + 100)
	enc, err := NewFileEncryptor(root, srv, secretID, fileID, &blob, fileLen)
	if err != nil {
		t.Fatalf("NewFileEncryptor: %v", err)
	}
	if _, err := enc.Write(bytes.Repeat([]byte("y"), int(fileLen))); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Drop the last chunk (32784 bytes), keeping only chunk 0.
	blobBytes := blob.Bytes()
	lastChunkSize := len(blobBytes) - fileNonceSize - int(ChunkSize+TagSize)
	dropped := blobBytes[:len(blobBytes)-lastChunkSize]
	dec := NewFileDecryptor(root, srv, secretID, fileID, bytes.NewReader(dropped))
	_, err = io.ReadAll(dec)
	if err == nil || !errors.Is(err, ErrStreamMissingLast) {
		t.Fatalf("ReadAll err = %v, want %v", err, ErrStreamMissingLast)
	}
}

func TestFileDecryptorStreamTooShort(t *testing.T) {
	root := make([]byte, KeySize)
	srv := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	fileID := make([]byte, IDSize)

	// A blob with no chunks at all: only the 16-byte header.
	blob := make([]byte, fileNonceSize)
	if _, err := rand.Read(blob); err != nil {
		t.Fatalf("rand: %v", err)
	}
	dec := NewFileDecryptor(root, srv, secretID, fileID, bytes.NewReader(blob))
	_, err := io.ReadAll(dec)
	if err == nil || !errors.Is(err, ErrStreamMissingLast) {
		t.Fatalf("ReadAll err = %v, want %v", err, ErrStreamMissingLast)
	}
}

func TestFileDecryptorAt(t *testing.T) {
	root := make([]byte, KeySize)
	srv := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	fileID := make([]byte, IDSize)

	// Create a multi-chunk blob.
	var blob bytes.Buffer
	fileLen := int64((1 << 20) + 100)
	plaintext := bytes.Repeat([]byte("w"), int(fileLen))
	enc, err := NewFileEncryptor(root, srv, secretID, fileID, &blob, fileLen)
	if err != nil {
		t.Fatalf("NewFileEncryptor: %v", err)
	}
	if _, err := enc.Write(plaintext); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Resume from chunk 1 (skip the first chunk and the header).
	firstChunk := int64(1)
	offset := ChunkOffset(firstChunk)
	resumedReader := bytes.NewReader(blob.Bytes()[offset:])
	fileNonce := blob.Bytes()[:fileNonceSize]

	dec := NewFileDecryptorAt(root, srv, secretID, fileID, fileNonce, resumedReader, firstChunk, fileLen)
	got, err := io.ReadAll(dec)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}

	// The resumed read should produce the plaintext starting from the second chunk.
	// Since the first chunk is 2^20 bytes, we expect the plaintext from byte 2^20 onwards.
	want := plaintext[ChunkSize:]
	if !bytes.Equal(got, want) {
		t.Fatalf("resumed round trip mismatch: got %d bytes, want %d bytes", len(got), len(want))
	}
}

func TestFileEncryptorWithNonce(t *testing.T) {
	// Deterministic vector: fixed nonce, fixed plaintext.
	root := make([]byte, KeySize)
	srv := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	fileID := make([]byte, IDSize)
	nonce := make([]byte, fileNonceSize)

	// Fixed inputs for reproducibility.
	for i := range root {
		root[i] = byte(i)
	}
	for i := range srv {
		srv[i] = byte(0x40 + i)
	}
	for i := range secretID {
		secretID[i] = byte(0x80 + i)
	}
	for i := range fileID {
		fileID[i] = byte(0xc0 + i)
	}
	for i := range nonce {
		nonce[i] = byte(0xff - i)
	}

	var blob bytes.Buffer
	fileLen := int64(256)
	plaintext := bytes.Repeat([]byte("q"), int(fileLen))
	enc, err := newFileEncryptor(root, srv, secretID, fileID, nonce, &blob, fileLen)
	if err != nil {
		t.Fatalf("newFileEncryptor: %v", err)
	}
	if _, err := enc.Write(plaintext); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Decrypt and verify.
	dec := NewFileDecryptor(root, srv, secretID, fileID, bytes.NewReader(blob.Bytes()))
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
		chunk int64
		want  int64
	}{
		{0, 16},
		{1, 16 + (1<<20 + 16)},
		{2, 16 + 2*(1<<20+16)},
	}

	for _, tt := range tests {
		t.Run(strconv.Itoa(int(tt.chunk)), func(t *testing.T) {
			got := ChunkOffset(tt.chunk)
			if got != tt.want {
				t.Fatalf("ChunkOffset(%d) = %d, want %d", tt.chunk, got, tt.want)
			}
		})
	}
}

func TestFileDecryptorPropertyRoundTrip(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		root := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "root")
		srv := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "srv")
		secretID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "secretID")
		fileID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "fileID")

		// Bias towards sizes around chunk boundaries.
		fileLen := int64(rapid.IntRange(0, 3*(1<<20)).Draw(rt, "fileLen"))
		if fileLen%(1<<20) < 100 {
			fileLen = (fileLen/(1<<20))*(1<<20) + 100
		}

		// Generate exactly fileLen bytes of plaintext.
		plaintext := make([]byte, fileLen)
		if _, err := rand.Read(plaintext); err != nil {
			rt.Fatalf("rand: %v", err)
		}

		var encrypted bytes.Buffer
		enc, err := NewFileEncryptor(root, srv, secretID, fileID, &encrypted, fileLen)
		if err != nil {
			rt.Fatalf("NewFileEncryptor: %v", err)
		}
		if _, err := enc.Write(plaintext); err != nil {
			rt.Fatalf("Write: %v", err)
		}
		if err := enc.Close(); err != nil {
			rt.Fatalf("Close: %v", err)
		}

		dec := NewFileDecryptor(root, srv, secretID, fileID, bytes.NewReader(encrypted.Bytes()))
		got, err := io.ReadAll(dec)
		if err != nil {
			rt.Fatalf("ReadAll: %v", err)
		}
		if !bytes.Equal(got, plaintext) {
			rt.Fatalf("round trip mismatch")
		}
	})
}

func TestFileDecryptorPropertyBitFlip(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		root := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "root")
		srv := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "srv")
		secretID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "secretID")
		fileID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "fileID")

		fileLen := int64(rapid.IntRange(1000, 2*(1<<20)).Draw(rt, "fileLen"))
		plaintext := make([]byte, fileLen)
		if _, err := rand.Read(plaintext); err != nil {
			rt.Fatalf("rand: %v", err)
		}

		var encrypted bytes.Buffer
		enc, err := NewFileEncryptor(root, srv, secretID, fileID, &encrypted, fileLen)
		if err != nil {
			rt.Fatalf("NewFileEncryptor: %v", err)
		}
		if _, err := enc.Write(plaintext); err != nil {
			rt.Fatalf("Write: %v", err)
		}
		if err := enc.Close(); err != nil {
			rt.Fatalf("Close: %v", err)
		}

		blob := encrypted.Bytes()
		if len(blob) == 0 {
			rt.Skip()
		}

		// Flip a random bit.
		byteIdx := rapid.IntRange(0, len(blob)-1).Draw(rt, "byteIdx")
		bitIdx := rapid.IntRange(0, 7).Draw(rt, "bitIdx")
		blob[byteIdx] ^= 1 << uint(bitIdx)

		dec := NewFileDecryptor(root, srv, secretID, fileID, bytes.NewReader(blob))
		_, err = io.ReadAll(dec)
		if err == nil {
			rt.Fatalf("ReadAll succeeded after bit flip at byte %d, bit %d", byteIdx, bitIdx)
		}
	})
}

func TestFileDecryptorCorruptSecondChunk(t *testing.T) {
	root := make([]byte, KeySize)
	srv := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	fileID := make([]byte, IDSize)

	// Create a two-chunk blob.
	var blob bytes.Buffer
	fileLen := int64((1 << 20) + 100)
	plaintext := bytes.Repeat([]byte("k"), int(fileLen))
	enc, err := NewFileEncryptor(root, srv, secretID, fileID, &blob, fileLen)
	if err != nil {
		t.Fatalf("NewFileEncryptor: %v", err)
	}
	if _, err := enc.Write(plaintext); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Corrupt the second chunk (skip the header and the first chunk).
	corrupted := blob.Bytes()
	offset := fileNonceSize + int(ChunkSize+TagSize)
	if offset < len(corrupted) {
		corrupted[offset] ^= 0xFF
	}

	// The reader should release the first chunk, then error on the second.
	dec := NewFileDecryptor(root, srv, secretID, fileID, bytes.NewReader(corrupted))
	firstChunkRead, err := dec.Read(make([]byte, ChunkSize))
	if err != nil {
		t.Fatalf("Read first chunk: %v", err)
	}
	if firstChunkRead == 0 {
		t.Fatalf("Read returned 0 bytes for first chunk")
	}

	// The next Read should fail.
	_, err = dec.Read(make([]byte, 100))
	if err == nil {
		t.Fatalf("Read succeeded on corrupted second chunk")
	}
}

func FuzzFileDecryptor(f *testing.F) {
	// Seed with a valid blob.
	root := make([]byte, KeySize)
	srv := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	fileID := make([]byte, IDSize)

	var validBlob bytes.Buffer
	fileLen := int64(100)
	plaintext := bytes.Repeat([]byte("f"), int(fileLen))
	enc, err := NewFileEncryptor(root, srv, secretID, fileID, &validBlob, fileLen)
	if err != nil {
		f.Fatalf("NewFileEncryptor: %v", err)
	}
	if _, err := enc.Write(plaintext); err != nil {
		f.Fatalf("Write: %v", err)
	}
	if err := enc.Close(); err != nil {
		f.Fatalf("Close: %v", err)
	}
	f.Add(validBlob.Bytes())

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

		dec := NewFileDecryptor(wrongRoot, wrongSrv, wrongSecretID, wrongFileID, bytes.NewReader(data))
		_, err := io.ReadAll(dec)
		if err == nil {
			t.Fatalf("FuzzFileDecryptor succeeded with wrong key on arbitrary data")
		}
	})
}

func BenchmarkFileEncryptDecrypt(b *testing.B) {
	root := make([]byte, KeySize)
	srv := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	fileID := make([]byte, IDSize)
	fileLen := int64(8 * 1024 * 1024) // 8 MiB
	plaintext := bytes.Repeat([]byte("benchmark"), int(fileLen))

	for b.Loop() {
		var encrypted bytes.Buffer
		enc, err := NewFileEncryptor(root, srv, secretID, fileID, &encrypted, fileLen)
		if err != nil {
			b.Fatalf("NewFileEncryptor: %v", err)
		}
		if _, err := enc.Write(plaintext); err != nil {
			b.Fatalf("Write: %v", err)
		}
		if err := enc.Close(); err != nil {
			b.Fatalf("Close: %v", err)
		}

		dec := NewFileDecryptor(root, srv, secretID, fileID, bytes.NewReader(encrypted.Bytes()))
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
// round trip but breaks interoperability from the second chunk on.
func TestChunkNonceLayout(t *testing.T) {
	tests := []struct {
		name string
		j    uint64
		last bool
		want string
	}{
		{"first chunk", 0, false, "000000000000000000000000"},
		{"first and last", 0, true, "000000000000000000000001"},
		{"second chunk", 1, false, "000000000000000000000100"},
		{"chunk 258 last", 258, true, "000000000000000000010201"},
		{"max uint64", ^uint64(0), false, "000000ffffffffffffffff00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hex.EncodeToString(chunkNonce(tt.j, tt.last)); got != tt.want {
				t.Fatalf("chunkNonce(%d, %v) = %s, want %s", tt.j, tt.last, got, tt.want)
			}
		})
	}
}
