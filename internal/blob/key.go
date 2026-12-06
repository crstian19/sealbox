package blob

import (
	"encoding/base64"
	"errors"
	"strings"

	"github.com/crstian19/sealbox/internal/store"
)

// Key is a validated blob key: "sb/<secret-id-b64u>/<file-id-b64u>".
type Key struct {
	secretID store.ID
	fileID   store.ID
}

// NewKey builds a validated key from the raw secret and file ids. Both ids
// must be exactly store.IDSize bytes.
func NewKey(secretID, fileID store.ID) (Key, error) {
	if len(secretID) != store.IDSize {
		return Key{}, errors.New("blob: secret id must be 16 bytes")
	}
	if len(fileID) != store.IDSize {
		return Key{}, errors.New("blob: file id must be 16 bytes")
	}
	return Key{secretID: secretID, fileID: fileID}, nil
}

// String renders the key as its storage form.
func (k Key) String() string {
	return KeyPrefix + "/" + b64(k.secretID) + "/" + b64(k.fileID)
}

// SecretID returns the raw secret id.
func (k Key) SecretID() store.ID { return append([]byte(nil), k.secretID...) }

// FileID returns the raw file id.
func (k Key) FileID() store.ID { return append([]byte(nil), k.fileID...) }

// ParseKey validates the exact key shape (§6.2): "sb/<b64u 16B>/<b64u 16B>".
// It rejects anything else: no path traversal, no absolute paths, no
// separators inside parts, no non-canonical base64, no padding.
func ParseKey(key string) (Key, error) {
	if key == "" {
		return Key{}, errors.New("blob: empty key")
	}
	if strings.HasPrefix(key, "/") {
		return Key{}, errors.New("blob: absolute path")
	}
	// Go's base64 decoders skip \r and \n per RFC 4648 §3.2, so a key
	// with embedded whitespace would decode. Reject any control or space
	// character explicitly.
	if strings.ContainsAny(key, " \t\r\n") {
		return Key{}, errors.New("blob: key must not contain whitespace")
	}
	parts := strings.Split(key, "/")
	if len(parts) != 3 || parts[0] != KeyPrefix {
		return Key{}, errors.New("blob: key must be sb/<secret-id>/<file-id>")
	}
	sid, err := decodeID(parts[1])
	if err != nil {
		return Key{}, errors.New("blob: secret id must be base64url of 16 bytes")
	}
	fid, err := decodeID(parts[2])
	if err != nil {
		return Key{}, errors.New("blob: file id must be base64url of 16 bytes")
	}
	return Key{secretID: sid, fileID: fid}, nil
}

// decodeID decodes one id part: base64url without padding, exactly 16 bytes.
// Non-canonical forms and padding are rejected.
func decodeID(s string) (store.ID, error) {
	if s == "" {
		return nil, errors.New("empty part")
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		return nil, err
	}
	if len(b) != store.IDSize {
		return nil, errors.New("wrong length")
	}
	return store.ID(b), nil
}

// b64 encodes raw bytes as base64url without padding.
func b64(b store.ID) string {
	return base64.RawURLEncoding.EncodeToString(b)
}
