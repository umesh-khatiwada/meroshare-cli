package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"meroshare-cli/internal/fakeapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// changeBackend serves the reapply/edit and old-history endpoints in front of
// the session's fakeapi. EXAMPLE (share id 803) has a rejected application.
type changeBackend struct {
	mu     sync.Mutex
	detail map[string]any
	posts  []string
}

func withChangeBackend(t *testing.T, f *fakeapi.Server) *changeBackend {
	t.Helper()
	b := &changeBackend{detail: map[string]any{"statusName": "Rejected", "meroshareRemark": "Low Balance", "appliedKitta": 10, "action": "reapply"}}
	f.Mu.Lock()
	f.Issues[0]["action"] = "reapply"
	f.Applications = []map[string]any{{"applicantFormId": 7001, "companyShareId": 803, "scrip": "EXAMPLE", "statusName": "Rejected"}}
	f.Mu.Unlock()
	inner := f.Config.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/api/meroShare")
		enc := json.NewEncoder(w)
		b.mu.Lock()
		defer b.mu.Unlock()
		switch {
		case p == "/applicantForm/report/detail/7001":
			_ = enc.Encode(b.detail)
		case p == "/applicantForm/reapply/803":
			_ = enc.Encode(map[string]any{"id": 55, "applicantFormId": 7001, "demat": "1301000000000000", "boid": "00000000",
				"accountNumber": "00100000001234", "customerId": 900, "accountBranchId": 5, "accountTypeId": 1, "bankId": 44, "appliedKitta": 10})
		case strings.HasPrefix(p, "/applicantForm/share/reapply/"), strings.HasPrefix(p, "/applicantForm/share/edit/"):
			_, _ = io.Copy(io.Discard, r.Body)
			b.posts = append(b.posts, p)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"message":"Share has been applied successfully."}`)
		case p == "/migrated/applicantForm/search/":
			_, _ = io.WriteString(w, `{"object":[{"applicantFormId":11,"companyShareId":2,"scrip":"OLDCO"}],"totalCount":1}`)
		case p == "/migrated/applicantForm/report/11":
			_, _ = io.WriteString(w, `{"statusName":"Alloted","appliedKitta":10,"receivedKitta":10}`)
		default:
			b.mu.Unlock()
			inner.ServeHTTP(w, r)
			b.mu.Lock()
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv(EnvAPIURL, srv.URL+"/api/meroShare/")
	return b
}

func (b *changeBackend) postCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.posts)
}

func TestChangeToolsGated(t *testing.T) {
	cs, _ := ipoSession(t, false, time.Now, nil)
	tools := toolNames(t, cs)
	if tools["ipo_history"] == nil {
		t.Error("ipo_history must always be registered")
	}
	for _, n := range []string{"preview_ipo_reapply", "reapply_ipo", "preview_ipo_edit", "edit_ipo"} {
		if tools[n] != nil {
			t.Errorf("%s must not be registered without the env opt-in", n)
		}
	}
	cs, _ = ipoSession(t, true, time.Now, nil)
	tools = toolNames(t, cs)
	for _, n := range []string{"preview_ipo_reapply", "reapply_ipo", "preview_ipo_edit", "edit_ipo"} {
		tl := tools[n]
		if tl == nil {
			t.Fatalf("missing %s", n)
		}
		b, _ := json.Marshal(tl.InputSchema)
		for _, bad := range []string{"pin", "crn", "password"} {
			if strings.Contains(strings.ToLower(string(b)), `"`+bad) {
				t.Errorf("%s schema has %q: %s", n, bad, b)
			}
		}
	}
	for _, n := range []string{"reapply_ipo", "edit_ipo"} {
		if d := tools[n].Annotations.DestructiveHint; d == nil || !*d {
			t.Errorf("%s must be destructive", n)
		}
	}
}

func TestIPOHistoryTool(t *testing.T) {
	cs, f := ipoSession(t, false, time.Now, nil)
	withChangeBackend(t, f)
	if _, text, isErr := callIPO(t, cs, "ipo_history", map[string]any{"scrip": "oldco"}); isErr || !strings.Contains(text, "OLDCO") || !strings.Contains(text, "Alloted") {
		t.Fatalf("isErr=%v %s", isErr, text)
	}
}

func TestReapplyToolFlow(t *testing.T) {
	var asked string
	cs, f := ipoSession(t, true, time.Now, func(r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked = r.Params.Message
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm_scrip": "EXAMPLE"}}, nil
	})
	b := withChangeBackend(t, f)
	out, text, isErr := callIPO(t, cs, "preview_ipo_reapply", map[string]any{"scrip": "EXAMPLE"})
	if isErr || !strings.Contains(text, "Low Balance") {
		t.Fatalf("preview: isErr=%v %s", isErr, text)
	}
	tok, _ := out["confirmation_token"].(string)

	// A reapply token cannot be spent on apply_ipo (and stays valid).
	if _, text, isErr := callIPO(t, cs, "apply_ipo", map[string]any{"confirmation_token": tok}); !isErr || !strings.Contains(text, "issued for reapply, not apply") {
		t.Fatalf("apply with reapply token: isErr=%v %s", isErr, text)
	}
	if _, text, isErr := callIPO(t, cs, "edit_ipo", map[string]any{"confirmation_token": tok}); !isErr || !strings.Contains(text, "issued for reapply, not edit") {
		t.Fatalf("edit with reapply token: isErr=%v %s", isErr, text)
	}

	res, text, isErr := callIPO(t, cs, "reapply_ipo", map[string]any{"confirmation_token": tok})
	if isErr || res["status"] != "applied" || b.postCount() != 1 || f.ApplyCalls != 0 {
		t.Fatalf("reapply: isErr=%v posts=%d %s", isErr, b.postCount(), text)
	}
	if !strings.Contains(asked, "Re-apply") || !strings.Contains(asked, "1234") {
		t.Errorf("elicitation = %q", asked)
	}
	if _, text, isErr := callIPO(t, cs, "reapply_ipo", map[string]any{"confirmation_token": tok}); !isErr || !strings.Contains(text, "already-used") || b.postCount() != 1 {
		t.Fatalf("reuse: isErr=%v %s", isErr, text)
	}
}

func TestReapplyToolDeclined(t *testing.T) {
	cs, f := ipoSession(t, true, time.Now, func(*mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "decline"}, nil
	})
	b := withChangeBackend(t, f)
	out, _, _ := callIPO(t, cs, "preview_ipo_reapply", map[string]any{"scrip": "EXAMPLE"})
	_, text, isErr := callIPO(t, cs, "reapply_ipo", map[string]any{"confirmation_token": out["confirmation_token"]})
	if !isErr || !strings.Contains(text, "did not confirm") || b.postCount() != 0 {
		t.Fatalf("isErr=%v posts=%d %s", isErr, b.postCount(), text)
	}
}

func TestPreviewReapplyRefusedWhenNotRejected(t *testing.T) {
	cs, f := ipoSession(t, true, time.Now, nil)
	b := withChangeBackend(t, f)
	f.Mu.Lock()
	f.Issues[0]["action"] = "edit"
	f.Mu.Unlock()
	b.mu.Lock()
	b.detail = map[string]any{"statusName": "Verified", "appliedKitta": 10, "action": "edit"}
	b.mu.Unlock()
	if _, text, isErr := callIPO(t, cs, "preview_ipo_reapply", map[string]any{"scrip": "EXAMPLE"}); !isErr || !strings.Contains(text, "ipo edit") {
		t.Fatalf("isErr=%v %s", isErr, text)
	}
	out, text, isErr := callIPO(t, cs, "preview_ipo_edit", map[string]any{"scrip": "EXAMPLE", "kitta": 20})
	if isErr {
		t.Fatalf("edit preview: %s", text)
	}
	if res, text, isErr := callIPO(t, cs, "edit_ipo", map[string]any{"confirmation_token": out["confirmation_token"]}); isErr || res["status"] != "applied" {
		t.Fatalf("edit: isErr=%v %s", isErr, text)
	}
	if b.postCount() != 1 || b.posts[0] != "/applicantForm/share/edit/7001" {
		t.Fatalf("posts = %v", b.posts)
	}
}
