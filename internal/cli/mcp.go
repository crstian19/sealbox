package cli

import (
	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/mcp"
)

// mcpCmd runs the Model Context Protocol server over stdio, so a model can use
// sealbox as a tool set instead of a shell.
func (a *app) mcpCmd() *cobra.Command {
	var allowRead bool
	var filesDir string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run a Model Context Protocol server on stdio, for an AI agent",
		Long: `mcp speaks the Model Context Protocol on stdin and stdout, so an MCP client (a
coding agent or a desktop assistant) can call sealbox as tools:

  share_secret      seal text already in your context and return its links
  create_request    create a request-a-secret link pair for a person who holds it
  respond_request   answer a public request link
  secret_status     read the status of a secret from its manage link
  burn_secret       burn a secret with its manage link

share_secret only seals text already in the model's context; when a person
holds the secret use create_request, and when it is in a file use
sealbox-cli share --text-file. Every tool advertises its title and annotations
(read-only, idempotent, destructive, open world), so a client can show and gate
them. Expiry and ttl accept a Go duration such as 24h or 48h, or whole days such
as 3d or 7d.

The server URL is fixed for the session: it comes from --server or
` + "SEALBOX_SERVER" + `, and a link that names another host is refused. The protocol
owns stdout, so --json does not apply and nothing else may be printed there.

Two more tools put secret content into the model's context and the provider's
logs, so they are off by default:

  open_secret       open a secret link and return its text (burns a view)
  read_answer       open the answer of a request (burns its single view)

Enable them with --allow-read, only when the human who runs the client wants
the model to be able to read secrets.

Two local file tools are off by default and appear only with --files-dir DIR:

  save_answer       open an answer and write it to DIR/<name>, returning path and bytes
  save_secret       open a secret and write it to DIR/<name>, returning path and bytes

DIR must be a dedicated, private directory that holds only saved secrets, never
your home directory or a repository. It must exist and must not be writable by
group or others (chmod 700 DIR). All writes are confined to DIR; absolute
names, ".." and symlinks that leave DIR are refused. Sealbox's tools cannot read
saved files back, but a shell or another file tool can: delete a saved file when
you are done. To share the text of a file you already have, use
` + "sealbox-cli share --text-file FILE" + `.`,
		Example: `  sealbox-cli mcp --server https://sealbox.example
  sealbox-cli mcp --server https://sealbox.example --allow-read
  sealbox-cli mcp --server https://sealbox.example --files-dir /run/user/1000/sealbox-files`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The server is fixed for the session: no link origin fallback here,
			// because a link is exactly what must not choose the server.
			svc, err := a.service("")
			if err != nil {
				return err
			}
			return mcp.Run(cmd.Context(), mcp.Config{
				Client:    svc,
				AllowRead: allowRead,
				FilesDir:  filesDir,
				Version:   a.version,
			})
		},
	}
	cmd.Flags().BoolVar(&allowRead, "allow-read", false,
		"also expose open_secret and read_answer, which put secret content in the model's context")
	cmd.Flags().StringVar(&filesDir, "files-dir", "",
		"enable the write-only save_answer and save_secret tools inside DIR (a dedicated directory, mode 700, never a home or a repository)")
	return cmd
}
