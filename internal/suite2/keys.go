// Package suite2 implements sealbox suite 2: the request-a-secret flow
// (§4) with HPKE (RFC 9180) in base mode, X-Wing (MLKEM768-X25519 from
// draft-ietf-hpke-pq), HKDF-SHA256 and AES-256-GCM keys derived through
// the HPKE exporter.
//
// The Go standard library crypto/hpke has no PSK mode, so the respond
// secret R is bound through the exporter: root = HKDF(exp || R, ...).
// Without R no valid response can be built, the same effect as HPKE PSK
// mode (§4.1).
//
// Ids are always used as their raw bytes inside derivations and AAD, never
// as their text encoding. Every derivation is one full HKDF-SHA256 call
// (extract then expand) so it maps 1:1 to WebCrypto deriveBits.
package suite2

import (
	"crypto/hkdf"
	"crypto/hpke"
	"crypto/mlkem"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
)

// Sizes and version bytes fixed by the spec.
const (
	// Version is the envelope version byte (§4.3). It reuses the suite 1
	// version 0x01 because the payload format is the same; the suite byte
	// carries the suite 2 id.
	Version byte = 0x01
	// Suite is the suite id byte for the request flow (§4.1).
	Suite byte = 0x02

	// IDSize is the size of a request id in bytes (§2).
	IDSize = 16
	// KeySize is the size of M, R, the KEM seed and every derived token or key (§4.2).
	KeySize = 32
	// HPKSize is the size of H(pk), a SHA-256 digest (§4.2).
	HPKSize = sha256.Size
	// NonceSize is the AES-GCM nonce size used by the envelope (§4.3).
	NonceSize = 12
	// TagSize is the AES-GCM tag size (§4.3).
	TagSize = 16

	// EncSize is the X-Wing encapsulation: 1088 ML-KEM-768 ciphertext
	// bytes + 32 X25519 point bytes (§4.1).
	EncSize = mlkem.CiphertextSize768 + 32
	// PKSize is the X-Wing public key: 1184 ML-KEM-768 encapsulation key
	// bytes + 32 X25519 point bytes.
	PKSize = mlkem.EncapsulationKeySize768 + 32

	// AADPrefix is the fixed AAD and info prefix of the request flow (§4.3).
	AADPrefix = "sealbox/v1/request"

	// InfoRespondSecret, InfoKEM, InfoRead and InfoRespond are the HKDF
	// info labels of the requester key schedule (§4.2).
	InfoRespondSecret = "sealbox/v1/request/respond-secret" //nolint:gosec // HKDF info label, not a credential
	InfoKEM           = "sealbox/v1/request/kem"
	InfoRead          = "sealbox/v1/request/read"
	InfoRespond       = "sealbox/v1/request/respond"

	// InfoExport is the HPKE exporter context label (§4.3).
	InfoExport = "sealbox/v1/request/exp"
	// InfoRoot and InfoEnc are the responder HKDF info labels (§4.3).
	InfoRoot = "sealbox/v1/request/root"
	InfoEnc  = "sealbox/v1/request/enc"
	// InfoFile prefixes the file id in the file key derivation (§4.3).
	InfoFile = "sealbox/v1/request/file"
)

// ErrInvalidLength is returned when an input has the wrong size.
var ErrInvalidLength = errors.New("suite2: invalid input length")

// ErrInvalidEnvelope is returned when an envelope is malformed or fails
// authentication. The message never contains key or plaintext bytes; every
// malformed or tampered input to Open produces exactly this value, so a
// wrong M, a wrong request id and a modified envelope look identical.
var ErrInvalidEnvelope = errors.New("suite2: invalid envelope")

// ErrInvalidKey is returned when a public key fails validation.
var ErrInvalidKey = errors.New("suite2: invalid public key")

// ErrInvalidFragment is returned when a link fragment is malformed.
var ErrInvalidFragment = errors.New("suite2: invalid fragment")

// kem is the X-Wing (MLKEM768-X25519) KEM from draft-ietf-hpke-pq (§4.1).
var kem = hpke.MLKEM768X25519()

// derive runs one full HKDF-SHA256 call and returns KeySize bytes.
func derive(ikm, salt []byte, info string) ([]byte, error) {
	key, err := hkdf.Key(sha256.New, ikm, salt, info, KeySize)
	if err != nil {
		return nil, fmt.Errorf("suite2: derive: %w", err)
	}
	return key, nil
}

// checkSizes enforces the exact input sizes of the key schedule. An empty
// slice is not a valid key: every key is exactly 16 or 32 bytes.
func checkSizes(pairs ...int) error {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] != pairs[i+1] {
			return ErrInvalidLength
		}
	}
	return nil
}

// Keys holds everything derived from M for one request (§4.2).
type Keys struct {
	// R is the respond secret that travels in the public link.
	R []byte
	// Seed is the private X-Wing seed from which the key pair is derived.
	Seed []byte
	// PrivateKey is the X-Wing decapsulation key derived from Seed.
	PrivateKey hpke.PrivateKey
	// PublicKey is the serialized X-Wing public key, exactly PKSize bytes.
	PublicKey []byte
	// HPK is the SHA-256 digest of PublicKey.
	HPK [HPKSize]byte
	// ReadToken authorises the requester's read of the response.
	ReadToken []byte
	// RespondToken authorises the sender's write of the response.
	RespondToken []byte
}

// hashPK returns the SHA-256 of a serialized X-Wing public key (§4.2).
func hashPK(pk []byte) [HPKSize]byte {
	return sha256.Sum256(pk)
}

// keyPairFromSeed returns the deterministic X-Wing key pair for a 32-byte
// seed (§4.2): crypto/hpke serializes the private key as the 32-byte seed
// itself and expands it with SHAKE256, so the derivation is reproducible.
func keyPairFromSeed(seed []byte) (hpke.PrivateKey, error) {
	if err := checkSizes(len(seed), KeySize); err != nil {
		return nil, err
	}
	sk, err := kem.NewPrivateKey(seed)
	if err != nil {
		return nil, fmt.Errorf("suite2: kem key from seed: %w", err)
	}
	return sk, nil
}

// RespondSecret derives R = HKDF(M, salt = request_id, "…/respond-secret") (§4.2).
func RespondSecret(m, requestID []byte) ([]byte, error) {
	if err := checkSizes(len(m), KeySize, len(requestID), IDSize); err != nil {
		return nil, err
	}
	return derive(m, requestID, InfoRespondSecret)
}

// KEMSeed derives the 32-byte X-Wing seed = HKDF(M, salt = request_id,
// "…/kem") (§4.2).
func KEMSeed(m, requestID []byte) ([]byte, error) {
	if err := checkSizes(len(m), KeySize, len(requestID), IDSize); err != nil {
		return nil, err
	}
	return derive(m, requestID, InfoKEM)
}

// RequestReadToken derives the read token = HKDF(M, salt = request_id,
// "…/read") (§4.2). It depends on M alone, like suite 1's lookup token.
func RequestReadToken(m, requestID []byte) ([]byte, error) {
	if err := checkSizes(len(m), KeySize, len(requestID), IDSize); err != nil {
		return nil, err
	}
	return derive(m, requestID, InfoRead)
}

// RespondToken derives the respond token = HKDF(R, salt = request_id,
// "…/respond") (§4.2).
func RespondToken(r, requestID []byte) ([]byte, error) {
	if err := checkSizes(len(r), KeySize, len(requestID), IDSize); err != nil {
		return nil, err
	}
	return derive(r, requestID, InfoRespond)
}

// DeriveKeys runs the whole requester key schedule (§4.2) from the request
// master M and the request id: the respond secret R, the X-Wing key pair
// from the KEM seed, H(pk) and both tokens.
func DeriveKeys(m, requestID []byte) (Keys, error) {
	if err := checkSizes(len(m), KeySize, len(requestID), IDSize); err != nil {
		return Keys{}, err
	}
	r, err := RespondSecret(m, requestID)
	if err != nil {
		return Keys{}, err
	}
	seed, err := KEMSeed(m, requestID)
	if err != nil {
		return Keys{}, err
	}
	sk, err := keyPairFromSeed(seed)
	if err != nil {
		return Keys{}, err
	}
	pk := sk.PublicKey().Bytes()
	read, err := RequestReadToken(m, requestID)
	if err != nil {
		return Keys{}, err
	}
	respond, err := RespondToken(r, requestID)
	if err != nil {
		return Keys{}, err
	}
	return Keys{
		R:            r,
		Seed:         seed,
		PrivateKey:   sk,
		PublicKey:    pk,
		HPK:          hashPK(pk),
		ReadToken:    read,
		RespondToken: respond,
	}, nil
}

// CheckKey verifies that the H(pk) carried by the public link matches the
// public key the sender received from the server (§4.2). The comparison is
// constant time so an attacker probing the server cannot time it.
func CheckKey(pk, hpk []byte) error {
	if len(pk) != PKSize {
		return fmt.Errorf("%w: public key %d bytes, want %d", ErrInvalidKey, len(pk), PKSize)
	}
	if len(hpk) != HPKSize {
		return fmt.Errorf("%w: H(pk) %d bytes, want %d", ErrInvalidKey, len(hpk), HPKSize)
	}
	want := hashPK(pk)
	if subtle.ConstantTimeCompare(want[:], hpk) != 1 {
		return ErrInvalidKey
	}
	return nil
}

// ValidatePublicKey checks a public key the server stores (§4.2): exact
// X-Wing length and a parsable ML-KEM-768 part. In the X-Wing public key
// serialization of draft-ietf-hpke-pq the ML-KEM encapsulation key comes
// first, followed by the 32-byte X25519 point.
func ValidatePublicKey(pk []byte) error {
	if len(pk) != PKSize {
		return fmt.Errorf("%w: %d bytes, want %d", ErrInvalidKey, len(pk), PKSize)
	}
	if _, err := mlkem.NewEncapsulationKey768(pk[:mlkem.EncapsulationKeySize768]); err != nil {
		return fmt.Errorf("%w: ML-KEM part: %w", ErrInvalidKey, err)
	}
	return nil
}

// Root derives the responder root key from the HPKE exporter secret and R
// (§4.3):
//
//	root = HKDF(ikm = exp || R, salt = request_id, info = "…/root", 32)
func Root(exp, r, requestID []byte) ([]byte, error) {
	if err := checkSizes(len(exp), KeySize, len(r), KeySize, len(requestID), IDSize); err != nil {
		return nil, err
	}
	ikm := make([]byte, 0, KeySize*2)
	ikm = append(ikm, exp...)
	ikm = append(ikm, r...)
	return derive(ikm, requestID, InfoRoot)
}

// EncKey derives the envelope encryption key from the root key (§4.3).
func EncKey(root []byte) ([]byte, error) {
	if err := checkSizes(len(root), KeySize); err != nil {
		return nil, err
	}
	return derive(root, nil, InfoEnc)
}

// FileKey derives the per-file key from the root key and the file
// parameters (§4.3). Same shape as suite 1's FileKey without the server
// key share, with the request file info prefix.
func FileKey(root, fileNonce, fileID []byte) ([]byte, error) {
	if err := checkSizes(len(root), KeySize, len(fileNonce), IDSize, len(fileID), IDSize); err != nil {
		return nil, err
	}
	info := InfoFile + string(fileID)
	return derive(root, fileNonce, info)
}

// TokenHash returns the SHA-256 of a token, the value the server stores.
func TokenHash(token []byte) [HPKSize]byte {
	return sha256.Sum256(token)
}
