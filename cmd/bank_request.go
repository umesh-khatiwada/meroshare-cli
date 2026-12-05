package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"text/tabwriter"

	"meroshare-cli/internal/meroshare"

	"github.com/spf13/cobra"
)

var bankRequestsCmd = &cobra.Command{
	Use:     "requests",
	Short:   "List your requests to change the demat's bank account",
	Example: "  meroshare-cli bank requests\n  meroshare-cli bank requests --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		list, err := c.BankChangeRequests(cmd.Context())
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), list)
		}
		if len(list) == 0 {
			fmt.Fprintln(cmd.ErrOrStderr(), "No bank change requests.")
			return nil
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "REQUESTED\tBANK\tBRANCH\tACCOUNT\tTYPE\tSTATUS")
		for _, r := range list {
			fmt.Fprintf(tw, "%s\t%s\t%s\t••••%s\t%s\t%s\n", r.CreatedDate, r.BankName, r.BranchName, r.AccountLast4, r.AccountType, r.Status)
		}
		return tw.Flush()
	},
}

var bankBanksCmd = &cobra.Command{
	Use:     "banks",
	Short:   "List banks a bank change request can point to",
	Example: "  meroshare-cli bank banks\n  meroshare-cli bank banks --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		list, err := c.BankRequestBanks(cmd.Context())
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), list)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "CODE\tNAME")
		for _, b := range list {
			fmt.Fprintf(tw, "%s\t%s\n", b.Code, b.Name)
		}
		return tw.Flush()
	},
}

var bankBranchesCmd = &cobra.Command{
	Use:     "branches <bank-code>",
	Short:   "List branches of a bank (codes from `bank banks`)",
	Example: "  meroshare-cli bank branches 0000\n  meroshare-cli bank branches 0000 --json",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		list, err := c.BankRequestBranches(cmd.Context(), args[0])
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), list)
		}
		tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "CODE\tNAME")
		for _, b := range list {
			fmt.Fprintf(tw, "%s\t%s\n", b.Code, b.Name)
		}
		return tw.Flush()
	},
}

var bankAccountTypesCmd = &cobra.Command{
	Use:     "account-types",
	Short:   "List account types for a bank change request",
	Example: "  meroshare-cli bank account-types\n  meroshare-cli bank account-types --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c, _, err := authedClient()
		if err != nil {
			return err
		}
		list, err := c.BankRequestAccountTypes(cmd.Context())
		if err != nil {
			return sessionErr(err)
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return writeJSON(cmd.OutOrStdout(), list)
		}
		for _, t := range list {
			fmt.Fprintln(cmd.OutOrStdout(), t.Name)
		}
		return nil
	},
}

var bankRequestChangeCmd = &cobra.Command{
	Use:   "request-change",
	Short: "Request a new bank account for your demat (cash dividends are paid there)",
	Long: `Ask your DP to change the bank account linked to your demat account, where
cash dividends are paid. Shows a preview, then asks you to type the last 4
digits of the new account to confirm, unless --yes is given.

--json without --yes is a dry run: it prints the request and sends nothing.
The request is sent exactly once and never retried. If the result is unknown,
check "meroshare-cli bank requests" before trying again.`,
	Example: `  meroshare-cli bank request-change --bank 0000 --branch 001 --account-number 00100000000000 --account-type SAVING --json
  meroshare-cli bank request-change --bank "test bank" --branch main --account-number 00100000000000 --account-type saving`,
	Args: cobra.NoArgs,
	RunE: runBankRequestChange,
}

func init() {
	for _, c := range []*cobra.Command{bankRequestsCmd, bankBanksCmd, bankBranchesCmd, bankAccountTypesCmd} {
		c.Flags().Bool("json", false, "output JSON")
	}
	f := bankRequestChangeCmd.Flags()
	f.String("bank", "", "bank code or unique part of the name (see 'bank banks')")
	f.String("branch", "", "branch code or unique part of the name (see 'bank branches')")
	f.String("account-number", "", "new bank account number")
	f.String("account-type", "", "account type (see 'bank account-types')")
	f.Bool("yes", false, "skip the typed confirmation")
	f.Bool("json", false, "output JSON (without --yes: dry-run preview only)")
	for _, n := range []string{"bank", "branch", "account-number", "account-type"} {
		_ = bankRequestChangeCmd.MarkFlagRequired(n)
	}
	bankCmd.AddCommand(bankRequestsCmd, bankBanksCmd, bankBranchesCmd, bankAccountTypesCmd, bankRequestChangeCmd)
}

// bankChangePreview is what request-change shows before sending.
type bankChangePreview struct {
	BankCode     string `json:"bankCode"`
	BankName     string `json:"bankName"`
	BranchCode   string `json:"branchCode"`
	BranchName   string `json:"branchName"`
	AccountLast4 string `json:"accountLast4"`
	AccountType  string `json:"accountType"`
}

func runBankRequestChange(cmd *cobra.Command, _ []string) error {
	f := cmd.Flags()
	bankQ, _ := f.GetString("bank")
	branchQ, _ := f.GetString("branch")
	acct, _ := f.GetString("account-number")
	typeQ, _ := f.GetString("account-type")
	yes, _ := f.GetBool("yes")
	asJSON, _ := f.GetBool("json")
	acct = strings.TrimSpace(acct)
	if len(acct) < 5 || strings.ContainsAny(acct, " \t") {
		return errors.New("--account-number looks invalid")
	}

	c, _, err := authedClient()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	banks, err := c.BankRequestBanks(ctx)
	if err != nil {
		return sessionErr(err)
	}
	bank, err := pickRequestBank(banks, bankQ)
	if err != nil {
		return err
	}
	branches, err := c.BankRequestBranches(ctx, bank.Code)
	if err != nil {
		return sessionErr(err)
	}
	branch, err := pickRequestBranch(branches, branchQ, bank.Name)
	if err != nil {
		return err
	}
	types, err := c.BankRequestAccountTypes(ctx)
	if err != nil {
		return sessionErr(err)
	}
	accType, err := pickAccountType(types, typeQ)
	if err != nil {
		return err
	}

	body := bankChangeBody(bank, branch, accType, acct)
	prev := bankChangePreview{
		BankCode: bank.Code, BankName: bank.Name, BranchCode: branch.Code, BranchName: branch.Name,
		AccountLast4: last4Of(acct), AccountType: accType,
	}
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	if asJSON && !yes {
		fmt.Fprintln(errOut, "Dry run: nothing was requested. Re-run with --yes to send the request.")
		return writeJSON(out, prev)
	}
	if !asJSON {
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintf(tw, "Bank:\t%s (code %s)\nBranch:\t%s (code %s)\nAccount:\t••••%s %s\n", prev.BankName, prev.BankCode, prev.BranchName, prev.BranchCode, prev.AccountLast4, prev.AccountType)
		_ = tw.Flush()
	}
	if !yes {
		if err := confirmTyped(cmd.InOrStdin(), errOut, prev.AccountLast4, "request this bank account change", "nothing was requested"); err != nil {
			return err
		}
	}

	res, err := c.RequestBankChange(ctx, body)
	if err != nil {
		msg := strings.ReplaceAll(err.Error(), acct, "••••"+prev.AccountLast4)
		if errors.Is(err, meroshare.ErrUnauthorized) {
			return sessionErr(err)
		}
		var apiErr *meroshare.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 && apiErr.StatusCode != http.StatusRequestTimeout {
			return fmt.Errorf("request rejected; nothing was changed: %s", msg)
		}
		return fmt.Errorf("request result unknown (%s); check `meroshare-cli bank requests` before trying again", msg)
	}
	message := strings.TrimSpace(strings.ReplaceAll(res.Message, acct, "••••"+prev.AccountLast4))
	if message == "" {
		message = "Bank change request submitted."
	}
	if asJSON {
		return writeJSON(out, map[string]string{"status": "requested", "message": message})
	}
	fmt.Fprintln(out, message)
	return nil
}

// bankChangeBody builds the request the way the web app does: bankCode is
// the bank code as a number in a string, branchId the branch code as a number.
func bankChangeBody(bank meroshare.RequestBank, branch meroshare.RequestBranch, accType, acct string) meroshare.BankChangeBody {
	bankCode := bank.Code
	if n, err := strconv.Atoi(bank.Code); err == nil {
		bankCode = strconv.Itoa(n)
	}
	branchID, err := strconv.Atoi(branch.Code)
	if err != nil {
		branchID, _ = strconv.Atoi(string(branch.ID))
	}
	return meroshare.BankChangeBody{
		AccountNumber: acct, AccountType: accType, BankCode: bankCode, BankName: bank.Name,
		BranchID: branchID, BranchCode: branch.Code, BranchName: branch.Name,
	}
}

func sameCode(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if strings.EqualFold(a, b) {
		return true
	}
	x, err1 := strconv.Atoi(a)
	y, err2 := strconv.Atoi(b)
	return err1 == nil && err2 == nil && x == y
}

func pickRequestBank(banks []meroshare.RequestBank, q string) (meroshare.RequestBank, error) {
	q = strings.TrimSpace(q)
	for _, b := range banks {
		if sameCode(b.Code, q) {
			return b, nil
		}
	}
	var m []meroshare.RequestBank
	for _, b := range banks {
		if strings.Contains(strings.ToLower(b.Name), strings.ToLower(q)) {
			m = append(m, b)
		}
	}
	if len(m) == 1 {
		return m[0], nil
	}
	return meroshare.RequestBank{}, fmt.Errorf("bank %q matches %d banks; use a code from `meroshare-cli bank banks`", q, len(m))
}

func pickRequestBranch(branches []meroshare.RequestBranch, q, bank string) (meroshare.RequestBranch, error) {
	q = strings.TrimSpace(q)
	for _, b := range branches {
		if sameCode(b.Code, q) {
			return b, nil
		}
	}
	var m []meroshare.RequestBranch
	for _, b := range branches {
		if strings.Contains(strings.ToLower(b.Name), strings.ToLower(q)) {
			m = append(m, b)
		}
	}
	if len(m) == 1 {
		return m[0], nil
	}
	return meroshare.RequestBranch{}, fmt.Errorf("branch %q matches %d branches of %s; use a code from `meroshare-cli bank branches`", q, len(m), bank)
}

func pickAccountType(types []meroshare.RequestAccountType, q string) (string, error) {
	q = strings.TrimSpace(q)
	names := make([]string, len(types))
	for i, t := range types {
		if strings.EqualFold(t.Name, q) {
			return t.Name, nil
		}
		names[i] = t.Name
	}
	return "", fmt.Errorf("account type %q is not one of: %s", q, strings.Join(names, ", "))
}

func last4Of(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}
