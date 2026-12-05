package suite1

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Kind identifies the payload type (§3.4).
type Kind string

const (
	// KindText is a text-only secret.
	KindText Kind = "text"
	// KindFiles is a secret with file attachments.
	KindFiles Kind = "files"
)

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

// MarshalPayload serialises a payload to JSON, rejecting unknown kinds.
func MarshalPayload(p Payload) ([]byte, error) {
	switch p.Kind {
	case KindText, KindFiles:
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, p.Kind)
	}
	return json.Marshal(p)
}

// UnmarshalPayload deserialises a payload from JSON, rejecting unknown kinds.
func UnmarshalPayload(data []byte) (Payload, error) {
	var p Payload
	if err := json.Unmarshal(data, &p); err != nil {
		return Payload{}, fmt.Errorf("suite1: unmarshal payload: %w", err)
	}
	switch p.Kind {
	case KindText, KindFiles:
	default:
		return Payload{}, fmt.Errorf("%w: %q", ErrUnknownKind, p.Kind)
	}
	return p, nil
}
