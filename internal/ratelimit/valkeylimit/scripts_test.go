package valkeylimit

import (
	"strings"
	"testing"
)

// TestScriptAllowOOMFlags pins which limiter scripts carry the allow-oom
// shebang. Read-side buckets (read limits, failed-attempt hits and peeks) must
// count on a full Valkey; create-side counters (Allow, Acquire) and the byte
// Spend keep refusing. Release frees an existing slot, so it may run too.
func TestScriptAllowOOMFlags(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		allow bool
	}{
		{"window", windowScriptSrc, false},
		{"readWindow", readWindowScriptSrc, true},
		{"peek", peekScriptSrc, true},
		{"acquire", acquireScriptSrc, false},
		{"release", releaseScriptSrc, true},
		{"hold", holdScriptSrc, true},
		{"drop", dropScriptSrc, true},
		{"draw", drawScriptSrc, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			has := strings.HasPrefix(tc.src, allowOOMShebang)
			if has != tc.allow {
				t.Fatalf("allow-oom = %v, want %v", has, tc.allow)
			}
			if !tc.allow && strings.Contains(tc.src, "#!lua") {
				t.Fatal("has a shebang but must keep the default flags")
			}
		})
	}
}
