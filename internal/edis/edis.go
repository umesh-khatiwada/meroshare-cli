// Package edis holds the EDIS share-transfer workflow shared by the CLI and
// the MCP server: find the pending settlements, check the transfer with the
// server, and send each settlement's transfer exactly once.
//
// An EDIS transfer moves sold shares from the user's demat account to the
// broker's pool account for settlement. It cannot be undone.
package edis

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"meroshare-cli/internal/meroshare"
)

// Options selects what to transfer.
type Options struct {
	SettlementIDs []string // settlements to transfer; ignored when All is set
	All           bool     // every pending settlement
}

// Contract is one sell trade in a transfer preview.
type Contract struct {
	ContractNumber   string  `json:"contractNumber"`
	Scrip            string  `json:"scrip"`
	ISIN             string  `json:"isin"`
	TradeDate        string  `json:"tradeDate"`
	SettleDate       string  `json:"settleDate"`
	Quantity         float64 `json:"quantity"`
	TransferQuantity float64 `json:"transferQuantity"`
	Rate             float64 `json:"rate,omitempty"`
	LTQuantity       float64 `json:"ltQuantity"`
	STQuantity       float64 `json:"stQuantity"`
	MergerQuantity   float64 `json:"mergerQuantity"`
	WACC             float64 `json:"wacc"`
	BrokerCMID       string  `json:"brokerCmId"`
	PoolAccount      string  `json:"poolAccount"`
	ClientCode       string  `json:"clientCode"`
}

// Settlement is one settlement in a transfer preview.
type Settlement struct {
	SettlementID   string     `json:"settlementId"`
	SettlementDate string     `json:"settlementDate"`
	Contracts      []Contract `json:"contracts"`

	checked []meroshare.EDISContract
}

// Preview describes a transfer before it is sent. ConfirmCode is what the
// user types to confirm: the scrip when only one scrip is involved,
// otherwise "TRANSFER".
type Preview struct {
	Settlements   []Settlement `json:"settlements"`
	Scrips        []string     `json:"scrips"`
	TotalQuantity float64      `json:"totalQuantity"`
	ConfirmCode   string       `json:"confirmCode"`
	Disclaimer    string       `json:"disclaimer,omitempty"`

	demat string
}

// Statuses of a settlement transfer and of the whole Outcome.
const (
	StatusTransferred = "transferred"
	StatusRejected    = "rejected"
	StatusUnknown     = "unknown"
	StatusNotSent     = "not_sent"
	StatusPartial     = "partial"
)

// SettlementOutcome is the result for one settlement.
type SettlementOutcome struct {
	SettlementID string `json:"settlementId"`
	Status       string `json:"status"`
	Message      string `json:"message"`
}

// Outcome is the result of Submit. Status is StatusTransferred only when
// every settlement was transferred, StatusUnknown if any outcome is unknown.
type Outcome struct {
	Status      string              `json:"status"`
	Message     string              `json:"message"`
	Settlements []SettlementOutcome `json:"settlements"`
}

// CheckResult reports whether EDIS is currently possible for the account.
type CheckResult struct {
	Allowed      bool   `json:"allowed"`
	Reason       string `json:"reason,omitempty"`
	PoolAccount  bool   `json:"poolAccount"`
	PoolChecked  bool   `json:"poolAccountChecked"`
	PendingCount int    `json:"pendingSettlements"`
}

// Check runs the WACC/purchase-source check and the pool-account check, and
// counts pending settlements when EDIS is allowed. It changes nothing.
func Check(ctx context.Context, c *meroshare.Client) (*CheckResult, error) {
	out := &CheckResult{Allowed: true}
	if err := c.EDISWACCCheck(ctx); err != nil {
		reason, blocked := blockedReason(err)
		if !blocked {
			return nil, err
		}
		out.Allowed, out.Reason = false, reason
	}
	if pool, err := c.EDISIsPoolAccount(ctx); err == nil {
		out.PoolAccount, out.PoolChecked = pool, true
	} else if errors.Is(err, meroshare.ErrUnauthorized) {
		return nil, err
	}
	if out.Allowed {
		me, err := c.OwnDetail(ctx)
		if err != nil {
			return nil, err
		}
		pending, err := c.EDISPending(ctx, me.Demat)
		if err != nil {
			return nil, err
		}
		out.PendingCount = len(pending)
	}
	return out, nil
}

// blockedReason tells a "WACC not updated" refusal (an API error other than
// 401) apart from transport failures.
func blockedReason(err error) (string, bool) {
	var apiErr *meroshare.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode >= 500 {
		return "", false
	}
	if apiErr.Message != "" {
		return apiErr.Message, true
	}
	return "EDIS is blocked until WACC and purchase source are updated for your holdings (My Purchase Source in MeroShare)", true
}

// Prepare resolves the settlements, fetches their contracts and runs the
// server's transfer check. It transfers nothing.
func Prepare(ctx context.Context, c *meroshare.Client, o Options) (*Preview, error) {
	if !o.All && len(o.SettlementIDs) == 0 {
		return nil, errors.New("give one or more settlement ids, or all")
	}
	if err := c.EDISWACCCheck(ctx); err != nil {
		if reason, blocked := blockedReason(err); blocked {
			return nil, fmt.Errorf("EDIS is not available: %s", reason)
		}
		return nil, err
	}
	me, err := c.OwnDetail(ctx)
	if err != nil {
		return nil, err
	}
	if me.Demat == "" {
		return nil, errors.New("profile has no demat; cannot transfer")
	}
	pending, err := c.EDISPending(ctx, me.Demat)
	if err != nil {
		return nil, err
	}
	chosen, err := pick(pending, o)
	if err != nil {
		return nil, err
	}

	p := &Preview{demat: me.Demat}
	scrips := map[string]bool{}
	for _, s := range chosen {
		id := string(s.SettlementID)
		contracts, err := c.EDISSettlementDetail(ctx, id)
		if err != nil {
			return nil, err
		}
		if len(contracts) == 0 {
			return nil, fmt.Errorf("settlement %s has no trades to transfer", id)
		}
		checked, err := c.EDISCheckTransfer(ctx, contracts)
		if err != nil {
			return nil, fmt.Errorf("settlement %s: %w", id, err)
		}
		st := Settlement{SettlementID: id, SettlementDate: string(s.SettlementDate), checked: checked}
		for _, k := range checked {
			ct := toContract(k)
			st.Contracts = append(st.Contracts, ct)
			p.TotalQuantity += ct.TransferQuantity
			if ct.Scrip != "" {
				scrips[strings.ToUpper(ct.Scrip)] = true
			}
		}
		p.Settlements = append(p.Settlements, st)
	}
	for s := range scrips {
		p.Scrips = append(p.Scrips, s)
	}
	sort.Strings(p.Scrips)
	p.ConfirmCode = "TRANSFER"
	if len(p.Scrips) == 1 {
		p.ConfirmCode = p.Scrips[0]
	}
	// The disclaimer is informative; a failure to fetch it does not block.
	if d, err := c.EDISDisclaimer(ctx); err == nil {
		p.Disclaimer = strings.TrimSpace(d)
	}
	return p, nil
}

func pick(pending []meroshare.EDISSettlement, o Options) ([]meroshare.EDISSettlement, error) {
	if len(pending) == 0 {
		return nil, errors.New("no settlements are pending EDIS transfer")
	}
	if o.All {
		return pending, nil
	}
	byID := map[string]meroshare.EDISSettlement{}
	for _, s := range pending {
		byID[string(s.SettlementID)] = s
	}
	var out []meroshare.EDISSettlement
	seen := map[string]bool{}
	for _, raw := range o.SettlementIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		s, ok := byID[id]
		if !ok {
			ids := make([]string, len(pending))
			for i, p := range pending {
				ids[i] = string(p.SettlementID)
			}
			return nil, fmt.Errorf("settlement %s is not pending EDIS transfer; pending: %s", id, strings.Join(ids, ", "))
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errors.New("no settlement ids given")
	}
	return out, nil
}

func toContract(k meroshare.EDISContract) Contract {
	q := float64(k.TransferQuantity)
	if q == 0 {
		q = float64(k.Quantity)
	}
	return Contract{
		ContractNumber:   string(k.ContractNumber),
		Scrip:            k.Obligation.ScriptCode,
		ISIN:             k.Obligation.ISIN,
		TradeDate:        string(k.Obligation.TradeDate),
		SettleDate:       string(k.Obligation.SettleDate),
		Quantity:         float64(k.Quantity),
		TransferQuantity: q,
		Rate:             float64(k.Rate),
		LTQuantity:       float64(k.LTQty),
		STQuantity:       float64(k.STQty),
		MergerQuantity:   float64(k.MergerQty),
		WACC:             float64(k.Obligation.WACC),
		BrokerCMID:       string(k.Obligation.SellCmID),
		PoolAccount:      k.Obligation.PoolAccount,
		ClientCode:       k.Obligation.SellClient,
	}
}

// Submit sends one transfer request per settlement, in order, each exactly
// once and never retried. Right before sending it re-checks that the
// settlements are still pending. After a rejection or an unknown result the
// remaining settlements are not sent.
func Submit(ctx context.Context, c *meroshare.Client, p *Preview) (*Outcome, error) {
	if p == nil || p.demat == "" || len(p.Settlements) == 0 {
		return nil, errors.New("invalid preview; prepare the transfer again")
	}
	pending, err := c.EDISPending(ctx, p.demat)
	if err != nil {
		return nil, fmt.Errorf("could not confirm the settlements are still pending; nothing was transferred: %w", err)
	}
	still := map[string]bool{}
	for _, s := range pending {
		still[string(s.SettlementID)] = true
	}
	for _, s := range p.Settlements {
		if !still[s.SettlementID] {
			return nil, fmt.Errorf("settlement %s is no longer pending (already transferred?); nothing was transferred; see `meroshare-cli edis report`", s.SettlementID)
		}
	}

	out := &Outcome{}
	stop := false
	for _, s := range p.Settlements {
		if stop {
			out.Settlements = append(out.Settlements, SettlementOutcome{SettlementID: s.SettlementID, Status: StatusNotSent, Message: "Not sent because an earlier settlement did not succeed."})
			continue
		}
		so := submitOne(ctx, c, s)
		out.Settlements = append(out.Settlements, so)
		if so.Status != StatusTransferred {
			stop = true
		}
	}
	summarize(out)
	return out, nil
}

func submitOne(ctx context.Context, c *meroshare.Client, s Settlement) SettlementOutcome {
	so := SettlementOutcome{SettlementID: s.SettlementID}
	res, err := c.EDISTransfer(ctx, s.checked)
	if err == nil {
		so.Status = StatusTransferred
		so.Message = strings.TrimSpace(res.Message)
		if so.Message == "" {
			so.Message = "Transfer request submitted."
		}
		return so
	}
	var apiErr *meroshare.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 && apiErr.StatusCode != http.StatusRequestTimeout {
		so.Status = StatusRejected
		so.Message = "Rejected: " + apiErr.Error()
		return so
	}
	so.Status = StatusUnknown
	so.Message = fmt.Sprintf("Result unknown (%v). Do NOT transfer again; check `meroshare-cli edis report` in a few minutes.", err)
	return so
}

func summarize(o *Outcome) {
	n := map[string]int{}
	for _, s := range o.Settlements {
		n[s.Status]++
	}
	total := len(o.Settlements)
	switch {
	case n[StatusUnknown] > 0:
		o.Status = StatusUnknown
		o.Message = "At least one transfer has an unknown result. Do NOT transfer again; check `meroshare-cli edis report` in a few minutes."
	case n[StatusTransferred] == total:
		o.Status = StatusTransferred
		o.Message = fmt.Sprintf("Transferred %d settlement(s).", total)
	case n[StatusTransferred] == 0:
		o.Status = StatusRejected
		o.Message = "Nothing was transferred."
	default:
		o.Status = StatusPartial
		o.Message = fmt.Sprintf("Transferred %d of %d settlement(s); see per-settlement results.", n[StatusTransferred], total)
	}
}

// NoDelivery lists no-delivery trades for the logged-in user, building the
// 16-digit BOID the same way the web app does.
func NoDelivery(ctx context.Context, c *meroshare.Client, q meroshare.NoDeliveryQuery) (*meroshare.NoDeliveryPage, error) {
	me, err := c.OwnDetail(ctx)
	if err != nil {
		return nil, err
	}
	q.BOID = FullBOID(me)
	return c.EDISNoDelivery(ctx, q)
}

// FullBOID returns "130" + client code (5 digits) + BOID (8 digits), falling
// back to the demat number when the parts are missing.
func FullBOID(me *meroshare.OwnDetail) string {
	if me.ClientCode == "" || me.BOID == "" {
		return me.Demat
	}
	return "130" + padLeft(me.ClientCode, 5) + padLeft(me.BOID, 8)
}

func padLeft(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}
