package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/store"
)

func BenchmarkReserveWith100kLiveRecords(b *testing.B) {
	clk := &fakeClockBench{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	s := store.NewMemory(clk)
	ctx := context.Background()

	// Fill to 99 999 so the timed loop can succeed once more.
	for range 99_999 {
		if _, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: 24 * time.Hour}); err != nil {
			b.Fatalf("reserve: %v", err)
		}
	}

	b.ResetTimer()
	for b.Loop() {
		_, _ = s.Reserve(ctx, store.Reservation{Views: 1, Expiry: 24 * time.Hour})
	}
}

type fakeClockBench struct {
	now time.Time
}

func (c *fakeClockBench) Now() time.Time { return c.now }
