package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"meroshare-cli/internal/edis"
	"meroshare-cli/internal/meroshare"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// EnvAllowEDIS must be "1" for the EDIS transfer tools (which move shares out
// of the user's demat account) to be registered.
const EnvAllowEDIS = "MEROSHARE_MCP_ALLOW_EDIS"

// registerEDISTools adds the EDIS and bank-request tools. The transfer tools
// are added only when allowTransfer is true.
func registerEDISTools(s *mcp.Server, allowTransfer bool) {
	registerEDISToolsAt(s, allowTransfer, time.Now)
}

func registerEDISToolsAt(s *mcp.Server, allowTransfer bool, now func() time.Time) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "edis_pending",
		Description: "List settlements whose sold shares are waiting for the user's EDIS transfer to the broker, with each settlement's trades (contract, scrip, quantity, rate, broker CM id).",
		Annotations: &mcp.ToolAnnotations{Title: "EDIS pending", ReadOnlyHint: true},
	}, edisPending)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "edis_report",
		Description: "Search the user's EDIS transfer requests and their status. Dates are YYYY-MM-DD.",
		Annotations: &mcp.ToolAnnotations{Title: "EDIS report", ReadOnlyHint: true},
	}, edisReport)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "edis_check",
		Description: "Check whether EDIS is available: WACC / purchase source must be updated for holdings, whether the account is a pool account, and how many settlements are pending.",
		Annotations: &mcp.ToolAnnotations{Title: "EDIS check", ReadOnlyHint: true},
	}, edisCheck)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "bank_requests",
		Description: "List the user's requests to change the bank account linked to their demat (where cash dividends are paid). Account numbers show only the last 4 digits.",
		Annotations: &mcp.ToolAnnotations{Title: "Bank change requests", ReadOnlyHint: true},
	}, bankRequests)

	if !allowTransfer {
		return
	}
	t := &edisTransferer{pending: map[string]edisPendingTransfer{}, now: now}
	f := false
	mcp.AddTool(s, &mcp.Tool{
		Name: "preview_edis_transfer",
		Description: "Check and preview an EDIS transfer without sending it: resolves the pending settlements, lists their trades and has the server check the transfer. " +
			"Returns a one-time confirmation_token valid for 10 minutes. Show the preview to the user and get their explicit confirmation before calling edis_transfer.",
		Annotations: &mcp.ToolAnnotations{Title: "Preview EDIS transfer", ReadOnlyHint: true},
	}, t.preview)

	mcp.AddTool(s, &mcp.Tool{
		Name: "edis_transfer",
		Description: "Send a previewed EDIS transfer. THIS MOVES SHARES out of the user's demat account to the broker and cannot be undone. Only call after the user explicitly confirmed the previewed settlements, scrips and quantities in this conversation. " +
			"Takes only the confirmation_token from preview_edis_transfer. Each settlement is sent once, never retried. If status is \"unknown\", do not transfer again; check edis_report.",
		Annotations: &mcp.ToolAnnotations{Title: "EDIS transfer", DestructiveHint: boolPtr(true), IdempotentHint: false, OpenWorldHint: &f},
	}, t.transfer)
}

// EDISPendingSettlement is a pending settlement with its trades.
type EDISPendingSettlement struct {
	SettlementID   string                   `json:"settlementId"`
	SettlementDate string                   `json:"settlementDate"`
	Trades         []meroshare.EDISContract `json:"trades"`
}

// EDISPendingOutput is the output of edis_pending.
type EDISPendingOutput struct {
	Settlements []EDISPendingSettlement `json:"settlements"`
}

// EDISReportInput is the input of edis_report.
type EDISReportInput struct {
	Status       string `json:"status,omitempty" jsonschema:"request status name"`
	Scrip        string `json:"scrip,omitempty" jsonschema:"scrip symbol"`
	SettlementID string `json:"settlement_id,omitempty" jsonschema:"settlement id"`
	From         string `json:"from,omitempty" jsonschema:"request date from, YYYY-MM-DD"`
	To           string `json:"to,omitempty" jsonschema:"request date to, YYYY-MM-DD"`
	Migrated     bool   `json:"migrated,omitempty" jsonschema:"search requests migrated from the old system"`
	Page         int    `json:"page,omitempty" jsonschema:"page number, default 1"`
	Size         int    `json:"size,omitempty" jsonschema:"page size, default 200"`
}

// BankRequestsOutput is the output of bank_requests.
type BankRequestsOutput struct {
	Requests []meroshare.BankChangeRequest `json:"requests"`
}

func edisPending(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, EDISPendingOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, EDISPendingOutput{}, err
	}
	me, err := c.OwnDetail(ctx)
	if err != nil {
		return nil, EDISPendingOutput{}, authErr(err)
	}
	list, err := c.EDISPending(ctx, me.Demat)
	if err != nil {
		return nil, EDISPendingOutput{}, authErr(err)
	}
	out := EDISPendingOutput{Settlements: []EDISPendingSettlement{}}
	for _, s := range list {
		trades, err := c.EDISSettlementDetail(ctx, string(s.SettlementID))
		if err != nil {
			return nil, EDISPendingOutput{}, authErr(err)
		}
		out.Settlements = append(out.Settlements, EDISPendingSettlement{
			SettlementID: string(s.SettlementID), SettlementDate: string(s.SettlementDate), Trades: trades,
		})
	}
	return nil, out, nil
}

func edisReport(ctx context.Context, _ *mcp.CallToolRequest, in EDISReportInput) (*mcp.CallToolResult, *meroshare.EDISReport, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	rep, err := c.EDISReport(ctx, meroshare.EDISReportQuery{
		Status: in.Status, Scrip: in.Scrip, SettlementID: in.SettlementID,
		RequestFrom: in.From, RequestTo: in.To, Migrated: in.Migrated, Page: in.Page, Size: in.Size,
	})
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, rep, nil
}

func edisCheck(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *edis.CheckResult, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	res, err := edis.Check(ctx, c)
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, res, nil
}

func bankRequests(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, BankRequestsOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, BankRequestsOutput{}, err
	}
	list, err := c.BankChangeRequests(ctx)
	if err != nil {
		return nil, BankRequestsOutput{}, authErr(err)
	}
	if list == nil {
		list = []meroshare.BankChangeRequest{}
	}
	return nil, BankRequestsOutput{Requests: list}, nil
}

type edisPendingTransfer struct {
	preview *edis.Preview
	expires time.Time
}

// edisTransferer holds previewed transfers until they are confirmed. Tokens
// are single-use and expire after tokenTTL.
type edisTransferer struct {
	mu      sync.Mutex
	pending map[string]edisPendingTransfer
	now     func() time.Time
}

// EDISPreviewInput is the input of preview_edis_transfer.
type EDISPreviewInput struct {
	SettlementIDs []string `json:"settlement_ids,omitempty" jsonschema:"settlement ids to transfer (from edis_pending)"`
	All           bool     `json:"all,omitempty" jsonschema:"transfer every pending settlement"`
}

// EDISPreviewOutput is the output of preview_edis_transfer.
type EDISPreviewOutput struct {
	Preview           *edis.Preview `json:"preview"`
	ConfirmationToken string        `json:"confirmation_token"`
	ExpiresAt         time.Time     `json:"expires_at"`
	NextStep          string        `json:"next_step"`
}

// EDISTransferInput is the input of edis_transfer.
type EDISTransferInput struct {
	ConfirmationToken string `json:"confirmation_token" jsonschema:"token returned by preview_edis_transfer"`
}

func (t *edisTransferer) preview(ctx context.Context, _ *mcp.CallToolRequest, in EDISPreviewInput) (*mcp.CallToolResult, EDISPreviewOutput, error) {
	if in.All == (len(in.SettlementIDs) > 0) {
		return nil, EDISPreviewOutput{}, errors.New("give settlement_ids or all=true (not both)")
	}
	c, err := authedClient()
	if err != nil {
		return nil, EDISPreviewOutput{}, err
	}
	p, err := edis.Prepare(ctx, c, edis.Options{SettlementIDs: in.SettlementIDs, All: in.All})
	if err != nil {
		return nil, EDISPreviewOutput{}, authErr(err)
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, EDISPreviewOutput{}, err
	}
	tok := hex.EncodeToString(b)
	exp := t.now().Add(tokenTTL)
	t.mu.Lock()
	for k, v := range t.pending {
		if t.now().After(v.expires) {
			delete(t.pending, k)
		}
	}
	t.pending[tok] = edisPendingTransfer{preview: p, expires: exp}
	t.mu.Unlock()
	return nil, EDISPreviewOutput{
		Preview: p, ConfirmationToken: tok, ExpiresAt: exp,
		NextStep: fmt.Sprintf("Show this preview to the user. Only if they explicitly confirm transferring %g unit(s) of %s (%d settlement(s)) to the broker, call edis_transfer with this token.",
			p.TotalQuantity, strings.Join(p.Scrips, ", "), len(p.Settlements)),
	}, nil
}

// take removes a token and reports whether it was still pending. Other
// previews of the same settlements become stale and are removed too.
func (t *edisTransferer) take(tok string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	pend, ok := t.pending[tok]
	delete(t.pending, tok)
	if ok {
		ids := map[string]bool{}
		for _, s := range pend.preview.Settlements {
			ids[s.SettlementID] = true
		}
		for k, v := range t.pending {
			for _, s := range v.preview.Settlements {
				if ids[s.SettlementID] {
					delete(t.pending, k)
					break
				}
			}
		}
	}
	return ok
}

func (t *edisTransferer) transfer(ctx context.Context, req *mcp.CallToolRequest, in EDISTransferInput) (*mcp.CallToolResult, *edis.Outcome, error) {
	t.mu.Lock()
	pend, ok := t.pending[in.ConfirmationToken]
	t.mu.Unlock()
	if !ok || in.ConfirmationToken == "" {
		return nil, nil, errors.New("unknown or already-used confirmation_token; call preview_edis_transfer again")
	}
	if t.now().After(pend.expires) {
		t.take(in.ConfirmationToken)
		return nil, nil, errors.New("confirmation_token expired; call preview_edis_transfer again")
	}
	p := pend.preview

	switch confirmMode(req) {
	case confirmInputRequest:
		// The client collects the user's answer and calls again with it; the
		// token stays pending until that second call.
		if len(req.Params.InputResponses) == 0 {
			return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"confirm": edisConfirmParams(p)}}, nil, nil
		}
		if !t.take(in.ConfirmationToken) {
			return nil, nil, errors.New("confirmation_token already used; nothing was transferred")
		}
		res, _ := req.Params.InputResponses["confirm"].(*mcp.ElicitResult)
		if err := checkEDISConfirmation(res, p); err != nil {
			return nil, nil, err
		}
	case confirmElicit:
		if !t.take(in.ConfirmationToken) {
			return nil, nil, errors.New("confirmation_token already used; nothing was transferred")
		}
		res, err := req.Session.Elicit(ctx, edisConfirmParams(p))
		if err != nil {
			return nil, nil, fmt.Errorf("could not get user confirmation; nothing was transferred: %w", err)
		}
		if err := checkEDISConfirmation(res, p); err != nil {
			return nil, nil, err
		}
	default:
		// Client cannot ask the user; rely on its tool-approval prompt.
		if !t.take(in.ConfirmationToken) {
			return nil, nil, errors.New("confirmation_token already used; nothing was transferred")
		}
	}

	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	out, err := edis.Submit(ctx, c, p)
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, out, nil
}

func edisConfirmParams(p *edis.Preview) *mcp.ElicitParams {
	ids := make([]string, len(p.Settlements))
	for i, s := range p.Settlements {
		ids[i] = s.SettlementID
	}
	return &mcp.ElicitParams{
		Message: fmt.Sprintf("Transfer %g unit(s) of %s from your demat to the broker (settlement %s)? This cannot be undone. Type %s to confirm.",
			p.TotalQuantity, strings.Join(p.Scrips, ", "), strings.Join(ids, ", "), p.ConfirmCode),
		RequestedSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"confirm_code": map[string]any{"type": "string", "description": "Type " + p.ConfirmCode + " to confirm"},
			},
			"required": []string{"confirm_code"},
		},
	}
}

func checkEDISConfirmation(res *mcp.ElicitResult, p *edis.Preview) error {
	if res == nil || res.Action != "accept" {
		return errors.New("user did not confirm; nothing was transferred")
	}
	got, _ := res.Content["confirm_code"].(string)
	if !strings.EqualFold(strings.TrimSpace(got), p.ConfirmCode) {
		return errors.New("confirmation did not match; nothing was transferred")
	}
	return nil
}
