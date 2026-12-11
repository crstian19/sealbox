// The stored-bytes account (§9 SEALBOX_MAX_STORED_BYTES) on Valkey: one
// counter and one expiry index under their own hash tag, moved by single-slot
// scripts (§6.1). A record script never touches them, so every script of the
// store lands in one cluster slot.
//
// This file belongs to the valkeystore package.

package valkeystore

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
)

// storedCounterKey and storedIndexKey are the global account of declared
// padded bytes (§9): one counter and one sorted set of
// "<record key>:<reservation token>:<declared bytes>" scored by the moment the
// record dies. They share the {stored} hash tag, so every script of the
// account is single-slot; a record lives under its own tag and never shares a
// script with the account.
const (
	storedCounterKey = "sb:{stored}:n"
	storedIndexKey   = "sb:{stored}:x"
)

// storedKeys is the KEYS list of every stored-account script.
func storedKeys() []string { return []string{storedCounterKey, storedIndexKey} }

// newStoredMember builds the account member of one reservation: its record
// key, a token unique to this reservation and the declared bytes. The token
// keeps two reservations of one record from sharing an entry (a response
// reservation that still lives and the next one), and the trailing amount is
// what the reclaim reads back without a second lookup. The member names no
// secret beyond the id its record key already carries (§9).
func newStoredMember(recKey string, amount uint64) string {
	return recKey + ":" + hex.EncodeToString(randomBytes(8)) + ":" + strconv.FormatUint(amount, 10)
}

// reserveStored counts the bytes of one reservation before its record exists,
// and reports whether they fit the cap. A refusal counts nothing (§9).
func reserveStored(ctx context.Context, client valkey.Client, member string, capBytes uint64, deadline, now int64) (bool, error) {
	args := []string{
		strconv.FormatInt(now, 10),
		strconv.FormatUint(capBytes, 10),
		member,
		strconv.FormatInt(deadline, 10),
	}
	n, err := reserveStoredScript.Exec(ctx, client, storedKeys(), args).ToInt64()
	if err != nil {
		return false, fmt.Errorf("valkeystore: reserve stored bytes: %w", err)
	}
	return n == 1, nil
}

// releaseStored gives the bytes of one reservation back to the account. The
// record script that deleted the record reports the member, because it cannot
// touch the {stored} slot itself (§6.1). A member that is already gone
// subtracts nothing, so the paths that free the same reservation twice are
// safe.
func releaseStored(ctx context.Context, client valkey.Client, member string) error {
	if member == "" {
		return nil
	}
	if _, err := releaseStoredScript.Exec(ctx, client, storedKeys(), []string{member}).ToInt64(); err != nil {
		return fmt.Errorf("valkeystore: release stored bytes: %w", err)
	}
	return nil
}

// rescoreStored moves the account entry of a live reservation to the moment
// its record now dies (§6.1), and reports whether the account still held it.
// The script checks the entry before it writes: an entry of a reservation
// whose bytes the reclaim already gave back is never re-created, because a
// member without its bytes would let the reclaim subtract them a second time,
// and the caller must not grow the record's life either.
func rescoreStored(ctx context.Context, client valkey.Client, member string, deadline int64) (bool, error) {
	if member == "" {
		return false, nil
	}
	args := []string{member, strconv.FormatInt(deadline, 10)}
	n, err := rescoreStoredScript.Exec(ctx, client, storedKeys(), args).ToInt64()
	if err != nil {
		return false, fmt.Errorf("valkeystore: rescore stored bytes: %w", err)
	}
	if n == 1 {
		return true, nil
	}
	// A member that carries no bytes is never counted, so the account has
	// nothing to move and the transition loses nothing.
	return storedMemberAmount(member) == 0, nil
}

// storedMemberAmount reads the declared bytes back from an account member. It
// is always the last field: <record key>:<reservation token>:<declared bytes>.
func storedMemberAmount(member string) uint64 {
	sep := strings.LastIndexByte(member, ':')
	if sep < 0 {
		return 0
	}
	return parseUint64(member[sep+1:])
}

// extendStored moves the account entry of the record a record script is about
// to make ready to that record's expiry. It runs after the script answered
// scriptNeedsIndex and before the caller runs it again, so the entry is never
// at an earlier deadline than the record's death: an earlier one would give
// the bytes back while the record still holds them, and the cap would
// under-count (§6.1, §9).
//
// An entry the reclaim already freed answers store.ErrNotFound: those bytes
// are back in the counter, so the record cannot grow its life with them
// outside it. The caller returns the uniform not-found without running its
// script again, which only happens at the deadline edge, where the
// reservation has lapsed anyway.
func extendStored(ctx context.Context, client valkey.Client, recKey string) error {
	res, err := client.Do(ctx, client.B().Hmget().Key(recKey).Field("sm", "expiresAt").Build()).AsStrSlice()
	if err != nil {
		return fmt.Errorf("valkeystore: extend stored bytes: %w", err)
	}
	if len(res) < 2 || res[1] == "" {
		return store.ErrNotFound
	}
	if res[0] == "" {
		// A record written before the account carried members holds none, and
		// the entry it may still have cannot be named: moving nothing keeps
		// the ready transition working, and the reclaim frees its entry at
		// the deadline it already had.
		return nil
	}
	moved, err := rescoreStored(ctx, client, res[0], atoi64(res[1]))
	if err != nil {
		return err
	}
	if !moved {
		return store.ErrNotFound
	}
	return nil
}

// scriptNeedsIndex is what a record script returns when it would grow the
// record's life and the caller has not moved the account entry yet (§6.1).
const scriptNeedsIndex int64 = -3

// indexReadyArg is the last ARGV of the scripts that may make a record ready:
// "1" once the caller has moved the account entry to the record's expiry.
func indexReadyArg(ready bool) string {
	if ready {
		return "1"
	}
	return "0"
}

// maxReclaimBatches bounds one reclaim: the script frees at most 500 entries
// per call, so a sweep frees at most 250 000 records' bytes before it returns
// and the next sweep continues. Each call stays short, so a large expiry burst
// never blocks the server inside one script.
const maxReclaimBatches = 500

// reclaimStoredBytes runs the reclaim script until it finds nothing due.
func reclaimStoredBytes(ctx context.Context, client valkey.Client, clock store.Clock) error {
	args := []string{strconv.FormatInt(nowMs(clock), 10)}
	for range maxReclaimBatches {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := reclaimStoredScript.Exec(ctx, client, storedKeys(), args).ToInt64()
		if err != nil {
			return fmt.Errorf("valkeystore: reclaim stored bytes: %w", err)
		}
		if n == 0 {
			return nil
		}
	}
	return nil
}

// releaseOrphanSecret gives back the bytes of a reservation whose record script
// failed. A lost reply can still have written the record, so it asks first, and
// keeps the entry when it cannot tell: releasing the bytes of a record that
// exists would leave the account below what the store holds, which nothing
// repairs (§9). A kept entry returns its bytes at its deadline.
func releaseOrphanSecret(ctx context.Context, client valkey.Client, recKey, member string) {
	exists, err := client.Do(ctx, client.B().Exists().Key(recKey).Build()).ToInt64()
	if err != nil || exists > 0 {
		return
	}
	_ = releaseStored(ctx, client, member)
}

// releaseOrphanResponse does the same for a response reservation, whose record
// already exists: the upload token hash it stores tells whether this call's
// reservation landed.
func releaseOrphanResponse(ctx context.Context, client valkey.Client, recKey, uploadHash, member string) {
	attached, err := client.Do(ctx, client.B().Hget().Key(recKey).Field("uh").Build()).ToString()
	switch {
	case err == nil && subtle.ConstantTimeCompare([]byte(attached), []byte(uploadHash)) == 1:
		// This call's reservation landed: its bytes stay counted.
		return
	case err == nil:
		// Another reservation holds the record; ours did not land.
	case errors.Is(err, valkey.Nil):
		// No upload token at all: the record holds no reservation.
	default:
		// Unknown: keep the entry, its deadline returns the bytes.
		return
	}
	_ = releaseStored(ctx, client, member)
}
