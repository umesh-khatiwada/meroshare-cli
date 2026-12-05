package meroshare

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// LooseString decodes a JSON string, number, boolean or null into a string.
// The MeroShare backend is inconsistent about scalar types (e.g. a policy
// value may be "4" or 4), so account fields use it to stay permissive.
type LooseString string

// UnmarshalJSON implements json.Unmarshaler.
func (s *LooseString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0 || bytes.Equal(b, []byte("null")):
		*s = ""
	case b[0] == '"':
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = LooseString(v)
	case b[0] == '{' || b[0] == '[':
		return fmt.Errorf("expected a scalar, got %s", b[:1])
	default:
		*s = LooseString(b) // number or boolean literal
	}
	return nil
}

// PasswordPolicy is one rule of the MeroShare password policy, as returned by
// passwordPolicy/used/. A rule either bounds the length
// (PasswordPolicyDesc "password.min.length" / "password.max.length") or
// counts matches of RegularExpression against the password, compared with
// Value according to LengthType ("MIN", "MAX" or "FIX"). A Value of 0
// disables the rule.
type PasswordPolicy struct {
	Label             string      `json:"label"`
	Desc              string      `json:"passwordPolicyDesc"`
	Value             LooseString `json:"passwordPolicyValue"`
	RegularExpression string      `json:"regularExpression,omitempty"`
	LengthType        string      `json:"passwordRegularExpressionLengthType,omitempty"`
}

// IntValue returns the numeric policy value (0 when missing or not a number).
func (p PasswordPolicy) IntValue() int {
	n, err := strconv.Atoi(strings.TrimSpace(string(p.Value)))
	if err != nil {
		return 0
	}
	return n
}

// Text renders the rule the way the MeroShare web app does
// (e.g. "At Least 3 Lowercase"). It returns "" for a disabled rule.
func (p PasswordPolicy) Text() string {
	if p.IntValue() == 0 {
		return ""
	}
	switch p.LengthType {
	case "MAX":
		return fmt.Sprintf("At Most %s %s", p.Value, p.Label)
	case "MIN":
		return fmt.Sprintf("At Least %s %s", p.Value, p.Label)
	case "FIX":
		return fmt.Sprintf("%s must be %s", p.Label, p.Value)
	case "":
		return fmt.Sprintf("%s is %s", p.Label, p.Value)
	default:
		return p.Label
	}
}

// MyDetail is the KYC detail of a demat account (meroShareView/myDetail/).
// Fields mirror the MeroShare "My Details" page. AccountNumber is the full
// bank account number: show it only via Masked.
type MyDetail struct {
	Name                  string      `json:"name"`
	BOID                  string      `json:"boid"`
	DPName                string      `json:"dpName"`
	AccountStatusFlag     LooseString `json:"accountStatusFlag"`
	SubStatus             LooseString `json:"subStatus"`
	ConfirmationWaived    LooseString `json:"confirmationWaived"`
	AccountOpenDate       string      `json:"aod"`
	Gender                string      `json:"gender"`
	DOB                   string      `json:"dob"`
	CitizenshipNumber     string      `json:"citizenshipNumber"`
	CitizenshipIssuedFrom string      `json:"issuedFrom"`
	CitizenshipIssuedDate string      `json:"issuedDate"`
	PAN                   LooseString `json:"panNumber"`
	FatherMotherName      string      `json:"fatherMotherName"`
	GrandfatherSpouseName string      `json:"grandfatherSpouseName"`
	Contact               LooseString `json:"contact"`
	Email                 string      `json:"email"`
	Address               string      `json:"address"`
	BankName              string      `json:"bankName"`
	BankCode              string      `json:"bankCode,omitempty"`
	AccountNumber         LooseString `json:"accountNumber"`
	AccountType           string      `json:"accountType,omitempty"`
}

// Masked returns a copy of d with the bank account number reduced to its last
// four digits (e.g. "••••1234"), for display.
func (d MyDetail) Masked() MyDetail {
	d.AccountNumber = LooseString(MaskAccount(string(d.AccountNumber)))
	return d
}

// MaskAccount keeps only the last four characters of an account number.
func MaskAccount(n string) string {
	n = strings.TrimSpace(n)
	if n == "" {
		return ""
	}
	r := []rune(n)
	if len(r) <= 4 {
		return "••••"
	}
	return "••••" + string(r[len(r)-4:])
}

// PasswordPolicy returns the password rules currently enforced by MeroShare.
func (c *Client) PasswordPolicy(ctx context.Context) ([]PasswordPolicy, error) {
	var out []PasswordPolicy
	if _, err := c.do(ctx, http.MethodGet, "../passwordPolicy/used/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("fetch password policy: %w", err)
	}
	return nonNil(out), nil
}

// ChangePassword changes the MeroShare login password. Any 2xx response is
// success (the live server answers HTTP 202, sometimes with an empty body).
// The request is sent exactly once; callers must not retry it.
func (c *Client) ChangePassword(ctx context.Context, oldPassword, newPassword string) error {
	body := map[string]string{
		"oldPassword":     oldPassword,
		"newPassword":     newPassword,
		"confirmPassword": newPassword,
	}
	if _, err := c.do(ctx, http.MethodPost, "changePassword/", body, nil, true); err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	return nil
}

// ChangeTransactionPIN changes the 4-digit transaction PIN used to apply for
// issues. Any 2xx response is success. Sent exactly once; never retried.
func (c *Client) ChangeTransactionPIN(ctx context.Context, oldPIN, newPIN string) error {
	body := map[string]string{
		"oldTransactionPIN":     oldPIN,
		"newTransactionPIN":     newPIN,
		"confirmTransactionPIN": newPIN,
	}
	if _, err := c.do(ctx, http.MethodPost, "changeTransactionPIN/", body, nil, true); err != nil {
		return fmt.Errorf("change transaction PIN: %w", err)
	}
	return nil
}

// MyDetail returns the KYC detail (address, contact, bank, citizenship) for
// a demat number, as shown on the MeroShare "My Details" page.
func (c *Client) MyDetail(ctx context.Context, demat string) (*MyDetail, error) {
	demat = strings.TrimSpace(demat)
	if demat == "" {
		return nil, fmt.Errorf("fetch my details: demat is required")
	}
	var out MyDetail
	if _, err := c.do(ctx, http.MethodGet, "../meroShareView/myDetail/"+url.PathEscape(demat), nil, &out, true); err != nil {
		return nil, fmt.Errorf("fetch my details: %w", err)
	}
	if out.BOID == "" && out.Name == "" {
		return nil, fmt.Errorf("fetch my details: no detail found for this demat")
	}
	return &out, nil
}
