package dex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wayfare-labs/wayfare/asset"
)

// A fee that cannot be measured is an error, never a zero fee.
func TestNetworkFeeReportsWhatItCannotMeasure(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer down.Close()
	c := &Client{HorizonURL: down.URL}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	for name, tc := range map[string]struct {
		ctx  context.Context
		send asset.Asset
	}{
		"cancelled context":    {cancelled, asset.Native()},
		"non-Stellar asset":    {context.Background(), asset.Asset{}},
		"fee_stats is failing": {context.Background(), asset.Native()},
	} {
		if _, err := c.NetworkFee(tc.ctx, tc.send); err == nil {
			t.Errorf("%s: NetworkFee succeeded, want an error", name)
		}
	}
}
