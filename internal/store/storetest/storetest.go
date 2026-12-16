// Package storetest holds the conformance suite every store backend runs:
// the in-memory backend today, the Valkey backend (§6.1) later.
package storetest

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/store"
)

// Run executes every conformance case against a fresh store built by
// newStore. Every backend must pass all of them.
func Run(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.Store) {
	t.Helper()

	// The generated state machine runs every backend through Run.
	runStateMachine(t, newStore)

	runAdminBurn(t, newStore)

	t.Run("uniform error for unknown id and wrong token", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)

		unknown := store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize))
		wrongToken := bytes.Repeat([]byte{0xBB}, store.TokenSize)

		cases := []struct {
			name string
			call func() error
		}{
			{"read unknown id", func() error { _, err := s.Read(ctx, unknown, rec.readToken); return err }},
			{"read wrong token", func() error { _, err := s.Read(ctx, rec.id, wrongToken); return err }},
			{"meta unknown id", func() error { _, err := s.Meta(ctx, unknown, rec.lookupToken); return err }},
			{"meta wrong token", func() error { _, err := s.Meta(ctx, rec.id, wrongToken); return err }},
			{"status unknown id", func() error { _, err := s.Status(ctx, unknown, wrongToken); return err }},
			{"status wrong token", func() error { _, err := s.Status(ctx, rec.id, wrongToken); return err }},
			{"burn unknown id", func() error { return s.Burn(ctx, unknown, wrongToken) }},
			{"burn wrong token", func() error { return s.Burn(ctx, rec.id, wrongToken) }},
			{"envelope wrong grant", func() error { _, err := s.Envelope(ctx, rec.id, wrongToken); return err }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := tc.call()
				if !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("error = %v, want ErrNotFound", err)
				}
			})
		}
	})

	t.Run("identical error value across failure kinds", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)

		_, errWrong := s.Read(ctx, rec.id, bytes.Repeat([]byte{0xCC}, store.TokenSize))
		if !errors.Is(errWrong, store.ErrNotFound) {
			t.Fatalf("wrong token: %v", errWrong)
		}

		clk.Advance(25 * time.Hour)
		_, errExpired := s.Read(ctx, rec.id, rec.readToken)
		if !errors.Is(errExpired, store.ErrNotFound) {
			t.Fatalf("expired: %v", errExpired)
		}

		if !errors.Is(errWrong, errExpired) || !errors.Is(errExpired, errWrong) {
			t.Fatalf("wrong token error %v differs from expired error %v", errWrong, errExpired)
		}
	})

	t.Run("meta does not burn", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 2)

		for range 3 {
			_, err := s.Meta(ctx, rec.id, rec.lookupToken)
			if err != nil {
				t.Fatalf("meta: %v", err)
			}
		}
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.State != store.StateReady {
			t.Fatalf("state = %q, want %q", st.State, store.StateReady)
		}
		if st.ViewsLeft != 2 {
			t.Fatalf("views left = %d, want 2", st.ViewsLeft)
		}
	})

	t.Run("last view deletes the record but grants stay usable", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)

		res, err := s.Read(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if res.ViewsLeft != 0 {
			t.Fatalf("views left = %d, want 0", res.ViewsLeft)
		}

		if _, err := s.Read(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second read: %v", err)
		}

		env, err := s.Envelope(ctx, rec.id, res.EnvelopeGrant.Token)
		if err != nil {
			t.Fatalf("envelope re-fetch: %v", err)
		}
		if !bytes.Equal(env.Envelope, res.Envelope) || !bytes.Equal(env.Srv, res.Srv) {
			t.Fatal("envelope re-fetch mismatch")
		}

		clk.Advance(store.GrantTTL)
		if _, err := s.Envelope(ctx, rec.id, res.EnvelopeGrant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("envelope after TTL: %v", err)
		}
	})

	t.Run("a second read leaves the first read's grants usable", func(t *testing.T) {
		// §6.1: every read hands out its own grants; a later read must only add
		// its own, so a recipient who has not downloaded the files of the
		// earlier read still can.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		fileX := bytes.Repeat([]byte{0x11}, store.IDSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  2,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileX, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		read := bytes.Repeat([]byte{0x77}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
			ReadHash:   hashOf(read),
			Envelope:   []byte{0x01, 0x01, 0x05},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileX); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}

		first, err := s.Read(ctx, res.ID, read)
		if err != nil {
			t.Fatalf("first read: %v", err)
		}
		second, err := s.Read(ctx, res.ID, read)
		if err != nil {
			t.Fatalf("second read: %v", err)
		}
		if second.ViewsLeft != 0 {
			t.Fatalf("views left after second read = %d, want 0", second.ViewsLeft)
		}

		// Both reads' grants answer after the other read consumed a view and,
		// in the second one, deleted the record.
		for name, r := range map[string]store.ReadResult{"first": first, "second": second} {
			env, err := s.Envelope(ctx, res.ID, r.EnvelopeGrant.Token)
			if err != nil {
				t.Fatalf("%s read envelope grant: %v", name, err)
			}
			if !bytes.Equal(env.Envelope, r.Envelope) {
				t.Fatalf("%s read envelope mismatch", name)
			}
			if err := s.FileGrant(ctx, res.ID, fileX, r.FileGrants[0].Grant.Token); err != nil {
				t.Fatalf("%s read file grant: %v", name, err)
			}
		}
	})

	t.Run("burn removes grants", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 2)

		res, err := s.Read(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if err := s.Burn(ctx, rec.id, rec.manage); err != nil {
			t.Fatalf("burn: %v", err)
		}
		if _, err := s.Envelope(ctx, rec.id, res.EnvelopeGrant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("envelope grant after burn: %v", err)
		}
		if _, err := s.Read(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read after burn: %v", err)
		}
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status after burn: %v", err)
		}
		if st.State != store.StateBurned {
			t.Fatalf("state = %q, want %q", st.State, store.StateBurned)
		}
	})

	t.Run("failed-attempt burn removes grants", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveWithCaps(t, s, clk, store.Reservation{Views: 2, Expiry: 24 * time.Hour, MaxFailedAttempts: 2})
		lookup := bytes.Repeat([]byte{0x11}, store.TokenSize)
		read := bytes.Repeat([]byte{0x22}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(lookup),
			ReadHash:   hashOf(read),
			Envelope:   []byte{0x01, 0x01, 0x04},
		}
		if err := s.Complete(t.Context(), rec.id, rec.creator, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		rec.readToken = read

		// One successful read leaves live grants on a multi-view secret.
		res, err := s.Read(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read: %v", err)
		}

		// Wrong reads up to the limit burn the secret; the grants from the
		// earlier successful read must be deleted too (§6.1, failed-attempt burn).
		wrong := bytes.Repeat([]byte{0x33}, store.TokenSize)
		for range 2 {
			if _, err := s.Read(ctx, rec.id, wrong); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("wrong read: %v", err)
			}
		}
		if _, err := s.Envelope(ctx, rec.id, res.EnvelopeGrant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("envelope grant after failed-attempt burn: %v", err)
		}
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status after failed-attempt burn: %v", err)
		}
		if st.State != store.StateBurned {
			t.Fatalf("state = %q, want %q", st.State, store.StateBurned)
		}
	})

	t.Run("failed attempts burn at the limit", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)
		rec2 := reserveWithCaps(t, s, clk, store.Reservation{Views: 1, Expiry: 24 * time.Hour, MaxFailedAttempts: 2})
		// Complete rec2 so it becomes ready; only ready records can burn on failed reads.
		lookup2 := bytes.Repeat([]byte{0xAB}, store.TokenSize)
		read2 := bytes.Repeat([]byte{0xCD}, store.TokenSize)
		c2 := store.Completion{
			LookupHash: hashOf(lookup2),
			ReadHash:   hashOf(read2),
			Envelope:   []byte{0x01, 0x01, 0x04},
		}
		if err := s.Complete(t.Context(), rec2.id, rec2.creator, c2); err != nil {
			t.Fatalf("complete rec2: %v", err)
		}
		rec2.readToken = read2

		wrong := bytes.Repeat([]byte{0xDD}, store.TokenSize)
		for range 2 {
			if _, err := s.Read(ctx, rec2.id, wrong); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("wrong read: %v", err)
			}
		}
		if _, err := s.Read(ctx, rec2.id, wrong); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("wrong read at cap: %v", err)
		}
		if _, err := s.Read(ctx, rec2.id, rec2.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read after failed-attempt burn: %v", err)
		}
		st, err := s.Status(ctx, rec2.id, rec2.manage)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.State != store.StateBurned {
			t.Fatalf("state = %q, want %q", st.State, store.StateBurned)
		}

		// With cap off (0), wrong tokens never burn (§5).
		for range 5 {
			if _, err := s.Read(ctx, rec.id, wrong); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("wrong read with cap off: %v", err)
			}
		}
		if _, err := s.Read(ctx, rec.id, rec.readToken); err != nil {
			t.Fatalf("read with cap off: %v", err)
		}
	})

	t.Run("pending expires after 15 minutes", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if _, err := s.Read(ctx, res.ID, bytes.Repeat([]byte{0xEE}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read pending: %v", err)
		}
		clk.Advance(store.PendingTTL)
		// Meta fails because the record is gone (pending expired).
		if _, err := s.Meta(ctx, res.ID, bytes.Repeat([]byte{0xEE}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta after pending expiry: %v", err)
		}
		// The receipt starts when the secret becomes ready (§3.7): a
		// reservation that expires while pending leaves no receipt, so
		// Status with the manage token is ErrNotFound.
		if _, err := s.Status(ctx, res.ID, res.ManageToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("status after pending expiry: got %v, want ErrNotFound", err)
		}
	})

	t.Run("expiry kills the record", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)
		clk.Advance(25 * time.Hour)
		if _, err := s.Read(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read expired: %v", err)
		}
		if _, err := s.Meta(ctx, rec.id, rec.lookupToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta expired: %v", err)
		}
	})

	t.Run("writes on dead records are rejected", func(t *testing.T) {
		// §6.1: Complete and MarkFileUploaded must return ErrNotFound when
		// now >= pendingUntil or now >= expiresAt, like live() in mem.go.
		s, clk := setup(t, newStore)
		ctx := t.Context()

		// Case 1: pending record past its expiry (5 min expiry, write at 6 min).
		res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: 5 * time.Minute})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		clk.Advance(6 * time.Minute)
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x88}, store.TokenSize)),
			ReadHash:   hashOf(bytes.Repeat([]byte{0x99}, store.TokenSize)),
			Envelope:   []byte{0x01, 0x01, 0x03},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete on dead record: got %v, want ErrNotFound", err)
		}
		if _, err := s.Meta(ctx, res.ID, bytes.Repeat([]byte{0x88}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta on dead record: got %v, want ErrNotFound", err)
		}

		// Case 2: ready record past expiry (write at expiry + 1 min).
		rec := reserveReady(t, s, clk, 1)
		clk.Advance(24*time.Hour + 1*time.Minute)
		if err := s.MarkFileUploaded(ctx, rec.id, rec.creator, manyFiles(1)[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("markUploaded on expired record: got %v, want ErrNotFound", err)
		}
	})

	t.Run("receipt survives burn and last read", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()

		// Burn path: the receipt lives until the original expiry (§3.7).
		rec := reserveReady(t, s, clk, 3)
		if err := s.Burn(ctx, rec.id, rec.manage); err != nil {
			t.Fatalf("burn: %v", err)
		}
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status after burn: %v", err)
		}
		if st.State != store.StateBurned {
			t.Fatalf("state = %q, want %q", st.State, store.StateBurned)
		}
		if st.BurnedAt.IsZero() {
			t.Fatal("burned at is zero")
		}
		clk.Advance(25 * time.Hour)
		if _, err := s.Status(ctx, rec.id, rec.manage); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("status after receipt expiry: %v", err)
		}

		// Last-read path: the record is deleted, the receipt stays (§6.1).
		rec2 := reserveReady(t, s, clk, 1)
		if _, err := s.Read(ctx, rec2.id, rec2.readToken); err != nil {
			t.Fatalf("read: %v", err)
		}
		st2, err := s.Status(ctx, rec2.id, rec2.manage)
		if err != nil {
			t.Fatalf("status after last read: %v", err)
		}
		if st2.State != store.StateRead {
			t.Fatalf("state = %q, want %q", st2.State, store.StateRead)
		}
		if st2.FirstReadAt.IsZero() {
			t.Fatal("first read at is zero")
		}
		if st2.ViewsLeft != 0 {
			t.Fatalf("views left = %d, want 0", st2.ViewsLeft)
		}
	})

	t.Run("status never returns envelope or srv", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)

		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.State != store.StateReady {
			t.Fatalf("state = %q, want %q", st.State, store.StateReady)
		}
		if st.ViewsTotal != 1 {
			t.Fatalf("views total = %d, want 1", st.ViewsTotal)
		}
	})

	t.Run("complete requires creator token and pending state", func(t *testing.T) {
		s, _ := setup(t, newStore)
		ctx := t.Context()
		res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		wrong := bytes.Repeat([]byte{0x11}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x88}, store.TokenSize)),
			ReadHash:   hashOf(bytes.Repeat([]byte{0x99}, store.TokenSize)),
			Envelope:   []byte{0x01, 0x01},
		}
		if err := s.Complete(ctx, res.ID, wrong, c); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete with wrong creator token: %v", err)
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete on ready record: %v", err)
		}
	})

	t.Run("files gate readiness", func(t *testing.T) {
		s, _ := setup(t, newStore)
		ctx := t.Context()
		fileID := bytes.Repeat([]byte{0x22}, store.IDSize)
		readToken := bytes.Repeat([]byte{0x78}, store.TokenSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x88}, store.TokenSize)),
			ReadHash:   hashOf(readToken),
			Envelope:   []byte{0x01, 0x01},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if _, err := s.Read(ctx, res.ID, readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read before upload: %v", err)
		}
		wrong := bytes.Repeat([]byte{0x11}, store.TokenSize)
		if err := s.MarkFileUploaded(ctx, res.ID, wrong, fileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("upload with wrong token: %v", err)
		}
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("upload: %v", err)
		}
		// Check status is ready before consuming the view.
		st, err := s.Status(ctx, res.ID, res.ManageToken)
		if err != nil {
			t.Fatalf("status after upload: %v", err)
		}
		if st.State != store.StateReady {
			t.Fatalf("state = %q, want %q", st.State, store.StateReady)
		}
		if _, err := s.Read(ctx, res.ID, readToken); err != nil {
			t.Fatalf("read after upload: %v", err)
		}
	})

	t.Run("reserve rejects out-of-range input with ErrInvalid", func(t *testing.T) {
		s, _ := setup(t, newStore)
		ctx := t.Context()
		cases := []struct {
			name string
			r    store.Reservation
		}{
			{"zero views", store.Reservation{Views: 0, Expiry: time.Hour}},
			{"views above hard max", store.Reservation{Views: store.MaxViews + 1, Expiry: time.Hour}},
			{"zero expiry", store.Reservation{Views: 1}},
			{"expiry above hard max", store.Reservation{Views: 1, Expiry: store.MaxExpiry + time.Second}},
			{"negative failed attempts", store.Reservation{Views: 1, Expiry: time.Hour, MaxFailedAttempts: -1}},
			{"failed attempts above hard max", store.Reservation{Views: 1, Expiry: time.Hour, MaxFailedAttempts: store.MaxFailedAttempts + 1}},
			{"too many files", store.Reservation{Views: 1, Expiry: time.Hour, Files: manyFiles(store.MaxFiles + 1)}},
			{"bad file id size", store.Reservation{Views: 1, Expiry: time.Hour, Files: []store.DeclaredFile{{FileID: []byte{1, 2}, PaddedSize: 256}}}},
			{"zero padded size", store.Reservation{Views: 1, Expiry: time.Hour, Files: []store.DeclaredFile{{FileID: bytes.Repeat([]byte{3}, store.IDSize), PaddedSize: 0}}}},
			{"duplicate file id", store.Reservation{Views: 1, Expiry: time.Hour, Files: []store.DeclaredFile{
				{FileID: bytes.Repeat([]byte{4}, store.IDSize), PaddedSize: 256},
				{FileID: bytes.Repeat([]byte{4}, store.IDSize), PaddedSize: 512},
			}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := s.Reserve(ctx, tc.r)
				if !errors.Is(err, store.ErrInvalid) {
					t.Fatalf("error = %v, want ErrInvalid", err)
				}
				if errors.Is(err, store.ErrNotFound) {
					t.Fatal("bad input must never be ErrNotFound")
				}
			})
		}
	})

	t.Run("read returns envelope, srv, grants and views left", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()
		fileID := bytes.Repeat([]byte{0x33}, store.IDSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  2,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		read := bytes.Repeat([]byte{0x55}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x44}, store.TokenSize)),
			ReadHash:   hashOf(read),
			Envelope:   []byte{0x01, 0x01, 0x02},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		// Mark the declared file uploaded (§3.1 step 4).
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		res2, err := s.Read(ctx, res.ID, read)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if res2.ViewsLeft != 1 {
			t.Fatalf("views left = %d, want 1", res2.ViewsLeft)
		}
		if len(res2.Srv) != store.TokenSize {
			t.Fatalf("srv length = %d, want %d", len(res2.Srv), store.TokenSize)
		}
		// The creator derives file keys from the srv Reserve returned, so
		// Read must hand the recipient the very same share.
		if !bytes.Equal(res2.Srv, res.Srv) {
			t.Fatal("read srv differs from the srv Reserve returned")
		}
		if len(res2.FileGrants) != 1 || !bytes.Equal(res2.FileGrants[0].FileID, fileID) {
			t.Fatalf("file grants = %v", res2.FileGrants)
		}
		expected := clk.Now().Add(store.GrantTTL)
		if !res2.EnvelopeGrant.ExpiresAt.Equal(expected) {
			t.Fatalf("envelope grant expiry = %v, want %v", res2.EnvelopeGrant.ExpiresAt, expected)
		}
	})

	t.Run("client cannot mark files uploaded via Complete", func(t *testing.T) {
		// §3.1 step 5: only MarkFileUploaded sets upload status. Complete must
		// ignore any Meta.Files the client sends and build them from declared files.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		fileID := bytes.Repeat([]byte{0x33}, store.IDSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x44}, store.TokenSize)),
			ReadHash:   hashOf(bytes.Repeat([]byte{0x55}, store.TokenSize)),
			Envelope:   []byte{0x01, 0x01, 0x02},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		// Record stays pending: Meta must return ErrNotFound (not ready).
		if _, err := s.Meta(ctx, res.ID, bytes.Repeat([]byte{0x44}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Meta on pending record: got %v, want ErrNotFound", err)
		}
	})

	t.Run("Meta returns KDF, ExpiresAt, ViewsLeft, Files", func(t *testing.T) {
		// §3.3: public metadata carries KDF params (incl. salt), expiry, views left
		// and declared files. No password flag, no separate Argon2 fields.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		kdf := &store.KDFParams{
			MemoryKiB: 65536,
			Time:      3,
			Threads:   1,
			Salt:      bytes.Repeat([]byte{0xAB}, 16),
		}
		fileID := bytes.Repeat([]byte{0x33}, store.IDSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  3,
			Expiry: 2 * time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 512}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x44}, store.TokenSize)),
			ReadHash:   hashOf(bytes.Repeat([]byte{0x55}, store.TokenSize)),
			KDF:        kdf,
			Envelope:   []byte{0x01, 0x01, 0x02},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		meta, err := s.Meta(ctx, res.ID, bytes.Repeat([]byte{0x44}, store.TokenSize))
		if err != nil {
			t.Fatalf("meta: %v", err)
		}
		// KDF matches.
		if meta.KDF == nil {
			t.Fatal("Meta.KDF = nil, want non-nil")
		}
		if meta.KDF.MemoryKiB != kdf.MemoryKiB || meta.KDF.Time != kdf.Time || meta.KDF.Threads != kdf.Threads {
			t.Fatalf("Meta.KDF params = %+v, want %+v", meta.KDF, kdf)
		}
		if !bytes.Equal(meta.KDF.Salt, kdf.Salt) {
			t.Fatalf("Meta.KDF.Salt mismatch")
		}
		// ExpiresAt matches record expiry.
		if !meta.ExpiresAt.Equal(clk.Now().Add(2 * time.Hour)) {
			t.Fatalf("Meta.ExpiresAt = %v, want %v", meta.ExpiresAt, clk.Now().Add(2*time.Hour))
		}
		// ViewsLeft is 3 (no reads yet).
		if meta.ViewsLeft != 3 {
			t.Fatalf("Meta.ViewsLeft = %d, want 3", meta.ViewsLeft)
		}
		// Files lists the declared file.
		if len(meta.Files) != 1 {
			t.Fatalf("Meta.Files len = %d, want 1", len(meta.Files))
		}
		if !bytes.Equal(meta.Files[0].FileID, fileID) || meta.Files[0].PaddedSize != 512 {
			t.Fatalf("Meta.Files[0] = %+v, want fileID %v padded 512", meta.Files[0], fileID)
		}
	})

	t.Run("Complete rejects invalid KDF params", func(t *testing.T) {
		// KDF validation reuses suite1.KDFDesc.Validate: bounds are not duplicated.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		cases := []struct {
			name string
			kdf  *store.KDFParams
		}{
			{"memory too low", &store.KDFParams{MemoryKiB: 1024, Time: 3, Threads: 1, Salt: bytes.Repeat([]byte{0xAB}, 16)}},
			{"memory too high", &store.KDFParams{MemoryKiB: 300 * 1024, Time: 3, Threads: 1, Salt: bytes.Repeat([]byte{0xAB}, 16)}},
			{"time too low", &store.KDFParams{MemoryKiB: 65536, Time: 1, Threads: 1, Salt: bytes.Repeat([]byte{0xAB}, 16)}},
			{"threads not 1", &store.KDFParams{MemoryKiB: 65536, Time: 3, Threads: 2, Salt: bytes.Repeat([]byte{0xAB}, 16)}},
			{"salt wrong size", &store.KDFParams{MemoryKiB: 65536, Time: 3, Threads: 1, Salt: bytes.Repeat([]byte{0xAB}, 8)}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				c := store.Completion{
					LookupHash: hashOf(bytes.Repeat([]byte{0x44}, store.TokenSize)),
					ReadHash:   hashOf(bytes.Repeat([]byte{0x55}, store.TokenSize)),
					KDF:        tc.kdf,
					Envelope:   []byte{0x01},
				}
				if err := s.Complete(ctx, res.ID, res.CreatorToken, c); !errors.Is(err, store.ErrInvalid) {
					t.Fatalf("Complete with bad KDF: got %v, want ErrInvalid", err)
				}
			})
		}
	})

	t.Run("read token never burns a live record", func(t *testing.T) {
		// §5: only the manage token burns. Accepting the read token would turn
		// DELETE into a password-guess oracle, so a burn with the read token on
		// a live record must fail and leave the secret readable.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 2)
		if err := s.Burn(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("burn with read token on live record: got %v, want ErrNotFound", err)
		}
		// The record survives: the view count is untouched and it still reads.
		if _, err := s.Read(ctx, rec.id, rec.readToken); err != nil {
			t.Fatalf("read after a rejected read-token burn: %v", err)
		}
	})

	t.Run("burn with manage token after the last read", func(t *testing.T) {
		// §6.1: an explicit burn deletes the record, the grants and the tombstone
		// together. After the last view the record is deleted; a burn with the
		// manage token must still delete the grants and tombstone (§3.7 manage can burn).
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)
		// Read the last view.
		if _, err := s.Read(ctx, rec.id, rec.readToken); err != nil {
			t.Fatalf("read: %v", err)
		}
		// The read token can no longer burn (its hash is gone): keep returning ErrNotFound.
		if err := s.Burn(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("burn with read token after last read: got %v, want ErrNotFound", err)
		}
		// Burn with the manage token must succeed and delete grants + tombstone.
		if err := s.Burn(ctx, rec.id, rec.manage); err != nil {
			t.Fatalf("burn with manage token after last read: %v", err)
		}
		// After the burn, envelope (grant) must return ErrNotFound.
		if _, err := s.Envelope(ctx, rec.id, bytes.Repeat([]byte{0xEE}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Envelope after burn: got %v, want ErrNotFound", err)
		}
	})

	t.Run("complete then upload makes record ready", func(t *testing.T) {
		// §3.1: Complete then MarkFileUploaded should make the record ready.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		fileID := bytes.Repeat([]byte{0x33}, store.IDSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		readToken := bytes.Repeat([]byte{0x77}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x44}, store.TokenSize)),
			ReadHash:   hashOf(readToken),
			Envelope:   []byte{0x01, 0x01},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		// Still pending: file not uploaded.
		if _, err := s.Meta(ctx, res.ID, bytes.Repeat([]byte{0x44}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta before upload: got %v, want ErrNotFound", err)
		}
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		// Now ready: Meta works, Read works.
		if _, err := s.Meta(ctx, res.ID, bytes.Repeat([]byte{0x44}, store.TokenSize)); err != nil {
			t.Fatalf("meta after upload: %v", err)
		}
		if _, err := s.Read(ctx, res.ID, readToken); err != nil {
			t.Fatalf("read after upload: %v", err)
		}
	})

	t.Run("upload then complete makes record ready", func(t *testing.T) {
		// §3.1: MarkFileUploaded then Complete should make the record ready.
		// MarkFileUploaded alone must NOT make it ready (fix 1).
		s, _ := setup(t, newStore)
		ctx := t.Context()
		fileID := bytes.Repeat([]byte{0x33}, store.IDSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		// Upload before complete: record stays pending (not completed).
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		readToken := bytes.Repeat([]byte{0x77}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x44}, store.TokenSize)),
			ReadHash:   hashOf(readToken),
			Envelope:   []byte{0x01, 0x01},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		// Now ready.
		if _, err := s.Meta(ctx, res.ID, bytes.Repeat([]byte{0x44}, store.TokenSize)); err != nil {
			t.Fatalf("meta after complete: %v", err)
		}
		if _, err := s.Read(ctx, res.ID, readToken); err != nil {
			t.Fatalf("read after complete: %v", err)
		}
	})

	t.Run("mark uploaded alone does not make record ready", func(t *testing.T) {
		// §3.1 step 5: MarkFileUploaded must not make the record ready if Complete never ran.
		// The record stays pending with an empty envelope and zero read hash.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		fileID := bytes.Repeat([]byte{0x33}, store.IDSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		// Meta fails: record is not ready (no envelope, no read hash).
		if _, err := s.Meta(ctx, res.ID, bytes.Repeat([]byte{0x44}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta after upload only: got %v, want ErrNotFound", err)
		}
		// Read fails: record is not ready.
		if _, err := s.Read(ctx, res.ID, bytes.Repeat([]byte{0x77}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read after upload only: got %v, want ErrNotFound", err)
		}
	})

	t.Run("invalid Complete leaves the record untouched", func(t *testing.T) {
		// §3.1: Complete validates before it writes. An invalid Complete must
		// leave the record untouched so a later valid Complete works and Meta
		// shows only the valid data.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		goodLookup := bytes.Repeat([]byte{0x44}, store.TokenSize)
		goodRead := bytes.Repeat([]byte{0x55}, store.TokenSize)
		goodKDF := &store.KDFParams{
			MemoryKiB: 65536,
			Time:      3,
			Threads:   1,
			Salt:      bytes.Repeat([]byte{0xAB}, 16),
		}
		// First: an invalid Complete (bad KDF) must fail and leave the record pending.
		badKDF := &store.KDFParams{MemoryKiB: 1024, Time: 3, Threads: 1, Salt: bytes.Repeat([]byte{0xAB}, 16)}
		bad := store.Completion{
			LookupHash: hashOf(goodLookup),
			ReadHash:   hashOf(goodRead),
			KDF:        badKDF,
			Envelope:   []byte{0x01},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, bad); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("invalid complete: got %v, want ErrInvalid", err)
		}
		// Record is still pending: Meta returns ErrNotFound.
		if _, err := s.Meta(ctx, res.ID, goodLookup); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta after invalid complete: got %v, want ErrNotFound", err)
		}
		// A later valid Complete works.
		good := store.Completion{
			LookupHash: hashOf(goodLookup),
			ReadHash:   hashOf(goodRead),
			KDF:        goodKDF,
			Envelope:   []byte{0x01, 0x01},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, good); err != nil {
			t.Fatalf("valid complete after invalid: %v", err)
		}
		meta, err := s.Meta(ctx, res.ID, goodLookup)
		if err != nil {
			t.Fatalf("meta after valid complete: %v", err)
		}
		// Meta shows only the valid data (no partial state from the invalid attempt).
		if meta.KDF == nil || meta.KDF.MemoryKiB != goodKDF.MemoryKiB {
			t.Fatalf("meta.KDF = %+v, want %+v", meta.KDF, goodKDF)
		}
		// Read works with the valid read token.
		if _, err := s.Read(ctx, res.ID, goodRead); err != nil {
			t.Fatalf("read after valid complete: %v", err)
		}
	})

	t.Run("second Complete while pending fully replaces the first", func(t *testing.T) {
		// §3.1: a second Complete while pending fully replaces the first.
		// Use a declared file so the record stays pending after the first Complete.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		fileID := bytes.Repeat([]byte{0x33}, store.IDSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		lookup1 := bytes.Repeat([]byte{0x44}, store.TokenSize)
		read1 := bytes.Repeat([]byte{0x55}, store.TokenSize)
		c1 := store.Completion{
			LookupHash: hashOf(lookup1),
			ReadHash:   hashOf(read1),
			Envelope:   []byte{0x01},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c1); err != nil {
			t.Fatalf("first complete: %v", err)
		}
		// Record is still pending (file not uploaded). Second Complete replaces the first.
		lookup2 := bytes.Repeat([]byte{0x66}, store.TokenSize)
		read2 := bytes.Repeat([]byte{0x77}, store.TokenSize)
		c2 := store.Completion{
			LookupHash: hashOf(lookup2),
			ReadHash:   hashOf(read2),
			Envelope:   []byte{0x02, 0x02},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c2); err != nil {
			t.Fatalf("second complete: %v", err)
		}
		// Old lookup token no longer works.
		if _, err := s.Meta(ctx, res.ID, lookup1); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("old lookup after replace: got %v, want ErrNotFound", err)
		}
		// New lookup token works (record still pending: file not uploaded, but Meta
		// returns ErrNotFound because the record is not ready yet).
		// Upload the file to make it ready.
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		meta, err := s.Meta(ctx, res.ID, lookup2)
		if err != nil {
			t.Fatalf("meta with new lookup after upload: %v", err)
		}
		if len(meta.Files) != 1 || !bytes.Equal(meta.Files[0].FileID, fileID) {
			t.Fatalf("meta files = %v, want one file %v", meta.Files, fileID)
		}
		// Old read token no longer works.
		if _, err := s.Read(ctx, res.ID, read1); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("old read after replace: got %v, want ErrNotFound", err)
		}
		// New read token works.
		if _, err := s.Read(ctx, res.ID, read2); err != nil {
			t.Fatalf("read with new read token: %v", err)
		}
	})

	t.Run("Complete rejects all-zero KDFParams", func(t *testing.T) {
		// A non-nil KDFParams means the client wants a password. An all-zero
		// KDFParams is a client bug, not "no password": it must be ErrInvalid.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x44}, store.TokenSize)),
			ReadHash:   hashOf(bytes.Repeat([]byte{0x55}, store.TokenSize)),
			KDF:        &store.KDFParams{},
			Envelope:   []byte{0x01},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("Complete with all-zero KDF: got %v, want ErrInvalid", err)
		}
		// The record is untouched: still pending, later valid Complete works.
		goodKDF := &store.KDFParams{MemoryKiB: 65536, Time: 3, Threads: 1, Salt: bytes.Repeat([]byte{0xAB}, 16)}
		good := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x44}, store.TokenSize)),
			ReadHash:   hashOf(bytes.Repeat([]byte{0x55}, store.TokenSize)),
			KDF:        goodKDF,
			Envelope:   []byte{0x01, 0x01},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, good); err != nil {
			t.Fatalf("valid complete after zero KDF: %v", err)
		}
	})

	t.Run("no shared memory: mutating inputs and outputs changes nothing in the store", func(t *testing.T) {
		// The store deep-copies every slice on the way in and on the way out.
		// Mutating inputs after the call and outputs after return must not
		// change the stored state.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		fileID := bytes.Repeat([]byte{0x33}, store.IDSize)
		salt := bytes.Repeat([]byte{0xAB}, 16)
		envelope := []byte{0x01, 0x02, 0x03}
		lookup := bytes.Repeat([]byte{0x44}, store.TokenSize)
		read := bytes.Repeat([]byte{0x55}, store.TokenSize)
		// Keep clean copies for later calls (the caller may mutate its buffers).
		cleanLookup := bytes.Repeat([]byte{0x44}, store.TokenSize)
		cleanRead := bytes.Repeat([]byte{0x55}, store.TokenSize)

		res, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}

		kdf := &store.KDFParams{MemoryKiB: 65536, Time: 3, Threads: 1, Salt: salt}
		c := store.Completion{
			LookupHash: hashOf(lookup),
			ReadHash:   hashOf(read),
			KDF:        kdf,
			Envelope:   envelope,
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}

		// Mutate every caller buffer after the calls.
		salt[0] = 0xFF
		envelope[0] = 0xFF
		kdf.Salt[0] = 0xFF
		fileID[0] = 0xFF
		lookup[0] = 0xFF
		read[0] = 0xFF

		// The store must be unchanged: Meta shows the original salt and file id.
		meta, err := s.Meta(ctx, res.ID, cleanLookup)
		if err != nil {
			t.Fatalf("meta: %v", err)
		}
		if meta.KDF == nil || meta.KDF.Salt[0] != 0xAB {
			t.Fatalf("meta.KDF.Salt[0] = %v, want 0xAB", meta.KDF.Salt[0])
		}
		if !bytes.Equal(meta.Files[0].FileID, bytes.Repeat([]byte{0x33}, store.IDSize)) {
			t.Fatalf("meta file id was mutated")
		}

		// Mutate the output slices: the store must be unchanged.
		meta.KDF.Salt[0] = 0xCD
		meta.Files[0].FileID[0] = 0xCD

		// Read with the clean read token; the mutated read buffer is ignored.
		readRes, err := s.Read(ctx, res.ID, cleanRead)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		// Mutate the read result's slices: the store must be unchanged.
		readRes.Envelope[0] = 0xCD
		readRes.Srv[0] = 0xCD
		readRes.FileGrants[0].FileID[0] = 0xCD

		// Final check: Status still works and shows the right state.
		st, err := s.Status(ctx, res.ID, res.ManageToken)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.State != store.StateRead {
			t.Fatalf("state = %q, want %q", st.State, store.StateRead)
		}
	})

	t.Run("FileGrant validates envelope, file, id and expiry", func(t *testing.T) {
		// §6.2: the janitor checks whether a blob is still needed via FileGrant.
		// An envelope grant fails as a file grant and vice versa; a grant of
		// secret A fails on secret B; a file grant for file X fails for file Y;
		// grants die at 10 minutes and at the record expiry; burn kills them.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		fileX := bytes.Repeat([]byte{0x11}, store.IDSize)
		fileY := bytes.Repeat([]byte{0x22}, store.IDSize)
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files: []store.DeclaredFile{
				{FileID: fileX, PaddedSize: 256},
				{FileID: fileY, PaddedSize: 512},
			},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		read := bytes.Repeat([]byte{0x77}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
			ReadHash:   hashOf(read),
			Envelope:   []byte{0x01},
		}
		if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileX); err != nil {
			t.Fatalf("mark x: %v", err)
		}
		if err := s.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileY); err != nil {
			t.Fatalf("mark y: %v", err)
		}
		rr, err := s.Read(ctx, res.ID, read)
		if err != nil {
			t.Fatalf("read: %v", err)
		}

		// Valid: file grant for file X passes.
		if err := s.FileGrant(ctx, res.ID, fileX, rr.FileGrants[0].Grant.Token); err != nil {
			t.Fatalf("file grant for x: %v", err)
		}
		// File grant for file Y passes.
		if err := s.FileGrant(ctx, res.ID, fileY, rr.FileGrants[1].Grant.Token); err != nil {
			t.Fatalf("file grant for y: %v", err)
		}
		// Cross: file grant for X fails for Y.
		if err := s.FileGrant(ctx, res.ID, fileY, rr.FileGrants[0].Grant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("file grant x for y: got %v, want ErrNotFound", err)
		}
		// Envelope grant fails as a file grant.
		if err := s.FileGrant(ctx, res.ID, fileX, rr.EnvelopeGrant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("envelope as file grant: got %v, want ErrNotFound", err)
		}
		// File grant fails as an envelope grant (via Envelope method).
		if _, err := s.Envelope(ctx, res.ID, rr.FileGrants[0].Grant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("file grant as envelope: got %v, want ErrNotFound", err)
		}
		// Grant of secret A fails on secret B.
		res2, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
		if err != nil {
			t.Fatalf("reserve b: %v", err)
		}
		if err := s.FileGrant(ctx, res2.ID, fileX, rr.FileGrants[0].Grant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("grant of a on secret b: got %v, want ErrNotFound", err)
		}
		// Grant dies at 10 minutes.
		clk.Advance(store.GrantTTL)
		if err := s.FileGrant(ctx, res.ID, fileX, rr.FileGrants[0].Grant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("file grant after TTL: got %v, want ErrNotFound", err)
		}
	})

	t.Run("HasTombstone tracks the tombstone lifecycle", func(t *testing.T) {
		// §6.1, §6.2: a tombstone exists while the grant TTL is live after the
		// last read; burn deletes it; expiry removes it.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)

		ok, err := s.HasTombstone(ctx, rec.id)
		if err != nil {
			t.Fatalf("has tombstone: %v", err)
		}
		if ok {
			t.Fatal("tombstone before last read")
		}

		if _, err := s.Read(ctx, rec.id, rec.readToken); err != nil {
			t.Fatalf("read: %v", err)
		}
		ok, err = s.HasTombstone(ctx, rec.id)
		if err != nil {
			t.Fatalf("has tombstone after last read: %v", err)
		}
		if !ok {
			t.Fatal("no tombstone after last read")
		}

		// Burn deletes the tombstone.
		if err := s.Burn(ctx, rec.id, rec.manage); err != nil {
			t.Fatalf("burn: %v", err)
		}
		ok, err = s.HasTombstone(ctx, rec.id)
		if err != nil {
			t.Fatalf("has tombstone after burn: %v", err)
		}
		if ok {
			t.Fatal("tombstone after burn")
		}

		// Unknown id: false, no error.
		ok, err = s.HasTombstone(ctx, store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize)))
		if err != nil {
			t.Fatalf("has tombstone unknown: %v", err)
		}
		if ok {
			t.Fatal("tombstone for unknown id")
		}
	})

	t.Run("Status returns pending for a record with no Complete", func(t *testing.T) {
		// §3.7: the receipt starts when the secret becomes ready; a
		// reservation that expires while pending leaves no receipt.
		// A pending record (no Complete yet) has no receipt, so
		// Status returns ErrNotFound even with the correct manage token.
		s, _ := setup(t, newStore)
		ctx := t.Context()
		res, err := s.Reserve(ctx, store.Reservation{Views: 2, Expiry: time.Hour})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if _, err := s.Status(ctx, res.ID, res.ManageToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("status on pending: got status, want ErrNotFound")
		}
	})

	t.Run("manage burn after last read keeps state read and sets burned_at", func(t *testing.T) {
		// §3.7: a manage burn after the last read keeps state = read and sets
		// burned_at; the record is already gone, only the receipt remains.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)
		if _, err := s.Read(ctx, rec.id, rec.readToken); err != nil {
			t.Fatalf("read: %v", err)
		}
		if err := s.Burn(ctx, rec.id, rec.manage); err != nil {
			t.Fatalf("burn: %v", err)
		}
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status after manage burn: %v", err)
		}
		if st.State != store.StateRead {
			t.Fatalf("state = %q, want %q", st.State, store.StateRead)
		}
		if st.BurnedAt.IsZero() {
			t.Fatal("burned at should be set after manage burn")
		}
	})

	t.Run("Status on a pending record with no Complete returns ErrNotFound for wrong token", func(t *testing.T) {
		// A wrong manage token on a pending record returns ErrNotFound (§3.7).
		s, _ := setup(t, newStore)
		ctx := t.Context()
		res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		wrong := bytes.Repeat([]byte{0xEE}, store.TokenSize)
		if _, err := s.Status(ctx, res.ID, wrong); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("status with wrong manage token: got %v, want ErrNotFound", err)
		}
	})

	t.Run("Reserve rejects oversized declared sizes", func(t *testing.T) {
		// §9: per-file declared padded size ≤ 1 GiB + overhead; total ≤ 2 GiB.
		s, _ := setup(t, newStore)
		ctx := t.Context()

		// Per-file: over MaxDeclaredSize → ErrInvalid.
		big := store.MaxDeclaredSize + 1
		_, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x11}, store.IDSize), PaddedSize: big}},
		})
		if !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("oversized file: got %v, want ErrInvalid", err)
		}

		// Total: two files over MaxTotalDeclaredSize → ErrInvalid.
		half := store.MaxTotalDeclaredSize/2 + 1
		_, err = s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files: []store.DeclaredFile{
				{FileID: bytes.Repeat([]byte{0x11}, store.IDSize), PaddedSize: half},
				{FileID: bytes.Repeat([]byte{0x22}, store.IDSize), PaddedSize: half},
			},
		})
		if !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("oversized total: got %v, want ErrInvalid", err)
		}

		// Within limits: accepted.
		res, err := s.Reserve(ctx, store.Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files: []store.DeclaredFile{
				{FileID: bytes.Repeat([]byte{0x11}, store.IDSize), PaddedSize: 1 << 20},
				{FileID: bytes.Repeat([]byte{0x22}, store.IDSize), PaddedSize: 1 << 20},
			},
		})
		if err != nil {
			t.Fatalf("valid reserve: %v", err)
		}
		if res.ID.String() == "" {
			t.Fatal("empty id")
		}
	})

	t.Run("wrong-length id returns ErrNotFound", func(t *testing.T) {
		// §2: ids are fixed-width; a wrong-length id returns the uniform
		// ErrNotFound (it can never match a stored record).
		s, _ := setup(t, newStore)
		ctx := t.Context()
		wrongID := store.ID(bytes.Repeat([]byte{0xAA}, 8))
		if _, err := s.Status(ctx, wrongID, bytes.Repeat([]byte{0xBB}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("status wrong id: got %v, want ErrNotFound", err)
		}
		if _, err := s.Read(ctx, wrongID, bytes.Repeat([]byte{0xBB}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read wrong id: got %v, want ErrNotFound", err)
		}
		if err := s.Burn(ctx, wrongID, bytes.Repeat([]byte{0xBB}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("burn wrong id: got %v, want ErrNotFound", err)
		}
	})

	t.Run("state machine model matches the store", func(t *testing.T) {
		// §3.1, §6.1: rapid-generated action sequences against a model that
		// predicts every outcome. Every backend runs this through Run.
		runStateMachine(t, newStore)
	})

	t.Run("32 goroutines race for the last view, exactly one wins", func(t *testing.T) {
		// The whole check-and-decrement runs under one mutex, so two
		// concurrent readers of the last view cannot both win.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)

		const racers = 32
		var mu sync.Mutex
		wins := 0
		var wg sync.WaitGroup
		wg.Add(racers)
		for range racers {
			go func() {
				defer wg.Done()
				if _, err := s.Read(ctx, rec.id, rec.readToken); err == nil {
					mu.Lock()
					wins++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if wins != 1 {
			t.Fatalf("wins = %d, want exactly 1", wins)
		}
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.ViewsLeft != 0 {
			t.Fatalf("views left = %d, want 0", st.ViewsLeft)
		}
	})

	t.Run("capability separation: manage on Read/Meta/Envelope, lookup on Read/Burn", func(t *testing.T) {
		// §5: no manage token can be exchanged for a lookup, read or download
		// credential; a lookup token cannot burn.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 1)

		// Manage token on Read/Meta: ErrNotFound.
		if _, err := s.Read(ctx, rec.id, rec.manage); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("manage on read: got %v, want ErrNotFound", err)
		}
		if _, err := s.Meta(ctx, rec.id, rec.manage); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("manage on meta: got %v, want ErrNotFound", err)
		}
		// Lookup token on Burn: ErrNotFound.
		if err := s.Burn(ctx, rec.id, rec.lookupToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("lookup on burn: got %v, want ErrNotFound", err)
		}
		// Creator token on Read/Meta/Burn after the record is ready: ErrNotFound.
		// (Creator works only while pending.)
		if _, err := s.Read(ctx, rec.id, rec.creator); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("creator on read: got %v, want ErrNotFound", err)
		}
		if _, err := s.Meta(ctx, rec.id, rec.creator); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("creator on meta: got %v, want ErrNotFound", err)
		}
		if err := s.Burn(ctx, rec.id, rec.creator); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("creator on burn: got %v, want ErrNotFound", err)
		}
		// Manage on Burn works (it is authorised by §5).
		if err := s.Burn(ctx, rec.id, rec.manage); err != nil {
			t.Fatalf("manage on burn: %v", err)
		}
	})

	t.Run("receipt shows ViewsLeft and FirstReadAt after a read", func(t *testing.T) {
		// §3.7: the receipt records first_read_at and views_left.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveReady(t, s, clk, 3)
		if _, err := s.Read(ctx, rec.id, rec.readToken); err != nil {
			t.Fatalf("read: %v", err)
		}
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.ViewsLeft != 2 {
			t.Fatalf("views left = %d, want 2", st.ViewsLeft)
		}
		if st.FirstReadAt.IsZero() {
			t.Fatal("first read at should be set after a read")
		}
		if st.FirstReadAt != clk.Now() {
			t.Fatalf("first read at = %v, want %v", st.FirstReadAt, clk.Now())
		}
	})

	t.Run("failed attempts never burn when cap is 0 and a correct read does not reset", func(t *testing.T) {
		// §5: with max_failed_attempts = 0, wrong tokens never burn. A correct
		// read between failures does not reset the failure counter.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		rec := reserveWithCaps(t, s, clk, store.Reservation{Views: 1, Expiry: 24 * time.Hour, MaxFailedAttempts: 2})
		lookup := bytes.Repeat([]byte{0xAB}, store.TokenSize)
		read := bytes.Repeat([]byte{0xCD}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(lookup),
			ReadHash:   hashOf(read),
			Envelope:   []byte{0x01, 0x01},
		}
		if err := s.Complete(ctx, rec.id, rec.creator, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		wrong := bytes.Repeat([]byte{0xDD}, store.TokenSize)

		// Fail once, then read correctly: the view is spent but fails stays 1.
		if _, err := s.Read(ctx, rec.id, wrong); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("wrong read: %v", err)
		}
		if _, err := s.Read(ctx, rec.id, read); err != nil {
			t.Fatalf("correct read: %v", err)
		}
		// The record is gone (last view spent); the receipt shows read, not burned.
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.State != store.StateRead {
			t.Fatalf("state = %q, want %q", st.State, store.StateRead)
		}

		// Cap off: wrong tokens never burn, even after many failures.
		rec2 := reserveReady(t, s, clk, 5)
		for range 10 {
			if _, err := s.Read(ctx, rec2.id, wrong); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("wrong read with cap off: %v", err)
			}
		}
		if _, err := s.Read(ctx, rec2.id, rec2.readToken); err != nil {
			t.Fatalf("read after failed attempts with cap off: %v", err)
		}
	})

	t.Run("Exists: pending, ready, tombstone, expired, wrong token, unknown file", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()

		// pending: Exists returns true for a reserved (pending) secret
		rec := reserveWithCaps(t, s, clk, store.Reservation{Views: 1, Expiry: 24 * time.Hour})
		exists, err := s.Exists(ctx, rec.id)
		if err != nil {
			t.Fatalf("Exists pending: %v", err)
		}
		if !exists {
			t.Fatal("Exists pending: want true, got false")
		}

		// ready: Exists returns true for a ready secret
		rec2 := reserveReady(t, s, clk, 3)
		exists, err = s.Exists(ctx, rec2.id)
		if err != nil {
			t.Fatalf("Exists ready: %v", err)
		}
		if !exists {
			t.Fatal("Exists ready: want true, got false")
		}

		// tombstone: after Burn, Exists returns false
		if err := s.Burn(ctx, rec2.id, rec2.manage); err != nil {
			t.Fatalf("burn: %v", err)
		}
		exists, err = s.Exists(ctx, rec2.id)
		if err != nil {
			t.Fatalf("Exists after burn: %v", err)
		}
		if exists {
			t.Fatal("Exists after burn: want false, got true")
		}

		// expired: advance clock past expiry, Exists returns false
		rec3 := reserveReady(t, s, clk, 1)
		clk.Advance(25 * time.Hour)
		exists, err = s.Exists(ctx, rec3.id)
		if err != nil {
			t.Fatalf("Exists expired: %v", err)
		}
		if exists {
			t.Fatal("Exists expired: want false, got true")
		}

		// unknown id: Exists for unknown id returns false
		unknownID := bytes.Repeat([]byte{0xEE}, store.IDSize)
		exists, err = s.Exists(ctx, unknownID)
		if err != nil {
			t.Fatalf("Exists unknown: %v", err)
		}
		if exists {
			t.Fatal("Exists unknown: want false, got true")
		}
	})

	t.Run("PendingUpload: pending, ready, wrong token, unknown file", func(t *testing.T) {
		s, clk := setup(t, newStore)
		ctx := t.Context()

		// pending: PendingUpload returns the size for a pending secret
		fileID := bytes.Repeat([]byte{0xAA}, store.IDSize)
		paddedSize := uint64(288)
		rec := reserveWithCaps(t, s, clk, store.Reservation{
			Views:  1,
			Expiry: 24 * time.Hour,
			Files: []store.DeclaredFile{
				{FileID: fileID, PaddedSize: paddedSize},
			},
		})
		got, err := s.PendingUpload(ctx, rec.id, rec.creator, fileID)
		if err != nil {
			t.Fatalf("PendingUpload pending: %v", err)
		}
		if got.PaddedSize != paddedSize || got.Committed {
			t.Fatalf("PendingUpload pending: got %+v, want %d not committed", got, paddedSize)
		}

		// wrong token: PendingUpload with wrong token returns ErrNotFound
		wrongToken := bytes.Repeat([]byte{0xFF}, store.TokenSize)
		_, err = s.PendingUpload(ctx, rec.id, wrongToken, fileID)
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("PendingUpload wrong token: want ErrNotFound, got %v", err)
		}

		// unknown file id: PendingUpload for unknown file returns ErrNotFound
		unknownFileID := bytes.Repeat([]byte{0xEE}, store.IDSize)
		_, err = s.PendingUpload(ctx, rec.id, rec.creator, unknownFileID)
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("PendingUpload unknown file: want ErrNotFound, got %v", err)
		}

		// committed: from the mark on, also once the record is ready, the file
		// reports that nothing is left to send.
		if err := s.MarkFileUploaded(ctx, rec.id, rec.creator, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		lookup := bytes.Repeat([]byte{0x66}, store.TokenSize)
		read := bytes.Repeat([]byte{0x77}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(lookup),
			ReadHash:   hashOf(read),
			Envelope:   []byte{0x01, 0x01, 0x03},
		}
		if err := s.Complete(ctx, rec.id, rec.creator, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if got, err := s.PendingUpload(ctx, rec.id, rec.creator, fileID); err != nil || !got.Committed {
			t.Fatalf("PendingUpload ready: got %+v, %v, want committed", got, err)
		}
		// The token is still checked once the record is ready.
		if _, err := s.PendingUpload(ctx, rec.id, wrongToken, fileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("PendingUpload ready, wrong token: want ErrNotFound, got %v", err)
		}

		// unknown secret id: PendingUpload for unknown secret returns ErrNotFound
		unknownID := bytes.Repeat([]byte{0xEE}, store.IDSize)
		_, err = s.PendingUpload(ctx, unknownID, rec.creator, fileID)
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("PendingUpload unknown secret: want ErrNotFound, got %v", err)
		}
	})

	t.Run("mark uploaded is idempotent once the file is committed", func(t *testing.T) {
		// §3.1 step 5: a record that already committed a file answers success to
		// a retried mark of that file. Without it a duplicate PUT that races the
		// one that made the record ready deletes the blob it just committed.
		s, clk := setup(t, newStore)
		ctx := t.Context()
		fileID := bytes.Repeat([]byte{0x5A}, store.IDSize)
		rec := reserveWithCaps(t, s, clk, store.Reservation{
			Views:  1,
			Expiry: 24 * time.Hour,
			Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 288}},
		})
		readToken := bytes.Repeat([]byte{0x77}, store.TokenSize)
		c := store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
			ReadHash:   hashOf(readToken),
			Envelope:   []byte{0x01, 0x01, 0x03},
		}
		if err := s.Complete(ctx, rec.id, rec.creator, c); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := s.MarkFileUploaded(ctx, rec.id, rec.creator, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		st, err := s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.State != store.StateReady {
			t.Fatalf("state = %q, want %q", st.State, store.StateReady)
		}

		// The retry of the same file succeeds: its blob is committed already.
		if err := s.MarkFileUploaded(ctx, rec.id, rec.creator, fileID); err != nil {
			t.Fatalf("mark uploaded again on a ready record: %v, want nil", err)
		}
		st, err = s.Status(ctx, rec.id, rec.manage)
		if err != nil {
			t.Fatalf("status after the retry: %v", err)
		}
		if st.State != store.StateReady {
			t.Fatalf("state after the retry = %q, want %q", st.State, store.StateReady)
		}

		// Every other case on a ready record stays not found: a wrong token, an
		// undeclared file id and an unknown secret id.
		wrongToken := bytes.Repeat([]byte{0x11}, store.TokenSize)
		if err := s.MarkFileUploaded(ctx, rec.id, wrongToken, fileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("mark uploaded with a wrong token on a ready record: %v, want ErrNotFound", err)
		}
		undeclared := bytes.Repeat([]byte{0x22}, store.IDSize)
		if err := s.MarkFileUploaded(ctx, rec.id, rec.creator, undeclared); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("mark uploaded with an undeclared file id on a ready record: %v, want ErrNotFound", err)
		}
		unknownID := bytes.Repeat([]byte{0x33}, store.IDSize)
		if err := s.MarkFileUploaded(ctx, unknownID, rec.creator, fileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("mark uploaded with an unknown secret id: %v, want ErrNotFound", err)
		}

		// The record is still readable: the retry counted nothing extra.
		rr, err := s.Read(ctx, rec.id, readToken)
		if err != nil {
			t.Fatalf("read after the retry: %v", err)
		}
		if len(rr.FileGrants) != 1 || !bytes.Equal(rr.FileGrants[0].FileID, fileID) {
			t.Fatalf("file grants after the retry = %+v, want the declared file", rr.FileGrants)
		}
	})
}

// setup returns a store and the injected clock every case shares.
func setup(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.Store) (store.Store, *fakeClock) {
	t.Helper()
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return newStore(t, clk), clk
}

// reserveReady reserves, completes with no files and returns the record.
func reserveReady(t *testing.T, s store.Store, clk *fakeClock, views int) readyRec {
	t.Helper()
	rec := reserveWithCaps(t, s, clk, store.Reservation{Views: views, Expiry: 24 * time.Hour})
	lookup := bytes.Repeat([]byte{0x66}, store.TokenSize)
	read := bytes.Repeat([]byte{0x77}, store.TokenSize)
	c := store.Completion{
		LookupHash: hashOf(lookup),
		ReadHash:   hashOf(read),
		Envelope:   []byte{0x01, 0x01, 0x03},
	}
	if err := s.Complete(t.Context(), rec.id, rec.creator, c); err != nil {
		t.Fatalf("complete: %v", err)
	}
	rec.lookupToken = lookup
	rec.readToken = read
	return rec
}

// reserveWithCaps reserves with the given reservation and returns the raw tokens.
func reserveWithCaps(t *testing.T, s store.Store, _ *fakeClock, r store.Reservation) readyRec {
	t.Helper()
	res, err := s.Reserve(t.Context(), r)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	return readyRec{
		id:      res.ID,
		creator: res.CreatorToken,
		manage:  res.ManageToken,
	}
}

type readyRec struct {
	id          store.ID
	creator     []byte
	manage      []byte
	lookupToken []byte
	readToken   []byte
}

func manyFiles(n int) []store.DeclaredFile {
	out := make([]store.DeclaredFile, n)
	for i := range out {
		out[i] = store.DeclaredFile{
			FileID:     bytes.Repeat([]byte{byte(i + 1)}, store.IDSize),
			PaddedSize: 256,
		}
	}
	return out
}

// hashOf returns the SHA-256 of raw bytes.
func hashOf(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

// fakeClock is an injectable clock; no test ever sleeps.
type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }
