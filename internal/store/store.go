// Package store is the storage contract every sealbox backend implements.
// The in-memory backend in this package serves development and tests; the
// Valkey backend (§6.1 of the protocol spec) implements the same interface and
// runs the conformance suite in internal/store/storetest.
//
// Error discipline: every failure a caller can trigger (unknown id, wrong
// token, expired, burned, not ready, pending, grant mismatch) returns the
// identical sentinel ErrNotFound, so callers cannot tell the failures apart.
// Only context errors and real backend faults are different.
package store

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

// ErrNotFound is the one error every failed secret operation returns:
// unknown id, wrong token, expired record, burned record, not ready,
// pending record, wrong grant. Callers must not be able to tell those apart.
var ErrNotFound = errors.New("store: not found")

// IDSize is the size of a secret id in bytes (§2 of the protocol spec).
const IDSize = 16

// TokenSize is the size of every server-generated or browser-derived token
// (§2): creator, manage, lookup, read and grant tokens.
const TokenSize = 32

// GrantTTL is how long a read grant stays valid (§6.1): ten minutes.
const GrantTTL = 10 * time.Minute

// PendingTTL is how long a record may stay pending at most (§3.1). One that
// declares files expires sooner when no upload runs, see UploadIdleTTL.
const PendingTTL = 15 * time.Minute

// UploadIdleTTL is how long declared files may wait with no upload running
// (§3.1, §9): for the first one, between two, and before the completion. An
// upload in flight keeps moving the deadline, so a slow client keeps its
// declaration and an abandoned one gives its bytes back after two minutes. A
// browser needs seconds between those steps: it only encrypts the next file.
const UploadIdleTTL = 2 * time.Minute

// maxUploadExtension is how far uploads can move that deadline in total: a
// record with files never waits longer than PendingTTL, however slowly its
// uploads drip.
const maxUploadExtension = PendingTTL - UploadIdleTTL

// PendingWindow is how long a reservation may wait for its completion: the
// idle window when it declares files, PendingTTL when it holds no bytes.
func PendingWindow(files []DeclaredFile) time.Duration {
	if len(files) > 0 {
		return UploadIdleTTL
	}
	return PendingTTL
}

// ExtendedDeadline is the new deadline of a declaration that has an upload
// running: one idle window from now, never past what first, the deadline it was
// reserved with, allows, nor past the record's expiry.
func ExtendedDeadline(now, first, expiresAt time.Time) time.Time {
	end := now.Add(UploadIdleTTL)
	for _, limit := range []time.Time{first.Add(maxUploadExtension), expiresAt} {
		if limit.Before(end) {
			end = limit
		}
	}
	return end
}

// Hard limits (§9). Values outside these bounds are rejected at Reserve with
// ErrInvalid, never ErrNotFound: bad input is a 400, not a 404.
const (
	// MaxViews bounds views_total (§9).
	MaxViews = 1000
	// MaxExpiry bounds the expiry (§9).
	MaxExpiry = 30 * 24 * time.Hour
	// MaxFailedAttempts bounds max_failed_attempts (§9).
	MaxFailedAttempts = 20
	// MaxFiles bounds the declared file count (§9).
	MaxFiles = 50
	// MaxDeclaredSize bounds one declared padded blob size (§9): 1 GiB of
	// content plus the padding overhead the client adds (16-byte block
	// alignment plus a 16 KiB chunk framing). The exact bound is
	// 1<<30 + 16 + 16*1024; document it in spec §9.
	MaxDeclaredSize uint64 = 1<<30 + 16 + 16*1024
	// MaxTotalDeclaredSize bounds the total declared padded size per secret
	// (§9: SEALBOX_MAX_UPLOAD_BYTES hard max 2 GiB).
	MaxTotalDeclaredSize uint64 = 2 << 30
)

// ID is a secret id as raw bytes (§2). Ids are never used as labels, log
// values or metric keys.
type ID []byte

// String renders the id as base64url without padding, for tests and
// debugging only. Never log it.
func (id ID) String() string { return base64.RawURLEncoding.EncodeToString(id) }

// Clock injects time. Tests advance it; production uses the real clock.
type Clock interface {
	Now() time.Time
}

// State is the lifecycle of a record (§3.7).
type State string

const (
	// StatePending is a reserved secret with no envelope yet (§3.1).
	StatePending State = "pending"
	// StateReady is a completed secret that can be read (§3.1).
	StateReady State = "ready"
	// StateRead is a secret whose every view was spent; the record is
	// deleted and the receipt lives (§3.7).
	StateRead State = "read"
	// StateBurned is a secret deleted with a read or manage token (§5).
	StateBurned State = "burned"
	// StateExpired is a secret past its expiry (§6.1).
	StateExpired State = "expired"
)

// KDFParams carries the Argon2id parameters and salt for a password-protected
// secret (§3.3). A nil KDFParams means no password.
type KDFParams struct {
	MemoryKiB uint32
	Time      uint32
	Threads   uint32
	Salt      []byte
}

// DeclaredFile is one file the creator declared at reserve time: the file id
// (16 random bytes, §2) and its declared padded blob size (§3.6:
// 16 + padded_len + 16 × chunks). Blob upload itself comes later; the status
// marks a file uploaded with MarkFileUploaded.
type DeclaredFile struct {
	// FileID is 16 random bytes chosen by the browser (§2).
	FileID []byte
	// PaddedSize is the declared padded blob size in bytes.
	PaddedSize uint64
}

// PendingUpload is what an upload route needs to know about one declared file
// before it reads the body.
type PendingUpload struct {
	// PaddedSize is the declared padded blob size of the file in bytes.
	PaddedSize uint64
	// Declared is what the record holds in the stored-bytes account: every
	// declared file and the room for its envelope.
	Declared uint64
	// Committed reports that the blob is stored and marked: there is nothing
	// left to upload.
	Committed bool
}

// Reservation is the input of Reserve.
type Reservation struct {
	// Views is the total view count (§9 default 1).
	Views int
	// Expiry is the lifetime of the secret from creation (§9 default 24h).
	Expiry time.Duration
	// MaxFailedAttempts burns the record after this many wrong read tokens;
	// 0 disables it (§5 "Failed attempts").
	MaxFailedAttempts int
	// Files declares the files and their padded sizes (§3.1 step 4).
	Files []DeclaredFile
	// EnvelopeBytes is the largest envelope the record may receive. The
	// stored-bytes account holds it with the files from the reservation on, so
	// completing a record never needs more room (§9).
	EnvelopeBytes uint64
}

// Reserved is the output of Reserve. The tokens are returned exactly once;
// only their SHA-256 hashes are stored (§2). Srv is the server key share
// the creator needs to derive file keys at creation time (§3.3): the same
// trust level as the read side, where read returns it too.
type Reserved struct {
	// ID is the server-generated secret id (§2).
	ID ID
	// CreatorToken authorises uploads while the record is pending (§2).
	CreatorToken []byte
	// ManageToken authorises status and burn (§3.7).
	ManageToken []byte
	// Srv is the server key share the creator needs to derive file keys (§3.3).
	Srv []byte
}

// Meta is the public metadata of a ready secret (§3.3). It never carries the
// envelope, srv, token hashes or blob content.
type Meta struct {
	// KDF carries the Argon2id parameters and salt when a password is set
	// (§3.3). A nil KDF means no password.
	KDF *KDFParams
	// ExpiresAt is when the record expires (§3.7).
	ExpiresAt time.Time
	// ViewsLeft is the views remaining (§3.7).
	ViewsLeft int
	// Files lists the declared padded blob sizes in declaration order (§3.6).
	// The client needs the sizes to pick a sink.
	Files []MetaFile
}

// MetaFile is one declared file as exposed by Meta.
type MetaFile struct {
	// FileID is the declared file id.
	FileID []byte
	// PaddedSize is the declared padded blob size.
	PaddedSize uint64
}

// Grant is one download or envelope credential: the raw bytes (returned once)
// and the expiry (§6.1).
type Grant struct {
	// Token is the raw grant token. Only its hash is stored.
	Token []byte
	// ExpiresAt is when the grant dies (§6.1).
	ExpiresAt time.Time
}

// ReadResult is the output of a successful Read (§6.1). The tokens are raw
// bytes returned once; only their hashes are stored.
type ReadResult struct {
	// Envelope is the envelope bytes (§3.5).
	Envelope []byte
	// Srv is the server key share (§2). It never leaves except here.
	Srv []byte
	// EnvelopeGrant re-fetches envelope and srv for GrantTTL (§5).
	EnvelopeGrant Grant
	// FileGrants[i].FileID matches the declared file order; Token is the raw
	// download credential (§6.1).
	FileGrants []FileGrant
	// ViewsLeft is the views remaining after this read (§3.7).
	ViewsLeft int
}

// FileGrant is one download credential (§6.1).
type FileGrant struct {
	// FileID is the file the grant downloads.
	FileID []byte
	// Grant is the raw credential.
	Grant Grant
}

// EnvelopeResult is the output of Envelope: the re-fetch on the last view.
type EnvelopeResult struct {
	// Envelope is the envelope bytes.
	Envelope []byte
	// Srv is the server key share.
	Srv []byte
}

// Status is the output of Status (§3.7). It never returns the envelope, srv,
// metadata or blobs.
type Status struct {
	// State is the lifecycle state (§3.7).
	State State
	// ViewsLeft is the views remaining.
	ViewsLeft int
	// ViewsTotal is the declared view count.
	ViewsTotal int
	// CreatedAt is when the record was reserved.
	CreatedAt time.Time
	// ExpiresAt is the original expiry.
	ExpiresAt time.Time
	// FirstReadAt is the first successful read, zero if unread.
	FirstReadAt time.Time
	// BurnedAt is when the record was burned, zero if not burned.
	BurnedAt time.Time
}

// ErrInvalid marks bad input that must become a 400, never ErrNotFound. It
// wraps a reason; the reason is safe to log because it never carries ids.
var ErrInvalid = errors.New("store: invalid input")

// ErrFull marks a backend that has reached its hard cap (record count or
// byte limit). It maps to a uniform 503, never ErrNotFound: a full backend
// is temporary, not a missing secret.
var ErrFull = errors.New("store: backend full")

// ErrStoredBytesFull marks a reservation refused because the instance-wide
// account of declared padded bytes is full (SEALBOX_MAX_STORED_BYTES, §9). It
// maps to the uniform 429 every other limit returns, never to ErrNotFound and
// never to the 503 of ErrFull: the cap is a quota, and a quota refusal is
// identical whether or not the id exists.
var ErrStoredBytesFull = errors.New("store: stored bytes full")

// Reclaimer frees the bytes of records whose deadline passed while no
// operation touched them (§9). The janitor calls it on every sweep, so a
// quiet instance returns the bytes without waiting for the next reservation;
// both backends also reclaim inside the reservation that checks the cap, so
// the account is correct at every decision point even without a sweep.
//
// A record's declared bytes are freed once, when the record dies (burn, last
// read, expiry, lapsed response reservation). Deleting the blob of a record
// that is already gone must not free them again, which is why the janitor
// does not decrement per blob.
type Reclaimer interface {
	ReclaimExpired(ctx context.Context) error
}

// ErrInvalidf returns a wrapped ErrInvalid with a reason that must never
// contain an id, a token, an envelope or file content.
func ErrInvalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Store is the secrets storage contract (§6.1). One backend implements it
// for every secret; the conformance suite in internal/store/storetest checks
// the semantics.
type Store interface {
	// Reserve creates a pending record with server-generated id, creator
	// token, manage token and srv (crypto/rand). It returns the id and the
	// raw tokens once; only SHA-256 hashes are stored (§2, §3.1).
	Reserve(ctx context.Context, r Reservation) (Reserved, error)

	// Complete stores the lookup and read token hashes, the public metadata
	// and the envelope while the record is pending, authorised by the
	// creator token, and turns the record ready. With declared files, the
	// record becomes ready only when every file is marked uploaded (§3.1).
	Complete(ctx context.Context, id ID, creatorToken []byte, c Completion) error

	// MarkFileUploaded marks one declared file uploaded, authorised by the
	// creator token, while the record is pending (§3.1 step 4). Once the
	// record is ready, a file it already committed answers nil again, so a
	// retried upload of that file never looks uncommitted. Every refusal that
	// depends on the record, its token or its state (unknown id, wrong token,
	// file not declared, wrong state) returns ErrNotFound; only backend faults
	// return another error.
	MarkFileUploaded(ctx context.Context, id ID, creatorToken []byte, fileID []byte) error

	// Meta returns the public metadata for the lookup token (§3.3). It never
	// burns and never reads.
	Meta(ctx context.Context, id ID, lookupToken []byte) (Meta, error)

	// Read performs one atomic view (§6.1): check ready, compare the read
	// token hash, spend a view, update the receipt, create grants. It burns
	// at max_failed_attempts wrong tokens (0 = off).
	Read(ctx context.Context, id ID, readToken []byte) (ReadResult, error)

	// Envelope re-fetches the envelope and srv with one envelope grant for
	// GrantTTL after the last read (§5).
	Envelope(ctx context.Context, id ID, grant []byte) (EnvelopeResult, error)

	// Status returns the receipt (§3.7): state, views, timestamps. It never
	// returns the envelope, srv or metadata.
	Status(ctx context.Context, id ID, manageToken []byte) (Status, error)

	// Burn deletes the record, every outstanding grant and the tombstone
	// (§5 DELETE). Authorised by the manage token only: the read token is
	// derived from the link key and the password, so accepting it would turn
	// DELETE into an uncounted password-guess oracle. The receipt lives until
	// the original expiry.
	Burn(ctx context.Context, id ID, token []byte) error

	// AdminBurn deletes a secret by id without a token, for the operator
	// command (§5, §11). It removes a live record, every outstanding grant and
	// the tombstone, frees the record's stored bytes and marks a live receipt
	// burned; a receipt in the read state with a live grant or tombstone is
	// cleaned up too. Any other absent id returns ErrNotFound.
	AdminBurn(ctx context.Context, id ID) error

	// FileGrant reports whether the grant is a live file grant for exactly
	// this secret id and file id. The janitor uses it to decide whether a
	// blob is still needed (§6.2). Returns nil if the grant is valid,
	// ErrNotFound otherwise.
	FileGrant(ctx context.Context, id ID, fileID []byte, grant []byte) error

	// HasTombstone reports whether the secret has a live tombstone (§6.1,
	// §6.2). The janitor uses it to keep blobs of a secret whose last view
	// is still within the grant TTL.
	HasTombstone(ctx context.Context, id ID) (bool, error)

	// Exists reports whether the secret has a live record (§6.2). The
	// janitor uses it to decide whether a blob is still needed.
	Exists(ctx context.Context, id ID) (bool, error)

	// PendingUpload returns what the creator declared for one file of this
	// secret and whether its blob is already committed, authorised by the
	// creator token (§3.1 step 4). A pending record answers for every declared
	// file; a ready one only for a file it committed, so a retried upload
	// learns that it has nothing left to send. Everything else (unknown id,
	// wrong token, unknown file id) is ErrNotFound.
	PendingUpload(ctx context.Context, id ID, creatorToken []byte, fileID []byte) (PendingUpload, error)

	// ExtendUpload is PendingUpload for an upload that runs: it also moves the
	// deadline of the pending record, and of its declared bytes, to
	// ExtendedDeadline. A committed file moves nothing.
	ExtendUpload(ctx context.Context, id ID, creatorToken []byte, fileID []byte) (PendingUpload, error)
}

// ValidateReservation is the shared input validation used by every Reserve
// implementation (§9). Bad input is ErrInvalid, never ErrNotFound. Exported so
// backends in other packages (valkeystore) can reuse it.
func ValidateReservation(r Reservation) error {
	if r.Views < 1 || r.Views > MaxViews {
		return ErrInvalidf("views out of range")
	}
	if r.Expiry <= 0 || r.Expiry > MaxExpiry {
		return ErrInvalidf("expiry out of range")
	}
	if r.MaxFailedAttempts < 0 || r.MaxFailedAttempts > MaxFailedAttempts {
		return ErrInvalidf("max failed attempts out of range")
	}
	return validateDeclaredFiles(r.Files)
}

// validateDeclaredFiles checks the declared files of a secret or a response
// (§9): count, per-file padded size and total declared size. Both flows share
// the same bounds, so both call it.
func validateDeclaredFiles(files []DeclaredFile) error {
	if len(files) > MaxFiles {
		return ErrInvalidf("too many declared files")
	}
	seen := make(map[[IDSize]byte]struct{}, len(files))
	var total uint64
	for _, f := range files {
		if len(f.FileID) != IDSize {
			return ErrInvalidf("file id must be %d bytes", IDSize)
		}
		if f.PaddedSize == 0 || f.PaddedSize > MaxDeclaredSize {
			return ErrInvalidf("declared padded size out of range")
		}
		total += f.PaddedSize
		if total > MaxTotalDeclaredSize {
			return ErrInvalidf("total declared size exceeds %d bytes", MaxTotalDeclaredSize)
		}
		key := [IDSize]byte{}
		copy(key[:], f.FileID)
		if _, dup := seen[key]; dup {
			return ErrInvalidf("duplicate declared file id")
		}
		seen[key] = struct{}{}
	}
	return nil
}

// Completion is the input of Complete (§3.1 step 3).
type Completion struct {
	// LookupHash is H(lookup_token) (§2).
	LookupHash []byte
	// ReadHash is H(read_token) (§2).
	ReadHash []byte
	// KDF carries the Argon2id parameters and salt when a password is set
	// (§3.3). A nil KDF means no password.
	KDF *KDFParams
	// Envelope is the envelope bytes (§3.5).
	Envelope []byte
}
