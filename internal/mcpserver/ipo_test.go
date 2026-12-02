package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"meroshare-cli/internal/fakeapi"
	"meroshare-cli/internal/session"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	testCRN = "CRN-SECRET-77"
	testPIN = "4321"
)

// ipoSession starts a server with the IPO tools against a fake backend.
// elicit, if non-nil, makes the client support elicitation.
func ipoSession(t *testing.T, allow bool, now func() time.Time, elicit func(*mcp.ElicitRequest) (*mcp.ElicitResult, error)) (*mcp.ClientSession, *fakeapi.Server) {
	t.Helper()
	return ipoSessionVersion(t, allow, now, elicit, "")
}

// ipoSessionVersion is ipoSession with a pinned client protocol version ("" = latest).
func ipoSessionVersion(t *testing.T, allow bool, now func() time.Time, elicit func(*mcp.ElicitRequest) (*mcp.ElicitResult, error), version string) (*mcp.ClientSession, *fakeapi.Server) {
	t.Helper()
	f := fakeapi.New(t)
	t.Setenv(EnvAPIURL, f.BaseURL())
	t.Setenv(session.EnvConfigDir, t.TempDir())
	t.Setenv(EnvCRN, testCRN)
	t.Setenv(EnvTxnPIN, testPIN)
	if err := session.Save(&session.Session{Token: fakeapi.Token}); err != nil {
		t.Fatal(err)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	registerIPOTools(s, allow, now)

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
	var csOpts *mcp.ClientSessionOptions
	if version != "" {
		csOpts = &mcp.ClientSessionOptions{ProtocolVersion: version}
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, opts).Connect(ctx, ct, csOpts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, f
}

func callIPO(t *testing.T, cs *mcp.ClientSession, name string, args any) (map[string]any, string, bool) {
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
	for _, s := range []string{testCRN, testPIN, "00100000001234"} {
		if strings.Contains(text.String(), s) {
			t.Fatalf("%s leaked %q: %s", name, s, text.String())
		}
	}
	var out map[string]any
	if b, err := json.Marshal(res.StructuredContent); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out, text.String(), res.IsError
}

func toolNames(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]*mcp.Tool{}
	for _, tl := range res.Tools {
		m[tl.Name] = tl
	}
	return m
}

func TestApplyToolsGated(t *testing.T) {
	cs, _ := ipoSession(t, false, time.Now, nil)
	tools := toolNames(t, cs)
	for _, n := range []string{"list_open_issues", "ipo_status", "list_banks", "portfolio"} {
		if tools[n] == nil {
			t.Errorf("missing read-only tool %s", n)
		}
	}
	if tools["apply_ipo"] != nil || tools["preview_ipo_application"] != nil {
		t.Fatal("apply tools must not be registered without the env opt-in")
	}
}

func TestApplyToolSchemasHaveNoSecrets(t *testing.T) {
	cs, _ := ipoSession(t, true, time.Now, nil)
	tools := toolNames(t, cs)
	if tools["apply_ipo"] == nil || tools["apply_ipo"].Annotations.DestructiveHint == nil || !*tools["apply_ipo"].Annotations.DestructiveHint {
		t.Fatal("apply_ipo must exist and be destructive")
	}
	for _, n := range []string{"apply_ipo", "preview_ipo_application"} {
		b, _ := json.Marshal(tools[n].InputSchema)
		s := strings.ToLower(string(b))
		for _, bad := range []string{"pin", "crn", "password"} {
			if strings.Contains(s, `"`+bad) {
				t.Errorf("%s schema mentions %s: %s", n, bad, b)
			}
		}
	}
}

func TestReadOnlyIPOTools(t *testing.T) {
	cs, f := ipoSession(t, false, time.Now, nil)
	if _, text, isErr := callIPO(t, cs, "list_open_issues", map[string]any{}); isErr || !strings.Contains(text, "EXAMPLE") {
		t.Errorf("list_open_issues: %v %s", isErr, text)
	}
	if _, text, isErr := callIPO(t, cs, "list_banks", map[string]any{}); isErr || !strings.Contains(text, "TEST BANK") {
		t.Errorf("list_banks: %v %s", isErr, text)
	}
	if _, text, isErr := callIPO(t, cs, "portfolio", map[string]any{}); isErr || !strings.Contains(text, "2000") || !f.PortfolioCalled {
		t.Errorf("portfolio: %v %s", isErr, text)
	}
	f.Applications = []map[string]any{{"applicantFormId": 7, "companyShareId": 1, "scrip": "OLDCO", "statusName": "TRANSACTION_SUCCESS"}}
	if _, text, isErr := callIPO(t, cs, "ipo_status", map[string]any{"scrip": "oldco"}); isErr || !strings.Contains(text, "Alloted") {
		t.Errorf("ipo_status: %v %s", isErr, text)
	}
}

func preview(t *testing.T, cs *mcp.ClientSession) string {
	t.Helper()
	out, text, isErr := callIPO(t, cs, "preview_ipo_application", map[string]any{"scrip": "EXAMPLE", "kitta": 10})
	if isErr {
		t.Fatalf("preview: %s", text)
	}
	tok, _ := out["confirmation_token"].(string)
	if tok == "" {
		t.Fatalf("no token: %s", text)
	}
	return tok
}

func TestApplyWithElicitationAccepted(t *testing.T) {
	var asked string
	cs, f := ipoSession(t, true, time.Now, func(r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked = r.Params.Message
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm_scrip": "example"}}, nil
	})
	tok := preview(t, cs)
	if f.ApplyCalls != 0 {
		t.Fatal("preview must not apply")
	}
	out, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok})
	if isErr || out["status"] != "applied" || f.ApplyCalls != 1 {
		t.Fatalf("apply: isErr=%v calls=%d %s", isErr, f.ApplyCalls, text)
	}
	if !strings.Contains(asked, "EXAMPLE") || !strings.Contains(asked, "1234") {
		t.Errorf("elicitation message = %q", asked)
	}
	// Token is single-use.
	if _, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok}); !isErr || !strings.Contains(text, "already-used") {
		t.Fatalf("reuse: isErr=%v %s", isErr, text)
	}
	if f.ApplyCalls != 1 {
		t.Fatalf("apply calls = %d", f.ApplyCalls)
	}
}

func TestApplyElicitationDeclinedOrWrong(t *testing.T) {
	for name, res := range map[string]*mcp.ElicitResult{
		"declined":    {Action: "decline"},
		"cancelled":   {Action: "cancel"},
		"wrong scrip": {Action: "accept", Content: map[string]any{"confirm_scrip": "OTHER"}},
	} {
		t.Run(name, func(t *testing.T) {
			cs, f := ipoSession(t, true, time.Now, func(*mcp.ElicitRequest) (*mcp.ElicitResult, error) { return res, nil })
			tok := preview(t, cs)
			_, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok})
			if !isErr || !strings.Contains(text, "nothing was applied") || f.ApplyCalls != 0 {
				t.Fatalf("isErr=%v calls=%d %s", isErr, f.ApplyCalls, text)
			}
		})
	}
}

func TestApplyBadAndExpiredToken(t *testing.T) {
	now := time.Now()
	clock := func() time.Time { return now }
	cs, f := ipoSession(t, true, clock, nil)
	if _, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": "bogus"}); !isErr || !strings.Contains(text, "unknown") {
		t.Fatalf("bogus: %v %s", isErr, text)
	}
	tok := preview(t, cs)
	now = now.Add(tokenTTL + time.Minute)
	if _, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok}); !isErr || !strings.Contains(text, "expired") {
		t.Fatalf("expired: %v %s", isErr, text)
	}
	if f.ApplyCalls != 0 {
		t.Fatalf("apply calls = %d", f.ApplyCalls)
	}
}

func TestApplyWithoutElicitationSupport(t *testing.T) {
	cs, f := ipoSession(t, true, time.Now, nil)
	tok := preview(t, cs)
	out, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok})
	if isErr || out["status"] != "applied" || f.ApplyCalls != 1 {
		t.Fatalf("isErr=%v calls=%d %s", isErr, f.ApplyCalls, text)
	}
}

func TestApplyRejectedDoesNotLeakSecrets(t *testing.T) {
	cs, f := ipoSession(t, true, time.Now, nil)
	tok := preview(t, cs)
	f.ApplyStatus = 400
	f.ApplyReply = `{"message":"bad CRN ` + testCRN + ` / PIN ` + testPIN + `"}`
	_, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok}) // callIPO fails on leaks
	if !isErr || !strings.Contains(text, "rejected") {
		t.Fatalf("isErr=%v %s", isErr, text)
	}
}

func TestApplyMissingSecrets(t *testing.T) {
	cs, f := ipoSession(t, true, time.Now, nil)
	tok := preview(t, cs)
	t.Setenv(EnvTxnPIN, "")
	_, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok})
	if !isErr || !strings.Contains(text, EnvTxnPIN) || f.ApplyCalls != 0 {
		t.Fatalf("isErr=%v calls=%d %s", isErr, f.ApplyCalls, text)
	}
}

func TestApplyElicitationLegacyProtocol(t *testing.T) {
	for name, want := range map[string]bool{"accepted": true, "declined": false} {
		t.Run(name, func(t *testing.T) {
			cs, f := ipoSessionVersion(t, true, time.Now, func(*mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				if want {
					return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm_scrip": "EXAMPLE"}}, nil
				}
				return &mcp.ElicitResult{Action: "decline"}, nil
			}, "2025-06-18")
			tok := preview(t, cs)
			_, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok})
			if wantCalls := map[bool]int{true: 1, false: 0}[want]; isErr == want || f.ApplyCalls != wantCalls {
				t.Fatalf("isErr=%v calls=%d %s", isErr, f.ApplyCalls, text)
			}
		})
	}
}

func TestTwoPreviewsOnlyOneApply(t *testing.T) {
	accept := func(*mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm_scrip": "EXAMPLE"}}, nil
	}
	for name, elicit := range map[string]func(*mcp.ElicitRequest) (*mcp.ElicitResult, error){"no elicitation": nil, "input requests": accept} {
		t.Run(name, func(t *testing.T) {
			cs, f := ipoSession(t, true, time.Now, elicit)
			f.RecordOnApply = true
			tok1, tok2 := preview(t, cs), preview(t, cs)
			if _, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok1}); isErr {
				t.Fatalf("first apply: %s", text)
			}
			if _, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok2}); !isErr {
				t.Fatalf("second apply must fail: %s", text)
			}
			if f.ApplyCalls != 1 {
				t.Fatalf("apply calls = %d, want 1", f.ApplyCalls)
			}
		})
	}
}

// The input-request round trip must keep the token pending until the retry
// (else the retry would fail), and taking it must invalidate sibling previews.
func TestInputRequestRoundTripThenSiblingInvalid(t *testing.T) {
	var calls int
	cs, f := ipoSession(t, true, time.Now, func(*mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		calls++
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm_scrip": "EXAMPLE"}}, nil
	})
	tok1 := preview(t, cs)
	tok2 := preview(t, cs)
	if _, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok2}); isErr || calls != 1 || f.ApplyCalls != 1 {
		t.Fatalf("isErr=%v elicit=%d posts=%d %s", isErr, calls, f.ApplyCalls, text)
	}
	if _, _, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok1}); !isErr || f.ApplyCalls != 1 {
		t.Fatalf("sibling should be invalid after apply: isErr=%v posts=%d", isErr, f.ApplyCalls)
	}
}
