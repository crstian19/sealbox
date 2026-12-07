// Package mcp serves sealbox over the Model Context Protocol, so a model can
// create and answer one-time secrets with tools instead of a shell.
//
// The server is bound to one sealbox server for the whole session: the URL
// comes from --server or $SEALBOX_SERVER, and a link that names another host
// is refused, so a tool call cannot point the session somewhere else.
//
// Two tools put secret content in the model's context and the provider's logs:
// open_secret and read_answer. They are off unless the operator starts the
// server with --allow-read, because reading a secret is exactly what a model
// should do only when a person asked for it.
package mcp

import (
	"context"
	"encoding/json"
	"math"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crstian19/sealbox/internal/client"
)

// Instructions are the server instructions a client may show to the model.
const instructions = `sealbox shares one-time secrets: the content is encrypted in this process and the
server only ever holds ciphertext and a burned-after-read record.

share_secret returns a link to give to the human. Nobody else, including this
server, can read the secret: the key travels in the link fragment.
create_request returns a public link for the human who already has a secret and
a private link for the human who asked for it.
create_request's private link must be handed to the human, not used by you,
unless the human explicitly asks you to read the answer.
Without the read tools (open_secret, read_answer) you can create and answer
secrets but never see their content.`

// Config is what the server needs to run.
type Config struct {
	// Client is the sealbox server this session is bound to.
	Client *client.Client
	// AllowRead registers open_secret and read_answer.
	AllowRead bool
	// Version is the version the server reports to clients.
	Version string
}

// New builds the MCP server with its tools. The caller runs it over a
// transport (stdio in the binary, in memory in the tests).
func New(cfg Config) *sdkmcp.Server {
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "sealbox",
		Version: cfg.Version,
	}, &sdkmcp.ServerOptions{Instructions: instructions})

	h := &handler{api: cfg.Client}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name: "share_secret",
		Description: "Seal a text secret and return a one-time link for the human. " +
			"The secret is encrypted here; the server only stores ciphertext.",
	}, h.shareSecret)
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name: "create_request",
		Description: "Create a request-a-secret link pair. Give the public link to the human " +
			"who has the secret, and the private link to the human who asked for it: " +
			"the private link is stored nowhere else and only it can open the answer.",
	}, h.createRequest)
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name: "respond_request",
		Description: "Answer a public request link with a secret. Only the first answer is " +
			"accepted, so send it once.",
	}, h.respondRequest)
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name: "secret_status",
		Description: "Read the status of a secret from its manage link: state, views left and " +
			"timestamps. It never returns the content.",
	}, h.secretStatus)
	if cfg.AllowRead {
		sdkmcp.AddTool(srv, &sdkmcp.Tool{
			Name: "open_secret",
			Description: "Open a secret link and return its text. This burns a view and puts the " +
				"secret in your context and in the provider's logs: use it only when the human " +
				"asked you to read the secret.",
		}, h.openSecret)
		sdkmcp.AddTool(srv, &sdkmcp.Tool{
			Name: "read_answer",
			Description: "Open the answer of a request from its private link and return its text. " +
				"This burns the single view and puts the answer in your context and in the " +
				"provider's logs: use it only when the human asked you to read the answer.",
		}, h.readAnswer)
	}
	return srv
}

// Run serves the protocol over stdio until the client disconnects or the
// context ends. The protocol owns stdout: nothing else may be written there.
func Run(ctx context.Context, cfg Config) error {
	return New(cfg).Run(ctx, &sdkmcp.StdioTransport{})
}

// handler carries the bound client for the tool functions.
type handler struct {
	api *client.Client
}

// errorPayload is the error object of the CLI JSON contract, so an agent sees
// the same code and exit status whichever surface it used.
type errorPayload struct {
	Code       string `json:"code"`
	Exit       int    `json:"exit"`
	Message    string `json:"message"`
	RetryAfter *int   `json:"retry_after,omitempty"`
}

// toolError renders as the JSON error object on the wire: the SDK packs the
// text of a handler error into the result and sets isError.
type toolError struct{ payload errorPayload }

func (e toolError) Error() string {
	b, err := json.Marshal(e.payload)
	if err != nil {
		return e.payload.Message
	}
	return string(b)
}

// fail turns any failure into the JSON error object of the contract.
func fail(err error) error {
	code, exit := client.Classify(err)
	payload := errorPayload{Code: string(code), Exit: exit, Message: err.Error()}
	if wait, ok := client.RetryAfter(err); ok {
		secs := int(math.Ceil(wait.Seconds()))
		if secs < 1 {
			secs = 1
		}
		payload.RetryAfter = &secs
	}
	return toolError{payload: payload}
}

// checkLink parses a link and refuses one that names another server than the
// configured one, so a tool call cannot redirect the session.
func (h *handler) checkLink(raw string) error {
	origin, err := client.LinkOrigin(raw)
	if err != nil {
		return err
	}
	if origin != h.api.Server() {
		return client.ErrWrongHost
	}
	return nil
}

// duration parses a Go duration from a tool argument; empty means the
// server default.
func duration(field, value string) (time.Duration, error) {
	if value == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, client.Usagef("%s %q is not a duration: use a value such as 24h or 30m", field, value)
	}
	return d, nil
}

// passwordFunc is the password a model supplied for one call. It is only
// called when the operation needs one, and an empty value means no prompt and
// no password.
func passwordFunc(pw string) client.PasswordFunc {
	return func() (string, error) {
		if pw == "" {
			return "", client.ErrNoPrompt
		}
		return pw, nil
	}
}

// shareInput is the input schema of share_secret.
type shareInput struct {
	Text     string `json:"text" jsonschema:"the secret text to seal, verbatim"`
	Views    int    `json:"views,omitempty" jsonschema:"how many times the link can be opened (default: the server default, 1)"`
	Expiry   string `json:"expiry,omitempty" jsonschema:"how long the link stays valid, as a duration such as 24h (default: the server default)"`
	Password string `json:"password,omitempty" jsonschema:"optional password the human will have to type to open it; tell the human out of band, never in the same channel as the link"`
}

// shareOutput is the output schema of share_secret.
type shareOutput struct {
	Link       string `json:"link" jsonschema:"the one-time link to give the human"`
	ManageLink string `json:"manage_link" jsonschema:"the manage link: it reads the status and can burn the secret, never its content"`
	ExpiresAt  string `json:"expires_at" jsonschema:"when the link stops working, RFC 3339 UTC"`
	Views      int    `json:"views" jsonschema:"how many times the link can be opened"`
}

func (h *handler) shareSecret(ctx context.Context, _ *sdkmcp.CallToolRequest, in shareInput) (*sdkmcp.CallToolResult, shareOutput, error) {
	expiry, err := duration("expiry", in.Expiry)
	if err != nil {
		return nil, shareOutput{}, fail(err)
	}
	res, err := h.api.Share(ctx, client.ShareOptions{
		Text:     in.Text,
		Views:    in.Views,
		Expiry:   expiry,
		Protect:  in.Password != "",
		Password: passwordFunc(in.Password),
		Manage:   true,
	})
	if err != nil {
		return nil, shareOutput{}, fail(err)
	}
	out := shareOutput{
		Link:       res.Link,
		ManageLink: res.ManageLink,
		ExpiresAt:  res.ExpiresAt.Format(time.RFC3339),
		Views:      res.Views,
	}
	return nil, out, nil
}

// createRequestInput is the input schema of create_request.
type createRequestInput struct {
	TTL string `json:"ttl,omitempty" jsonschema:"how long the request stays open, as a duration such as 48h (default: 7 days)"`
}

// createRequestOutput is the output schema of create_request.
type createRequestOutput struct {
	PublicLink  string `json:"public_link" jsonschema:"give this to the human who has the secret; anyone holding it can answer once"`
	PrivateLink string `json:"private_link" jsonschema:"give this to the human who asked for the secret; it is stored nowhere else and only it opens the answer"`
	ExpiresAt   string `json:"expires_at" jsonschema:"when the request stops accepting answers, RFC 3339 UTC"`
}

func (h *handler) createRequest(ctx context.Context, _ *sdkmcp.CallToolRequest, in createRequestInput) (*sdkmcp.CallToolResult, createRequestOutput, error) {
	ttl, err := duration("ttl", in.TTL)
	if err != nil {
		return nil, createRequestOutput{}, fail(err)
	}
	res, err := h.api.Request(ctx, ttl)
	if err != nil {
		return nil, createRequestOutput{}, fail(err)
	}
	out := createRequestOutput{
		PublicLink:  res.PublicLink,
		PrivateLink: res.PrivateLink,
		ExpiresAt:   res.ExpiresAt.Format(time.RFC3339),
	}
	return nil, out, nil
}

// respondRequestInput is the input schema of respond_request.
type respondRequestInput struct {
	PublicLink string `json:"public_link" jsonschema:"the public request link to answer, /r/<id>#2.<H(pk)>.<R>"`
	Text       string `json:"text" jsonschema:"the secret answer, verbatim"`
}

// respondRequestOutput is the output schema of respond_request.
type respondRequestOutput struct {
	Sent bool `json:"sent" jsonschema:"true when the answer was accepted"`
}

func (h *handler) respondRequest(ctx context.Context, _ *sdkmcp.CallToolRequest, in respondRequestInput) (*sdkmcp.CallToolResult, respondRequestOutput, error) {
	if err := h.checkLink(in.PublicLink); err != nil {
		return nil, respondRequestOutput{}, fail(err)
	}
	if err := h.api.Respond(ctx, in.PublicLink, in.Text); err != nil {
		return nil, respondRequestOutput{}, fail(err)
	}
	return nil, respondRequestOutput{Sent: true}, nil
}

// secretStatusInput is the input schema of secret_status.
type secretStatusInput struct {
	ManageLink string `json:"manage_link" jsonschema:"the manage link, /s/<id>/manage#1.<token>"`
}

// secretStatusOutput is the output schema of secret_status.
type secretStatusOutput struct {
	State       string `json:"state" jsonschema:"pending, ready, read, burned or expired"`
	ViewsLeft   int    `json:"views_left" jsonschema:"views remaining"`
	ViewsTotal  int    `json:"views_total" jsonschema:"declared view count"`
	CreatedAt   string `json:"created_at" jsonschema:"when the secret was reserved, RFC 3339 UTC"`
	ExpiresAt   string `json:"expires_at" jsonschema:"when it stops working, RFC 3339 UTC"`
	FirstReadAt string `json:"first_read_at,omitempty" jsonschema:"when it was first read, RFC 3339 UTC; empty while unread"`
	BurnedAt    string `json:"burned_at,omitempty" jsonschema:"when it was burned, RFC 3339 UTC; empty while it is not"`
}

func (h *handler) secretStatus(ctx context.Context, _ *sdkmcp.CallToolRequest, in secretStatusInput) (*sdkmcp.CallToolResult, secretStatusOutput, error) {
	if err := h.checkLink(in.ManageLink); err != nil {
		return nil, secretStatusOutput{}, fail(err)
	}
	st, err := h.api.Status(ctx, in.ManageLink)
	if err != nil {
		return nil, secretStatusOutput{}, fail(err)
	}
	out := secretStatusOutput{
		State:       st.State,
		ViewsLeft:   st.ViewsLeft,
		ViewsTotal:  st.ViewsTotal,
		CreatedAt:   formatOptional(st.CreatedAt),
		ExpiresAt:   formatOptional(st.ExpiresAt),
		FirstReadAt: formatOptional(st.FirstReadAt),
		BurnedAt:    formatOptional(st.BurnedAt),
	}
	return nil, out, nil
}

// openSecretInput is the input schema of open_secret.
type openSecretInput struct {
	Link     string `json:"link" jsonschema:"the secret link to open, /s/<id>#1.<key>"`
	Password string `json:"password,omitempty" jsonschema:"the password of the secret, when it has one"`
}

// openSecretOutput is the output schema of open_secret.
type openSecretOutput struct {
	Text      string `json:"text" jsonschema:"the secret text, verbatim"`
	ViewsLeft int    `json:"views_left" jsonschema:"views remaining after this one"`
}

func (h *handler) openSecret(ctx context.Context, _ *sdkmcp.CallToolRequest, in openSecretInput) (*sdkmcp.CallToolResult, openSecretOutput, error) {
	if err := h.checkLink(in.Link); err != nil {
		return nil, openSecretOutput{}, fail(err)
	}
	res, err := h.api.Open(ctx, client.OpenOptions{Link: in.Link, Password: passwordFunc(in.Password)})
	if err != nil {
		return nil, openSecretOutput{}, fail(err)
	}
	return nil, openSecretOutput{Text: res.Text, ViewsLeft: res.ViewsLeft}, nil
}

// readAnswerInput is the input schema of read_answer.
type readAnswerInput struct {
	PrivateLink string `json:"private_link" jsonschema:"the private request link, /r/<id>/open#2.<M>"`
}

// readAnswerOutput is the output schema of read_answer.
type readAnswerOutput struct {
	Text string `json:"text" jsonschema:"the answer text, verbatim"`
}

func (h *handler) readAnswer(ctx context.Context, _ *sdkmcp.CallToolRequest, in readAnswerInput) (*sdkmcp.CallToolResult, readAnswerOutput, error) {
	if err := h.checkLink(in.PrivateLink); err != nil {
		return nil, readAnswerOutput{}, fail(err)
	}
	text, err := h.api.Answer(ctx, in.PrivateLink)
	if err != nil {
		return nil, readAnswerOutput{}, fail(err)
	}
	return nil, readAnswerOutput{Text: text}, nil
}

// formatOptional renders a timestamp, leaving "never" as the empty string.
func formatOptional(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
