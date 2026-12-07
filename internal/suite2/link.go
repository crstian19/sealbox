package suite2

import (
	"encoding/base64"
	"strings"
)

// Link fragments (§4.2):
//
//	public link  (requester → sender): https://<host>/r/<request-id>#2.<b64u(H(pk))>.<b64u(R)>
//	private link (requester keeps it): https://<host>/r/<request-id>/open#2.<b64u(M)>
//
// The fragment prefix is the flow/suite number (2 = link flow, suite 2),
// not the envelope version byte. Browsers never send the fragment to the
// server. Base64url is always unpadded (b64u, §2).
const (
	// FragmentVersion is the flow/suite number that opens every fragment.
	FragmentVersion = "2"

	// b64uKeySize is the unpadded b64u length of a 32-byte value (43 chars).
	b64uKeySize = 43
)

// b64uEncode encodes x as unpadded base64url.
func b64uEncode(x []byte) string {
	return base64.RawURLEncoding.EncodeToString(x)
}

// b64uDecode decodes an unpadded base64url string into exactly want bytes.
// Decoding is strict: the encoding is rejected unless it is canonical
// (re-encoding round trips) so padded input, stray characters or unused
// trailing bits fail instead of silently decoding.
func b64uDecode(s string, want int) ([]byte, error) {
	out, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrInvalidFragment
	}
	if len(out) != want {
		return nil, ErrInvalidFragment
	}
	if b64uEncode(out) != s {
		return nil, ErrInvalidFragment
	}
	return out, nil
}

// PublicFragment builds the fragment of the public request link:
// "2.<b64u(H(pk))>.<b64u(R)>" (§4.2).
func PublicFragment(hpk, r []byte) (string, error) {
	if err := checkSizes(len(hpk), HPKSize, len(r), KeySize); err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.Grow(1 + 1 + b64uKeySize*2 + 2)
	sb.WriteString(FragmentVersion)
	sb.WriteByte('.')
	sb.WriteString(b64uEncode(hpk))
	sb.WriteByte('.')
	sb.WriteString(b64uEncode(r))
	return sb.String(), nil
}

// ParsePublicFragment parses a public link fragment strictly: three dot
// separated parts, version "2", unpadded b64u of exactly 32 bytes each
// (§4.2). On failure the same ErrInvalidFragment value is returned,
// including for an empty string.
func ParsePublicFragment(fragment string) (hpk, r []byte, err error) {
	parts := strings.Split(fragment, ".")
	if len(parts) != 3 {
		return nil, nil, ErrInvalidFragment
	}
	if parts[0] != FragmentVersion {
		return nil, nil, ErrInvalidFragment
	}
	hpk, err = b64uDecode(parts[1], HPKSize)
	if err != nil {
		return nil, nil, err
	}
	r, err = b64uDecode(parts[2], KeySize)
	if err != nil {
		return nil, nil, err
	}
	return hpk, r, nil
}

// PrivateFragment builds the fragment of the private request link:
// "2.<b64u(M)>" (§4.2).
func PrivateFragment(m []byte) (string, error) {
	if err := checkSizes(len(m), KeySize); err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.Grow(2 + b64uKeySize)
	sb.WriteString(FragmentVersion)
	sb.WriteByte('.')
	sb.WriteString(b64uEncode(m))
	return sb.String(), nil
}

// ParsePrivateFragment parses a private link fragment strictly: two dot
// separated parts, version "2", unpadded b64u of exactly 32 bytes (§4.2).
func ParsePrivateFragment(fragment string) ([]byte, error) {
	parts := strings.Split(fragment, ".")
	if len(parts) != 2 {
		return nil, ErrInvalidFragment
	}
	if parts[0] != FragmentVersion {
		return nil, ErrInvalidFragment
	}
	m, err := b64uDecode(parts[1], KeySize)
	if err != nil {
		return nil, err
	}
	return m, nil
}
