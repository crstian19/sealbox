package suite1

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
)

// ErrInvalidEnvelope is returned when an envelope is malformed or fails
// authentication. The message never contains key or plaintext bytes.
var ErrInvalidEnvelope = errors.New("suite1: invalid envelope")

// ErrEnvelopeTooShort is returned when the envelope is shorter than the
// minimum required size.
var ErrEnvelopeTooShort = errors.New("suite1: envelope too short")

// minEnvelopeLen is version(1) + suite(1) + nonce(12) + tag(16) = 30 bytes
// with no ciphertext at all.
const minEnvelopeLen = 1 + 1 + NonceSize + TagSize

// AAD returns the additional authenticated data for the envelope (§3.5):
//
//	aad = "sealbox/v1" || secret_id || version || suite || SHA-256(kdf_desc_bytes)
func AAD(secretID []byte, d KDFDesc) ([]byte, error) {
	if len(secretID) != IDSize {
		return nil, ErrInvalidLength
	}
	kdfHash := sha256.Sum256(d.Bytes())
	aad := make([]byte, 0, len(AADPrefix)+IDSize+2+sha256.Size)
	aad = append(aad, AADPrefix...)
	aad = append(aad, secretID...)
	aad = append(aad, Version, Suite)
	aad = append(aad, kdfHash[:]...)
	return aad, nil
}

// Seal encrypts and pads plaintext into a suite 1 envelope (§3.5) and draws a
// fresh random nonce from crypto/rand. This is the only exported sealing call:
// callers never choose the nonce, so a nonce-reuse bug cannot reach production
// (§3.5).
//
//	envelope = version || suite || nonce || AES-256-GCM(encKey, nonce, aad, Pad(plaintext))
func Seal(encKey, secretID []byte, d KDFDesc, plaintext []byte) ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	nonce := make([]byte, NonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("suite1: random nonce: %w", err)
	}
	return seal(encKey, secretID, d, plaintext, nonce)
}

// seal encrypts and pads plaintext into a suite 1 envelope (§3.5) with a
// caller-provided nonce. The nonce parameter exists only so test vectors are
// deterministic; production code must use Seal, which draws the nonce itself.
func seal(encKey, secretID []byte, d KDFDesc, plaintext, nonce []byte) ([]byte, error) {
	if len(encKey) != KeySize {
		return nil, ErrInvalidLength
	}
	if len(nonce) != NonceSize {
		return nil, ErrInvalidLength
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	padded, err := Pad(plaintext)
	if err != nil {
		return nil, err
	}
	aad, err := AAD(secretID, d)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, fmt.Errorf("suite1: aes: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("suite1: gcm: %w", err)
	}
	env := make([]byte, 0, minEnvelopeLen+len(padded))
	env = append(env, Version, Suite)
	env = append(env, nonce...)
	env = gcm.Seal(env, nonce, padded, aad)
	return env, nil
}

// Open decrypts and unpads a suite 1 envelope (§3.5). Every failure mode
// (wrong version, wrong suite, too short, auth failure, bad padding) returns
// an error that does not contain key or plaintext bytes. On error no partial
// plaintext is returned.
func Open(encKey, secretID []byte, d KDFDesc, envelope []byte) ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	if len(envelope) < minEnvelopeLen {
		return nil, ErrEnvelopeTooShort
	}
	if envelope[0] != Version {
		return nil, fmt.Errorf("%w: version %02x, want %02x", ErrInvalidEnvelope, envelope[0], Version)
	}
	if envelope[1] != Suite {
		return nil, fmt.Errorf("%w: suite %02x, want %02x", ErrInvalidEnvelope, envelope[1], Suite)
	}
	if len(encKey) != KeySize {
		return nil, ErrInvalidLength
	}
	nonce := envelope[2 : 2+NonceSize]
	ciphertext := envelope[2+NonceSize:]
	aad, err := AAD(secretID, d)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, fmt.Errorf("suite1: aes: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("suite1: gcm: %w", err)
	}
	// Open returns nil on auth failure; GCM never returns partial plaintext.
	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, fmt.Errorf("%w: authentication failed", ErrInvalidEnvelope)
	}
	return Unpad(plaintext)
}
