package meroshare

// Read-only account reports: transaction history, share balances, pledges,
// My Purchase / WACC, My Holdings, activity log, payment history, demat
// reversals and the dashboard widgets, plus their CSV/PDF downloads.
//
// Request bodies and response field names were derived from the MeroShare web
// app (meroshare.cdsc.com.np) and are verified against fakes only. Unknown
// response fields are kept in each row's Extra map so --json output does not
// silently drop data if the backend adds fields.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// reportPageSize is the page size used when a method fetches every page.
const reportPageSize = 200

// FlexFloat decodes a JSON number, a numeric string, "", "-" or null (as 0).
// MeroShare reports mix numeric and string quantities.
type FlexFloat float64

// UnmarshalJSON implements json.Unmarshaler.
func (f *FlexFloat) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*f = 0
		return nil
	}
	s := string(b)
	if b[0] == '"' {
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
		if s == "" || s == "-" || strings.EqualFold(s, "N/A") {
			*f = 0
			return nil
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("expected a number, got %s", b)
	}
	*f = FlexFloat(v)
	return nil
}

// ExportFormat is the file type of a report download.
type ExportFormat string

// Report download formats.
const (
	FormatCSV ExportFormat = "csv"
	FormatPDF ExportFormat = "pdf"
)

// ParseExportFormat accepts "csv" or "pdf" (any case).
func ParseExportFormat(s string) (ExportFormat, error) {
	switch f := ExportFormat(strings.ToLower(strings.TrimSpace(s))); f {
	case FormatCSV, FormatPDF:
		return f, nil
	}
	return "", fmt.Errorf("unknown export format %q (want csv or pdf)", s)
}

// nepalTime is Nepal Standard Time (UTC+05:45), used to build date filters
// the way the web app does from a browser in Nepal.
var nepalTime = time.FixedZone("NPT", 5*3600+45*60)

// parseDay parses a YYYY-MM-DD date ("" is allowed and returns ok=false).
func parseDay(s string) (t time.Time, ok bool, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false, nil
	}
	t, err = time.ParseInLocation("2006-01-02", s, nepalTime)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("invalid date %q: want YYYY-MM-DD", s)
	}
	return t, true, nil
}

// dateRange validates an optional from/to pair.
func dateRange(from, to string) (f time.Time, hasF bool, t time.Time, hasT bool, err error) {
	if f, hasF, err = parseDay(from); err != nil {
		return
	}
	if t, hasT, err = parseDay(to); err != nil {
		return
	}
	if hasF && hasT && t.Before(f) {
		err = errors.New("--to date must not be before --from date")
	}
	return
}

// dateFilterParams builds filterDateParams the way the web app's
// SearchDateUtility does: both dates become one BETWEEN condition on the first
// entry; a single date becomes ">=" (from) or "<=" (to). Dates are validated
// as YYYY-MM-DD before being placed in the condition string.
// omitEmpty leaves "value" out of empty entries (the activity log page sends
// undefined there; payment history and demat reversal send "").
func dateFilterParams(key, from, to string, omitEmpty bool) ([]map[string]string, error) {
	f, hasF, t, hasT, err := dateRange(from, to)
	if err != nil {
		return nil, err
	}
	first, second := "", ""
	switch {
	case hasF && hasT:
		first = fmt.Sprintf("BETWEEN '%s' AND '%s 23:59:59'", f.Format("2006-01-02"), t.Format("2006-01-02"))
	case hasF:
		first = fmt.Sprintf(">= '%s'", f.Format("2006-01-02"))
	case hasT:
		second = fmt.Sprintf("<= '%s 23:59:59'", t.Format("2006-01-02"))
	}
	entry := func(v string) map[string]string {
		m := map[string]string{"key": key}
		if v != "" || !omitEmpty {
			m["value"] = v
		}
		return m
	}
	return []map[string]string{entry(first), entry(second)}, nil
}

// extraFields returns the keys of the JSON object b that are not json tags
// of struct type t (nil if there are none).
func extraFields(b []byte, t reflect.Type) map[string]any {
	var all map[string]any
	if json.Unmarshal(b, &all) != nil {
		return nil
	}
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name == "" {
			name = t.Field(i).Name
		}
		delete(all, name)
	}
	if len(all) == 0 {
		return nil
	}
	return all
}

// decodeRow unmarshals b into p (a pointer to a method-free alias of a row
// type) and returns any fields that the row type does not name.
func decodeRow[P any](b []byte, p *P) (map[string]any, error) {
	if err := json.Unmarshal(b, p); err != nil {
		return nil, err
	}
	return extraFields(b, reflect.TypeFor[P]()), nil
}

// ---------------------------------------------------------------------------
// Transaction history (meroShareView/myTransaction/)

// TransactionQuery filters the transaction history. The web app searches
// either by scrip or by date range, never both: when Scrip is set the dates
// are ignored.
type TransactionQuery struct {
	Demat      string
	ClientCode string
	Scrip      string
	// From and To are YYYY-MM-DD (Nepal time). With only From, To is today;
	// with only To, the range is that single day.
	From string
	To   string
	Page int
	Size int
}

// Transaction is one entry of the demat transaction history.
type Transaction struct {
	Scrip        string         `json:"script"`
	ScripName    string         `json:"scriptDesc"`
	Date         string         `json:"transactionDate"`
	Credit       FlexFloat      `json:"creditQty"`
	Debit        FlexFloat      `json:"debitQty"`
	BalanceAfter FlexFloat      `json:"balAfterTrans"`
	Description  string         `json:"historyDesc"`
	Extra        map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *Transaction) UnmarshalJSON(b []byte) error {
	type plain Transaction
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = Transaction(p)
	r.Extra = extra
	return nil
}

// TransactionPage is one page of transaction history.
type TransactionPage struct {
	Transactions []Transaction `json:"transactions"`
	TotalItems   int           `json:"totalItems"`
	Page         int           `json:"page"`
	Size         int           `json:"size"`
}

func (q TransactionQuery) body() (map[string]any, error) {
	page, size := q.Page, q.Size
	if page <= 0 {
		page = 1
	}
	if size <= 0 {
		size = reportPageSize
	}
	body := map[string]any{
		"boid": q.Demat, "clientCode": q.ClientCode,
		"script": nil, "requestTypeScript": false,
		"fromDate": nil, "toDate": nil,
		"page": page, "size": size,
	}
	if s := strings.ToUpper(strings.TrimSpace(q.Scrip)); s != "" {
		body["script"], body["requestTypeScript"] = s, true
		return body, nil
	}
	f, hasF, t, hasT, err := dateRange(q.From, q.To)
	if err != nil {
		return nil, err
	}
	switch {
	case hasF && !hasT:
		now := time.Now().In(nepalTime)
		t, hasT = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, nepalTime), true
	case hasT && !hasF:
		f, hasF = t, true
	}
	// A JS Date serialises as UTC ISO-8601 with milliseconds.
	iso := func(d time.Time) string { return d.UTC().Format("2006-01-02T15:04:05.000Z") }
	if hasF {
		body["fromDate"] = iso(f)
	}
	if hasT {
		body["toDate"] = iso(t)
	}
	return body, nil
}

// Transactions returns one page of the demat transaction history.
func (c *Client) Transactions(ctx context.Context, q TransactionQuery) (*TransactionPage, error) {
	body, err := q.body()
	if err != nil {
		return nil, fmt.Errorf("transactions: %w", err)
	}
	var out struct {
		Transactions []Transaction `json:"transactionView"`
		TotalItems   int           `json:"totalItems"`
	}
	if _, err := c.do(ctx, http.MethodPost, "../meroShareView/myTransaction/", body, &out, true); err != nil {
		return nil, fmt.Errorf("transactions: %w", err)
	}
	return &TransactionPage{
		Transactions: nonNil(out.Transactions), TotalItems: out.TotalItems,
		Page: body["page"].(int), Size: body["size"].(int),
	}, nil
}

// ExportTransactions downloads the transaction history report as CSV or PDF.
func (c *Client) ExportTransactions(ctx context.Context, q TransactionQuery, f ExportFormat) ([]byte, error) {
	body, err := q.body()
	if err != nil {
		return nil, fmt.Errorf("export transactions: %w", err)
	}
	return c.export(ctx, "../meroShareView/report/myTransaction/", f, body, "export transactions")
}

// export downloads a report file; prefix ends with "/" and the format is appended.
func (c *Client) export(ctx context.Context, prefix string, f ExportFormat, body any, what string) ([]byte, error) {
	if f != FormatCSV && f != FormatPDF {
		return nil, fmt.Errorf("%s: unknown format %q", what, f)
	}
	b, _, err := c.doBytes(ctx, http.MethodPost, prefix+string(f), body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return b, nil
}

// ---------------------------------------------------------------------------
// Share balance (meroShareView/myShare/)

// ShareBalance is the demat balance of one scrip, split by status.
type ShareBalance struct {
	Scrip        string         `json:"script"`
	ScripName    string         `json:"scriptDesc"`
	Current      FlexFloat      `json:"currentBalance"`
	Pledged      FlexFloat      `json:"pledgeBalance"`
	LockedIn     FlexFloat      `json:"lockingBalance"`
	Frozen       FlexFloat      `json:"freezeBalance"`
	Free         FlexFloat      `json:"freeBalance"`
	DematPending FlexFloat      `json:"dematPending"`
	Remarks      string         `json:"remarks"`
	Extra        map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *ShareBalance) UnmarshalJSON(b []byte) error {
	type plain ShareBalance
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = ShareBalance(p)
	r.Extra = extra
	return nil
}

func shareBody(demat, clientCode, scrip string, page int) map[string]any {
	body := map[string]any{
		"sortBy": "CCY_SHORT_NAME", "demat": []string{demat}, "clientCode": clientCode,
		"page": page, "size": reportPageSize, "sortAsc": true,
	}
	if s := strings.ToUpper(strings.TrimSpace(scrip)); s != "" {
		body["script"] = s
	}
	return body
}

// ShareBalances returns every scrip's demat balance (all pages). scrip is an
// optional filter.
func (c *Client) ShareBalances(ctx context.Context, demat, clientCode, scrip string) ([]ShareBalance, error) {
	all := []ShareBalance{}
	for page := 1; ; page++ {
		var out struct {
			Shares     []ShareBalance `json:"meroShareDematShare"`
			TotalItems int            `json:"totalItems"`
		}
		if _, err := c.do(ctx, http.MethodPost, "../meroShareView/myShare/", shareBody(demat, clientCode, scrip, page), &out, true); err != nil {
			return nil, fmt.Errorf("share balance: %w", err)
		}
		all = append(all, out.Shares...)
		if len(out.Shares) < reportPageSize || len(all) >= out.TotalItems {
			return all, nil
		}
	}
}

// ExportShareBalances downloads the "My Shares" report as CSV or PDF.
func (c *Client) ExportShareBalances(ctx context.Context, demat, clientCode, scrip string, f ExportFormat) ([]byte, error) {
	return c.export(ctx, "../meroShareView/report/myShare/", f, shareBody(demat, clientCode, scrip, 1), "export share balance")
}

// ExportPortfolio downloads the "My Portfolio" report as CSV or PDF. The body
// mirrors Portfolio's request.
func (c *Client) ExportPortfolio(ctx context.Context, demat, clientCode string, f ExportFormat) ([]byte, error) {
	body := map[string]any{
		"sortBy": "script", "demat": []string{demat}, "clientCode": clientCode,
		"page": 1, "size": reportPageSize, "sortAsc": true,
	}
	return c.export(ctx, "../meroShareView/report/myPortfolio/", f, body, "export portfolio")
}

// ---------------------------------------------------------------------------
// Pledges (meroShareView/myPledgor/, meroShareView/myPledgee/)

// Pledge is one pledge of shares. As pledgor (the default) the counterparty
// is PledgeeBOID; as pledgee it is PledgorBOID.
type Pledge struct {
	PledgorBOID     string         `json:"pledgorBoid,omitempty"`
	PledgeeBOID     string         `json:"pledgeeBoid,omitempty"`
	Scrip           string         `json:"script"`
	ScripName       string         `json:"scriptDesc"`
	Quantity        FlexFloat      `json:"quantity"`
	Value           FlexFloat      `json:"value"`
	AgreementNumber LooseString    `json:"agreementNumber"`
	SequenceNumber  LooseString    `json:"sequenceNumber"`
	SetupDate       string         `json:"setupDate"`
	ExpiryDate      string         `json:"expiredDate"`
	Status          string         `json:"status,omitempty"`
	Remarks         string         `json:"remarks"`
	Extra           map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *Pledge) UnmarshalJSON(b []byte) error {
	type plain Pledge
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = Pledge(p)
	r.Extra = extra
	return nil
}

func pledgePath(pledgee bool) string {
	if pledgee {
		return "myPledgee/"
	}
	return "myPledgor/"
}

func pledgeBody(demat, scrip string, page int) map[string]any {
	body := map[string]any{"boid": demat, "page": page, "size": reportPageSize, "sortAsc": true}
	if s := strings.ToUpper(strings.TrimSpace(scrip)); s != "" {
		body["script"] = s
	}
	return body
}

// Pledges lists shares pledged by the user (pledgee=false) or pledged to the
// user (pledgee=true), all pages. scrip is an optional filter.
func (c *Client) Pledges(ctx context.Context, demat string, pledgee bool, scrip string) ([]Pledge, error) {
	all := []Pledge{}
	for page := 1; ; page++ {
		var out struct {
			Pledges    []Pledge `json:"meroSharePledgeModelDto"`
			TotalItems int      `json:"totalItems"`
		}
		if _, err := c.do(ctx, http.MethodPost, "../meroShareView/"+pledgePath(pledgee), pledgeBody(demat, scrip, page), &out, true); err != nil {
			return nil, fmt.Errorf("pledges: %w", err)
		}
		all = append(all, out.Pledges...)
		if len(out.Pledges) < reportPageSize || len(all) >= out.TotalItems {
			return all, nil
		}
	}
}

// ExportPledges downloads the pledgor or pledgee report as CSV or PDF.
func (c *Client) ExportPledges(ctx context.Context, demat string, pledgee bool, scrip string, f ExportFormat) ([]byte, error) {
	return c.export(ctx, "../meroShareView/report/"+pledgePath(pledgee), f, pledgeBody(demat, scrip, 1), "export pledges")
}

// ---------------------------------------------------------------------------
// My Purchase / WACC (myPurchase/...)

// WaccScrips lists scrips in the My Purchase screen: those whose purchase
// source / WACC is still pending (all=false) or every scrip (all=true).
// Endpoint: POST myPurchase/share/ {"isFilterByAllScript": all}.
func (c *Client) WaccScrips(ctx context.Context, all bool) ([]string, error) {
	var raw []json.RawMessage
	if _, err := c.do(ctx, http.MethodPost, "../myPurchase/share/", map[string]any{"isFilterByAllScript": all}, &raw, true); err != nil {
		return nil, fmt.Errorf("wacc scrips: %w", err)
	}
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		var s string
		if json.Unmarshal(r, &s) == nil {
			out = append(out, s)
			continue
		}
		var o struct {
			Scrip  string `json:"scrip"`
			Script string `json:"script"`
		}
		if err := json.Unmarshal(r, &o); err != nil {
			return nil, fmt.Errorf("wacc scrips: decode response: %w", err)
		}
		if o.Scrip == "" {
			o.Scrip = o.Script
		}
		out = append(out, o.Scrip)
	}
	return out, nil
}

// PurchaseRecord is one credit of a scrip with its purchase source and rate.
type PurchaseRecord struct {
	ID                   FlexFloat      `json:"id"`
	Demat                string         `json:"demat"`
	ISIN                 string         `json:"isin"`
	Scrip                string         `json:"scrip"`
	TransactionDate      string         `json:"transactionDate"`
	TransactionQuantity  FlexFloat      `json:"transactionQuantity"`
	Rate                 FlexFloat      `json:"rate"`
	PurchaseSource       string         `json:"purchaseSource"`
	Remarks              string         `json:"remarks,omitempty"`
	IsValidForRateChange bool           `json:"isValidForRateChange"`
	ViewHistory          bool           `json:"viewHistory"`
	Extra                map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *PurchaseRecord) UnmarshalJSON(b []byte) error {
	type plain PurchaseRecord
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = PurchaseRecord(p)
	r.Extra = extra
	return nil
}

// WaccSummary is the weighted average cost of capital of one scrip.
type WaccSummary struct {
	Scrip          string         `json:"scripName"`
	TotalQuantity  FlexFloat      `json:"totalQuantity"`
	AverageBuyRate FlexFloat      `json:"averageBuyRate"`
	TotalCost      FlexFloat      `json:"totalCost"`
	Extra          map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *WaccSummary) UnmarshalJSON(b []byte) error {
	type plain WaccSummary
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = WaccSummary(p)
	r.Extra = extra
	return nil
}

// MyPurchase is the My Purchase screen for one scrip.
type MyPurchase struct {
	Records []PurchaseRecord `json:"records"`
	// SummaryAvailable is the server's viewSummary flag: true once the
	// purchase sources are complete and the WACC is final.
	SummaryAvailable bool         `json:"summaryAvailable"`
	Summary          *WaccSummary `json:"summary,omitempty"`
}

// MyPurchase returns the purchase records and WACC summary of a scrip.
// Endpoint: POST myPurchase/search/wacc/ {"demat", "scrip"}.
func (c *Client) MyPurchase(ctx context.Context, demat, scrip string) (*MyPurchase, error) {
	body := map[string]any{"demat": demat, "scrip": strings.ToUpper(strings.TrimSpace(scrip))}
	var out struct {
		Records     []PurchaseRecord `json:"waccUpdateResponse"`
		ViewSummary bool             `json:"viewSummary"`
		Summary     *WaccSummary     `json:"waccSummaryResponse"`
	}
	if _, err := c.do(ctx, http.MethodPost, "../myPurchase/search/wacc/", body, &out, true); err != nil {
		return nil, fmt.Errorf("my purchase: %w", err)
	}
	return &MyPurchase{Records: nonNil(out.Records), SummaryAvailable: out.ViewSummary, Summary: out.Summary}, nil
}

// PurchaseSummary returns only the WACC summary of a scrip.
// Endpoint: POST myPurchase/view/ {"demat", "scrip"}.
func (c *Client) PurchaseSummary(ctx context.Context, demat, scrip string) (*WaccSummary, error) {
	body := map[string]any{"demat": demat, "scrip": strings.ToUpper(strings.TrimSpace(scrip))}
	var out WaccSummary
	if _, err := c.do(ctx, http.MethodPost, "../myPurchase/view/", body, &out, true); err != nil {
		return nil, fmt.Errorf("purchase summary: %w", err)
	}
	return &out, nil
}

// PurchaseHistoryEntry is one line of a purchase history.
type PurchaseHistoryEntry struct {
	Demat               string         `json:"demat"`
	Scrip               string         `json:"scrip"`
	TransactionDate     string         `json:"transactionDate"`
	TransactionQuantity FlexFloat      `json:"transactionQuantity"`
	Rate                FlexFloat      `json:"rate"`
	PurchaseSource      string         `json:"purchaseSource"`
	PurchasePrice       FlexFloat      `json:"purchasePrice"`
	Remarks             string         `json:"remarks"`
	Extra               map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *PurchaseHistoryEntry) UnmarshalJSON(b []byte) error {
	type plain PurchaseHistoryEntry
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = PurchaseHistoryEntry(p)
	r.Extra = extra
	return nil
}

// PurchaseHistory is the purchase history behind one PurchaseRecord, with
// the WACC after it.
type PurchaseHistory struct {
	Entries     []PurchaseHistoryEntry `json:"entries"`
	Quantity    FlexFloat              `json:"quantity"`
	TotalAmount FlexFloat              `json:"totalAmount"`
	WACC        FlexFloat              `json:"wacc"`
	EnableCarry bool                   `json:"enableCarry"`
}

// PurchaseHistory returns the history of the purchase record id of isin.
// Endpoint: POST myPurchase/purchaseHistory/ {"demat", "id", "isin"}.
func (c *Client) PurchaseHistory(ctx context.Context, demat string, id int64, isin string) (*PurchaseHistory, error) {
	body := map[string]any{"demat": demat, "id": id, "isin": isin}
	var out struct {
		Entries     []PurchaseHistoryEntry `json:"myPurchaseHistoryList"`
		Quantity    FlexFloat              `json:"quantity"`
		TotalAmount FlexFloat              `json:"totalAmount"`
		WACC        FlexFloat              `json:"wacc"`
		EnableCarry bool                   `json:"enableCarry"`
	}
	if _, err := c.do(ctx, http.MethodPost, "../myPurchase/purchaseHistory/", body, &out, true); err != nil {
		return nil, fmt.Errorf("purchase history: %w", err)
	}
	return &PurchaseHistory{
		Entries: nonNil(out.Entries), Quantity: out.Quantity, TotalAmount: out.TotalAmount,
		WACC: out.WACC, EnableCarry: out.EnableCarry,
	}, nil
}

// PurchaseHistoryItem pairs a purchase record with its history.
type PurchaseHistoryItem struct {
	Record  PurchaseRecord   `json:"record"`
	History *PurchaseHistory `json:"history"`
}

// PurchaseHistories looks up a scrip's purchase records and returns the
// history of record id, or (id == 0) of every record that has one.
func (c *Client) PurchaseHistories(ctx context.Context, demat, scrip string, id int64) ([]PurchaseHistoryItem, error) {
	scrip = strings.ToUpper(strings.TrimSpace(scrip))
	p, err := c.MyPurchase(ctx, demat, scrip)
	if err != nil {
		return nil, err
	}
	items := []PurchaseHistoryItem{}
	for _, r := range p.Records {
		if (id != 0 && int64(r.ID) != id) || (id == 0 && !r.ViewHistory) {
			continue
		}
		d := r.Demat
		if d == "" {
			d = demat
		}
		h, err := c.PurchaseHistory(ctx, d, int64(r.ID), r.ISIN)
		if err != nil {
			return nil, err
		}
		items = append(items, PurchaseHistoryItem{Record: r, History: h})
	}
	if len(items) == 0 {
		if id != 0 {
			return nil, fmt.Errorf("no purchase record %d for %s; list record IDs with `meroshare-cli wacc %s`", id, scrip, scrip)
		}
		return nil, fmt.Errorf("no purchase history for %s", scrip)
	}
	return items, nil
}

// WaccReportEntry is the WACC of one scrip in the WACC report.
type WaccReportEntry struct {
	Scrip            string         `json:"scrip"`
	TotalQuantity    FlexFloat      `json:"totalQuantity"`
	AverageBuyRate   FlexFloat      `json:"averageBuyRate"`
	TotalCost        FlexFloat      `json:"totalCost"`
	LastModifiedDate string         `json:"lastModifiedDate"`
	Extra            map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *WaccReportEntry) UnmarshalJSON(b []byte) error {
	type plain WaccReportEntry
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = WaccReportEntry(p)
	r.Extra = extra
	return nil
}

// WaccReport is the WACC of every scrip in the demat account.
type WaccReport struct {
	Entries []WaccReportEntry `json:"entries"`
	// WaccPending is true while some scrip's purchase source is not entered.
	WaccPending bool   `json:"waccPending"`
	Message     string `json:"message,omitempty"`
}

// WaccReport returns the WACC report. Endpoint: POST myPurchase/waccReport/ {"demat"}.
func (c *Client) WaccReport(ctx context.Context, demat string) (*WaccReport, error) {
	var out struct {
		Entries     []WaccReportEntry `json:"waccReportResponse"`
		WaccPending bool              `json:"isWaccPending"`
		Message     string            `json:"message"`
	}
	if _, err := c.do(ctx, http.MethodPost, "../myPurchase/waccReport/", map[string]any{"demat": demat}, &out, true); err != nil {
		return nil, fmt.Errorf("wacc report: %w", err)
	}
	return &WaccReport{Entries: nonNil(out.Entries), WaccPending: out.WaccPending, Message: out.Message}, nil
}

// ExportWaccReport downloads the WACC report as CSV or PDF.
func (c *Client) ExportWaccReport(ctx context.Context, demat string, f ExportFormat) ([]byte, error) {
	return c.export(ctx, "../myPurchase/waccReport/", f, map[string]any{"demat": demat}, "export wacc report")
}

// WaccStatementEntry is one line of a scrip's WACC statement.
type WaccStatementEntry struct {
	Scrip          string         `json:"scrip"`
	PostDate       string         `json:"postDate"`
	Quantity       FlexFloat      `json:"quantity"`
	PurchaseSource string         `json:"purchaseSource"`
	PurchasePrice  FlexFloat      `json:"userPrice"`
	TotalCost      FlexFloat      `json:"userCost"`
	Remarks        string         `json:"remarks"`
	UpdatedDate    string         `json:"updatedDate"`
	Extra          map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *WaccStatementEntry) UnmarshalJSON(b []byte) error {
	type plain WaccStatementEntry
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = WaccStatementEntry(p)
	r.Extra = extra
	return nil
}

func waccStatementBody(demat, scrip string) map[string]any {
	return map[string]any{"demat": demat, "scrip": strings.ToUpper(strings.TrimSpace(scrip))}
}

// WaccStatement returns the "Statement of My WACC" for one scrip.
// Endpoint: POST myPurchase/waccSummaryReport/ {"demat", "scrip"}.
func (c *Client) WaccStatement(ctx context.Context, demat, scrip string) ([]WaccStatementEntry, error) {
	var out struct {
		Entries []WaccStatementEntry `json:"waccSummaryReportResponse"`
	}
	if _, err := c.do(ctx, http.MethodPost, "../myPurchase/waccSummaryReport/", waccStatementBody(demat, scrip), &out, true); err != nil {
		return nil, fmt.Errorf("wacc statement: %w", err)
	}
	return nonNil(out.Entries), nil
}

// ExportWaccStatement downloads a scrip's WACC statement as CSV or PDF.
func (c *Client) ExportWaccStatement(ctx context.Context, demat, scrip string, f ExportFormat) ([]byte, error) {
	return c.export(ctx, "../myPurchase/waccSummaryReport/", f, waccStatementBody(demat, scrip), "export wacc statement")
}

// ---------------------------------------------------------------------------
// My Holdings (myHoldings/...): holding days and short/long-term status.

// HoldingScrip is a scrip available in the My Holdings screen.
type HoldingScrip struct {
	ISIN  string `json:"isin"`
	Scrip string `json:"scrip"`
}

// HoldingScrips lists the scrips (with ISIN) available in My Holdings.
// Endpoint: GET myHoldings/wacc/ -> {"data": {"waccResponses": [...]}}.
func (c *Client) HoldingScrips(ctx context.Context) ([]HoldingScrip, error) {
	var out struct {
		Data struct {
			Scrips []HoldingScrip `json:"waccResponses"`
		} `json:"data"`
	}
	if _, err := c.do(ctx, http.MethodGet, "../myHoldings/wacc/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("holding scrips: %w", err)
	}
	return nonNil(out.Data.Scrips), nil
}

// ResolveHoldingScrip finds q (a scrip or ISIN, any case) in scrips.
func ResolveHoldingScrip(scrips []HoldingScrip, q string) (HoldingScrip, error) {
	q = strings.TrimSpace(q)
	for _, s := range scrips {
		if strings.EqualFold(s.Scrip, q) || strings.EqualFold(s.ISIN, q) {
			return s, nil
		}
	}
	return HoldingScrip{}, fmt.Errorf("%s is not in My Holdings; list scrips with `meroshare-cli holdings`", strings.ToUpper(q))
}

// HoldingReport is the My Holdings view of one scrip.
type HoldingReport struct {
	Scrip   string          `json:"scrip"`
	ISIN    string          `json:"isin"`
	Summary *HoldingSummary `json:"summary,omitempty"`
	Lots    []HoldingLot    `json:"lots,omitempty"`
}

// HoldingReport resolves scrip (or ISIN) and returns its summary and, unless
// summaryOnly, its lots.
func (c *Client) HoldingReport(ctx context.Context, demat, scrip string, summaryOnly bool) (*HoldingReport, error) {
	scrips, err := c.HoldingScrips(ctx)
	if err != nil {
		return nil, err
	}
	hs, err := ResolveHoldingScrip(scrips, scrip)
	if err != nil {
		return nil, err
	}
	rep := &HoldingReport{Scrip: hs.Scrip, ISIN: hs.ISIN}
	if rep.Summary, err = c.HoldingSummary(ctx, demat, hs.ISIN); err != nil {
		return nil, err
	}
	if !summaryOnly {
		if rep.Lots, err = c.HoldingLots(ctx, demat, hs.ISIN); err != nil {
			return nil, err
		}
	}
	return rep, nil
}

// HoldingLot is one credited lot of a scrip with its holding period.
type HoldingLot struct {
	ISIN                   string         `json:"isin"`
	Scrip                  string         `json:"scrip"`
	ScripName              string         `json:"scripName"`
	Quantity               FlexFloat      `json:"qty"`
	CreditDate             string         `json:"creditDate"`
	HoldingDays            FlexFloat      `json:"holdingDays"`
	Term                   string         `json:"stLt"`
	PurchaseSource         string         `json:"purchaseSource"`
	UserDefinedHoldingDays FlexFloat      `json:"userDefinedHoldingDays"`
	UserDefinedHoldingFlag string         `json:"userDefinedHoldingFlag"`
	ValidForMerger         string         `json:"validForMerger"`
	Remarks                string         `json:"remarks"`
	Extra                  map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *HoldingLot) UnmarshalJSON(b []byte) error {
	type plain HoldingLot
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = HoldingLot(p)
	r.Extra = extra
	return nil
}

// HoldingSummary totals one scrip's lots by short and long term.
type HoldingSummary struct {
	Scrip         string         `json:"scripName"`
	TotalQuantity FlexFloat      `json:"totalQty"`
	MergeQuantity FlexFloat      `json:"mergeQty"`
	LongTermQty   FlexFloat      `json:"userLtQty"`
	ShortTermQty  FlexFloat      `json:"userStQty"`
	UpdatedDate   string         `json:"updatedDate"`
	Extra         map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *HoldingSummary) UnmarshalJSON(b []byte) error {
	type plain HoldingSummary
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = HoldingSummary(p)
	r.Extra = extra
	return nil
}

// HoldingLots returns the lots of one ISIN.
// Endpoint: POST myHoldings/ {"demat", "isin"} -> {"data": [...]}.
func (c *Client) HoldingLots(ctx context.Context, demat, isin string) ([]HoldingLot, error) {
	var out struct {
		Data []HoldingLot `json:"data"`
	}
	if _, err := c.do(ctx, http.MethodPost, "../myHoldings/", map[string]any{"demat": demat, "isin": isin}, &out, true); err != nil {
		return nil, fmt.Errorf("holdings: %w", err)
	}
	return nonNil(out.Data), nil
}

// HoldingSummary returns the short/long-term summary of one ISIN.
// Endpoint: POST myHoldings/summary/ {"demat", "isin"} -> {"data": {...}}.
func (c *Client) HoldingSummary(ctx context.Context, demat, isin string) (*HoldingSummary, error) {
	var out struct {
		Data HoldingSummary `json:"data"`
	}
	if _, err := c.do(ctx, http.MethodPost, "../myHoldings/summary/", map[string]any{"demat": demat, "isin": isin}, &out, true); err != nil {
		return nil, fmt.Errorf("holdings summary: %w", err)
	}
	return &out.Data, nil
}

// ---------------------------------------------------------------------------
// Search-style reports: activity log, payment history, demat reversal.

// DateQuery is a page of a date-filtered report. From/To are YYYY-MM-DD.
type DateQuery struct {
	From string
	To   string
	Page int
	Size int
}

func (q DateQuery) pageSize() (int, int) {
	page, size := q.Page, q.Size
	if page <= 0 {
		page = 1
	}
	if size <= 0 {
		size = reportPageSize
	}
	return page, size
}

// ActivityLogEntry is one login/activity record.
type ActivityLogEntry struct {
	Browser        string         `json:"browserName"`
	BrowserVersion string         `json:"broswerVersion"` // sic: the server's spelling
	IPAddress      string         `json:"ipAddress"`
	RecordedDate   string         `json:"recordedDate"`
	Description    string         `json:"description"`
	Extra          map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *ActivityLogEntry) UnmarshalJSON(b []byte) error {
	type plain ActivityLogEntry
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = ActivityLogEntry(p)
	r.Extra = extra
	return nil
}

// ActivityLogPage is one page of the activity log.
type ActivityLogPage struct {
	Entries    []ActivityLogEntry `json:"entries"`
	TotalCount int                `json:"totalCount"`
}

// ActivityLog returns one page of the account's activity log (logins etc.).
// Endpoint: POST meroShare/activityLog/search/.
func (c *Client) ActivityLog(ctx context.Context, q DateQuery) (*ActivityLogPage, error) {
	dates, err := dateFilterParams("recordedDate", q.From, q.To, true)
	if err != nil {
		return nil, fmt.Errorf("activity log: %w", err)
	}
	page, size := q.pageSize()
	body := map[string]any{
		"filterFieldParams":       []map[string]string{{"key": "browserName"}},
		"page":                    page,
		"size":                    size,
		"searchRoleViewConstants": "VIEW",
		"filterDateParams":        dates,
	}
	var out searchResponse[ActivityLogEntry]
	if _, err := c.do(ctx, http.MethodPost, "activityLog/search/", body, &out, true); err != nil {
		return nil, fmt.Errorf("activity log: %w", err)
	}
	return &ActivityLogPage{Entries: nonNil(out.Object), TotalCount: out.TotalCount}, nil
}

// Payment is one payment (e.g. MeroShare / demat renewal).
type Payment struct {
	PaymentDate        string         `json:"paymentDate"`
	Partner            string         `json:"partnerName"`
	PaymentType        string         `json:"paymentType"`
	ProductID          LooseString    `json:"productId"`
	MeroShareRenewYear LooseString    `json:"meroshareRenewYear"`
	DematRenewYear     LooseString    `json:"dematRenewYear"`
	Amount             FlexFloat      `json:"paymentAmount"`
	Status             string         `json:"statusDescription"`
	Extra              map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *Payment) UnmarshalJSON(b []byte) error {
	type plain Payment
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = Payment(p)
	r.Extra = extra
	return nil
}

// PaymentPage is one page of payment history.
type PaymentPage struct {
	Payments   []Payment `json:"payments"`
	TotalCount int       `json:"totalCount"`
}

func paymentBody(q DateQuery) (map[string]any, error) {
	dates, err := dateFilterParams("recordedDate", q.From, q.To, false)
	if err != nil {
		return nil, err
	}
	page, size := q.pageSize()
	return map[string]any{
		"filterFieldParams": []map[string]string{
			{"key": "partnerName", "value": "", "alias": "Payment Partner"},
			{"key": "paymentType", "value": "", "alias": "Payment Type"},
			{"key": "PID", "value": "", "alias": "Product ID"},
			{"key": "status", "value": "", "alias": "Status"},
		},
		"page": page, "size": size,
		"filterDateParams": dates,
	}, nil
}

// PaymentHistory returns one page of payment / renewal history.
// Endpoint: POST payment/paymentHistory/search/.
func (c *Client) PaymentHistory(ctx context.Context, q DateQuery) (*PaymentPage, error) {
	body, err := paymentBody(q)
	if err != nil {
		return nil, fmt.Errorf("payment history: %w", err)
	}
	var out searchResponse[Payment]
	if _, err := c.do(ctx, http.MethodPost, "../payment/paymentHistory/search/", body, &out, true); err != nil {
		return nil, fmt.Errorf("payment history: %w", err)
	}
	return &PaymentPage{Payments: nonNil(out.Object), TotalCount: out.TotalCount}, nil
}

// ExportPaymentHistory downloads payment history as CSV (the only format the
// backend offers for it).
func (c *Client) ExportPaymentHistory(ctx context.Context, q DateQuery) ([]byte, error) {
	body, err := paymentBody(q)
	if err != nil {
		return nil, fmt.Errorf("export payment history: %w", err)
	}
	return c.export(ctx, "../meroShareView/report/paymentHistory/", FormatCSV, body, "export payment history")
}

// DematReversal is one demat reversal record.
type DematReversal struct {
	TransactionDate string         `json:"transactionDate"`
	Type            string         `json:"type"`
	ReversalCount   FlexFloat      `json:"reversalCount"`
	Description     string         `json:"description"`
	Remarks         string         `json:"remarks"`
	Extra           map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *DematReversal) UnmarshalJSON(b []byte) error {
	type plain DematReversal
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = DematReversal(p)
	r.Extra = extra
	return nil
}

// DematReversalPage is one page of demat reversals.
type DematReversalPage struct {
	Reversals  []DematReversal `json:"reversals"`
	TotalCount int             `json:"totalCount"`
}

func reversalBody(q DateQuery) (map[string]any, error) {
	dates, err := dateFilterParams("recordedDate", q.From, q.To, false)
	if err != nil {
		return nil, err
	}
	page, size := q.pageSize()
	return map[string]any{"filterFieldParams": nil, "page": page, "size": size, "filterDateParams": dates}, nil
}

// DematReversals returns one page of demat reversals.
// Endpoint: POST meroShare/dematReversal/.
func (c *Client) DematReversals(ctx context.Context, q DateQuery) (*DematReversalPage, error) {
	body, err := reversalBody(q)
	if err != nil {
		return nil, fmt.Errorf("demat reversal: %w", err)
	}
	var out searchResponse[DematReversal]
	if _, err := c.do(ctx, http.MethodPost, "dematReversal/", body, &out, true); err != nil {
		return nil, fmt.Errorf("demat reversal: %w", err)
	}
	return &DematReversalPage{Reversals: nonNil(out.Object), TotalCount: out.TotalCount}, nil
}

// ExportDematReversals downloads the demat reversal report as CSV or PDF.
func (c *Client) ExportDematReversals(ctx context.Context, q DateQuery, f ExportFormat) ([]byte, error) {
	body, err := reversalBody(q)
	if err != nil {
		return nil, fmt.Errorf("export demat reversal: %w", err)
	}
	return c.export(ctx, "../meroShareView/report/dematReversal/", f, body, "export demat reversal")
}

// ---------------------------------------------------------------------------
// Dashboard widgets (dashboard/...)

// DashboardIssue is an issue shown on the dashboard (closing soon or open).
type DashboardIssue struct {
	Scrip         string         `json:"script"`
	ShareType     string         `json:"shareTypeName"`
	DaysRemaining FlexFloat      `json:"daysRemaining"`
	Extra         map[string]any `json:"extra,omitempty"`
}

// UnmarshalJSON keeps unknown fields in Extra.
func (r *DashboardIssue) UnmarshalJSON(b []byte) error {
	type plain DashboardIssue
	var p plain
	extra, err := decodeRow(b, &p)
	if err != nil {
		return err
	}
	*r = DashboardIssue(p)
	r.Extra = extra
	return nil
}

// BroadcastMessage is a notice published by CDSC on the dashboard.
type BroadcastMessage struct {
	Message      string `json:"message"`
	ServiceGroup string `json:"serviceGroup,omitempty"`
}

// ExpiryNotice tells whether the account (or demat) is expired or expiring.
type ExpiryNotice struct {
	Expired bool   `json:"expired"`
	Message string `json:"message,omitempty"`
}

// Dashboard is the MeroShare dashboard summary.
type Dashboard struct {
	ClosingIssues []DashboardIssue   `json:"closingIssues"`
	OpenIssues    []DashboardIssue   `json:"openIssues"`
	Broadcasts    []BroadcastMessage `json:"broadcasts"`
	Expiry        *ExpiryNotice      `json:"expiry,omitempty"`
	// Errors lists widgets that could not be loaded.
	Errors []string `json:"errors,omitempty"`
}

// ClosingIssues lists issues closing soon. Endpoint: GET dashboard/companyShare/closing/.
func (c *Client) ClosingIssues(ctx context.Context) ([]DashboardIssue, error) {
	var out []DashboardIssue
	if _, err := c.do(ctx, http.MethodGet, "../dashboard/companyShare/closing/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("closing issues: %w", err)
	}
	return nonNil(out), nil
}

// DashboardOpenIssues lists open issues as shown on the dashboard.
// Endpoint: GET dashboard/companyShare/active/.
func (c *Client) DashboardOpenIssues(ctx context.Context) ([]DashboardIssue, error) {
	var out []DashboardIssue
	if _, err := c.do(ctx, http.MethodGet, "../dashboard/companyShare/active/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("open issues: %w", err)
	}
	return nonNil(out), nil
}

// BroadcastMessages returns CDSC notices. Endpoint: GET dashboard/broadcast/message/.
func (c *Client) BroadcastMessages(ctx context.Context) ([]BroadcastMessage, error) {
	var out []BroadcastMessage
	if _, err := c.do(ctx, http.MethodGet, "../dashboard/broadcast/message/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("broadcast messages: %w", err)
	}
	return nonNil(out), nil
}

// ExpiryMessage returns the account expiry notice. Endpoint: GET dashboard/expiry/message/.
func (c *Client) ExpiryMessage(ctx context.Context) (*ExpiryNotice, error) {
	var out ExpiryNotice
	if _, err := c.do(ctx, http.MethodGet, "../dashboard/expiry/message/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("expiry message: %w", err)
	}
	return &out, nil
}

// Dashboard fetches every dashboard widget. It fails only if all of them
// fail or the session is invalid; otherwise missing widgets are left empty.
func (c *Client) Dashboard(ctx context.Context) (*Dashboard, error) {
	d := &Dashboard{ClosingIssues: []DashboardIssue{}, OpenIssues: []DashboardIssue{}, Broadcasts: []BroadcastMessage{}}
	var errs []error
	keep := func(err error) bool {
		if err != nil {
			errs = append(errs, err)
			return false
		}
		return true
	}
	if v, err := c.ClosingIssues(ctx); keep(err) {
		d.ClosingIssues = v
	}
	if v, err := c.DashboardOpenIssues(ctx); keep(err) {
		d.OpenIssues = v
	}
	if v, err := c.BroadcastMessages(ctx); keep(err) {
		d.Broadcasts = v
	}
	if v, err := c.ExpiryMessage(ctx); keep(err) {
		d.Expiry = v
	}
	for _, err := range errs {
		if errors.Is(err, ErrUnauthorized) || ctx.Err() != nil {
			return nil, fmt.Errorf("dashboard: %w", err)
		}
	}
	if len(errs) == 4 {
		return nil, fmt.Errorf("dashboard: %w", errors.Join(errs...))
	}
	for _, err := range errs {
		d.Errors = append(d.Errors, err.Error())
	}
	return d, nil
}
