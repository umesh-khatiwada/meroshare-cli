package meroshare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"meroshare-cli/internal/edis/edisfake"
)

func TestBankRequestReads(t *testing.T) {
	c, _ := edisClient(t)
	ctx := context.Background()
	reqs, err := c.BankChangeRequests(ctx)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("requests = %+v, %v", reqs, err)
	}
	r := reqs[0]
	if r.AccountLast4 != "9876" || r.BankName != "TEST BANK" || r.Status != "PENDING" || r.AccountType != "SAVING" {
		t.Fatalf("request = %+v", r)
	}
	b, _ := json.Marshal(reqs)
	if strings.Contains(string(b), edisfake.AccountNumber) {
		t.Fatalf("full account number leaked: %s", b)
	}
	banks, err := c.BankRequestBanks(ctx)
	if err != nil || len(banks) != 2 || banks[0].Code != "0042" || banks[0].ID != "7" {
		t.Fatalf("banks = %+v, %v", banks, err)
	}
	branches, err := c.BankRequestBranches(ctx, "0042")
	if err != nil || len(branches) != 2 || branches[0].Code != "001" {
		t.Fatalf("branches = %+v, %v", branches, err)
	}
	types, err := c.BankRequestAccountTypes(ctx)
	if err != nil || len(types) != 2 || types[0].Name != "SAVING" {
		t.Fatalf("types = %+v, %v", types, err)
	}
	if _, err := c.BankRequestBranches(ctx, " "); err == nil {
		t.Fatal("empty bank code must fail")
	}
}

func TestRequestBankChangeBody(t *testing.T) {
	c, f := edisClient(t)
	res, err := c.RequestBankChange(context.Background(), BankChangeBody{
		AccountNumber: edisfake.AccountNumber, AccountType: "SAVING", BankCode: "42", BankName: "TEST BANK",
		BranchID: 1, BranchCode: "001", BranchName: "MAIN",
	})
	if err != nil || res.Message == "" {
		t.Fatalf("res = %+v, %v", res, err)
	}
	if len(f.BankChangeBodies) != 1 {
		t.Fatalf("posts = %d", len(f.BankChangeBodies))
	}
	jsonEqual(t, f.BankChangeBodies[0], `{"accountNumber":"00100000009876","accountType":"SAVING","bankCode":"42","bankName":"TEST BANK","branchId":1,"branchCode":"001","branchName":"MAIN"}`)
	if _, err := c.RequestBankChange(context.Background(), BankChangeBody{}); err == nil || len(f.BankChangeBodies) != 1 {
		t.Fatalf("incomplete body must fail locally: %v", err)
	}
}

func TestBankRequestFailures(t *testing.T) {
	ctx := context.Background()
	c, _ := edisClient(t)
	c.Token = "expired"
	if _, err := c.BankChangeRequests(ctx); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expired: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"Existing information cannot be request."}`))
			return
		}
		_, _ = w.Write([]byte(`[{"name":`))
	}))
	t.Cleanup(srv.Close)
	c = New(srv.URL + "/api/meroShare/")
	c.Token = "t"
	if _, err := c.BankRequestBanks(ctx); err == nil {
		t.Fatal("malformed banks must fail")
	}
	if _, err := c.BankRequestAccountTypes(ctx); err == nil {
		t.Fatal("malformed types must fail")
	}
	_, err := c.RequestBankChange(ctx, BankChangeBody{AccountNumber: "1", AccountType: "S", BankCode: "1", BranchCode: "1"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest || !strings.Contains(err.Error(), "Existing information") {
		t.Fatalf("err = %v", err)
	}
}
