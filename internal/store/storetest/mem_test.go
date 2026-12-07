package storetest

import (
	"testing"

	"github.com/crstian19/sealbox/internal/store"
)

func TestConformance(t *testing.T) {
	Run(t, func(t *testing.T, clock store.Clock) store.Store {
		t.Helper()
		return store.NewMemory(clock)
	})
}

func TestRequestConformance(t *testing.T) {
	RunRequests(t, func(t *testing.T, clock store.Clock) store.RequestStore {
		t.Helper()
		return store.NewRequestMemory(clock)
	})
}

func TestRequestFilesConformance(t *testing.T) {
	RunRequestsFiles(t, func(t *testing.T, clock store.Clock) store.RequestStore {
		t.Helper()
		return store.NewRequestMemory(clock)
	})
}
