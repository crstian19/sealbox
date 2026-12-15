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
	// RequestStateResponding is a request whose response a sender has
	// reserved: the response is in progress, its files are being uploaded
	// and only the holder of the response upload token may finish it (§4.3).
	RequestStateResponding RequestState = "responding"
	// RequestStateAnswered is a request whose response is complete (§4.3).
	RequestStateAnswered RequestState = "answered"
)

// XWingPublicKeySize is the size of an X-Wing public key in bytes (§4.1):
// the ML-KEM-768 encapsulation key (1184 bytes) followed by the X25519 public
// key (32 bytes). The API layer validates that the ML-KEM part parses; the
// store checks only the total length.
const XWingPublicKeySize = 1184 + 32

// LapseGrace is how long the blobs of a lapsed response reservation stay
// protected before the janitor may delete them (§6.2). A sender's upload can
// still be streaming when its reservation lapses, so the grace covers the
// longest transfer a route admits (TransferTimeout, 10 minutes): a sweep
// never races an upload that started while the reservation was live.
const LapseGrace = 10 * time.Minute

// LapseHold is how long the store remembers which response files a lapsed
// reservation declared, counted from the lapse. It is twice the largest
// janitor interval (SEALBOX_JANITOR_INTERVAL, at most 1 hour), so a sweep
// always lands after the grace while the entry is still there, and it bounds
// what a request that keeps being claimed can add: at most ten file ids every
// reservation window, for two hours.
const LapseHold = 2 * time.Hour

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

	// Respond stores a text-only response envelope and turns the record
	// answered, authorised by the respond token, only while open. First write
	// wins: a second respond returns ErrNotFound (§4.3). The envelope counts
	// against the stored-bytes account until the record dies (§9).
	Respond(ctx context.Context, id ID, respondToken []byte, envelope []byte) error

	// AdminBurn deletes a request by id without a token, for the operator
	// command (§4.3, §5, §11). It removes a live record in any state together
	// with its grants, grant index, tombstone and lapsed-file hash, and frees
	// any bytes its response reservation holds. A request already read whose
	// grants or tombstone are still alive is cleaned up too. Any other absent
	// id returns ErrNotFound.
	AdminBurn(ctx context.Context, id ID) error

	// ReserveResponse claims the response for one sender when the response
	// carries files (§4.3): it turns an open record responding, declares the
	// files and returns a fresh upload token that authorises the uploads of
	// that reservation. First write wins: only one sender can reserve, and a
	// second reservation returns ErrNotFound. A reservation that is not
	// completed within window lapses and the record is open again, so an
	// abandoned upload never locks the request until its TTL. envelopeBytes is
	// the largest envelope CompleteResponse may store: the stored-bytes account
	// holds it with the files from the reservation on (§9).
	ReserveResponse(ctx context.Context, id ID, respondToken []byte, files []DeclaredFile, envelopeBytes uint64, window time.Duration) (ResponseReserved, error)

	// ResponseMeta returns the public metadata of a completed response for
	// the read token: the declared padded sizes the reader needs to choose a
	// sink before it spends the single view (§3.6, §4.3). It never burns and
	// never returns the envelope. Only an answered record has metadata.
	ResponseMeta(ctx context.Context, id ID, readToken []byte) (ResponseMeta, error)

	// PendingResponseUpload returns what the sender declared for one response
	// file and whether its blob is already committed, authorised by the
	// response upload token (§4.3). A live reservation answers for every
	// declared file; an answered response only for a file it committed.
	// Everything else (unknown id, wrong token, wrong file id, a lapsed
	// reservation) is ErrNotFound.
	PendingResponseUpload(ctx context.Context, id ID, uploadToken []byte, fileID []byte) (PendingUpload, error)

	// ExtendResponseUpload is PendingResponseUpload for an upload that runs: it
	// also moves the end of the reservation, and of its declared bytes, to
	// ExtendedDeadline. A committed file moves nothing.
	ExtendResponseUpload(ctx context.Context, id ID, uploadToken []byte, fileID []byte) (PendingUpload, error)

	// MarkResponseFileUploaded marks one declared response file uploaded,
	// authorised by the response upload token, while the response is being
	// uploaded (§4.3). Once the response is answered, a file it already
	// committed answers nil again, so a retried upload never looks
	// uncommitted. Every refusal that depends on the record, its token or its
	// state (unknown id, wrong token, file not declared, wrong state) returns
	// ErrNotFound; only backend faults return another error.
	MarkResponseFileUploaded(ctx context.Context, id ID, uploadToken []byte, fileID []byte) error

	// CompleteResponse stores the response envelope and turns the record
	// answered, authorised by the response upload token, only while
	// responding and only when every declared file is uploaded (§4.3).
	CompleteResponse(ctx context.Context, id ID, uploadToken []byte, envelope []byte) error

	// ReadResponse returns the envelope and deletes the record (one view),
	// authorised by the read token, only when answered (§4.3). With files it
	// also returns one download grant per declared file and keeps the blobs
	// alive for GrantTTL through a request tombstone.
	ReadResponse(ctx context.Context, id ID, readToken []byte) (ResponseRead, error)

	// RequestFileGrant reports whether the grant is a live download grant for
	// exactly this request id and file id, and returns nil if it is. The
	// download route and the janitor use it (§4.3, §6.2).
	RequestFileGrant(ctx context.Context, id ID, fileID []byte, grant []byte) error

	// ExistsRequest reports whether the request has a live record in any
	// state (§6.2). The janitor uses it to keep blobs of a request that is
	// still open or answering.
	ExistsRequest(ctx context.Context, id ID) (bool, error)

	// HasRequestTombstone reports whether the request has a live tombstone
	// (§6.1, §6.2). The janitor uses it to keep blobs of a response that was
	// read less than GrantTTL ago, so the downloads can finish.
	HasRequestTombstone(ctx context.Context, id ID) (bool, error)

	// AbandonedResponseFile reports whether the file id was declared by a
	// response reservation that lapsed without completing and the lapse grace
	// window (LapseGrace) has passed, so the janitor may delete its blob
	// (§4.3, §6.2). It returns false for a file a live or a completed
	// response declares, and false for an unknown id or file id: the janitor
	// only deletes what it knows to be abandoned.
	AbandonedResponseFile(ctx context.Context, id ID, fileID []byte) (bool, error)
}

// ResponseReserved is the output of ReserveResponse (§4.3). The upload token
// authorises every blob upload of the response and its completion; only its
// hash is stored, and it is useless once the response is complete.
type ResponseReserved struct {
	// UploadToken is the raw response upload token, returned exactly once.
	UploadToken []byte
	// ExpiresAt is when the reservation lapses (min of the response window
	// and the request expiry); after it the request is open again.
	ExpiresAt time.Time
}

// ResponseMeta is the public metadata of a completed response (§4.3). It
// carries only the declared padded sizes, never a file name, envelope or
// blob content.
type ResponseMeta struct {
	// Files lists the declared files in declaration order.
	Files []MetaFile
	// ExpiresAt is when the request expires.
	ExpiresAt time.Time
}

// ResponseRead is the output of a successful ReadResponse (§4.3). The grant
// tokens are raw bytes returned once; only their hashes are stored.
type ResponseRead struct {
	// Envelope is the response envelope bytes (§4.3).
	Envelope []byte
	// FileGrants[i].FileID matches the declared file order; Grant is the raw
	// download credential.
	FileGrants []FileGrant
}

// ValidateResponseFiles is the shared validation of the files a response
// declares (§4.3, §9). It uses the same bounds as a secret (count, per-file
// padded size and total declared size) and adds the one rule of a response:
// it declares at least one file. Bad input is ErrInvalid, never ErrNotFound.
func ValidateResponseFiles(files []DeclaredFile) error {
	if len(files) == 0 {
		return ErrInvalidf("a file response declares at least one file")
	}
	return validateDeclaredFiles(files)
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
