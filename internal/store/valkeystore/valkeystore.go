package valkeystore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	// maxStoredBytes caps the instance-wide account of declared padded bytes
	// (§9 SEALBOX_MAX_STORED_BYTES). 0 turns the cap off.
	maxStoredBytes uint64
}

// New returns a Valkey-backed Store with the stored-bytes cap off.
func New(client valkey.Client, clock store.Clock) store.Store {
	return &Backend{client: client, clock: clock}
}

// NewWithMaxStoredBytes returns a Valkey-backed Store that refuses a
// reservation that would push the instance-wide account of declared padded
// bytes over limit (§9). A limit of 0 turns the cap off. The request backend of
// the same instance takes the same max: the counter lives in Valkey, so both
// flows share it without passing anything between them.
func NewWithMaxStoredBytes(client valkey.Client, clock store.Clock, limit uint64) store.Store {
	return &Backend{client: client, clock: clock, maxStoredBytes: limit}
}

// ─── Key builders (§6.1) ────────────────────────────────────────────────

func recordKey(id store.ID) string     { return "sb:{" + id.String() + "}:s" }
func receiptKey(id store.ID) string    { return "sb:{" + id.String() + "}:r" }
func tombstoneKey(id store.ID) string  { return "sb:{" + id.String() + "}:t" }
func grantIndexKey(id store.ID) string { return "sb:{" + id.String() + "}:gi" }

func envelopeGrantKey(id store.ID, grantHash string) string {
	return "sb:{" + id.String() + "}:e:" + grantHash
}

// movedRecordKey holds the envelope and the share of a secret whose last view
// was read, for the grants still alive. It is named and indexed like an envelope
// grant ("e:last"), so a burn finds it without knowing about it.
func movedRecordKey(id store.ID) string { return envelopeGrantKey(id, "last") }

func fileGrantKey(id store.ID, grantHash string) string {
	return "sb:{" + id.String() + "}:g:" + grantHash
}

func hashHex(h [sha256.Size]byte) string { return hex.EncodeToString(h[:]) }

func hashToken(b []byte) [sha256.Size]byte { return sha256.Sum256(b) }

// ─── helpers ─────────────────────────────────────────────────────────────

func msgsToStr(msgs []valkey.ValkeyMessage) ([]string, error) {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		// HMGET can return nil for missing fields (a ValkeyMessage with
		// typ == nilType). ToString() on a nil-valued message returns
		// ErrNil, so we treat it as an empty string (the field was absent).
		if errors.Is(m.Error(), valkey.Nil) {
			out = append(out, "")
			continue
		}
		s, err := m.ToString()
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// randomBytes is the only source of random material in this package
// (depguard: crypto/rand only, no math/rand). crypto/rand.Read fills b
// entirely and never fails, so there is no error path to handle.
func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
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

	id := randomBytes(store.IDSize)
	creator := randomBytes(store.TokenSize)
	manage := randomBytes(store.TokenSize)
	srv := randomBytes(store.TokenSize)

	now := nowMs(b.clock)
	window := store.PendingWindow(r.Files).Milliseconds()
	ch := hashHex(hashToken(creator))
	mh := hashHex(hashToken(manage))

	args := []string{
		strconv.FormatInt(now, 10),
		strconv.Itoa(r.Views),
		strconv.FormatInt(r.Expiry.Milliseconds(), 10),
		strconv.FormatInt(window, 10),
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

	declared := r.EnvelopeBytes
	for _, f := range r.Files {
		declared += f.PaddedSize
	}

	// Global account (§9): the files and the room for the envelope are counted on the account's own
	// slot before the record exists, so a reservation that does not fit is
	// refused with nothing written, and a reserve whose record script never
	// lands gives the bytes back at their deadline (§6.1).
	recKey := recordKey(id)
	member := newStoredMember(recKey, declared)
	args = append(args, strconv.FormatUint(declared, 10), member)

	deadline := now + window
	if exp := now + r.Expiry.Milliseconds(); exp < deadline {
		deadline = exp
	}
	fits, err := reserveStored(ctx, b.client, member, b.maxStoredBytes, deadline, now)
	if err != nil {
		return store.Reserved{}, fmt.Errorf("valkeystore: reserve: %w", err)
	}
	if !fits {
		return store.Reserved{}, store.ErrStoredBytesFull
	}

	res, err := reserveScript.Exec(ctx, b.client, []string{recKey}, args).ToInt64()
	if err != nil || res != 1 {
		releaseOrphan(ctx, b.client, recKey, member)
		if err != nil {
			return store.Reserved{}, fmt.Errorf("valkeystore: reserve: %w", err)
		}
		if res == scriptNearlyFull {
			return store.Reserved{}, store.ErrFull
		}
		return store.Reserved{}, store.ErrNotFound
	}

	return store.Reserved{
		ID:           id,
		CreatorToken: creator,
		ManageToken:  manage,
		Srv:          srv,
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
	recKey := recordKey(id)
	keys := []string{recKey, receiptKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(creatorToken)),
		hex.EncodeToString(c.LookupHash),
		hex.EncodeToString(c.ReadHash),
		kdfJSON(c.KDF),
		base64.RawURLEncoding.EncodeToString(c.Envelope),
		"0", // the ready flag: "1" once the account entry has moved
	}

	// A call that makes the record ready grows its life from the pending
	// window to the expiry. The script answers scriptNeedsIndex the first time,
	// so the account entry moves to that later deadline before the record does
	// (§6.1, §9); the second run applies the change.
	for indexReady := false; ; {
		args[len(args)-1] = indexReadyArg(indexReady)
		res, err := completeScript.Exec(ctx, b.client, keys, args).ToInt64()
		if err != nil {
			return fmt.Errorf("valkeystore: complete: %w", err)
		}
		switch {
		case res == 1:
			return nil
		case res == scriptNeedsIndex && !indexReady:
			if err := extendStored(ctx, b.client, recKey); err != nil {
				return fmt.Errorf("valkeystore: complete: %w", err)
			}
			indexReady = true
		case res == scriptNearlyFull:
			return store.ErrFull
		default:
			return store.ErrNotFound
		}
	}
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
	recKey := recordKey(id)
	keys := []string{recKey, receiptKey(id)}
	args := []string{
		strconv.FormatInt(now, 10),
		hashHex(hashToken(creatorToken)),
		base64.RawURLEncoding.EncodeToString(fileID),
		"0", // the ready flag: "1" once the account entry has moved
	}

	// The upload that completes a record grows its life to the expiry, so the
	// account entry moves first (scriptNeedsIndex, §6.1, §9).
	for indexReady := false; ; {
		args[len(args)-1] = indexReadyArg(indexReady)
		res, err := markUploadedScript.Exec(ctx, b.client, keys, args).ToInt64()
		if err != nil {
			return fmt.Errorf("valkeystore: markUploaded: %w", err)
		}
		switch {
		case res == 1:
			return nil
		case res == scriptNeedsIndex && !indexReady:
			if err := extendStored(ctx, b.client, recKey); err != nil {
				return fmt.Errorf("valkeystore: markUploaded: %w", err)
			}
			indexReady = true
		default:
			return store.ErrNotFound
		}
	}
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

	// HMGET: read only the fields Meta needs (§6.1, item 6).
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(key).Field(
		"state", "lh", "expiresAt", "pendingUntil", "views", "kdf", "fileOrder",
	).Build()).AsStrSlice()
	if err != nil {
		return store.Meta{}, fmt.Errorf("valkeystore: meta: %w", err)
	}
	if len(res) < 7 || res[0] == "" {
		return store.Meta{}, store.ErrNotFound
	}

	expiresAt := atoi64(res[2])
	pendingUntil := atoi64(res[3])
	state := res[0]
	if state == string(store.StatePending) && now >= pendingUntil {
		return store.Meta{}, store.ErrNotFound
	}
	if now >= expiresAt {
		return store.Meta{}, store.ErrNotFound
	}
	if state != string(store.StateReady) {
		return store.Meta{}, store.ErrNotFound
	}
	if !hashHexEq(res[1], lookupToken) {
		return store.Meta{}, store.ErrNotFound
	}

	meta := store.Meta{
		ExpiresAt: msTime(expiresAt),
		ViewsLeft: atoi(res[4]),
	}

	if kdfStr := res[5]; kdfStr != "" && kdfStr != "null" {
		var params store.KDFParams
		if err := json.Unmarshal([]byte(kdfStr), &params); err != nil {
			return store.Meta{}, fmt.Errorf("valkeystore: meta: malformed kdf: %w", err)
		}
		meta.KDF = &params
	}

	fileOrderStr := res[6]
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
			val, err := b.client.Do(ctx, b.client.B().Hget().Key(key).Field("f:"+fidB64).Build()).ToString()
			if err != nil {
				continue
			}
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

	// Pre-read the record to get file list and expiry for grant generation
	// (§6.1, item 6): HMGET, not HGETALL. A missing record yields empty
	// fields; the read still generates grants and runs the script once, so a
	// missing id and a wrong token cost the same work (§5 uniform failures).
	recKey := recordKey(id)
	recRes, err := b.client.Do(ctx, b.client.B().Hmget().Key(recKey).Field("expiresAt", "fileOrder", "rh").Build()).AsStrSlice()
	if err != nil {
		return store.ReadResult{}, fmt.Errorf("valkeystore: read: %w", err)
	}
	// A short result is treated as a missing record: empty fields.
	if len(recRes) < 3 {
		recRes = []string{"", "", ""}
	}

	// Clamp grant expiry to the record's expiry (mem.go semantics). A missing
	// record has no expiry to clamp to.
	grantExpiry := nowT.Add(store.GrantTTL)
	if recRes[0] != "" {
		if expTime := msTime(atoi64(recRes[0])); grantExpiry.After(expTime) {
			grantExpiry = expTime
		}
	}
	grantExpiryMs := grantExpiry.UnixMilli()

	// Draw the grant tokens before the script runs: it consumes the view.
	envToken := randomBytes(store.TokenSize)
	envGrantHash := hashHex(hashToken(envToken))

	// Build file grant tokens in declaration order.
	files := parseFileOrder(recRes[1])
	fileGrants := make([]store.FileGrant, 0, len(files))
	fileGrantHashes := make([]string, 0, len(files))
	for _, fidB64 := range files {
		fid, _ := base64.RawURLEncoding.DecodeString(fidB64)
		token := randomBytes(store.TokenSize)
		fileGrants = append(fileGrants, store.FileGrant{
			FileID: fid,
			Grant: store.Grant{
				Token:     token,
				ExpiresAt: msTime(grantExpiryMs),
			},
		})
		fileGrantHashes = append(fileGrantHashes, hashHex(hashToken(token)))
	}

	// Execute the read script with bounded retries (§6.1, item 3). The script
	// returns -1 if the grant index changed between Go's SMEMBERS read and the
	// script execution (only possible in the failed-attempt burn path). The
	// grant index members are read in Go so the burn branch deletes the actual
	// outstanding grants, exactly like the explicit burn.
	var res []valkey.ValkeyMessage
	for attempt := 1; attempt <= 5; attempt++ {
		members, err := b.client.Do(ctx, b.client.B().Smembers().Key(grantIndexKey(id)).Build()).AsStrSlice()
		if err != nil {
			return store.ReadResult{}, fmt.Errorf("valkeystore: read: smembers: %w", err)
		}

		// Keys: record, receipt, tombstone, grantIndex, the fresh envelope
		// grant, the moved record, the fresh file grants for this read, then every existing grant key from the grant index.
		keys := []string{
			recKey,
			receiptKey(id),
			tombstoneKey(id),
			grantIndexKey(id),
			envelopeGrantKey(id, envGrantHash),
			movedRecordKey(id),
		}
		for _, h := range fileGrantHashes {
			keys = append(keys, fileGrantKey(id, h))
		}
		for _, m := range members {
			if len(m) > 2 && m[1] == ':' {
				switch m[0] {
				case 'e':
					keys = append(keys, envelopeGrantKey(id, m[2:]))
				case 'g':
					keys = append(keys, fileGrantKey(id, m[2:]))
				}
			}
		}
		// The account (§9) moves in its own call after this script, which only
		// reports what to give back.

		args := []string{
			strconv.FormatInt(now, 10),
			hashHex(hashToken(readToken)),
			strconv.FormatInt(grantExpiryMs, 10),
			strconv.Itoa(len(fileGrants)),
			envGrantHash,
		}
		args = append(args, fileGrantHashes...)
		for _, fg := range fileGrants {
			args = append(args, base64.RawURLEncoding.EncodeToString(fg.FileID))
		}
		args = append(args, "0") // lean flag: "1" only for the allow-oom fallback

		msg, err := readScript.Exec(ctx, b.client, keys, args).ToMessage()
		if err != nil && isOOMError(err) {
			// The normal script stopped at its first write before changing
			// anything; retry the same source with the allow-oom shebang and
			// the lean behaviour enabled.
			if hashHexEq(recRes[2], readToken) {
				if err := allowFullGrants(ctx, b.client, len(fileGrants)); err != nil {
					return store.ReadResult{}, err
				}
			}
			args[len(args)-1] = "1"
			msg, err = readLeanScript.Exec(ctx, b.client, keys, args).ToMessage()
		}
		if err != nil {
			return store.ReadResult{}, fmt.Errorf("valkeystore: read: %w", err)
		}
		// Check if the script returned an integer (-1 = index changed, retry).
		if msg.IsInt64() {
			i, err := msg.AsInt64()
			if err != nil {
				return store.ReadResult{}, fmt.Errorf("valkeystore: read: %w", err)
			}
			if i == -1 {
				// Index changed: re-read SMEMBERS and retry.
				continue
			}
			// Other integer returns: treat as ErrNotFound.
			return store.ReadResult{}, store.ErrNotFound
		}
		res, err = msg.ToArray()
		if err != nil {
			return store.ReadResult{}, fmt.Errorf("valkeystore: read: %w", err)
		}
		break
	}

	// Lua returns {} for ErrNotFound or
	// {envB64, srvB64, viewsLeft, grantExpiryMs, fileOrder, freedMember}
	if len(res) == 0 {
		return store.ReadResult{}, store.ErrNotFound
	}

	strs, err := msgsToStr(res)
	if err != nil {
		return store.ReadResult{}, fmt.Errorf("valkeystore: read: %w", err)
	}
	if len(strs) < 6 {
		return store.ReadResult{}, store.ErrNotFound
	}
	// The last slot is the account entry the record held when it died (§9). A
	// release that fails leaves the bytes counted until their deadline; the
	// read already happened and is served either way.
	_ = releaseStored(ctx, b.client, strs[5])
	if strs[0] == "" {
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
	keys := []string{envelopeGrantKey(id, hashHex(hashToken(grant))), recordKey(id), movedRecordKey(id)}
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
	tokenHash := hashHex(hashToken(token))

	// Read the grant index in Go and pass every grant key through KEYS
	// (§6.1). Retry bounded (5 attempts) if the index changes between the
	// SMEMBERS read and the script's verification.
	for attempt := 1; attempt <= 5; attempt++ {
		members, err := b.client.Do(ctx, b.client.B().Smembers().Key(grantIndexKey(id)).Build()).AsStrSlice()
		if err != nil {
			return fmt.Errorf("valkeystore: burn: %w", err)
		}

		keys := []string{recordKey(id), receiptKey(id), tombstoneKey(id), grantIndexKey(id)}
		for _, m := range members {
			if len(m) > 2 && m[1] == ':' {
				switch m[0] {
				case 'e':
					keys = append(keys, envelopeGrantKey(id, m[2:]))
				case 'g':
					keys = append(keys, fileGrantKey(id, m[2:]))
				}
			}
		}
		// The account (§9) moves in its own call after this script, which only
		// reports the entry to give back.

		args := []string{
			strconv.FormatInt(now, 10),
			tokenHash,
		}

		arr, err := burnScript.Exec(ctx, b.client, keys, args).AsStrSlice()
		if err != nil {
			return fmt.Errorf("valkeystore: burn: %w", err)
		}
		if len(arr) < 2 {
			return store.ErrNotFound
		}
		// A burn of a record that is already dead still gives its bytes back
		// if the account has not reclaimed them (§9). A failed release leaves
		// them counted until their deadline.
		_ = releaseStored(ctx, b.client, arr[1])
		switch arr[0] {
		case "1":
			return nil
		case "-1":
			// Index changed between SMEMBERS and script: retry.
			continue
		default:
			return store.ErrNotFound
		}
	}
	return fmt.Errorf("valkeystore: burn: index changed too many times")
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

// Exists reports whether the secret has a live record (§6.2). The janitor
// uses it to decide whether a blob is still needed. Single-key read: no script.
func (b *Backend) Exists(ctx context.Context, id store.ID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(id) != store.IDSize {
		return false, nil
	}
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(recordKey(id)).Field(
		"state", "expiresAt", "pendingUntil",
	).Build()).AsStrSlice()
	if err != nil {
		return false, fmt.Errorf("valkeystore: exists: %w", err)
	}
	if len(res) < 3 || res[0] == "" {
		return false, nil
	}
	return liveRecord(res[0], atoi64(res[1]), atoi64(res[2]), nowMs(b.clock)), nil
}

// PendingUpload returns what the creator declared for one file of a secret and
// whether its blob is committed, authorised by the creator token (§3.1 step 4).
// Single-key read: no script.
func (b *Backend) PendingUpload(ctx context.Context, id store.ID, creatorToken []byte, fileID []byte) (store.PendingUpload, error) {
	if err := ctx.Err(); err != nil {
		return store.PendingUpload{}, err
	}
	if len(id) != store.IDSize || len(fileID) != store.IDSize {
		return store.PendingUpload{}, store.ErrNotFound
	}
	res, err := b.client.Do(ctx, b.client.B().Hmget().Key(recordKey(id)).Field(
		"state", "expiresAt", "pendingUntil", "ch", "f:"+base64.RawURLEncoding.EncodeToString(fileID), "bytes",
	).Build()).AsStrSlice()
	if err != nil {
		return store.PendingUpload{}, fmt.Errorf("valkeystore: pendingUpload: %w", err)
	}
	if len(res) < 6 || res[0] == "" || !hashHexEq(res[3], creatorToken) ||
		!liveRecord(res[0], atoi64(res[1]), atoi64(res[2]), nowMs(b.clock)) {
		return store.PendingUpload{}, store.ErrNotFound
	}
	return parsePendingUpload(res[4], res[5], res[0] == string(store.StatePending))
}

// parsePendingUpload reads one declared file field, "<padded size>:<uploaded
// flag>", and the declared total of its record. A record that no longer takes uploads (open false) only answers for a
// file it committed.
func parsePendingUpload(field, declared string, open bool) (store.PendingUpload, error) {
	size, flag, ok := strings.Cut(field, ":")
	n := parseUint64(size)
	committed := flag == "1"
	if !ok || n == 0 || (!open && !committed) {
		return store.PendingUpload{}, store.ErrNotFound
	}
	return store.PendingUpload{PaddedSize: n, Declared: parseUint64(declared), Committed: committed}, nil
}

// ReclaimExpired frees the bytes of records whose deadline passed while no
// operation touched them (store.Reclaimer). The janitor calls it on every
// sweep; the reservation that checks the cap also reclaims its own due
// entries first.
func (b *Backend) ReclaimExpired(ctx context.Context) error {
	return reclaimStoredBytes(ctx, b.client, b.clock)
}

// Compile-time assertions.
var (
	_ store.Store     = (*Backend)(nil)
	_ store.Reclaimer = (*Backend)(nil)
)

// liveRecord mirrors live() in mem.go: a record is gone once it expires, and
// a pending record is gone once its pending window closes (§6.1). The only
// states a record hash carries are pending and ready: burn and the last read
// delete the record, so it never holds a burned or expired state.
func liveRecord(state string, expiresAt, pendingUntil, now int64) bool {
	if store.State(state) == store.StatePending && now >= pendingUntil {
		return false
	}
	return now < expiresAt
}
