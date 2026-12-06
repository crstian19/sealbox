package auth

import (
	"testing"
	"time"
)

// SessionStoreConformance runs the same test suite against any SessionStore
// implementation. Both the memory store and the Valkey store must pass.
func SessionStoreConformance(t *testing.T, newStore func(ttl, idle time.Duration, now func() time.Time) SessionStore) {
	t.Helper()

	t.Run("create and get", func(t *testing.T) {
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		store := newStore(12*time.Hour, 0, func() time.Time { return now })

		id, err := store.Create(Session{Subject: "user1", Email: "user1@example.com", Created: now, LastSeen: now})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if len(id) != 32 {
			t.Fatalf("id length = %d, want 32", len(id))
		}

		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got.Subject != "user1" || got.Email != "user1@example.com" {
			t.Errorf("got %+v, want Subject=user1", got)
		}
	})

	t.Run("not found", func(t *testing.T) {
		store := newStore(12*time.Hour, 0, time.Now)
		_, err := store.Get(make([]byte, 32))
		if !errorsIs(err, ErrNoSession) {
			t.Fatalf("want ErrNoSession, got %v", err)
		}
	})

	t.Run("absolute TTL", func(t *testing.T) {
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		store := newStore(1*time.Hour, 0, func() time.Time { return now })

		id, err := store.Create(Session{Subject: "u", Created: now, LastSeen: now})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}

		// Within TTL.
		now = now.Add(30 * time.Minute)
		if _, err := store.Get(id); err != nil {
			t.Fatalf("within TTL: %v", err)
		}

		// Past TTL.
		now = now.Add(2 * time.Hour)
		if _, err := store.Get(id); !errorsIs(err, ErrNoSession) {
			t.Fatalf("past TTL: want ErrNoSession, got %v", err)
		}
	})

	t.Run("idle timeout", func(t *testing.T) {
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		store := newStore(12*time.Hour, 2*time.Hour, func() time.Time { return now })

		id, err := store.Create(Session{Subject: "u", Created: now, LastSeen: now})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}

		// Within idle window.
		now = now.Add(30 * time.Minute)
		if _, err := store.Get(id); err != nil {
			t.Fatalf("within idle: %v", err)
		}

		// Past idle.
		now = now.Add(3 * time.Hour)
		if _, err := store.Get(id); !errorsIs(err, ErrNoSession) {
			t.Fatalf("past idle: want ErrNoSession, got %v", err)
		}
	})

	t.Run("touch restarts idle", func(t *testing.T) {
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		store := newStore(12*time.Hour, 2*time.Hour, func() time.Time { return now })

		id, err := store.Create(Session{Subject: "u", Created: now, LastSeen: now})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}

		// Touch within idle window.
		now = now.Add(30 * time.Minute)
		if err := store.Touch(id); err != nil {
			t.Fatalf("Touch: %v", err)
		}

		// Still within idle after touch.
		now = now.Add(30 * time.Minute)
		if _, err := store.Get(id); err != nil {
			t.Fatalf("after touch: %v", err)
		}
	})

	t.Run("touch does not resurrect deleted session", func(t *testing.T) {
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		store := newStore(12*time.Hour, 2*time.Hour, func() time.Time { return now })

		id, err := store.Create(Session{Subject: "u", Created: now, LastSeen: now})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}

		// Delete the session.
		if err := store.Delete(id); err != nil {
			t.Fatalf("Delete: %v", err)
		}

		// Touch must not bring it back.
		if err := store.Touch(id); !errorsIs(err, ErrNoSession) {
			t.Fatalf("Touch after delete: want ErrNoSession, got %v", err)
		}
		if _, err := store.Get(id); !errorsIs(err, ErrNoSession) {
			t.Fatalf("Get after touch-after-delete: want ErrNoSession, got %v", err)
		}
	})

	t.Run("delete", func(t *testing.T) {
		store := newStore(12*time.Hour, 0, time.Now)
		id, err := store.Create(Session{Subject: "u"})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if err := store.Delete(id); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, err := store.Get(id); !errorsIs(err, ErrNoSession) {
			t.Fatalf("after delete: want ErrNoSession, got %v", err)
		}
	})

	t.Run("delete unknown is not an error", func(t *testing.T) {
		store := newStore(12*time.Hour, 0, time.Now)
		if err := store.Delete(make([]byte, 32)); err != nil {
			t.Fatalf("Delete unknown: %v", err)
		}
	})
}

func errorsIs(err, target error) bool {
	return err != nil && err.Error() == target.Error()
}
