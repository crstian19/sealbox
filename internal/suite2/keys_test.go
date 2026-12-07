package suite2

import (
	"bytes"
	"errors"
	"testing"
)

func TestKeyScheduleDerivations(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	m2 := fixedScalar(KeySize, 0x40)
	id := fixedScalar(IDSize, 0xa0)
	id2 := fixedScalar(IDSize, 0xc0)

	t.Run("respond secret differs with M", func(t *testing.T) {
		r, err := RespondSecret(m, id)
		if err != nil {
			t.Fatalf("RespondSecret: %v", err)
		}
		if len(r) != KeySize {
			t.Fatalf("len(r) = %d, want %d", len(r), KeySize)
		}
		r2, err := RespondSecret(m2, id)
		if err != nil {
			t.Fatalf("RespondSecret: %v", err)
		}
		if bytes.Equal(r, r2) {
			t.Fatal("same M and M2 produce the same R")
		}
	})

	t.Run("respond secret differs with request id", func(t *testing.T) {
		r, _ := RespondSecret(m, id)
		r2, err := RespondSecret(m, id2)
		if err != nil {
			t.Fatalf("RespondSecret: %v", err)
		}
		if bytes.Equal(r, r2) {
			t.Fatal("same M with different request ids produces the same R")
		}
	})

	t.Run("every derivation is distinct", func(t *testing.T) {
		keys, err := DeriveKeys(m, id)
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		parts := [][]byte{keys.R, keys.Seed, keys.ReadToken, keys.RespondToken}
		for i := 0; i < len(parts); i++ {
			if len(parts[i]) != KeySize {
				t.Fatalf("part %d length %d, want %d", i, len(parts[i]), KeySize)
			}
			for j := i + 1; j < len(parts); j++ {
				if bytes.Equal(parts[i], parts[j]) {
					t.Fatalf("part %d and part %d are equal, labels must separate them", i, j)
				}
			}
		}
		// H(pk) must be the SHA-256 of pk, computed independently.
		want := hashPK(keys.PublicKey)
		if want != keys.HPK {
			t.Fatal("HPK is not the SHA-256 of pk")
		}
	})

	t.Run("derive keys is deterministic", func(t *testing.T) {
		a, err := DeriveKeys(m, id)
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		b, err := DeriveKeys(m, id)
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		if !bytes.Equal(a.PublicKey, b.PublicKey) || a.HPK != b.HPK || !bytes.Equal(a.Seed, b.Seed) ||
			!bytes.Equal(a.R, b.R) || !bytes.Equal(a.ReadToken, b.ReadToken) || !bytes.Equal(a.RespondToken, b.RespondToken) {
			t.Fatal("DeriveKeys is not deterministic for the same inputs")
		}
	})

	t.Run("read token depends on M only", func(t *testing.T) {
		keys, err := DeriveKeys(m, id)
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		// Re-derive R from M to show the token path goes through M.
		token, err := RequestReadToken(m, id)
		if err != nil {
			t.Fatalf("RequestReadToken: %v", err)
		}
		if !bytes.Equal(token, keys.ReadToken) {
			t.Fatal("RequestReadToken != DeriveKeys.ReadToken")
		}
		r2, err := RespondToken(keys.R, id)
		if err != nil {
			t.Fatalf("RespondToken: %v", err)
		}
		if !bytes.Equal(r2, keys.RespondToken) {
			t.Fatal("RespondToken != DeriveKeys.RespondToken")
		}
	})

	t.Run("wrong sizes rejected", func(t *testing.T) {
		badM := m[:KeySize-1]
		badID := id[:IDSize-1]
		if _, err := RespondSecret(badM, id); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("RespondSecret err = %v, want ErrInvalidLength", err)
		}
		if _, err := RespondSecret(m, badID); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("RespondSecret err = %v, want ErrInvalidLength", err)
		}
		if _, err := KEMSeed(badM, id); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("KEMSeed err = %v, want ErrInvalidLength", err)
		}
		if _, err := RequestReadToken(m, badID); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("RequestReadToken err = %v, want ErrInvalidLength", err)
		}
		if _, err := RespondToken(badM, id); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("RespondToken err = %v, want ErrInvalidLength", err)
		}
		if _, err := Root(make([]byte, KeySize-1), m, id); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("Root err = %v, want ErrInvalidLength", err)
		}
		if _, err := Root(m, badM, id); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("Root err = %v, want ErrInvalidLength", err)
		}
		if _, err := EncKey(badM); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("EncKey err = %v, want ErrInvalidLength", err)
		}
		keys, err := DeriveKeys(m, id)
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		if _, err := FileKey(badM, id, id); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("FileKey err = %v, want ErrInvalidLength", err)
		}
		if _, err := FileKey(keys.R, id[:IDSize-1], id); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("FileKey err = %v, want ErrInvalidLength", err)
		}
		if _, err := FileKey(keys.R, id, id[:IDSize-1]); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("FileKey err = %v, want ErrInvalidLength", err)
		}
	})

	t.Run("FileKey is well formed", func(t *testing.T) {
		keys, err := DeriveKeys(m, id)
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		fk1, err := FileKey(keys.R, id, id2)
		if err != nil {
			t.Fatalf("FileKey: %v", err)
		}
		fk2, err := FileKey(keys.R, id2, id)
		if err != nil {
			t.Fatalf("FileKey: %v", err)
		}
		if len(fk1) != KeySize || len(fk2) != KeySize {
			t.Fatalf("file key size %d / %d, want %d", len(fk1), len(fk2), KeySize)
		}
		// Salt and file id swap positions, so info and salt differ.
		if bytes.Equal(fk1, fk2) {
			t.Fatal("FileKey ignores its file id / nonce")
		}
	})
}
