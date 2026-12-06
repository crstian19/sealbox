package store

import (
	"container/heap"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"sync"
	"time"

	"github.com/crstian19/sealbox/internal/suite1"
)

// MemoryOption configures an in-memory store created by NewMemory.
type MemoryOption func(*memConfig)

type memConfig struct {
	maxRecords int
	maxBytes   uint64
}

// WithMaxRecords bounds the number of live records. The default is 100 000.
// When full, Reserve returns ErrFull.
func WithMaxRecords(n int) MemoryOption {
	return func(c *memConfig) { c.maxRecords = n }
}

// WithMaxBytes bounds the bytes the store accounts for: envelope bytes plus
// declared padded sizes. The default is 256 MiB. When full, Reserve returns
// ErrFull.
func WithMaxBytes(n uint64) MemoryOption {
	return func(c *memConfig) { c.maxBytes = n }
}

const (
	defaultMaxRecords = 100_000
	defaultMaxBytes   = 256 << 20 // 256 MiB
)

// NewMemory returns an in-memory Store for development and tests. It is
// safe for concurrent use; Read is atomic (§6.1, T15). opts tune the hard
// caps; without them the defaults (100 000 records, 256 MiB) apply.
func NewMemory(clock Clock, opts ...MemoryOption) Store {
	cfg := memConfig{
		maxRecords: defaultMaxRecords,
		maxBytes:   defaultMaxBytes,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	return &memStore{
		clock:      clock,
		maxRecords: cfg.maxRecords,
		maxBytes:   cfg.maxBytes,
		ids:        make(map[string]*memRecord),
		receipts:   make(map[string]*memReceipt),
		tombstones: make(map[string]time.Time),
		grants:     make(map[[sha256.Size]byte]*memGrant),
		grantsByID: make(map[string]map[[sha256.Size]byte]struct{}),
		expHeap:    &expHeap{},
	}
}

// memStore is the in-memory backend. One mutex guards every map: the read
// path holds it across check-and-decrement, so two concurrent readers of the
// last view cannot both win (T15).
type memStore struct {
	clock      Clock
	maxRecords int
	maxBytes   uint64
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
	// expHeap is a min-heap of (deadline, kind, key). expireDue pops only
	// the entries whose deadline has passed, so expiry costs O(log n + due)
	// per call instead of the old O(n) full sweep.
	expHeap *expHeap
	// randFail is a test hook: when non-nil, randomBytes returns this error
	// instead of generating bytes. Production code never sets it.
	randFail func(n int) error
}

// expKind names the map an expired heap entry belongs to.
type expKind uint8

const (
	expRecord expKind = iota
	expReceipt
	expTombstone
	expGrant
)

// expEntry is one heap element: a deadline and the map it points into.
type expEntry struct {
	deadline time.Time
	kind     expKind
	key      string
	// hash is the grant hash for expGrant entries; empty otherwise.
	hash [sha256.Size]byte
}

// expHeap is a min-heap of expEntry, ordered by deadline.
type expHeap []expEntry

func (h expHeap) Len() int           { return len(h) }
func (h expHeap) Less(i, j int) bool { return h[i].deadline.Before(h[j].deadline) }
func (h expHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *expHeap) Push(x any)        { *h = append(*h, x.(expEntry)) }
func (h *expHeap) Pop() any {
	old := *h
	n := len(old)
	e := old[n-1]
	*h = old[:n-1]
	return e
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
	firstReadAt       time.Time
	burnedAt          time.Time
	bytes             uint64 // envelope bytes + declared padded sizes; shrunk on record removal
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
func (s *memStore) Reserve(ctx context.Context, r Reservation) (Reserved, error) {
	if err := ctx.Err(); err != nil {
		return Reserved{}, err
	}
	if r.Views < 1 || r.Views > MaxViews {
		return Reserved{}, ErrInvalidf("views out of range")
	}
	if r.Expiry <= 0 || r.Expiry > MaxExpiry {
		return Reserved{}, ErrInvalidf("expiry out of range")
	}
	if r.MaxFailedAttempts < 0 || r.MaxFailedAttempts > MaxFailedAttempts {
		return Reserved{}, ErrInvalidf("max failed attempts out of range")
	}
	if len(r.Files) > MaxFiles {
		return Reserved{}, ErrInvalidf("too many declared files")
	}
	seen := make(map[[IDSize]byte]struct{}, len(r.Files))
	var total uint64
	for _, f := range r.Files {
		if len(f.FileID) != IDSize {
			return Reserved{}, ErrInvalidf("file id must be %d bytes", IDSize)
		}
		if f.PaddedSize == 0 || f.PaddedSize > MaxDeclaredSize {
			return Reserved{}, ErrInvalidf("declared padded size out of range")
		}
		total += f.PaddedSize
		if total > MaxTotalDeclaredSize {
			return Reserved{}, ErrInvalidf("total declared size exceeds %d bytes", MaxTotalDeclaredSize)
		}
		key := [IDSize]byte{}
		copy(key[:], f.FileID)
		if _, dup := seen[key]; dup {
			return Reserved{}, ErrInvalidf("duplicate declared file id")
		}
		seen[key] = struct{}{}
	}

	id, err := s.randomBytes(IDSize)
	if err != nil {
		return Reserved{}, err
	}
	creator, err := s.randomBytes(TokenSize)
	if err != nil {
		return Reserved{}, err
	}
	manage, err := s.randomBytes(TokenSize)
	if err != nil {
		return Reserved{}, err
	}
	srv, err := s.randomBytes(TokenSize)
	if err != nil {
		return Reserved{}, err
	}

	now := s.clock.Now()
	files := make([]memFile, len(r.Files))
	var declared uint64
	for i, f := range r.Files {
		files[i] = memFile{fileID: clone(f.FileID), paddedSize: f.PaddedSize}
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
		pendingUntil:      now.Add(PendingTTL),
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
	s.bytesInUse += declared
	s.ids[idStr] = rec
	heap.Push(s.expHeap, expEntry{deadline: rec.pendingUntil, kind: expRecord, key: idStr})
	// No receipt yet: a reservation that expires while pending leaves no
	// receipt (§3.7). The receipt starts when the secret becomes ready.
	return Reserved{ID: ID(id), CreatorToken: creator, ManageToken: manage}, nil
}

// Complete stores the token hashes, metadata and envelope while pending and
// turns the record ready when every declared file is uploaded (§3.1). When
// the store is at a hard cap it returns ErrFull and leaves the record
// untouched.
func (s *memStore) Complete(ctx context.Context, id ID, creatorToken []byte, c Completion) error {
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
	// All inputs validated: now assign every field. A second Complete while
	// pending fully replaces the first.
	copy(rec.lookupHash[:], c.LookupHash)
	copy(rec.readHash[:], c.ReadHash)
	if c.KDF == nil {
		rec.kdf = nil
	} else {
		kdfCopy := *c.KDF
		kdfCopy.Salt = clone(c.KDF.Salt)
		rec.kdf = &kdfCopy
	}
	s.bytesInUse -= rec.bytes
	rec.bytes = uint64(len(c.Envelope))
	s.bytesInUse += rec.bytes
	rec.envelope = clone(c.Envelope)
	rec.completed = true
	// Ready requires both completed and all files uploaded (§3.1).
	// Files are built from rec.files by Meta(), never from client input.
	// Upload status comes from MarkFileUploaded only (§3.1 step 5).
	if s.allUploaded(rec) {
		s.makeReady(rec)
	}
	return nil
}

// MarkFileUploaded marks one declared file uploaded, authorised by the
// creator token, while the record is pending (§3.1 step 4).
func (s *memStore) MarkFileUploaded(ctx context.Context, id ID, creatorToken []byte, fileID []byte) error {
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
	if rec == nil || rec.state != StatePending {
		return ErrNotFound
	}
	if !hashEq(creatorToken, rec.creatorHash) {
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
	// Ready requires both completed and all files uploaded (§3.1).
	// MarkFileUploaded alone must not make a record ready if Complete never ran.
	if rec.completed && s.allUploaded(rec) {
		s.makeReady(rec)
	}
	return nil
}

// Meta returns the public metadata for the lookup token (§3.3). It never
// burns and never reads.
func (s *memStore) Meta(ctx context.Context, id ID, lookupToken []byte) (Meta, error) {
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
			Salt:      clone(rec.kdf.Salt),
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
				FileID:     clone(f.fileID),
				PaddedSize: f.paddedSize,
			}
		}
	}
	return meta, nil
}

// Read performs one atomic view (§6.1). Two concurrent readers of the last
// view cannot both win: the whole check-and-decrement runs under one mutex.
func (s *memStore) Read(ctx context.Context, id ID, readToken []byte) (ReadResult, error) {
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

	// Generate every random grant token BEFORE spending the view: a
	// randomBytes failure after the decrement would burn a view for nothing.
	// Grant expiry is min(now + 10 min, record expiry) (§6.1): a grant never
	// outlives the secret.
	grantExpiry := now.Add(GrantTTL)
	if rec.expiresAt.Before(grantExpiry) {
		grantExpiry = rec.expiresAt
	}
	// undo removes grants created so far if a later randomBytes fails, so a
	// failed read leaves no partial state and spends no view.
	undo := func() {
		for h := range s.grantsByID[rec.id] {
			delete(s.grants, h)
		}
		delete(s.grantsByID, rec.id)
	}
	envGrant, err := s.newGrant(grantEnvelope, rec.id, nil, rec.envelope, rec.srv, grantExpiry)
	if err != nil {
		undo()
		return ReadResult{}, err
	}
	fileGrants := make([]FileGrant, 0, len(rec.files))
	for _, f := range rec.files {
		g, err := s.newGrant(grantFile, rec.id, f.fileID, nil, nil, grantExpiry)
		if err != nil {
			undo()
			return ReadResult{}, err
		}
		fileGrants = append(fileGrants, FileGrant{
			FileID: clone(f.fileID),
			Grant:  Grant{Token: g.raw, ExpiresAt: grantExpiry},
		})
	}

	// All grants created: now spend the view.
	rec.views--
	if rec.firstReadAt.IsZero() {
		rec.firstReadAt = now
	}
	s.updateReceiptRead(rec, now)

	result := ReadResult{
		Envelope:      clone(rec.envelope),
		Srv:           clone(rec.srv),
		EnvelopeGrant: Grant{Token: envGrant.raw, ExpiresAt: grantExpiry},
		ViewsLeft:     rec.views,
		FileGrants:    fileGrants,
	}
	if rec.views == 0 {
		// Delete the record and keep a tombstone for the grant TTL (§6.1).
		s.bytesInUse -= rec.bytes
		rec.bytes = 0
		delete(s.ids, rec.id)
		s.tombstones[rec.id] = grantExpiry
		heap.Push(s.expHeap, expEntry{deadline: grantExpiry, kind: expTombstone, key: rec.id})
	}
	return result, nil
}

// Envelope re-fetches the envelope and srv with one envelope grant (§5).
func (s *memStore) Envelope(ctx context.Context, id ID, grant []byte) (EnvelopeResult, error) {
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
	return EnvelopeResult{Envelope: clone(g.envelope), Srv: clone(g.srv)}, nil
}

// Status returns the receipt (§3.7). It never returns the envelope, srv or
// metadata. A reservation that expires while pending leaves no receipt, so
// its Status is ErrNotFound.
func (s *memStore) Status(ctx context.Context, id ID, manageToken []byte) (Status, error) {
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
	state := rec.state
	if state != StateBurned && !rec.expiresAt.After(now) {
		state = StateExpired
	}
	return Status{
		State:       state,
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
func (s *memStore) Burn(ctx context.Context, id ID, token []byte) error {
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
	if !hashEq(token, rec.readHash) && !hashEq(token, rec.manageHash) {
		return ErrNotFound
	}
	s.burnLocked(rec, now)
	return nil
}

// FileGrant reports whether the grant is a live file grant for exactly this
// secret id and file id (§6.2). Returns nil if valid, ErrNotFound otherwise.
func (s *memStore) FileGrant(ctx context.Context, id ID, fileID []byte, grant []byte) error {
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
func (s *memStore) HasTombstone(ctx context.Context, id ID) (bool, error) {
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
func (s *memStore) Exists(ctx context.Context, id ID) (bool, error) {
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

// DeclaredFilePaddedSize returns the declared padded blob size for one file id
// of this secret, authorised by the creator token, while pending (§3.1 step 4).
func (s *memStore) DeclaredFilePaddedSize(ctx context.Context, id ID, creatorToken []byte, fileID []byte) (uint64, error) {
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
	if rec == nil || rec.state != StatePending {
		return 0, ErrNotFound
	}
	if !hashEq(creatorToken, rec.creatorHash) {
		return 0, ErrNotFound
	}
	for i := range rec.files {
		if equalBytes(rec.files[i].fileID, fileID) {
			return rec.files[i].paddedSize, nil
		}
	}
	return 0, ErrNotFound
}

// burnLocked deletes the record, grants and tombstone, and marks the receipt
// burned. The receipt lives until the original expiry (§3.7).
func (s *memStore) burnLocked(rec *memRecord, now time.Time) {
	rec.state = StateBurned
	rec.burnedAt = now
	s.bytesInUse -= rec.bytes
	rec.bytes = 0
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
func (s *memStore) live(key string, now time.Time) *memRecord {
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
func (s *memStore) expireDue(now time.Time) {
	for s.expHeap.Len() > 0 && !(*s.expHeap)[0].deadline.After(now) {
		e := heap.Pop(s.expHeap).(expEntry)
		switch e.kind {
		case expRecord:
			if rec := s.ids[e.key]; rec != nil {
				if rec.state != StatePending {
					// The record completed and became ready (or was
					// burned): its pending TTL entry is stale. The
					// record's own expiresAt entry handles its expiry.
					continue
				}
				s.expirePending(rec)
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
func (s *memStore) expirePending(rec *memRecord) {
	rec.state = StateExpired
	s.bytesInUse -= rec.bytes
	rec.bytes = 0
	delete(s.ids, rec.id)
	// No receipt to delete: pending records have none.
}

// expireRecord expires a record past its expiry (§6.1). The receipt keeps
// living until the original expiry (§3.7); it is removed by its own heap
// entry when that deadline passes.
func (s *memStore) expireRecord(rec *memRecord) {
	rec.state = StateExpired
	s.bytesInUse -= rec.bytes
	rec.bytes = 0
	delete(s.ids, rec.id)
	s.updateReceiptState(rec)
}

// makeReady turns a completed record with every file uploaded ready (§3.1)
// and starts its receipt (§3.7): the receipt begins when the secret becomes
// ready.
func (s *memStore) makeReady(rec *memRecord) {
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
	s.updateReceiptState(rec)
}

func (s *memStore) allUploaded(rec *memRecord) bool {
	for _, f := range rec.files {
		if !f.uploaded {
			return false
		}
	}
	return true
}

func (s *memStore) updateReceiptState(rec *memRecord) {
	r := s.receipts[rec.id]
	if r == nil {
		return
	}
	r.state = rec.state
	r.viewsLeft = rec.views
	r.firstReadAt = rec.firstReadAt
	r.burnedAt = rec.burnedAt
}

func (s *memStore) updateReceiptRead(rec *memRecord, now time.Time) {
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
func (s *memStore) newGrant(kind grantKind, id string, fileID, envelope, srv []byte, expiry time.Time) (*storedGrant, error) {
	raw, err := s.randomBytes(TokenSize)
	if err != nil {
		return nil, err
	}
	h := hash(raw)
	s.grants[h] = &memGrant{
		kind:      kind,
		id:        id,
		fileID:    clone(fileID),
		envelope:  clone(envelope),
		srv:       clone(srv),
		expiresAt: expiry,
	}
	// Register in the per-secret index (§6.1 sb:{<id>}:gi).
	if s.grantsByID[id] == nil {
		s.grantsByID[id] = make(map[[sha256.Size]byte]struct{})
	}
	s.grantsByID[id][h] = struct{}{}
	heap.Push(s.expHeap, expEntry{deadline: expiry, kind: expGrant, key: id, hash: h})
	return &storedGrant{raw: raw, kind: kind, fileID: clone(fileID), envelope: clone(envelope), srv: clone(srv), expiresAt: expiry}, nil
}

type storedGrant struct {
	raw       []byte
	kind      grantKind
	fileID    []byte
	envelope  []byte
	srv       []byte
	expiresAt time.Time
}

// randomBytes is the only source of random material (depguard: crypto/rand
// only, no math/rand).
func (s *memStore) randomBytes(n int) ([]byte, error) {
	if s.randFail != nil {
		if err := s.randFail(n); err != nil {
			return nil, err
		}
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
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

func clone(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}
