package suite2

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

const b64uAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// nonCanonical returns a base64url string that decodes to the same 32
// bytes as s but does not re-encode to itself: 43 chars cover 258 bits for
// exactly 256 payload bits, so the last character has two unused trailing
// bits and any variant that changes them is non-canonical.
func nonCanonical(s string) string {
	if len(s) != 43 {
		panic("b64u field is not 43 chars")
	}
	v := strings.IndexByte(b64uAlphabet, s[len(s)-1])
	if v < 0 {
		panic("s is not b64u")
	}
	variant := (v & ^0x3) | ((v + 1) & 0x3) // another char with the same significand
	if variant == v {
		variant = (v & ^0x3) | ((v + 2) & 0x3)
	}
	if variant == v {
		panic("no non-canonical variant found")
	}
	return s[:len(s)-1] + string(b64uAlphabet[variant])
}

func TestNonCanonicalHelperWorks(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	mB64 := b64uEncode(m)
	n := nonCanonical(mB64)
	if n == mB64 {
		t.Fatal("helper returned the canonical string")
	}
	// The variant must decode through the base64 core (the strict b64u
	// wrapper would reject it by design) to the same bytes, and re-encode
	// to the canonical original, proving it is non-canonical.
	decoded, err := base64.RawURLEncoding.DecodeString(n)
	if err != nil {
		t.Fatalf("non-canonical variant does not decode: %v", err)
	}
	if !bytes.Equal(decoded, m) {
		t.Fatal("variant decodes to different bytes")
	}
	if b64uEncode(decoded) == n {
		t.Fatal("variant is canonical after all")
	}
}

func TestFragmentRoundTrip(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	keys, err := DeriveKeys(m, fixedScalar(IDSize, 0xa0))
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	pub, err := PublicFragment(keys.HPK[:], keys.R)
	if err != nil {
		t.Fatalf("PublicFragment: %v", err)
	}
	priv, err := PrivateFragment(m)
	if err != nil {
		t.Fatalf("PrivateFragment: %v", err)
	}

	t.Run("shapes", func(t *testing.T) {
		// 3 parts in the public fragment, 2 in the private one; both
		// unpadded: exactly 43 chars per 32-byte field.
		if c := strings.Count(pub, "."); c != 2 {
			t.Fatalf("public fragment has %d dots, want 2", c)
		}
		parts := strings.Split(pub, ".")
		if parts[0] != FragmentVersion {
			t.Fatalf("version part %q, want %q", parts[0], FragmentVersion)
		}
		if len(parts[1]) != 43 || len(parts[2]) != 43 {
			t.Fatalf("b64u field length %d / %d, want 43", len(parts[1]), len(parts[2]))
		}
		if strings.ContainsAny(pub, "+/=") {
			t.Fatal("fragment is not unpadded base64url")
		}
		if c := strings.Count(priv, "."); c != 1 {
			t.Fatalf("private fragment has %d dots, want 1", c)
		}
		if strings.ContainsAny(priv, "+/=") {
			t.Fatal("fragment is not unpadded base64url")
		}
	})

	t.Run("parse matches the built fragment", func(t *testing.T) {
		hpk, r, err := ParsePublicFragment(pub)
		if err != nil {
			t.Fatalf("ParsePublicFragment: %v", err)
		}
		if !bytes.Equal(hpk, keys.HPK[:]) || !bytes.Equal(r, keys.R) {
			t.Fatal("ParsePublicFragment lost data")
		}
		gotM, err := ParsePrivateFragment(priv)
		if err != nil {
			t.Fatalf("ParsePrivateFragment: %v", err)
		}
		if !bytes.Equal(gotM, m) {
			t.Fatal("ParsePrivateFragment lost data")
		}
	})
}

func TestParsePublicFragmentInvalid(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	keys, err := DeriveKeys(m, fixedScalar(IDSize, 0xa0))
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	valid, err := PublicFragment(keys.HPK[:], keys.R)
	if err != nil {
		t.Fatalf("PublicFragment: %v", err)
	}
	hpkB64 := b64uEncode(keys.HPK[:])
	rB64 := b64uEncode(keys.R)

	tests := []struct {
		name     string
		fragment string
	}{
		{"empty", ""},
		{"one part", "2"},
		{"two parts", "2." + hpkB64},
		{"four parts", valid + "." + hpkB64},
		{"wrong version", "1." + hpkB64 + "." + rB64},
		{"no version", "." + hpkB64 + "." + rB64},
		{"version not a number", "two." + hpkB64 + "." + rB64},
		{"padded value", "2." + hpkB64 + "=." + rB64},
		{"trailing garbage", valid + " "},
		{"leading garbage", " " + valid},
		{"bad chars", "2." + strings.Replace(hpkB64, "A", "+", 1) + "." + rB64},
		{"wrong length", "2." + hpkB64[:42] + "." + rB64},
		{"non canonical", "2." + nonCanonical(hpkB64) + "." + rB64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := ParsePublicFragment(tt.fragment); err == nil {
				t.Fatalf("ParsePublicFragment(%q) succeeded, want error", tt.fragment)
			}
		})
	}
}

func TestParsePrivateFragmentInvalid(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	mB64 := b64uEncode(m)
	tests := []struct {
		name     string
		fragment string
	}{
		{"empty", ""},
		{"one part", "2"},
		{"three parts", "2." + mB64 + "." + mB64},
		{"wrong version", "1." + mB64},
		{"no version", "." + mB64},
		{"padded value", "2." + mB64 + "="},
		{"bad chars", "2." + strings.Replace(mB64, "A", "+", 1)},
		{"wrong length", "2." + mB64[:42]},
		{"trailing garbage", "2." + mB64 + "\n"},
		{"non canonical", "2." + nonCanonical(mB64)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParsePrivateFragment(tt.fragment); err == nil {
				t.Fatalf("ParsePrivateFragment(%q) succeeded, want error", tt.fragment)
			}
		})
	}
}

// TestBuildFragmentRejectsSizes checks the build side enforces the exact
// input sizes (§4.2).
func TestBuildFragmentRejectsSizes(t *testing.T) {
	m := fixedScalar(KeySize, 0x10)
	keys, err := DeriveKeys(m, fixedScalar(IDSize, 0xa0))
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	if _, err := PublicFragment(keys.HPK[:KeySize-1], keys.R); err == nil {
		t.Fatal("PublicFragment accepted a 31-byte H(pk)")
	}
	if _, err := PublicFragment(keys.HPK[:], keys.R[:KeySize-1]); err == nil {
		t.Fatal("PublicFragment accepted a short R")
	}
	if _, err := PrivateFragment(m[:KeySize-1]); err == nil {
		t.Fatal("PrivateFragment accepted a short M")
	}
}
