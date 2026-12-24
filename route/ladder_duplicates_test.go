package route_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
	"github.com/Wayfare-labs/wayfare/refrate"
	"github.com/Wayfare-labs/wayfare/route"
)

// TestLadderPricesEachDistinctSizeOnce pins that a repeated size is one
// measurement. A duplicate (including 1 and 1.0, which are the same value)
// must not spend the request budget a second time, so every distinct size is
// requested from Horizon the same number of times and yields one rung.
func TestLadderPricesEachDistinctSizeOnce(t *testing.T) {
	var mu sync.Mutex
	requests := map[string]int{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		amount := r.URL.Query().Get("source_amount")
		mu.Lock()
		requests[amount]++
		mu.Unlock()
		d, err := decimal.NewFromString(amount)
		if err != nil {
			http.Error(w, "bad amount", http.StatusBadRequest)
			return
		}
		dest := d.Mul(decimal.RequireFromString("1300"))
		_, _ = w.Write([]byte(`{"_embedded":{"records":[{
			"source_asset_type":"credit_alphanum4","source_asset_code":"USDC",
			"source_asset_issuer":"GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN",
			"source_amount":"` + amount + `",
			"destination_asset_type":"credit_alphanum4","destination_asset_code":"NGNC",
			"destination_asset_issuer":"GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6",
			"destination_amount":"` + dest.String() + `","path":[]}]}}`))
	}))
	defer srv.Close()

	e := &route.Engine{
		DEX: &dex.Client{HorizonURL: srv.URL},
		RefRate: refrate.NewStatic(map[string]decimal.Decimal{
			"USD/NGN": decimal.RequireFromString("1350"),
		}),
	}

	res, err := e.Ladder(context.Background(), route.LadderRequest{
		SendAsset:    asset.USDC(),
		ReceiveAsset: asset.NGNC(),
		Sizes: []decimal.Decimal{
			decimal.RequireFromString("1"),
			decimal.RequireFromString("1.0"),
			decimal.RequireFromString("1"),
			decimal.RequireFromString("2"),
		},
		ReferenceBase:  "USD",
		ReferenceQuote: "NGN",
	})
	if err != nil {
		t.Fatalf("Ladder: %v", err)
	}
	if len(res.Rungs) != 2 {
		t.Fatalf("got %d rungs, want 2 (one per distinct size)", len(res.Rungs))
	}

	mu.Lock()
	defer mu.Unlock()
	one, two := requests["1"], requests["2"]
	if two == 0 {
		t.Fatalf("size 2 was never requested; requests = %v", requests)
	}
	if one != two {
		t.Errorf("size 1 requested %d times, size 2 requested %d times; a duplicate spent budget (requests = %v)",
			one, two, requests)
	}
}
