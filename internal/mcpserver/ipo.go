package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"meroshare-cli/internal/ipo"
	"meroshare-cli/internal/meroshare"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const tokenTTL = 10 * time.Minute

func registerIPOTools(s *mcp.Server, allowApply bool, now func() time.Time) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_open_issues",
		Description: "List IPO/FPO issues currently open to the logged-in user, with share id, scrip, type, sub-group, close date and whether already applied (action).",
		Annotations: &mcp.ToolAnnotations{Title: "Open issues", ReadOnlyHint: true},
	}, listOpenIssues)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "ipo_status",
		Description: "Application history. With a scrip, also returns allotment detail (status, stage, remark, applied and allotted kitta, amount).",
		Annotations: &mcp.ToolAnnotations{Title: "IPO status", ReadOnlyHint: true},
	}, ipoStatus)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_banks",
		Description: "List banks linked to the MeroShare account (id, code, name).",
		Annotations: &mcp.ToolAnnotations{Title: "Linked banks", ReadOnlyHint: true},
	}, listBanks)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "ipo_history",
		Description: "Old (pre-migration) IPO application history. With a scrip, also returns the old application's detail (status, remark, applied and allotted kitta).",
		Annotations: &mcp.ToolAnnotations{Title: "Old IPO history", ReadOnlyHint: true},
	}, ipoHistory)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "portfolio",
		Description: "Holdings in the user's demat account with last traded price, previous close and totals.",
		Annotations: &mcp.ToolAnnotations{Title: "Portfolio", ReadOnlyHint: true},
	}, portfolio)

	if !allowApply {
		return
	}
	a := &applier{pending: map[string]pending{}, now: now}
	f := false
	mcp.AddTool(s, &mcp.Tool{
		Name: "preview_ipo_application",
		Description: "Check and preview an IPO application without applying: resolves issue, bank and account, validates kitta and the issue window, refuses if already applied. " +
			"Returns a one-time confirmation_token valid for 10 minutes. Show the preview to the user and get their explicit confirmation before calling apply_ipo.",
		Annotations: &mcp.ToolAnnotations{Title: "Preview IPO application", ReadOnlyHint: true},
	}, a.preview)

	mcp.AddTool(s, &mcp.Tool{
		Name: "apply_ipo",
		Description: "Submit a previewed IPO application. THIS BLOCKS REAL MONEY in the user's bank account. Only call after the user explicitly confirmed the previewed scrip, kitta and bank in this conversation. " +
			"Takes only the confirmation_token from preview_ipo_application; CRN and PIN come from the server environment. Sent once, never retried. If status is \"unknown\", do not apply again; check ipo_status.",
		Annotations: &mcp.ToolAnnotations{Title: "Apply for IPO", DestructiveHint: boolPtr(true), IdempotentHint: false, OpenWorldHint: &f},
	}, a.apply)

	registerChangeTools(s, a)
}

func boolPtr(b bool) *bool { return &b }

// IssuesOutput is the output of list_open_issues.
type IssuesOutput struct {
	Issues []meroshare.Issue `json:"issues"`
}

// StatusInput is the input of ipo_status.
type StatusInput struct {
	Scrip string `json:"scrip,omitempty" jsonschema:"optional scrip to get allotment detail for"`
}

// ApplicationsOutput is the output of ipo_status.
type ApplicationsOutput struct {
	Applications []meroshare.Application        `json:"applications"`
	Details      []*meroshare.ApplicationDetail `json:"details,omitempty"`
}

// BanksOutput is the output of list_banks.
type BanksOutput struct {
	Banks []meroshare.Bank `json:"banks"`
}

func listOpenIssues(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, IssuesOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, IssuesOutput{}, err
	}
	issues, err := c.OpenIssues(ctx)
	if err != nil {
		return nil, IssuesOutput{}, authErr(err)
	}
	return nil, IssuesOutput{Issues: issues}, nil
}

func ipoStatus(ctx context.Context, _ *mcp.CallToolRequest, in StatusInput) (*mcp.CallToolResult, ApplicationsOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, ApplicationsOutput{}, err
	}
	apps, err := c.Applications(ctx)
	if err != nil {
		return nil, ApplicationsOutput{}, authErr(err)
	}
	out := ApplicationsOutput{Applications: apps}
	if q := strings.TrimSpace(in.Scrip); q != "" {
		for _, a := range apps {
			if strings.EqualFold(a.Scrip, q) {
				d, err := c.ApplicationDetail(ctx, a.ApplicantFormID)
				if err != nil {
					return nil, ApplicationsOutput{}, authErr(err)
				}
				out.Details = append(out.Details, d)
			}
		}
		if len(out.Details) == 0 {
			return nil, ApplicationsOutput{}, fmt.Errorf("no application found for %q", q)
		}
	}
	return nil, out, nil
}

func listBanks(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, BanksOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, BanksOutput{}, err
	}
	banks, err := c.Banks(ctx)
	if err != nil {
		return nil, BanksOutput{}, authErr(err)
	}
	return nil, BanksOutput{Banks: banks}, nil
}

func portfolio(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *meroshare.Portfolio, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	me, err := c.OwnDetail(ctx)
	if err != nil {
		return nil, nil, authErr(err)
	}
	p, err := c.Portfolio(ctx, me.Demat, me.ClientCode)
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, p, nil
}

func authErr(err error) error {
	if errors.Is(err, meroshare.ErrUnauthorized) {
		return errors.New("session expired or invalid; call the login tool")
	}
	return err
}

type pending struct {
	preview *ipo.Preview
	expires time.Time
}

type applier struct {
	mu      sync.Mutex
	pending map[string]pending
	now     func() time.Time
}

// PreviewInput is the input of preview_ipo_application.
type PreviewInput struct {
	Scrip          string `json:"scrip,omitempty" jsonschema:"scrip of the open issue, e.g. EXAMPLE"`
	CompanyShareID int    `json:"company_share_id,omitempty" jsonschema:"share id, needed when a scrip has several open issues"`
	Kitta          int    `json:"kitta" jsonschema:"number of units to apply for"`
	Bank           string `json:"bank,omitempty" jsonschema:"bank code, id or name; optional if one bank is linked"`
	AccountLast4   string `json:"account_last4,omitempty" jsonschema:"last 4 digits of the account if the bank has several"`
}

// PreviewOutput is the output of preview_ipo_application.
type PreviewOutput struct {
	Preview           *ipo.Preview `json:"preview"`
	ConfirmationToken string       `json:"confirmation_token"`
	ExpiresAt         time.Time    `json:"expires_at"`
	NextStep          string       `json:"next_step"`
}

// ApplyInput is the input of apply_ipo.
type ApplyInput struct {
	ConfirmationToken string `json:"confirmation_token" jsonschema:"token returned by preview_ipo_application"`
}

func (a *applier) preview(ctx context.Context, _ *mcp.CallToolRequest, in PreviewInput) (*mcp.CallToolResult, PreviewOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, PreviewOutput{}, err
	}
	p, err := ipo.Prepare(ctx, c, ipo.Options{
		Scrip: in.Scrip, CompanyShareID: in.CompanyShareID, Kitta: in.Kitta,
		Bank: in.Bank, AccountLast4: in.AccountLast4, Now: a.now(),
	})
	if err != nil {
		return nil, PreviewOutput{}, authErr(err)
	}
	tok, exp, err := a.store(p)
	if err != nil {
		return nil, PreviewOutput{}, err
	}
	return nil, PreviewOutput{
		Preview: p, ConfirmationToken: tok, ExpiresAt: exp,
		NextStep: fmt.Sprintf("Show this preview to the user. Only if they explicitly confirm applying for %d kitta of %s (Rs %.2f) from %s ••••%s, call apply_ipo with this token.",
			p.Kitta, p.Scrip, p.Amount, p.BankName, p.AccountLast4),
	}, nil
}

// store issues a single-use, expiring confirmation token for a preview.
func (a *applier) store(p *ipo.Preview) (string, time.Time, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	tok := hex.EncodeToString(b)
	exp := a.now().Add(tokenTTL)
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, v := range a.pending {
		if a.now().After(v.expires) {
			delete(a.pending, k)
		}
	}
	a.pending[tok] = pending{preview: p, expires: exp}
	return tok, exp, nil
}

// take removes a token and reports whether it was still pending.
func (a *applier) take(tok string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	pend, ok := a.pending[tok]
	delete(a.pending, tok)
	if ok {
		// Any other preview of the same issue is now stale.
		for k, v := range a.pending {
			if v.preview.CompanyShareID == pend.preview.CompanyShareID {
				delete(a.pending, k)
			}
		}
	}
	return ok
}

func (a *applier) apply(ctx context.Context, req *mcp.CallToolRequest, in ApplyInput) (*mcp.CallToolResult, *ipo.Outcome, error) {
	p, ask, secrets, err := a.confirm(ctx, req, in.ConfirmationToken, "apply", "preview_ipo_application")
	if err != nil || ask != nil {
		return ask, nil, err
	}
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	out, err := ipo.Submit(ctx, c, p, secrets)
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, out, nil
}

// confirm checks the server's secrets and a pending token of the given kind,
// then gets the user's confirmation (input request, elicitation, or the
// client's own tool approval). It consumes the token, except when it returns
// an input request (ask) for the client to answer first.
func (a *applier) confirm(ctx context.Context, req *mcp.CallToolRequest, tok, kind, previewTool string) (p *ipo.Preview, ask *mcp.CallToolResult, secrets ipo.Secrets, err error) {
	secrets = ipo.Secrets{CRN: os.Getenv(EnvCRN), PIN: os.Getenv(EnvTxnPIN)}
	if secrets.CRN == "" || secrets.PIN == "" {
		return nil, nil, secrets, fmt.Errorf("server is missing %s and/or %s in its environment", EnvCRN, EnvTxnPIN)
	}

	a.mu.Lock()
	pend, ok := a.pending[tok]
	a.mu.Unlock()
	if !ok || tok == "" {
		return nil, nil, secrets, fmt.Errorf("unknown or already-used confirmation_token; call %s again", previewTool)
	}
	if pend.preview.Kind() != kind {
		return nil, nil, secrets, fmt.Errorf("this confirmation_token was issued for %s, not %s; nothing was sent", pend.preview.Kind(), kind)
	}
	if a.now().After(pend.expires) {
		a.take(tok)
		return nil, nil, secrets, fmt.Errorf("confirmation_token expired; call %s again", previewTool)
	}
	p = pend.preview
	used := errors.New("confirmation_token already used; nothing was applied")

	switch confirmMode(req) {
	case confirmInputRequest:
		// Protocol >= 2026-07-28 (SEP-2322): ask the client to collect the
		// user's confirmation and call again with the answer. The token stays
		// pending until that second call.
		if len(req.Params.InputResponses) == 0 {
			return nil, &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"confirm": confirmParams(p)}}, secrets, nil
		}
		if !a.take(tok) {
			return nil, nil, secrets, used
		}
		res, _ := req.Params.InputResponses["confirm"].(*mcp.ElicitResult)
		if err := checkConfirmation(res, p); err != nil {
			return nil, nil, secrets, err
		}
	case confirmElicit:
		if !a.take(tok) {
			return nil, nil, secrets, used
		}
		res, err := req.Session.Elicit(ctx, confirmParams(p))
		if err != nil {
			return nil, nil, secrets, fmt.Errorf("could not get user confirmation; nothing was applied: %w", err)
		}
		if err := checkConfirmation(res, p); err != nil {
			return nil, nil, secrets, err
		}
	default:
		// Client cannot ask the user; rely on its tool-approval prompt.
		if !a.take(tok) {
			return nil, nil, secrets, used
		}
	}
	return p, nil, secrets, nil
}

const (
	confirmNone = iota
	confirmElicit
	confirmInputRequest
)

// multiRoundTripVersion is the first protocol version where servers must use
// input requests instead of sending elicitation/create mid-call.
const multiRoundTripVersion = "2026-07-28"

func confirmMode(req *mcp.CallToolRequest) int {
	if req == nil || req.Session == nil {
		return confirmNone
	}
	ip := req.Session.InitializeParams()
	if ip == nil || ip.Capabilities == nil || ip.Capabilities.Elicitation == nil {
		return confirmNone
	}
	if ip.ProtocolVersion >= multiRoundTripVersion {
		return confirmInputRequest
	}
	return confirmElicit
}

func confirmParams(p *ipo.Preview) *mcp.ElicitParams {
	verb := "Apply for"
	switch p.Kind() {
	case "reapply":
		verb = "Re-apply (after rejection) for"
	case "edit":
		verb = fmt.Sprintf("Edit your application (was %d kitta) to", p.PreviousKitta)
	}
	return &mcp.ElicitParams{
		Message: fmt.Sprintf("%s %d kitta of %s (%s) for Rs %.2f from %s ••••%s? This blocks money in your account. Type %s to confirm.",
			verb, p.Kitta, p.Scrip, p.CompanyName, p.Amount, p.BankName, p.AccountLast4, p.Scrip),
		RequestedSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"confirm_scrip": map[string]any{"type": "string", "description": "Type the scrip to confirm"},
			},
			"required": []string{"confirm_scrip"},
		},
	}
}

func checkConfirmation(res *mcp.ElicitResult, p *ipo.Preview) error {
	if res == nil || res.Action != "accept" {
		return errors.New("user did not confirm; nothing was applied")
	}
	got, _ := res.Content["confirm_scrip"].(string)
	if !strings.EqualFold(strings.TrimSpace(got), p.Scrip) {
		return errors.New("confirmation did not match the scrip; nothing was applied")
	}
	return nil
}
