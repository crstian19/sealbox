package suite2

import (
	"bytes"
	"errors"
	"testing"
)

// TestCheckKey covers the H(pk) verification the sender must perform before
// sealing (§4.2).
func TestCheckKey(t *testing.T) {
	keys, err := DeriveKeys(fixedScalar(KeySize, 0x10), fixedScalar(IDSize, 0xa0))
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	t.Run("matching pair accepted", func(t *testing.T) {
		if err := CheckKey(keys.PublicKey, keys.HPK[:]); err != nil {
			t.Fatalf("CheckKey: %v", err)
		}
	})

	t.Run("flipped key byte rejected", func(t *testing.T) {
		pk := append([]byte(nil), keys.PublicKey...)
		pk[0] ^= 0x01
		if err := CheckKey(pk, keys.HPK[:]); err == nil {
			t.Fatal("CheckKey accepted a flipped pk byte")
		}
		if !errors.Is(CheckKey(pk, keys.HPK[:]), ErrInvalidKey) {
			t.Fatal("CheckKey error is not ErrInvalidKey")
		}
	})

	t.Run("flipped hpk byte rejected", func(t *testing.T) {
		hpk := append([]byte(nil), keys.HPK[:]...)
		hpk[0] ^= 0x01
		if err := CheckKey(keys.PublicKey, hpk); err == nil {
			t.Fatal("CheckKey accepted a flipped H(pk) byte")
		}
	})

	t.Run("short inputs rejected with ErrInvalidKey", func(t *testing.T) {
		if err := CheckKey(keys.PublicKey[:PKSize-1], keys.HPK[:]); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("err = %v, want ErrInvalidKey", err)
		}
		if err := CheckKey(keys.PublicKey, keys.HPK[:KeySize-1]); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("err = %v, want ErrInvalidKey", err)
		}
		if err := CheckKey(nil, keys.HPK[:]); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("err = %v, want ErrInvalidKey", err)
		}
	})
}

// TestValidatePublicKey covers the server-side validation of a stored
// public key (§4.2): exact X-Wing length and a parsable ML-KEM-768 part.
func TestValidatePublicKey(t *testing.T) {
	keys, err := DeriveKeys(fixedScalar(KeySize, 0x10), fixedScalar(IDSize, 0xa0))
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	t.Run("good key accepted", func(t *testing.T) {
		if err := ValidatePublicKey(keys.PublicKey); err != nil {
			t.Fatalf("ValidatePublicKey: %v", err)
		}
	})

	t.Run("short key rejected", func(t *testing.T) {
		err := ValidatePublicKey(keys.PublicKey[:PKSize-1])
		if !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("err = %v, want ErrInvalidKey", err)
		}
	})

	t.Run("long key rejected", func(t *testing.T) {
		err := ValidatePublicKey(append(keys.PublicKey, 0x00))
		if !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("err = %v, want ErrInvalidKey", err)
		}
	})

	t.Run("garbage ML-KEM part rejected", func(t *testing.T) {
		// All 0xff encodes 12-bit coefficients above q = 3329, which
		// mlkem.NewEncapsulationKey768 rejects; a well formed key never
		// parses out of pure 0xff.
		bad := bytes.Repeat([]byte{0xff}, PKSize)
		err := ValidatePublicKey(bad)
		if !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("err = %v, want ErrInvalidKey", err)
		}
	})

	t.Run("garbage X25519 half still accepted by ML-KEM check", func(t *testing.T) {
		// The X25519 half has no intrinsic validity, only the length and
		// the ML-KEM part are checked (§4.2), so 1s in the last 32 bytes
		// do not change the verdict.
		other := append([]byte(nil), keys.PublicKey...)
		for i := PKSize - 32; i < PKSize; i++ {
			other[i] = 0xff
		}
		if err := ValidatePublicKey(other); err != nil {
			t.Fatalf("ValidatePublicKey: %v", err)
		}
	})
}
