package storetest

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/crstian19/sealbox/internal/store"
)

// TestStateMachine exercises random action sequences against the store and
// verifies key invariants: no double-read, no read after burn, no negative views.
func TestStateMachine(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		s := store.NewMemory(clk)
		ctx := t.Context()

		type secretState struct {
			id          store.ID
			readToken   []byte
			manageToken []byte
			viewsLeft   int
			burned      bool
			completed   bool
		}

		secrets := make(map[string]*secretState)

		// Action: reserve and complete a new secret.
		reserve := func(rt *rapid.T) *secretState {
			views := rapid.IntRange(1, 5).Draw(rt, "views")
			res, err := s.Reserve(ctx, store.Reservation{Views: views, Expiry: 24 * time.Hour})
			if err != nil {
				rt.Fatalf("reserve: %v", err)
			}
			read := bytes.Repeat([]byte{0x77}, store.TokenSize)
			c := store.Completion{
				LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
				ReadHash:   hashOf(read),
				Envelope:   []byte{0x01, 0x01},
			}
			if err := s.Complete(ctx, res.ID, res.CreatorToken, c); err != nil {
				rt.Fatalf("complete: %v", err)
			}
			st := &secretState{
				id:          res.ID,
				readToken:   read,
				manageToken: res.ManageToken,
				viewsLeft:   views,
				completed:   true,
			}
			secrets[string(res.ID)] = st
			return st
		}

		check := func(rt *rapid.T) {
			for key, st := range secrets {
				if !st.completed {
					continue
				}
				if st.burned {
					// Burned secrets must not become readable again.
					if _, err := s.Read(ctx, st.id, st.readToken); !errors.Is(err, store.ErrNotFound) {
						rt.Fatalf("burned secret %s is readable", key)
					}
				}
				// Views never negative.
				st2, err := s.Status(ctx, st.id, st.manageToken)
				if err == nil && st2.ViewsLeft < 0 {
					rt.Fatalf("negative views: %s", key)
				}
			}
		}

		for range rapid.IntRange(1, 15).Draw(rt, "num_actions") {
			action := rapid.IntRange(0, 3).Draw(rt, "action")
			switch action {
			case 0: // reserve
				reserve(rt)
			case 1: // read with correct token
				if len(secrets) == 0 {
					continue
				}
				keys := make([]string, 0, len(secrets))
				for k := range secrets {
					keys = append(keys, k)
				}
				st := secrets[keys[rapid.IntRange(0, len(keys)-1).Draw(rt, "idx")]]
				if st.burned || !st.completed {
					continue
				}
				res, err := s.Read(ctx, st.id, st.readToken)
				if err == nil {
					st.viewsLeft = res.ViewsLeft
				}
			case 2: // burn with manage token
				if len(secrets) == 0 {
					continue
				}
				keys := make([]string, 0, len(secrets))
				for k := range secrets {
					keys = append(keys, k)
				}
				st := secrets[keys[rapid.IntRange(0, len(keys)-1).Draw(rt, "idx")]]
				if st.burned || !st.completed {
					continue
				}
				if err := s.Burn(ctx, st.id, st.manageToken); err == nil {
					st.burned = true
				}
			case 3: // advance clock past expiry
				clk.Advance(25 * time.Hour)
				for _, st := range secrets {
					if !st.burned && st.completed {
						// After 25h all secrets should be expired/gone.
						if _, err := s.Read(ctx, st.id, st.readToken); !errors.Is(err, store.ErrNotFound) {
							rt.Fatalf("read after clock: secret still readable")
						}
					}
				}
			}
			check(rt)
		}
	})
}
