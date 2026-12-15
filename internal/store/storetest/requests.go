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

	runRequestAdminBurn(t, newStore)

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
		if !bytes.Equal(got.Envelope, envelope) {
			t.Fatalf("envelope = %x, want %x", got.Envelope, envelope)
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
		if !bytes.Equal(got.Envelope, first) {
			t.Fatalf("envelope = %x, want the first write %x", got.Envelope, first)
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
		if !bytes.Equal(got.Envelope, envelope) {
			t.Fatalf("envelope = %x, want %x", got.Envelope, envelope)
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

	t.Run("a pending request is a live record", func(t *testing.T) {
		// ExistsRequest answers for a record in any state (§6.2), and a
		// reserved request is alive until its pending window ends: the request
		// blob sweep asks before it deletes anything. A pending record has no
		// request TTL yet, so the pending window is the only deadline.
		s, clk := setupRequests(t, newStore)
		ctx := t.Context()
		res, err := s.ReserveRequest(ctx)
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if alive, err := s.ExistsRequest(ctx, res.ID); err != nil || !alive {
			t.Fatalf("exists while pending = %v, %v; want true, nil", alive, err)
		}
		clk.Advance(store.PendingTTL)
		if alive, err := s.ExistsRequest(ctx, res.ID); err != nil || alive {
			t.Fatalf("exists after the pending window = %v, %v; want false, nil", alive, err)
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
			if bytes.Equal(got.Envelope, env) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("stored envelope %x is not one of the writes", got.Envelope)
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

// requestFiles builds a valid declaration of n response files with distinct
// ids and padded sizes.
func requestFiles(n int) []store.DeclaredFile {
	files := make([]store.DeclaredFile, n)
	for i := range files {
		files[i] = store.DeclaredFile{
			FileID:     bytes.Repeat([]byte{byte(0x70 + i)}, store.IDSize),
			PaddedSize: uint64(512 + 256*i),
		}
	}
	return files
}

// reserveResponse reserves the response of an open request and returns the
// upload token.
func reserveResponse(t *testing.T, s store.RequestStore, rec requestRec, files []store.DeclaredFile) []byte {
	t.Helper()
	res, err := s.ReserveResponse(t.Context(), rec.id, rec.respondToken, files, 0, store.PendingTTL)
	if err != nil {
		t.Fatalf("reserve response: %v", err)
	}
	if res.ExpiresAt.IsZero() {
		t.Fatal("reserve response returned a zero expiry")
	}
	return res.UploadToken
}

// completeFileResponse uploads every blob marker and completes the response.
func completeFileResponse(t *testing.T, s store.RequestStore, rec requestRec, files []store.DeclaredFile, upload []byte, envelope []byte) {
	t.Helper()
	ctx := t.Context()
	for _, f := range files {
		size, err := s.PendingResponseUpload(ctx, rec.id, upload, f.FileID)
		if err != nil {
			t.Fatalf("declared size: %v", err)
		}
		if size.PaddedSize != f.PaddedSize || size.Committed {
			t.Fatalf("declared upload = %+v, want %d not committed", size, f.PaddedSize)
		}
		if err := s.MarkResponseFileUploaded(ctx, rec.id, upload, f.FileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
	}
	if err := s.CompleteResponse(ctx, rec.id, upload, envelope); err != nil {
		t.Fatalf("complete response: %v", err)
	}
}

// RunRequestsFiles executes the generated request state machine and the
// file-response conformance cases (first write wins with files, uploads,
// grants and expiry) against a fresh RequestStore.
func RunRequestsFiles(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.RequestStore) {
	t.Helper()

	runRequestStateMachine(t, newStore)
	runRequestAdminBurnFiles(t, newStore)

	t.Run("file response: declare, upload, complete, read with grants", func(t *testing.T) {
		s, clk := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		files := requestFiles(2)
		upload := reserveResponse(t, s, rec, files)

		// The response is in progress: the public key is no longer served and
		// a text response is rejected (first write wins).
		if _, err := s.RequestKey(ctx, rec.id, rec.respondToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("key while responding: %v, want ErrNotFound", err)
		}
		if err := s.Respond(ctx, rec.id, rec.respondToken, []byte{0x01, 0x02}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("text respond while responding: %v, want ErrNotFound", err)
		}
		// No metadata before the response is complete.
		if _, err := s.ResponseMeta(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta before complete: %v, want ErrNotFound", err)
		}
		// Complete without every blob is rejected.
		if err := s.CompleteResponse(ctx, rec.id, upload, []byte{0x01, 0x02}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete without uploads: %v, want ErrNotFound", err)
		}

		envelope := []byte{0x01, 0x02, 0xAA, 0xBB, 0xCC}
		completeFileResponse(t, s, rec, files, upload, envelope)

		// The upload token died with the reservation.
		if err := s.CompleteResponse(ctx, rec.id, upload, envelope); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete twice: %v, want ErrNotFound", err)
		}
		// The committed file still answers, so a retried upload sends nothing.
		if up, err := s.PendingResponseUpload(ctx, rec.id, upload, files[0].FileID); err != nil || !up.Committed {
			t.Fatalf("committed upload after complete: %+v, %v", up, err)
		}

		// The metadata exposes the padded sizes before the single view.
		meta, err := s.ResponseMeta(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("response meta: %v", err)
		}
		if len(meta.Files) != len(files) {
			t.Fatalf("meta files = %d, want %d", len(meta.Files), len(files))
		}
		for i, f := range files {
			if !bytes.Equal(meta.Files[i].FileID, f.FileID) || meta.Files[i].PaddedSize != f.PaddedSize {
				t.Fatalf("meta file %d = %+v, want %+v", i, meta.Files[i], f)
			}
		}

		res, err := s.ReadResponse(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		if !bytes.Equal(res.Envelope, envelope) {
			t.Fatalf("envelope = %x, want %x", res.Envelope, envelope)
		}
		if len(res.FileGrants) != len(files) {
			t.Fatalf("grants = %d, want %d", len(res.FileGrants), len(files))
		}
		for i, g := range res.FileGrants {
			if !bytes.Equal(g.FileID, files[i].FileID) {
				t.Fatalf("grant %d file = %x, want %x", i, g.FileID, files[i].FileID)
			}
			if len(g.Grant.Token) != store.TokenSize {
				t.Fatalf("grant %d token = %d bytes, want %d", i, len(g.Grant.Token), store.TokenSize)
			}
			if err := s.RequestFileGrant(ctx, rec.id, g.FileID, g.Grant.Token); err != nil {
				t.Fatalf("grant %d lookup: %v", i, err)
			}
			// Wrong file, wrong grant and another id are all not found.
			if err := s.RequestFileGrant(ctx, rec.id, files[(i+1)%len(files)].FileID, g.Grant.Token); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("grant for the wrong file: %v, want ErrNotFound", err)
			}
			wrong := bytes.Repeat([]byte{0xEE}, store.TokenSize)
			if err := s.RequestFileGrant(ctx, rec.id, g.FileID, wrong); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("wrong grant: %v, want ErrNotFound", err)
			}
			other := store.ID(bytes.Repeat([]byte{0x55}, store.IDSize))
			if err := s.RequestFileGrant(ctx, other, g.FileID, g.Grant.Token); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("grant used on another id: %v, want ErrNotFound", err)
			}
		}

		// The record is gone, the tombstone keeps the blobs for the grants.
		if _, err := s.ReadResponse(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second read: %v, want ErrNotFound", err)
		}
		if alive, err := s.ExistsRequest(ctx, rec.id); err != nil || alive {
			t.Fatalf("exists after read = %v, %v; want false, nil", alive, err)
		}
		if ok, err := s.HasRequestTombstone(ctx, rec.id); err != nil || !ok {
			t.Fatalf("tombstone after read = %v, %v; want true, nil", ok, err)
		}
		clk.Advance(store.GrantTTL)
		if ok, err := s.HasRequestTombstone(ctx, rec.id); err != nil || ok {
			t.Fatalf("tombstone after grant TTL = %v, %v; want false, nil", ok, err)
		}
		if err := s.RequestFileGrant(ctx, rec.id, files[0].FileID, res.FileGrants[0].Grant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("grant after TTL: %v, want ErrNotFound", err)
		}
	})

	t.Run("file response: first write wins on the reservation", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		files := requestFiles(1)
		if _, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, files, 0, store.PendingTTL); err != nil {
			t.Fatalf("first reserve: %v", err)
		}
		if _, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, files, 0, store.PendingTTL); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second reserve: %v, want ErrNotFound", err)
		}
		if err := s.Respond(ctx, rec.id, rec.respondToken, []byte{0x01, 0x02}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("text respond after a file reserve: %v, want ErrNotFound", err)
		}
		if _, err := s.ReadResponse(ctx, rec.id, rec.readToken); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read of an in-progress response: %v, want ErrNotFound", err)
		}
	})

	t.Run("file response: concurrent reservations have exactly one winner", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		files := requestFiles(1)

		const n = 20
		var wins atomic.Int32
		var wg sync.WaitGroup
		wg.Add(n)
		for range n {
			go func() {
				defer wg.Done()
				if _, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, files, 0, store.PendingTTL); err == nil {
					wins.Add(1)
				} else if !errors.Is(err, store.ErrNotFound) {
					t.Errorf("reserve: %v, want nil or ErrNotFound", err)
				}
			}()
		}
		wg.Wait()
		if got := wins.Load(); got != 1 {
			t.Fatalf("winners = %d, want exactly 1", got)
		}
	})

	t.Run("file response: an abandoned reservation is open again", func(t *testing.T) {
		s, clk := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		files := requestFiles(1)
		window := 5 * time.Minute
		if _, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, files, 0, window); err != nil {
			t.Fatalf("reserve: %v", err)
		}
		clk.Advance(window)
		if _, err := s.RequestKey(ctx, rec.id, rec.respondToken); err != nil {
			t.Fatalf("key after the window lapsed: %v", err)
		}
		upload, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, files, 0, window)
		if err != nil {
			t.Fatalf("reserve after the window lapsed: %v", err)
		}
		// The lapsed reservation's token must not work on the new one.
		if _, err := s.PendingResponseUpload(ctx, rec.id, bytes.Repeat([]byte{0xEE}, store.TokenSize), files[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("stale upload token: %v, want ErrNotFound", err)
		}
		completeFileResponse(t, s, rec, files, upload.UploadToken, []byte{0x01, 0x02})
	})

	t.Run("file response: the reservation window never outlives the request", func(t *testing.T) {
		s, clk := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequestTTL(t, s, time.Hour)
		files := requestFiles(1)
		res, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, files, 0, 24*time.Hour)
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		clk.Advance(time.Hour)
		if err := s.CompleteResponse(ctx, rec.id, res.UploadToken, []byte{0x01, 0x02}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete after the request expired: %v, want ErrNotFound", err)
		}
	})

	t.Run("file response: wrong tokens at every step", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		files := requestFiles(1)
		wrong := bytes.Repeat([]byte{0xEE}, store.TokenSize)

		// A wrong respond token cannot reserve.
		if _, err := s.ReserveResponse(ctx, rec.id, wrong, files, 0, store.PendingTTL); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("reserve with wrong respond token: %v, want ErrNotFound", err)
		}
		upload := reserveResponse(t, s, rec, files)

		// The respond token cannot upload or complete.
		if _, err := s.PendingResponseUpload(ctx, rec.id, rec.respondToken, files[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("declared size with respond token: %v, want ErrNotFound", err)
		}
		if err := s.MarkResponseFileUploaded(ctx, rec.id, rec.respondToken, files[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("mark with respond token: %v, want ErrNotFound", err)
		}
		if err := s.CompleteResponse(ctx, rec.id, rec.respondToken, []byte{0x01, 0x02}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete with respond token: %v, want ErrNotFound", err)
		}
		// Unknown file id and wrong upload token are not found.
		if _, err := s.PendingResponseUpload(ctx, rec.id, upload, bytes.Repeat([]byte{0x99}, store.IDSize)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown file id: %v, want ErrNotFound", err)
		}
		if err := s.MarkResponseFileUploaded(ctx, rec.id, wrong, files[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("mark with wrong upload token: %v, want ErrNotFound", err)
		}
	})

	t.Run("file response: unknown id is not found everywhere", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		unknown := store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize))
		token := bytes.Repeat([]byte{0xBB}, store.TokenSize)
		files := requestFiles(1)
		if _, err := s.ReserveResponse(ctx, unknown, token, files, 0, store.PendingTTL); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("reserve unknown id: %v, want ErrNotFound", err)
		}
		if _, err := s.ResponseMeta(ctx, unknown, token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta unknown id: %v, want ErrNotFound", err)
		}
		if _, err := s.PendingResponseUpload(ctx, unknown, token, files[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("declared size unknown id: %v, want ErrNotFound", err)
		}
		if err := s.MarkResponseFileUploaded(ctx, unknown, token, files[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("mark unknown id: %v, want ErrNotFound", err)
		}
		if err := s.CompleteResponse(ctx, unknown, token, []byte{0x01, 0x02}); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("complete unknown id: %v, want ErrNotFound", err)
		}
		if _, err := s.ReadResponse(ctx, unknown, token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read unknown id: %v, want ErrNotFound", err)
		}
		if err := s.RequestFileGrant(ctx, unknown, files[0].FileID, token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("grant unknown id: %v, want ErrNotFound", err)
		}
		if alive, err := s.ExistsRequest(ctx, unknown); err != nil || alive {
			t.Fatalf("exists unknown id = %v, %v; want false, nil", alive, err)
		}
		if ok, err := s.HasRequestTombstone(ctx, unknown); err != nil || ok {
			t.Fatalf("tombstone unknown id = %v, %v; want false, nil", ok, err)
		}
	})

	t.Run("file response: bad declarations are invalid", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		cases := []struct {
			name  string
			files []store.DeclaredFile
		}{
			{"no files", nil},
			{"short file id", []store.DeclaredFile{{FileID: []byte{1, 2, 3}, PaddedSize: 512}}},
			{"zero padded size", []store.DeclaredFile{{FileID: bytes.Repeat([]byte{1}, store.IDSize)}}},
			{"padded size over the hard max", []store.DeclaredFile{{
				FileID:     bytes.Repeat([]byte{1}, store.IDSize),
				PaddedSize: store.MaxDeclaredSize + 1,
			}}},
			{"duplicate file id", []store.DeclaredFile{
				{FileID: bytes.Repeat([]byte{1}, store.IDSize), PaddedSize: 512},
				{FileID: bytes.Repeat([]byte{1}, store.IDSize), PaddedSize: 512},
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, tc.files, 0, store.PendingTTL); !errors.Is(err, store.ErrInvalid) {
					t.Fatalf("reserve: %v, want ErrInvalid", err)
				}
			})
		}
		if _, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, requestFiles(1), 0, 0); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("zero window: %v, want ErrInvalid", err)
		}
	})

	t.Run("text-only response has no grants or tombstone", func(t *testing.T) {
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		if err := s.Respond(ctx, rec.id, rec.respondToken, []byte{0x01, 0x02}); err != nil {
			t.Fatalf("respond: %v", err)
		}
		res, err := s.ReadResponse(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if len(res.FileGrants) != 0 {
			t.Fatalf("grants = %d, want 0", len(res.FileGrants))
		}
		if ok, err := s.HasRequestTombstone(ctx, rec.id); err != nil || ok {
			t.Fatalf("tombstone = %v, %v; want false, nil", ok, err)
		}
	})

	t.Run("file response: a lapsed reservation marks its files abandoned", func(t *testing.T) {
		// §6.2: the store records the files of a reservation that lapsed, so
		// the janitor can delete their blobs once the grace window passed.
		s, clk := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		files := requestFiles(2)
		window := 5 * time.Minute
		undeclared := bytes.Repeat([]byte{0x99}, store.IDSize)

		reservedAbandoned := func(fileID []byte) bool {
			t.Helper()
			abandoned, err := s.AbandonedResponseFile(ctx, rec.id, fileID)
			if err != nil {
				t.Fatalf("abandoned response file: %v", err)
			}
			return abandoned
		}

		if _, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, files, 0, window); err != nil {
			t.Fatalf("reserve response: %v", err)
		}
		// A live claim never marks its files, and an undeclared file id is
		// never abandoned.
		for _, f := range files {
			if reservedAbandoned(f.FileID) {
				t.Fatalf("file of a live claim reported abandoned")
			}
		}
		if reservedAbandoned(undeclared) {
			t.Fatal("undeclared file id reported abandoned")
		}

		// Let the reservation lapse; the next call reopens the request.
		clk.Advance(window)
		if _, err := s.RequestKey(ctx, rec.id, rec.respondToken); err != nil {
			t.Fatalf("key after the window lapsed: %v", err)
		}

		// Inside the grace window the blobs stay protected: an upload that
		// started while the reservation was live may still be streaming.
		for _, f := range files {
			if reservedAbandoned(f.FileID) {
				t.Fatalf("file inside the grace window reported abandoned")
			}
		}

		// After it, both files are collectable.
		clk.Advance(store.LapseGrace)
		for _, f := range files {
			if !reservedAbandoned(f.FileID) {
				t.Fatalf("file of a lapsed claim not reported abandoned")
			}
		}

		// A new claim that declares one of them makes that file live again.
		if _, err := s.ReserveResponse(ctx, rec.id, rec.respondToken, files[:1], 0, window); err != nil {
			t.Fatalf("reserve after the lapse: %v", err)
		}
		if reservedAbandoned(files[0].FileID) {
			t.Fatal("file of the new claim reported abandoned")
		}
		if !reservedAbandoned(files[1].FileID) {
			t.Fatal("file only the lapsed claim declared is no longer abandoned")
		}
	})

	t.Run("file response: a completed response never marks its files abandoned", func(t *testing.T) {
		s, clk := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		files := requestFiles(1)
		upload := reserveResponse(t, s, rec, files)
		completeFileResponse(t, s, rec, files, upload, []byte{0x01, 0x02})

		// Time passing over a completed response does not make it collectable:
		// only a lapse does.
		clk.Advance(store.LapseGrace * 2)
		abandoned, err := s.AbandonedResponseFile(ctx, rec.id, files[0].FileID)
		if err != nil {
			t.Fatalf("abandoned response file: %v", err)
		}
		if abandoned {
			t.Fatal("file of a completed response reported abandoned")
		}
	})

	t.Run("file response: mark uploaded is idempotent once the file is committed", func(t *testing.T) {
		// §4.3: a response that is answered no longer takes uploads, but a
		// retried mark of a file it already committed succeeds. Without it a
		// duplicate PUT that raced the completion deletes the committed blob.
		s, _ := setupRequests(t, newStore)
		ctx := t.Context()
		rec := openRequest(t, s)
		files := requestFiles(1)
		upload := reserveResponse(t, s, rec, files)
		completeFileResponse(t, s, rec, files, upload, []byte{0x01, 0x02})

		// The answering reservation keeps the credential its retry presents.
		if err := s.MarkResponseFileUploaded(ctx, rec.id, upload, files[0].FileID); err != nil {
			t.Fatalf("mark uploaded again on an answered response: %v, want nil", err)
		}
		// Nothing else matches: a wrong token, an undeclared file and an unknown id.
		wrong := bytes.Repeat([]byte{0xEE}, store.TokenSize)
		if err := s.MarkResponseFileUploaded(ctx, rec.id, wrong, files[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("mark uploaded with a wrong token on an answered response: %v, want ErrNotFound", err)
		}
		undeclared := bytes.Repeat([]byte{0x99}, store.IDSize)
		if err := s.MarkResponseFileUploaded(ctx, rec.id, upload, undeclared); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("mark uploaded with an undeclared file id on an answered response: %v, want ErrNotFound", err)
		}
		unknown := store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize))
		if err := s.MarkResponseFileUploaded(ctx, unknown, upload, files[0].FileID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("mark uploaded with an unknown request id: %v, want ErrNotFound", err)
		}

		// The response is intact: one read still returns the envelope and the
		// grant for the declared file.
		read, err := s.ReadResponse(ctx, rec.id, rec.readToken)
		if err != nil {
			t.Fatalf("read after the retry: %v", err)
		}
		if !bytes.Equal(read.Envelope, []byte{0x01, 0x02}) {
			t.Fatalf("envelope after the retry = %x", read.Envelope)
		}
		if len(read.FileGrants) != 1 || !bytes.Equal(read.FileGrants[0].FileID, files[0].FileID) {
			t.Fatalf("grants after the retry = %+v, want the declared file", read.FileGrants)
		}
	})
}
