package suite1

import (
	"testing"
)

func FuzzOpen(f *testing.F) {
	// Seed with valid envelopes.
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
	nonce := make([]byte, NonceSize)
	env, err := Seal(encKey, secretID, KDFDesc{}, []byte("test"), nonce)
	if err != nil {
		f.Fatalf("Seal: %v", err)
	}
	f.Add(env)

	f.Fuzz(func(t *testing.T, data []byte) {
		// Open must never panic.
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Open panicked: %v", r)
			}
		}()
		// Open must never succeed with a wrong key (the fuzzer uses random bytes,
		// not the correct encKey).
		wrongKey := make([]byte, KeySize)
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
		// If Unpad succeeds, Unpad(Pad(result)) must equal result.
		payload, err := Unpad(data)
		if err == nil {
			padded, padErr := Pad(payload)
			if padErr != nil {
				t.Fatalf("Pad after successful Unpad: %v", padErr)
			}
			recovered, unpadErr := Unpad(padded)
			if unpadErr != nil {
				t.Fatalf("Unpad(Pad(x)) failed: %v", unpadErr)
			}
			if len(recovered) != len(payload) {
				t.Fatalf("round trip length mismatch: %d != %d", len(recovered), len(payload))
			}
		}
	})
}
