// Request-a-secret storage on Valkey (§4, §6.1).
//
// Every request lives under one hash tag, so the hash tag keeps it in the
// same slot as the other keys of the id on Valkey / Redis Cluster:
//
//	sb:{<id>}:q          the request record
//	sb:{<id>}:qg:<hash>  one response file grant
//	sb:{<id>}:qgi        the set of grant hashes of the request
//	sb:{<id>}:qt         the request tombstone, alive while a grant is
//	sb:{<id>}:ql         the files of lapsed response reservations, with the
//	                     moment the janitor may delete their blobs (§6.2)
//
// Record fields (the protocol spec §6.1):
//
//	state            pending | open | responding | answered
//	ch               H(creator_token), hex
//	rh               H(read_token), hex
//	ph               H(respond_token), hex
//	uh               H(response_upload_token), hex, while responding
//	pk               X-Wing public key, base64url
//	env              response envelope, base64url
//	createdAt        epoch ms
//	pendingUntil     epoch ms
//	expiresAt        epoch ms
//	respondingUntil  epoch ms, the window of the response reservation
//	fileCount        declared response files
//	uploadedCount    how many of them have a blob
//	fileOrder        comma-separated declared file ids (base64url)
//	f:<file-id>      "<padded size>:<0|1>", the declared size and upload flag
//
// Token comparisons in the scripts compare token hashes, as the secret
// scripts do: the hashes are of 256-bit random values, so a timing leak
// reveals nothing.

package valkeystore

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
)

// requestBackend implements store.RequestStore on Valkey.
type requestBackend struct {
	client valkey.Client
	clock  store.Clock
	// maxStoredBytes caps the instance-wide account of declared padded bytes
	// (§9 SEALBOX_MAX_STORED_BYTES). 0 turns the cap off.
	maxStoredBytes uint64
}

// NewRequests returns a Valkey-backed request store with the stored-bytes cap
// off (§4). It shares the client and clock with the secrets backend in
// production.
func NewRequests(client valkey.Client, clock store.Clock) store.RequestStore {
	return &requestBackend{client: client, clock: clock}
}

// NewRequestsWithMaxStoredBytes returns a Valkey-backed request store that
// refuses a response reservation that would push the instance-wide account of
// declared padded bytes over limit (§9). A limit of 0 turns the cap off. The
// counter lives in Valkey, so the secrets backend of the same instance shares
// it without passing anything between them.
func NewRequestsWithMaxStoredBytes(client valkey.Client, clock store.Clock, limit uint64) store.RequestStore {
	return &requestBackend{client: client, clock: clock, maxStoredBytes: limit}
}

// requestKey is the record key (§6.1): the hash tag {<id>} keeps every key
// of one id in the same cluster slot.
func requestKey(id store.ID) string { return "sb:{" + id.String() + "}:q" }

// requestTombstoneKey is the tombstone that keeps response blobs alive while
// their download grants live (§6.2).
func requestTombstoneKey(id store.ID) string { return "sb:{" + id.String() + "}:qt" }

// requestGrantIndexKey is the set of outstanding grant hashes of a request.
func requestGrantIndexKey(id store.ID) string { return "sb:{" + id.String() + "}:qgi" }

// requestFileGrantKey is one response file grant.
func requestFileGrantKey(id store.ID, grantHash string) string {
	return "sb:{" + id.String() + "}:qg:" + grantHash
}

// requestLapsedKey is the hash of the file ids a lapsed response reservation
// declared: field = file id (base64url), value = the epoch ms from which the
// janitor may delete that blob (§6.2).
func requestLapsedKey(id store.ID) string { return "sb:{" + id.String() + "}:ql" }

// lapseArgs returns the two trailing arguments of every script that prepends
// the lapse prelude: the grace window a lapsed reservation's blobs stay
// protected and the hold window the lapsed hash lives, in milliseconds.
func lapseArgs() []string {
	return []string{
		strconv.FormatInt(store.LapseGrace.Milliseconds(), 10),
		strconv.FormatInt((store.LapseGrace + store.LapseHold).Milliseconds(), 10),
	}
}

// hashHexEq compares a stored hex hash with the SHA-256 of raw bytes in
// constant time.
func hashHexEq(stored string, raw []byte) bool {
	h := sha256.Sum256(raw)
	return subtle.ConstantTimeCompare([]byte(stored), []byte(hex.EncodeToString(h[:]))) == 1
}

// ReserveRequest creates a pending record (§4.2). Only the creator token hash
// is stored; the token is returned once.
func (b *requestBackend) ReserveRequest(ctx context.Context) (store.RequestReserved, error) {
	if err := ctx.Err(); err != nil {
		return store.RequestReserved{}, err
	}
	id := randomBytes(store.IDSize)
	creator := randomBytes(store.TokenSize)

	now := nowMs(b.clock)
	keys := []string{requestKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		strconv.FormatInt(store.PendingTTL.Milliseconds(), 10),
		hashHex(hashToken(creator)),
	}

	res, err := reserveRequestScript.Exec(ctx, b.client, keys, args).ToInt64()
	if err != nil {
		return store.RequestReserved{}, fmt.Errorf("valkeystore: reserve request: %w", err)
	}
	if res == scriptNearlyFull {
		return store.RequestReserved{}, store.ErrFull
	}
	if res != 1 {
		return store.RequestReserved{}, store.ErrNotFound
	}
	return store.RequestReserved{ID: id, CreatorToken: creator}, nil
}

// CompleteRequest turns a pending record open (§4.2).
func (b *requestBackend) CompleteRequest(ctx context.Context, id store.ID, creatorToken []byte, c store.RequestCompletion) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize {
		return store.ErrNotFound
	}
	if err := store.ValidateRequestCompletion(c); err != nil {
		return err
	}

	now := nowMs(b.clock)
	keys := []string{requestKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(creatorToken)),
		base64.RawURLEncoding.EncodeToString(c.PK),
		hex.EncodeToString(c.ReadHash),
		hex.EncodeToString(c.RespondHash),
		strconv.FormatInt(c.TTL.Milliseconds(), 10),
	}

	res, err := completeRequestScript.Exec(ctx, b.client, keys, args).ToInt64()
	if err != nil {
		return fmt.Errorf("valkeystore: complete request: %w", err)
	}
	if res != 1 {
		return store.ErrNotFound
	}
	return nil
}

// RequestKey returns the public key for the respond token while open (§4.2).
// It is a single-key read, so no script is needed.
func (b *requestBackend) RequestKey(ctx context.Context, id store.ID, respondToken []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(id) != store.IDSize {
		return nil, store.ErrNotFound
	}

	now := nowMs(b.clock)
	keys := []string{requestKey(id), requestLapsedKey(id)}
	args := append([]string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(respondToken)),
	}, lapseArgs()...)
	arr, err := requestKeyScript.Exec(ctx, b.client, keys, args).AsStrSlice()
	if err != nil {
		return nil, fmt.Errorf("valkeystore: request key: %w", err)
	}
	if len(arr) < 2 {
		return nil, store.ErrNotFound
	}
	// The last slot is what a lapse gave back to the account (§9); a failed
	// release leaves the bytes counted until their deadline.
	_ = releaseStored(ctx, b.client, arr[1])
	if arr[0] == "" {
		return nil, store.ErrNotFound
	}
	pk, err := base64.RawURLEncoding.DecodeString(arr[0])
	if err != nil {
		return nil, fmt.Errorf("valkeystore: request key: decode pk: %w", err)
	}
	return pk, nil
}

// Respond stores a text-only response and turns the record answered (§4.3).
// The check-and-write is one Lua script, so exactly one responder wins.
func (b *requestBackend) Respond(ctx context.Context, id store.ID, respondToken []byte, envelope []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize {
		return store.ErrNotFound
	}
	if len(envelope) == 0 {
		return store.ErrInvalidf("envelope is empty")
	}

	now := nowMs(b.clock)
	recKey := requestKey(id)

	// Global account (§9): the envelope is counted before the record changes,
	// until the request expires. An unknown id has no deadline, and gets a short
	// one so that both cost the same calls; the refusal below releases it.
	deadline := now + store.PendingTTL.Milliseconds()
	expiry, err := b.client.Do(ctx, b.client.B().Hget().Key(recKey).Field("expiresAt").Build()).ToString()
	if err != nil && !errors.Is(err, valkey.Nil) {
		return fmt.Errorf("valkeystore: respond request: %w", err)
	}
	if ms := atoi64(expiry); ms > now {
		deadline = ms
	}
	member := newStoredMember(recKey, uint64(len(envelope)))
	fits, err := reserveStored(ctx, b.client, member, b.maxStoredBytes, deadline, now)
	if err != nil {
		releaseOrphan(ctx, b.client, recKey, member)
		return fmt.Errorf("valkeystore: respond request: %w", err)
	}
	if !fits {
		return store.ErrStoredBytesFull
	}

	keys := []string{recKey, requestLapsedKey(id)}
	args := append([]string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(respondToken)),
		base64.RawURLEncoding.EncodeToString(envelope),
		member,
	}, lapseArgs()...)

	arr, err := respondRequestScript.Exec(ctx, b.client, keys, args).AsStrSlice()
	if err != nil {
		releaseOrphan(ctx, b.client, recKey, member)
		return fmt.Errorf("valkeystore: respond request: %w", err)
	}
	if len(arr) < 2 {
		_ = releaseStored(ctx, b.client, member)
		return store.ErrNotFound
	}
	// A lapse in this call gives its reservation's bytes back (§9).
	_ = releaseStored(ctx, b.client, arr[1])
	if arr[0] != "1" {
		_ = releaseStored(ctx, b.client, member)
		if atoi64(arr[0]) == scriptNearlyFull {
			return store.ErrFull
		}
		return store.ErrNotFound
	}
	return nil
}

// ReserveResponse claims the response for one sender (§4.3) and returns the
// upload token of the reservation. One Lua script makes it the first write:
// a second reservation while the first lives gets ErrNotFound.
func (b *requestBackend) ReserveResponse(ctx context.Context, id store.ID, respondToken []byte, files []store.DeclaredFile, envelopeBytes uint64, window time.Duration) (store.ResponseReserved, error) {
	if err := ctx.Err(); err != nil {
		return store.ResponseReserved{}, err
	}
	if len(id) != store.IDSize {
		return store.ResponseReserved{}, store.ErrNotFound
	}
	if window <= 0 {
		return store.ResponseReserved{}, store.ErrInvalidf("response window out of range")
	}
	if err := store.ValidateResponseFiles(files); err != nil {
		return store.ResponseReserved{}, err
	}
	upload := randomBytes(store.TokenSize)

	now := nowMs(b.clock)
	order := make([]string, 0, len(files))
	declared := envelopeBytes
	recKey := requestKey(id)
	keys := []string{recKey, requestLapsedKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(respondToken)),
		strconv.FormatInt(window.Milliseconds(), 10),
		hashHex(hashToken(upload)),
		strconv.Itoa(len(files)),
	}
	// The file order placeholder is filled below, once every id is known.
	args = append(args, "")
	for _, f := range files {
		fid := base64.RawURLEncoding.EncodeToString(f.FileID)
		order = append(order, fid)
		args = append(args, fid, strconv.FormatUint(f.PaddedSize, 10))
		declared += f.PaddedSize
	}
	args[5] = strings.Join(order, ",")

	// Global account (§9): the files and the room for the envelope are counted
	// before the request changes, held until the reservation lapses or completes, and the lapse
	// arguments stay last. The member is unique to this reservation so a
	// refused one can never free the entry of the reservation that won.
	member := newStoredMember(recKey, declared)
	args = append(args, strconv.FormatUint(declared, 10), member)
	args = append(args, lapseArgs()...)

	windowDeadline := now + window.Milliseconds()
	fits, err := reserveStored(ctx, b.client, member, b.maxStoredBytes, windowDeadline, now)
	if err != nil {
		return store.ResponseReserved{}, fmt.Errorf("valkeystore: reserve response: %w", err)
	}
	if !fits {
		return store.ResponseReserved{}, store.ErrStoredBytesFull
	}

	arr, err := reserveResponseScript.Exec(ctx, b.client, keys, args).AsStrSlice()
	if err != nil {
		releaseOrphan(ctx, b.client, recKey, member)
		return store.ResponseReserved{}, fmt.Errorf("valkeystore: reserve response: %w", err)
	}
	if len(arr) < 2 {
		_ = releaseStored(ctx, b.client, member)
		return store.ResponseReserved{}, store.ErrNotFound
	}
	// A lapse in this call gives the previous reservation's bytes back (§9).
	_ = releaseStored(ctx, b.client, arr[1])
	endMs := atoi64(arr[0])
	if endMs == scriptNearlyFull {
		_ = releaseStored(ctx, b.client, member)
		return store.ResponseReserved{}, store.ErrFull
	}
	if endMs == 0 {
		// The request refused the reservation: give its bytes back now.
		_ = releaseStored(ctx, b.client, member)
		return store.ResponseReserved{}, store.ErrNotFound
	}
	if endMs != windowDeadline {
		// The request expires before the window closes, so the reservation dies
		// earlier than the entry was told. Moving it to the real death only
		// shortens the time the account holds the bytes, never the record's
		// life (§9). The reservation was counted a moment ago, so a missing
		// entry is a reclaim at the edge: there is nothing left to move.
		_, _ = rescoreStored(ctx, b.client, member, endMs)
	}
	return store.ResponseReserved{
		UploadToken: upload,
		ExpiresAt:   msTime(endMs),
	}, nil
}

// ResponseMeta returns the declared padded sizes for the read token once the
// response is complete (§4.3). It never burns and never returns the envelope.
func (b *requestBackend) ResponseMeta(ctx context.Context, id store.ID, readToken []byte) (store.ResponseMeta, error) {
	if err := ctx.Err(); err != nil {
		return store.ResponseMeta{}, err
	}
	if len(id) != store.IDSize {
		return store.ResponseMeta{}, store.ErrNotFound
	}
	now := nowMs(b.clock)
	key := requestKey(id)
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(key).Field(
		"state", "rh", "expiresAt", "fileOrder",
	).Build()).AsStrSlice()
	if err != nil {
		return store.ResponseMeta{}, fmt.Errorf("valkeystore: response meta: %w", err)
	}
	if len(res) < 4 || res[0] == "" {
		return store.ResponseMeta{}, store.ErrNotFound
	}
	if now >= atoi64(res[2]) {
		return store.ResponseMeta{}, store.ErrNotFound
	}
	if res[0] != string(store.RequestStateAnswered) {
		return store.ResponseMeta{}, store.ErrNotFound
	}
	if !hashHexEq(res[1], readToken) {
		return store.ResponseMeta{}, store.ErrNotFound
	}
	order := parseFileOrder(res[3])
	meta := store.ResponseMeta{ExpiresAt: msTime(atoi64(res[2]))}
	for _, fidB64 := range order {
		val, err := b.client.Do(ctx, b.client.B().Hget().Key(key).Field("f:"+fidB64).Build()).ToString()
		if err != nil {
			if errors.Is(err, valkey.Nil) {
				return store.ResponseMeta{}, store.ErrNotFound
			}
			return store.ResponseMeta{}, fmt.Errorf("valkeystore: response meta: %w", err)
		}
		sizeText, _, found := strings.Cut(val, ":")
		if !found {
			return store.ResponseMeta{}, store.ErrNotFound
		}
		fid, err := base64.RawURLEncoding.DecodeString(fidB64)
		if err != nil || len(fid) != store.IDSize {
			return store.ResponseMeta{}, store.ErrNotFound
		}
		meta.Files = append(meta.Files, store.MetaFile{
			FileID:     fid,
			PaddedSize: parseUint64(sizeText),
		})
	}
	return meta, nil
}

// PendingResponseUpload returns what the sender declared for one response file
// and whether its blob is committed (§4.3). Single-key read: no script.
func (b *requestBackend) PendingResponseUpload(ctx context.Context, id store.ID, uploadToken []byte, fileID []byte) (store.PendingUpload, error) {
	if err := ctx.Err(); err != nil {
		return store.PendingUpload{}, err
	}
	if len(id) != store.IDSize || len(fileID) != store.IDSize {
		return store.PendingUpload{}, store.ErrNotFound
	}
	now := nowMs(b.clock)
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(requestKey(id)).Field(
		"state", "uh", "respondingUntil", "expiresAt", "f:"+base64.RawURLEncoding.EncodeToString(fileID), "bytes",
	).Build()).AsStrSlice()
	if err != nil {
		return store.PendingUpload{}, fmt.Errorf("valkeystore: pending response upload: %w", err)
	}
	if len(res) < 6 || now >= atoi64(res[3]) || !hashHexEq(res[1], uploadToken) {
		return store.PendingUpload{}, store.ErrNotFound
	}
	responding := res[0] == string(store.RequestStateResponding)
	if responding && now >= atoi64(res[2]) {
		return store.PendingUpload{}, store.ErrNotFound
	}
	return parsePendingUpload(res[4], res[5], responding)
}

// MarkResponseFileUploaded marks one declared response file uploaded (§4.3).
func (b *requestBackend) MarkResponseFileUploaded(ctx context.Context, id store.ID, uploadToken []byte, fileID []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize || len(fileID) != store.IDSize {
		return store.ErrNotFound
	}
	now := nowMs(b.clock)
	keys := []string{requestKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(uploadToken)),
		base64.RawURLEncoding.EncodeToString(fileID),
	}
	res, err := markResponseUploadedScript.Exec(ctx, b.client, keys, args).ToInt64()
	if err != nil {
		return fmt.Errorf("valkeystore: mark response file: %w", err)
	}
	if res != 1 {
		return store.ErrNotFound
	}
	return nil
}

// CompleteResponse stores the response envelope and turns the record answered
// (§4.3), only when every declared file is uploaded.
func (b *requestBackend) CompleteResponse(ctx context.Context, id store.ID, uploadToken []byte, envelope []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize {
		return store.ErrNotFound
	}
	if len(envelope) == 0 {
		return store.ErrInvalidf("envelope is empty")
	}
	now := nowMs(b.clock)
	recKey := requestKey(id)
	keys := []string{recKey}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(uploadToken)),
		base64.RawURLEncoding.EncodeToString(envelope),
		"0", // the ready flag: "1" once the account entry has moved
	}

	// An answered response lives until the request expiry, which is later than
	// the reservation window, so the account entry moves first (§6.1, §9).
	for indexReady := false; ; {
		args[len(args)-1] = indexReadyArg(indexReady)
		res, err := completeResponseScript.Exec(ctx, b.client, keys, args).ToInt64()
		if err != nil {
			return fmt.Errorf("valkeystore: complete response: %w", err)
		}
		switch {
		case res == 1:
			return nil
		case res == scriptNeedsIndex && !indexReady:
			if err := extendStored(ctx, b.client, recKey); err != nil {
				return fmt.Errorf("valkeystore: complete response: %w", err)
			}
			indexReady = true
		case res == scriptNearlyFull:
			return store.ErrFull
		default:
			return store.ErrNotFound
		}
	}
}

// ReadResponse returns the envelope, mints one download grant per declared
// file and deletes the record (§4.3, one view) in one Lua script, so two
// concurrent readers cannot both win and the grants exist before the record
// disappears.
func (b *requestBackend) ReadResponse(ctx context.Context, id store.ID, readToken []byte) (store.ResponseRead, error) {
	if err := ctx.Err(); err != nil {
		return store.ResponseRead{}, err
	}
	if len(id) != store.IDSize {
		return store.ResponseRead{}, store.ErrNotFound
	}

	now := nowMs(b.clock)
	recKey := requestKey(id)
	// The file order and the expiry are read first so the script receives
	// every grant key through KEYS, never building a key name itself.
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(recKey).Field(
		"expiresAt", "fileOrder", "rh",
	).Build()).AsStrSlice()
	if err != nil {
		return store.ResponseRead{}, fmt.Errorf("valkeystore: read response: %w", err)
	}
	if len(res) < 3 {
		return store.ResponseRead{}, store.ErrNotFound
	}
	expiresAt := atoi64(res[0])
	if expiresAt <= now {
		return store.ResponseRead{}, store.ErrNotFound
	}
	order := parseFileOrder(res[1])

	grantExpiry := now + store.GrantTTL.Milliseconds()
	if expiresAt < grantExpiry {
		grantExpiry = expiresAt
	}

	// Draw every raw grant token before the script: a random failure must
	// not spend the single view.
	type grantKey struct {
		hash  string
		file  string
		raw   []byte
		fileB []byte
	}
	grantKeys := make([]grantKey, 0, len(order))
	keys := []string{recKey, requestTombstoneKey(id), requestGrantIndexKey(id)}
	for _, fidB64 := range order {
		fid, err := base64.RawURLEncoding.DecodeString(fidB64)
		if err != nil || len(fid) != store.IDSize {
			return store.ResponseRead{}, store.ErrNotFound
		}
		raw := randomBytes(store.TokenSize)
		h := hashHex(hashToken(raw))
		grantKeys = append(grantKeys, grantKey{hash: h, file: fidB64, raw: raw, fileB: fid})
		keys = append(keys, requestFileGrantKey(id, h))
	}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(readToken)),
		strconv.FormatInt(grantExpiry, 10),
		strconv.Itoa(len(grantKeys)),
	}
	for _, g := range grantKeys {
		args = append(args, g.hash, g.file)
	}
	args = append(args, "0") // lean flag: "1" only for the allow-oom fallback
	// The account (§9) moves in its own call after this script, which only
	// reports the entry to give back.

	msg, err := readResponseGrantsScript.Exec(ctx, b.client, keys, args).ToMessage()
	if err != nil && isOOMError(err) {
		// The normal script stopped at its first write before changing
		// anything; retry the same source with the allow-oom shebang and
		// the lean behaviour enabled.
		if hashHexEq(res[2], readToken) {
			if err := allowFullGrants(ctx, b.client, len(grantKeys)); err != nil {
				return store.ResponseRead{}, err
			}
		}
		args[len(args)-1] = "1"
		msg, err = readResponseGrantsLeanScript.Exec(ctx, b.client, keys, args).ToMessage()
	}
	if err != nil {
		return store.ResponseRead{}, fmt.Errorf("valkeystore: read response: %w", err)
	}
	arr, err := msg.ToArray()
	if err != nil {
		return store.ResponseRead{}, fmt.Errorf("valkeystore: read response: %w", err)
	}
	if len(arr) == 0 {
		return store.ResponseRead{}, store.ErrNotFound
	}
	strs, err := msgsToStr(arr)
	if err != nil {
		return store.ResponseRead{}, fmt.Errorf("valkeystore: read response: %w", err)
	}
	if len(strs) < 2 {
		return store.ResponseRead{}, store.ErrNotFound
	}
	// The record is gone: its bytes go back to the account (§9). A release
	// that fails leaves them counted until their deadline; the view is spent
	// and served either way.
	_ = releaseStored(ctx, b.client, strs[1])
	if strs[0] == "" {
		return store.ResponseRead{}, store.ErrNotFound
	}
	envelope, err := base64.RawURLEncoding.DecodeString(strs[0])
	if err != nil {
		return store.ResponseRead{}, fmt.Errorf("valkeystore: read response: decode envelope: %w", err)
	}

	out := store.ResponseRead{Envelope: envelope}
	for _, g := range grantKeys {
		out.FileGrants = append(out.FileGrants, store.FileGrant{
			FileID: g.fileB,
			Grant:  store.Grant{Token: g.raw, ExpiresAt: msTime(grantExpiry)},
		})
	}
	return out, nil
}

// RequestFileGrant reports whether the grant is a live download grant for
// exactly this request id and file id (§4.3). It reuses the secret grant
// lookup script: the script only reads its single key and compares fileId.
func (b *requestBackend) RequestFileGrant(ctx context.Context, id store.ID, fileID []byte, grant []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize || len(fileID) != store.IDSize {
		return store.ErrNotFound
	}
	now := nowMs(b.clock)
	keys := []string{requestFileGrantKey(id, hashHex(hashToken(grant)))}
	args := []string{
		strconv.FormatInt(now, 10),
		base64.RawURLEncoding.EncodeToString(fileID),
	}
	res, err := fileGrantLookup.Exec(ctx, b.client, keys, args).ToArray()
	if err != nil {
		return fmt.Errorf("valkeystore: request file grant: %w", err)
	}
	if len(res) == 0 {
		return store.ErrNotFound
	}
	return nil
}

// ExistsRequest reports whether the request has a live record in any state
// (§6.2).
func (b *requestBackend) ExistsRequest(ctx context.Context, id store.ID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(id) != store.IDSize {
		return false, nil
	}
	now := nowMs(b.clock)
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(requestKey(id)).Field(
		"state", "expiresAt", "pendingUntil", "respondingUntil",
	).Build()).AsStrSlice()
	if err != nil {
		return false, fmt.Errorf("valkeystore: request exists: %w", err)
	}
	if len(res) < 4 || res[0] == "" {
		return false, nil
	}
	if !liveRequest(res[0], atoi64(res[1]), atoi64(res[2]), now) {
		return false, nil
	}
	return true, nil
}

// HasRequestTombstone reports whether the request has a live tombstone
// (§6.1, §6.2).
func (b *requestBackend) HasRequestTombstone(ctx context.Context, id store.ID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(id) != store.IDSize {
		return false, store.ErrNotFound
	}
	val, err := b.client.Do(ctx, b.client.B().Get().Key(requestTombstoneKey(id)).Build()).ToString()
	if err != nil {
		if errors.Is(err, valkey.Nil) {
			return false, nil
		}
		return false, fmt.Errorf("valkeystore: request tombstone: %w", err)
	}
	expiresAt := atoi64(val)
	now := nowMs(b.clock)
	return now < expiresAt, nil
}

// AbandonedResponseFile reports whether the file id belongs to a lapsed
// response reservation and the grace window has passed (§6.2). Only the
// scripts that lapse a reservation write the lapsed hash, so a reservation
// whose window ended and that no call has touched yet reads as not abandoned:
// the janitor keeps its blobs, and the next call records them.
func (b *requestBackend) AbandonedResponseFile(ctx context.Context, id store.ID, fileID []byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(id) != store.IDSize || len(fileID) != store.IDSize {
		return false, nil
	}
	field := base64.RawURLEncoding.EncodeToString(fileID)
	val, err := b.client.Do(ctx, b.client.B().Hget().Key(requestLapsedKey(id)).Field(field).Build()).ToString()
	if err != nil {
		if errors.Is(err, valkey.Nil) {
			return false, nil
		}
		return false, fmt.Errorf("valkeystore: abandoned response file: %w", err)
	}
	return nowMs(b.clock) >= atoi64(val), nil
}

// ReclaimExpired frees the bytes of request records whose deadline passed
// while no operation touched them (store.Reclaimer). The janitor calls it on
// every sweep; the reservation that checks the cap also reclaims its own due
// entries first.
func (b *requestBackend) ReclaimExpired(ctx context.Context) error {
	return reclaimStoredBytes(ctx, b.client, b.clock)
}

// liveRequest applies the logical expiry rules of a request record to a
// state read from Valkey. A pending record only carries the pending window:
// its request TTL is written when the record becomes open (§4.3), so
// expiresAt is 0 until then and the pending window is the only deadline.
func liveRequest(state string, expiresAt, pendingUntil, now int64) bool {
	if state == "" {
		return false
	}
	if state == string(store.RequestStatePending) {
		return now < pendingUntil
	}
	return now < expiresAt
}

// Compile-time assertions.
var (
	_ store.RequestStore = (*requestBackend)(nil)
	_ store.Reclaimer    = (*requestBackend)(nil)
)
