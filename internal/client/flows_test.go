package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/client/clienttest"
)

// newTestClient starts the real API and returns a client bound to it.
func newTestClient(t *testing.T) *Client {
	t.Helper()
	ts := httptest.NewServer(clienttest.NewHandler())
	t.Cleanup(ts.Close)
	c, err := New(ts.URL, nil)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return c
}

// TestShareStatusOpenStatus walks one secret through its whole life: reserved
// and completed (ready), opened once (read), with the manage link never seeing
// the content (§3.7).
func TestShareStatusOpenStatus(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)

	shared, err := c.Share(ctx, ShareOptions{Text: "the launch code", Manage: true})
	if err != nil {
		t.Fatalf("share: %v", err)
	}
	if shared.ManageLink == "" {
		t.Fatal("share without a manage link, but Manage was set")
	}
	if shared.Views != 1 {
		t.Fatalf("views = %d, want the server default 1", shared.Views)
	}
	if d := time.Until(shared.ExpiresAt); d <= 0 || d > 24*time.Hour {
		t.Fatalf("expires in %v, want the 24h server default", d)
	}

	st, err := c.Status(ctx, shared.ManageLink)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.State != "ready" || st.ViewsLeft != 1 || st.ViewsTotal != 1 {
		t.Fatalf("status = %+v, want a ready secret with one view", st)
	}
	if !st.FirstReadAt.IsZero() {
		t.Fatalf("first read = %v, want never", st.FirstReadAt)
	}

	opened, err := c.Open(ctx, OpenOptions{Link: shared.Link})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if opened.Text != "the launch code" || opened.ViewsLeft != 0 {
		t.Fatalf("open = %+v, want the text and no views left", opened)
	}

	st, err = c.Status(ctx, shared.ManageLink)
	if err != nil {
		t.Fatalf("status after open: %v", err)
	}
	if st.State != "read" || st.ViewsLeft != 0 {
		t.Fatalf("status = %+v, want a read secret with no views left", st)
	}
	if st.FirstReadAt.IsZero() {
		t.Fatal("the status does not report when the secret was read")
	}
}

// TestShareReportsTheRequestedExpiry checks the expiry the caller reports
// against what the server accepted.
func TestShareReportsTheRequestedExpiry(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)

	before := time.Now()
	shared, err := c.Share(ctx, ShareOptions{Text: "one hour", Views: 3, Expiry: time.Hour})
	if err != nil {
		t.Fatalf("share: %v", err)
	}
	if shared.Views != 3 {
		t.Fatalf("views = %d, want 3", shared.Views)
	}
	if d := shared.ExpiresAt.Sub(before); d < 59*time.Minute || d > 61*time.Minute {
		t.Fatalf("expires in %v, want about an hour", d)
	}
	if shared.ManageLink != "" {
		t.Fatal("share returned a manage link without being asked for one")
	}
}

// TestRefusesLinksOfAnotherHost keeps a client bound to one server from being
// pointed somewhere else by a link (the MCP rule, enforced in the client).
func TestRefusesLinksOfAnotherHost(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)

	other := "https://other.example"
	secretLink := other + "/s/" + zerosID() + "#1." + b64u(make([]byte, 32))
	manageLink := other + "/s/" + zerosID() + "/manage#1." + b64u(make([]byte, 32))
	publicLink := other + "/r/" + zerosID() + "#2." + b64u(make([]byte, 32)) + "." + b64u(make([]byte, 32))
	privateLink := other + "/r/" + zerosID() + "/open#2." + b64u(make([]byte, 32))

	calls := map[string]func() error{
		"open": func() error {
			_, err := c.Open(ctx, OpenOptions{Link: secretLink})
			return err
		},
		"status": func() error {
			_, err := c.Status(ctx, manageLink)
			return err
		},
		"burn": func() error {
			_, err := c.Burn(ctx, manageLink)
			return err
		},
		"respond": func() error {
			return c.Respond(ctx, publicLink, "answer")
		},
		"answer": func() error {
			_, err := c.Answer(ctx, privateLink)
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			err := call()
			if !errors.Is(err, ErrWrongHost) {
				t.Fatalf("error = %v, want the wrong-host refusal", err)
			}
			if code, exit := Classify(err); code != CodeWrongHost || exit != ExitRefused {
				t.Fatalf("classify = %s/%d, want %s/%d", code, exit, CodeWrongHost, ExitRefused)
			}
		})
	}
}

// TestStatusOfAnUnknownSecretIsTheUniformNotFound keeps a manage link from
// telling anything but "not found" about a record it cannot see.
func TestStatusOfAnUnknownSecretIsTheUniformNotFound(t *testing.T) {
	c := newTestClient(t)
	manage := c.Server() + "/s/" + zerosID() + "/manage#1." + b64u(make([]byte, 32))
	if _, err := c.Status(context.Background(), manage); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want the uniform not found", err)
	}
}

// TestBurnWithManageLink burns a secret with its manage link and proves the
// receipt keeps the burned state while the secret can no longer be opened.
func TestBurnWithManageLink(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)

	shared, err := c.Share(ctx, ShareOptions{Text: "burn me", Views: 2, Manage: true})
	if err != nil {
		t.Fatalf("share: %v", err)
	}
	if _, err := c.Burn(ctx, shared.ManageLink); err != nil {
		t.Fatalf("burn: %v", err)
	}
	if _, err := c.Open(ctx, OpenOptions{Link: shared.Link}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open after burn = %v, want the uniform not found", err)
	}
	st, err := c.Status(ctx, shared.ManageLink)
	if err != nil {
		t.Fatalf("status after burn: %v", err)
	}
	if st.State != "burned" || st.BurnedAt.IsZero() {
		t.Fatalf("status after burn = %+v, want burned with a burned_at", st)
	}
}

// TestBurnUnknownOrWrongTokenIsUniformNotFound keeps the manage surface from
// telling an unknown id apart from a wrong token or an expired receipt.
func TestBurnUnknownOrWrongTokenIsUniformNotFound(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)
	shared, err := c.Share(ctx, ShareOptions{Text: "managed", Manage: true})
	if err != nil {
		t.Fatalf("share: %v", err)
	}
	base, _, ok := strings.Cut(shared.ManageLink, "#1.")
	if !ok {
		t.Fatalf("manage link = %q", shared.ManageLink)
	}
	cases := map[string]string{
		"unknown id":  c.Server() + "/s/" + zerosID() + "/manage#1." + b64u(make([]byte, 32)),
		"wrong token": base + "#1." + b64u(make([]byte, 32)),
	}
	for name, link := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := c.Burn(ctx, link); !errors.Is(err, ErrNotFound) {
				t.Fatalf("burn = %v, want the uniform not found", err)
			}
		})
	}
}

// TestAnswerUnansweredMentionsTheWait keeps the client message useful when the
// server answers the uniform 404 because nobody has answered yet: same code and
// exit, plus a hint to try again later.
func TestAnswerUnansweredMentionsTheWait(t *testing.T) {
	ctx := context.Background()
	c := newTestClient(t)
	req, err := c.Request(ctx, RequestOptions{})
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	_, err = c.Answer(ctx, req.PrivateLink)
	if err == nil {
		t.Fatal("answer before anyone responded succeeded")
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want it to match the uniform not found", err)
	}
	if code, exit := Classify(err); code != CodeNotFound || exit != ExitNotFound {
		t.Fatalf("classify = %s/%d, want %s/%d", code, exit, CodeNotFound, ExitNotFound)
	}
	if !strings.Contains(err.Error(), "or nobody has answered yet: try again later") {
		t.Fatalf("message = %q, want the unanswered hint", err)
	}
}

// TestBurnReportsSuccessWhenTheReceiptCannotBeRead keeps a failed look at the
// receipt from reading as a failed burn: the secret is gone, and only the
// question of who read it stays open.
func TestBurnReportsSuccessWhenTheReceiptCannotBeRead(t *testing.T) {
	inner := clienttest.NewHandler()
	var burned atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if burned.Load() && r.Method == http.MethodGet {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		inner.ServeHTTP(w, r)
		if r.Method == http.MethodDelete {
			burned.Store(true)
		}
	}))
	t.Cleanup(ts.Close)
	c, err := New(ts.URL, nil)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	shared, err := c.Share(t.Context(), ShareOptions{Text: "x", Manage: true})
	if err != nil {
		t.Fatalf("share: %v", err)
	}
	res, err := c.Burn(t.Context(), shared.ManageLink)
	if err != nil {
		t.Fatalf("burn: %v, want success", err)
	}
	if res.AlreadyRead != nil {
		t.Fatalf("already read = %v, want unknown", *res.AlreadyRead)
	}
	if !burned.Load() {
		t.Fatal("the server never saw the burn")
	}
}
