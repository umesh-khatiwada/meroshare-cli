package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"meroshare-cli/internal/fakeapi"
	"meroshare-cli/internal/session"
)

// runFake runs the CLI against a fakeapi server with a saved session.
func runFake(t *testing.T, f *fakeapi.Server, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv(EnvAPIURL, f.BaseURL())
	t.Setenv(session.EnvConfigDir, t.TempDir())
	if err := session.Save(&session.Session{Token: fakeapi.Token}); err != nil {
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

func TestIPOApplyNeedsTTYWithoutYes(t *testing.T) {
	f := fakeapi.New(t)
	t.Setenv(EnvCRN, "CRN-SECRET-77")
	t.Setenv(EnvTxnPIN, "4321")
	out, _, err := runFake(t, f, "ipo", "apply", "EXAMPLE", "--kitta", "10")
	if err == nil || !strings.Contains(err.Error(), "interactive terminal") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(out, "Rs 1000.00") {
		t.Errorf("preview not shown: %q", out)
	}
	if f.ApplyCalls != 0 {
		t.Fatal("must not apply")
	}
}

func TestIPOApplyJSONDryRun(t *testing.T) {
	f := fakeapi.New(t)
	out, stderr, err := runFake(t, f, "ipo", "apply", "EXAMPLE", "--kitta", "10", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out)
	}
	if p["scrip"] != "EXAMPLE" || !strings.Contains(stderr, "Dry run") || f.ApplyCalls != 0 {
		t.Fatalf("p=%v stderr=%q calls=%d", p, stderr, f.ApplyCalls)
	}
}

func TestIPOApplyYes(t *testing.T) {
	f := fakeapi.New(t)
	t.Setenv(EnvCRN, "CRN-SECRET-77")
	t.Setenv(EnvTxnPIN, "4321")
	out, _, err := runFake(t, f, "ipo", "apply", "EXAMPLE", "--kitta", "10", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if f.ApplyCalls != 1 || !strings.Contains(out, `"applied"`) {
		t.Fatalf("calls=%d out=%s", f.ApplyCalls, out)
	}
	if strings.Contains(out, "CRN-SECRET-77") || strings.Contains(out, "4321") {
		t.Fatalf("secret in output: %s", out)
	}
}

func TestIPOApplyYesWithoutSecretsFails(t *testing.T) {
	f := fakeapi.New(t)
	t.Setenv(EnvCRN, "")
	t.Setenv(EnvTxnPIN, "")
	_, _, err := runFake(t, f, "ipo", "apply", "EXAMPLE", "--kitta", "10", "--yes")
	if err == nil || !strings.Contains(err.Error(), EnvCRN) || f.ApplyCalls != 0 {
		t.Fatalf("err=%v calls=%d", err, f.ApplyCalls)
	}
}

func TestReadOnlyIPOCommands(t *testing.T) {
	f := fakeapi.New(t)
	for _, args := range [][]string{
		{"ipo", "list", "--json"}, {"ipo", "status", "--json"}, {"bank", "list", "--json"}, {"portfolio", "--json"},
	} {
		out, _, err := runFake(t, f, args...)
		if err != nil || !json.Valid([]byte(out)) {
			t.Errorf("%v: err=%v out=%q", args, err, out)
		}
	}
}
