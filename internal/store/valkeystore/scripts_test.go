package valkeystore

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crstian19/sealbox/internal/store"
)

// TestScriptNoLuaKeyBuilding verifies that no Lua script constructs key
// names inside the script body. Every key must be passed through KEYS by
// the Go side (§6.1). Scanning the script sources catches regressions.
func TestScriptNoLuaKeyBuilding(t *testing.T) {
	scripts := map[string]string{
		"reserve":          reserveScriptSrc,
		"complete":         completeScriptSrc,
		"markUploaded":     markUploadedScriptSrc,
		"read":             readScriptSrc,
		"burn":             burnScriptSrc,
		"adminBurn":        adminBurnScriptSrc,
		"adminBurnRequest": adminBurnRequestScriptSrc,
		"envelopeLookup":   envelopeLookupSrc,
		"fileGrantLookup":  fileGrantLookupSrc,
		"status":           statusScriptSrc,
	}

	for name, src := range scripts {
		t.Run(name, func(t *testing.T) {
			// Pattern: '.. 'sb:' .. or .. ':g:' .. or .. ':e:' .. or .. ':f:' ..
			// These would indicate key construction inside Lua.
			badPatterns := []string{
				"'sb:' ..",
				"'..':g:'..",
				"'..':e:'..",
				"'..':f:'..",
				"'..':gi'..",
				"'..':s'..",
				"'..':r'..",
				"'..':g:'",
				"'..':e:'",
				"'..':f:'",
			}
			for _, pat := range badPatterns {
				if strings.Contains(src, pat) {
					t.Fatalf("script %q builds keys inside Lua: contains %q", name, pat)
				}
			}
		})
	}
}

// TestScriptKeyCountBurn verifies that burnScript receives exactly one key
// per grant member plus the four fixed keys. This is the protocol the Go side
// must follow.
func TestScriptKeyCountBurn(t *testing.T) {
	// The script checks #members == #KEYS - 4: record, receipt, tombstone and
	// grant index, then the grant keys.
	// With 0 grants: KEYS = [rec, rcpt, tomb, gidx] → #KEYS = 4,
	// #members = 0. OK.
	// With 1 grant:  KEYS = [rec, rcpt, tomb, gidx, gk] → #KEYS = 5,
	// #members = 1. OK.
	// The script returns -1 on mismatch so the Go side can retry.
	src := burnScriptSrc
	if !strings.Contains(src, "#members ~= #KEYS - 4") {
		t.Fatal("burnScript missing index mismatch check")
	}
	if !strings.Contains(src, "SISMEMBER") {
		t.Fatal("burnScript missing SISMEMBER verification")
	}
}

// TestScriptKeyCountAdminBurn verifies the admin burn scripts use the same
// grant-index protocol as burnScript: four fixed keys plus one grant key per
// index member, and -1 on mismatch so the Go side retries.
func TestScriptKeyCountAdminBurn(t *testing.T) {
	for name, src := range map[string]string{
		"adminBurn":        adminBurnScriptSrc,
		"adminBurnRequest": adminBurnRequestScriptSrc,
	} {
		if !strings.Contains(src, "#members ~= #KEYS - 4") {
			t.Fatalf("%s missing index mismatch check", name)
		}
		if !strings.Contains(src, "SISMEMBER") {
			t.Fatalf("%s missing SISMEMBER verification", name)
		}
	}
}

// TestScriptKeyCountRead verifies the grant-index protocol of readScript: of
// the keys it receives, the record, the receipt, the tombstone, the grant
// index, the fresh envelope grant, the moved record and one fresh file grant per
// file are fixed, and every further key is an outstanding grant listed by the
// index.
func TestScriptKeyCountRead(t *testing.T) {
	if !strings.Contains(readScriptSrc, "#members ~= (#KEYS - 6 - fileCount)") {
		t.Fatal("readScript missing grant index mismatch check")
	}
}

// TestScriptNoLuaKeyBuildingRead verifies that readScript does not build
// grant keys from grant hashes inside Lua.
func TestScriptNoLuaKeyBuildingRead(t *testing.T) {
	src := readScriptSrc
	// The old script had: local envKey = 'sb:{' .. recId .. '}:e:' .. ARGV[5]
	// The new script must not have any '..' string concatenation for keys.
	if strings.Contains(src, "'sb:{'") {
		t.Fatal("readScript builds key prefix inside Lua")
	}
	if strings.Contains(src, "recId") {
		t.Fatal("readScript extracts recId from key name")
	}
}

// TestScriptSingleLapsePrelude guards the rule that only
// lapseRespondingPrelude lapses a response reservation (§4.3): a script that
// grew its own copy would drift from the lapsed-file bookkeeping the janitor
// reads (§6.2).
func TestScriptSingleLapsePrelude(t *testing.T) {
	raw := map[string]string{
		"respond": respondRequestScriptSrc,
		"reserve": reserveResponseScriptSrc,
		"key":     requestKeyScriptSrc,
	}
	for name, src := range raw {
		if strings.Contains(src, "local lapsedArgs = #ARGV") {
			t.Fatalf("script %q carries its own lapse logic instead of the prelude", name)
		}
	}
	composed := map[string]string{
		"respond": lapseRespondingPrelude + respondRequestScriptSrc,
		"reserve": lapseRespondingPrelude + reserveResponseScriptSrc,
		"key":     lapseRespondingPrelude + requestKeyScriptSrc,
	}
	for name, src := range composed {
		if got := strings.Count(src, "local lapsedArgs = #ARGV"); got != 1 {
			t.Fatalf("script %q has %d lapse preludes, want 1", name, got)
		}
	}
}

// accountScripts are the scripts of the stored-bytes account (§9): the only
// ones that may touch sb:{stored}:*.
var accountScripts = map[string]bool{
	"reserveStored": true,
	"releaseStored": true,
	"rescoreStored": true,
	"reclaimStored": true,
	"keepStored":    true,
}

// TestScriptOneSlot pins that no script spans a record and the stored-bytes
// account: a record lives under sb:{<id>} and the account under sb:{stored},
// so a script that touched both would be rejected by a multi-node cluster
// (§6.1). It reads the bodies that actually run, so a script cannot be
// composed with the account helpers and stay under the radar.
func TestScriptOneSlot(t *testing.T) {
	// Every script the store registers must be classified below; a new one
	// fails here until someone decides which slot it belongs to.
	const wantRegistered = 28
	if got := len(scriptSources); got != wantRegistered {
		t.Fatalf("%d scripts registered, want %d: classify the new one", got, wantRegistered)
	}

	for name, src := range scriptSources {
		touchesAccount := strings.Contains(src, "storedCnt") || strings.Contains(src, "storedIdx")
		switch {
		case accountScripts[name] && !touchesAccount:
			t.Fatalf("account script %q does not take the counter and the index", name)
		case !accountScripts[name] && touchesAccount:
			t.Fatalf("record script %q touches the stored-bytes account; a cluster would reject it", name)
		}
		if !accountScripts[name] {
			continue
		}
		// The account scripts read only their two keys, both under the same
		// hash tag.
		if !strings.Contains(src, "local storedCnt = KEYS[1]") ||
			!strings.Contains(src, "local storedIdx = KEYS[2]") {
			t.Fatalf("account script %q does not take the counter and the index as its two keys", name)
		}
		for _, bad := range []string{"KEYS[3]", "KEYS[4]"} {
			if strings.Contains(src, bad) {
				t.Fatalf("account script %q reads %s; it must touch only %s and %s", name, bad, storedCounterKey, storedIndexKey)
			}
		}
	}
}

// TestScriptKeysShareOneSlot checks the keys every script is called with: all
// of them must land in one cluster slot, which for Valkey means the same
// `{...}` hash tag (§6.1). The key lists below mirror the call sites; the
// source check above catches a script that grows a key from the other tag.
func TestScriptKeysShareOneSlot(t *testing.T) {
	id := store.ID(bytes.Repeat([]byte{0x5A}, store.IDSize))
	other := store.ID(bytes.Repeat([]byte{0x6B}, store.IDSize))
	grantHash := strings.Repeat("ab", 32)
	members := []string{"e:" + grantHash, "g:" + grantHash}

	// readKeys is the key list of a secret read: the record, the receipt, the
	// tombstone, the grant index, the fresh envelope grant, one fresh file
	// grant per file and every outstanding grant key.
	readKeys := make([]string, 0, 8)
	readKeys = append(readKeys,
		recordKey(id), receiptKey(id), tombstoneKey(id), grantIndexKey(id),
		envelopeGrantKey(id, grantHash), movedRecordKey(id), fileGrantKey(id, grantHash),
		envelopeGrantKey(id, grantHash), fileGrantKey(id, grantHash),
	)

	// requestFileGrantKeys is the key list of a response read: the record,
	// the tombstone, the grant index, one fresh grant per file and every
	// outstanding grant key.
	readResponseKeys := make([]string, 0, 5)
	readResponseKeys = append(readResponseKeys, requestKey(id), requestTombstoneKey(id), requestGrantIndexKey(id))
	for range 2 {
		readResponseKeys = append(readResponseKeys, requestFileGrantKey(id, grantHash))
	}

	cases := []struct {
		name string
		keys []string
	}{
		{"reserve", []string{recordKey(id)}},
		{"complete", []string{recordKey(id), receiptKey(id)}},
		{"markUploaded", []string{recordKey(id), receiptKey(id)}},
		{"read", readKeys}, {"burn", []string{recordKey(id), receiptKey(id), tombstoneKey(id), grantIndexKey(id),
			envelopeGrantKey(id, grantHash), fileGrantKey(id, grantHash)}},
		{"envelopeGrant", []string{envelopeGrantKey(id, grantHash), recordKey(id), movedRecordKey(id)}},
		{"fileGrant", []string{fileGrantKey(id, grantHash)}},
		{"status", []string{recordKey(id), receiptKey(id)}},
		{"reserveRequest", []string{requestKey(id)}},
		{"completeRequest", []string{requestKey(id)}},
		{"requestKey", []string{requestKey(id), requestLapsedKey(id)}},
		{"respond", []string{requestKey(id), requestLapsedKey(id)}},
		{"reserveResponse", []string{requestKey(id), requestLapsedKey(id)}},
		{"completeResponse", []string{requestKey(id)}},
		{"markResponseUploaded", []string{requestKey(id)}},
		{"readResponse", readResponseKeys},
		{"requestFileGrant", []string{requestFileGrantKey(id, grantHash)}},
		{"reserveStored", storedKeys()},
		{"releaseStored", storedKeys()},
		{"rescoreStored", storedKeys()},
		{"reclaimStored", storedKeys()},
		{"fullGrants", []string{fullGrantsKey}},
	}

	// The members the grant index carries must also be keys of the record's
	// slot, which the cases above already cover through both grant builders.
	if len(members) != 2 {
		t.Fatalf("fixture: %d grant kinds, want 2", len(members))
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.keys) == 0 {
				t.Fatal("no keys")
			}
			want := testHashTag(t, tc.keys[0])
			for _, k := range tc.keys {
				if got := testHashTag(t, k); got != want {
					t.Fatalf("key %q is in the {%s} slot, but the first key %q is in {%s}: one script cannot touch both",
						k, got, tc.keys[0], want)
				}
			}
		})
	}

	// Two records never share a slot, so a script never spans two secrets.
	if testHashTag(t, recordKey(id)) == testHashTag(t, recordKey(other)) {
		t.Fatal("two records landed in one slot")
	}
	// The account has a slot of its own, never one of a record.
	if testHashTag(t, storedCounterKey) == testHashTag(t, recordKey(id)) ||
		testHashTag(t, storedCounterKey) == testHashTag(t, requestKey(id)) {
		t.Fatal("the stored-bytes account shares a slot with a record")
	}
}

// testHashTag returns the cluster hash tag of a key: the text between the
// first `{` and the next `}`, which is what Valkey hashes to choose the slot.
// A key without a tag is hashed whole, so its tag is the key itself.
func testHashTag(t *testing.T, key string) string {
	t.Helper()
	open := strings.IndexByte(key, '{')
	if open < 0 {
		return key
	}
	end := strings.IndexByte(key[open:], '}')
	if end < 0 {
		return key
	}
	tag := key[open+1 : open+end]
	if tag == "" {
		// An empty tag makes Valkey hash the whole key, so two keys with the
		// same "tag" would land in different slots.
		t.Fatalf("key %q has an empty hash tag", key)
	}
	return tag
}

// scriptShebang pins the flags of every script: none, allow-oom, or no-writes
// with allow-oom for the ones that never write. Scripts
// that only read, spend or free an existing record, and the lean fallbacks
// for the two reads that would otherwise copy an envelope or add grants
// before freeing one, run at maxmemory; scripts that add a record or bytes
// keep the default flags and are refused. Every registered script must choose
// here, so a new script cannot land without a decision.
var scriptShebang = map[string]string{
	"reserve":                "",
	"complete":               "",
	"markUploaded":           "",
	"read":                   "",
	"readLean":               allowOOMShebang,
	"burn":                   allowOOMShebang,
	"adminBurn":              allowOOMShebang,
	"adminBurnRequest":       allowOOMShebang,
	"envelopeLookup":         readOnlyShebang,
	"fileGrantLookup":        readOnlyShebang,
	"status":                 readOnlyShebang,
	"reserveStored":          "",
	"releaseStored":          allowOOMShebang,
	"rescoreStored":          "",
	"reclaimStored":          allowOOMShebang,
	"keepStored":             "",
	"extendUpload":           "",
	"extendResponseUpload":   "",
	"fullGrants":             allowOOMShebang,
	"reserveRequest":         "",
	"completeRequest":        "",
	"respond":                "",
	"reserveResponse":        "",
	"completeResponse":       "",
	"markResponseUploaded":   "",
	"readResponseGrants":     "",
	"readResponseGrantsLean": allowOOMShebang,
	"requestKey":             allowOOMShebang,
}

// TestScriptLeanVariants pin that each lean fallback is the same source as
// the normal script with the allow-oom shebang, so the two cannot drift.
func TestScriptLeanVariants(t *testing.T) {
	if readLeanScriptSrc != allowOOMShebang+readScriptSrc {
		t.Fatal("readLean is not the normal read source with the allow-oom shebang")
	}
	if readResponseGrantsLeanScriptSrc != allowOOMShebang+readResponseGrantsScriptSrc {
		t.Fatal("readResponseGrantsLean is not the normal source with the allow-oom shebang")
	}
}

// TestScriptFlags checks the shebang of every registered script against the
// table above, on the exact source Valkey executes.
func TestScriptFlags(t *testing.T) {
	for name, want := range scriptShebang {
		src, ok := scriptSources[name]
		if !ok {
			t.Fatalf("scriptShebang names %q, which is not registered", name)
		}
		got := ""
		if strings.HasPrefix(src, "#!") {
			line, _, _ := strings.Cut(src, "\n")
			got = line + "\n"
		}
		if got != want {
			t.Fatalf("script %q shebang = %q, want %q", name, got, want)
		}
	}
	for name := range scriptSources {
		if _, ok := scriptShebang[name]; !ok {
			t.Fatalf("script %q is not classified in scriptShebang: choose its flags", name)
		}
	}
}
