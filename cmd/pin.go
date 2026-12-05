package cmd

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"meroshare-cli/internal/account"

	"github.com/spf13/cobra"
)

// EnvNewTxnPIN supplies the new transaction PIN for `pin change` non-interactively.
const EnvNewTxnPIN = "MEROSHARE_NEW_TXN_PIN" //nolint:gosec // env var name, not a credential

var pinCmd = &cobra.Command{
	Use:     "pin",
	Short:   "Manage your MeroShare transaction PIN",
	Example: "  meroshare-cli pin change",
}

var pinChangeCmd = &cobra.Command{
	Use:   "change",
	Short: "Change the 4-digit transaction PIN used to apply for issues",
	Long: `Change the 4-digit transaction PIN. The current PIN comes from
$MEROSHARE_TXN_PIN or a hidden prompt; the new PIN from $MEROSHARE_NEW_TXN_PIN or
a hidden prompt (asked twice). PINs are never accepted as flags.

The change is sent once and never retried. Afterwards, update every stored
copy of the PIN ($MEROSHARE_TXN_PIN, secret managers, the MCP server env).`,
	Example: `  meroshare-cli pin change
  MEROSHARE_TXN_PIN=... MEROSHARE_NEW_TXN_PIN=... meroshare-cli pin change --yes --json`,
	Args: cobra.NoArgs,
	RunE: runPINChange,
}

func init() {
	pinChangeCmd.Flags().Bool("yes", false, "skip the typed confirmation (required when not on a terminal)")
	pinChangeCmd.Flags().Bool("json", false, "output JSON")
	pinCmd.AddCommand(pinChangeCmd)
	rootCmd.AddCommand(pinCmd)
}

func runPINChange(cmd *cobra.Command, _ []string) error {
	in, errOut := cmd.InOrStdin(), cmd.ErrOrStderr()
	yes, _ := cmd.Flags().GetBool("yes")
	asJSON, _ := cmd.Flags().GetBool("json")

	c, sess, err := authedClient()
	if err != nil {
		return err
	}
	if !yes && !acctIsTerminal(in) {
		return errors.New("confirmation needs an interactive terminal; re-run with --yes")
	}
	oldPIN, err := readSecret(in, errOut, EnvTxnPIN, "Current transaction PIN")
	if err != nil {
		return err
	}
	if err := account.ValidatePIN(oldPIN); err != nil {
		return fmt.Errorf("current PIN: %w", err)
	}
	newPIN := os.Getenv(EnvNewTxnPIN)
	if newPIN == "" {
		if newPIN, err = acctPromptNewSecret(in, errOut, "New transaction PIN", EnvNewTxnPIN); err != nil {
			return err
		}
	}
	if err := account.ValidatePIN(newPIN); err != nil {
		return fmt.Errorf("new PIN: %w", err)
	}
	if !yes {
		want := strings.TrimSpace(sess.Username)
		if want == "" {
			want = "CHANGE"
		}
		if err := acctConfirmTyped(in, errOut, fmt.Sprintf("Type %s to change the transaction PIN (anything else cancels): ", want), want); err != nil {
			return err
		}
	}

	res, err := account.ChangePIN(cmd.Context(), c, oldPIN, newPIN)
	if err != nil {
		return sessionErr(err)
	}
	if asJSON {
		if err := writeJSON(cmd.OutOrStdout(), res); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(errOut, res.Message)
	}
	if res.Status != account.StatusChanged {
		return errors.New("PIN change result unknown; do not retry")
	}
	fmt.Fprintf(errOut, "Update every stored copy of the PIN (%s, secret managers, the MCP server env).\n", EnvTxnPIN)
	return nil
}
