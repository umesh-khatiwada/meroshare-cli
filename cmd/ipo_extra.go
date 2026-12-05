package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"meroshare-cli/internal/ipo"
	"meroshare-cli/internal/meroshare"

	"github.com/spf13/cobra"
)

var ipoReapplyCmd = &cobra.Command{
	Use:   "reapply <scrip>",
	Short: "Re-apply a rejected application (blocks money in your bank account)",
	Long: `Re-apply for an issue whose application was rejected (e.g. "Low Balance"),
while the issue is still open. Only allowed when MeroShare offers "reapply".
Keeps the previous kitta, bank and account unless you pass --kitta, --bank or
--account. Remember: the CRN belongs to one bank; use that bank's CRN.

Shows a preview, then asks you to type the scrip to confirm. CRN and PIN come
from $MEROSHARE_CRN / $MEROSHARE_TXN_PIN or a hidden prompt, never flags.
--json without --yes is a dry run. Sent exactly once, never retried.`,
	Example: `  meroshare-cli ipo reapply EXAMPLE
  meroshare-cli ipo reapply EXAMPLE --json             # dry run
  meroshare-cli ipo reapply EXAMPLE --bank 2301 --account 1234 --yes`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return runIPOChange(cmd, args, "reapply") },
}

var ipoEditCmd = &cobra.Command{
	Use:   "edit <scrip>",
	Short: "Edit a pending application's kitta or CRN (changes the blocked amount)",
	Long: `Edit an application before the issue closes, when MeroShare offers "edit".
Only the kitta (and the CRN you enter) can change; bank and account stay.
Same preview, confirmation and exactly-once rules as "ipo apply".`,
	Example: `  meroshare-cli ipo edit EXAMPLE --kitta 20 --json   # dry run
  meroshare-cli ipo edit EXAMPLE --kitta 20`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return runIPOChange(cmd, args, "edit") },
}

var ipoHistoryCmd = &cobra.Command{
	Use:   "history [scrip]",
	Short: "Show old (pre-migration) application history",
	Example: `  meroshare-cli ipo history
  meroshare-cli ipo history OLDCO --json`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		apps, err := c.MigratedApplications(ctx)
		if err != nil {
			return sessionErr(err)
		}
		asJSON, _ := cmd.Flags().GetBool("json")
		if len(args) == 0 {
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), apps)
			}
			if len(apps) == 0 {
				fmt.Fprintln(cmd.ErrOrStderr(), "No old applications.")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "FORM ID\tSCRIP\tTYPE\tCOMPANY")
			for _, a := range apps {
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", a.ApplicantFormID, a.Scrip, a.ShareType, a.CompanyName)
			}
			return tw.Flush()
		}
		var details []*meroshare.ApplicationDetail
		for _, a := range apps {
			if strings.EqualFold(a.Scrip, args[0]) {
				d, err := c.MigratedApplicationDetail(ctx, a.ApplicantFormID)
				if err != nil {
					return sessionErr(err)
				}
				details = append(details, d)
			}
		}
		if len(details) == 0 {
			return fmt.Errorf("no old application found for %q", args[0])
		}
		if asJSON {
			return writeJSON(cmd.OutOrStdout(), details)
		}
		return printDetails(cmd.OutOrStdout(), details)
	},
}

var ipoReportPDFCmd = &cobra.Command{
	Use:   "report-pdf <scrip|form-id>",
	Short: "Download the PDF report of an application",
	Example: `  meroshare-cli ipo report-pdf EXAMPLE
  meroshare-cli ipo report-pdf 7001 -o report.pdf --force
  meroshare-cli ipo report-pdf OLDCO --old`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		old, _ := cmd.Flags().GetBool("old")
		id, name, err := resolveFormID(cmd.Context(), c, args[0], old)
		if err != nil {
			return sessionErr(err)
		}
		var b []byte
		if old {
			b, err = c.MigratedApplicationReportPDF(cmd.Context(), id)
		} else {
			b, err = c.ApplicationReportPDF(cmd.Context(), id)
		}
		if err != nil {
			return sessionErr(err)
		}
		return saveDownload(cmd, b, name+"-application.pdf")
	},
}

var ipoProspectusCmd = &cobra.Command{
	Use:   "prospectus <scrip|share-id>",
	Short: "Download the prospectus of an issue",
	Example: `  meroshare-cli ipo prospectus EXAMPLE
  meroshare-cli ipo prospectus 803 -o example.pdf`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		id, name, err := resolveShareID(cmd.Context(), c, args[0])
		if err != nil {
			return sessionErr(err)
		}
		b, err := c.Prospectus(cmd.Context(), id)
		if err != nil {
			return sessionErr(err)
		}
		return saveDownload(cmd, b, name+"-prospectus.pdf")
	},
}

func init() {
	for _, c := range []*cobra.Command{ipoReapplyCmd, ipoEditCmd} {
		f := c.Flags()
		f.Int("kitta", 0, "number of units (default: the previously applied kitta)")
		f.Int("share-id", 0, "company share id (when a scrip has several open issues)")
		f.Bool("yes", false, "skip the typed confirmation")
		f.Bool("json", false, "output JSON (without --yes: dry-run preview only)")
	}
	ipoReapplyCmd.Flags().String("bank", "", "switch to this bank (code, id or name)")
	ipoReapplyCmd.Flags().String("account", "", "switch to the account ending in these 4 digits")
	ipoHistoryCmd.Flags().Bool("json", false, "output JSON")
	for _, c := range []*cobra.Command{ipoReportPDFCmd, ipoProspectusCmd} {
		c.Flags().StringP("output", "o", "", `file to write ("-" for stdout; default <scrip>-….pdf)`)
		c.Flags().Bool("force", false, "overwrite an existing file")
		c.Flags().Bool("json", false, "print the saved path and size as JSON")
	}
	ipoReportPDFCmd.Flags().Bool("old", false, "the form is in the old (pre-migration) history")
	ipoCmd.AddCommand(ipoReapplyCmd, ipoEditCmd, ipoHistoryCmd, ipoReportPDFCmd, ipoProspectusCmd)
}

func runIPOChange(cmd *cobra.Command, args []string, kind string) error {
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
	o := ipo.ChangeOptions{Scrip: scrip, CompanyShareID: shareID, Kitta: kitta, Bank: bank, AccountLast4: account}
	var p *ipo.Preview
	if kind == "edit" {
		p, err = ipo.PrepareEdit(ctx, c, o)
	} else {
		p, err = ipo.PrepareReapply(ctx, c, o)
	}
	if err != nil {
		return sessionErr(err)
	}

	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	if asJSON && !yes {
		fmt.Fprintf(errOut, "Dry run: nothing was sent. Re-run with --yes to %s.\n", kind)
		return writeJSON(out, p)
	}
	if !asJSON {
		printChangePreview(out, p)
	}
	fmt.Fprintf(errOut, "Use the CRN issued by %s; a CRN from another bank will fail.\n", p.BankName)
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
	res, err := ipo.SubmitChange(ctx, c, p, ipo.Secrets{CRN: crn, PIN: pin})
	if err != nil {
		return sessionErr(err)
	}
	if asJSON {
		if err := writeJSON(out, res); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(out, res.Message)
	}
	if res.Status == ipo.StatusUnknown {
		return fmt.Errorf("%s result unknown; do not retry, check `meroshare-cli ipo status %s`", kind, p.Scrip)
	}
	return nil
}

func printChangePreview(w io.Writer, p *ipo.Preview) {
	printPreview(w, p)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "Action:\t%s (application %d)\nPrevious:\t%s, %d kitta", p.Action, p.ApplicantFormID, p.PreviousStatus, p.PreviousKitta)
	if p.PreviousRemark != "" {
		fmt.Fprintf(tw, ", remark %q", p.PreviousRemark)
	}
	fmt.Fprintln(tw)
	_ = tw.Flush()
}

func printDetails(w io.Writer, details []*meroshare.ApplicationDetail) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, d := range details {
		fmt.Fprintf(tw, "Status:\t%s\nStage:\t%s\nRemark:\t%s\nApplied kitta:\t%d\nAllotted kitta:\t%d\nAmount:\tRs %.2f\nApplied on:\t%s\n\n",
			d.Status, d.Stage, d.Remark, d.AppliedKitta, d.ReceivedKitta, d.Amount, d.AppliedDate)
	}
	return tw.Flush()
}

// resolveFormID turns a form id or scrip into an applicant form id.
func resolveFormID(ctx context.Context, c *meroshare.Client, arg string, old bool) (int, string, error) {
	if n, err := strconv.Atoi(arg); err == nil && n > 0 {
		return n, arg, nil
	}
	type hit struct {
		id    int
		scrip string
	}
	var hits []hit
	if old {
		apps, err := c.MigratedApplications(ctx)
		if err != nil {
			return 0, "", err
		}
		for _, a := range apps {
			if strings.EqualFold(a.Scrip, arg) {
				hits = append(hits, hit{a.ApplicantFormID, a.Scrip})
			}
		}
	} else {
		apps, err := c.Applications(ctx)
		if err != nil {
			return 0, "", meroshare.HintSessionError(err)
		}
		for _, a := range apps {
			if strings.EqualFold(a.Scrip, arg) {
				hits = append(hits, hit{a.ApplicantFormID, a.Scrip})
			}
		}
	}
	switch len(hits) {
	case 0:
		where := "`meroshare-cli ipo status`"
		if old {
			where = "`meroshare-cli ipo history`"
		}
		return 0, "", fmt.Errorf("no application found for %q; see %s", arg, where)
	case 1:
		return hits[0].id, hits[0].scrip, nil
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = strconv.Itoa(h.id)
	}
	return 0, "", fmt.Errorf("%s has %d applications; pass the form id (%s)", arg, len(hits), strings.Join(ids, ", "))
}

// resolveShareID turns a share id or scrip into a company share id, looking
// in applicable issues first, then all current issues.
func resolveShareID(ctx context.Context, c *meroshare.Client, arg string) (int, string, error) {
	if n, err := strconv.Atoi(arg); err == nil && n > 0 {
		return n, arg, nil
	}
	issues, err := c.OpenIssues(ctx)
	if err != nil {
		return 0, "", meroshare.HintSessionError(err)
	}
	var hits []meroshare.Issue
	for _, i := range issues {
		if strings.EqualFold(i.Scrip, arg) {
			hits = append(hits, i)
		}
	}
	if len(hits) == 0 {
		cur, err := c.CurrentIssues(ctx)
		if err != nil {
			return 0, "", err
		}
		for _, i := range cur {
			if strings.EqualFold(i.Scrip, arg) {
				hits = append(hits, i)
			}
		}
	}
	switch len(hits) {
	case 0:
		return 0, "", fmt.Errorf("no current issue for %q; pass the share id", arg)
	case 1:
		return hits[0].CompanyShareID, hits[0].Scrip, nil
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = fmt.Sprintf("%d (%s, %s)", h.CompanyShareID, h.ShareType, h.SubGroup)
	}
	return 0, "", fmt.Errorf("%s has %d issues; pass the share id: %s", arg, len(hits), strings.Join(ids, "; "))
}

// saveDownload writes b to --output (default def), refusing to overwrite an
// existing file unless --force. "-" writes to stdout.
func saveDownload(cmd *cobra.Command, b []byte, def string) error {
	path, _ := cmd.Flags().GetString("output")
	force, _ := cmd.Flags().GetBool("force")
	asJSON, _ := cmd.Flags().GetBool("json")
	if path == "-" {
		_, err := cmd.OutOrStdout().Write(b)
		return err
	}
	if path == "" {
		path = safeFileName(def)
	}
	if err := writeNewFile(path, b, force); err != nil {
		return err
	}
	if asJSON {
		return writeJSON(cmd.OutOrStdout(), map[string]any{"path": path, "bytes": len(b)})
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Saved %s (%d bytes).\n", path, len(b))
	return nil
}

// writeNewFile writes a 0600 file (reports hold private data), failing if it exists unless force is set.
func writeNewFile(path string, b []byte, force bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists; use --force to overwrite or -o to choose another file", path)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func safeFileName(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == os.PathSeparator || r < ' ' {
			return '_'
		}
		return r
	}, s)
}
