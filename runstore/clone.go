package runstore

import (
	"github.com/Wayfare-labs/wayfare/checks"
	"github.com/Wayfare-labs/wayfare/route"
)

// clone returns a deep copy of r: no slice, pointer or nested value in the
// copy shares memory with r.
//
// FileStore keeps every decoded record in memory and hands out clones (#919).
// A caller that mutated a shared record would silently change what every later
// reader is served, and a sealed record whose fields no longer match its hash
// is exactly the corruption the chain exists to expose — so the store never
// lends its own copy. TestCloneSharesNoMemory walks the struct by reflection,
// so a field added to Record without a line here fails CI rather than aliasing.
func (r *Record) clone() *Record {
	if r == nil {
		return nil
	}
	c := *r
	c.DependsOn = cloneSlice(r.DependsOn)
	c.Rungs = cloneSlice(r.Rungs)
	if r.Recommended != nil {
		rec := *r.Recommended
		c.Recommended = &rec
	}
	if r.Checks != nil {
		c.Checks = make([]checks.CheckJSON, len(r.Checks))
		for i, ch := range r.Checks {
			ch.Evidence = cloneSlice(ch.Evidence)
			c.Checks[i] = ch
		}
	}
	if r.Metrics != nil {
		c.Metrics = make([]checks.MetricJSON, len(r.Metrics))
		for i, m := range r.Metrics {
			m.Evidence = cloneSlice(m.Evidence)
			c.Metrics[i] = m
		}
	}
	if r.DependencyChain != nil {
		dc := *r.DependencyChain
		dc.DependsOn = cloneNodes(r.DependencyChain.DependsOn)
		c.DependencyChain = &dc
	}
	if r.Correction != nil {
		corr := *r.Correction
		c.Correction = &corr
	}
	if r.LedgerRange != nil {
		lr := *r.LedgerRange
		c.LedgerRange = &lr
	}
	return &c
}

// cloneSlice copies a slice of plain values, keeping nil as nil and empty as
// empty: the two encode differently ("null" and "[]") and so hash differently.
func cloneSlice[T any](s []T) []T {
	if s == nil {
		return nil
	}
	out := make([]T, len(s))
	copy(out, s)
	return out
}

// cloneNodes deep-copies a dependency tree.
func cloneNodes(nodes []route.DependencyNodeJSON) []route.DependencyNodeJSON {
	if nodes == nil {
		return nil
	}
	out := make([]route.DependencyNodeJSON, len(nodes))
	for i, n := range nodes {
		n.Dependencies = cloneNodes(n.Dependencies)
		out[i] = n
	}
	return out
}

// cloneRecords clones each record of s into a new slice.
func cloneRecords(s []*Record) []*Record {
	out := make([]*Record, len(s))
	for i, r := range s {
		out[i] = r.clone()
	}
	return out
}
