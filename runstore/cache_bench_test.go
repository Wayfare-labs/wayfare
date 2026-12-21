package runstore

import (
	"fmt"
	"testing"
	"time"
)

// ladderRecord is a record shaped like a production one: a full twelve-rung
// ladder and findings, which is what makes decoding a whole chain expensive.
// fixedRecord carries one rung and is too small to measure the read path with.
func ladderRecord(i int) *Record {
	r := fixedRecord()
	r.RecordedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * 6 * time.Hour)
	r.FloorLossPct = fmt.Sprintf("25.%02d", i%100)
	sizes := []string{"0.1", "1", "5", "10", "25", "50", "100", "250", "500", "1000", "2500", "5000"}
	r.Rungs = make([]Rung, 0, len(sizes))
	for _, size := range sizes {
		r.Rungs = append(r.Rungs, Rung{
			SendAmount: size, Priced: true, Integrity: "DIRECT",
			ReceiveAmount: "102.78", EffectiveRate: "1027.84",
			LossPct: "24.65", Verdict: "UNUSABLE", Path: "USDC -> XLM -> NGNC",
			Ledger: int64(50_000_000 + i),
		})
	}
	return r
}

// seedWindow fills a store with a full MaxWindow chain for one corridor.
func seedWindow(tb testing.TB) *FileStore {
	tb.Helper()
	s, err := Open(tb.TempDir())
	if err != nil {
		tb.Fatalf("Open: %v", err)
	}
	for i := 0; i < MaxWindow; i++ {
		if err := s.Append(ctx(), ladderRecord(i)); err != nil {
			tb.Fatalf("Append %d: %v", i, err)
		}
	}
	return s
}

// BenchmarkRecentBefore measures the history read behind /api/corridor/trend
// on a chain at the rotation ceiling (#919). "window" asks for the whole chain,
// which is the shape of /api/market-structure; "page" asks for a trend page.
func BenchmarkRecentBefore(b *testing.B) {
	s := seedWindow(b)
	for _, bc := range []struct {
		name string
		n    int
	}{{"window", MaxWindow}, {"page", 31}} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				got, err := s.RecentBefore(ctx(), "USDC-NGNC", bc.n, 0)
				if err != nil || len(got) != bc.n {
					b.Fatalf("RecentBefore = %d records, %v", len(got), err)
				}
			}
		})
	}
}

// BenchmarkAll measures the full-history read behind /api/market-structure,
// once per corridor per request.
func BenchmarkAll(b *testing.B) {
	s := seedWindow(b)
	b.ReportAllocs()
	for b.Loop() {
		got, err := s.All(ctx(), "USDC-NGNC")
		if err != nil || len(got) != MaxWindow {
			b.Fatalf("All = %d records, %v", len(got), err)
		}
	}
}
