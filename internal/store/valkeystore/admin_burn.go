package valkeystore

import (
	"context"
	"fmt"
	"strconv"

	"github.com/crstian19/sealbox/internal/store"
)

// AdminBurn deletes a secret record by id without a token (store.Store). It
// reads the grant index in Go and passes every grant key through KEYS, exactly
// like Burn, and the script verifies the index still matches before deleting
// anything. A burn of a dead record still reports its account member so the
// caller frees bytes the reclaim has not returned yet.
func (b *Backend) AdminBurn(ctx context.Context, id store.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(id) != store.IDSize {
		return store.ErrNotFound
	}
	now := nowMs(b.clock)

	for attempt := 1; attempt <= 5; attempt++ {
		members, err := b.client.Do(ctx, b.client.B().Smembers().Key(grantIndexKey(id)).Build()).AsStrSlice()
		if err != nil {
			return fmt.Errorf("valkeystore: admin burn: %w", err)
		}
		keys := []string{recordKey(id), receiptKey(id), tombstoneKey(id), grantIndexKey(id)}
		for _, m := range members {
			if len(m) > 2 && m[1] == ':' {
				switch m[0] {
				case 'e':
					keys = append(keys, envelopeGrantKey(id, m[2:]))
				case 'g':
					keys = append(keys, fileGrantKey(id, m[2:]))
				}
			}
		}
		arr, err := adminBurnScript.Exec(ctx, b.client, keys, []string{strconv.FormatInt(now, 10)}).AsStrSlice()
		if err != nil {
			return fmt.Errorf("valkeystore: admin burn: %w", err)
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
	return fmt.Errorf("valkeystore: admin burn: index changed too many times")
}
