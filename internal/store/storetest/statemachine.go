// Copyright (c) 2025 Crstian <https://crstian.me>
// SPDX-License-Identifier: MIT

package storetest

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/crstian19/sealbox/internal/store"
)

// smState is the model for the generated state machine. It mirrors every
// mutable field of a store record and its receipt, and predicts the outcome
// of every action.
type smState struct {
	t   *testing.T
	ctx context.Context
	s   store.Store
	clk *fakeClock
	// secrets keeps reservation order, so rapid draws pick the same secret
	// on every replay (a map would iterate in random order).
	secrets []*smSecret
}

// smSecret mirrors the mutable fields of a store record and its receipt.
type smSecret struct {
	id             store.ID
	creator        []byte
	manage         []byte
	lookupToken    []byte
	readToken      []byte
	views          int
	viewsTotal     int
	files          []smFile
	completed      bool
	kdf            *store.KDFParams
	fails          int
	maxFailed      int
	createdAt      time.Time
	expiresAt      time.Time
	pendingUntil   time.Time
	pendingFirst   time.Time
	firstReadAt    time.Time
	burnedAt       time.Time
	state          store.State
	envelope       []byte
	envGrant       *smGrant
	fileGrants     []smFileGrant
	receipt        *smReceipt
	tombstone      bool
	tombstoneUntil *time.Time
}

type smFile struct {
	id       store.ID
	padded   uint64
	uploaded bool
}

type smGrant struct {
	token     []byte
	expiresAt time.Time
}

type smFileGrant struct {
	fileID store.ID
	grant  smGrant
}

type smReceipt struct {
	state       store.State
	viewsLeft   int
	viewsTotal  int
	createdAt   time.Time
	expiresAt   time.Time
	firstReadAt time.Time
	burnedAt    time.Time
}

// ---- test helpers ---------------------------------------------------------

// assertErr checks that got matches want: want nil means success, otherwise
// the error class must match.
func (sm *smState) assertErr(name string, got error, want error) {
	sm.t.Helper()
	if want == nil {
		if got != nil {
			sm.t.Fatalf("%s: unexpected error %v, want success", name, got)
		}
		return
	}
	if !errorsIs(got, want) {
		sm.t.Fatalf("%s: error = %v, want %v", name, got, want)
	}
}

// assertStatus asserts a predicted Status against the store.
func (sm *smState) assertStatus(name string, got store.Status, want smReceipt) {
	sm.t.Helper()
	if got.State != want.state {
		sm.t.Fatalf("%s: State = %q, want %q", name, got.State, want.state)
	}
	if got.ViewsLeft != want.viewsLeft {
		sm.t.Fatalf("%s: ViewsLeft = %d, want %d", name, got.ViewsLeft, want.viewsLeft)
	}
	if got.ViewsTotal != want.viewsTotal {
		sm.t.Fatalf("%s: ViewsTotal = %d, want %d", name, got.ViewsTotal, want.viewsTotal)
	}
	if !got.CreatedAt.Equal(want.createdAt) {
		sm.t.Fatalf("%s: CreatedAt = %v, want %v", name, got.CreatedAt, want.createdAt)
	}
	if !got.ExpiresAt.Equal(want.expiresAt) {
		sm.t.Fatalf("%s: ExpiresAt = %v, want %v", name, got.ExpiresAt, want.expiresAt)
	}
	if !got.FirstReadAt.Equal(want.firstReadAt) {
		sm.t.Fatalf("%s: FirstReadAt = %v, want %v", name, got.FirstReadAt, want.firstReadAt)
	}
	if !got.BurnedAt.Equal(want.burnedAt) {
		sm.t.Fatalf("%s: BurnedAt = %v, want %v", name, got.BurnedAt, want.burnedAt)
	}
}

// errorsIs wraps errors.Is to check if err matches target or wraps it.
func errorsIs(err, target error) bool {
	return errors.Is(err, target)
}

// burnLocked sets the record state to burned, clears grants and tombstone.
func (sec *smSecret) burnLocked(now time.Time) {
	sec.state = store.StateBurned
	sec.burnedAt = now
	sec.envGrant = nil
	sec.fileGrants = nil
	sec.tombstone = false
	sec.tombstoneUntil = nil
}

// allUploaded returns true when all declared files have been marked uploaded.
func (sec *smSecret) allUploaded() bool {
	for _, f := range sec.files {
		if !f.uploaded {
			return false
		}
	}
	return true
}

// hasFile checks if the secret declares a given file id.
func (sec *smSecret) hasFile(id []byte) bool {
	for _, f := range sec.files {
		if bytes.Equal(f.id, id) {
			return true
		}
	}
	return false
}

// ---- model selection helpers ----------------------------------------------

// liveSecrets returns secrets whose record is still alive (not expired, not
// pending past its TTL).
func (sm *smState) liveSecrets() []*smSecret {
	now := sm.clk.Now()
	var out []*smSecret
	for _, sec := range sm.secrets {
		if sec.state == store.StateBurned {
			continue
		}
		if sec.state == store.StatePending && !now.Before(sec.pendingUntil) {
			continue
		}
		if !now.Before(sec.expiresAt) {
			continue
		}
		out = append(out, sec)
	}
	return out
}

// pendingSecrets returns secrets still in pending state (record live).
func (sm *smState) pendingSecrets() []*smSecret {
	now := sm.clk.Now()
	var out []*smSecret
	for _, sec := range sm.secrets {
		if sec.state != store.StatePending {
			continue
		}
		if !now.Before(sec.pendingUntil) {
			continue
		}
		if !now.Before(sec.expiresAt) {
			continue
		}
		out = append(out, sec)
	}
	return out
}

// readySecrets returns secrets that are live and ready.
func (sm *smState) readySecrets() []*smSecret {
	now := sm.clk.Now()
	var out []*smSecret
	for _, sec := range sm.secrets {
		if sec.state != store.StateReady {
			continue
		}
		if !now.Before(sec.expiresAt) {
			continue
		}
		out = append(out, sec)
	}
	return out
}

// uploadTargets returns the live secrets a MarkFileUploaded call can name: a
// pending one accepts an upload, and a ready one still answers for a file it
// already committed (§3.1 steps 4-5).
func (sm *smState) uploadTargets() []*smSecret {
	return append(sm.pendingSecrets(), sm.readySecrets()...)
}

// pickSecret returns a random live secret or skips.
func (sm *smState) pickSecret(rt *rapid.T, pool []*smSecret, skipMsg string) *smSecret {
	if len(pool) == 0 {
		rt.Skip(skipMsg)
	}
	idx := rapid.IntRange(0, len(pool)-1).Draw(rt, "idx")
	return pool[idx]
}

// ---- actions --------------------------------------------------------------

// reserve draws a Reserve call with 1-3 views, a random expiry, and
// 0-2 files with random ids and padded sizes.
func (sm *smState) reserve(rt *rapid.T) {
	views := rapid.IntRange(1, 3).Draw(rt, "views")
	expiry := rapid.SampledFrom([]time.Duration{
		15 * time.Minute, 1 * time.Hour, 24 * time.Hour, 7 * time.Hour, 29 * time.Hour,
	}).Draw(rt, "expiry")
	maxFailed := rapid.IntRange(0, 3).Draw(rt, "maxFailed")
	nFiles := rapid.IntRange(0, 2).Draw(rt, "nFiles")

	files := make([]store.DeclaredFile, nFiles)
	for i := range files {
		files[i] = store.DeclaredFile{
			// Distinct ids by construction: rapid shrinks byte slices towards
			// zero, so two drawn ids collide often and Reserve rightly rejects
			// duplicates.
			FileID:     append([]byte{byte(i)}, rapid.SliceOfN(rapid.Byte(), store.IDSize-1, store.IDSize-1).Draw(rt, "fileid")...),
			PaddedSize: uint64(rapid.IntRange(1, 512).Draw(rt, "padded")), //nolint:gosec // bounded test value, always >= 1
		}
	}

	res, err := sm.s.Reserve(sm.ctx, store.Reservation{
		Views:             views,
		Expiry:            expiry,
		MaxFailedAttempts: maxFailed,
		Files:             files,
	})
	sm.assertErr("reserve", err, nil)

	now := sm.clk.Now()
	// The receipt starts when the secret becomes ready (§3.7): a
	// reservation that expires while pending leaves no receipt.
	sec := &smSecret{
		id:           res.ID,
		creator:      res.CreatorToken,
		manage:       res.ManageToken,
		views:        views,
		viewsTotal:   views,
		maxFailed:    maxFailed,
		createdAt:    now,
		expiresAt:    now.Add(expiry),
		pendingUntil: now.Add(store.PendingWindow(files)),
		pendingFirst: now.Add(store.PendingWindow(files)),
		state:        store.StatePending,
	}
	for _, f := range files {
		sec.files = append(sec.files, smFile{id: f.FileID, padded: f.PaddedSize})
	}
	sm.secrets = append(sm.secrets, sec)
}

// complete draws a Complete call: right or wrong creator token, nil or valid
// or invalid KDF params, non-empty envelope.
func (sm *smState) complete(rt *rapid.T) {
	sec := sm.pickSecret(rt, sm.pendingSecrets(), "no pending secrets")

	wrongToken := rapid.Bool().Draw(rt, "wrong_token")
	creator := sec.creator
	if wrongToken {
		creator = bytes.Repeat([]byte{0xBB}, store.TokenSize)
	}

	lookup := rapid.SliceOfN(rapid.Byte(), store.TokenSize, store.TokenSize).Draw(rt, "lookup")
	read := rapid.SliceOfN(rapid.Byte(), store.TokenSize, store.TokenSize).Draw(rt, "read")
	envelope := rapid.SliceOfN(rapid.Byte(), 1, 64).Draw(rt, "envelope")

	kdfChoice := rapid.IntRange(0, 2).Draw(rt, "kdf")
	var kdf *store.KDFParams
	switch kdfChoice {
	case 1: // valid KDF
		kdf = &store.KDFParams{
			MemoryKiB: 65536,
			Time:      3,
			Threads:   1,
			Salt:      rapid.SliceOfN(rapid.Byte(), 16, 16).Draw(rt, "salt"),
		}
	case 2: // invalid KDF (memory below the 19 MiB floor)
		kdf = &store.KDFParams{
			MemoryKiB: 1024,
			Time:      3,
			Threads:   1,
			Salt:      rapid.SliceOfN(rapid.Byte(), 16, 16).Draw(rt, "salt"),
		}
	}

	c := store.Completion{
		LookupHash: hashOf(lookup),
		ReadHash:   hashOf(read),
		KDF:        kdf,
		Envelope:   envelope,
	}
	err := sm.s.Complete(sm.ctx, sec.id, creator, c)

	// ErrInvalid (input validation) takes precedence over ErrNotFound (auth).
	switch {
	case kdfChoice == 2:
		sm.assertErr("complete invalid kdf", err, store.ErrInvalid)
	case wrongToken:
		sm.assertErr("complete wrong token", err, store.ErrNotFound)
	default:
		sm.assertErr("complete", err, nil)
		sec.lookupToken = lookup
		sec.readToken = read
		sec.envelope = envelope
		sec.kdf = kdf
		sec.completed = true
		if sec.allUploaded() {
			// The receipt starts when the secret becomes ready (§3.7).
			sec.state = store.StateReady
			sec.receipt = &smReceipt{
				state:      store.StateReady,
				viewsLeft:  sec.views,
				viewsTotal: sec.viewsTotal,
				createdAt:  sec.createdAt,
				expiresAt:  sec.expiresAt,
			}
		}
	}
}

// markFileUploaded draws a MarkFileUploaded call: right or wrong creator
// token, a declared file or an unknown one, on a pending secret or on a ready
// one, which answers success for a file it already committed.
func (sm *smState) markFileUploaded(rt *rapid.T) {
	// Only secrets that declared a file can be marked, so the draw lands on a
	// real upload instead of skipping the whole sequence.
	var pool []*smSecret
	for _, sec := range sm.uploadTargets() {
		if len(sec.files) > 0 {
			pool = append(pool, sec)
		}
	}
	sec := sm.pickSecret(rt, pool, "no pending or ready secrets with files")

	wrongToken := rapid.Bool().Draw(rt, "wrong_token")
	creator := sec.creator
	if wrongToken {
		creator = bytes.Repeat([]byte{0xBB}, store.TokenSize)
	}

	idx := rapid.IntRange(0, len(sec.files)-1).Draw(rt, "idx")
	fileID := sec.files[idx].id

	err := sm.s.MarkFileUploaded(sm.ctx, sec.id, creator, fileID)
	if wrongToken || !sec.hasFile(fileID) {
		sm.assertErr("mark file uploaded", err, store.ErrNotFound)
		return
	}
	sm.assertErr("mark file uploaded", err, nil)
	sec.files[idx].uploaded = true
	if sec.state == store.StatePending && sec.completed && sec.allUploaded() {
		// The receipt starts when the secret becomes ready (§3.7).
		sec.state = store.StateReady
		sec.receipt = &smReceipt{
			state:      store.StateReady,
			viewsLeft:  sec.views,
			viewsTotal: sec.viewsTotal,
			createdAt:  sec.createdAt,
			expiresAt:  sec.expiresAt,
		}
	}
}

// extendUpload draws an ExtendUpload call: a file being uploaded keeps its
// pending record alive for one more idle window, up to PendingTTL in total, and
// a committed file moves nothing (§3.1, §9).
func (sm *smState) extendUpload(rt *rapid.T) {
	var pool []*smSecret
	for _, sec := range sm.uploadTargets() {
		if len(sec.files) > 0 {
			pool = append(pool, sec)
		}
	}
	sec := sm.pickSecret(rt, pool, "no pending or ready secrets with files")
	f := sec.files[rapid.IntRange(0, len(sec.files)-1).Draw(rt, "idx")]
	token := sec.creator
	wrongToken := rapid.Bool().Draw(rt, "wrong_token")
	if wrongToken {
		token = bytes.Repeat([]byte{0xBB}, store.TokenSize)
	}

	up, err := sm.s.ExtendUpload(sm.ctx, sec.id, token, f.id)
	if wrongToken {
		sm.assertErr("extend upload", err, store.ErrNotFound)
		return
	}
	sm.assertErr("extend upload", err, nil)
	if up.PaddedSize != f.padded || up.Committed != f.uploaded {
		rt.Fatalf("extend upload = %+v, want %+v", up, f)
	}
	if !f.uploaded {
		sec.pendingUntil = extendedDeadline(sm.clk.Now(), sec.pendingUntil, sec.pendingFirst, sec.expiresAt)
	}
}

// extendedDeadline is the model's own rule: two minutes from now, at most
// thirteen minutes after the first deadline, never past the expiry and never
// earlier than it was.
func extendedDeadline(now, current, first, expiresAt time.Time) time.Time {
	end := now.Add(2 * time.Minute)
	if last := first.Add(13 * time.Minute); last.Before(end) {
		end = last
	}
	if expiresAt.Before(end) {
		end = expiresAt
	}
	if end.Before(current) {
		return current
	}
	return end
}

// read draws a Read call: correct read token, wrong token, or
// expired/ready record whose last view was consumed.
func (sm *smState) read(rt *rapid.T) {
	sec := sm.pickSecret(rt, sm.readySecrets(), "no ready secrets")

	if sec.views <= 0 {
		rt.Skip("no views left")
	}

	wrongToken := rapid.Bool().Draw(rt, "wrong_token")
	token := sec.readToken
	if wrongToken {
		token = bytes.Repeat([]byte{0xBB}, store.TokenSize)
	}

	now := sm.clk.Now()
	rr, err := sm.s.Read(sm.ctx, sec.id, token)

	switch {
	case wrongToken:
		sm.assertErr("read wrong token", err, store.ErrNotFound)
		sec.fails++
		if sec.maxFailed > 0 && sec.fails >= sec.maxFailed {
			sec.burnLocked(now)
			sec.receipt.state = store.StateBurned
		}
	default:
		sm.assertErr("read", err, nil)
		if sec.views <= 0 {
			rt.Fatalf("read: model views = %d, want > 0", sec.views)
		}
		sec.views--
		if sec.firstReadAt.IsZero() {
			sec.firstReadAt = now
			sec.receipt.firstReadAt = now
		}
		sec.receipt.viewsLeft = sec.views
		// Model grant creation.
		sec.envGrant = &smGrant{token: rr.EnvelopeGrant.Token, expiresAt: rr.EnvelopeGrant.ExpiresAt}
		for _, fg := range rr.FileGrants {
			sec.fileGrants = append(sec.fileGrants, smFileGrant{fileID: fg.FileID, grant: smGrant{token: fg.Grant.Token, expiresAt: fg.Grant.ExpiresAt}})
		}
		// Envelope match.
		if !bytes.Equal(rr.Envelope, sec.envelope) {
			rt.Fatalf("read envelope mismatch: got %d bytes, want %d", len(rr.Envelope), len(sec.envelope))
		}
		if sec.views == 0 {
			// Record deleted, tombstone created (§6.1). The receipt
			// state becomes read (§3.7): the record is gone, the
			// receipt lives until the original expiry.
			sec.state = store.StateRead
			sec.receipt.state = store.StateRead
			sec.tombstone = true
			tombstoneExp := now.Add(store.GrantTTL)
			if sec.expiresAt.Before(tombstoneExp) {
				tombstoneExp = sec.expiresAt
			}
			sec.tombstoneUntil = &tombstoneExp
		}
	}
}

// meta draws a Meta call: correct lookup token on ready, or wrong token.
func (sm *smState) meta(rt *rapid.T) {
	// Any live secret whose lookup token is known (Complete ran): Meta must
	// succeed only when the record is ready, never while uploads are pending.
	var pool []*smSecret
	for _, sec := range sm.liveSecrets() {
		if sec.completed && (sec.state == store.StateReady || sec.state == store.StatePending) {
			pool = append(pool, sec)
		}
	}
	sec := sm.pickSecret(rt, pool, "no completed live secrets")

	wrongToken := rapid.Bool().Draw(rt, "wrong_token")
	token := sec.lookupToken
	if wrongToken {
		token = bytes.Repeat([]byte{0xBB}, store.TokenSize)
	}

	m, err := sm.s.Meta(sm.ctx, sec.id, token)
	if wrongToken || sec.state != store.StateReady {
		sm.assertErr("meta wrong token or not ready", err, store.ErrNotFound)
		return
	}
	sm.assertErr("meta", err, nil)
	if (m.KDF == nil) != (sec.kdf == nil) {
		rt.Fatalf("meta KDF nil mismatch: got %v, want %v", m.KDF != nil, sec.kdf != nil)
	}
	if m.KDF != nil && sec.kdf != nil {
		if m.KDF.MemoryKiB != sec.kdf.MemoryKiB {
			rt.Fatalf("meta KDF.MemoryKiB: got %d, want %d", m.KDF.MemoryKiB, sec.kdf.MemoryKiB)
		}
	}
	if !m.ExpiresAt.Equal(sec.expiresAt) {
		rt.Fatalf("meta expiresAt: got %v, want %v", m.ExpiresAt, sec.expiresAt)
	}
	if m.ViewsLeft != sec.views {
		rt.Fatalf("meta viewsLeft: got %d, want %d", m.ViewsLeft, sec.views)
	}
}

// status draws a Status call: correct manage token on ready or expired,
// or wrong token.
func (sm *smState) status(rt *rapid.T) {
	sec := sm.pickSecret(rt, sm.liveSecrets(), "no live secrets")

	wrongToken := rapid.Bool().Draw(rt, "wrong_token")
	token := sec.manage
	if wrongToken {
		token = bytes.Repeat([]byte{0xBB}, store.TokenSize)
	}

	now := sm.clk.Now()
	st, err := sm.s.Status(sm.ctx, sec.id, token)
	// A pending reservation has no receipt yet (§3.7): Status is
	// ErrNotFound with any token.
	if sec.receipt == nil {
		sm.assertErr("status pending", err, store.ErrNotFound)
		return
	}
	if wrongToken {
		sm.assertErr("status wrong token", err, store.ErrNotFound)
		return
	}
	sm.assertErr("status", err, nil)
	// Receipt must be alive for Status to succeed.
	if sec.receipt == nil || !sec.receipt.expiresAt.After(now) {
		rt.Fatalf("status: receipt expired or missing but Status succeeded")
	}
	// Status overrides state to expired when past expiry but receipt alive.
	expected := *sec.receipt
	if sec.receipt.state != store.StateBurned && !sec.receipt.expiresAt.After(now) {
		expected.state = store.StateExpired
	}
	sm.assertStatus("status", st, expected)
}

// burn draws a Burn call: read or manage token on live record.
func (sm *smState) burn(rt *rapid.T) {
	sec := sm.pickSecret(rt, sm.liveSecrets(), "no live secrets")

	useManage := rapid.Bool().Draw(rt, "manage")
	token := sec.manage
	if !useManage {
		token = sec.readToken
	}

	now := sm.clk.Now()
	err := sm.s.Burn(sm.ctx, sec.id, token)
	recordLive := sec.state == store.StateReady || sec.state == store.StatePending
	// The read token only exists once Complete stored its hash, and it dies
	// with the record: after the last read only the manage token can burn.
	if !useManage && (!recordLive || !sec.completed) {
		sm.assertErr("burn with read token", err, store.ErrNotFound)
		return
	}
	sm.assertErr("burn", err, nil)
	// Record alive: burnLocked. Record gone but receipt alive: manage burn
	// on read state keeps state=read and sets burned_at (§3.7).
	if recordLive {
		sec.burnLocked(now)
		if sec.receipt != nil {
			sec.receipt.state = store.StateBurned
			sec.receipt.burnedAt = now
		}
	} else if sec.receipt != nil && sec.receipt.burnedAt.IsZero() {
		// Manage burn on a deleted record (StateRead): the receipt
		// keeps state=read but records burned_at (§3.7).
		sec.receipt.burnedAt = now
	}
	// A burn of the deleted record deletes its outstanding grants too
	// (§6.1, grantsByID): a held grant cannot survive the burn.
	sec.envGrant = nil
	sec.fileGrants = nil
}

// envelope draws an Envelope call with a held grant.
func (sm *smState) envelope(rt *rapid.T) {
	if len(sm.secrets) == 0 {
		rt.Skip("no secrets yet")
	}
	sec := sm.secrets[rapid.IntRange(0, len(sm.secrets)-1).Draw(rt, "idx")]

	if sec.envGrant == nil {
		rt.Skip("no envelope grant held")
	}
	now := sm.clk.Now()
	if !sec.envGrant.expiresAt.After(now) {
		rt.Skip("envelope grant expired")
	}

	er, err := sm.s.Envelope(sm.ctx, sec.id, sec.envGrant.token)
	sm.assertErr("envelope", err, nil)
	if !bytes.Equal(er.Envelope, sec.envelope) {
		rt.Fatalf("envelope: envelope mismatch")
	}
}

// fileGrant validates a held file grant.
func (sm *smState) fileGrant(rt *rapid.T) {
	if len(sm.secrets) == 0 {
		rt.Skip("no secrets yet")
	}
	sec := sm.secrets[rapid.IntRange(0, len(sm.secrets)-1).Draw(rt, "idx")]

	if len(sec.fileGrants) == 0 {
		rt.Skip("no file grants held")
	}
	idx := rapid.IntRange(0, len(sec.fileGrants)-1).Draw(rt, "idx")
	fg := sec.fileGrants[idx]
	now := sm.clk.Now()
	if !fg.grant.expiresAt.After(now) {
		rt.Skip("file grant expired")
	}

	err := sm.s.FileGrant(sm.ctx, sec.id, fg.fileID, fg.grant.token)
	sm.assertErr("file grant", err, nil)
}

// advanceClock advances the injected clock, biased towards the 10-minute
// (grant TTL), 15-minute (pending TTL) and expiry edges (§6.1).
func (sm *smState) advanceClock(rt *rapid.T) {
	d := rapid.SampledFrom([]time.Duration{
		1 * time.Second,
		store.GrantTTL - 1*time.Second,
		store.GrantTTL,
		store.GrantTTL + 1*time.Second,
		store.UploadIdleTTL - 1*time.Second,
		store.UploadIdleTTL,
		store.PendingTTL - 1*time.Second,
		store.PendingTTL,
		store.PendingTTL + 1*time.Second,
		10 * time.Minute,
		15 * time.Minute,
		24 * time.Hour,
	}).Draw(rt, "advance")
	// Mix in random durations up to 31 days.
	if rapid.Bool().Draw(rt, "random") {
		secs := rapid.IntRange(1, 31*24*3600).Draw(rt, "random_secs")
		d = time.Duration(secs) * time.Second
	}
	sm.clk.Advance(d)
}

// ---- runner ---------------------------------------------------------------

func newSMState(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.Store) *smState {
	t.Helper()
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return &smState{
		t:       t,
		ctx:     t.Context(),
		s:       newStore(t, clk),
		clk:     clk,
		secrets: nil,
	}
}

// runStateMachine generates action sequences and compares every outcome
// against the model. It runs once per rapid.Check invocation; rapid
// shrinks failing sequences automatically.
func runStateMachine(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.Store) {
	t.Helper()

	rapid.Check(t, func(rt *rapid.T) {
		sm := newSMState(t, newStore)
		actions := map[string]func(*rapid.T){
			"reserve":          sm.reserve,
			"complete":         sm.complete,
			"markFileUploaded": sm.markFileUploaded,
			"extendUpload":     sm.extendUpload,
			"read":             sm.read,
			"meta":             sm.meta,
			"status":           sm.status,
			"burn":             sm.burn,
			"envelope":         sm.envelope,
			"fileGrant":        sm.fileGrant,
			"advanceClock":     sm.advanceClock,
		}
		rt.Repeat(actions)
	})
}
