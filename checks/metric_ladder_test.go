package checks

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
)

func TestLadderMetricsMatchProbingOnCurveFixture(t *testing.T) {
	m := loadOrderBookSnapshot(t, "usdc-ngnc-strictsend-curve")
	c := &dex.Client{HorizonURL: "https://horizon.stellar.org", HTTPClient: m.HTTPClient()}
	sizes := []decimal.Decimal{
		decimal.RequireFromString("0.1"), decimal.NewFromInt(1), decimal.NewFromInt(10),
		decimal.NewFromInt(100), decimal.NewFromInt(1000), decimal.NewFromInt(5000),
	}
	ctx := context.Background()
	subject := Subject{Send: asset.USDC(), Receive: asset.NGNC()}

	rungs := make([]CorridorRung, 0, len(sizes))
	for _, size := range sizes {
		p, err := c.BestPath(ctx, asset.USDC(), size, asset.NGNC())
		if err != nil {
			t.Fatalf("BestPath(%s): %v", size, err)
		}
		rungs = append(rungs, CorridorRung{
			Size: size, ReceiveAmount: p.DestAmount, EffectiveRate: p.Rate(), Priced: true,
		})
	}

	probeDepth := DepthMetric{DEX: c, Sizes: sizes}.RunExecutable(ctx, subject)
	ladderDepth := RunMetric(ctx, LadderDepthMetric{Rungs: rungs}, subject)
	if !probeDepth.Determined || !ladderDepth.Determined {
		t.Fatalf("depth probe determined=%v (%s), ladder determined=%v (%s)",
			probeDepth.Determined, probeDepth.Reason, ladderDepth.Determined, ladderDepth.Reason)
	}
	if !probeDepth.Value.Equal(ladderDepth.Value) {
		t.Errorf("depth probe = %s, ladder = %s", probeDepth.Value, ladderDepth.Value)
	}

	probeCurve, probeImpact := PriceImpactMetric{DEX: c, Sizes: sizes}.RunCurve(ctx, subject)
	ladderCurve, ladderImpact := LadderPriceImpactMetric{Rungs: rungs}.RunCurve(ctx, subject)
	if !probeImpact.Determined || !ladderImpact.Determined {
		t.Fatalf("impact probe determined=%v (%s), ladder determined=%v (%s)",
			probeImpact.Determined, probeImpact.Reason, ladderImpact.Determined, ladderImpact.Reason)
	}
	if !probeImpact.Value.Equal(ladderImpact.Value) {
		t.Errorf("impact probe = %s, ladder = %s", probeImpact.Value, ladderImpact.Value)
	}
	if probeCurve == nil || ladderCurve == nil || len(probeCurve.Points) != len(ladderCurve.Points) {
		t.Errorf("curve point counts differ: probe=%v ladder=%v", probeCurve, ladderCurve)
	}
}

func TestLadderMetricsKeepUnpricedRungsAsHoles(t *testing.T) {
	rungs := []CorridorRung{
		{Size: decimal.RequireFromString("1"), ReceiveAmount: decimal.NewFromInt(1000), EffectiveRate: decimal.NewFromInt(1000), Priced: true},
		{Size: decimal.NewFromInt(10), Priced: false, Reason: "no path at this size"},
		{Size: decimal.NewFromInt(100), ReceiveAmount: decimal.NewFromInt(50000), EffectiveRate: decimal.NewFromInt(500), Priced: true},
	}
	ctx := context.Background()
	subject := Subject{Send: asset.USDC(), Receive: asset.NGNC()}

	depth := RunMetric(ctx, LadderDepthMetric{Rungs: rungs}, subject)
	if !depth.Determined || !depth.Value.Equal(decimal.NewFromInt(50000)) {
		t.Errorf("depth = %v %s, want determined 50000", depth.Value, depth.Reason)
	}
	_, impact := LadderPriceImpactMetric{Rungs: rungs}.RunCurve(ctx, subject)
	if !impact.Determined || !impact.Value.Equal(decimal.NewFromInt(50)) {
		t.Errorf("impact = %v %s, want determined 50", impact.Value, impact.Reason)
	}
}
