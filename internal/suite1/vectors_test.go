package suite1

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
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
	if *update {
		generateVectors(t, vectorsPath, padmePath)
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
			env, err := Seal(ek, secretID, d, []byte(c.Plaintext), nonce)
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			if hex.EncodeToString(env) != c.Envelope {
				t.Fatalf("envelope mismatch")
			}

			// Verify srv is used in FileKey (not tested here, just check it decodes).
			if len(srv) != KeySize {
				t.Fatalf("srv length = %d, want %d", len(srv), KeySize)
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

func (pc PadmeCase) Name() string {
	return "n=" + itoa(pc.N)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func generateVectors(t *testing.T, vectorsPath, padmePath string) {
	t.Helper()

	// Fixed inputs.
	k := make([]byte, KeySize)
	for i := range k {
		k[i] = byte(i)
	}
	secretID := make([]byte, IDSize)
	for i := range secretID {
		secretID[i] = byte(0xa0 + i)
	}
	srv := make([]byte, KeySize)
	for i := range srv {
		srv[i] = byte(0xb0 + i)
	}

	cases := []VectorCase{
		{
			Name:      "no_password_short_text",
			K:         hex.EncodeToString(k),
			SecretID:  hex.EncodeToString(secretID),
			Password:  "",
			KDF:       nil,
			SRV:       hex.EncodeToString(srv),
			Nonce:     hex.EncodeToString(make([]byte, NonceSize)),
			Plaintext: `{"kind":"text","text":"hello"}`,
		},
		{
			Name:      "no_password_empty_text",
			K:         hex.EncodeToString(k),
			SecretID:  hex.EncodeToString(secretID),
			Password:  "",
			KDF:       nil,
			SRV:       hex.EncodeToString(srv),
			Nonce:     hex.EncodeToString(make([]byte, NonceSize)),
			Plaintext: `{"kind":"text","text":""}`,
		},
		{
			Name:      "no_password_crosses_256",
			K:         hex.EncodeToString(k),
			SecretID:  hex.EncodeToString(secretID),
			Password:  "",
			KDF:       nil,
			SRV:       hex.EncodeToString(srv),
			Nonce:     hex.EncodeToString(make([]byte, NonceSize)),
			Plaintext: `{"kind":"text","text":"` + string(make([]byte, 255)) + `"}`,
		},
		{
			Name:      "password_fast_kdf",
			K:         hex.EncodeToString(k),
			SecretID:  hex.EncodeToString(secretID),
			Password:  "test-password",
			KDF:       &KDFVec{MKiB: 19456, T: 2, P: 1, Salt: hex.EncodeToString(make([]byte, SaltSize))},
			SRV:       hex.EncodeToString(srv),
			Nonce:     hex.EncodeToString(make([]byte, NonceSize)),
			Plaintext: `{"kind":"text","text":"secret"}`,
		},
		{ //nolint:gosec // test vector with password field
			Name:      "password_non_ascii",
			K:         hex.EncodeToString(k),
			SecretID:  hex.EncodeToString(secretID),
			Password:  "contraseña ✓", //nolint:gosec // test vector password
			KDF:       &KDFVec{MKiB: 19456, T: 2, P: 1, Salt: hex.EncodeToString(make([]byte, SaltSize))},
			SRV:       hex.EncodeToString(srv),
			Nonce:     hex.EncodeToString(make([]byte, NonceSize)),
			Plaintext: `{"kind":"text","text":"hola"}`,
		},
	}

	// Compute expected outputs for each case.
	for i := range cases {
		c := &cases[i]
		kBytes, _ := hex.DecodeString(c.K)
		secretIDBytes, _ := hex.DecodeString(c.SecretID)
		nonceBytes, _ := hex.DecodeString(c.Nonce)

		var d KDFDesc
		if c.KDF != nil {
			salt, _ := hex.DecodeString(c.KDF.Salt)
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

		env, err := Seal(ek, secretIDBytes, d, []byte(c.Plaintext), nonceBytes)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		c.Envelope = hex.EncodeToString(env)
	}

	// Write link.json.
	data, err := json.MarshalIndent(cases, "", "  ") //nolint:gosec // test vector generation
	if err != nil {
		t.Fatalf("marshal vectors: %v", err)
	}
	if err := os.WriteFile(vectorsPath, data, 0o644); err != nil { //nolint:gosec // test vector output
		t.Fatalf("write vectors: %v", err)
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
