package valkeystore

import (
	"context"
	"fmt"
	"strconv"

	"github.com/crstian19/sealbox/internal/store"
)

// AdminBurn deletes a request record by id without a token (store.RequestStore).
// The grant index is read in Go and every grant key goes through KEYS, like the
// secret burn; the script verifies the index still matches before deleting the
// record, grants, tombstone and lapsed-file hash together.
func (b *requestBackend) AdminBurn(ctx context.Context, id store.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize {
		return store.ErrNotFound
	}
	now := nowMs(b.clock)

	for attempt := 1; attempt <= 5; attempt++ {
		members, err := b.client.Do(ctx, b.client.B().Smembers().Key(requestGrantIndexKey(id)).Build()).AsStrSlice()
		if err != nil {
			return fmt.Errorf("valkeystore: admin burn request: %w", err)
		}
		keys := []string{
			requestKey(id),
			requestTombstoneKey(id),
			requestGrantIndexKey(id),
			requestLapsedKey(id),
		}
		for _, m := range members {
			if len(m) > 2 && m[1] == ':' && m[0] == 'g' {
				keys = append(keys, requestFileGrantKey(id, m[2:]))
			}
		}
		arr, err := adminBurnRequestScript.Exec(ctx, b.client, keys, []string{strconv.FormatInt(now, 10)}).AsStrSlice()
		if err != nil {
			return fmt.Errorf("valkeystore: admin burn request: %w", err)
		}
		if len(arr) < 2 {
			return store.ErrNotFound
		}
		_ = releaseStored(ctx, b.client, arr[1])
		switch arr[0] {
		case "1":
			return nil
		case "-1":
			continue
		default:
			return store.ErrNotFound
		}
	}
	return fmt.Errorf("valkeystore: admin burn request: index changed too many times")
}
