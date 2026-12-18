package dex_test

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
)

func TestFeeStatsAndNetworkFee(t *testing.T) {
	var conversions atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fee_stats":
			_, _ = w.Write([]byte(`{"last_ledger_base_fee":"100","fee_charged":{"p50":"250"}}`))
		case "/paths/strict-send":
			conversions.Add(1)
			q := r.URL.Query()
			if q.Get("source_asset_type") != "native" || q.Get("source_amount") != "1" {
				t.Errorf("conversion query = %s, want native XLM amount 1", r.URL.RawQuery)
			}
			_, _ = fmt.Fprintf(w, `{"_embedded":{"records":[{"source_asset_type":"native","source_amount":"1","destination_asset_type":"credit_alphanum4","destination_asset_code":"USDC","destination_asset_issuer":"%s","destination_amount":"0.25","path":[]}]}}`, asset.USDC().Issuer)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &dex.Client{HorizonURL: srv.URL}
	stats, err := c.FeeStats(context.Background())
	if err != nil {
		t.Fatalf("FeeStats: %v", err)
	}
	if !stats.LastLedgerBaseFee.Equal(decimal.NewFromInt(100)) {
		t.Errorf("base fee = %s, want 100", stats.LastLedgerBaseFee)
	}
	if !stats.FeeChargedP50.Equal(decimal.NewFromInt(250)) {
		t.Errorf("p50 = %s, want 250", stats.FeeChargedP50)
	}
	if !stats.EffectiveStroops().Equal(decimal.NewFromInt(250)) {
		t.Errorf("effective stroops = %s, want 250", stats.EffectiveStroops())
	}

	nf, err := c.NetworkFee(context.Background(), asset.USDC())
	if err != nil {
		t.Fatalf("NetworkFee: %v", err)
	}
	want := decimal.RequireFromString("0.00000625")
	if !nf.SendAmount.Equal(want) {
		t.Errorf("send amount = %s, want %s", nf.SendAmount, want)
	}
	if !nf.ConversionSize.Equal(decimal.NewFromInt(1)) || !nf.ConversionRate.Equal(decimal.RequireFromString("0.25")) {
		t.Errorf("conversion = size %s rate %s, want 1 and 0.25", nf.ConversionSize, nf.ConversionRate)
	}
	if got := conversions.Load(); got != 1 {
		t.Errorf("conversion calls = %d, want 1", got)
	}

	if _, err := c.NetworkFee(context.Background(), asset.Native()); err != nil {
		t.Fatalf("NetworkFee native: %v", err)
	}
	if got := conversions.Load(); got != 1 {
		t.Errorf("native NetworkFee made a conversion call; got %d total", got)
	}
}

func TestFeeStatsRejectsMissingBaseFee(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"fee_charged":{"p50":"250"}}`))
	}))
	defer srv.Close()

	c := &dex.Client{HorizonURL: srv.URL}
	_, err := c.FeeStats(context.Background())
	if err == nil {
		t.Fatal("FeeStats accepted a response with no last_ledger_base_fee")
	}
	if !strings.Contains(err.Error(), "last_ledger_base_fee") {
		t.Errorf("error = %q, want it to name last_ledger_base_fee", err)
	}
}
