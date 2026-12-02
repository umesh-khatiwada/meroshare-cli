package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"meroshare-cli/internal/meroshare"
	"meroshare-cli/internal/session"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// EnvPassword supplies the login password non-interactively.
const EnvPassword = "MEROSHARE_PASSWORD" //nolint:gosec // env var name, not a credential

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Log in to MeroShare and save the session",
	Long: `Log in to MeroShare. The password is read from $MEROSHARE_PASSWORD or,
if unset, prompted for without echo. Passwords are never accepted as flags.`,
	Example: `  meroshare-cli login --dp 13700 --username 00000000
  MEROSHARE_PASSWORD=... meroshare-cli login --client-id 174 -u 00000000`,
	Args: cobra.NoArgs,
	RunE: runLogin,
}

var logoutCmd = &cobra.Command{
	Use:     "logout",
	Short:   "Log out and delete the saved session",
	Example: "  meroshare-cli logout",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		serverErr := c.Logout(cmd.Context())
		if err := session.Delete(); err != nil {
			return err
		}
		if serverErr != nil {
			fmt.Fprintln(cmd.ErrOrStderr(), "warning: local session removed, but server logout failed:", serverErr)
			return nil
		}
		fmt.Fprintln(cmd.ErrOrStderr(), "Logged out.")
		return nil
	},
}

var whoamiCmd = &cobra.Command{
	Use:     "whoami",
	Short:   "Show the logged-in user's profile",
	Example: "  meroshare-cli whoami\n  meroshare-cli whoami --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		d, err := c.OwnDetail(cmd.Context())
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), d)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		for _, row := range [][2]string{
			{"Name", d.Name}, {"Username", d.Username}, {"BOID", d.BOID}, {"Demat", d.Demat},
			{"Client code", d.ClientCode}, {"Email", d.Email}, {"Contact", d.Contact},
			{"Demat expiry", d.DematExpiry}, {"Password expiry", d.PasswordExpiry},
		} {
			if row[1] != "" {
				fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1])
			}
		}
		return tw.Flush()
	},
}

func init() {
	loginCmd.Flags().String("dp", "", "DP code (e.g. 13700) or unique part of its name")
	loginCmd.Flags().Int("client-id", 0, "DP internal client id (skips DP lookup)")
	loginCmd.Flags().StringP("username", "u", "", "MeroShare username")
	loginCmd.MarkFlagsMutuallyExclusive("dp", "client-id")
	loginCmd.MarkFlagsOneRequired("dp", "client-id")
	_ = loginCmd.MarkFlagRequired("username")
	whoamiCmd.Flags().Bool("json", false, "output JSON")
	rootCmd.AddCommand(loginCmd, logoutCmd, whoamiCmd)
}

func runLogin(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	username, _ := cmd.Flags().GetString("username")
	clientID, _ := cmd.Flags().GetInt("client-id")
	dp, _ := cmd.Flags().GetString("dp")
	c := newClient()

	if cmd.Flags().Changed("client-id") && clientID <= 0 {
		return errors.New("--client-id must be a positive DP id; see `meroshare-cli dp list`")
	}
	if clientID == 0 {
		caps, err := c.Capitals(ctx)
		if err != nil {
			return err
		}
		capital, err := meroshare.ResolveCapital(caps, dp)
		if err != nil {
			return err
		}
		clientID = capital.ID
		fmt.Fprintf(cmd.ErrOrStderr(), "DP: %s (%s)\n", capital.Name, capital.Code)
	}

	password, err := readPassword(cmd.InOrStdin(), cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if _, err := c.Login(ctx, clientID, username, password); err != nil {
		return err
	}
	if err := session.Save(&session.Session{
		Token: c.Token, Username: username, ClientID: clientID, CreatedAt: time.Now().UTC(),
	}); err != nil {
		return err
	}
	fmt.Fprintln(cmd.ErrOrStderr(), "Login successful.")
	return nil
}

// readPassword prefers $MEROSHARE_PASSWORD, then a hidden prompt on a terminal.
func readPassword(in io.Reader, prompt io.Writer) (string, error) {
	return readSecret(in, prompt, EnvPassword, "Password")
}

// readSecret reads a secret from env, else a hidden prompt when stdin is a terminal.
func readSecret(in io.Reader, prompt io.Writer, env, label string) (string, error) {
	if v := os.Getenv(env); v != "" {
		return v, nil
	}
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", fmt.Errorf("no %s: set %s or run in an interactive terminal", strings.ToLower(label), env)
	}
	fmt.Fprintf(prompt, "%s: ", label)
	b, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(prompt)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", strings.ToLower(label), err)
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", fmt.Errorf("%s is required", strings.ToLower(label))
	}
	return v, nil
}
