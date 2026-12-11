package valkeystore

import (
	"strings"
	"testing"
)

// TestScriptNoLuaKeyBuilding verifies that no Lua script constructs key
// names inside the script body. Every key must be passed through KEYS by
// the Go side (§6.1). Scanning the script sources catches regressions.
func TestScriptNoLuaKeyBuilding(t *testing.T) {
	scripts := map[string]string{
		"reserve":         reserveScriptSrc,
		"complete":        completeScriptSrc,
		"markUploaded":    markUploadedScriptSrc,
		"read":            readScriptSrc,
		"burn":            burnScriptSrc,
		"envelopeLookup":  envelopeLookupSrc,
		"fileGrantLookup": fileGrantLookupSrc,
		"status":          statusScriptSrc,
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
// per grant member plus the four fixed keys and the two stored-bytes keys.
// This is the protocol the Go side must follow.
func TestScriptKeyCountBurn(t *testing.T) {
	// The script checks #members == #KEYS - 6: four fixed keys, the grant keys
	// and the trailing stored-bytes counter and index.
	// With 0 grants: KEYS = [rec, rcpt, tomb, gidx, cnt, idx] → #KEYS = 6,
	// #members = 0. OK.
	// With 1 grant:  KEYS = [rec, rcpt, tomb, gidx, gk, cnt, idx] → #KEYS = 7,
	// #members = 1. OK.
	// The script returns -1 on mismatch so the Go side can retry.
	src := burnScriptSrc
	if !strings.Contains(src, "#members ~= #KEYS - 6") {
		t.Fatal("burnScript missing index mismatch check")
	}
	if !strings.Contains(src, "SISMEMBER") {
		t.Fatal("burnScript missing SISMEMBER verification")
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
