package suite2

import (
	"bytes"
	"errors"
	"testing"

	"pgregory.net/rapid"
)

// TestSealOpenProperty encodes the core property of the flow for any
// payload up to 64 KiB: open(seal(x)) == x (§4.3).
func TestSealOpenProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "m")
		requestID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "requestID")
		payload := rapid.SliceOfN(rapid.Byte(), 0, 64*1024).Draw(rt, "payload")

		keys, err := DeriveKeys(m, requestID)
		if err != nil {
			rt.Fatalf("DeriveKeys: %v", err)
		}
		env, err := Seal(keys.PublicKey, keys.R, requestID, payload)
		if err != nil {
			rt.Fatalf("Seal: %v", err)
		}
		got, err := Open(m, requestID, env)
		if err != nil {
			rt.Fatalf("Open: %v", err)
		}
		if !bytes.Equal(got, payload) {
			rt.Fatalf("Open(Seal(x)) != x: got %d bytes, want %d", len(got), len(payload))
		}
	})
}

// TestOpenBitFlipProperty checks that any single bit flip breaks Open
// anywhere in enc (AAD), nonce, ciphertext or tag (§4.3).
func TestOpenBitFlipProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "m")
		requestID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "requestID")
		payload := rapid.SliceOfN(rapid.Byte(), 0, 300).Draw(rt, "payload")

		keys, err := DeriveKeys(m, requestID)
		if err != nil {
			rt.Fatalf("DeriveKeys: %v", err)
		}
		env, err := Seal(keys.PublicKey, keys.R, requestID, payload)
		if err != nil {
			rt.Fatalf("Seal: %v", err)
		}
		byteIdx := rapid.IntRange(0, len(env)-1).Draw(rt, "byteIdx")
		bitIdx := rapid.IntRange(0, 7).Draw(rt, "bitIdx")
		mutated := append([]byte(nil), env...)
		mutated[byteIdx] ^= 1 << uint(bitIdx)

		if _, err := Open(m, requestID, mutated); !errors.Is(err, ErrInvalidEnvelope) {
			rt.Fatalf("Open succeeded after bit flip at byte %d bit %d", byteIdx, bitIdx)
		}
	})
}

// TestCheckKeyProperty: CheckKey accepts exactly the (pk, H(pk)) pair and
// rejects any flip on either side.
func TestCheckKeyProperty(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := rapid.SliceOfN(rapid.Byte(), KeySize, KeySize).Draw(rt, "m")
		requestID := rapid.SliceOfN(rapid.Byte(), IDSize, IDSize).Draw(rt, "requestID")
		keys, err := DeriveKeys(m, requestID)
		if err != nil {
			rt.Fatalf("DeriveKeys: %v", err)
		}
		flipPK := rapid.Bool().Draw(rt, "flipPK")
		flipHPK := rapid.Bool().Draw(rt, "flipHpk")
		if flipPK == flipHPK {
			if flipPK {
				rt.Skip("skip double flip")
			}
			if err := CheckKey(keys.PublicKey, keys.HPK[:]); err != nil {
				rt.Fatalf("CheckKey rejected a matching pair: %v", err)
			}
			return
		}
		pk := append([]byte(nil), keys.PublicKey...)
		hpk := append([]byte(nil), keys.HPK[:]...)
		if flipPK {
			pk[0] ^= 0x01
		}
		if flipHPK {
			hpk[0] ^= 0x01
		}
		if err := CheckKey(pk, hpk); !errors.Is(err, ErrInvalidKey) {
			rt.Fatalf("CheckKey err = %v, want ErrInvalidKey", err)
		}
	})
}
