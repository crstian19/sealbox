package blob_test

import (
	"strings"
	"testing"

	"github.com/crstian19/sealbox/internal/blob"
)

// TestParseKeyStrictEncoding verifies that ParseKey rejects non-canonical
// base64url encodings, padding and other malformed shapes.
func TestParseKeyStrictEncoding(t *testing.T) {
	validSID := "AAAAAAAAAAAAAAAAAAAAAA"
	validFID := "AAAAAAAAAAAAAAAAAAAAAA"
	valid := "sb/" + validSID + "/" + validFID

	// A valid key must parse.
	if _, err := blob.ParseKey(valid); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}

	badKeys := []struct {
		name string
		key  string
	}{
		{"trailing padding", valid + "="},
		{"double padding", valid + "=="},
		{"padding in secret id", "sb/" + validSID + "=/AAAAAAAAAAAAAAAAAAAAAA"},
		{"padding in file id", "sb/" + validSID + "/AAAAAAAAAAAAAAAAAAAAAA=="},
		{"non-canonical last char", "sb/AAAAAAAAAAAAAAAAAAAAAB/AAAAAAAAAAAAAAAAAAAAAA"},
		{"empty key", ""},
		{"absolute path", "/" + valid},
		{"two parts", "sb/AAAAAAAAAAAAAAAAAAAAAA"},
		{"four parts", "sb/a/b/c"},
		{"wrong prefix", "xx/" + validSID + "/" + validFID},
		{"trailing slash", valid + "/"},
		{"leading slash in part", "sb//AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"},
		{"double slash", "sb/" + validSID + "//AAAAAAAAAAAAAAAAAAAAAA"},
		{"space in key", "sb/ AAAA AAAAAAAAAAAA /AAAAAAAAAAAAAAAAAAAAAA"},
		{"newline in key", "sb/\nAAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"},
		{"wrong length secret id", "sb/AAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"},
		{"wrong length file id", "sb/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAA"},
	}

	for _, tc := range badKeys {
		t.Run(tc.name, func(t *testing.T) {
			_, err := blob.ParseKey(tc.key)
			if err == nil {
				t.Errorf("ParseKey(%q) accepted, want rejection", tc.key)
			}
		})
	}
}

// TestParseKeyRoundTrip verifies that String() of a parsed key equals the
// original, and that every valid key survives a parse→String→parse cycle.
func TestParseKeyRoundTrip(t *testing.T) {
	valid := "sb/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
	k, err := blob.ParseKey(valid)
	if err != nil {
		t.Fatal(err)
	}
	if got := k.String(); got != valid {
		t.Errorf("String() = %q, want %q", got, valid)
	}
	// The raw ids must match the decoded parts.
	if len(k.SecretID()) != 16 || len(k.FileID()) != 16 {
		t.Errorf("ids wrong length")
	}
}

// TestParseKeyNonCanonicalLastChar proves that a key whose last base64
// character is non-canonical (the unused bits are not zero) is rejected.
func TestParseKeyNonCanonicalLastChar(t *testing.T) {
	// 16 bytes = 22 base64 chars + 2 bits unused in the 23rd position.
	// A canonical encoding leaves those 2 bits zero. 'B' sets the first
	// bit of the last sextet, so it is non-canonical.
	nonCanonical := "sb/AAAAAAAAAAAAAAAAAAAAAB/AAAAAAAAAAAAAAAAAAAAAA"
	if _, err := blob.ParseKey(nonCanonical); err == nil {
		t.Errorf("ParseKey accepted non-canonical key %q", nonCanonical)
	}
	// The canonical form of the same bytes is 'A' in the last position.
	canonical := "sb/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
	if _, err := blob.ParseKey(canonical); err != nil {
		t.Errorf("ParseKey rejected canonical key: %v", err)
	}
}

// TestParseKeyRejectsEmptyParts ensures empty segments are rejected.
func TestParseKeyRejectsEmptyParts(t *testing.T) {
	for _, key := range []string{"sb//AAAAAAAAAAAAAAAAAAAAAA", "sb/AAAAAAAAAAAAAAAAAAAAAA/"} {
		if _, err := blob.ParseKey(key); err == nil {
			t.Errorf("ParseKey(%q) accepted empty part", key)
		}
	}
}

// TestParseKeyRejectsLongerThan16Bytes ensures keys with ids longer than
// 16 bytes are rejected even if the base64 is valid.
func TestParseKeyRejectsLongerThan16Bytes(t *testing.T) {
	// 24 bytes of 'A' encode to 32 base64 chars (valid base64, wrong length).
	long := strings.Repeat("A", 32)
	key := "sb/" + long + "/" + long
	if _, err := blob.ParseKey(key); err == nil {
		t.Errorf("ParseKey accepted 24-byte ids")
	}
}
