package suite1

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// payloadKeys are the exact JSON keys of a payload. The decoder rejects any
// other key, including one that only matches case-insensitively.
var payloadKeys = map[string]bool{"kind": true, "text": true, "files": true}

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
	return json.Marshal(p)
}

// UnmarshalPayload deserialises a payload from JSON, rejecting unknown keys,
// trailing data and every structural rule of MarshalPayload (§3.4).
func UnmarshalPayload(data []byte) (Payload, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var p Payload
	if err := dec.Decode(&p); err != nil {
		if strings.Contains(err.Error(), "unknown field") {
			return Payload{}, fmt.Errorf("%w: %w", ErrInvalidPayload, err)
		}
		return Payload{}, fmt.Errorf("suite1: unmarshal payload: %w", err)
	}
	// Reject anything after the top-level value except whitespace.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Payload{}, fmt.Errorf("%w: trailing data", ErrInvalidPayload)
	}
	// The decoder matches field names case-insensitively, so {"KIND":"text"}
	// would decode into KindText while JavaScript sees no "kind". Reject keys
	// that are not an exact match, at the top level and in every file entry.
	if err := checkExactKeys(data); err != nil {
		return Payload{}, err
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

// fileEntryKeys are the exact JSON keys of a file entry.
var fileEntryKeys = map[string]bool{"id": true, "name": true, "type": true, "size": true}

// checkExactKeys rejects keys that encoding/json would only accept through
// its case-insensitive matching.
func checkExactKeys(data []byte) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return fmt.Errorf("suite1: unmarshal payload: %w", err)
	}
	for key := range top {
		if !payloadKeys[key] {
			return fmt.Errorf("%w: unknown key %q", ErrInvalidPayload, key)
		}
	}
	files, ok := top["files"]
	if !ok {
		return nil
	}
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(files, &entries); err != nil {
		return fmt.Errorf("%w: files is not an array of objects", ErrInvalidPayload)
	}
	for _, e := range entries {
		for key := range e {
			if !fileEntryKeys[key] {
				return fmt.Errorf("%w: unknown file key %q", ErrInvalidPayload, key)
			}
		}
	}
	return nil
}

// validateFileEntry enforces the per-entry rules of §3.4.
func validateFileEntry(f FileEntry) error {
	id, err := base64.RawURLEncoding.DecodeString(f.ID)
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
