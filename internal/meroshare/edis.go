package meroshare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// EDIS (electronic delivery instruction slip) endpoints live under the API
// root (…/api/EDIS/), not under …/api/meroShare/, hence the "../" prefix.
const edisRoot = "../EDIS/"

// edisStr decodes a JSON string, number or null into a string, because the
// backend is not consistent about ids and dates.
type edisStr string

func (s *edisStr) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*s = ""
		return nil
	}
	if b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = edisStr(v)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("expected string or number, got %s", b)
	}
	*s = edisStr(n.String())
	return nil
}

// edisNum decodes a JSON number, numeric string or null into a float64.
type edisNum float64

func (f *edisNum) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" || string(b) == `""` {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return fmt.Errorf("expected number, got %q", v)
		}
		*f = edisNum(n)
		return nil
	}
	var n float64
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = edisNum(n)
	return nil
}

// EDISSettlement is one settlement with sell trades waiting for an EDIS
// transfer (the "Settlement List" in My EDIS).
type EDISSettlement struct {
	SettlementID   edisStr `json:"settlementId"`
	SettlementDate edisStr `json:"settlementDate"`
}

// EDISObligation is the clearing obligation behind a sell contract.
type EDISObligation struct {
	SettleID    edisStr `json:"settleId"`
	SettleDate  edisStr `json:"settleDate"`
	TradeDate   edisStr `json:"tradeDate"`
	ScriptCode  string  `json:"scriptCode"`
	ISIN        string  `json:"isin"`
	PoolAccount string  `json:"poolAccount"`
	SellClient  string  `json:"sellClient"`
	SellCmID    edisStr `json:"sellCmId"`
	ClientBOID  edisStr `json:"clientBoid"`
	WACC        edisNum `json:"wacc"`
}

// EDISContract is one sell trade (contract) in a settlement. Raw keeps the
// exact object the server sent, because the transfer endpoints expect it back
// unchanged (plus the selection flag).
type EDISContract struct {
	ID               edisStr        `json:"id"`
	ContractNumber   edisStr        `json:"contractNumber"`
	Quantity         edisNum        `json:"quantity"`
	TransferQuantity edisNum        `json:"transferQuantity"`
	Rate             edisNum        `json:"rate"`
	LTQty            edisNum        `json:"ltQty"`
	STQty            edisNum        `json:"stQty"`
	MergerQty        edisNum        `json:"mergerQty"`
	Obligation       EDISObligation `json:"obligation"`

	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the typed fields and keeps the raw object.
func (c *EDISContract) UnmarshalJSON(b []byte) error {
	type plain EDISContract
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*c = EDISContract(p)
	c.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// selected returns the contract's raw object with isEdit=true (the web app's
// checkbox) and transferQuantity defaulting to the trade quantity.
func (c EDISContract) selected() (map[string]any, error) {
	m := map[string]any{}
	if len(c.Raw) > 0 {
		d := json.NewDecoder(bytes.NewReader(c.Raw))
		d.UseNumber()
		if err := d.Decode(&m); err != nil {
			return nil, fmt.Errorf("contract %s: %w", c.ContractNumber, err)
		}
	}
	m["isEdit"] = true
	if v, ok := m["transferQuantity"]; !ok || v == nil || v == "" {
		m["transferQuantity"] = float64(c.Quantity)
	}
	return m, nil
}

// EDISStatus is one request status usable as a report filter.
type EDISStatus struct {
	ID          edisStr `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
}

// EDISRequest is a row of the EDIS transfer request report.
type EDISRequest struct {
	Contract struct {
		ContractNumber edisStr        `json:"contractNumber"`
		Obligation     EDISObligation `json:"obligation"`
	} `json:"contract"`
	Quantity      edisNum `json:"quantity"`
	LTQty         edisNum `json:"ltQty"`
	STQty         edisNum `json:"stQty"`
	MergerQty     edisNum `json:"mergerQty"`
	WACC          edisNum `json:"wacc"`
	CNSWACC       edisNum `json:"cnsWacc"`
	RequestedDate edisStr `json:"requestedDate"`
	RequestStatus struct {
		Name string `json:"name"`
	} `json:"requestStatus"`
	TransactionStatus struct {
		Description string `json:"description"`
	} `json:"eDISTransactionStatusDto"`
}

// EDISReport is a page of the transfer request report.
type EDISReport struct {
	Requests   []EDISRequest `json:"requests"`
	TotalCount int           `json:"totalCount"`
}

// EDISReportQuery filters the transfer request report. Dates are YYYY-MM-DD.
type EDISReportQuery struct {
	Status       string // request status name, see EDISStatuses
	SettlementID string
	Scrip        string
	SettleFrom   string
	SettleTo     string
	RequestFrom  string
	RequestTo    string
	Migrated     bool // search requests migrated from the old system
	Page, Size   int
}

// NoDeliveryTrade is a sell trade marked "no delivery" (nodel).
type NoDeliveryTrade struct {
	ClientBOID     edisStr `json:"clientBoid"`
	ClientName     string  `json:"clientName"`
	ContractNo     edisStr `json:"contractNo"`
	ISIN           string  `json:"isin"`
	ScriptCode     string  `json:"scriptCode"`
	Quantity       edisNum `json:"quantity"`
	SellCmID       edisStr `json:"sellCmId"`
	PoolAccount    string  `json:"poolAccount"`
	TradeDate      edisStr `json:"tradeDate"`
	NodelStartDate edisStr `json:"nodelStartDate"`
	NodelEndDate   edisStr `json:"nodelEndDate"`
}

// NoDeliveryQuery filters no-delivery trades. BOID is the 16-digit BOID.
type NoDeliveryQuery struct {
	BOID      string `json:"boid"`
	Scrip     string `json:"script,omitempty"`
	TradeFrom string `json:"tradeFromDate,omitempty"`
	TradeTo   string `json:"tradeToDate,omitempty"`
	NodelFrom string `json:"nodelFromDate,omitempty"`
	NodelTo   string `json:"nodelToDate,omitempty"`
	Page      int    `json:"page"`
	Size      int    `json:"size"`
}

// NoDeliveryPage is a page of no-delivery trades.
type NoDeliveryPage struct {
	Trades     []NoDeliveryTrade `json:"trades"`
	TotalCount int               `json:"totalCount"`
}

// EDISTransferResult is the server's reply to a transfer.
type EDISTransferResult struct {
	Message string `json:"message"`
}

// EDISPending lists settlements with sell trades awaiting transfer for demat.
func (c *Client) EDISPending(ctx context.Context, demat string) ([]EDISSettlement, error) {
	var out []EDISSettlement
	if _, err := c.do(ctx, http.MethodPost, edisRoot+"transfer/active/", map[string]string{"demat": demat}, &out, true); err != nil {
		return nil, fmt.Errorf("list pending EDIS settlements: %w", err)
	}
	return nonNil(out), nil
}

// EDISSettlementDetail lists the sell contracts of one settlement.
func (c *Client) EDISSettlementDetail(ctx context.Context, settlementID string) ([]EDISContract, error) {
	if strings.TrimSpace(settlementID) == "" {
		return nil, errors.New("settlement id is required")
	}
	var out []EDISContract
	if _, err := c.do(ctx, http.MethodGet, edisRoot+"transfer/detail/"+url.PathEscape(settlementID), nil, &out, true); err != nil {
		return nil, fmt.Errorf("settlement %s detail: %w", settlementID, err)
	}
	return nonNil(out), nil
}

// EDISCheckTransfer validates the selected contracts without transferring
// and returns them as the server wants them sent to EDISTransfer (with the
// long-term / short-term / merger split filled in).
func (c *Client) EDISCheckTransfer(ctx context.Context, contracts []EDISContract) ([]EDISContract, error) {
	if len(contracts) == 0 {
		return nil, errors.New("no contracts selected")
	}
	body := make([]map[string]any, 0, len(contracts))
	for _, k := range contracts {
		m, err := k.selected()
		if err != nil {
			return nil, err
		}
		body = append(body, m)
	}
	var out []EDISContract
	if _, err := c.do(ctx, http.MethodPost, edisRoot+"transfer/check/", body, &out, true); err != nil {
		return nil, fmt.Errorf("check EDIS transfer: %w", err)
	}
	if len(out) == 0 {
		return nil, errors.New("check EDIS transfer: server returned no contracts")
	}
	return out, nil
}

// EDISTransfer transfers checked contracts to the broker's pool account. It
// sends exactly one request and never retries; checked must come from
// EDISCheckTransfer and is sent back exactly as received.
func (c *Client) EDISTransfer(ctx context.Context, checked []EDISContract) (*EDISTransferResult, error) {
	if len(checked) == 0 {
		return nil, errors.New("no contracts to transfer")
	}
	body := make([]json.RawMessage, len(checked))
	for i, k := range checked {
		if len(k.Raw) == 0 {
			return nil, errors.New("contract was not returned by the transfer check; check again")
		}
		body[i] = k.Raw
	}
	var out EDISTransferResult
	if _, err := c.do(ctx, http.MethodPost, edisRoot+"transfer/", body, &out, true); err != nil {
		return nil, fmt.Errorf("EDIS transfer: %w", err)
	}
	return &out, nil
}

// EDISWACCCheck reports whether EDIS is allowed: the server blocks EDIS until
// purchase source / WACC is updated for holdings. A non-nil *APIError means
// blocked, with the server's reason in its Message.
func (c *Client) EDISWACCCheck(ctx context.Context) error {
	if _, err := c.do(ctx, http.MethodGet, edisRoot+"check/", nil, nil, true); err != nil {
		return fmt.Errorf("EDIS WACC check: %w", err)
	}
	return nil
}

// EDISIsPoolAccount reports whether the logged-in account is a broker pool account.
func (c *Client) EDISIsPoolAccount(ctx context.Context) (bool, error) {
	var out bool
	if _, err := c.do(ctx, http.MethodGet, edisRoot+"accountType/check/", nil, &out, true); err != nil {
		return false, fmt.Errorf("EDIS pool account check: %w", err)
	}
	return out, nil
}

// EDISDisclaimer returns the disclaimer text shown before an EDIS transfer.
func (c *Client) EDISDisclaimer(ctx context.Context) (string, error) {
	var out struct {
		FieldValue string `json:"fieldValue"`
	}
	if _, err := c.do(ctx, http.MethodGet, edisRoot+"disclaimer/", nil, &out, true); err != nil {
		return "", fmt.Errorf("EDIS disclaimer: %w", err)
	}
	return out.FieldValue, nil
}

// EDISStatuses lists the request statuses used by the report.
func (c *Client) EDISStatuses(ctx context.Context) ([]EDISStatus, error) {
	var out []EDISStatus
	if _, err := c.do(ctx, http.MethodGet, edisRoot+"statusName/", nil, &out, true); err != nil {
		return nil, fmt.Errorf("EDIS statuses: %w", err)
	}
	return nonNil(out), nil
}

// EDISReport searches transfer requests.
func (c *Client) EDISReport(ctx context.Context, q EDISReportQuery) (*EDISReport, error) {
	body, err := edisReportBody(q)
	if err != nil {
		return nil, err
	}
	path := edisRoot + "report/search/"
	if q.Migrated {
		path = edisRoot + "migrated/report/search/"
	}
	var res searchResponse[EDISRequest]
	if _, err := c.do(ctx, http.MethodPost, path, body, &res, true); err != nil {
		return nil, fmt.Errorf("EDIS report: %w", err)
	}
	return &EDISReport{Requests: nonNil(res.Object), TotalCount: res.TotalCount}, nil
}

// EDISNoDelivery searches no-delivery trades.
func (c *Client) EDISNoDelivery(ctx context.Context, q NoDeliveryQuery) (*NoDeliveryPage, error) {
	if strings.TrimSpace(q.BOID) == "" {
		return nil, errors.New("BOID is required")
	}
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.Size <= 0 {
		q.Size = 200
	}
	var res searchResponse[NoDeliveryTrade]
	if _, err := c.do(ctx, http.MethodPost, edisRoot+"nodel/", q, &res, true); err != nil {
		return nil, fmt.Errorf("no-delivery trades: %w", err)
	}
	return &NoDeliveryPage{Trades: nonNil(res.Object), TotalCount: res.TotalCount}, nil
}

type edisFilter struct {
	Key       string  `json:"key"`
	Value     *string `json:"value,omitempty"`
	Alias     string  `json:"alias"`
	Condition string  `json:"condition,omitempty"`
}

type edisDateFilter struct {
	Key       string `json:"key"`
	Condition string `json:"condition"`
	Alias     string `json:"alias"`
	Value     string `json:"value"`
}

// edisReportBody builds the search body the web app sends for the report.
func edisReportBody(q EDISReportQuery) (map[string]any, error) {
	opt := func(s string) *string {
		if s = strings.TrimSpace(s); s == "" {
			return nil
		}
		return &s
	}
	status := strings.TrimSpace(q.Status)
	filters := []edisFilter{
		{Key: "requestStatus.name", Value: &status, Alias: "Status"},
		{Key: "contractObligationMap.obligation.settleId", Value: opt(q.SettlementID), Alias: "Settlement Id"},
		{Key: "contractObligationMap.obligation.scriptCode", Value: opt(strings.ToUpper(q.Scrip)), Alias: "Scrip"},
		{Key: "contractObligationMap.obligation.sellCmId", Alias: "CM ID", Condition: "="},
	}
	var dates []edisDateFilter
	for _, r := range []struct{ key, from, to string }{
		{"contractObligationMap.obligation.settleDate", q.SettleFrom, q.SettleTo},
		{"requestedDate", q.RequestFrom, q.RequestTo},
	} {
		from, to, err := edisDateRange(r.from, r.to)
		if err != nil {
			return nil, err
		}
		dates = append(dates, edisDateFilter{Key: r.key, Value: from}, edisDateFilter{Key: r.key, Value: to})
	}
	page, size := q.Page, q.Size
	if page <= 0 {
		page = 1
	}
	if size <= 0 {
		size = 200
	}
	return map[string]any{
		"filterFieldParams":       filters,
		"page":                    page,
		"size":                    size,
		"searchRoleViewConstants": "VIEW",
		"filterDateParams":        dates,
	}, nil
}

// edisDateRange mirrors the web app's date filter: both dates give
// "BETWEEN 'from' AND 'to'" on the first param; one date gives that whole day.
func edisDateRange(from, to string) (string, string, error) {
	parse := func(s string) (time.Time, bool, error) {
		s = strings.TrimSpace(s)
		if s == "" {
			return time.Time{}, false, nil
		}
		t, err := time.Parse("2006-01-02", s)
		if err != nil {
			return time.Time{}, false, fmt.Errorf("date %q must be YYYY-MM-DD", s)
		}
		return t, true, nil
	}
	day := func(t time.Time) string {
		return fmt.Sprintf("BETWEEN '%s' AND '%s:23-59-59'", t.Format("2006-01-02"), t.Format("2006-01-02"))
	}
	f, fok, err := parse(from)
	if err != nil {
		return "", "", err
	}
	t, tok, err := parse(to)
	if err != nil {
		return "", "", err
	}
	switch {
	case fok && tok:
		if t.Before(f) {
			return "", "", fmt.Errorf("date range %s to %s is reversed", from, to)
		}
		return fmt.Sprintf("BETWEEN '%s' AND '%s'", f.Format("2006-01-02"), t.Format("2006-01-02")), "", nil
	case fok:
		return day(f), "", nil
	case tok:
		return "", day(t), nil
	}
	return "", "", nil
}
