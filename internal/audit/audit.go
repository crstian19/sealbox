// Package audit writes the content-free audit log: who created, read or burned
// a secret and when, plus the non-secret settings of a creation. It records
// nothing that helps read a secret: no secret or request id, no token or hash
// of one, no envelope, no file id or name, no user agent (spec §10, threat
// model T2). Events of the same secret share no field, so the log cannot be
// used to link two events of one secret.
//
// The default Auditor is Nop: an instance that does not enable SEALBOX_AUDIT
// keeps no audit records at all. Open builds the sink the operator asked for.
package audit

import (
	"context"
	"encoding/json"
	"time"
)

// Event names (spec §10).
const (
	// EventSecretCreated is a completed reservation: the creator chose the
	// non-secret settings (views, expiry, files) and got an id.
	EventSecretCreated = "secret.created"
	// EventSecretRead is one read request that reached the store: success, or
	// the uniform failure. A request rejected before the store (malformed
	// token, rate limit) is a failed guess and is only counted by the HTTP
	// metrics.
	EventSecretRead = "secret.read"
	// EventSecretBurned is a secret deleted with a read or manage token.
	EventSecretBurned = "secret.burned"
	// EventRequestCreated is a completed request-a-secret reservation.
	EventRequestCreated = "request.created"
	// EventRequestAnswered is the first response written to a request.
	EventRequestAnswered = "request.answered"
	// EventRequestRead is one response read that reached the store: success,
	// or the uniform failure.
	EventRequestRead = "request.read"
	// EventAuthLogin is a completed login with a fresh session.
	EventAuthLogin = "auth.login"
	// EventAuthLogout is an explicit logout.
	EventAuthLogout = "auth.logout"
	// EventAuthDenied is a rejected login or a creation attempted without a
	// valid session.
	EventAuthDenied = "auth.denied"
)

// Outcomes.
const (
	// OutcomeSuccess is a completed operation.
	OutcomeSuccess = "success"
	// OutcomeFailure is the uniform failure. The audit log never says which
	// failure it was: unknown id, wrong token, expired, burned and answered
	// look identical on purpose (spec §5).
	OutcomeFailure = "failure"
)

// logField is the value of the "log" field of every audit line. It separates
// audit lines from request log lines when both share stdout.
const logField = "audit"

// Settings are the non-secret settings of a created secret (spec §10). They
// describe the shape of the secret without revealing anything about it: no id,
// no token, no name, no content.
type Settings struct {
	// Views is the view count the creator chose.
	Views int `json:"views"`
	// ExpirySeconds is the lifetime the creator chose, in seconds.
	ExpirySeconds int64 `json:"expiry_seconds"`
	// HasPassword reports whether the creator protected the secret with a
	// password. Nil means the instance cannot know it: the Argon2id
	// parameters travel in the completion request, and two events of one
	// secret must not be linkable, so a reservation cannot report it.
	HasPassword *bool `json:"has_password,omitempty"`
	// Files is the number of declared files.
	Files int `json:"files"`
	// PaddedBytes is the total declared padded size of the files, in bytes.
	PaddedBytes int64 `json:"padded_bytes"`
}

// Event is one audit record.
type Event struct {
	// Name is the event type: one of the Event* constants.
	Name string
	// Actor is the session email, or the GitHub login when the provider
	// returns no email. Empty when auth is off or nobody is logged in.
	Actor string
	// Outcome is OutcomeSuccess or OutcomeFailure.
	Outcome string
	// Settings carries the creation settings. Nil for events that do not
	// describe a creation.
	Settings *Settings
}

// wireEvent is the JSON shape of one audit line (spec §10).
type wireEvent struct {
	Time     string    `json:"time"`
	Log      string    `json:"log"`
	Event    string    `json:"event"`
	Actor    string    `json:"actor"`
	Outcome  string    `json:"outcome"`
	Settings *Settings `json:"settings,omitempty"`
	IP       string    `json:"ip,omitempty"`
}

// Marshal encodes the event exactly as the sinks write it: time is the
// timestamp of the record and ip is included only when the instance records
// client addresses (SEALBOX_AUDIT_IP). A marshalling failure means the event
// itself is unusable (it cannot happen with these field types).
func (e Event) Marshal(now time.Time, ip string) ([]byte, error) {
	return json.Marshal(wireEvent{
		Time:     now.UTC().Format(time.RFC3339Nano),
		Log:      logField,
		Event:    e.Name,
		Actor:    e.Actor,
		Outcome:  e.Outcome,
		Settings: e.Settings,
		IP:       ip,
	})
}

// Auditor records audit events. Implementations must be safe for concurrent
// use. Audit must never block a request on the audit backend for long, and it
// must never panic: it is called from HTTP handlers.
type Auditor interface {
	// Audit records e.
	Audit(ctx context.Context, e Event)
}

// Nop is the default Auditor: it records nothing. An instance that does not
// enable SEALBOX_AUDIT uses it, so every handler calls Audit unconditionally.
type Nop struct{}

// Audit discards e.
func (Nop) Audit(context.Context, Event) {}

// Func adapts a function to an Auditor. Tests use it to record events.
type Func func(ctx context.Context, e Event)

// Audit calls f.
func (f Func) Audit(ctx context.Context, e Event) { f(ctx, e) }

// actorKey carries the audit actor (the session email or GitHub login) from
// the auth middleware to the handlers.
type actorKey struct{}

// ipKey carries the client IP resolved by the /api middleware. The sinks copy
// it into an event only when the operator opted in (SEALBOX_AUDIT_IP).
type ipKey struct{}

// WithActor stores the audit actor in ctx.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// ActorFromContext returns the audit actor stored in ctx, or "".
func ActorFromContext(ctx context.Context) string {
	actor, _ := ctx.Value(actorKey{}).(string)
	return actor
}

// WithClientIP stores the client IP in ctx.
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, ipKey{}, ip)
}

// ClientIPFromContext returns the client IP stored in ctx, or "".
func ClientIPFromContext(ctx context.Context) string {
	ip, _ := ctx.Value(ipKey{}).(string)
	return ip
}
