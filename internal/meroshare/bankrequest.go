package meroshare

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Bank-change requests (the demat account's cash-dividend bank account) live
// under the API root (…/api/bankRequest/), hence the "../" prefix.
const bankRequestRoot = "../bankRequest/"

// BankChangeRequest is a past request to change the demat's bank account.
// Only the last four digits of the account number are kept.
type BankChangeRequest struct {
	BOID         edisStr `json:"boid"`
	Name         string  `json:"name"`
	BankName     string  `json:"bankName"`
	BranchName   string  `json:"branchName"`
	AccountLast4 string  `json:"accountLast4"`
	AccountType  string  `json:"accountType"`
	Status       string  `json:"status"`
	CreatedDate  edisStr `json:"createdDate"`
}

type bankChangeRequestWire struct {
	BOID          edisStr `json:"boid"`
	Name          string  `json:"name"`
	AccountNumber edisStr `json:"accountNumber"`
	CreatedDate   edisStr `json:"createdDate"`
	Bank          struct {
		Name string `json:"name"`
	} `json:"bank"`
	Branch struct {
		Name string `json:"name"`
	} `json:"branch"`
	AccountType struct {
		Name string `json:"name"`
	} `json:"accountType"`
	Status struct {
		Name string `json:"name"`
	} `json:"status"`
}

// RequestBank is a bank that a bank-change request can point to. Code is
// what branches are looked up by and what the request sends as bankCode.
type RequestBank struct {
	ID   edisStr `json:"id"`
	Code string  `json:"code"`
	Name string  `json:"name"`
}

// RequestBranch is a branch of a RequestBank.
type RequestBranch struct {
	ID   edisStr `json:"id"`
	Code string  `json:"code"`
	Name string  `json:"name"`
}

// RequestAccountType is an account type (e.g. saving) for a bank-change request.
type RequestAccountType struct {
	ID   edisStr `json:"id"`
	Name string  `json:"name"`
}

// BankChangeBody is the body of a bank-change request, as the web app sends
// it: bankCode is the bank's code without leading zeros, branchId the branch
// code as a number, accountType the account type name.
type BankChangeBody struct {
	AccountNumber string `json:"accountNumber"`
	AccountType   string `json:"accountType"`
	BankCode      string `json:"bankCode"`
	BankName      string `json:"bankName"`
	BranchID      int    `json:"branchId"`
	BranchCode    string `json:"branchCode"`
	BranchName    string `json:"branchName"`
}

// BankChangeResult is the server's reply to a bank-change request.
type BankChangeResult struct {
	Message string `json:"message"`
}

// BankChangeRequests lists the user's bank-change requests.
func (c *Client) BankChangeRequests(ctx context.Context) ([]BankChangeRequest, error) {
	var wire []bankChangeRequestWire
	if _, err := c.do(ctx, http.MethodGet, bankRequestRoot, nil, &wire, true); err != nil {
		return nil, fmt.Errorf("list bank change requests: %w", err)
	}
	out := make([]BankChangeRequest, len(wire))
	for i, w := range wire {
		out[i] = BankChangeRequest{
			BOID: w.BOID, Name: w.Name, BankName: w.Bank.Name, BranchName: w.Branch.Name,
			AccountLast4: last4Digits(string(w.AccountNumber)), AccountType: w.AccountType.Name,
			Status: w.Status.Name, CreatedDate: w.CreatedDate,
		}
	}
	return out, nil
}

// BankRequestBanks lists banks a bank-change request can point to.
func (c *Client) BankRequestBanks(ctx context.Context) ([]RequestBank, error) {
	var out []RequestBank
	if _, err := c.do(ctx, http.MethodGet, bankRequestRoot+"bank/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("list banks: %w", err)
	}
	for i := range out {
		out[i].Code = strings.TrimSpace(out[i].Code)
	}
	return nonNil(out), nil
}

// BankRequestBranches lists the branches of the bank with bankCode.
func (c *Client) BankRequestBranches(ctx context.Context, bankCode string) ([]RequestBranch, error) {
	bankCode = strings.TrimSpace(bankCode)
	if bankCode == "" {
		return nil, errors.New("bank code is required")
	}
	var out []RequestBranch
	if _, err := c.do(ctx, http.MethodGet, bankRequestRoot+"branch/"+url.PathEscape(bankCode), nil, &out, true); err != nil {
		return nil, fmt.Errorf("list branches of bank %s: %w", bankCode, err)
	}
	for i := range out {
		out[i].Code = strings.TrimSpace(out[i].Code)
	}
	return nonNil(out), nil
}

// BankRequestAccountTypes lists account types for a bank-change request.
func (c *Client) BankRequestAccountTypes(ctx context.Context) ([]RequestAccountType, error) {
	var out []RequestAccountType
	if _, err := c.do(ctx, http.MethodGet, bankRequestRoot+"accountType/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("list account types: %w", err)
	}
	return nonNil(out), nil
}

// RequestBankChange submits a bank-change request. It sends exactly one
// request and never retries.
func (c *Client) RequestBankChange(ctx context.Context, b BankChangeBody) (*BankChangeResult, error) {
	if b.AccountNumber == "" || b.AccountType == "" || b.BankCode == "" || b.BranchCode == "" {
		return nil, errors.New("bank change request: account number, account type, bank and branch are required")
	}
	var out BankChangeResult
	if _, err := c.do(ctx, http.MethodPost, bankRequestRoot, b, &out, true); err != nil {
		return nil, fmt.Errorf("bank change request: %w", err)
	}
	return &out, nil
}

func last4Digits(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}
