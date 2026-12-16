package store

import (
	"bytes"
	"container/heap"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"sync"
	"time"

	"github.com/crstian19/sealbox/internal/suite1"
)

const (
	defaultMaxRecords = 100_000
	defaultMaxBytes   = 256 << 20 // 256 MiB
)

// NewMemory returns an in-memory Store for development and tests. It is safe
// for concurrent use; Read is atomic (§6.1). The hard caps default to
// 100 000 records and 256 MiB; an in-package test that needs a tighter cap
// sets the fields directly.
func NewMemory(clock Clock) *MemStore {
	return NewMemoryWithStoredBytes(clock, NewStoredBytes(0))
}

// NewMemoryWithStoredBytes returns an in-memory Store whose declared padded
// bytes are accounted in bytes (§9 SEALBOX_MAX_STORED_BYTES). The request
// store of the same instance takes the same account, so one cap bounds both
// flows.
func NewMemoryWithStoredBytes(clock Clock, bytes *StoredBytes) *MemStore {
	return &MemStore{
		clock:      clock,
		maxRecords: defaultMaxRecords,
		maxBytes:   defaultMaxBytes,
		stored:     bytes,
		ids:        make(map[string]*memRecord),
		receipts:   make(map[string]*memReceipt),
		tombstones: make(map[string]time.Time),
		grants:     make(map[[sha256.Size]byte]*memGrant),
		grantsByID: make(map[string]map[[sha256.Size]byte]struct{}),
		expHeap:    &expHeap{},
	}
}

// MemStore is the in-memory backend. One mutex guards every map: the read
// path holds it across check-and-decrement, so two concurrent readers of the
// last view cannot both win.
type MemStore struct {
	clock      Clock
	maxRecords int
	maxBytes   uint64
	// stored is the instance-wide account of declared padded bytes (§9
	// SEALBOX_MAX_STORED_BYTES), shared with the request store.
	stored *StoredBytes
	// bytesInUse is the account byte counter: envelope bytes plus declared
	// padded sizes (§9). It grows at Reserve/Complete and shrinks when the
	// record is removed.
	bytesInUse uint64
	mu         sync.Mutex
	ids        map[string]*memRecord
	receipts   map[string]*memReceipt
	tombstones map[string]time.Time
	grants     map[[sha256.Size]byte]*memGrant
	// grantsByID mirrors sb:{<id>}:gi: the set of outstanding grant hashes
	// per secret, so burn deletes grants without scanning (§6.1). The index
	// is kept until the last grant of the secret expires; expired entries
	// are pruned lazily when the heap pops.
	grantsByID map[string]map[[sha256.Size]byte]struct{}
	// expHeap is the expiry heap: expireDue pops the entries whose deadline
	// passed, so expiry costs O(log n + due) per call.
	expHeap *expHeap
}

// memRecord is one secret record (§6.1 sb:{<id>}:s).
type memRecord struct {
	id                string
	creatorHash       [sha256.Size]byte
	manageHash        [sha256.Size]byte
	lookupHash        [sha256.Size]byte
	readHash          [sha256.Size]byte
	srv               []byte
	envelope          []byte
	kdf               *KDFParams
	views             int
	fails             int
	completed         bool
	files             []memFile
	state             State
	createdAt         time.Time
	expiresAt         time.Time
	maxFailedAttempts int
	pendingUntil      time.Time
	// pendingFirst is the pendingUntil of the reservation: what bounds how far
	// uploads may move it.
	pendingFirst time.Time
	firstReadAt  time.Time
	burnedAt     time.Time
	// declared is the total declared padded size of the files (§9). It never
	// changes while the record lives.
	declared uint64
	// stored is what the record holds in the stored-bytes account: declared plus
	// the room for the envelope.
	stored uint64
	bytes  uint64 // envelope bytes + declared padded sizes; shrunk on record removal
}

// memFile is one declared file with its upload status (§6.1 files field).
type memFile struct {
	fileID     []byte
	paddedSize uint64
	uploaded   bool
}

// memReceipt is the status record (§3.7 sb:{<id>}:r). It lives until the
// original expiry, even after a burn or the last read. A reservation that
// expires while pending leaves no receipt (§3.7).
type memReceipt struct {
	manageHash  [sha256.Size]byte
	state       State
	viewsLeft   int
	viewsTotal  int
	createdAt   time.Time
	expiresAt   time.Time
	firstReadAt time.Time
	burnedAt    time.Time
}

// memGrant is one envelope or download grant (§6.1). Grants are looked up by
// the hash of the raw token, never by the raw token; a record index links
// every grant of one secret so a burn can delete them together (§5).
type memGrant struct {
	kind      grantKind
	id        string
	fileID    []byte
	envelope  []byte
	srv       []byte
	expiresAt time.Time
}

type grantKind uint8

const (
	grantEnvelope grantKind = iota
	grantFile
)

// Reserve validates the reservation (§9 bounds) and creates a pending record
// with server-generated id, creator token, manage token and srv (§2). When
// the store is at a hard cap (record count or bytes) it returns ErrFull.
func (s *MemStore) Reserve(ctx context.Context, r Reservation) (Reserved, error) {
	if err := ctx.Err(); err != nil {
		return Reserved{}, err
	}
	if err := ValidateReservation(r); err != nil {
		return Reserved{}, err
	}

	id := randomBytes(IDSize)
	creator := randomBytes(TokenSize)
	manage := randomBytes(TokenSize)
	srv := randomBytes(TokenSize)

	now := s.clock.Now()
	files := make([]memFile, len(r.Files))
	var declared uint64
	for i, f := range r.Files {
		files[i] = memFile{fileID: bytes.Clone(f.FileID), paddedSize: f.PaddedSize}
		declared += f.PaddedSize
	}

	idStr := string(id)
	rec := &memRecord{
		id:                idStr,
		creatorHash:       sha256.Sum256(creator),
		manageHash:        sha256.Sum256(manage),
		srv:               srv,
		views:             r.Views,
		files:             files,
		state:             StatePending,
		createdAt:         now,
		expiresAt:         now.Add(r.Expiry),
		maxFailedAttempts: r.MaxFailedAttempts,
		pendingUntil:      now.Add(PendingWindow(r.Files)),
		pendingFirst:      now.Add(PendingWindow(r.Files)),
		declared:          declared,
		stored:            declared + r.EnvelopeBytes,
		bytes:             declared,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	if len(s.ids) >= s.maxRecords {
		return Reserved{}, ErrFull
	}
	if s.bytesInUse+declared > s.maxBytes {
		return Reserved{}, ErrFull
	}
	// The global account (§9): the declared bytes are held from the pending
	// window on, or until the expiry when that is shorter, so a reservation
	// that never completes gives them back on time.
	deadline := rec.pendingUntil
	if rec.expiresAt.Before(deadline) {
		deadline = rec.expiresAt
	}
	if !s.stored.take(secretStoredKey(idStr), rec.stored, deadline, now) {
		return Reserved{}, ErrStoredBytesFull
	}
	s.bytesInUse += declared
	s.ids[idStr] = rec
	heap.Push(s.expHeap, expEntry{deadline: rec.pendingUntil, kind: expRecord, key: idStr})
	// No receipt yet: a reservation that expires while pending leaves no
	// receipt (§3.7). The receipt starts when the secret becomes ready.
	return Reserved{ID: ID(id), CreatorToken: creator, ManageToken: manage, Srv: bytes.Clone(srv)}, nil
}

// Complete stores the token hashes, metadata and envelope while pending and
// turns the record ready when every declared file is uploaded (§3.1). When
// the store is at a hard cap it returns ErrFull and leaves the record
// untouched.
func (s *MemStore) Complete(ctx context.Context, id ID, creatorToken []byte, c Completion) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	if len(c.LookupHash) != sha256.Size || len(c.ReadHash) != sha256.Size {
		return ErrInvalidf("token hashes must be %d bytes", sha256.Size)
	}
	if len(c.Envelope) == 0 {
		return ErrInvalidf("envelope is empty")
	}

	// Validate all inputs before writing anything to the record.
	// An invalid Complete must leave the record untouched (a later valid
	// Complete works and Meta shows only the valid data).
	if c.KDF != nil {
		desc := suite1.KDFDesc{
			MemoryKiB: c.KDF.MemoryKiB,
			Time:      c.KDF.Time,
			Threads:   c.KDF.Threads,
			Salt:      c.KDF.Salt,
		}
		// c.KDF != nil means the client wants a password. A zero-value KDF
		// is rejected: it signals a bug on the client side, not "no password".
		if !desc.Set() {
			return ErrInvalidf("kdf params: non-nil KDFParams is all zero")
		}
		if err := desc.Validate(); err != nil {
			return ErrInvalidf("kdf params: %v", err)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	rec := s.live(string(id), s.clock.Now())
	if rec == nil || rec.state != StatePending {
		return ErrNotFound
	}
	if !hashEq(creatorToken, rec.creatorHash) {
		return ErrNotFound
	}
	if s.bytesInUse+uint64(len(c.Envelope)) > s.maxBytes {
		return ErrFull
	}
	// Ready requires both completed and all files uploaded (§3.1). Files are
	// built from rec.files by Meta(), never from client input; upload status
	// comes from MarkFileUploaded only (§3.1 step 5).
	ready := allUploaded(rec.files)
	if ready && !s.stored.rescore(secretStoredKey(rec.id), rec.expiresAt, rec.stored) {
		// The account no longer holds this record: its bytes are already back,
		// so the record cannot grow its life to the expiry with them outside
		// the counter. Answer the uniform not-found and write nothing.
		return ErrNotFound
	}
	// All inputs validated: now assign every field. A second Complete while
	// pending fully replaces the first.
	copy(rec.lookupHash[:], c.LookupHash)
	copy(rec.readHash[:], c.ReadHash)
	if c.KDF == nil {
		rec.kdf = nil
	} else {
		kdfCopy := *c.KDF
		kdfCopy.Salt = bytes.Clone(c.KDF.Salt)
		rec.kdf = &kdfCopy
	}
	s.bytesInUse -= rec.bytes
	rec.bytes = rec.declared + uint64(len(c.Envelope))
	s.bytesInUse += rec.bytes
	rec.envelope = bytes.Clone(c.Envelope)
	rec.completed = true
	if ready {
		s.makeReady(rec)
	}
	return nil
}

// MarkFileUploaded marks one declared file uploaded, authorised by the
// creator token, while the record is pending (§3.1 step 4).
func (s *MemStore) MarkFileUploaded(ctx context.Context, id ID, creatorToken []byte, fileID []byte) error {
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
	if !hashEq(creatorToken, rec.creatorHash) {
		return ErrNotFound
	}
	found := -1
	for i := range rec.files {
		if equalBytes(rec.files[i].fileID, fileID) {
			found = i
			break
		}
	}
	if found < 0 {
		return ErrNotFound
	}
	if rec.state != StatePending {
		// A record that left pending takes no new upload, but a file it already
		// committed answers success: a retried upload of the same file must not
		// look like one whose blob was never committed, or the caller deletes
		// the blob the first upload wrote (§3.1 steps 4-5).
		if rec.state == StateReady && rec.files[found].uploaded {
			return nil
		}
		return ErrNotFound
	}
	// Ready requires both completed and all files uploaded (§3.1), counting
	// this one. That transition grows the record's life to the expiry, so the
	// account entry moves first (§9): an account that no longer holds the entry
	// reclaimed the bytes already, and the call answers not found with the
	// record left pending. MarkFileUploaded alone must not make a
	// record ready if Complete never ran.
	ready := rec.completed && allUploadedOnce(rec.files, found)
	if ready && !s.stored.rescore(secretStoredKey(rec.id), rec.expiresAt, rec.stored) {
		return ErrNotFound
	}
	rec.files[found].uploaded = true
	if ready {
		s.makeReady(rec)
	}
	return nil
}

// Meta returns the public metadata for the lookup token (§3.3). It never
// burns and never reads.
func (s *MemStore) Meta(ctx context.Context, id ID, lookupToken []byte) (Meta, error) {
	if err := ctx.Err(); err != nil {
		return Meta{}, err
	}
	if !validID(id) {
		return Meta{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	rec := s.live(string(id), s.clock.Now())
	if rec == nil || rec.state != StateReady {
		return Meta{}, ErrNotFound
	}
	if !hashEq(lookupToken, rec.lookupHash) {
		return Meta{}, ErrNotFound
	}
	var kdfOut *KDFParams
	if rec.kdf != nil {
		kdfOut = &KDFParams{
			MemoryKiB: rec.kdf.MemoryKiB,
			Time:      rec.kdf.Time,
			Threads:   rec.kdf.Threads,
			Salt:      bytes.Clone(rec.kdf.Salt),
		}
	}
	meta := Meta{
		KDF:       kdfOut,
		ExpiresAt: rec.expiresAt,
		ViewsLeft: rec.views,
	}
	if len(rec.files) > 0 {
		meta.Files = make([]MetaFile, len(rec.files))
		for i, f := range rec.files {
			meta.Files[i] = MetaFile{
				FileID:     bytes.Clone(f.fileID),
				PaddedSize: f.paddedSize,
			}
		}
	}
	return meta, nil
}

// Read performs one atomic view (§6.1). Two concurrent readers of the last
// view cannot both win: the whole check-and-decrement runs under one mutex.
func (s *MemStore) Read(ctx context.Context, id ID, readToken []byte) (ReadResult, error) {
	if err := ctx.Err(); err != nil {
		return ReadResult{}, err
	}
	if !validID(id) {
		return ReadResult{}, ErrNotFound
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	now := s.clock.Now()
	rec := s.live(string(id), now)
	if rec == nil || rec.state != StateReady {
		return ReadResult{}, ErrNotFound
	}
	if !hashEq(readToken, rec.readHash) {
		rec.fails++
		if rec.maxFailedAttempts > 0 && rec.fails >= rec.maxFailedAttempts {
			s.burnLocked(rec, now)
		}
		return ReadResult{}, ErrNotFound
	}
	if rec.views <= 0 {
		return ReadResult{}, ErrNotFound
	}

	// Grant expiry is min(now + 10 min, record expiry) (§6.1): a grant
	// never outlives the secret. A grant is only added to the per-secret
	// index, so a later read leaves the grants of an earlier one usable.
	grantExpiry := now.Add(GrantTTL)
	if rec.expiresAt.Before(grantExpiry) {
		grantExpiry = rec.expiresAt
	}
	envGrant := s.newGrant(grantEnvelope, rec.id, nil, rec.envelope, rec.srv, grantExpiry)
	fileGrants := make([]FileGrant, 0, len(rec.files))
	for _, f := range rec.files {
		g := s.newGrant(grantFile, rec.id, f.fileID, nil, nil, grantExpiry)
		fileGrants = append(fileGrants, FileGrant{
			FileID: bytes.Clone(f.fileID),
			Grant:  Grant{Token: g, ExpiresAt: grantExpiry},
		})
	}

	rec.views--
	if rec.firstReadAt.IsZero() {
		rec.firstReadAt = now
	}
	s.updateReceiptRead(rec, now)

	result := ReadResult{
		Envelope:      bytes.Clone(rec.envelope),
		Srv:           bytes.Clone(rec.srv),
		EnvelopeGrant: Grant{Token: envGrant, ExpiresAt: grantExpiry},
		ViewsLeft:     rec.views,
		FileGrants:    fileGrants,
	}
	if rec.views == 0 {
		// Delete the record and keep a tombstone for the grant TTL (§6.1).
		s.bytesInUse -= rec.bytes
		rec.bytes = 0
		s.stored.give(secretStoredKey(rec.id))
		delete(s.ids, rec.id)
		s.tombstones[rec.id] = grantExpiry
		heap.Push(s.expHeap, expEntry{deadline: grantExpiry, kind: expTombstone, key: rec.id})
	}
	return result, nil
}

// Envelope re-fetches the envelope and srv with one envelope grant (§5).
func (s *MemStore) Envelope(ctx context.Context, id ID, grant []byte) (EnvelopeResult, error) {
	if err := ctx.Err(); err != nil {
		return EnvelopeResult{}, err
	}
	if !validID(id) {
		return EnvelopeResult{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	now := s.clock.Now()
	key := string(id)
	g := s.grants[hash(grant)]
	if g == nil || g.kind != grantEnvelope || g.id != key || !g.expiresAt.After(now) {
		return EnvelopeResult{}, ErrNotFound
	}
	return EnvelopeResult{Envelope: bytes.Clone(g.envelope), Srv: bytes.Clone(g.srv)}, nil
}

// Status returns the receipt (§3.7). It never returns the envelope, srv or
// metadata. A reservation that expires while pending leaves no receipt, so
// its Status is ErrNotFound.
func (s *MemStore) Status(ctx context.Context, id ID, manageToken []byte) (Status, error) {
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	if !validID(id) {
		return Status{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	now := s.clock.Now()
	rec := s.receipts[string(id)]
	if rec == nil || !rec.expiresAt.After(now) {
		return Status{}, ErrNotFound
	}
	if !hashEq(manageToken, rec.manageHash) {
		return Status{}, ErrNotFound
	}
	return Status{
		State:       rec.state,
		ViewsLeft:   rec.viewsLeft,
		ViewsTotal:  rec.viewsTotal,
		CreatedAt:   rec.createdAt,
		ExpiresAt:   rec.expiresAt,
		FirstReadAt: rec.firstReadAt,
		BurnedAt:    rec.burnedAt,
	}, nil
}

// Burn deletes the record, every outstanding grant and the tombstone (§5).
// Authorised by the read token or the manage token.
func (s *MemStore) Burn(ctx context.Context, id ID, token []byte) error {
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
	key := string(id)
	rec := s.live(key, now)
	if rec == nil {
		// Record deleted (e.g., after last read) but receipt may still exist.
		// Burn with manage token should delete grants and tombstone (§6.1).
		r := s.receipts[key]
		if r == nil || !r.expiresAt.After(now) {
			return ErrNotFound
		}
		if !hashEq(token, r.manageHash) {
			return ErrNotFound
		}
		// Delete grants and tombstone through the per-secret index (§6.1).
		for h := range s.grantsByID[key] {
			delete(s.grants, h)
		}
		delete(s.grantsByID, key)
		delete(s.tombstones, key)
		// A manage burn after the last read keeps state = read and sets
		// burned_at (§3.7): the record is already gone, only the receipt
		// remains. A burned or expired one keeps its state and its first
		// burned_at.
		if r.state == StateRead && r.burnedAt.IsZero() {
			r.burnedAt = now
		}
		return nil
	}
	// Only the manage token burns (§5). The read token is derived from the
	// link key and the password, so accepting it would turn DELETE into an
	// uncounted password-guess oracle.
	if !hashEq(token, rec.manageHash) {
		return ErrNotFound
	}
	s.burnLocked(rec, now)
	return nil
}

// FileGrant reports whether the grant is a live file grant for exactly this
// secret id and file id (§6.2). Returns nil if valid, ErrNotFound otherwise.
func (s *MemStore) FileGrant(ctx context.Context, id ID, fileID []byte, grant []byte) error {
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
	if g == nil || g.kind != grantFile || g.id != string(id) || !g.expiresAt.After(now) {
		return ErrNotFound
	}
	if !equalBytes(g.fileID, fileID) {
		return ErrNotFound
	}
	return nil
}

// HasTombstone reports whether the secret has a live tombstone (§6.1, §6.2).
func (s *MemStore) HasTombstone(ctx context.Context, id ID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !validID(id) {
		return false, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireDue(s.clock.Now())
	_, ok := s.tombstones[string(id)]
	return ok, nil
}

// Exists reports whether the secret has a live record (§6.2).
func (s *MemStore) Exists(ctx context.Context, id ID) (bool, error) {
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

// PendingUpload returns what the creator declared for one file and whether its
// blob is committed (§3.1 step 4).
func (s *MemStore) PendingUpload(ctx context.Context, id ID, creatorToken []byte, fileID []byte) (PendingUpload, error) {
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
	if rec == nil || !hashEq(creatorToken, rec.creatorHash) {
		return PendingUpload{}, ErrNotFound
	}
	return pendingUpload(rec.files, fileID, rec.stored, rec.state == StatePending)
}

// ExtendUpload is PendingUpload for an upload that runs: it moves the pending
// deadline of the record and of its account entry (§9).
func (s *MemStore) ExtendUpload(ctx context.Context, id ID, creatorToken []byte, fileID []byte) (PendingUpload, error) {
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
	if rec == nil || !hashEq(creatorToken, rec.creatorHash) {
		return PendingUpload{}, ErrNotFound
	}
	up, err := pendingUpload(rec.files, fileID, rec.stored, rec.state == StatePending)
	if err != nil || up.Committed {
		return up, err
	}
	end := ExtendedDeadline(now, rec.pendingFirst, rec.expiresAt)
	if !end.After(rec.pendingUntil) {
		return up, nil
	}
	if !s.stored.rescore(secretStoredKey(rec.id), end, rec.stored) {
		return PendingUpload{}, ErrNotFound
	}
	rec.pendingUntil = end
	heap.Push(s.expHeap, expEntry{deadline: end, kind: expRecord, key: rec.id})
	return up, nil
}

// pendingUpload looks fileID up among the declared files. A record that no
// longer takes uploads (open false) only answers for a file it committed.
func pendingUpload(files []memFile, fileID []byte, declared uint64, open bool) (PendingUpload, error) {
	for i := range files {
		if equalBytes(files[i].fileID, fileID) && (open || files[i].uploaded) {
			return PendingUpload{PaddedSize: files[i].paddedSize, Declared: declared, Committed: files[i].uploaded}, nil
		}
	}
	return PendingUpload{}, ErrNotFound
}

// ReclaimExpired frees the bytes of records whose deadline passed while no
// operation touched them (store.Reclaimer). The janitor calls it on every
// sweep; the reservation that checks the cap also reclaims its own due
// entries first.
func (s *MemStore) ReclaimExpired(ctx context.Context) error {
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

// secretStoredKey is the key of a secret in the global stored-bytes account.
// The prefix keeps the two in-memory stores from ever sharing an entry.
func secretStoredKey(id string) string { return "s:" + id }

// burnLocked deletes the record, grants and tombstone, and marks the receipt
// burned. The receipt lives until the original expiry (§3.7).
func (s *MemStore) burnLocked(rec *memRecord, now time.Time) {
	rec.state = StateBurned
	rec.burnedAt = now
	s.bytesInUse -= rec.bytes
	rec.bytes = 0
	s.stored.give(secretStoredKey(rec.id))
	delete(s.ids, rec.id)
	delete(s.tombstones, rec.id)
	// Delete every outstanding grant through the per-secret index (§6.1,
	// sb:{<id>}:gi): no full scan.
	for h := range s.grantsByID[rec.id] {
		delete(s.grants, h)
	}
	delete(s.grantsByID, rec.id)
	s.updateReceiptState(rec)
}

// validID reports whether an id is exactly IDSize bytes (§2). Ids are
// fixed-width; anything else is a client bug or an injection attempt and
// returns the uniform ErrNotFound.
func validID(id ID) bool { return len(id) == IDSize }

// live returns the record if it exists and is not expired, burned or past its
// pending TTL. Expired records are marked and removed here so every entry
// point sees the same state (§6.1, §3.1).
func (s *MemStore) live(key string, now time.Time) *memRecord {
	rec := s.ids[key]
	if rec == nil {
		return nil
	}
	if rec.state == StatePending && !now.Before(rec.pendingUntil) {
		s.expirePending(rec)
		return nil
	}
	if !now.Before(rec.expiresAt) {
		s.expireRecord(rec)
		return nil
	}
	// Burned records are deleted from ids by burnLocked, so this state
	// never appears here; the check was unreachable dead code.
	return rec
}

// expireDue pops the min-heap while the head entry is due and removes it
// from its map. It costs O(log n + due) per call, not the old O(n) full
// sweep, so a store with many live records stays cheap per request.
func (s *MemStore) expireDue(now time.Time) {
	for s.expHeap.Len() > 0 && !(*s.expHeap)[0].deadline.After(now) {
		e := heap.Pop(s.expHeap).(expEntry)
		switch e.kind {
		case expRecord:
			if rec := s.ids[e.key]; rec != nil {
				switch {
				case rec.state == StatePending && !now.Before(rec.pendingUntil):
					s.expirePending(rec)
				case !now.Before(rec.expiresAt):
					// The record became ready and never moved on: its own
					// expiry collects it, the bytes included, without any
					// other call on it.
					s.expireRecord(rec)
				default:
					// The pending entry of a record the completion made
					// ready (its expiresAt entry owns the expiry now), or of
					// a burned one, which is already out of ids.
				}
			}
		case expReceipt:
			if r := s.receipts[e.key]; r != nil && !r.expiresAt.After(now) {
				delete(s.receipts, e.key)
			}
		case expTombstone:
			if t, ok := s.tombstones[e.key]; ok && !t.After(now) {
				delete(s.tombstones, e.key)
			}
		case expGrant:
			if g := s.grants[e.hash]; g != nil && !g.expiresAt.After(now) {
				delete(s.grants, e.hash)
				if set := s.grantsByID[g.id]; set != nil {
					delete(set, e.hash)
					if len(set) == 0 {
						delete(s.grantsByID, g.id)
					}
				}
			}
		}
	}
}

// expirePending expires a record whose pending TTL passed without completing
// (§3.1). A reservation that expires while pending leaves no receipt (§3.7):
// a never-completed secret has nothing to report.
func (s *MemStore) expirePending(rec *memRecord) {
	rec.state = StateExpired
	s.bytesInUse -= rec.bytes
	rec.bytes = 0
	s.stored.give(secretStoredKey(rec.id))
	delete(s.ids, rec.id)
	// No receipt to delete: pending records have none.
}

// expireRecord expires a record past its expiry (§6.1). The receipt keeps
// living until the original expiry (§3.7); it is removed by its own heap
// entry when that deadline passes.
func (s *MemStore) expireRecord(rec *memRecord) {
	rec.state = StateExpired
	s.bytesInUse -= rec.bytes
	rec.bytes = 0
	s.stored.give(secretStoredKey(rec.id))
	delete(s.ids, rec.id)
	s.updateReceiptState(rec)
}

// makeReady turns a completed record with every file uploaded ready (§3.1)
// and starts its receipt (§3.7): the receipt begins when the secret becomes
// ready. The caller has already moved the global account entry to the record's
// expiry (§9), because the record now lives until then.
func (s *MemStore) makeReady(rec *memRecord) {
	rec.state = StateReady
	s.receipts[rec.id] = &memReceipt{
		manageHash:  rec.manageHash,
		state:       StateReady,
		viewsLeft:   rec.views,
		viewsTotal:  rec.views,
		createdAt:   rec.createdAt,
		expiresAt:   rec.expiresAt,
		firstReadAt: rec.firstReadAt,
		burnedAt:    rec.burnedAt,
	}
	heap.Push(s.expHeap, expEntry{deadline: rec.expiresAt, kind: expReceipt, key: rec.id})
	// The record now lives until its expiry: push the deadline that
	// collects it (and its bytes) even when nothing ever touches it again,
	// like the pending entry did for a reservation that never completed.
	heap.Push(s.expHeap, expEntry{deadline: rec.expiresAt, kind: expRecord, key: rec.id})
	s.updateReceiptState(rec)
}

// allUploaded reports whether every declared file has its blob uploaded, the
// last condition before a record becomes ready (§3.1, §4.3).
func allUploaded(files []memFile) bool {
	for _, f := range files {
		if !f.uploaded {
			return false
		}
	}
	return true
}

// allUploadedOnce is allUploaded counting the file at index as uploaded, so a
// caller can ask before it writes the status.
func allUploadedOnce(files []memFile, index int) bool {
	for i := range files {
		if i != index && !files[i].uploaded {
			return false
		}
	}
	return true
}

func (s *MemStore) updateReceiptState(rec *memRecord) {
	r := s.receipts[rec.id]
	if r == nil {
		return
	}
	r.state = rec.state
	r.viewsLeft = rec.views
	r.firstReadAt = rec.firstReadAt
	r.burnedAt = rec.burnedAt
}

func (s *MemStore) updateReceiptRead(rec *memRecord, now time.Time) {
	r := s.receipts[rec.id]
	if r == nil {
		return
	}
	r.viewsLeft = rec.views
	if r.firstReadAt.IsZero() {
		r.firstReadAt = now
	}
	// When the last view is consumed, mark the receipt as read (§6.1).
	if rec.views == 0 {
		r.state = StateRead
	}
}

// newGrant creates a random-token grant and stores it by token hash. The raw
// token is returned once; only its hash is stored (§6.1).
func (s *MemStore) newGrant(kind grantKind, id string, fileID, envelope, srv []byte, expiry time.Time) []byte {
	raw := randomBytes(TokenSize)
	h := hash(raw)
	s.grants[h] = &memGrant{
		kind:   kind,
		id:     id,
		fileID: bytes.Clone(fileID),
		// Every grant shares the record's bytes, which nothing writes to: one
		// copy of the envelope however many views are read.
		envelope:  envelope,
		srv:       srv,
		expiresAt: expiry,
	}
	// Register in the per-secret index (§6.1 sb:{<id>}:gi).
	if s.grantsByID[id] == nil {
		s.grantsByID[id] = make(map[[sha256.Size]byte]struct{})
	}
	s.grantsByID[id][h] = struct{}{}
	heap.Push(s.expHeap, expEntry{deadline: expiry, kind: expGrant, key: id, hash: h})
	return raw
}

// randomBytes is the only source of random material (depguard: crypto/rand
// only, no math/rand). crypto/rand.Read fills b entirely and never fails, so
// there is no error path to handle.
func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func hash(b []byte) [sha256.Size]byte { return sha256.Sum256(b) }

// hashEq compares the SHA-256 of a raw token with a stored hash in constant
// time. The tokens are 256-bit random values, so a plain hash is enough (§3.3).
func hashEq(token []byte, stored [sha256.Size]byte) bool {
	h := sha256.Sum256(token)
	return subtle.ConstantTimeCompare(h[:], stored[:]) == 1
}

func equalBytes(a, b []byte) bool {
	return subtle.ConstantTimeCompare(a, b) == 1
}
