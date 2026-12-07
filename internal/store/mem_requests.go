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
// mutex guards the map and the expiry heap, so Respond and ReadResponse are
// atomic: two concurrent responders cannot both win (§4.3).
type reqMemStore struct {
	clock   Clock
	mu      sync.Mutex
	reqs    map[string]*memRequest
	expHeap reqExpHeap
}

// memRequest is one request record (§6.1 sb:{<id>}:q).
type memRequest struct {
	id           string
	creatorHash  [sha256.Size]byte
	respondHash  [sha256.Size]byte
	readHash     [sha256.Size]byte
	pk           []byte
	envelope     []byte
	state        RequestState
	pendingUntil time.Time
	expiresAt    time.Time
}

// NewRequestMemory returns an in-memory RequestStore. It is safe for
// concurrent use; Respond and ReadResponse are atomic (§4.3).
func NewRequestMemory(clock Clock) RequestStore {
	return &reqMemStore{
		clock: clock,
		reqs:  make(map[string]*memRequest),
	}
}

// reqExpEntry is one heap element: the deadline a record expires at and its key.
type reqExpEntry struct {
	deadline time.Time
	key      string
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
// the short pending window, open and answered records use the request TTL
// (§4.3).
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
	heap.Push(&s.expHeap, reqExpEntry{deadline: rec.pendingUntil, key: rec.id})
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
	heap.Push(&s.expHeap, reqExpEntry{deadline: rec.expiresAt, key: rec.id})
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

// Respond stores the first response and turns the record answered (§4.3).
// The whole check-and-write runs under one mutex, so exactly one of N
// concurrent responders wins; the rest get ErrNotFound.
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

// ReadResponse returns the envelope and deletes the record (§4.3, one view).
// Exactly one of N concurrent readers can win: the check and the delete run
// under the same mutex.
func (s *reqMemStore) ReadResponse(ctx context.Context, id ID, readToken []byte) ([]byte, error) {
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
	if rec == nil || rec.state != RequestStateAnswered {
		return nil, ErrNotFound
	}
	if !hashEq(readToken, rec.readHash) {
		return nil, ErrNotFound
	}
	env := clone(rec.envelope)
	delete(s.reqs, rec.id)
	return env, nil
}

// live returns the record if it exists and has not passed its deadline.
// Expired records are deleted here so every entry point sees the same state.
func (s *reqMemStore) live(key string, now time.Time) *memRequest {
	rec := s.reqs[key]
	if rec == nil {
		return nil
	}
	if !now.Before(requestDeadline(rec)) {
		delete(s.reqs, key)
		return nil
	}
	return rec
}

// expireDue pops the min-heap while the head entry is due and removes the
// record if its current deadline has passed. A stale entry (the record moved
// its deadline by being completed) is skipped.
func (s *reqMemStore) expireDue(now time.Time) {
	for s.expHeap.Len() > 0 && !s.expHeap[0].deadline.After(now) {
		e := heap.Pop(&s.expHeap).(reqExpEntry)
		rec := s.reqs[e.key]
		if rec == nil {
			continue
		}
		if requestDeadline(rec).After(now) {
			// Stale entry: the record was completed and now expires later.
			continue
		}
		delete(s.reqs, e.key)
	}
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
