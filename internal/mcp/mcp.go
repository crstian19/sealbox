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
//
// Two more tools keep content local: save_answer and save_secret are off
// unless the operator starts the server with --files-dir DIR. They write files
// through an os.Root on DIR, a dedicated directory that is not writable by
// group or others, and no tool reads a local file back.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crstian19/sealbox/internal/client"
	"github.com/crstian19/sealbox/internal/localfile"
)

// instructions are the server instructions a client may show to the model when
// the local file tools are off.
const instructions = `sealbox shares one-time secrets: the content is encrypted in this process and the
server only ever holds ciphertext and a burned-after-read record.

share_secret returns a link to give to the human, and its manage link. Nobody
else, including this server, can read the secret: the key travels in the link
fragment.
create_request returns a public link for the human who already has a secret and
a private link for the human who asked for it.
create_request's private link must be handed to the human, not used by you,
unless the human explicitly asks you to read the answer.
secret_status reads the state, views and timestamps of a secret from its manage
link, and burn_secret deletes the secret early with that same manage link. Neither
ever returns the content.
Expiry and ttl accept a Go duration such as 24h or 48h, or whole days such as
3d or 7d.
Without the read tools (open_secret, read_answer) you can create and answer
secrets but never see their content.`

// fileInstructions are the server instructions when --files-dir is set: the
// private request link stays with the model and save_answer collects the answer
// into the files directory without showing the content.
const fileInstructions = `sealbox shares one-time secrets: the content is encrypted in this process and the
server only ever holds ciphertext and a burned-after-read record.

share_secret returns a link to give to the human, and its manage link. Nobody
else, including this server, can read the secret: the key travels in the link
fragment.
create_request returns a public link for the human who already has a secret and
a private link that stays with you.
create_request's private link is yours: send only the public link to the human,
keep the private link, and collect the answer with save_answer.
secret_status reads the state, views and timestamps of a secret from its manage
link, and burn_secret deletes the secret early with that same manage link. Neither
ever returns the content.
Expiry and ttl accept a Go duration such as 24h or 48h, or whole days such as
3d or 7d.
Without the read tools (open_secret, read_answer) you can create and answer
secrets but never see their content.

The local file tools (save_answer, save_secret) work only inside the operator's
dedicated files directory. They write the text to a new file and return only its
path and byte count. Sealbox's tools cannot read saved files back, but a shell or
another file tool can: delete the saved file when you are done with it. To share
the text of a file you already have, use sealbox-cli share --text-file.`

// Config is what the server needs to run.
type Config struct {
	// Client is the sealbox server this session is bound to.
	Client *client.Client
	// AllowRead registers open_secret and read_answer.
	AllowRead bool
	// FilesDir enables the write-only save_answer and save_secret tools inside
	// this dedicated directory. Empty keeps every local file tool off.
	FilesDir string
	// Version is the version the server reports to clients.
	Version string
}

// New builds the MCP server with its tools. The caller runs it over a
// transport (stdio in the binary, in memory in the tests).
func New(cfg Config) (*sdkmcp.Server, error) {
	h := &handler{api: cfg.Client}
	note := instructions
	if cfg.FilesDir != "" {
		files, err := localfile.Open(cfg.FilesDir)
		if err != nil {
			return nil, client.Usagef("--files-dir: %v", err)
		}
		h.files = files
		note = fileInstructions
	}
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "sealbox",
		Version: cfg.Version,
	}, &sdkmcp.ServerOptions{Instructions: note})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "share_secret",
		Title:       "Share a secret",
		Annotations: annotations("Share a secret", false, false, false),
		Description: "Seal a text secret and return a one-time link for the human. " +
			"The secret is encrypted here; the server only stores ciphertext.",
	}, h.shareSecret)
	createDescription := "Create a request-a-secret link pair. Give the public link to the human " +
		"who has the secret, and the private link to the human who asked for it: " +
		"the private link is stored nowhere else and only it can open the answer."
	if cfg.FilesDir != "" {
		createDescription = "Create a request-a-secret link pair. Send only the public link to the " +
			"human who has the secret and keep the private link: the private link is stored " +
			"nowhere else, and you collect the answer with save_answer."
	}
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "create_request",
		Title:       "Create a request",
		Annotations: annotations("Create a request", false, false, false),
		Description: createDescription,
	}, h.createRequest)
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "respond_request",
		Title:       "Respond to a request",
		Annotations: annotations("Respond to a request", false, false, false),
		Description: "Answer a public request link with a secret. Only the first answer is " +
			"accepted, so send it once.",
	}, h.respondRequest)
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "secret_status",
		Title:       "Read secret status",
		Annotations: annotations("Read secret status", true, true, false),
		Description: "Read the status of a secret from its manage link: state, views left and " +
			"timestamps. It never returns the content.",
	}, h.secretStatus)
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "burn_secret",
		Title:       "Burn a secret",
		Annotations: annotations("Burn a secret", false, true, true),
		Description: "Burn a secret with its manage link so it can no longer be opened. " +
			"It deletes the secret early and cannot be undone. Reports whether it had " +
			"already been read before the burn.",
	}, h.burnSecret)
	if cfg.AllowRead {
		sdkmcp.AddTool(srv, &sdkmcp.Tool{
			Name:        "open_secret",
			Title:       "Open a secret",
			Annotations: annotations("Open a secret", false, false, true),
			Description: "Open a secret link and return its text. This burns a view and puts the " +
				"secret in your context and in the provider's logs: use it only when the human " +
				"asked you to read the secret.",
		}, h.openSecret)
		sdkmcp.AddTool(srv, &sdkmcp.Tool{
			Name:        "read_answer",
			Title:       "Read an answer",
			Annotations: annotations("Read an answer", false, false, true),
			Description: "Open the answer of a request from its private link and return its text. " +
				"This burns the single view and puts the answer in your context and in the " +
				"provider's logs: use it only when the human asked you to read the answer. " +
				"If nobody has answered yet it answers not_found: poll politely, because " +
				"reads are rate limited per minute.",
		}, h.readAnswer)
	}
	if cfg.FilesDir != "" {
		h.registerFileTools(srv)
	}
	return srv, nil
}

// annotations describes one tool to the client. Every tool has a title, and
// every hint is set explicitly so a new tool has to choose each one.
func annotations(title string, readOnly, idempotent, destructive bool) *sdkmcp.ToolAnnotations {
	openWorld := true
	return &sdkmcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    readOnly,
		IdempotentHint:  idempotent,
		DestructiveHint: &destructive,
		OpenWorldHint:   &openWorld,
	}
}

// Run serves the protocol over stdio until the client disconnects or the
// context ends. The protocol owns stdout: nothing else may be written there.
func Run(ctx context.Context, cfg Config) error {
	srv, err := New(cfg)
	if err != nil {
		return err
	}
	return srv.Run(ctx, &sdkmcp.StdioTransport{})
}

// handler carries the bound client and the optional files directory.
type handler struct {
	api   *client.Client
	files *localfile.Root
}

// toolError renders as the JSON error object of the agent contract on the wire,
// so an agent sees the same code and exit status whichever surface it used: the
// SDK packs the text of a handler error into the result and sets isError.
type toolError struct{ payload client.JSONError }

func (e toolError) Error() string {
	b, err := json.Marshal(e.payload)
	if err != nil {
		return e.payload.Message
	}
	return string(b)
}

// fail turns any failure into the JSON error object of the contract.
func fail(err error) error {
	code, _ := client.Classify(err)
	return toolError{payload: client.JSONErrorOf(code, err)}
}

// duration parses a tool duration argument through the shared parser; empty
// means the server default.
func duration(field, value string) (time.Duration, error) {
	if value == "" {
		return 0, nil
	}
	d, err := client.ParseDuration(value)
	if err != nil {
		return 0, client.Usagef("%s %q is not a duration: use whole days such as 3d or a Go duration such as 24h", field, value)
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
	Expiry   string `json:"expiry,omitempty" jsonschema:"how long the link stays valid, as a Go duration such as 24h or whole days such as 7d (default: the server default)"`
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
		if errors.Is(err, client.ErrEmptySecret) {
			err = client.Usagef("the text argument is empty: pass the secret text to seal")
		}
		return nil, shareOutput{}, fail(err)
	}
	out := shareOutput{
		Link:       res.Link,
		ManageLink: res.ManageLink,
		ExpiresAt:  client.TimeText(res.ExpiresAt),
		Views:      res.Views,
	}
	return nil, out, nil
}

// createRequestInput is the input schema of create_request.
type createRequestInput struct {
	TTL string `json:"ttl,omitempty" jsonschema:"how long the request stays open, as a Go duration such as 48h or whole days such as 7d (default: 7 days)"`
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
		ExpiresAt:   client.TimeText(res.ExpiresAt),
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
	if err := h.api.Respond(ctx, in.PublicLink, in.Text); err != nil {
		if errors.Is(err, client.ErrEmptyAnswer) {
			err = client.Usagef("the text argument is empty: pass the answer text")
		}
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
	st, err := h.api.Status(ctx, in.ManageLink)
	if err != nil {
		return nil, secretStatusOutput{}, fail(err)
	}
	out := secretStatusOutput{
		State:       st.State,
		ViewsLeft:   st.ViewsLeft,
		ViewsTotal:  st.ViewsTotal,
		CreatedAt:   client.TimeText(st.CreatedAt),
		ExpiresAt:   client.TimeText(st.ExpiresAt),
		FirstReadAt: client.TimeText(st.FirstReadAt),
		BurnedAt:    client.TimeText(st.BurnedAt),
	}
	return nil, out, nil
}

// burnSecretInput is the input schema of burn_secret.
type burnSecretInput struct {
	ManageLink string `json:"manage_link" jsonschema:"the manage link, /s/<id>/manage#1.<token>"`
}

// burnSecretOutput is the output schema of burn_secret.
type burnSecretOutput struct {
	Burned      bool `json:"burned" jsonschema:"true when the secret was burned"`
	AlreadyRead bool `json:"already_read" jsonschema:"true when the secret had already been read before it was burned"`
}

func (h *handler) burnSecret(ctx context.Context, _ *sdkmcp.CallToolRequest, in burnSecretInput) (*sdkmcp.CallToolResult, burnSecretOutput, error) {
	if err := h.api.Burn(ctx, in.ManageLink); err != nil {
		return nil, burnSecretOutput{}, fail(err)
	}
	st, err := h.api.Status(ctx, in.ManageLink)
	if err != nil {
		return nil, burnSecretOutput{}, fail(err)
	}
	return nil, burnSecretOutput{Burned: true, AlreadyRead: st.AlreadyRead()}, nil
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
	text, err := h.api.Answer(ctx, in.PrivateLink)
	if err != nil {
		return nil, readAnswerOutput{}, fail(err)
	}
	return nil, readAnswerOutput{Text: text}, nil
}
