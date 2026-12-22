//go:build integration

package valkeystore_test

// With persistence on, a failed background save makes Valkey refuse every
// write (MISCONF). A script without the no-writes flag but with another flag is
// refused before it starts, so the lookups that only read declare it: a
// recipient who already spent the view can still fetch what the grants cover.

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
	"github.com/crstian19/sealbox/internal/testctr"
)

// failSave runs a background save that cannot succeed and waits until the
// server refuses writes.
func failSave(t *testing.T, client valkey.Client) {
	t.Helper()
	if err := client.Do(t.Context(), client.B().Bgsave().Build()).Error(); err != nil {
		t.Fatalf("bgsave: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := client.Do(t.Context(), client.B().Set().Key("sb:__save_probe").Value("1").Build()).Error()
		if err != nil {
			if !strings.Contains(err.Error(), "MISCONF") {
				t.Fatalf("probe write: %v, want MISCONF", err)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the failed save never blocked writes")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestValkeyLookupsAfterFailedSave(t *testing.T) {
	// The server user cannot write to /, so the save fails.
	addr := testctr.StartValkey(t, "--dir", "/", "--save", "3600 1")
	client := newTestValkeyClient(t, addr, valkey.ClientOption{})
	clk := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	st := valkeystore.New(client, clk)
	reqs := valkeystore.NewRequests(client, clk)
	ctx := t.Context()

	file := store.DeclaredFile{FileID: fileID(0xA1), PaddedSize: 256}
	env := bytes.Repeat([]byte{0x11}, 128)
	sec := newReadySecret(ctx, t, st, 2, time.Hour, []store.DeclaredFile{file}, env)
	read, err := st.Read(ctx, sec.id, sec.read)
	if err != nil {
		t.Fatalf("read before the failed save: %v", err)
	}

	failSave(t, client)

	got, err := st.Envelope(ctx, sec.id, read.EnvelopeGrant.Token)
	if err != nil || !bytes.Equal(got.Envelope, env) {
		t.Fatalf("envelope grant after a failed save: %v", err)
	}
	if err := st.FileGrant(ctx, sec.id, file.FileID, read.FileGrants[0].Grant.Token); err != nil {
		t.Fatalf("file grant after a failed save: %v", err)
	}
	if status, err := st.Status(ctx, sec.id, sec.manage); err != nil || status.ViewsLeft != 1 {
		t.Fatalf("status after a failed save = %+v, %v", status, err)
	}
	// The request flow shares the file lookup: a wrong grant is the uniform
	// not-found, not a backend fault.
	if err := reqs.RequestFileGrant(ctx, sec.id, file.FileID, sec.read); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown response grant after a failed save = %v, want ErrNotFound", err)
	}
	// A read spends a view, which is a write: it stays a backend fault.
	_, err = st.Read(ctx, sec.id, sec.read)
	assertBackendRefusal(t, "read after a failed save", err)
}
