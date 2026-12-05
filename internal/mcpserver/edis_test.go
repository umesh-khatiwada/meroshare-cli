package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"meroshare-cli/internal/edis/edisfake"
	"meroshare-cli/internal/session"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// edisSession starts a server with only the EDIS tools against edisfake.
func edisSession(t *testing.T, allow bool, now func() time.Time, elicit func(*mcp.ElicitRequest) (*mcp.ElicitResult, error)) (*mcp.ClientSession, *edisfake.Server) {
	t.Helper()
	f := edisfake.New(t)
	t.Setenv(EnvAPIURL, f.BaseURL())
	t.Setenv(session.EnvConfigDir, t.TempDir())
	if err := session.Save(&session.Session{Token: edisfake.Token}); err != nil {
		t.Fatal(err)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	registerEDISToolsAt(s, allow, now)
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	opts := &mcp.ClientOptions{}
	if elicit != nil {
		opts.ElicitationHandler = func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) { return elicit(r) }
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, opts).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, f
}

func callEDIS(t *testing.T, cs *mcp.ClientSession, name string, args any) (map[string]any, string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	if strings.Contains(text.String(), edisfake.AccountNumber) {
		t.Fatalf("%s leaked the account number: %s", name, text.String())
	}
	var out map[string]any
	if b, err := json.Marshal(res.StructuredContent); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out, text.String(), res.IsError
}

func TestRegisterEDISToolsGate(t *testing.T) {
	for _, allow := range []bool{false, true} {
		s := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
		registerEDISTools(s, allow)
		st, ct := mcp.NewInMemoryTransports()
		ss, err := s.Connect(context.Background(), st, nil)
		if err != nil {
			t.Fatal(err)
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(context.Background(), ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		tools := toolNames(t, cs)
		for _, n := range []string{"edis_pending", "edis_report", "edis_check", "bank_requests"} {
			if tools[n] == nil {
				t.Errorf("allow=%v: missing %s", allow, n)
			}
		}
		gated := tools["edis_transfer"] != nil || tools["preview_edis_transfer"] != nil
		if gated != allow {
			t.Errorf("allow=%v: transfer tools registered=%v", allow, gated)
		}
		if allow {
			tr := tools["edis_transfer"]
			if tr.Annotations == nil || tr.Annotations.DestructiveHint == nil || !*tr.Annotations.DestructiveHint {
				t.Error("edis_transfer must be destructive")
			}
			b, _ := json.Marshal(tr.InputSchema)
			for _, bad := range []string{"pin", "crn", "password"} {
				if strings.Contains(strings.ToLower(string(b)), `"`+bad) {
					t.Errorf("edis_transfer schema mentions %s: %s", bad, b)
				}
			}
		}
		_ = cs.Close()
		_ = ss.Close()
	}
}

func TestEDISReadOnlyTools(t *testing.T) {
	cs, f := edisSession(t, false, time.Now, nil)
	if out, text, isErr := callEDIS(t, cs, "edis_pending", map[string]any{}); isErr || !strings.Contains(text, "C-2") || out["settlements"] == nil {
		t.Errorf("edis_pending: %v %s", isErr, text)
	}
	if _, text, isErr := callEDIS(t, cs, "edis_report", map[string]any{"from": "2026-12-01", "scrip": "example"}); isErr || !strings.Contains(text, "Settled") {
		t.Errorf("edis_report: %v %s", isErr, text)
	}
	if _, text, isErr := callEDIS(t, cs, "edis_report", map[string]any{"from": "bad"}); !isErr || !strings.Contains(text, "YYYY-MM-DD") {
		t.Errorf("edis_report bad date: %v %s", isErr, text)
	}
	if out, text, isErr := callEDIS(t, cs, "edis_check", map[string]any{}); isErr || out["allowed"] != true {
		t.Errorf("edis_check: %v %s", isErr, text)
	}
	if _, text, isErr := callEDIS(t, cs, "bank_requests", map[string]any{}); isErr || !strings.Contains(text, "9876") {
		t.Errorf("bank_requests: %v %s", isErr, text)
	}
	if f.TransferCalls != 0 || len(f.CheckBodies) != 0 {
		t.Fatal("read-only tools must not check or transfer")
	}
}

func previewEDIS(t *testing.T, cs *mcp.ClientSession) string {
	t.Helper()
	out, text, isErr := callEDIS(t, cs, "preview_edis_transfer", map[string]any{"settlement_ids": []string{"1201000000000001"}})
	if isErr {
		t.Fatalf("preview: %s", text)
	}
	tok, _ := out["confirmation_token"].(string)
	if tok == "" {
		t.Fatalf("no token: %s", text)
	}
	return tok
}

func TestEDISTransferWithElicitation(t *testing.T) {
	var asked string
	cs, f := edisSession(t, true, time.Now, func(r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked = r.Params.Message
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm_code": "example"}}, nil
	})
	tok := previewEDIS(t, cs)
	if f.TransferCalls != 0 {
		t.Fatal("preview must not transfer")
	}
	out, text, isErr := callEDIS(t, cs, "edis_transfer", map[string]any{"confirmation_token": tok})
	if isErr || out["status"] != "transferred" || f.TransferCalls != 1 {
		t.Fatalf("transfer: isErr=%v calls=%d %s", isErr, f.TransferCalls, text)
	}
	if !strings.Contains(asked, "EXAMPLE") || !strings.Contains(asked, "1201000000000001") {
		t.Errorf("elicitation = %q", asked)
	}
	if _, text, isErr := callEDIS(t, cs, "edis_transfer", map[string]any{"confirmation_token": tok}); !isErr || !strings.Contains(text, "already-used") {
		t.Fatalf("reuse: isErr=%v %s", isErr, text)
	}
	if f.TransferCalls != 1 {
		t.Fatalf("transfer calls = %d", f.TransferCalls)
	}
}

func TestEDISTransferRefusedWithoutConfirmation(t *testing.T) {
	for name, res := range map[string]*mcp.ElicitResult{
		"declined":   {Action: "decline"},
		"wrong code": {Action: "accept", Content: map[string]any{"confirm_code": "OTHER"}},
	} {
		t.Run(name, func(t *testing.T) {
			cs, f := edisSession(t, true, time.Now, func(*mcp.ElicitRequest) (*mcp.ElicitResult, error) { return res, nil })
			tok := previewEDIS(t, cs)
			_, text, isErr := callEDIS(t, cs, "edis_transfer", map[string]any{"confirmation_token": tok})
			if !isErr || !strings.Contains(text, "nothing was transferred") || f.TransferCalls != 0 {
				t.Fatalf("isErr=%v calls=%d %s", isErr, f.TransferCalls, text)
			}
		})
	}
}

func TestEDISTransferTokenRules(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	cs, f := edisSession(t, true, clock, nil)
	if _, text, isErr := callEDIS(t, cs, "edis_transfer", map[string]any{"confirmation_token": "made-up"}); !isErr || !strings.Contains(text, "preview_edis_transfer") {
		t.Fatalf("made-up token: %v %s", isErr, text)
	}
	if _, _, isErr := callEDIS(t, cs, "preview_edis_transfer", map[string]any{}); !isErr {
		t.Fatal("preview without selection must fail")
	}
	tok := previewEDIS(t, cs)
	now = now.Add(11 * time.Minute)
	if _, text, isErr := callEDIS(t, cs, "edis_transfer", map[string]any{"confirmation_token": tok}); !isErr || !strings.Contains(text, "expired") {
		t.Fatalf("expired: %v %s", isErr, text)
	}
	if f.TransferCalls != 0 {
		t.Fatal("expired token must not transfer")
	}
}

func TestEDISTransferUnknownNotRetried(t *testing.T) {
	cs, f := edisSession(t, true, time.Now, nil)
	tok := previewEDIS(t, cs)
	f.Set(func(s *edisfake.Server) { s.TransferStatus = http.StatusInternalServerError })
	out, text, isErr := callEDIS(t, cs, "edis_transfer", map[string]any{"confirmation_token": tok})
	if isErr || out["status"] != "unknown" || !strings.Contains(text, "edis report") {
		t.Fatalf("isErr=%v %s", isErr, text)
	}
	if f.TransferCalls != 1 {
		t.Fatalf("transfer calls = %d, want 1", f.TransferCalls)
	}
}
