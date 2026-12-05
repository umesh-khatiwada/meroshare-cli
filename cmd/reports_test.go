package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"meroshare-cli/internal/session"
)

// reportFake serves report fixtures keyed by "METHOD path" and records the
// last request body per key. A valid session is saved first.
func reportFake(t *testing.T, fixtures map[string]string) (http.HandlerFunc, map[string]string) {
	t.Helper()
	t.Setenv(session.EnvConfigDir, t.TempDir())
	if err := session.Save(&session.Session{Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	bodies := map[string]string{}
	h := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		key := r.Method + " " + r.URL.Path
		b, _ := io.ReadAll(r.Body)
		bodies[key] = string(b)
		if key == "GET /ownDetail/" {
			_, _ = w.Write([]byte(`{"name":"Test User","demat":"1301000000000000","boid":"00000000","clientCode":"13700"}`))
			return
		}
		fx, ok := fixtures[key]
		if !ok {
			t.Errorf("unexpected request %s", key)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(fx))
	}
	return h, bodies
}

// runR is run with flags reset first, since run only resets them at test end.
func runR(t *testing.T, h http.HandlerFunc, args ...string) (string, string, error) {
	t.Helper()
	resetFlags()
	return run(t, h, args...)
}

func TestTransactionsCommand(t *testing.T) {
	h, bodies := reportFake(t, map[string]string{
		"POST /meroShareView/myTransaction/": `{"transactionView":[{"script":"EXAMPLE","transactionDate":"2026-01-02","creditQty":10,"debitQty":0,"balAfterTrans":10,"historyDesc":"IPO credit"}],"totalItems":3}`,
	})
	out, errOut, err := runR(t, h, "transactions", "--scrip", "example", "--size", "1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "IPO credit") || !strings.Contains(errOut, "Showing 1 of 3") {
		t.Errorf("out=%q err=%q", out, errOut)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(bodies["POST /meroShareView/myTransaction/"]), &body); err != nil {
		t.Fatal(err)
	}
	if body["boid"] != "1301000000000000" || body["clientCode"] != "13700" || body["script"] != "EXAMPLE" || body["requestTypeScript"] != true || body["size"] != float64(1) {
		t.Errorf("body = %v", body)
	}

	out, _, err = runR(t, h, "transactions", "--from", "2026-01-01", "--to", "2026-01-31", "--json")
	if err != nil || !strings.Contains(out, `"totalItems": 3`) {
		t.Fatalf("json out=%q err=%v", out, err)
	}
	if !strings.Contains(bodies["POST /meroShareView/myTransaction/"], `"fromDate":"2025-12-31T18:15:00.000Z"`) {
		t.Errorf("date body = %s", bodies["POST /meroShareView/myTransaction/"])
	}

	if _, _, err := runR(t, h, "transactions", "--from", "01/01/2026"); err == nil || !strings.Contains(err.Error(), "YYYY-MM-DD") {
		t.Errorf("bad date err = %v", err)
	}
	if _, _, err := runR(t, h, "transactions", "--size", "0"); err == nil {
		t.Error("--size 0 should fail")
	}
}

func TestExportRefusesOverwrite(t *testing.T) {
	h, bodies := reportFake(t, map[string]string{
		"POST /meroShareView/report/myShare/csv": "scrip,balance\nEXAMPLE,10\n",
	})
	file := filepath.Join(t.TempDir(), "shares.csv")
	_, errOut, err := runR(t, h, "shares", "--csv", file)
	if err != nil || !strings.Contains(errOut, "Saved") {
		t.Fatalf("export: %v %q", err, errOut)
	}
	if b, _ := os.ReadFile(file); string(b) != "scrip,balance\nEXAMPLE,10\n" {
		t.Errorf("file = %q", b)
	}
	if !strings.Contains(bodies["POST /meroShareView/report/myShare/csv"], `"demat":["1301000000000000"]`) {
		t.Errorf("body = %s", bodies["POST /meroShareView/report/myShare/csv"])
	}
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runR(t, h, "shares", "--csv", file); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("overwrite err = %v", err)
	}
	if b, _ := os.ReadFile(file); string(b) != "keep" {
		t.Errorf("file was overwritten: %q", b)
	}
	if _, _, err := runR(t, h, "shares", "--csv", file, "--force"); err != nil {
		t.Errorf("--force: %v", err)
	}
	if _, _, err := runR(t, h, "shares", "--csv", file, "--pdf", file+".pdf"); err == nil {
		t.Error("--csv with --pdf should fail")
	}
	if _, _, err := runR(t, h, "shares", "--csv", file, "--json"); err == nil {
		t.Error("--csv with --json should fail")
	}
}

func TestSharesAndPledgeCommands(t *testing.T) {
	h, bodies := reportFake(t, map[string]string{
		"POST /meroShareView/myShare/":   `{"meroShareDematShare":[{"script":"EXAMPLE","currentBalance":"100","freeBalance":"90","pledgeBalance":"10"}],"totalItems":1}`,
		"POST /meroShareView/myPledgee/": `{"meroSharePledgeModelDto":[{"pledgorBoid":"1301000000000009","script":"EXAMPLE","quantity":10,"value":1000,"status":"ACTIVE"}],"totalItems":1}`,
	})
	out, _, err := runR(t, h, "shares")
	if err != nil || !strings.Contains(out, "EXAMPLE") || !strings.Contains(out, "90") {
		t.Fatalf("shares: %q %v", out, err)
	}
	out, _, err = runR(t, h, "pledge", "--pledgee")
	if err != nil || !strings.Contains(out, "PLEDGOR BOID") || !strings.Contains(out, "1301000000000009") {
		t.Fatalf("pledge: %q %v", out, err)
	}
	if !strings.Contains(bodies["POST /meroShareView/myPledgee/"], `"boid":"1301000000000000"`) {
		t.Errorf("pledge body = %s", bodies["POST /meroShareView/myPledgee/"])
	}
}

func TestWaccCommands(t *testing.T) {
	h, bodies := reportFake(t, map[string]string{
		"POST /myPurchase/waccReport/":        `{"waccReportResponse":[{"scrip":"EXAMPLE","totalQuantity":10,"averageBuyRate":100,"totalCost":1000}],"isWaccPending":true}`,
		"POST /myPurchase/search/wacc/":       `{"waccUpdateResponse":[{"id":55,"isin":"NPE000A00000","scrip":"EXAMPLE","transactionQuantity":10,"rate":100,"purchaseSource":"IPO","viewHistory":true}],"viewSummary":false,"waccSummaryResponse":{"scripName":"EXAMPLE","totalQuantity":10,"averageBuyRate":100,"totalCost":1000}}`,
		"POST /myPurchase/waccSummaryReport/": `{"waccSummaryReportResponse":[{"scrip":"EXAMPLE","postDate":"2026-01-02","quantity":10,"purchaseSource":"IPO","userPrice":100,"userCost":1000}]}`,
		"POST /myPurchase/share/":             `["EXAMPLE"]`,
		"POST /myPurchase/purchaseHistory/":   `{"myPurchaseHistoryList":[{"transactionDate":"2026-01-02","transactionQuantity":10,"rate":100,"purchaseSource":"IPO","purchasePrice":100}],"quantity":10,"totalAmount":1000,"wacc":100}`,
		"GET /myHoldings/wacc/":               `{"data":{"waccResponses":[{"isin":"NPE000A00000","scrip":"EXAMPLE"}]}}`,
		"POST /myHoldings/summary/":           `{"data":{"scripName":"EXAMPLE","totalQty":10,"userLtQty":0,"userStQty":10}}`,
		"POST /myHoldings/":                   `{"data":[{"isin":"NPE000A00000","scrip":"EXAMPLE","qty":10,"creditDate":"2026-01-02","holdingDays":30,"stLt":"ST"}]}`,
	})
	out, errOut, err := runR(t, h, "wacc")
	if err != nil || !strings.Contains(out, "1000.00") || !strings.Contains(errOut, "wacc pending") {
		t.Fatalf("wacc: %q %q %v", out, errOut, err)
	}
	out, errOut, err = runR(t, h, "wacc", "example")
	if err != nil || !strings.Contains(out, "WACC 100.00") || !strings.Contains(errOut, "not final") {
		t.Fatalf("wacc scrip: %q %q %v", out, errOut, err)
	}
	if bodies["POST /myPurchase/search/wacc/"] != `{"demat":"1301000000000000","scrip":"EXAMPLE"}` {
		t.Errorf("body = %s", bodies["POST /myPurchase/search/wacc/"])
	}
	out, _, err = runR(t, h, "wacc", "EXAMPLE", "--statement", "--json")
	if err != nil || !strings.Contains(out, `"userCost": 1000`) {
		t.Fatalf("statement: %q %v", out, err)
	}
	if _, _, err := runR(t, h, "wacc", "--statement"); err == nil {
		t.Error("--statement without scrip should fail")
	}
	out, _, err = runR(t, h, "wacc", "pending")
	if err != nil || strings.TrimSpace(out) != "EXAMPLE" {
		t.Fatalf("pending: %q %v", out, err)
	}
	out, _, err = runR(t, h, "purchase", "history", "EXAMPLE")
	if err != nil || !strings.Contains(out, "WACC after: 100.00") {
		t.Fatalf("purchase history: %q %v", out, err)
	}
	if bodies["POST /myPurchase/purchaseHistory/"] != `{"demat":"1301000000000000","id":55,"isin":"NPE000A00000"}` {
		t.Errorf("history body = %s", bodies["POST /myPurchase/purchaseHistory/"])
	}
	if _, _, err := runR(t, h, "purchase", "history", "EXAMPLE", "--id", "99"); err == nil || !strings.Contains(err.Error(), "no purchase record 99") {
		t.Errorf("unknown id err = %v", err)
	}
	out, _, err = runR(t, h, "holdings", "example")
	if err != nil || !strings.Contains(out, "short term 10") || !strings.Contains(out, "ST") {
		t.Fatalf("holdings: %q %v", out, err)
	}
	if _, _, err := runR(t, h, "holdings", "NOPE"); err == nil || !strings.Contains(err.Error(), "not in My Holdings") {
		t.Errorf("unknown holding err = %v", err)
	}
}

func TestLogAndDashboardCommands(t *testing.T) {
	h, bodies := reportFake(t, map[string]string{
		"POST /activityLog/search/":                     `{"object":[{"browserName":"Firefox","broswerVersion":"130","ipAddress":"192.0.2.1","recordedDate":"2026-01-02","description":"Login"}],"totalCount":1}`,
		"POST /payment/paymentHistory/search/":          `{"object":[{"paymentDate":"2026-01-02","partnerName":"TestPay","paymentAmount":50,"statusDescription":"Success"}],"totalCount":1}`,
		"POST /dematReversal/":                          `{"object":[],"totalCount":0}`,
		"POST /meroShareView/report/paymentHistory/csv": "a,b\n",
		"GET /dashboard/companyShare/closing/":          `[{"script":"EXAMPLE","shareTypeName":"IPO","daysRemaining":2}]`,
		"GET /dashboard/companyShare/active/":           `[]`,
		"GET /dashboard/broadcast/message/":             `[{"message":"Test notice"}]`,
		"GET /dashboard/expiry/message/":                `{"expired":false,"message":"Renew by 2027"}`,
	})
	out, _, err := runR(t, h, "activity", "--from", "2026-01-01")
	if err != nil || !strings.Contains(out, "192.0.2.1") {
		t.Fatalf("activity: %q %v", out, err)
	}
	if !strings.Contains(bodies["POST /activityLog/search/"], `\u003e= '2026-01-01'`) {
		t.Errorf("activity body = %s", bodies["POST /activityLog/search/"])
	}
	out, _, err = runR(t, h, "payments", "--json")
	if err != nil || !strings.Contains(out, `"TestPay"`) {
		t.Fatalf("payments: %q %v", out, err)
	}
	file := filepath.Join(t.TempDir(), "p.csv")
	if _, _, err := runR(t, h, "payments", "--csv", file); err != nil {
		t.Fatalf("payments csv: %v", err)
	}
	if f := paymentsCmd.Flags().Lookup("pdf"); f != nil {
		t.Error("payments must not offer --pdf (backend has CSV only)")
	}
	if _, _, err := runR(t, h, "demat-reversal"); err != nil {
		t.Fatalf("demat-reversal: %v", err)
	}
	out, _, err = runR(t, h, "dashboard")
	if err != nil || !strings.Contains(out, "Closing soon (1)") || !strings.Contains(out, "Test notice") || !strings.Contains(out, "Renew by 2027") {
		t.Fatalf("dashboard: %q %v", out, err)
	}
}

func TestReportCommandsExpiredSession(t *testing.T) {
	h, _ := reportFake(t, nil)
	if err := session.Save(&session.Session{Token: "expired"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"transactions"}, {"shares"}, {"pledge"}, {"wacc"}, {"wacc", "pending"}, {"holdings"}, {"activity"}, {"payments"}, {"demat-reversal"}, {"dashboard"}} {
		if _, _, err := runR(t, h, args...); err == nil || !strings.Contains(err.Error(), "meroshare-cli login") {
			t.Errorf("%v: err = %v", args, err)
		}
	}
}
