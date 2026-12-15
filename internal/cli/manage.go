package cli

import (
	"strconv"

	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/client"
)

// statusJSON is the result object of `status --json`; the manage link never
// returns the content, only the receipt of the secret.
type statusJSON struct {
	State       string `json:"state"`
	ViewsLeft   int    `json:"views_left"`
	ViewsTotal  int    `json:"views_total"`
	CreatedAt   string `json:"created_at"`
	ExpiresAt   string `json:"expires_at"`
	FirstReadAt string `json:"first_read_at,omitempty"`
	BurnedAt    string `json:"burned_at,omitempty"`
}

// burnJSON is the result object of `burn --json`.
type burnJSON struct {
	Burned bool `json:"burned"`
	// AlreadyRead is left out when the server could not tell after the burn.
	AlreadyRead *bool `json:"already_read,omitempty"`
}

// statusCmd reads the receipt of a secret with its manage link (§3.7).
func (a *app) statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status <manage link>",
		Short: "Read the status of a secret from its manage link",
		Long: `status reads the receipt of a secret from its manage link: state (pending,
ready, read, burned or expired), views left and total, and timestamps. It
never returns the content, and a link that points at another server is
refused. The server answers the uniform not found for an unknown id, a wrong
token or an expired receipt.`,
		Example: `  sealbox-cli status "https://sealbox.example/s/<id>/manage#1.<token>"
  sealbox-cli status --json "https://sealbox.example/s/<id>/manage#1.<token>"`,
		Args: usageArgs(linkArg("status")),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.status(cmd, args[0])
		},
	}
}

// status runs the receipt query of the manage link.
func (a *app) status(cmd *cobra.Command, raw string) error {
	origin, err := client.LinkOrigin(raw)
	if err != nil {
		return err
	}
	svc, err := a.service(origin)
	if err != nil {
		return err
	}
	st, err := svc.Status(cmd.Context(), raw)
	if err != nil {
		return err
	}
	out := statusJSON{
		State:       st.State,
		ViewsLeft:   st.ViewsLeft,
		ViewsTotal:  st.ViewsTotal,
		CreatedAt:   client.TimeText(st.CreatedAt),
		ExpiresAt:   client.TimeText(st.ExpiresAt),
		FirstReadAt: client.TimeText(st.FirstReadAt),
		BurnedAt:    client.TimeText(st.BurnedAt),
	}
	return a.result(cmd, out, func() error {
		text := []string{
			"state: " + out.State,
			"views_left: " + strconv.Itoa(out.ViewsLeft),
			"views_total: " + strconv.Itoa(out.ViewsTotal),
			"created_at: " + out.CreatedAt,
			"expires_at: " + out.ExpiresAt,
		}
		if out.FirstReadAt != "" {
			text = append(text, "first_read_at: "+out.FirstReadAt)
		}
		if out.BurnedAt != "" {
			text = append(text, "burned_at: "+out.BurnedAt)
		}
		return lines(cmd.OutOrStdout(), text...)
	})
}

// burnCmd burns a secret with its manage link (§3.7).
func (a *app) burnCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "burn <manage link>",
		Short: "Burn a secret with its manage link",
		Long: `burn deletes a secret early with its manage link: the record, its grants and
its tombstone are deleted at once, so it can no longer be opened. The receipt
keeps the burned state until the original expiry. A link that points at
another server is refused, and the server answers the uniform not found for an
unknown id, a wrong token or an expired receipt.`,
		Example: `  sealbox-cli burn "https://sealbox.example/s/<id>/manage#1.<token>"
  sealbox-cli burn --json "https://sealbox.example/s/<id>/manage#1.<token>"`,
		Args: usageArgs(linkArg("burn")),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.burn(cmd, args[0])
		},
	}
}

// burn runs the burn of the manage link.
func (a *app) burn(cmd *cobra.Command, raw string) error {
	origin, err := client.LinkOrigin(raw)
	if err != nil {
		return err
	}
	svc, err := a.service(origin)
	if err != nil {
		return err
	}
	res, err := svc.Burn(cmd.Context(), raw)
	if err != nil {
		return err
	}
	out := burnJSON{Burned: true, AlreadyRead: res.AlreadyRead}
	return a.result(cmd, out, func() error {
		if err := line(cmd.ErrOrStderr(), "Secret burned."); err != nil {
			return err
		}
		switch {
		case out.AlreadyRead == nil:
			return line(cmd.ErrOrStderr(), "Warning: could not check whether it had been read before: run status with the same link.")
		case *out.AlreadyRead:
			return line(cmd.ErrOrStderr(), "Warning: the secret had already been read before it was burned.")
		}
		return nil
	})
}
