package cmd

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var bankCmd = &cobra.Command{
	Use:     "bank",
	Short:   "Banks linked to your MeroShare account",
	Example: "  meroshare-cli bank list",
}

var bankListCmd = &cobra.Command{
	Use:     "list",
	Short:   "List linked banks",
	Example: "  meroshare-cli bank list\n  meroshare-cli bank list --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		banks, err := c.Banks(cmd.Context())
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), banks)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "CODE\tID\tNAME")
		for _, b := range banks {
			fmt.Fprintf(tw, "%s\t%d\t%s\n", b.Code, b.ID, b.Name)
		}
		return tw.Flush()
	},
}

var portfolioCmd = &cobra.Command{
	Use:     "portfolio",
	Short:   "Show your holdings and their value",
	Example: "  meroshare-cli portfolio\n  meroshare-cli portfolio --json",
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
		p, err := c.Portfolio(ctx, me.Demat, me.ClientCode)
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), p)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', tabwriter.AlignRight)
		fmt.Fprintln(tw, "SCRIP\tUNITS\tLTP\tVALUE (LTP)\tPREV CLOSE\tVALUE (PREV)\t")
		for _, h := range p.Holdings {
			fmt.Fprintf(tw, "%s\t%g\t%s\t%.2f\t%s\t%.2f\t\n", h.Scrip, h.Units, h.LastPrice, h.ValueAtLast, h.PreviousClose, h.ValueAtPrevious)
		}
		fmt.Fprintf(tw, "TOTAL\t\t\t%.2f\t\t%.2f\t\n", p.TotalAtLast, p.TotalAtPrevious)
		return tw.Flush()
	},
}

func init() {
	bankListCmd.Flags().Bool("json", false, "output JSON")
	portfolioCmd.Flags().Bool("json", false, "output JSON")
	bankCmd.AddCommand(bankListCmd)
	rootCmd.AddCommand(bankCmd, portfolioCmd)
}
