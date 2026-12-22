package route

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
	"github.com/Wayfare-labs/wayfare/refrate"
)

func feeHorizon(t *testing.T, feeStats bool) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var feeCalls, conversions atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/fee_stats") {
			feeCalls.Add(1)
			if !feeStats {
				http.Error(w, "not recorded", http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"last_ledger_base_fee":"100","fee_charged":{"p50":"300"}}`))
			return
		}
		if strings.Contains(r.URL.Path, "/paths/strict-send") {
			q := r.URL.Query()
			if q.Get("source_asset_type") == "native" {
				conversions.Add(1)
				_, _ = fmt.Fprintf(w, `{"_embedded":{"records":[{"source_asset_type":"native","source_amount":"1","destination_asset_type":"credit_alphanum4","destination_asset_code":"USDC","destination_asset_issuer":"%s","destination_amount":"0.25","path":[]}]}}`, asset.USDC().Issuer)
				return
			}
			amount := q.Get("source_amount")
			dest := "65100.1379550"
			if amount != "100" {
				dest = "635.0000000"
			}
			_, _ = fmt.Fprintf(w, `{"_embedded":{"records":[{"source_asset_type":"credit_alphanum4","source_asset_code":"USDC","source_asset_issuer":"%s","source_amount":%q,"destination_asset_type":"credit_alphanum4","destination_asset_code":"NGNC","destination_asset_issuer":"%s","destination_amount":%q,"path":[]}]}}`, asset.USDC().Issuer, amount, asset.NGNC().Issuer, dest)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &feeCalls, &conversions
}

func feeEngine(srv *httptest.Server) *Engine {
	return &Engine{
		DEX:     &dex.Client{HorizonURL: srv.URL},
		RefRate: refrate.NewStatic(map[string]decimal.Decimal{"USD/NGN": decimal.RequireFromString("1500")}),
	}
}

func TestQuoteMeasuresNetworkFeeAndReconciles(t *testing.T) {
	srv, feeCalls, conversions := feeHorizon(t, true)
	e := feeEngine(srv)
	res, err := e.Quote(context.Background(), ngnRequest("100"))
	if err != nil {
		t.Fatalf("Quote: %v", err)
	}
	if len(res.Quotes) != 1 {
		t.Fatalf("quotes = %d, want 1", len(res.Quotes))
	}
	q := res.Quotes[0]
	if q.NetworkFee == nil {
		t.Fatalf("quote has no measured network fee: %s", q.NetworkFeeReason)
	}
	wantFee := decimal.RequireFromString("0.0000075")
	if !q.NetworkFee.SendAmount.Equal(wantFee) {
		t.Errorf("network fee = %s, want %s", q.NetworkFee.SendAmount, wantFee)
	}
	if got := feeCalls.Load(); got != 1 {
		t.Errorf("fee_stats calls = %d, want 1", got)
	}
	if got := conversions.Load(); got != 1 {
		t.Errorf("conversion calls = %d, want 1", got)
	}

	d := Decompose(q, q.ReferenceMid)
	if !d.TotalLossPct.Equal(q.LossPct) {
		t.Errorf("headline loss moved from %s to %s", q.LossPct, d.TotalLossPct)
	}
	var netFee, fxLoss *CostPart
	for i := range d.Parts {
		switch d.Parts[i].Component {
		case CostNetworkFees:
			netFee = &d.Parts[i]
		case CostFXLoss:
			fxLoss = &d.Parts[i]
		}
	}
	if netFee == nil || !netFee.Determined {
		t.Fatalf("network_fees = %+v, want determined", netFee)
	}
	if !netFee.Amount.Equal(wantFee) {
		t.Errorf("network_fees.amount = %s, want %s", netFee.Amount, wantFee)
	}
	if fxLoss == nil || !fxLoss.Determined {
		t.Fatal("fx_loss missing or undetermined")
	}
	determined := map[string]decimal.Decimal{
		string(CostFXLoss):      fxLoss.Pct,
		string(CostNetworkFees): netFee.Pct,
	}
	if err := ReconcileComponents(d.TotalLossPct, determined, decimal.Zero, decimal.RequireFromString("1e-9")); err != nil {
		t.Errorf("ReconcileComponents: %v (fx_loss=%s network=%s total=%s)", err, fxLoss.Pct, netFee.Pct, d.TotalLossPct)
	}
}

func TestQuoteWithoutFeeStatsLeavesNetworkFeeUndetermined(t *testing.T) {
	srv, _, _ := feeHorizon(t, false)
	e := feeEngine(srv)
	res, err := e.Quote(context.Background(), ngnRequest("100"))
	if err != nil {
		t.Fatalf("Quote: %v", err)
	}
	q := res.Quotes[0]
	if q.NetworkFee != nil {
		t.Fatalf("quote has a network fee despite missing /fee_stats: %+v", q.NetworkFee)
	}
	if !strings.Contains(strings.ToLower(q.NetworkFeeReason), "fee_stats") {
		t.Errorf("reason = %q, want it to mention fee_stats", q.NetworkFeeReason)
	}
	d := Decompose(q, q.ReferenceMid)
	for _, part := range d.Parts {
		if part.Component != CostNetworkFees {
			continue
		}
		if part.Determined {
			t.Error("network_fees determined without /fee_stats")
		}
		if !strings.Contains(strings.ToLower(part.Reason), "network fee") {
			t.Errorf("reason = %q, want it to mention network fee", part.Reason)
		}
		return
	}
	t.Fatal("decomposition has no network_fees part")
}

func TestLadderSharesOneNetworkFeeMeasurement(t *testing.T) {
	srv, feeCalls, conversions := feeHorizon(t, true)
	e := feeEngine(srv)
	res, err := e.Ladder(context.Background(), LadderRequest{
		SendAsset:      asset.USDC(),
		ReceiveAsset:   asset.NGNC(),
		Sizes:          []decimal.Decimal{decimal.NewFromInt(1), decimal.NewFromInt(10), decimal.NewFromInt(100)},
		ReferenceBase:  "USD",
		ReferenceQuote: "NGN",
	})
	if err != nil {
		t.Fatalf("Ladder: %v", err)
	}
	for _, rung := range res.Rungs {
		if rung.Err != nil || len(rung.Result.Quotes) == 0 {
			t.Fatalf("rung %s unpriced: %v", rung.SendAmount, rung.Err)
		}
		if rung.Result.Quotes[0].NetworkFee == nil {
			t.Errorf("rung %s has no network fee: %s", rung.SendAmount, rung.Result.Quotes[0].NetworkFeeReason)
		}
	}
	if got := feeCalls.Load(); got != 1 {
		t.Errorf("fee_stats calls across ladder = %d, want 1", got)
	}
	if got := conversions.Load(); got != 1 {
		t.Errorf("fee conversion calls across ladder = %d, want 1", got)
	}
}
