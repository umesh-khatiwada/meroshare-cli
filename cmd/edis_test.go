package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"meroshare-cli/internal/edis/edisfake"
	"meroshare-cli/internal/session"
)

// runEDISFake runs the CLI against an edisfake server with a saved session.
func runEDISFake(t *testing.T, f *edisfake.Server, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv(EnvAPIURL, f.BaseURL())
	t.Setenv(session.EnvConfigDir, t.TempDir())
	if err := session.Save(&session.Session{Token: edisfake.Token}); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&errOut)
	rootCmd.SetIn(strings.NewReader(""))
	rootCmd.SetArgs(args)
	t.Cleanup(resetFlags)
	err := rootCmd.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

func TestEDISReadCommands(t *testing.T) {
	f := edisfake.New(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"edis", "pending"}, "1201000000000001"},
		{[]string{"edis", "show", "1201000000000001"}, "C-2"},
		{[]string{"edis", "report", "--from", "2026-12-01"}, "Settled"},
		{[]string{"edis", "nodel", "--scrip", "example"}, "C-9"},
		{[]string{"edis", "check"}, "available"},
	} {
		out, _, err := runEDISFake(t, f, tc.args...)
		if err != nil || !strings.Contains(out, tc.want) {
			t.Errorf("%v: err=%v out=%s", tc.args, err, out)
		}
	}
	out, _, err := runEDISFake(t, f, "edis", "pending", "--json")
	var list []map[string]any
	if err != nil || json.Unmarshal([]byte(out), &list) != nil || len(list) != 1 || list[0]["settlementId"] != "1201000000000001" {
		t.Fatalf("pending --json: %v %s", err, out)
	}
	if !strings.Contains(string(f.NodelBodies[0]), `"script":"EXAMPLE"`) {
		t.Errorf("nodel body = %s", f.NodelBodies[0])
	}
	if f.TransferCalls != 0 || len(f.CheckBodies) != 0 {
		t.Fatal("read-only commands must not check or transfer")
	}
}

func TestEDISCheckBlocked(t *testing.T) {
	f := edisfake.New(t)
	f.Set(func(s *edisfake.Server) { s.WACCBlocked = true })
	out, _, err := runEDISFake(t, f, "edis", "check", "--json")
	if err != nil || !strings.Contains(out, `"allowed": false`) || !strings.Contains(out, "update WACC") {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

func TestEDISTransferDryRun(t *testing.T) {
	f := edisfake.New(t)
	out, errOut, err := runEDISFake(t, f, "edis", "transfer", "--all", "--json")
	if err != nil || !strings.Contains(errOut, "Dry run") || !strings.Contains(out, `"confirmCode": "EXAMPLE"`) {
		t.Fatalf("err=%v out=%s errOut=%s", err, out, errOut)
	}
	if f.TransferCalls != 0 {
		t.Fatal("dry run must not transfer")
	}
}

func TestEDISTransferNeedsConfirmation(t *testing.T) {
	f := edisfake.New(t)
	out, _, err := runEDISFake(t, f, "edis", "transfer", "1201000000000001")
	if err == nil || !strings.Contains(err.Error(), "interactive terminal") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(out, "C-1") || !strings.Contains(out, "Total to transfer: 15") {
		t.Errorf("preview = %s", out)
	}
	if f.TransferCalls != 0 {
		t.Fatal("must not transfer without confirmation")
	}
	if _, _, err := runEDISFake(t, f, "edis", "transfer"); err == nil {
		t.Fatal("no ids and no --all must fail")
	}
	if _, _, err := runEDISFake(t, f, "edis", "transfer", "1", "--all"); err == nil {
		t.Fatal("ids and --all together must fail")
	}
}

func TestEDISTransferYes(t *testing.T) {
	f := edisfake.New(t)
	out, _, err := runEDISFake(t, f, "edis", "transfer", "1201000000000001", "--yes")
	if err != nil || !strings.Contains(out, "transferred") {
		t.Fatalf("err=%v out=%s", err, out)
	}
	if f.TransferCalls != 1 {
		t.Fatalf("transfer calls = %d, want 1", f.TransferCalls)
	}
}

func TestEDISTransferUnknown(t *testing.T) {
	f := edisfake.New(t)
	f.Set(func(s *edisfake.Server) { s.TransferStatus = http.StatusGatewayTimeout })
	out, _, err := runEDISFake(t, f, "edis", "transfer", "--all", "--yes", "--json")
	if err == nil || !strings.Contains(err.Error(), "unknown") || !strings.Contains(out, `"status": "unknown"`) {
		t.Fatalf("err=%v out=%s", err, out)
	}
	if f.TransferCalls != 1 {
		t.Fatalf("transfer calls = %d, want 1 (never retried)", f.TransferCalls)
	}
}
