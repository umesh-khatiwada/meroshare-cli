package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"meroshare-cli/internal/session"
)

const acctPolicyJSON = `[{"label":"Minimum Length","passwordPolicyDesc":"password.min.length","passwordPolicyValue":"4"},
{"label":"Maximum Length","passwordPolicyDesc":"password.max.length","passwordPolicyValue":"15"},
{"label":"Lowercase","passwordPolicyDesc":"password.lowercase","passwordPolicyValue":"3","regularExpression":"[a-z]","passwordRegularExpressionLengthType":"MIN"}]`

// acctFake is a minimal backend for the account commands.
type acctFake struct {
	changeStatus int // status for changePassword/ and changeTransactionPIN/
	changeBody   string
	changeCalls  atomic.Int32
	lastBody     map[string]string
	onChange     func()
}

func (f *acctFake) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/passwordPolicy/used/":
			_, _ = w.Write([]byte(acctPolicyJSON))
		case "/api/meroShare/ownDetail/":
			_, _ = w.Write([]byte(`{"name":"TEST USER","username":"00000000","demat":"1301000000000000","passwordExpiryDate":"2027-03-05"}`))
		case "/api/meroShareView/myDetail/1301000000000000":
			_, _ = w.Write([]byte(`{"name":"TEST USER","boid":"1301000000000000","dpName":"ALPHA CAPITAL","address":"KATHMANDU","accountNumber":"00100000001234","contact":9800000000}`))
		case "/api/meroShare/changePassword/", "/api/meroShare/changeTransactionPIN/":
			f.changeCalls.Add(1)
			_ = json.NewDecoder(r.Body).Decode(&f.lastBody)
			if f.onChange != nil {
				f.onChange()
			}
			w.WriteHeader(f.changeStatus)
			_, _ = w.Write([]byte(f.changeBody))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

// acctRun runs the CLI against f with a saved fake session in a temp config dir.
func acctRun(t *testing.T, f *acctFake, args ...string) (string, string, error) {
	t.Helper()
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	t.Setenv(EnvAPIURL, srv.URL+"/api/meroShare/")
	if os.Getenv(session.EnvConfigDir) == "" {
		t.Setenv(session.EnvConfigDir, t.TempDir())
	}
	if err := session.Save(&session.Session{Token: "test-token", Username: "00000000"}); err != nil {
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

func TestPasswordPolicyCmd(t *testing.T) {
	out, _, err := acctRun(t, &acctFake{}, "password", "policy")
	if err != nil || !strings.Contains(out, "At Least 3 Lowercase") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	resetFlags()
	out, _, err = acctRun(t, &acctFake{}, "password", "policy", "--json")
	var views []map[string]any
	if err != nil || json.Unmarshal([]byte(out), &views) != nil || len(views) != 3 || views[2]["value"] != float64(3) {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestPasswordChangeGenerateWritesFileFirst(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(session.EnvConfigDir, dir)
	t.Setenv(EnvPassword, "old-secret")
	t.Setenv(EnvNewPassword, "")
	f := &acctFake{changeStatus: http.StatusAccepted}
	var fileAtRequest string
	f.onChange = func() {
		m, _ := filepath.Glob(filepath.Join(dir, "pending-password-*"))
		if len(m) == 1 {
			b, _ := os.ReadFile(m[0])
			fileAtRequest = strings.TrimSpace(string(b))
		}
	}
	out, errOut, err := acctRun(t, f, "password", "change", "--generate", "--yes", "--json")
	if err != nil {
		t.Fatalf("err=%v stderr=%s", err, errOut)
	}
	newPW := f.lastBody["newPassword"]
	if fileAtRequest == "" || fileAtRequest != newPW || f.lastBody["oldPassword"] != "old-secret" || f.lastBody["confirmPassword"] != newPW {
		t.Fatalf("file %q body %v", fileAtRequest, f.lastBody)
	}
	if strings.Contains(out, newPW) || strings.Contains(errOut, newPW) || strings.Contains(errOut, "old-secret") {
		t.Fatal("password printed")
	}
	var res passwordChangeResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.Status != "changed" || res.PasswordExpiryDate != "2027-03-05" || !strings.HasPrefix(filepath.Base(res.SavedTo), "pending-password-") {
		t.Fatalf("out=%q", out)
	}
	if fi, err := os.Stat(res.SavedTo); err != nil || (fi.Mode().Perm() != 0o600 && os.PathSeparator == '/') {
		t.Fatalf("pending file: %v", err)
	}
	if !strings.Contains(errOut, "Update every stored copy") {
		t.Fatalf("stderr=%s", errOut)
	}
}

func TestPasswordChangeEnvNewPasswordSaveTo(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	t.Setenv(EnvPassword, "old-secret")
	t.Setenv(EnvNewPassword, "abcDEF234")
	saveTo := filepath.Join(t.TempDir(), "newpw")
	f := &acctFake{changeStatus: http.StatusAccepted}
	_, errOut, err := acctRun(t, f, "password", "change", "--save-to", saveTo, "--yes")
	if err != nil {
		t.Fatalf("%v %s", err, errOut)
	}
	if b, _ := os.ReadFile(saveTo); string(b) != "abcDEF234\n" {
		t.Fatalf("file %q", b)
	}
	if !strings.Contains(errOut, "Password changed.") || !strings.Contains(errOut, "2027-03-05") {
		t.Fatalf("stderr=%s", errOut)
	}
}

func TestPasswordChangeRejected(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	t.Setenv(EnvPassword, "old-secret")
	t.Setenv(EnvNewPassword, "")
	f := &acctFake{changeStatus: http.StatusBadRequest, changeBody: `{"message":"Old password old-secret is incorrect"}`}
	_, _, err := acctRun(t, f, "password", "change", "--generate", "--yes")
	if err == nil || strings.Contains(err.Error(), "old-secret") || !strings.Contains(err.Error(), "rejected") || f.changeCalls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, f.changeCalls.Load())
	}
}

func TestPasswordChangeUnknownNotRetried(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	t.Setenv(EnvPassword, "old-secret")
	t.Setenv(EnvNewPassword, "abcDEF234")
	f := &acctFake{changeStatus: http.StatusBadGateway}
	_, errOut, err := acctRun(t, f, "password", "change", "--yes")
	if err == nil || !strings.Contains(errOut, "whoami") || f.changeCalls.Load() != 1 {
		t.Fatalf("err=%v calls=%d stderr=%s", err, f.changeCalls.Load(), errOut)
	}
}

func TestPasswordChangeGuards(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	t.Setenv(EnvPassword, "old-secret")
	for name, tc := range map[string]struct {
		env  string
		args []string
		want string
	}{
		"needs --yes off a TTY":     {"abcDEF234", []string{"password", "change"}, "--yes"},
		"generate plus env":         {"abcDEF234", []string{"password", "change", "--generate", "--yes"}, "cannot be combined"},
		"policy violation":          {"ABCDEF234", []string{"password", "change", "--yes"}, "Lowercase"},
		"no new password off a TTY": {"", []string{"password", "change", "--yes"}, EnvNewPassword},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(EnvNewPassword, tc.env)
			f := &acctFake{changeStatus: http.StatusAccepted}
			_, _, err := acctRun(t, f, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) || f.changeCalls.Load() != 0 {
				t.Fatalf("err=%v calls=%d", err, f.changeCalls.Load())
			}
		})
	}
}

func TestPINChange(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	t.Setenv(EnvTxnPIN, "1111")
	t.Setenv(EnvNewTxnPIN, "2222")
	f := &acctFake{changeStatus: http.StatusAccepted}
	out, errOut, err := acctRun(t, f, "pin", "change", "--yes", "--json")
	if err != nil || !strings.Contains(out, `"changed"`) || f.lastBody["newTransactionPIN"] != "2222" || f.lastBody["confirmTransactionPIN"] != "2222" {
		t.Fatalf("out=%q err=%v body=%v", out, err, f.lastBody)
	}
	if strings.Contains(out+errOut, "1111") || strings.Contains(out+errOut, "2222") {
		t.Fatal("PIN printed")
	}
}

func TestPINChangeValidation(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	t.Setenv(EnvTxnPIN, "1111")
	t.Setenv(EnvNewTxnPIN, "22x2")
	f := &acctFake{changeStatus: http.StatusAccepted}
	if _, _, err := acctRun(t, f, "pin", "change", "--yes"); err == nil || f.changeCalls.Load() != 0 {
		t.Fatalf("err=%v calls=%d", err, f.changeCalls.Load())
	}
	resetFlags()
	t.Setenv(EnvNewTxnPIN, "2222")
	if _, _, err := acctRun(t, f, "pin", "change"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err=%v", err)
	}
}

func TestProfileCmd(t *testing.T) {
	t.Setenv(session.EnvConfigDir, t.TempDir())
	out, _, err := acctRun(t, &acctFake{}, "profile")
	if err != nil || !strings.Contains(out, "KATHMANDU") || !strings.Contains(out, "••••1234") || strings.Contains(out, "00100000001234") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	resetFlags()
	out, _, err = acctRun(t, &acctFake{}, "profile", "--json")
	if err != nil || !strings.Contains(out, `"accountNumber": "••••1234"`) || !strings.Contains(out, `"contact": "9800000000"`) {
		t.Fatalf("out=%q err=%v", out, err)
	}
}
