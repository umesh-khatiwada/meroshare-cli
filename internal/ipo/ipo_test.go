package ipo

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"meroshare-cli/internal/fakeapi"
	"meroshare-cli/internal/meroshare"
)

func setup(t *testing.T) (*fakeapi.Server, *meroshare.Client) {
	t.Helper()
	f := fakeapi.New(t)
	c := meroshare.New(f.BaseURL())
	c.Token = fakeapi.Token
	return f, c
}

func TestPrepareSuccess(t *testing.T) {
	_, c := setup(t)
	p, err := Prepare(context.Background(), c, Options{Scrip: "example", Kitta: 20})
	if err != nil {
		t.Fatal(err)
	}
	if p.CompanyShareID != 803 || p.Amount != 2000 || p.BankCode != "2301" || p.AccountLast4 != "1234" {
		t.Fatalf("preview = %+v", p)
	}
	b, _ := json.Marshal(p)
	for _, leak := range []string{"00100000001234", "1301000000000000", "00000000"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("preview JSON leaks %q: %s", leak, b)
		}
	}
}

func TestPrepareRefusals(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(f *fakeapi.Server)
		opts   Options
		want   string
	}{
		{"unknown scrip", nil, Options{Scrip: "NOPE", Kitta: 10}, "no open issue"},
		{"ambiguous scrip", func(f *fakeapi.Server) {
			f.Issues = append(f.Issues, map[string]any{"companyShareId": 804, "scrip": "EXAMPLE", "shareTypeName": "IPO", "subGroup": "For Nepalese citizens working abroad"})
		}, Options{Scrip: "EXAMPLE", Kitta: 10}, "has 2 open issues"},
		{"already applied (action)", func(f *fakeapi.Server) { f.Issues[0]["action"] = "edit" }, Options{Scrip: "EXAMPLE", Kitta: 10}, "already applied"},
		{"already applied (history)", func(f *fakeapi.Server) {
			f.Applications = []map[string]any{{"companyShareId": 803, "scrip": "EXAMPLE", "statusName": "TRANSACTION_SUCCESS"}}
		}, Options{Scrip: "EXAMPLE", Kitta: 10}, "already applied"},
		{"below minimum", nil, Options{Scrip: "EXAMPLE", Kitta: 5}, "below the minimum"},
		{"not multiple", nil, Options{Scrip: "EXAMPLE", Kitta: 15}, "multiple of 10"},
		{"closed", nil, Options{Scrip: "EXAMPLE", Kitta: 10, Now: time.Now().Add(48 * time.Hour)}, "issue closed"},
		{"not open yet", nil, Options{Scrip: "EXAMPLE", Kitta: 10, Now: time.Now().Add(-48 * time.Hour)}, "issue opens"},
		{"several banks", func(f *fakeapi.Server) {
			f.Banks = append(f.Banks, map[string]any{"id": 14, "code": "1901", "name": "OTHER BANK"})
		}, Options{Scrip: "EXAMPLE", Kitta: 10}, "several banks"},
		{"several accounts", func(f *fakeapi.Server) {
			f.Accounts = append(f.Accounts, map[string]any{"id": 901, "accountNumber": "00200000005678"})
		}, Options{Scrip: "EXAMPLE", Kitta: 10}, "last 4 digits"},
		{"no accounts", func(f *fakeapi.Server) { f.Accounts = nil }, Options{Scrip: "EXAMPLE", Kitta: 10}, "no account"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, c := setup(t)
			if tc.mutate != nil {
				tc.mutate(f)
			}
			_, err := Prepare(context.Background(), c, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestPrepareDisambiguation(t *testing.T) {
	f, c := setup(t)
	f.Issues = append(f.Issues, map[string]any{"companyShareId": 804, "scrip": "EXAMPLE", "shareTypeName": "IPO", "subGroup": "Foreign employment"})
	f.Banks = append(f.Banks, map[string]any{"id": 14, "code": "1901", "name": "OTHER BANK"})
	f.Accounts = append(f.Accounts, map[string]any{"id": 901, "accountNumber": "00200000005678"})
	p, err := Prepare(context.Background(), c, Options{CompanyShareID: 804, Kitta: 10, Bank: "other", AccountLast4: "5678"})
	if err != nil {
		t.Fatal(err)
	}
	if p.CompanyShareID != 804 || p.BankID != 14 || p.AccountLast4 != "5678" {
		t.Fatalf("preview = %+v", p)
	}
}

func TestParseTimeZoneless(t *testing.T) {
	got, err := parseTime("2026-12-09T17:00:00")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 9, 11, 15, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("got %v, want %v (NPT is UTC+5:45)", got.UTC(), want)
	}
}

var secrets = Secrets{CRN: "CRN-SECRET-77", PIN: "4321"}

func TestSubmitSuccessGoldenBody(t *testing.T) {
	f, c := setup(t)
	p, err := Prepare(context.Background(), c, Options{Scrip: "EXAMPLE", Kitta: 10})
	if err != nil {
		t.Fatal(err)
	}
	out, err := Submit(context.Background(), c, p, secrets)
	if err != nil || out.Status != StatusApplied {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if f.ApplyCalls != 1 {
		t.Fatalf("apply calls = %d", f.ApplyCalls)
	}
	var got map[string]any
	if err := json.Unmarshal(f.LastApplyRaw, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"demat": "1301000000000000", "boid": "00000000", "accountNumber": "00100000001234",
		"customerId": float64(900), "accountBranchId": float64(5), "accountTypeId": float64(1),
		"appliedKitta": "10", "crnNumber": "CRN-SECRET-77", "transactionPIN": "4321",
		"companyShareId": "803", "bankId": "44",
	}
	if len(got) != len(want) {
		t.Errorf("field count = %d, want %d: %v", len(got), len(want), got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %#v, want %#v", k, got[k], v)
		}
	}
}

func TestSubmitRejectedRedactsSecrets(t *testing.T) {
	f, c := setup(t)
	p, _ := Prepare(context.Background(), c, Options{Scrip: "EXAMPLE", Kitta: 10})
	f.ApplyStatus = 400
	f.ApplyReply = `{"message":"Invalid CRN CRN-SECRET-77 or PIN 4321"}`
	_, err := Submit(context.Background(), c, p, secrets)
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "CRN-SECRET-77") || strings.Contains(err.Error(), "4321") {
		t.Fatalf("secret leaked: %v", err)
	}
}

func TestSubmitTimeoutIsUnknownAndNotRetried(t *testing.T) {
	f, c := setup(t)
	p, _ := Prepare(context.Background(), c, Options{Scrip: "EXAMPLE", Kitta: 10})
	f.ApplyDelay = 300 * time.Millisecond
	c.HTTP.Timeout = 100 * time.Millisecond
	out, err := Submit(context.Background(), c, p, secrets)
	if err != nil || out.Status != StatusUnknown || !strings.Contains(out.Message, "Do NOT re-apply") {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	time.Sleep(350 * time.Millisecond)
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.ApplyCalls != 1 {
		t.Fatalf("apply calls = %d, want exactly 1", f.ApplyCalls)
	}
	if strings.Contains(out.Message, "CRN-SECRET-77") {
		t.Fatalf("secret leaked: %s", out.Message)
	}
}

func TestSubmitServerErrorConfirmedInHistory(t *testing.T) {
	f, c := setup(t)
	p, _ := Prepare(context.Background(), c, Options{Scrip: "EXAMPLE", Kitta: 10})
	f.ApplyStatus = 502
	f.ApplyReply = `bad gateway`
	f.RecordOnApply = true
	out, err := Submit(context.Background(), c, p, secrets)
	if err != nil || out.Status != StatusConfirmed || f.ApplyCalls != 1 {
		t.Fatalf("out=%+v err=%v calls=%d", out, err, f.ApplyCalls)
	}
}

func TestSubmitNeedsSecrets(t *testing.T) {
	f, c := setup(t)
	p, _ := Prepare(context.Background(), c, Options{Scrip: "EXAMPLE", Kitta: 10})
	if _, err := Submit(context.Background(), c, p, Secrets{}); err == nil {
		t.Fatal("expected error")
	}
	if f.ApplyCalls != 0 {
		t.Fatal("must not call apply without secrets")
	}
}

func TestSubmitRefusesIfAppliedSincePreview(t *testing.T) {
	f, c := setup(t)
	p, err := Prepare(context.Background(), c, Options{Scrip: "EXAMPLE", Kitta: 10})
	if err != nil {
		t.Fatal(err)
	}
	f.Mu.Lock()
	f.Applications = []map[string]any{{"companyShareId": 803, "scrip": "EXAMPLE", "statusName": "TRANSACTION_SUCCESS"}}
	f.Mu.Unlock()
	if _, err := Submit(context.Background(), c, p, secrets); err == nil || !strings.Contains(err.Error(), "already applied") {
		t.Fatalf("err = %v", err)
	}
	if f.ApplyCalls != 0 {
		t.Fatalf("apply calls = %d, want 0", f.ApplyCalls)
	}
}

func TestSubmitRefusesIfHistoryUnavailable(t *testing.T) {
	f, c := setup(t)
	p, _ := Prepare(context.Background(), c, Options{Scrip: "EXAMPLE", Kitta: 10})
	c.Token = "expired" // history call now fails with 401
	if _, err := Submit(context.Background(), c, p, secrets); err == nil || !strings.Contains(err.Error(), "nothing was applied") {
		t.Fatalf("err = %v", err)
	}
	if f.ApplyCalls != 0 {
		t.Fatalf("apply calls = %d, want 0", f.ApplyCalls)
	}
}

func TestSubmitRefusesAfterClose(t *testing.T) {
	f, c := setup(t)
	p, _ := Prepare(context.Background(), c, Options{Scrip: "EXAMPLE", Kitta: 10})
	p.closeAt = time.Now().Add(-time.Minute)
	if _, err := Submit(context.Background(), c, p, secrets); err == nil || !strings.Contains(err.Error(), "closed") || f.ApplyCalls != 0 {
		t.Fatalf("err = %v calls = %d", err, f.ApplyCalls)
	}
}

func TestParseTimeFormats(t *testing.T) {
	want := time.Date(2026, 12, 9, 11, 15, 0, 0, time.UTC)
	for _, s := range []string{
		"2026-12-09T11:15:00Z", "2026-12-09T17:00:00+05:45", "2026-12-09T17:00:00.000+0545",
		"2026-12-09T17:00:00", "2026-12-09 17:00:00",
	} {
		got, err := parseTime(s)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseTime(%q) = %v, %v", s, got.UTC(), err)
		}
	}
	if _, err := parseTime("Dec 9"); err == nil {
		t.Error("expected error for unrecognised format")
	}
}

func TestPrepareRefusesUnreadableWindow(t *testing.T) {
	f, c := setup(t)
	f.Detail["maxIssueCloseDate"] = "next tuesday"
	if _, err := Prepare(context.Background(), c, Options{Scrip: "EXAMPLE", Kitta: 10}); err == nil || !strings.Contains(err.Error(), "cannot read issue close time") {
		t.Fatalf("err = %v", err)
	}
}
