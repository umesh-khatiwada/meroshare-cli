package meroshare

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestReapplyFormAcceptsStringsAndNumbers(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/meroShare/applicantForm/reapply/803" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"id":55,"applicantFormId":"7001","demat":"1301000000000000","boid":"00000000","accountNumber":"00100000001234",
			"customerId":900,"accountBranchId":"5","accountTypeId":1,"bankId":"44","appliedKitta":"10","statusName":"Rejected"}`))
	})
	f, err := c.ReapplyForm(context.Background(), 803)
	if err != nil {
		t.Fatal(err)
	}
	if f.ID != 55 || f.ApplicantFormID != 7001 || f.BankID != 44 || f.AppliedKitta != 10 || f.AccountBranchID != 5 || f.CustomerID != 900 {
		t.Fatalf("form = %+v", f)
	}
}

func TestReapplyAndEditBodies(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	c := authed(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		var m map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &m)
		bodies = append(bodies, m)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"message":"Share has been applied successfully."}`))
	})
	req := ApplyRequest{Demat: "1301000000000000", BOID: "00000000", AccountNumber: "00100000001234", CustomerID: 900,
		AccountBranchID: 5, AccountTypeID: 1, AppliedKitta: "10", CRN: "CRN", TransactionPIN: "0000", CompanyShareID: "803", BankID: "44"}
	ctx := context.Background()
	if res, err := c.Reapply(ctx, 7001, req); err != nil || !strings.Contains(res.Message, "successfully") {
		t.Fatalf("reapply: %v %v", res, err)
	}
	if _, err := c.EditApplication(ctx, 7001, EditRequest{ApplyRequest: req, ID: 55}); err != nil {
		t.Fatal(err)
	}
	if paths[0] != "POST /api/meroShare/applicantForm/share/reapply/7001" || paths[1] != "POST /api/meroShare/applicantForm/share/edit/7001" {
		t.Fatalf("paths = %v", paths)
	}
	if _, ok := bodies[0]["id"]; ok {
		t.Error("reapply body must match the live-verified apply body (no id)")
	}
	if bodies[1]["id"] != float64(55) || bodies[1]["appliedKitta"] != "10" || bodies[1]["bankId"] != "44" {
		t.Errorf("edit body = %v", bodies[1])
	}
}

func TestReapplyRejected(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"Invalid CRN"}`))
	})
	_, err := c.Reapply(context.Background(), 1, ApplyRequest{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 || !strings.Contains(err.Error(), "Invalid CRN") {
		t.Fatalf("err = %v", err)
	}
}

func TestMigratedAndCurrentIssues(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/api/meroShare/migrated/applicantForm/search/":
			if body["searchRoleViewConstants"] != "VIEW" {
				t.Errorf("body = %v", body)
			}
			_, _ = w.Write([]byte(`{"object":[{"applicantFormId":11,"companyShareId":2,"scrip":"OLDCO","companyName":"Old Co"}],"totalCount":1}`))
		case "/api/meroShare/migrated/applicantForm/report/11":
			_, _ = w.Write([]byte(`{"statusName":"Alloted","appliedKitta":10,"receivedKitta":10}`))
		case "/api/meroShare/companyShare/currentIssue":
			if body["searchRoleViewConstants"] != "VIEW_OPEN_SHARE" {
				t.Errorf("body = %v", body)
			}
			_, _ = w.Write([]byte(`{"object":[{"companyShareId":5,"scrip":"ANY"}]}`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	ctx := context.Background()
	if m, err := c.MigratedApplications(ctx); err != nil || len(m) != 1 || m[0].ApplicantFormID != 11 {
		t.Errorf("migrated = %+v %v", m, err)
	}
	if d, err := c.MigratedApplicationDetail(ctx, 11); err != nil || d.ReceivedKitta != 10 {
		t.Errorf("detail = %+v %v", d, err)
	}
	if is, err := c.CurrentIssues(ctx); err != nil || len(is) != 1 || is[0].Scrip != "ANY" {
		t.Errorf("current = %+v %v", is, err)
	}
}

func TestHintOn500(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"Something went wrong"}`))
	})
	_, err := c.MigratedApplications(context.Background())
	if err == nil || !strings.Contains(err.Error(), "expired session") {
		t.Fatalf("err = %v", err)
	}
	if _, err := c.Prospectus(context.Background(), 1); err == nil || !strings.Contains(err.Error(), "expired session") {
		t.Fatalf("err = %v", err)
	}
}

func TestPDFDownloads(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/meroShare/applicantForm/report/pdf/7":
			_, _ = w.Write([]byte("%PDF-1.4 fake"))
		case "/api/meroShare/migrated/applicantForm/report/pdf/8":
			_, _ = w.Write([]byte("%PDF-1.4 old"))
		case "/api/meroShare/prospectus/803":
			_, _ = w.Write([]byte(`{"message":"Prospectus not found"}`))
		case "/api/meroShare/prospectus/804":
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	ctx := context.Background()
	if b, err := c.ApplicationReportPDF(ctx, 7); err != nil || string(b) != "%PDF-1.4 fake" {
		t.Errorf("report = %q %v", b, err)
	}
	if b, err := c.MigratedApplicationReportPDF(ctx, 8); err != nil || string(b) != "%PDF-1.4 old" {
		t.Errorf("old report = %q %v", b, err)
	}
	if _, err := c.Prospectus(ctx, 803); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("json body err = %v", err)
	}
	if _, err := c.Prospectus(ctx, 804); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty body err = %v", err)
	}
	c.Token = ""
	if _, err := c.Prospectus(ctx, 803); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("no token err = %v", err)
	}
}
