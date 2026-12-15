package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeGitHubAPIOptions holds the responses of the fake GitHub REST API.
type fakeGitHubAPIOptions struct {
	// userBody and emailsBody are the raw response bodies of /user and
	// /user/emails; userStatus and emailsStatus are their status codes
	// (0 means 200).
	userBody, emailsBody     string
	userStatus, emailsStatus int
	// membership reports the status code and raw response body for the
	// org the caller asks about.
	membership func(org string) (status int, body string)
}

// fakeGitHubAPI returns a running fake of the GitHub REST API and stops it
// when the test ends.
func fakeGitHubAPI(t *testing.T, o fakeGitHubAPIOptions) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()

	mux.HandleFunc("/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if o.userStatus != 0 {
			w.WriteHeader(o.userStatus)
		}
		_, _ = w.Write([]byte(o.userBody))
	})

	mux.HandleFunc("/user/emails", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if o.emailsStatus != 0 {
			w.WriteHeader(o.emailsStatus)
		}
		_, _ = w.Write([]byte(o.emailsBody))
	})

	mux.HandleFunc("/user/memberships/orgs/", func(w http.ResponseWriter, r *http.Request) {
		org := strings.TrimPrefix(r.URL.Path, "/user/memberships/orgs/")
		if org == "" {
			http.NotFound(w, r)
			return
		}
		status, body := o.membership(org)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})

	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

// TestVerifyGitHubTable covers the email parsing rules of VerifyGitHub: only
// the primary verified email may become the session email, and the user info
// (numeric id and login) must be picked up.
func TestVerifyGitHubTable(t *testing.T) {
	const userBody = `{"login":"ghuser","id":1001}`
	tests := []struct {
		name         string
		emailsBody   string
		wantEmail    string
		wantVerified bool
	}{
		{
			name:         "primary verified email is selected",
			emailsBody:   `[{"email":"user@example.com","primary":true,"verified":true}]`,
			wantEmail:    "user@example.com",
			wantVerified: true,
		},
		{
			name:         "unverified secondary emails are skipped in favour of the primary verified one",
			emailsBody:   `[{"email":"old@example.com","primary":false,"verified":true},{"email":"user@example.com","primary":true,"verified":true}]`,
			wantEmail:    "user@example.com",
			wantVerified: true,
		},
		{
			name:         "unverified primary means no verified email",
			emailsBody:   `[{"email":"user@example.com","primary":true,"verified":false}]`,
			wantEmail:    "",
			wantVerified: false,
		},
		{
			name:         "empty email list means no verified email",
			emailsBody:   `[]`,
			wantEmail:    "",
			wantVerified: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakeGitHubAPI(t, fakeGitHubAPIOptions{userBody: userBody, emailsBody: tt.emailsBody})
			a := &Auth{GitHubAPIURL: fake.URL, Dev: true}

			email, verified, id, login, err := a.VerifyGitHub(context.Background(), "gh-token-1")
			if err != nil {
				t.Fatalf("VerifyGitHub() error = %v", err)
			}
			if email != tt.wantEmail || verified != tt.wantVerified {
				t.Errorf("VerifyGitHub() email = %q verified = %v, want %q %v", email, verified, tt.wantEmail, tt.wantVerified)
			}
			if id != 1001 || login != "ghuser" {
				t.Errorf("VerifyGitHub() id = %d login = %q, want 1001 \"ghuser\"", id, login)
			}
		})
	}
}

// TestVerifyGitHub teaches one more property of the API contract: the access
// token must travel as a Bearer token and the requests identify the instance.
func TestVerifyGitHubSendsBearerAndUserAgent(t *testing.T) {
	var gotAuth, gotUA string
	var gotUserCall bool
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/user" {
			gotAuth = r.Header.Get("Authorization")
			gotUA = r.Header.Get("User-Agent")
			gotUserCall = true
			_, _ = w.Write([]byte(`{"login":"ghuser","id":1001}`))
			return
		}
		_, _ = w.Write([]byte(`[{"email":"user@example.com","primary":true,"verified":true}]`))
	}))
	t.Cleanup(fake.Close)

	a := &Auth{GitHubAPIURL: fake.URL, Dev: true}
	if _, _, _, _, err := a.VerifyGitHub(context.Background(), "gh-token-1"); err != nil {
		t.Fatalf("VerifyGitHub() error = %v", err)
	}
	if !gotUserCall {
		t.Fatal("fake /user was never called")
	}
	if gotAuth != "Bearer gh-token-1" {
		t.Errorf("Authorization header = %q, want %q", gotAuth, "Bearer gh-token-1")
	}
	if gotUA != "sealbox" {
		t.Errorf("User-Agent header = %q, want %q", gotUA, "sealbox")
	}
}

// TestVerifyGitHubRejectsNon2xx covers the trust boundary of the two REST
// calls: a non-2xx answer (expired token, rate limit, outage) must deny the
// login with an error, never be decoded as a user profile. The denied bodies
// are shaped like successes on purpose, so only the status code can reject
// them.
func TestVerifyGitHubRejectsNon2xx(t *testing.T) {
	const (
		userBody   = `{"login":"ghuser","id":1001}`
		emailsBody = `[{"email":"user@example.com","primary":true,"verified":true}]`
	)
	tests := []struct {
		name                     string
		userStatus, emailsStatus int
	}{
		{name: "401 on /user denies", userStatus: http.StatusUnauthorized},
		{name: "403 on /user denies", userStatus: http.StatusForbidden},
		{name: "500 on /user denies", userStatus: http.StatusInternalServerError},
		{name: "401 on /user/emails denies", emailsStatus: http.StatusUnauthorized},
		{name: "403 on /user/emails denies", emailsStatus: http.StatusForbidden},
		{name: "500 on /user/emails denies", emailsStatus: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakeGitHubAPI(t, fakeGitHubAPIOptions{
				userBody:     userBody,
				emailsBody:   emailsBody,
				userStatus:   tt.userStatus,
				emailsStatus: tt.emailsStatus,
			})
			a := &Auth{GitHubAPIURL: fake.URL, Dev: true}

			email, verified, id, login, err := a.VerifyGitHub(context.Background(), "tok")
			if err == nil {
				t.Fatalf("VerifyGitHub() with status %d/%d: error = nil, want a denial",
					orOK(tt.userStatus), orOK(tt.emailsStatus))
			}
			if email != "" || verified || id != 0 || login != "" {
				t.Errorf("VerifyGitHub() returned identity %q/%q/%d from a denied response", email, login, id)
			}
		})
	}
}

// orOK reports the effective status of a fake response.
func orOK(status int) int {
	if status == 0 {
		return http.StatusOK
	}
	return status
}

func TestVerifyGitHubBrokenUserJSON(t *testing.T) {
	fake := fakeGitHubAPI(t, fakeGitHubAPIOptions{userBody: "not json", emailsBody: `[]`})
	a := &Auth{GitHubAPIURL: fake.URL, Dev: true}
	if _, _, _, _, err := a.VerifyGitHub(context.Background(), "tok"); err == nil {
		t.Error("VerifyGitHub() with an invalid /user body: error = nil, want an error")
	}
}

func TestVerifyGitHubBrokenEmailsJSON(t *testing.T) {
	fake := fakeGitHubAPI(t, fakeGitHubAPIOptions{userBody: `{"login":"ghuser","id":1001}`, emailsBody: "{ broken"})
	a := &Auth{GitHubAPIURL: fake.URL, Dev: true}
	if _, _, _, _, err := a.VerifyGitHub(context.Background(), "tok"); err == nil {
		t.Error("VerifyGitHub() with an invalid /user/emails body: error = nil, want an error")
	}
}

// TestIsGitHubOrgMemberTable covers the membership rules: only an existing
// membership with state "active" for one of the allowed orgs counts, and
// pending members, 404s or malformed bodies are rejected.
func TestIsGitHubOrgMemberTable(t *testing.T) {
	tests := []struct {
		name   string
		orgs   string
		status int
		body   string
		want   bool
	}{
		{name: "active member of the allowed org is accepted", orgs: "acme", status: 200, body: `{"state":"active"}`, want: true},
		{name: "pending member of the allowed org is rejected", orgs: "acme", status: 200, body: `{"state":"pending"}`, want: false},
		{name: "unknown org (404) is rejected", orgs: "acme", status: 404, body: `{"message":"Not Found"}`, want: false},
		{name: "membership of a second allowed org is enough", orgs: "acme,bravo, charlie", status: 200, body: `{"state":"active"}`, want: true},
		{name: "malformed membership body is rejected", orgs: "acme", status: 200, body: "{ broken", want: false},
		{name: "401 from the membership call is rejected", orgs: "acme", status: 401, body: `{"state":"active"}`, want: false},
		{name: "403 from the membership call is rejected", orgs: "acme", status: 403, body: `{"state":"active"}`, want: false},
		{name: "500 from the membership call is rejected", orgs: "acme", status: 500, body: `{"state":"active"}`, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The Bearer-authenticated user is a member of "bravo" and of
			// nothing else, so "a second allowed org" cases exercise the
			// comma list without a member of the first org.
			fake := fakeGitHubAPI(t, fakeGitHubAPIOptions{
				membership: func(_ string) (status int, body string) { return tt.status, tt.body },
			})
			a := &Auth{GitHubAPIURL: fake.URL, GitHubOrgs: tt.orgs, Dev: true}

			// A timeout keeps a hung fake from blocking the suite.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if got := a.isGitHubOrgMember(ctx, "gh-token-1"); got != tt.want {
				t.Errorf("isGitHubOrgMember() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestIsGitHubOrgMemberActiveOrgList exercises the comma list end to end:
// the member org ("bravo") is behind a first org that reports 404, like the
// real API does for a non-member.
func TestIsGitHubOrgMemberActiveOrgList(t *testing.T) {
	fake := fakeGitHubAPI(t, fakeGitHubAPIOptions{
		membership: func(org string) (int, string) {
			if org == "bravo" {
				return http.StatusOK, `{"state":"active"}`
			}
			return http.StatusNotFound, `{}`
		},
	})
	a := &Auth{GitHubAPIURL: fake.URL, GitHubOrgs: "acme,bravo", Dev: true}

	if got := a.isGitHubOrgMember(context.Background(), "tok"); !got {
		t.Error("isGitHubOrgMember() = false for a member of the second allowed org, want true")
	}
}

func TestIsGitHubOrgMemberEmptyOrgList(t *testing.T) {
	a := &Auth{GitHubOrgs: "", GitHubAllowAny: true}
	if got := a.isGitHubOrgMember(context.Background(), "tok"); !got {
		t.Error("isGitHubOrgMember() = false with an empty org list and allow-any, want true")
	}
	a = &Auth{GitHubOrgs: "", GitHubAllowAny: false}
	if got := a.isGitHubOrgMember(context.Background(), "tok"); got {
		t.Error("isGitHubOrgMember() = true with an empty org list and no allow-any, want false")
	}
}
