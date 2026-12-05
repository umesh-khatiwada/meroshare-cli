package ipo

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"meroshare-cli/internal/fakeapi"
	"meroshare-cli/internal/meroshare"
)

// changeFake wraps fakeapi with the reapply/edit endpoints. The fake's issue
// EXAMPLE (share id 803) has a rejected application 7001.
type changeFake struct {
	*fakeapi.Server
	mu       sync.Mutex
	detail   map[string]any
	form     map[string]any
	status   int
	reply    string
	posts    []string
	lastBody []byte
	// afterPost, if set, replaces the report once a change is posted.
	afterPost map[string]any
}

func newChangeFake(t *testing.T) (*changeFake, *meroshare.Client) {
	t.Helper()
	f := &changeFake{
		Server: fakeapi.New(t),
		detail: map[string]any{"statusName": "Rejected", "stageName": "Rejected", "meroshareRemark": "Low Balance", "appliedKitta": 10, "amount": 1000.0, "action": "reapply"},
		form: map[string]any{"id": 55, "applicantFormId": 7001, "demat": "1301000000000000", "boid": "00000000",
			"accountNumber": "00100000001234", "customerId": 900, "accountBranchId": 5, "accountTypeId": 1, "bankId": 44,
			"appliedKitta": "10", "statusName": "Rejected", "accountBranchName": "MAIN"},
		status: http.StatusCreated,
		reply:  `{"message":"Share has been applied successfully."}`,
	}
	f.Issues[0]["action"] = "reapply"
	f.Applications = []map[string]any{{"applicantFormId": 7001, "companyShareId": 803, "scrip": "EXAMPLE", "statusName": "Rejected"}}
	inner := f.Config.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/api/meroShare")
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case p == "/applicantForm/report/detail/7001":
			_ = json.NewEncoder(w).Encode(f.detail)
		case p == "/applicantForm/reapply/803":
			_ = json.NewEncoder(w).Encode(f.form)
		case strings.HasPrefix(p, "/applicantForm/share/reapply/") || strings.HasPrefix(p, "/applicantForm/share/edit/"):
			f.posts = append(f.posts, r.Method+" "+p)
			f.lastBody, _ = io.ReadAll(r.Body)
			if f.afterPost != nil {
				f.detail = f.afterPost
			}
			w.WriteHeader(f.status)
			_, _ = io.WriteString(w, f.reply)
		default:
			f.mu.Unlock()
			inner.ServeHTTP(w, r)
			f.mu.Lock()
		}
	}))
	t.Cleanup(srv.Close)
	c := meroshare.New(srv.URL + "/api/meroShare/")
	c.Token = fakeapi.Token
	return f, c
}

var chSecrets = Secrets{CRN: "CRN-SECRET-77", PIN: "4321"}

func TestReapplyGoldenBodyAndOnePost(t *testing.T) {
	f, c := newChangeFake(t)
	ctx := context.Background()
	p, err := PrepareReapply(ctx, c, ChangeOptions{Scrip: "example"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind() != "reapply" || p.Kitta != 10 || p.ApplicantFormID != 7001 || p.PreviousRemark != "Low Balance" || p.AccountLast4 != "1234" || p.BankCode != "2301" {
		t.Fatalf("preview = %+v", p)
	}
	b, _ := json.Marshal(p)
	for _, leak := range []string{"00100000001234", "1301000000000000"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("preview leaks %q", leak)
		}
	}
	out, err := SubmitChange(ctx, c, p, chSecrets)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusApplied || len(f.posts) != 1 || f.posts[0] != "POST /applicantForm/share/reapply/7001" {
		t.Fatalf("out=%+v posts=%v", out, f.posts)
	}
	var got map[string]any
	if err := json.Unmarshal(f.lastBody, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"demat": "1301000000000000", "boid": "00000000", "accountNumber": "00100000001234",
		"customerId": 900.0, "accountBranchId": 5.0, "accountTypeId": 1.0,
		"appliedKitta": "10", "bankId": "44", "companyShareId": "803",
		"crnNumber": "CRN-SECRET-77", "transactionPIN": "4321",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("body =\n%v\nwant\n%v", got, want)
	}
	if f.ApplyCalls != 0 {
		t.Fatal("reapply must not call the apply endpoint")
	}
}

func TestReapplyRefusals(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(f *changeFake)
		opts   ChangeOptions
		want   string
	}{
		{"pending, edit offered", func(f *changeFake) {
			f.Issues[0]["action"] = "edit"
			f.detail["action"], f.detail["statusName"], f.detail["meroshareRemark"] = "edit", "Verified", "Amount Blocked"
		}, ChangeOptions{Scrip: "EXAMPLE"}, "ipo edit"},
		{"verified, no action", func(f *changeFake) {
			f.Issues[0]["action"] = ""
			f.detail["action"], f.detail["statusName"], f.detail["stageName"] = "", "Verified", "Verified"
			f.Applications[0]["statusName"] = "Verified"
		}, ChangeOptions{Scrip: "EXAMPLE"}, "only possible after a rejection"},
		{"unverified", func(f *changeFake) {
			f.Issues[0]["action"] = "inProcess"
			f.detail["action"], f.detail["statusName"], f.detail["stageName"] = "", "Unverified", ""
			f.Applications[0]["statusName"] = "Unverified"
		}, ChangeOptions{Scrip: "EXAMPLE"}, "only possible after a rejection"},
		{"never applied", func(f *changeFake) { f.Applications = nil }, ChangeOptions{Scrip: "EXAMPLE"}, "ipo apply"},
		{"bad kitta", nil, ChangeOptions{Scrip: "EXAMPLE", Kitta: 15}, "multiple of 10"},
		{"unknown scrip", nil, ChangeOptions{Scrip: "NOPE"}, "no open issue"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := newChangeFake(t)
			if tt.mutate != nil {
				tt.mutate(f)
			}
			_, err := PrepareReapply(context.Background(), c, tt.opts)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if len(f.posts) != 0 {
				t.Fatal("must not post")
			}
		})
	}
}

func TestReapplyRejectedNoAction(t *testing.T) {
	f, c := newChangeFake(t)
	f.Issues[0]["action"] = ""
	f.detail["action"] = ""
	if _, err := PrepareReapply(context.Background(), c, ChangeOptions{Scrip: "EXAMPLE"}); err != nil {
		t.Fatalf("rejected status alone should allow reapply: %v", err)
	}
}

func TestSubmitChangeRecheckRefuses(t *testing.T) {
	f, c := newChangeFake(t)
	ctx := context.Background()
	p, err := PrepareReapply(ctx, c, ChangeOptions{Scrip: "EXAMPLE"})
	if err != nil {
		t.Fatal(err)
	}
	// Re-applied elsewhere since the preview.
	f.mu.Lock()
	f.detail["action"], f.detail["statusName"], f.detail["stageName"] = "", "Unverified", ""
	f.mu.Unlock()
	f.Mu.Lock()
	f.Issues[0]["action"] = "inProcess"
	f.Mu.Unlock()
	if _, err := SubmitChange(ctx, c, p, chSecrets); err == nil || !strings.Contains(err.Error(), "nothing was sent") {
		t.Fatalf("err = %v", err)
	}
	if len(f.posts) != 0 {
		t.Fatal("must not post")
	}
}

func TestSubmitChangeUnknownAndRejected(t *testing.T) {
	f, c := newChangeFake(t)
	ctx := context.Background()
	p, err := PrepareReapply(ctx, c, ChangeOptions{Scrip: "EXAMPLE"})
	if err != nil {
		t.Fatal(err)
	}
	f.status, f.reply = http.StatusInternalServerError, `{"message":"Something went wrong CRN-SECRET-77"}`
	out, err := SubmitChange(ctx, c, p, chSecrets)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusUnknown || !strings.Contains(out.Message, "Do NOT retry") || strings.Contains(out.Message, "CRN-SECRET-77") {
		t.Fatalf("out = %+v", out)
	}
	if len(f.posts) != 1 {
		t.Fatalf("posts = %d, want exactly 1 (never retried)", len(f.posts))
	}

	f2, c2 := newChangeFake(t)
	p2, _ := PrepareReapply(ctx, c2, ChangeOptions{Scrip: "EXAMPLE"})
	f2.status, f2.reply = http.StatusBadRequest, `{"message":"Invalid CRN 4321"}`
	if _, err := SubmitChange(ctx, c2, p2, chSecrets); err == nil || !strings.Contains(err.Error(), "rejected") || strings.Contains(err.Error(), "4321") {
		t.Fatalf("err = %v", err)
	}
	if len(f2.posts) != 1 {
		t.Fatalf("posts = %d", len(f2.posts))
	}
}

func TestSubmitChangeAmbiguousButConfirmed(t *testing.T) {
	f, c := newChangeFake(t)
	ctx := context.Background()
	p, err := PrepareReapply(ctx, c, ChangeOptions{Scrip: "EXAMPLE"})
	if err != nil {
		t.Fatal(err)
	}
	// The POST went through server-side but the reply was lost.
	f.status, f.reply = http.StatusBadGateway, ""
	f.afterPost = map[string]any{"statusName": "Unverified", "appliedKitta": 10}
	out, err := SubmitChange(ctx, c, p, chSecrets)
	if err != nil || out.Status != StatusConfirmed || len(f.posts) != 1 {
		t.Fatalf("out=%+v err=%v posts=%d", out, err, len(f.posts))
	}
}

func TestSubmitRefusesChangePreviewAndViceVersa(t *testing.T) {
	f, c := newChangeFake(t)
	ctx := context.Background()
	p, err := PrepareReapply(ctx, c, ChangeOptions{Scrip: "EXAMPLE"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Submit(ctx, c, p, chSecrets); err == nil || !strings.Contains(err.Error(), "reapply preview") {
		t.Fatalf("Submit(reapply preview) err = %v", err)
	}
	if _, err := SubmitChange(ctx, c, &Preview{}, chSecrets); err == nil {
		t.Fatal("SubmitChange must refuse an apply preview")
	}
	if _, err := SubmitChange(ctx, c, p, Secrets{}); err == nil {
		t.Fatal("secrets required")
	}
	if len(f.posts) != 0 || f.ApplyCalls != 0 {
		t.Fatal("nothing must be sent")
	}
}

func TestReapplySwitchBank(t *testing.T) {
	f, c := newChangeFake(t)
	f.Banks = append(f.Banks, map[string]any{"id": 14, "code": "1901", "name": "OTHER BANK"})
	ctx := context.Background()
	p, err := PrepareReapply(ctx, c, ChangeOptions{Scrip: "EXAMPLE", Bank: "1901", Kitta: 20})
	if err != nil {
		t.Fatal(err)
	}
	if p.BankID != 14 || p.Kitta != 20 || p.PreviousKitta != 10 || p.Amount != 2000 {
		t.Fatalf("preview = %+v", p)
	}
	// Without a switch the previous bank (one of several) is kept.
	p, err = PrepareReapply(ctx, c, ChangeOptions{Scrip: "EXAMPLE"})
	if err != nil || p.BankID != 44 {
		t.Fatalf("p=%+v err=%v", p, err)
	}
}

func TestEditGoldenBody(t *testing.T) {
	f, c := newChangeFake(t)
	f.Issues[0]["action"] = "edit"
	f.detail["action"], f.detail["statusName"], f.detail["meroshareRemark"] = "edit", "Verified", "Amount Blocked"
	ctx := context.Background()
	if _, err := PrepareEdit(ctx, c, ChangeOptions{Scrip: "EXAMPLE", Bank: "2301"}); err == nil || !strings.Contains(err.Error(), "cannot change the bank") {
		t.Fatalf("edit with bank: %v", err)
	}
	if _, err := PrepareReapply(ctx, c, ChangeOptions{Scrip: "EXAMPLE"}); err == nil {
		t.Fatal("reapply must be refused while edit is offered")
	}
	p, err := PrepareEdit(ctx, c, ChangeOptions{Scrip: "EXAMPLE", Kitta: 30})
	if err != nil {
		t.Fatal(err)
	}
	out, err := SubmitChange(ctx, c, p, chSecrets)
	if err != nil || out.Status != StatusApplied {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if len(f.posts) != 1 || f.posts[0] != "POST /applicantForm/share/edit/7001" {
		t.Fatalf("posts = %v", f.posts)
	}
	var got map[string]any
	_ = json.Unmarshal(f.lastBody, &got)
	if got["id"] != 55.0 || got["appliedKitta"] != "30" || got["bankId"] != "44" || got["crnNumber"] != "CRN-SECRET-77" {
		t.Fatalf("edit body = %v", got)
	}
}

func TestEditRefusedWhenRejected(t *testing.T) {
	f, c := newChangeFake(t)
	if _, err := PrepareEdit(context.Background(), c, ChangeOptions{Scrip: "EXAMPLE"}); err == nil || !strings.Contains(err.Error(), "ipo reapply") {
		t.Fatalf("err = %v", err)
	}
	if len(f.posts) != 0 {
		t.Fatal("must not post")
	}
}
