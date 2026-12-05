package suite1

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// streamVec is one stream vector entry (§3.6).
type streamVec struct {
	Name       string        `json:"name"`
	Root       string        `json:"root"`       // hex, 32 bytes
	SRV        string        `json:"srv"`        // hex, 32 bytes
	SecretID   string        `json:"secret_id"`  // hex, 16 bytes
	FileID     string        `json:"file_id"`    // hex, 16 bytes
	Nonce      string        `json:"file_nonce"` // hex, 16 bytes
	Plaintext  *genPlaintext `json:"plaintext"`
	FileLen    int64         `json:"file_len"`
	PaddedLen  int64         `json:"padded_len"`
	Chunks     int           `json:"chunks"`
	BlobSHA256 string        `json:"blob_sha256"` // full SHA-256 hex
	BlobLen    int64         `json:"blob_len"`
	BlobFirst  string        `json:"blob_first"` // first 64 hex chars (32 bytes)
	BlobLast   string        `json:"blob_last"`  // last 64 hex chars (32 bytes)
}

// genPlaintext is a plaintext generator: {"repeat":"ab","len":N}.
type genPlaintext struct {
	Repeat string `json:"repeat"`
	Len    int    `json:"len"`
}

var updateStream = flag.Bool("update-stream", false, "update stream vector file")

func generatorPlaintext(repeat string, length int) ([]byte, error) {
	if length < 0 {
		return nil, os.ErrInvalid
	}
	if length == 0 && repeat == "" {
		return []byte{}, nil
	}
	if len(repeat) == 0 {
		return nil, os.ErrInvalid
	}
	out := make([]byte, length)
	for i := range length {
		out[i] = repeat[i%len(repeat)]
	}
	return out, nil
}

func TestStreamVectors(t *testing.T) {
	vectorsPath := filepath.Join("..", "..", "testdata", "vectors", "v1", "stream.json")
	if *updateStream {
		generateStreamVectors(t, vectorsPath)
		return
	}

	var cases []streamVec
	data, err := os.ReadFile(vectorsPath) //nolint:gosec // test data path
	if err != nil {
		t.Fatalf("read stream vectors: %v", err)
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatalf("unmarshal stream vectors: %v", err)
	}

	for _, cv := range cases {
		t.Run(cv.Name, func(t *testing.T) {
			root, err := hex.DecodeString(cv.Root)
			if err != nil {
				t.Fatalf("decode root: %v", err)
			}
			srv, err := hex.DecodeString(cv.SRV)
			if err != nil {
				t.Fatalf("decode srv: %v", err)
			}
			secretID, err := hex.DecodeString(cv.SecretID)
			if err != nil {
				t.Fatalf("decode secret_id: %v", err)
			}
			fileID, err := hex.DecodeString(cv.FileID)
			if err != nil {
				t.Fatalf("decode file_id: %v", err)
			}
			nonce, err := hex.DecodeString(cv.Nonce)
			if err != nil {
				t.Fatalf("decode file_nonce: %v", err)
			}

			plain, err := generatorPlaintext(cv.Plaintext.Repeat, cv.Plaintext.Len)
			if err != nil {
				t.Fatalf("generator: %v", err)
			}
			if int64(len(plain)) != cv.FileLen {
				t.Fatalf("generator len %d != file_len %d", len(plain), cv.FileLen)
			}

			var blob bytes.Buffer
			enc, err := newFileEncryptor(root, srv, secretID, fileID, nonce, &blob, cv.FileLen)
			if err != nil {
				t.Fatalf("newFileEncryptor: %v", err)
			}
			if _, err := enc.Write(plain); err != nil {
				t.Fatalf("Write: %v", err)
			}
			if err := enc.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			blobBytes := blob.Bytes()

			if int64(len(blobBytes)) != cv.BlobLen {
				t.Errorf("blob_len: got %d, want %d", len(blobBytes), cv.BlobLen)
			}

			h := sha256.Sum256(blobBytes)
			gotSHA := hex.EncodeToString(h[:])
			if gotSHA != cv.BlobSHA256 {
				t.Errorf("blob_sha256: got %s, want %s", gotSHA, cv.BlobSHA256)
			}

			hexStr := hex.EncodeToString(blobBytes)
			if len(hexStr) >= 64 {
				if hexStr[:64] != cv.BlobFirst {
					t.Errorf("blob_first: got %s, want %s", hexStr[:64], cv.BlobFirst)
				}
				if hexStr[len(hexStr)-64:] != cv.BlobLast {
					t.Errorf("blob_last: got %s, want %s", hexStr[len(hexStr)-64:], cv.BlobLast)
				}
			}

			dec, err := NewFileDecryptor(root, srv, secretID, fileID, cv.FileLen, bytes.NewReader(blobBytes))
			got, rerr := io.ReadAll(dec)
			if err != nil {
				t.Fatalf("NewFileDecryptor: %v", err)
			}
			if rerr != nil {
				t.Fatalf("ReadAll: %v", rerr)
			}
			if !bytes.Equal(got, plain) {
				t.Fatalf("round-trip mismatch: got %d bytes, want %d", len(got), len(plain))
			}
		})
	}
}

func generateStreamVectors(t *testing.T, path string) {
	t.Helper()

	root := make([]byte, KeySize)
	for i := range root {
		root[i] = byte(i)
	}
	srv := make([]byte, KeySize)
	for i := range srv {
		srv[i] = byte(0xb0 + i)
	}
	secretID := make([]byte, IDSize)
	for i := range secretID {
		secretID[i] = byte(0xa0 + i)
	}
	fileID := make([]byte, IDSize)
	for i := range fileID {
		fileID[i] = byte(0x50 + i)
	}

	fileNonceFor := func(i int) []byte {
		n := make([]byte, IDSize)
		for j := range n {
			n[j] = byte(0xc0 + (j+i)%256) //nolint:gosec // bounded input, no overflow
		}
		return n
	}

	sizes := []int64{0, 1, 1<<20 - 17, 1<<20 - 1, 1 << 20, 1<<20 + 1}
	names := []string{
		"file_len_0",
		"file_len_1",
		"file_len_1mib_17",
		"file_len_1mib_1",
		"file_len_1mib",
		"file_len_1mib_1_add",
	}

	cases := make([]streamVec, 0, len(sizes))

	for idx, fileLen := range sizes {
		nonce := fileNonceFor(idx)

		plaintext, err := generatorPlaintext("ab", int(fileLen))
		if err != nil {
			t.Fatalf("generator(%d): %v", fileLen, err)
		}

		var blob bytes.Buffer
		enc, err := newFileEncryptor(root, srv, secretID, fileID, nonce, &blob, fileLen)
		if err != nil {
			t.Fatalf("newFileEncryptor(%d): %v", fileLen, err)
		}
		if _, err := enc.Write(plaintext); err != nil {
			t.Fatalf("Write(%d): %v", fileLen, err)
		}
		if err := enc.Close(); err != nil {
			t.Fatalf("Close(%d): %v", fileLen, err)
		}

		paddedLen, err := PaddedLen(int(fileLen))
		if err != nil {
			t.Fatalf("PaddedLen(%d): %v", fileLen, err)
		}

		blobBytes := blob.Bytes()
		blobLen := int64(len(blobBytes))

		totalChunks := int((blobLen - fileNonceSize) / (ChunkSize + TagSize))
		if (blobLen-fileNonceSize)%(ChunkSize+TagSize) != 0 {
			totalChunks++
		}

		h := sha256.Sum256(blobBytes)

		hexStr := hex.EncodeToString(blobBytes)
		first := hexStr[:min(64, len(hexStr))]
		last := hexStr
		if len(hexStr) >= 64 {
			last = hexStr[len(hexStr)-64:]
		}

		cases = append(cases, streamVec{
			Name:       names[idx],
			Root:       hex.EncodeToString(root),
			SRV:        hex.EncodeToString(srv),
			SecretID:   hex.EncodeToString(secretID),
			FileID:     hex.EncodeToString(fileID),
			Nonce:      hex.EncodeToString(nonce),
			Plaintext:  &genPlaintext{"ab", int(fileLen)},
			FileLen:    fileLen,
			PaddedLen:  int64(paddedLen),
			Chunks:     totalChunks,
			BlobSHA256: hex.EncodeToString(h[:]),
			BlobLen:    blobLen,
			BlobFirst:  first,
			BlobLast:   last,
		})

		t.Logf("fileLen=%d, paddedLen=%d, chunks=%d, blobLen=%d",
			fileLen, paddedLen, totalChunks, blobLen)
	}

	out, err := json.MarshalIndent(cases, "", "  ")
	if err != nil {
		t.Fatalf("marshal vectors: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, out, 0o644); err != nil { //nolint:gosec // test output
		t.Fatalf("write vectors: %v", err)
	}
	t.Logf("wrote %s", path)
}
