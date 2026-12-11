package client

import (
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/crstian19/sealbox/internal/suite1"
)

// b64u encodes x as unpadded base64url, the only encoding sealbox uses on the
// wire (§2).
func b64u(x []byte) string {
	return base64.RawURLEncoding.EncodeToString(x)
}

// b64uDecode decodes unpadded base64url strictly: padding, line breaks and
// non-canonical trailing bits are rejected, so two clients cannot disagree
// about the same text.
func b64uDecode(s string) ([]byte, error) {
	out, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		return nil, errors.New("not unpadded base64url")
	}
	return out, nil
}

// decodeSized decodes s as unpadded base64url of exactly n bytes (§2), naming
// the value in the error so a wrong link says which part is wrong.
func decodeSized(s string, n int, noun string) ([]byte, error) {
	b, err := b64uDecode(s)
	if err != nil || len(b) != n {
		return nil, fmt.Errorf("a %s must be %d base64url bytes", noun, n)
	}
	return b, nil
}

// randomKey returns a fresh 32-byte key: K of the link flow (§3.2) or M of
// the request flow (§4.2).
func randomKey() []byte {
	return suite1.RandomBytes(suite1.KeySize)
}
