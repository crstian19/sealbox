//go:build integration

package valkeystore_test

// Valkey holds one copy of an envelope however many times it is read: a grant
// refers to the record, and the last view moves the record aside for the grants
// that are still alive.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/testctr"
)

// secretKeys returns every key of one secret, sorted.
func secretKeys(t *testing.T, client valkey.Client, id store.ID) []string {
	t.Helper()
	keys, err := client.Do(t.Context(), client.B().Keys().Pattern("sb:{"+id.String()+"}:*").Build()).AsStrSlice()
	if err != nil {
		t.Fatalf("keys: %v", err)
	}
	slices.Sort(keys)
	return keys
}

func TestValkeyOneEnvelopeCopy(t *testing.T) {
	client, st, _ := newTestValkey(t)
	ctx := t.Context()
	const views = 100
	env := bytes.Repeat([]byte{0x5C}, 143_390)
	// A first secret loads the scripts and sizes the connection buffers.
	warm := newReadySecret(ctx, t, st, 1, time.Hour, nil, env)
	if _, err := st.Read(ctx, warm.id, warm.read); err != nil {
		t.Fatalf("warm-up read: %v", err)
	}
	sec := newReadySecret(ctx, t, st, views, time.Hour, nil, env)
	before := testctr.UsedMemory(t, client)

	grants := make([][]byte, 0, views)
	for i := range views {
		res, err := st.Read(ctx, sec.id, sec.read)
		if err != nil || !bytes.Equal(res.Envelope, env) {
			t.Fatalf("read %d: %v", i, err)
		}
		grants = append(grants, res.EnvelopeGrant.Token)
	}
	growth := testctr.UsedMemory(t, client) - before
	t.Logf("%d reads of a %d-byte envelope: %d bytes", views, len(env), growth)
	if growth > 100<<10 {
		t.Fatalf("%d reads grew Valkey by %d bytes, less than one envelope was expected", views, growth)
	}

	// Every grant outlives the last view, whichever read handed it out.
	for i, g := range grants {
		got, err := st.Envelope(ctx, sec.id, g)
		if err != nil || !bytes.Equal(got.Envelope, env) || len(got.Srv) == 0 {
			t.Fatalf("grant of read %d after the last view: %v", i, err)
		}
	}

	// What is left of the record is what a grant needs, and it expires with them.
	moved := "sb:{" + sec.id.String() + "}:e:last"
	fields, err := client.Do(ctx, client.B().Hkeys().Key(moved).Build()).AsStrSlice()
	slices.Sort(fields)
	if err != nil || !slices.Equal(fields, []string{"env", "expiresAt", "srv"}) {
		t.Fatalf("fields of the moved record = %v, %v", fields, err)
	}
	ttl, err := client.Do(ctx, client.B().Pttl().Key(moved).Build()).ToInt64()
	if err != nil || ttl <= 0 || ttl > store.GrantTTL.Milliseconds() {
		t.Fatalf("moved record TTL = %d ms, %v, want at most the grant lifetime", ttl, err)
	}

	// A burn after the last view removes the copy at once.
	if err := st.Burn(ctx, sec.id, sec.manage); err != nil {
		t.Fatalf("burn: %v", err)
	}
	if keys := secretKeys(t, client, sec.id); !slices.Equal(keys, []string{"sb:{" + sec.id.String() + "}:r"}) {
		t.Fatalf("keys after the burn = %v, want only the receipt", keys)
	}
	if _, err := st.Envelope(ctx, sec.id, grants[0]); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("grant after the burn = %v, want ErrNotFound", err)
	}
}

// TestValkeyBurnIndexCoversTheMovedRecord pins the contract every burn relies
// on, the operator's included: each key that holds content after the last view
// is listed in the grant index as "e:<suffix>" or "g:<suffix>" and carries
// expiresAt, so a burn needs no other key name.
func TestValkeyBurnIndexCoversTheMovedRecord(t *testing.T) {
	client, st, _ := newTestValkey(t)
	ctx := t.Context()
	file := store.DeclaredFile{FileID: fileID(0x11), PaddedSize: 256}
	sec := newReadySecret(ctx, t, st, 2, time.Hour, []store.DeclaredFile{file}, []byte("envelope"))
	for range 2 {
		if _, err := st.Read(ctx, sec.id, sec.read); err != nil {
			t.Fatalf("read: %v", err)
		}
	}
	prefix := "sb:{" + sec.id.String() + "}:"
	members, err := client.Do(ctx, client.B().Smembers().Key(prefix+"gi").Build()).AsStrSlice()
	if err != nil {
		t.Fatalf("grant index: %v", err)
	}
	want := append(make([]string, 0, 3+len(members)), prefix+"gi", prefix+"r", prefix+"t")
	for _, m := range members {
		if !strings.HasPrefix(m, "e:") && !strings.HasPrefix(m, "g:") {
			t.Fatalf("index member %q has an unknown kind", m)
		}
		exp, err := client.Do(ctx, client.B().Hget().Key(prefix+m).Field("expiresAt").Build()).AsInt64()
		if err != nil || exp <= 0 {
			t.Fatalf("expiresAt of %q = %d, %v", m, exp, err)
		}
		want = append(want, prefix+m)
	}
	slices.Sort(want)
	if got := secretKeys(t, client, sec.id); !slices.Equal(got, want) {
		t.Fatalf("keys after the last view = %v, want the index to cover %v", got, want)
	}
}

// TestValkeyReadsGrantsOfThePreviousVersion checks the rolling update: a grant
// written before this version holds its own copy of the envelope and no moved
// record exists for it.
func TestValkeyReadsGrantsOfThePreviousVersion(t *testing.T) {
	client, st, clk := newTestValkey(t)
	ctx := t.Context()
	id := store.ID(bytes.Repeat([]byte{0x3D}, store.IDSize))
	grant := bytes.Repeat([]byte{0x3E}, store.TokenSize)
	hash := sha256.Sum256(grant)
	enc := base64.RawURLEncoding.EncodeToString
	if err := client.Do(ctx, client.B().Hset().Key("sb:{"+id.String()+"}:e:"+hex.EncodeToString(hash[:])).FieldValue().
		FieldValue("env", enc([]byte("envelope"))).
		FieldValue("srv", enc([]byte("share"))).
		FieldValue("expiresAt", strconv.FormatInt(clk.Now().Add(time.Minute).UnixMilli(), 10)).
		Build()).Error(); err != nil {
		t.Fatalf("write the old grant: %v", err)
	}
	got, err := st.Envelope(ctx, id, grant)
	if err != nil || string(got.Envelope) != "envelope" || string(got.Srv) != "share" {
		t.Fatalf("old grant = %q, %q, %v", got.Envelope, got.Srv, err)
	}
	clk.Advance(time.Minute)
	if _, err := st.Envelope(ctx, id, grant); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired old grant = %v, want ErrNotFound", err)
	}
}

// TestValkeyFullLastViewsDoNotGrow reads many one-view secrets on a full server:
// the last view gives back as much as its grant takes.
func TestValkeyFullLastViewsDoNotGrow(t *testing.T) {
	client, st, _ := newTestValkey(t)
	ctx := t.Context()
	const secrets = 500
	ready := make([]readySecret, secrets)
	for i := range ready {
		ready[i] = newReadySecret(ctx, t, st, 1, time.Hour, nil, bytes.Repeat([]byte{0x01}, 286))
	}
	testctr.SetMaxmemory(t, client, 1)
	if _, err := st.Read(ctx, ready[0].id, ready[0].read); err != nil {
		t.Fatalf("read: %v", err)
	}
	before := testctr.UsedMemory(t, client)
	for _, s := range ready[1:] {
		if _, err := st.Read(ctx, s.id, s.read); err != nil {
			t.Fatalf("read: %v", err)
		}
	}
	growth := testctr.UsedMemory(t, client) - before
	t.Logf("%d last views on a full server: %d bytes (%d each)", secrets-1, growth, growth/(secrets-1))
	if growth > 0 {
		t.Fatalf("last views grew a full server by %d bytes", growth)
	}
}
