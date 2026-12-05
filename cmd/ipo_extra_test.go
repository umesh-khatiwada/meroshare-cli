package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"meroshare-cli/internal/fakeapi"
	"meroshare-cli/internal/session"
)

// extraFake wraps fakeapi with reapply/edit, old history, PDFs and current
// issues. EXAMPLE (share id 803) has a rejected application 7001.
type extraFake struct {
	*fakeapi.Server
	mu     sync.Mutex
	detail map[string]any
	posts  []string
	body   []byte
	url    string
}

func newExtraFake(t *testing.T) *extraFake {
	t.Helper()
	f := &extraFake{
		Server: fakeapi.New(t),
		detail: map[string]any{"statusName": "Rejected", "meroshareRemark": "Low Balance", "appliedKitta": 10, "action": "reapply"},
	}
	f.Issues[0]["action"] = "reapply"
	f.Applications = []map[string]any{{"applicantFormId": 7001, "companyShareId": 803, "scrip": "EXAMPLE", "statusName": "Rejected"}}
	inner := f.Config.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/api/meroShare")
		enc := json.NewEncoder(w)
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case p == "/applicantForm/report/detail/7001":
			_ = enc.Encode(f.detail)
		case p == "/applicantForm/reapply/803":
			_ = enc.Encode(map[string]any{"id": 55, "applicantFormId": 7001, "demat": "1301000000000000", "boid": "00000000",
				"accountNumber": "00100000001234", "customerId": 900, "accountBranchId": 5, "accountTypeId": 1, "bankId": 44, "appliedKitta": 10})
		case strings.HasPrefix(p, "/applicantForm/share/reapply/"), strings.HasPrefix(p, "/applicantForm/share/edit/"):
			f.posts = append(f.posts, p)
			f.body, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"message":"Share has been applied successfully."}`)
		case p == "/migrated/applicantForm/search/":
			_, _ = io.WriteString(w, `{"object":[{"applicantFormId":11,"companyShareId":2,"scrip":"OLDCO","companyName":"Old Co","shareTypeName":"IPO"}],"totalCount":1}`)
		case p == "/migrated/applicantForm/report/11":
			_, _ = io.WriteString(w, `{"statusName":"Alloted","appliedKitta":10,"receivedKitta":10}`)
		case p == "/applicantForm/report/pdf/7001", p == "/migrated/applicantForm/report/pdf/11", p == "/prospectus/803":
			_, _ = io.WriteString(w, "%PDF-1.4 fake "+p)
		case p == "/companyShare/currentIssue":
			_, _ = io.WriteString(w, `{"object":[{"companyShareId":803,"scrip":"EXAMPLE"},{"companyShareId":900,"scrip":"OTHER"}]}`)
		default:
			f.mu.Unlock()
			inner.ServeHTTP(w, r)
			f.mu.Lock()
		}
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL + "/api/meroShare/"
	return f
}

func runExtra(t *testing.T, f *extraFake, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv(EnvAPIURL, f.url)
	t.Setenv(session.EnvConfigDir, t.TempDir())
	if err := session.Save(&session.Session{Token: fakeapi.Token}); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&errOut)
	rootCmd.SetIn(strings.NewReader(""))
	rootCmd.SetArgs(args)
	resetFlags() // several runs per test share rootCmd
	t.Cleanup(resetFlags)
	err := rootCmd.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

func TestIPOReapplyDryRunAndConfirmGate(t *testing.T) {
	f := newExtraFake(t)
	out, stderr, err := runExtra(t, f, "ipo", "reapply", "EXAMPLE", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(out), &p); err != nil || p["action"] != "reapply" || p["previousRemark"] != "Low Balance" {
		t.Fatalf("out=%s err=%v", out, err)
	}
	if !strings.Contains(stderr, "Dry run") || len(f.posts) != 0 {
		t.Fatalf("stderr=%q posts=%v", stderr, f.posts)
	}

	t.Setenv(EnvCRN, "CRN-SECRET-77")
	t.Setenv(EnvTxnPIN, "4321")
	out, _, err = runExtra(t, f, "ipo", "reapply", "EXAMPLE")
	if err == nil || !strings.Contains(err.Error(), "interactive terminal") || len(f.posts) != 0 {
		t.Fatalf("err=%v posts=%v", err, f.posts)
	}
	if !strings.Contains(out, "Low Balance") || !strings.Contains(out, "••••1234") {
		t.Errorf("preview = %q", out)
	}
}

func TestIPOReapplyYes(t *testing.T) {
	f := newExtraFake(t)
	t.Setenv(EnvCRN, "CRN-SECRET-77")
	t.Setenv(EnvTxnPIN, "4321")
	out, stderr, err := runExtra(t, f, "ipo", "reapply", "EXAMPLE", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.posts) != 1 || f.posts[0] != "/applicantForm/share/reapply/7001" || !strings.Contains(out, `"applied"`) {
		t.Fatalf("posts=%v out=%s", f.posts, out)
	}
	if !strings.Contains(stderr, "CRN issued by TEST BANK") {
		t.Errorf("stderr = %q", stderr)
	}
	for _, s := range []string{"CRN-SECRET-77", "4321"} {
		if strings.Contains(out+stderr, s) {
			t.Fatalf("secret %q in output", s)
		}
	}
}

func TestIPOReapplyRefusedWhenNotRejected(t *testing.T) {
	f := newExtraFake(t)
	f.Issues[0]["action"] = "edit"
	f.detail = map[string]any{"statusName": "Verified", "meroshareRemark": "Amount Blocked", "appliedKitta": 10, "action": "edit"}
	t.Setenv(EnvCRN, "CRN-SECRET-77")
	t.Setenv(EnvTxnPIN, "4321")
	_, _, err := runExtra(t, f, "ipo", "reapply", "EXAMPLE", "--yes")
	if err == nil || !strings.Contains(err.Error(), "ipo edit") || len(f.posts) != 0 {
		t.Fatalf("err=%v posts=%v", err, f.posts)
	}
	// ... but edit works.
	out, _, err := runExtra(t, f, "ipo", "edit", "EXAMPLE", "--kitta", "20", "--yes")
	if err != nil || len(f.posts) != 1 || f.posts[0] != "/applicantForm/share/edit/7001" || !strings.Contains(out, "successfully") {
		t.Fatalf("err=%v posts=%v out=%q", err, f.posts, out)
	}
	if !strings.Contains(string(f.body), `"appliedKitta":"20"`) {
		t.Errorf("edit body = %s", f.body)
	}
}

func TestIPOHistory(t *testing.T) {
	f := newExtraFake(t)
	out, _, err := runExtra(t, f, "ipo", "history", "--json")
	if err != nil || !strings.Contains(out, `"OLDCO"`) {
		t.Fatalf("out=%s err=%v", out, err)
	}
	out, _, err = runExtra(t, f, "ipo", "history", "oldco")
	if err != nil || !strings.Contains(out, "Alloted") {
		t.Fatalf("out=%s err=%v", out, err)
	}
}

func TestIPOListAll(t *testing.T) {
	f := newExtraFake(t)
	out, _, err := runExtra(t, f, "ipo", "list", "--all", "--json")
	if err != nil || !strings.Contains(out, `"OTHER"`) {
		t.Fatalf("out=%s err=%v", out, err)
	}
}

func TestIPODownloadsRefuseOverwrite(t *testing.T) {
	f := newExtraFake(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "r.pdf")
	if _, _, err := runExtra(t, f, "ipo", "report-pdf", "EXAMPLE", "-o", file); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(b), "%PDF") {
		t.Fatalf("file = %q", b)
	}
	if st, _ := os.Stat(file); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := runExtra(t, f, "ipo", "report-pdf", "7001", "-o", file)
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(file); string(b) != "keep" {
		t.Fatal("existing file was overwritten")
	}
	if _, _, err := runExtra(t, f, "ipo", "report-pdf", "7001", "-o", file, "--force"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); !strings.HasPrefix(string(b), "%PDF") {
		t.Fatal("--force did not overwrite")
	}

	out, _, err := runExtra(t, f, "ipo", "prospectus", "EXAMPLE", "-o", "-")
	if err != nil || !strings.Contains(out, "/prospectus/803") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	old := filepath.Join(dir, "old.pdf")
	out, _, err = runExtra(t, f, "ipo", "report-pdf", "OLDCO", "--old", "-o", old, "--json")
	if err != nil || !strings.Contains(out, `"bytes"`) {
		t.Fatalf("out=%q err=%v", out, err)
	}
}
