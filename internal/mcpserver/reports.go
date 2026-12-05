package mcpserver

import (
	"context"
	"errors"

	"meroshare-cli/internal/meroshare"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerReportTools adds the read-only account report tools.
func registerReportTools(s *mcp.Server) {
	ro := func(title string) *mcp.ToolAnnotations {
		return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true}
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "transactions",
		Description: "Demat transaction history (date, scrip, credit, debit, balance after, description). " +
			"Filter by scrip OR by a from/to date range (YYYY-MM-DD); with a scrip the dates are ignored. Paginated.",
		Annotations: ro("Transaction history"),
	}, transactions)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "share_balance",
		Description: "Demat share balance per scrip: current, free, pledged, locked-in, frozen and demat-pending units.",
		Annotations: ro("Share balance"),
	}, shareBalance)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "pledges",
		Description: "Shares the user has pledged (default) or, with pledgee=true, shares pledged to the user: scrip, quantity, value, counterparty BOID, agreement, dates, status.",
		Annotations: ro("Pledges"),
	}, pledges)
	mcp.AddTool(s, &mcp.Tool{
		Name: "wacc_report",
		Description: "Weighted average cost (WACC). Without a scrip: WACC of every scrip and whether any purchase source is pending. " +
			"With a scrip: its purchase records (id, date, quantity, rate, source) and WACC summary; with statement=true also its WACC statement.",
		Annotations: ro("WACC report"),
	}, waccReport)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "wacc_pending",
		Description: "Scrips whose purchase source / WACC is still pending (all=true lists every scrip in My Purchase).",
		Annotations: ro("Pending WACC scrips"),
	}, waccPending)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "purchase_history",
		Description: "Purchase history and WACC after it for a scrip's purchase records (optionally one record id from wacc_report).",
		Annotations: ro("Purchase history"),
	}, purchaseHistory)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "holding_periods",
		Description: "My Holdings: without a scrip, the scrips available; with a scrip (or ISIN), its lots with credit date, holding days, short/long-term flag and a summary.",
		Annotations: ro("Holding periods"),
	}, holdingPeriods)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "activity_log",
		Description: "Account activity log (logins etc.): date, IP address, browser, description. Optional from/to (YYYY-MM-DD). Paginated.",
		Annotations: ro("Activity log"),
	}, activityLog)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "payment_history",
		Description: "Payment and renewal history: date, partner, type, MeroShare/demat renewal year, amount, status. Optional from/to (YYYY-MM-DD). Paginated.",
		Annotations: ro("Payment history"),
	}, paymentHistory)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "demat_reversals",
		Description: "Demat reversal records: date, type, reversal count, description, remarks. Optional from/to (YYYY-MM-DD). Paginated.",
		Annotations: ro("Demat reversals"),
	}, dematReversals)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "dashboard",
		Description: "MeroShare dashboard: issues closing soon (days remaining), open issues, CDSC notices and the account expiry message.",
		Annotations: ro("Dashboard"),
	}, dashboard)
}

// reportClient returns an authenticated client and the user's profile.
func reportClient(ctx context.Context) (*meroshare.Client, *meroshare.OwnDetail, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	me, err := c.OwnDetail(ctx)
	if err != nil {
		return nil, nil, authErr(err)
	}
	return c, me, nil
}

// TransactionsInput is the input of transactions.
type TransactionsInput struct {
	Scrip string `json:"scrip,omitempty" jsonschema:"only this scrip (dates are then ignored)"`
	From  string `json:"from,omitempty" jsonschema:"start date YYYY-MM-DD"`
	To    string `json:"to,omitempty" jsonschema:"end date YYYY-MM-DD"`
	Page  int    `json:"page,omitempty" jsonschema:"page number, default 1"`
	Size  int    `json:"size,omitempty" jsonschema:"page size, default 200"`
}

func transactions(ctx context.Context, _ *mcp.CallToolRequest, in TransactionsInput) (*mcp.CallToolResult, *meroshare.TransactionPage, error) {
	c, me, err := reportClient(ctx)
	if err != nil {
		return nil, nil, err
	}
	p, err := c.Transactions(ctx, meroshare.TransactionQuery{
		Demat: me.Demat, ClientCode: me.ClientCode, Scrip: in.Scrip,
		From: in.From, To: in.To, Page: in.Page, Size: in.Size,
	})
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, p, nil
}

// ScripInput is an optional scrip filter.
type ScripInput struct {
	Scrip string `json:"scrip,omitempty" jsonschema:"optional scrip filter"`
}

// ShareBalanceOutput is the output of share_balance.
type ShareBalanceOutput struct {
	Shares []meroshare.ShareBalance `json:"shares"`
}

func shareBalance(ctx context.Context, _ *mcp.CallToolRequest, in ScripInput) (*mcp.CallToolResult, ShareBalanceOutput, error) {
	c, me, err := reportClient(ctx)
	if err != nil {
		return nil, ShareBalanceOutput{}, err
	}
	rows, err := c.ShareBalances(ctx, me.Demat, me.ClientCode, in.Scrip)
	if err != nil {
		return nil, ShareBalanceOutput{}, authErr(err)
	}
	return nil, ShareBalanceOutput{Shares: rows}, nil
}

// PledgesInput is the input of pledges.
type PledgesInput struct {
	Pledgee bool   `json:"pledgee,omitempty" jsonschema:"true for shares pledged to the user instead of by the user"`
	Scrip   string `json:"scrip,omitempty" jsonschema:"optional scrip filter"`
}

// PledgesOutput is the output of pledges.
type PledgesOutput struct {
	Pledges []meroshare.Pledge `json:"pledges"`
}

func pledges(ctx context.Context, _ *mcp.CallToolRequest, in PledgesInput) (*mcp.CallToolResult, PledgesOutput, error) {
	c, me, err := reportClient(ctx)
	if err != nil {
		return nil, PledgesOutput{}, err
	}
	rows, err := c.Pledges(ctx, me.Demat, in.Pledgee, in.Scrip)
	if err != nil {
		return nil, PledgesOutput{}, authErr(err)
	}
	return nil, PledgesOutput{Pledges: rows}, nil
}

// WaccInput is the input of wacc_report.
type WaccInput struct {
	Scrip     string `json:"scrip,omitempty" jsonschema:"optional scrip for its purchase records and WACC"`
	Statement bool   `json:"statement,omitempty" jsonschema:"with a scrip, also return its WACC statement"`
}

// WaccOutput is the output of wacc_report: Report without a scrip,
// Purchase (and Statement) with one.
type WaccOutput struct {
	Report    *meroshare.WaccReport          `json:"report,omitempty"`
	Purchase  *meroshare.MyPurchase          `json:"purchase,omitempty"`
	Statement []meroshare.WaccStatementEntry `json:"statement,omitempty"`
}

func waccReport(ctx context.Context, _ *mcp.CallToolRequest, in WaccInput) (*mcp.CallToolResult, WaccOutput, error) {
	if in.Statement && in.Scrip == "" {
		return nil, WaccOutput{}, errors.New("statement needs a scrip")
	}
	c, me, err := reportClient(ctx)
	if err != nil {
		return nil, WaccOutput{}, err
	}
	var out WaccOutput
	if in.Scrip == "" {
		if out.Report, err = c.WaccReport(ctx, me.Demat); err != nil {
			return nil, WaccOutput{}, authErr(err)
		}
		return nil, out, nil
	}
	if out.Purchase, err = c.MyPurchase(ctx, me.Demat, in.Scrip); err != nil {
		return nil, WaccOutput{}, authErr(err)
	}
	if in.Statement {
		if out.Statement, err = c.WaccStatement(ctx, me.Demat, in.Scrip); err != nil {
			return nil, WaccOutput{}, authErr(err)
		}
	}
	return nil, out, nil
}

// WaccPendingInput is the input of wacc_pending.
type WaccPendingInput struct {
	All bool `json:"all,omitempty" jsonschema:"list every scrip, not only pending ones"`
}

// WaccPendingOutput is the output of wacc_pending.
type WaccPendingOutput struct {
	Scrips []string `json:"scrips"`
}

func waccPending(ctx context.Context, _ *mcp.CallToolRequest, in WaccPendingInput) (*mcp.CallToolResult, WaccPendingOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, WaccPendingOutput{}, err
	}
	s, err := c.WaccScrips(ctx, in.All)
	if err != nil {
		return nil, WaccPendingOutput{}, authErr(err)
	}
	return nil, WaccPendingOutput{Scrips: s}, nil
}

// PurchaseHistoryInput is the input of purchase_history.
type PurchaseHistoryInput struct {
	Scrip string `json:"scrip" jsonschema:"scrip symbol"`
	ID    int64  `json:"id,omitempty" jsonschema:"optional purchase record id from wacc_report"`
}

// PurchaseHistoryOutput is the output of purchase_history.
type PurchaseHistoryOutput struct {
	Items []meroshare.PurchaseHistoryItem `json:"items"`
}

func purchaseHistory(ctx context.Context, _ *mcp.CallToolRequest, in PurchaseHistoryInput) (*mcp.CallToolResult, PurchaseHistoryOutput, error) {
	if in.Scrip == "" {
		return nil, PurchaseHistoryOutput{}, errors.New("scrip is required")
	}
	c, me, err := reportClient(ctx)
	if err != nil {
		return nil, PurchaseHistoryOutput{}, err
	}
	items, err := c.PurchaseHistories(ctx, me.Demat, in.Scrip, in.ID)
	if err != nil {
		return nil, PurchaseHistoryOutput{}, authErr(err)
	}
	return nil, PurchaseHistoryOutput{Items: items}, nil
}

// HoldingPeriodsInput is the input of holding_periods.
type HoldingPeriodsInput struct {
	Scrip       string `json:"scrip,omitempty" jsonschema:"scrip or ISIN; omit to list available scrips"`
	SummaryOnly bool   `json:"summary_only,omitempty" jsonschema:"with a scrip, return only the summary"`
}

// HoldingPeriodsOutput is the output of holding_periods.
type HoldingPeriodsOutput struct {
	Scrips  []meroshare.HoldingScrip `json:"scrips,omitempty"`
	Holding *meroshare.HoldingReport `json:"holding,omitempty"`
}

func holdingPeriods(ctx context.Context, _ *mcp.CallToolRequest, in HoldingPeriodsInput) (*mcp.CallToolResult, HoldingPeriodsOutput, error) {
	if in.Scrip == "" {
		c, err := authedClient()
		if err != nil {
			return nil, HoldingPeriodsOutput{}, err
		}
		s, err := c.HoldingScrips(ctx)
		if err != nil {
			return nil, HoldingPeriodsOutput{}, authErr(err)
		}
		return nil, HoldingPeriodsOutput{Scrips: s}, nil
	}
	c, me, err := reportClient(ctx)
	if err != nil {
		return nil, HoldingPeriodsOutput{}, err
	}
	rep, err := c.HoldingReport(ctx, me.Demat, in.Scrip, in.SummaryOnly)
	if err != nil {
		return nil, HoldingPeriodsOutput{}, authErr(err)
	}
	return nil, HoldingPeriodsOutput{Holding: rep}, nil
}

// DateRangeInput is a date-filtered, paginated report query.
type DateRangeInput struct {
	From string `json:"from,omitempty" jsonschema:"start date YYYY-MM-DD"`
	To   string `json:"to,omitempty" jsonschema:"end date YYYY-MM-DD"`
	Page int    `json:"page,omitempty" jsonschema:"page number, default 1"`
	Size int    `json:"size,omitempty" jsonschema:"page size, default 200"`
}

func (in DateRangeInput) query() meroshare.DateQuery {
	return meroshare.DateQuery{From: in.From, To: in.To, Page: in.Page, Size: in.Size}
}

func activityLog(ctx context.Context, _ *mcp.CallToolRequest, in DateRangeInput) (*mcp.CallToolResult, *meroshare.ActivityLogPage, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	p, err := c.ActivityLog(ctx, in.query())
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, p, nil
}

func paymentHistory(ctx context.Context, _ *mcp.CallToolRequest, in DateRangeInput) (*mcp.CallToolResult, *meroshare.PaymentPage, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	p, err := c.PaymentHistory(ctx, in.query())
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, p, nil
}

func dematReversals(ctx context.Context, _ *mcp.CallToolRequest, in DateRangeInput) (*mcp.CallToolResult, *meroshare.DematReversalPage, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	p, err := c.DematReversals(ctx, in.query())
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, p, nil
}

func dashboard(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *meroshare.Dashboard, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	d, err := c.Dashboard(ctx)
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, d, nil
}
