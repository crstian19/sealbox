package client

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/crstian19/sealbox/internal/suite1"
	"github.com/crstian19/sealbox/internal/suite2"
)

// The shared vectors of testdata/vectors (§7) pin what the browser derives and
// seals. Running them through the client link parsers and the derivation path proves the
// two clients agree, which is the whole point of this client: it is the one that
// does not trust the served JavaScript.

// kdfVector is the KDF description of a link vector; salt is hex.
type kdfVector struct {
	MKiB uint32 `json:"m_kib"`
	T    uint32 `json:"t"`
	P    uint32 `json:"p"`
	Salt string `json:"salt"`
}

// linkVector is one case of testdata/vectors/v1/link.json.
type linkVector struct {
	Name            string     `json:"name"`
	K               string     `json:"k"`         // hex
	SecretID        string     `json:"secret_id"` // hex
	Password        string     `json:"password"`
	KDF             *kdfVector `json:"kdf"`
	Plaintext       string     `json:"plaintext"` // the UTF-8 payload JSON
	LookupTokenHash string     `json:"lookup_token_hash"`
	ReadTokenHash   string     `json:"read_token_hash"`
	Envelope        string     `json:"envelope"` // hex
}

// TestLinkVectorsProveBrowserAgreement opens every browser-side link vector
// through the client: the link is built and parsed by it, the tokens must
// hash to what the vector pins, and the vector envelope must decrypt.
func TestLinkVectorsProveBrowserAgreement(t *testing.T) {
	var vectors []linkVector
	readVectors(t, "../../testdata/vectors/v1/link.json", &vectors)
	if len(vectors) == 0 {
		t.Fatal("link.json has no cases")
	}
	for _, v := range vectors {
		t.Run(v.Name, func(t *testing.T) {
			id := mustHex(t, v.SecretID)
			k := mustHex(t, v.K)

			l, err := parseSecretLink(secretLinkURL("https://sealbox.example", b64u(id), k))
			if err != nil {
				t.Fatalf("parse the link: %v", err)
			}
			if string(l.idBytes) != string(id) || string(l.key) != string(k) {
				t.Fatal("the client parsed a different key or id than the vector")
			}

			desc := suite1.KDFDesc{}
			if v.KDF != nil {
				desc = suite1.KDFDesc{
					MemoryKiB: v.KDF.MKiB,
					Time:      v.KDF.T,
					Threads:   v.KDF.P,
					Salt:      mustHex(t, v.KDF.Salt),
				}
			}
			keys, err := suite1.DeriveKeys(l.key, l.idBytes, []byte(v.Password), desc)
			if err != nil {
				t.Fatalf("derive the keys: %v", err)
			}
			lookupHash := suite1.TokenHash(keys.LookupToken)
			if got := hex.EncodeToString(lookupHash[:]); got != v.LookupTokenHash {
				t.Fatalf("lookup token hash = %s, want %s", got, v.LookupTokenHash)
			}
			readHash := suite1.TokenHash(keys.ReadToken)
			if got := hex.EncodeToString(readHash[:]); got != v.ReadTokenHash {
				t.Fatalf("read token hash = %s, want %s", got, v.ReadTokenHash)
			}

			// The envelope the browser sealed must open here, with K, the
			// password and the KDF description of the metadata.
			plaintext, err := suite1.Open(keys.EncKey, l.idBytes, desc, mustHex(t, v.Envelope))
			if err != nil {
				t.Fatalf("open the vector envelope: %v", err)
			}
			if string(plaintext) != v.Plaintext {
				t.Fatalf("plaintext = %q, want %q", plaintext, v.Plaintext)
			}
		})
	}
}

// requestVector is one case of testdata/vectors/v1/request.json (hex fields
// unless the name says fragment or plaintext, which is also hex).
type requestVector struct {
	Name            string `json:"name"`
	M               string `json:"m"`
	RequestID       string `json:"request_id"`
	R               string `json:"r"`
	HPK             string `json:"hpk"`
	RespondToken    string `json:"respond_token"`
	PublicFragment  string `json:"public_fragment"`
	PrivateFragment string `json:"private_fragment"`
	Plaintext       string `json:"plaintext"` // hex of the payload JSON
	Envelope        string `json:"envelope"`  // hex
}

// TestRequestVectorsProveBrowserAgreement parses both links of every request
// vector through the client and decrypts the browser-sealed envelope, so the
// fragments the browser builds and the client builds cannot drift apart.
func TestRequestVectorsProveBrowserAgreement(t *testing.T) {
	var vectors []requestVector
	readVectors(t, "../../testdata/vectors/v1/request.json", &vectors)
	if len(vectors) == 0 {
		t.Fatal("request.json has no cases")
	}
	for _, v := range vectors {
		t.Run(v.Name, func(t *testing.T) {
			id := mustHex(t, v.RequestID)

			public, err := parsePublicRequestLink("https://sealbox.example/r/" + b64u(id) + "#" + v.PublicFragment)
			if err != nil {
				t.Fatalf("parse the public link: %v", err)
			}
			if got := hex.EncodeToString(public.hpk); got != v.HPK {
				t.Fatalf("H(pk) = %s, want %s", got, v.HPK)
			}
			if got := hex.EncodeToString(public.r); got != v.R {
				t.Fatalf("R = %s, want %s", got, v.R)
			}
			respondToken, err := suite2.RespondToken(public.r, public.idBytes)
			if err != nil {
				t.Fatalf("derive the respond token: %v", err)
			}
			if got := hex.EncodeToString(respondToken); got != v.RespondToken {
				t.Fatalf("respond token = %s, want %s", got, v.RespondToken)
			}

			private, err := parsePrivateRequestLink("https://sealbox.example/r/" + b64u(id) + "/open#" + v.PrivateFragment)
			if err != nil {
				t.Fatalf("parse the private link: %v", err)
			}
			if got := hex.EncodeToString(private.m); got != v.M {
				t.Fatalf("M = %s, want %s", got, v.M)
			}
			plaintext, err := suite2.Open(private.m, private.idBytes, mustHex(t, v.Envelope))
			if err != nil {
				t.Fatalf("open the vector envelope: %v", err)
			}
			if got := hex.EncodeToString(plaintext); got != v.Plaintext {
				t.Fatalf("plaintext = %s, want %s", got, v.Plaintext)
			}
		})
	}
}

// readVectors decodes a vector file into v.
func readVectors(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // fixed testdata path, never user input
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}

// mustHex decodes a hex vector field.
func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex %q: %v", s, err)
	}
	return b
}
