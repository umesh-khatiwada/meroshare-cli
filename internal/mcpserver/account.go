package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"meroshare-cli/internal/account"
	"meroshare-cli/internal/meroshare"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// EnvAllowAccountChanges must be "1" for the change_password and
// change_transaction_pin tools to be registered.
const EnvAllowAccountChanges = "MEROSHARE_MCP_ALLOW_ACCOUNT_CHANGES"

// acctTerminalHint is returned when the client cannot collect secrets from the user.
const acctTerminalHint = "this MCP client cannot ask you for the values directly (no elicitation support); " +
	"use `meroshare-cli %s change` in a terminal instead; nothing was changed"

// registerAccountTools adds the account tools. password_policy and
// my_details are always registered; the change tools only when allowChanges.
func registerAccountTools(s *mcp.Server, allowChanges bool) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "password_policy",
		Description: "Show the password rules MeroShare enforces (length limits, minimum lowercase letters, etc.).",
		Annotations: &mcp.ToolAnnotations{Title: "Password policy", ReadOnlyHint: true},
	}, passwordPolicy)

	mcp.AddTool(s, &mcp.Tool{
		Name: "my_details",
		Description: "KYC details of the logged-in user's demat account (name, BOID, DP, status, date of birth, citizenship, PAN, " +
			"contact, email, address, bank). The bank account number is masked to its last four digits.",
		Annotations: &mcp.ToolAnnotations{Title: "My details", ReadOnlyHint: true},
	}, myDetails)

	if !allowChanges {
		return
	}
	f := false
	mcp.AddTool(s, &mcp.Tool{
		Name: "change_password",
		Description: "Change the MeroShare login password. Takes no secrets: the client asks the user directly for the current " +
			"password (and the new one unless generate is true), so the values never reach the model. With generate=true a random " +
			"policy-compliant password is created and saved to an owner-only file on the server's machine; only the file path is returned. " +
			"Sent once, never retried: if status is \"unknown\", do NOT call again; tell the user to check `whoami` (password expiry). " +
			"Only call when the user explicitly asked to change their password.",
		Annotations: &mcp.ToolAnnotations{Title: "Change password", DestructiveHint: boolPtr(true), OpenWorldHint: &f},
	}, changePassword)

	mcp.AddTool(s, &mcp.Tool{
		Name: "change_transaction_pin",
		Description: "Change the 4-digit transaction PIN used to apply for issues. Takes no secrets: the client asks the user " +
			"directly for the current and new PIN. Sent once, never retried. Only call when the user explicitly asked.",
		Annotations: &mcp.ToolAnnotations{Title: "Change transaction PIN", DestructiveHint: boolPtr(true), OpenWorldHint: &f},
	}, changeTransactionPIN)
}

// PolicyRule is one enabled password rule.
type PolicyRule struct {
	Label      string `json:"label"`
	Rule       string `json:"rule,omitempty"`
	Value      int    `json:"value"`
	LengthType string `json:"lengthType,omitempty"`
	Text       string `json:"text"`
}

// PasswordPolicyOutput is the output of password_policy.
type PasswordPolicyOutput struct {
	Rules []PolicyRule `json:"rules"`
}

func passwordPolicy(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, PasswordPolicyOutput, error) {
	c, err := authedClient()
	if err != nil {
		return nil, PasswordPolicyOutput{}, err
	}
	pol, err := c.PasswordPolicy(ctx)
	if err != nil {
		return nil, PasswordPolicyOutput{}, authErr(err)
	}
	out := PasswordPolicyOutput{Rules: []PolicyRule{}}
	for _, p := range pol {
		if p.IntValue() == 0 {
			continue
		}
		out.Rules = append(out.Rules, PolicyRule{Label: p.Label, Rule: p.Desc, Value: p.IntValue(), LengthType: p.LengthType, Text: p.Text()})
	}
	return nil, out, nil
}

func myDetails(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *meroshare.MyDetail, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	me, err := c.OwnDetail(ctx)
	if err != nil {
		return nil, nil, authErr(err)
	}
	d, err := c.MyDetail(ctx, me.Demat)
	if err != nil {
		return nil, nil, authErr(err)
	}
	m := d.Masked()
	return nil, &m, nil
}

// ChangePasswordInput is the input of change_password. It carries no secrets.
type ChangePasswordInput struct {
	Generate bool `json:"generate,omitempty" jsonschema:"generate a random policy-compliant password and save it to an owner-only file instead of asking the user for one"`
}

// acctForm asks the user to fill in fields, via an input request (protocol >=
// 2026-07-28) or elicitation/create. It returns (nil, result) when the tool
// must return result to start an input-request round trip.
func acctForm(ctx context.Context, req *mcp.CallToolRequest, key string, params *mcp.ElicitParams, cmdName string) (map[string]any, *mcp.CallToolResult, error) {
	var res *mcp.ElicitResult
	switch confirmMode(req) {
	case confirmInputRequest:
		if len(req.Params.InputResponses) == 0 {
			return nil, &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{key: params}}, nil
		}
		res, _ = req.Params.InputResponses[key].(*mcp.ElicitResult)
	case confirmElicit:
		var err error
		if res, err = req.Session.Elicit(ctx, params); err != nil {
			return nil, nil, fmt.Errorf("could not ask the user; nothing was changed: %w", err)
		}
	default:
		return nil, nil, fmt.Errorf(acctTerminalHint, cmdName)
	}
	if res == nil || res.Action != "accept" {
		return nil, nil, errors.New("cancelled by the user; nothing was changed")
	}
	return res.Content, nil, nil
}

func acctField(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return strings.TrimSpace(s)
}

func acctSecretProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func acctPINProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "minLength": 4, "maxLength": 4}
}

func changePassword(ctx context.Context, req *mcp.CallToolRequest, in ChangePasswordInput) (*mcp.CallToolResult, *account.Outcome, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	props := map[string]any{"current_password": acctSecretProp("Your current MeroShare password")}
	required := []string{"current_password"}
	msg := "Change your MeroShare password. A new random password will be generated and saved to an owner-only file on this computer; only its path is shown."
	if !in.Generate {
		props["new_password"] = acctSecretProp("New password (4-15 characters, at least 3 lowercase letters)")
		props["confirm_new_password"] = acctSecretProp("New password again")
		required = append(required, "new_password", "confirm_new_password")
		msg = "Change your MeroShare password. These values go to the MeroShare server only, not to the AI model."
	}
	content, ret, err := acctForm(ctx, req, "password", &mcp.ElicitParams{
		Message:         msg,
		RequestedSchema: map[string]any{"type": "object", "properties": props, "required": required},
	}, "password")
	if ret != nil || err != nil {
		return ret, nil, err
	}

	policies, err := c.PasswordPolicy(ctx)
	if errors.Is(err, meroshare.ErrUnauthorized) {
		return nil, nil, authErr(err)
	}
	if err != nil || len(policies) == 0 {
		policies = account.KnownPolicy
	}
	change := account.PasswordChange{Old: acctField(content, "current_password"), Policies: policies}
	if in.Generate {
		if change.New, err = account.GeneratePassword(policies); err != nil {
			return nil, nil, err
		}
		dir, err := account.PendingDir()
		if err != nil {
			return nil, nil, err
		}
		change.SaveTo = account.PendingPasswordPath(dir, time.Now())
	} else {
		change.New = acctField(content, "new_password")
		if change.New != acctField(content, "confirm_new_password") {
			return nil, nil, errors.New("the two new passwords do not match; nothing was changed")
		}
	}
	out, err := account.ChangePassword(ctx, c, change)
	if err != nil {
		return nil, nil, authErr(err)
	}
	if out.Status == account.StatusChanged {
		out.Message = "Password changed."
		if d, err := c.OwnDetail(ctx); err == nil && d.PasswordExpiry != "" {
			out.Message += " New password expires " + d.PasswordExpiry + "."
		}
		if out.SavedTo != "" {
			out.Message += " The new password is in " + out.SavedTo + " (mode 0600); move it to a password manager, then delete the file."
		}
		out.Message += " Update every stored copy (" + EnvPassword + " in the MCP server env, secret managers)."
	}
	return nil, out, nil
}

func changeTransactionPIN(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *account.Outcome, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	content, ret, err := acctForm(ctx, req, "pin", &mcp.ElicitParams{
		Message: "Change your MeroShare transaction PIN (4 digits). These values go to the MeroShare server only, not to the AI model.",
		RequestedSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"current_pin":     acctPINProp("Current transaction PIN"),
				"new_pin":         acctPINProp("New transaction PIN"),
				"confirm_new_pin": acctPINProp("New transaction PIN again"),
			},
			"required": []string{"current_pin", "new_pin", "confirm_new_pin"},
		},
	}, "pin")
	if ret != nil || err != nil {
		return ret, nil, err
	}
	newPIN := acctField(content, "new_pin")
	if newPIN != acctField(content, "confirm_new_pin") {
		return nil, nil, errors.New("the two new PINs do not match; nothing was changed")
	}
	out, err := account.ChangePIN(ctx, c, acctField(content, "current_pin"), newPIN)
	if err != nil {
		return nil, nil, authErr(err)
	}
	if out.Status == account.StatusChanged {
		out.Message += " Update every stored copy (" + EnvTxnPIN + " in the MCP server env, secret managers)."
	}
	return nil, out, nil
}
