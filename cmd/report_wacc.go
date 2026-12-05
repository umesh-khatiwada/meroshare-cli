package cmd

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var waccCmd = &cobra.Command{
	Use:   "wacc [scrip]",
	Short: "Show weighted average cost (WACC) of your holdings",
	Long: "Without a scrip, show the WACC report for every scrip.\n" +
		"With a scrip, show its purchase records (source, rate) and WACC summary; with --statement,\n" +
		"its WACC statement. --csv/--pdf download the report (or, with a scrip, its statement).",
	Example: "  meroshare-cli wacc\n" +
		"  meroshare-cli wacc NABIL\n" +
		"  meroshare-cli wacc NABIL --statement --json\n" +
		"  meroshare-cli wacc --pdf wacc.pdf\n" +
		"  meroshare-cli wacc pending",
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		format, path, err := exportTarget(cmd)
		if err != nil {
			return err
		}
		statement, _ := cmd.Flags().GetBool("statement")
		if statement && len(args) == 0 {
			return fmt.Errorf("--statement needs a scrip, e.g. `meroshare-cli wacc NABIL --statement`")
		}
		ctx := cmd.Context()
		c, me, err := reportClient(ctx)
		if err != nil {
			return err
		}
		asJSON, _ := cmd.Flags().GetBool("json")
		out := cmd.OutOrStdout()

		if len(args) == 0 {
			if path != "" {
				b, err := c.ExportWaccReport(ctx, me.Demat, format)
				if err != nil {
					return sessionErr(err)
				}
				return saveExport(cmd, path, b)
			}
			r, err := c.WaccReport(ctx, me.Demat)
			if err != nil {
				return sessionErr(err)
			}
			if asJSON {
				return writeJSON(out, r)
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.AlignRight)
			fmt.Fprintln(tw, "SCRIP\tQUANTITY\tWACC\tTOTAL COST\tLAST MODIFIED\t")
			for _, e := range r.Entries {
				fmt.Fprintf(tw, "%s\t%s\t%.2f\t%.2f\t%s\t\n", e.Scrip, num(e.TotalQuantity), float64(e.AverageBuyRate), float64(e.TotalCost), e.LastModifiedDate)
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			if r.WaccPending {
				fmt.Fprintln(cmd.ErrOrStderr(), "Some scrips have no purchase source yet; see `meroshare-cli wacc pending`.")
			}
			return nil
		}

		scrip := strings.ToUpper(args[0])
		if path != "" {
			b, err := c.ExportWaccStatement(ctx, me.Demat, scrip, format)
			if err != nil {
				return sessionErr(err)
			}
			return saveExport(cmd, path, b)
		}
		if statement {
			rows, err := c.WaccStatement(ctx, me.Demat, scrip)
			if err != nil {
				return sessionErr(err)
			}
			if asJSON {
				return writeJSON(out, rows)
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "DATE\tSCRIP\tQUANTITY\tSOURCE\tPRICE\tTOTAL COST\tREMARKS")
			for _, e := range rows {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%.2f\t%.2f\t%s\n", e.PostDate, e.Scrip, num(e.Quantity), e.PurchaseSource, float64(e.PurchasePrice), float64(e.TotalCost), e.Remarks)
			}
			return tw.Flush()
		}
		p, err := c.MyPurchase(ctx, me.Demat, scrip)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON {
			return writeJSON(out, p)
		}
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tDATE\tSCRIP\tQUANTITY\tRATE\tSOURCE")
		for _, r := range p.Records {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%.2f\t%s\n", num(r.ID), r.TransactionDate, r.Scrip, num(r.TransactionQuantity), float64(r.Rate), r.PurchaseSource)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		if p.Summary != nil {
			fmt.Fprintf(out, "\nWACC %.2f over %s units, total cost %.2f\n", float64(p.Summary.AverageBuyRate), num(p.Summary.TotalQuantity), float64(p.Summary.TotalCost))
		}
		if !p.SummaryAvailable {
			fmt.Fprintln(cmd.ErrOrStderr(), "WACC is not final: purchase sources are pending; update them on meroshare.cdsc.com.np (My Purchase).")
		}
		return nil
	},
}

var waccPendingCmd = &cobra.Command{
	Use:     "pending",
	Short:   "List scrips whose purchase source / WACC is still pending",
	Example: "  meroshare-cli wacc pending\n  meroshare-cli wacc pending --all --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		all, _ := cmd.Flags().GetBool("all")
		scrips, err := c.WaccScrips(cmd.Context(), all)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), scrips)
		}
		for _, s := range scrips {
			fmt.Fprintln(cmd.OutOrStdout(), s)
		}
		if len(scrips) == 0 && !all {
			fmt.Fprintln(cmd.ErrOrStderr(), "No pending scrips.")
		}
		return nil
	},
}

var purchaseCmd = &cobra.Command{
	Use:     "purchase",
	Short:   "Purchase records behind your WACC",
	Example: "  meroshare-cli purchase history NABIL",
}

var purchaseHistoryCmd = &cobra.Command{
	Use:   "history <scrip>",
	Short: "Show the purchase history (and WACC after it) of a scrip's purchase records",
	Long: "Show the purchase history of a scrip's purchase records (see `meroshare-cli wacc <scrip>` for their IDs).\n" +
		"Without --id, every record that has a history is shown.",
	Example: "  meroshare-cli purchase history NABIL\n  meroshare-cli purchase history NABIL --id 12345 --json",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		c, me, err := reportClient(ctx)
		if err != nil {
			return err
		}
		id, _ := cmd.Flags().GetInt64("id")
		items, err := c.PurchaseHistories(ctx, me.Demat, args[0], id)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), items)
		}
		out := cmd.OutOrStdout()
		for i, it := range items {
			if i > 0 {
				fmt.Fprintln(out)
			}
			fmt.Fprintf(out, "Record %s: %s units of %s on %s\n", num(it.Record.ID), num(it.Record.TransactionQuantity), it.Record.Scrip, it.Record.TransactionDate)
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "  DATE\tQUANTITY\tRATE\tSOURCE\tPRICE\tREMARKS")
			for _, e := range it.History.Entries {
				fmt.Fprintf(tw, "  %s\t%s\t%.2f\t%s\t%.2f\t%s\n", e.TransactionDate, num(e.TransactionQuantity), float64(e.Rate), e.PurchaseSource, float64(e.PurchasePrice), e.Remarks)
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			fmt.Fprintf(out, "  Total %s units, %.2f; WACC after: %.2f\n", num(it.History.Quantity), float64(it.History.TotalAmount), float64(it.History.WACC))
		}
		return nil
	},
}

var holdingsCmd = &cobra.Command{
	Use:   "holdings [scrip]",
	Short: "Show holding periods (short/long term) of your shares",
	Long: "Without a scrip, list the scrips available in My Holdings.\n" +
		"With a scrip, show each credited lot with its holding days and short/long-term flag, plus a summary.",
	Example: "  meroshare-cli holdings\n  meroshare-cli holdings NABIL\n  meroshare-cli holdings NABIL --summary --json",
	Args:    cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		asJSON, _ := cmd.Flags().GetBool("json")
		summaryOnly, _ := cmd.Flags().GetBool("summary")
		out := cmd.OutOrStdout()
		if len(args) == 0 {
			c, _, err := authedClient()
			if err != nil {
				return err
			}
			scrips, err := c.HoldingScrips(ctx)
			if err != nil {
				return sessionErr(err)
			}
			if asJSON {
				return writeJSON(out, scrips)
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "SCRIP\tISIN")
			for _, s := range scrips {
				fmt.Fprintf(tw, "%s\t%s\n", s.Scrip, s.ISIN)
			}
			return tw.Flush()
		}
		c, me, err := reportClient(ctx)
		if err != nil {
			return err
		}
		rep, err := c.HoldingReport(ctx, me.Demat, args[0], summaryOnly)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON {
			return writeJSON(out, rep)
		}
		s := rep.Summary
		fmt.Fprintf(out, "%s (%s): total %s, long term %s, short term %s, merge %s\n", rep.Scrip, rep.ISIN, num(s.TotalQuantity), num(s.LongTermQty), num(s.ShortTermQty), num(s.MergeQuantity))
		if summaryOnly {
			return nil
		}
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "CREDIT DATE\tQUANTITY\tHOLDING DAYS\tST/LT\tSOURCE")
		for _, l := range rep.Lots {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", l.CreditDate, num(l.Quantity), num(l.HoldingDays), l.Term, l.PurchaseSource)
		}
		return tw.Flush()
	},
}

func init() {
	waccCmd.Flags().Bool("statement", false, "with a scrip: show its WACC statement")
	addExportFlags(waccCmd, true, true)
	waccPendingCmd.Flags().Bool("all", false, "list every scrip, not only pending ones")
	purchaseHistoryCmd.Flags().Int64("id", 0, "only this purchase record ID (from 'wacc <scrip>')")
	holdingsCmd.Flags().Bool("summary", false, "with a scrip: show only the summary")
	for _, c := range []*cobra.Command{waccCmd, waccPendingCmd, purchaseHistoryCmd, holdingsCmd} {
		c.Flags().Bool("json", false, "output JSON")
	}
	waccCmd.AddCommand(waccPendingCmd)
	purchaseCmd.AddCommand(purchaseHistoryCmd)
	rootCmd.AddCommand(waccCmd, purchaseCmd, holdingsCmd)
}
