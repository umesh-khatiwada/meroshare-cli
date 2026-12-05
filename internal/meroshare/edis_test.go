package meroshare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"meroshare-cli/internal/edis/edisfake"
)

func edisClient(t *testing.T) (*Client, *edisfake.Server) {
	t.Helper()
	f := edisfake.New(t)
	c := New(f.BaseURL())
	c.Token = edisfake.Token
	return c, f
}

func jsonEqual(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("bad body %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("body mismatch\n got: %s\nwant: %s", got, want)
	}
}

func TestEDISPendingDetailCheckTransfer(t *testing.T) {
	c, f := edisClient(t)
	ctx := context.Background()
	list, err := c.EDISPending(ctx, "1301010000000001")
	if err != nil || len(list) != 1 || list[0].SettlementID != "1201000000000001" {
		t.Fatalf("pending = %+v, %v", list, err)
	}
	contracts, err := c.EDISSettlementDetail(ctx, "1201000000000001")
	if err != nil || len(contracts) != 2 {
		t.Fatalf("detail = %+v, %v", contracts, err)
	}
	k := contracts[0]
	if k.ID != "11" || k.Quantity != 10 || k.Rate != 500.5 || k.Obligation.ScriptCode != "EXAMPLE" || k.Obligation.SellCmID != "99" {
		t.Fatalf("contract = %+v", k)
	}

	checked, err := c.EDISCheckTransfer(ctx, contracts[:1])
	if err != nil || len(checked) != 1 || checked[0].LTQty != 10 {
		t.Fatalf("check = %+v, %v", checked, err)
	}
	// The check sends the server's own object back, with isEdit set.
	jsonEqual(t, f.CheckBodies[0], `[{"id":11,"contractNumber":"C-1","quantity":10,"transferQuantity":10,"rate":500.5,
		"extraServerField":"keep-me","isEdit":true,
		"obligation":{"settleId":"1201000000000001","settleDate":"2026-12-03","tradeDate":"2026-12-01","scriptCode":"EXAMPLE",
		"isin":"NPE000A00000","poolAccount":"1301000000099999","sellClient":"TEST01","sellCmId":99,"wacc":400.25}}]`)

	res, err := c.EDISTransfer(ctx, checked)
	if err != nil || res.Message == "" || f.TransferCalls != 1 {
		t.Fatalf("transfer = %+v, %v, calls %d", res, err, f.TransferCalls)
	}
	// Transfer sends exactly what the check returned.
	jsonEqual(t, f.TransferBodies[0], `[{"id":11,"contractNumber":"C-1","quantity":10,"transferQuantity":10,"rate":500.5,
		"extraServerField":"keep-me","isEdit":true,"ltQty":10,"stQty":0,"mergerQty":0,
		"obligation":{"settleId":"1201000000000001","settleDate":"2026-12-03","tradeDate":"2026-12-01","scriptCode":"EXAMPLE",
		"isin":"NPE000A00000","poolAccount":"1301000000099999","sellClient":"TEST01","sellCmId":99,"wacc":400.25}}]`)
}

func TestEDISTransferFailuresNotRetried(t *testing.T) {
	c, f := edisClient(t)
	ctx := context.Background()
	contracts, _ := c.EDISSettlementDetail(ctx, "1201000000000001")
	checked, err := c.EDISCheckTransfer(ctx, contracts)
	if err != nil {
		t.Fatal(err)
	}
	f.Set(func(s *edisfake.Server) { s.TransferStatus = http.StatusBadGateway })
	_, err = c.EDISTransfer(ctx, checked)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadGateway {
		t.Fatalf("err = %v", err)
	}
	if f.TransferCalls != 1 {
		t.Fatalf("transfer calls = %d, want 1", f.TransferCalls)
	}
	if _, err := c.EDISTransfer(ctx, contracts[:0]); err == nil {
		t.Fatal("empty transfer must fail")
	}
	if _, err := c.EDISTransfer(ctx, []EDISContract{{ContractNumber: "x"}}); err == nil {
		t.Fatal("transfer of unchecked contract must fail")
	}
	if f.TransferCalls != 1 {
		t.Fatalf("transfer calls = %d, want 1", f.TransferCalls)
	}
}

func TestEDISChecks(t *testing.T) {
	c, f := edisClient(t)
	ctx := context.Background()
	if err := c.EDISWACCCheck(ctx); err != nil {
		t.Fatal(err)
	}
	f.Set(func(s *edisfake.Server) { s.WACCBlocked = true })
	var apiErr *APIError
	if err := c.EDISWACCCheck(ctx); !errors.As(err, &apiErr) || apiErr.Message == "" {
		t.Fatalf("blocked err = %v", err)
	}
	if pool, err := c.EDISIsPoolAccount(ctx); err != nil || pool {
		t.Fatalf("pool = %v, %v", pool, err)
	}
	if d, err := c.EDISDisclaimer(ctx); err != nil || d != "Test disclaimer." {
		t.Fatalf("disclaimer = %q, %v", d, err)
	}
	if st, err := c.EDISStatuses(ctx); err != nil || len(st) != 1 || st[0].Name != "APPROVED" || st[0].ID != "1" {
		t.Fatalf("statuses = %+v, %v", st, err)
	}
}

func TestEDISReportBody(t *testing.T) {
	c, f := edisClient(t)
	rep, err := c.EDISReport(context.Background(), EDISReportQuery{Status: "APPROVED", Scrip: "example", RequestFrom: "2026-12-01", RequestTo: "2026-12-05", SettleFrom: "2026-12-03"})
	if err != nil || len(rep.Requests) != 1 || rep.TotalCount != 1 {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	r := rep.Requests[0]
	if r.Contract.Obligation.ScriptCode != "EXAMPLE" || r.RequestStatus.Name != "APPROVED" || r.TransactionStatus.Description != "Settled" || r.Quantity != 10 {
		t.Fatalf("row = %+v", r)
	}
	jsonEqual(t, f.ReportBodies[0], `{
		"filterFieldParams":[
			{"key":"requestStatus.name","value":"APPROVED","alias":"Status"},
			{"key":"contractObligationMap.obligation.settleId","alias":"Settlement Id"},
			{"key":"contractObligationMap.obligation.scriptCode","value":"EXAMPLE","alias":"Scrip"},
			{"key":"contractObligationMap.obligation.sellCmId","alias":"CM ID","condition":"="}],
		"page":1,"size":200,"searchRoleViewConstants":"VIEW",
		"filterDateParams":[
			{"key":"contractObligationMap.obligation.settleDate","condition":"","alias":"","value":"BETWEEN '2026-12-03' AND '2026-12-03:23-59-59'"},
			{"key":"contractObligationMap.obligation.settleDate","condition":"","alias":"","value":""},
			{"key":"requestedDate","condition":"","alias":"","value":"BETWEEN '2026-12-01' AND '2026-12-05'"},
			{"key":"requestedDate","condition":"","alias":"","value":""}]}`)
	if f.ReportPaths[0] != "/api/EDIS/report/search/" {
		t.Fatalf("path = %s", f.ReportPaths[0])
	}
	if _, err := c.EDISReport(context.Background(), EDISReportQuery{Migrated: true}); err != nil || f.ReportPaths[1] != "/api/EDIS/migrated/report/search/" {
		t.Fatalf("migrated: %v %v", err, f.ReportPaths)
	}
	if _, err := c.EDISReport(context.Background(), EDISReportQuery{RequestFrom: "12/01/2026"}); err == nil {
		t.Fatal("bad date must fail")
	}
	if _, err := c.EDISReport(context.Background(), EDISReportQuery{RequestFrom: "2026-12-05", RequestTo: "2026-12-01"}); err == nil {
		t.Fatal("reversed range must fail")
	}
}

func TestEDISDateRangeOnlyTo(t *testing.T) {
	from, to, err := edisDateRange("", "2026-12-05")
	if err != nil || from != "" || to != "BETWEEN '2026-12-05' AND '2026-12-05:23-59-59'" {
		t.Fatalf("%q %q %v", from, to, err)
	}
}

func TestEDISNoDeliveryBody(t *testing.T) {
	c, f := edisClient(t)
	page, err := c.EDISNoDelivery(context.Background(), NoDeliveryQuery{BOID: "1301010000000001", Scrip: "EXAMPLE", TradeFrom: "2026-11-01"})
	if err != nil || len(page.Trades) != 1 || page.Trades[0].SellCmID != "99" || page.Trades[0].Quantity != 3 {
		t.Fatalf("nodel = %+v, %v", page, err)
	}
	jsonEqual(t, f.NodelBodies[0], `{"boid":"1301010000000001","script":"EXAMPLE","tradeFromDate":"2026-11-01","page":1,"size":200}`)
	if _, err := c.EDISNoDelivery(context.Background(), NoDeliveryQuery{}); err == nil {
		t.Fatal("missing BOID must fail")
	}
}

func TestEDISFailurePaths(t *testing.T) {
	ctx := context.Background()
	// No token.
	c := New("http://127.0.0.1:1/api/meroShare/")
	if _, err := c.EDISPending(ctx, "x"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("no token: %v", err)
	}
	// Expired token.
	c, _ = edisClient(t)
	c.Token = "expired"
	if _, err := c.EDISSettlementDetail(ctx, "1"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expired: %v", err)
	}
	// Malformed bodies.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"oops"`)) }))
	t.Cleanup(srv.Close)
	c = New(srv.URL + "/api/meroShare/")
	c.Token = "t"
	if _, err := c.EDISPending(ctx, "x"); err == nil {
		t.Fatal("malformed pending must fail")
	}
	if _, err := c.EDISReport(ctx, EDISReportQuery{}); err == nil {
		t.Fatal("malformed report must fail")
	}
	if _, err := c.EDISIsPoolAccount(ctx); err == nil {
		t.Fatal("malformed pool check must fail")
	}
	if _, err := c.EDISSettlementDetail(ctx, " "); err == nil {
		t.Fatal("empty settlement id must fail")
	}
	if _, err := c.EDISCheckTransfer(ctx, nil); err == nil {
		t.Fatal("empty check must fail")
	}
}

func TestEDISFlexibleDecoding(t *testing.T) {
	var k EDISContract
	if err := json.Unmarshal([]byte(`{"id":"5","quantity":"7","rate":null,"obligation":{"sellCmId":"12","wacc":"1.5"}}`), &k); err != nil {
		t.Fatal(err)
	}
	if k.ID != "5" || k.Quantity != 7 || k.Rate != 0 || k.Obligation.SellCmID != "12" || k.Obligation.WACC != 1.5 {
		t.Fatalf("%+v", k)
	}
	if err := json.Unmarshal([]byte(`{"quantity":"x"}`), &k); err == nil {
		t.Fatal("non-numeric quantity must fail")
	}
	m, err := (EDISContract{Quantity: 4}).selected()
	if err != nil || m["transferQuantity"] != float64(4) || m["isEdit"] != true {
		t.Fatalf("selected = %v, %v", m, err)
	}
}
