package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"meroshare-cli/internal/session"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const fakePassword = "s3cret-should-never-leak"

// fakeBackend imitates the MeroShare API.
func fakeBackend(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/capital/":
			_, _ = w.Write([]byte(`[{"code":"13700","id":174,"name":"ALPHA CAPITAL LIMITED"},{"code":"13200","id":128,"name":"BETA SECURITIES"}]`))
		case "/auth/":
			var b struct{ Password string }
			_ = json.NewDecoder(r.Body).Decode(&b)
			if b.Password != fakePassword {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Invalid credentials"}`))
				return
			}
			w.Header().Set("Authorization", "tok")
			_, _ = w.Write([]byte(`{"message":"ok"}`))
		case "/ownDetail/":
			if r.Header.Get("Authorization") != "tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"name":"Test User","boid":"1301000000000000"}`))
		case "/auth/logout/":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// connect starts the server in memory with an isolated env and returns a client session.
func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	t.Setenv(EnvAPIURL, fakeBackend(t).URL)
	t.Setenv(session.EnvConfigDir, t.TempDir())
	for _, k := range []string{EnvDP, EnvClientID, EnvUsername, EnvPassword} {
		t.Setenv(k, "")
	}
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := New("test").Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	text := sb.String()
	if strings.Contains(text, fakePassword) {
		t.Fatalf("%s: result leaked the password: %s", name, text)
	}
	return text, res.IsError
}

func TestListTools(t *testing.T) {
	cs := connect(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Name == "login" {
			b, _ := json.Marshal(tool.InputSchema)
			if strings.Contains(strings.ToLower(string(b)), "password") {
				t.Errorf("login must not accept a password argument: %s", b)
			}
		}
	}
	want := "activity_log,bank_requests,dashboard,demat_reversals,edis_check,edis_pending,edis_report," +
		"holding_periods,ipo_history,ipo_status,list_banks,list_dps,list_open_issues,login,logout," +
		"my_details,password_policy,payment_history,pledges,portfolio,purchase_history,share_balance," +
		"transactions,wacc_pending,wacc_report,whoami"
	// None of the gated tools (apply, reapply, edit, EDIS transfer, password/PIN change) appear by default.
	if got := strings.Join(names, ","); got != want {
		t.Fatalf("tools = %s", got)
	}
}

func TestListDPs(t *testing.T) {
	cs := connect(t)
	text, isErr := call(t, cs, "list_dps", map[string]any{"search": "beta"})
	if isErr || !strings.Contains(text, "BETA SECURITIES") || strings.Contains(text, "ALPHA") {
		t.Fatalf("isErr=%v text=%s", isErr, text)
	}
}

func TestLoginMissingEnv(t *testing.T) {
	cs := connect(t)
	text, isErr := call(t, cs, "login", map[string]any{})
	if !isErr || !strings.Contains(text, EnvPassword) {
		t.Fatalf("isErr=%v text=%s", isErr, text)
	}
}

func TestLoginWrongPasswordDoesNotLeak(t *testing.T) {
	cs := connect(t)
	t.Setenv(EnvDP, "13700")
	t.Setenv(EnvUsername, "00000000")
	t.Setenv(EnvPassword, "wrong-"+fakePassword) // contains fakePassword; call() checks it is never echoed
	text, isErr := call(t, cs, "login", map[string]any{})
	if !isErr || !strings.Contains(text, "Invalid credentials") {
		t.Fatalf("isErr=%v text=%s", isErr, text)
	}
}

func TestLoginWhoamiLogout(t *testing.T) {
	cs := connect(t)

	if text, isErr := call(t, cs, "whoami", map[string]any{}); !isErr || !strings.Contains(text, "login") {
		t.Fatalf("whoami without session: isErr=%v text=%s", isErr, text)
	}
	if text, isErr := call(t, cs, "logout", map[string]any{}); isErr || !strings.Contains(text, "Not logged in") {
		t.Fatalf("logout without session: isErr=%v text=%s", isErr, text)
	}

	t.Setenv(EnvDP, "alpha")
	t.Setenv(EnvUsername, "00000000")
	t.Setenv(EnvPassword, fakePassword)
	if text, isErr := call(t, cs, "login", map[string]any{}); isErr || !strings.Contains(text, "ALPHA CAPITAL") {
		t.Fatalf("login: isErr=%v text=%s", isErr, text)
	}
	if text, isErr := call(t, cs, "whoami", map[string]any{}); isErr || !strings.Contains(text, "Test User") {
		t.Fatalf("whoami: isErr=%v text=%s", isErr, text)
	}
	if text, isErr := call(t, cs, "logout", map[string]any{}); isErr || !strings.Contains(text, "Logged out") {
		t.Fatalf("logout: isErr=%v text=%s", isErr, text)
	}
	if _, err := session.Load(); !errors.Is(err, session.ErrNoSession) {
		t.Fatalf("session not deleted: %v", err)
	}
}

func TestWhoamiExpiredSession(t *testing.T) {
	cs := connect(t)
	if err := session.Save(&session.Session{Token: "expired"}); err != nil {
		t.Fatal(err)
	}
	text, isErr := call(t, cs, "whoami", map[string]any{})
	if !isErr || !strings.Contains(text, "session expired") {
		t.Fatalf("isErr=%v text=%s", isErr, text)
	}
}
