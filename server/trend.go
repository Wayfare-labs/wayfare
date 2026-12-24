package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wayfare-labs/wayfare/analysis"
	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/route"
	"github.com/Wayfare-labs/wayfare/runstore"
)

// Wire shape for a corridor's stored history.
//
// These are explicit wire types for the same reason route.CorridorJSON
// exists: runstore.Record is a storage format — versioned, hash-sealed, with
// a field order that is part of the hash preimage — and marshalling it
// directly would make the API a function of how records happen to be stored
// on disk. The conversion below is the only place the two shapes meet.
//
// Runs come back oldest first: a timeline reads left to right. The store's
// own Recent() returns newest first because its callers want the latest
// record, so the handler reverses before converting.

const (
	// defaultTrendLimit is roughly twenty-five days of 6-hourly runs.
	defaultTrendLimit = 100
	// maxTrendLimit bounds one request's read, not the history itself.
	maxTrendLimit = 500
)

// TrendJSON is a corridor's stored history.
type TrendJSON struct {
	Corridor      string          `json:"corridor"`
	SendAsset     route.AssetJSON `json:"send_asset"`
	ReceiveAsset  route.AssetJSON `json:"receive_asset"`
	ReferencePair string          `json:"reference_pair"`

	// Count is len(Runs), carried separately so a reader can tell an empty
	// history from a failed request without inspecting the array.
	Count int `json:"count"`

	// Limit is the effective requested page size after defaulting and clamping,
	// independent of how many stored runs were available.
	Limit int `json:"limit"`

	// Next is the sequence cursor to fetch the next older page of runs
	// via ?before=seq. Omitted when there are no older runs.
	Next int64 `json:"next,omitempty"`

	// Runs is oldest first. An array, never null, so a client can iterate
	// it without a nil check when the history is empty.
	Runs []TrendRunJSON `json:"runs"`

	// IntegrityTransitions is the ordered series of determined structural
	// changes between consecutive runs in Runs. Transitions involving UNKNOWN
	// are omitted by runstore's integrity-transition contract.
	IntegrityTransitions []IntegrityTransitionJSON `json:"integrity_transitions"`

	// LatestTransition is the most recent structural change in the window
	// above — the same event as the last element of IntegrityTransitions,
	// named on its own because "this corridor changed kind" is the one fact
	// a reader should not have to diff two records to find.
	//
	// Null when the window establishes no transition: a history of one run
	// has nothing to compare, and two runs that agree are not a change. It
	// is null rather than absent, so a client can tell "no transition" from
	// "this build does not report transitions". It never alters a run's
	// integrity state or verdict.
	LatestTransition *IntegrityTransitionJSON `json:"latest_transition"`

	// Movements is the benchmark-vs-corridor movement decomposition over the
	// same window (issue #637): one entry per consecutive pair that
	// established any movement, oldest pair first. Empty array, never null,
	// so a client can iterate without a nil check. Empty means no pair
	// established a movement — fewer than two runs, or no pair with both a
	// scorable benchmark and a priced rung — never "no movement happened".
	Movements []MovementJSON `json:"movements"`

	// DivergenceStats summarises how far the corridor's two reference
	// providers have disagreed across the runs above — a fact about the
	// benchmark, not the corridor. Always present, never omitted: a benchmark
	// that has never diverged (or a history too short to say) is reported
	// explicitly rather than left for a client to infer from an absent key.
	// Never feeds back into any run's verdict or integrity state above.
	DivergenceStats DivergenceStatsJSON `json:"divergence_stats"`

	// Measurability reports how often the corridor was measurable across the
	// runs above: the share of sweeps that produced a priced ladder at all
	// (issue #526, surfaced in the UI by issue #638). It is a fact about the
	// measurement, not the price — a NO-MARKET corridor that priced nothing
	// is not-measurable whether or not its one price was cheap.
	//
	// Absent — never a zero — when there is no recorded history: an uptime
	// that stands on no runs is unknown, not 0%. The rate is always carried
	// with its denominator (TotalRuns), so no reader sees a percentage
	// without the sample it rests on.
	Measurability *MeasurabilityJSON `json:"measurability,omitempty"`

	// FloorStats is the structural floor — the loss at the smallest priced
	// size — across the same runs (#921). Always present, like
	// DivergenceStats. Runs whose floor is unknown are counted, never read as
	// a zero floor; see FloorStatsJSON. Never feeds back into any run above.
	FloorStats FloorStatsJSON `json:"floor_stats"`
}

// MeasurabilityJSON is the trend window's measurability figure.
type MeasurabilityJSON struct {
	// TotalRuns is the denominator: how many recorded runs the rate covers.
	TotalRuns         int `json:"total_runs"`
	MeasurableRuns    int `json:"measurable_runs"`
	NotMeasurableRuns int `json:"not_measurable_runs"`

	// UptimePct is measurable_runs / total_runs × 100, a decimal string.
	// Present whenever TotalRuns is non-zero, including a measured "0".
	UptimePct string `json:"uptime_pct,omitempty"`

	// LowSample is true below the sample size the project treats as enough
	// to state a figure without a caveat (analysis.MinSampleSizeForMeanStdDev).
	// It is derived here rather than in the client so the threshold has one
	// definition and the UI does not invent its own.
	LowSample bool `json:"low_sample"`

	// FirstRunAt and LastRunAt bound the window the figure covers.
	FirstRunAt string `json:"first_run_at,omitempty"`
	LastRunAt  string `json:"last_run_at,omitempty"`
}

// toMeasurabilityJSON reduces the trend window's runs to the measurability
// figure. A nil return means there is no history to stand the rate on, so the
// caller omits the block rather than publish 0% of 0 runs.
func toMeasurabilityJSON(corridor string, recs []*runstore.Record) *MeasurabilityJSON {
	runs := make([]runstore.RunMeasurability, 0, len(recs))
	for _, rec := range recs {
		runs = append(runs, runstore.RunMeasurabilityOf(rec))
	}
	s := runstore.SummarizeMeasurability(corridor, runs)
	if s == nil {
		return nil
	}
	return &MeasurabilityJSON{
		TotalRuns:         s.TotalRuns,
		MeasurableRuns:    s.MeasurableRuns,
		NotMeasurableRuns: s.NotMeasurableRuns,
		UptimePct:         s.UptimePct,
		LowSample:         s.TotalRuns < analysis.MinSampleSizeForMeanStdDev,
		FirstRunAt:        s.FirstRunAt.UTC().Format(time.RFC3339),
		LastRunAt:         s.LastRunAt.UTC().Format(time.RFC3339),
	}
}

// IntegrityTransitionJSON is one structural change in a trend window.
type IntegrityTransitionJSON struct {
	PreviousIntegrity string   `json:"previous_integrity"`
	CurrentIntegrity  string   `json:"current_integrity"`
	PreviousRunAt     string   `json:"previous_run_at"`
	CurrentRunAt      string   `json:"current_run_at"`
	PreviousDependsOn []string `json:"previous_depends_on"`
	CurrentDependsOn  []string `json:"current_depends_on"`
	TransitionType    string   `json:"transition_type"`
}

// DivergenceStatsJSON is a corridor benchmark's own longitudinal divergence:
// how far its two reference providers have disagreed, across the same window
// of runs the trend response carries. See analysis.DivergenceHistory.
type DivergenceStatsJSON struct {
	// ObservationCount is how many of the runs above actually carried a
	// divergence figure. A run scored against a single provider (SINGLE
	// agreement) has no divergence to report and is not counted — an
	// unmeasured divergence is unknown, never zero, so it must not pad this
	// count toward the minimum sample size below.
	ObservationCount int `json:"observation_count"`

	// FirstAt and LastAt bound the divergence observations used for these
	// statistics. They are omitted when no divergence was recorded.
	FirstAt string `json:"first_at,omitempty"`
	LastAt  string `json:"last_at,omitempty"`

	// Determined is false below the documented minimum sample size (see
	// analysis.MinSampleSizeForMeanStdDev); Reason then explains why, and
	// MeanPct/StdDevPct/trend are absent rather than a plausible-looking
	// zero.
	Determined bool   `json:"determined"`
	Reason     string `json:"reason,omitempty"`

	MeanPct   string `json:"mean_pct,omitempty"`
	StdDevPct string `json:"stddev_pct,omitempty"`

	// TrendDirection and TrendMagnitudePct are present only with enough
	// observations for a trend (see analysis.MinSampleSizeForTrend), which
	// is a higher bar than Determined alone: a mean can be meaningful before
	// a trend direction is.
	TrendDirection    string `json:"trend_direction,omitempty"`
	TrendMagnitudePct string `json:"trend_magnitude_pct,omitempty"`

	// TrendReason is present when the mean and spread are determined but
	// there are too few observations for a trend. It says how many are needed
	// and how many were recorded. Absent when a trend is produced.
	TrendReason string `json:"trend_reason,omitempty"`
}

// toDivergenceStatsJSON renders an analysis.MetricStats for the wire.
//
// Regime is deliberately not rendered: analysis.DefaultRegimeThresholds is
// calibrated to loss percentages, not to reference-provider divergence, and
// publishing a regime label computed against the wrong scale would read as a
// verdict this project never issued.
func toDivergenceStatsJSON(s *analysis.MetricStats) DivergenceStatsJSON {
	out := DivergenceStatsJSON{
		ObservationCount: s.ObservationCount,
		Determined:       !s.Undetermined,
		Reason:           s.Reason,
	}
	if s.FirstAt != nil {
		out.FirstAt = s.FirstAt.UTC().Format(time.RFC3339)
	}
	if s.LastAt != nil {
		out.LastAt = s.LastAt.UTC().Format(time.RFC3339)
	}
	if s.Mean != nil {
		out.MeanPct = s.Mean.StringFixed(4)
	}
	if s.StdDev != nil {
		out.StdDevPct = s.StdDev.StringFixed(4)
	}
	if s.Trend != nil {
		out.TrendDirection = string(s.Trend.Direction)
		out.TrendMagnitudePct = s.Trend.Magnitude.StringFixed(4)
	}
	out.TrendReason = s.TrendReason
	return out
}

// FloorStatsJSON is a corridor's structural floor over the runs a trend
// response carries: the project's founding measurement (the 0.1 USDC rung)
// tracked through time. See analysis.FloorHistory.
//
// Every run in the window is counted exactly once, as known or unknown. A run
// contributes a floor only when it priced at least one rung and was scored
// against a reference; an unscored, unmeasurable or NO-MARKET run is unknown,
// never a floor of zero, and is excluded from every statistic.
type FloorStatsJSON struct {
	// KnownCount is how many runs carried a usable floor; only these feed
	// the statistics and the minimum sample size.
	KnownCount int `json:"known_count"`
	// UnknownCount is how many runs had no usable floor. KnownCount +
	// UnknownCount is the response's count.
	UnknownCount int `json:"unknown_count"`

	// FirstAt and LastAt bound the known observations. Omitted when there
	// are none.
	FirstAt string `json:"first_at,omitempty"`
	LastAt  string `json:"last_at,omitempty"`

	// Determined is false below analysis.MinSampleSizeForMeanStdDev known
	// floors; Reason then explains why, and the statistics are absent rather
	// than a plausible-looking zero.
	Determined bool   `json:"determined"`
	Reason     string `json:"reason,omitempty"`

	MeanPct   string `json:"mean_pct,omitempty"`
	StdDevPct string `json:"stddev_pct,omitempty"`

	// TrendDirection and TrendMagnitudePct need analysis.MinSampleSizeForTrend
	// known floors. Direction reads as a loss does: "improving" is a floor
	// that is falling.
	TrendDirection    string `json:"trend_direction,omitempty"`
	TrendMagnitudePct string `json:"trend_magnitude_pct,omitempty"`
	TrendReason       string `json:"trend_reason,omitempty"`
}

// toFloorStatsJSON renders an analysis.FloorTrack for the wire.
//
// Regime is not rendered, for the reason toDivergenceStatsJSON gives and one
// more: docs/regime-classification.md sets its thresholds for a corridor's
// mean loss and does not say they apply to the floor, so a regime label here
// would be a classification nobody chose.
func toFloorStatsJSON(track analysis.FloorTrack) FloorStatsJSON {
	stats := toDivergenceStatsJSON(track.Stats)
	return FloorStatsJSON{
		KnownCount:        track.Known,
		UnknownCount:      track.Unknown,
		FirstAt:           stats.FirstAt,
		LastAt:            stats.LastAt,
		Determined:        stats.Determined,
		Reason:            stats.Reason,
		MeanPct:           stats.MeanPct,
		StdDevPct:         stats.StdDevPct,
		TrendDirection:    stats.TrendDirection,
		TrendMagnitudePct: stats.TrendMagnitudePct,
		TrendReason:       stats.TrendReason,
	}
}

// TrendRunJSON is one stored measurement, reduced to what a trend needs:
// the state (integrity, depends_on), the headline figures, the reference the
// figures were scored against, and enough of each rung to plot loss by size.
// Hash linkage and full rung detail stay in storage.
type TrendRunJSON struct {
	Seq        int64  `json:"seq"`
	RecordedAt string `json:"recorded_at"`

	Integrity string   `json:"integrity"`
	DependsOn []string `json:"depends_on"`

	Reference TrendRefJSON `json:"reference"`

	FloorLossPct string `json:"floor_loss_pct,omitempty"`
	FloorSize    string `json:"floor_size,omitempty"`
	WorstLossPct string `json:"worst_loss_pct,omitempty"`
	WorstSize    string `json:"worst_size,omitempty"`

	// RecommendedSize is empty when no size produced an acceptable route,
	// which is the normal shape of a broken corridor and must survive into
	// the history rather than being promoted away.
	RecommendedSize string `json:"recommended_size,omitempty"`

	Finding string          `json:"finding"`
	Rungs   []TrendRungJSON `json:"rungs"`

	// Correction carries erratum metadata when this run amends an earlier run
	// or was amended by a subsequent correction (issue #729).
	Correction *route.CorrectionJSON `json:"correction,omitempty"`
}

// TrendRefJSON is the reference rate a run was scored against.
//
// Both mids are carried when both providers answered, exactly as storage
// does: a trend whose benchmark changed mid-series is a different question
// from a trend whose corridor moved, and the fields that tell them apart
// are source, secondary_source, divergence_pct and scored_against.
type TrendRefJSON struct {
	Mid    string `json:"mid"`
	Source string `json:"source"`
	AsOf   string `json:"as_of,omitempty"`

	SecondaryMid    string `json:"secondary_mid,omitempty"`
	SecondarySource string `json:"secondary_source,omitempty"`
	DivergencePct   string `json:"divergence_pct,omitempty"`

	// ScoredAgainst names which source produced the run's verdicts, so a
	// reader looking at the loss series can see when it was scored against
	// a different provider than the primary.
	ScoredAgainst string `json:"scored_against,omitempty"`
}

// TrendRungJSON is one size's stored result, reduced to what a trend plots.
type TrendRungJSON struct {
	SendAmount string `json:"send_amount"`
	Priced     bool   `json:"priced"`
	LossPct    string `json:"loss_pct,omitempty"`
	Verdict    string `json:"verdict,omitempty"`
}

// toTrendJSON renders stored records in the wire shape, preserving their
// stored (oldest first) order.
// MovementJSON is one consecutive-pair movement decomposition on the wire
// (issue #637): how much of the headline change came from the benchmark and
// how much from the corridor itself. Empty percentage fields are the
// explicit unknown — a pair where neither side could be measured is absent
// from the movements array, never a zero.
type MovementJSON struct {
	PreviousRunAt string `json:"previous_run_at"`
	CurrentRunAt  string `json:"current_run_at"`

	// BenchmarkFrom/BenchmarkTo are the mids the two runs were scored
	// against; CorridorFrom/CorridorTo are their floor-size effective rates.
	BenchmarkFrom string `json:"benchmark_from,omitempty"`
	BenchmarkTo   string `json:"benchmark_to,omitempty"`
	CorridorFrom  string `json:"corridor_from,omitempty"`
	CorridorTo    string `json:"corridor_to,omitempty"`

	// Signed decimal strings in percent. BenchmarkPct is corridor-free;
	// CorridorPct is benchmark-free; LossPctChange is the headline move in
	// percentage points.
	BenchmarkPct  string `json:"benchmark_pct,omitempty"`
	CorridorPct   string `json:"corridor_pct,omitempty"`
	LossPctChange string `json:"loss_pct_change,omitempty"`
}

// toMovementJSON renders a runstore.Movement for the wire, dropping the
// corridor key the envelope already carries.
func toMovementJSON(m *runstore.Movement) MovementJSON {
	return MovementJSON{
		PreviousRunAt: m.PreviousRunAt.UTC().Format(time.RFC3339),
		CurrentRunAt:  m.CurrentRunAt.UTC().Format(time.RFC3339),
		BenchmarkFrom: m.BenchmarkFrom,
		BenchmarkTo:   m.BenchmarkTo,
		CorridorFrom:  m.CorridorFrom,
		CorridorTo:    m.CorridorTo,
		BenchmarkPct:  m.BenchmarkPct,
		CorridorPct:   m.CorridorPct,
		LossPctChange: m.LossPctChange,
	}
}

func toTrendJSON(recs []*runstore.Record, key, pair string, send, recv asset.Asset, next int64) TrendJSON {
	out := TrendJSON{
		Corridor:             key,
		SendAsset:            route.ToAssetJSON(send),
		ReceiveAsset:         route.ToAssetJSON(recv),
		ReferencePair:        pair,
		Count:                len(recs),
		Next:                 next,
		Runs:                 make([]TrendRunJSON, 0, len(recs)),
		IntegrityTransitions: make([]IntegrityTransitionJSON, 0),
		Movements:            make([]MovementJSON, 0),
	}

	corrections := runstore.CorrectionMap(recs)
	targetToOrig := make(map[int64]*runstore.Record)
	for _, r := range recs {
		if r != nil {
			targetToOrig[r.Seq] = r
		}
	}

	for _, rec := range recs {
		runJSON := toTrendRunJSON(rec)
		if rec.IsCorrection() {
			orig := targetToOrig[rec.Correction.TargetSeq]
			runJSON.Correction = &route.CorrectionJSON{
				TargetSeq:    rec.Correction.TargetSeq,
				Reason:       rec.Correction.Reason,
				IsCorrection: true,
			}
			if orig != nil && staleScored(&orig.Reference) {
				runJSON.Correction.OriginalFloorLossPct = orig.FloorLossPct
				runJSON.Correction.OriginalWorstLossPct = orig.WorstLossPct
			}
			if staleScored(&rec.Reference) {
				runJSON.Correction.CorrectedFloorLossPct = rec.FloorLossPct
				runJSON.Correction.CorrectedWorstLossPct = rec.WorstLossPct
			}
		} else if corr, ok := corrections[rec.Seq]; ok {
			runJSON.Correction = &route.CorrectionJSON{
				CorrectedBySeq: corr.Seq,
				Reason:         corr.Correction.Reason,
				Corrected:      true,
			}
			if staleScored(&rec.Reference) {
				runJSON.Correction.OriginalFloorLossPct = rec.FloorLossPct
				runJSON.Correction.OriginalWorstLossPct = rec.WorstLossPct
			}
			if staleScored(&corr.Reference) {
				runJSON.Correction.CorrectedFloorLossPct = corr.FloorLossPct
				runJSON.Correction.CorrectedWorstLossPct = corr.WorstLossPct
			}
		}
		out.Runs = append(out.Runs, runJSON)
	}
	transitions := runstore.TransitionsFromRecords(recs)
	for _, transition := range transitions {
		out.IntegrityTransitions = append(out.IntegrityTransitions, toIntegrityTransitionJSON(transition))
	}
	// The last transition in the window is the corridor's latest one: the
	// window ends at the newest stored run, so — as long as it holds at
	// least two runs — the pair the detector itself compares (the two most
	// recent) is the pair this series ends with. A window of one run has
	// nothing to compare and reports no transition, which is why the field
	// is null rather than absent.
	if len(transitions) > 0 {
		latest := toIntegrityTransitionJSON(transitions[len(transitions)-1])
		out.LatestTransition = &latest
	}
	for _, movement := range runstore.MovementsFromRecords(recs) {
		out.Movements = append(out.Movements, toMovementJSON(movement))
	}
	return out
}

func toIntegrityTransitionJSON(transition *runstore.IntegrityTransition) IntegrityTransitionJSON {
	return IntegrityTransitionJSON{
		PreviousIntegrity: transition.PreviousIntegrity,
		CurrentIntegrity:  transition.CurrentIntegrity,
		PreviousRunAt:     transition.PreviousRunAt.UTC().Format(time.RFC3339),
		CurrentRunAt:      transition.CurrentRunAt.UTC().Format(time.RFC3339),
		PreviousDependsOn: append([]string{}, transition.PreviousDependsOn...),
		CurrentDependsOn:  append([]string{}, transition.CurrentDependsOn...),
		TransitionType:    transition.TransitionType.String(),
	}
}

func toTrendRunJSON(rec *runstore.Record) TrendRunJSON {
	out := TrendRunJSON{
		Seq:        rec.Seq,
		RecordedAt: rec.RecordedAt.UTC().Format(time.RFC3339),
		Integrity:  rec.Integrity,
		DependsOn:  make([]string, 0, len(rec.DependsOn)),
		Reference: TrendRefJSON{
			Mid:             rec.Reference.Mid,
			Source:          rec.Reference.Source,
			AsOf:            rec.Reference.AsOf,
			SecondaryMid:    rec.Reference.SecondaryMid,
			SecondarySource: rec.Reference.SecondarySource,
			DivergencePct:   rec.Reference.DivergencePct,
		},
		Finding: storedUnscoredFinding(rec, rec.Corridor),
		Rungs:   make([]TrendRungJSON, 0, len(rec.Rungs)),
	}
	scored := staleScored(&rec.Reference)
	if scored {
		out.Reference.ScoredAgainst = rec.Reference.ScoredAgainst
		out.RecommendedSize = rec.RecommendedSize
		out.FloorLossPct = rec.FloorLossPct
		out.FloorSize = rec.FloorSize
		out.WorstLossPct = rec.WorstLossPct
		out.WorstSize = rec.WorstSize
	}
	out.DependsOn = append(out.DependsOn, rec.DependsOn...)
	for _, r := range rec.Rungs {
		rung := TrendRungJSON{
			SendAmount: r.SendAmount,
			Priced:     r.Priced,
		}
		if scored {
			rung.LossPct = r.LossPct
			rung.Verdict = r.Verdict
		}
		out.Rungs = append(out.Rungs, rung)
	}
	return out
}

// handleTrend serves a corridor's stored history, oldest first.
//
// It is a read endpoint: it never measures and answers from storage alone.
// An empty history is a 200 with zero runs, not an error — a missing
// history is not a failure of the request, it is the answer, and a client
// that treated it as one would have to special-case the first day of
// deployment.
func (s *Server) handleTrend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "only GET is supported")
		return
	}
	if err := checkParams(r, "from", "to", "limit", "before", "pretty"); err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidQuery, err.Error())
		return
	}

	from := param(r, "from", "USDC")
	to := param(r, "to", "NGNC")

	sendAsset, ok := asset.Lookup(from)
	if !ok {
		writeError(w, r, http.StatusBadRequest, codeUnknownSendAsset, fmt.Sprintf(
			"unknown send asset %q; verified assets are %s",
			from, strings.Join(asset.KnownCodes(), ", ")))
		return
	}
	recvAsset, ok := asset.Lookup(to)
	if !ok {
		writeError(w, r, http.StatusBadRequest, codeUnknownReceiveAsset, fmt.Sprintf(
			"unknown receive asset %q; verified assets are %s",
			to, strings.Join(asset.KnownCodes(), ", ")))
		return
	}
	pegBase, pegQuote, ok := corridorReferencePair(sendAsset, recvAsset)
	if !ok {
		writeError(w, r, http.StatusBadRequest, codeNoFiatPeg, fmt.Sprintf(
			"no verified fiat peg for %s, so there is no independent rate to score it against",
			recvAsset.Code))
		return
	}

	limit, err := parseTrendLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidLimit, err.Error())
		return
	}

	before, err := parseTrendBefore(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidCursor, err.Error())
		return
	}

	// The pair was fixed by the assets' pegs at measurement time, so the
	// stored runs and this document describe the same benchmark question.
	pair := pegBase + "/" + pegQuote
	key := runstore.CorridorKey(from, to)

	var recs []*runstore.Record
	var nextCursor int64
	if s.Store != nil {
		// Read limit + 1 to detect whether an older page exists.
		recent, err := s.Store.RecentBefore(r.Context(), key, limit+1, before)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, codeStoreRead, "reading stored history: "+err.Error())
			return
		}
		hasMore := len(recent) > limit
		if hasMore {
			recent = recent[:limit]
		}
		// RecentBefore is newest first because its callers want the latest
		// record; a timeline reads oldest first, so reverse.
		recs = make([]*runstore.Record, 0, len(recent))
		for i := len(recent) - 1; i >= 0; i-- {
			recs = append(recs, recent[i])
		}
		if hasMore && len(recs) > 0 {
			nextCursor = recs[0].Seq
		}
	}

	trend := toTrendJSON(recs, key, pair, sendAsset, recvAsset, nextCursor)
	trend.Limit = limit

	stats, err := analysis.DivergenceHistory(recs)
	if err != nil {
		// A stored divergence_pct that fails to parse is a corrupt record,
		// not an absent observation — the correct output is an error, not a
		// history that silently omits the bad run.
		writeError(w, r, http.StatusInternalServerError, codeDivergenceHistory,
			"computing reference-divergence history: "+err.Error())
		return
	}
	trend.DivergenceStats = toDivergenceStatsJSON(stats)

	floor, err := analysis.FloorHistory(recs)
	if err != nil {
		// Same rule as divergence: a stored floor that does not parse, or is
		// negative, is a corrupt record and an error, never a quiet gap.
		writeError(w, r, http.StatusInternalServerError, codeFloorHistory,
			"computing structural-floor history: "+err.Error())
		return
	}
	trend.FloorStats = toFloorStatsJSON(floor)
	trend.Measurability = toMeasurabilityJSON(key, recs)

	writeJSON(w, r, http.StatusOK, trend)
}

// parseTrendLimit bounds how much history one request may read.
//
// The value is clamped rather than rejected: asking for more history is not
// a client mistake worth a 400, and a history shorter than the limit simply
// comes back whole.
func parseTrendLimit(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultTrendLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("bad limit %q: must be a whole number", raw)
	}
	if n <= 0 {
		return 0, fmt.Errorf("bad limit %q: must be positive", raw)
	}
	if n > maxTrendLimit {
		n = maxTrendLimit
	}
	return n, nil
}

// parseTrendBefore validates the sequence cursor for backwards pagination.
//
// If before is not provided, it returns 0 and no cursor filter is applied.
// An invalid, non-integer, or non-positive cursor is a client error (400).
func parseTrendBefore(r *http.Request) (int64, error) {
	if !r.URL.Query().Has("before") {
		return 0, nil
	}
	raw := strings.TrimSpace(r.URL.Query().Get("before"))
	if raw == "" {
		return 0, fmt.Errorf("bad cursor %q: must be a whole number", raw)
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad cursor %q: must be a whole number", raw)
	}
	if n <= 0 {
		return 0, fmt.Errorf("bad cursor %q: must be positive", raw)
	}
	return n, nil
}
