package runstore

import (
	"context"

	"github.com/Wayfare-labs/wayfare/route"
)

// FromCorridorJSON builds a record from the shared wire shape.
//
// The agreement band and asset identities are recorded at measurement time
// so that a history-served reading serves the exact band and identities
// that were true when the measurement was taken, rather than re-deriving
// them from divergence/as-of timestamps or the current registry (which
// may have been corrected). See runstore.Record.Agreement and
// Record.SendAsset/ReceiveAsset.
func FromCorridorJSON(c route.CorridorJSON) *Record {
	r := &Record{
		Version:   Version,
		Corridor:  CorridorKey(c.SendAsset.Code, c.ReceiveAsset.Code),
		Integrity: c.Integrity,
		DependsOn: []string{},
		// SecondaryMid, SecondarySource and DivergencePct are carried
		// through unconditionally: the wire shape already reports them
		// whenever a cross-check ran, and dropping them here would mean a
		// stale replay of a corridor that was cross-checked reads back as
		// one that was not — see TestFromCorridorJSONCarriesReferenceCrossCheck.
		//
		// ScoredAgainst mirrors c.ReferenceSource only when the corridor was
		// scorable at all: an unscorable rate never produced a verdict, so
		// naming a source here would claim one did.
		//
		// FetchedAt is carried because the wire publishes reference_fetched_at
		// and a stale replay must reproduce it: a reader needs to know how
		// old the benchmark was when the reading was taken. It lives on the
		// record as the Version 3 field (see Reference and docs/run-store.md).
		//
		// SecondaryAsOf and the parallel/street-market block still have no
		// home in this record shape — see the note on Record's field-addition
		// rule. Adding them is a Record layout change with its own migration
		// and review bar, so it is flagged here rather than done as part of
		// this fix.
		Reference: Reference{
			Mid:             c.ReferenceMid,
			Source:          c.ReferenceSource,
			AsOf:            c.ReferenceAsOf,
			FetchedAt:       c.ReferenceFetchedAt,
			SecondaryMid:    c.ReferenceSecondaryMid,
			SecondarySource: c.ReferenceSecondarySource,
			SecondaryAsOf:   c.ReferenceSecondaryAsOf,
			DivergencePct:   c.ReferenceDivergencePct,
			ScoredAgainst:   scoredAgainst(c),
			Agreement:       c.ReferenceAgreement,
		},
		SendAsset:    c.SendAsset.Asset,
		ReceiveAsset: c.ReceiveAsset.Asset,
		Finding:      c.Finding,
		Rungs:        make([]Rung, 0, len(c.Rungs)),
	}
	if c.Scored {
		r.FloorLossPct = c.Floor
		r.FloorSize = c.FloorSize
		r.WorstLossPct = c.WorstLoss
		r.WorstSize = c.WorstSize
		r.RecommendedSize = c.RecommendedSize
	}

	// The diagnostic attribution is optional: the wire emits it only when a
	// third provider was consulted on a DISAGREE, and the record preserves it
	// so a stale replay does not silently drop the one fact that says which
	// primary was the outlier. A record with no diagnostic leaves every field
	// empty, which is the same absence the live document carried.
	if d := c.ReferenceDiagnostic; d != nil {
		r.Reference.DiagnosticSource = d.Source
		r.Reference.DiagnosticMid = d.Mid
		r.Reference.DiagnosticAsOf = d.AsOf
		r.Reference.DiagnosticOutlier = d.Outlier
		r.Reference.DiagnosticOutlierDistancePct = d.OutlierDistancePct
		r.Reference.DiagnosticOtherDistancePct = d.OtherDistancePct
		r.Reference.DiagnosticReason = d.Reason
	}

	// Findings are carried into storage word-for-word, so a history-served
	// reading shows exactly the checks and metrics the live one did. Absent
	// (nil) when no checks ran — the wire shape's `findings` block is
	// itself omitempty, mirroring that absence here.
	if c.Findings != nil {
		r.Checks = c.Findings.Checks
		r.Metrics = c.Findings.Metrics
	}

	for _, d := range c.DependsOn {
		r.DependsOn = append(r.DependsOn, d.Code)
	}
	if c.DependencyChain != nil {
		r.DependencyChain = c.DependencyChain
	}
	if lr := c.LedgerRange; lr != nil {
		r.LedgerRange = &LedgerRange{First: lr.First, Last: lr.Last}
	}

	for _, rung := range c.Rungs {
		out := Rung{
			SendAmount: rung.SendAmount,
			Priced:     rung.Priced,
			Integrity:  rung.Integrity,
			Ledger:     rung.Ledger,
		}
		if rung.Quote != nil {
			out.ReceiveAmount = rung.Quote.ReceiveAmount
			out.EffectiveRate = rung.Quote.EffectiveRate
			if c.Scored {
				out.LossPct = rung.Quote.LossPct
				out.Verdict = rung.Quote.Verdict
			} else {
				out.Verdict = "UNKNOWN"
			}
			out.Path = rung.Quote.Description
		}
		r.Rungs = append(r.Rungs, out)
	}

	// Recommended stays nil when no size was acceptable. That is the normal
	// shape of a broken corridor and must survive into storage: a history
	// that filled the gap with the best-scoring quote would record a
	// recommendation the monitor refused to make.
	if c.Scored && c.Recommended != nil {
		r.Recommended = &Rung{
			SendAmount:    c.RecommendedSize,
			Priced:        true,
			Integrity:     c.Integrity,
			ReceiveAmount: c.Recommended.ReceiveAmount,
			EffectiveRate: c.Recommended.EffectiveRate,
			LossPct:       c.Recommended.LossPct,
			Verdict:       c.Recommended.Verdict,
			Path:          c.Recommended.Description,
		}
	}
	return r
}

// scoredAgainst names the source a corridor's verdicts were graded against,
// or empty when the corridor was never scorable — an unscorable rate never
// produced a verdict, so this must not claim one did.
func scoredAgainst(c route.CorridorJSON) string {
	if !c.Scored {
		return ""
	}
	return c.ReferenceSource
}

// Nop is a Store that discards everything.
//
// It exists so callers never branch on a nil store. wayfared with no history
// configured serves live measurements exactly as it did before this package
// existed, and the scheduler runs without one.
type Nop struct{}

func (Nop) Append(context.Context, *Record) error                               { return nil }
func (Nop) Latest(context.Context, string) (*Record, error)                     { return nil, nil }
func (Nop) Recent(context.Context, string, int) ([]*Record, error)              { return nil, nil }
func (Nop) RecentBefore(context.Context, string, int, int64) ([]*Record, error) { return nil, nil }
func (Nop) All(context.Context, string) ([]*Record, error)                      { return nil, nil }
func (Nop) Verify(context.Context, string) error                                { return nil }
func (Nop) Corridors(context.Context) ([]string, error)                         { return nil, nil }
