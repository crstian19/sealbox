package suite2

import (
	"bytes"
	"errors"
	"testing"
)

// FuzzOpen: arbitrary bytes as an envelope must never panic and must never
// open with the right M unless they are a valid Seal output (§4.3 seeded).
func FuzzOpen(f *testing.F) {
	m := fixedScalar(KeySize, 0x10)
	requestID := fixedScalar(IDSize, 0xa0)
	keys, err := DeriveKeys(m, requestID)
	if err != nil {
		f.Fatalf("DeriveKeys: %v", err)
	}
	payload := []byte("seed payload")
	valid, err := Seal(keys.PublicKey, keys.R, requestID, payload)
	if err != nil {
		f.Fatalf("Seal: %v", err)
	}
	f.Add(valid)
	f.Add([]byte{})
	f.Add([]byte{0x01, 0x02})
	f.Add(bytes.Repeat([]byte{0x00}, minEnvelopeLen))
	f.Add(bytes.Repeat([]byte{0xff}, minEnvelopeLen+64))

	f.Fuzz(func(t *testing.T, data []byte) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Open panicked: %v", r)
			}
		}()
		got, err := Open(m, requestID, data)
		if err != nil {
			if !errors.Is(err, ErrInvalidEnvelope) {
				t.Fatalf("Open error %v is not the unified sentinel", err)
			}
			return // errors are always allowed: no detail, no panic
		}
		// Success is only possible for an unmodified valid Seal output:
		// the plaintext must be the seed payload.
		if !bytes.Equal(got, payload) {
			t.Fatalf("Open succeeded on arbitrary input with unexpected plaintext")
		}
	})
}

// FuzzParsePublicFragment: any string must parse without panicking, and a
// successful parse must reproduce the input string exactly.
func FuzzParsePublicFragment(f *testing.F) {
	m := fixedScalar(KeySize, 0x10)
	keys, err := DeriveKeys(m, fixedScalar(IDSize, 0xa0))
	if err != nil {
		f.Fatalf("DeriveKeys: %v", err)
	}
	f.Add("")
	f.Add("2.A.B")
	f.Add(b64uEncode(keys.HPK[:]) + "." + b64uEncode(keys.R))
	f.Add("2." + b64uEncode(keys.HPK[:]) + "." + b64uEncode(keys.R))
	f.Add("\x00\xff/+=")

	f.Fuzz(func(t *testing.T, fragment string) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("ParsePublicFragment panicked: %v", r)
			}
		}()
		hpk, r, err := ParsePublicFragment(fragment)
		if err != nil {
			return
		}
		rebuilt, err := PublicFragment(hpk, r)
		if err != nil {
			t.Fatalf("PublicFragment of a parsed fragment: %v", err)
		}
		if rebuilt != fragment {
			t.Fatalf("strict parse accepted non-canonical input %q", fragment)
		}
	})
}

// FuzzParsePrivateFragment: same contract for the private fragment.
func FuzzParsePrivateFragment(f *testing.F) {
	m := fixedScalar(KeySize, 0x10)
	f.Add("")
	f.Add("2")
	f.Add("2." + b64uEncode(m))
	f.Add("\x00\x2f.-_")

	f.Fuzz(func(t *testing.T, fragment string) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("ParsePrivateFragment panicked: %v", r)
			}
		}()
		m, err := ParsePrivateFragment(fragment)
		if err != nil {
			return
		}
		rebuilt, err := PrivateFragment(m)
		if err != nil {
			t.Fatalf("PrivateFragment of a parsed fragment: %v", err)
		}
		if rebuilt != fragment {
			t.Fatalf("strict parse accepted non-canonical input %q", fragment)
		}
	})
}
