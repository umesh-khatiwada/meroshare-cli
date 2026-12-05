package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"meroshare-cli/internal/edis"
	"meroshare-cli/internal/meroshare"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var edisCmd = &cobra.Command{
	Use:   "edis",
	Short: "EDIS: transfer sold shares to your broker for settlement",
	Example: `  meroshare-cli edis check
  meroshare-cli edis pending
  meroshare-cli edis show 1201000000000001
  meroshare-cli edis transfer 1201000000000001
  meroshare-cli edis report --from 2026-01-01`,
}

var edisPendingCmd = &cobra.Command{
	Use:     "pending",
	Short:   "List settlements waiting for your EDIS transfer",
	Example: "  meroshare-cli edis pending\n  meroshare-cli edis pending --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		me, err := c.OwnDetail(ctx)
		if err != nil {
			return sessionErr(err)
		}
		list, err := c.EDISPending(ctx, me.Demat)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), list)
		}
		if len(list) == 0 {
			fmt.Fprintln(cmd.ErrOrStderr(), "No settlements are pending EDIS transfer.")
			return nil
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "SETTLEMENT ID\tSETTLEMENT DATE")
		for _, s := range list {
			fmt.Fprintf(tw, "%s\t%s\n", s.SettlementID, s.SettlementDate)
		}
		return tw.Flush()
	},
}

var edisShowCmd = &cobra.Command{
	Use:     "show <settlement-id>",
	Short:   "Show the sell trades in one pending settlement",
	Example: "  meroshare-cli edis show 1201000000000001\n  meroshare-cli edis show 1201000000000001 --json",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		list, err := c.EDISSettlementDetail(cmd.Context(), args[0])
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), list)
		}
		if len(list) == 0 {
			fmt.Fprintln(cmd.ErrOrStderr(), "No trades in this settlement.")
			return nil
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "CONTRACT\tSCRIP\tISIN\tTRADE DATE\tQTY\tRATE\tCMID\tPOOL ACCOUNT\tWACC")
		for _, k := range list {
			o := k.Obligation
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%g\t%g\t%s\t%s\t%g\n", k.ContractNumber, o.ScriptCode, o.ISIN, o.TradeDate, k.Quantity, k.Rate, o.SellCmID, o.PoolAccount, o.WACC)
		}
		return tw.Flush()
	},
}

var edisReportCmd = &cobra.Command{
	Use:   "report",
	Short: "Search your EDIS transfer requests and their status",
	Example: `  meroshare-cli edis report
  meroshare-cli edis report --from 2026-01-01 --to 2026-01-31 --json
  meroshare-cli edis report --status APPROVED --scrip EXAMPLE
  meroshare-cli edis report --migrated`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		f := cmd.Flags()
		var q meroshare.EDISReportQuery
		q.RequestFrom, _ = f.GetString("from")
		q.RequestTo, _ = f.GetString("to")
		q.Status, _ = f.GetString("status")
		q.Scrip, _ = f.GetString("scrip")
		q.SettlementID, _ = f.GetString("settlement")
		q.Migrated, _ = f.GetBool("migrated")
		q.Page, _ = f.GetInt("page")
		q.Size, _ = f.GetInt("size")
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		rep, err := c.EDISReport(cmd.Context(), q)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := f.GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), rep)
		}
		if len(rep.Requests) == 0 {
			fmt.Fprintln(cmd.ErrOrStderr(), "No EDIS requests found.")
			return nil
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "REQUESTED\tSETTLEMENT ID\tCONTRACT\tSCRIP\tQTY\tLT\tST\tMERGER\tSTATUS\tDETAIL")
		for _, r := range rep.Requests {
			o := r.Contract.Obligation
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%g\t%g\t%g\t%g\t%s\t%s\n", r.RequestedDate, o.SettleID, r.Contract.ContractNumber, o.ScriptCode,
				r.Quantity, r.LTQty, r.STQty, r.MergerQty, r.RequestStatus.Name, r.TransactionStatus.Description)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		if rep.TotalCount > len(rep.Requests) {
			fmt.Fprintf(cmd.ErrOrStderr(), "Showing %d of %d; use --page/--size for more.\n", len(rep.Requests), rep.TotalCount)
		}
		return nil
	},
}

var edisNodelCmd = &cobra.Command{
	Use:     "nodel",
	Short:   "List your sell trades marked no-delivery",
	Example: "  meroshare-cli edis nodel\n  meroshare-cli edis nodel --from 2026-01-01 --to 2026-01-31 --scrip EXAMPLE --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		f := cmd.Flags()
		var q meroshare.NoDeliveryQuery
		q.TradeFrom, _ = f.GetString("from")
		q.TradeTo, _ = f.GetString("to")
		q.Scrip, _ = f.GetString("scrip")
		q.Scrip = strings.ToUpper(strings.TrimSpace(q.Scrip))
		q.Page, _ = f.GetInt("page")
		q.Size, _ = f.GetInt("size")
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		page, err := edis.NoDelivery(cmd.Context(), c, q)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := f.GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), page)
		}
		if len(page.Trades) == 0 {
			fmt.Fprintln(cmd.ErrOrStderr(), "No no-delivery trades found.")
			return nil
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "TRADE DATE\tCONTRACT\tSCRIP\tQTY\tCMID\tNODEL FROM\tNODEL TO")
		for _, t := range page.Trades {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%g\t%s\t%s\t%s\n", t.TradeDate, t.ContractNo, t.ScriptCode, t.Quantity, t.SellCmID, t.NodelStartDate, t.NodelEndDate)
		}
		return tw.Flush()
	},
}

var edisCheckCmd = &cobra.Command{
	Use:     "check",
	Short:   "Check whether EDIS is available (WACC / purchase source, pool account)",
	Example: "  meroshare-cli edis check\n  meroshare-cli edis check --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		res, err := edis.Check(cmd.Context(), c)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), res)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		if res.Allowed {
			fmt.Fprintf(tw, "EDIS:\tavailable\nPending settlements:\t%d\n", res.PendingCount)
		} else {
			fmt.Fprintf(tw, "EDIS:\tblocked\nReason:\t%s\n", res.Reason)
		}
		if res.PoolChecked {
			fmt.Fprintf(tw, "Pool account:\t%t\n", res.PoolAccount)
		}
		return tw.Flush()
	},
}

var edisTransferCmd = &cobra.Command{
	Use:   "transfer <settlement-id>... | --all",
	Short: "Transfer sold shares to your broker (moves securities out of your demat)",
	Long: `Transfer the sold shares of one or more pending settlements from your demat
to the broker's pool account (EDIS). Shows a preview checked by the server,
then asks you to type the scrip (or TRANSFER when several scrips are
involved) to confirm, unless --yes is given.

--json without --yes is a dry run: it prints the preview and transfers nothing.
Each settlement is sent exactly once and never retried. If the result is
unknown, do not transfer again; check "meroshare-cli edis report".`,
	Example: `  meroshare-cli edis transfer 1201000000000001
  meroshare-cli edis transfer --all --json        # dry run
  meroshare-cli edis transfer 1201000000000001 --yes`,
	RunE: runEDISTransfer,
}

func init() {
	for _, c := range []*cobra.Command{edisPendingCmd, edisShowCmd, edisReportCmd, edisNodelCmd, edisCheckCmd} {
		c.Flags().Bool("json", false, "output JSON")
	}
	rf := edisReportCmd.Flags()
	rf.String("from", "", "request date from (YYYY-MM-DD)")
	rf.String("to", "", "request date to (YYYY-MM-DD)")
	rf.String("status", "", "request status name")
	rf.String("scrip", "", "scrip symbol")
	rf.String("settlement", "", "settlement id")
	rf.Bool("migrated", false, "search requests migrated from the old system")
	rf.Int("page", 1, "page number")
	rf.Int("size", 200, "results per page")
	nf := edisNodelCmd.Flags()
	nf.String("from", "", "trade date from (YYYY-MM-DD)")
	nf.String("to", "", "trade date to (YYYY-MM-DD)")
	nf.String("scrip", "", "scrip symbol")
	nf.Int("page", 1, "page number")
	nf.Int("size", 200, "results per page")
	tf := edisTransferCmd.Flags()
	tf.Bool("all", false, "transfer every pending settlement")
	tf.Bool("yes", false, "skip the typed confirmation")
	tf.Bool("json", false, "output JSON (without --yes: dry-run preview only)")
	edisCmd.AddCommand(edisPendingCmd, edisShowCmd, edisReportCmd, edisNodelCmd, edisCheckCmd, edisTransferCmd)
	rootCmd.AddCommand(edisCmd)
}

func runEDISTransfer(cmd *cobra.Command, args []string) error {
	f := cmd.Flags()
	all, _ := f.GetBool("all")
	yes, _ := f.GetBool("yes")
	asJSON, _ := f.GetBool("json")
	if all == (len(args) > 0) {
		return errors.New("give settlement ids or --all (not both)")
	}
	c, _, err := authedClient()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	p, err := edis.Prepare(ctx, c, edis.Options{SettlementIDs: args, All: all})
	if err != nil {
		return sessionErr(err)
	}

	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	if asJSON && !yes {
		fmt.Fprintln(errOut, "Dry run: nothing was transferred. Re-run with --yes to transfer.")
		return writeJSON(out, p)
	}
	if !asJSON {
		printEDISPreview(out, p)
	}
	if !yes {
		if p.Disclaimer != "" {
			fmt.Fprintf(errOut, "\n%s\n\n", p.Disclaimer)
		}
		if err := confirmTyped(cmd.InOrStdin(), errOut, p.ConfirmCode, "transfer", "nothing was transferred"); err != nil {
			return err
		}
	}

	res, err := edis.Submit(ctx, c, p)
	if err != nil {
		return sessionErr(err)
	}
	if asJSON {
		if err := writeJSON(out, res); err != nil {
			return err
		}
	} else {
		for _, s := range res.Settlements {
			fmt.Fprintf(out, "%s: %s - %s\n", s.SettlementID, s.Status, s.Message)
		}
		fmt.Fprintln(out, res.Message)
	}
	switch res.Status {
	case edis.StatusTransferred:
		return nil
	case edis.StatusUnknown:
		return errors.New("EDIS transfer result unknown; do not transfer again, check `meroshare-cli edis report`")
	}
	return errors.New("EDIS transfer did not complete; see the results above")
}

func printEDISPreview(w io.Writer, p *edis.Preview) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SETTLEMENT\tCONTRACT\tSCRIP\tTRADE DATE\tQTY\tTRANSFER\tRATE\tLT\tST\tMERGER\tBROKER CMID\tPOOL ACCOUNT")
	for _, s := range p.Settlements {
		for _, k := range s.Contracts {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%g\t%g\t%g\t%g\t%g\t%g\t%s\t%s\n", s.SettlementID, k.ContractNumber, k.Scrip, k.TradeDate,
				k.Quantity, k.TransferQuantity, k.Rate, k.LTQuantity, k.STQuantity, k.MergerQuantity, k.BrokerCMID, k.PoolAccount)
		}
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "Total to transfer: %g unit(s) of %s across %d settlement(s).\n", p.TotalQuantity, strings.Join(p.Scrips, ", "), len(p.Settlements))
}

// confirmTyped asks the user on a terminal to type code to go ahead with
// action; anything else cancels with "cancelled; <nothing>".
func confirmTyped(in io.Reader, prompt io.Writer, code, action, nothing string) error {
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return errors.New("confirmation needs an interactive terminal; review the preview (--json) and re-run with --yes")
	}
	fmt.Fprintf(prompt, "Type %s to %s (anything else cancels): ", code, action)
	// Read byte by byte so nothing meant for a later prompt is buffered away.
	var sb strings.Builder
	buf := make([]byte, 1)
	for {
		n, err := f.Read(buf)
		if n == 1 && buf[0] == '\n' {
			break
		}
		if n == 1 {
			sb.WriteByte(buf[0])
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read confirmation: %w", err)
		}
	}
	if !strings.EqualFold(strings.TrimSpace(sb.String()), code) {
		return errors.New("cancelled; " + nothing)
	}
	return nil
}
