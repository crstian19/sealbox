package suite1

import (
	"bytes"
	"errors"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	nonce := bytes.Repeat([]byte{0x33}, NonceSize)

	tests := []struct {
		name      string
		plaintext []byte
	}{
		{"empty", []byte{}},
		{"short", []byte("hello")},
		{"long", bytes.Repeat([]byte("x"), 1000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, err := seal(encKey, secretID, KDFDesc{}, tt.plaintext, nonce)
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			got, err := Open(encKey, secretID, KDFDesc{}, env)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if !bytes.Equal(got, tt.plaintext) {
				t.Fatalf("Open(Seal(x)) != x")
			}
		})
	}
}

func TestSeal(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	plaintext := []byte("test with random nonce")

	env, err := Seal(encKey, secretID, KDFDesc{}, plaintext)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	got, err := Open(encKey, secretID, KDFDesc{}, env)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatal("Seal round trip failed")
	}

	// Seal must draw a fresh nonce: two calls must produce different
	// envelopes for the same input.
	env2, err := Seal(encKey, secretID, KDFDesc{}, plaintext)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if bytes.Equal(env, env2) {
		t.Fatal("Seal produced identical envelopes: nonce not fresh")
	}
}

func TestSealRejectsInvalidKDF(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	bad := KDFDesc{MemoryKiB: 1024, Time: 3, Threads: 1, Salt: make([]byte, 16)}
	if _, err := Seal(encKey, secretID, bad, []byte("test")); !errors.Is(err, ErrInvalidKDF) {
		t.Fatalf("err = %v, want ErrInvalidKDF", err)
	}
}

func TestOpenRejectsInvalidKDF(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	bad := KDFDesc{MemoryKiB: 1024, Time: 3, Threads: 1, Salt: make([]byte, 16)}
	_, err := Open(k, secretID, bad, bytes.Repeat([]byte{0x01}, minEnvelopeLen))
	if !errors.Is(err, ErrInvalidKDF) {
		t.Fatalf("err = %v, want ErrInvalidKDF", err)
	}
}

func TestOpenRejectsBadVersion(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	nonce := bytes.Repeat([]byte{0x33}, NonceSize)
	env, err := seal(encKey, secretID, KDFDesc{}, []byte("test"), nonce)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	// Corrupt the version byte.
	env[0] = 0x02
	_, err = Open(encKey, secretID, KDFDesc{}, env)
	if !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("err = %v, want ErrInvalidEnvelope", err)
	}
}

func TestOpenRejectsBadSuite(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	nonce := bytes.Repeat([]byte{0x33}, NonceSize)
	env, err := seal(encKey, secretID, KDFDesc{}, []byte("test"), nonce)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	// Corrupt the suite byte.
	env[1] = 0x02
	_, err = Open(encKey, secretID, KDFDesc{}, env)
	if !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("err = %v, want ErrInvalidEnvelope", err)
	}
}

func TestOpenRejectsTooShort(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	// Too short envelope.
	_, err = Open(encKey, secretID, KDFDesc{}, []byte{0x01, 0x01})
	if !errors.Is(err, ErrEnvelopeTooShort) {
		t.Fatalf("err = %v, want ErrEnvelopeTooShort", err)
	}
}

func TestOpenRejectsWrongKey(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	nonce := bytes.Repeat([]byte{0x33}, NonceSize)
	env, err := seal(encKey, secretID, KDFDesc{}, []byte("test"), nonce)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	// Wrong key.
	wrongKey := bytes.Repeat([]byte{0x44}, KeySize)
	_, err = Open(wrongKey, secretID, KDFDesc{}, env)
	if !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("err = %v, want ErrInvalidEnvelope", err)
	}
}

func TestOpenRejectsWrongSecretID(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	nonce := bytes.Repeat([]byte{0x33}, NonceSize)
	env, err := seal(encKey, secretID, KDFDesc{}, []byte("test"), nonce)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	// Wrong secret ID in AAD.
	wrongID := bytes.Repeat([]byte{0x55}, IDSize)
	_, err = Open(encKey, wrongID, KDFDesc{}, env)
	if !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("err = %v, want ErrInvalidEnvelope", err)
	}
}

func TestOpenRejectsWrongKDFDesc(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	nonce := bytes.Repeat([]byte{0x33}, NonceSize)
	env, err := seal(encKey, secretID, KDFDesc{}, []byte("test"), nonce)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	// Wrong KDF desc in AAD.
	wrongKDF := KDFDesc{MemoryKiB: 65536, Time: 4, Threads: 1, Salt: make([]byte, 16)}
	_, err = Open(encKey, secretID, wrongKDF, env)
	if !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("err = %v, want ErrInvalidEnvelope", err)
	}
}

func TestOpenRejectsCorruptedCiphertext(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	nonce := bytes.Repeat([]byte{0x33}, NonceSize)
	env, err := seal(encKey, secretID, KDFDesc{}, []byte("test"), nonce)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	// Corrupt a ciphertext byte.
	env[len(env)-1] ^= 0x01
	_, err = Open(encKey, secretID, KDFDesc{}, env)
	if !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("err = %v, want ErrInvalidEnvelope", err)
	}
}

func TestAADLength(t *testing.T) {
	secretID := make([]byte, IDSize)
	d := KDFDesc{}
	aad, err := AAD(secretID, d)
	if err != nil {
		t.Fatalf("AAD: %v", err)
	}
	// "sealbox/v1" (10) + secret_id (16) + version (1) + suite (1) + H(kdf_desc) (32) = 60
	want := len(AADPrefix) + IDSize + 2 + 32
	if len(aad) != want {
		t.Fatalf("AAD length = %d, want %d", len(aad), want)
	}
}

func TestAADShortSecretID(t *testing.T) {
	_, err := AAD(make([]byte, IDSize-1), KDFDesc{})
	if !errors.Is(err, ErrInvalidLength) {
		t.Fatalf("err = %v, want ErrInvalidLength", err)
	}
}
