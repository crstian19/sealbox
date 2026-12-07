package suite2

// Round-trip and tamper tests of the request file streams (§4.3, §3.6).

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"testing"

	"github.com/crstian19/sealbox/internal/suite1"
)

// streamInput is one fixed input set of a request file.
func streamInput(t *testing.T) (root, requestID, fileID []byte) {
	t.Helper()
	root = make([]byte, KeySize)
	requestID = make([]byte, IDSize)
	fileID = make([]byte, IDSize)
	for i := range root {
		root[i] = byte(i)
	}
	for i := range requestID {
		requestID[i] = byte(0xa0 + i)
	}
	for i := range fileID {
		fileID[i] = byte(0x50 + i)
	}
	return root, requestID, fileID
}

// sealRequestFile encrypts plaintext with the production encryptor (fresh
// nonce) and returns the whole blob.
func sealRequestFile(t *testing.T, root, requestID, fileID, plaintext []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	enc, err := NewFileEncryptor(root, requestID, fileID, &out, int64(len(plaintext)))
	if err != nil {
		t.Fatalf("NewFileEncryptor: %v", err)
	}
	if _, err := enc.Write(plaintext); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return out.Bytes()
}

// openRequestFile decrypts a blob with the production decryptor.
func openRequestFile(t *testing.T, root, requestID, fileID, blob []byte, fileLen int64) ([]byte, error) {
	t.Helper()
	dec, err := NewFileDecryptor(root, requestID, fileID, fileLen, bytes.NewReader(blob))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(dec)
}

func TestRequestFileRoundTrip(t *testing.T) {
	root, requestID, fileID := streamInput(t)
	for _, n := range []int{0, 1, 255, 256, 257, 1 << 10, 1<<20 - 1, 1 << 20, 1<<20 + 1, 2 << 20} {
		plain := make([]byte, n)
		if _, err := rand.Read(plain); err != nil {
			t.Fatalf("rand: %v", err)
		}
		blob := sealRequestFile(t, root, requestID, fileID, plain)
		got, err := openRequestFile(t, root, requestID, fileID, blob, int64(n))
		if err != nil {
			t.Fatalf("len %d: read: %v", n, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("len %d: round trip mismatch: got %d bytes", n, len(got))
		}
	}
}

func TestRequestFileWrongContextFails(t *testing.T) {
	root, requestID, fileID := streamInput(t)
	plain := bytes.Repeat([]byte("ab"), 1000)
	blob := sealRequestFile(t, root, requestID, fileID, plain)

	otherRoot := bytes.Clone(root)
	otherRoot[0] ^= 0xff
	otherRequest := bytes.Clone(requestID)
	otherRequest[0] ^= 0xff
	otherFile := bytes.Clone(fileID)
	otherFile[0] ^= 0xff

	cases := []struct {
		name string
		root []byte
		req  []byte
		file []byte
	}{
		{"wrong root", otherRoot, requestID, fileID},
		{"wrong request id", root, otherRequest, fileID},
		{"wrong file id", root, requestID, otherFile},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := openRequestFile(t, tc.root, tc.req, tc.file, blob, int64(len(plain)))
			if err == nil {
				t.Fatalf("opened with the wrong context: %d bytes", len(got))
			}
			if !errors.Is(err, suite1.ErrStreamAuth) {
				t.Fatalf("error = %v, want ErrStreamAuth", err)
			}
		})
	}
}

func TestRequestFileTamperFails(t *testing.T) {
	root, requestID, fileID := streamInput(t)
	plain := bytes.Repeat([]byte("xy"), 700)
	blob := sealRequestFile(t, root, requestID, fileID, plain)

	// Flip one byte in the header, the first chunk and the last chunk.
	positions := []int{0, 16, 20, len(blob) - 1}
	for _, pos := range positions {
		tampered := bytes.Clone(blob)
		tampered[pos] ^= 0x01
		if _, err := openRequestFile(t, root, requestID, fileID, tampered, int64(len(plain))); err == nil {
			t.Errorf("tampered byte %d opened", pos)
		}
	}
	// Truncation and appended data must fail too.
	if _, err := openRequestFile(t, root, requestID, fileID, blob[:len(blob)-1], int64(len(plain))); err == nil {
		t.Error("truncated blob opened")
	}
	extended := append(bytes.Clone(blob), 0x00)
	if _, err := openRequestFile(t, root, requestID, fileID, extended, int64(len(plain))); err == nil {
		t.Error("extended blob opened")
	}
}

func TestRequestFileRejectsBadInputs(t *testing.T) {
	root, requestID, fileID := streamInput(t)
	var out bytes.Buffer
	if _, err := NewFileEncryptor(root[:31], requestID, fileID, &out, 1); !errors.Is(err, ErrInvalidLength) {
		t.Fatalf("short root: %v, want ErrInvalidLength", err)
	}
	if _, err := NewFileEncryptor(root, requestID[:15], fileID, &out, 1); !errors.Is(err, ErrInvalidLength) {
		t.Fatalf("short request id: %v, want ErrInvalidLength", err)
	}
	if _, err := NewFileEncryptor(root, requestID, fileID[:15], &out, 1); !errors.Is(err, ErrInvalidLength) {
		t.Fatalf("short file id: %v, want ErrInvalidLength", err)
	}
	if _, err := NewFileDecryptor(root, requestID, fileID, -1, bytes.NewReader(nil)); err == nil {
		t.Fatal("negative file length accepted")
	}
}
