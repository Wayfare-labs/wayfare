package analysis

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/runstore"
)

var floorBase = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

// floorRun is a measurable, scored run with the given floor: the shape that
// must contribute an observation. Each unknown case below breaks exactly one
// of its properties.
func floorRun(i int, floor string) *runstore.Record {
	return &runstore.Record{
		Seq:        int64(i + 1),
		RecordedAt: floorBase.Add(time.Duration(i) * 6 * time.Hour),
		Corridor:   "USDC-NGNC",
		Integrity:  "DIRECT",
		Reference: runstore.Reference{
			Mid: "1500", Source: "currency-api", ScoredAgainst: "currency-api",
		},
		FloorLossPct: floor,
		FloorSize:    "0.1",
		Rungs: []runstore.Rung{{
			SendAmount: "0.1", Priced: true, Integrity: "DIRECT",
			ReceiveAmount: "112.5", EffectiveRate: "1125", LossPct: floor,
		}},
	}
}

// TestFloorSeriesUnknownIsNilNeverZero is #921's first acceptance criterion:
// unscored, unmeasurable and NO-MARKET runs become nil, never 0. Several of
// the fixtures carry a "0.00" or plausible floor on purpose — that is what an
// older writer or a NO-MARKET record leaves behind — so a reader that trusted
// the field would turn each of them into a number.
func TestFloorSeriesUnknownIsNilNeverZero(t *testing.T) {
	unscored := floorRun(0, "25.10")
	unscored.Reference.ScoredAgainst = ""

	unmeasurable := floorRun(0, "0.00")
	unmeasurable.Integrity = "UNKNOWN"
	unmeasurable.Rungs = []runstore.Rung{{SendAmount: "0.1", Integrity: "UNKNOWN"}}

	noMarket := floorRun(0, "0.00")
	noMarket.Integrity = "NO-MARKET"
	noMarket.Rungs = []runstore.Rung{{
		SendAmount: "0.1", Integrity: "NO-MARKET", ReceiveAmount: "0.00", LossPct: "0.00",
	}}

	// A contradictory record: says no path exists, yet a rung claims a price.
	noMarketPricedRung := floorRun(0, "0.00")
	noMarketPricedRung.Integrity = "NO-MARKET"

	// Priced flag without a rate is not a price (runstore.Measurable).
	flagWithoutRate := floorRun(0, "0.00")
	flagWithoutRate.Rungs[0].EffectiveRate = ""

	// Scored against a benchmark whose stored divergence marks it MALFUNCTION.
	malfunction := floorRun(0, "25.10")
	malfunction.Reference.SecondaryMid = "1700"
	malfunction.Reference.SecondarySource = "exchangerate-api"
	malfunction.Reference.DivergencePct = "12.5"

	emptyFloor := floorRun(0, "")

	for name, r := range map[string]*runstore.Record{
		"unscored":                unscored,
		"unmeasurable":            unmeasurable,
		"no-market":               noMarket,
		"no-market, priced rung":  noMarketPricedRung,
		"priced flag, no rate":    flagWithoutRate,
		"malfunctioning referent": malfunction,
		"empty floor":             emptyFloor,
		"nil record":              nil,
	} {
		t.Run(name, func(t *testing.T) {
			series, err := FloorSeriesFromRecords([]*runstore.Record{r})
			if err != nil {
				t.Fatalf("FloorSeriesFromRecords: %v", err)
			}
			if len(series.Observations) != 1 {
				t.Fatalf("got %d observations for one run, want 1", len(series.Observations))
			}
			if obs := series.Observations[0]; obs != nil {
				t.Errorf("observation = %s at %s, want nil (unknown, never zero)",
					obs.Value, obs.At.Format(time.RFC3339))
			}
		})
	}
}

// TestFloorSeriesKnownRuns pins the positive side, including that a measured
// floor of exactly zero is a known zero and stays one: unknown-is-not-zero
// must not turn into zero-is-unknown.
func TestFloorSeriesKnownRuns(t *testing.T) {
	recs := []*runstore.Record{floorRun(0, "25.10"), floorRun(1, "0"), floorRun(2, "24.95")}
	series, err := FloorSeriesFromRecords(recs)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"25.1", "0", "24.95"}
	for i, obs := range series.Observations {
		if obs == nil {
			t.Fatalf("observation %d is nil, want %s", i, want[i])
		}
		if !obs.Value.Equal(decimal.RequireFromString(want[i])) {
			t.Errorf("observation %d = %s, want %s", i, obs.Value, want[i])
		}
		if !obs.At.Equal(recs[i].RecordedAt) {
			t.Errorf("observation %d at %s, want the run's recorded_at %s", i, obs.At, recs[i].RecordedAt)
		}
	}
}

// TestFloorSeriesKeepsGapsInPlace checks one observation per run, in order, so
// the unknowns are counted rather than collapsed away.
func TestFloorSeriesKeepsGapsInPlace(t *testing.T) {
	gap := floorRun(1, "25.00")
	gap.Reference.ScoredAgainst = ""
	series, err := FloorSeriesFromRecords([]*runstore.Record{floorRun(0, "25.00"), gap, floorRun(2, "26.00")})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(series.Observations); got != 3 {
		t.Fatalf("got %d observations, want 3", got)
	}
	if series.Observations[0] == nil || series.Observations[1] != nil || series.Observations[2] == nil {
		t.Errorf("gap pattern = [%v %v %v], want [known nil known]",
			series.Observations[0] != nil, series.Observations[1] != nil, series.Observations[2] != nil)
	}
}

// TestFloorSeriesCorruptValueIsAnError is the negative case for a scored,
// measurable run: a floor that does not parse, or is below zero, is a defect
// in the record and must not be dropped as if it were an ordinary gap.
func TestFloorSeriesCorruptValueIsAnError(t *testing.T) {
	for _, bad := range []string{"not-a-number", "-0.5"} {
		_, err := FloorSeriesFromRecords([]*runstore.Record{floorRun(0, "25.00"), floorRun(1, bad)})
		if err == nil {
			t.Errorf("floor_loss_pct %q was accepted", bad)
			continue
		}
		if !strings.Contains(err.Error(), "seq 2") {
			t.Errorf("error %q does not name the run", err)
		}
	}
}

// TestFloorHistoryUnknownsDoNotPadTheSample checks that unknown runs are
// counted but never move a history toward the minimum sample: 29 known floors
// and 40 unknown runs are still too few for a mean.
func TestFloorHistoryUnknownsDoNotPadTheSample(t *testing.T) {
	var recs []*runstore.Record
	for i := 0; i < MinSampleSizeForMeanStdDev-1; i++ {
		recs = append(recs, floorRun(len(recs), "25.00"))
	}
	for i := 0; i < 40; i++ {
		r := floorRun(len(recs), "0.00")
		r.Integrity = "NO-MARKET"
		r.Rungs = []runstore.Rung{{SendAmount: "0.1", Integrity: "NO-MARKET"}}
		recs = append(recs, r)
	}
	track, err := FloorHistory(recs)
	if err != nil {
		t.Fatal(err)
	}
	if track.Known != MinSampleSizeForMeanStdDev-1 || track.Unknown != 40 {
		t.Errorf("known/unknown = %d/%d, want %d/40", track.Known, track.Unknown, MinSampleSizeForMeanStdDev-1)
	}
	if !track.Stats.Undetermined || track.Stats.Mean != nil {
		t.Errorf("stats determined from %d known floors; unknown runs padded the sample", track.Known)
	}

	// One more known floor crosses the threshold, and the mean is the known
	// floors' alone: forty zeros averaged in would have dragged it to ~10.9.
	recs = append(recs, floorRun(len(recs), "25.00"))
	track, err = FloorHistory(recs)
	if err != nil {
		t.Fatal(err)
	}
	if track.Stats.Undetermined || track.Stats.Mean == nil {
		t.Fatalf("stats undetermined with %d known floors: %s", track.Known, track.Stats.Reason)
	}
	if !track.Stats.Mean.Equal(decimal.NewFromInt(25)) {
		t.Errorf("mean = %s, want 25 (the known floors only)", track.Stats.Mean)
	}
}
