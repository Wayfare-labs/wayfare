package analysis

import (
	"fmt"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/runstore"
)

// FloorSeriesFromRecords builds the structural-floor series behind TrackFloor
// from stored runs, given oldest first (#921, the production caller #190
// lacked).
//
// Every run contributes exactly one observation, so the series' length is the
// number of runs and its gaps stay visible. A run contributes its
// floor_loss_pct only when the figure means what the floor claims to mean:
//
//   - it priced at least one rung (runstore.Measurable). A NO-MARKET run
//     stores "0.00" figures for a curve that never priced, and a run that
//     learned nothing (UNKNOWN) has no curve at all; either one's floor is
//     unknown, and reading its zero as a floor of zero would report a corridor
//     with no market as a perfect one.
//   - it was scored (Reference.Scorable: scored_against is set, and not on a
//     benchmark the stored divergence marks as malfunctioning). An unscored
//     loss was measured against no trusted mid, so it is no loss at all —
//     whatever an older writer left in the field.
//   - floor_loss_pct is present. An empty figure on an otherwise scored run
//     is unknown, never zero.
//
// Any other run contributes nil: unknown, counted by TrackFloor, never zero
// and never imputed.
//
// A non-empty floor_loss_pct that does not parse, or that is negative, is a
// defect in the stored record rather than a missing observation, and is an
// error, as it is for DivergencePointSeries: a corrupt figure dropped quietly
// would read as an ordinary gap. Negative is corrupt because loss is never
// written below zero — a route better than mid is reported as 0 (route.Quote,
// docs/api.md "loss_pct") — so a negative floor could only pull the mean down.
func FloorSeriesFromRecords(recs []*runstore.Record) (FloorSeries, error) {
	series := FloorSeries{Observations: make([]*Point, 0, len(recs))}
	for _, r := range recs {
		if !floorKnown(r) {
			series.Observations = append(series.Observations, nil)
			continue
		}
		v, err := decimal.NewFromString(r.FloorLossPct)
		if err != nil {
			return FloorSeries{}, fmt.Errorf(
				"analysis: corridor %s, run seq %d: parsing floor_loss_pct %q: %w",
				r.Corridor, r.Seq, r.FloorLossPct, err)
		}
		if v.IsNegative() {
			return FloorSeries{}, fmt.Errorf(
				"analysis: corridor %s, run seq %d: floor_loss_pct %q is negative; "+
					"a loss is never stored below zero",
				r.Corridor, r.Seq, r.FloorLossPct)
		}
		series.Observations = append(series.Observations, &Point{At: r.RecordedAt, Value: v})
	}
	return series, nil
}

// noMarket is route.IntegrityNoMarket as a run record stores it. analysis may
// import runstore and nothing else (ADR 005), so the stored string is named
// here rather than imported.
const noMarket = "NO-MARKET"

// floorKnown reports whether r's floor_loss_pct is an observation at all; see
// FloorSeriesFromRecords for each rule.
//
// NO-MARKET is checked on its own as well as through Measurable: a record
// that says no path exists cannot have a floor, even if a defect elsewhere in
// it left a rung marked priced.
func floorKnown(r *runstore.Record) bool {
	return r != nil &&
		r.Integrity != noMarket &&
		runstore.Measurable(r) &&
		r.Reference.Scorable() &&
		r.FloorLossPct != ""
}

// FloorHistory tracks a corridor's structural floor across recs, given oldest
// first: FloorSeriesFromRecords, then TrackFloor with the default thresholds.
//
// The returned Stats.Regime is not published by any caller: the regime
// thresholds (docs/regime-classification.md) are written for a corridor's mean
// loss, and that document does not say they hold for the floor, the loss at
// the dust size alone. Until it does, a regime label on the floor would be a
// classification nobody chose.
func FloorHistory(recs []*runstore.Record) (FloorTrack, error) {
	series, err := FloorSeriesFromRecords(recs)
	if err != nil {
		return FloorTrack{}, err
	}
	return TrackFloor(series, nil), nil
}
