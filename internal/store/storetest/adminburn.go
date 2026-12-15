package storetest

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/store"
)

// runAdminBurn exercises the operator burn of secrets on every backend.
func runAdminBurn(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.Store) {
	t.Helper()
	ctx := t.Context()

	t.Run("unknown id is not found", func(t *testing.T) {
		s, _ := setup(t, newStore)
		unknown := store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize))
		if err := s.AdminBurn(ctx, unknown); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("admin burn unknown = %v, want ErrNotFound", err)
		}
	})

	t.Run("pending secret is burned", func(t *testing.T) {
		s, clk := setup(t, newStore)
		rec := reserveWithCaps(t, s, clk, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x31}, store.IDSize), PaddedSize: 256}},
		})
		if err := s.AdminBurn(ctx, rec.id); err != nil {
			t.Fatalf("admin burn pending: %v", err)
		}
		if alive, err := s.Exists(ctx, rec.id); err != nil || alive {
			t.Fatalf("exists after admin burn = %v, %v; want false, nil", alive, err)
		}
		if err := s.AdminBurn(ctx, rec.id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second admin burn = %v, want ErrNotFound", err)
		}
	})

	t.Run("ready secret loses grants and receipt is burned", func(t *testing.T) {
		s, clk := setup(t, newStore)
		fileID := bytes.Repeat([]byte{0x33}, store.IDSize)
		rec := reserveWithCaps(t, s, clk, store.Reservation{
			Views:  2,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		read := bytes.Repeat([]byte{0x77}, store.TokenSize)
		if err := s.Complete(ctx, rec.id, rec.creator, store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
			ReadHash:   hashOf(read),
			Envelope:   []byte{0x01, 0x01, 0x03},
		}); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := s.MarkFileUploaded(ctx, rec.id, rec.creator, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		res, err := s.Read(ctx, rec.id, read)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if err := s.AdminBurn(ctx, rec.id); err != nil {
			t.Fatalf("admin burn ready: %v", err)
		}
		if _, err := s.Envelope(ctx, rec.id, res.EnvelopeGrant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("envelope grant after admin burn = %v, want ErrNotFound", err)
		}
		if err := s.FileGrant(ctx, rec.id, fileID, res.FileGrants[0].Grant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("file grant after admin burn = %v, want ErrNotFound", err)
		}
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status after admin burn: %v", err)
		}
		if st.State != store.StateBurned {
			t.Fatalf("state after admin burn = %q, want burned", st.State)
		}
		if err := s.AdminBurn(ctx, rec.id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second admin burn = %v, want ErrNotFound", err)
		}
	})

	t.Run("grants after the last read are removed", func(t *testing.T) {
		s, clk := setup(t, newStore)
		rec := reserveReady(t, s, clk, 1)
		res, err := s.Read(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if err := s.AdminBurn(ctx, rec.id); err != nil {
			t.Fatalf("admin burn after last read: %v", err)
		}
		if _, err := s.Envelope(ctx, rec.id, res.EnvelopeGrant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("envelope grant after admin burn = %v, want ErrNotFound", err)
		}
		if ok, err := s.HasTombstone(ctx, rec.id); err != nil || ok {
			t.Fatalf("tombstone after admin burn = %v, %v; want false, nil", ok, err)
		}
		if err := s.AdminBurn(ctx, rec.id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second admin burn = %v, want ErrNotFound", err)
		}
	})

	t.Run("expired secret is not found", func(t *testing.T) {
		s, clk := setup(t, newStore)
		rec := reserveReady(t, s, clk, 1)
		clk.Advance(25 * time.Hour)
		if err := s.AdminBurn(ctx, rec.id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("admin burn expired = %v, want ErrNotFound", err)
		}
	})
}

// runRequestAdminBurn exercises the operator burn of requests on every backend.
func runRequestAdminBurn(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.RequestStore) {
	t.Helper()
	ctx := t.Context()

	t.Run("unknown id is not found", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		unknown := store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize))
		if err := s.AdminBurn(ctx, unknown); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("admin burn request unknown = %v, want ErrNotFound", err)
		}
	})

	t.Run("pending request is burned", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		res, err := s.ReserveRequest(ctx)
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if err := s.AdminBurn(ctx, res.ID); err != nil {
			t.Fatalf("admin burn pending request: %v", err)
		}
		if err := s.AdminBurn(ctx, res.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second admin burn = %v, want ErrNotFound", err)
		}
	})

	t.Run("open request is burned", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		rec := openRequest(t, s)
		if err := s.AdminBurn(ctx, rec.id); err != nil {
			t.Fatalf("admin burn open request: %v", err)
		}
		if _, err := s.RequestKey(ctx, rec.id, rec.respondToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("key after admin burn = %v, want ErrNotFound", err)
		}
		if err := s.AdminBurn(ctx, rec.id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second admin burn = %v, want ErrNotFound", err)
		}
	})

	t.Run("answered request is burned", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		rec := openRequest(t, s)
		if err := s.Respond(ctx, rec.id, rec.respondToken, []byte{0x01, 0x02, 0x03}); err != nil {
			t.Fatalf("respond: %v", err)
		}
		if err := s.AdminBurn(ctx, rec.id); err != nil {
			t.Fatalf("admin burn answered request: %v", err)
		}
		if _, err := s.ReadResponse(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read after admin burn = %v, want ErrNotFound", err)
		}
	})
}

// runRequestAdminBurnFiles exercises the operator burn of a file response
// before and after its read, including the live grant cleanup.
func runRequestAdminBurnFiles(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.RequestStore) {
	t.Helper()
	ctx := t.Context()

	t.Run("read response loses grants and tombstone", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		rec := openRequest(t, s)
		files := requestFiles(2)
		upload := reserveResponse(t, s, rec, files)
		completeFileResponse(t, s, rec, files, upload, []byte{0x01, 0x02, 0xAA})
		res, err := s.ReadResponse(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		if err := s.AdminBurn(ctx, rec.id); err != nil {
			t.Fatalf("admin burn read response: %v", err)
		}
		for _, g := range res.FileGrants {
			if err := s.RequestFileGrant(ctx, rec.id, g.FileID, g.Grant.Token); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("grant after admin burn = %v, want ErrNotFound", err)
			}
		}
		if ok, err := s.HasRequestTombstone(ctx, rec.id); err != nil || ok {
			t.Fatalf("tombstone after admin burn = %v, %v; want false, nil", ok, err)
		}
		if err := s.AdminBurn(ctx, rec.id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second admin burn = %v, want ErrNotFound", err)
		}
	})

	t.Run("responding request is burned with its files", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		rec := openRequest(t, s)
		files := requestFiles(1)
		upload := reserveResponse(t, s, rec, files)
		if err := s.AdminBurn(ctx, rec.id); err != nil {
			t.Fatalf("admin burn responding request: %v", err)
		}
		if _, err := s.DeclaredResponseFilePaddedSize(ctx, rec.id, upload, files[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("declared size after admin burn = %v, want ErrNotFound", err)
		}
	})
}

// runAdminBurnStoredBytes pins that the operator burn gives declared bytes
// back for both a secret and a request response reservation.
func runAdminBurnStoredBytes(t *testing.T, newStores NewStores) {
	t.Helper()
	ctx := t.Context()
	const unit uint64 = 4096
	setup := func(t *testing.T) (store.Store, store.RequestStore) {
		t.Helper()
		clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		st, reqs := newStores(t, clk, unit)
		return st, reqs
	}

	t.Run("admin burn gives secret bytes back", func(t *testing.T) {
		st, _ := setup(t)
		res, err := st.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: 24 * time.Hour,
			Files:  []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x5A}, store.IDSize), PaddedSize: unit}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if err := st.AdminBurn(ctx, res.ID); err != nil {
			t.Fatalf("admin burn: %v", err)
		}
		if _, err := st.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: 24 * time.Hour,
			Files:  []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x5B}, store.IDSize), PaddedSize: unit}},
		}); err != nil {
			t.Fatalf("reserve after admin burn: %v", err)
		}
	})

	t.Run("admin burn gives response bytes back", func(t *testing.T) {
		_, reqs := setup(t)
		rec := openRequest(t, reqs)
		files := []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x6B}, store.IDSize), PaddedSize: unit}}
		if _, err := reqs.ReserveResponse(ctx, rec.id, rec.respondToken, files, 0, store.PendingTTL); err != nil {
			t.Fatalf("reserve response: %v", err)
		}
		if err := reqs.AdminBurn(ctx, rec.id); err != nil {
			t.Fatalf("admin burn request: %v", err)
		}
		rec2 := openRequest(t, reqs)
		if _, err := reqs.ReserveResponse(ctx, rec2.id, rec2.respondToken, files, 0, store.PendingTTL); err != nil {
			t.Fatalf("reserve response after admin burn: %v", err)
		}
	})
}
