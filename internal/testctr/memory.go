package testctr

import (
	"strconv"
	"strings"
	"testing"

	"github.com/valkey-io/valkey-go"
)

// UsedMemory returns the server's used_memory in bytes.
func UsedMemory(t *testing.T, client valkey.Client) int64 {
	t.Helper()
	info, err := client.Do(t.Context(), client.B().Info().Section("memory").Build()).ToString()
	if err != nil {
		t.Fatalf("info memory: %v", err)
	}
	for line := range strings.SplitSeq(info, "\r\n") {
		if v, ok := strings.CutPrefix(line, "used_memory:"); ok {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatalf("parse %q: %v", line, err)
			}
			return n
		}
	}
	t.Fatalf("used_memory missing from INFO memory:\n%s", info)
	return 0
}

// SetMaxmemory sets the server's memory limit in bytes; 0 removes it. 1 keeps
// the server full whatever it frees, for a test that needs writes refused.
func SetMaxmemory(t *testing.T, client valkey.Client, bytes int64) {
	t.Helper()
	cmd := client.B().ConfigSet().ParameterValue().ParameterValue("maxmemory", strconv.FormatInt(bytes, 10)).Build()
	if err := client.Do(t.Context(), cmd).Error(); err != nil {
		t.Fatalf("config set maxmemory %d: %v", bytes, err)
	}
}
