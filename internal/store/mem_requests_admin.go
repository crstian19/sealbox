package store

import (
	"context"
)

// AdminBurn deletes a request record by id without a token (store.RequestStore).
// A live record in any state loses its grants, tombstone and lapsed-file hash
// and gives back any reserved bytes; a request already read whose grants or
// tombstone still live loses them too. Any other absent id is ErrNotFound.
func (s *reqMemStore) AdminBurn(ctx context.Context, id ID) error {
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

	hadLive := false
	for h, g := range s.grants {
		if g.id != key {
			continue
		}
		if g.expiresAt.After(now) {
			hadLive = true
		}
		delete(s.grants, h)
	}
	if exp, ok := s.tombstones[key]; ok && exp.After(now) {
		hadLive = true
	}
	delete(s.tombstones, key)

	if rec := s.live(key, now); rec != nil {
		s.stored.give(requestStoredKey(rec.id))
		delete(s.reqs, key)
		return nil
	}
	if hadLive {
		return nil
	}
	return ErrNotFound
}
