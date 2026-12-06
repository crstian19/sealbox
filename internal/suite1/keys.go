// Package suite1 implements sealbox suite 1: HKDF-SHA256 + AES-256-GCM,
// the key schedule (§3.3), the payload padding (§3.4) and the text
// envelope (§3.5) of the protocol spec.
//
// Ids are always used as their raw bytes inside derivations and AAD, never
// as their text encoding. Every derivation is one full HKDF-SHA256 call
// (extract then expand) so it maps 1:1 to WebCrypto deriveBits.
package suite1

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"crypto/hkdf"

	"golang.org/x/crypto/argon2"
)

// Sizes and version bytes fixed by the spec.
const (
	// Version is the envelope version byte (§3.5).
	Version byte = 0x01
	// Suite is the suite id byte for the link flow (§3.2).
	Suite byte = 0x01

	// IDSize is the size of a secret or file id in bytes (§2).
	IDSize = 16
	// KeySize is the size of K, root, enc keys, srv and derived tokens (§2).
	KeySize = 32
	// NonceSize is the AES-GCM nonce size used by the envelope (§3.5).
	NonceSize = 12
	// TagSize is the AES-GCM tag size (§3.5).
	TagSize = 16
	// SaltSize is the Argon2 salt size (§2).
	SaltSize = 16

	// AADPrefix is the fixed AAD prefix before secret_id, version, suite and KDF hash (§3.5).
	AADPrefix = "sealbox/v1"

	// InfoLookup, InfoRoot, InfoRead and InfoEnc are the HKDF info labels
	// of the key schedule (§3.3).
	InfoLookup = "sealbox/v1/lookup"
	InfoRoot   = "sealbox/v1/root"
	InfoRead   = "sealbox/v1/read"
	InfoEnc    = "sealbox/v1/enc"
	// InfoFile prefixes the file id in the file key derivation (§3.3).
	InfoFile = "sealbox/v1/file"
)

// ErrInvalidLength is returned when an input has the wrong size.
var ErrInvalidLength = errors.New("suite1: invalid input length")

// ErrInvalidKDF is returned when a KDFDesc is outside the accepted range.
var ErrInvalidKDF = errors.New("suite1: invalid KDF parameters")

// derive runs one full HKDF-SHA256 call and returns KeySize bytes.
func derive(ikm, salt []byte, info string) ([]byte, error) {
	key, err := hkdf.Key(sha256.New, ikm, salt, info, KeySize)
	if err != nil {
		return nil, fmt.Errorf("suite1: derive: %w", err)
	}
	return key, nil
}

// LookupToken derives the lookup token from the link key K and the secret id.
// The token depends only on K, so it unlocks the public metadata (§3.3).
func LookupToken(k, secretID []byte) ([]byte, error) {
	if len(k) != KeySize || len(secretID) != IDSize {
		return nil, ErrInvalidLength
	}
	return derive(k, secretID, InfoLookup)
}

// Root derives the root key from the link key K, the password key (empty
// without a password) and the secret id. The password is optional: an empty
// pw produces the no-password root (§3.3).
func Root(k, pw, secretID []byte) ([]byte, error) {
	if len(k) != KeySize || len(secretID) != IDSize {
		return nil, ErrInvalidLength
	}
	if len(pw) != 0 && len(pw) != KeySize {
		return nil, ErrInvalidLength
	}
	ikm := make([]byte, 0, KeySize+len(pw))
	ikm = append(ikm, k...)
	ikm = append(ikm, pw...)
	return derive(ikm, secretID, InfoRoot)
}

// ReadToken derives the read token from the root key (§3.3).
func ReadToken(root []byte) ([]byte, error) {
	if len(root) != KeySize {
		return nil, ErrInvalidLength
	}
	return derive(root, nil, InfoRead)
}

// EncKey derives the envelope encryption key from the root key (§3.5).
func EncKey(root []byte) ([]byte, error) {
	if len(root) != KeySize {
		return nil, ErrInvalidLength
	}
	return derive(root, nil, InfoEnc)
}

// FileKey derives the per-file key from the root key, the server key share
// and the file parameters (§3.3).
func FileKey(root, srv, fileNonce, fileID []byte) ([]byte, error) {
	if len(root) != KeySize || len(srv) != KeySize {
		return nil, ErrInvalidLength
	}
	if len(fileNonce) != IDSize || len(fileID) != IDSize {
		return nil, ErrInvalidLength
	}
	ikm := make([]byte, 0, KeySize+len(srv))
	ikm = append(ikm, root...)
	ikm = append(ikm, srv...)
	info := InfoFile + string(fileID)
	return derive(ikm, fileNonce, info)
}

// TokenHash returns the SHA-256 of a token, the value the server stores (§3.3).
func TokenHash(token []byte) [sha256.Size]byte {
	return sha256.Sum256(token)
}

// KDFDesc describes the Argon2id parameters and salt of a password (§3.5).
// The zero value means "no password".
type KDFDesc struct {
	// MemoryKiB is the Argon2 memory cost in KiB.
	MemoryKiB uint32
	// Time is the Argon2 time cost.
	Time uint32
	// Threads is the Argon2 parallelism, fixed at 1.
	Threads uint32
	// Salt is the Argon2 salt, exactly SaltSize bytes.
	Salt []byte
}

// DefaultKDF returns the default Argon2id parameters for a salt (§3.3):
// m = 64 MiB, t = 3, p = 1.
func DefaultKDF(salt []byte) KDFDesc {
	return KDFDesc{MemoryKiB: 65536, Time: 3, Threads: 1, Salt: salt}
}

// Bytes returns the encoded KDF description: "argon2id" || u32be(m_kib) ||
// u32be(t) || u32be(p) || salt when a password is set, or the 4 bytes
// "none" otherwise (§3.5).
func (d KDFDesc) Bytes() []byte {
	if !d.Set() {
		return []byte("none")
	}
	out := make([]byte, 0, len("argon2id")+12+len(d.Salt))
	out = append(out, []byte("argon2id")...)
	out = binary.BigEndian.AppendUint32(out, d.MemoryKiB)
	out = binary.BigEndian.AppendUint32(out, d.Time)
	out = binary.BigEndian.AppendUint32(out, d.Threads)
	out = append(out, d.Salt...)
	return out
}

// Set reports whether a password is set, that is, whether the description
// carries real Argon2 parameters instead of the zero value.
func (d KDFDesc) Set() bool {
	return d.MemoryKiB != 0 || d.Time != 0 || d.Threads != 0 || len(d.Salt) != 0
}

// Validate accepts only the range the client may trust (§3.3):
// m ∈ [19 MiB, 256 MiB], t ∈ [2, 10], p = 1 and a 16 byte salt.
func (d KDFDesc) Validate() error {
	if !d.Set() {
		return nil
	}
	const (
		minMemoryKiB = 19 * 1024  // 19 MiB
		maxMemoryKiB = 256 * 1024 // 256 MiB
		minTime      = 2
		maxTime      = 10
	)
	if d.MemoryKiB < minMemoryKiB || d.MemoryKiB > maxMemoryKiB {
		return fmt.Errorf("%w: memory %d KiB outside [%d, %d]", ErrInvalidKDF, d.MemoryKiB, minMemoryKiB, maxMemoryKiB)
	}
	if d.Time < minTime || d.Time > maxTime {
		return fmt.Errorf("%w: time %d outside [%d, %d]", ErrInvalidKDF, d.Time, minTime, maxTime)
	}
	if d.Threads != 1 {
		return fmt.Errorf("%w: threads %d must be 1", ErrInvalidKDF, d.Threads)
	}
	if len(d.Salt) != SaltSize {
		return fmt.Errorf("%w: salt %d bytes, want %d", ErrInvalidKDF, len(d.Salt), SaltSize)
	}
	return nil
}

// PasswordKey derives the 32 byte password key with Argon2id (§3.3). The
// parameters are validated before the expensive work starts.
func PasswordKey(password []byte, d KDFDesc) ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	// Validate bounds Threads to exactly 1, so the uint32 -> uint8
	// conversion below cannot overflow.
	return argon2.IDKey(password, d.Salt, d.Time, d.MemoryKiB, uint8(d.Threads), KeySize), nil //nolint:gosec // Validate bounds Threads to 1
}

// Keys holds everything derived from K for one secret.
type Keys struct {
	LookupToken []byte
	ReadToken   []byte
	EncKey      []byte
	Root        []byte
}

// DeriveKeys runs the whole key schedule (§3.3) and keeps the password and
// its KDF description together: a set description requires a non-empty
// password, an unset one requires an empty password. The description is
// validated before any expensive work, so callers can never pair a password
// with parameters a client would reject.
func DeriveKeys(k, secretID, password []byte, d KDFDesc) (Keys, error) {
	if err := d.Validate(); err != nil {
		return Keys{}, err
	}
	if d.Set() && len(password) == 0 {
		return Keys{}, errors.New("suite1: password required for KDF description")
	}
	if !d.Set() && len(password) != 0 {
		return Keys{}, errors.New("suite1: empty password requires an unset KDF description")
	}
	var pwKey []byte
	if d.Set() {
		var pwErr error
		pwKey, pwErr = PasswordKey(password, d)
		if pwErr != nil {
			return Keys{}, pwErr
		}
	}
	lookup, err := LookupToken(k, secretID)
	if err != nil {
		return Keys{}, err
	}
	root, err := Root(k, pwKey, secretID)
	if err != nil {
		return Keys{}, err
	}
	read, err := ReadToken(root)
	if err != nil {
		return Keys{}, err
	}
	ek, err := EncKey(root)
	if err != nil {
		return Keys{}, err
	}
	return Keys{LookupToken: lookup, ReadToken: read, EncKey: ek, Root: root}, nil
}
