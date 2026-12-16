package suite2

import (
	"bytes"
	"errors"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	requestID := fixedScalar(IDSize, 0xa0)
	keys, err := DeriveKeys(m, requestID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	bigText := append([]byte(`{"kind":"text","text":"`), append(bytes.Repeat([]byte("a"), 64*1024), '"', '}')...)

	tests := []struct {
		name      string
		plaintext []byte
	}{
		{"empty", []byte{}},
		{"empty text payload", []byte(`{"kind":"text","text":""}`)},
		{"short", []byte("hello")},
		{"exactly 255 bytes", bytes.Repeat([]byte("x"), 255)},
		{"exactly 256 bytes", bytes.Repeat([]byte("x"), 256)},
		{"unicode", []byte("¡hola! ✓ 日本語 🛡️")},
		{"64 KiB text payload", bigText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, err := Seal(keys.PublicKey, keys.R, requestID, tt.plaintext)
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			if len(env) < minEnvelopeLen {
				t.Fatalf("envelope length %d < %d", len(env), minEnvelopeLen)
			}
			// Envelope framing (§4.3).
			if env[0] != Version || env[1] != Suite {
				t.Fatalf("header %02x %02x, want %02x %02x", env[0], env[1], Version, Suite)
			}
			got, err := Open(m, requestID, env)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if !bytes.Equal(got, tt.plaintext) {
				t.Fatalf("Open(Seal(x)) != x: got %d bytes, want %d", len(got), len(tt.plaintext))
			}
		})
	}
}

// TestSealEnvelopesDiffer checks the KEM encapsulation and the nonce are
// fresh per call: two seals of the same payload must differ, and both must
// open to the same plaintext (§4.3: enc_key encrypts exactly one message).
func TestSealEnvelopesDiffer(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	requestID := fixedScalar(IDSize, 0xa0)
	keys, err := DeriveKeys(m, requestID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	payload := []byte("same payload")
	env1, err := Seal(keys.PublicKey, keys.R, requestID, payload)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	env2, err := Seal(keys.PublicKey, keys.R, requestID, payload)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if bytes.Equal(env1, env2) {
		t.Fatal("two seals of the same payload produced identical envelopes")
	}
	for _, env := range [][]byte{env1, env2} {
		got, err := Open(m, requestID, env)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatal("Open(Seal(x)) != x")
		}
	}
}

// SealWithRoot returns the same root OpenWithRoot derives, so files of a
// response share one root with its envelope (§4.3).
func TestSealWithRootMatchesOpenWithRoot(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	requestID := fixedScalar(IDSize, 0xa0)
	keys, err := DeriveKeys(m, requestID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	payload := []byte("with files")
	env, sentRoot, err := SealWithRoot(keys.PublicKey, keys.R, requestID, payload)
	if err != nil {
		t.Fatalf("SealWithRoot: %v", err)
	}
	got, gotRoot, err := OpenWithRoot(m, requestID, env)
	if err != nil {
		t.Fatalf("OpenWithRoot: %v", err)
	}
	if !bytes.Equal(got, payload) || !bytes.Equal(gotRoot, sentRoot) {
		t.Fatal("SealWithRoot and OpenWithRoot disagree on payload or root")
	}
}

// TestOpenInvalid covers every malformed or tampered input of Open; all of
// them must return exactly the one unified ErrInvalidEnvelope sentinel
// (§4.3), so a wrong M and a modified byte are indistinguishable.
func TestOpenInvalid(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	requestID := fixedScalar(IDSize, 0xa0)
	m2 := fixedScalar(KeySize, 0x30)
	requestID2 := fixedScalar(IDSize, 0xc0)
	keys, err := DeriveKeys(m, requestID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	keysWrongM, err := DeriveKeys(m2, requestID)
	if err != nil {
		t.Fatalf("DeriveKeys (wrong M pair): %v", err)
	}
	env, err := Seal(keys.PublicKey, keys.R, requestID, []byte("secret"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	flip := func(offset int) []byte {
		out := append([]byte(nil), env...)
		out[offset] ^= 0x01
		return out
	}
	wrongVersion := append([]byte(nil), env...)
	wrongVersion[0] ^= 0x01
	wrongSuite := append([]byte(nil), env...)
	wrongSuite[1] ^= 0x01

	envOtherKeys, err := Seal(keysWrongM.PublicKey, keys.R, requestID, []byte("other"))
	if err != nil {
		t.Fatalf("Seal (other key pair): %v", err)
	}
	envOtherR, err := Seal(keys.PublicKey, fixedScalar(KeySize, 0x77), requestID, []byte("x"))
	if err != nil {
		t.Fatalf("Seal (other R): %v", err)
	}

	tests := []struct {
		name      string
		m         []byte
		requestID []byte
		envelope  []byte
	}{
		{"flipped bit in enc", m, requestID, flip(2)},
		{"flipped bit in nonce", m, requestID, flip(2 + EncSize)},
		{"flipped bit in ciphertext", m, requestID, flip(2 + EncSize + NonceSize)},
		{"flipped bit in tag", m, requestID, flip(len(env) - 1)},
		{"wrong version byte", m, requestID, wrongVersion},
		{"wrong suite byte", m, requestID, wrongSuite},
		{"truncated tag", m, requestID, env[:len(env)-1]},
		{"truncated to header only", m, requestID, env[:minEnvelopeLen-1]},
		{"empty envelope", m, requestID, nil},
		{"wrong M", m2, requestID, env},
		{"wrong request id", m, requestID2, env},
		{"wrong M and wrong request id", m2, requestID2, env},
		{"envelope sealed for another key pair", m, requestID, envOtherKeys},
		{"envelope sealed with another R", m, requestID, envOtherR},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Open(tt.m, tt.requestID, tt.envelope)
			if err == nil {
				t.Fatalf("Open succeeded on %q, want error", tt.name)
			}
			if !errors.Is(err, ErrInvalidEnvelope) {
				t.Fatalf("err = %v, want ErrInvalidEnvelope", err)
			}
		})
	}
}

// TestSealRejectsBadInputs covers the length and validation checks of the
// sender side.
func TestSealRejectsBadInputs(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	requestID := fixedScalar(IDSize, 0xa0)
	keys, err := DeriveKeys(m, requestID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	payload := []byte("payload")

	tests := []struct {
		name      string
		pk        []byte
		r         []byte
		requestID []byte
		wantErr   error
	}{
		{"short pk", keys.PublicKey[:PKSize-1], keys.R, requestID, ErrInvalidKey},
		{"empty pk", nil, keys.R, requestID, ErrInvalidKey},
		{"garbage pk", bytes.Repeat([]byte{0xff}, PKSize), keys.R, requestID, ErrInvalidKey},
		{"short R", keys.PublicKey, keys.R[:KeySize-1], requestID, ErrInvalidLength},
		{"empty R", keys.PublicKey, nil, requestID, ErrInvalidLength},
		{"short request id", keys.PublicKey, keys.R, requestID[:IDSize-1], ErrInvalidLength},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Seal(tt.pk, tt.r, tt.requestID, payload)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Seal err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
