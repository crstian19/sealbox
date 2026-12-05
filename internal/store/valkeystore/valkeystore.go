package valkeystore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// Backend implements store.Store backed by Valkey via valkey-go.
type Backend struct {
	client valkey.Client
	clock  store.Clock
}

// New returns a Valkey-backed Store.
func New(client valkey.Client, clock store.Clock) store.Store {
	return &Backend{client: client, clock: clock}
}

// ─── Key builders (§6.1) ────────────────────────────────────────────────

func recordKey(id store.ID) string     { return "sb:{" + id.String() + "}:s" }
func receiptKey(id store.ID) string    { return "sb:{" + id.String() + "}:r" }
func tombstoneKey(id store.ID) string  { return "sb:{" + id.String() + "}:t" }
func grantIndexKey(id store.ID) string { return "sb:{" + id.String() + "}:gi" }

func envelopeGrantKey(id store.ID, grantHash string) string {
	return "sb:{" + id.String() + "}:e:" + grantHash
}

func fileGrantKey(id store.ID, grantHash string) string {
	return "sb:{" + id.String() + "}:g:" + grantHash
}

func hashHex(h [sha256.Size]byte) string { return hexEncode(h[:]) }

func hashToken(b []byte) [sha256.Size]byte { return sha256.Sum256(b) }

func hexEncode(b []byte) string {
	const hexDigits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = hexDigits[v>>4]
		out[i*2+1] = hexDigits[v&0xf]
	}
	return string(out)
}

// ─── helpers ─────────────────────────────────────────────────────────────

func msgsToStr(msgs []valkey.ValkeyMessage) ([]string, error) {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		s, err := m.ToString()
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("valkeystore: random: %w", err)
	}
	return b, nil
}

func nowMs(c store.Clock) int64 { return c.Now().UnixMilli() }

func msTime(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func atoi(s string) int {
	v, _ := strconv.Atoi(s)
	return v
}

func atoi64(s string) int64 {
	v, _ := strconv.ParseInt(s, 10, 64)
	return v
}

func parseUint64(s string) uint64 {
	v, _ := strconv.ParseUint(s, 10, 64)
	return v
}

func parseFileOrder(fileOrderStr string) []string {
	if fileOrderStr == "" {
		return nil
	}
	return strings.Split(fileOrderStr, ",")
}

func kdfFromParams(k *store.KDFParams) suite1.KDFDesc {
	return suite1.KDFDesc{
		MemoryKiB: k.MemoryKiB,
		Time:      k.Time,
		Threads:   k.Threads,
		Salt:      k.Salt,
	}
}

func kdfJSON(k *store.KDFParams) string {
	if k == nil {
		return "null"
	}
	desc := kdfFromParams(k)
	// Use standard base64 for salt to match json.Unmarshal's default []byte handling
	b, err := json.Marshal(map[string]any{
		"memoryKiB": desc.MemoryKiB,
		"time":      desc.Time,
		"threads":   desc.Threads,
		"salt":      base64.StdEncoding.EncodeToString(desc.Salt),
	})
	if err != nil {
		return "null"
	}
	return string(b)
}

// ─── Store methods ──────────────────────────────────────────────────────

// Reserve validates and creates a pending record (§6.1).
func (b *Backend) Reserve(ctx context.Context, r store.Reservation) (store.Reserved, error) {
	if err := ctx.Err(); err != nil {
		return store.Reserved{}, err
	}
	if err := store.ValidateReservation(r); err != nil {
		return store.Reserved{}, err
	}

	id, err := randomBytes(store.IDSize)
	if err != nil {
		return store.Reserved{}, err
	}
	creator, err := randomBytes(store.TokenSize)
	if err != nil {
		return store.Reserved{}, err
	}
	manage, err := randomBytes(store.TokenSize)
	if err != nil {
		return store.Reserved{}, err
	}
	srv, err := randomBytes(store.TokenSize)
	if err != nil {
		return store.Reserved{}, err
	}

	now := nowMs(b.clock)
	ch := hashHex(hashToken(creator))
	mh := hashHex(hashToken(manage))

	args := []string{
		strconv.FormatInt(now, 10),
		strconv.Itoa(r.Views),
		strconv.FormatInt(r.Expiry.Milliseconds(), 10),
		strconv.FormatInt(store.PendingTTL.Milliseconds(), 10),
		strconv.Itoa(r.MaxFailedAttempts),
		ch, mh, base64.RawURLEncoding.EncodeToString(srv),
		strconv.Itoa(len(r.Files)),
	}
	fileOrder := make([]string, 0, len(r.Files))
	for _, f := range r.Files {
		fidB64 := base64.RawURLEncoding.EncodeToString(f.FileID)
		args = append(args, fidB64, strconv.FormatUint(f.PaddedSize, 10))
		fileOrder = append(fileOrder, fidB64)
	}
	args = append(args, strings.Join(fileOrder, ","))

	keys := []string{recordKey(id), receiptKey(id)}
	res, err := reserveScript.Exec(ctx, b.client, keys, args).ToInt64()
	if err != nil {
		return store.Reserved{}, fmt.Errorf("valkeystore: reserve: %w", err)
	}
	if res != 1 {
		return store.Reserved{}, store.ErrNotFound
	}

	return store.Reserved{
		ID:           id,
		CreatorToken: creator,
		ManageToken:  manage,
	}, nil
}

// Complete stores the token hashes, metadata and envelope while pending.
func (b *Backend) Complete(ctx context.Context, id store.ID, creatorToken []byte, c store.Completion) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize {
		return store.ErrNotFound
	}
	if len(c.LookupHash) != sha256.Size || len(c.ReadHash) != sha256.Size {
		return store.ErrInvalidf("token hashes must be %d bytes", sha256.Size)
	}
	if len(c.Envelope) == 0 {
		return store.ErrInvalidf("envelope is empty")
	}
	if c.KDF != nil {
		desc := kdfFromParams(c.KDF)
		if !desc.Set() {
			return store.ErrInvalidf("kdf params: non-nil KDFParams is all zero")
		}
		if err := desc.Validate(); err != nil {
			return store.ErrInvalidf("kdf params: %v", err)
		}
	}

	now := nowMs(b.clock)
	keys := []string{recordKey(id), receiptKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(creatorToken)),
		hexEncode(c.LookupHash),
		hexEncode(c.ReadHash),
		kdfJSON(c.KDF),
		base64.RawURLEncoding.EncodeToString(c.Envelope),
	}

	res, err := completeScript.Exec(ctx, b.client, keys, args).ToInt64()
	if err != nil {
		return fmt.Errorf("valkeystore: complete: %w", err)
	}
	if res != 1 {
		return store.ErrNotFound
	}
	return nil
}

// MarkFileUploaded marks one declared file uploaded.
func (b *Backend) MarkFileUploaded(ctx context.Context, id store.ID, creatorToken []byte, fileID []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize {
		return store.ErrNotFound
	}

	now := nowMs(b.clock)
	keys := []string{recordKey(id), receiptKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(creatorToken)),
		base64.RawURLEncoding.EncodeToString(fileID),
	}

	res, err := markUploadedScript.Exec(ctx, b.client, keys, args).ToInt64()
	if err != nil {
		return fmt.Errorf("valkeystore: markUploaded: %w", err)
	}
	if res != 1 {
		return store.ErrNotFound
	}
	return nil
}

// Meta returns the public metadata of a ready secret. Single-key read: no script.
func (b *Backend) Meta(ctx context.Context, id store.ID, lookupToken []byte) (store.Meta, error) {
	if err := ctx.Err(); err != nil {
		return store.Meta{}, err
	}
	if len(id) != store.IDSize {
		return store.Meta{}, store.ErrNotFound
	}

	now := nowMs(b.clock)
	key := recordKey(id)

	res, err := b.client.Do(ctx, b.client.B().Hgetall().Key(key).Build()).AsStrMap()
	if err != nil {
		return store.Meta{}, fmt.Errorf("valkeystore: meta: %w", err)
	}
	if res == nil {
		return store.Meta{}, store.ErrNotFound
	}

	expiresAt := atoi64(res["expiresAt"])
	pendingUntil := atoi64(res["pendingUntil"])
	state := res["state"]
	if state == string(store.StatePending) && now >= pendingUntil {
		return store.Meta{}, store.ErrNotFound
	}
	if now >= expiresAt {
		return store.Meta{}, store.ErrNotFound
	}
	if state != string(store.StateReady) {
		return store.Meta{}, store.ErrNotFound
	}
	if res["lh"] != hashHex(hashToken(lookupToken)) {
		return store.Meta{}, store.ErrNotFound
	}

	meta := store.Meta{
		ExpiresAt: msTime(expiresAt),
		ViewsLeft: atoi(res["views"]),
	}

	if kdfStr := res["kdf"]; kdfStr != "" && kdfStr != "null" {
		var params store.KDFParams
		if err := json.Unmarshal([]byte(kdfStr), &params); err == nil {
			meta.KDF = &params
		}
	}

	fileOrderStr := res["fileOrder"]
	if fileOrderStr != "" {
		fileOrder := strings.Split(fileOrderStr, ",")
		meta.Files = make([]store.MetaFile, 0, len(fileOrder))
		for _, fidB64 := range fileOrder {
			if fidB64 == "" {
				continue
			}
			fid, err := base64.RawURLEncoding.DecodeString(fidB64)
			if err != nil {
				continue
			}
			val := res["f:"+fidB64]
			parts := strings.SplitN(val, ":", 2)
			if len(parts) != 2 {
				continue
			}
			meta.Files = append(meta.Files, store.MetaFile{
				FileID:     fid,
				PaddedSize: parseUint64(parts[0]),
			})
		}
	}

	return meta, nil
}

// Read consumes one view atomically (§6.1).
func (b *Backend) Read(ctx context.Context, id store.ID, readToken []byte) (store.ReadResult, error) {
	if err := ctx.Err(); err != nil {
		return store.ReadResult{}, err
	}
	if len(id) != store.IDSize {
		return store.ReadResult{}, store.ErrNotFound
	}

	now := nowMs(b.clock)
	nowT := time.UnixMilli(now)

	// Pre-read the record to get file list and expiry for grant generation.
	recKey := recordKey(id)
	recRes, err := b.client.Do(ctx, b.client.B().Hgetall().Key(recKey).Build()).AsStrMap()
	if err != nil {
		return store.ReadResult{}, fmt.Errorf("valkeystore: read: %w", err)
	}
	if recRes == nil {
		return store.ReadResult{}, store.ErrNotFound
	}

	// Clamp grant expiry to the record's expiry (mem.go semantics).
	expiresAt := atoi64(recRes["expiresAt"])
	grantExpiry := nowT.Add(store.GrantTTL)
	if expTime := msTime(expiresAt); grantExpiry.After(expTime) {
		grantExpiry = expTime
	}
	grantExpiryMs := grantExpiry.UnixMilli()

	// Generate envelope grant token BEFORE spending the view.
	envToken, err := randomBytes(store.TokenSize)
	if err != nil {
		return store.ReadResult{}, err
	}
	envGrantHash := hashHex(hashToken(envToken))

	// Build file grant tokens in declaration order.
	files := parseFileOrder(recRes["fileOrder"])
	fileGrants := make([]store.FileGrant, 0, len(files))
	fileGrantHashes := make([]string, 0, len(files))
	for _, fidB64 := range files {
		fid, _ := base64.RawURLEncoding.DecodeString(fidB64)
		token, err := randomBytes(store.TokenSize)
		if err != nil {
			return store.ReadResult{}, err
		}
		fileGrants = append(fileGrants, store.FileGrant{
			FileID: fid,
			Grant: store.Grant{
				Token:     token,
				ExpiresAt: msTime(grantExpiryMs),
			},
		})
		fileGrantHashes = append(fileGrantHashes, hashHex(hashToken(token)))
	}

	// Build keys: record, receipt, tombstone, grantIndex, envelopeGrant, fileGrants...
	keys := []string{
		recKey,
		receiptKey(id),
		tombstoneKey(id),
		grantIndexKey(id),
		envelopeGrantKey(id, envGrantHash),
	}
	for _, h := range fileGrantHashes {
		keys = append(keys, fileGrantKey(id, h))
	}

	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(readToken)),
		strconv.FormatInt(grantExpiryMs, 10),
		strconv.Itoa(len(fileGrants)),
	}
	for _, fg := range fileGrants {
		args = append(args, base64.RawURLEncoding.EncodeToString(fg.FileID))
	}

	res, err := readScript.Exec(ctx, b.client, keys, args).ToArray()
	if err != nil {
		return store.ReadResult{}, fmt.Errorf("valkeystore: read: %w", err)
	}

	// Lua returns {} for ErrNotFound or {envB64, srvB64, viewsLeft, grantExpiryMs, fileOrder}
	if len(res) == 0 {
		return store.ReadResult{}, store.ErrNotFound
	}

	strs, err := msgsToStr(res)
	if err != nil {
		return store.ReadResult{}, fmt.Errorf("valkeystore: read: %w", err)
	}
	if len(strs) < 4 {
		return store.ReadResult{}, store.ErrNotFound
	}

	envelope, err := base64.RawURLEncoding.DecodeString(strs[0])
	if err != nil {
		return store.ReadResult{}, fmt.Errorf("valkeystore: read: decode env: %w", err)
	}
	srv, err := base64.RawURLEncoding.DecodeString(strs[1])
	if err != nil {
		return store.ReadResult{}, fmt.Errorf("valkeystore: read: decode srv: %w", err)
	}
	viewsLeft := atoi(strs[2])
	grantExpiryMs = atoi64(strs[3])

	return store.ReadResult{
		Envelope:  envelope,
		Srv:       srv,
		ViewsLeft: viewsLeft,
		EnvelopeGrant: store.Grant{
			Token:     envToken,
			ExpiresAt: msTime(grantExpiryMs),
		},
		FileGrants: fileGrants,
	}, nil
}

// Envelope re-fetches envelope and srv with one envelope grant.
func (b *Backend) Envelope(ctx context.Context, id store.ID, grant []byte) (store.EnvelopeResult, error) {
	if err := ctx.Err(); err != nil {
		return store.EnvelopeResult{}, err
	}
	if len(id) != store.IDSize {
		return store.EnvelopeResult{}, store.ErrNotFound
	}

	now := nowMs(b.clock)
	keys := []string{envelopeGrantKey(id, hashHex(hashToken(grant)))}
	args := []string{strconv.FormatInt(now, 10)}

	res, err := envelopeLookup.Exec(ctx, b.client, keys, args).ToArray()
	if err != nil {
		return store.EnvelopeResult{}, fmt.Errorf("valkeystore: envelope: %w", err)
	}
	if len(res) == 0 {
		return store.EnvelopeResult{}, store.ErrNotFound
	}

	strs, err := msgsToStr(res)
	if err != nil {
		return store.EnvelopeResult{}, fmt.Errorf("valkeystore: envelope: %w", err)
	}
	if len(strs) < 2 {
		return store.EnvelopeResult{}, store.ErrNotFound
	}

	envelope, err := base64.RawURLEncoding.DecodeString(strs[0])
	if err != nil {
		return store.EnvelopeResult{}, fmt.Errorf("valkeystore: envelope: decode env: %w", err)
	}
	srv, err := base64.RawURLEncoding.DecodeString(strs[1])
	if err != nil {
		return store.EnvelopeResult{}, fmt.Errorf("valkeystore: envelope: decode srv: %w", err)
	}

	return store.EnvelopeResult{Envelope: envelope, Srv: srv}, nil
}

// Status returns the receipt (§3.7).
func (b *Backend) Status(ctx context.Context, id store.ID, manageToken []byte) (store.Status, error) {
	if err := ctx.Err(); err != nil {
		return store.Status{}, err
	}
	if len(id) != store.IDSize {
		return store.Status{}, store.ErrNotFound
	}

	now := nowMs(b.clock)
	keys := []string{recordKey(id), receiptKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(manageToken)),
	}

	res, err := statusScript.Exec(ctx, b.client, keys, args).ToArray()
	if err != nil {
		return store.Status{}, fmt.Errorf("valkeystore: status: %w", err)
	}
	if len(res) == 0 {
		return store.Status{}, store.ErrNotFound
	}

	strs, err := msgsToStr(res)
	if err != nil {
		return store.Status{}, fmt.Errorf("valkeystore: status: %w", err)
	}
	if len(strs) < 7 {
		return store.Status{}, store.ErrNotFound
	}

	st := store.Status{
		State:      store.State(strs[0]),
		ViewsLeft:  atoi(strs[1]),
		ViewsTotal: atoi(strs[2]),
		CreatedAt:  msTime(atoi64(strs[3])),
		ExpiresAt:  msTime(atoi64(strs[4])),
	}
	if firstRead := atoi64(strs[5]); firstRead != 0 {
		st.FirstReadAt = msTime(firstRead)
	}
	if burned := atoi64(strs[6]); burned != 0 {
		st.BurnedAt = msTime(burned)
	}
	return st, nil
}

// Burn deletes the record, all outstanding grants and the tombstone.
func (b *Backend) Burn(ctx context.Context, id store.ID, token []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize {
		return store.ErrNotFound
	}

	now := nowMs(b.clock)
	keys := []string{recordKey(id), receiptKey(id), tombstoneKey(id), grantIndexKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(token)),
	}

	res, err := burnScript.Exec(ctx, b.client, keys, args).ToInt64()
	if err != nil {
		return fmt.Errorf("valkeystore: burn: %w", err)
	}
	if res != 1 {
		return store.ErrNotFound
	}
	return nil
}

// FileGrant reports whether the grant is a live file grant for this id and file.
func (b *Backend) FileGrant(ctx context.Context, id store.ID, fileID []byte, grant []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize {
		return store.ErrNotFound
	}

	now := nowMs(b.clock)
	keys := []string{fileGrantKey(id, hashHex(hashToken(grant)))}
	args := []string{
		strconv.FormatInt(now, 10),
		base64.RawURLEncoding.EncodeToString(fileID),
	}

	res, err := fileGrantLookup.Exec(ctx, b.client, keys, args).ToArray()
	if err != nil {
		return fmt.Errorf("valkeystore: fileGrant: %w", err)
	}
	if len(res) == 0 {
		return store.ErrNotFound
	}
	return nil
}

// HasTombstone reports whether the secret has a live tombstone.
func (b *Backend) HasTombstone(ctx context.Context, id store.ID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(id) != store.IDSize {
		return false, store.ErrNotFound
	}

	cmd := b.client.B().Exists().Key(tombstoneKey(id)).Build()
	count, err := b.client.Do(ctx, cmd).ToInt64()
	if err != nil {
		return false, fmt.Errorf("valkeystore: hasTombstone: %w", err)
	}
	return count > 0, nil
}
