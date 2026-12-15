package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/store"
)

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

func TestParseTarget(t *testing.T) {
	id := store.ID(bytes.Repeat([]byte{0x5A}, store.IDSize))

	cases := []struct {
		name string
		raw  string
		want store.ID
	}{
		{"raw id", id.String(), id},
		{"secret link with fragment", "https://seal.example/s/" + id.String() + "#1.super-secret-key", id},
		{"request public link with fragment", "https://seal.example/r/" + id.String() + "#2.hpk.r", id},
		{"request private link with fragment", "https://seal.example/r/" + id.String() + "/open#2.master", id},
		{"manage link with fragment", "https://seal.example/s/" + id.String() + "/manage#m", id},
		{"path only", "/s/" + id.String(), id},
		{"link with query", "https://seal.example/s/" + id.String() + "?ref=mail#key", id},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTarget(tc.raw)
			if err != nil {
				t.Fatalf("ParseTarget: %v", err)
			}
			if !bytes.Equal(got, tc.want) {
				t.Fatalf("id mismatch: got %x, want %x", got, tc.want)
			}
		})
	}

	for _, bad := range []string{
		"",
		"not an id",
		"https://seal.example/s/#fragment",
		"https://seal.example/recent",
		"https://seal.example/s/short#1.secret-key",
	} {
		t.Run("invalid "+strings.Split(bad, "#")[0], func(t *testing.T) {
			_, err := ParseTarget(bad)
			if err == nil {
				t.Fatal("ParseTarget accepted invalid input")
			}
			if strings.Contains(err.Error(), "#") || strings.Contains(err.Error(), "secret-key") {
				t.Fatalf("error leaks fragment: %v", err)
			}
		})
	}
}

func newStores(t *testing.T) (store.Store, store.RequestStore) {
	t.Helper()
	clk := fixedClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	stored := store.NewStoredBytes(0)
	return store.NewMemoryWithStoredBytes(clk, stored), store.NewRequestMemoryWithStoredBytes(clk, stored)
}

func TestBurnSecretWithBlob(t *testing.T) {
	ctx := t.Context()
	secrets, requests := newStores(t)
	bs := fsblob.New(t.TempDir())

	fileID := bytes.Repeat([]byte{0x43}, store.IDSize)
	res, err := secrets.Reserve(ctx, store.Reservation{
		Views:  1,
		Expiry: time.Hour,
		Files:  []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}},
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := secrets.Complete(ctx, res.ID, res.CreatorToken, store.Completion{
		LookupHash: bytes.Repeat([]byte{0x66}, store.TokenSize),
		ReadHash:   bytes.Repeat([]byte{0x77}, store.TokenSize),
		Envelope:   []byte{0x01, 0x01, 0x03},
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := secrets.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
		t.Fatalf("mark uploaded: %v", err)
	}
	key, err := blob.NewKey(res.ID, fileID)
	if err != nil {
		t.Fatalf("blob key: %v", err)
	}
	if err := bs.Put(ctx, key.String(), bytes.NewReader(make([]byte, 256)), 256); err != nil {
		t.Fatalf("put blob: %v", err)
	}

	found, err := Burn(ctx, Deps{Secrets: secrets, Requests: requests, Blobs: bs}, res.ID)
	if err != nil || !found {
		t.Fatalf("Burn = %v, %v; want true, nil", found, err)
	}
	if alive, err := secrets.Exists(ctx, res.ID); err != nil || alive {
		t.Fatalf("Exists after burn = %v, %v; want false, nil", alive, err)
	}
	if _, _, err := bs.Get(ctx, key.String(), 0); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("blob after burn = %v, want ErrNotFound", err)
	}
	found, err = Burn(ctx, Deps{Secrets: secrets, Requests: requests, Blobs: bs}, res.ID)
	if err != nil || found {
		t.Fatalf("second Burn = %v, %v; want false, nil", found, err)
	}
}

func TestBurnRequestWithBlob(t *testing.T) {
	ctx := t.Context()
	secrets, requests := newStores(t)
	bs := fsblob.New(t.TempDir())

	respond := bytes.Repeat([]byte{0x22}, store.TokenSize)
	readHash := sha256.Sum256(bytes.Repeat([]byte{0x11}, store.TokenSize))
	respondHash := sha256.Sum256(respond)
	req, err := requests.ReserveRequest(ctx)
	if err != nil {
		t.Fatalf("reserve request: %v", err)
	}
	if err := requests.CompleteRequest(ctx, req.ID, req.CreatorToken, store.RequestCompletion{
		PK:          bytes.Repeat([]byte{0x42}, store.XWingPublicKeySize),
		ReadHash:    readHash[:],
		RespondHash: respondHash[:],
		TTL:         time.Hour,
	}); err != nil {
		t.Fatalf("complete request: %v", err)
	}
	fileID := bytes.Repeat([]byte{0x55}, store.IDSize)
	if _, err := requests.ReserveResponse(ctx, req.ID, respond, []store.DeclaredFile{{FileID: fileID, PaddedSize: 256}}, 0, store.PendingTTL); err != nil {
		t.Fatalf("reserve response: %v", err)
	}
	key, err := blob.NewKey(req.ID, fileID)
	if err != nil {
		t.Fatalf("blob key: %v", err)
	}
	if err := bs.Put(ctx, key.String(), bytes.NewReader(make([]byte, 256)), 256); err != nil {
		t.Fatalf("put blob: %v", err)
	}

	found, err := Burn(ctx, Deps{Secrets: secrets, Requests: requests, Blobs: bs}, req.ID)
	if err != nil || !found {
		t.Fatalf("Burn request = %v, %v; want true, nil", found, err)
	}
	if alive, err := requests.ExistsRequest(ctx, req.ID); err != nil || alive {
		t.Fatalf("ExistsRequest after burn = %v, %v; want false, nil", alive, err)
	}
	if _, _, err := bs.Get(ctx, key.String(), 0); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("blob after burn = %v, want ErrNotFound", err)
	}
	found, err = Burn(ctx, Deps{Secrets: secrets, Requests: requests, Blobs: bs}, req.ID)
	if err != nil || found {
		t.Fatalf("second Burn = %v, %v; want false, nil", found, err)
	}
}

func TestBurnNotFound(t *testing.T) {
	secrets, requests := newStores(t)
	unknown := store.ID(bytes.Repeat([]byte{0xAA}, store.IDSize))
	found, err := Burn(t.Context(), Deps{Secrets: secrets, Requests: requests}, unknown)
	if err != nil || found {
		t.Fatalf("Burn unknown = %v, %v; want false, nil", found, err)
	}
}

func TestRunInvalidTargetDoesNotEchoFragment(t *testing.T) {
	var out, errOut bytes.Buffer
	const secretFragment = "super-secret-key-material"
	code := Run(context.Background(), []string{"burn", "https://seal.example/s/short#" + secretFragment},
		func(string) string { return "" }, &out, &errOut)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", out.String())
	}
	if got := strings.TrimSpace(errOut.String()); got != "that is not a sealbox id or link" {
		t.Fatalf("stderr = %q, want usage error", got)
	}
	if strings.Contains(errOut.String(), secretFragment) {
		t.Fatal("stderr contains the link fragment")
	}
}

func TestRunUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(context.Background(), nil, func(string) string { return "" }, &out, &errOut)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if got := errOut.String(); !strings.HasPrefix(got, "usage:") {
		t.Fatalf("stderr = %q, want usage line", got)
	}
}

func TestRunNeedsValkeyURL(t *testing.T) {
	var out, errOut bytes.Buffer
	id := store.ID(bytes.Repeat([]byte{0x5A}, store.IDSize))
	code := Run(context.Background(), []string{"burn", id.String()},
		func(k string) string {
			if k == "SEALBOX_DEV" {
				return "true"
			}
			return ""
		}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if got := strings.TrimSpace(errOut.String()); got != "admin burn needs SEALBOX_VALKEY_URL: the in-memory store belongs to the running server" {
		t.Fatalf("stderr = %q", got)
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", out.String())
	}
}

type failingBlobStore struct {
	blob.Store
}

func (failingBlobStore) List(context.Context, string, func(string) error) error {
	return errors.New("backend unavailable")
}

func TestBurnReportsBlobCleanupFailure(t *testing.T) {
	ctx := t.Context()
	secrets, requests := newStores(t)
	res, err := secrets.Reserve(ctx, store.Reservation{Views: 1, Expiry: time.Hour})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	found, err := Burn(ctx, Deps{
		Secrets:  secrets,
		Requests: requests,
		Blobs:    failingBlobStore{},
	}, res.ID)
	if !found || !errors.Is(err, errBlobCleanup) {
		t.Fatalf("Burn = %v, %v; want true, errBlobCleanup", found, err)
	}
	if alive, err := secrets.Exists(ctx, res.ID); err != nil || alive {
		t.Fatalf("Exists after burn = %v, %v; want false, nil", alive, err)
	}
}
