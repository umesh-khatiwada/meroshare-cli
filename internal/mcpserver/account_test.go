package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"meroshare-cli/internal/session"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	acctOldPW  = "old-secret-pw"
	acctNewPW  = "abcDEF234xyz"
	acctOldPIN = "1357"
	acctNewPIN = "2468"
)

// acctBackend is a fake MeroShare backend for the account tools.
type acctBackend struct {
	mu          sync.Mutex
	status      int
	body        string
	calls       int
	lastBody    map[string]string
	pendingSeen bool
	configDir   string
}

func (b *acctBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.Header.Get("Authorization") != "test-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/api/passwordPolicy/used/":
		_, _ = w.Write([]byte(`[{"label":"Lowercase","passwordPolicyDesc":"password.lowercase","passwordPolicyValue":"3","regularExpression":"[a-z]","passwordRegularExpressionLengthType":"MIN"},
			{"label":"Maximum Length","passwordPolicyDesc":"password.max.length","passwordPolicyValue":"15"},{"label":"Off","passwordPolicyValue":"0"}]`))
	case "/api/meroShare/ownDetail/":
		_, _ = w.Write([]byte(`{"demat":"1301000000000000","username":"00000000","passwordExpiryDate":"2027-03-05"}`))
	case "/api/meroShareView/myDetail/1301000000000000":
		_, _ = w.Write([]byte(`{"name":"TEST USER","boid":"1301000000000000","address":"KATHMANDU","accountNumber":"00100000001234"}`))
	case "/api/meroShare/changePassword/", "/api/meroShare/changeTransactionPIN/":
		b.calls++
		_ = json.NewDecoder(r.Body).Decode(&b.lastBody)
		m, _ := filepath.Glob(filepath.Join(b.configDir, "pending-password-*"))
		b.pendingSeen = len(m) == 1
		w.WriteHeader(b.status)
		_, _ = w.Write([]byte(b.body))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (b *acctBackend) snapshot() (int, map[string]string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls, b.lastBody, b.pendingSeen
}

// acctSession connects a client to a server with only the account tools.
func acctSession(t *testing.T, allow bool, elicit func(*mcp.ElicitRequest) (*mcp.ElicitResult, error), version string) (*mcp.ClientSession, *acctBackend) {
	t.Helper()
	b := &acctBackend{status: http.StatusAccepted, configDir: t.TempDir()}
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	t.Setenv(EnvAPIURL, srv.URL+"/api/meroShare/")
	t.Setenv(session.EnvConfigDir, b.configDir)
	if err := session.Save(&session.Session{Token: "test-token", Username: "00000000"}); err != nil {
		t.Fatal(err)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	registerAccountTools(s, allow)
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
	return cs, b
}

// callAcct calls a tool and fails the test if any secret appears in the result.
func callAcct(t *testing.T, cs *mcp.ClientSession, name string, args any, extraSecrets ...string) (map[string]any, string, bool) {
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
	raw, _ := json.Marshal(res.StructuredContent)
	all := text.String() + string(raw)
	for _, s := range append([]string{acctOldPW, acctNewPW, acctOldPIN, acctNewPIN, "00100000001234"}, extraSecrets...) {
		if s != "" && strings.Contains(all, s) {
			t.Fatalf("%s leaked %q: %s", name, s, all)
		}
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, text.String(), res.IsError
}

func acctToolNames(t *testing.T, cs *mcp.ClientSession) map[string]bool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range res.Tools {
		names[tool.Name] = true
	}
	return names
}

func TestAccountToolsGate(t *testing.T) {
	cs, _ := acctSession(t, false, nil, "")
	names := acctToolNames(t, cs)
	if !names["password_policy"] || !names["my_details"] || names["change_password"] || names["change_transaction_pin"] {
		t.Fatalf("gate off: %v", names)
	}
	cs, _ = acctSession(t, true, nil, "")
	names = acctToolNames(t, cs)
	if !names["change_password"] || !names["change_transaction_pin"] {
		t.Fatalf("gate on: %v", names)
	}
}

func TestPasswordPolicyAndMyDetailsTools(t *testing.T) {
	cs, _ := acctSession(t, false, nil, "")
	out, text, isErr := callAcct(t, cs, "password_policy", map[string]any{})
	rules, _ := out["rules"].([]any)
	if isErr || len(rules) != 2 || !strings.Contains(text, "At Least 3 Lowercase") {
		t.Fatalf("isErr=%v %s", isErr, text)
	}
	out, text, isErr = callAcct(t, cs, "my_details", map[string]any{})
	if isErr || out["address"] != "KATHMANDU" || out["accountNumber"] != "••••1234" {
		t.Fatalf("isErr=%v %s", isErr, text)
	}
}

func acceptPassword(*mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	return &mcp.ElicitResult{Action: "accept", Content: map[string]any{
		"current_password": acctOldPW, "new_password": acctNewPW, "confirm_new_password": acctNewPW,
	}}, nil
}

func TestChangePasswordElicited(t *testing.T) {
	for name, version := range map[string]string{"input requests": "", "legacy elicitation": "2025-06-18"} {
		t.Run(name, func(t *testing.T) {
			cs, b := acctSession(t, true, acceptPassword, version)
			out, text, isErr := callAcct(t, cs, "change_password", map[string]any{})
			calls, body, _ := b.snapshot()
			if isErr || out["status"] != "changed" || calls != 1 || !strings.Contains(text, "2027-03-05") {
				t.Fatalf("isErr=%v calls=%d %s", isErr, calls, text)
			}
			if body["oldPassword"] != acctOldPW || body["newPassword"] != acctNewPW || body["confirmPassword"] != acctNewPW {
				t.Fatalf("body %v", body)
			}
		})
	}
}

func TestChangePasswordGenerateWritesPendingFile(t *testing.T) {
	var asked []string
	cs, b := acctSession(t, true, func(r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		props, _ := r.Params.RequestedSchema.(map[string]any)["properties"].(map[string]any)
		for k := range props {
			asked = append(asked, k)
		}
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"current_password": acctOldPW}}, nil
	}, "")
	// Generated password is unknown up front; check it after the call.
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "change_password", Arguments: map[string]any{"generate": true}})
	if err != nil {
		t.Fatal(err)
	}
	calls, body, pendingSeen := b.snapshot()
	if res.IsError || calls != 1 || !pendingSeen {
		t.Fatalf("isErr=%v calls=%d pendingSeen=%v", res.IsError, calls, pendingSeen)
	}
	if len(asked) != 1 || asked[0] != "current_password" {
		t.Fatalf("asked for %v", asked)
	}
	newPW := body["newPassword"]
	out, text, _ := callAcctResult(t, res, newPW, acctOldPW)
	savedTo, _ := out["savedTo"].(string)
	if b, err := os.ReadFile(savedTo); err != nil || strings.TrimSpace(string(b)) != newPW {
		t.Fatalf("pending file %q: %v", savedTo, err)
	}
	// The text is JSON, so compare against the JSON-encoded path (Windows backslashes are escaped).
	quoted, _ := json.Marshal(savedTo)
	if !strings.Contains(text, strings.Trim(string(quoted), `"`)) {
		t.Fatalf("path not reported: %s", text)
	}
}

// callAcctResult checks an existing result for leaks.
func callAcctResult(t *testing.T, res *mcp.CallToolResult, secrets ...string) (map[string]any, string, bool) {
	t.Helper()
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	raw, _ := json.Marshal(res.StructuredContent)
	for _, s := range secrets {
		if s != "" && strings.Contains(text.String()+string(raw), s) {
			t.Fatalf("leaked %q", s)
		}
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, text.String(), res.IsError
}

func TestChangePasswordWithoutElicitationRefuses(t *testing.T) {
	cs, b := acctSession(t, true, nil, "")
	_, text, isErr := callAcct(t, cs, "change_password", map[string]any{"generate": true})
	calls, _, _ := b.snapshot()
	if !isErr || !strings.Contains(text, "meroshare-cli password change") || calls != 0 {
		t.Fatalf("isErr=%v calls=%d %s", isErr, calls, text)
	}
	_, text, isErr = callAcct(t, cs, "change_transaction_pin", map[string]any{})
	if !isErr || !strings.Contains(text, "meroshare-cli pin change") {
		t.Fatalf("isErr=%v %s", isErr, text)
	}
}

func TestChangePasswordDeclinedOrMismatch(t *testing.T) {
	for name, res := range map[string]*mcp.ElicitResult{
		"declined": {Action: "decline"},
		"mismatch": {Action: "accept", Content: map[string]any{"current_password": acctOldPW, "new_password": acctNewPW, "confirm_new_password": "abcDEF234xyq"}},
		"policy":   {Action: "accept", Content: map[string]any{"current_password": acctOldPW, "new_password": "ABCDEF12", "confirm_new_password": "ABCDEF12"}},
	} {
		t.Run(name, func(t *testing.T) {
			cs, b := acctSession(t, true, func(*mcp.ElicitRequest) (*mcp.ElicitResult, error) { return res, nil }, "")
			_, text, isErr := callAcct(t, cs, "change_password", map[string]any{})
			if calls, _, _ := b.snapshot(); !isErr || calls != 0 {
				t.Fatalf("isErr=%v calls=%d %s", isErr, calls, text)
			}
		})
	}
}

func TestChangePasswordRejectedAndUnknown(t *testing.T) {
	cs, b := acctSession(t, true, acceptPassword, "")
	b.status, b.body = http.StatusBadRequest, `{"message":"old password `+acctOldPW+` is wrong"}`
	_, text, isErr := callAcct(t, cs, "change_password", map[string]any{}) // fails on leak
	if !isErr || !strings.Contains(text, "rejected") {
		t.Fatalf("isErr=%v %s", isErr, text)
	}
	b.mu.Lock()
	b.status, b.body = http.StatusBadGateway, ""
	b.mu.Unlock()
	out, text, isErr := callAcct(t, cs, "change_password", map[string]any{})
	if isErr || out["status"] != "unknown" || !strings.Contains(text, "Do NOT retry") {
		t.Fatalf("isErr=%v %s", isErr, text)
	}
	if calls, _, _ := b.snapshot(); calls != 2 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestChangeTransactionPINElicited(t *testing.T) {
	cs, b := acctSession(t, true, func(*mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"current_pin": acctOldPIN, "new_pin": acctNewPIN, "confirm_new_pin": acctNewPIN}}, nil
	}, "")
	out, text, isErr := callAcct(t, cs, "change_transaction_pin", map[string]any{})
	calls, body, _ := b.snapshot()
	if isErr || out["status"] != "changed" || calls != 1 || body["newTransactionPIN"] != acctNewPIN || body["oldTransactionPIN"] != acctOldPIN {
		t.Fatalf("isErr=%v calls=%d body=%v %s", isErr, calls, body, text)
	}
}
