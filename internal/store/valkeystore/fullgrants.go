package valkeystore

import (
	"context"
	"fmt"
	"strconv"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
)

// fullGrantsKey counts the file grants written while Valkey is at maxmemory. It
// shares the {stored} tag of the instance-wide counters.
const fullGrantsKey = "sb:{stored}:g"

// maxFullGrants is how many file grants a full server writes per GrantTTL. Two
// windows at about 350 bytes a grant are 14 MB, less than a quarter of the 64 MiB
// the chart leaves above maxmemory.
const maxFullGrants = 20_000

// allowFullGrants takes grants from the budget of a full server before a lean
// read runs. A read that does not fit is a backend fault and spends no view. The
// caller checks the token first: a refusal that depends on the record must not
// tell a client without it that the id exists.
func allowFullGrants(ctx context.Context, client valkey.Client, grants int) error {
	if grants == 0 {
		return nil
	}
	ok, err := fullGrantsScript.Exec(ctx, client, []string{fullGrantsKey}, []string{
		strconv.Itoa(grants),
		strconv.Itoa(maxFullGrants),
		strconv.FormatInt(store.GrantTTL.Milliseconds(), 10),
	}).ToInt64()
	if err != nil {
		return fmt.Errorf("valkeystore: grants on a full server: %w", err)
	}
	if ok != 1 {
		return fmt.Errorf("valkeystore: %w: no room for %d file grants", store.ErrFull, grants)
	}
	return nil
}
