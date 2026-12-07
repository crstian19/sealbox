package suite2

// Vectors and round-trip properties of the request file streams (§4.3, §7).
//
// request_stream.json holds fixed inputs and the expected blob of one request
// file per plaintext size: root, request id, file id, file nonce and the
// plaintext pattern. Both sides check it: this test encrypts with the Go
// implementation and compares, and web/src/lib/crypto/suite2-stream.test.ts
// does the same with the browser implementation. A vector that matches on one
// side and not the other means the AAD or the file key schedule drifted.
//
// Regenerate with: go test ./internal/suite2 -update-request-stream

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

	"github.com/crstian19/sealbox/internal/suite1"
)

var updateRequestStream = flag.Bool("update-request-stream", false, "update request file stream vectors")

// requestStreamVec is one request file stream vector (§7).
type requestStreamVec struct {
	Name       string        `json:"name"`
	Root       string        `json:"root"`       // hex, 32 bytes
	RequestID  string        `json:"request_id"` // hex, 16 bytes
	FileID     string        `json:"file_id"`    // hex, 16 bytes
	Nonce      string        `json:"file_nonce"` // hex, 16 bytes
	Plaintext  *genPlaintext `json:"plaintext"`  // {"repeat":"ab","len":N}
	FileLen    int64         `json:"file_len"`
	PaddedLen  int64         `json:"padded_len"`
	Chunks     int           `json:"chunks"`
	BlobSHA256 string        `json:"blob_sha256"` // full SHA-256 hex
	BlobLen    int64         `json:"blob_len"`
	BlobFirst  string        `json:"blob_first"` // first 32 bytes, hex
	BlobLast   string        `json:"blob_last"`  // last 32 bytes, hex
}

// genPlaintext is a plaintext generator: {"repeat":"ab","len":N}.
type genPlaintext struct {
	Repeat string `json:"repeat"`
	Len    int    `json:"len"`
}

// generatorPlaintext builds the repeat pattern of the given length.
func generatorPlaintext(repeat string, length int) ([]byte, error) {
	if length < 0 || (length > 0 && repeat == "") {
		return nil, os.ErrInvalid
	}
	out := make([]byte, length)
	for i := range length {
		out[i] = repeat[i%len(repeat)]
	}
	return out, nil
}

func requestStreamVectorsPath() string {
	return filepath.Join("..", "..", "testdata", "vectors", "v1", "request_stream.json")
}

// TestRequestStreamVectors encrypts every fixed input with the deterministic
// encryptor, compares the blob, and decrypts it back to the plaintext.
func TestRequestStreamVectors(t *testing.T) {
	path := requestStreamVectorsPath()
	if *updateRequestStream {
		generateRequestStreamVectors(t, path)
		return
	}

	var cases []requestStreamVec
	data, err := os.ReadFile(path) //nolint:gosec // test data path
	if err != nil {
		t.Fatalf("read request stream vectors: %v", err)
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatalf("unmarshal request stream vectors: %v", err)
	}
	if len(cases) == 0 {
		t.Fatal("request stream vectors are empty")
	}

	for _, cv := range cases {
		t.Run(cv.Name, func(t *testing.T) {
			root := mustHex(t, cv.Root)
			requestID := mustHex(t, cv.RequestID)
			fileID := mustHex(t, cv.FileID)
			nonce := mustHex(t, cv.Nonce)
			plain, err := generatorPlaintext(cv.Plaintext.Repeat, cv.Plaintext.Len)
			if err != nil {
				t.Fatalf("generator: %v", err)
			}
			if int64(len(plain)) != cv.FileLen {
				t.Fatalf("generator len %d != file_len %d", len(plain), cv.FileLen)
			}

			var blob bytes.Buffer
			enc, err := newFileEncryptor(root, requestID, fileID, nonce, &blob, cv.FileLen)
			if err != nil {
				t.Fatalf("newFileEncryptor: %v", err)
			}
			if _, err := enc.Write(plain); err != nil {
				t.Fatalf("write: %v", err)
			}
			if err := enc.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}

			got := blob.Bytes()
			if int64(len(got)) != cv.BlobLen {
				t.Errorf("blob_len = %d, want %d", len(got), cv.BlobLen)
			}
			sum := sha256.Sum256(got)
			if hex.EncodeToString(sum[:]) != cv.BlobSHA256 {
				t.Errorf("blob_sha256 = %x, want %s", sum, cv.BlobSHA256)
			}
			hexBlob := hex.EncodeToString(got)
			if len(hexBlob) >= 64 {
				if hexBlob[:64] != cv.BlobFirst {
					t.Errorf("blob_first = %s, want %s", hexBlob[:64], cv.BlobFirst)
				}
				if hexBlob[len(hexBlob)-64:] != cv.BlobLast {
					t.Errorf("blob_last = %s, want %s", hexBlob[len(hexBlob)-64:], cv.BlobLast)
				}
			}

			dec, err := NewFileDecryptor(root, requestID, fileID, cv.FileLen, bytes.NewReader(got))
			if err != nil {
				t.Fatalf("NewFileDecryptor: %v", err)
			}
			back, err := io.ReadAll(dec)
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			if !bytes.Equal(back, plain) {
				t.Fatalf("round trip: got %d bytes, want %d", len(back), len(plain))
			}
		})
	}
}

func generateRequestStreamVectors(t *testing.T, path string) {
	t.Helper()

	root := make([]byte, KeySize)
	for i := range root {
		root[i] = byte(i)
	}
	requestID := make([]byte, IDSize)
	for i := range requestID {
		requestID[i] = byte(0xa0 + i)
	}
	fileID := make([]byte, IDSize)
	for i := range fileID {
		fileID[i] = byte(0x50 + i)
	}
	nonceFor := func(i int) []byte {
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

	cases := make([]requestStreamVec, 0, len(sizes))
	for idx, fileLen := range sizes {
		nonce := nonceFor(idx)
		plain, err := generatorPlaintext("ab", int(fileLen))
		if err != nil {
			t.Fatalf("generator(%d): %v", fileLen, err)
		}
		var blob bytes.Buffer
		enc, err := newFileEncryptor(root, requestID, fileID, nonce, &blob, fileLen)
		if err != nil {
			t.Fatalf("newFileEncryptor(%d): %v", fileLen, err)
		}
		if _, err := enc.Write(plain); err != nil {
			t.Fatalf("write(%d): %v", fileLen, err)
		}
		if err := enc.Close(); err != nil {
			t.Fatalf("close(%d): %v", fileLen, err)
		}

		blobBytes := blob.Bytes()
		padded, err := suite1.PaddedLen(int(fileLen))
		if err != nil {
			t.Fatalf("PaddedLen(%d): %v", fileLen, err)
		}
		totalChunks := (padded + int(suite1.ChunkSize) - 1) / int(suite1.ChunkSize)

		h := sha256.Sum256(blobBytes)
		hexBlob := hex.EncodeToString(blobBytes)
		first := hexBlob[:min(64, len(hexBlob))]
		last := hexBlob
		if len(hexBlob) >= 64 {
			last = hexBlob[len(hexBlob)-64:]
		}

		cases = append(cases, requestStreamVec{
			Name:       names[idx],
			Root:       hex.EncodeToString(root),
			RequestID:  hex.EncodeToString(requestID),
			FileID:     hex.EncodeToString(fileID),
			Nonce:      hex.EncodeToString(nonce),
			Plaintext:  &genPlaintext{"ab", int(fileLen)},
			FileLen:    fileLen,
			PaddedLen:  int64(padded),
			Chunks:     totalChunks,
			BlobSHA256: hex.EncodeToString(h[:]),
			BlobLen:    int64(len(blobBytes)),
			BlobFirst:  first,
			BlobLast:   last,
		})
	}

	out, err := json.MarshalIndent(cases, "", "  ")
	if err != nil {
		t.Fatalf("marshal vectors: %v", err)
	}
	if err := os.WriteFile(path, out, 0o644); err != nil { //nolint:gosec // test output
		t.Fatalf("write vectors: %v", err)
	}
	t.Logf("wrote %s", path)
}
