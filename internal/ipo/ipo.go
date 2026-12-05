// Package ipo holds the IPO application workflow shared by the CLI and the
// MCP server: resolve the issue, bank and account, check eligibility, and
// submit exactly once.
package ipo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"meroshare-cli/internal/meroshare"
)

// Nepal Standard Time (UTC+05:45), used for timestamps without a zone.
var nepal = time.FixedZone("NPT", 5*3600+45*60)

// Options selects what to apply for.
type Options struct {
	Scrip          string // case-insensitive; ignored if CompanyShareID is set
	CompanyShareID int    // disambiguates when one scrip has several open issues
	Kitta          int
	Bank           string // bank code, id or unique name fragment; optional if one bank is linked
	AccountLast4   string // required only when the bank has several accounts
	Now            time.Time
}

// Preview describes an application before it is submitted. It carries no
// secrets and shows only the last four digits of the bank account.
type Preview struct {
	CompanyShareID int     `json:"companyShareId"`
	Scrip          string  `json:"scrip"`
	CompanyName    string  `json:"companyName"`
	ShareType      string  `json:"shareType"`
	SubGroup       string  `json:"subGroup"`
	Kitta          int     `json:"kitta"`
	PricePerUnit   float64 `json:"pricePerUnit"`
	Amount         float64 `json:"amount"`
	BankID         int     `json:"bankId"`
	BankCode       string  `json:"bankCode"`
	BankName       string  `json:"bankName"`
	AccountLast4   string  `json:"accountLast4"`
	AccountType    string  `json:"accountType"`
	Branch         string  `json:"branch"`
	CloseDate      string  `json:"closeDate"`

	// Set only for a reapply or edit preview (see PrepareReapply / PrepareEdit).
	Action          string `json:"action,omitempty"` // "reapply" or "edit"
	ApplicantFormID int    `json:"applicantFormId,omitempty"`
	PreviousKitta   int    `json:"previousKitta,omitempty"`
	PreviousStatus  string `json:"previousStatus,omitempty"`
	PreviousRemark  string `json:"previousRemark,omitempty"`

	req     meroshare.ApplyRequest
	closeAt time.Time
	kind    string // "" (apply), kindReapply or kindEdit; not settable by callers
	formID  int    // id of the existing form, sent with an edit
}

// Kind reports what Submit function a preview is for: "apply", "reapply" or "edit".
func (p *Preview) Kind() string {
	if p == nil || p.kind == "" {
		return "apply"
	}
	return p.kind
}

// Secrets are the values the bank needs to block the amount. They never come
// from flags or tool arguments and never appear in output or errors.
type Secrets struct {
	CRN string
	PIN string
}

// Outcome statuses.
const (
	StatusApplied   = "applied"
	StatusConfirmed = "applied_confirmed_in_history"
	StatusUnknown   = "unknown"
)

// Outcome is the result of Submit.
type Outcome struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// Prepare resolves everything needed for an application and checks that it
// is allowed. It makes no changes on the server.
func Prepare(ctx context.Context, c *meroshare.Client, o Options) (*Preview, error) {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	issues, err := c.OpenIssues(ctx)
	if err != nil {
		return nil, err
	}
	issue, err := pickIssue(issues, o)
	if err != nil {
		return nil, err
	}
	if issue.Action != "" {
		return nil, fmt.Errorf("%s: you have already applied, or an application is in progress (action %q); see `meroshare-cli ipo reapply` / `ipo edit`", issue.Scrip, issue.Action)
	}

	detail, err := c.IssueDetail(ctx, issue.CompanyShareID)
	if err != nil {
		return nil, err
	}
	closeAt, err := checkWindow(detail, o.Now)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", issue.Scrip, err)
	}
	if err := meroshare.ValidateKitta(detail, o.Kitta); err != nil {
		return nil, fmt.Errorf("%s: %w", issue.Scrip, err)
	}

	apps, err := c.Applications(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		if a.CompanyShareID == issue.CompanyShareID {
			return nil, fmt.Errorf("%s: already applied (status %s); see `meroshare-cli ipo status %s`", issue.Scrip, a.Status, issue.Scrip)
		}
	}

	me, err := c.OwnDetail(ctx)
	if err != nil {
		return nil, err
	}
	if me.Demat == "" || me.BOID == "" {
		return nil, errors.New("profile has no demat/BOID; cannot apply")
	}

	banks, err := c.Banks(ctx)
	if err != nil {
		return nil, err
	}
	bank, err := pickBank(banks, o.Bank)
	if err != nil {
		return nil, err
	}
	accounts, err := c.BankAccounts(ctx, bank.ID)
	if err != nil {
		return nil, err
	}
	acct, err := pickAccount(accounts, o.AccountLast4, bank.Name)
	if err != nil {
		return nil, err
	}

	price := detail.PricePerUnit
	return &Preview{
		CompanyShareID: issue.CompanyShareID,
		Scrip:          issue.Scrip,
		CompanyName:    issue.CompanyName,
		ShareType:      issue.ShareType,
		SubGroup:       issue.SubGroup,
		Kitta:          o.Kitta,
		PricePerUnit:   price,
		Amount:         float64(o.Kitta) * price,
		BankID:         bank.ID,
		BankCode:       bank.Code,
		BankName:       bank.Name,
		AccountLast4:   last4(acct.AccountNumber),
		AccountType:    acct.AccountTypeName,
		Branch:         acct.BranchName,
		CloseDate:      firstNonEmpty(detail.CloseDate, issue.CloseDate),
		closeAt:        closeAt,
		req: meroshare.ApplyRequest{
			Demat:           me.Demat,
			BOID:            me.BOID,
			AccountNumber:   acct.AccountNumber,
			CustomerID:      acct.ID,
			AccountBranchID: acct.AccountBranchID,
			AccountTypeID:   acct.AccountTypeID,
			AppliedKitta:    strconv.Itoa(o.Kitta),
			CompanyShareID:  strconv.Itoa(issue.CompanyShareID),
			BankID:          strconv.Itoa(bank.ID),
		},
	}, nil
}

// Submit sends the application exactly once. It never retries: if the result
// is ambiguous (timeout, network error, 5xx, unreadable reply) it checks the
// application history once and otherwise reports StatusUnknown, because the
// application may still have been created.
func Submit(ctx context.Context, c *meroshare.Client, p *Preview, s Secrets) (*Outcome, error) {
	if p == nil || p.req.Demat == "" {
		return nil, errors.New("invalid preview; run prepare again")
	}
	if p.kind != "" {
		return nil, fmt.Errorf("this is a %s preview, not a new application; nothing was applied", p.kind)
	}
	if strings.TrimSpace(s.CRN) == "" || strings.TrimSpace(s.PIN) == "" {
		return nil, errors.New("CRN and transaction PIN are required")
	}
	if !p.closeAt.IsZero() && !time.Now().Before(p.closeAt) {
		return nil, fmt.Errorf("%s: issue closed %s; nothing was applied", p.Scrip, p.closeAt.In(nepal).Format("2006-01-02 15:04 MST"))
	}
	// Re-check history right before sending, in case it was applied since
	// the preview (another preview, another session, the web app).
	apps, err := c.Applications(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not confirm %s is not already applied; nothing was applied: %w", p.Scrip, err)
	}
	for _, a := range apps {
		if a.CompanyShareID == p.CompanyShareID {
			return nil, fmt.Errorf("%s: already applied (status %s); nothing was applied", p.Scrip, a.Status)
		}
	}

	req := p.req
	req.CRN, req.TransactionPIN = s.CRN, s.PIN

	res, err := c.Apply(ctx, req)
	if err == nil {
		msg := strings.TrimSpace(res.Message)
		if msg == "" {
			msg = "Application submitted."
		}
		return &Outcome{Status: StatusApplied, Message: redact(msg, s)}, nil
	}

	var apiErr *meroshare.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 && apiErr.StatusCode != http.StatusRequestTimeout {
		return nil, fmt.Errorf("application rejected: %s", redact(apiErr.Error(), s))
	}

	// Ambiguous: the request may have reached the server. Check history once,
	// with a fresh context in case ctx is what timed out.
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if apps, herr := c.Applications(checkCtx); herr == nil {
		for _, a := range apps {
			if a.CompanyShareID == p.CompanyShareID {
				return &Outcome{Status: StatusConfirmed, Message: fmt.Sprintf("Applied for %s (confirmed in application history, status %s).", p.Scrip, a.Status)}, nil
			}
		}
	}
	return &Outcome{
		Status: StatusUnknown,
		Message: fmt.Sprintf("Result unknown (%s). Do NOT re-apply; check `meroshare-cli ipo status %s` in a few minutes.",
			redact(err.Error(), s), p.Scrip),
	}, nil
}

func pickIssue(issues []meroshare.Issue, o Options) (meroshare.Issue, error) {
	if o.CompanyShareID > 0 {
		for _, i := range issues {
			if i.CompanyShareID == o.CompanyShareID {
				return i, nil
			}
		}
		return meroshare.Issue{}, fmt.Errorf("no open issue with share id %d; see `meroshare-cli ipo list`", o.CompanyShareID)
	}
	scrip := strings.TrimSpace(o.Scrip)
	if scrip == "" {
		return meroshare.Issue{}, errors.New("scrip is required")
	}
	var matches []meroshare.Issue
	for _, i := range issues {
		if strings.EqualFold(i.Scrip, scrip) {
			matches = append(matches, i)
		}
	}
	switch len(matches) {
	case 0:
		return meroshare.Issue{}, fmt.Errorf("no open issue for %q; see `meroshare-cli ipo list`", scrip)
	case 1:
		return matches[0], nil
	}
	opts := make([]string, len(matches))
	for i, m := range matches {
		opts[i] = fmt.Sprintf("share id %d: %s, %s", m.CompanyShareID, m.ShareType, m.SubGroup)
	}
	return meroshare.Issue{}, fmt.Errorf("%s has %d open issues; pick one with its share id (%s)", scrip, len(matches), strings.Join(opts, "; "))
}

func pickBank(banks []meroshare.Bank, q string) (meroshare.Bank, error) {
	list := func() string {
		s := make([]string, len(banks))
		for i, b := range banks {
			s[i] = fmt.Sprintf("%s (code %s)", b.Name, b.Code)
		}
		return strings.Join(s, ", ")
	}
	q = strings.TrimSpace(q)
	if q == "" {
		switch len(banks) {
		case 0:
			return meroshare.Bank{}, errors.New("no bank is linked to this MeroShare account")
		case 1:
			return banks[0], nil
		}
		return meroshare.Bank{}, fmt.Errorf("several banks are linked; choose one: %s", list())
	}
	for _, b := range banks {
		if b.Code == q || strconv.Itoa(b.ID) == q {
			return b, nil
		}
	}
	var matches []meroshare.Bank
	for _, b := range banks {
		if strings.Contains(strings.ToLower(b.Name), strings.ToLower(q)) {
			matches = append(matches, b)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return meroshare.Bank{}, fmt.Errorf("bank %q does not match exactly one linked bank: %s", q, list())
}

func pickAccount(accts []meroshare.BankAccount, l4, bank string) (meroshare.BankAccount, error) {
	l4 = strings.TrimSpace(l4)
	if l4 == "" {
		switch len(accts) {
		case 0:
			return meroshare.BankAccount{}, fmt.Errorf("no account found at %s", bank)
		case 1:
			return accts[0], nil
		}
	}
	var matches []meroshare.BankAccount
	for _, a := range accts {
		if l4 != "" && strings.HasSuffix(a.AccountNumber, l4) {
			matches = append(matches, a)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	ends := make([]string, len(accts))
	for i, a := range accts {
		ends[i] = "••••" + last4(a.AccountNumber)
	}
	return meroshare.BankAccount{}, fmt.Errorf("choose an account at %s by its last 4 digits: %s", bank, strings.Join(ends, ", "))
}

// checkWindow verifies now is inside the issue window and returns the close
// time (zero if the server sent none). Unparseable timestamps are an error.
func checkWindow(d *meroshare.IssueDetail, now time.Time) (time.Time, error) {
	var openAt, closeAt time.Time
	var err error
	if d.OpenAt != "" {
		if openAt, err = parseTime(d.OpenAt); err != nil {
			return time.Time{}, fmt.Errorf("cannot read issue open time %q", d.OpenAt)
		}
		if now.Before(openAt) {
			return time.Time{}, fmt.Errorf("issue opens %s", openAt.In(nepal).Format("2006-01-02 15:04 MST"))
		}
	}
	if d.CloseAt != "" {
		if closeAt, err = parseTime(d.CloseAt); err != nil {
			return time.Time{}, fmt.Errorf("cannot read issue close time %q", d.CloseAt)
		}
		if !now.Before(closeAt) {
			return time.Time{}, fmt.Errorf("issue closed %s", closeAt.In(nepal).Format("2006-01-02 15:04 MST"))
		}
	}
	return closeAt, nil
}

// parseTime accepts RFC 3339 (with or without a colon in the offset, with or
// without fractional seconds), or a zone-less timestamp taken as Nepal time.
func parseTime(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999-0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, nepal); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognised time %q", s)
}

// redact removes secret values (4+ characters) from a message.
func redact(msg string, s Secrets) string {
	for _, v := range []string{s.CRN, s.PIN} {
		if len(v) >= 4 {
			msg = strings.ReplaceAll(msg, v, "****")
		}
	}
	return msg
}

func last4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
