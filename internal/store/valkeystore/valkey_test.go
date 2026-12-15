//go:build integration

package valkeystore_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/storetest"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
	"github.com/crstian19/sealbox/internal/testctr"
)

// fakeClock is an injectable clock for integration tests that manipulate time.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

// newTestValkey starts a Valkey container and returns the raw client plus the
// backend. It skips the test when Docker is unavailable, and fails when CI
// env is set (integration must not silently pass without Valkey).
func newTestValkey(t *testing.T) (valkey.Client, store.Store, *fakeClock) {
	t.Helper()
	client := newTestValkeyClient(t, startValkeyContainer(t), valkey.ClientOption{})

	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return client, valkeystore.New(client, clk), clk
}

// startValkeyContainer starts a Valkey container on the pinned image and
// returns its host:port address. cmd replaces the image's default command.
func startValkeyContainer(t *testing.T, cmd ...string) string {
	t.Helper()
	ctx := t.Context()

	image := testctr.Mirror("valkey/valkey:9.1@sha256:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508")
	testctr.Pull(ctx, t, image)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        image,
			Cmd:          cmd,
			ExposedPorts: []string{"6379/tcp"},
			WaitingFor:   wait.ForLog("Ready to accept connections"),
		},
		Started: true,
	})
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("Docker not available in CI: %v", err)
		}
		t.Skipf("Docker not available: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(ctx); err != nil {
			t.Logf("terminate container: %v", err)
		}
	})

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "6379")
	if err != nil {
		t.Fatalf("container port: %v", err)
	}
	return fmt.Sprintf("%s:%s", host, port.Port())
}

// newTestValkeyClient dials addr and registers the close of the client.
func newTestValkeyClient(t *testing.T, addr string, opt valkey.ClientOption) valkey.Client {
	t.Helper()
	opt.InitAddress = []string{addr}
	client, err := valkey.NewClient(opt)
	if err != nil {
		t.Fatalf("valkey client: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

// countingClient wraps a valkey.Client and counts EVAL-family script calls,
// so tests can assert that two code paths run the same Lua script the same
// number of times.
type countingClient struct {
	valkey.Client
	mu      sync.Mutex
	scripts int
}

func (c *countingClient) Do(ctx context.Context, cmd valkey.Completed) valkey.ValkeyResult {
	// The command is recycled after passing into Do, so read the name first.
	if cmds := cmd.Commands(); len(cmds) > 0 {
		switch strings.ToUpper(cmds[0]) {
		case "EVAL", "EVALSHA", "EVAL_RO", "EVALSHA_RO":
			c.mu.Lock()
			c.scripts++
			c.mu.Unlock()
		}
	}
	return c.Client.Do(ctx, cmd)
}

func (c *countingClient) scriptCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.scripts
}

// TestReadSameScriptForMissingAndWrongToken asserts that a missing id and a
// wrong token run the read script exactly once each, so the two failure paths
// cannot be told apart by timing (§5 uniform failures).
func TestReadSameScriptForMissingAndWrongToken(t *testing.T) {
	client, _, clk := newTestValkey(t)
	cc := &countingClient{Client: client}
	backend := valkeystore.New(cc, clk)
	ctx := t.Context()

	unknown := store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize))
	// Warm the script cache so EVALSHA is loaded and each read is one call.
	if _, err := backend.Read(ctx, unknown, bytes.Repeat([]byte{0x01}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("warmup read: %v", err)
	}

	before := cc.scriptCalls()
	if _, err := backend.Read(ctx, unknown, bytes.Repeat([]byte{0x01}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing-id read: %v", err)
	}
	missingScripts := cc.scriptCalls() - before

	res, err := backend.Reserve(ctx, store.Reservation{Views: 2, Expiry: 24 * time.Hour})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	lookup := bytes.Repeat([]byte{0x02}, store.TokenSize)
	read := bytes.Repeat([]byte{0x03}, store.TokenSize)
	lookupHash := sha256.Sum256(lookup)
	readHash := sha256.Sum256(read)
	compl := store.Completion{
		LookupHash: lookupHash[:],
		ReadHash:   readHash[:],
		Envelope:   []byte{0x01, 0x01, 0x04},
	}
	if err := backend.Complete(ctx, res.ID, res.CreatorToken, compl); err != nil {
		t.Fatalf("complete: %v", err)
	}

	before = cc.scriptCalls()
	if _, err := backend.Read(ctx, res.ID, bytes.Repeat([]byte{0x04}, store.TokenSize)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("wrong-token read: %v", err)
	}
	wrongScripts := cc.scriptCalls() - before

	if missingScripts != wrongScripts {
		t.Fatalf("missing id ran %d script calls, wrong token ran %d; want equal", missingScripts, wrongScripts)
	}
	if missingScripts != 1 {
		t.Fatalf("missing id ran %d script calls, want 1", missingScripts)
	}
}

// TestValkeyStore runs the full conformance suite against a real Valkey
// container. It is skipped when Docker is unavailable.
func TestValkeyStore(t *testing.T) {
	client, _, _ := newTestValkey(t)
	storetest.Run(t, func(_ *testing.T, clock store.Clock) store.Store {
		return valkeystore.New(client, clock)
	})
}

// TestValkeyRequestStore runs the request-a-secret conformance suite against
// a real Valkey container.
func TestValkeyRequestStore(t *testing.T) {
	client, _, _ := newTestValkey(t)
	storetest.RunRequests(t, func(_ *testing.T, clock store.Clock) store.RequestStore {
		return valkeystore.NewRequests(client, clock)
	})
}

// TestValkeyRequestFiles runs the file-response conformance suite against a
// real Valkey container: reservation, uploads, grants and expiry.
func TestValkeyRequestFiles(t *testing.T) {
	client, _, _ := newTestValkey(t)
	storetest.RunRequestsFiles(t, func(_ *testing.T, clock store.Clock) store.RequestStore {
		return valkeystore.NewRequests(client, clock)
	})
}

// TestValkeyStoredBytes runs the global stored-bytes cap suite against a real
// Valkey container. Every case starts from an empty database, because the
// counter keys are global.
func TestValkeyStoredBytes(t *testing.T) {
	client, _, _ := newTestValkey(t)
	storetest.RunStoredBytes(t, func(t *testing.T, clock store.Clock, maxStoredBytes uint64) (store.Store, store.RequestStore) {
		t.Helper()
		if err := client.Do(t.Context(), client.B().Flushdb().Build()).Error(); err != nil {
			t.Fatalf("flushdb: %v", err)
		}
		return valkeystore.NewWithMaxStoredBytes(client, clock, maxStoredBytes),
			valkeystore.NewRequestsWithMaxStoredBytes(client, clock, maxStoredBytes)
	})
}

// TestValkeyRequestTTL verifies the request record's physical TTL: the
// pending window at reserve, the request TTL at complete (not refreshed by a
// response) and key deletion on read.
func TestValkeyRequestTTL(t *testing.T) {
	client, _, clk := newTestValkey(t)
	reqs := valkeystore.NewRequests(client, clk)
	ctx := t.Context()
	key := func(id store.ID) string { return "sb:{" + id.String() + "}:q" }

	res, err := reqs.ReserveRequest(ctx)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	pendingMs := store.PendingTTL.Milliseconds()
	pttl, err := client.Do(ctx, client.B().Pttl().Key(key(res.ID)).Build()).AsInt64()
	if err != nil {
		t.Fatalf("pttl after reserve: %v", err)
	}
	if pttl < pendingMs-5000 || pttl > pendingMs+5000 {
		t.Errorf("record PTTL after reserve = %dms, want ~%dms", pttl, pendingMs)
	}

	pk := bytes.Repeat([]byte{0x42}, store.XWingPublicKeySize)
	read := bytes.Repeat([]byte{0x11}, store.TokenSize)
	respond := bytes.Repeat([]byte{0x22}, store.TokenSize)
	if err := reqs.CompleteRequest(ctx, res.ID, res.CreatorToken, store.RequestCompletion{
		PK:          pk,
		ReadHash:    hashOf(read),
		RespondHash: hashOf(respond),
		TTL:         time.Hour,
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	pttl, err = client.Do(ctx, client.B().Pttl().Key(key(res.ID)).Build()).AsInt64()
	if err != nil {
		t.Fatalf("pttl after complete: %v", err)
	}
	if pttl < 59*60*1000 || pttl > 61*60*1000 {
		t.Errorf("record PTTL after complete = %dms, want ~1h", pttl)
	}

	if err := reqs.Respond(ctx, res.ID, respond, []byte{0x01, 0x02}); err != nil {
		t.Fatalf("respond: %v", err)
	}
	pttl, err = client.Do(ctx, client.B().Pttl().Key(key(res.ID)).Build()).AsInt64()
	if err != nil {
		t.Fatalf("pttl after respond: %v", err)
	}
	if pttl > 61*60*1000 {
		t.Errorf("respond extended the TTL to %dms; it must not", pttl)
	}

	if _, err := reqs.ReadResponse(ctx, res.ID, read); err != nil {
		t.Fatalf("read response: %v", err)
	}
	exists, err := client.Do(ctx, client.B().Exists().Key(key(res.ID)).Build()).AsInt64()
	if err != nil {
		t.Fatalf("exists after read: %v", err)
	}
	if exists != 0 {
		t.Errorf("record still exists after read")
	}
}

// recordKey builds the record key for an id.
func hashOf(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

// checkTTLs uses SCAN to verify every key under sb:{id}* has a positive TTL.
// expected is the expected TTL in milliseconds; keys within a margin are
// considered valid.  This covers record, receipt, grants, index and tombstone.
func checkTTLs(t *testing.T, client valkey.Client, id store.ID, expected time.Duration, margin time.Duration) {
	ctx := t.Context()
	var cursor uint64
	for {
		scan, err := client.Do(ctx, client.B().Scan().Cursor(cursor).Match("sb:"+string(id)+"*").Count(100).Build()).AsScanEntry()
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		for _, key := range scan.Elements {
			pttl, err := client.Do(ctx, client.B().Pttl().Key(key).Build()).AsInt64()
			if err != nil {
				t.Fatalf("PTTL %s: %v", key, err)
			}
			if pttl < 0 {
				t.Errorf("key %s has negative PTTL (no TTL)", key)
			} else if expected > 0 {
				diff := int64(expected) - pttl
				if diff < 0 {
					diff = -diff
				}
				if time.Duration(diff) > margin {
					t.Errorf("key %s PTTL=%dms, want %s±%s", key, pttl, expected, margin)
				}
			}
		}
		cursor = scan.Cursor
		if cursor == 0 {
			break
		}
	}
}

func recordKey(id store.ID) string { return "sb:{" + id.String() + "}:s" }

// receiptKey builds the receipt key for an id.
func receiptKey(id store.ID) string { return "sb:{" + id.String() + "}:r" }

// TestValkeyTTL verifies that a record's TTL is extended from the pending
// window (15 min) to the full expiry once Complete or MarkFileUploaded makes
// it ready (item 1).
func TestValkeyTTL(t *testing.T) {
	client, s, _ := newTestValkey(t)
	ctx := t.Context()

	// Case 1: complete→upload order. The record becomes ready on Complete,
	// so its TTL should extend to the full expiry at that point.
	res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: 24 * time.Hour})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}

	// Initial TTL: record is pending, so PTTL ≈ 15 min (pending window).
	recPTTL, err := client.Do(ctx, client.B().Pttl().Key(recordKey(res.ID)).Build()).AsInt64()
	if err != nil {
		t.Fatalf("PTTL record after reserve: %v", err)
	}
	t.Logf("record PTTL after reserve: %d ms", recPTTL)

	// Complete the record (no files → instantly ready).
	if err := s.Complete(ctx, res.ID, res.CreatorToken, store.Completion{
		LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
		ReadHash:   hashOf(bytes.Repeat([]byte{0x77}, store.TokenSize)),
		Envelope:   []byte{0x01, 0x01, 0x03},
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}

	// After complete → record should have TTL ≈ 24h, not 15m.
	recPTTL, err = client.Do(ctx, client.B().Pttl().Key(recordKey(res.ID)).Build()).AsInt64()
	if err != nil {
		t.Fatalf("PTTL record after complete: %v", err)
	}
	if recPTTL < 23*3600*1000 || recPTTL > 25*3600*1000 {
		t.Errorf("record PTTL after complete = %dms, want ~24h (86_400_000ms)", recPTTL)
	}

	// Item 1: verify every key under sb:{id}* has a TTL within 1s of expected.
	checkTTLs(t, client, res.ID, 24*time.Hour, time.Second)

	// Case 2: upload→complete order. Reserve with files, upload first then
	// complete. Record becomes ready on Complete.
	files := []store.DeclaredFile{{FileID: bytes.Repeat([]byte{0x01}, store.IDSize), PaddedSize: 256}}
	res2, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour, Files: files})
	if err != nil {
		t.Fatalf("reserve with files: %v", err)
	}

	// Upload before complete → record stays pending (TTL ≈ 15m).
	if err := s.MarkFileUploaded(ctx, res2.ID, res2.CreatorToken, files[0].FileID); err != nil {
		t.Fatalf("markUploaded: %v", err)
	}

	recPTTL2, err := client.Do(ctx, client.B().Pttl().Key(recordKey(res2.ID)).Build()).AsInt64()
	if err != nil {
		t.Fatalf("PTTL after upload: %v", err)
	}
	// Still pending: TTL is the pending window.
	t.Logf("record PTTL after upload (still pending): %d ms", recPTTL2)

	// Now complete → should extend to full expiry.
	if err := s.Complete(ctx, res2.ID, res2.CreatorToken, store.Completion{
		LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
		ReadHash:   hashOf(bytes.Repeat([]byte{0x77}, store.TokenSize)),
		Envelope:   []byte{0x01, 0x01, 0x03},
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}

	recPTTL3, err := client.Do(ctx, client.B().Pttl().Key(recordKey(res2.ID)).Build()).AsInt64()
	if err != nil {
		t.Fatalf("PTTL record after complete: %v", err)
	}
	if recPTTL3 < 59*60*1000 || recPTTL3 > 61*60*1000 {
		t.Errorf("record PTTL after complete = %dms, want ~1h (3_600_000ms)", recPTTL3)
	}

	// Item 1: verify every key under sb:{id}* has a TTL within 1s of expected.
	checkTTLs(t, client, res2.ID, time.Hour, time.Second)
}

// TestValkeyReceiptDeleted verifies that when the receipt key is deleted
// out-of-band (item 5), scripts return ErrNotFound rather than a Lua nil
// error.
func TestValkeyReceiptDeleted(t *testing.T) {
	client, s, _ := newTestValkey(t)
	ctx := t.Context()

	// Reserve a pending record.
	res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}

	// Delete the receipt out-of-band.
	del := client.Do(ctx, client.B().Del().Key(receiptKey(res.ID)).Build())
	if err := del.Error(); err != nil {
		t.Fatalf("del receipt: %v", err)
	}

	// Status on a record whose receipt no longer exists → ErrNotFound,
	// not a Lua tonumber(nil) error (§6.1, item 5).
	if _, err := s.Status(ctx, res.ID, res.ManageToken); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("status after receipt delete: got %v, want ErrNotFound", err)
	}

	// Complete still works (the receipt is only updated conditionally).
	if err := s.Complete(ctx, res.ID, res.CreatorToken, store.Completion{
		LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
		ReadHash:   hashOf(bytes.Repeat([]byte{0x77}, store.TokenSize)),
		Envelope:   []byte{0x01, 0x01, 0x03},
	}); err != nil {
		t.Errorf("complete after receipt delete: got %v, want nil", err)
	}
}

// TestValkeyMalformedKDF verifies that a record with a malformed KDF JSON
// string returns a wrapped backend error from Meta (item 7).
func TestValkeyMalformedKDF(t *testing.T) {
	client, s, _ := newTestValkey(t)
	ctx := t.Context()

	// Reserve and complete with valid KDF.
	res, err := s.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}

	if err := s.Complete(ctx, res.ID, res.CreatorToken, store.Completion{
		LookupHash: hashOf(bytes.Repeat([]byte{0x66}, store.TokenSize)),
		ReadHash:   hashOf(bytes.Repeat([]byte{0x77}, store.TokenSize)),
		Envelope:   []byte{0x01, 0x01, 0x03},
		KDF:        &store.KDFParams{MemoryKiB: 65536, Time: 3, Threads: 1, Salt: bytes.Repeat([]byte{0xAA}, 16)},
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}

	// Corrupt the KDF field in the stored record.
	corrupt := client.Do(ctx, client.B().Hset().Key(recordKey(res.ID)).
		FieldValue().FieldValue("kdf", "not-valid-json").Build())
	if err := corrupt.Error(); err != nil {
		t.Fatalf("corrupt KDF: %v", err)
	}

	// Meta should return a wrapped error, not silently ignore it.
	_, err = s.Meta(ctx, res.ID, bytes.Repeat([]byte{0x66}, store.TokenSize))
	if err == nil {
		t.Fatal("meta with malformed KDF: expected error, got nil")
	}
	// It should be a wrapped backend error, not ErrNotFound.
	if errors.Is(err, store.ErrNotFound) {
		t.Errorf("meta with malformed KDF: got ErrNotFound, want wrapped backend error: %v", err)
	}
}

// TestValkeyRequestKeysCarryTTL is the evidence behind the startup eviction
// check (§6.1): every key the request flow writes carries a TTL, so a
// volatile-* maxmemory-policy could evict any of them and only noeviction is
// safe. It walks the whole flow — declaration, grants, tombstone and a lapsed
// reservation — and checks the TTL of every key under the request's hash tag.
func TestValkeyRequestKeysCarryTTL(t *testing.T) {
	client, _, clk := newTestValkey(t)
	reqs := valkeystore.NewRequests(client, clk)
	ctx := t.Context()

	// A completed request ready to take a response with files.
	newOpen := func() (store.RequestReserved, []byte, []byte) {
		t.Helper()
		res, err := reqs.ReserveRequest(ctx)
		if err != nil {
			t.Fatalf("reserve request: %v", err)
		}
		read := bytes.Repeat([]byte{0x11}, store.TokenSize)
		respond := bytes.Repeat([]byte{0x22}, store.TokenSize)
		if err := reqs.CompleteRequest(ctx, res.ID, res.CreatorToken, store.RequestCompletion{
			PK:          bytes.Repeat([]byte{0x42}, store.XWingPublicKeySize),
			ReadHash:    hashOf(read),
			RespondHash: hashOf(respond),
			TTL:         time.Hour,
		}); err != nil {
			t.Fatalf("complete request: %v", err)
		}
		return res, read, respond
	}

	// Answered response with two files: record, then grants, the grant index
	// and the tombstone after the read.
	res, read, respond := newOpen()
	files := []store.DeclaredFile{
		{FileID: bytes.Repeat([]byte{0x71}, store.IDSize), PaddedSize: 288},
		{FileID: bytes.Repeat([]byte{0x72}, store.IDSize), PaddedSize: 288},
	}
	claim, err := reqs.ReserveResponse(ctx, res.ID, respond, files, 0, store.PendingTTL)
	if err != nil {
		t.Fatalf("reserve response: %v", err)
	}
	for _, f := range files {
		if err := reqs.MarkResponseFileUploaded(ctx, res.ID, claim.UploadToken, f.FileID); err != nil {
			t.Fatalf("mark uploaded: %v", err)
		}
	}
	if err := reqs.CompleteResponse(ctx, res.ID, claim.UploadToken, []byte{0x01, 0x02}); err != nil {
		t.Fatalf("complete response: %v", err)
	}
	checkTTLs(t, client, res.ID, 0, 0)

	readOut, err := reqs.ReadResponse(ctx, res.ID, read)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if len(readOut.FileGrants) != len(files) {
		t.Fatalf("file grants = %d, want %d", len(readOut.FileGrants), len(files))
	}
	// Only the tombstone, the grant index and the grants are left; every one
	// of them must expire.
	checkTTLs(t, client, res.ID, 0, 0)

	// A reservation that lapses without completing records its file ids in
	// the lapsed hash, which the janitor reads (§6.2): it must expire too.
	res2, _, respond2 := newOpen()
	if _, err := reqs.ReserveResponse(ctx, res2.ID, respond2, files, 0, store.PendingTTL); err != nil {
		t.Fatalf("reserve response for the lapse: %v", err)
	}
	clk.Advance(store.PendingTTL + time.Second)
	if _, err := reqs.RequestKey(ctx, res2.ID, respond2); err != nil {
		t.Fatalf("request key after the lapse: %v", err)
	}
	checkTTLs(t, client, res2.ID, 0, 0)
}
