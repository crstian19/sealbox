// Vector tests for suite 2 (§7).
//
// request.json holds the fixed inputs of the request flow (M, request id)
// and every value the browser side must reproduce: derived tokens, the
// X-Wing key material, both link fragments, the plaintext payload and one
// fixed envelope. Because the HPKE encapsulation is randomized, the
// envelope bytes are a capture of one Seal run, not a re-derivation: each
// case is verified by Open(envelope) == plaintext plus the derived-value
// cross-checks.
//
// JSON shape (hex everywhere, unpadded):
//
//	{
//	  "name":             short case label
//	  "m":                32-byte request master M
//	  "request_id":       16-byte request id
//	  "r":                32-byte respond secret R
//	  "seed":             32-byte X-Wing private seed
//	  "pk":               1216-byte serialized X-Wing public key
//	  "hpk":              32-byte SHA-256 of pk
//	  "read_token":       32-byte read token
//	  "respond_token":    32-byte respond token
//	  "public_fragment":  "2.<b64u(hpk)>.<b64u(r)>", unpadded base64url
//	  "private_fragment": "2.<b64u(m)>",              unpadded base64url
//	  "plaintext":        hex of the JSON payload exactly as sealed (§3.4)
//	  "envelope":         hex of the full suite 2 envelope (§4.3)
//	}
//
// request_invalid.json holds envelopes that must fail Open:
//
//	{
//	  "name":       short case label
//	  "m":          32-byte request master M the test opens with
//	  "request_id": 16-byte request id the test opens with
//	  "envelope":   hex envelope, or "" when the case has none
//	  "expect":     "auth" (the unified ErrInvalidEnvelope sentinel)
//	}
//
// request_from_browser.json holds envelopes sealed by the browser
// implementation (web/src/lib/crypto/suite2.ts) that this test suite must
// open:
//
//	{
//	  "name":       short case label
//	  "m":          32-byte request master M (hex)
//	  "request_id": 16-byte request id (hex)
//	  "plaintext":  hex of the marshalled payload exactly as sealed (§3.4)
//	  "envelope":   hex of the full suite 2 envelope (§4.3)
//	}
//
// The seal side (encapsulation, nonce) is randomized on every run, so a
// regenerated request_from_browser.json never matches byte for byte; the
// test only verifies Open(envelope) == plaintext.
//
// Regenerate with: go test ./internal/suite2 -update-request (request.json
// and request_invalid.json) or cd web && bun scripts/gen-request-from-browser.ts
// (request_from_browser.json).
package suite2

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crstian19/sealbox/internal/suite1"
)

var updateRequest = flag.Bool("update-request", false, "update suite 2 request test vectors")

// RequestVectorCase is one request flow vector case (§7).
type RequestVectorCase struct {
	Name            string `json:"name"`
	M               string `json:"m"`               // hex, 32 bytes
	RequestID       string `json:"request_id"`      // hex, 16 bytes
	R               string `json:"r"`               // hex, 32 bytes
	Seed            string `json:"seed"`            // hex, 32 bytes
	PK              string `json:"pk"`              // hex, 1216 bytes
	HPK             string `json:"hpk"`             // hex, 32 bytes
	ReadToken       string `json:"read_token"`      // hex, 32 bytes
	RespondToken    string `json:"respond_token"`   // hex, 32 bytes
	PublicFragment  string `json:"public_fragment"` // "2.<b64u(hpk)>.<b64u(r)>"
	PrivateFragment string `json:"private_fragment"`
	Plaintext       string `json:"plaintext"` // hex
	Envelope        string `json:"envelope"`  // hex
}

// RequestInvalidCase is one vector whose envelope must fail Open (§7).
type RequestInvalidCase struct {
	Name      string `json:"name"`
	M         string `json:"m"`          // hex
	RequestID string `json:"request_id"` // hex
	Envelope  string `json:"envelope"`   // hex
	Expect    string `json:"expect"`     // auth
}

// RequestFromBrowserCase is one envelope the browser implementation sealed
// (generated in web/scripts/gen-request-from-browser.ts) that must open
// here, proving TS → Go the same way request.json proves Go → TS (§7).
type RequestFromBrowserCase struct {
	Name      string `json:"name"`
	M         string `json:"m"`          // hex, 32 bytes
	RequestID string `json:"request_id"` // hex, 16 bytes
	Plaintext string `json:"plaintext"`  // hex
	Envelope  string `json:"envelope"`   // hex
}

// mustHex decodes a vector hex field or fails the test.
func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex: %v", err)
	}
	return b
}

// fixedScalar returns a deterministic byte string of length n filled with
// byte(pattern + i), the same style as the suite1 generator.
func fixedScalar(n, pattern int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(pattern + i) //nolint:gosec // bounded pattern and index, no overflow
	}
	return out
}

// TestRequestVectors loads and checks request.json and request_invalid.json (§7).
func TestRequestVectors(t *testing.T) {
	vectorsPath := filepath.Join("..", "..", "testdata", "vectors", "v1", "request.json")
	invalidPath := filepath.Join("..", "..", "testdata", "vectors", "v1", "request_invalid.json")
	if *updateRequest {
		generateRequestVectors(t, vectorsPath, invalidPath)
		return
	}

	var cases []RequestVectorCase
	data, err := os.ReadFile(vectorsPath) //nolint:gosec // test data path
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatalf("unmarshal vectors: %v", err)
	}

	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			m := mustHex(t, c.M)
			requestID := mustHex(t, c.RequestID)

			// Derived values must match the vector.
			keys, err := DeriveKeys(m, requestID)
			if err != nil {
				t.Fatalf("DeriveKeys: %v", err)
			}
			if hex.EncodeToString(keys.R) != c.R {
				t.Fatalf("r mismatch")
			}
			if hex.EncodeToString(keys.Seed) != c.Seed {
				t.Fatalf("seed mismatch")
			}
			if hex.EncodeToString(keys.PublicKey) != c.PK {
				t.Fatalf("pk mismatch")
			}
			if hex.EncodeToString(keys.HPK[:]) != c.HPK {
				t.Fatalf("hpk mismatch")
			}
			if hex.EncodeToString(keys.ReadToken) != c.ReadToken {
				t.Fatalf("read_token mismatch")
			}
			if hex.EncodeToString(keys.RespondToken) != c.RespondToken {
				t.Fatalf("respond_token mismatch")
			}

			// The stored pk must validate for the server (§4.2).
			if err := ValidatePublicKey(keys.PublicKey); err != nil {
				t.Fatalf("ValidatePublicKey: %v", err)
			}

			// Fragments must round trip.
			gotPub, err := PublicFragment(keys.HPK[:], keys.R)
			if err != nil {
				t.Fatalf("PublicFragment: %v", err)
			}
			if gotPub != c.PublicFragment {
				t.Fatalf("public_fragment mismatch: got %q", gotPub)
			}
			gotPriv, err := PrivateFragment(m)
			if err != nil {
				t.Fatalf("PrivateFragment: %v", err)
			}
			if gotPriv != c.PrivateFragment {
				t.Fatalf("private_fragment mismatch: got %q", gotPriv)
			}

			// Open the captured envelope with the vector inputs.
			env := mustHex(t, c.Envelope)
			plaintext := mustHex(t, c.Plaintext)
			got, err := Open(m, requestID, env)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if string(got) != string(plaintext) {
				t.Fatalf("Open payload mismatch: got %d bytes, want %d", len(got), len(plaintext))
			}

			// CheckKey must accept the matching pair (§4.2).
			if err := CheckKey(keys.PublicKey, keys.HPK[:]); err != nil {
				t.Fatalf("CheckKey: %v", err)
			}
		})
	}

	// Cross-check the invalid vectors too.
	var invalidCases []RequestInvalidCase
	data, err = os.ReadFile(invalidPath) //nolint:gosec // test data path
	if err != nil {
		t.Fatalf("read invalid vectors: %v", err)
	}
	if err := json.Unmarshal(data, &invalidCases); err != nil {
		t.Fatalf("unmarshal invalid vectors: %v", err)
	}
	for _, ic := range invalidCases {
		t.Run("invalid_"+ic.Name, func(t *testing.T) {
			m := mustHex(t, ic.M)
			requestID := mustHex(t, ic.RequestID)
			env := mustHex(t, ic.Envelope)
			_, err := Open(m, requestID, env)
			if err == nil {
				t.Fatalf("Open succeeded on invalid vector %q", ic.Name)
			}
		})
	}
}

// buildPayload marshals a text payload the way both suites seal it (§3.4).
func buildPayload(t *testing.T, text string) []byte {
	t.Helper()
	out, err := suite1.MarshalPayload(suite1.Payload{Kind: suite1.KindText, Text: text})
	if err != nil {
		t.Fatalf("MarshalPayload: %v", err)
	}
	return out
}

func generateRequestVectors(t *testing.T, vectorsPath, invalidPath string) {
	t.Helper()

	// Fixed inputs: two distinct M / request-id pairs so the vectors cover
	// more than one derivation chain (suite1 style).
	m := fixedScalar(KeySize, 0x10)
	requestID := fixedScalar(IDSize, 0xa0)
	m2 := fixedScalar(KeySize, 0x30)
	requestID2 := fixedScalar(IDSize, 0xc0)

	type caseSpec struct {
		name      string
		m         []byte
		requestID []byte
		text      string
	}

	const sixtyFourKiB = 64 * 1024

	caseSpecs := []caseSpec{
		{name: "text", m: m, requestID: requestID, text: "hello sealbox suite 2"},
		{name: "empty_text", m: m, requestID: requestID, text: ""},
		{name: "unicode_text", m: m2, requestID: requestID2, text: "¡hola! ✓ 日本語 🛡️ mundo"},
		{name: "text_64kib", m: m2, requestID: requestID2, text: strings.Repeat("a", sixtyFourKiB)},
	}

	cases := make([]RequestVectorCase, 0, len(caseSpecs))
	for _, cs := range caseSpecs {
		plaintext := buildPayload(t, cs.text)
		keys, err := DeriveKeys(cs.m, cs.requestID)
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		pubFrag, err := PublicFragment(keys.HPK[:], keys.R)
		if err != nil {
			t.Fatalf("PublicFragment: %v", err)
		}
		privFrag, err := PrivateFragment(cs.m)
		if err != nil {
			t.Fatalf("PrivateFragment: %v", err)
		}
		// The HPKE encapsulation of Seal is randomized by the KEM, so this
		// call fixes the envelope bytes for the vector once and for all;
		// the check side only Opens the captured bytes (§7).
		env, err := Seal(keys.PublicKey, keys.R, cs.requestID, plaintext)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		cases = append(cases, RequestVectorCase{
			Name:            cs.name,
			M:               hex.EncodeToString(cs.m),
			RequestID:       hex.EncodeToString(cs.requestID),
			R:               hex.EncodeToString(keys.R),
			Seed:            hex.EncodeToString(keys.Seed),
			PK:              hex.EncodeToString(keys.PublicKey),
			HPK:             hex.EncodeToString(keys.HPK[:]),
			ReadToken:       hex.EncodeToString(keys.ReadToken),
			RespondToken:    hex.EncodeToString(keys.RespondToken),
			PublicFragment:  pubFrag,
			PrivateFragment: privFrag,
			Plaintext:       hex.EncodeToString(plaintext),
			Envelope:        hex.EncodeToString(env),
		})
	}

	data, err := json.MarshalIndent(cases, "", "  ")
	if err != nil {
		t.Fatalf("marshal vectors: %v", err)
	}
	if err := os.WriteFile(vectorsPath, data, 0o644); err != nil { //nolint:gosec // test vector output
		t.Fatalf("write vectors: %v", err)
	}

	invalidCases, err := requestInvalidVectors(cases[0])
	if err != nil {
		t.Fatalf("invalid vectors: %v", err)
	}
	data, err = json.MarshalIndent(invalidCases, "", "  ")
	if err != nil {
		t.Fatalf("marshal invalid vectors: %v", err)
	}
	if err := os.WriteFile(invalidPath, data, 0o644); err != nil { //nolint:gosec // test vector output
		t.Fatalf("write invalid vectors: %v", err)
	}
}

// TestRequestFromBrowserVectors opens envelopes the browser implementation
// sealed (§7), proving TS → Go the same way the valid vectors prove Go → TS.
func TestRequestFromBrowserVectors(t *testing.T) {
	browserPath := filepath.Join("..", "..", "testdata", "vectors", "v1", "request_from_browser.json")
	var browserCases []RequestFromBrowserCase
	data, err := os.ReadFile(browserPath) //nolint:gosec // test data path
	if err != nil {
		t.Fatalf("read browser vectors: %v", err)
	}
	if err := json.Unmarshal(data, &browserCases); err != nil {
		t.Fatalf("unmarshal browser vectors: %v", err)
	}
	if len(browserCases) == 0 {
		t.Fatal("request_from_browser.json has no cases")
	}
	for _, c := range browserCases {
		t.Run("browser_"+c.Name, func(t *testing.T) {
			m := mustHex(t, c.M)
			requestID := mustHex(t, c.RequestID)
			plaintext := mustHex(t, c.Plaintext)
			envelope := mustHex(t, c.Envelope)
			got, err := Open(m, requestID, envelope)
			if err != nil {
				t.Fatalf("Open browser-sealed envelope: %v", err)
			}
			if !bytes.Equal(got, plaintext) {
				t.Fatalf("Open payload mismatch: got %d bytes, want %d", len(got), len(plaintext))
			}
		})
	}
}

// requestInvalidVectors builds envelopes that must fail Open, derived from
// the first valid case (§7). A flipped bit anywhere in enc, nonce,
// ciphertext or tag must fail, as must wrong version and suite bytes, a
// truncated envelope, a wrong M and a wrong request id. Every failure must
// be the one unified ErrInvalidEnvelope sentinel, recorded as "auth".
func requestInvalidVectors(base RequestVectorCase) ([]RequestInvalidCase, error) {
	env, err := hex.DecodeString(base.Envelope)
	if err != nil {
		return nil, fmt.Errorf("decode base envelope: %w", err)
	}
	if len(env) < minEnvelopeLen {
		return nil, fmt.Errorf("base envelope too short: %d", len(env))
	}
	flip := func(offset int) []byte {
		out := append([]byte(nil), env...)
		out[offset] ^= 0x01
		return out
	}
	wrongVersion := append([]byte(nil), env...)
	wrongVersion[0] = Version ^ 0x01
	wrongSuite := append([]byte(nil), env...)
	wrongSuite[1] = Suite ^ 0x01
	truncated := append([]byte(nil), env...)
	truncated = truncated[:len(truncated)-1]
	// Wrong M and wrong request id keep the envelope intact and change the
	// opening inputs instead.
	wrongM, err := hex.DecodeString(base.M)
	if err != nil {
		return nil, fmt.Errorf("decode base m: %w", err)
	}
	wrongM[0] ^= 0xff
	wrongID, err := hex.DecodeString(base.RequestID)
	if err != nil {
		return nil, fmt.Errorf("decode base request id: %w", err)
	}
	wrongID[0] ^= 0xff

	return []RequestInvalidCase{
		{Name: "flipped_enc_bit", M: base.M, RequestID: base.RequestID, Envelope: hex.EncodeToString(flip(2)), Expect: "auth"},
		{Name: "flipped_nonce_bit", M: base.M, RequestID: base.RequestID, Envelope: hex.EncodeToString(flip(2 + EncSize)), Expect: "auth"},
		{Name: "flipped_ciphertext_bit", M: base.M, RequestID: base.RequestID, Envelope: hex.EncodeToString(flip(2 + EncSize + NonceSize)), Expect: "auth"},
		{Name: "flipped_tag_bit", M: base.M, RequestID: base.RequestID, Envelope: hex.EncodeToString(flip(len(env) - 1)), Expect: "auth"},
		{Name: "wrong_version", M: base.M, RequestID: base.RequestID, Envelope: hex.EncodeToString(wrongVersion), Expect: "auth"},
		{Name: "wrong_suite", M: base.M, RequestID: base.RequestID, Envelope: hex.EncodeToString(wrongSuite), Expect: "auth"},
		{Name: "truncated", M: base.M, RequestID: base.RequestID, Envelope: hex.EncodeToString(truncated), Expect: "auth"},
		{Name: "wrong_m", M: hex.EncodeToString(wrongM), RequestID: base.RequestID, Envelope: base.Envelope, Expect: "auth"},
		{Name: "wrong_request_id", M: base.M, RequestID: hex.EncodeToString(wrongID), Envelope: base.Envelope, Expect: "auth"},
	}, nil
}
