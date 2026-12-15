// The moving deadline of declared files (§3.1, §4.3, §9): an upload in flight
// keeps its declaration alive, and one without uploads gives its bytes back
// after store.UploadIdleTTL.
//
// The account entry moves first and the record after it, as in every other
// transition that grows a record's life (§6.1): the entry is never due
// before the record is, so the cap can over-count for a moment and never
// under-count.

package valkeystore

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
)

// keepStoredSrc moves the deadline of an entry that still counts, and only
// later: a completion may have moved it to the record's expiry after the caller
// read the record, and pulling it back would free bytes the record holds. GT is
// in every server the store supports (Valkey, Redis 6.2+).
const keepStoredSrc = storedHelpersSrc + `
-- KEYS[1]=stored counter KEYS[2]=stored expiry index
-- ARGV: member deadlineMs
-- Returns 1 when the account holds the entry, 0 when it was gone.
if not redis.call('ZSCORE', storedIdx, ARGV[1]) then return 0 end
redis.call('ZADD', storedIdx, 'XX', 'GT', ARGV[2], ARGV[1])
return 1
`

// extendUploadSrc moves the pending deadline of a secret. It checks again what
// the caller read, so a record that completed, burned or expired in between is
// left alone.
const extendUploadSrc = `
-- KEYS[1]=record
-- ARGV: nowMs creatorHashHex fileIdB64 deadlineMs
-- Returns {} for ErrNotFound or {"<padded size>:<uploaded flag>", declared}.
local rec = KEYS[1]
local now = tonumber(ARGV[1])
local deadline = tonumber(ARGV[4])
local f = redis.call('HMGET', rec, 'state', 'ch', 'expiresAt', 'pendingUntil', 'f:' .. ARGV[3], 'bytes')
if f[1] ~= 'pending' and f[1] ~= 'ready' then return {} end
if f[2] ~= ARGV[2] or f[5] == false then return {} end
if now >= tonumber(f[3]) then return {} end
local committed = string.sub(f[5], -2) == ':1'
if f[1] == 'ready' then
  if committed then return {f[5], f[6]} end
  return {}
end
local pendingUntil = tonumber(f[4])
if now >= pendingUntil then return {} end
if not committed and deadline > pendingUntil then
  redis.call('HSET', rec, 'pendingUntil', tostring(deadline))
  redis.call('PEXPIRE', rec, deadline - now)
end
return {f[5], f[6]}
`

// extendResponseUploadSrc does the same for the reservation of a response. The
// record does not say when the reservation began, so the first call stores the
// deadline it found next to the upload token it belongs to (field uf), and a
// later reservation, which has another token, starts its own.
const extendResponseUploadSrc = `
-- KEYS[1]=request record
-- ARGV: nowMs uploadHashHex fileIdB64 deadlineMs first
-- Returns {} for ErrNotFound or {"<padded size>:<uploaded flag>", declared}.
local rec = KEYS[1]
local now = tonumber(ARGV[1])
local deadline = tonumber(ARGV[4])
local f = redis.call('HMGET', rec, 'state', 'uh', 'expiresAt', 'respondingUntil', 'f:' .. ARGV[3], 'bytes')
if f[1] ~= 'responding' and f[1] ~= 'answered' then return {} end
if f[2] ~= ARGV[2] or f[5] == false then return {} end
if now >= tonumber(f[3]) then return {} end
local committed = string.sub(f[5], -2) == ':1'
if f[1] == 'answered' then
  if committed then return {f[5], f[6]} end
  return {}
end
local respondingUntil = tonumber(f[4])
if now >= respondingUntil then return {} end
if not committed and deadline > respondingUntil then
  redis.call('HSET', rec, 'respondingUntil', tostring(deadline), 'uf', ARGV[2] .. ':' .. ARGV[5])
end
return {f[5], f[6]}
`

var (
	keepStoredScript           = luaScript("keepStored", keepStoredSrc)
	extendUploadScript         = luaScript("extendUpload", extendUploadSrc)
	extendResponseUploadScript = luaScript("extendResponseUpload", extendResponseUploadSrc)
)

// keepStored moves the account entry of a record to deadline, unless it is
// later already. An entry the reclaim freed is store.ErrNotFound: the record
// must not live on with its bytes outside the counter. A record
// written before the account carried members has nothing to move.
func keepStored(ctx context.Context, client valkey.Client, member string, deadline int64) error {
	if member == "" {
		return nil
	}
	n, err := keepStoredScript.Exec(ctx, client, storedKeys(), []string{member, strconv.FormatInt(deadline, 10)}).ToInt64()
	if err != nil {
		return fmt.Errorf("valkeystore: keep stored bytes: %w", err)
	}
	if n != 1 {
		return store.ErrNotFound
	}
	return nil
}

// ExtendUpload is PendingUpload for an upload that runs: it moves the pending
// deadline of the record and of its account entry (§9).
func (b *Backend) ExtendUpload(ctx context.Context, id store.ID, creatorToken []byte, fileID []byte) (store.PendingUpload, error) {
	up, err := b.PendingUpload(ctx, id, creatorToken, fileID)
	if err != nil || up.Committed {
		return up, err
	}
	key := recordKey(id)
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(key).Field("createdAt", "expiresAt", "sm").Build()).AsStrSlice()
	if err != nil {
		return store.PendingUpload{}, fmt.Errorf("valkeystore: extend upload: %w", err)
	}
	if len(res) < 3 || res[0] == "" {
		return store.PendingUpload{}, store.ErrNotFound
	}
	now := nowMs(b.clock)
	first := msTime(atoi64(res[0])).Add(store.UploadIdleTTL)
	deadline := store.ExtendedDeadline(msTime(now), first, msTime(atoi64(res[1]))).UnixMilli()
	if err := keepStored(ctx, b.client, res[2], deadline); err != nil {
		return store.PendingUpload{}, err
	}
	return extended(extendUploadScript.Exec(ctx, b.client, []string{key}, []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(creatorToken)),
		base64.RawURLEncoding.EncodeToString(fileID),
		strconv.FormatInt(deadline, 10),
	}))
}

// ExtendResponseUpload is PendingResponseUpload for an upload that runs: it
// moves the end of the reservation and of its account entry (§9).
func (b *requestBackend) ExtendResponseUpload(ctx context.Context, id store.ID, uploadToken []byte, fileID []byte) (store.PendingUpload, error) {
	up, err := b.PendingResponseUpload(ctx, id, uploadToken, fileID)
	if err != nil || up.Committed {
		return up, err
	}
	key := requestKey(id)
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(key).Field("respondingUntil", "expiresAt", "sm", "uf").Build()).AsStrSlice()
	if err != nil {
		return store.PendingUpload{}, fmt.Errorf("valkeystore: extend response upload: %w", err)
	}
	if len(res) < 4 || res[0] == "" {
		return store.PendingUpload{}, store.ErrNotFound
	}
	now := nowMs(b.clock)
	uploadHash := hashHex(hashToken(uploadToken))
	first := res[0]
	if token, at, ok := strings.Cut(res[3], ":"); ok && token == uploadHash {
		first = at
	}
	deadline := store.ExtendedDeadline(msTime(now), msTime(atoi64(first)), msTime(atoi64(res[1]))).UnixMilli()
	if err := keepStored(ctx, b.client, res[2], deadline); err != nil {
		return store.PendingUpload{}, err
	}
	return extended(extendResponseUploadScript.Exec(ctx, b.client, []string{key}, []string{
		strconv.FormatInt(now, 10),
		uploadHash,
		base64.RawURLEncoding.EncodeToString(fileID),
		strconv.FormatInt(deadline, 10),
		first,
	}))
}

// extended reads the reply of the two extend scripts.
func extended(res valkey.ValkeyResult) (store.PendingUpload, error) {
	arr, err := res.AsStrSlice()
	if err != nil {
		return store.PendingUpload{}, fmt.Errorf("valkeystore: extend upload: %w", err)
	}
	if len(arr) < 2 {
		return store.PendingUpload{}, store.ErrNotFound
	}
	return parsePendingUpload(arr[0], arr[1], true)
}
