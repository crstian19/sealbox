package suite1

import "crypto/rand"

// RandomBytes returns n fresh bytes from crypto/rand (§2). It is the only
// source of random material of the protocol code, client and server: ids, keys,
// tokens, salts and nonces must be unpredictable, and math/rand is forbidden
// (depguard).
//
// crypto/rand.Read fills the buffer entirely and never fails since Go 1.24, so
// there is no error to report: the callers build ids, keys and nonces whose
// only possible generation error would be a broken OS entropy source, which the
// runtime itself treats as unrecoverable.
func RandomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}
