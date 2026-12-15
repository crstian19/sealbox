//go:build integration

package valkeystore_test

// The deadline edge of the stored-bytes account (§6.1, §9) on Valkey.
// Replica A answers -3 on the leg of a ready transition that would grow the
// record's life; replica B reclaims the entry at the pending deadline; A's
// re-score then finds no entry. The record must answer the uniform not-found
// instead of letting the transition through with its bytes outside the
// counter for the rest of its life.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
)

// flushTestDB empties the database: the account keys are global, so every case
// starts from zero.
func flushTestDB(t *testing.T, client valkey.Client) {
	t.Helper()
	if err := client.Do(t.Context(), client.B().Flushdb().Build()).Error(); err != nil {
		t.Fatalf("flushdb: %v", err)
	}
}

// storedIndexSum returns the bytes the expiry index holds: every member ends
// with its amount. The amounts are positive, so the sum is signed like the
// counter it is compared against and no conversion is needed.
func storedIndexSum(ctx context.Context, t *testing.T, client valkey.Client) int64 {
	t.Helper()
	members, err := client.Do(ctx, client.B().Zrange().Key(valkeystore.StoredIndexKeyForTest).
		Min("-inf").Max("+inf").Byscore().Build()).AsStrSlice()
	if err != nil {
		t.Fatalf("read the stored index: %v", err)
	}
	var sum int64
	for _, m := range members {
		sep := strings.LastIndexByte(m, ':')
		if sep < 0 {
			t.Fatalf("member %q carries no amount", m)
		}
		n, err := strconv.ParseInt(m[sep+1:], 10, 64)
		if err != nil {
			t.Fatalf("member %q carries no amount: %v", m, err)
		}
		if n < 0 {
			t.Fatalf("member %q carries a negative amount %d", m, n)
		}
		sum += n
	}
	return sum
}

// assertAccountMatchesIndex pins the invariant a lost entry breaks: the
// counter is exactly the bytes of the live entries.
func assertAccountMatchesIndex(ctx context.Context, t *testing.T, client valkey.Client) {
	t.Helper()
	want := storedIndexSum(ctx, t, client)
	if got := storedCounterOf(ctx, t, client); got != want {
		t.Fatalf("counter = %d, want %d: the sum of the live entries", got, want)
	}
}

// recordField reads one hash field of a record; a missing record or field is
// the empty string.
func recordField(ctx context.Context, t *testing.T, client valkey.Client, key, field string) string {
	t.Helper()
	val, err := client.Do(ctx, client.B().Hget().Key(key).Field(field).Build()).ToString()
	if err != nil {
		if errors.Is(err, valkey.Nil) {
			return ""
		}
		t.Fatalf("read %s of %s: %v", field, key, err)
	}
	return val
}

// TestValkeyStoredAccountCompleteAfterReclaimAnswersNotFound drives the
// secret flow: reserve, the sweep of another replica at the pending deadline,
// and the Complete that finds its entry gone. It answers the uniform
// not-found and the record keeps its pending state.
func TestValkeyStoredAccountCompleteAfterReclaimAnswersNotFound(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := context.Background()
	flushTestDB(t, client)
	backend := valkeystore.NewWithMaxStoredBytes(client, clk, 1<<20)

	const amount uint64 = 4096
	fileID := bytes.Repeat([]byte{0x5A}, store.IDSize)
	res, err := backend.Reserve(ctx, store.Reservation{
		Views:  1,
		Expiry: 24 * time.Hour,
		Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: amount}},
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	// The upload is what lets Complete make the record ready: in that case the
	// script answers -3 and the caller re-scores the entry first.
	if err := backend.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
		t.Fatalf("mark uploaded: %v", err)
	}
	assertAccountMatchesIndex(ctx, t, client)

	// Another replica's sweep at the pending deadline. This call's clock is
	// still short of it, so the record stays physically alive with its bytes
	// already back: exactly the window the re-score runs in.
	other := &fakeClock{now: clk.Now().Add(store.PendingTTL)}
	if err := valkeystore.ReclaimStoredForTest(ctx, client, other); err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if got := storedCounterOf(ctx, t, client); got != 0 {
		t.Fatalf("counter = %d, want 0 after the reclaim", got)
	}

	err = backend.Complete(ctx, res.ID, res.CreatorToken, store.Completion{
		LookupHash: bytes.Repeat([]byte{0x66}, 32),
		ReadHash:   bytes.Repeat([]byte{0x77}, 32),
		Envelope:   []byte{0x01, 0x02},
	})
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("complete after the reclaim = %v, want ErrNotFound", err)
	}
	recKey := recordKey(res.ID)
	if got := recordField(ctx, t, client, recKey, "state"); got != "pending" {
		t.Fatalf("state = %q, want pending: the lost entry still grew the record's life", got)
	}
	if got := recordField(ctx, t, client, recKey, "completed"); got != "0" {
		t.Fatalf("completed = %q, want 0: the lost entry still wrote the record", got)
	}
	assertAccountMatchesIndex(ctx, t, client)
}

// TestValkeyStoredAccountCompleteResponseAfterReclaimAnswersNotFound is the
// same edge in the request flow, where the record always exists: the answered
// response lives until the request expiry, so it must find its entry too.
func TestValkeyStoredAccountCompleteResponseAfterReclaimAnswersNotFound(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := context.Background()
	flushTestDB(t, client)
	reqs := valkeystore.NewRequestsWithMaxStoredBytes(client, clk, 1<<20)

	const amount uint64 = 4096
	respond := bytes.Repeat([]byte{0x22}, store.TokenSize)
	respondHash := sha256.Sum256(respond)
	res, err := reqs.ReserveRequest(ctx)
	if err != nil {
		t.Fatalf("reserve request: %v", err)
	}
	if err := reqs.CompleteRequest(ctx, res.ID, res.CreatorToken, store.RequestCompletion{
		PK:          bytes.Repeat([]byte{0x42}, store.XWingPublicKeySize),
		ReadHash:    bytes.Repeat([]byte{0x11}, 32),
		RespondHash: respondHash[:],
		TTL:         24 * time.Hour,
	}); err != nil {
		t.Fatalf("complete request: %v", err)
	}
	fileID := bytes.Repeat([]byte{0x6B}, store.IDSize)
	files := []store.DeclaredFile{{FileID: fileID, PaddedSize: amount}}
	upload, err := reqs.ReserveResponse(ctx, res.ID, respond, files, 0, store.PendingTTL)
	if err != nil {
		t.Fatalf("reserve response: %v", err)
	}
	if err := reqs.MarkResponseFileUploaded(ctx, res.ID, upload.UploadToken, fileID); err != nil {
		t.Fatalf("mark response file: %v", err)
	}
	assertAccountMatchesIndex(ctx, t, client)

	other := &fakeClock{now: clk.Now().Add(store.PendingTTL)}
	if err := valkeystore.ReclaimStoredForTest(ctx, client, other); err != nil {
		t.Fatalf("reclaim: %v", err)
	}

	err = reqs.CompleteResponse(ctx, res.ID, upload.UploadToken, []byte{0x01, 0x02})
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("complete response after the reclaim = %v, want ErrNotFound", err)
	}
	key := "sb:{" + res.ID.String() + "}:q"
	if got := recordField(ctx, t, client, key, "state"); got != "responding" {
		t.Fatalf("state = %q, want responding: the lost entry still answered the response", got)
	}
	if got := recordField(ctx, t, client, key, "env"); got != "" {
		t.Fatal("the envelope was stored: the lost entry still wrote the record")
	}
	assertAccountMatchesIndex(ctx, t, client)
}

// TestValkeyStoredAccountRescoreAtTheSameDeadlineKeepsTheEntry pins the other
// side of the presence check: an entry that already sits at the record's
// expiry is present, not lost. A retried ready transition re-scores to the
// same deadline, and a script that answered by the number of changed scores
// (ZADD XX CH) would report it as gone and answer a wrong not-found.
func TestValkeyStoredAccountRescoreAtTheSameDeadlineKeepsTheEntry(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := context.Background()
	flushTestDB(t, client)
	backend := valkeystore.NewWithMaxStoredBytes(client, clk, 1<<20)

	const amount uint64 = 4096
	fileID := bytes.Repeat([]byte{0x5A}, store.IDSize)
	res, err := backend.Reserve(ctx, store.Reservation{
		Views:  1,
		Expiry: 24 * time.Hour,
		Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: amount}},
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := backend.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
		t.Fatalf("mark uploaded: %v", err)
	}
	// Complete moves the entry from the pending deadline to the expiry and
	// makes the record ready.
	if err := backend.Complete(ctx, res.ID, res.CreatorToken, store.Completion{
		LookupHash: bytes.Repeat([]byte{0x66}, 32),
		ReadHash:   bytes.Repeat([]byte{0x77}, 32),
		Envelope:   []byte{0x01, 0x02},
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}

	// The retry asks for the move the entry already had.
	if err := valkeystore.ExtendStoredForTest(ctx, client, recordKey(res.ID)); err != nil {
		t.Fatalf("extend a second time = %v, want nil: an entry at the record expiry is not lost", err)
	}
	if got := storedIndexSum(ctx, t, client); got != int64(amount) {
		t.Fatalf("index sum = %d, want %d", got, amount)
	}
	assertAccountMatchesIndex(ctx, t, client)
}
