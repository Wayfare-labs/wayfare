package route

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/checks"
	"github.com/Wayfare-labs/wayfare/dex"
	"github.com/Wayfare-labs/wayfare/refrate"
)

// DefaultSizes is the ladder used when a caller does not specify one.
// It is defined in the dex package and shared with the depth metric so
// both measure the same corridor at the same sizes.
var DefaultSizes = dex.DefaultSizes

// The Horizon client is the ledger source in production; this makes that a
// build-time fact, like the Pathfinder assertion.
var _ LedgerSource = (*dex.Client)(nil)

// DefaultLadderConcurrency bounds parallel pricing. Horizon is a shared public
// service and a ladder is a burst of identical queries, so this stays low
// enough to be a well-behaved client.
const DefaultLadderConcurrency = 4

// LadderRequest asks for one corridor priced across a range of sizes.
type LadderRequest struct {
	SendAsset    asset.Asset
	ReceiveAsset asset.Asset

	// Sizes are the send amounts to price. Empty means DefaultSizes.
	Sizes []decimal.Decimal

	// Adaptive, when non-nil, allows the ladder to price extra midpoint
	// rungs between adjacent priced sizes whose losses differ by more than
	// the rule's threshold. The added rungs are real quotes, never
	// interpolated values, and each is marked Adaptive. Nil leaves the
	// requested ladder unchanged.
	Adaptive *AdaptiveRule

	ReferenceBase  string
	ReferenceQuote string

	// OnRung, when non-nil, is called once per rung as its price resolves,
	// from the goroutine that priced it. Index is the rung's position in the
	// sorted ladder; the Rung carries whatever that rung alone established
	// (result, error) before the ladder is summarised.
	//
	// The ladder prices concurrently, so OnRung may be invoked from several
	// goroutines at once and must not assume it is called in index order. A
	// caller that serialises output — the streaming endpoint writing SSE
	// events — is responsible for its own synchronisation. This is what lets
	// a long ladder report progress instead of blocking until every rung
	// returns (issue #639).
	OnRung func(index int, rung Rung)
}

// Rung is one size's result within a ladder.
type Rung struct {
	SendAmount decimal.Decimal
	Result     *Result

	// MarginalCost is the change in effective receive-asset cost from the
	// previous valid priced rung to this rung. It is absent for the first
	// valid rung or when no previous valid rung exists.
	MarginalCost *MarginalCost

	// Decomposition breaks the rung's effective transfer cost into its
	// components. It is populated when the rung priced; an unpriced rung
	// carries an empty decomposition, which rendering omits entirely.
	Decomposition CostDecomposition

	// Adaptive reports that this rung was not in the requested ladder; it
	// was added because the losses at two adjacent rungs differed by more
	// than the adaptive rule's threshold. It is false for every requested
	// rung. On the wire it is published only when true, so an added rung is
	// distinguishable without changing the shape of a fixed one.
	Adaptive bool

	// Err is set when this size alone failed to price, so one transient
	// failure does not discard the whole ladder.
	Err error

	// Ledger is the ledger sequence Horizon's root reported immediately after
	// this rung was priced: the newest ledger the rung's book could have
	// reflected. Zero means unknown — the engine has no ledger source, the
	// rung failed before it was priced, or the lookup failed — and is never
	// rendered as ledger 0.
	Ledger int64

	// Findings are counterparty facts observed on this rung's best path:
	// today, that an intermediate asset's issuer is not in the verified
	// registry. They are derived from the hop data already present on the
	// priced path, cost no upstream request, and are attached after the quote
	// has been scored. Nil when every intermediate is native or issued by a
	// verified account, so an absent block means "nothing to report" rather
	// than "checked, nothing found".
	//
	// They never move the rung's verdict, loss or integrity: those are
	// computed from pathfinding and the reference rate without reference to
	// any check, and nothing here can reach them (ADR 002).
	Findings *checks.Findings
}

// LedgerRange is the span of ledgers a ladder's rungs were observed at.
//
// A ladder takes tens of seconds, which is several ledgers, so its rungs can
// be priced against different books. The range makes that visible: First and
// Last are the lowest and highest ledger any rung observed, and a reader can
// discard a ladder whose span straddled a large book change.
type LedgerRange struct {
	First int64
	Last  int64
}

// Span is the number of ledgers closed between the first and last
// observation. Zero means every rung observed the same ledger.
func (r LedgerRange) Span() int64 { return r.Last - r.First }

// Priced reports whether this rung produced a quote.
func (r Rung) Priced() bool {
	return r.Err == nil && r.Result != nil && len(r.Result.Quotes) > 0
}

// CorridorRungs carries this ladder's measured rungs into the checks corridor.
// Every rung is preserved, including unpriced holes with their reason; no
// missing rung is interpolated or dropped.
func (l *LadderResult) CorridorRungs() []checks.CorridorRung {
	if l == nil {
		return nil
	}
	rungs := make([]checks.CorridorRung, 0, len(l.Rungs))
	for _, rung := range l.Rungs {
		cr := checks.CorridorRung{Size: rung.SendAmount, Priced: rung.Priced()}
		if cr.Priced {
			q := rung.Result.Quotes[0]
			cr.ReceiveAmount = q.ReceiveAmount
			cr.EffectiveRate = q.EffectiveRate
			if !cr.EffectiveRate.IsPositive() && cr.Size.IsPositive() {
				cr.EffectiveRate = cr.ReceiveAmount.Div(cr.Size)
			}
		} else {
			switch {
			case rung.Err != nil:
				cr.Reason = rung.Err.Error()
			case rung.Result == nil:
				cr.Reason = "rung was not measured"
			case rung.Result.Integrity == IntegrityNoMarket:
				cr.Reason = "no path at this size"
			case len(rung.Result.Notes) > 0:
				cr.Reason = strings.Join(rung.Result.Notes, "; ")
			default:
				cr.Reason = "no priced quote at this size"
			}
		}
		rungs = append(rungs, cr)
	}
	return rungs
}

// Unmeasured reports whether this rung learned anything at all about the
// corridor.
//
// Two shapes of rung learn nothing: one whose request failed before reaching
// an upstream (Err set), and one whose request never landed, recorded by
// Engine.Quote as a note rather than an error and arriving with no quotes and
// IntegrityUnknown — identical in shape to NO-MARKET, but with nothing
// learned either way. A rung Horizon answered, even "there is no path", is
// measured: NO-MARKET is a finding about the corridor, not an outage.
// A rung whose Horizon probe answered with paths that all route through
// unregistered intermediates carries IntegrityUnknown alongside priced quotes:
// pricing happened, only structural independence is unknown (ADR 012). Only
// rungs with an error, a nil result, or IntegrityUnknown with no quotes learned
// nothing from Horizon.
func (r Rung) Unmeasured() bool {
	return r.Err != nil || r.Result == nil || (r.Result.Integrity == IntegrityUnknown && len(r.Result.Quotes) == 0)
}

// LadderResult is a corridor measured across sizes.
type LadderResult struct {
	Request LadderRequest
	Rungs   []Rung

	probeAmount decimal.Decimal

	// Curve is the measured effective-rate relationship across priced and
	// unpriced rungs. Unpriced rungs remain explicit holes; no interpolation
	// or monotonicity assumption is applied.
	Curve *ExecutionRateCurve
	// MarginalClassification describes whether adjacent marginal costs are
	// improving, flat, or worsening. It is undetermined when fewer than two
	// valid priced points exist.
	MarginalClassification MarginalClassification

	// Integrity is the corridor's structural state across the whole ladder,
	// which can be stronger than any single rung's. A corridor with no path
	// at one size might simply be too large for the pool; a corridor with no
	// path at any size has no market at all.
	Integrity Integrity
	DependsOn []asset.Asset

	// Chain is the full dependency tree when the corridor is derivative.
	// It is the union across all rungs: if any rung discovered additional
	// dependencies, they appear here, and when the same dependency was
	// measured on some rungs but unmeasured on others the measured node
	// wins — one rung's failed request never erases another's finding.
	// Nil when the corridor is not derivative.
	Chain []DependencyNode

	ReferenceMid    decimal.Decimal
	ReferenceSource string

	// Reference carries the full benchmark, including the second
	// provider's mid and how far the two diverged.
	Reference refrate.Rate

	// Parallel carries the parallel/street-market reference reported
	// alongside the official one. Nil when no parallel source is configured.
	Parallel *refrate.Parallel

	// Floor is the loss percentage at the smallest size priced. It
	// approximates the corridor's cost with price impact removed.
	Floor decimal.Decimal

	// FloorSize is the size Floor was measured at.
	FloorSize decimal.Decimal

	// FloorEffectiveRate is the effective rate at the smallest priced rung.
	FloorEffectiveRate decimal.Decimal

	// WorstLoss and WorstSize record the other end of the curve.
	WorstLoss decimal.Decimal
	WorstSize decimal.Decimal

	// Recommended is the best acceptable quote across every size, or nil
	// when no size produced one. Nil is the common case on a broken
	// corridor and must be rendered as "none", never as a best-effort pick.
	Recommended *Quote

	// RecommendedSize is the send amount Recommended was quoted at.
	RecommendedSize decimal.Decimal

	// Finding is a plain-language statement of what the ladder shows.
	Finding string

	// Ingestion is how current Horizon's own ingestion was when the ladder
	// finished: the newest ledger it had ingested and how long ago that
	// ledger closed. Nil when it could not be read (the pathfinder has no
	// root lookup, the request failed, or the root carried no close time),
	// which is unknown, never "fresh".
	Ingestion *dex.LadderMeasurement

	// LedgerRange is the first and last ledger observed across the rungs.
	// Nil when no rung observed a ledger, which is the honest "unknown"
	// rather than a range of zeros.
	LedgerRange *LedgerRange
}

// Viable reports whether any size produced a recommendable route.
func (l *LadderResult) Viable() bool { return l.Recommended != nil }

// ExecutionRatePoint is one measured ladder rung. Rate is present only when
// the rung priced; an unpriced point is represented by a hole and its reason.
type ExecutionRatePoint struct {
	Size   decimal.Decimal
	Rate   decimal.Decimal
	Priced bool
	Reason string
	// Adaptive marks a point measured at a size the adaptive rule added.
	Adaptive bool
}

// ExecutionRateCurve publishes the effective rate by measured size.
type ExecutionRateCurve struct {
	Points           []ExecutionRatePoint
	PricedCount      int
	ObservationCount int
	NonMonotonic     bool
}

// buildCurve preserves the measured ladder faithfully. Rates are compared in
// ascending size order; a missing rung neither contributes a zero nor breaks
// the non-monotonicity check between adjacent priced observations.
func (l *LadderResult) buildCurve() *ExecutionRateCurve {
	curve := &ExecutionRateCurve{Points: make([]ExecutionRatePoint, 0, len(l.Rungs))}
	var previous decimal.Decimal
	var havePrevious bool
	for _, r := range l.Rungs {
		point := ExecutionRatePoint{Size: r.SendAmount, Reason: rungReason(r), Adaptive: r.Adaptive}
		if r.Priced() {
			point.Priced = true
			point.Rate = r.Result.Quotes[0].EffectiveRate
			curve.PricedCount++
			if havePrevious && point.Rate.GreaterThan(previous) {
				curve.NonMonotonic = true
			}
			previous = point.Rate
			havePrevious = true
		}
		curve.Points = append(curve.Points, point)
	}
	curve.ObservationCount = curve.PricedCount
	if curve.PricedCount < 2 {
		return nil
	}
	return curve
}

func rungReason(r Rung) string {
	if r.Err != nil {
		return r.Err.Error()
	}
	if r.Result == nil {
		return "no result"
	}
	if len(r.Result.Notes) > 0 {
		return strings.Join(r.Result.Notes, "; ")
	}
	return "no quote priced"
}

// Failed reports that no size was measured at all, because every request
// failed before reaching an upstream.
//
// This is deliberately distinct from a corridor with no market. NO-MARKET is a
// finding: the request succeeded and Horizon answered that no path exists.
// Failed means the question was never put — and the two produce identical
// zero-valued figures, so a caller that did not separate them would publish
// "0.00% floor loss, nothing priced" as though it were a measurement of the
// corridor rather than a measurement of the network.
// The signal is the integrity state, not the error. Engine.Quote records an
// unreachable upstream as a note rather than an error, so a rung whose request
// never completed still arrives with Err nil and no quotes — identical in
// shape to NO-MARKET. What separates them is that Horizon answering "no path"
// yields IntegrityNoMarket, while a request that never landed leaves the state
// IntegrityUnknown, because nothing was learned about the corridor's structure.
//
// # What a half-measured ladder means
//
// Ladder returns a result even when only some rungs could be priced; it
// returns an error only when the run as a whole was impossible, such as a
// cancelled context. The contract for the in-between case:
//
//   - Every figure — Floor, WorstLoss, Recommended, the reference fields —
//     describes only the sizes that were measured. An unmeasured size
//     contributes nothing: its absence is unknown, never zero loss and never
//     no-market.
//   - Integrity still reflects every rung that learned something. One dead
//     size cannot erase a direct path found at another.
//   - PartiallyFailed reports the in-between state, UnmeasuredSizes names the
//     sizes nothing is known about, and the Finding states the qualification
//     in prose so no reader mistakes a partial curve for a complete one.
//   - Only Failed() — every rung unmeasured — means nothing was learned at
//     all, and any figure the result carries is a zero-value artefact rather
//     than a measurement.
func (l *LadderResult) Failed() bool {
	if len(l.Rungs) == 0 {
		return true
	}
	for _, r := range l.Rungs {
		if !r.Unmeasured() {
			return false
		}
	}
	return true
}

// PartiallyFailed reports whether some sizes were measured while others were
// not — the in-between case Failed does not cover.
//
// A half-measured ladder is a real measurement of the sizes that answered,
// qualified by the ones that did not; it is neither a clean run nor a failed
// one. Callers publishing figures from a ladder should consult this alongside
// Viable(): the floor of a corridor known at three of twelve sizes is a weaker
// claim than the same number on a full curve, and the Finding says so.
func (l *LadderResult) PartiallyFailed() bool {
	if len(l.Rungs) == 0 {
		return false
	}
	unmeasured := 0
	for _, r := range l.Rungs {
		if r.Unmeasured() {
			unmeasured++
		}
	}
	return unmeasured > 0 && unmeasured < len(l.Rungs)
}

// CompletedSizes names the send amounts that were priced, in ascending order.
func (l *LadderResult) CompletedSizes() []decimal.Decimal {
	var out []decimal.Decimal
	for _, r := range l.Rungs {
		if r.Priced() {
			out = append(out, r.SendAmount)
		}
	}
	return out
}

// UnmeasuredSizes names the send amounts at which nothing was learned, in
// ascending order. Empty means every size produced information about the
// corridor.
func (l *LadderResult) UnmeasuredSizes() []decimal.Decimal {
	var out []decimal.Decimal
	for _, r := range l.Rungs {
		if r.Unmeasured() {
			out = append(out, r.SendAmount)
		}
	}
	return out
}

// Ladder prices a corridor at every size and summarises the curve.
//
// Individual sizes are priced concurrently but reported in ascending order,
// so the output is deterministic regardless of which request returned first.
//
// A size that cannot be priced leaves an unmeasured rung rather than failing
// the ladder: the returned result carries whatever the surviving sizes
// established, and Failed, PartiallyFailed and UnmeasuredSizes separate a
// full curve from a partial one from no measurement at all.
func (e *Engine) Ladder(ctx context.Context, req LadderRequest) (*LadderResult, error) {
	if e.Concurrency < 0 {
		return nil, fmt.Errorf("route: ladder concurrency must be non-negative; zero uses %d", DefaultLadderConcurrency)
	}
	ctx = withNetworkFeeCache(ctx)
	sizes := req.Sizes
	if len(sizes) == 0 {
		sizes = DefaultSizes
	}
	sorted := make([]decimal.Decimal, len(sizes))
	copy(sorted, sizes)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].LessThan(sorted[j]) })
	// A repeated size is one measurement: price each distinct size once so a
	// duplicate cannot spend the request budget twice.
	sorted = uniqueSorted(sorted)

	out := &LadderResult{
		Request:     req,
		Rungs:       make([]Rung, len(sorted)),
		probeAmount: e.slippageProbe(),
	}
	setUnmeasured := func(err error) {
		for i, size := range sorted {
			out.Rungs[i] = Rung{SendAmount: size, Err: err}
		}
	}
	if err := ctx.Err(); err != nil {
		setUnmeasured(err)
		return out, err
	}

	// A ladder is one measurement, so every size must be scored against the
	// same benchmark. Fetch before starting any Horizon work: a missing
	// reference fails the ladder without spending pathfinder requests.
	if e.RefRate == nil {
		err := fmt.Errorf("route: a reference rate provider is required; " +
			"without one the engine can rank routes but cannot tell a good one from a bad one")
		setUnmeasured(err)
		out.summarise()
		return out, nil
	}
	hasValidSize := false
	for i, size := range sorted {
		if size.IsZero() || size.IsNegative() {
			out.Rungs[i] = Rung{
				SendAmount: size,
				Err:        fmt.Errorf("route: send amount must be positive, got %s", size),
			}
			continue
		}
		hasValidSize = true
	}
	if !hasValidSize {
		out.summarise()
		return out, nil
	}
	ref, err := e.reference(ctx, req.ReferenceBase, req.ReferenceQuote)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			setUnmeasured(ctxErr)
			return out, ctxErr
		}
		err = fmt.Errorf("route: reference rate unavailable: %w", err)
		setUnmeasured(err)
		out.summarise()
		return out, nil
	}
	if err := ctx.Err(); err != nil {
		setUnmeasured(err)
		return out, err
	}
	parallel := e.parallelAgainst(ctx, ref)

	out.Rungs = e.priceRungs(ctx, req, sorted, ref, parallel)

	if err := ctx.Err(); err != nil {
		// The partial result is returned alongside the error so a caller can
		// report which rungs finished (CompletedSizes). It is not summarised
		// and must not be presented as a measurement.
		return out, err
	}

	// Adaptive sampling happens after the requested ladder, in one pass. It
	// spends no additional time budget: the extras are priced inside the
	// context the requested ladder was given, and are abandoned if that
	// context runs out rather than extending the measurement. The count is
	// bounded by MaxAdaptiveExtraRungs.
	if req.Adaptive != nil {
		out.Rungs = mergeAdaptiveRungs(out.Rungs, e.adaptiveRungs(ctx, req, out.Rungs, *req.Adaptive, ref, parallel))
	}

	out.summarise()
	out.LedgerRange = ledgerRange(out.Rungs)
	out.Ingestion = e.measureIngestion(ctx)
	if out.Ingestion != nil && out.Ingestion.Stale {
		out.Finding += " Horizon's newest ingested ledger closed " +
			out.Ingestion.Lag.Round(time.Second).String() +
			" ago, so these books may be older than they look."
	}
	return out, nil
}

// uniqueSorted drops repeated values from a sorted slice, keeping the first of
// each run. Equal sizes such as 1 and 1.0 are one size.
func uniqueSorted(sorted []decimal.Decimal) []decimal.Decimal {
	out := sorted[:0]
	for i, s := range sorted {
		if i == 0 || !s.Equal(sorted[i-1]) {
			out = append(out, s)
		}
	}
	return out
}

// HorizonStalenessThreshold is how old Horizon's newest ingested ledger may be
// before a ladder is qualified as possibly stale. Ledgers close every few
// seconds, so a gap of minutes means ingestion has stalled, not that the
// network is quiet. The verdicts are never altered by it: staleness qualifies
// the Finding and nothing else (docs/freshness.md).
const HorizonStalenessThreshold = 2 * time.Minute

// ingestionSource is the optional capability of a pathfinder that can read
// Horizon's root. *dex.Client has it; test doubles that only price paths do
// not, and their ladders simply carry no ingestion reading.
type ingestionSource interface {
	MeasureLadder(ctx context.Context, maxLag time.Duration) (*dex.LadderMeasurement, error)
}

// measureIngestion reads Horizon's ingestion state once for the whole ladder.
// Any failure, or a root with no close time, is reported as nil rather than as
// a zero lag that would read as perfectly fresh.
func (e *Engine) measureIngestion(ctx context.Context) *dex.LadderMeasurement {
	src, ok := e.DEX.(ingestionSource)
	if !ok || ctx.Err() != nil {
		return nil
	}
	m, err := src.MeasureLadder(ctx, HorizonStalenessThreshold)
	if err != nil || m == nil || m.ClosedAt.IsZero() {
		return nil
	}
	return m
}

// priceRungs prices each size concurrently and returns one rung per size, in
// the order given. A size that cannot be priced leaves its own unmeasured rung
// rather than failing the batch; the caller decides what a partial batch means.
func (e *Engine) priceRungs(ctx context.Context, req LadderRequest, sizes []decimal.Decimal, ref refrate.Rate, parallel *refrate.Parallel) []Rung {
	rungs := make([]Rung, len(sizes))
	var wg sync.WaitGroup
	concurrency := e.Concurrency
	if concurrency == 0 {
		concurrency = DefaultLadderConcurrency
	}
	if concurrency > len(sizes) {
		concurrency = len(sizes)
	}
	sem := make(chan struct{}, concurrency)

	for i, size := range sizes {
		wg.Add(1)
		go func(i int, size decimal.Decimal) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			res, err := e.quoteWith(ctx, Request{
				SendAsset:      req.SendAsset,
				SendAmount:     size,
				ReceiveAsset:   req.ReceiveAsset,
				ReferenceBase:  req.ReferenceBase,
				ReferenceQuote: req.ReferenceQuote,
				skipSlippage:   true,
			}, ref, parallel)
			rung := Rung{SendAmount: size, Result: res, Err: err}
			if err == nil {
				rung.Ledger = e.observedLedger(ctx)
			}
			rungs[i] = rung
			if req.OnRung != nil {
				req.OnRung(i, rung)
			}
		}(i, size)
	}
	wg.Wait()
	return rungs
}

// adaptiveRungs prices the extra midpoint rungs the rule selects, and marks
// each one Adaptive.
//
// The pass is best-effort. If the measurement's context expires while it runs,
// the requested ladder stands: adaptive sampling is an optional refinement and
// must not turn a completed measurement into a timeout. A rung that learns
// nothing (an unreachable upstream) is dropped rather than published as a hole,
// because a hole would make the ladder look partially measured at a size the
// caller never asked for.
func (e *Engine) adaptiveRungs(ctx context.Context, req LadderRequest, measured []Rung, rule AdaptiveRule, ref refrate.Rate, parallel *refrate.Parallel) []Rung {
	sizes := adaptiveMidpoints(measured, rule)
	if len(sizes) == 0 || ctx.Err() != nil {
		return nil
	}
	// The extra rungs are indexed within their own batch, not the requested
	// ladder, so they are not reported through OnRung (issue #639): a stream
	// carries the requested rungs, and the final document the adaptive ones.
	req.OnRung = nil
	priced := e.priceRungs(ctx, req, sizes, ref, parallel)
	if ctx.Err() != nil {
		return nil
	}
	out := make([]Rung, 0, len(priced))
	for _, r := range priced {
		if r.Unmeasured() {
			continue
		}
		r.Adaptive = true
		out = append(out, r)
	}
	return out
}

// observedLedger asks the engine's ledger source for the current chain head.
// A missing source or a failed lookup is unknown (zero), never an error: the
// ledger annotates a measurement and must not be able to fail one.
func (e *Engine) observedLedger(ctx context.Context) int64 {
	if e.Ledgers == nil {
		return 0
	}
	seq, err := e.Ledgers.ChainHead(ctx)
	if err != nil || seq <= 0 {
		return 0
	}
	return seq
}

// ledgerRange is the lowest and highest ledger any rung observed, or nil when
// no rung observed one.
func ledgerRange(rungs []Rung) *LedgerRange {
	var out *LedgerRange
	for _, r := range rungs {
		if r.Ledger <= 0 {
			continue
		}
		if out == nil {
			out = &LedgerRange{First: r.Ledger, Last: r.Ledger}
			continue
		}
		out.First = min(out.First, r.Ledger)
		out.Last = max(out.Last, r.Ledger)
	}
	return out
}

// MarginalClassification describes the direction of marginal cost as size
// increases.
type MarginalClassification string

const (
	MarginalImproving    MarginalClassification = "improving"
	MarginalFlat         MarginalClassification = "flat"
	MarginalWorsening    MarginalClassification = "worsening"
	MarginalUndetermined MarginalClassification = "undetermined"
)

// MarginalCost is the effective cost difference between adjacent valid points.
type MarginalCost struct {
	From decimal.Decimal
	To   decimal.Decimal
	Cost decimal.Decimal
}

// computeMarginalCosts computes adjacent costs without treating missing
// rungs as zero. The first valid point establishes the baseline; each later
// valid point is compared with it, even when invalid points occur between them.
func (l *LadderResult) computeMarginalCosts() {
	var previous *Rung
	var previousCost decimal.Decimal
	var marginal []decimal.Decimal
	for i := range l.Rungs {
		r := &l.Rungs[i]
		if !r.Priced() {
			continue
		}
		cost := r.SendAmount.Mul(l.ReferenceMid).Sub(r.Result.Quotes[0].ReceiveAmount)
		if previous != nil {
			r.MarginalCost = &MarginalCost{From: previous.SendAmount, To: r.SendAmount, Cost: cost.Sub(previousCost)}
			marginal = append(marginal, r.MarginalCost.Cost)
		}
		previous = r
		previousCost = cost
	}
	if len(marginal) == 0 {
		l.MarginalClassification = MarginalUndetermined
		return
	}
	const tolerance = "0.0000001"
	tol := decimal.RequireFromString(tolerance)
	improving, worsening := false, false
	for i := 1; i < len(marginal); i++ {
		delta := marginal[i].Sub(marginal[i-1])
		if delta.LessThan(tol.Neg()) {
			improving = true
		}
		if delta.GreaterThan(tol) {
			worsening = true
		}
	}
	switch {
	case improving && !worsening:
		l.MarginalClassification = MarginalImproving
	case worsening && !improving:
		l.MarginalClassification = MarginalWorsening
	default:
		l.MarginalClassification = MarginalFlat
	}
}

func rungRate(q Quote) decimal.Decimal {
	if q.EffectiveRate.IsPositive() {
		return q.EffectiveRate
	}
	if q.SendAmount.IsZero() {
		return decimal.Zero
	}
	return q.ReceiveAmount.Div(q.SendAmount)
}

func (l *LadderResult) summarise() {
	var (
		anyPriced            bool
		anyDirect            bool
		anyUnverifiedUnknown bool
		allNoMarket          = true
		deps                 = map[string]asset.Asset{}
		chainMap             = map[string]DependencyNode{}
		firstErr             error
	)

	probeRate := decimal.Zero
	for i := range l.Rungs {
		r := &l.Rungs[i]
		if !r.Priced() || !r.SendAmount.Equal(l.probeAmount) {
			continue
		}
		q := r.Result.Quotes[0]
		if !q.SendAmount.IsZero() {
			probeRate = rungRate(q)
		}
		break
	}
	probePriced := probeRate.IsPositive()

	for i := range l.Rungs {
		r := l.Rungs[i]
		if r.Err != nil {
			if firstErr == nil {
				firstErr = r.Err
			}
			// A rung that errored says nothing about market structure.
			allNoMarket = false
			continue
		}
		if r.Result == nil {
			continue
		}

		if l.ReferenceMid.IsZero() {
			l.ReferenceMid = r.Result.ReferenceMid
			l.ReferenceSource = r.Result.ReferenceSource
			l.Reference = r.Result.Reference
			l.Parallel = r.Result.Parallel
		}

		switch r.Result.Integrity {
		case IntegrityDirect:
			anyDirect = true
			allNoMarket = false
		case IntegrityDerivative:
			allNoMarket = false
			for _, d := range r.Result.DependsOn {
				deps[d.Code+":"+d.Issuer] = d
			}
			for _, c := range r.Result.Chain {
				// A rung that failed to measure a dependency reports it
				// unmeasured. That must never overwrite a real measurement
				// from another rung: the union across rungs keeps the
				// strongest evidence for each dependency, so a measured
				// node only ever replaces an unmeasured placeholder.
				key := c.Asset.Code + ":" + c.Asset.Issuer
				existing, ok := chainMap[key]
				if !ok || (c.Measured && !existing.Measured) {
					chainMap[key] = c
				}
			}
		case IntegrityNoMarket:
			// leaves allNoMarket intact
		default:
			allNoMarket = false
			if r.Priced() {
				anyUnverifiedUnknown = true
			}
		}

		if !r.Priced() {
			continue
		}
		anyPriced = true
		q := r.Result.Quotes[0]

		if probePriced && r.SendAmount.GreaterThan(l.probeAmount) {
			pct := pctWorse(probeRate, rungRate(q))
			if pct.GreaterThan(thinLiquidityThreshold) {
				l.Rungs[i].Result.Quotes[0].Warnings = append(
					l.Rungs[i].Result.Quotes[0].Warnings,
					thinLiquidityWarning(pct, l.probeAmount, l.Request.SendAsset.Code))
			}
		}

		// The best path's intermediate issuers are a counterparty fact about
		// this rung. Computed from hop data already returned by pathfinding,
		// and deliberately after scoring: no check result can influence the
		// verdict it is reported beside.
		l.Rungs[i].Findings = rungFindings(q)

		// The decomposition, floor and worst loss are all measured against
		// the reference mid, so an unscored benchmark leaves them unknown.
		if l.Reference.Scorable() {
			// The decomposition answers "where did the money go" for this
			// size — the per-quote component breakdown behind the single loss
			// percentage, computed against the corridor's reference mid.
			l.Rungs[i].Decomposition = Decompose(q, l.ReferenceMid)

			if l.FloorSize.IsZero() {
				l.Floor = q.LossPct
				l.FloorSize = r.SendAmount
				l.FloorEffectiveRate = q.EffectiveRate
			}
			if q.LossPct.GreaterThanOrEqual(l.WorstLoss) {
				l.WorstLoss, l.WorstSize = q.LossPct, r.SendAmount
			}
		}

		// The first acceptable quote on an ascending ladder is also the
		// one at the smallest size, which is the honest one to surface:
		// larger sizes on a thin corridor only get worse.
		if l.Recommended == nil && r.Result.Recommended != nil {
			l.Recommended = r.Result.Recommended
			l.RecommendedSize = r.SendAmount
		}
	}

	switch {
	case allNoMarket && !anyPriced:
		l.Integrity = IntegrityNoMarket
	case anyDirect:
		l.Integrity = IntegrityDirect
	case anyUnverifiedUnknown:
		l.Integrity = IntegrityUnknown
	case len(deps) > 0:
		l.Integrity = IntegrityDerivative
		l.DependsOn = make([]asset.Asset, 0, len(deps))
		for _, a := range deps {
			l.DependsOn = append(l.DependsOn, a)
		}
		sort.Slice(l.DependsOn, func(i, j int) bool {
			return assetLess(l.DependsOn[i], l.DependsOn[j])
		})
		l.Chain = make([]DependencyNode, 0, len(chainMap))
		for _, c := range chainMap {
			l.Chain = append(l.Chain, c)
		}
		sort.Slice(l.Chain, func(i, j int) bool {
			return assetLess(l.Chain[i].Asset, l.Chain[j].Asset)
		})
	default:
		l.Integrity = IntegrityUnknown
	}

	l.Curve = l.buildCurve()
	if l.Reference.Scorable() {
		l.computeMarginalCosts()
	} else {
		l.MarginalClassification = MarginalUndetermined
	}
	l.Finding = l.finding(anyPriced, firstErr)
}

// rungFindings reports counterparty facts about a priced path's intermediate
// assets, or nil when there is nothing to report.
//
// Only a determined failure is attached. A pass and an undetermined result are
// dropped rather than published as an empty findings block: every rung of every
// corridor would otherwise grow a block saying nothing was found, which reads
// as a claim in its own right and would bury the rungs that do have a fact.
// The check itself is still exercised directly by the checks package tests.
func rungFindings(q Quote) *checks.Findings {
	if len(q.Hops) == 0 {
		return nil
	}
	s := checks.Subject{
		Send:          q.SendAsset,
		Receive:       q.ReceiveAsset,
		Intermediates: q.Hops,
	}
	res := checks.Run(context.Background(), checks.UnverifiedIntermediates{}, s)
	if !res.Failed() {
		return nil
	}
	f := &checks.Findings{}
	f.Add(res)
	return f
}

// finding states what the ladder shows, in the terms a reader needs.
//
// Every branch here describes a measurement. None of them recommends, and the
// no-market and derivative cases are never folded into a loss percentage,
// because the whole point of the taxonomy is that those are different results.
//
// A partially-measured ladder keeps its headline and carries the gap as a
// qualification appended to it — the figures are real, but a reader must be
// able to tell a full curve from a partial one.
func (l *LadderResult) finding(anyPriced bool, firstErr error) string {
	send, recv := l.Request.SendAsset.Code, l.Request.ReceiveAsset.Code

	if !l.Reference.Scorable() {
		priced := 0
		for _, rung := range l.Rungs {
			if rung.Priced() {
				priced++
			}
		}
		finding := fmt.Sprintf(
			"No verdict or recommendation was derived for %s to %s. The ladder "+
				"priced %d of %d sizes; integrity is %s.",
			send, recv, priced, len(l.Rungs), l.Integrity)
		if len(l.DependsOn) > 0 {
			finding += " Depends on " + describeAssets(l.DependsOn) + "."
		}
		if l.Reference.Note != "" {
			finding += " Reference cross-check: " + l.Reference.Note
		} else {
			finding += " Reference cross-check: " + l.Reference.Agreement.String() + "."
		}
		return finding
	}

	if l.Integrity == IntegrityNoMarket {
		return fmt.Sprintf(
			"No market. Horizon returned no path from %s to %s at any of the %d "+
				"sizes tested. This is the absence of a price, not a bad price: "+
				"the corridor cannot be executed at all.",
			send, recv, len(l.Rungs))
	}

	if !anyPriced {
		if firstErr != nil {
			return fmt.Sprintf("Could not price %s to %s: %v", send, recv, firstErr)
		}
		return fmt.Sprintf("Could not price %s to %s at any size tested.", send, recv)
	}

	var prefix string
	switch l.Integrity {
	case IntegrityDerivative:
		if allMeasured(l.Chain) {
			prefix = fmt.Sprintf(
				"Derivative corridor: every path from %s to %s routes through %s, so "+
					"%s has no independent market and these figures inherit %s's "+
					"liquidity and failure modes. ",
				send, recv, describeAssets(l.DependsOn), recv, describeAssets(l.DependsOn))
		} else {
			prefix = fmt.Sprintf(
				"Derivative corridor: every path from %s to %s routes through %s, so "+
					"%s has no independent market. Their own integrity was not fully "+
					"measured, so these figures may compound an unmeasured loss. ",
				send, recv, describeAssets(l.DependsOn), recv)
		}
	case IntegrityUnknown:
		prefix = "Unverified market structure: every fiat-free path routes through an " +
			"unregistered intermediate asset, so independence cannot be established " +
			"until it is registered. "
	}

	var body string
	if l.Viable() {
		body = fmt.Sprintf(
			"Best available: %s%% below the %s mid at %s %s, graded %s. "+
				"Loss reaches %s%% at %s %s.",
			l.Recommended.LossPct.StringFixed(2), l.ReferenceSource,
			l.RecommendedSize, send, l.Recommended.Verdict,
			l.WorstLoss.StringFixed(2), l.WorstSize, send)
	} else {
		body = fmt.Sprintf(
			"No usable size. Loss against the %s mid is %s%% at %s %s — where price "+
				"impact is negligible, so that is the corridor's structural floor, not "+
				"a depth effect — rising to %s%% at %s %s. Every size tested is graded "+
				"Unusable, so nothing is recommended.",
			l.ReferenceSource, l.Floor.StringFixed(2), l.FloorSize, send,
			l.WorstLoss.StringFixed(2), l.WorstSize, send)
	}

	return prefix + body + l.partialQualification()
}

// partialQualification names the sizes a partially-measured ladder says
// nothing about. It qualifies the headline; it never rewrites one.
func (l *LadderResult) partialQualification() string {
	sizes := l.UnmeasuredSizes()
	if len(sizes) == 0 {
		return ""
	}
	shown := make([]string, 0, len(sizes))
	for _, s := range sizes {
		shown = append(shown, s.String())
	}
	return fmt.Sprintf(
		" %d of %d sizes could not be measured (%s), so every figure here "+
			"describes only the sizes that were.",
		len(sizes), len(l.Rungs), strings.Join(shown, ", "))
}
