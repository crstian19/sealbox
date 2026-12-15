package store

import (
	"bytes"
	"container/heap"
	"context"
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
	clock Clock
	// stored is the instance-wide account of declared padded bytes (§9
	// SEALBOX_MAX_STORED_BYTES), shared with the secret store.
	stored     *StoredBytes
	mu         sync.Mutex
	reqs       map[string]*memRequest
	tombstones map[string]time.Time
	grants     map[[sha256.Size]byte]*reqMemGrant
	expHeap    expHeap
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
	// respondingFirst is the respondingEnd of the reservation: what bounds how
	// far uploads may move it.
	respondingFirst time.Time
	files           []memFile
	// declared is what the response holds in the stored-bytes account (§9): its
	// files and its envelope, 0 when there is no response.
	declared uint64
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
	return NewRequestMemoryWithStoredBytes(clock, NewStoredBytes(0))
}

// NewRequestMemoryWithStoredBytes returns an in-memory RequestStore whose
// declared padded bytes are accounted in bytes (§9 SEALBOX_MAX_STORED_BYTES).
// The secret store of the same instance takes the same account, so one cap
// bounds both flows.
func NewRequestMemoryWithStoredBytes(clock Clock, bytes *StoredBytes) RequestStore {
	return &reqMemStore{
		clock:      clock,
		stored:     bytes,
		reqs:       make(map[string]*memRequest),
		tombstones: make(map[string]time.Time),
		grants:     make(map[[sha256.Size]byte]*reqMemGrant),
	}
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
	id := randomBytes(IDSize)
	creator := randomBytes(TokenSize)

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
	heap.Push(&s.expHeap, expEntry{deadline: rec.pendingUntil, kind: expRecord, key: rec.id})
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
	rec.pk = bytes.Clone(c.PK)
	rec.state = RequestStateOpen
	rec.expiresAt = now.Add(c.TTL)
	heap.Push(&s.expHeap, expEntry{deadline: rec.expiresAt, kind: expRecord, key: rec.id})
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
	return bytes.Clone(rec.pk), nil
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
	size := uint64(len(envelope))
	if !s.stored.take(requestStoredKey(rec.id), size, rec.expiresAt, s.clock.Now()) {
		return ErrStoredBytesFull
	}
	rec.declared = size
	rec.envelope = bytes.Clone(envelope)
	rec.state = RequestStateAnswered
	return nil
}

// ReserveResponse claims the response for one sender and returns the upload
// token of the reservation (§4.3). It is the first write: a second sender gets
// ErrNotFound while the reservation lives.
func (s *reqMemStore) ReserveResponse(ctx context.Context, id ID, respondToken []byte, files []DeclaredFile, envelopeBytes uint64, window time.Duration) (ResponseReserved, error) {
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
	upload := randomBytes(TokenSize)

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
	total := envelopeBytes
	for i, f := range files {
		declared[i] = memFile{fileID: bytes.Clone(f.FileID), paddedSize: f.PaddedSize}
		total += f.PaddedSize
	}
	// The declared bytes and the room for the envelope are held until the reservation lapses or completes,
	// then until the response dies (§9). A refused reservation changes
	// nothing: the request stays open.
	if !s.stored.take(requestStoredKey(rec.id), total, end, now) {
		return ResponseReserved{}, ErrStoredBytesFull
	}
	rec.declared = total
	rec.state = RequestStateResponding
	rec.uploadHash = sha256.Sum256(upload)
	rec.hasUpload = true
	rec.respondingEnd = end
	rec.respondingFirst = end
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
			meta.Files[i] = MetaFile{FileID: bytes.Clone(f.fileID), PaddedSize: f.paddedSize}
		}
	}
	return meta, nil
}

// PendingResponseUpload returns what the sender declared for one response file
// and whether its blob is committed (§4.3).
func (s *reqMemStore) PendingResponseUpload(ctx context.Context, id ID, uploadToken []byte, fileID []byte) (PendingUpload, error) {
	if err := ctx.Err(); err != nil {
		return PendingUpload{}, err
	}
	if !validID(id) {
		return PendingUpload{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	rec := s.live(string(id), s.clock.Now())
	if rec == nil || !hashEq(uploadToken, rec.uploadHash) {
		return PendingUpload{}, ErrNotFound
	}
	return pendingUpload(rec.files, fileID, rec.declared, rec.state == RequestStateResponding)
}

// ExtendResponseUpload is PendingResponseUpload for an upload that runs: it
// moves the end of the reservation and of its account entry (§9).
func (s *reqMemStore) ExtendResponseUpload(ctx context.Context, id ID, uploadToken []byte, fileID []byte) (PendingUpload, error) {
	if err := ctx.Err(); err != nil {
		return PendingUpload{}, err
	}
	if !validID(id) {
		return PendingUpload{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	s.expireDue(now)
	rec := s.live(string(id), now)
	if rec == nil || !hashEq(uploadToken, rec.uploadHash) {
		return PendingUpload{}, ErrNotFound
	}
	up, err := pendingUpload(rec.files, fileID, rec.declared, rec.state == RequestStateResponding)
	if err != nil || up.Committed {
		return up, err
	}
	end := ExtendedDeadline(now, rec.respondingFirst, rec.expiresAt)
	if !end.After(rec.respondingEnd) {
		return up, nil
	}
	if !s.stored.rescore(requestStoredKey(rec.id), end, rec.declared) {
		return PendingUpload{}, ErrNotFound
	}
	rec.respondingEnd = end
	return up, nil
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
	if rec == nil {
		return ErrNotFound
	}
	if rec.state == RequestStateAnswered {
		// The reservation is over, but a file it already committed answers
		// success: a retried upload of the same file must not look like one
		// whose blob was never committed, or the caller deletes the blob the
		// first upload wrote (§4.3). The upload token hash stays on the record
		// for this check only; every other write rejects the answered state.
		if !hashEq(uploadToken, rec.uploadHash) {
			return ErrNotFound
		}
		for i := range rec.files {
			if equalBytes(rec.files[i].fileID, fileID) {
				if rec.files[i].uploaded {
					return nil
				}
				return ErrNotFound
			}
		}
		return ErrNotFound
	}
	if rec.state != RequestStateResponding || !rec.hasUpload {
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
	if !allUploaded(rec.files) {
		return ErrNotFound
	}
	// The response now lives until the request expiry, which is later than the
	// reservation window, so the global account moves its deadline first (§9).
	// An account that no longer holds the entry reclaimed those bytes already:
	// the record must not answer with its bytes outside the counter.
	if !s.stored.rescore(requestStoredKey(rec.id), rec.expiresAt, rec.declared) {
		return ErrNotFound
	}
	rec.envelope = bytes.Clone(envelope)
	rec.state = RequestStateAnswered
	// The upload token stops authorising writes when the reservation ends: the
	// answered state rejects it for every write but the mark of a file this
	// response already committed, which reads the hash to acknowledge a retried
	// upload without deleting its blob (§4.3). `hasUpload` says whether the
	// record still takes uploads, and it is false from here on.
	rec.hasUpload = false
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
	// Create every grant before deleting the record: the record is gone
	// after the delete, so a half-read response could never be retried.
	grants := make([]FileGrant, 0, len(rec.files))
	for _, f := range rec.files {
		raw := randomBytes(TokenSize)
		h := sha256.Sum256(raw)
		s.grants[h] = &reqMemGrant{id: rec.id, fileID: bytes.Clone(f.fileID), expiresAt: grantExpiry}
		heap.Push(&s.expHeap, expEntry{deadline: grantExpiry, kind: expGrant, key: rec.id, hash: h})
		grants = append(grants, FileGrant{
			FileID: bytes.Clone(f.fileID),
			Grant:  Grant{Token: raw, ExpiresAt: grantExpiry},
		})
	}

	env := bytes.Clone(rec.envelope)
	s.stored.give(requestStoredKey(rec.id))
	delete(s.reqs, rec.id)
	if len(rec.files) > 0 {
		s.tombstones[rec.id] = grantExpiry
		heap.Push(&s.expHeap, expEntry{deadline: grantExpiry, kind: expTombstone, key: rec.id})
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
		s.stored.give(requestStoredKey(rec.id))
		delete(s.reqs, key)
		return nil
	}
	if rec.state == RequestStateResponding && !now.Before(rec.respondingEnd) {
		// The reservation lapsed without completing: reopen the request so
		// an abandoned upload cannot lock it until the request TTL (§4.3),
		// and remember its files so the janitor can collect their blobs
		// (§6.2). The declared bytes go back to the global account here,
		// because the record no longer holds them (§9).
		s.stored.give(requestStoredKey(rec.id))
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
	// The lapsed reservation holds no declared bytes any more; the caller
	// returned them to the global account. The blobs it left behind are the
	// janitor's concern (§6.2).
	r.declared = 0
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
		e := heap.Pop(&s.expHeap).(expEntry)
		switch e.kind {
		case expRecord:
			rec := s.reqs[e.key]
			if rec == nil {
				continue
			}
			if requestDeadline(rec).After(now) {
				// Stale entry: the record was completed and now expires later.
				continue
			}
			s.stored.give(requestStoredKey(rec.id))
			delete(s.reqs, e.key)
		case expGrant:
			if g := s.grants[e.hash]; g != nil && !g.expiresAt.After(now) {
				delete(s.grants, e.hash)
			}
		case expTombstone:
			if exp, ok := s.tombstones[e.key]; ok && !exp.After(now) {
				delete(s.tombstones, e.key)
			}
		}
	}
}

// ReclaimExpired frees the bytes of request records whose deadline passed
// while no operation touched them (store.Reclaimer). The janitor calls it on
// every sweep; the reservation that checks the cap also reclaims its own due
// entries first.
func (s *reqMemStore) ReclaimExpired(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := s.clock.Now()
	s.mu.Lock()
	s.expireDue(now)
	s.mu.Unlock()
	s.stored.reclaim(now)
	return nil
}

// requestStoredKey is the key of a request in the global stored-bytes
// account. The prefix keeps the two in-memory stores from ever sharing an
// entry.
func requestStoredKey(id string) string { return "q:" + id }

// Compile-time assertion: reqMemStore implements RequestStore.
var _ RequestStore = (*reqMemStore)(nil)
