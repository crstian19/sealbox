package testctr

import (
	"os"
	"strings"
	"testing"
)

// TestValkeyImageIsTheDeployedOne keeps the tests on the store version people
// run: a bump in compose.yaml or the chart alone fails here.
func TestValkeyImageIsTheDeployedOne(t *testing.T) {
	ref, digest, ok := strings.Cut(ValkeyImage, "@")
	if !ok {
		t.Fatalf("%s has no digest", ValkeyImage)
	}
	_, tag, _ := strings.Cut(ref, ":")

	for file, want := range map[string][]string{
		"../../compose.yaml":               {ValkeyImage},
		"../../charts/sealbox/values.yaml": {"digest: " + digest, "tag: \"" + tag + "\""},
	} {
		body, err := os.ReadFile(file) //nolint:gosec // G304: the two fixed paths above
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !strings.Contains(string(body), w) {
				t.Errorf("%s does not hold %q: bump testctr.ValkeyImage with it", file, w)
			}
		}
	}
}
