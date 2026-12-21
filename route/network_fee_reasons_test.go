package route

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
)

// plainPathfinder implements Pathfinder only, with no fee capability.
type plainPathfinder struct{}

func (plainPathfinder) StrictSendPaths(context.Context, asset.Asset, decimal.Decimal, asset.Asset) ([]dex.Path, error) {
	return nil, nil
}

func (plainPathfinder) MeasureSlippage(context.Context, asset.Asset, decimal.Decimal, asset.Asset, decimal.Decimal) (*dex.Slippage, error) {
	return nil, nil
}

// feePathfinder adds the fee capability with a scripted answer.
type feePathfinder struct {
	plainPathfinder
	fee dex.NetworkFee
	err error
}

func (f feePathfinder) NetworkFee(context.Context, asset.Asset) (dex.NetworkFee, error) {
	return f.fee, f.err
}

// Every way the fee can be unmeasured leaves no fee and a stated reason; the
// upstream error text is never published.
func TestFetchNetworkFeeReasons(t *testing.T) {
	for name, tc := range map[string]struct {
		eng        *Engine
		wantReason string
	}{
		"no client":     {&Engine{}, "network fee not measured; no DEX client is available"},
		"no capability": {&Engine{DEX: plainPathfinder{}}, "network fee not measured; the pathfinder does not provide fee statistics"},
		"upstream error": {
			&Engine{DEX: feePathfinder{err: errors.New("secret upstream detail")}},
			NetworkFeeUndeterminedReason,
		},
		"zero fee": {
			&Engine{DEX: feePathfinder{}},
			"network fee not measured: the fee conversion returned no positive amount",
		},
	} {
		fee, reason := tc.eng.fetchNetworkFee(context.Background(), asset.Native())
		if fee != nil || reason != tc.wantReason {
			t.Errorf("%s: got fee=%v reason=%q, want no fee and %q", name, fee, reason, tc.wantReason)
		}
	}
}
