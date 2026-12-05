// Package mcpserver exposes MeroShare as Model Context Protocol tools.
//
// Credentials are read only from the server's environment, never from tool
// arguments, so a password never passes through the model.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"meroshare-cli/internal/meroshare"
	"meroshare-cli/internal/session"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Environment variables read by the server.
const (
	EnvAPIURL   = "MEROSHARE_API_URL"
	EnvDP       = "MEROSHARE_DP"
	EnvClientID = "MEROSHARE_CLIENT_ID"
	EnvUsername = "MEROSHARE_USERNAME"
	EnvPassword = "MEROSHARE_PASSWORD" //nolint:gosec // env var name, not a credential
	EnvCRN      = "MEROSHARE_CRN"
	EnvTxnPIN   = "MEROSHARE_TXN_PIN" //nolint:gosec // env var name, not a credential
	// EnvAllowApply must be "1" for the money-moving tools to be registered.
	EnvAllowApply = "MEROSHARE_MCP_ALLOW_APPLY"
)

// New returns an MCP server with the MeroShare tools registered.
func New(version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "meroshare", Title: "MeroShare", Version: version}, nil)
	f := false

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_dps",
		Description: "List MeroShare depository participants (DPs). Optionally filter by part of the name or DP code.",
		Annotations: &mcp.ToolAnnotations{Title: "List DPs", ReadOnlyHint: true},
	}, listDPs)

	mcp.AddTool(s, &mcp.Tool{
		Name: "login",
		Description: "Log in to MeroShare using the credentials configured in the server's environment " +
			"(MEROSHARE_DP or MEROSHARE_CLIENT_ID, MEROSHARE_USERNAME, MEROSHARE_PASSWORD) and save the session. " +
			"Takes no arguments. Not needed if the user already ran `meroshare-cli login`.",
		Annotations: &mcp.ToolAnnotations{Title: "Log in", IdempotentHint: true, DestructiveHint: &f},
	}, login)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "whoami",
		Description: "Show the profile (name, BOID, demat, expiry dates) of the logged-in MeroShare user.",
		Annotations: &mcp.ToolAnnotations{Title: "Who am I", ReadOnlyHint: true},
	}, whoami)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "logout",
		Description: "Log out of MeroShare and delete the saved session.",
		Annotations: &mcp.ToolAnnotations{Title: "Log out", IdempotentHint: true},
	}, logout)

	registerIPOTools(s, os.Getenv(EnvAllowApply) == "1", time.Now)
	registerAccountTools(s, os.Getenv(EnvAllowAccountChanges) == "1")
	registerReportTools(s)
	registerEDISTools(s, os.Getenv(EnvAllowEDIS) == "1")
	return s
}

// ListDPsInput is the input of list_dps.
type ListDPsInput struct {
	Search string `json:"search,omitempty" jsonschema:"case-insensitive filter on DP name or code"`
}

// ListDPsOutput is the output of list_dps.
type ListDPsOutput struct {
	DPs []meroshare.Capital `json:"dps"`
}

// LoginOutput is the output of login.
type LoginOutput struct {
	Username string `json:"username"`
	ClientID int    `json:"clientId"`
	DP       string `json:"dp,omitempty"`
	Message  string `json:"message"`
}

// StatusOutput is a simple status message.
type StatusOutput struct {
	Message string `json:"message"`
}

func newClient() *meroshare.Client { return meroshare.New(os.Getenv(EnvAPIURL)) }

func listDPs(ctx context.Context, _ *mcp.CallToolRequest, in ListDPsInput) (*mcp.CallToolResult, ListDPsOutput, error) {
	caps, err := newClient().Capitals(ctx)
	if err != nil {
		return nil, ListDPsOutput{}, err
	}
	out := meroshare.FilterCapitals(caps, in.Search)
	if out == nil {
		out = []meroshare.Capital{}
	}
	return nil, ListDPsOutput{DPs: out}, nil
}

func login(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, LoginOutput, error) {
	username := strings.TrimSpace(os.Getenv(EnvUsername))
	password := os.Getenv(EnvPassword)
	var missing []string
	if username == "" {
		missing = append(missing, EnvUsername)
	}
	if password == "" {
		missing = append(missing, EnvPassword)
	}
	if os.Getenv(EnvDP) == "" && os.Getenv(EnvClientID) == "" {
		missing = append(missing, EnvDP+" or "+EnvClientID)
	}
	if len(missing) > 0 {
		return nil, LoginOutput{}, fmt.Errorf("server is missing credentials: set %s in the MCP server env, or run `meroshare-cli login` in a terminal", strings.Join(missing, ", "))
	}

	c := newClient()
	out := LoginOutput{Username: username}
	if v := os.Getenv(EnvClientID); v != "" {
		id, err := strconv.Atoi(v)
		if err != nil || id <= 0 {
			return nil, LoginOutput{}, fmt.Errorf("%s must be a positive integer", EnvClientID)
		}
		out.ClientID = id
	} else {
		caps, err := c.Capitals(ctx)
		if err != nil {
			return nil, LoginOutput{}, err
		}
		dp, err := meroshare.ResolveCapital(caps, os.Getenv(EnvDP))
		if err != nil {
			return nil, LoginOutput{}, err
		}
		out.ClientID, out.DP = dp.ID, dp.Name
	}

	if _, err := c.Login(ctx, out.ClientID, username, password); err != nil {
		return nil, LoginOutput{}, err
	}
	if err := session.Save(&session.Session{
		Token: c.Token, Username: username, ClientID: out.ClientID, CreatedAt: time.Now().UTC(),
	}); err != nil {
		return nil, LoginOutput{}, err
	}
	out.Message = "Login successful."
	return nil, out, nil
}

func whoami(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *meroshare.OwnDetail, error) {
	c, err := authedClient()
	if err != nil {
		return nil, nil, err
	}
	d, err := c.OwnDetail(ctx)
	if errors.Is(err, meroshare.ErrUnauthorized) {
		return nil, nil, errors.New("session expired or invalid; call the login tool")
	}
	if err != nil {
		return nil, nil, err
	}
	return nil, d, nil
}

func logout(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, StatusOutput, error) {
	c, err := authedClient()
	if errors.Is(err, session.ErrNoSession) {
		return nil, StatusOutput{Message: "Not logged in."}, nil
	}
	if err != nil {
		return nil, StatusOutput{}, err
	}
	serverErr := c.Logout(ctx)
	if err := session.Delete(); err != nil {
		return nil, StatusOutput{}, err
	}
	if serverErr != nil {
		return nil, StatusOutput{Message: "Local session removed; server logout failed: " + serverErr.Error()}, nil
	}
	return nil, StatusOutput{Message: "Logged out."}, nil
}

func authedClient() (*meroshare.Client, error) {
	s, err := session.Load()
	if errors.Is(err, session.ErrNoSession) {
		return nil, fmt.Errorf("%w: call the login tool first", err)
	}
	if err != nil {
		return nil, err
	}
	c := newClient()
	c.Token = s.Token
	return c, nil
}
