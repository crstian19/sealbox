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

// maxModeledRequests bounds how many requests one generated sequence creates,
// so the invariant sweep after every action stays cheap on a real backend.
const maxModeledRequests = 4

// reqModelState is the model state of one request record. It mirrors
// store.RequestState plus reqStateGone for a record the store no longer has:
// read (its one view), expired, or a reservation that never completed.
type reqModelState int

const (
	reqStatePending reqModelState = iota
	reqStateOpen
	reqStateResponding
	reqStateAnswered
	reqStateGone
)

func (s reqModelState) String() string {
	switch s {
	case reqStatePending:
		return string(store.RequestStatePending)
	case reqStateOpen:
		return string(store.RequestStateOpen)
	case reqStateResponding:
		return string(store.RequestStateResponding)
	case reqStateAnswered:
		return string(store.RequestStateAnswered)
	case reqStateGone:
		return "gone"
	default:
		return "unknown"
	}
}

// reqModel mirrors the mutable fields of one request record (§6.1) and every
// object derived from it: the response, the response reservation, the lapsed
// file ids, the download grants and the tombstone.
type reqModel struct {
	id           store.ID
	creator      []byte
	pk           []byte
	readToken    []byte
	respondToken []byte

	state    reqModelState
	envelope []byte
	// files are the declared files of the current claim; they survive the
	// completion of the response because the reader still needs them.
	files []reqModelFile
	// upload is the raw response upload token while the claim lives.
	upload []byte

	pendingUntil    time.Time
	expiresAt       time.Time
	respondingUntil time.Time
	respondingFirst time.Time

	// lapsed holds the file ids of lapsed reservations and the instant their
	// blob becomes collectable (§6.2). lapseHoldUntil is when the store
	// forgets them, and lapseForgotten records that the hold window passed:
	// from then on the answer of AbandonedResponseFile is backend-specific,
	// because the hold is a physical TTL in Valkey while the injected clock
	// runs in the past, and a fake-clock test never reaches it.
	lapsed         []reqLapsedFile
	lapseHoldUntil time.Time
	lapseForgotten bool

	grants         []reqModelGrant
	tombstoneUntil time.Time
}

// reqModelFile is one declared response file (§6.1 f:<file-id>).
type reqModelFile struct {
	id       []byte
	padded   uint64
	uploaded bool
}

// reqLapsedFile is one entry of the lapsed response files hash (§6.1 ql).
type reqLapsedFile struct {
	id        []byte
	collectAt time.Time
}

// reqModelGrant is one response download grant (§4.3).
type reqModelGrant struct {
	fileID    []byte
	token     []byte
	expiresAt time.Time
}

// deadline is the instant the record disappears: the pending window while
// pending, the request TTL afterwards (§4.3, §6.1).
func (r *reqModel) deadline() time.Time {
	if r.state == reqStatePending {
		return r.pendingUntil
	}
	return r.expiresAt
}

// live reports whether the record still exists at now.
func (r *reqModel) live(now time.Time) bool {
	return r.state != reqStateGone && now.Before(r.deadline())
}

// fileByID returns the declared file with this id, or nil.
func (r *reqModel) fileByID(id []byte) *reqModelFile {
	for i := range r.files {
		if bytes.Equal(r.files[i].id, id) {
			return &r.files[i]
		}
	}
	return nil
}

// allUploaded reports whether every declared file of the claim has a blob.
func (r *reqModel) allUploaded() bool {
	for i := range r.files {
		if !r.files[i].uploaded {
			return false
		}
	}
	return true
}

// setLapsed records one lapsed file id and when its blob becomes collectable.
func (r *reqModel) setLapsed(id []byte, collectAt time.Time) {
	for i := range r.lapsed {
		if bytes.Equal(r.lapsed[i].id, id) {
			r.lapsed[i].collectAt = collectAt
			return
		}
	}
	r.lapsed = append(r.lapsed, reqLapsedFile{id: id, collectAt: collectAt})
}

// forgetLapsed deletes one file id from the lapsed set: a claim that declares
// it again makes the blob live again (§6.2).
func (r *reqModel) forgetLapsed(id []byte) {
	for i := range r.lapsed {
		if bytes.Equal(r.lapsed[i].id, id) {
			r.lapsed = append(r.lapsed[:i], r.lapsed[i+1:]...)
			return
		}
	}
}

// lapsedAt reports when the file id becomes collectable, if it is recorded.
func (r *reqModel) lapsedAt(id []byte) (time.Time, bool) {
	for i := range r.lapsed {
		if bytes.Equal(r.lapsed[i].id, id) {
			return r.lapsed[i].collectAt, true
		}
	}
	return time.Time{}, false
}

// lapse materializes a reservation whose window ended (§4.3): the request is
// open again, the claim is gone and its file ids are recorded so the janitor
// can collect their blobs once the grace window passed (§6.2).
func (r *reqModel) lapse(now time.Time) {
	collectAt := now.Add(store.LapseGrace)
	for _, f := range r.files {
		r.setLapsed(f.id, collectAt)
	}
	r.lapseHoldUntil = now.Add(store.LapseGrace + store.LapseHold)
	r.state = reqStateOpen
	r.files = nil
	r.upload = nil
	r.respondingUntil = time.Time{}
}

// dropLapsed marks the lapsed file ids as forgotten once the hold window
// passed. The entries stay in the model (Valkey keeps them until its physical
// TTL) but AbandonedResponseFile is no longer asserted for this request.
func (r *reqModel) dropLapsed(now time.Time) {
	if r.lapseHoldUntil.IsZero() || now.Before(r.lapseHoldUntil) {
		return
	}
	r.lapseHoldUntil = time.Time{}
	r.lapseForgotten = true
}

// reqSM is the state machine driver: the model side of every request the
// sequence created, the store under test and the shared clock.
type reqSM struct {
	t   *testing.T
	ctx context.Context
	s   store.RequestStore
	clk *fakeClock
	// reqs keeps reservation order, so rapid draws pick the same request on
	// every replay (a map would iterate in random order).
	reqs []*reqModel
}

// ---- test helpers ---------------------------------------------------------

// assertErr checks that got matches want: want nil means success, otherwise
// the error class must match.
func (sm *reqSM) assertErr(name string, got error, want error) {
	sm.t.Helper()
	if want == nil {
		if got != nil {
			sm.t.Fatalf("%s: unexpected error %v, want success", name, got)
		}
		return
	}
	if !errors.Is(got, want) {
		sm.t.Fatalf("%s: error = %v, want %v", name, got, want)
	}
}

// wrongReqToken is a token the store never issued.
func wrongReqToken() []byte { return bytes.Repeat([]byte{0xBB}, store.TokenSize) }

// unknownFileID is a file id no claim ever declared.
func unknownFileID() []byte { return bytes.Repeat([]byte{0x5A}, store.IDSize) }

// reqBytes draws n random bytes.
func reqBytes(rt *rapid.T, label string, n int) []byte {
	return rapid.SliceOfN(rapid.Byte(), n, n).Draw(rt, label)
}

// declaredFileID draws a file id that is distinct from its siblings by its
// prefix: rapid shrinks byte slices towards zero, so two drawn ids collide
// often and a claim rightly rejects duplicates.
func declaredFileID(rt *rapid.T, idx int) []byte {
	id := make([]byte, store.IDSize)
	id[0] = byte(idx) //nolint:gosec // idx is a drawn file index, always < MaxFiles
	copy(id[1:], reqBytes(rt, "file_id", store.IDSize-1))
	return id
}

// target draws the request an action runs on. When a request is suitable for
// the action it usually picks one, so a generated sequence still walks the
// whole lifecycle within rapid's default 30 actions; the rest of the time,
// and whenever nothing is suitable, it picks any request, so every action
// also proves the uniform not-found on a dead, expired or gone record.
func (sm *reqSM) target(rt *rapid.T, suitable func(*reqModel) bool) *reqModel {
	if len(sm.reqs) == 0 {
		rt.Skip("no requests yet")
	}
	var pool []*reqModel
	for _, r := range sm.reqs {
		if suitable(r) {
			pool = append(pool, r)
		}
	}
	if len(pool) == 0 || rarely(rt, "any_target") {
		return sm.reqs[rapid.IntRange(0, len(sm.reqs)-1).Draw(rt, "req")]
	}
	return pool[rapid.IntRange(0, len(pool)-1).Draw(rt, "suitable_req")]
}

// rarely draws a boolean that is true one time in four, so a sequence keeps
// exercising the failure paths without drowning the transitions that walk the
// lifecycle (a sequence is only ~30 actions long).
func rarely(rt *rapid.T, label string) bool {
	return rapid.IntRange(0, 3).Draw(rt, label) == 0
}

// liveWith returns a predicate for a live request in one model state.
func (sm *reqSM) liveWith(state reqModelState) func(*reqModel) bool {
	return func(r *reqModel) bool {
		return r.state == state && r.live(sm.clk.Now())
	}
}

// canRespond reports whether the request accepts a first response now.
func (sm *reqSM) canRespond(r *reqModel) bool {
	return r.state == reqStateOpen && r.live(sm.clk.Now())
}

// seedStage is the lifecycle point a seeded request starts in.
type seedStage int

const (
	seedPending            seedStage = iota // reserved, never completed
	seedOpen                                // completed, accepts a response
	seedRespondingEmpty                     // claimed, no file uploaded yet
	seedRespondingUploaded                  // claimed, every file uploaded, not completed
	seedAnsweredText                        // text response stored, not read
	seedAnsweredFiles                       // file response complete, not read
	seedRead                                // file response read: record gone, grants held
	seedStages
)

// seedRequest places one request in a drawn stage of the lifecycle, so the
// generated actions reach every transition: a sequence is only ~30 actions
// long and the response states sit several dependent steps away.
func (sm *reqSM) seedRequest(rt *rapid.T) {
	stage := seedStage(rapid.IntRange(0, int(seedStages)-1).Draw(rt, "seed_stage"))
	r := sm.seedReserve(rt)
	if stage == seedPending {
		return
	}
	sm.seedComplete(rt, r)

	switch stage {
	case seedOpen:
		return
	case seedRespondingEmpty:
		sm.seedClaim(rt, r, false)
		return
	case seedRespondingUploaded:
		sm.seedClaim(rt, r, true)
		return
	case seedAnsweredText:
		envelope := sm.seedEnvelope(rt)
		sm.assertErr("seed respond", sm.s.Respond(sm.ctx, r.id, r.respondToken, envelope), nil)
		r.state = reqStateAnswered
		r.envelope = envelope
		return
	}

	sm.seedClaim(rt, r, true)
	envelope := sm.seedEnvelope(rt)
	sm.assertErr("seed complete response", sm.s.CompleteResponse(sm.ctx, r.id, r.upload, envelope), nil)
	r.state = reqStateAnswered
	r.envelope = envelope
	if stage == seedAnsweredFiles {
		return
	}

	now := sm.clk.Now()
	rr, err := sm.s.ReadResponse(sm.ctx, r.id, r.readToken)
	sm.assertErr("seed read", err, nil)
	sm.applyRead(rt, r, rr, now)
}

// seedReserve reserves a request and records the pending record.
func (sm *reqSM) seedReserve(rt *rapid.T) *reqModel {
	res, err := sm.s.ReserveRequest(sm.ctx)
	if err != nil {
		rt.Fatalf("seed reserve: %v", err)
	}
	now := sm.clk.Now()
	r := &reqModel{
		id:           res.ID,
		creator:      res.CreatorToken,
		state:        reqStatePending,
		pendingUntil: now.Add(store.PendingTTL),
	}
	sm.reqs = append(sm.reqs, r)
	return r
}

// seedComplete completes the request with a valid payload and a drawn TTL.
func (sm *reqSM) seedComplete(rt *rapid.T, r *reqModel) {
	read := reqBytes(rt, "seed_read_token", store.TokenSize)
	respond := reqBytes(rt, "seed_respond_token", store.TokenSize)
	pk := bytes.Repeat([]byte{0x42}, store.XWingPublicKeySize)
	ttl := rapid.SampledFrom([]time.Duration{time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}).Draw(rt, "seed_ttl")
	now := sm.clk.Now()
	err := sm.s.CompleteRequest(sm.ctx, r.id, r.creator, store.RequestCompletion{
		PK:          pk,
		ReadHash:    hashOf(read),
		RespondHash: hashOf(respond),
		TTL:         ttl,
	})
	if err != nil {
		rt.Fatalf("seed complete: %v", err)
	}
	r.applyComplete(pk, read, respond, ttl, now)
}

// seedClaim claims the response with a drawn declaration and optionally
// uploads every declared file.
func (sm *reqSM) seedClaim(rt *rapid.T, r *reqModel, upload bool) {
	files := sm.drawDeclaration(rt)
	window := rapid.SampledFrom([]time.Duration{
		time.Minute, 5 * time.Minute, store.PendingTTL, time.Hour,
	}).Draw(rt, "seed_window")
	now := sm.clk.Now()
	res, err := sm.s.ReserveResponse(sm.ctx, r.id, r.respondToken, files, 0, window)
	if err != nil {
		rt.Fatalf("seed claim: %v", err)
	}
	end := now.Add(window)
	if r.expiresAt.Before(end) {
		end = r.expiresAt
	}
	r.applyClaim(res, files, end)
	if !upload {
		return
	}
	for i := range r.files {
		f := &r.files[i]
		size, err := sm.s.PendingResponseUpload(sm.ctx, r.id, r.upload, f.id)
		if err != nil {
			rt.Fatalf("seed declared size: %v", err)
		}
		if size.PaddedSize != f.padded || size.Committed {
			rt.Fatalf("seed declared size = %+v, want %d not committed", size, f.padded)
		}
		sm.assertErr("seed mark uploaded", sm.s.MarkResponseFileUploaded(sm.ctx, r.id, r.upload, f.id), nil)
		f.uploaded = true
	}
}

// seedEnvelope draws a response envelope.
func (sm *reqSM) seedEnvelope(rt *rapid.T) []byte {
	return reqBytes(rt, "seed_envelope", rapid.IntRange(1, 64).Draw(rt, "seed_envelope_len"))
}

// drawDeclaration draws 1-3 declared files with distinct ids (§4.3).
func (sm *reqSM) drawDeclaration(rt *rapid.T) []store.DeclaredFile {
	nFiles := rapid.IntRange(1, 3).Draw(rt, "file_count")
	files := make([]store.DeclaredFile, nFiles)
	for i := range files {
		files[i] = store.DeclaredFile{
			FileID:     declaredFileID(rt, i),
			PaddedSize: uint64(rapid.IntRange(1, 4096).Draw(rt, "padded")), //nolint:gosec // bounded test value, always >= 1
		}
	}
	return files
}

// applyComplete records a successful CompleteRequest in the model (§4.2).
func (r *reqModel) applyComplete(pk, read, respond []byte, ttl time.Duration, now time.Time) {
	r.state = reqStateOpen
	r.pk = pk
	r.readToken = read
	r.respondToken = respond
	r.expiresAt = now.Add(ttl)
}

// applyClaim records a successful ReserveResponse in the model (§4.3).
func (r *reqModel) applyClaim(res store.ResponseReserved, files []store.DeclaredFile, end time.Time) {
	r.state = reqStateResponding
	r.upload = res.UploadToken
	r.respondingUntil = end
	r.respondingFirst = end
	r.files = make([]reqModelFile, len(files))
	for i, f := range files {
		r.files[i] = reqModelFile{id: f.FileID, padded: f.PaddedSize}
		// A file this claim declares is live again (§6.2).
		r.forgetLapsed(f.FileID)
	}
}

// ---- actions --------------------------------------------------------------

// reserveRequest draws a ReserveRequest call: a fresh pending record.
func (sm *reqSM) reserveRequest(rt *rapid.T) {
	if len(sm.reqs) >= maxModeledRequests {
		rt.Skip("too many requests modeled")
	}
	res, err := sm.s.ReserveRequest(sm.ctx)
	sm.assertErr("reserve request", err, nil)
	if len(res.ID) != store.IDSize {
		rt.Fatalf("reserve: id = %d bytes, want %d", len(res.ID), store.IDSize)
	}
	if len(res.CreatorToken) != store.TokenSize {
		rt.Fatalf("reserve: creator token = %d bytes, want %d", len(res.CreatorToken), store.TokenSize)
	}
	now := sm.clk.Now()
	sm.reqs = append(sm.reqs, &reqModel{
		id:           res.ID,
		creator:      res.CreatorToken,
		state:        reqStatePending,
		pendingUntil: now.Add(store.PendingTTL),
	})
}

// completeRequest draws a CompleteRequest call: the right or a wrong creator
// token, a good or an out-of-range TTL, and a public key of its own.
func (sm *reqSM) completeRequest(rt *rapid.T) {
	r := sm.target(rt, sm.liveWith(reqStatePending))

	wrongToken := rarely(rt, "wrong_creator")
	badTTL := rarely(rt, "bad_ttl")
	fill := byte(rapid.IntRange(1, 0xFF).Draw(rt, "pk_fill")) //nolint:gosec // bounded test value
	ttl := rapid.SampledFrom([]time.Duration{
		time.Minute, time.Hour, 24 * time.Hour, 7 * 24 * time.Hour, store.MaxExpiry,
	}).Draw(rt, "ttl")
	if badTTL {
		ttl = rapid.SampledFrom([]time.Duration{-time.Minute, 0, store.MaxExpiry + time.Second}).Draw(rt, "bad_ttl_value")
	}

	creator := r.creator
	if wrongToken {
		creator = wrongReqToken()
	}
	read := reqBytes(rt, "read_token", store.TokenSize)
	respond := reqBytes(rt, "respond_token", store.TokenSize)
	pk := bytes.Repeat([]byte{fill}, store.XWingPublicKeySize)

	now := sm.clk.Now()
	err := sm.s.CompleteRequest(sm.ctx, r.id, creator, store.RequestCompletion{
		PK:          pk,
		ReadHash:    hashOf(read),
		RespondHash: hashOf(respond),
		TTL:         ttl,
	})

	switch {
	case badTTL:
		// Bad input is a 400 and wins over the state of the record (§4).
		sm.assertErr("complete bad ttl", err, store.ErrInvalid)
	case r.state == reqStatePending && r.live(now) && !wrongToken:
		sm.assertErr("complete request", err, nil)
		r.applyComplete(pk, read, respond, ttl, now)
	default:
		sm.assertErr("complete dead or wrong token", err, store.ErrNotFound)
	}
}

// requestKey draws a RequestKey call: the right or a wrong respond token.
func (sm *reqSM) requestKey(rt *rapid.T) {
	r := sm.target(rt, sm.canRespond)

	wrongToken := rarely(rt, "wrong_respond")
	token := r.respondToken
	if wrongToken || token == nil {
		token = wrongReqToken()
	}

	pk, err := sm.s.RequestKey(sm.ctx, r.id, token)
	if r.state == reqStateOpen && r.live(sm.clk.Now()) && !wrongToken {
		sm.assertErr("request key", err, nil)
		if !bytes.Equal(pk, r.pk) {
			rt.Fatalf("request key: pk mismatch")
		}
		return
	}
	sm.assertErr("request key on a closed or unknown request", err, store.ErrNotFound)
}

// respond draws a text-only Respond call (§4.3): first write wins, and a
// claim that is in progress keeps every other sender out.
func (sm *reqSM) respond(rt *rapid.T) {
	r := sm.target(rt, sm.canRespond)

	wrongToken := rarely(rt, "wrong_respond")
	empty := rarely(rt, "empty_envelope")
	envelope := reqBytes(rt, "envelope", rapid.IntRange(1, 32).Draw(rt, "envelope_len"))
	if empty {
		envelope = nil
	}
	token := r.respondToken
	if wrongToken || token == nil {
		token = wrongReqToken()
	}

	now := sm.clk.Now()
	err := sm.s.Respond(sm.ctx, r.id, token, envelope)

	switch {
	case empty:
		sm.assertErr("respond empty envelope", err, store.ErrInvalid)
	case r.state == reqStateOpen && r.live(now) && !wrongToken:
		sm.assertErr("respond", err, nil)
		r.state = reqStateAnswered
		r.envelope = envelope
	default:
		sm.assertErr("respond to a closed or unknown request", err, store.ErrNotFound)
	}
}

// claimResponse draws a ReserveResponse call (§4.3): it declares the files of
// a file response and claims it for one sender. A second claim, and a text
// response, are rejected while the claim lives.
func (sm *reqSM) claimResponse(rt *rapid.T) {
	r := sm.target(rt, sm.canRespond)

	wrongToken := rarely(rt, "wrong_respond")
	duplicate := rarely(rt, "duplicate_file_ids")
	badWindow := rarely(rt, "bad_window")
	window := rapid.SampledFrom([]time.Duration{
		time.Minute, 5 * time.Minute, store.PendingTTL, time.Hour,
	}).Draw(rt, "window")
	if badWindow {
		window = 0
	}
	files := sm.drawDeclaration(rt)
	if duplicate && len(files) > 1 {
		files[len(files)-1].FileID = bytes.Clone(files[0].FileID)
	}

	token := r.respondToken
	if wrongToken || token == nil {
		token = wrongReqToken()
	}

	now := sm.clk.Now()
	res, err := sm.s.ReserveResponse(sm.ctx, r.id, token, files, 0, window)

	switch {
	case badWindow || (duplicate && len(files) > 1):
		// Bad input is a 400 and wins over the state of the record (§4).
		sm.assertErr("claim with bad input", err, store.ErrInvalid)
	case r.state == reqStateOpen && r.live(now) && !wrongToken:
		sm.assertErr("claim response", err, nil)
		if len(res.UploadToken) != store.TokenSize {
			rt.Fatalf("claim: upload token = %d bytes, want %d", len(res.UploadToken), store.TokenSize)
		}
		// The reservation never outlives the request (§4.3).
		wantEnd := now.Add(window)
		if r.expiresAt.Before(wantEnd) {
			wantEnd = r.expiresAt
		}
		if !res.ExpiresAt.Equal(wantEnd) {
			rt.Fatalf("claim: expiresAt = %v, want %v", res.ExpiresAt, wantEnd)
		}
		r.applyClaim(res, files, wantEnd)
	default:
		sm.assertErr("claim of a closed or unknown request", err, store.ErrNotFound)
	}
}

// uploadResponseFile draws the declared-size lookup and the upload marker of
// one declared file (§4.3), with the right or a wrong upload token and a
// declared or an undeclared file id. A responding claim accepts the upload; an
// answered response only re-acknowledges a file it already committed.
func (sm *reqSM) uploadResponseFile(rt *rapid.T) {
	r := sm.target(rt, func(r *reqModel) bool {
		return (r.state == reqStateResponding || r.state == reqStateAnswered) && r.live(sm.clk.Now())
	})

	wrongToken := rarely(rt, "wrong_upload")
	undeclared := rarely(rt, "undeclared_file")

	// A declared file may be uploaded again (the store must stay idempotent
	// and must not count it twice), so uploaded files are drawn too.
	var fileID []byte
	if undeclared || len(r.files) == 0 {
		fileID = unknownFileID()
	} else {
		fileID = r.files[rapid.IntRange(0, len(r.files)-1).Draw(rt, "file")].id
	}
	token := r.upload
	if wrongToken || token == nil {
		token = wrongReqToken()
	}

	now := sm.clk.Now()
	f := r.fileByID(fileID)
	allowed := f != nil && !wrongToken
	wasUploaded := f != nil && f.uploaded
	claimLives := r.state == reqStateResponding && r.live(now)
	size, sizeErr := sm.s.PendingResponseUpload(sm.ctx, r.id, token, fileID)
	markErr := sm.s.MarkResponseFileUploaded(sm.ctx, r.id, token, fileID)

	committed := r.state == reqStateAnswered && r.live(now) && allowed && f.uploaded

	// The size lookup answers while the claim accepts uploads, and afterwards
	// only for a file the answered response committed (§4.3).
	if (!claimLives || !allowed) && !committed {
		sm.assertErr("declared size of an upload that is not allowed", sizeErr, store.ErrNotFound)
	} else {
		sm.assertErr("declared size", sizeErr, nil)
		if size.PaddedSize != f.padded || size.Committed != wasUploaded {
			rt.Fatalf("declared upload = %+v, want %d committed=%v", size, f.padded, wasUploaded)
		}
	}

	// The mark accepts the upload while the claim lives and answers again for
	// a file an answered response committed, but for nothing else.
	if (claimLives && allowed) || committed {
		sm.assertErr("mark uploaded", markErr, nil)
		f.uploaded = true
		return
	}
	sm.assertErr("mark of an upload that is not allowed", markErr, store.ErrNotFound)
}

// extendResponse draws an ExtendResponseUpload call: a file being uploaded
// keeps its claim alive for one more idle window, up to a bound that starts
// again with every claim (§4.3, §9).
func (sm *reqSM) extendResponse(rt *rapid.T) {
	r := sm.target(rt, func(r *reqModel) bool {
		return (r.state == reqStateResponding || r.state == reqStateAnswered) && r.live(sm.clk.Now()) && len(r.files) > 0
	})
	if len(r.files) == 0 {
		rt.Skip("no declared file")
	}
	f := r.files[rapid.IntRange(0, len(r.files)-1).Draw(rt, "file")]
	token := r.upload
	wrongToken := rarely(rt, "wrong_upload")
	if wrongToken || token == nil {
		token = wrongReqToken()
	}

	now := sm.clk.Now()
	up, err := sm.s.ExtendResponseUpload(sm.ctx, r.id, token, f.id)
	claimLives := r.state == reqStateResponding && r.live(now)
	committed := r.state == reqStateAnswered && r.live(now) && f.uploaded
	if wrongToken || (!claimLives && !committed) {
		sm.assertErr("extend of an upload that is not allowed", err, store.ErrNotFound)
		return
	}
	sm.assertErr("extend upload", err, nil)
	if up.PaddedSize != f.padded || up.Committed != f.uploaded {
		rt.Fatalf("extend upload = %+v, want %+v", up, f)
	}
	if claimLives && !f.uploaded {
		r.respondingUntil = extendedDeadline(now, r.respondingUntil, r.respondingFirst, r.expiresAt)
	}
}

// completeResponse draws a CompleteResponse call (§4.3): the envelope is
// stored only when the claim lives and every declared file is uploaded.
func (sm *reqSM) completeResponse(rt *rapid.T) {
	r := sm.target(rt, func(r *reqModel) bool {
		return r.state == reqStateResponding && r.live(sm.clk.Now()) && r.allUploaded()
	})

	wrongToken := rarely(rt, "wrong_upload")
	empty := rarely(rt, "empty_envelope")
	envelope := reqBytes(rt, "envelope", rapid.IntRange(1, 32).Draw(rt, "envelope_len"))
	if empty {
		envelope = nil
	}
	token := r.upload
	if wrongToken || token == nil {
		token = wrongReqToken()
	}

	now := sm.clk.Now()
	err := sm.s.CompleteResponse(sm.ctx, r.id, token, envelope)

	switch {
	case empty:
		sm.assertErr("complete response with an empty envelope", err, store.ErrInvalid)
	case r.state == reqStateResponding && r.live(now) && !wrongToken && r.allUploaded():
		sm.assertErr("complete response", err, nil)
		r.state = reqStateAnswered
		r.envelope = envelope
	default:
		sm.assertErr("complete response of a claim that cannot finish", err, store.ErrNotFound)
	}
}

// readResponse draws a ReadResponse call (§4.3): it spends the single view,
// returns the envelope and one download grant per declared file, and deletes
// the record.
func (sm *reqSM) readResponse(rt *rapid.T) {
	r := sm.target(rt, sm.liveWith(reqStateAnswered))

	wrongToken := rarely(rt, "wrong_read")
	token := r.readToken
	if wrongToken || token == nil {
		token = wrongReqToken()
	}

	now := sm.clk.Now()
	rr, err := sm.s.ReadResponse(sm.ctx, r.id, token)

	if r.state != reqStateAnswered || !r.live(now) || wrongToken {
		sm.assertErr("read of a response that is not there", err, store.ErrNotFound)
		return
	}
	sm.assertErr("read response", err, nil)
	sm.applyRead(rt, r, rr, now)
}

// applyRead records a successful read in the model: the record is gone, one
// grant per declared file lives for min(now + GrantTTL, expiry) and the
// tombstone keeps a file response's blobs alive (§4.3, §6.1).
func (sm *reqSM) applyRead(rt *rapid.T, r *reqModel, rr store.ResponseRead, now time.Time) {
	rt.Helper()
	if !bytes.Equal(rr.Envelope, r.envelope) {
		rt.Fatalf("read response: envelope = %x, want %x", rr.Envelope, r.envelope)
	}
	// A completed response never loses a declared file, and the grants cover
	// exactly those files, in declaration order (§4.3).
	if len(rr.FileGrants) != len(r.files) {
		rt.Fatalf("read response: %d grants, want %d", len(rr.FileGrants), len(r.files))
	}
	grantExpiry := now.Add(store.GrantTTL)
	if r.expiresAt.Before(grantExpiry) {
		grantExpiry = r.expiresAt
	}
	for i, f := range r.files {
		g := rr.FileGrants[i]
		if !bytes.Equal(g.FileID, f.id) {
			rt.Fatalf("read response: grant %d file = %x, want %x", i, g.FileID, f.id)
		}
		if len(g.Grant.Token) != store.TokenSize {
			rt.Fatalf("read response: grant %d token = %d bytes, want %d", i, len(g.Grant.Token), store.TokenSize)
		}
		if !g.Grant.ExpiresAt.Equal(grantExpiry) {
			rt.Fatalf("read response: grant %d expiresAt = %v, want %v", i, g.Grant.ExpiresAt, grantExpiry)
		}
		r.grants = append(r.grants, reqModelGrant{fileID: g.FileID, token: g.Grant.Token, expiresAt: grantExpiry})
	}
	r.state = reqStateGone
	if len(r.files) > 0 {
		r.tombstoneUntil = grantExpiry
	}
}

// responseMeta draws a ResponseMeta call (§4.3): the declared padded sizes of
// an answered response, for the read token, without spending the view.
func (sm *reqSM) responseMeta(rt *rapid.T) {
	r := sm.target(rt, sm.liveWith(reqStateAnswered))

	wrongToken := rarely(rt, "wrong_read")
	token := r.readToken
	if wrongToken || token == nil {
		token = wrongReqToken()
	}

	meta, err := sm.s.ResponseMeta(sm.ctx, r.id, token)
	if r.state != reqStateAnswered || !r.live(sm.clk.Now()) || wrongToken {
		sm.assertErr("meta of a response that is not there", err, store.ErrNotFound)
		return
	}
	sm.assertErr("response meta", err, nil)
	if !meta.ExpiresAt.Equal(r.expiresAt) {
		rt.Fatalf("response meta: expiresAt = %v, want %v", meta.ExpiresAt, r.expiresAt)
	}
	if len(meta.Files) != len(r.files) {
		rt.Fatalf("response meta: %d files, want %d", len(meta.Files), len(r.files))
	}
	for i, f := range r.files {
		if !bytes.Equal(meta.Files[i].FileID, f.id) || meta.Files[i].PaddedSize != f.padded {
			rt.Fatalf("response meta: file %d = {%x %d}, want {%x %d}",
				i, meta.Files[i].FileID, meta.Files[i].PaddedSize, f.id, f.padded)
		}
	}
}

// abandonedResponseFile draws an AbandonedResponseFile call (§6.2): only the
// files of a lapsed claim are collectable, and only after the grace window.
func (sm *reqSM) abandonedResponseFile(rt *rapid.T) {
	r := sm.target(rt, func(r *reqModel) bool {
		return r.live(sm.clk.Now()) && !r.lapseForgotten
	})

	now := sm.clk.Now()
	if !r.live(now) {
		// A dead request answers from the tombstone and the record, never
		// from the lapsed set, and an expired request's blobs are collectable
		// anyway, so this corner is not asserted (§6.2).
		rt.Skip("dead request")
	}
	if r.lapseForgotten {
		// Past the hold window the memory store has dropped the lapsed ids
		// while the Valkey hash is still alive: its TTL is physical and the
		// injected clock runs in the past. The answer is backend-specific.
		rt.Skip("lapse hold window passed")
	}

	// Draw a file id from the lapsed claim, from the live claim, or one no
	// claim ever declared. The candidates keep a fixed order, so a replay
	// draws the same file id.
	candidates := make([][]byte, 0, len(r.lapsed)+len(r.files)+1)
	for _, l := range r.lapsed {
		candidates = append(candidates, l.id)
	}
	for _, f := range r.files {
		candidates = append(candidates, f.id)
	}
	candidates = append(candidates, unknownFileID())
	fileID := candidates[rapid.IntRange(0, len(candidates)-1).Draw(rt, "file")]

	got, err := sm.s.AbandonedResponseFile(sm.ctx, r.id, fileID)
	sm.assertErr("abandoned response file", err, nil)
	collectAt, lapsed := r.lapsedAt(fileID)
	want := lapsed && !now.Before(collectAt)
	if got != want {
		rt.Fatalf("abandoned response file (%s): got %v, want %v", r.state, got, want)
	}
}

// advanceClock moves the injected clock across the pending window, the
// response window, the grace and hold of a lapse, the grant TTL and the
// request TTL, and materializes every reservation the move lapsed.
func (sm *reqSM) advanceClock(rt *rapid.T) {
	d := rapid.SampledFrom([]time.Duration{
		time.Second,
		store.PendingTTL - time.Minute,
		store.PendingTTL,
		store.PendingTTL + time.Second,
		store.GrantTTL - time.Second,
		store.GrantTTL,
		store.GrantTTL + time.Second,
		store.LapseGrace - time.Minute,
		store.LapseGrace,
		store.LapseGrace + time.Minute,
		store.LapseHold,
		time.Hour,
		24 * time.Hour,
		7 * 24 * time.Hour,
		store.MaxExpiry,
	}).Draw(rt, "advance")
	if rapid.Bool().Draw(rt, "random_advance") {
		secs := rapid.IntRange(1, 31*24*3600).Draw(rt, "random_secs")
		d = time.Duration(secs) * time.Second
	}
	sm.clk.Advance(d)
	sm.applyTime(rt)
}

// applyTime brings the model up to the current instant and materializes the
// reservation windows the clock passed.
func (sm *reqSM) applyTime(rt *rapid.T) {
	now := sm.clk.Now()
	for _, r := range sm.reqs {
		if r.state != reqStateGone && !r.live(now) {
			r.state = reqStateGone
		}
		r.dropLapsed(now)
		if r.state != reqStateResponding || now.Before(r.respondingUntil) {
			continue
		}
		// The claim lapsed: the request is open again (§4.3) and its file ids
		// are recorded for the janitor (§6.2). The lapsing call runs at this
		// same instant so both backends record the same collect-at time: the
		// memory store lapses on the first call of any kind, the Valkey
		// scripts only on the ones that prepend the lapse prelude.
		r.lapse(now)
		pk, err := sm.s.RequestKey(sm.ctx, r.id, r.respondToken)
		sm.assertErr("materialize a lapsed claim", err, nil)
		if !bytes.Equal(pk, r.pk) {
			rt.Fatalf("materialize a lapsed claim: pk mismatch")
		}
	}
}

// ---- invariants -----------------------------------------------------------

// checkInvariants runs before and after every action and compares the store
// with the model on the facts the model cannot infer from a single call: the
// existence of the record, the request tombstone and the fate of every held
// download grant.
func (sm *reqSM) checkInvariants(rt *rapid.T) {
	now := sm.clk.Now()
	wrongToken := bytes.Repeat([]byte{0xEE}, store.TokenSize)

	for _, r := range sm.reqs {
		if r.state != reqStateGone && !r.live(now) {
			r.state = reqStateGone
		}

		alive, err := sm.s.ExistsRequest(sm.ctx, r.id)
		if err != nil {
			rt.Fatalf("exists request: %v", err)
		}
		if want := r.live(now); alive != want {
			rt.Fatalf("exists request (%s, expiresAt %v): got %v, want %v", r.state, r.expiresAt, alive, want)
		}

		tombstone, err := sm.s.HasRequestTombstone(sm.ctx, r.id)
		if err != nil {
			rt.Fatalf("request tombstone: %v", err)
		}
		if want := now.Before(r.tombstoneUntil); tombstone != want {
			rt.Fatalf("request tombstone (%s): got %v, want %v", r.state, tombstone, want)
		}

		// No grant was ever handed out for a file id the caller did not
		// receive a grant for: a wrong token never unlocks anything (§4.3).
		fileID := unknownFileID()
		if len(r.files) > 0 {
			fileID = r.files[rapid.IntRange(0, len(r.files)-1).Draw(rt, "sweep_file")].id
		}
		if err := sm.s.RequestFileGrant(sm.ctx, r.id, fileID, wrongToken); !errors.Is(err, store.ErrNotFound) {
			rt.Fatalf("wrong grant: %v, want ErrNotFound", err)
		}
		sm.checkBlockedWrites(rt, r, now)

		// A grant lives for min(now + GrantTTL, request expiry) and unlocks
		// only its own file (§6.1).
		for i, g := range r.grants {
			err := sm.s.RequestFileGrant(sm.ctx, r.id, g.fileID, g.token)
			if now.Before(g.expiresAt) {
				sm.assertErr("held grant", err, nil)
			} else {
				sm.assertErr("expired grant", err, store.ErrNotFound)
			}
			if len(r.grants) > 1 {
				other := r.grants[(i+1)%len(r.grants)].fileID
				if !bytes.Equal(other, g.fileID) {
					if err := sm.s.RequestFileGrant(sm.ctx, r.id, other, g.token); !errors.Is(err, store.ErrNotFound) {
						rt.Fatalf("grant for the wrong file: %v, want ErrNotFound", err)
					}
				}
			}
		}
	}
}

// ---- runner ---------------------------------------------------------------

// probeFiles is a valid one-file declaration the blocked-write probes can
// send: the file id is one no claim ever declared, so a store that wrongly
// accepted the claim would answer with a different state, not with ErrInvalid.
func probeFiles() []store.DeclaredFile {
	return []store.DeclaredFile{{FileID: unknownFileID(), PaddedSize: 512}}
}

// checkBlockedWrites probes the writes the model says must be refused right
// now, so "a claim blocks every other respond and claim", "a response cannot
// be completed while a declared file has no blob" and "first write wins" are
// checked after every action and not only when an action draws them.
func (sm *reqSM) checkBlockedWrites(rt *rapid.T, r *reqModel, now time.Time) {
	rt.Helper()
	if !r.live(now) {
		return
	}
	probe := []byte{0x01, 0x02}

	switch r.state {
	case reqStateOpen:
		return
	case reqStateResponding:
		// The sender who claimed the response owns it: a text response and a
		// second claim are refused while the claim lives (§4.3).
		sm.assertErr("text respond while a claim lives",
			sm.s.Respond(sm.ctx, r.id, r.respondToken, probe), store.ErrNotFound)
		_, err := sm.s.ReserveResponse(sm.ctx, r.id, r.respondToken, probeFiles(), 0, store.PendingTTL)
		sm.assertErr("second claim of a claimed response", err, store.ErrNotFound)
		// Every declared file needs a blob before the response can complete.
		if !r.allUploaded() {
			sm.assertErr("complete with a declared file missing",
				sm.s.CompleteResponse(sm.ctx, r.id, r.upload, probe), store.ErrNotFound)
		}
	case reqStateAnswered:
		// First write wins: an answered request accepts no other response,
		// text or files (§4.3).
		sm.assertErr("text respond after a response landed",
			sm.s.Respond(sm.ctx, r.id, r.respondToken, probe), store.ErrNotFound)
		_, err := sm.s.ReserveResponse(sm.ctx, r.id, r.respondToken, probeFiles(), 0, store.PendingTTL)
		sm.assertErr("claim after a response landed", err, store.ErrNotFound)
		// The reservation's upload token only re-acknowledges a committed
		// file: it cannot complete the response a second time (§4.3).
		if r.upload != nil {
			sm.assertErr("second completion of an answered response",
				sm.s.CompleteResponse(sm.ctx, r.id, r.upload, probe), store.ErrNotFound)
		}
	case reqStatePending, reqStateGone:
		return
	}
}

// newReqSMState returns a state machine with a fresh store and clock.
func newReqSMState(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.RequestStore) *reqSM {
	t.Helper()
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return &reqSM{
		t:   t,
		ctx: t.Context(),
		s:   newStore(t, clk),
		clk: clk,
	}
}

// runRequestStateMachine generates action sequences against a request store
// and compares every outcome with the model. It runs once per rapid.Check
// invocation; rapid shrinks failing sequences automatically.
func runRequestStateMachine(t *testing.T, newStore func(t *testing.T, clock store.Clock) store.RequestStore) {
	t.Helper()

	rapid.Check(t, func(rt *rapid.T) {
		sm := newReqSMState(t, newStore)
		// One or two requests in drawn lifecycle stages: a generated sequence
		// is only ~30 actions long, so it starts near the state it explores.
		for range rapid.IntRange(1, 2).Draw(rt, "seed_count") {
			sm.seedRequest(rt)
		}
		actions := map[string]func(*rapid.T){
			"reserveRequest":   sm.reserveRequest,
			"completeRequest":  sm.completeRequest,
			"requestKey":       sm.requestKey,
			"respond":          sm.respond,
			"claimResponse":    sm.claimResponse,
			"uploadFile":       sm.uploadResponseFile,
			"completeResponse": sm.completeResponse,
			"extendResponse":   sm.extendResponse,
			"readResponse":     sm.readResponse,
			"responseMeta":     sm.responseMeta,
			"abandonedFile":    sm.abandonedResponseFile,
			"advanceClock":     sm.advanceClock,
			// The empty key is rapid's invariant hook: it runs before and
			// after every action.
			"": sm.checkInvariants,
		}
		rt.Repeat(actions)
	})
}
