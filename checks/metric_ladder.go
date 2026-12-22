package checks

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// LadderDepthMetric reports executable depth from the ladder's measured rungs.
// It makes no upstream request: the ladder already priced every size. The
// probing DepthMetric.RunExecutable remains available for standalone use.
type LadderDepthMetric struct {
	Rungs []CorridorRung
}

// Describe implements Metric.
func (LadderDepthMetric) Describe() Descriptor {
	return Descriptor{
		ID:    "depth.executable",
		Scope: ScopeCorridor,
		Cost:  CostFree,
		Venue: VenuePathfinding,
		Title: "Executable depth from the ladder's rungs",
		CanDetermine: "The maximum destination amount reachable across the " +
			"ladder's priced rungs, and the size at which the receive amount " +
			"peaks.",
		CannotDetermine: "Whether the executable amount reflects a sustainable " +
			"market or a one-time fill, and any size the ladder did not price. " +
			"Unpriced rungs stay holes and are never interpolated.",
	}
}

// Run implements Metric using the ladder rungs already measured.
func (m LadderDepthMetric) Run(_ context.Context, s Subject) MetricResult {
	d := m.Describe()
	at := time.Now().UTC()

	if s.Send.Code == "" || s.Receive.Code == "" {
		return MetricUndetermined(d, s, "no send or receive asset specified")
	}
	if len(m.Rungs) == 0 {
		return MetricUndetermined(d, s, "no ladder rungs are available to measure executable depth")
	}

	evidence := Evidence{
		Source:     fmt.Sprintf("/paths/strict-send %s/%s (ladder rungs)", s.Send.Code, s.Receive.Code),
		ObservedAt: at,
	}

	var maxReceive, maxReceiveSize decimal.Decimal
	pricedCount := 0
	var holes []string
	for _, rung := range m.Rungs {
		if !rung.Priced || !rung.Size.IsPositive() || !rung.ReceiveAmount.IsPositive() {
			reason := strings.TrimSpace(rung.Reason)
			if reason == "" {
				reason = "unpriced"
			}
			holes = append(holes, fmt.Sprintf("size=%s: %s", rung.Size, reason))
			continue
		}
		pricedCount++
		if rung.ReceiveAmount.GreaterThan(maxReceive) {
			maxReceive = rung.ReceiveAmount
			maxReceiveSize = rung.Size
		}
	}

	if pricedCount == 0 {
		evidence.Observed = fmt.Sprintf("inspected %d ladder rungs, none priced: %s",
			len(m.Rungs), strings.Join(holes, "; "))
		return MetricUndetermined(d, s,
			fmt.Sprintf("no priced ladder rung among the %d rungs measured", len(m.Rungs)), evidence)
	}

	evidence.Observed = fmt.Sprintf("max_receive=%s at size=%s, priced_at=%d/%d_sizes",
		maxReceive, maxReceiveSize, pricedCount, len(m.Rungs))
	if len(holes) > 0 {
		evidence.Observed += ", unpriced: " + strings.Join(holes, "; ")
	}
	summary := fmt.Sprintf("max destination %s %s at %s %s send",
		maxReceive, s.Receive.Code, maxReceiveSize, s.Send.Code)
	if len(holes) > 0 {
		summary += fmt.Sprintf(" (%d of %d rungs priced; unpriced rungs are holes)",
			pricedCount, len(m.Rungs))
	}
	return MetricValue(d, s, maxReceive, UnitAmount, summary, evidence)
}

// LadderPriceImpactMetric reports price impact across the ladder's measured
// rungs. It makes no upstream request and never interpolates an unpriced rung.
// The probing PriceImpactMetric remains available for standalone use.
type LadderPriceImpactMetric struct {
	Rungs []CorridorRung
}

// Describe implements Metric.
func (LadderPriceImpactMetric) Describe() Descriptor {
	return Descriptor{
		ID:    "price-impact.size",
		Scope: ScopeCorridor,
		Cost:  CostFree,
		Venue: VenuePathfinding,
		Title: "Price impact from the ladder's rungs",
		CanDetermine: "How much the effective rate degrades between the " +
			"smallest priced rung and the larger priced rungs, as a percentage " +
			"across the ladder's measured sizes.",
		CannotDetermine: "The complete price-impact shape between rungs, and " +
			"any unpriced size. Unpriced rungs stay holes; no value is " +
			"interpolated for them.",
	}
}

// RunCurve returns the price-impact curve built from the ladder's priced
// rungs, along with the MetricResult pinned to the maximum impact.
func (m LadderPriceImpactMetric) RunCurve(_ context.Context, s Subject) (*PriceImpactCurve, MetricResult) {
	d := m.Describe()
	at := time.Now().UTC()

	if s.Send.Code == "" || s.Receive.Code == "" {
		return nil, MetricUndetermined(d, s, "no send or receive asset specified")
	}
	if len(m.Rungs) == 0 {
		return nil, MetricUndetermined(d, s, "no ladder rungs are available to measure price impact")
	}

	rungs := make([]CorridorRung, len(m.Rungs))
	copy(rungs, m.Rungs)
	sort.SliceStable(rungs, func(i, j int) bool {
		return rungs[i].Size.LessThan(rungs[j].Size)
	})

	evidence := Evidence{
		Source:     fmt.Sprintf("/paths/strict-send %s/%s (ladder rungs)", s.Send.Code, s.Receive.Code),
		ObservedAt: at,
	}

	points := make([]PriceImpactPoint, 0, len(rungs))
	var holes []string
	for _, rung := range rungs {
		if !rung.Priced || !rung.Size.IsPositive() {
			reason := strings.TrimSpace(rung.Reason)
			if reason == "" {
				reason = "unpriced"
			}
			holes = append(holes, fmt.Sprintf("size=%s: %s", rung.Size, reason))
			continue
		}
		rate := rung.EffectiveRate
		if !rate.IsPositive() && rung.ReceiveAmount.IsPositive() {
			rate = rung.ReceiveAmount.Div(rung.Size)
		}
		if !rate.IsPositive() {
			holes = append(holes, fmt.Sprintf("size=%s: no positive effective rate", rung.Size))
			continue
		}
		points = append(points, PriceImpactPoint{
			Size:       rung.Size,
			DestAmount: rung.ReceiveAmount,
			Rate:       rate,
		})
	}

	if len(points) == 0 {
		evidence.Observed = fmt.Sprintf("inspected %d ladder rungs, none priced: %s",
			len(rungs), strings.Join(holes, "; "))
		return nil, MetricUndetermined(d, s,
			fmt.Sprintf("no priced ladder rung among the %d rungs measured", len(rungs)), evidence)
	}

	refRate := points[0].Rate
	if !refRate.IsPositive() {
		evidence.Observed = fmt.Sprintf("reference rate at size %s is not positive", points[0].Size)
		return nil, MetricUndetermined(d, s,
			"reference rate is not positive, cannot compute impact curve", evidence)
	}

	var maxImpact decimal.Decimal
	for i := range points {
		if i == 0 {
			points[i].ImpactPct = decimal.Zero
			continue
		}
		impact := refRate.Sub(points[i].Rate).Div(refRate).Mul(decimal.NewFromInt(100))
		points[i].ImpactPct = impact
		if impact.GreaterThan(maxImpact) {
			maxImpact = impact
		}
	}

	curve := &PriceImpactCurve{ReferenceRate: refRate, Points: points}
	var obsParts []string
	for _, p := range points {
		obsParts = append(obsParts, fmt.Sprintf("size=%s: rate=%s, impact=%s%%",
			p.Size.StringFixed(1), p.Rate.StringFixed(4), p.ImpactPct.StringFixed(4)))
	}
	evidence.Observed = strings.Join(obsParts, "; ")
	if len(holes) > 0 {
		evidence.Observed += "; unpriced: " + strings.Join(holes, "; ")
	}

	summary := fmt.Sprintf(
		"price impact curve across %d sizes: max impact %s%% (ref rate %s at size %s)",
		len(points), maxImpact.StringFixed(2), refRate.StringFixed(4),
		points[0].Size.StringFixed(1))
	return curve, MetricValue(d, s, maxImpact, UnitPercent, summary, evidence)
}

// Run implements Metric by returning the maximum price impact on the ladder.
func (m LadderPriceImpactMetric) Run(ctx context.Context, s Subject) MetricResult {
	_, res := m.RunCurve(ctx, s)
	return res
}
