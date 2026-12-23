//go:build integration

package valkeystore_test

// A Valkey past 80% of its maxmemory takes no new content, and past 90% it does
// not finish what it had accepted either, so the rest stays free for limiter counters and grants and reads never depend on
// the fallbacks of a full server.

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
	"github.com/crstian19/sealbox/internal/testctr"
)

func TestValkeyNearlyFullTakesNoNewContent(t *testing.T) {
	client, st, clk := newTestValkey(t)
	reqs := valkeystore.NewRequests(client, clk)
	ctx := t.Context()
	env := bytes.Repeat([]byte{0x01}, 1000)
	file := store.DeclaredFile{FileID: fileID(0x21), PaddedSize: 256}

	ready := newReadySecret(ctx, t, st, 2, time.Hour, []store.DeclaredFile{file}, env)
	pending, err := st.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour, EnvelopeBytes: 1000})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	openReq := completeRequest(ctx, t, reqs, newRequest(ctx, t, reqs))
	fileReq := completeRequest(ctx, t, reqs, newRequest(ctx, t, reqs))
	upload, err := reqs.ReserveResponse(ctx, fileReq.id, fileReq.respond, []store.DeclaredFile{file}, 1000, store.PendingTTL)
	if err != nil {
		t.Fatalf("reserve response: %v", err)
	}
	if err := reqs.MarkResponseFileUploaded(ctx, fileReq.id, upload.UploadToken, file.FileID); err != nil {
		t.Fatalf("mark response file: %v", err)
	}
	hash := bytes.Repeat([]byte{0x31}, 32)
	complete := func(token []byte) error {
		return st.Complete(ctx, pending.ID, token, store.Completion{LookupHash: hash, ReadHash: hash, Envelope: env})
	}
	adds := map[string]func() error{
		"reserve": func() error {
			_, err := st.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour, EnvelopeBytes: 1000})
			return err
		},
		"complete":        func() error { return complete(pending.CreatorToken) },
		"reserve request": func() error { _, err := reqs.ReserveRequest(ctx); return err },
		"respond":         func() error { return reqs.Respond(ctx, openReq.id, openReq.respond, env) },
		"reserve response": func() error {
			_, err := reqs.ReserveResponse(ctx, openReq.id, openReq.respond, []store.DeclaredFile{file}, 1000, store.PendingTTL)
			return err
		},
		"complete response": func() error { return reqs.CompleteResponse(ctx, fileReq.id, upload.UploadToken, env) },
	}

	// finishing are the calls of a record accepted earlier.
	finishing := map[string]bool{"complete": true, "complete response": true}

	// Short of maxmemory, so Valkey itself refuses nothing.
	counted := storedCounterOf(ctx, t, client)
	testctr.SetMaxmemory(t, client, testctr.UsedMemory(t, client)*100/83)
	for name, add := range adds {
		if finishing[name] {
			continue
		}
		if err := add(); !errors.Is(err, store.ErrFull) {
			t.Errorf("%s at 83%% = %v, want ErrFull", name, err)
		}
	}
	testctr.SetMaxmemory(t, client, testctr.UsedMemory(t, client)*100/93)
	for name, add := range adds {
		if err := add(); !errors.Is(err, store.ErrFull) {
			t.Errorf("%s on a nearly full server = %v, want ErrFull", name, err)
		}
	}
	// A refusal leaves no bytes counted.
	if got := storedCounterOf(ctx, t, client); got != counted {
		t.Errorf("stored bytes after the refusals = %d, want %d", got, counted)
	}
	// It depends on the memory only for a caller with the right token: without
	// it the answer is the one an unknown id gets.
	for name, err := range map[string]error{
		"complete": complete(tokenFor(pending.ID, "wrong")),
		"respond":  reqs.Respond(ctx, openReq.id, tokenFor(openReq.id, "wrong"), env),
	} {
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s with a wrong token = %v, want ErrNotFound", name, err)
		}
	}
	// Reads run their normal path: the grant of a view that is not the last
	// works, which it does not at maxmemory.
	res, err := st.Read(ctx, ready.id, ready.read)
	if err != nil {
		t.Fatalf("read on a nearly full server: %v", err)
	}
	if _, err := st.Envelope(ctx, ready.id, res.EnvelopeGrant.Token); err != nil {
		t.Fatalf("envelope grant on a nearly full server: %v", err)
	}

	// A record accepted earlier finishes past 80%: its files may be uploaded.
	testctr.SetMaxmemory(t, client, testctr.UsedMemory(t, client)*100/83)
	for name := range finishing {
		if err := adds[name](); err != nil {
			t.Errorf("%s at 83%%: %v", name, err)
		}
	}
	// Under 80% the refused calls go through.
	testctr.SetMaxmemory(t, client, testctr.UsedMemory(t, client)*100/70)
	for _, name := range []string{"reserve", "reserve request", "respond"} {
		if err := adds[name](); err != nil {
			t.Errorf("%s under the threshold: %v", name, err)
		}
	}
	// A server that evicts makes its own room.
	testctr.SetMaxmemory(t, client, testctr.UsedMemory(t, client)*100/93)
	setValkeyConfig(t, client, "maxmemory-policy", "allkeys-lru")
	if err := adds["reserve"](); err != nil {
		t.Errorf("reserve on a server that evicts: %v", err)
	}
	setValkeyConfig(t, client, "maxmemory-policy", "noeviction")
	// Without a maxmemory there is nothing to measure against.
	testctr.SetMaxmemory(t, client, 0)
	if err := adds["reserve"](); err != nil {
		t.Errorf("reserve without maxmemory: %v", err)
	}
}

// TestValkeyWithoutInfoTakesNewContent keeps creation working for a user whose
// ACL blocks INFO, as managed services do: the threshold is then off.
func TestValkeyWithoutInfoTakesNewContent(t *testing.T) {
	client, st, _ := newTestValkey(t)
	ctx := t.Context()
	testctr.SetMaxmemory(t, client, testctr.UsedMemory(t, client)*100/82)
	if err := client.Do(ctx, client.B().Arbitrary("ACL", "SETUSER", "default", "-info").Build()).Error(); err != nil {
		t.Fatalf("acl setuser: %v", err)
	}
	if _, err := st.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour}); err != nil {
		t.Fatalf("reserve without INFO: %v", err)
	}
}
