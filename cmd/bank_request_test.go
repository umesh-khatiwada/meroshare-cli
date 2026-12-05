package cmd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"meroshare-cli/internal/edis/edisfake"
)

func TestBankRequestReadCommands(t *testing.T) {
	f := edisfake.New(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"bank", "requests"}, "••••9876"},
		{[]string{"bank", "banks"}, "OTHER BANK"},
		{[]string{"bank", "branches", "0042"}, "SECOND"},
		{[]string{"bank", "account-types"}, "CURRENT"},
		{[]string{"bank", "requests", "--json"}, `"accountLast4": "9876"`},
	} {
		out, _, err := runEDISFake(t, f, tc.args...)
		if err != nil || !strings.Contains(out, tc.want) {
			t.Errorf("%v: err=%v out=%s", tc.args, err, out)
		}
		if strings.Contains(out, edisfake.AccountNumber) {
			t.Errorf("%v leaked the full account number: %s", tc.args, out)
		}
	}
}

var changeArgs = []string{"bank", "request-change", "--bank", "42", "--branch", "main", "--account-number", edisfake.AccountNumber, "--account-type", "saving"}

func TestBankRequestChangeDryRun(t *testing.T) {
	f := edisfake.New(t)
	out, errOut, err := runEDISFake(t, f, append(changeArgs, "--json")...)
	if err != nil || !strings.Contains(errOut, "Dry run") || !strings.Contains(out, `"accountLast4": "9876"`) || !strings.Contains(out, `"branchCode": "001"`) {
		t.Fatalf("err=%v out=%s errOut=%s", err, out, errOut)
	}
	if strings.Contains(out, edisfake.AccountNumber) || len(f.BankChangeBodies) != 0 {
		t.Fatalf("dry run leaked or sent: %s %d", out, len(f.BankChangeBodies))
	}
}

func TestBankRequestChangeNeedsConfirmation(t *testing.T) {
	f := edisfake.New(t)
	out, _, err := runEDISFake(t, f, changeArgs...)
	if err == nil || !strings.Contains(err.Error(), "interactive terminal") || !strings.Contains(out, "••••9876") {
		t.Fatalf("err=%v out=%s", err, out)
	}
	if len(f.BankChangeBodies) != 0 {
		t.Fatal("must not send without confirmation")
	}
}

func TestBankRequestChangeYes(t *testing.T) {
	f := edisfake.New(t)
	out, errOut, err := runEDISFake(t, f, append(changeArgs, "--yes")...)
	if err != nil {
		t.Fatalf("err=%v errOut=%s", err, errOut)
	}
	if len(f.BankChangeBodies) != 1 {
		t.Fatalf("posts = %d, want 1", len(f.BankChangeBodies))
	}
	var got, want map[string]any
	_ = json.Unmarshal(f.BankChangeBodies[0], &got)
	_ = json.Unmarshal([]byte(`{"accountNumber":"00100000009876","accountType":"SAVING","bankCode":"42","bankName":"TEST BANK","branchId":1,"branchCode":"001","branchName":"MAIN"}`), &want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("body = %s", f.BankChangeBodies[0])
	}
	if strings.Contains(out, edisfake.AccountNumber) || !strings.Contains(out, "••••9876") {
		t.Fatalf("server message not redacted: %s", out)
	}
}

func TestBankRequestChangeBadInput(t *testing.T) {
	f := edisfake.New(t)
	for _, args := range [][]string{
		{"bank", "request-change", "--bank", "bank", "--branch", "main", "--account-number", edisfake.AccountNumber, "--account-type", "saving", "--yes"},
		{"bank", "request-change", "--bank", "42", "--branch", "nowhere", "--account-number", edisfake.AccountNumber, "--account-type", "saving", "--yes"},
		{"bank", "request-change", "--bank", "42", "--branch", "main", "--account-number", edisfake.AccountNumber, "--account-type", "gold", "--yes"},
		{"bank", "request-change", "--bank", "42", "--branch", "main", "--account-number", "12", "--account-type", "saving", "--yes"},
	} {
		if _, _, err := runEDISFake(t, f, args...); err == nil {
			t.Errorf("%v: want error", args)
		}
	}
	if len(f.BankChangeBodies) != 0 {
		t.Fatal("bad input must not send")
	}
}
