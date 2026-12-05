package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"meroshare-cli/internal/ipo"
	"meroshare-cli/internal/meroshare"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// HistoryInput is the input of ipo_history.
type HistoryInput struct {
	Scrip string `json:"scrip,omitempty" jsonschema:"optional scrip to get the old application's detail for"`
}

// HistoryOutput is the output of ipo_history.
type HistoryOutput struct {
	Applications []meroshare.MigratedApplication `json:"applications"`
	Details      []*meroshare.ApplicationDetail  `json:"details,omitempty"`
}

func ipoHistory(ctx context.Context, _ *mcp.CallToolRequest, in HistoryInput) (*mcp.CallToolResult, HistoryOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, HistoryOutput{}, err
	}
	apps, err := c.MigratedApplications(ctx)
	if err != nil {
		return nil, HistoryOutput{}, authErr(err)
	}
	out := HistoryOutput{Applications: apps}
	if q := strings.TrimSpace(in.Scrip); q != "" {
		for _, a := range apps {
			if strings.EqualFold(a.Scrip, q) {
				d, err := c.MigratedApplicationDetail(ctx, a.ApplicantFormID)
				if err != nil {
					return nil, HistoryOutput{}, authErr(err)
				}
				out.Details = append(out.Details, d)
			}
		}
		if len(out.Details) == 0 {
			return nil, HistoryOutput{}, fmt.Errorf("no old application found for %q", q)
		}
	}
	return nil, out, nil
}

// ChangePreviewInput is the input of preview_ipo_reapply and preview_ipo_edit.
type ChangePreviewInput struct {
	Scrip          string `json:"scrip,omitempty" jsonschema:"scrip of the open issue you already applied for"`
	CompanyShareID int    `json:"company_share_id,omitempty" jsonschema:"share id, needed when a scrip has several open issues"`
	Kitta          int    `json:"kitta,omitempty" jsonschema:"new number of units; omit to keep the previously applied kitta"`
	Bank           string `json:"bank,omitempty" jsonschema:"reapply only: switch to this bank (code, id or name)"`
	AccountLast4   string `json:"account_last4,omitempty" jsonschema:"reapply only: switch to the account ending in these 4 digits"`
}

// registerChangeTools adds the reapply/edit tools. Call only when the apply
// gate (MEROSHARE_MCP_ALLOW_APPLY=1) is open.
func registerChangeTools(s *mcp.Server, a *applier) {
	f := false
	mcp.AddTool(s, &mcp.Tool{
		Name: "preview_ipo_reapply",
		Description: "Check and preview re-applying an application that was rejected (e.g. remark \"Low Balance\") while the issue is still open; refuses unless MeroShare offers reapply. Keeps the previous kitta, bank and account unless given. " +
			"The server's CRN must belong to the chosen bank. Returns a one-time confirmation_token valid for 10 minutes. Show the preview (including the previous rejection remark) to the user and get explicit confirmation before calling reapply_ipo.",
		Annotations: &mcp.ToolAnnotations{Title: "Preview IPO reapply", ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ChangePreviewInput) (*mcp.CallToolResult, PreviewOutput, error) {
		return a.previewChange(ctx, in, ipo.PrepareReapply, "reapply_ipo")
	})
	mcp.AddTool(s, &mcp.Tool{
		Name: "reapply_ipo",
		Description: "Re-apply a previewed rejected application. THIS BLOCKS REAL MONEY in the user's bank account. Only call after the user explicitly confirmed the preview in this conversation. " +
			"Takes only the confirmation_token from preview_ipo_reapply; CRN and PIN come from the server environment. Sent once, never retried. If status is \"unknown\", do not retry; check ipo_status.",
		Annotations: &mcp.ToolAnnotations{Title: "Reapply for IPO", DestructiveHint: boolPtr(true), IdempotentHint: false, OpenWorldHint: &f},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ApplyInput) (*mcp.CallToolResult, *ipo.Outcome, error) {
		return a.submitChange(ctx, req, in, "reapply", "preview_ipo_reapply")
	})
	mcp.AddTool(s, &mcp.Tool{
		Name: "preview_ipo_edit",
		Description: "Check and preview editing a pending application's kitta before the issue closes; refuses unless MeroShare offers edit. Bank and account cannot change. " +
			"Returns a one-time confirmation_token valid for 10 minutes. Show the preview to the user and get explicit confirmation before calling edit_ipo.",
		Annotations: &mcp.ToolAnnotations{Title: "Preview IPO edit", ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ChangePreviewInput) (*mcp.CallToolResult, PreviewOutput, error) {
		return a.previewChange(ctx, in, ipo.PrepareEdit, "edit_ipo")
	})
	mcp.AddTool(s, &mcp.Tool{
		Name: "edit_ipo",
		Description: "Submit a previewed application edit. THIS CHANGES THE AMOUNT BLOCKED in the user's bank account. Only call after the user explicitly confirmed the preview in this conversation. " +
			"Takes only the confirmation_token from preview_ipo_edit; CRN and PIN come from the server environment. Sent once, never retried. If status is \"unknown\", do not retry; check ipo_status.",
		Annotations: &mcp.ToolAnnotations{Title: "Edit IPO application", DestructiveHint: boolPtr(true), IdempotentHint: false, OpenWorldHint: &f},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ApplyInput) (*mcp.CallToolResult, *ipo.Outcome, error) {
		return a.submitChange(ctx, req, in, "edit", "preview_ipo_edit")
	})
}

type prepareFunc func(context.Context, *meroshare.Client, ipo.ChangeOptions) (*ipo.Preview, error)

func (a *applier) previewChange(ctx context.Context, in ChangePreviewInput, prepare prepareFunc, submitTool string) (*mcp.CallToolResult, PreviewOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, PreviewOutput{}, err
	}
	p, err := prepare(ctx, c, ipo.ChangeOptions{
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
		NextStep: fmt.Sprintf("Show this preview to the user (previous: %s, %d kitta, remark %q). Only if they explicitly confirm %s for %d kitta of %s (Rs %.2f) from %s ••••%s, call %s with this token. The server's CRN must be the one issued by %s.",
			p.PreviousStatus, p.PreviousKitta, p.PreviousRemark, p.Action, p.Kitta, p.Scrip, p.Amount, p.BankName, p.AccountLast4, submitTool, p.BankName),
	}, nil
}

func (a *applier) submitChange(ctx context.Context, req *mcp.CallToolRequest, in ApplyInput, kind, previewTool string) (*mcp.CallToolResult, *ipo.Outcome, error) {
	p, ask, secrets, err := a.confirm(ctx, req, in.ConfirmationToken, kind, previewTool)
	if err != nil || ask != nil {
		return ask, nil, err
	}
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	out, err := ipo.SubmitChange(ctx, c, p, secrets)
	if err != nil {
		return nil, nil, authErr(err)
	}
	return nil, out, nil
}
