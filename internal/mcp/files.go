package mcp

import (
	"context"
	"errors"
	"unicode/utf8"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crstian19/sealbox/internal/client"
)

// registerFileTools adds the local file tools. They exist only when the
// operator started the server with --files-dir.
func (h *handler) registerFileTools(srv *sdkmcp.Server) {
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "save_answer",
		Title:       "Save an answer",
		Annotations: annotations("Save an answer", false, false, true),
		Description: "Open the answer of a request from its private link, write it to a new file " +
			"in the files directory and return only the path and byte count. This burns the " +
			"single view and never puts the content in your context. If nobody has answered yet " +
			"it answers not_found: poll politely, because reads are rate limited per minute.",
	}, h.saveAnswer)
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "save_secret",
		Title:       "Save a secret",
		Annotations: annotations("Save a secret", false, false, true),
		Description: "Open a secret link, write its text to a new file in the files directory " +
			"and return only the path and byte count. This burns a view and never puts the " +
			"content in your context.",
	}, h.saveSecret)
	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "share_file",
		Title:       "Share a file",
		Annotations: annotations("Share a file", false, false, false),
		Description: "Seal the text content of a file in the files directory and return a " +
			"one-time link for the human, without showing the content to you. The file must " +
			"be UTF-8 text within the server text limit.",
	}, h.shareFile)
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

func (h *handler) saveAnswer(ctx context.Context, _ *sdkmcp.CallToolRequest, in saveAnswerInput) (*sdkmcp.CallToolResult, saveOutput, error) {
	// Create the empty target first, so an existing or impossible name fails
	// before the single view is spent.
	draft, err := h.files.Create(in.Name)
	if err != nil {
		return nil, saveOutput{}, fail(client.Usagef("%v", err))
	}
	if err := draft.Reserve(); err != nil {
		return nil, saveOutput{}, fail(client.Errorf(client.CodeError, "cannot prepare the file %q: %v", draft.Path(), err))
	}
	text, err := h.api.Answer(ctx, in.PrivateLink)
	if err != nil {
		_ = draft.Abort()
		return nil, saveOutput{}, fail(err)
	}
	n, err := draft.Commit(text)
	if err != nil {
		return nil, saveOutput{}, fail(client.Errorf(client.CodeError,
			"the answer was read and spent, but saving it to %q failed: %v", draft.Path(), err))
	}
	return nil, saveOutput{Path: draft.Path(), Bytes: n}, nil
}

// saveSecretInput is the input schema of save_secret.
type saveSecretInput struct {
	Link     string `json:"link" jsonschema:"the secret link to open, /s/<id>#1.<key>"`
	Password string `json:"password,omitempty" jsonschema:"the password of the secret, when it has one"`
	Name     string `json:"name" jsonschema:"relative file name inside the files directory; the file must not exist yet"`
}

func (h *handler) saveSecret(ctx context.Context, _ *sdkmcp.CallToolRequest, in saveSecretInput) (*sdkmcp.CallToolResult, saveOutput, error) {
	draft, err := h.files.Create(in.Name)
	if err != nil {
		return nil, saveOutput{}, fail(client.Usagef("%v", err))
	}
	if err := draft.Reserve(); err != nil {
		return nil, saveOutput{}, fail(client.Errorf(client.CodeError, "cannot prepare the file %q: %v", draft.Path(), err))
	}
	res, err := h.api.Open(ctx, client.OpenOptions{Link: in.Link, Password: passwordFunc(in.Password)})
	if err != nil {
		_ = draft.Abort()
		return nil, saveOutput{}, fail(err)
	}
	n, err := draft.Commit(res.Text)
	if err != nil {
		return nil, saveOutput{}, fail(client.Errorf(client.CodeError,
			"the secret was read and spent, but saving it to %q failed: %v", draft.Path(), err))
	}
	return nil, saveOutput{Path: draft.Path(), Bytes: n}, nil
}

// shareFileInput is the input schema of share_file.
type shareFileInput struct {
	Name     string `json:"name" jsonschema:"relative file name inside the files directory whose UTF-8 text is sealed"`
	Views    int    `json:"views,omitempty" jsonschema:"how many times the link can be opened (default: the server default, 1)"`
	Expiry   string `json:"expiry,omitempty" jsonschema:"how long the link stays valid, as a Go duration such as 24h or whole days such as 7d (default: the server default)"`
	Password string `json:"password,omitempty" jsonschema:"optional password the human will have to type to open it; tell the human out of band, never in the same channel as the link"`
}

func (h *handler) shareFile(ctx context.Context, _ *sdkmcp.CallToolRequest, in shareFileInput) (*sdkmcp.CallToolResult, shareOutput, error) {
	expiry, err := duration("expiry", in.Expiry)
	if err != nil {
		return nil, shareOutput{}, fail(err)
	}
	data, err := h.files.ReadText(in.Name)
	if err != nil {
		return nil, shareOutput{}, fail(client.Usagef("%v", err))
	}
	if !utf8.Valid(data) {
		return nil, shareOutput{}, fail(client.Usagef(
			"the file %q is not valid UTF-8 text: share_file only seals text", in.Name))
	}
	res, err := h.api.Share(ctx, client.ShareOptions{
		Text:     string(data),
		Views:    in.Views,
		Expiry:   expiry,
		Protect:  in.Password != "",
		Password: passwordFunc(in.Password),
		Manage:   true,
	})
	if err != nil {
		if errors.Is(err, client.ErrEmptySecret) {
			err = client.Usagef("the file %q is empty: share_file needs secret text", in.Name)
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
