package suite1

import (
	"bytes"
	"errors"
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

		env, err := seal(encKey, secretID, KDFDesc{}, plaintext, nonce)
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

		env, err := seal(encKey, secretID, KDFDesc{}, plaintext, nonce)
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

		env, err := seal(encKey, secretID, KDFDesc{}, plaintext, nonce)
		if err != nil {
			rt.Fatalf("Seal: %v", err)
		}
		_, err = Open(encKey, wrongID, KDFDesc{}, env)
		if err == nil {
			rt.Fatalf("Open succeeded with wrong secret ID")
		}
	})
}

// padmeOracle is a Padmé oracle written differently from padme: it computes E
// and S with a loop of shifts instead of bits.Len64.
func padmeOracle(l uint64) uint64 {
	if l < 2 {
		return l
	}
	e := uint64(0)
	for v := l; v > 1; v >>= 1 {
		e++
	}
	s := uint64(0)
	for v := e; v > 1; v >>= 1 {
		s++
	}
	s++ // S = floor(log2(E)) + 1
	lastBits := e - s
	mask := uint64(1)<<lastBits - 1
	return (l + mask) & ^mask
}

// powTwoBias draws values biased towards powers of two ±1 up to 2^29 (the
// max accepted by PaddedLen without overflowing the padded-length bound).
func powTwoBias(rt *rapid.T) int {
	e := rapid.IntRange(0, 29).Draw(rt, "e")
	base := 1 << uint(e)
	shift := rapid.IntRange(-1, 1).Draw(rt, "shift")
	return base + shift
}

func TestPadmeOracleProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := powTwoBias(rt)
		if n < 0 {
			return
		}
		want, err := PaddedLen(n)
		if err != nil {
			rt.Fatalf("PaddedLen(%d): %v", n, err)
		}
		got := padmeOracle(uint64(n) + 1)
		if got < 256 {
			got = 256
		}
		if int(got) != want {
			rt.Fatalf("oracle: n=%d padded=%d want=%d", n, got, want)
		}
	})
}

func TestPaddedSizeProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := powTwoBias(rt)
		if n < 0 {
			return
		}
		p, err := PaddedLen(n)
		if err != nil {
			rt.Fatalf("PaddedLen(%d): %v", n, err)
		}
		// Padded size is at least max(256, n+1).
		low := n + 1
		if low < 256 {
			low = 256
		}
		if p < low {
			rt.Fatalf("PaddedLen(%d) = %d < %d", n, p, low)
		}
		// The low lastBits bits of the padded length are zero: p is a
		// multiple of 2^lastBits where lastBits = E - S.  For tiny values
		// (l < 2, so E = 0) the bucket is the 256-byte floor and the
		// check is skipped: lastBits would underflow.
		l := uint64(n) + 1
		if l >= 2 {
			e := uint64(0)
			for v := l; v > 1; v >>= 1 {
				e++
			}
			s := uint64(0)
			for v := e; v > 1; v >>= 1 {
				s++
			}
			s++
			lastBits := e - s
			pU := uint64(p) //nolint:gosec // p is bounded by maxPayloadLen+256, fits uint64
			if lastBits > 0 && pU&(uint64(1)<<uint(lastBits)-1) != 0 {
				rt.Fatalf("PaddedLen(%d) = %d has non-zero low %d bits", n, p, lastBits)
			}
		}
	})
}

func TestPaddingMutationsProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		payload := rapid.SliceOfN(rapid.Byte(), 1, 300).Draw(rt, "payload")
		padded, err := Pad(payload)
		if err != nil {
			rt.Fatalf("Pad: %v", err)
		}
		// The marker is at index len(payload); the padding zeros follow.
		marker := len(payload)
		if marker >= len(padded) || padded[marker] != 0x80 {
			rt.Fatalf("no marker")
		}

		// Change any padding zero to non-zero: must fail Unpad.
		if marker+1 < len(padded) {
			m := append([]byte(nil), padded...)
			idx := rapid.IntRange(marker+1, len(padded)-1).Draw(rt, "idx")
			m[idx] = 0x01
			if _, err := Unpad(m); !errors.Is(err, ErrInvalidPadding) {
				rt.Fatalf("Unpad accepted a non-zero padding byte")
			}
		}
		// Drop one trailing zero: must fail Unpad.
		if len(padded) > marker+1 {
			dropped := padded[:len(padded)-1]
			if _, err := Unpad(dropped); !errors.Is(err, ErrInvalidPadding) {
				rt.Fatalf("Unpad accepted a dropped trailing zero")
			}
		}
		// Add one trailing zero: must fail Unpad (length no longer matches).
		added := append(append([]byte(nil), padded...), 0x00)
		if _, err := Unpad(added); !errors.Is(err, ErrInvalidPadding) {
			rt.Fatalf("Unpad accepted an added trailing zero")
		}
	})
}

func TestPasswordKDFProperty(t *testing.T) {
	d := KDFDesc{MemoryKiB: 19456, Time: 2, Threads: 1, Salt: bytes.Repeat([]byte{0x77}, 16)}
	rapid.Check(t, func(rt *rapid.T) {
		k := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "k")
		secretID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "secretID")
		password := rapid.SliceOfN(rapid.Byte(), 1, 32).Draw(rt, "password")

		keys, err := DeriveKeys(k, secretID, password, d)
		if err != nil {
			rt.Fatalf("DeriveKeys: %v", err)
		}
		// Round trip with the derived enc key.
		nonce := rapid.SliceOfN(rapid.Byte(), NonceSize, NonceSize).Draw(rt, "nonce")
		plaintext := rapid.SliceOfN(rapid.Byte(), 1, 200).Draw(rt, "plaintext")
		env, err := seal(keys.EncKey, secretID, d, plaintext, nonce)
		if err != nil {
			rt.Fatalf("seal: %v", err)
		}
		got, err := Open(keys.EncKey, secretID, d, env)
		if err != nil {
			rt.Fatalf("Open: %v", err)
		}
		if !bytes.Equal(got, plaintext) {
			rt.Fatalf("Open(seal(x)) != x")
		}
	})
}
