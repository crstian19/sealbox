package valkeylimit

import (
	"strings"
	"testing"
)

// TestScriptFlags pins the shebang of every limiter script. Read-side buckets (read limits, failed-attempt hits and peeks) must
// count on a full Valkey; create-side counters (Allow, Acquire) and the byte
// Spend keep refusing. Release frees an existing slot, so it may run too.
func TestScriptFlags(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		shebang string // empty keeps the default flags
	}{
		{"window", windowScriptSrc, ""},
		{"readWindow", readWindowScriptSrc, allowOOMShebang},
		{"knownWindow", knownWindowScriptSrc, allowOOMShebang},
		{"peek", peekScriptSrc, readOnlyShebang},
		{"acquire", acquireScriptSrc, ""},
		{"release", releaseScriptSrc, allowOOMShebang},
		{"hold", holdScriptSrc, allowOOMShebang},
		{"drop", dropScriptSrc, allowOOMShebang},
		{"draw", drawScriptSrc, allowOOMShebang},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shebang(tc.src); got != tc.shebang {
				t.Fatalf("shebang = %q, want %q", got, tc.shebang)
			}
		})
	}
}

// shebang returns the first line of a script when it declares flags.
func shebang(src string) string {
	if !strings.HasPrefix(src, "#!") {
		return ""
	}
	line, _, _ := strings.Cut(src, "\n")
	return line + "\n"
}
