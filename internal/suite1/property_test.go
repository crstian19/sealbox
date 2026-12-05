package suite1

import (
	"bytes"
	"testing"

	"pgregory.net/rapid"
)

func TestPadUnpadProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		payload := rapid.SliceOfN(rapid.Byte(), 0, 300).Draw(rt, "payload")
		padded, err := Pad(payload)
		if err != nil {
			rt.Fatalf("Pad(%d bytes): %v", len(payload), err)
		}
		got, err := Unpad(padded)
		if err != nil {
			rt.Fatalf("Unpad: %v", err)
		}
		if !bytes.Equal(got, payload) {
			rt.Fatalf("Unpad(Pad(p)) != p: got %d bytes, want %d", len(got), len(payload))
		}
	})
}

func TestPaddedLenProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(0, 1<<20).Draw(rt, "n")
		p, err := PaddedLen(n)
		if err != nil {
			rt.Fatalf("PaddedLen(%d): %v", n, err)
		}
		if p < n+1 {
			rt.Fatalf("PaddedLen(%d) = %d < %d (must be >= n+1)", n, p, n+1)
		}
	})
}

func TestPaddedLenMonotonicProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n1 := rapid.IntRange(0, 1<<20).Draw(rt, "n1")
		n2 := rapid.IntRange(0, 1<<20).Draw(rt, "n2")
		if n1 > n2 {
			n1, n2 = n2, n1
		}
		p1, err1 := PaddedLen(n1)
		p2, err2 := PaddedLen(n2)
		if err1 != nil || err2 != nil {
			rt.Fatalf("PaddedLen errors: %v, %v", err1, err2)
		}
		if p1 > p2 {
			rt.Fatalf("PaddedLen not monotonic: PaddedLen(%d) = %d > PaddedLen(%d) = %d", n1, p1, n2, p2)
		}
	})
}

func TestSealOpenProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		k := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "k")
		secretID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "secretID")
		root, err := Root(k, nil, secretID)
		if err != nil {
			rt.Fatalf("Root: %v", err)
		}
		encKey, err := EncKey(root)
		if err != nil {
			rt.Fatalf("EncKey: %v", err)
		}
		nonce := rapid.SliceOfN(rapid.Byte(), NonceSize, NonceSize).Draw(rt, "nonce")
		plaintext := rapid.SliceOfN(rapid.Byte(), 0, 500).Draw(rt, "plaintext")

		env, err := Seal(encKey, secretID, KDFDesc{}, plaintext, nonce)
		if err != nil {
			rt.Fatalf("Seal: %v", err)
		}
		got, err := Open(encKey, secretID, KDFDesc{}, env)
		if err != nil {
			rt.Fatalf("Open: %v", err)
		}
		if !bytes.Equal(got, plaintext) {
			rt.Fatalf("Open(Seal(x)) != x")
		}
	})
}

func TestEnvelopeBitFlipProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		k := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "k")
		secretID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "secretID")
		root, err := Root(k, nil, secretID)
		if err != nil {
			rt.Fatalf("Root: %v", err)
		}
		encKey, err := EncKey(root)
		if err != nil {
			rt.Fatalf("EncKey: %v", err)
		}
		nonce := rapid.SliceOfN(rapid.Byte(), NonceSize, NonceSize).Draw(rt, "nonce")
		plaintext := rapid.SliceOfN(rapid.Byte(), 1, 100).Draw(rt, "plaintext")

		env, err := Seal(encKey, secretID, KDFDesc{}, plaintext, nonce)
		if err != nil {
			rt.Fatalf("Seal: %v", err)
		}

		// Flip a random bit in the envelope.
		byteIdx := rapid.IntRange(0, len(env)-1).Draw(rt, "byteIdx")
		bitIdx := rapid.IntRange(0, 7).Draw(rt, "bitIdx")
		env[byteIdx] ^= 1 << uint(bitIdx)

		// Open must fail (GCM authentication catches any corruption).
		_, err = Open(encKey, secretID, KDFDesc{}, env)
		if err == nil {
			rt.Fatalf("Open succeeded after bit flip at byte %d, bit %d", byteIdx, bitIdx)
		}
	})
}

func TestWrongSecretIDProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		k := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "k")
		secretID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "secretID")
		wrongID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "wrongID")
		if bytes.Equal(secretID, wrongID) {
			return // skip equal case
		}
		root, err := Root(k, nil, secretID)
		if err != nil {
			rt.Fatalf("Root: %v", err)
		}
		encKey, err := EncKey(root)
		if err != nil {
			rt.Fatalf("EncKey: %v", err)
		}
		nonce := rapid.SliceOfN(rapid.Byte(), NonceSize, NonceSize).Draw(rt, "nonce")
		plaintext := rapid.SliceOfN(rapid.Byte(), 1, 100).Draw(rt, "plaintext")

		env, err := Seal(encKey, secretID, KDFDesc{}, plaintext, nonce)
		if err != nil {
			rt.Fatalf("Seal: %v", err)
		}
		_, err = Open(encKey, wrongID, KDFDesc{}, env)
		if err == nil {
			rt.Fatalf("Open succeeded with wrong secret ID")
		}
	})
}
