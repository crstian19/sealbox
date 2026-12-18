package suite1

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
)

// Kind identifies the payload type (§3.4).
type Kind string

const (
	// KindText is a text-only secret.
	KindText Kind = "text"
	// KindFiles is a secret with file attachments.
	KindFiles Kind = "files"
)

// maxFiles bounds the number of file entries (§3.4).
const maxFiles = 50

// Payload is the decrypted manifest (§3.4).
type Payload struct {
	Kind  Kind        `json:"kind"`
	Text  string      `json:"text"`
	Files []FileEntry `json:"files,omitempty"`
}

// FileEntry describes one file in the manifest (§3.4).
type FileEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

// ErrUnknownKind is returned when a payload has an unknown kind.
var ErrUnknownKind = errors.New("suite1: unknown payload kind")

// ErrInvalidPayload is returned when a payload violates a structural rule
// (§3.4): unknown JSON keys, a text payload with files, a files payload with
// no entries or more than maxFiles, a file id that is not unpadded base64u of
// exactly IDSize bytes, a negative size or an empty name.
var ErrInvalidPayload = errors.New("suite1: invalid payload")

// MarshalPayload serialises a payload to JSON, enforcing the same structural
// rules as UnmarshalPayload (§3.4).
func MarshalPayload(p Payload) ([]byte, error) {
	switch p.Kind {
	case KindText, KindFiles:
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, p.Kind)
	}
	switch p.Kind {
	case KindText:
		if len(p.Files) != 0 {
			return nil, fmt.Errorf("%w: text payload has files", ErrInvalidPayload)
		}
	case KindFiles:
		if len(p.Files) < 1 || len(p.Files) > maxFiles {
			return nil, fmt.Errorf("%w: files payload has %d entries, want 1..%d", ErrInvalidPayload, len(p.Files), maxFiles)
		}
		for _, f := range p.Files {
			if err := validateFileEntry(f); err != nil {
				return nil, err
			}
		}
	}
	// No HTML escaping: the payload is encrypted, never embedded in a page, and
	// "\u003c" for "<" would make a page of markup six times its size, past the
	// envelope limit of a text that is within the text limit (§9).
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// UnmarshalPayload deserialises a payload from JSON, rejecting unknown keys,
// keys that are not an exact match, trailing data and every structural rule of
// MarshalPayload (§3.4).
func UnmarshalPayload(data []byte) (Payload, error) {
	var p Payload
	// encoding/json/v2 matches member names exactly (v1 also matches a key
	// that only differs in case) and rejects trailing data, so the strictness
	// the spec needs is the decoder's instead of a second parse of the same
	// bytes. Invalid UTF-8 stays accepted and is mangled to U+FFFD, as the
	// decoder did before: a browser writes a lone surrogate in the text as the
	// escape "\ud800", and that payload must keep opening.
	opts := []jsonv2.Options{
		jsonv2.RejectUnknownMembers(true),
		jsontext.AllowInvalidUTF8(true),
	}
	if err := jsonv2.Unmarshal(data, &p, opts...); err != nil {
		return Payload{}, fmt.Errorf("%w: %w", ErrInvalidPayload, err)
	}
	switch p.Kind {
	case KindText, KindFiles:
	default:
		return Payload{}, fmt.Errorf("%w: %q", ErrUnknownKind, p.Kind)
	}
	switch p.Kind {
	case KindText:
		if len(p.Files) != 0 {
			return Payload{}, fmt.Errorf("%w: text payload has files", ErrInvalidPayload)
		}
	case KindFiles:
		if len(p.Files) < 1 || len(p.Files) > maxFiles {
			return Payload{}, fmt.Errorf("%w: files payload has %d entries, want 1..%d", ErrInvalidPayload, len(p.Files), maxFiles)
		}
		for _, f := range p.Files {
			if err := validateFileEntry(f); err != nil {
				return Payload{}, err
			}
		}
	}
	return p, nil
}

// validateFileEntry enforces the per-entry rules of §3.4.
func validateFileEntry(f FileEntry) error {
	// Reject the id the way every other id parser in the codebase does
	// (internal/secret/api.go b64u, internal/blob/key.go): no line break (the
	// base64 decoder would silently skip "\r"/"\n"), and Strict() so non-zero
	// trailing bits do not decode to a canonical id under a different text.
	if strings.ContainsAny(f.ID, "\r\n") {
		return fmt.Errorf("%w: file id %q has a line break", ErrInvalidPayload, f.ID)
	}
	id, err := base64.RawURLEncoding.Strict().DecodeString(f.ID)
	if err != nil || len(id) != IDSize {
		return fmt.Errorf("%w: file id %q is not %d base64url bytes without padding", ErrInvalidPayload, f.ID, IDSize)
	}
	if f.Name == "" {
		return fmt.Errorf("%w: empty file name", ErrInvalidPayload)
	}
	if f.Size < 0 {
		return fmt.Errorf("%w: negative size %d", ErrInvalidPayload, f.Size)
	}
	return nil
}
