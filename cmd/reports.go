package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"text/tabwriter"

	"meroshare-cli/internal/meroshare"

	"github.com/spf13/cobra"
)

// reportClient returns an authenticated client and the user's profile, which
// carries the demat (BOID) and client code that report requests need.
func reportClient(ctx context.Context) (*meroshare.Client, *meroshare.OwnDetail, error) {
	c, _, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	me, err := c.OwnDetail(ctx)
	if err != nil {
		return nil, nil, sessionErr(err)
	}
	return c, me, nil
}

// addExportFlags registers --csv / --pdf (when allowed) and --force.
func addExportFlags(c *cobra.Command, csv, pdf bool) {
	if csv {
		c.Flags().String("csv", "", "download the report as CSV to `FILE` instead of printing it")
	}
	if pdf {
		c.Flags().String("pdf", "", "download the report as PDF to `FILE` instead of printing it")
	}
	c.Flags().Bool("force", false, "overwrite the --csv/--pdf file if it exists")
}

// exportTarget returns the requested download format and path, if any.
func exportTarget(c *cobra.Command) (meroshare.ExportFormat, string, error) {
	var format meroshare.ExportFormat
	var path string
	for _, f := range []meroshare.ExportFormat{meroshare.FormatCSV, meroshare.FormatPDF} {
		fl := c.Flags().Lookup(string(f))
		if fl == nil || fl.Value.String() == "" {
			continue
		}
		if path != "" {
			return "", "", errors.New("use only one of --csv and --pdf")
		}
		format, path = f, fl.Value.String()
	}
	if path != "" {
		if asJSON, _ := c.Flags().GetBool("json"); asJSON {
			return "", "", errors.New("--json cannot be combined with --csv/--pdf")
		}
	}
	return format, path, nil
}

// saveExport writes a downloaded report. It refuses to overwrite an existing
// file unless --force is set.
func saveExport(c *cobra.Command, path string, data []byte) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force, _ := c.Flags().GetBool("force"); force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s already exists; use --force to overwrite", path)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Fprintf(c.ErrOrStderr(), "Saved %s (%d bytes).\n", path, len(data))
	return nil
}

// num formats a quantity without trailing zeros.
func num(f meroshare.FlexFloat) string { return strconv.FormatFloat(float64(f), 'f', -1, 64) }

// pageNote tells the user (on stderr) when more results exist.
func pageNote(w io.Writer, shown, total, page, size int) {
	if total > (page-1)*size+shown {
		fmt.Fprintf(w, "Showing %d of %d; use --page %d for more.\n", shown, total, page+1)
	}
}

func addPageFlags(c *cobra.Command) {
	c.Flags().Int("page", 1, "page number")
	c.Flags().Int("size", 50, "results per page")
}

func pageFlags(c *cobra.Command) (int, int, error) {
	page, _ := c.Flags().GetInt("page")
	size, _ := c.Flags().GetInt("size")
	if page < 1 || size < 1 || size > 500 {
		return 0, 0, errors.New("--page must be >= 1 and --size between 1 and 500")
	}
	return page, size, nil
}

var transactionsCmd = &cobra.Command{
	Use:   "transactions",
	Short: "Show demat transaction history",
	Long: "Show the demat transaction history (credits, debits, balance after each transaction).\n" +
		"Search either by --scrip or by a --from/--to date range (YYYY-MM-DD); with --scrip the dates are ignored.",
	Example: "  meroshare-cli transactions --scrip NABIL\n" +
		"  meroshare-cli transactions --from 2026-01-01 --to 2026-03-31 --json\n" +
		"  meroshare-cli transactions --scrip NABIL --csv nabil.csv",
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		format, path, err := exportTarget(cmd)
		if err != nil {
			return err
		}
		page, size, err := pageFlags(cmd)
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		c, me, err := reportClient(ctx)
		if err != nil {
			return err
		}
		q := meroshare.TransactionQuery{Demat: me.Demat, ClientCode: me.ClientCode, Page: page, Size: size}
		q.Scrip, _ = cmd.Flags().GetString("scrip")
		q.From, _ = cmd.Flags().GetString("from")
		q.To, _ = cmd.Flags().GetString("to")
		if path != "" {
			b, err := c.ExportTransactions(ctx, q, format)
			if err != nil {
				return sessionErr(err)
			}
			return saveExport(cmd, path, b)
		}
		p, err := c.Transactions(ctx, q)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), p)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "DATE\tSCRIP\tCREDIT\tDEBIT\tBALANCE\tDESCRIPTION")
		for _, t := range p.Transactions {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", t.Date, t.Scrip, num(t.Credit), num(t.Debit), num(t.BalanceAfter), t.Description)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		pageNote(cmd.ErrOrStderr(), len(p.Transactions), p.TotalItems, page, size)
		return nil
	},
}

var sharesCmd = &cobra.Command{
	Use:   "shares",
	Short: "Show demat share balances (free, pledged, locked-in, frozen)",
	Example: "  meroshare-cli shares\n" +
		"  meroshare-cli shares --scrip NABIL --json\n" +
		"  meroshare-cli shares --pdf my-shares.pdf",
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		format, path, err := exportTarget(cmd)
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		c, me, err := reportClient(ctx)
		if err != nil {
			return err
		}
		scrip, _ := cmd.Flags().GetString("scrip")
		if path != "" {
			b, err := c.ExportShareBalances(ctx, me.Demat, me.ClientCode, scrip, format)
			if err != nil {
				return sessionErr(err)
			}
			return saveExport(cmd, path, b)
		}
		rows, err := c.ShareBalances(ctx, me.Demat, me.ClientCode, scrip)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), rows)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', tabwriter.AlignRight)
		fmt.Fprintln(tw, "SCRIP\tCURRENT\tFREE\tPLEDGED\tLOCK-IN\tFROZEN\tDEMAT PENDING\t")
		for _, s := range rows {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t\n", s.Scrip, num(s.Current), num(s.Free), num(s.Pledged), num(s.LockedIn), num(s.Frozen), num(s.DematPending))
		}
		return tw.Flush()
	},
}

var pledgeCmd = &cobra.Command{
	Use:   "pledge",
	Short: "Show shares you have pledged (or, with --pledgee, shares pledged to you)",
	Example: "  meroshare-cli pledge\n" +
		"  meroshare-cli pledge --pledgee --json\n" +
		"  meroshare-cli pledge --csv pledges.csv",
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		format, path, err := exportTarget(cmd)
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		c, me, err := reportClient(ctx)
		if err != nil {
			return err
		}
		pledgee, _ := cmd.Flags().GetBool("pledgee")
		scrip, _ := cmd.Flags().GetString("scrip")
		if path != "" {
			b, err := c.ExportPledges(ctx, me.Demat, pledgee, scrip, format)
			if err != nil {
				return sessionErr(err)
			}
			return saveExport(cmd, path, b)
		}
		rows, err := c.Pledges(ctx, me.Demat, pledgee, scrip)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), rows)
		}
		party := "PLEDGEE BOID"
		if pledgee {
			party = "PLEDGOR BOID"
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintf(tw, "SCRIP\tQUANTITY\tVALUE\t%s\tAGREEMENT\tSETUP\tEXPIRY\tSTATUS\n", party)
		for _, p := range rows {
			other := p.PledgeeBOID
			if pledgee {
				other = p.PledgorBOID
			}
			fmt.Fprintf(tw, "%s\t%s\t%.2f\t%s\t%s\t%s\t%s\t%s\n", p.Scrip, num(p.Quantity), float64(p.Value), other, p.AgreementNumber, p.SetupDate, p.ExpiryDate, p.Status)
		}
		return tw.Flush()
	},
}

var dashboardCmd = &cobra.Command{
	Use:     "dashboard",
	Short:   "Show the MeroShare dashboard: issues closing soon, open issues, notices and expiry",
	Example: "  meroshare-cli dashboard\n  meroshare-cli dashboard --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		d, err := c.Dashboard(cmd.Context())
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), d)
		}
		w := cmd.OutOrStdout()
		if d.Expiry != nil && d.Expiry.Message != "" {
			fmt.Fprintf(w, "Account: %s\n\n", d.Expiry.Message)
		}
		printIssues := func(title string, issues []meroshare.DashboardIssue) error {
			fmt.Fprintf(w, "%s (%d)\n", title, len(issues))
			if len(issues) == 0 {
				fmt.Fprintln(w)
				return nil
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "  SCRIP\tTYPE\tDAYS LEFT")
			for _, i := range issues {
				fmt.Fprintf(tw, "  %s\t%s\t%s\n", i.Scrip, i.ShareType, num(i.DaysRemaining))
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			fmt.Fprintln(w)
			return nil
		}
		if err := printIssues("Closing soon", d.ClosingIssues); err != nil {
			return err
		}
		if err := printIssues("Open issues", d.OpenIssues); err != nil {
			return err
		}
		fmt.Fprintf(w, "Notices (%d)\n", len(d.Broadcasts))
		for _, b := range d.Broadcasts {
			fmt.Fprintf(w, "  - %s\n", b.Message)
		}
		for _, e := range d.Errors {
			fmt.Fprintln(cmd.ErrOrStderr(), "warning:", e)
		}
		return nil
	},
}

func init() {
	transactionsCmd.Flags().String("scrip", "", "only this scrip (dates are then ignored)")
	transactionsCmd.Flags().String("from", "", "start date, YYYY-MM-DD")
	transactionsCmd.Flags().String("to", "", "end date, YYYY-MM-DD")
	addPageFlags(transactionsCmd)
	addExportFlags(transactionsCmd, true, true)

	sharesCmd.Flags().String("scrip", "", "only this scrip")
	addExportFlags(sharesCmd, true, true)

	pledgeCmd.Flags().Bool("pledgee", false, "show shares pledged to you instead of by you")
	pledgeCmd.Flags().String("scrip", "", "only this scrip")
	addExportFlags(pledgeCmd, true, true)

	for _, c := range []*cobra.Command{transactionsCmd, sharesCmd, pledgeCmd, dashboardCmd} {
		c.Flags().Bool("json", false, "output JSON")
	}
	rootCmd.AddCommand(transactionsCmd, sharesCmd, pledgeCmd, dashboardCmd)
}
