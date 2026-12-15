//go:build integration

package valkeystore_test

// The stored-bytes account of §9 one script at a time: the crash
// paths of a split reserve, and the re-score that must never re-create an
// entry the reclaim already freed must be driven directly, because the store
// API always pairs an account script with the record it belongs to.

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
)

// storedCounterOf reads the account's counter; a missing key is 0.
func storedCounterOf(ctx context.Context, t *testing.T, client valkey.Client) int64 {
	t.Helper()
	n, err := client.Do(ctx, client.B().Get().Key(valkeystore.StoredCounterKeyForTest).Build()).AsInt64()
	if err != nil {
		if errors.Is(err, valkey.Nil) {
			return 0
		}
		t.Fatalf("read the stored counter: %v", err)
	}
	return n
}

// storedIndexSize reads how many entries the expiry index holds.
func storedIndexSize(ctx context.Context, t *testing.T, client valkey.Client) int64 {
	t.Helper()
	n, err := client.Do(ctx, client.B().Zcard().Key(valkeystore.StoredIndexKeyForTest).Build()).AsInt64()
	if err != nil {
		t.Fatalf("read the stored index: %v", err)
	}
	return n
}

// TestValkeyStoredAccountReserveWithoutRecordIsHealed reserves the bytes of a
// secret and never writes the record, which is what a crash between the two
// steps of Reserve leaves behind (§6.1). The entry must free itself at its
// deadline, and the next reservation must see the freed bytes.
func TestValkeyStoredAccountReserveWithoutRecordIsHealed(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := context.Background()
	if err := client.Do(ctx, client.B().Flushdb().Build()).Error(); err != nil {
		t.Fatalf("flushdb: %v", err)
	}

	const amount uint64 = 4096
	now := clk.Now().UnixMilli()
	deadline := clk.Now().Add(store.PendingTTL).UnixMilli()
	member := valkeystore.NewStoredMemberForTest("sb:{crashed}:s", amount)

	fits, err := valkeystore.ReserveStoredForTest(ctx, client, member, 0, deadline, now)
	if err != nil {
		t.Fatalf("reserve stored: %v", err)
	}
	if !fits {
		t.Fatal("reserve stored refused with the cap off")
	}
	if got := storedCounterOf(ctx, t, client); int64(amount) != got {
		t.Fatalf("counter = %d, want %d", got, amount)
	}
	if got := storedIndexSize(ctx, t, client); got != 1 {
		t.Fatalf("index size = %d, want 1", got)
	}

	// The record never appeared: the deadline is the only thing that gives
	// the bytes back.
	clk.Advance(store.PendingTTL + time.Second)
	backend := valkeystore.NewWithMaxStoredBytes(client, clk, 1)
	// A reservation of the whole cap: its own reclaim has to free the orphan
	// first, or the cap refuses it.
	if _, err := backend.Reserve(ctx, store.Reservation{Views: 1, Expiry: 24 * time.Hour}); err != nil {
		t.Fatalf("reserve after the crash: %v", err)
	}
	if got := storedCounterOf(ctx, t, client); got != 0 {
		t.Fatalf("counter = %d, want 0: the orphan entry was not healed", got)
	}
}

// TestValkeyStoredAccountRescoreAfterReclaimDoesNotRecreate pins that a
// re-score after the reclaim freed the entry writes nothing: re-creating the
// member would let the reclaim subtract bytes the counter never received, and
// the account would drop below the live records and below zero.
func TestValkeyStoredAccountRescoreAfterReclaimDoesNotRecreate(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := context.Background()
	if err := client.Do(ctx, client.B().Flushdb().Build()).Error(); err != nil {
		t.Fatalf("flushdb: %v", err)
	}

	const amount uint64 = 8192
	now := clk.Now().UnixMilli()
	member := valkeystore.NewStoredMemberForTest("sb:{gone}:s", amount)
	if fits, err := valkeystore.ReserveStoredForTest(ctx, client, member, 0, clk.Now().Add(time.Minute).UnixMilli(), now); err != nil || !fits {
		t.Fatalf("reserve stored: fits=%v err=%v", fits, err)
	}

	clk.Advance(2 * time.Minute)
	if err := valkeystore.ReclaimStoredForTest(ctx, client, clk); err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if got := storedCounterOf(ctx, t, client); got != 0 {
		t.Fatalf("counter = %d, want 0 after the reclaim", got)
	}

	// A late re-score of the record that has been reclaimed, as a skewed
	// clock used to do. The account reports the entry gone, which is what the
	// ready transition answers not found on.
	moved, err := valkeystore.RescoreStoredForTest(ctx, client, member, clk.Now().Add(24*time.Hour).UnixMilli())
	if err != nil {
		t.Fatalf("rescore: %v", err)
	}
	if moved {
		t.Fatal("rescore of a reclaimed entry reported the account still holds it")
	}
	if got := storedIndexSize(ctx, t, client); got != 0 {
		t.Fatalf("index size = %d, want 0: the re-score re-created the entry", got)
	}
	if got := storedCounterOf(ctx, t, client); got != 0 {
		t.Fatalf("counter = %d, want 0: the re-score counted bytes again", got)
	}

	// Releasing the entry that is gone subtracts nothing, so the counter can
	// never go negative, and the whole cap is still free.
	if err := valkeystore.ReleaseStoredForTest(ctx, client, member); err != nil {
		t.Fatalf("release: %v", err)
	}
	if got := storedCounterOf(ctx, t, client); got != 0 {
		t.Fatalf("counter = %d, want 0 after releasing a missing entry", got)
	}
	backend := valkeystore.NewWithMaxStoredBytes(client, clk, amount)
	if _, err := backend.Reserve(ctx, store.Reservation{Views: 1, Expiry: 24 * time.Hour}); err != nil {
		t.Fatalf("reserve of the whole cap: %v", err)
	}
}

// TestValkeyStoredAccountRefusalCountsNothing pins the refusal: a reserve over
// the cap writes neither the counter nor the index, so the bytes of the
// refused reservation are not held at all.
func TestValkeyStoredAccountRefusalCountsNothing(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := context.Background()
	if err := client.Do(ctx, client.B().Flushdb().Build()).Error(); err != nil {
		t.Fatalf("flushdb: %v", err)
	}

	const capBytes uint64 = 4096
	now := clk.Now().UnixMilli()
	deadline := clk.Now().Add(time.Hour).UnixMilli()
	first := valkeystore.NewStoredMemberForTest("sb:{one}:s", capBytes)
	if fits, err := valkeystore.ReserveStoredForTest(ctx, client, first, capBytes, deadline, now); err != nil || !fits {
		t.Fatalf("reserve stored: fits=%v err=%v", fits, err)
	}

	second := valkeystore.NewStoredMemberForTest("sb:{two}:s", 1)
	fits, err := valkeystore.ReserveStoredForTest(ctx, client, second, capBytes, deadline, now)
	if err != nil {
		t.Fatalf("reserve stored: %v", err)
	}
	if fits {
		t.Fatal("a reservation over the cap was counted")
	}
	if got := storedCounterOf(ctx, t, client); int64(capBytes) != got {
		t.Fatalf("counter = %d, want %d: the refusal changed it", got, capBytes)
	}
	if got := storedIndexSize(ctx, t, client); got != 1 {
		t.Fatalf("index size = %d, want 1: the refusal added an entry", got)
	}
}

// TestValkeyStoredAccountUniqueMembers pins that two reservations of one record
// get their own account entry: a refused reservation must never free the entry
// of the reservation that won (§9).
func TestValkeyStoredAccountUniqueMembers(t *testing.T) {
	recKey := "sb:{same}:q"
	first := valkeystore.NewStoredMemberForTest(recKey, 4096)
	second := valkeystore.NewStoredMemberForTest(recKey, 4096)
	if first == second {
		t.Fatalf("two reservations of one record share the member %q", first)
	}
}

// TestValkeyKeepStoredOnlyMovesLater: the renewal of an upload can reach the
// account after the completion moved the entry to the record's expiry. Pulling
// it back would give away bytes the record still holds.
func TestValkeyKeepStoredOnlyMovesLater(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := t.Context()
	if err := client.Do(ctx, client.B().Flushdb().Build()).Error(); err != nil {
		t.Fatalf("flushdb: %v", err)
	}
	now := clk.Now()
	member := valkeystore.NewStoredMemberForTest("sb:{kept}:s", 4096)
	if _, err := valkeystore.ReserveStoredForTest(ctx, client, member, 0, now.Add(2*time.Minute).UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatalf("reserve stored: %v", err)
	}
	deadline := func() time.Time {
		t.Helper()
		score, err := client.Do(ctx, client.B().Zscore().Key(valkeystore.StoredIndexKeyForTest).Member(member).Build()).AsFloat64()
		if err != nil {
			t.Fatalf("zscore: %v", err)
		}
		return time.UnixMilli(int64(score))
	}
	for _, step := range []struct{ to, want time.Duration }{
		{5 * time.Minute, 5 * time.Minute},
		{24 * time.Hour, 24 * time.Hour},
		{6 * time.Minute, 24 * time.Hour},
	} {
		if err := valkeystore.KeepStoredForTest(ctx, client, member, now.Add(step.to).UnixMilli()); err != nil {
			t.Fatalf("keep to %s: %v", step.to, err)
		}
		if got := deadline().Sub(now).Round(time.Second); got != step.want {
			t.Fatalf("deadline after keep to %s = %s, want %s", step.to, got, step.want)
		}
	}
	if err := valkeystore.KeepStoredForTest(ctx, client, valkeystore.NewStoredMemberForTest("sb:{gone}:s", 1), now.UnixMilli()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("keep of an entry that is gone: %v, want ErrNotFound", err)
	}
}

// leavingClient cancels the caller's context before the script call number
// leaveAt, like a client that closes the connection halfway through a request.
type leavingClient struct {
	valkey.Client
	cancel  context.CancelFunc
	leaveAt int
	scripts int
}

func (c *leavingClient) Do(ctx context.Context, cmd valkey.Completed) valkey.ValkeyResult {
	if cmds := cmd.Commands(); len(cmds) > 0 && strings.HasPrefix(cmds[0], "EVAL") {
		c.scripts++
		if c.scripts == c.leaveAt {
			c.cancel()
		}
	}
	return c.Client.Do(ctx, cmd)
}

// TestValkeyRespondAbandonedGivesBytesBack checks that a sender who leaves
// between the account and the record leaves no bytes counted: the entry would
// otherwise stay until the request expires, up to a month later, and a client
// that repeats it would fill the account with nothing stored.
func TestValkeyRespondAbandonedGivesBytesBack(t *testing.T) {
	client, _, clk := newTestValkey(t)
	reqs := valkeystore.NewRequests(client, clk)
	envelope := bytes.Repeat([]byte{0x01}, 1000)

	// Load the scripts, so each one is a single call below.
	warm := completeRequest(t.Context(), t, reqs, newRequest(t.Context(), t, reqs))
	if err := reqs.Respond(t.Context(), warm.id, warm.respond, envelope); err != nil {
		t.Fatalf("respond: %v", err)
	}
	before := storedCounterOf(t.Context(), t, client)

	for leaveAt := 1; leaveAt <= 2; leaveAt++ {
		rec := completeRequest(t.Context(), t, reqs, newRequest(t.Context(), t, reqs))
		ctx, cancel := context.WithCancel(t.Context())
		leaving := valkeystore.NewRequests(&leavingClient{Client: client, cancel: cancel, leaveAt: leaveAt}, clk)
		if err := leaving.Respond(ctx, rec.id, rec.respond, envelope); err == nil {
			t.Fatalf("respond with the sender gone at script %d succeeded", leaveAt)
		}
		if got := storedCounterOf(t.Context(), t, client); got != before {
			t.Fatalf("sender gone at script %d: counter = %d, want %d", leaveAt, got, before)
		}
		// The request is still open for the sender who comes back.
		if err := reqs.Respond(t.Context(), rec.id, rec.respond, envelope); err != nil {
			t.Fatalf("respond again: %v", err)
		}
		if _, err := reqs.ReadResponse(t.Context(), rec.id, rec.read); err != nil {
			t.Fatalf("read response: %v", err)
		}
	}
}
