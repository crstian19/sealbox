package suite1

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "update test vectors")

// VectorCase is one test vector case (§7).
type VectorCase struct {
	Name            string  `json:"name"`
	K               string  `json:"k"`                 // hex
	SecretID        string  `json:"secret_id"`         // hex
	Password        string  `json:"password"`          // UTF-8, may be empty
	KDF             *KDFVec `json:"kdf"`               // null or object
	SRV             string  `json:"srv"`               // hex
	Nonce           string  `json:"nonce"`             // hex
	Plaintext       string  `json:"plaintext"`         // UTF-8 payload JSON
	LookupToken     string  `json:"lookup_token"`      // hex
	PWKey           string  `json:"pw_key"`            // hex, empty when no password
	Root            string  `json:"root"`              // hex
	ReadToken       string  `json:"read_token"`        // hex
	EncKey          string  `json:"enc_key"`           // hex
	ReadTokenHash   string  `json:"read_token_hash"`   // hex
	LookupTokenHash string  `json:"lookup_token_hash"` // hex
	KDFDesc         string  `json:"kdf_desc"`          // hex
	AAD             string  `json:"aad"`               // hex
	Envelope        string  `json:"envelope"`          // hex
	FileNonce       string  `json:"file_nonce"`        // hex, 16 bytes
	FileID          string  `json:"file_id"`           // hex, 16 bytes
	FileKey         string  `json:"file_key"`          // hex
}

// InvalidCase is one vector whose envelope must fail Open (§7). Expect is the
// sentinel the failure must match: "auth" (ErrInvalidEnvelope), "padding"
// (ErrInvalidPadding), "kdf" (ErrInvalidKDF) or "kdf_desc" (ErrInvalidKDF,
// out-of-range parameters in the record itself).
type InvalidCase struct {
	Name     string  `json:"name"`
	K        string  `json:"k"`         // hex
	SecretID string  `json:"secret_id"` // hex
	Password string  `json:"password"`  // UTF-8, may be empty
	KDF      *KDFVec `json:"kdf"`       // null or object
	SRV      string  `json:"srv"`       // hex
	Envelope string  `json:"envelope"`  // hex
	Expect   string  `json:"expect"`    // auth | padding | kdf | kdf_desc
}

// expectSentinel maps an Expect label to the sentinel error it must match.
func expectSentinel(expect string) (bool, error) {
	switch expect {
	case "auth":
		return true, ErrInvalidEnvelope
	case "padding":
		return true, ErrInvalidPadding
	case "kdf", "kdf_desc":
		return true, ErrInvalidKDF
	default:
		return false, nil
	}
}

// KDFVec is the KDF description in a vector (§7).
type KDFVec struct {
	MKiB uint32 `json:"m_kib"`
	T    uint32 `json:"t"`
	P    uint32 `json:"p"`
	Salt string `json:"salt"` // hex
}

// PadmeCase is one padding test vector.
type PadmeCase struct {
	N      int `json:"n"`
	Padded int `json:"padded_len"`
}

func TestVectors(t *testing.T) {
	vectorsPath := filepath.Join("..", "..", "testdata", "vectors", "v1", "link.json")
	padmePath := filepath.Join("..", "..", "testdata", "vectors", "v1", "padme.json")
	invalidPath := filepath.Join("..", "..", "testdata", "vectors", "v1", "link_invalid.json")
	if *update {
		generateVectors(t, vectorsPath, padmePath, invalidPath)
		return
	}

	// Load and check vectors.
	var cases []VectorCase
	data, err := os.ReadFile(vectorsPath) //nolint:gosec // test data path
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatalf("unmarshal vectors: %v", err)
	}

	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			k, err := hex.DecodeString(c.K)
			if err != nil {
				t.Fatalf("decode k: %v", err)
			}
			secretID, err := hex.DecodeString(c.SecretID)
			if err != nil {
				t.Fatalf("decode secret_id: %v", err)
			}
			srv, err := hex.DecodeString(c.SRV)
			if err != nil {
				t.Fatalf("decode srv: %v", err)
			}
			nonce, err := hex.DecodeString(c.Nonce)
			if err != nil {
				t.Fatalf("decode nonce: %v", err)
			}

			// Verify the plaintext is a valid payload (§3.4).
			payload, err := UnmarshalPayload([]byte(c.Plaintext))
			if err != nil {
				t.Fatalf("UnmarshalPayload: %v", err)
			}
			if payload.Kind != KindText {
				t.Fatalf("payload kind = %q, want %q", payload.Kind, KindText)
			}

			var d KDFDesc
			if c.KDF != nil {
				salt, err := hex.DecodeString(c.KDF.Salt)
				if err != nil {
					t.Fatalf("decode salt: %v", err)
				}
				d = KDFDesc{MemoryKiB: c.KDF.MKiB, Time: c.KDF.T, Threads: c.KDF.P, Salt: salt}
			}

			// Verify lookup token.
			lt, err := LookupToken(k, secretID)
			if err != nil {
				t.Fatalf("LookupToken: %v", err)
			}
			if hex.EncodeToString(lt) != c.LookupToken {
				t.Fatalf("lookup_token mismatch")
			}

			// Verify lookup token hash.
			lth := TokenHash(lt)
			if hex.EncodeToString(lth[:]) != c.LookupTokenHash {
				t.Fatalf("lookup_token_hash mismatch")
			}

			// Verify password key.
			var pwKey []byte
			if c.Password != "" {
				pwKey, err = PasswordKey([]byte(c.Password), d)
				if err != nil {
					t.Fatalf("PasswordKey: %v", err)
				}
			}
			if hex.EncodeToString(pwKey) != c.PWKey {
				t.Fatalf("pw_key mismatch")
			}

			// Verify root.
			root, err := Root(k, pwKey, secretID)
			if err != nil {
				t.Fatalf("Root: %v", err)
			}
			if hex.EncodeToString(root) != c.Root {
				t.Fatalf("root mismatch")
			}

			// Verify read token.
			rt, err := ReadToken(root)
			if err != nil {
				t.Fatalf("ReadToken: %v", err)
			}
			if hex.EncodeToString(rt) != c.ReadToken {
				t.Fatalf("read_token mismatch")
			}

			// Verify read token hash.
			rth := TokenHash(rt)
			if hex.EncodeToString(rth[:]) != c.ReadTokenHash {
				t.Fatalf("read_token_hash mismatch")
			}

			// Verify enc key.
			ek, err := EncKey(root)
			if err != nil {
				t.Fatalf("EncKey: %v", err)
			}
			if hex.EncodeToString(ek) != c.EncKey {
				t.Fatalf("enc_key mismatch")
			}

			// Verify KDF desc.
			kdfBytes := d.Bytes()
			if hex.EncodeToString(kdfBytes) != c.KDFDesc {
				t.Fatalf("kdf_desc mismatch")
			}

			// Verify AAD.
			aad, err := AAD(secretID, d)
			if err != nil {
				t.Fatalf("AAD: %v", err)
			}
			if hex.EncodeToString(aad) != c.AAD {
				t.Fatalf("aad mismatch")
			}

			// Verify envelope.
			env, err := seal(ek, secretID, d, []byte(c.Plaintext), nonce)
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			if hex.EncodeToString(env) != c.Envelope {
				t.Fatalf("envelope mismatch")
			}

			// Verify file key (§3.3).
			fileNonce, err := hex.DecodeString(c.FileNonce)
			if err != nil {
				t.Fatalf("decode file_nonce: %v", err)
			}
			fileID, err := hex.DecodeString(c.FileID)
			if err != nil {
				t.Fatalf("decode file_id: %v", err)
			}
			fk, err := FileKey(root, srv, fileNonce, fileID)
			if err != nil {
				t.Fatalf("FileKey: %v", err)
			}
			if hex.EncodeToString(fk) != c.FileKey {
				t.Fatalf("file_key mismatch")
			}
		})
	}

	// Check padme vectors.
	var padmeCases []PadmeCase
	data, err = os.ReadFile(padmePath) //nolint:gosec // test data path
	if err != nil {
		t.Fatalf("read padme vectors: %v", err)
	}
	if err := json.Unmarshal(data, &padmeCases); err != nil {
		t.Fatalf("unmarshal padme vectors: %v", err)
	}
	for _, pc := range padmeCases {
		t.Run("padme_"+pc.Name(), func(t *testing.T) {
			got, err := PaddedLen(pc.N)
			if err != nil {
				t.Fatalf("PaddedLen(%d): %v", pc.N, err)
			}
			if got != pc.Padded {
				t.Fatalf("PaddedLen(%d) = %d, want %d", pc.N, got, pc.Padded)
			}
		})
	}
}

// TestInvalidVectors checks every case in link_invalid.json fails Open.
func TestInvalidVectors(t *testing.T) {
	invalidPath := filepath.Join("..", "..", "testdata", "vectors", "v1", "link_invalid.json")
	var invalidCases []InvalidCase
	data, err := os.ReadFile(invalidPath) //nolint:gosec // test data path
	if err != nil {
		t.Fatalf("read invalid vectors: %v", err)
	}
	if err := json.Unmarshal(data, &invalidCases); err != nil {
		t.Fatalf("unmarshal invalid vectors: %v", err)
	}
	for _, ic := range invalidCases {
		t.Run(ic.Name, func(t *testing.T) {
			k, err := hex.DecodeString(ic.K)
			if err != nil {
				t.Fatalf("decode k: %v", err)
			}
			secretID, err := hex.DecodeString(ic.SecretID)
			if err != nil {
				t.Fatalf("decode secret_id: %v", err)
			}
			var d KDFDesc
			if ic.KDF != nil {
				salt, err := hex.DecodeString(ic.KDF.Salt)
				if err != nil {
					t.Fatalf("decode salt: %v", err)
				}
				d = KDFDesc{MemoryKiB: ic.KDF.MKiB, Time: ic.KDF.T, Threads: ic.KDF.P, Salt: salt}
			}
			env, err := hex.DecodeString(ic.Envelope)
			if err != nil {
				t.Fatalf("decode envelope: %v", err)
			}

			// kdf_desc: the record's own parameters are out of range, so
			// PasswordKey rejects them before any key is derived.
			if ic.Expect == "kdf_desc" {
				if _, err := PasswordKey([]byte(ic.Password), d); !errors.Is(err, ErrInvalidKDF) {
					t.Fatalf("PasswordKey err = %v, want ErrInvalidKDF", err)
				}
				return
			}

			var pwKey []byte
			if ic.Password != "" {
				pwKey, err = PasswordKey([]byte(ic.Password), d)
				if err != nil {
					t.Fatalf("PasswordKey: %v", err)
				}
			}
			root, err := Root(k, pwKey, secretID)
			if err != nil {
				t.Fatalf("Root: %v", err)
			}
			ek, err := EncKey(root)
			if err != nil {
				t.Fatalf("EncKey: %v", err)
			}
			_, err = Open(ek, secretID, d, env)
			if err == nil {
				t.Fatalf("Open succeeded on invalid envelope %q", ic.Name)
			}
			ok, want := expectSentinel(ic.Expect)
			if !ok {
				t.Fatalf("case %q: unknown expect %q", ic.Name, ic.Expect)
			}
			if !errors.Is(err, want) {
				t.Fatalf("case %q: err = %v, want %v", ic.Name, err, want)
			}
		})
	}
}
func (pc PadmeCase) Name() string {
	return "n=" + strconv.Itoa(pc.N)
}

func generateVectors(t *testing.T, vectorsPath, padmePath, invalidPath string) {
	t.Helper()

	// Fixed inputs: two distinct key/secret-id pairs so the vectors cover
	// more than one derivation chain.
	k := make([]byte, KeySize)
	for i := range k {
		k[i] = byte(i)
	}
	secretID := make([]byte, IDSize)
	for i := range secretID {
		secretID[i] = byte(0xa0 + i)
	}
	k2 := make([]byte, KeySize)
	for i := range k2 {
		k2[i] = byte(0x40 + i)
	}
	secretID2 := make([]byte, IDSize)
	for i := range secretID2 {
		secretID2[i] = byte(0xe0 + i)
	}
	srv := make([]byte, KeySize)
	for i := range srv {
		srv[i] = byte(0xb0 + i)
	}

	// Non-zero, distinct nonces and salts per case. The inputs are bounded
	// (i < case count, j < size), so the byte conversions never overflow.
	nonceFor := func(i int) []byte {
		n := make([]byte, NonceSize)
		for j := range n {
			n[j] = byte(0xc0 + j + i) //nolint:gosec // bounded input, no overflow
		}
		return n
	}
	fileNonceFor := func(i int) []byte {
		n := make([]byte, IDSize)
		for j := range n {
			n[j] = byte(0xc0 + j + i) //nolint:gosec // bounded input, no overflow
		}
		return n
	}
	saltFor := func(i int) []byte {
		s := make([]byte, SaltSize)
		for j := range s {
			s[j] = byte(0xd0 + j + i) //nolint:gosec // bounded input, no overflow
		}
		return s
	}

	// Payloads of the exact requested marshalled length, padded with 'a'.
	payloadFor := func(length int) []byte {
		out, err := MarshalPayload(Payload{Kind: KindText})
		if err != nil {
			t.Fatalf("MarshalPayload: %v", err)
		}
		text := strings.Repeat("a", length-len(out))
		out, err = MarshalPayload(Payload{Kind: KindText, Text: text})
		if err != nil {
			t.Fatalf("MarshalPayload: %v", err)
		}
		if len(out) != length {
			t.Fatalf("payload length = %d, want %d", len(out), length)
		}
		return out
	}

	type caseSpec struct {
		name      string
		k         []byte
		secretID  []byte
		password  string
		kdf       *KDFVec
		plaintext []byte
	}

	caseSpecs := []caseSpec{
		{
			name:      "no_password_short_text",
			k:         k,
			secretID:  secretID,
			plaintext: payloadFor(30),
		},
		{
			name:      "no_password_empty_text",
			k:         k,
			secretID:  secretID,
			plaintext: payloadFor(25),
		},
		{
			name:      "no_password_payload_254",
			k:         k,
			secretID:  secretID,
			plaintext: payloadFor(254),
		},
		{
			name:      "no_password_payload_255",
			k:         k,
			secretID:  secretID,
			plaintext: payloadFor(255),
		},
		{
			name:      "no_password_payload_256",
			k:         k,
			secretID:  secretID,
			plaintext: payloadFor(256),
		},
		{
			name:      "no_password_payload_257",
			k:         k,
			secretID:  secretID,
			plaintext: payloadFor(257),
		},
		{
			name:      "no_password_payload_1000",
			k:         k,
			secretID:  secretID,
			plaintext: payloadFor(1000),
		},
		{
			name:      "password_fast_kdf",
			k:         k2,
			secretID:  secretID2,
			password:  "test-password",
			kdf:       &KDFVec{MKiB: 19456, T: 2, P: 1, Salt: hex.EncodeToString(saltFor(3))},
			plaintext: payloadFor(34),
		},
		{ //nolint:gosec // test vector with password field
			name:      "password_non_ascii",
			k:         k2,
			secretID:  secretID2,
			password:  "contraseña ✓", //nolint:gosec // test vector password
			kdf:       &KDFVec{MKiB: 19456, T: 2, P: 1, Salt: hex.EncodeToString(saltFor(4))},
			plaintext: payloadFor(33),
		},
	}

	cases := make([]VectorCase, 0, len(caseSpecs))
	for i, cs := range caseSpecs {
		c := VectorCase{
			Name:      cs.name,
			K:         hex.EncodeToString(cs.k),
			SecretID:  hex.EncodeToString(cs.secretID),
			Password:  cs.password,
			KDF:       cs.kdf,
			SRV:       hex.EncodeToString(srv),
			Nonce:     hex.EncodeToString(nonceFor(i)),
			Plaintext: string(cs.plaintext),
			FileNonce: hex.EncodeToString(fileNonceFor(i + 100)),
			FileID:    hex.EncodeToString(secretID2),
		}

		kBytes, err := hex.DecodeString(c.K)
		if err != nil {
			t.Fatalf("decode k: %v", err)
		}
		secretIDBytes, err := hex.DecodeString(c.SecretID)
		if err != nil {
			t.Fatalf("decode secret_id: %v", err)
		}
		srvBytes, err := hex.DecodeString(c.SRV)
		if err != nil {
			t.Fatalf("decode srv: %v", err)
		}
		nonceBytes, err := hex.DecodeString(c.Nonce)
		if err != nil {
			t.Fatalf("decode nonce: %v", err)
		}
		fileNonceBytes, err := hex.DecodeString(c.FileNonce)
		if err != nil {
			t.Fatalf("decode file_nonce: %v", err)
		}
		fileIDBytes, err := hex.DecodeString(c.FileID)
		if err != nil {
			t.Fatalf("decode file_id: %v", err)
		}

		var d KDFDesc
		if c.KDF != nil {
			salt, err := hex.DecodeString(c.KDF.Salt)
			if err != nil {
				t.Fatalf("decode salt: %v", err)
			}
			d = KDFDesc{MemoryKiB: c.KDF.MKiB, Time: c.KDF.T, Threads: c.KDF.P, Salt: salt}
		}

		lt, err := LookupToken(kBytes, secretIDBytes)
		if err != nil {
			t.Fatalf("LookupToken: %v", err)
		}
		c.LookupToken = hex.EncodeToString(lt)
		lth := TokenHash(lt)
		c.LookupTokenHash = hex.EncodeToString(lth[:])

		var pwKey []byte
		if c.Password != "" {
			pwKey, err = PasswordKey([]byte(c.Password), d)
			if err != nil {
				t.Fatalf("PasswordKey: %v", err)
			}
		}
		c.PWKey = hex.EncodeToString(pwKey)

		root, err := Root(kBytes, pwKey, secretIDBytes)
		if err != nil {
			t.Fatalf("Root: %v", err)
		}
		c.Root = hex.EncodeToString(root)

		rt, err := ReadToken(root)
		if err != nil {
			t.Fatalf("ReadToken: %v", err)
		}
		c.ReadToken = hex.EncodeToString(rt)
		rth := TokenHash(rt)
		c.ReadTokenHash = hex.EncodeToString(rth[:])

		ek, err := EncKey(root)
		if err != nil {
			t.Fatalf("EncKey: %v", err)
		}
		c.EncKey = hex.EncodeToString(ek)

		c.KDFDesc = hex.EncodeToString(d.Bytes())

		aad, err := AAD(secretIDBytes, d)
		if err != nil {
			t.Fatalf("AAD: %v", err)
		}
		c.AAD = hex.EncodeToString(aad)

		env, err := seal(ek, secretIDBytes, d, cs.plaintext, nonceBytes)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		c.Envelope = hex.EncodeToString(env)

		fk, err := FileKey(root, srvBytes, fileNonceBytes, fileIDBytes)
		if err != nil {
			t.Fatalf("FileKey: %v", err)
		}
		c.FileKey = hex.EncodeToString(fk)

		cases = append(cases, c)
	}

	// Write link.json.
	data, err := json.MarshalIndent(cases, "", "  ") //nolint:gosec // test vector generation
	if err != nil {
		t.Fatalf("marshal vectors: %v", err)
	}
	if err := os.WriteFile(vectorsPath, data, 0o644); err != nil { //nolint:gosec // test vector output
		t.Fatalf("write vectors: %v", err)
	}

	// Generate link_invalid.json from the first valid case.
	invalidCases, err := invalidVectors(cases[0])
	if err != nil {
		t.Fatalf("invalid vectors: %v", err)
	}
	data, err = json.MarshalIndent(invalidCases, "", "  ") //nolint:gosec // test vector generation
	if err != nil {
		t.Fatalf("marshal invalid vectors: %v", err)
	}
	if err := os.WriteFile(invalidPath, data, 0o644); err != nil { //nolint:gosec // test vector output
		t.Fatalf("write invalid vectors: %v", err)
	}

	// Generate padme.json.
	padmeCases := []PadmeCase{
		{N: 0},
		{N: 1},
		{N: 254},
		{N: 255},
		{N: 256},
		{N: 257},
		{N: 1000},
		{N: 4096},
		{N: 65535},
		{N: 65536},
		{N: 1048575},
		{N: 1048576},
		{N: 1048577},
	}
	for i := range padmeCases {
		p, err := PaddedLen(padmeCases[i].N)
		if err != nil {
			t.Fatalf("PaddedLen(%d): %v", padmeCases[i].N, err)
		}
		padmeCases[i].Padded = p
	}
	data, err = json.MarshalIndent(padmeCases, "", "  ")
	if err != nil {
		t.Fatalf("marshal padme: %v", err)
	}
	if err := os.WriteFile(padmePath, data, 0o644); err != nil { //nolint:gosec // test vector output
		t.Fatalf("write padme: %v", err)
	}
}

// invalidVectors builds envelopes that must fail Open, derived from the
// first valid case. Each case records the sentinel it must match via Expect:
// "auth" (ErrInvalidEnvelope) or "kdf_desc" (ErrInvalidKDF from the record's
// own parameters). Padding-specific failures are covered by the padding unit
// tests and property tests instead, because seal always produces valid
// padding.
func invalidVectors(base VectorCase) ([]InvalidCase, error) {
	ek, err := hex.DecodeString(base.EncKey)
	if err != nil {
		return nil, err
	}
	secretID, err := hex.DecodeString(base.SecretID)
	if err != nil {
		return nil, err
	}
	var d KDFDesc
	if base.KDF != nil {
		salt, err := hex.DecodeString(base.KDF.Salt)
		if err != nil {
			return nil, err
		}
		d = KDFDesc{MemoryKiB: base.KDF.MKiB, Time: base.KDF.T, Threads: base.KDF.P, Salt: salt}
	}

	env, err := hex.DecodeString(base.Envelope)
	if err != nil {
		return nil, err
	}
	if len(env) < minEnvelopeLen {
		return nil, fmt.Errorf("base envelope too short: %d", len(env))
	}

	// Flip a bit of the ciphertext itself (after version, suite and nonce).
	flipped := append([]byte(nil), env...)
	flipped[2+NonceSize] ^= 0x01

	wrongVersion := append([]byte(nil), env...)
	wrongVersion[0] = Version ^ 0x01

	wrongSuite := append([]byte(nil), env...)
	wrongSuite[1] = Suite ^ 0x01

	truncated := append([]byte(nil), env...)
	truncated = truncated[:len(truncated)-1]

	otherKDF := KDFDesc{MemoryKiB: 19456, Time: 2, Threads: 1, Salt: make([]byte, SaltSize)}

	// Envelope sealed with the KDF desc of another case (password vs none).
	envOtherKDF, err := seal(ek, secretID, otherKDF, []byte(base.Plaintext), mustHexDecode(base.Nonce))
	if err != nil {
		return nil, err
	}

	// Envelope sealed with a different secret id (AAD mismatch).
	otherSecretID := make([]byte, IDSize)
	copy(otherSecretID, secretID)
	otherSecretID[0] ^= 0x01
	envOtherSecretID, err := seal(ek, otherSecretID, d, []byte(base.Plaintext), mustHexDecode(base.Nonce))
	if err != nil {
		return nil, err
	}

	// Password-protected envelope opened with kdf: null. The password case
	// of link.json carries the sealed bytes; here we re-seal with the same
	// parameters but a known password so the vector is self-contained.
	pwCase := KDFDesc{MemoryKiB: 19456, Time: 2, Threads: 1, Salt: make([]byte, SaltSize)}
	pwKey, err := PasswordKey([]byte("task6-password"), pwCase)
	if err != nil {
		return nil, err
	}
	pwRoot, err := Root(mustHexDecode(base.K), pwKey, secretID)
	if err != nil {
		return nil, err
	}
	pwEK, err := EncKey(pwRoot)
	if err != nil {
		return nil, err
	}
	envPassword, err := seal(pwEK, secretID, pwCase, []byte(base.Plaintext), mustHexDecode(base.Nonce))
	if err != nil {
		return nil, err
	}

	// Blocks that authenticate but carry bad padding: Open must fail after
	// GCM, in Unpad. No marker: 256 bytes of 'a'. Wrong bucket: a valid
	// marker after 10 bytes, but zero-filled to 272 instead of 256.
	noMarker := bytes.Repeat([]byte{'a'}, 256)
	envNoMarker, err := sealRawBlock(ek, secretID, d, noMarker, mustHexDecode(base.Nonce))
	if err != nil {
		return nil, err
	}
	wrongBucket := make([]byte, 272)
	copy(wrongBucket, "0123456789")
	wrongBucket[10] = 0x80
	envWrongBucket, err := sealRawBlock(ek, secretID, d, wrongBucket, mustHexDecode(base.Nonce))
	if err != nil {
		return nil, err
	}

	// Out-of-range KDF in the record itself: m_kib = 1024 < 19 MiB.
	outOfRangeKDF := &KDFVec{MKiB: 1024, T: 2, P: 1, Salt: hex.EncodeToString(make([]byte, SaltSize))}

	cases := []InvalidCase{
		{
			Name:     "flipped_ciphertext_bit",
			K:        base.K,
			SecretID: base.SecretID,
			Password: base.Password,
			KDF:      base.KDF,
			SRV:      base.SRV,
			Envelope: hex.EncodeToString(flipped),
			Expect:   "auth",
		},
		{
			Name:     "wrong_version",
			K:        base.K,
			SecretID: base.SecretID,
			Password: base.Password,
			KDF:      base.KDF,
			SRV:      base.SRV,
			Envelope: hex.EncodeToString(wrongVersion),
			Expect:   "auth",
		},
		{
			Name:     "wrong_suite",
			K:        base.K,
			SecretID: base.SecretID,
			Password: base.Password,
			KDF:      base.KDF,
			SRV:      base.SRV,
			Envelope: hex.EncodeToString(wrongSuite),
			Expect:   "auth",
		},
		{
			Name:     "truncated_tag",
			K:        base.K,
			SecretID: base.SecretID,
			Password: base.Password,
			KDF:      base.KDF,
			SRV:      base.SRV,
			Envelope: hex.EncodeToString(truncated),
			Expect:   "auth",
		},
		{
			Name:     "other_kdf_desc",
			K:        base.K,
			SecretID: base.SecretID,
			Password: "",
			KDF:      nil,
			SRV:      base.SRV,
			Envelope: hex.EncodeToString(envOtherKDF),
			Expect:   "auth",
		},
		{
			Name:     "other_secret_id",
			K:        base.K,
			SecretID: hex.EncodeToString(otherSecretID),
			Password: base.Password,
			KDF:      base.KDF,
			SRV:      base.SRV,
			Envelope: hex.EncodeToString(envOtherSecretID),
			Expect:   "auth",
		},
		{
			Name:     "password_with_null_kdf",
			K:        base.K,
			SecretID: base.SecretID,
			Password: "",
			KDF:      nil,
			SRV:      base.SRV,
			Envelope: hex.EncodeToString(envPassword),
			Expect:   "auth",
		},
		{
			Name:     "out_of_range_kdf",
			K:        base.K,
			SecretID: base.SecretID,
			Password: "task6-password",
			KDF:      outOfRangeKDF,
			SRV:      base.SRV,
			Envelope: "",
			Expect:   "kdf_desc",
		},
		{
			Name:     "padding_without_marker",
			K:        base.K,
			SecretID: base.SecretID,
			Password: base.Password,
			KDF:      base.KDF,
			SRV:      base.SRV,
			Envelope: hex.EncodeToString(envNoMarker),
			Expect:   "padding",
		},
		{
			Name:     "padding_wrong_bucket",
			K:        base.K,
			SecretID: base.SecretID,
			Password: base.Password,
			KDF:      base.KDF,
			SRV:      base.SRV,
			Envelope: hex.EncodeToString(envWrongBucket),
			Expect:   "padding",
		},
	}
	return cases, nil
}

func mustHexDecode(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// sealRawBlock encrypts block as is (no padding) with the envelope framing and
// AAD, so a vector can carry a block that authenticates but is badly padded.
func sealRawBlock(encKey, secretID []byte, d KDFDesc, block, nonce []byte) ([]byte, error) {
	aad, err := AAD(secretID, d)
	if err != nil {
		return nil, err
	}
	c, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(c)
	if err != nil {
		return nil, err
	}
	env := append([]byte{Version, Suite}, nonce...)
	return gcm.Seal(env, nonce, block, aad), nil
}
