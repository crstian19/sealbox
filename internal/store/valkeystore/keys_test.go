package valkeystore

import (
	"crypto/rand"
	"strings"
	"testing"

	"github.com/crstian19/sealbox/internal/store"
)

// TestKeysHashTag verifies that every key built for one id shares the hash tag
// sb:{<id>}: so all keys of one secret land in the same cluster slot.
func TestKeysHashTag(t *testing.T) {
	// Intentional break: verify the test would fail on wrong prefix.
	{
		id := make(store.ID, store.IDSize)
		_, _ = rand.Read(id)
		got := "wrong-prefix:" + id.String() + ":s"
		if !strings.HasPrefix(got, "sb:{") {
			t.Logf("intentional break confirmed: %q has wrong prefix", got)
		} else {
			t.Fatal("expected intentional break to have wrong prefix")
		}
	}

	// Valid keys.
	for i := range 20 {
		id := make(store.ID, store.IDSize)
		if _, err := rand.Read(id); err != nil {
			t.Fatal(err)
		}
		sid := id
		expectedPrefix := "sb:{" + sid.String() + "}:"

		keys := []string{
			recordKey(sid),
			receiptKey(sid),
			tombstoneKey(sid),
			grantIndexKey(sid),
			envelopeGrantKey(sid, "abc123"),
			fileGrantKey(sid, "def456"),
		}

		for _, key := range keys {
			if !strings.HasPrefix(key, expectedPrefix) {
				t.Fatalf("iteration %d: key %q does not start with prefix %q", i, key, expectedPrefix)
			}
		}
	}
}
