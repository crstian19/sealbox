package valkeystore

import (
	"bytes"
	"strings"
	"testing"
)

// TestHashHexEq covers the constant-time comparison of a stored token hash
// with the hash of a request token, the check Meta and Read make (§3.3): the
// hash of the right token matches and nothing else does, whatever its shape.
func TestHashHexEq(t *testing.T) {
	token := bytes.Repeat([]byte{0x11}, 32)
	other := bytes.Repeat([]byte{0x22}, 32)
	stored := hashHex(hashToken(token))

	cases := []struct {
		name   string
		stored string
		raw    []byte
		want   bool
	}{
		{"same token", stored, token, true},
		{"other token", stored, other, false},
		{"stored hash of the other token", hashHex(hashToken(other)), token, false},
		{"empty stored hash", "", token, false},
		{"truncated stored hash", stored[:len(stored)-1], token, false},
		{"stored hash without its leading byte", stored[1:], token, false},
		{"empty token", hashHex(hashToken(nil)), nil, true},
		{"empty token, other stored hash", stored, nil, false},
		{"upper case hex never matches", strings.ToUpper(stored), token, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hashHexEq(tc.stored, tc.raw); got != tc.want {
				t.Errorf("hashHexEq(%q, %x) = %v, want %v", tc.stored, tc.raw, got, tc.want)
			}
		})
	}
}
