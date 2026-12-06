package store_test

import (
	"testing"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/storetest"
)

// TestMemStore runs the full conformance suite against the in-memory backend.
// The suite lives in storetest so the Valkey backend can reuse it; this runner
// is in package store_test to avoid an import cycle (storetest imports store).
func TestMemStore(t *testing.T) {
	storetest.Run(t, func(_ *testing.T, clock store.Clock) store.Store {
		return store.NewMemory(clock)
	})
}
