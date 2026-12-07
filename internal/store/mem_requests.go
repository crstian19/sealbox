package store

import (
	"container/heap"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"sync"
	"time"
)

// reqMemStore is the in-memory RequestStore for development and tests. One
// mutex guards the map, the expiry heap and the grants, so Respond,
// ReserveResponse, CompleteResponse and ReadResponse are atomic: two
// concurrent senders cannot both win and two readers cannot both spend the
// single view (§4.3).
type reqMemStore struct {
	clock      Clock
	mu         sync.Mutex
	reqs       map[string]*memRequest
	tombstones map[string]time.Time
	grants     map[[sha256.Size]byte]*reqMemGrant
	expHeap    reqExpHeap
}

// memRequest is one request record (§6.1 sb:{<id>}:q).
type memRequest struct {
	id            string
	creatorHash   [sha256.Size]byte
	respondHash   [sha256.Size]byte
	readHash      [sha256.Size]byte
	uploadHash    [sha256.Size]byte
	hasUpload     bool
	pk            []byte
	envelope      []byte
	state         RequestState
	pendingUntil  time.Time
	expiresAt     time.Time
	respondingEnd time.Time
	files         []memFile
	// lapsed holds the file ids of response reservations that ended without
	// completing, mapped to the moment their blob becomes collectable
	// (§6.2). lapseHoldUntil mirrors the physical TTL of the Valkey lapsed
	// hash, so both backends forget the same entries at the same logical
	// time.
	lapsed         map[[IDSize]byte]time.Time
	lapseHoldUntil time.Time
}

// reqMemGrant is one request download grant (§4.3): the file it unlocks and
// the moment it dies. Grants are looked up by the hash of the raw token,
// never by the raw token.
type reqMemGrant struct {
	id        string
	fileID    []byte
	expiresAt time.Time
}

// NewRequestMemory returns an in-memory RequestStore. It is safe for
// concurrent use; every state change is atomic (§4.3).
func NewRequestMemory(clock Clock) RequestStore {
	return &reqMemStore{
		clock:      clock,
		reqs:       make(map[string]*memRequest),
		tombstones: make(map[string]time.Time),
		grants:     make(map[[sha256.Size]byte]*reqMemGrant),
	}
}

// reqExpKind names the map an expired heap entry belongs to.
type reqExpKind uint8

const (
	reqExpRecord reqExpKind = iota
	reqExpGrant
	reqExpTombstone
)

// reqExpEntry is one heap element: the deadline a record, grant or tombstone
// expires at and the key that identifies it.
type reqExpEntry struct {
	deadline time.Time
	kind     reqExpKind
	key      string
	hash     [sha256.Size]byte
}

// reqExpHeap is a min-heap of reqExpEntry, ordered by deadline. A record's
// deadline moves from pendingUntil to expiresAt when it is completed, so the
// heap can hold stale entries for the same key; expireDue skips those.
type reqExpHeap []reqExpEntry

func (h reqExpHeap) Len() int           { return len(h) }
func (h reqExpHeap) Less(i, j int) bool { return h[i].deadline.Before(h[j].deadline) }
func (h reqExpHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *reqExpHeap) Push(x any)        { *h = append(*h, x.(reqExpEntry)) }
func (h *reqExpHeap) Pop() any {
	old := *h
	n := len(old)
	e := old[n-1]
	*h = old[:n-1]
	return e
}

// requestDeadline returns the time a record expires at: pending records use
// the short pending window, open, responding and answered records use the
// request TTL (§4.3).
func requestDeadline(r *memRequest) time.Time {
	if r.state == RequestStatePending {
		return r.pendingUntil
	}
	return r.expiresAt
}

// ReserveRequest creates a pending record (§4.2). The creator token is
// returned once; only its hash is stored.
func (s *reqMemStore) ReserveRequest(ctx context.Context) (RequestReserved, error) {
	if err := ctx.Err(); err != nil {
		return RequestReserved{}, err
	}
	id, err := randomRequestBytes(IDSize)
	if err != nil {
		return RequestReserved{}, err
	}
	creator, err := randomRequestBytes(TokenSize)
	if err != nil {
		return RequestReserved{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	s.expireDue(now)
	rec := &memRequest{
		id:           string(id),
		creatorHash:  sha256.Sum256(creator),
		state:        RequestStatePending,
		pendingUntil: now.Add(PendingTTL),
	}
	s.reqs[rec.id] = rec
	heap.Push(&s.expHeap, reqExpEntry{deadline: rec.pendingUntil, kind: reqExpRecord, key: rec.id})
	return RequestReserved{ID: ID(id), CreatorToken: creator}, nil
}

// CompleteRequest turns a pending record open with the public key, token
// hashes and TTL (§4.2).
func (s *reqMemStore) CompleteRequest(ctx context.Context, id ID, creatorToken []byte, c RequestCompletion) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	if err := ValidateRequestCompletion(c); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	now := s.clock.Now()
	rec := s.live(string(id), now)
	if rec == nil || rec.state != RequestStatePending {
		return ErrNotFound
	}
	if !hashEq(creatorToken, rec.creatorHash) {
		return ErrNotFound
	}
	copy(rec.respondHash[:], c.RespondHash)
	copy(rec.readHash[:], c.ReadHash)
	rec.pk = clone(c.PK)
	rec.state = RequestStateOpen
	rec.expiresAt = now.Add(c.TTL)
	heap.Push(&s.expHeap, reqExpEntry{deadline: rec.expiresAt, kind: reqExpRecord, key: rec.id})
	return nil
}

// RequestKey returns the public key for the respond token while open (§4.2).
func (s *reqMemStore) RequestKey(ctx context.Context, id ID, respondToken []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validID(id) {
		return nil, ErrNotFound
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	rec := s.live(string(id), s.clock.Now())
	if rec == nil || rec.state != RequestStateOpen {
		return nil, ErrNotFound
	}
	if !hashEq(respondToken, rec.respondHash) {
		return nil, ErrNotFound
	}
	return clone(rec.pk), nil
}

// Respond stores a text-only response and turns the record answered (§4.3).
// The whole check-and-write runs under one mutex, so exactly one of N
// concurrent responders wins; the rest get ErrNotFound. A record whose
// response is already in progress (responding) rejects a text response: the
// sender who reserved it owns it.
func (s *reqMemStore) Respond(ctx context.Context, id ID, respondToken []byte, envelope []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	if len(envelope) == 0 {
		return ErrInvalidf("envelope is empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	rec := s.live(string(id), s.clock.Now())
	if rec == nil || rec.state != RequestStateOpen {
		return ErrNotFound
	}
	if !hashEq(respondToken, rec.respondHash) {
		return ErrNotFound
	}
	rec.envelope = clone(envelope)
	rec.state = RequestStateAnswered
	return nil
}

// ReserveResponse claims the response for one sender and returns the upload
// token of the reservation (§4.3). It is the first write: a second sender gets
// ErrNotFound while the reservation lives.
func (s *reqMemStore) ReserveResponse(ctx context.Context, id ID, respondToken []byte, files []DeclaredFile, window time.Duration) (ResponseReserved, error) {
	if err := ctx.Err(); err != nil {
		return ResponseReserved{}, err
	}
	if !validID(id) {
		return ResponseReserved{}, ErrNotFound
	}
	if window <= 0 {
		return ResponseReserved{}, ErrInvalidf("response window out of range")
	}
	if err := ValidateResponseFiles(files); err != nil {
		return ResponseReserved{}, err
	}
	upload, err := randomRequestBytes(TokenSize)
	if err != nil {
		return ResponseReserved{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	now := s.clock.Now()
	rec := s.live(string(id), now)
	if rec == nil || rec.state != RequestStateOpen {
		return ResponseReserved{}, ErrNotFound
	}
	if !hashEq(respondToken, rec.respondHash) {
		return ResponseReserved{}, ErrNotFound
	}
	end := now.Add(window)
	if rec.expiresAt.Before(end) {
		end = rec.expiresAt
	}
	declared := make([]memFile, len(files))
	for i, f := range files {
		declared[i] = memFile{fileID: clone(f.FileID), paddedSize: f.PaddedSize}
	}
	rec.state = RequestStateResponding
	rec.uploadHash = sha256.Sum256(upload)
	rec.hasUpload = true
	rec.respondingEnd = end
	rec.files = declared
	// A file this claim declares is live again: its blob must not be treated
	// as the leftovers of an earlier lapsed reservation (§6.2).
	for _, f := range declared {
		delete(rec.lapsed, lapsedKey(f.fileID))
	}
	return ResponseReserved{UploadToken: upload, ExpiresAt: end}, nil
}

// ResponseMeta returns the declared padded sizes for the read token once the
// response is complete (§4.3). It never burns and never returns the envelope.
func (s *reqMemStore) ResponseMeta(ctx context.Context, id ID, readToken []byte) (ResponseMeta, error) {
	if err := ctx.Err(); err != nil {
		return ResponseMeta{}, err
	}
	if !validID(id) {
		return ResponseMeta{}, ErrNotFound
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	rec := s.live(string(id), s.clock.Now())
	if rec == nil || rec.state != RequestStateAnswered {
		return ResponseMeta{}, ErrNotFound
	}
	if !hashEq(readToken, rec.readHash) {
		return ResponseMeta{}, ErrNotFound
	}
	meta := ResponseMeta{ExpiresAt: rec.expiresAt}
	if len(rec.files) > 0 {
		meta.Files = make([]MetaFile, len(rec.files))
		for i, f := range rec.files {
			meta.Files[i] = MetaFile{FileID: clone(f.fileID), PaddedSize: f.paddedSize}
		}
	}
	return meta, nil
}

// DeclaredResponseFilePaddedSize returns the declared size of one file of the
// in-progress response (§4.3).
func (s *reqMemStore) DeclaredResponseFilePaddedSize(ctx context.Context, id ID, uploadToken []byte, fileID []byte) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !validID(id) {
		return 0, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	rec := s.live(string(id), s.clock.Now())
	if rec == nil || rec.state != RequestStateResponding || !rec.hasUpload {
		return 0, ErrNotFound
	}
	if !hashEq(uploadToken, rec.uploadHash) {
		return 0, ErrNotFound
	}
	for i := range rec.files {
		if equalBytes(rec.files[i].fileID, fileID) {
			return rec.files[i].paddedSize, nil
		}
	}
	return 0, ErrNotFound
}

// MarkResponseFileUploaded marks one declared response file uploaded (§4.3).
func (s *reqMemStore) MarkResponseFileUploaded(ctx context.Context, id ID, uploadToken []byte, fileID []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	rec := s.live(string(id), s.clock.Now())
	if rec == nil || rec.state != RequestStateResponding || !rec.hasUpload {
		return ErrNotFound
	}
	if !hashEq(uploadToken, rec.uploadHash) {
		return ErrNotFound
	}
	found := false
	for i := range rec.files {
		if equalBytes(rec.files[i].fileID, fileID) {
			rec.files[i].uploaded = true
			found = true
		}
	}
	if !found {
		return ErrNotFound
	}
	return nil
}

// CompleteResponse stores the response envelope and turns the record answered
// (§4.3), only when every declared file is uploaded.
func (s *reqMemStore) CompleteResponse(ctx context.Context, id ID, uploadToken []byte, envelope []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	if len(envelope) == 0 {
		return ErrInvalidf("envelope is empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	rec := s.live(string(id), s.clock.Now())
	if rec == nil || rec.state != RequestStateResponding || !rec.hasUpload {
		return ErrNotFound
	}
	if !hashEq(uploadToken, rec.uploadHash) {
		return ErrNotFound
	}
	if !allRequestFilesUploaded(rec.files) {
		return ErrNotFound
	}
	rec.envelope = clone(envelope)
	rec.state = RequestStateAnswered
	// The upload token dies with the reservation: only its hash remains and
	// the answered state rejects it everywhere (§4.3).
	rec.hasUpload = false
	rec.uploadHash = [sha256.Size]byte{}
	return nil
}

// ReadResponse returns the envelope, creates one download grant per declared
// file and deletes the record (§4.3, one view). Exactly one of N concurrent
// readers can win: the check, the grants and the delete run under the same
// mutex. A tombstone keeps the blobs alive for GrantTTL so the downloads can
// finish (§6.2).
func (s *reqMemStore) ReadResponse(ctx context.Context, id ID, readToken []byte) (ResponseRead, error) {
	if err := ctx.Err(); err != nil {
		return ResponseRead{}, err
	}
	if !validID(id) {
		return ResponseRead{}, ErrNotFound
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	now := s.clock.Now()
	rec := s.live(string(id), now)
	if rec == nil || rec.state != RequestStateAnswered {
		return ResponseRead{}, ErrNotFound
	}
	if !hashEq(readToken, rec.readHash) {
		return ResponseRead{}, ErrNotFound
	}

	grantExpiry := now.Add(GrantTTL)
	if rec.expiresAt.Before(grantExpiry) {
		grantExpiry = rec.expiresAt
	}
	// Create every grant before deleting the record: a random failure must
	// not leave a half-read response with no way back.
	created := make([][sha256.Size]byte, 0, len(rec.files))
	undo := func() {
		for _, h := range created {
			delete(s.grants, h)
		}
	}
	grants := make([]FileGrant, 0, len(rec.files))
	for _, f := range rec.files {
		raw, err := randomRequestBytes(TokenSize)
		if err != nil {
			undo()
			return ResponseRead{}, err
		}
		h := sha256.Sum256(raw)
		s.grants[h] = &reqMemGrant{id: rec.id, fileID: clone(f.fileID), expiresAt: grantExpiry}
		heap.Push(&s.expHeap, reqExpEntry{deadline: grantExpiry, kind: reqExpGrant, key: rec.id, hash: h})
		created = append(created, h)
		grants = append(grants, FileGrant{
			FileID: clone(f.fileID),
			Grant:  Grant{Token: raw, ExpiresAt: grantExpiry},
		})
	}

	env := clone(rec.envelope)
	delete(s.reqs, rec.id)
	if len(rec.files) > 0 {
		s.tombstones[rec.id] = grantExpiry
		heap.Push(&s.expHeap, reqExpEntry{deadline: grantExpiry, kind: reqExpTombstone, key: rec.id})
	}
	return ResponseRead{Envelope: env, FileGrants: grants}, nil
}

// RequestFileGrant reports whether the grant is a live download grant for
// exactly this request id and file id (§4.3).
func (s *reqMemStore) RequestFileGrant(ctx context.Context, id ID, fileID []byte, grant []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	now := s.clock.Now()
	g := s.grants[hash(grant)]
	if g == nil || g.id != string(id) || !g.expiresAt.After(now) {
		return ErrNotFound
	}
	if !equalBytes(g.fileID, fileID) {
		return ErrNotFound
	}
	return nil
}

// ExistsRequest reports whether the request has a live record in any state
// (§6.2).
func (s *reqMemStore) ExistsRequest(ctx context.Context, id ID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !validID(id) {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	return s.live(string(id), s.clock.Now()) != nil, nil
}

// HasRequestTombstone reports whether the request has a live tombstone
// (§6.1, §6.2).
func (s *reqMemStore) HasRequestTombstone(ctx context.Context, id ID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !validID(id) {
		return false, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	s.expireDue(now)
	exp, ok := s.tombstones[string(id)]
	return ok && exp.After(now), nil
}

// AbandonedResponseFile reports whether the file id belongs to a lapsed
// response reservation and the grace window has passed (§6.2). Asking lapses
// a reservation whose window ended, so the record is up to date whichever
// call arrives first.
func (s *reqMemStore) AbandonedResponseFile(ctx context.Context, id ID, fileID []byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !validID(id) || len(fileID) != IDSize {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	s.expireDue(now)
	rec := s.live(string(id), now)
	if rec == nil {
		return false, nil
	}
	collectAt, ok := rec.lapsed[lapsedKey(fileID)]
	return ok && !now.Before(collectAt), nil
}

// lapsedKey is the map key of one abandoned response file id.
func lapsedKey(fileID []byte) [IDSize]byte {
	var k [IDSize]byte
	copy(k[:], fileID)
	return k
}

// live returns the record if it exists and has not passed its deadline, and
// lapses a response reservation whose window ended back to open. Expired
// records are deleted here so every entry point sees the same state.
func (s *reqMemStore) live(key string, now time.Time) *memRequest {
	rec := s.reqs[key]
	if rec == nil {
		return nil
	}
	if !now.Before(requestDeadline(rec)) {
		delete(s.reqs, key)
		return nil
	}
	if rec.state == RequestStateResponding && !now.Before(rec.respondingEnd) {
		// The reservation lapsed without completing: reopen the request so
		// an abandoned upload cannot lock it until the request TTL (§4.3),
		// and remember its files so the janitor can collect their blobs
		// (§6.2).
		rec.lapse(now)
	}
	if !rec.lapseHoldUntil.IsZero() && !now.Before(rec.lapseHoldUntil) {
		rec.lapsed = nil
		rec.lapseHoldUntil = time.Time{}
	}
	return rec
}

// lapse turns a lapsed response reservation back into an open request and
// records the file ids it declared, so the janitor can collect their blobs
// once LapseGrace has passed (§6.2).
func (r *memRequest) lapse(now time.Time) {
	collectAt := now.Add(LapseGrace)
	if r.lapsed == nil {
		r.lapsed = make(map[[IDSize]byte]time.Time, len(r.files))
	}
	for _, f := range r.files {
		r.lapsed[lapsedKey(f.fileID)] = collectAt
	}
	r.lapseHoldUntil = now.Add(LapseGrace + LapseHold)
	r.state = RequestStateOpen
	r.files = nil
	r.hasUpload = false
	r.uploadHash = [sha256.Size]byte{}
	r.respondingEnd = time.Time{}
}

// expireDue pops the min-heap while the head entry is due and removes what it
// points at. A stale record entry (the record moved its deadline, or is still
// responding) is skipped.
func (s *reqMemStore) expireDue(now time.Time) {
	for s.expHeap.Len() > 0 && !s.expHeap[0].deadline.After(now) {
		e := heap.Pop(&s.expHeap).(reqExpEntry)
		switch e.kind {
		case reqExpRecord:
			rec := s.reqs[e.key]
			if rec == nil {
				continue
			}
			if requestDeadline(rec).After(now) {
				// Stale entry: the record was completed and now expires later.
				continue
			}
			delete(s.reqs, e.key)
		case reqExpGrant:
			if g := s.grants[e.hash]; g != nil && !g.expiresAt.After(now) {
				delete(s.grants, e.hash)
			}
		case reqExpTombstone:
			if exp, ok := s.tombstones[e.key]; ok && !exp.After(now) {
				delete(s.tombstones, e.key)
			}
		}
	}
}

// allRequestFilesUploaded reports whether every declared response file has a
// blob (§4.3).
func allRequestFilesUploaded(files []memFile) bool {
	for _, f := range files {
		if !f.uploaded {
			return false
		}
	}
	return true
}

// randomRequestBytes is the only source of random material for requests
// (depguard: crypto/rand only, no math/rand).
func randomRequestBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// Compile-time assertion: reqMemStore implements RequestStore.
var _ RequestStore = (*reqMemStore)(nil)
