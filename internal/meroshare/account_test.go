package meroshare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// acctServer serves h under /api/ so the base URL is .../api/meroShare/ and
// "../" paths resolve like production.
func acctServer(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(srv.URL + "/api/meroShare/")
	c.Token = "tok"
	return c
}

func TestPasswordPolicy(t *testing.T) {
	c := acctServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/passwordPolicy/used/" || r.Header.Get("Authorization") != "tok" {
			t.Errorf("path %s auth %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`[
			{"label":"Minimum Length","passwordPolicyDesc":"password.min.length","passwordPolicyValue":"4"},
			{"label":"Lowercase","passwordPolicyDesc":"password.lowercase","passwordPolicyValue":3,"regularExpression":"[a-z]","passwordRegularExpressionLengthType":"MIN"},
			{"label":"Special","passwordPolicyValue":null}
		]`))
	})
	got, err := c.PasswordPolicy(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].IntValue() != 4 || got[1].IntValue() != 3 || got[2].IntValue() != 0 {
		t.Fatalf("got %+v", got)
	}
	if got[1].Text() != "At Least 3 Lowercase" || got[2].Text() != "" || got[0].Text() != "Minimum Length is 4" {
		t.Fatalf("texts %q %q %q", got[0].Text(), got[1].Text(), got[2].Text())
	}
}

func TestPasswordPolicyErrors(t *testing.T) {
	c := acctServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{not json`)) })
	if _, err := c.PasswordPolicy(context.Background()); err == nil {
		t.Fatal("want decode error")
	}
	c.Token = ""
	if _, err := c.PasswordPolicy(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("want ErrUnauthorized, got %v", err)
	}
}

func TestChangePassword202EmptyBody(t *testing.T) {
	c := acctServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Method != http.MethodPost || r.URL.Path != "/api/meroShare/changePassword/" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if body["oldPassword"] != "old-secret" || body["newPassword"] != "New-secret1" || body["confirmPassword"] != "New-secret1" {
			t.Errorf("body %v", body)
		}
		w.WriteHeader(http.StatusAccepted)
	})
	if err := c.ChangePassword(context.Background(), "old-secret", "New-secret1"); err != nil {
		t.Fatal(err)
	}
}

func TestChangePassword202WithMessage(t *testing.T) {
	c := acctServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"message":"Password has been changed successfully"}`))
	})
	if err := c.ChangePassword(context.Background(), "a", "b"); err != nil {
		t.Fatal(err)
	}
}

func TestChangePasswordRejected(t *testing.T) {
	c := acctServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"Old password does not match"}`))
	})
	err := c.ChangePassword(context.Background(), "a", "b")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 || !strings.Contains(err.Error(), "Old password does not match") {
		t.Fatalf("err = %v", err)
	}
}

func TestChangeTransactionPIN(t *testing.T) {
	c := acctServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/api/meroShare/changeTransactionPIN/" || body["oldTransactionPIN"] != "1111" ||
			body["newTransactionPIN"] != "2222" || body["confirmTransactionPIN"] != "2222" {
			t.Errorf("%s %v", r.URL.Path, body)
		}
		w.WriteHeader(http.StatusAccepted)
	})
	if err := c.ChangeTransactionPIN(context.Background(), "1111", "2222"); err != nil {
		t.Fatal(err)
	}
}

func TestChangeTransactionPINRejected(t *testing.T) {
	c := acctServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"Invalid transaction PIN"}`))
	})
	if err := c.ChangeTransactionPIN(context.Background(), "1111", "2222"); err == nil || !strings.Contains(err.Error(), "Invalid transaction PIN") {
		t.Fatalf("err = %v", err)
	}
}

func TestMyDetail(t *testing.T) {
	c := acctServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/meroShareView/myDetail/1301000000000000" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"name":"TEST USER","boid":"1301000000000000","dpName":"ALPHA CAPITAL",
			"accountStatusFlag":"A","subStatus":"Individual","confirmationWaived":true,"aod":"2020-01-01",
			"contact":9800000000,"email":"x@example.com","address":"KATHMANDU","bankName":"EXAMPLE BANK",
			"accountNumber":"00100000001234","panNumber":null,"unknownField":{"a":1}}`))
	})
	d, err := c.MyDetail(context.Background(), "1301000000000000")
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "TEST USER" || d.Contact != "9800000000" || d.ConfirmationWaived != "true" || d.PAN != "" || d.AccountOpenDate != "2020-01-01" {
		t.Fatalf("got %+v", d)
	}
	if m := d.Masked(); m.AccountNumber != "••••1234" || d.AccountNumber != "00100000001234" {
		t.Fatalf("masked %q orig %q", m.AccountNumber, d.AccountNumber)
	}
}

func TestMyDetailErrors(t *testing.T) {
	c := acctServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/empty") {
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
	if _, err := c.MyDetail(context.Background(), "x"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("want unauthorized, got %v", err)
	}
	if _, err := c.MyDetail(context.Background(), "empty"); err == nil {
		t.Fatal("empty body must be an error")
	}
	if _, err := c.MyDetail(context.Background(), " "); err == nil {
		t.Fatal("blank demat must be an error")
	}
}

func TestMaskAccount(t *testing.T) {
	for in, want := range map[string]string{"": "", "12": "••••", "00100000001234": "••••1234"} {
		if got := MaskAccount(in); got != want {
			t.Errorf("MaskAccount(%q) = %q, want %q", in, got, want)
		}
	}
}
