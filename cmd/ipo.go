package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"meroshare-cli/internal/ipo"
	"meroshare-cli/internal/meroshare"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// Environment variables for the bank's block-amount secrets.
const (
	EnvCRN    = "MEROSHARE_CRN"
	EnvTxnPIN = "MEROSHARE_TXN_PIN" //nolint:gosec // env var name, not a credential
)

var ipoCmd = &cobra.Command{
	Use:     "ipo",
	Short:   "Open issues, applications and IPO apply",
	Example: "  meroshare-cli ipo list\n  meroshare-cli ipo status\n  meroshare-cli ipo apply EXAMPLE --kitta 10\n  meroshare-cli ipo reapply EXAMPLE --json",
}

var ipoListCmd = &cobra.Command{
	Use:     "list",
	Short:   "List issues currently open to you",
	Example: "  meroshare-cli ipo list\n  meroshare-cli ipo list --json\n  meroshare-cli ipo list --all   # every current issue, incl. ones you cannot apply for",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		all, _ := cmd.Flags().GetBool("all")
		var issues []meroshare.Issue
		if all {
			issues, err = c.CurrentIssues(cmd.Context())
		} else {
			issues, err = c.OpenIssues(cmd.Context())
		}
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), issues)
		}
		if len(issues) == 0 {
			fmt.Fprintln(cmd.ErrOrStderr(), "No open issues.")
			return nil
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "SHARE ID\tSCRIP\tTYPE\tFOR\tCLOSES\tAPPLIED\tCOMPANY")
		for _, i := range issues {
			applied := "no"
			if i.Action != "" {
				applied = i.Action
			}
			fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", i.CompanyShareID, i.Scrip, i.ShareType, i.SubGroup, i.CloseDate, applied, i.CompanyName)
		}
		return tw.Flush()
	},
}

var ipoStatusCmd = &cobra.Command{
	Use:   "status [scrip]",
	Short: "Show your application history, or allotment detail for one scrip",
	Example: `  meroshare-cli ipo status
  meroshare-cli ipo status EXAMPLE
  meroshare-cli ipo status EXAMPLE --json`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		apps, err := c.Applications(ctx)
		if err != nil {
			return sessionErr(meroshare.HintSessionError(err))
		}
		asJSON, _ := cmd.Flags().GetBool("json")
		if len(args) == 0 {
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), apps)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "SCRIP\tTYPE\tSTATUS\tCOMPANY")
			for _, a := range apps {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.Scrip, a.ShareType, a.Status, a.CompanyName)
			}
			return tw.Flush()
		}
		var details []*meroshare.ApplicationDetail
		for _, a := range apps {
			if strings.EqualFold(a.Scrip, args[0]) {
				d, err := c.ApplicationDetail(ctx, a.ApplicantFormID)
				if err != nil {
					return sessionErr(meroshare.HintSessionError(err))
				}
				details = append(details, d)
			}
		}
		if len(details) == 0 {
			return fmt.Errorf("no application found for %q", args[0])
		}
		if asJSON {
			return writeJSON(cmd.OutOrStdout(), details)
		}
		return printDetails(cmd.OutOrStdout(), details)
	},
}

var ipoApplyCmd = &cobra.Command{
	Use:   "apply <scrip>",
	Short: "Apply for an open issue (blocks money in your bank account)",
	Long: `Apply for an open IPO/FPO. Shows a preview, then asks you to type the scrip to
confirm. CRN and transaction PIN are read from $MEROSHARE_CRN and
$MEROSHARE_TXN_PIN or prompted for without echo; they are never flags.

--json without --yes is a dry run: it prints the preview and applies nothing.
The application is sent exactly once and never retried. If the result is
unknown, do not apply again; check "meroshare-cli ipo status <scrip>".`,
	Example: `  meroshare-cli ipo apply EXAMPLE --kitta 10
  meroshare-cli ipo apply EXAMPLE --kitta 10 --bank 2301 --account 1234
  meroshare-cli ipo apply EXAMPLE --kitta 10 --json          # dry run
  meroshare-cli ipo apply --share-id 803 --kitta 10 --yes    # no prompt`,
	Args: cobra.MaximumNArgs(1),
	RunE: runIPOApply,
}

func init() {
	ipoListCmd.Flags().Bool("json", false, "output JSON")
	ipoListCmd.Flags().Bool("all", false, "list all current issues, including ones not applicable to you")
	ipoStatusCmd.Flags().Bool("json", false, "output JSON")
	f := ipoApplyCmd.Flags()
	f.Int("kitta", 0, "number of units to apply for")
	f.Int("share-id", 0, "company share id (when a scrip has several open issues)")
	f.String("bank", "", "bank code, id or name (optional if only one bank is linked)")
	f.String("account", "", "last 4 digits of the bank account (if the bank has several)")
	f.Bool("yes", false, "skip the typed confirmation")
	f.Bool("json", false, "output JSON (without --yes: dry-run preview only)")
	_ = ipoApplyCmd.MarkFlagRequired("kitta")
	ipoCmd.AddCommand(ipoListCmd, ipoStatusCmd, ipoApplyCmd)
	rootCmd.AddCommand(ipoCmd)
}

func runIPOApply(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	f := cmd.Flags()
	kitta, _ := f.GetInt("kitta")
	shareID, _ := f.GetInt("share-id")
	bank, _ := f.GetString("bank")
	account, _ := f.GetString("account")
	yes, _ := f.GetBool("yes")
	asJSON, _ := f.GetBool("json")
	scrip := ""
	if len(args) == 1 {
		scrip = args[0]
	}
	if scrip == "" && shareID == 0 {
		return errors.New("give a scrip or --share-id")
	}

	c, _, err := authedClient()
	if err != nil {
		return err
	}
	p, err := ipo.Prepare(ctx, c, ipo.Options{Scrip: scrip, CompanyShareID: shareID, Kitta: kitta, Bank: bank, AccountLast4: account})
	if err != nil {
		return sessionErr(err)
	}

	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	if asJSON && !yes {
		fmt.Fprintln(errOut, "Dry run: nothing was applied. Re-run with --yes to apply.")
		return writeJSON(out, p)
	}
	if !asJSON {
		printPreview(out, p)
	}
	if !yes {
		if err := confirmScrip(cmd.InOrStdin(), errOut, p.Scrip); err != nil {
			return err
		}
	}

	crn, err := readSecret(cmd.InOrStdin(), errOut, EnvCRN, "CRN")
	if err != nil {
		return err
	}
	pin, err := readSecret(cmd.InOrStdin(), errOut, EnvTxnPIN, "Transaction PIN")
	if err != nil {
		return err
	}
	res, err := ipo.Submit(ctx, c, p, ipo.Secrets{CRN: crn, PIN: pin})
	if err != nil {
		return err
	}
	if asJSON {
		if err := writeJSON(out, res); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(out, res.Message)
	}
	if res.Status == ipo.StatusUnknown {
		return errors.New("application result unknown; do not re-apply")
	}
	return nil
}

func printPreview(w io.Writer, p *ipo.Preview) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "Company:\t%s (%s)\nIssue:\t%s · %s · share id %d\nKitta:\t%d × Rs %.2f = Rs %.2f\nBank:\t%s (code %s)\nAccount:\t••••%s %s, %s\nCloses:\t%s\n",
		p.CompanyName, p.Scrip, p.ShareType, p.SubGroup, p.CompanyShareID,
		p.Kitta, p.PricePerUnit, p.Amount, p.BankName, p.BankCode,
		p.AccountLast4, p.AccountType, p.Branch, p.CloseDate)
	_ = tw.Flush()
}

func confirmScrip(in io.Reader, prompt io.Writer, scrip string) error {
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return errors.New("confirmation needs an interactive terminal; review the preview (--json) and re-run with --yes")
	}
	fmt.Fprintf(prompt, "Type %s to apply (anything else cancels): ", scrip)
	// Read byte by byte so nothing meant for the later PIN prompt is buffered away.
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
	line := sb.String()
	if !strings.EqualFold(strings.TrimSpace(line), scrip) {
		return errors.New("cancelled; nothing was applied")
	}
	return nil
}
