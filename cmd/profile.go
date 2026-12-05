package cmd

import (
	"strings"

	"github.com/spf13/cobra"
)

var profileCmd = &cobra.Command{
	Use:   "profile",
	Short: "Show your demat KYC details (address, contact, bank, citizenship)",
	Long: `Show the KYC details of the logged-in user's demat account, as on the
MeroShare "My Details" page. The bank account number is shown as its last four
digits only.`,
	Example: "  meroshare-cli profile\n  meroshare-cli profile --json",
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
		d, err := c.MyDetail(ctx, me.Demat)
		if err != nil {
			return sessionErr(err)
		}
		m := d.Masked()
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), m)
		}
		citizenship := ""
		if m.CitizenshipNumber != "" {
			citizenship = strings.Trim(strings.Join([]string{m.CitizenshipIssuedFrom, m.CitizenshipNumber, m.CitizenshipIssuedDate}, " / "), " /")
		}
		return acctPrintRows(cmd.OutOrStdout(), [][2]string{
			{"Name", m.Name}, {"BOID", m.BOID}, {"DP", m.DPName},
			{"Account status", string(m.AccountStatusFlag)}, {"Sub status", string(m.SubStatus)},
			{"Confirmation waived", string(m.ConfirmationWaived)}, {"Account opened", m.AccountOpenDate},
			{"Gender", m.Gender}, {"Date of birth", m.DOB}, {"Citizenship", citizenship},
			{"PAN", string(m.PAN)}, {"Father/Mother", m.FatherMotherName},
			{"Grandfather/Spouse", m.GrandfatherSpouseName}, {"Contact", string(m.Contact)},
			{"Email", m.Email}, {"Address", m.Address}, {"Bank", m.BankName},
			{"Bank account", string(m.AccountNumber)},
		})
	},
}

func init() {
	profileCmd.Flags().Bool("json", false, "output JSON")
	rootCmd.AddCommand(profileCmd)
}
