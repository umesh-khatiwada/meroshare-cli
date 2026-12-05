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

const (
	kindReapply = "reapply"
	kindEdit    = "edit"
)

// ChangeOptions selects an existing application to re-apply or edit.
type ChangeOptions struct {
	Scrip          string // case-insensitive; ignored if CompanyShareID is set
	CompanyShareID int
	Kitta          int    // 0 keeps the previously applied kitta
	Bank           string // reapply only: switch bank (code, id or name)
	AccountLast4   string // reapply only: switch account
	Now            time.Time
}

// PrepareReapply checks that an application was rejected and the issue is
// still open, and previews re-applying it. It makes no changes on the server.
func PrepareReapply(ctx context.Context, c *meroshare.Client, o ChangeOptions) (*Preview, error) {
	return prepareChange(ctx, c, o, kindReapply)
}

// PrepareEdit checks that an application can still be edited (the web app
// offers "edit") and previews the change. Bank and account cannot be changed
// by an edit. It makes no changes on the server.
func PrepareEdit(ctx context.Context, c *meroshare.Client, o ChangeOptions) (*Preview, error) {
	if strings.TrimSpace(o.Bank) != "" || strings.TrimSpace(o.AccountLast4) != "" {
		return nil, errors.New("an edit cannot change the bank or account; only kitta (and CRN)")
	}
	return prepareChange(ctx, c, o, kindEdit)
}

func prepareChange(ctx context.Context, c *meroshare.Client, o ChangeOptions, kind string) (*Preview, error) {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	issues, err := c.OpenIssues(ctx)
	if err != nil {
		return nil, meroshare.HintSessionError(err)
	}
	issue, err := pickIssue(issues, Options{Scrip: o.Scrip, CompanyShareID: o.CompanyShareID})
	if err != nil {
		return nil, err
	}

	app, detail, err := findApplication(ctx, c, issue)
	if err != nil {
		return nil, err
	}
	if err := checkAction(kind, issue, app, detail); err != nil {
		return nil, err
	}

	idetail, err := c.IssueDetail(ctx, issue.CompanyShareID)
	if err != nil {
		return nil, meroshare.HintSessionError(err)
	}
	closeAt, err := checkWindow(idetail, o.Now)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", issue.Scrip, err)
	}

	form, err := c.ReapplyForm(ctx, issue.CompanyShareID)
	if err != nil {
		return nil, err
	}
	formID := app.ApplicantFormID
	if f := int(form.ApplicantFormID); f != 0 && f != formID {
		return nil, fmt.Errorf("%s: existing application id mismatch (%d vs %d); check `meroshare-cli ipo status %s`", issue.Scrip, f, formID, issue.Scrip)
	}

	prev := int(form.AppliedKitta)
	if prev == 0 {
		prev = detail.AppliedKitta
	}
	kitta := o.Kitta
	if kitta == 0 {
		kitta = prev
	}
	if err := meroshare.ValidateKitta(idetail, kitta); err != nil {
		return nil, fmt.Errorf("%s: %w", issue.Scrip, err)
	}

	demat, boid := form.Demat, form.BOID
	if demat == "" || boid == "" {
		me, err := c.OwnDetail(ctx)
		if err != nil {
			return nil, meroshare.HintSessionError(err)
		}
		demat, boid = firstNonEmpty(demat, me.Demat), firstNonEmpty(boid, me.BOID)
	}
	if demat == "" || boid == "" {
		return nil, errors.New("profile has no demat/BOID; cannot continue")
	}

	bank, acct, err := resolveChangeAccount(ctx, c, form, o)
	if err != nil {
		return nil, err
	}

	price := idetail.PricePerUnit
	if price == 0 {
		price = form.SharePerUnit
	}
	return &Preview{
		CompanyShareID:  issue.CompanyShareID,
		Scrip:           issue.Scrip,
		CompanyName:     issue.CompanyName,
		ShareType:       issue.ShareType,
		SubGroup:        issue.SubGroup,
		Kitta:           kitta,
		PricePerUnit:    price,
		Amount:          float64(kitta) * price,
		BankID:          bank.ID,
		BankCode:        bank.Code,
		BankName:        bank.Name,
		AccountLast4:    last4(acct.AccountNumber),
		AccountType:     acct.AccountTypeName,
		Branch:          firstNonEmpty(acct.BranchName, form.AccountBranchName),
		CloseDate:       firstNonEmpty(idetail.CloseDate, issue.CloseDate),
		Action:          kind,
		ApplicantFormID: formID,
		PreviousKitta:   prev,
		PreviousStatus:  detail.Status,
		PreviousRemark:  detail.Remark,
		closeAt:         closeAt,
		kind:            kind,
		formID:          int(form.ID),
		req: meroshare.ApplyRequest{
			Demat:           demat,
			BOID:            boid,
			AccountNumber:   acct.AccountNumber,
			CustomerID:      acct.ID,
			AccountBranchID: acct.AccountBranchID,
			AccountTypeID:   acct.AccountTypeID,
			AppliedKitta:    strconv.Itoa(kitta),
			CompanyShareID:  strconv.Itoa(issue.CompanyShareID),
			BankID:          strconv.Itoa(bank.ID),
		},
	}, nil
}

// findApplication finds the user's application for an issue and its report.
func findApplication(ctx context.Context, c *meroshare.Client, issue meroshare.Issue) (meroshare.Application, *meroshare.ApplicationDetail, error) {
	apps, err := c.Applications(ctx)
	if err != nil {
		return meroshare.Application{}, nil, meroshare.HintSessionError(err)
	}
	var matches []meroshare.Application
	for _, a := range apps {
		if a.CompanyShareID == issue.CompanyShareID {
			matches = append(matches, a)
		}
	}
	switch len(matches) {
	case 0:
		return meroshare.Application{}, nil, fmt.Errorf("%s: no existing application found; use `meroshare-cli ipo apply`", issue.Scrip)
	case 1:
	default:
		return meroshare.Application{}, nil, fmt.Errorf("%s: %d applications found for share id %d; use the MeroShare web app", issue.Scrip, len(matches), issue.CompanyShareID)
	}
	d, err := c.ApplicationDetail(ctx, matches[0].ApplicantFormID)
	if err != nil {
		return meroshare.Application{}, nil, meroshare.HintSessionError(err)
	}
	return matches[0], d, nil
}

// checkAction allows a reapply only for a rejected application and an edit
// only when the web app offers it.
func checkAction(kind string, issue meroshare.Issue, app meroshare.Application, d *meroshare.ApplicationDetail) error {
	actions := []string{issue.Action, app.Action, d.Action}
	offered := func(want string) bool {
		for _, a := range actions {
			if strings.EqualFold(a, want) {
				return true
			}
		}
		return false
	}
	known := false
	for _, a := range actions {
		known = known || a != ""
	}
	state := fmt.Sprintf("status %q", firstNonEmpty(d.Status, app.Status))
	if d.Remark != "" {
		state += fmt.Sprintf(", remark %q", d.Remark)
	}
	switch kind {
	case kindReapply:
		if offered(kindReapply) {
			return nil
		}
		if !known && rejected(app.Status, d.Status, d.Stage) {
			return nil
		}
		if offered(kindEdit) {
			return fmt.Errorf("%s: application is not rejected (%s); it can be edited instead: `meroshare-cli ipo edit %s`", issue.Scrip, state, issue.Scrip)
		}
		return fmt.Errorf("%s: re-apply is only possible after a rejection (%s)", issue.Scrip, state)
	case kindEdit:
		if offered(kindEdit) {
			return nil
		}
		if offered(kindReapply) {
			return fmt.Errorf("%s: application was rejected (%s); use `meroshare-cli ipo reapply %s`", issue.Scrip, state, issue.Scrip)
		}
		return fmt.Errorf("%s: MeroShare does not offer editing this application (%s)", issue.Scrip, state)
	}
	return fmt.Errorf("unknown change %q", kind)
}

func rejected(v ...string) bool {
	for _, s := range v {
		if strings.Contains(strings.ToLower(s), "reject") {
			return true
		}
	}
	return false
}

// resolveChangeAccount keeps the bank and account of the existing form unless
// the caller asked to switch (reapply only).
func resolveChangeAccount(ctx context.Context, c *meroshare.Client, form *meroshare.ReapplyForm, o ChangeOptions) (meroshare.Bank, meroshare.BankAccount, error) {
	banks, err := c.Banks(ctx)
	if err != nil {
		return meroshare.Bank{}, meroshare.BankAccount{}, meroshare.HintSessionError(err)
	}
	override := strings.TrimSpace(o.Bank) != "" || strings.TrimSpace(o.AccountLast4) != ""
	var bank meroshare.Bank
	if strings.TrimSpace(o.Bank) != "" {
		if bank, err = pickBank(banks, o.Bank); err != nil {
			return meroshare.Bank{}, meroshare.BankAccount{}, err
		}
	} else {
		found := false
		for _, b := range banks {
			if b.ID == int(form.BankID) {
				bank, found = b, true
			}
		}
		if !found {
			if bank, err = pickBank(banks, ""); err != nil {
				return meroshare.Bank{}, meroshare.BankAccount{}, fmt.Errorf("the bank of the existing application is no longer linked; %w", err)
			}
			override = true
		}
	}
	accts, err := c.BankAccounts(ctx, bank.ID)
	if err != nil {
		return meroshare.Bank{}, meroshare.BankAccount{}, meroshare.HintSessionError(err)
	}
	if override {
		a, err := pickAccount(accts, o.AccountLast4, bank.Name)
		return bank, a, err
	}
	for _, a := range accts {
		if (form.CustomerID != 0 && a.ID == int(form.CustomerID)) || (form.AccountNumber != "" && a.AccountNumber == form.AccountNumber) {
			return bank, a, nil
		}
	}
	a, err := pickAccount(accts, "", bank.Name)
	if err != nil {
		return meroshare.Bank{}, meroshare.BankAccount{}, fmt.Errorf("the account of the existing application was not found; %w", err)
	}
	return bank, a, nil
}

// SubmitChange sends a previewed reapply or edit exactly once. Like Submit, it
// never retries; an ambiguous result is checked once against the application
// report and otherwise reported as StatusUnknown.
func SubmitChange(ctx context.Context, c *meroshare.Client, p *Preview, s Secrets) (*Outcome, error) {
	if p == nil || p.req.Demat == "" || (p.kind != kindReapply && p.kind != kindEdit) || p.ApplicantFormID == 0 {
		return nil, errors.New("invalid reapply/edit preview; run the preview again")
	}
	if strings.TrimSpace(s.CRN) == "" || strings.TrimSpace(s.PIN) == "" {
		return nil, errors.New("CRN and transaction PIN are required")
	}
	if !p.closeAt.IsZero() && !time.Now().Before(p.closeAt) {
		return nil, fmt.Errorf("%s: issue closed %s; nothing was sent", p.Scrip, p.closeAt.In(nepal).Format("2006-01-02 15:04 MST"))
	}
	// Re-check right before sending, in case it changed since the preview
	// (another preview, another session, the web app).
	if err := recheck(ctx, c, p); err != nil {
		return nil, err
	}

	req := p.req
	req.CRN, req.TransactionPIN = s.CRN, s.PIN
	var res *meroshare.ApplyResult
	var err error
	if p.kind == kindReapply {
		res, err = c.Reapply(ctx, p.ApplicantFormID, req)
	} else {
		res, err = c.EditApplication(ctx, p.ApplicantFormID, meroshare.EditRequest{ApplyRequest: req, ID: p.formID})
	}
	if err == nil {
		msg := strings.TrimSpace(res.Message)
		if msg == "" {
			msg = "Request accepted."
		}
		return &Outcome{Status: StatusApplied, Message: redact(msg, s) + fmt.Sprintf(" Check `meroshare-cli ipo status %s` for the bank's response.", p.Scrip)}, nil
	}

	var apiErr *meroshare.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 && apiErr.StatusCode != http.StatusRequestTimeout {
		return nil, fmt.Errorf("%s rejected: %s", p.kind, redact(apiErr.Error(), s))
	}

	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if d, herr := c.ApplicationDetail(checkCtx, p.ApplicantFormID); herr == nil && changed(p, d) {
		return &Outcome{Status: StatusConfirmed, Message: fmt.Sprintf("%s for %s went through (application now %s, %d kitta).", p.kind, p.Scrip, d.Status, d.AppliedKitta)}, nil
	}
	return &Outcome{
		Status: StatusUnknown,
		Message: fmt.Sprintf("Result unknown (%s). Do NOT retry; check `meroshare-cli ipo status %s` in a few minutes.",
			redact(err.Error(), s), p.Scrip),
	}, nil
}

func recheck(ctx context.Context, c *meroshare.Client, p *Preview) error {
	fail := func(err error) error {
		return fmt.Errorf("could not re-check %s; nothing was sent: %w", p.Scrip, meroshare.HintSessionError(err))
	}
	issues, err := c.OpenIssues(ctx)
	if err != nil {
		return fail(err)
	}
	issue, err := pickIssue(issues, Options{CompanyShareID: p.CompanyShareID})
	if err != nil {
		return fmt.Errorf("%s is no longer open; nothing was sent", p.Scrip)
	}
	d, err := c.ApplicationDetail(ctx, p.ApplicantFormID)
	if err != nil {
		return fail(err)
	}
	if err := checkAction(p.kind, issue, meroshare.Application{}, d); err != nil {
		return fmt.Errorf("%w; nothing was sent", err)
	}
	return nil
}

// changed reports whether the report shows the change took effect.
func changed(p *Preview, d *meroshare.ApplicationDetail) bool {
	if p.kind == kindReapply {
		return !strings.EqualFold(d.Action, kindReapply) && !rejected(d.Status, d.Stage)
	}
	return p.Kitta != p.PreviousKitta && d.AppliedKitta == p.Kitta
}
