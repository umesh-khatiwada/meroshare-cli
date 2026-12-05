package cmd

import (
	"fmt"
	"text/tabwriter"

	"meroshare-cli/internal/meroshare"

	"github.com/spf13/cobra"
)

// dateQuery reads --from/--to/--page/--size.
func dateQuery(cmd *cobra.Command) (meroshare.DateQuery, error) {
	page, size, err := pageFlags(cmd)
	if err != nil {
		return meroshare.DateQuery{}, err
	}
	q := meroshare.DateQuery{Page: page, Size: size}
	q.From, _ = cmd.Flags().GetString("from")
	q.To, _ = cmd.Flags().GetString("to")
	return q, nil
}

func addDateFlags(c *cobra.Command) {
	c.Flags().String("from", "", "start date, YYYY-MM-DD")
	c.Flags().String("to", "", "end date, YYYY-MM-DD")
	addPageFlags(c)
}

var activityCmd = &cobra.Command{
	Use:     "activity",
	Short:   "Show your account activity log (logins, changes)",
	Example: "  meroshare-cli activity\n  meroshare-cli activity --from 2026-11-01 --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		q, err := dateQuery(cmd)
		if err != nil {
			return err
		}
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		p, err := c.ActivityLog(cmd.Context(), q)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), p)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "DATE\tIP ADDRESS\tBROWSER\tDESCRIPTION")
		for _, e := range p.Entries {
			fmt.Fprintf(tw, "%s\t%s\t%s %s\t%s\n", e.RecordedDate, e.IPAddress, e.Browser, e.BrowserVersion, e.Description)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		pageNote(cmd.ErrOrStderr(), len(p.Entries), p.TotalCount, q.Page, q.Size)
		return nil
	},
}

var paymentsCmd = &cobra.Command{
	Use:     "payments",
	Short:   "Show payment and renewal history",
	Example: "  meroshare-cli payments\n  meroshare-cli payments --from 2026-01-01 --json\n  meroshare-cli payments --csv payments.csv",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		_, path, err := exportTarget(cmd)
		if err != nil {
			return err
		}
		q, err := dateQuery(cmd)
		if err != nil {
			return err
		}
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		if path != "" {
			b, err := c.ExportPaymentHistory(ctx, q)
			if err != nil {
				return sessionErr(err)
			}
			return saveExport(cmd, path, b)
		}
		p, err := c.PaymentHistory(ctx, q)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), p)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "DATE\tPARTNER\tTYPE\tMEROSHARE YEAR\tDEMAT YEAR\tAMOUNT\tSTATUS")
		for _, e := range p.Payments {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%.2f\t%s\n", e.PaymentDate, e.Partner, e.PaymentType, e.MeroShareRenewYear, e.DematRenewYear, float64(e.Amount), e.Status)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		pageNote(cmd.ErrOrStderr(), len(p.Payments), p.TotalCount, q.Page, q.Size)
		return nil
	},
}

var dematReversalCmd = &cobra.Command{
	Use:     "demat-reversal",
	Short:   "Show demat reversal records",
	Example: "  meroshare-cli demat-reversal\n  meroshare-cli demat-reversal --from 2026-01-01 --json\n  meroshare-cli demat-reversal --pdf reversal.pdf",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		format, path, err := exportTarget(cmd)
		if err != nil {
			return err
		}
		q, err := dateQuery(cmd)
		if err != nil {
			return err
		}
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		if path != "" {
			b, err := c.ExportDematReversals(ctx, q, format)
			if err != nil {
				return sessionErr(err)
			}
			return saveExport(cmd, path, b)
		}
		p, err := c.DematReversals(ctx, q)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), p)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "DATE\tTYPE\tCOUNT\tDESCRIPTION\tREMARKS")
		for _, e := range p.Reversals {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.TransactionDate, e.Type, num(e.ReversalCount), e.Description, e.Remarks)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		pageNote(cmd.ErrOrStderr(), len(p.Reversals), p.TotalCount, q.Page, q.Size)
		return nil
	},
}

func init() {
	addDateFlags(activityCmd)
	addDateFlags(paymentsCmd)
	addExportFlags(paymentsCmd, true, false)
	addDateFlags(dematReversalCmd)
	addExportFlags(dematReversalCmd, true, true)
	for _, c := range []*cobra.Command{activityCmd, paymentsCmd, dematReversalCmd} {
		c.Flags().Bool("json", false, "output JSON")
	}
	rootCmd.AddCommand(activityCmd, paymentsCmd, dematReversalCmd)
}
