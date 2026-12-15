package store

import (
	"context"
)

// AdminBurn deletes a secret record by id without a token (store.Store). It
// follows the same cleanup as the manage-token burn: a live record loses its
// grants and tombstone and gives its stored bytes back, and a receipt in the
// read state still holding grants loses them and is marked burned. An absent,
// expired or already burned id is ErrNotFound.
func (s *MemStore) AdminBurn(ctx context.Context, id ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	s.expireDue(now)
	key := string(id)
	if rec := s.live(key, now); rec != nil {
		s.burnLocked(rec, now)
		return nil
	}

	hadLive := false
	for h := range s.grantsByID[key] {
		if g := s.grants[h]; g != nil && g.expiresAt.After(now) {
			hadLive = true
		}
	}
	if exp, ok := s.tombstones[key]; ok && exp.After(now) {
		hadLive = true
	}
	for h := range s.grantsByID[key] {
		delete(s.grants, h)
	}
	delete(s.grantsByID, key)
	delete(s.tombstones, key)

	r := s.receipts[key]
	if r == nil || !r.expiresAt.After(now) {
		if hadLive {
			return nil
		}
		return ErrNotFound
	}
	if r.state == StateRead && r.burnedAt.IsZero() {
		r.burnedAt = now
		return nil
	}
	if hadLive {
		return nil
	}
	return ErrNotFound
}
