package suite1

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"testing"
)

// sealBlock encrypts block with the real key and AAD, exactly like Seal does
// for a padded payload. Used to build seed corpora.
func sealBlock(f *testing.F, encKey, secretID []byte, d KDFDesc, block []byte) []byte {
	f.Helper()
	nonce := make([]byte, NonceSize)
	aad, err := AAD(secretID, d)
	if err != nil {
		f.Fatalf("AAD: %v", err)
	}
	blockA, err := aes.NewCipher(encKey)
	if err != nil {
		f.Fatalf("aes: %v", err)
	}
	gcm, err := cipher.NewGCM(blockA)
	if err != nil {
		f.Fatalf("gcm: %v", err)
	}
	env := make([]byte, 0, minEnvelopeLen+len(block))
	env = append(env, Version, Suite)
	env = append(env, nonce...)
	env = gcm.Seal(env, nonce, block, aad)
	return env
}

func FuzzOpen(f *testing.F) {
	// Part 1: the fuzzer's bytes encrypted as the padded block with the real
	// key. Open must either fail, or return a payload that Pad reproduces
	// byte for byte.
	k := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	root, err := Root(k, nil, secretID)
	if err != nil {
		f.Fatalf("Root: %v", err)
	}
	encKey, err := EncKey(root)
	if err != nil {
		f.Fatalf("EncKey: %v", err)
	}
	seed := sealBlock(f, encKey, secretID, KDFDesc{}, []byte{0x80})
	f.Add(seed)

	f.Fuzz(func(t *testing.T, data []byte) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Open panicked: %v", r)
			}
		}()
		// Encrypt the fuzzer's bytes as the already-padded block.
		nonce := make([]byte, NonceSize)
		aad, err := AAD(secretID, KDFDesc{})
		if err != nil {
			t.Fatalf("AAD: %v", err)
		}
		blockA, err := aes.NewCipher(encKey)
		if err != nil {
			t.Fatalf("aes: %v", err)
		}
		gcm, err := cipher.NewGCM(blockA)
		if err != nil {
			t.Fatalf("gcm: %v", err)
		}
		env := make([]byte, 0, minEnvelopeLen+len(data))
		env = append(env, Version, Suite)
		env = append(env, nonce...)
		env = gcm.Seal(env, nonce, data, aad)

		payload, err := Open(encKey, secretID, KDFDesc{}, env)
		if err != nil {
			// An error is always allowed (GCM auth or strict padding).
			return
		}
		padded, padErr := Pad(payload)
		if padErr != nil {
			t.Fatalf("Pad of opened payload: %v", padErr)
		}
		if !bytes.Equal(padded, data) {
			t.Fatalf("Pad(Unpad(x)) != x: len(padded) = %d, len(data) = %d", len(padded), len(data))
		}
	})
}

func FuzzOpenArbitraryEnvelope(f *testing.F) {
	// Part 2: arbitrary bytes as an envelope must never panic or succeed.
	f.Add([]byte{})
	f.Add([]byte{0x01, 0x01, 0x00, 0x00})
	f.Add([]byte{0x01, 0x01})

	f.Fuzz(func(t *testing.T, data []byte) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Open panicked: %v", r)
			}
		}()
		wrongKey := make([]byte, KeySize)
		secretID := make([]byte, IDSize)
		_, err := Open(wrongKey, secretID, KDFDesc{}, data)
		if err == nil {
			t.Fatalf("Open succeeded with wrong key on arbitrary data")
		}
	})
}

func FuzzUnpad(f *testing.F) {
	// Seed with valid padded data.
	valid := make([]byte, 256)
	valid[0] = 0x42
	valid[1] = 0x80
	f.Add(valid)

	// Seed with invalid data.
	f.Add([]byte{})
	f.Add([]byte{0x00})
	f.Add([]byte{0x80})

	f.Fuzz(func(t *testing.T, data []byte) {
		// Unpad must never panic.
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Unpad panicked: %v", r)
			}
		}()
		payload, err := Unpad(data)
		if err != nil {
			// Errors must be the padding sentinel, not arbitrary errors.
			if !errors.Is(err, ErrInvalidPadding) && !errors.Is(err, ErrInvalidKDF) {
				t.Fatalf("Unpad error %v is not a known sentinel", err)
			}
			return
		}
		// On success, Pad must reproduce the input byte for byte.
		padded, padErr := Pad(payload)
		if padErr != nil {
			t.Fatalf("Pad after successful Unpad: %v", padErr)
		}
		if !bytes.Equal(padded, data) {
			t.Fatalf("Pad(Unpad(x)) != x: len(padded) = %d, len(data) = %d", len(padded), len(data))
		}
	})
}
