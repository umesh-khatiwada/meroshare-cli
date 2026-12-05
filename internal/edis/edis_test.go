package edis

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"meroshare-cli/internal/edis/edisfake"
	"meroshare-cli/internal/meroshare"
)

func setup(t *testing.T) (*meroshare.Client, *edisfake.Server) {
	t.Helper()
	f := edisfake.New(t)
	c := meroshare.New(f.BaseURL())
	c.Token = edisfake.Token
	return c, f
}

func TestPrepareAndSubmit(t *testing.T) {
	c, f := setup(t)
	ctx := context.Background()
	p, err := Prepare(ctx, c, Options{SettlementIDs: []string{"1201000000000001"}})
	if err != nil {
		t.Fatal(err)
	}
	if f.TransferCalls != 0 {
		t.Fatal("prepare must not transfer")
	}
	if len(p.Settlements) != 1 || len(p.Settlements[0].Contracts) != 2 || p.TotalQuantity != 15 || p.ConfirmCode != "EXAMPLE" || p.Disclaimer != "Test disclaimer." {
		t.Fatalf("preview = %+v", p)
	}
	k := p.Settlements[0].Contracts[0]
	if k.BrokerCMID != "99" || k.Rate != 500.5 || k.LTQuantity != 10 || k.Scrip != "EXAMPLE" {
		t.Fatalf("contract = %+v", k)
	}

	out, err := Submit(ctx, c, p)
	if err != nil || out.Status != StatusTransferred || len(out.Settlements) != 1 {
		t.Fatalf("outcome = %+v, %v", out, err)
	}
	if f.TransferCalls != 1 {
		t.Fatalf("transfer calls = %d, want exactly 1", f.TransferCalls)
	}
	// The settlement is no longer pending: a second submit of the same
	// preview sends nothing.
	if _, err := Submit(ctx, c, p); err == nil || !strings.Contains(err.Error(), "no longer pending") {
		t.Fatalf("resubmit err = %v", err)
	}
	if f.TransferCalls != 1 {
		t.Fatalf("transfer calls = %d after resubmit", f.TransferCalls)
	}
}

func TestSubmitOutcomes(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		want   string
	}{
		"rejected":    {http.StatusBadRequest, StatusRejected},
		"server 5xx":  {http.StatusInternalServerError, StatusUnknown},
		"bad gateway": {http.StatusBadGateway, StatusUnknown},
		"timeout 408": {http.StatusRequestTimeout, StatusUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := setup(t)
			p, err := Prepare(context.Background(), c, Options{All: true})
			if err != nil {
				t.Fatal(err)
			}
			f.Set(func(s *edisfake.Server) { s.TransferStatus = tc.status })
			out, err := Submit(context.Background(), c, p)
			if err != nil || out.Status != tc.want {
				t.Fatalf("outcome = %+v, %v", out, err)
			}
			if f.TransferCalls != 1 {
				t.Fatalf("transfer calls = %d, never retried means 1", f.TransferCalls)
			}
			if tc.want == StatusUnknown && !strings.Contains(out.Message, "edis report") {
				t.Fatalf("unknown must point to the report: %s", out.Message)
			}
		})
	}
}

func TestSubmitStopsAfterFailure(t *testing.T) {
	c, f := setup(t)
	f.Set(func(s *edisfake.Server) {
		s.Pending["1201000000000002"] = "2026-12-04"
		k := map[string]any{"id": 21, "contractNumber": "C-3", "quantity": 2, "transferQuantity": 2,
			"obligation": map[string]any{"settleId": "1201000000000002", "scriptCode": "OTHER"}}
		s.Contracts["1201000000000002"] = []map[string]any{k}
	})
	p, err := Prepare(context.Background(), c, Options{SettlementIDs: []string{"1201000000000001", "1201000000000002"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.ConfirmCode != "TRANSFER" || len(p.Scrips) != 2 {
		t.Fatalf("multi-scrip preview = %+v", p)
	}
	f.Set(func(s *edisfake.Server) { s.TransferStatus = http.StatusServiceUnavailable })
	out, err := Submit(context.Background(), c, p)
	if err != nil || out.Status != StatusUnknown || out.Settlements[1].Status != StatusNotSent {
		t.Fatalf("outcome = %+v, %v", out, err)
	}
	if f.TransferCalls != 1 {
		t.Fatalf("transfer calls = %d", f.TransferCalls)
	}
}

func TestPrepareRefusals(t *testing.T) {
	c, f := setup(t)
	ctx := context.Background()
	if _, err := Prepare(ctx, c, Options{}); err == nil {
		t.Fatal("no selection must fail")
	}
	if _, err := Prepare(ctx, c, Options{SettlementIDs: []string{"999"}}); err == nil || !strings.Contains(err.Error(), "not pending") {
		t.Fatalf("unknown id: %v", err)
	}
	f.Set(func(s *edisfake.Server) { s.WACCBlocked = true })
	if _, err := Prepare(ctx, c, Options{All: true}); err == nil || !strings.Contains(err.Error(), "update WACC") {
		t.Fatalf("blocked: %v", err)
	}
	f.Set(func(s *edisfake.Server) { s.WACCBlocked = false; s.Pending = map[string]string{} })
	if _, err := Prepare(ctx, c, Options{All: true}); err == nil || !strings.Contains(err.Error(), "no settlements") {
		t.Fatalf("none pending: %v", err)
	}
	if len(f.CheckBodies) != 0 || f.TransferCalls != 0 {
		t.Fatal("refused prepare must not check or transfer")
	}
	if _, err := Submit(ctx, c, &Preview{}); err == nil {
		t.Fatal("zero preview must fail")
	}
}

func TestCheck(t *testing.T) {
	c, f := setup(t)
	res, err := Check(context.Background(), c)
	if err != nil || !res.Allowed || res.PendingCount != 1 || !res.PoolChecked || res.PoolAccount {
		t.Fatalf("check = %+v, %v", res, err)
	}
	f.Set(func(s *edisfake.Server) { s.WACCBlocked = true })
	res, err = Check(context.Background(), c)
	if err != nil || res.Allowed || !strings.Contains(res.Reason, "WACC") {
		t.Fatalf("blocked check = %+v, %v", res, err)
	}
	c.Token = "expired"
	if _, err := Check(context.Background(), c); err == nil {
		t.Fatal("expired session must fail")
	}
}

func TestNoDeliveryUsesFullBOID(t *testing.T) {
	c, f := setup(t)
	if _, err := NoDelivery(context.Background(), c, meroshare.NoDeliveryQuery{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(f.NodelBodies[0]), `"boid":"1301010000000001"`) {
		t.Fatalf("body = %s", f.NodelBodies[0])
	}
	if got := FullBOID(&meroshare.OwnDetail{Demat: "D"}); got != "D" {
		t.Fatalf("fallback = %s", got)
	}
}
