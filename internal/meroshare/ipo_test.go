package meroshare

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func authed(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(srv.URL + "/api/meroShare/")
	c.Token = "tok"
	return c
}

func TestIPOReadMethods(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "tok" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/meroShare/companyShare/applicableIssue/":
			_, _ = w.Write([]byte(`{"object":[{"companyShareId":1,"scrip":"EXAMPLE","action":"edit"}],"totalCount":1}`))
		case "/api/meroShare/active/1":
			_, _ = w.Write([]byte(`{"companyShareId":1,"minUnit":10,"maxUnit":100,"multipleOf":10,"sharePerUnit":100}`))
		case "/api/meroShare/bank/":
			_, _ = w.Write([]byte(`[{"id":44,"code":"2301","name":"TEST BANK"}]`))
		case "/api/meroShare/bank/44":
			_, _ = w.Write([]byte(`[{"id":9,"accountNumber":"0001234","accountBranchId":5,"accountTypeId":1}]`))
		case "/api/meroShare/applicantForm/active/search/":
			_, _ = w.Write([]byte(`{"object":[{"applicantFormId":7,"companyShareId":1,"scrip":"EXAMPLE","statusName":"TRANSACTION_SUCCESS"}]}`))
		case "/api/meroShare/applicantForm/report/detail/7":
			_, _ = w.Write([]byte(`{"statusName":"Alloted","appliedKitta":10,"receivedKitta":10}`))
		case "/api/meroShareView/myPortfolio/":
			_, _ = w.Write([]byte(`{"meroShareMyPortfolio":[{"script":"EXAMPLE","currentBalance":10}],"totalItems":1,"totalValueOfLastTransPrice":2000}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()
	if is, err := c.OpenIssues(ctx); err != nil || len(is) != 1 || is[0].Action != "edit" {
		t.Errorf("OpenIssues = %+v, %v", is, err)
	}
	if d, err := c.IssueDetail(ctx, 1); err != nil || d.MinUnit != 10 || d.PricePerUnit != 100 {
		t.Errorf("IssueDetail = %+v, %v", d, err)
	}
	if b, err := c.Banks(ctx); err != nil || len(b) != 1 || b[0].Code != "2301" {
		t.Errorf("Banks = %+v, %v", b, err)
	}
	if a, err := c.BankAccounts(ctx, 44); err != nil || len(a) != 1 || a[0].ID != 9 {
		t.Errorf("BankAccounts = %+v, %v", a, err)
	}
	if a, err := c.Applications(ctx); err != nil || len(a) != 1 || a[0].ApplicantFormID != 7 {
		t.Errorf("Applications = %+v, %v", a, err)
	}
	if d, err := c.ApplicationDetail(ctx, 7); err != nil || d.ReceivedKitta != 10 {
		t.Errorf("ApplicationDetail = %+v, %v", d, err)
	}
	if p, err := c.Portfolio(ctx, "1301000000000000", "13700"); err != nil || len(p.Holdings) != 1 || p.TotalAtLast != 2000 {
		t.Errorf("Portfolio = %+v, %v", p, err)
	}
}

func TestIPOMethodsUnauthorized(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) })
	ctx := context.Background()
	checks := map[string]error{}
	_, checks["OpenIssues"] = c.OpenIssues(ctx)
	_, checks["IssueDetail"] = c.IssueDetail(ctx, 1)
	_, checks["Banks"] = c.Banks(ctx)
	_, checks["BankAccounts"] = c.BankAccounts(ctx, 1)
	_, checks["Applications"] = c.Applications(ctx)
	_, checks["ApplicationDetail"] = c.ApplicationDetail(ctx, 1)
	_, checks["Portfolio"] = c.Portfolio(ctx, "d", "c")
	_, checks["Apply"] = c.Apply(ctx, ApplyRequest{})
	for name, err := range checks {
		if !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: err = %v, want ErrUnauthorized", name, err)
		}
	}
}

func TestApplyRejected(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"message":"Invalid transaction PIN"}`))
	})
	_, err := c.Apply(context.Background(), ApplyRequest{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 || !strings.Contains(err.Error(), "Invalid transaction PIN") {
		t.Fatalf("err = %v", err)
	}
}

func TestValidateKitta(t *testing.T) {
	d := &IssueDetail{MinUnit: 10, MaxUnit: 100, MultipleOf: 10}
	for kitta, ok := range map[int]bool{10: true, 50: true, 100: true, 0: false, -10: false, 5: false, 110: false, 15: false} {
		if err := ValidateKitta(d, kitta); (err == nil) != ok {
			t.Errorf("ValidateKitta(%d) = %v, want ok=%v", kitta, err, ok)
		}
	}
}

func TestBaseURLWithoutTrailingSlash(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Authorization", "tok")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	for _, c := range []*Client{New(srv.URL + "/api/meroShare"), {BaseURL: srv.URL + "/api/meroShare", HTTP: http.DefaultClient}} {
		paths = nil
		if _, err := c.Login(context.Background(), 1, "u", "p"); err != nil {
			t.Fatal(err)
		}
		_, _ = c.Portfolio(context.Background(), "d", "c")
		if len(paths) != 2 || paths[0] != "/api/meroShare/auth/" || paths[1] != "/api/meroShareView/myPortfolio/" {
			t.Fatalf("paths = %v", paths)
		}
	}
}
