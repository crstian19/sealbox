// Request-a-secret storage (§4 of the protocol spec).
//
// A request record is keyed under the same hash-tag scheme as secrets so the
// Lua scripts land in the same slot on Valkey / Redis Cluster:
//
//	sb:{<id>}:q — the request record
//
// Fields: ch (H(creator_token)), rh (H(read_token)), ph (H(respond_token)),
// pk (the X-Wing public key, base64url), env (the response envelope,
// base64url), state (pending, open, answered), pendingUntil and expiresAt
// (epoch ms). the protocol spec §6.1 documents the key and every field.
//
// Error discipline matches secrets: every failure a caller can trigger
// (unknown id, wrong token, expired, answered, not open) returns the
// identical sentinel ErrNotFound. Bad input is ErrInvalid (a 400, never a
// 404).

package store

import (
	"context"
	"crypto/sha256"
	"time"
)

// RequestState is the lifecycle of a request record (§4): pending while the
// requester completes it, open while it accepts one response, and answered
// once the first response lands. An expired request is deleted, so its state
// is never observable: every operation returns ErrNotFound instead.
type RequestState string

const (
	// RequestStatePending is a reserved request with no public key yet (§4.2).
	RequestStatePending RequestState = "pending"
	// RequestStateOpen is a completed request that can be answered (§4.2).
	RequestStateOpen RequestState = "open"
	// RequestStateAnswered is a request whose first response has landed (§4.3).
	RequestStateAnswered RequestState = "answered"
)

// XWingPublicKeySize is the size of an X-Wing public key in bytes (§4.1):
// the ML-KEM-768 encapsulation key (1184 bytes) followed by the X25519 public
// key (32 bytes). The API layer validates that the ML-KEM part parses; the
// store checks only the total length.
const XWingPublicKeySize = 1184 + 32

// RequestReserved is the output of ReserveRequest. The creator token is
// returned exactly once; only its SHA-256 hash is stored (§2).
type RequestReserved struct {
	// ID is the server-generated request id (§2).
	ID ID
	// CreatorToken authorises the completion while the record is pending (§4.2).
	CreatorToken []byte
}

// RequestCompletion is the input of CompleteRequest (§4.2). ReadHash and
// RespondHash are the SHA-256 hashes of the read and respond tokens; the raw
// tokens never reach the server (§4.2).
type RequestCompletion struct {
	// PK is the X-Wing public key (§4.1): exactly XWingPublicKeySize bytes.
	PK []byte
	// ReadHash is H(read_token) (§4.2).
	ReadHash []byte
	// RespondHash is H(respond_token) (§4.2).
	RespondHash []byte
	// TTL is the request lifetime from completion (§4.3, default 7 days).
	TTL time.Duration
}

// RequestStore is the request-a-secret storage contract (§4). One backend
// implements it; the conformance suite in internal/store/storetest checks the
// semantics for both the in-memory and the Valkey backends.
type RequestStore interface {
	// ReserveRequest creates a pending record with a server-generated id and
	// creator token (crypto/rand). Only the hash of the creator token is
	// stored; the token is returned once (§2). The record expires after the
	// short pending window unless completed.
	ReserveRequest(ctx context.Context) (RequestReserved, error)

	// CompleteRequest stores the X-Wing public key and the read/respond token
	// hashes while the record is pending, authorised by the creator token,
	// and turns the record open with the given TTL (§4.2, §4.3).
	CompleteRequest(ctx context.Context, id ID, creatorToken []byte, c RequestCompletion) error

	// RequestKey returns the X-Wing public key for the respond token, only
	// while the record is open (§4.2). It never burns and never answers.
	RequestKey(ctx context.Context, id ID, respondToken []byte) ([]byte, error)

	// Respond stores the response envelope and turns the record answered,
	// authorised by the respond token, only while open. First write wins:
	// a second respond returns ErrNotFound (§4.3).
	Respond(ctx context.Context, id ID, respondToken []byte, envelope []byte) error

	// ReadResponse returns the envelope and deletes the record (one view),
	// authorised by the read token, only when answered (§4.3).
	ReadResponse(ctx context.Context, id ID, readToken []byte) ([]byte, error)
}

// ValidateRequestCompletion is the shared input validation used by every
// CompleteRequest implementation (§4). Bad input is ErrInvalid, never
// ErrNotFound. The TTL hard max is store.MaxExpiry (§9, 30 days); the
// instance may cap it lower with SEALBOX_REQUEST_MAX_TTL, and the API layer
// enforces that lower cap.
func ValidateRequestCompletion(c RequestCompletion) error {
	if len(c.PK) != XWingPublicKeySize {
		return ErrInvalidf("pk must be %d bytes", XWingPublicKeySize)
	}
	if len(c.ReadHash) != sha256.Size {
		return ErrInvalidf("read hash must be %d bytes", sha256.Size)
	}
	if len(c.RespondHash) != sha256.Size {
		return ErrInvalidf("respond hash must be %d bytes", sha256.Size)
	}
	if c.TTL <= 0 || c.TTL > MaxExpiry {
		return ErrInvalidf("ttl out of range")
	}
	return nil
}
