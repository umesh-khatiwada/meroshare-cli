package account

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"

	"meroshare-cli/internal/meroshare"
	"meroshare-cli/internal/session"
)

func TestValidatePassword(t *testing.T) {
	for pw, ok := range map[string]bool{
		"abcD1":            true,
		"abc":              false, // too short
		"ABCD1234":         false, // < 3 lowercase
		"abcdefghijklmnop": false, // 16 > 15
		"":                 false,
	} {
		if err := ValidatePassword(pw, KnownPolicy); (err == nil) != ok {
			t.Errorf("ValidatePassword(%q) = %v, want ok=%v", pw, err, ok)
		}
	}
	err := ValidatePassword("ABCD1234", KnownPolicy)
	if err == nil || !strings.Contains(err.Error(), "At Least 3 Lowercase") {
		t.Fatalf("message: %v", err)
	}
}

func TestValidatePasswordRegexKinds(t *testing.T) {
	pol := []meroshare.PasswordPolicy{
		{Label: "Digits", Value: "2", RegularExpression: "[0-9]", LengthType: "MAX"},
		{Label: "Symbol", Value: "1", RegularExpression: "[^a-zA-Z0-9]", LengthType: "FIX"},
		{Label: "Disabled", Value: "0", RegularExpression: "[A-Z]", LengthType: "MIN"},
		{Label: "Bad regex", Value: "1", RegularExpression: "(?<=x)", LengthType: "MIN"},
	}
	if err := ValidatePassword("ab1!", pol); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePassword("ab123!", pol); err == nil {
		t.Fatal("3 digits must fail MAX 2")
	}
	if err := ValidatePassword("ab1!!", pol); err == nil {
		t.Fatal("2 symbols must fail FIX 1")
	}
}

func TestGeneratePasswordMeetsPolicy(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		pw, err := GeneratePassword(KnownPolicy)
		if err != nil {
			t.Fatal(err)
		}
		var lower, upper, digit int
		for _, r := range pw {
			switch {
			case unicode.IsLower(r):
				lower++
			case unicode.IsUpper(r):
				upper++
			case unicode.IsDigit(r):
				digit++
			default:
				t.Fatalf("unexpected char %q in %q", r, pw)
			}
		}
		if len(pw) != GeneratedLength || lower < 3 || upper < 1 || digit < 1 {
			t.Fatalf("weak password shape %q", pw)
		}
		if ValidatePassword(pw, KnownPolicy) != nil {
			t.Fatalf("%q fails policy", pw)
		}
		seen[pw] = true
	}
	if len(seen) < 200 {
		t.Fatal("generated passwords repeat")
	}
}

func TestGeneratePasswordAdaptsToPolicy(t *testing.T) {
	pol := append([]meroshare.PasswordPolicy{
		{Label: "Special", Value: "1", RegularExpression: "[^a-zA-Z0-9]", LengthType: "MIN"},
		{Label: "Maximum Length", Desc: "password.max.length", Value: "10"},
	}, KnownPolicy[:1]...)
	pw, err := GeneratePassword(pol)
	if err != nil || len(pw) != 10 || ValidatePassword(pw, pol) != nil {
		t.Fatalf("pw %q err %v", pw, err)
	}
	impossible := []meroshare.PasswordPolicy{{Label: "Emoji", Value: "1", RegularExpression: "😀", LengthType: "MIN"}}
	if _, err := GeneratePassword(impossible); err == nil {
		t.Fatal("want error for impossible policy")
	}
}

func TestValidatePIN(t *testing.T) {
	for pin, ok := range map[string]bool{"1234": true, "0000": true, "123": false, "12345": false, "12a4": false, "": false, "１２３４": false} {
		if (ValidatePIN(pin) == nil) != ok {
			t.Errorf("ValidatePIN(%q) ok=%v", pin, !ok)
		}
	}
}

func TestWriteSecretFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	p := filepath.Join(dir, "pw")
	if err := WriteSecretFile(p, "s3cretABC"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != "s3cretABC\n" {
		t.Fatalf("%q %v", b, err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", fi.Mode().Perm())
		}
	}
	if err := WriteSecretFile(p, "other"); err == nil {
		t.Fatal("must refuse to overwrite")
	}
}

func TestPendingPathUniqueAndInConfigDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(session.EnvConfigDir, dir)
	d, err := PendingDir()
	if err != nil || d != dir {
		t.Fatalf("%q %v", d, err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p1 := PendingPasswordPath(dir, now)
	if filepath.Base(p1) != "pending-password-20260102T030405Z" {
		t.Fatal(p1)
	}
	if err := WriteSecretFile(p1, "x"); err != nil {
		t.Fatal(err)
	}
	if p2 := PendingPasswordPath(dir, now); p2 == p1 {
		t.Fatal("path reused")
	}
}

type fakeChanger struct {
	err   error
	calls int
	check func()
}

func (f *fakeChanger) ChangePassword(context.Context, string, string) error {
	f.calls++
	if f.check != nil {
		f.check()
	}
	return f.err
}

func (f *fakeChanger) ChangeTransactionPIN(context.Context, string, string) error {
	f.calls++
	return f.err
}

// The pending file must exist (0600, with the password) when the request
// reaches the server, and must still exist afterwards whatever the outcome.
func TestChangePasswordWritesPendingFileBeforeRequest(t *testing.T) {
	for name, status := range map[string]int{"accepted": http.StatusAccepted, "rejected": http.StatusBadRequest, "server error": 500} {
		t.Run(name, func(t *testing.T) {
			pending := filepath.Join(t.TempDir(), "pending-password-test")
			var sawFile bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				b, err := os.ReadFile(pending)
				sawFile = err == nil && string(b) == "abcDEF234ghjk\n"
				if fi, err := os.Stat(pending); err == nil && runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
					sawFile = false
				}
				w.WriteHeader(status)
				if status == 400 {
					_, _ = w.Write([]byte(`{"message":"Old password old-pw-x is wrong"}`))
				}
			}))
			defer srv.Close()
			c := meroshare.New(srv.URL + "/api/meroShare/")
			c.Token = "tok"
			out, err := ChangePassword(context.Background(), c, PasswordChange{Old: "old-pw-x", New: "abcDEF234ghjk", SaveTo: pending})
			if !sawFile {
				t.Fatal("pending file not written (0600) before the request")
			}
			if _, statErr := os.Stat(pending); statErr != nil {
				t.Fatal("pending file must never be deleted")
			}
			switch status {
			case http.StatusAccepted:
				if err != nil || out.Status != StatusChanged || out.SavedTo != pending {
					t.Fatalf("%+v %v", out, err)
				}
			case http.StatusBadRequest:
				if err == nil || strings.Contains(err.Error(), "old-pw-x") || !strings.Contains(err.Error(), pending) {
					t.Fatalf("err %v", err)
				}
			default:
				if err != nil || out.Status != StatusUnknown || !strings.Contains(out.Message, "whoami") {
					t.Fatalf("%+v %v", out, err)
				}
			}
		})
	}
}

func TestChangePasswordNoRequestWhenFileFails(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "exists")
	if err := os.WriteFile(existing, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeChanger{}
	if _, err := ChangePassword(context.Background(), f, PasswordChange{Old: "old-pw", New: "abcDEF234", SaveTo: existing}); err == nil || f.calls != 0 {
		t.Fatalf("err %v calls %d", err, f.calls)
	}
	if b, _ := os.ReadFile(existing); string(b) != "keep" {
		t.Fatal("existing file overwritten")
	}
}

func TestChangePasswordValidation(t *testing.T) {
	f := &fakeChanger{}
	for _, req := range []PasswordChange{
		{Old: "", New: "abcDEF1"},
		{Old: "abcDEF1", New: "abcDEF1"},
		{Old: "x", New: "ABC123"},
	} {
		if _, err := ChangePassword(context.Background(), f, req); err == nil {
			t.Errorf("%+v: want error", req)
		}
	}
	if f.calls != 0 {
		t.Fatal("request sent for invalid input")
	}
}

func TestChangePasswordNetworkErrorIsUnknownNotRetried(t *testing.T) {
	f := &fakeChanger{err: errors.New("dial tcp: i/o timeout")}
	out, err := ChangePassword(context.Background(), f, PasswordChange{Old: "old", New: "abcDEF234"})
	if err != nil || out.Status != StatusUnknown || f.calls != 1 {
		t.Fatalf("%+v %v calls=%d", out, err, f.calls)
	}
}

func TestChangePasswordUnauthorizedKeepsCause(t *testing.T) {
	f := &fakeChanger{err: &meroshare.APIError{StatusCode: 401}}
	_, err := ChangePassword(context.Background(), f, PasswordChange{Old: "old", New: "abcDEF234"})
	if !errors.Is(err, meroshare.ErrUnauthorized) {
		t.Fatalf("err %v", err)
	}
}

func TestChangePIN(t *testing.T) {
	f := &fakeChanger{}
	if out, err := ChangePIN(context.Background(), f, "1111", "2222"); err != nil || out.Status != StatusChanged {
		t.Fatalf("%+v %v", out, err)
	}
	for _, pins := range [][2]string{{"111", "2222"}, {"1111", "22a2"}, {"1111", "1111"}} {
		if _, err := ChangePIN(context.Background(), f, pins[0], pins[1]); err == nil {
			t.Errorf("%v: want error", pins)
		}
	}
	if f.calls != 1 {
		t.Fatalf("calls %d", f.calls)
	}
	f = &fakeChanger{err: &meroshare.APIError{StatusCode: 400, Message: "PIN 1111 invalid"}}
	_, err := ChangePIN(context.Background(), f, "1111", "2222")
	if err == nil || strings.Contains(err.Error(), "1111") {
		t.Fatalf("err %v", err)
	}
	f = &fakeChanger{err: &meroshare.APIError{StatusCode: 502}}
	if out, err := ChangePIN(context.Background(), f, "1111", "2222"); err != nil || out.Status != StatusUnknown {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestRedact(t *testing.T) {
	if got := Redact("a secret b", "secret", ""); got != "a **** b" {
		t.Fatal(got)
	}
}
