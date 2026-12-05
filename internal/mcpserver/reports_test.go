package mcpserver

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"meroshare-cli/internal/session"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var reportFixtures = map[string]string{
	"GET /api/meroShare/ownDetail/":            `{"name":"Test User","demat":"1301000000000000","boid":"00000000","clientCode":"13700"}`,
	"POST /api/meroShareView/myTransaction/":   `{"transactionView":[{"script":"EXAMPLE","transactionDate":"2026-01-02","creditQty":"10","debitQty":"-","balAfterTrans":10,"historyDesc":"IPO credit","unknown":{"a":1}}],"totalItems":1}`,
	"POST /api/meroShareView/myShare/":         `{"meroShareDematShare":[{"script":"EXAMPLE","currentBalance":"100","freeBalance":"90"}],"totalItems":1}`,
	"POST /api/meroShareView/myPledgor/":       `{"meroSharePledgeModelDto":[{"pledgeeBoid":"1301000000000001","script":"EXAMPLE","quantity":10,"agreementNumber":5}],"totalItems":1}`,
	"POST /api/myPurchase/waccReport/":         `{"waccReportResponse":[{"scrip":"EXAMPLE","totalQuantity":10,"averageBuyRate":100,"totalCost":1000}],"isWaccPending":false}`,
	"POST /api/myPurchase/search/wacc/":        `{"waccUpdateResponse":[{"id":55,"isin":"NPE000A00000","scrip":"EXAMPLE","transactionQuantity":10,"rate":100,"viewHistory":true}],"viewSummary":true,"waccSummaryResponse":{"scripName":"EXAMPLE","averageBuyRate":100}}`,
	"POST /api/myPurchase/waccSummaryReport/":  `{"waccSummaryReportResponse":[{"scrip":"EXAMPLE","quantity":10,"userCost":1000}]}`,
	"POST /api/myPurchase/share/":              `["EXAMPLE"]`,
	"POST /api/myPurchase/purchaseHistory/":    `{"myPurchaseHistoryList":[{"transactionQuantity":10,"rate":100}],"quantity":10,"totalAmount":1000,"wacc":100}`,
	"GET /api/myHoldings/wacc/":                `{"data":{"waccResponses":[{"isin":"NPE000A00000","scrip":"EXAMPLE"}]}}`,
	"POST /api/myHoldings/summary/":            `{"data":{"scripName":"EXAMPLE","totalQty":10,"userStQty":10}}`,
	"POST /api/myHoldings/":                    `{"data":[{"isin":"NPE000A00000","qty":10,"holdingDays":30,"stLt":"ST"}]}`,
	"POST /api/meroShare/activityLog/search/":  `{"object":[{"browserName":"Firefox","ipAddress":"192.0.2.1","description":"Login"}],"totalCount":1}`,
	"POST /api/payment/paymentHistory/search/": `{"object":[{"partnerName":"TestPay","paymentAmount":"50","productId":3}],"totalCount":1}`,
	"POST /api/meroShare/dematReversal/":       `{"object":[{"type":"T","reversalCount":1}],"totalCount":1}`,
	"GET /api/dashboard/companyShare/closing/": `[{"script":"EXAMPLE","shareTypeName":"IPO","daysRemaining":2}]`,
	"GET /api/dashboard/companyShare/active/":  `[]`,
	"GET /api/dashboard/broadcast/message/":    `[{"message":"Test notice"}]`,
	"GET /api/dashboard/expiry/message/":       `{"expired":false,"message":"Renew by 2027"}`,
}

// reportSession starts a server with only the report tools against a fake
// backend and a saved session token.
func reportSession(t *testing.T, token string) (*mcp.ClientSession, func() map[string]string) {
	t.Helper()
	var mu sync.Mutex
	bodies := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		key := r.Method + " " + r.URL.Path
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies[key] = string(b)
		mu.Unlock()
		fx, ok := reportFixtures[key]
		if !ok {
			t.Errorf("unexpected request %s", key)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(fx))
	}))
	t.Cleanup(srv.Close)
	t.Setenv(EnvAPIURL, srv.URL+"/api/meroShare/")
	t.Setenv(session.EnvConfigDir, t.TempDir())
	if err := session.Save(&session.Session{Token: token}); err != nil {
		t.Fatal(err)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	registerReportTools(s)
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, func() map[string]string {
		mu.Lock()
		defer mu.Unlock()
		out := map[string]string{}
		for k, v := range bodies {
			out[k] = v
		}
		return out
	}
}

func TestReportToolsAreReadOnly(t *testing.T) {
	cs, _ := reportSession(t, "tok")
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"transactions": true, "share_balance": true, "pledges": true, "wacc_report": true, "wacc_pending": true,
		"purchase_history": true, "holding_periods": true, "activity_log": true, "payment_history": true,
		"demat_reversals": true, "dashboard": true,
	}
	for _, tool := range res.Tools {
		if !want[tool.Name] {
			t.Errorf("unexpected tool %s", tool.Name)
		}
		delete(want, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s must be read-only", tool.Name)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing tools %v", want)
	}
}

func TestReportTools(t *testing.T) {
	cs, bodies := reportSession(t, "tok")
	cases := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"transactions", map[string]any{"scrip": "example"}, "IPO credit"},
		{"share_balance", map[string]any{}, `"freeBalance":90`},
		{"pledges", map[string]any{}, `"agreementNumber":"5"`},
		{"wacc_report", map[string]any{}, `"totalCost":1000`},
		{"wacc_report", map[string]any{"scrip": "EXAMPLE", "statement": true}, `"userCost":1000`},
		{"wacc_pending", map[string]any{}, `"EXAMPLE"`},
		{"purchase_history", map[string]any{"scrip": "EXAMPLE"}, `"wacc":100`},
		{"holding_periods", map[string]any{}, `NPE000A00000`},
		{"holding_periods", map[string]any{"scrip": "example"}, `"stLt":"ST"`},
		{"activity_log", map[string]any{"from": "2026-01-01"}, "192.0.2.1"},
		{"payment_history", map[string]any{}, "TestPay"},
		{"demat_reversals", map[string]any{}, `"reversalCount":1`},
		{"dashboard", map[string]any{}, "Test notice"},
	}
	for _, tc := range cases {
		text, isErr := call(t, cs, tc.tool, tc.args)
		if isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%s %v: isErr=%v text=%s", tc.tool, tc.args, isErr, text)
		}
	}
	b := bodies()
	if got := b["POST /api/meroShareView/myTransaction/"]; !strings.Contains(got, `"script":"EXAMPLE"`) || !strings.Contains(got, `"boid":"1301000000000000"`) {
		t.Errorf("transactions body = %s", got)
	}
	if got := b["POST /api/myPurchase/purchaseHistory/"]; got != `{"demat":"1301000000000000","id":55,"isin":"NPE000A00000"}` {
		t.Errorf("purchase history body = %s", got)
	}
}

func TestReportToolErrors(t *testing.T) {
	cs, _ := reportSession(t, "tok")
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"transactions", map[string]any{"from": "2026/01/01"}, "YYYY-MM-DD"},
		{"wacc_report", map[string]any{"statement": true}, "needs a scrip"},
		{"purchase_history", map[string]any{}, "scrip"},
		{"purchase_history", map[string]any{"scrip": "EXAMPLE", "id": 9}, "no purchase record 9"},
		{"holding_periods", map[string]any{"scrip": "NOPE"}, "not in My Holdings"},
	} {
		text, isErr := call(t, cs, tc.tool, tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%s %v: isErr=%v text=%s", tc.tool, tc.args, isErr, text)
		}
	}
}

func TestReportToolsExpiredSession(t *testing.T) {
	cs, _ := reportSession(t, "expired")
	for _, tool := range []string{"transactions", "share_balance", "wacc_pending", "activity_log", "dashboard"} {
		text, isErr := call(t, cs, tool, map[string]any{})
		if !isErr || !strings.Contains(text, "login") {
			t.Errorf("%s: isErr=%v text=%s", tool, isErr, text)
		}
	}
}
