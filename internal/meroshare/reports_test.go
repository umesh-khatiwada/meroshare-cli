package meroshare

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const testDemat = "1301000000000000"

// reportServer serves fixtures keyed by "METHOD path" and records each
// request body (decoded as a JSON value) by the same key.
func reportServer(t *testing.T, fixtures map[string]string) (*Client, map[string]any) {
	t.Helper()
	bodies := map[string]any{}
	c := authed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		key := r.Method + " " + r.URL.Path
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			var v any
			if err := json.Unmarshal(b, &v); err != nil {
				t.Errorf("%s: body is not JSON: %s", key, b)
			}
			bodies[key] = v
		}
		fx, ok := fixtures[key]
		if !ok {
			t.Errorf("unexpected request %s", key)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(fx))
	})
	return c, bodies
}

// wantBody compares a recorded body with the JSON literal want.
func wantBody(t *testing.T, bodies map[string]any, key, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad want JSON: %v", err)
	}
	if !reflect.DeepEqual(bodies[key], w) {
		got, _ := json.Marshal(bodies[key])
		t.Errorf("%s body\n got %s\nwant %s", key, got, want)
	}
}

func TestTransactions(t *testing.T) {
	c, bodies := reportServer(t, map[string]string{
		"POST /api/meroShareView/myTransaction/": `{"transactionView":[{"script":"EXAMPLE","scriptDesc":"Example Ltd","transactionDate":"2026-01-02","creditQty":"10","debitQty":"-","balAfterTrans":10,"historyDesc":"IPO credit","newField":"kept"}],"totalItems":1}`,
	})
	ctx := context.Background()
	p, err := c.Transactions(ctx, TransactionQuery{Demat: testDemat, ClientCode: "13700", Scrip: "example", Page: 2, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	wantBody(t, bodies, "POST /api/meroShareView/myTransaction/",
		`{"boid":"1301000000000000","clientCode":"13700","script":"EXAMPLE","requestTypeScript":true,"fromDate":null,"toDate":null,"page":2,"size":10}`)
	if p.TotalItems != 1 || p.Page != 2 || len(p.Transactions) != 1 {
		t.Fatalf("page = %+v", p)
	}
	tx := p.Transactions[0]
	if tx.Credit != 10 || tx.Debit != 0 || tx.BalanceAfter != 10 || tx.Description != "IPO credit" || tx.Extra["newField"] != "kept" {
		t.Errorf("tx = %+v", tx)
	}

	// Date range: dates become UTC instants of midnight Nepal time.
	if _, err := c.Transactions(ctx, TransactionQuery{Demat: testDemat, ClientCode: "13700", From: "2026-01-01", To: "2026-01-31"}); err != nil {
		t.Fatal(err)
	}
	wantBody(t, bodies, "POST /api/meroShareView/myTransaction/",
		`{"boid":"1301000000000000","clientCode":"13700","script":null,"requestTypeScript":false,"fromDate":"2025-12-31T18:15:00.000Z","toDate":"2026-01-30T18:15:00.000Z","page":1,"size":200}`)

	if _, err := c.Transactions(ctx, TransactionQuery{From: "2026/01/01"}); err == nil || !strings.Contains(err.Error(), "YYYY-MM-DD") {
		t.Errorf("bad date err = %v", err)
	}
	if _, err := c.Transactions(ctx, TransactionQuery{From: "2026-02-01", To: "2026-01-01"}); err == nil {
		t.Error("to before from should fail")
	}
}

func TestShareBalancesAndPledges(t *testing.T) {
	c, bodies := reportServer(t, map[string]string{
		"POST /api/meroShareView/myShare/":   `{"meroShareDematShare":[{"script":"EXAMPLE","currentBalance":"100","pledgeBalance":"10","lockingBalance":0,"freezeBalance":0,"freeBalance":"90","dematPending":null}],"totalItems":1}`,
		"POST /api/meroShareView/myPledgor/": `{"meroSharePledgeModelDto":[{"pledgeeBoid":"1301000000000001","script":"EXAMPLE","quantity":10,"value":"2,500.50","agreementNumber":123,"sequenceNumber":"7","status":"ACTIVE"}],"totalItems":1}`,
		"POST /api/meroShareView/myPledgee/": `{"meroSharePledgeModelDto":[],"totalItems":0}`,
	})
	ctx := context.Background()
	s, err := c.ShareBalances(ctx, testDemat, "13700", "")
	if err != nil || len(s) != 1 || s[0].Free != 90 || s[0].Pledged != 10 {
		t.Fatalf("ShareBalances = %+v, %v", s, err)
	}
	wantBody(t, bodies, "POST /api/meroShareView/myShare/",
		`{"sortBy":"CCY_SHORT_NAME","demat":["1301000000000000"],"clientCode":"13700","page":1,"size":200,"sortAsc":true}`)

	p, err := c.Pledges(ctx, testDemat, false, "example")
	if err != nil || len(p) != 1 || p[0].Value != 2500.5 || p[0].AgreementNumber != "123" || p[0].PledgeeBOID == "" {
		t.Fatalf("Pledges = %+v, %v", p, err)
	}
	wantBody(t, bodies, "POST /api/meroShareView/myPledgor/",
		`{"boid":"1301000000000000","page":1,"size":200,"sortAsc":true,"script":"EXAMPLE"}`)
	if p, err := c.Pledges(ctx, testDemat, true, ""); err != nil || p == nil || len(p) != 0 {
		t.Fatalf("pledgee = %+v, %v", p, err)
	}
}

func TestShareBalancesPaginates(t *testing.T) {
	calls := 0
	c := authed(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var b struct{ Page int }
		_ = json.NewDecoder(r.Body).Decode(&b)
		rows := make([]string, reportPageSize)
		if b.Page == 2 {
			rows = rows[:1]
		}
		for i := range rows {
			rows[i] = `{"script":"S"}`
		}
		_, _ = w.Write([]byte(`{"meroShareDematShare":[` + strings.Join(rows, ",") + `],"totalItems":201}`))
	})
	s, err := c.ShareBalances(context.Background(), testDemat, "13700", "")
	if err != nil || len(s) != 201 || calls != 2 {
		t.Fatalf("len=%d calls=%d err=%v", len(s), calls, err)
	}
}

func TestWaccAndPurchase(t *testing.T) {
	c, bodies := reportServer(t, map[string]string{
		"POST /api/myPurchase/share/":                `["EXAMPLE",{"scrip":"OTHER"}]`,
		"POST /api/myPurchase/search/wacc/":          `{"waccUpdateResponse":[{"id":55,"demat":"1301000000000000","isin":"NPE000A00000","scrip":"EXAMPLE","transactionDate":"2026-01-02","transactionQuantity":10,"rate":100,"purchaseSource":"IPO","viewHistory":true}],"viewSummary":true,"waccSummaryResponse":{"scripName":"EXAMPLE","totalQuantity":10,"averageBuyRate":100,"totalCost":1000}}`,
		"POST /api/myPurchase/view/":                 `{"scripName":"EXAMPLE","totalQuantity":"10","averageBuyRate":"100.5","totalCost":"1005"}`,
		"POST /api/myPurchase/purchaseHistory/":      `{"myPurchaseHistoryList":[{"demat":"1301000000000000","scrip":"EXAMPLE","transactionQuantity":10,"rate":100,"purchasePrice":100,"purchaseSource":"IPO"}],"quantity":10,"totalAmount":1000,"wacc":100,"enableCarry":false}`,
		"POST /api/myPurchase/waccReport/":           `{"waccReportResponse":[{"scrip":"EXAMPLE","totalQuantity":10,"averageBuyRate":100,"totalCost":1000,"lastModifiedDate":"2026-01-03"}],"viewWaccSummaryReport":true,"isWaccPending":true,"message":"ok"}`,
		"POST /api/myPurchase/waccSummaryReport/":    `{"waccSummaryReportResponse":[{"scrip":"EXAMPLE","postDate":"2026-01-02","quantity":10,"purchaseSource":"IPO","userPrice":100,"userCost":1000}],"success":true}`,
		"GET /api/myHoldings/wacc/":                  `{"data":{"waccResponses":[{"isin":"NPE000A00000","scrip":"EXAMPLE"}],"disclaimer":"x"}}`,
		"POST /api/myHoldings/":                      `{"data":[{"isin":"NPE000A00000","scrip":"EXAMPLE","qty":10,"creditDate":"2026-01-02","holdingDays":"30","stLt":"ST","purchaseSource":"IPO"}]}`,
		"POST /api/myHoldings/summary/":              `{"data":{"scripName":"EXAMPLE","totalQty":10,"mergeQty":0,"userLtQty":0,"userStQty":10}}`,
		"POST /api/meroShare/activityLog/search/":    `{"object":[{"browserName":"Firefox","broswerVersion":"130","ipAddress":"192.0.2.1","recordedDate":"2026-01-02 10:00","description":"Login"}],"totalCount":1}`,
		"POST /api/payment/paymentHistory/search/":   `{"object":[{"paymentDate":"2026-01-02","partnerName":"TestPay","paymentType":"RENEW","productId":9,"meroshareRenewYear":"2083","dematRenewYear":null,"paymentAmount":"50","statusDescription":"Success"}],"totalCount":1}`,
		"POST /api/meroShare/dematReversal/":         `{"object":[{"transactionDate":"2026-01-02","type":"T","reversalCount":1,"description":"d","remarks":"r"}],"totalCount":1}`,
		"GET /api/dashboard/companyShare/closing/":   `[{"script":"EXAMPLE","shareTypeName":"IPO","daysRemaining":2}]`,
		"GET /api/dashboard/companyShare/active/":    `[]`,
		"GET /api/dashboard/broadcast/message/":      `[{"message":"Test notice","serviceGroup":"ALL"}]`,
		"GET /api/dashboard/expiry/message/":         `{"expired":false,"message":"Expires soon"}`,
		"POST /api/meroShareView/report/myShare/pdf": `%PDF-fake`,
	})
	ctx := context.Background()

	if s, err := c.WaccScrips(ctx, false); err != nil || !reflect.DeepEqual(s, []string{"EXAMPLE", "OTHER"}) {
		t.Errorf("WaccScrips = %v, %v", s, err)
	}
	wantBody(t, bodies, "POST /api/myPurchase/share/", `{"isFilterByAllScript":false}`)

	mp, err := c.MyPurchase(ctx, testDemat, "example")
	if err != nil || len(mp.Records) != 1 || mp.Records[0].ID != 55 || !mp.SummaryAvailable || mp.Summary.AverageBuyRate != 100 {
		t.Errorf("MyPurchase = %+v, %v", mp, err)
	}
	wantBody(t, bodies, "POST /api/myPurchase/search/wacc/", `{"demat":"1301000000000000","scrip":"EXAMPLE"}`)

	if s, err := c.PurchaseSummary(ctx, testDemat, "EXAMPLE"); err != nil || s.AverageBuyRate != 100.5 {
		t.Errorf("PurchaseSummary = %+v, %v", s, err)
	}
	wantBody(t, bodies, "POST /api/myPurchase/view/", `{"demat":"1301000000000000","scrip":"EXAMPLE"}`)

	if h, err := c.PurchaseHistory(ctx, testDemat, 55, "NPE000A00000"); err != nil || len(h.Entries) != 1 || h.WACC != 100 {
		t.Errorf("PurchaseHistory = %+v, %v", h, err)
	}
	wantBody(t, bodies, "POST /api/myPurchase/purchaseHistory/", `{"demat":"1301000000000000","id":55,"isin":"NPE000A00000"}`)

	if r, err := c.WaccReport(ctx, testDemat); err != nil || len(r.Entries) != 1 || !r.WaccPending || r.Entries[0].TotalCost != 1000 {
		t.Errorf("WaccReport = %+v, %v", r, err)
	}
	wantBody(t, bodies, "POST /api/myPurchase/waccReport/", `{"demat":"1301000000000000"}`)

	if s, err := c.WaccStatement(ctx, testDemat, "example"); err != nil || len(s) != 1 || s[0].TotalCost != 1000 {
		t.Errorf("WaccStatement = %+v, %v", s, err)
	}
	wantBody(t, bodies, "POST /api/myPurchase/waccSummaryReport/", `{"demat":"1301000000000000","scrip":"EXAMPLE"}`)

	if s, err := c.HoldingScrips(ctx); err != nil || len(s) != 1 || s[0].ISIN != "NPE000A00000" {
		t.Errorf("HoldingScrips = %+v, %v", s, err)
	}
	if l, err := c.HoldingLots(ctx, testDemat, "NPE000A00000"); err != nil || len(l) != 1 || l[0].HoldingDays != 30 || l[0].Term != "ST" {
		t.Errorf("HoldingLots = %+v, %v", l, err)
	}
	wantBody(t, bodies, "POST /api/myHoldings/", `{"demat":"1301000000000000","isin":"NPE000A00000"}`)
	if s, err := c.HoldingSummary(ctx, testDemat, "NPE000A00000"); err != nil || s.ShortTermQty != 10 {
		t.Errorf("HoldingSummary = %+v, %v", s, err)
	}

	if a, err := c.ActivityLog(ctx, DateQuery{From: "2026-01-01", To: "2026-01-31", Size: 20}); err != nil || len(a.Entries) != 1 || a.Entries[0].BrowserVersion != "130" {
		t.Errorf("ActivityLog = %+v, %v", a, err)
	}
	wantBody(t, bodies, "POST /api/meroShare/activityLog/search/",
		`{"filterFieldParams":[{"key":"browserName"}],"page":1,"size":20,"searchRoleViewConstants":"VIEW","filterDateParams":[{"key":"recordedDate","value":"BETWEEN '2026-01-01' AND '2026-01-31 23:59:59'"},{"key":"recordedDate"}]}`)

	if p, err := c.PaymentHistory(ctx, DateQuery{To: "2026-01-31"}); err != nil || len(p.Payments) != 1 || p.Payments[0].Amount != 50 || p.Payments[0].ProductID != "9" {
		t.Errorf("PaymentHistory = %+v, %v", p, err)
	}
	wantBody(t, bodies, "POST /api/payment/paymentHistory/search/",
		`{"filterFieldParams":[{"key":"partnerName","value":"","alias":"Payment Partner"},{"key":"paymentType","value":"","alias":"Payment Type"},{"key":"PID","value":"","alias":"Product ID"},{"key":"status","value":"","alias":"Status"}],"page":1,"size":200,"filterDateParams":[{"key":"recordedDate","value":""},{"key":"recordedDate","value":"<= '2026-01-31 23:59:59'"}]}`)

	if r, err := c.DematReversals(ctx, DateQuery{}); err != nil || len(r.Reversals) != 1 || r.Reversals[0].ReversalCount != 1 {
		t.Errorf("DematReversals = %+v, %v", r, err)
	}
	wantBody(t, bodies, "POST /api/meroShare/dematReversal/",
		`{"filterFieldParams":null,"page":1,"size":200,"filterDateParams":[{"key":"recordedDate","value":""},{"key":"recordedDate","value":""}]}`)

	d, err := c.Dashboard(ctx)
	if err != nil || len(d.ClosingIssues) != 1 || d.OpenIssues == nil || len(d.Broadcasts) != 1 || d.Expiry.Message != "Expires soon" || len(d.Errors) != 0 {
		t.Errorf("Dashboard = %+v, %v", d, err)
	}

	b, err := c.ExportShareBalances(ctx, testDemat, "13700", "", FormatPDF)
	if err != nil || string(b) != "%PDF-fake" {
		t.Errorf("ExportShareBalances = %q, %v", b, err)
	}
	if _, err := c.ExportShareBalances(ctx, testDemat, "13700", "", "xls"); err == nil {
		t.Error("unknown format should fail")
	}
}

func TestExportPaths(t *testing.T) {
	var got []string
	c := authed(t, func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		_, _ = w.Write([]byte("data"))
	})
	ctx := context.Background()
	q := TransactionQuery{Demat: testDemat, Scrip: "X"}
	for _, f := range []func() ([]byte, error){
		func() ([]byte, error) { return c.ExportTransactions(ctx, q, FormatCSV) },
		func() ([]byte, error) { return c.ExportPledges(ctx, testDemat, true, "", FormatPDF) },
		func() ([]byte, error) { return c.ExportPortfolio(ctx, testDemat, "13700", FormatCSV) },
		func() ([]byte, error) { return c.ExportPaymentHistory(ctx, DateQuery{}) },
		func() ([]byte, error) { return c.ExportDematReversals(ctx, DateQuery{}, FormatPDF) },
		func() ([]byte, error) { return c.ExportWaccReport(ctx, testDemat, FormatCSV) },
		func() ([]byte, error) { return c.ExportWaccStatement(ctx, testDemat, "X", FormatPDF) },
	} {
		if b, err := f(); err != nil || string(b) != "data" {
			t.Errorf("export = %q, %v", b, err)
		}
	}
	want := []string{
		"POST /api/meroShareView/report/myTransaction/csv",
		"POST /api/meroShareView/report/myPledgee/pdf",
		"POST /api/meroShareView/report/myPortfolio/csv",
		"POST /api/meroShareView/report/paymentHistory/csv",
		"POST /api/meroShareView/report/dematReversal/pdf",
		"POST /api/myPurchase/waccReport/csv",
		"POST /api/myPurchase/waccSummaryReport/pdf",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("paths\n got %v\nwant %v", got, want)
	}
}

func TestReportMethodsUnauthorized(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	ctx := context.Background()
	checks := map[string]error{}
	_, checks["Transactions"] = c.Transactions(ctx, TransactionQuery{})
	_, checks["ShareBalances"] = c.ShareBalances(ctx, testDemat, "", "")
	_, checks["Pledges"] = c.Pledges(ctx, testDemat, false, "")
	_, checks["WaccScrips"] = c.WaccScrips(ctx, true)
	_, checks["MyPurchase"] = c.MyPurchase(ctx, testDemat, "X")
	_, checks["PurchaseSummary"] = c.PurchaseSummary(ctx, testDemat, "X")
	_, checks["PurchaseHistory"] = c.PurchaseHistory(ctx, testDemat, 1, "I")
	_, checks["WaccReport"] = c.WaccReport(ctx, testDemat)
	_, checks["WaccStatement"] = c.WaccStatement(ctx, testDemat, "X")
	_, checks["HoldingScrips"] = c.HoldingScrips(ctx)
	_, checks["HoldingLots"] = c.HoldingLots(ctx, testDemat, "I")
	_, checks["HoldingSummary"] = c.HoldingSummary(ctx, testDemat, "I")
	_, checks["ActivityLog"] = c.ActivityLog(ctx, DateQuery{})
	_, checks["PaymentHistory"] = c.PaymentHistory(ctx, DateQuery{})
	_, checks["DematReversals"] = c.DematReversals(ctx, DateQuery{})
	_, checks["Dashboard"] = c.Dashboard(ctx)
	_, checks["ExportTransactions"] = c.ExportTransactions(ctx, TransactionQuery{}, FormatCSV)
	_, checks["ExportWaccReport"] = c.ExportWaccReport(ctx, testDemat, FormatPDF)
	for name, err := range checks {
		if !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: err = %v, want ErrUnauthorized", name, err)
		}
	}
}

func TestReportMethodsMalformed(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"transactionView":[{"creditQty":"abc"}]`))
	})
	ctx := context.Background()
	if _, err := c.Transactions(ctx, TransactionQuery{}); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("Transactions malformed: %v", err)
	}
	if _, err := c.WaccReport(ctx, testDemat); err == nil {
		t.Error("WaccReport malformed should fail")
	}
	if _, err := c.Dashboard(ctx); err == nil {
		t.Error("Dashboard with all widgets failing should fail")
	}
}

func TestReportServerError(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"Scrip not found."}`))
	})
	_, err := c.MyPurchase(context.Background(), testDemat, "X")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Message != "Scrip not found." {
		t.Errorf("err = %v", err)
	}
}

func TestDashboardPartial(t *testing.T) {
	c := authed(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/broadcast/message/") {
			_, _ = w.Write([]byte(`[{"message":"hi"}]`))
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	})
	d, err := c.Dashboard(context.Background())
	if err != nil || len(d.Broadcasts) != 1 || len(d.Errors) != 3 {
		t.Fatalf("Dashboard = %+v, %v", d, err)
	}
}

func TestFlexFloat(t *testing.T) {
	for in, want := range map[string]float64{`1`: 1, `"2.5"`: 2.5, `"1,000"`: 1000, `""`: 0, `"-"`: 0, `null`: 0, `"N/A"`: 0} {
		var f FlexFloat
		if err := json.Unmarshal([]byte(in), &f); err != nil || float64(f) != want {
			t.Errorf("%s -> %v, %v", in, f, err)
		}
	}
	var f FlexFloat
	if err := json.Unmarshal([]byte(`"abc"`), &f); err == nil {
		t.Error("abc should fail")
	}
}

func TestParseExportFormat(t *testing.T) {
	if f, err := ParseExportFormat(" PDF "); err != nil || f != FormatPDF {
		t.Errorf("got %v %v", f, err)
	}
	if _, err := ParseExportFormat("xls"); err == nil {
		t.Error("xls should fail")
	}
}
