package suite1

import (
	"errors"
	"math/bits"
)

// ErrInvalidPadding is returned when the padding of a payload is malformed.
var ErrInvalidPadding = errors.New("suite1: invalid padding")

// maxPayloadLen bounds the payload length that PaddedLen accepts, so the
// arithmetic below cannot overflow. It is deliberately below 2^31 so the
// bound and every derived length fit a 32-bit int (GOARCH=386); it is still
// far above every limit in spec §9.
const maxPayloadLen = 1 << 30 // 1 GiB of payload

// padme returns the Padmé bucket for L >= 2
// (https://petsymposium.org/2019/files/papers/issue4/popets-2019-0056.pdf).
func padme(l uint64) uint64 {
	// bits.Len64 returns the number of bits needed to represent l, which is
	// at most 64 for any uint64. The conversion to uint64 is safe.
	e := uint64(bits.Len64(l)) - 1 //nolint:gosec // floor(log2(l)), Len64 <= 64
	s := uint64(bits.Len64(e))     //nolint:gosec // floor(log2(e)) + 1, Len64 <= 64
	lastBits := e - s              // E - S
	mask := uint64(1)<<lastBits - 1
	return (l + mask) & ^mask
}

// PaddedLen returns the padded length of a payload of n bytes:
// max(256, Padmé(n + 1)) (§3.4). n + 1 avoids the zero-length case, which
// the 256 byte floor covers anyway.
func PaddedLen(n int) (int, error) {
	if n < 0 || n > maxPayloadLen {
		return 0, errors.New("suite1: payload length out of range")
	}
	p := padme(uint64(n) + 1)
	if p < 256 {
		p = 256
	}
	if p > uint64(maxPayloadLen)+256 {
		return 0, errors.New("suite1: padded length out of range")
	}
	return int(p), nil
}

// Pad appends the 0x80 marker and zero bytes up to PaddedLen(len(p)) (§3.4).
func Pad(p []byte) ([]byte, error) {
	n, err := PaddedLen(len(p))
	if err != nil {
		return nil, err
	}
	out := make([]byte, n)
	copy(out, p)
	out[len(p)] = 0x80
	return out, nil
}

// Unpad removes the padding strictly: the last non-zero byte must be 0x80
// and every byte after it must be 0x00, and the length must match
// PaddedLen of the unpadded payload (§3.4).
func Unpad(b []byte) ([]byte, error) {
	if len(b) == 0 {
		return nil, ErrInvalidPadding
	}
	i := len(b) - 1
	for i >= 0 && b[i] == 0x00 {
		i--
	}
	if i < 0 || b[i] != 0x80 {
		return nil, ErrInvalidPadding
	}
	payload := b[:i]
	n, err := PaddedLen(len(payload))
	if err != nil {
		return nil, err
	}
	if n != len(b) {
		return nil, ErrInvalidPadding
	}
	return payload, nil
}
