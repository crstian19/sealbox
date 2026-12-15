package storetest

// The global stored-bytes cap (§9 SEALBOX_MAX_STORED_BYTES): one account of
// declared padded bytes for the secret store and the request store of one
// instance. The suite runs both stores at once, because the cap is global: a
// secret and a response reservation compete for the same bytes.

import (
	"bytes"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/store"
)

// NewStores builds the secret store and the request store of one instance on
// one clock and one global stored-bytes cap. Both backends share the account
// the way production does: one ledger in memory, one key in Valkey.
type NewStores func(t *testing.T, clock store.Clock, maxStoredBytes uint64) (store.Store, store.RequestStore)

// RunStoredBytes exercises the global stored-bytes cap on both stores at
// once: under, at and over the cap, every path that gives the bytes back
// (burn, last read, expiry, a failed reservation, a lapsed response
// reservation and the janitor's sweep), a refused reservation that changes
// nothing, and the race that must never let the total pass the cap.
func RunStoredBytes(t *testing.T, newStores NewStores) {
	runAdminBurnStoredBytes(t, newStores)
	// unit is one declared file size. The cap is a whole number of them, so
	// "at the cap" is exact.
	const unit uint64 = 4096

	// setup builds both stores on one clock with a cap of units×unit bytes.
	setup := func(t *testing.T, units uint64) (store.Store, store.RequestStore, *fakeClock) {
		t.Helper()
		clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		st, reqs := newStores(t, clk, units*unit)
		return st, reqs, clk
	}

	// reserveSecret reserves a secret that declares one file of size bytes.
	reserveSecret := func(s store.Store, size uint64, expiry time.Duration) (store.Reserved, error) {
		return s.Reserve(t.Context(), store.Reservation{
			Views:  1,
			Expiry: expiry,
			Files:  []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x5A}, store.IDSize), PaddedSize: size}},
		})
	}

	// reserveResponse reserves the files of a request response.
	reserveResponseWith := func(reqs store.RequestStore, rec requestRec, size uint64) (store.ResponseReserved, error) {
		files := []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x6B}, store.IDSize), PaddedSize: size}}
		return reqs.ReserveResponse(t.Context(), rec.id, rec.respondToken, files, 0, store.PendingTTL)
	}

	// readyWithFile reserves, completes and marks uploaded a secret with one
	// declared file, so it can be read or expire.
	readyWithFile := func(t *testing.T, s store.Store, size uint64, expiry time.Duration) (store.Reserved, []byte) {
		t.Helper()
		res, err := reserveSecret(s, size, expiry)
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		read := bytes.Repeat([]byte{0x77}, store.TokenSize)
		fileID := bytes.Repeat([]byte{0x5A}, store.IDSize)
		if err := s.Complete(t.Context(), res.ID, res.CreatorToken, store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
			ReadHash:   hashOf(read),
			Envelope:   []byte{0x01, 0x01, 0x03},
		}); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := s.MarkFileUploaded(t.Context(), res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
		return res, read
	}

	t.Run("under the cap, at the cap and over it", func(t *testing.T) {
		st, _, _ := setup(t, 2)
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("under the cap: %v", err)
		}
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("at the cap: %v", err)
		}
		if _, err := reserveSecret(st, unit, 24*time.Hour); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("over the cap: %v, want ErrStoredBytesFull", err)
		}
	})

	t.Run("a refused reservation changes nothing", func(t *testing.T) {
		st, _, _ := setup(t, 1)
		if _, err := reserveSecret(st, 2*unit, 24*time.Hour); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("over the cap: %v, want ErrStoredBytesFull", err)
		}
		// The refused bytes were not counted: the whole cap is still free.
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve after a refusal: %v", err)
		}
	})

	t.Run("burn gives the bytes back", func(t *testing.T) {
		st, _, _ := setup(t, 1)
		res, err := reserveSecret(st, unit, 24*time.Hour)
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if err := st.Burn(t.Context(), res.ID, res.ManageToken); err != nil {
			t.Fatalf("burn: %v", err)
		}
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve after burn: %v", err)
		}
	})

	t.Run("the last read gives the bytes back", func(t *testing.T) {
		st, _, _ := setup(t, 1)
		res, read := readyWithFile(t, st, unit, 24*time.Hour)
		if _, err := st.Read(t.Context(), res.ID, read); err != nil {
			t.Fatalf("read: %v", err)
		}
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve after the last read: %v", err)
		}
	})

	t.Run("expiry gives the bytes back", func(t *testing.T) {
		st, _, clk := setup(t, 1)
		if _, err := reserveSecret(st, unit, 30*time.Second); err != nil {
			t.Fatalf("reserve: %v", err)
		}
		clk.Advance(31 * time.Second)
		// The janitor's sweep returns the bytes without any other call on the
		// record.
		reclaimer, ok := st.(store.Reclaimer)
		if !ok {
			t.Fatal("store does not implement store.Reclaimer")
		}
		if err := reclaimer.ReclaimExpired(t.Context()); err != nil {
			t.Fatalf("reclaim: %v", err)
		}
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve after expiry: %v", err)
		}
	})

	t.Run("the room for an envelope counts until the record dies", func(t *testing.T) {
		st, _, clk := setup(t, 2)
		text := func() (store.Reserved, error) {
			return st.Reserve(t.Context(), store.Reservation{Views: 1, Expiry: 24 * time.Hour, EnvelopeBytes: unit})
		}
		res, err := text()
		if err != nil {
			t.Fatalf("reserve a text secret: %v", err)
		}
		read := bytes.Repeat([]byte{0x77}, store.TokenSize)
		if err := st.Complete(t.Context(), res.ID, res.CreatorToken, store.Completion{
			LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
			ReadHash:   hashOf(read),
			Envelope:   bytes.Repeat([]byte{0x01}, int(unit)),
		}); err != nil {
			t.Fatalf("complete a text secret: %v", err)
		}
		// Past the pending window the completed record still holds its bytes.
		clk.Advance(store.PendingTTL + time.Second)
		if _, err := reserveSecret(st, 2*unit, 24*time.Hour); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("reserve over the cap: %v, want ErrStoredBytesFull", err)
		}
		if _, err := text(); err != nil {
			t.Fatalf("second text secret at the cap: %v", err)
		}
		if _, err := text(); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("third text secret: %v, want ErrStoredBytesFull", err)
		}
		if _, err := st.Read(t.Context(), res.ID, read); err != nil {
			t.Fatalf("read: %v", err)
		}
		if _, err := text(); err != nil {
			t.Fatalf("reserve after the read: %v", err)
		}
	})

	t.Run("a text response counts its envelope until the record dies", func(t *testing.T) {
		st, reqs, clk := setup(t, 1)
		envelope := bytes.Repeat([]byte{0x01}, int(unit))
		rec := openRequestTTL(t, reqs, time.Hour)

		// A refused response holds nothing.
		if err := reqs.Respond(t.Context(), rec.id, rec.readToken, envelope); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("respond with the wrong token: %v, want ErrNotFound", err)
		}
		if err := reqs.Respond(t.Context(), rec.id, rec.respondToken, append(envelope, 0)); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("respond over the cap: %v, want ErrStoredBytesFull", err)
		}
		if err := reqs.Respond(t.Context(), rec.id, rec.respondToken, envelope); err != nil {
			t.Fatalf("respond at the cap: %v", err)
		}
		// Well past any short deadline the answer is alive and still counted.
		clk.Advance(30 * time.Minute)
		if _, err := reserveSecret(st, unit, time.Hour); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("reserve beside the response: %v, want ErrStoredBytesFull", err)
		}
		if _, err := reqs.ReadResponse(t.Context(), rec.id, rec.readToken); err != nil {
			t.Fatalf("read response: %v", err)
		}
		res, err := reserveSecret(st, unit, time.Hour)
		if err != nil {
			t.Fatalf("reserve after the response was read: %v", err)
		}
		if err := st.Burn(t.Context(), res.ID, res.ManageToken); err != nil {
			t.Fatalf("burn: %v", err)
		}

		// An answer nobody reads gives its bytes back when the request expires.
		unread := openRequestTTL(t, reqs, time.Hour)
		if err := reqs.Respond(t.Context(), unread.id, unread.respondToken, envelope); err != nil {
			t.Fatalf("respond: %v", err)
		}
		clk.Advance(time.Hour + time.Second)
		if _, err := reserveSecret(st, unit, time.Hour); err != nil {
			t.Fatalf("reserve after the request expired: %v", err)
		}
	})

	t.Run("a file response holds room for its envelope", func(t *testing.T) {
		st, reqs, _ := setup(t, 2)
		rec := openRequest(t, reqs)
		files := []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x6B}, store.IDSize), PaddedSize: unit}}
		if _, err := reqs.ReserveResponse(t.Context(), rec.id, rec.respondToken, files, unit, store.PendingTTL); err != nil {
			t.Fatalf("reserve response: %v", err)
		}
		if _, err := reserveSecret(st, unit, time.Hour); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("reserve beside the response: %v, want ErrStoredBytesFull", err)
		}
	})

	t.Run("the next reservation reclaims the due record", func(t *testing.T) {
		st, _, clk := setup(t, 1)
		if _, err := reserveSecret(st, unit, 30*time.Second); err != nil {
			t.Fatalf("reserve: %v", err)
		}
		clk.Advance(31 * time.Second)
		// No sweep: the reservation that checks the cap reclaims first.
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve after expiry: %v", err)
		}
	})

	t.Run("a failed reservation gives the bytes back", func(t *testing.T) {
		st, _, clk := setup(t, 1)
		// Reserved with a file and never completed: the record dies at the
		// pending window (§3.1), and its bytes must die with it.
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve: %v", err)
		}
		clk.Advance(store.PendingTTL + time.Second)
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve after the pending window: %v", err)
		}
	})

	// The two flows give the same guarantees for files that never arrive, so one
	// table runs both: declare reserves one file of unit bytes, extend is an
	// upload in flight.
	for _, flow := range []struct {
		name    string
		declare func(t *testing.T, st store.Store, reqs store.RequestStore) (extend func() (store.PendingUpload, error), err error)
	}{
		{"secret", func(_ *testing.T, st store.Store, _ store.RequestStore) (func() (store.PendingUpload, error), error) {
			res, err := reserveSecret(st, unit, 24*time.Hour)
			return func() (store.PendingUpload, error) {
				return st.ExtendUpload(t.Context(), res.ID, res.CreatorToken, bytes.Repeat([]byte{0x5A}, store.IDSize))
			}, err
		}},
		{"response", func(t *testing.T, _ store.Store, reqs store.RequestStore) (func() (store.PendingUpload, error), error) {
			t.Helper()
			rec := openRequest(t, reqs)
			files := []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x6B}, store.IDSize), PaddedSize: unit}}
			res, err := reqs.ReserveResponse(t.Context(), rec.id, rec.respondToken, files, 0, store.UploadIdleTTL)
			return func() (store.PendingUpload, error) {
				return reqs.ExtendResponseUpload(t.Context(), rec.id, res.UploadToken, files[0].FileID)
			}, err
		}},
	} {
		t.Run(flow.name+": a declaration without uploads gives its bytes back in two minutes", func(t *testing.T) {
			st, reqs, clk := setup(t, 1)
			extend, err := flow.declare(t, st, reqs)
			if err != nil {
				t.Fatalf("declare: %v", err)
			}
			clk.Advance(2*time.Minute - time.Second)
			if _, err := flow.declare(t, st, reqs); !errors.Is(err, store.ErrStoredBytesFull) {
				t.Fatalf("declare while the first lives: %v, want ErrStoredBytesFull", err)
			}
			clk.Advance(time.Second)
			if _, err := flow.declare(t, st, reqs); err != nil {
				t.Fatalf("declare after the idle window: %v", err)
			}
			// The abandoned declaration is dead, not just uncounted: an upload
			// that starts now would put bytes on disk outside the account.
			if _, err := extend(); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("upload after the idle window: %v, want ErrNotFound", err)
			}
		})

		t.Run(flow.name+": an upload keeps its declaration, for fifteen minutes at most", func(t *testing.T) {
			st, reqs, clk := setup(t, 1)
			extend, err := flow.declare(t, st, reqs)
			if err != nil {
				t.Fatalf("declare: %v", err)
			}
			// Fourteen minutes of a slow upload that renews every minute.
			for i := range 14 {
				clk.Advance(time.Minute)
				up, err := extend()
				if err != nil || up.PaddedSize != unit || up.Declared != unit || up.Committed {
					t.Fatalf("extend after %d min: %+v, %v", i+1, up, err)
				}
				if _, err := flow.declare(t, st, reqs); !errors.Is(err, store.ErrStoredBytesFull) {
					t.Fatalf("declare after %d min of upload: %v, want ErrStoredBytesFull", i+1, err)
				}
			}
			clk.Advance(time.Minute)
			if _, err := extend(); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("extend after 15 min: %v, want ErrNotFound", err)
			}
			if _, err := flow.declare(t, st, reqs); err != nil {
				t.Fatalf("declare after the last deadline: %v", err)
			}
		})
	}

	t.Run("a late extension never pulls a ready record's bytes back", func(t *testing.T) {
		// The renewal of an upload can land after the completion. The account
		// must keep the bytes until the record's expiry.
		st, _, clk := setup(t, 1)
		res, _ := readyWithFile(t, st, unit, 24*time.Hour)
		up, err := st.ExtendUpload(t.Context(), res.ID, res.CreatorToken, bytes.Repeat([]byte{0x5A}, store.IDSize))
		if err != nil || !up.Committed {
			t.Fatalf("extend of a committed file: %+v, %v", up, err)
		}
		clk.Advance(time.Hour)
		if _, err := reserveSecret(st, unit, 24*time.Hour); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("reserve next to a ready record: %v, want ErrStoredBytesFull", err)
		}
	})

	t.Run("a lapsed response reservation gives the bytes back", func(t *testing.T) {
		_, reqs, clk := setup(t, 2)
		first := openRequest(t, reqs)
		if _, err := reserveResponseWith(reqs, first, unit); err != nil {
			t.Fatalf("reserve response: %v", err)
		}
		second := openRequest(t, reqs)
		if _, err := reserveResponseWith(reqs, second, unit); err != nil {
			t.Fatalf("second reserve response (at the cap): %v", err)
		}
		third := openRequest(t, reqs)
		if _, err := reserveResponseWith(reqs, third, unit); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("over the cap: %v, want ErrStoredBytesFull", err)
		}

		// The first reservation lapses: RequestKey is one of the calls that
		// notices the window ended and reopens the request (§4.3).
		clk.Advance(store.PendingTTL + time.Second)
		// The prelude reopens the request and frees the lapsed reservation in
		// the same call; the key of the reopened record is then served.
		if _, err := reqs.RequestKey(t.Context(), first.id, first.respondToken); err != nil {
			t.Fatalf("request key after the lapse: %v", err)
		}
		if _, err := reserveResponseWith(reqs, third, unit); err != nil {
			t.Fatalf("reserve after the lapse: %v", err)
		}
	})

	t.Run("a refused response reservation gives back only its own bytes", func(t *testing.T) {
		st, reqs, _ := setup(t, 2)
		first := openRequest(t, reqs)
		files := []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x6B}, store.IDSize), PaddedSize: unit}}
		upload := reserveResponse(t, reqs, first, files)
		// The second sender loses the race: the request is responding. The
		// account counts the loser's bytes before the record refuses it, so
		// the refusal has to give them back, and only them (§9).
		if _, err := reserveResponseWith(reqs, first, unit); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second reservation while responding: %v, want ErrNotFound", err)
		}
		res, err := reserveSecret(st, unit, 24*time.Hour)
		if err != nil {
			t.Fatalf("reserve after the refusal: %v, the refused reservation leaked its bytes", err)
		}
		// The live reservation still holds its bytes: the cap is full again.
		if _, err := reserveSecret(st, unit, 24*time.Hour); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("second reserve: %v, the refusal freed the bytes of the live reservation", err)
		}
		// Freeing both records leaves the account empty, which it can only be
		// if each reservation owned its own entry.
		completeFileResponse(t, reqs, first, files, upload, []byte{0x01, 0x02})
		if _, err := reqs.ReadResponse(t.Context(), first.id, first.readToken); err != nil {
			t.Fatalf("read response: %v", err)
		}
		if err := st.Burn(t.Context(), res.ID, res.ManageToken); err != nil {
			t.Fatalf("burn: %v", err)
		}
		if _, err := reserveSecret(st, 2*unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve of the whole cap: %v, the account still holds bytes of a dead record", err)
		}
	})

	t.Run("reading a response gives the bytes back", func(t *testing.T) {
		st, reqs, _ := setup(t, 1)
		rec := openRequest(t, reqs)
		files := []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x6B}, store.IDSize), PaddedSize: unit}}
		upload := reserveResponse(t, reqs, rec, files)
		completeFileResponse(t, reqs, rec, files, upload, []byte{0x01, 0x02})
		if _, err := reqs.ReadResponse(t.Context(), rec.id, rec.readToken); err != nil {
			t.Fatalf("read response: %v", err)
		}
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve after the response read: %v", err)
		}
	})

	t.Run("an answered response gives the bytes back on expiry", func(t *testing.T) {
		st, reqs, clk := setup(t, 1)
		rec := openRequestTTL(t, reqs, 30*time.Second)
		files := []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x6B}, store.IDSize), PaddedSize: unit}}
		upload := reserveResponse(t, reqs, rec, files)
		completeFileResponse(t, reqs, rec, files, upload, []byte{0x01, 0x02})
		clk.Advance(31 * time.Second)
		reclaimer, ok := st.(store.Reclaimer)
		if !ok {
			t.Fatal("store does not implement store.Reclaimer")
		}
		if err := reclaimer.ReclaimExpired(t.Context()); err != nil {
			t.Fatalf("reclaim: %v", err)
		}
		if _, err := reserveSecret(st, unit, 24*time.Hour); err != nil {
			t.Fatalf("reserve after the request expiry: %v", err)
		}
	})

	t.Run("the cap is global across both flows", func(t *testing.T) {
		st, reqs, _ := setup(t, 1)
		rec := openRequest(t, reqs)
		res, err := reserveSecret(st, unit, 24*time.Hour)
		if err != nil {
			t.Fatalf("reserve secret: %v", err)
		}
		if _, err := reserveResponseWith(reqs, rec, unit); !errors.Is(err, store.ErrStoredBytesFull) {
			t.Fatalf("response over the cap: %v, want ErrStoredBytesFull", err)
		}
		if err := st.Burn(t.Context(), res.ID, res.ManageToken); err != nil {
			t.Fatalf("burn: %v", err)
		}
		if _, err := reserveResponseWith(reqs, rec, unit); err != nil {
			t.Fatalf("reserve response after the burn: %v", err)
		}
	})

	t.Run("concurrent reservations never pass the cap", func(t *testing.T) {
		st, _, _ := setup(t, 10)
		var reserved atomic.Int64
		var wg sync.WaitGroup
		for range 30 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := reserveSecret(st, unit, 24*time.Hour)
				switch {
				case err == nil:
					reserved.Add(1)
				case errors.Is(err, store.ErrStoredBytesFull):
				default:
					t.Errorf("reserve: %v", err)
				}
			}()
		}
		wg.Wait()
		if got := reserved.Load(); got != 10 {
			t.Fatalf("%d reservations fit, want exactly the 10 units of the cap", got)
		}
	})
}
