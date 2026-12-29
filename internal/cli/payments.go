package cli

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// paymentsConnectCmd asks for the Stripe key, so that it is in no shell
// history and on no screen.
func (a *app) paymentsConnectCmd() *cobra.Command {
	var name, existing, fromProject, fromSecret string
	cmd := &cobra.Command{
		Use:   "connect",
		Short: "Connect a Stripe account to sell through",
		Long: "Asks for a Stripe API key, keeps it on the box, encrypted, and makes the webhook endpoint in Stripe. Once is enough for every project on the box.\n\n" +
			"A key that starts with rk_test_ or sk_test_ connects the account's test mode beside it. A new key for the same account replaces the old one. " +
			"A second Stripe account needs a --name, which a project's config gives as payments.account.\n\n" +
			"The key can also come from a pipe, or from a project's secret with --from-project and --from-secret.",
		Example: "  tiffin payments connect\n  tiffin payments connect --name studio",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			body := map[string]any{}
			for k, v := range map[string]string{"name": name, "existing": existing, "fromProject": fromProject, "fromSecret": fromSecret} {
				if v != "" {
					body[k] = v
				}
			}
			if existing == "" && fromProject == "" {
				var raw []byte
				var err error
				if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
					fmt.Fprint(cmd.ErrOrStderr(), "Stripe API key (Stripe > Developers > API keys; it is not shown as you paste): ")
					raw, err = term.ReadPassword(fd)
					fmt.Fprintln(cmd.ErrOrStderr())
				} else {
					raw, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 4096))
				}
				if err != nil {
					return err
				}
				key := strings.TrimSpace(string(raw))
				if key == "" {
					return &exitError{ExitInvalid, "no key given"}
				}
				body["key"] = key
			}
			return a.call(cmd.Context(), http.MethodPost, "/v1/payments/accounts", nil, body)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "what to call the account (needed for a second one)")
	cmd.Flags().StringVar(&existing, "existing", "", "sell through this shared Stripe webhook source, which has its key already")
	cmd.Flags().StringVar(&fromProject, "from-project", "", "copy the key from this project's secret, inside the box")
	cmd.Flags().StringVar(&fromSecret, "from-secret", "", "the secret's name in --from-project")
	return cmd
}
