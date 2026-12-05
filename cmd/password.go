package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"meroshare-cli/internal/account"
	"meroshare-cli/internal/meroshare"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// EnvNewPassword supplies the new password for `password change` non-interactively.
const EnvNewPassword = "MEROSHARE_NEW_PASSWORD" //nolint:gosec // env var name, not a credential

var passwordCmd = &cobra.Command{
	Use:     "password",
	Short:   "Show the password policy or change your MeroShare password",
	Example: "  meroshare-cli password policy\n  meroshare-cli password change --generate",
}

var passwordPolicyCmd = &cobra.Command{
	Use:     "policy",
	Short:   "Show the password rules MeroShare enforces",
	Example: "  meroshare-cli password policy\n  meroshare-cli password policy --json",
	Args:    cobra.NoArgs,
	RunE:    runPasswordPolicy,
}

var passwordChangeCmd = &cobra.Command{
	Use:   "change",
	Short: "Change your MeroShare login password",
	Long: `Change the MeroShare login password of the logged-in user.

The current password comes from $MEROSHARE_PASSWORD or a hidden prompt. The new
password comes from $MEROSHARE_NEW_PASSWORD, a hidden prompt (asked twice), or
--generate, which creates a random policy-compliant password.

When the new password was not typed by you (--generate or the env var), it is
first written to an owner-only (0600) file in the config directory, or to
--save-to, BEFORE the change is sent; only the file path is printed. That file
is never deleted by this tool: move the password into your password manager
and delete the file yourself.

The change is sent once and never retried. If the result is unknown (network
error, timeout), do not run it again: check the password expiry date with
` + "`meroshare-cli whoami`" + ` or try logging in with the new password.

Remember to update every stored copy of the password ($MEROSHARE_PASSWORD,
secret managers, the MCP server env) after a successful change.`,
	Example: `  meroshare-cli password change
  meroshare-cli password change --generate
  meroshare-cli password change --generate --save-to ~/new-meroshare-password --yes --json`,
	Args: cobra.NoArgs,
	RunE: runPasswordChange,
}

func init() {
	passwordPolicyCmd.Flags().Bool("json", false, "output JSON")
	f := passwordChangeCmd.Flags()
	f.Bool("generate", false, "generate a random policy-compliant password (saved to a 0600 file, never printed)")
	f.String("save-to", "", "file to write the new password to (0600) before the change is sent; must not exist")
	f.Bool("yes", false, "skip the typed confirmation (required when not on a terminal)")
	f.Bool("json", false, "output JSON")
	passwordCmd.AddCommand(passwordPolicyCmd, passwordChangeCmd)
	rootCmd.AddCommand(passwordCmd)
}

// acctPolicyView is the --json shape of one password rule.
type acctPolicyView struct {
	Label      string `json:"label"`
	Rule       string `json:"rule"`
	Value      int    `json:"value"`
	LengthType string `json:"lengthType,omitempty"`
	Regex      string `json:"regex,omitempty"`
	Text       string `json:"text"`
}

func runPasswordPolicy(cmd *cobra.Command, _ []string) error {
	c, _, err := authedClient()
	if err != nil {
		return err
	}
	pol, err := c.PasswordPolicy(cmd.Context())
	if err != nil {
		return sessionErr(err)
	}
	views := make([]acctPolicyView, 0, len(pol))
	for _, p := range pol {
		if p.IntValue() == 0 {
			continue
		}
		views = append(views, acctPolicyView{
			Label: p.Label, Rule: p.Desc, Value: p.IntValue(), LengthType: p.LengthType,
			Regex: p.RegularExpression, Text: p.Text(),
		})
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return writeJSON(cmd.OutOrStdout(), views)
	}
	if len(views) == 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), "No password rules returned.")
		return nil
	}
	for _, v := range views {
		fmt.Fprintln(cmd.OutOrStdout(), "- "+v.Text)
	}
	return nil
}

// passwordChangeResult is the --json output of `password change`.
type passwordChangeResult struct {
	Status             string `json:"status"`
	Message            string `json:"message"`
	SavedTo            string `json:"savedTo,omitempty"`
	PasswordExpiryDate string `json:"passwordExpiryDate,omitempty"`
}

func runPasswordChange(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	in, errOut := cmd.InOrStdin(), cmd.ErrOrStderr()
	generate, _ := cmd.Flags().GetBool("generate")
	saveTo, _ := cmd.Flags().GetString("save-to")
	yes, _ := cmd.Flags().GetBool("yes")
	asJSON, _ := cmd.Flags().GetBool("json")

	if generate && os.Getenv(EnvNewPassword) != "" {
		return fmt.Errorf("--generate cannot be combined with %s; unset one of them", EnvNewPassword)
	}
	c, sess, err := authedClient()
	if err != nil {
		return err
	}
	if !yes && !acctIsTerminal(in) {
		return errors.New("confirmation needs an interactive terminal; re-run with --yes")
	}

	policies, err := c.PasswordPolicy(ctx)
	if errors.Is(err, meroshare.ErrUnauthorized) {
		return sessionErr(err)
	}
	if err != nil || len(policies) == 0 {
		fmt.Fprintln(errOut, "warning: could not fetch the password policy; checking against the known policy (4-15 characters, at least 3 lowercase)")
		policies = account.KnownPolicy
	}

	oldPW, err := readSecret(in, errOut, EnvPassword, "Current password")
	if err != nil {
		return err
	}
	var newPW string
	humanTyped := false
	switch {
	case generate:
		if newPW, err = account.GeneratePassword(policies); err != nil {
			return err
		}
	case os.Getenv(EnvNewPassword) != "":
		newPW = os.Getenv(EnvNewPassword)
	default:
		if newPW, err = acctPromptNewSecret(in, errOut, "New password", EnvNewPassword); err != nil {
			return err
		}
		humanTyped = true
	}
	if err := account.ValidatePassword(newPW, policies); err != nil {
		return err
	}

	if saveTo == "" && !humanTyped {
		dir, err := account.PendingDir()
		if err != nil {
			return err
		}
		saveTo = account.PendingPasswordPath(dir, time.Now())
	}
	if saveTo != "" {
		if _, err := os.Lstat(saveTo); err == nil {
			return fmt.Errorf("%s already exists; choose another --save-to path", saveTo)
		}
		fmt.Fprintf(errOut, "The new password will be written to %s (mode 0600) before the change is sent.\n", saveTo)
	}

	if !yes {
		want := strings.TrimSpace(sess.Username)
		if want == "" {
			want = "CHANGE"
		}
		if err := acctConfirmTyped(in, errOut, fmt.Sprintf("Type %s to change the MeroShare password (anything else cancels): ", want), want); err != nil {
			return err
		}
	}

	res, err := account.ChangePassword(ctx, c, account.PasswordChange{Old: oldPW, New: newPW, Policies: policies, SaveTo: saveTo})
	if err != nil {
		return sessionErr(err)
	}
	out := passwordChangeResult{Status: res.Status, Message: res.Message, SavedTo: res.SavedTo}
	if res.Status == account.StatusChanged {
		if d, err := c.OwnDetail(ctx); err == nil {
			out.PasswordExpiryDate = d.PasswordExpiry
		}
	}
	if asJSON {
		if err := writeJSON(cmd.OutOrStdout(), out); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(errOut, out.Message)
	}
	if res.Status != account.StatusChanged {
		return errors.New("password change result unknown; do not retry")
	}
	if !asJSON && out.PasswordExpiryDate != "" {
		fmt.Fprintln(errOut, "New password expires:", out.PasswordExpiryDate)
	}
	if out.SavedTo != "" {
		fmt.Fprintf(errOut, "The new password is in %s. Move it to your password manager, then delete the file.\n", out.SavedTo)
	}
	fmt.Fprintf(errOut, "Update every stored copy of the password (%s, secret managers, the MCP server env). If later commands fail, run `meroshare-cli login` with the new password.\n", EnvPassword)
	return nil
}

// acctIsTerminal reports whether in is an interactive terminal.
func acctIsTerminal(in io.Reader) bool {
	f, ok := in.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// acctPromptNewSecret asks twice for a new secret without echo and checks both match.
func acctPromptNewSecret(in io.Reader, prompt io.Writer, label, env string) (string, error) {
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", fmt.Errorf("no %s: set %s or run in an interactive terminal", strings.ToLower(label), env)
	}
	read := func(l string) (string, error) {
		fmt.Fprintf(prompt, "%s: ", l)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(prompt)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", strings.ToLower(label), err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	first, err := read(label)
	if err != nil {
		return "", err
	}
	if first == "" {
		return "", fmt.Errorf("%s is required", strings.ToLower(label))
	}
	second, err := read("Confirm " + strings.ToLower(label))
	if err != nil {
		return "", err
	}
	if first != second {
		return "", fmt.Errorf("the two %ss do not match; nothing was changed", strings.ToLower(label))
	}
	return first, nil
}

// acctConfirmTyped asks the user to type want on the terminal; anything else cancels.
func acctConfirmTyped(in io.Reader, prompt io.Writer, question, want string) error {
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return errors.New("confirmation needs an interactive terminal; re-run with --yes")
	}
	fmt.Fprint(prompt, question)
	// Read byte by byte so nothing meant for a later prompt is buffered away.
	var sb strings.Builder
	buf := make([]byte, 1)
	for {
		n, err := f.Read(buf)
		if n == 1 && buf[0] != '\n' {
			sb.WriteByte(buf[0])
		}
		if (n == 1 && buf[0] == '\n') || errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read confirmation: %w", err)
		}
	}
	if !strings.EqualFold(strings.TrimSpace(sb.String()), want) {
		return errors.New("cancelled; nothing was changed")
	}
	return nil
}

// acctPrintRows prints non-empty label/value pairs as an aligned table.
func acctPrintRows(w io.Writer, rows [][2]string) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		if row[1] != "" {
			fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1])
		}
	}
	return tw.Flush()
}
