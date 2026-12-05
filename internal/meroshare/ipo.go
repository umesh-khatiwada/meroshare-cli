package meroshare

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
)

// Issue is a share issue (IPO, FPO, right share …) open to the logged-in user.
type Issue struct {
	CompanyShareID int    `json:"companyShareId"`
	Scrip          string `json:"scrip"`
	CompanyName    string `json:"companyName"`
	ShareType      string `json:"shareTypeName"`
	ShareGroup     string `json:"shareGroupName"`
	SubGroup       string `json:"subGroup"`
	OpenDate       string `json:"issueOpenDate"`
	CloseDate      string `json:"issueCloseDate"`
	Status         string `json:"statusName"`
	// Action is non-empty (e.g. "edit", "inProcess") once the user has applied.
	Action string `json:"action,omitempty"`
}

// IssueDetail holds the application limits for an issue.
type IssueDetail struct {
	CompanyShareID int     `json:"companyShareId"`
	Scrip          string  `json:"scrip"`
	CompanyName    string  `json:"companyName"`
	ShareType      string  `json:"shareTypeName"`
	MinUnit        int     `json:"minUnit"`
	MaxUnit        int     `json:"maxUnit"`
	MultipleOf     int     `json:"multipleOf"`
	PricePerUnit   float64 `json:"sharePerUnit"`
	OpenDate       string  `json:"minIssueOpenDateStr"`
	CloseDate      string  `json:"maxIssueCloseDateStr"`
	// OpenAt / CloseAt are the machine-readable window, e.g. "2026-12-09T11:15:00Z".
	OpenAt  string `json:"minIssueOpenDate"`
	CloseAt string `json:"maxIssueCloseDate"`
}

// Bank is a bank linked to the user's MeroShare account.
type Bank struct {
	ID   int    `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// BankAccount is an account at a linked bank. ID is the MeroShare customerId.
type BankAccount struct {
	ID              int    `json:"id"`
	AccountNumber   string `json:"accountNumber"`
	AccountBranchID int    `json:"accountBranchId"`
	AccountTypeID   int    `json:"accountTypeId"`
	AccountTypeName string `json:"accountTypeName"`
	BranchName      string `json:"branchName"`
}

// Application is one entry in the user's application history.
type Application struct {
	ApplicantFormID int    `json:"applicantFormId"`
	CompanyShareID  int    `json:"companyShareId"`
	Scrip           string `json:"scrip"`
	CompanyName     string `json:"companyName"`
	ShareType       string `json:"shareTypeName"`
	SubGroup        string `json:"subGroup"`
	Status          string `json:"statusName"`
	// Action is the follow-up the web app offers, e.g. "reapply" or "edit".
	Action string `json:"action,omitempty"`
}

// ApplicationDetail is the report for one application, including allotment.
type ApplicationDetail struct {
	ApplicantFormID int     `json:"applicantFormId"`
	CompanyShareID  int     `json:"companyShareId"`
	Status          string  `json:"statusName"`
	Stage           string  `json:"stageName"`
	Remark          string  `json:"meroshareRemark"`
	AppliedKitta    int     `json:"appliedKitta"`
	ReceivedKitta   int     `json:"receivedKitta"`
	Amount          float64 `json:"amount"`
	AppliedDate     string  `json:"appliedDate"`
	// Action is the follow-up the web app offers, e.g. "reapply" or "edit".
	Action string `json:"action,omitempty"`
}

// Holding is one scrip in the user's portfolio.
type Holding struct {
	Scrip           string  `json:"script"`
	Description     string  `json:"scriptDesc"`
	Units           float64 `json:"currentBalance"`
	LastPrice       string  `json:"lastTransactionPrice"`
	PreviousClose   string  `json:"previousClosingPrice"`
	ValueAtLast     float64 `json:"valueOfLastTransPrice"`
	ValueAtPrevious float64 `json:"valueOfPrevClosingPrice"`
}

// Portfolio is the user's holdings with totals.
type Portfolio struct {
	Holdings        []Holding `json:"holdings"`
	TotalAtLast     float64   `json:"totalValueAtLastPrice"`
	TotalAtPrevious float64   `json:"totalValueAtPreviousClose"`
}

// ApplyRequest is the body of an IPO application.
type ApplyRequest struct {
	Demat           string `json:"demat"`
	BOID            string `json:"boid"`
	AccountNumber   string `json:"accountNumber"`
	CustomerID      int    `json:"customerId"`
	AccountBranchID int    `json:"accountBranchId"`
	AccountTypeID   int    `json:"accountTypeId"`
	AppliedKitta    string `json:"appliedKitta"`
	CRN             string `json:"crnNumber"`
	TransactionPIN  string `json:"transactionPIN"`
	CompanyShareID  string `json:"companyShareId"`
	BankID          string `json:"bankId"`
}

// ApplyResult is the server's reply to an application.
type ApplyResult struct {
	Message string `json:"message"`
	Status  string `json:"status"`
}

type searchResponse[T any] struct {
	Object     []T `json:"object"`
	TotalCount int `json:"totalCount"`
}

// OpenIssues lists issues currently open to the user.
func (c *Client) OpenIssues(ctx context.Context) ([]Issue, error) {
	body := map[string]any{
		"filterFieldParams": []map[string]string{
			{"key": "companyIssue.companyISIN.script", "alias": "Scrip"},
			{"key": "companyIssue.companyISIN.company.name", "alias": "Company Name"},
			{"key": "companyIssue.assignedToClient.name", "value": "", "alias": "Issue Manager"},
		},
		"page": 1, "size": 200,
		"searchRoleViewConstants": "VIEW_APPLICABLE_SHARE",
		"filterDateParams": []map[string]string{
			{"key": "minIssueOpenDate", "condition": "", "alias": "", "value": ""},
			{"key": "maxIssueCloseDate", "condition": "", "alias": "", "value": ""},
		},
	}
	var out searchResponse[Issue]
	if _, err := c.do(ctx, http.MethodPost, "companyShare/applicableIssue/", body, &out, true); err != nil {
		return nil, fmt.Errorf("list open issues: %w", err)
	}
	return nonNil(out.Object), nil
}

// IssueDetail returns unit limits and price for an issue.
func (c *Client) IssueDetail(ctx context.Context, companyShareID int) (*IssueDetail, error) {
	var out IssueDetail
	if _, err := c.do(ctx, http.MethodGet, "active/"+strconv.Itoa(companyShareID), nil, &out, true); err != nil {
		return nil, fmt.Errorf("issue detail: %w", err)
	}
	return &out, nil
}

// Banks lists banks linked to the account.
func (c *Client) Banks(ctx context.Context) ([]Bank, error) {
	var out []Bank
	if _, err := c.do(ctx, http.MethodGet, "bank/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("list banks: %w", err)
	}
	return nonNil(out), nil
}

// BankAccounts lists the user's accounts at a linked bank.
func (c *Client) BankAccounts(ctx context.Context, bankID int) ([]BankAccount, error) {
	var out []BankAccount
	if _, err := c.do(ctx, http.MethodGet, "bank/"+strconv.Itoa(bankID), nil, &out, true); err != nil {
		return nil, fmt.Errorf("bank accounts: %w", err)
	}
	return nonNil(out), nil
}

// Applications lists the user's application history, newest first.
func (c *Client) Applications(ctx context.Context) ([]Application, error) {
	body := map[string]any{
		"filterFieldParams": []map[string]string{
			{"key": "companyShare.companyIssue.companyISIN.script", "alias": "Scrip"},
			{"key": "companyShare.companyIssue.companyISIN.company.name", "alias": "Company Name"},
		},
		"page": 1, "size": 200,
		"searchRoleViewConstants": "VIEW_APPLICANT_FORM_COMPLETE",
		"filterDateParams": []map[string]string{
			{"key": "appliedDate", "condition": "", "alias": "", "value": ""},
			{"key": "appliedDate", "condition": "", "alias": "", "value": ""},
		},
	}
	var out searchResponse[Application]
	if _, err := c.do(ctx, http.MethodPost, "applicantForm/active/search/", body, &out, true); err != nil {
		return nil, fmt.Errorf("list applications: %w", err)
	}
	return nonNil(out.Object), nil
}

// ApplicationDetail returns the report (status, allotment) for one application.
func (c *Client) ApplicationDetail(ctx context.Context, applicantFormID int) (*ApplicationDetail, error) {
	var out ApplicationDetail
	if _, err := c.do(ctx, http.MethodGet, "applicantForm/report/detail/"+strconv.Itoa(applicantFormID), nil, &out, true); err != nil {
		return nil, fmt.Errorf("application detail: %w", err)
	}
	return &out, nil
}

// Portfolio returns all holdings for a demat account.
func (c *Client) Portfolio(ctx context.Context, demat, clientCode string) (*Portfolio, error) {
	const size = 200
	p := &Portfolio{Holdings: []Holding{}}
	for page := 1; ; page++ {
		body := map[string]any{
			"sortBy": "script", "demat": []string{demat}, "clientCode": clientCode,
			"page": page, "size": size, "sortAsc": true,
		}
		var out struct {
			Holdings        []Holding `json:"meroShareMyPortfolio"`
			TotalItems      int       `json:"totalItems"`
			TotalAtLast     float64   `json:"totalValueOfLastTransPrice"`
			TotalAtPrevious float64   `json:"totalValueOfPrevClosingPrice"`
		}
		if _, err := c.do(ctx, http.MethodPost, "../meroShareView/myPortfolio/", body, &out, true); err != nil {
			return nil, fmt.Errorf("portfolio: %w", err)
		}
		p.Holdings = append(p.Holdings, out.Holdings...)
		p.TotalAtLast, p.TotalAtPrevious = out.TotalAtLast, out.TotalAtPrevious
		if len(out.Holdings) < size || len(p.Holdings) >= out.TotalItems {
			return p, nil
		}
	}
}

// Apply submits an IPO application. This blocks real money in the bank account.
//
// The request shape follows the MeroShare web app's applicantForm/share/apply
// call; it has been verified against fakes only, not the live backend.
func (c *Client) Apply(ctx context.Context, r ApplyRequest) (*ApplyResult, error) {
	var out ApplyResult
	if _, err := c.do(ctx, http.MethodPost, "applicantForm/share/apply", r, &out, true); err != nil {
		return nil, fmt.Errorf("apply: %w", err)
	}
	return &out, nil
}

// ValidateKitta checks a unit count against an issue's limits.
func ValidateKitta(d *IssueDetail, kitta int) error {
	switch {
	case kitta <= 0:
		return fmt.Errorf("kitta must be positive")
	case d.MinUnit > 0 && kitta < d.MinUnit:
		return fmt.Errorf("kitta %d is below the minimum of %d", kitta, d.MinUnit)
	case d.MaxUnit > 0 && kitta > d.MaxUnit:
		return fmt.Errorf("kitta %d is above the maximum of %d", kitta, d.MaxUnit)
	case d.MultipleOf > 1 && kitta%d.MultipleOf != 0:
		return fmt.Errorf("kitta must be a multiple of %d", d.MultipleOf)
	}
	return nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
