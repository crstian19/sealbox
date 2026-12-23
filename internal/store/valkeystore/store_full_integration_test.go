//go:build integration

package valkeystore_test

// A Valkey at maxmemory with noeviction must still serve every path that only
// reads, spends or frees an existing record, while every path that adds a
// record or bytes keeps answering a backend fault (the uniform 503 at the
// HTTP layer). The scripts of the first group carry the allow-oom shebang.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
	"github.com/crstian19/sealbox/internal/testctr"
)

// fillToMaxmemory puts the server just over its limit, so every write that
// needs memory is refused, and proves it with a probe write. It measures again
// before each try: the server frees buffers on its own, and walking down from
// one old measure took seconds, long enough for a test's records to expire. Only
// for a test that then frees room; to keep the server full, set the limit to 1.
func fillToMaxmemory(t *testing.T, client valkey.Client) {
	t.Helper()
	const probe = "sb:__oom_probe"
	for below := int64(64); below <= 1<<20; below += 64 {
		testctr.SetMaxmemory(t, client, testctr.UsedMemory(t, client)-below)
		err := client.Do(t.Context(), client.B().Set().Key(probe).Value("1").Build()).Error()
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "oom") {
				t.Fatalf("the probe write failed with %v, want an OOM error", err)
			}
			return
		}
		if err := client.Do(t.Context(), client.B().Del().Key(probe).Build()).Error(); err != nil {
			t.Fatalf("delete the probe key: %v", err)
		}
	}
	t.Fatal("could not put the server at maxmemory")
}

// dropClient deletes the ballast key before the first change of the limit, so
// the memory drops right after it was measured. It counts the changes.
type dropClient struct {
	valkey.Client
	limits int
}

func (c *dropClient) Do(ctx context.Context, cmd valkey.Completed) valkey.ValkeyResult {
	if slices.Contains(cmd.Commands(), "maxmemory") {
		if c.limits++; c.limits == 1 {
			if err := c.Client.Do(ctx, c.B().Del().Key("ballast").Build()).Error(); err != nil {
				panic(err)
			}
		}
	}
	return c.Client.Do(ctx, cmd)
}

// TestFillToMaxmemoryFollowsADrop frees 4 MiB during the fill, as the server
// does with its own buffers. Walking down all of it takes 65,536 tries.
func TestFillToMaxmemoryFollowsADrop(t *testing.T) {
	client, _, _ := newTestValkey(t)
	if err := client.Do(t.Context(), client.B().Set().Key("ballast").Value(strings.Repeat("x", 4<<20)).Build()).Error(); err != nil {
		t.Fatalf("set ballast: %v", err)
	}

	drop := &dropClient{Client: client}
	fillToMaxmemory(t, drop)
	if drop.limits > 5_000 {
		t.Fatalf("the fill took %d tries", drop.limits)
	}
}

// tokenFor derives a deterministic 32-byte token for a test label and id.
func tokenFor(id store.ID, label string) []byte {
	sum := sha256.Sum256(append([]byte(label+":"), id...))
	return sum[:]
}

type readySecret struct {
	id       store.ID
	manage   []byte
	lookup   []byte
	read     []byte
	files    []store.DeclaredFile
	envelope []byte
}

// newReadySecret reserves and completes a secret under the current memory
// limit, with deterministic tokens derived from its id.
func newReadySecret(ctx context.Context, t *testing.T, st store.Store, views int, expiry time.Duration, files []store.DeclaredFile, env []byte) readySecret {
	t.Helper()
	res, err := st.Reserve(ctx, store.Reservation{Views: views, Expiry: expiry, Files: files})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	for _, f := range files {
		if err := st.MarkFileUploaded(ctx, res.ID, res.CreatorToken, f.FileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
	}
	lookup := tokenFor(res.ID, "lookup")
	read := tokenFor(res.ID, "read")
	lh := sha256.Sum256(lookup)
	rh := sha256.Sum256(read)
	if err := st.Complete(ctx, res.ID, res.CreatorToken, store.Completion{
		LookupHash: lh[:],
		ReadHash:   rh[:],
		Envelope:   env,
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	return readySecret{id: res.ID, manage: res.ManageToken, lookup: lookup, read: read, files: files, envelope: env}
}

func fileID(b byte) []byte { return bytes.Repeat([]byte{b}, store.IDSize) }

type readyRequest struct {
	id      store.ID
	creator []byte
	read    []byte
	respond []byte
	pk      []byte
}

func newRequest(ctx context.Context, t *testing.T, reqs store.RequestStore) readyRequest {
	t.Helper()
	res, err := reqs.ReserveRequest(ctx)
	if err != nil {
		t.Fatalf("reserve request: %v", err)
	}
	return readyRequest{id: res.ID, creator: res.CreatorToken}
}

func completeRequest(ctx context.Context, t *testing.T, reqs store.RequestStore, r readyRequest) readyRequest {
	t.Helper()
	r.pk = bytes.Repeat([]byte{0x42}, store.XWingPublicKeySize)
	r.read = tokenFor(r.id, "read")
	r.respond = tokenFor(r.id, "respond")
	rh := sha256.Sum256(r.read)
	ph := sha256.Sum256(r.respond)
	if err := reqs.CompleteRequest(ctx, r.id, r.creator, store.RequestCompletion{
		PK: r.pk, ReadHash: rh[:], RespondHash: ph[:], TTL: 24 * time.Hour,
	}); err != nil {
		t.Fatalf("complete request: %v", err)
	}
	return r
}

// assertBackendRefusal checks an add path that must fail without returning the
// uniform not-found sentinel: its failure is the backend 503 path.
func assertBackendRefusal(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s succeeded at maxmemory, want a backend refusal", name)
	}
	if errors.Is(err, store.ErrNotFound) {
		t.Fatalf("%s returned ErrNotFound at maxmemory, want a backend refusal", name)
	}
}

// TestValkeyStoreFullReadsAndRefusals drives the secret and request store
// against a real Valkey at maxmemory: reads, spends, frees and the janitor
// work, while creation, reservation and upload marks keep failing.
func TestValkeyStoreFullReadsAndRefusals(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := context.Background()
	baseTime := clk.Now()

	t.Run("reads spends frees and add refusals", func(t *testing.T) {
		testctr.SetMaxmemory(t, client, 0)
		flushTestDB(t, client)
		clk.now = baseTime
		secrets := valkeystore.NewWithMaxStoredBytes(client, clk, 0)
		requests := valkeystore.NewRequestsWithMaxStoredBytes(client, clk, 0)

		// One ready secret read twice at maxmemory, with a declared file.
		fileA := fileID(0xA1)
		readTwice := newReadySecret(ctx, t, secrets, 2, 24*time.Hour,
			[]store.DeclaredFile{{FileID: fileA, PaddedSize: 256}}, bytes.Repeat([]byte{0x11}, 128))

		// A secret to burn: a large envelope frees real memory, and its
		// declared file frees account bytes.
		burnMe := newReadySecret(ctx, t, secrets, 1, 24*time.Hour,
			[]store.DeclaredFile{{FileID: fileID(0xB1), PaddedSize: 8192}}, bytes.Repeat([]byte{0x22}, 128<<10))

		// Pending records for the add-path refusals.
		pendingSecret, err := secrets.Reserve(ctx, store.Reservation{Views: 1, Expiry: 24 * time.Hour})
		if err != nil {
			t.Fatalf("reserve pending secret: %v", err)
		}
		pendingFile, err := secrets.Reserve(ctx, store.Reservation{
			Views: 1, Expiry: 24 * time.Hour,
			Files: []store.DeclaredFile{{FileID: fileID(0xC1), PaddedSize: 128}},
		})
		if err != nil {
			t.Fatalf("reserve pending file secret: %v", err)
		}

		// Requests: open, answered text, answered files, responding and a
		// responding reservation with every file already marked.
		openReq := completeRequest(ctx, t, requests, newRequest(ctx, t, requests))

		pendingReq := newRequest(ctx, t, requests)

		answeredText := completeRequest(ctx, t, requests, newRequest(ctx, t, requests))
		if err := requests.Respond(ctx, answeredText.id, answeredText.respond, []byte{0x01, 0x02, 0x03}); err != nil {
			t.Fatalf("respond text: %v", err)
		}

		answeredFile := completeRequest(ctx, t, requests, newRequest(ctx, t, requests))
		fileR := store.DeclaredFile{FileID: fileID(0xD1), PaddedSize: 512}
		resFile, err := requests.ReserveResponse(ctx, answeredFile.id, answeredFile.respond, []store.DeclaredFile{fileR}, 0, store.PendingTTL)
		if err != nil {
			t.Fatalf("reserve response: %v", err)
		}
		if err := requests.MarkResponseFileUploaded(ctx, answeredFile.id, resFile.UploadToken, fileR.FileID); err != nil {
			t.Fatalf("mark response uploaded: %v", err)
		}
		if err := requests.CompleteResponse(ctx, answeredFile.id, resFile.UploadToken, []byte{0x04, 0x05}); err != nil {
			t.Fatalf("complete response: %v", err)
		}

		responding := completeRequest(ctx, t, requests, newRequest(ctx, t, requests))
		fileL := store.DeclaredFile{FileID: fileID(0xE1), PaddedSize: 256}
		resResponding, err := requests.ReserveResponse(ctx, responding.id, responding.respond, []store.DeclaredFile{fileL}, 0, store.PendingTTL)
		if err != nil {
			t.Fatalf("reserve responding: %v", err)
		}

		// A second responding request whose window will have lapsed when the
		// add-path respond runs at maxmemory: the prelude must stop before
		// changing the record.
		respondingLapsed := completeRequest(ctx, t, requests, newRequest(ctx, t, requests))
		if _, err := requests.ReserveResponse(ctx, respondingLapsed.id, respondingLapsed.respond,
			[]store.DeclaredFile{{FileID: fileID(0xE2), PaddedSize: 256}}, 0, store.PendingTTL); err != nil {
			t.Fatalf("reserve lapsed response: %v", err)
		}

		readyResponse := completeRequest(ctx, t, requests, newRequest(ctx, t, requests))
		fileC := store.DeclaredFile{FileID: fileID(0xF1), PaddedSize: 128}
		resReady, err := requests.ReserveResponse(ctx, readyResponse.id, readyResponse.respond, []store.DeclaredFile{fileC}, 0, store.PendingTTL)
		if err != nil {
			t.Fatalf("reserve ready response: %v", err)
		}
		if err := requests.MarkResponseFileUploaded(ctx, readyResponse.id, resReady.UploadToken, fileC.FileID); err != nil {
			t.Fatalf("mark ready response uploaded: %v", err)
		}

		testctr.SetMaxmemory(t, client, 1)

		// Meta and status are plain reads behind the read-side limiter at the
		// HTTP layer; the store scripts must work too.
		meta, err := secrets.Meta(ctx, readTwice.id, readTwice.lookup)
		if err != nil {
			t.Fatalf("meta at maxmemory: %v", err)
		}
		if meta.ViewsLeft != 2 || len(meta.Files) != 1 || meta.Files[0].PaddedSize != 256 {
			t.Fatalf("meta at maxmemory = %+v", meta)
		}
		if _, err := secrets.Meta(ctx, readTwice.id, tokenFor(readTwice.id, "wrong")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta wrong token = %v, want ErrNotFound", err)
		}
		if _, err := secrets.Meta(ctx, store.ID(bytes.Repeat([]byte{0x99}, store.IDSize)), readTwice.lookup); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("meta unknown id = %v, want ErrNotFound", err)
		}
		st, err := secrets.Status(ctx, readTwice.id, readTwice.manage)
		if err != nil {
			t.Fatalf("status at maxmemory: %v", err)
		}
		if st.State != store.StateReady || st.ViewsLeft != 2 {
			t.Fatalf("status at maxmemory = %+v", st)
		}
		if _, err := secrets.Status(ctx, readTwice.id, tokenFor(readTwice.id, "wrong")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("status wrong token = %v, want ErrNotFound", err)
		}

		// First read of two at maxmemory spends one view and returns grants.
		read1, err := secrets.Read(ctx, readTwice.id, readTwice.read)
		if err != nil {
			t.Fatalf("read at maxmemory: %v", err)
		}
		if read1.ViewsLeft != 1 || !bytes.Equal(read1.Envelope, readTwice.envelope) {
			t.Fatalf("first read at maxmemory: views_left=%d env=%v", read1.ViewsLeft, read1.Envelope)
		}
		// The lean non-last read at maxmemory keeps no envelope copy in
		// Valkey, so its returned envelope grant answers the uniform
		// not-found; the record survives for another read.
		if _, err := secrets.Envelope(ctx, readTwice.id, read1.EnvelopeGrant.Token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("envelope grant of a lean non-last read = %v, want ErrNotFound", err)
		}
		if err := secrets.FileGrant(ctx, readTwice.id, fileA, read1.FileGrants[0].Grant.Token); err != nil {
			t.Fatalf("file grant at maxmemory: %v", err)
		}
		if err := secrets.FileGrant(ctx, readTwice.id, fileA, tokenFor(readTwice.id, "bad-grant")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("wrong file grant = %v, want ErrNotFound", err)
		}

		// Last view at maxmemory deletes the record and frees its account
		// bytes; the tombstones and grants it writes are part of the script.
		beforeLast := storedCounterOf(ctx, t, client)
		read2, err := secrets.Read(ctx, readTwice.id, readTwice.read)
		if err != nil {
			t.Fatalf("last read at maxmemory: %v", err)
		}
		if read2.ViewsLeft != 0 {
			t.Fatalf("last read views_left = %d, want 0", read2.ViewsLeft)
		}
		// The last view keeps the envelope copy in its grant (after freeing
		// the record), so the re-fetch still works at maxmemory.
		env2, err := secrets.Envelope(ctx, readTwice.id, read2.EnvelopeGrant.Token)
		if err != nil {
			t.Fatalf("envelope grant after the last view at maxmemory: %v", err)
		}
		if !bytes.Equal(env2.Envelope, readTwice.envelope) {
			t.Fatal("envelope grant after the last view returned different bytes")
		}
		if got := storedCounterOf(ctx, t, client); got != beforeLast-256 {
			t.Fatalf("counter after last read = %d, want %d", got, beforeLast-256)
		}
		if exists, err := secrets.Exists(ctx, readTwice.id); err != nil || exists {
			t.Fatalf("record after last read: exists=%v err=%v", exists, err)
		}
		if _, err := secrets.Read(ctx, readTwice.id, readTwice.read); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("read after last view = %v, want ErrNotFound", err)
		}

		// Wrong token and unknown id stay not-found on read at maxmemory.
		if _, err := secrets.Read(ctx, readTwice.id, tokenFor(readTwice.id, "wrong")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("wrong read token at maxmemory = %v, want ErrNotFound", err)
		}
		if _, err := secrets.Read(ctx, store.ID(bytes.Repeat([]byte{0x98}, store.IDSize)), readTwice.read); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown id read at maxmemory = %v, want ErrNotFound", err)
		}

		// Add paths refuse at maxmemory: reservation with and without files,
		// completion and upload mark.
		beforeReserve := storedCounterOf(ctx, t, client)
		if _, err := secrets.Reserve(ctx, store.Reservation{Views: 1, Expiry: 24 * time.Hour}); err == nil {
			t.Fatal("text-only reserve succeeded at maxmemory, want a backend refusal")
		}
		// The text-only reservation failed at the record script, not at the
		// account, so it must not have moved the account.
		if got := storedCounterOf(ctx, t, client); got != beforeReserve {
			t.Fatalf("counter after refused text-only reserve = %d, want %d", got, beforeReserve)
		}
		if _, err := secrets.Reserve(ctx, store.Reservation{
			Views: 1, Expiry: 24 * time.Hour,
			Files: []store.DeclaredFile{{FileID: fileID(0x77), PaddedSize: 4096}},
		}); err == nil {
			t.Fatal("reserve with a file succeeded at maxmemory, want a backend refusal")
		}
		if got := storedCounterOf(ctx, t, client); got != beforeReserve {
			t.Fatalf("counter after refused file reserve = %d, want %d", got, beforeReserve)
		}
		lookup := tokenFor(pendingSecret.ID, "lookup")
		read := tokenFor(pendingSecret.ID, "read")
		lh := sha256.Sum256(lookup)
		rh := sha256.Sum256(read)
		assertBackendRefusal(t, "complete secret", secrets.Complete(ctx, pendingSecret.ID, pendingSecret.CreatorToken, store.Completion{
			LookupHash: lh[:], ReadHash: rh[:], Envelope: []byte{0x01, 0x02},
		}))
		assertBackendRefusal(t, "mark file uploaded", secrets.MarkFileUploaded(ctx, pendingFile.ID, pendingFile.CreatorToken, fileID(0xC1)))

		// Request read paths work at maxmemory.
		pk, err := requests.RequestKey(ctx, openReq.id, openReq.respond)
		if err != nil {
			t.Fatalf("request key at maxmemory: %v", err)
		}
		if !bytes.Equal(pk, openReq.pk) {
			t.Fatal("request key at maxmemory mismatch")
		}
		if _, err := requests.RequestKey(ctx, openReq.id, tokenFor(openReq.id, "wrong")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("request key wrong token = %v, want ErrNotFound", err)
		}

		beforeTextRead := storedCounterOf(ctx, t, client)
		textRead, err := requests.ReadResponse(ctx, answeredText.id, answeredText.read)
		if err != nil {
			t.Fatalf("read text response at maxmemory: %v", err)
		}
		if !bytes.Equal(textRead.Envelope, []byte{0x01, 0x02, 0x03}) {
			t.Fatalf("text response envelope = %v", textRead.Envelope)
		}
		if got := storedCounterOf(ctx, t, client); got != beforeTextRead-3 {
			t.Fatalf("counter after text response read = %d, want %d", got, beforeTextRead-3)
		}

		beforeFileRead := storedCounterOf(ctx, t, client)
		fileRead, err := requests.ReadResponse(ctx, answeredFile.id, answeredFile.read)
		if err != nil {
			t.Fatalf("read file response at maxmemory: %v", err)
		}
		if len(fileRead.FileGrants) != 1 {
			t.Fatalf("file response grants = %d, want 1", len(fileRead.FileGrants))
		}
		if err := requests.RequestFileGrant(ctx, answeredFile.id, fileR.FileID, fileRead.FileGrants[0].Grant.Token); err != nil {
			t.Fatalf("request file grant at maxmemory: %v", err)
		}
		if got := storedCounterOf(ctx, t, client); got != beforeFileRead-512 {
			t.Fatalf("counter after file response read = %d, want %d", got, beforeFileRead-512)
		}

		// Request add paths refuse at maxmemory.
		if _, err := requests.ReserveRequest(ctx); err == nil {
			t.Fatal("reserve request succeeded at maxmemory, want a backend refusal")
		}
		// pendingReq was created before the fill; its completion must refuse.
		rhP := sha256.Sum256(tokenFor(pendingReq.id, "read"))
		phP := sha256.Sum256(tokenFor(pendingReq.id, "respond"))
		assertBackendRefusal(t, "complete request", requests.CompleteRequest(ctx, pendingReq.id, pendingReq.creator, store.RequestCompletion{
			PK: bytes.Repeat([]byte{0x42}, store.XWingPublicKeySize), ReadHash: rhP[:], RespondHash: phP[:], TTL: 24 * time.Hour,
		}))
		if err := requests.Respond(ctx, openReq.id, openReq.respond, []byte{0x01, 0x02}); err == nil {
			t.Fatal("respond succeeded at maxmemory, want a backend refusal")
		}
		if _, err := requests.RequestKey(ctx, openReq.id, openReq.respond); err != nil {
			t.Fatalf("open request changed after refused respond: %v", err)
		}
		refusedFile := store.DeclaredFile{FileID: fileID(0x88), PaddedSize: 1024}
		if _, err := requests.ReserveResponse(ctx, openReq.id, openReq.respond, []store.DeclaredFile{refusedFile}, 0, store.PendingTTL); err == nil {
			t.Fatal("reserve response succeeded at maxmemory, want a backend refusal")
		}
		if err := requests.MarkResponseFileUploaded(ctx, responding.id, resResponding.UploadToken, fileL.FileID); err == nil {
			t.Fatal("mark response uploaded succeeded at maxmemory, want a backend refusal")
		}
		assertBackendRefusal(t, "complete response", requests.CompleteResponse(ctx, readyResponse.id, resReady.UploadToken, []byte{0x06, 0x07}))

		// The lapse prelude of RequestKey writes the lapsed hash and the
		// account release at maxmemory: the reservation's bytes come back.
		clk.Advance(store.PendingTTL + time.Second)
		assertBackendRefusal(t, "respond lapsed at maxmemory",
			requests.Respond(ctx, respondingLapsed.id, respondingLapsed.respond, []byte{0x08}))
		state, err := client.Do(ctx, client.B().Hget().Key("sb:{"+respondingLapsed.id.String()+"}:q").Field("state").Build()).ToString()
		if err != nil || state != string(store.RequestStateResponding) {
			t.Fatalf("state after refused lapsed respond = %q (%v), want responding", state, err)
		}
		if _, err := requests.RequestKey(ctx, responding.id, responding.respond); err != nil {
			t.Fatalf("request key lapse at maxmemory: %v", err)
		}
		// Every reservation is past its deadline, and the refused respond gave
		// its own bytes back: only the secret to burn still counts.
		if got := storedCounterOf(ctx, t, client); got != 8192 {
			t.Fatalf("counter after lapse = %d, want 8192", got)
		}

		// Burn frees the record, grants and tombstone, and its account bytes.
		beforeBurn := storedCounterOf(ctx, t, client)
		if err := secrets.Burn(ctx, burnMe.id, burnMe.manage); err != nil {
			t.Fatalf("burn at maxmemory: %v", err)
		}
		if got := storedCounterOf(ctx, t, client); got != beforeBurn-8192 {
			t.Fatalf("counter after burn = %d, want %d", got, beforeBurn-8192)
		}
		if exists, err := secrets.Exists(ctx, burnMe.id); err != nil || exists {
			t.Fatalf("record after burn: exists=%v err=%v", exists, err)
		}
	})

	t.Run("burn frees room for create", func(t *testing.T) {
		testctr.SetMaxmemory(t, client, 0)
		flushTestDB(t, client)
		clk.now = baseTime
		secrets := valkeystore.NewWithMaxStoredBytes(client, clk, 0)

		// Large enough that losing it takes the server under four fifths.
		burnMe := newReadySecret(ctx, t, secrets, 1, 24*time.Hour, nil, bytes.Repeat([]byte{0x44}, 1<<20))
		fillToMaxmemory(t, client)
		if err := secrets.Burn(ctx, burnMe.id, burnMe.manage); err != nil {
			t.Fatalf("burn at maxmemory: %v", err)
		}
		if _, err := secrets.Reserve(ctx, store.Reservation{Views: 1, Expiry: 24 * time.Hour}); err != nil {
			t.Fatalf("reserve after burn at maxmemory: %v", err)
		}
	})

	t.Run("janitor reclaim and expiry free room", func(t *testing.T) {
		testctr.SetMaxmemory(t, client, 0)
		flushTestDB(t, client)
		clk.now = baseTime
		secrets := valkeystore.NewWithMaxStoredBytes(client, clk, 0)

		// A due account entry, as an expired record leaves behind.
		member := valkeystore.NewStoredMemberForTest("sb:{due}:s", 4096)
		now := clk.Now().UnixMilli()
		if fits, err := valkeystore.ReserveStoredForTest(ctx, client, member, 0, now+time.Hour.Milliseconds(), now); err != nil || !fits {
			t.Fatalf("reserve stored: fits=%v err=%v", fits, err)
		}
		clk.Advance(2 * time.Hour)
		testctr.SetMaxmemory(t, client, 1)
		if err := secrets.(store.Reclaimer).ReclaimExpired(ctx); err != nil {
			t.Fatalf("janitor reclaim at maxmemory: %v", err)
		}
		if got := storedCounterOf(ctx, t, client); got != 0 {
			t.Fatalf("counter after reclaim = %d, want 0", got)
		}
		if got := storedIndexSize(ctx, t, client); got != 0 {
			t.Fatalf("index after reclaim = %d, want 0", got)
		}

		// Expiry frees the record physically and the next reservation
		// reclaims its account entry before counting its own bytes.
		testctr.SetMaxmemory(t, client, 0)
		flushTestDB(t, client)
		clk.now = baseTime
		oldFile := fileID(0x66)
		newReadySecret(ctx, t, secrets, 1, 2*time.Second,
			[]store.DeclaredFile{{FileID: oldFile, PaddedSize: 256}}, bytes.Repeat([]byte{0x33}, 1<<20))
		fillToMaxmemory(t, client)
		time.Sleep(2500 * time.Millisecond)
		clk.Advance(3 * time.Second)
		if _, err := secrets.Reserve(ctx, store.Reservation{
			Views: 1, Expiry: 24 * time.Hour,
			Files: []store.DeclaredFile{{FileID: fileID(0x67), PaddedSize: 256}},
		}); err != nil {
			t.Fatalf("reserve after expiry: %v", err)
		}
		if got := storedCounterOf(ctx, t, client); got != 256 {
			t.Fatalf("counter after expiry and reserve = %d, want 256", got)
		}
	})
}

// TestValkeyStoreFullReadMemoryBounded checks the lean maxmemory read does
// not copy the envelope into a grant on each non-last view: 50 reads of a
// 100-view max-size secret keep going past maxmemory but use only a small
// amount of extra memory, and the last view still leaves a working grant.
func TestValkeyStoreFullReadMemoryBounded(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := context.Background()
	baseTime := clk.Now()

	t.Run("50 non-last reads", func(t *testing.T) {
		testctr.SetMaxmemory(t, client, 0)
		flushTestDB(t, client)
		clk.now = baseTime
		secrets := valkeystore.NewWithMaxStoredBytes(client, clk, 0)

		env := bytes.Repeat([]byte{0x5A}, 64<<10)
		secret := newReadySecret(ctx, t, secrets, 100, 24*time.Hour, nil, env)
		testctr.SetMaxmemory(t, client, 1)

		before := testctr.UsedMemory(t, client)
		for i := range 50 {
			res, err := secrets.Read(ctx, secret.id, secret.read)
			if err != nil {
				t.Fatalf("read %d at maxmemory: %v", i+1, err)
			}
			if res.ViewsLeft != 99-i {
				t.Fatalf("read %d views_left = %d, want %d", i+1, res.ViewsLeft, 99-i)
			}
			if !bytes.Equal(res.Envelope, env) {
				t.Fatalf("read %d returned a different envelope", i+1)
			}
		}
		growth := testctr.UsedMemory(t, client) - before
		if growth > 100<<10 {
			t.Fatalf("50 reads grew used_memory by %d bytes, want at most %d", growth, 100<<10)
		}
	})

	t.Run("last view grant re-fetch", func(t *testing.T) {
		testctr.SetMaxmemory(t, client, 0)
		flushTestDB(t, client)
		clk.now = baseTime
		secrets := valkeystore.NewWithMaxStoredBytes(client, clk, 0)

		env := bytes.Repeat([]byte{0x6B}, 64<<10)
		secret := newReadySecret(ctx, t, secrets, 1, 24*time.Hour, nil, env)
		testctr.SetMaxmemory(t, client, 1)

		res, err := secrets.Read(ctx, secret.id, secret.read)
		if err != nil {
			t.Fatalf("last read at maxmemory: %v", err)
		}
		if res.ViewsLeft != 0 || !bytes.Equal(res.Envelope, env) {
			t.Fatalf("last read at maxmemory: views_left=%d env_match=%v", res.ViewsLeft, bytes.Equal(res.Envelope, env))
		}
		got, err := secrets.Envelope(ctx, secret.id, res.EnvelopeGrant.Token)
		if err != nil {
			t.Fatalf("envelope grant after last view at maxmemory: %v", err)
		}
		if !bytes.Equal(got.Envelope, env) {
			t.Fatal("envelope grant after last view returned different bytes")
		}
	})

	t.Run("request response read", func(t *testing.T) {
		testctr.SetMaxmemory(t, client, 0)
		flushTestDB(t, client)
		clk.now = baseTime
		requests := valkeystore.NewRequestsWithMaxStoredBytes(client, clk, 0)
		req := completeRequest(ctx, t, requests, newRequest(ctx, t, requests))
		file := store.DeclaredFile{FileID: fileID(0x52), PaddedSize: 512}
		res, err := requests.ReserveResponse(ctx, req.id, req.respond, []store.DeclaredFile{file}, 0, store.PendingTTL)
		if err != nil {
			t.Fatalf("reserve response: %v", err)
		}
		if err := requests.MarkResponseFileUploaded(ctx, req.id, res.UploadToken, file.FileID); err != nil {
			t.Fatalf("mark response uploaded: %v", err)
		}
		env := bytes.Repeat([]byte{0x6C}, 64<<10)
		if err := requests.CompleteResponse(ctx, req.id, res.UploadToken, env); err != nil {
			t.Fatalf("complete response: %v", err)
		}
		testctr.SetMaxmemory(t, client, 1)

		read, err := requests.ReadResponse(ctx, req.id, req.read)
		if err != nil {
			t.Fatalf("read response at maxmemory: %v", err)
		}
		if !bytes.Equal(read.Envelope, env) {
			t.Fatal("read response at maxmemory returned a different envelope")
		}
		if len(read.FileGrants) != 1 {
			t.Fatalf("response read grants = %d, want 1", len(read.FileGrants))
		}
		if err := requests.RequestFileGrant(ctx, req.id, file.FileID, read.FileGrants[0].Grant.Token); err != nil {
			t.Fatalf("response file grant at maxmemory: %v", err)
		}
	})
}

// abortLeanClient intercepts the allow-oom lean retry (its last script argument
// is the lean flag "1") and returns an error without running it, so a test can
// prove the normal script's OOM refusal changed nothing before the fallback.
type abortLeanClient struct {
	valkey.Client
	mu      sync.Mutex
	aborted int
}

func (c *abortLeanClient) Do(ctx context.Context, cmd valkey.Completed) valkey.ValkeyResult {
	cmds := cmd.Commands()
	if len(cmds) > 0 {
		switch strings.ToUpper(cmds[0]) {
		case "EVAL", "EVALSHA", "EVAL_RO", "EVALSHA_RO":
			if cmds[len(cmds)-1] == "1" {
				c.mu.Lock()
				c.aborted++
				c.mu.Unlock()
				return valkey.NewErrorResult(errors.New("test: aborted lean script"))
			}
		}
	}
	return c.Client.Do(ctx, cmd)
}

func (c *abortLeanClient) abortedCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.aborted
}

// keysWithPrefix returns every key under prefix in sorted order.
func keysWithPrefix(t *testing.T, client valkey.Client, prefix string) []string {
	t.Helper()
	var keys []string
	var cursor uint64
	for {
		scan, err := client.Do(t.Context(), client.B().Scan().Cursor(cursor).Match(prefix+"*").Count(100).Build()).AsScanEntry()
		if err != nil {
			t.Fatalf("scan %s*: %v", prefix, err)
		}
		keys = append(keys, scan.Elements...)
		cursor = scan.Cursor
		if cursor == 0 {
			sort.Strings(keys)
			return keys
		}
	}
}

// TestValkeyStoreFullReadFirstAttemptChangesNothing proves the normal (no
// shebang) read scripts stop at their first write at maxmemory before changing
// anything; the lean fallback is aborted here so only the refused first run
// can have touched the store.
func TestValkeyStoreFullReadFirstAttemptChangesNothing(t *testing.T) {
	client, _, clk := newTestValkey(t)
	ctx := context.Background()
	baseTime := clk.Now()

	t.Run("secret read", func(t *testing.T) {
		testctr.SetMaxmemory(t, client, 0)
		flushTestDB(t, client)
		clk.now = baseTime
		run := valkeystore.NewWithMaxStoredBytes(client, clk, 0)
		secret := newReadySecret(ctx, t, run, 2, 24*time.Hour, nil, bytes.Repeat([]byte{0x3C}, 16<<10))
		testctr.SetMaxmemory(t, client, 1)

		recKey := "sb:{" + secret.id.String() + "}:s"
		rcptKey := "sb:{" + secret.id.String() + "}:r"
		prefix := "sb:{" + secret.id.String() + "}:"
		recBefore, err := client.Do(ctx, client.B().Hgetall().Key(recKey).Build()).AsStrMap()
		if err != nil {
			t.Fatalf("hgetall record: %v", err)
		}
		rcptBefore, err := client.Do(ctx, client.B().Hgetall().Key(rcptKey).Build()).AsStrMap()
		if err != nil {
			t.Fatalf("hgetall receipt: %v", err)
		}
		keysBefore := keysWithPrefix(t, client, prefix)

		abort := &abortLeanClient{Client: client}
		wrapped := valkeystore.NewWithMaxStoredBytes(abort, clk, 0)
		if _, err := wrapped.Read(ctx, secret.id, secret.read); err == nil {
			t.Fatal("read succeeded with the lean fallback aborted")
		}
		if abort.abortedCount() != 1 {
			t.Fatalf("aborted lean scripts = %d, want 1", abort.abortedCount())
		}

		recAfter, err := client.Do(ctx, client.B().Hgetall().Key(recKey).Build()).AsStrMap()
		if err != nil {
			t.Fatalf("hgetall record after: %v", err)
		}
		rcptAfter, err := client.Do(ctx, client.B().Hgetall().Key(rcptKey).Build()).AsStrMap()
		if err != nil {
			t.Fatalf("hgetall receipt after: %v", err)
		}
		if !reflect.DeepEqual(recBefore, recAfter) {
			t.Fatalf("the refused normal read changed the record:\nbefore %v\nafter  %v", recBefore, recAfter)
		}
		if !reflect.DeepEqual(rcptBefore, rcptAfter) {
			t.Fatalf("the refused normal read changed the receipt:\nbefore %v\nafter  %v", rcptBefore, rcptAfter)
		}
		if keysAfter := keysWithPrefix(t, client, prefix); !reflect.DeepEqual(keysBefore, keysAfter) {
			t.Fatalf("the refused normal read changed the keys:\nbefore %v\nafter  %v", keysBefore, keysAfter)
		}
	})

	t.Run("request response read", func(t *testing.T) {
		testctr.SetMaxmemory(t, client, 0)
		flushTestDB(t, client)
		clk.now = baseTime
		requests := valkeystore.NewRequestsWithMaxStoredBytes(client, clk, 0)
		req := completeRequest(ctx, t, requests, newRequest(ctx, t, requests))
		file := store.DeclaredFile{FileID: fileID(0x51), PaddedSize: 512}
		res, err := requests.ReserveResponse(ctx, req.id, req.respond, []store.DeclaredFile{file}, 0, store.PendingTTL)
		if err != nil {
			t.Fatalf("reserve response: %v", err)
		}
		if err := requests.MarkResponseFileUploaded(ctx, req.id, res.UploadToken, file.FileID); err != nil {
			t.Fatalf("mark response uploaded: %v", err)
		}
		if err := requests.CompleteResponse(ctx, req.id, res.UploadToken, bytes.Repeat([]byte{0x3D}, 16<<10)); err != nil {
			t.Fatalf("complete response: %v", err)
		}
		testctr.SetMaxmemory(t, client, 1)

		recKey := "sb:{" + req.id.String() + "}:q"
		prefix := "sb:{" + req.id.String() + "}:"
		recBefore, err := client.Do(ctx, client.B().Hgetall().Key(recKey).Build()).AsStrMap()
		if err != nil {
			t.Fatalf("hgetall request: %v", err)
		}
		keysBefore := keysWithPrefix(t, client, prefix)

		abort := &abortLeanClient{Client: client}
		wrapped := valkeystore.NewRequestsWithMaxStoredBytes(abort, clk, 0)
		if _, err := wrapped.ReadResponse(ctx, req.id, req.read); err == nil {
			t.Fatal("read response succeeded with the lean fallback aborted")
		}
		if abort.abortedCount() != 1 {
			t.Fatalf("aborted lean scripts = %d, want 1", abort.abortedCount())
		}

		recAfter, err := client.Do(ctx, client.B().Hgetall().Key(recKey).Build()).AsStrMap()
		if err != nil {
			t.Fatalf("hgetall request after: %v", err)
		}
		if !reflect.DeepEqual(recBefore, recAfter) {
			t.Fatalf("the refused normal response read changed the record:\nbefore %v\nafter  %v", recBefore, recAfter)
		}
		if keysAfter := keysWithPrefix(t, client, prefix); !reflect.DeepEqual(keysBefore, keysAfter) {
			t.Fatalf("the refused normal response read changed the keys:\nbefore %v\nafter  %v", keysBefore, keysAfter)
		}
	})
}

// TestValkeyStoreFullBoundsFileGrants reads a secret with many views and files
// over and over on a full server. Each read writes one key per file past
// maxmemory, so past the budget it is refused without spending a view, while a
// secret without files stays readable and a wrong token learns nothing.
func TestValkeyStoreFullBoundsFileGrants(t *testing.T) {
	client, st, _ := newTestValkey(t)
	ctx := t.Context()
	const budget, files = 20_000, store.MaxFiles

	declared := make([]store.DeclaredFile, files)
	for i := range declared {
		declared[i] = store.DeclaredFile{FileID: fileID(byte(i + 1)), PaddedSize: 288}
	}
	many := newReadySecret(ctx, t, st, 1000, 24*time.Hour, declared, []byte{0x01})
	text := newReadySecret(ctx, t, st, 1, 24*time.Hour, nil, []byte{0x02})
	testctr.SetMaxmemory(t, client, 1)
	before := testctr.UsedMemory(t, client)

	for i := range budget / files {
		if _, err := st.Read(ctx, many.id, many.read); err != nil {
			t.Fatalf("read %d within the budget: %v", i, err)
		}
	}
	if _, err := st.Read(ctx, many.id, many.read); !errors.Is(err, store.ErrFull) {
		t.Fatalf("read past the budget = %v, want ErrFull", err)
	}
	growth := testctr.UsedMemory(t, client) - before
	t.Logf("growth past maxmemory: %d bytes for %d grants (%d each)", growth, budget, growth/budget)
	if 2*growth > 16<<20 {
		t.Fatalf("two windows of grants would take %d bytes, more than a quarter of the 64 MiB headroom", 2*growth)
	}

	status, err := st.Status(ctx, many.id, many.manage)
	if err != nil || status.ViewsLeft != 1000-budget/files {
		t.Fatalf("status after the refusal = %+v, %v: the refused read spent a view", status, err)
	}
	if _, err := st.Read(ctx, many.id, tokenFor(many.id, "wrong")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("wrong token past the budget = %v, want ErrNotFound", err)
	}
	if _, err := st.Read(ctx, text.id, text.read); err != nil {
		t.Fatalf("read of a text secret past the budget: %v", err)
	}
}
