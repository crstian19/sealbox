package storetest

import (
	"bytes"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/store"
)

// RunRequests executes every request-a-secret conformance case against a
// fresh RequestStore built by newStore. Every backend must pass all of them.
func RunRequests(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.RequestStore) {
	t.Helper()

	t.Run("reserve returns a fresh id and creator token", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()

		res, err := s.ReserveRequest(ctx)
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if len(res.ID) != store.IDSize {
			t.Fatalf("id length = %d, want %d", len(res.ID), store.IDSize)
		}
		if len(res.CreatorToken) != store.TokenSize {
			t.Fatalf("creator token length = %d, want %d", len(res.CreatorToken), store.TokenSize)
		}
		second, err := s.ReserveRequest(ctx)
		if err != nil {
			t.Fatalf("second reserve: %v", err)
		}
		if bytes.Equal(res.ID, second.ID) {
			t.Fatal("two reservations returned the same id")
		}
		if bytes.Equal(res.CreatorToken, second.CreatorToken) {
			t.Fatal("two reservations returned the same creator token")
		}
	})

	t.Run("happy path: key, respond, read", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)

		pk, err := s.RequestKey(ctx, rec.id, rec.respondToken)
		if err != nil {
			t.Fatalf("request key: %v", err)
		}
		if !bytes.Equal(pk, rec.pk) {
			t.Fatalf("pk mismatch: got %d bytes, want %d", len(pk), len(rec.pk))
		}

		envelope := []byte{0x01, 0x02, 0xAA, 0xBB}
		if err := s.Respond(ctx, rec.id, rec.respondToken, envelope); err != nil {
			t.Fatalf("respond: %v", err)
		}

		got, err := s.ReadResponse(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		if !bytes.Equal(got, envelope) {
			t.Fatalf("envelope = %x, want %x", got, envelope)
		}

		// The record is gone after the read.
		if _, err := s.RequestKey(ctx, rec.id, rec.respondToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("key after read: %v, want ErrNotFound", err)
		}
	})

	t.Run("respond twice: first write wins", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)

		first := []byte{0x01, 0x02, 0x01}
		second := []byte{0x01, 0x02, 0x02}
		if err := s.Respond(ctx, rec.id, rec.respondToken, first); err != nil {
			t.Fatalf("first respond: %v", err)
		}
		if err := s.Respond(ctx, rec.id, rec.respondToken, second); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second respond: %v, want ErrNotFound", err)
		}
		got, err := s.ReadResponse(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		if !bytes.Equal(got, first) {
			t.Fatalf("envelope = %x, want the first write %x", got, first)
		}
	})

	t.Run("read twice: second read gets not found", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		if err := s.Respond(ctx, rec.id, rec.respondToken, []byte{0x01, 0x02}); err != nil {
			t.Fatalf("respond: %v", err)
		}
		if _, err := s.ReadResponse(ctx, rec.id, rec.readToken); err != nil {
			t.Fatalf("first read: %v", err)
		}
		if _, err := s.ReadResponse(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second read: %v, want ErrNotFound", err)
		}
	})

	t.Run("wrong tokens at every step", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		wrong := bytes.Repeat([]byte{0xEE}, store.TokenSize)

		// Complete with the wrong creator token: the record stays pending.
		res, err := s.ReserveRequest(ctx)
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		rec := completionFor(res)
		if err := s.CompleteRequest(ctx, rec.id, wrong, rec.completion); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete with wrong creator token: %v, want ErrNotFound", err)
		}
		if err := s.CompleteRequest(ctx, rec.id, rec.creator, rec.completion); err != nil {
			t.Fatalf("complete with the right token after a wrong one: %v", err)
		}

		// Key with the wrong respond token: not found, record still open.
		if _, err := s.RequestKey(ctx, rec.id, wrong); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("key with wrong respond token: %v, want ErrNotFound", err)
		}
		if _, err := s.RequestKey(ctx, rec.id, rec.respondToken); err != nil {
			t.Fatalf("key with the right token after a wrong one: %v", err)
		}

		// Respond with the wrong token does not consume the first write.
		if err := s.Respond(ctx, rec.id, wrong, []byte{0x01, 0x02, 0x00}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("respond with wrong token: %v, want ErrNotFound", err)
		}
		envelope := []byte{0x01, 0x02, 0xFF}
		if err := s.Respond(ctx, rec.id, rec.respondToken, envelope); err != nil {
			t.Fatalf("respond with the right token after a wrong one: %v", err)
		}

		// Read with the wrong token does not burn the response.
		if _, err := s.ReadResponse(ctx, rec.id, wrong); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read with wrong token: %v, want ErrNotFound", err)
		}
		got, err := s.ReadResponse(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read with the right token after a wrong one: %v", err)
		}
		if !bytes.Equal(got, envelope) {
			t.Fatalf("envelope = %x, want %x", got, envelope)
		}
	})

	t.Run("unknown id returns not found", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		unknown := store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize))
		token := bytes.Repeat([]byte{0xBB}, store.TokenSize)
		rec := completionFor(store.RequestReserved{ID: unknown, CreatorToken: token})

		if err := s.CompleteRequest(ctx, unknown, token, rec.completion); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete unknown id: %v", err)
		}
		if _, err := s.RequestKey(ctx, unknown, token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("key unknown id: %v", err)
		}
		if err := s.Respond(ctx, unknown, token, []byte{0x01, 0x02}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("respond unknown id: %v", err)
		}
		if _, err := s.ReadResponse(ctx, unknown, token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read unknown id: %v", err)
		}
	})

	t.Run("key fetch after answered is not found", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		if err := s.Respond(ctx, rec.id, rec.respondToken, []byte{0x01, 0x02}); err != nil {
			t.Fatalf("respond: %v", err)
		}
		if _, err := s.RequestKey(ctx, rec.id, rec.respondToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("key after answered: %v, want ErrNotFound", err)
		}
	})

	t.Run("read before answered is not found", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		if _, err := s.ReadResponse(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read before answered: %v, want ErrNotFound", err)
		}
	})

	t.Run("expiry while pending", func(t *testing.T) {
		s, clk := setupRequests(t, newStore)
		ctx := t.Context()
		res, err := s.ReserveRequest(ctx)
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		rec := completionFor(res)
		clk.Advance(store.PendingTTL)
		if err := s.CompleteRequest(ctx, rec.id, rec.creator, rec.completion); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete after pending TTL: %v, want ErrNotFound", err)
		}
		if _, err := s.RequestKey(ctx, rec.id, rec.respondToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("key after pending TTL: %v, want ErrNotFound", err)
		}
	})

	t.Run("expiry while open", func(t *testing.T) {
		s, clk := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequestTTL(t, s, time.Hour)
		clk.Advance(time.Hour)
		if _, err := s.RequestKey(ctx, rec.id, rec.respondToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("key after open TTL: %v, want ErrNotFound", err)
		}
		if err := s.Respond(ctx, rec.id, rec.respondToken, []byte{0x01, 0x02}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("respond after open TTL: %v, want ErrNotFound", err)
		}
	})

	t.Run("expiry while answered", func(t *testing.T) {
		s, clk := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequestTTL(t, s, time.Hour)
		if err := s.Respond(ctx, rec.id, rec.respondToken, []byte{0x01, 0x02}); err != nil {
			t.Fatalf("respond: %v", err)
		}
		clk.Advance(time.Hour)
		if _, err := s.ReadResponse(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read after answered TTL: %v, want ErrNotFound", err)
		}
	})

	t.Run("concurrent responders: exactly one wins", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)

		const n = 20
		envelopes := make([][]byte, n)
		for i := range envelopes {
			envelopes[i] = []byte{0x01, 0x02, byte(i)}
		}
		var wins atomic.Int32
		var wg sync.WaitGroup
		wg.Add(n)
		for i := range n {
			go func() {
				defer wg.Done()
				if err := s.Respond(ctx, rec.id, rec.respondToken, envelopes[i]); err == nil {
					wins.Add(1)
				} else if !errors.Is(err, store.ErrNotFound) {
					t.Errorf("respond %d: %v, want nil or ErrNotFound", i, err)
				}
			}()
		}
		wg.Wait()
		if got := wins.Load(); got != 1 {
			t.Fatalf("winners = %d, want exactly 1", got)
		}

		got, err := s.ReadResponse(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		found := false
		for _, env := range envelopes {
			if bytes.Equal(got, env) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("stored envelope %x is not one of the writes", got)
		}
	})

	t.Run("invalid completion input is rejected", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		res, err := s.ReserveRequest(ctx)
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		base := completionFor(res)
		cases := []struct {
			name string
			mut  func(*store.RequestCompletion)
		}{
			{"short pk", func(c *store.RequestCompletion) { c.PK = c.PK[:len(c.PK)-1] }},
			{"long pk", func(c *store.RequestCompletion) { c.PK = append(c.PK, 0x00) }},
			{"short read hash", func(c *store.RequestCompletion) { c.ReadHash = c.ReadHash[:31] }},
			{"short respond hash", func(c *store.RequestCompletion) { c.RespondHash = c.RespondHash[:31] }},
			{"zero ttl", func(c *store.RequestCompletion) { c.TTL = 0 }},
			{"ttl over the hard max", func(c *store.RequestCompletion) { c.TTL = store.MaxExpiry + time.Second }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				c := base.completion
				c.PK = bytes.Clone(c.PK)
				c.ReadHash = bytes.Clone(c.ReadHash)
				c.RespondHash = bytes.Clone(c.RespondHash)
				tc.mut(&c)
				if err := s.CompleteRequest(ctx, base.id, base.creator, c); !errors.Is(err, store.ErrInvalid) {
					t.Fatalf("complete: %v, want ErrInvalid", err)
				}
			})
		}
	})
}

// requestRec is one reserved and, depending on the case, completed request.
type requestRec struct {
	id           store.ID
	creator      []byte
	pk           []byte
	readToken    []byte
	respondToken []byte
	completion   store.RequestCompletion
}

// completionFor builds a valid completion for a reservation without applying
// it, so a case can mutate it or use a wrong creator token first.
func completionFor(res store.RequestReserved) requestRec {
	read := bytes.Repeat([]byte{0x11}, store.TokenSize)
	respond := bytes.Repeat([]byte{0x22}, store.TokenSize)
	pk := bytes.Repeat([]byte{0x42}, store.XWingPublicKeySize)
	return requestRec{
		id:           res.ID,
		creator:      res.CreatorToken,
		pk:           pk,
		readToken:    read,
		respondToken: respond,
		completion: store.RequestCompletion{
			PK:          pk,
			ReadHash:    hashOf(read),
			RespondHash: hashOf(respond),
			TTL:         24 * time.Hour,
		},
	}
}

// openRequest reserves and completes a request with the default 24h TTL.
func openRequest(t *testing.T, s store.RequestStore) requestRec {
	t.Helper()
	return openRequestTTL(t, s, 24*time.Hour)
}

// openRequestTTL reserves and completes a request with an explicit TTL.
func openRequestTTL(t *testing.T, s store.RequestStore, ttl time.Duration) requestRec {
	t.Helper()
	res, err := s.ReserveRequest(t.Context())
	if err != nil {
		t.Fatalf("reserve request: %v", err)
	}
	rec := completionFor(res)
	rec.completion.TTL = ttl
	if err := s.CompleteRequest(t.Context(), rec.id, rec.creator, rec.completion); err != nil {
		t.Fatalf("complete request: %v", err)
	}
	return rec
}

// setupRequests returns a request store and the injected clock every case shares.
func setupRequests(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.RequestStore) (store.RequestStore, *fakeClock) {
	t.Helper()
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return newStore(t, clk), clk
}
