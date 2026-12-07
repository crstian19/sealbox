package suite2

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hpke"
	"crypto/rand"
	"errors"
	"fmt"
	"io"

	"github.com/crstian19/sealbox/internal/suite1"
)

// ErrRandom is returned when crypto/rand cannot serve fresh entropy for a
// nonce. It never carries secret material.
var ErrRandom = errors.New("suite2: random source unavailable")

// Envelope (§4.3):
//
//	envelope = version (0x01) || suite (0x02) || enc (1120) || nonce (12) || ciphertext || tag
//	aad      = "sealbox/v1/request" || request_id || version || suite || enc
//
// enc is part of the AAD, so swapping or truncating it fails authentication
// even though it is public data.

// minEnvelopeLen is version(1) + suite(1) + enc(1120) + nonce(12) + tag(16)
// = 1150 bytes with no ciphertext at all.
const minEnvelopeLen = 1 + 1 + EncSize + NonceSize + TagSize

// requestInfo builds the HPKE info parameter shared by sender and recipient
// (§4.3): info = "sealbox/v1/request" || request_id || H(pk).
func requestInfo(requestID, pk []byte) []byte {
	h := hashPK(pk)
	info := make([]byte, 0, len(AADPrefix)+IDSize+HPKSize)
	info = append(info, AADPrefix...)
	info = append(info, requestID...)
	info = append(info, h[:]...)
	return info
}

// requestAAD builds the envelope AAD (§4.3):
// aad = "sealbox/v1/request" || request_id || version || suite || enc.
func requestAAD(requestID, enc []byte) []byte {
	aad := make([]byte, 0, len(AADPrefix)+IDSize+2+EncSize)
	aad = append(aad, AADPrefix...)
	aad = append(aad, requestID...)
	aad = append(aad, Version, Suite)
	aad = append(aad, enc...)
	return aad
}

// exportSecret runs the HPKE exporter for both sides (§4.3):
// exp = HPKE(…).Export("sealbox/v1/request/exp", 32). It never fails for
// valid inputs, so classify any error as an envelope failure.
func exportSecret(c interface {
	Export(exporterContext string, length int) ([]byte, error)
}) ([]byte, error) {
	exp, err := c.Export(InfoExport, KeySize)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	return exp, nil
}

// responderKeys derives enc_key from the exporter secret and R (§4.3);
// enc_key = HKDF(ikm = HKDF(exp || R, ...), info = "…/enc").
func responderKeys(exp, r, requestID []byte) (encKey []byte, err error) {
	root, err := Root(exp, r, requestID)
	if err != nil {
		return nil, err
	}
	encKey, err = EncKey(root)
	if err != nil {
		return nil, err
	}
	return encKey, nil
}

// Seal encrypts and pads payload into a suite 2 envelope (§4.3) addressed
// to the X-Wing public key pk (serialized, exactly PKSize bytes) with the
// respond secret R of the public link. The HPKE encapsulation is drawn by
// the KEM, so the envelope bytes differ on every call; Open verdicts never
// depend on that.
//
//	envelope = version || suite || enc || nonce || AES-256-GCM(encKey, nonce, aad, Pad(payload))
//
// The sender must verify the link's H(pk) against the key it got from the
// server with CheckKey before calling Seal.
func Seal(pk, r, requestID, payload []byte) ([]byte, error) {
	if err := checkSizes(len(r), KeySize, len(requestID), IDSize); err != nil {
		return nil, err
	}
	if err := ValidatePublicKey(pk); err != nil {
		return nil, err
	}
	pub, err := kem.NewPublicKey(pk)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	info := requestInfo(requestID, pk)
	// X-Wing encapsulation is randomized by the KEM; enc travels verbatim
	// in both the envelope and the AAD.
	enc, sender, err := hpke.NewSender(pub, hpke.HKDFSHA256(), hpke.ExportOnly(), info)
	if err != nil {
		return nil, fmt.Errorf("%w: hpke sender: %w", ErrInvalidEnvelope, err)
	}
	exp, err := exportSecret(sender)
	if err != nil {
		return nil, err
	}
	encKey, err := responderKeys(exp, r, requestID)
	if err != nil {
		return nil, err
	}
	padded, padErr := suite1.Pad(payload)
	if padErr != nil {
		return nil, padErr
	}
	nonce := make([]byte, NonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("suite2: %w", ErrRandom)
	}
	aad := requestAAD(requestID, enc)
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	// Final length: 1+1+EncSize+NonceSize + (len(padded)+TagSize).
	env := make([]byte, 0, minEnvelopeLen+len(padded))
	env = append(env, Version, Suite)
	env = append(env, enc...)
	env = append(env, nonce...)
	env = gcm.Seal(env, nonce, padded, aad)
	return env, nil
}

// Open decrypts and unpads a suite 2 envelope (§4.3) with the request
// master M and the request id: the requester recomputes seed, sk and R from
// M, decapsulates, exports and derives root. Every failure mode (wrong
// version, wrong suite, wrong M, wrong request id, tampered enc, nonce,
// ciphertext or tag, too short, bad padding) returns exactly the same
// ErrInvalidEnvelope value, so a wrong M and a tampered envelope are
// indistinguishable. On error no partial plaintext is returned.
func Open(m, requestID, envelope []byte) ([]byte, error) {
	if err := checkSizes(len(m), KeySize, len(requestID), IDSize); err != nil {
		return nil, ErrInvalidEnvelope
	}
	if len(envelope) < minEnvelopeLen {
		return nil, ErrInvalidEnvelope
	}
	if envelope[0] != Version {
		return nil, ErrInvalidEnvelope
	}
	if envelope[1] != Suite {
		return nil, ErrInvalidEnvelope
	}
	// The X-Wing key pair is deterministic in M and request_id, so the
	// requester recovers H(pk) without the link (§4.3).
	keys, err := DeriveKeys(m, requestID)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	pk := keys.PrivateKey.PublicKey().Bytes()
	hpk := hashPK(pk)
	info := make([]byte, 0, len(AADPrefix)+IDSize+HPKSize)
	info = append(info, AADPrefix...)
	info = append(info, requestID...)
	info = append(info, hpk[:]...)

	enc := envelope[2 : 2+EncSize]
	nonce := envelope[2+EncSize : 2+EncSize+NonceSize]
	ciphertext := envelope[2+EncSize+NonceSize:]

	recipient, err := hpke.NewRecipient(enc, keys.PrivateKey, hpke.HKDFSHA256(), hpke.ExportOnly(), info)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	exp, err := exportSecret(recipient)
	if err != nil {
		return nil, err
	}
	encKey, err := responderKeys(exp, keys.R, requestID)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	aad := requestAAD(requestID, enc)
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	// Open returns nil on auth failure; GCM never returns partial plaintext.
	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	payload, err := suite1.Unpad(plaintext)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	return payload, nil
}
