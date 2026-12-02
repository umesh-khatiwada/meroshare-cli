package cmd

import (
	"fmt"
	"text/tabwriter"

	"meroshare-cli/internal/meroshare"

	"github.com/spf13/cobra"
)

var dpCmd = &cobra.Command{
	Use:     "dp",
	Short:   "Depository participants (DPs)",
	Example: "  meroshare-cli dp list --search nabil",
}

var dpListCmd = &cobra.Command{
	Use:   "list",
	Short: "List depository participants",
	Example: `  meroshare-cli dp list
  meroshare-cli dp list --search nabil
  meroshare-cli dp list --json`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		caps, err := newClient().Capitals(cmd.Context())
		if err != nil {
			return err
		}
		q, _ := cmd.Flags().GetString("search")
		caps = meroshare.FilterCapitals(caps, q)
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), caps)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "CODE\tID\tNAME")
		for _, c := range caps {
			fmt.Fprintf(tw, "%s\t%d\t%s\n", c.Code, c.ID, c.Name)
		}
		return tw.Flush()
	},
}

func init() {
	dpListCmd.Flags().String("search", "", "filter by DP code or name (case-insensitive)")
	dpListCmd.Flags().Bool("json", false, "output JSON")
	dpCmd.AddCommand(dpListCmd)
	rootCmd.AddCommand(dpCmd)
}
