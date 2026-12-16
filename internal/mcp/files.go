package mcp

import (
	"context"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crstian19/sealbox/internal/client"
)

// registerFileTools adds the two write-only local file tools. They exist only
// when the operator started the server with --files-dir, and no tool reads a
// local file.
func (h *handler) registerFileTools(srv *sdkmcp.Server) {
	addTool(srv, &sdkmcp.Tool{
		Name:        "save_answer",
		Title:       "Save an answer",
		Annotations: annotations("Save an answer", false, false, true),
		Description: "Open the answer of a request from its private link, write it to a new file " +
			"in the files directory and return only the path and byte count. Prefer it over " +
			"read_answer when the content should stay out of your context. This burns the " +
			"single view; name is relative inside the files directory and an existing file is " +
			"refused. If nobody has answered yet it answers not_found: poll politely, because " +
			"reads are rate limited per minute.",
	}, h.saveAnswer)
	addTool(srv, &sdkmcp.Tool{
		Name:        "save_secret",
		Title:       "Save a secret",
		Annotations: annotations("Save a secret", false, false, true),
		Description: "Open a secret link, write its text to a new file in the files directory " +
			"and return only the path and byte count. Use it instead of open_secret when the " +
			"content should stay out of your context. This burns a view; name is relative " +
			"inside the files directory and an existing file is refused before a view is spent.",
	}, h.saveSecret)
}

// saveOutput is the output of save_answer and save_secret: the path and byte
// count only, never content and never a hash of it.
type saveOutput struct {
	Path  string `json:"path" jsonschema:"absolute path of the new file inside the files directory"`
	Bytes int    `json:"bytes" jsonschema:"number of bytes written"`
}

// saveAnswerInput is the input schema of save_answer.
type saveAnswerInput struct {
	PrivateLink string `json:"private_link" jsonschema:"the private request link, /r/<id>/open#2.<M>"`
	Name        string `json:"name" jsonschema:"relative file name inside the files directory; the file must not exist yet"`
}

func (h *handler) saveAnswer(ctx context.Context, in saveAnswerInput) (saveOutput, error) {
	// Create the empty target first, so an existing or impossible name fails
	// before the single view is spent.
	draft, err := h.files.Create(in.Name)
	if err != nil {
		return saveOutput{}, client.Usagef("%v", err)
	}
	if err := draft.Reserve(); err != nil {
		return saveOutput{}, client.Errorf(client.CodeError, "cannot prepare the file %q: %v", draft.Path(), err)
	}
	text, err := h.api.Answer(ctx, in.PrivateLink)
	if err != nil {
		_ = draft.Abort()
		return saveOutput{}, err
	}
	n, err := draft.Commit(text)
	if err != nil {
		return saveOutput{}, client.Errorf(client.CodeError,
			"the answer was read and spent, but saving it to %q failed: %v", draft.Path(), err)
	}
	return saveOutput{Path: draft.Path(), Bytes: n}, nil
}

// saveSecretInput is the input schema of save_secret.
type saveSecretInput struct {
	Link     string `json:"link" jsonschema:"the secret link to open, /s/<id>#1.<key>"`
	Password string `json:"password,omitempty" jsonschema:"the password of the secret, when it has one"`
	Name     string `json:"name" jsonschema:"relative file name inside the files directory; the file must not exist yet"`
}

func (h *handler) saveSecret(ctx context.Context, in saveSecretInput) (saveOutput, error) {
	draft, err := h.files.Create(in.Name)
	if err != nil {
		return saveOutput{}, client.Usagef("%v", err)
	}
	if err := draft.Reserve(); err != nil {
		return saveOutput{}, client.Errorf(client.CodeError, "cannot prepare the file %q: %v", draft.Path(), err)
	}
	res, err := h.api.Open(ctx, client.OpenOptions{Link: in.Link, Password: passwordFunc(in.Password)})
	if err != nil {
		_ = draft.Abort()
		return saveOutput{}, mcpError(err)
	}
	n, err := draft.Commit(res.Text)
	if err != nil {
		return saveOutput{}, client.Errorf(client.CodeError,
			"the secret was read and spent, but saving it to %q failed: %v", draft.Path(), err)
	}
	return saveOutput{Path: draft.Path(), Bytes: n}, nil
}
