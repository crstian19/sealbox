// Request-a-secret storage on Valkey (§4, §6.1).
//
// Every request lives under one key, sb:{<id>}:q, so the hash tag keeps it in
// the same slot as the other keys of the id on Valkey / Redis Cluster. The
// fields are documented in the protocol spec §6.1:
//
//	state        pending | open | answered
//	ch           H(creator_token), hex
//	rh           H(read_token), hex
//	ph           H(respond_token), hex
//	pk           X-Wing public key, base64url
//	env          response envelope, base64url
//	createdAt    epoch ms
//	pendingUntil epoch ms
//	expiresAt    epoch ms
//
// Token comparisons in the scripts compare token hashes, as the secret
// scripts do: the hashes are of 256-bit random values, so a timing leak
// reveals nothing. RequestKey reads one key in Go and compares with
// subtle.ConstantTimeCompare.

package valkeystore

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
)

// requestBackend implements store.RequestStore on Valkey.
type requestBackend struct {
	client valkey.Client
	clock  store.Clock
}

// NewRequests returns a Valkey-backed request store (§4). It shares the
// client and clock with the secrets backend in production.
func NewRequests(client valkey.Client, clock store.Clock) store.RequestStore {
	return &requestBackend{client: client, clock: clock}
}

// requestKey is the record key (§6.1): the hash tag {<id>} keeps every key
// of one id in the same cluster slot.
func requestKey(id store.ID) string { return "sb:{" + id.String() + "}:q" }

// hashHexEq compares a stored hex hash with the SHA-256 of raw bytes in
// constant time.
func hashHexEq(stored string, raw []byte) bool {
	h := sha256.Sum256(raw)
	return subtle.ConstantTimeCompare([]byte(stored), []byte(hexEncode(h[:]))) == 1
}

// ReserveRequest creates a pending record (§4.2). Only the creator token hash
// is stored; the token is returned once.
func (b *requestBackend) ReserveRequest(ctx context.Context) (store.RequestReserved, error) {
	if err := ctx.Err(); err != nil {
		return store.RequestReserved{}, err
	}
	id, err := randomBytes(store.IDSize)
	if err != nil {
		return store.RequestReserved{}, err
	}
	creator, err := randomBytes(store.TokenSize)
	if err != nil {
		return store.RequestReserved{}, err
	}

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
		hexEncode(c.ReadHash),
		hexEncode(c.RespondHash),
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
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(requestKey(id)).Field(
		"state", "ph", "expiresAt", "pk",
	).Build()).AsStrSlice()
	if err != nil {
		return nil, fmt.Errorf("valkeystore: request key: %w", err)
	}
	if len(res) < 4 || res[0] == "" {
		return nil, store.ErrNotFound
	}
	if now >= atoi64(res[2]) {
		return nil, store.ErrNotFound
	}
	if res[0] != string(store.RequestStateOpen) {
		return nil, store.ErrNotFound
	}
	if !hashHexEq(res[1], respondToken) {
		return nil, store.ErrNotFound
	}

	pk, err := base64.RawURLEncoding.DecodeString(res[3])
	if err != nil {
		return nil, fmt.Errorf("valkeystore: request key: decode pk: %w", err)
	}
	return pk, nil
}

// Respond stores the first response and turns the record answered (§4.3).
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
	keys := []string{requestKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(respondToken)),
		base64.RawURLEncoding.EncodeToString(envelope),
	}

	res, err := respondRequestScript.Exec(ctx, b.client, keys, args).ToInt64()
	if err != nil {
		return fmt.Errorf("valkeystore: respond request: %w", err)
	}
	if res != 1 {
		return store.ErrNotFound
	}
	return nil
}

// ReadResponse returns the envelope and deletes the record (§4.3, one view).
func (b *requestBackend) ReadResponse(ctx context.Context, id store.ID, readToken []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(id) != store.IDSize {
		return nil, store.ErrNotFound
	}

	now := nowMs(b.clock)
	keys := []string{requestKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(readToken)),
	}

	msg, err := readResponseScript.Exec(ctx, b.client, keys, args).ToMessage()
	if err != nil {
		return nil, fmt.Errorf("valkeystore: read response: %w", err)
	}
	res, err := msg.ToArray()
	if err != nil {
		return nil, fmt.Errorf("valkeystore: read response: %w", err)
	}
	if len(res) == 0 {
		return nil, store.ErrNotFound
	}
	strs, err := msgsToStr(res)
	if err != nil {
		return nil, fmt.Errorf("valkeystore: read response: %w", err)
	}
	if len(strs) == 0 || strs[0] == "" {
		return nil, store.ErrNotFound
	}

	envelope, err := base64.RawURLEncoding.DecodeString(strs[0])
	if err != nil {
		return nil, fmt.Errorf("valkeystore: read response: decode envelope: %w", err)
	}
	return envelope, nil
}

// Compile-time assertion: requestBackend implements store.RequestStore.
var _ store.RequestStore = (*requestBackend)(nil)
