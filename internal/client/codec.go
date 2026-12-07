package client

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"

	"github.com/crstian19/sealbox/internal/store"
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

// decodeID decodes an id: exactly store.IDSize bytes (§2).
func decodeID(s string) ([]byte, error) {
	id, err := b64uDecode(s)
	if err != nil || len(id) != store.IDSize {
		return nil, fmt.Errorf("an id must be %d base64url bytes", store.IDSize)
	}
	return id, nil
}

// decodeToken decodes a server token: exactly store.TokenSize bytes (§2).
func decodeToken(s string) ([]byte, error) {
	tok, err := b64uDecode(s)
	if err != nil || len(tok) != store.TokenSize {
		return nil, fmt.Errorf("a token must be %d base64url bytes", store.TokenSize)
	}
	return tok, nil
}

// decodeKey decodes a link key: exactly suite1.KeySize bytes (§2).
func decodeKey(s string) ([]byte, error) {
	k, err := b64uDecode(s)
	if err != nil || len(k) != suite1.KeySize {
		return nil, fmt.Errorf("a key must be %d base64url bytes", suite1.KeySize)
	}
	return k, nil
}

// randomBytes returns n fresh bytes from crypto/rand (§2). math/rand is
// forbidden (depguard): ids, keys and tokens must be unpredictable.
func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, fmt.Errorf("get random bytes: %w", err)
	}
	return b, nil
}

// randomKey returns a fresh 32-byte key: K of the link flow (§3.2) or M of
// the request flow (§4.2).
func randomKey() ([]byte, error) {
	return randomBytes(suite1.KeySize)
}
