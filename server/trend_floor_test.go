package server

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/runstore"
)

var updateTrendFloor = flag.Bool("update-trend-floor", false,
	"rewrite the trend floor_stats golden file from current behaviour")

// floorRunKind is the shape of one stored run in the floor fixture chain.
type floorRunKind int

const (
	floorScored   floorRunKind = iota // priced and scored: a known floor
	floorUnscored                     // priced, but scored against nothing
	floorNoMarket                     // no path: "0.00" figures, nothing priced
	floorUnknown                      // learned nothing: no rung priced
)

// floorFixtureChain builds the fixture chain the floor endpoint tests read:
// one USDC-NGNC run per kind, six hours apart from a fixed start, with the
// known floor of run i given by floor(i). Every unknown kind deliberately
// stores a plausible floor_loss_pct, because that is what an older writer or a
// NO-MARKET record leaves in the field; the endpoint must not read any of them.
func floorFixtureChain(t *testing.T, kinds []floorRunKind, floor func(i int) string) runstore.Store {
	t.Helper()
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	for i, kind := range kinds {
		f := floor(i)
		rec := &runstore.Record{
			RecordedAt: base.Add(time.Duration(i) * 6 * time.Hour),
			Corridor:   "USDC-NGNC",
			Integrity:  "DIRECT",
			Reference: runstore.Reference{
				Mid: "1500", Source: "currency-api", AsOf: "2026-09-01T00:00:00Z",
				ScoredAgainst: "currency-api",
			},
			FloorLossPct: f, FloorSize: "0.1",
			WorstLossPct: f, WorstSize: "0.1",
			Finding: "floor fixture",
			Rungs: []runstore.Rung{{
				SendAmount: "0.1", Priced: true, Integrity: "DIRECT",
				ReceiveAmount: "112.5", EffectiveRate: "1125", LossPct: f,
				Verdict: "UNUSABLE", Path: "USDC -> NGNC",
			}},
		}
		switch kind {
		case floorUnscored:
			rec.Reference.ScoredAgainst = ""
		case floorNoMarket:
			rec.Integrity = "NO-MARKET"
			rec.FloorLossPct, rec.WorstLossPct = "0.00", "0.00"
			rec.Rungs = []runstore.Rung{{SendAmount: "0.1", Integrity: "NO-MARKET", LossPct: "0.00"}}
		case floorUnknown:
			rec.Integrity = "UNKNOWN"
			rec.FloorLossPct, rec.WorstLossPct = "0.00", "0.00"
			rec.Rungs = []runstore.Rung{{SendAmount: "0.1", Integrity: "UNKNOWN"}}
		}
		if err := st.Append(context.Background(), rec); err != nil {
			t.Fatalf("seeding run %d: %v", i, err)
		}
	}
	return st
}

// floorGoldenKinds is the golden chain: 62 known floors, enough for a mean
// (30) and a trend (60), with every kind of unknown run interleaved.
func floorGoldenKinds() []floorRunKind {
	var kinds []floorRunKind
	for i := 0; i < 62; i++ {
		kinds = append(kinds, floorScored)
		switch i % 10 {
		case 3:
			kinds = append(kinds, floorUnscored)
		case 6:
			kinds = append(kinds, floorNoMarket)
		case 9:
			kinds = append(kinds, floorUnknown)
		}
	}
	return kinds
}

// floorRising is a floor that climbs 0.25 points per run (one point a day at
// a six-hour cadence) from 25.00, outside analysis's 0.4-points-a-day dead
// zone, so the golden pins a "worsening" trend rather than "stable".
func floorRising(i int) string { return fmt.Sprintf("%.2f", 25+float64(i)/4) }

func floorStats(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	stats, ok := body["floor_stats"].(map[string]any)
	if !ok {
		t.Fatalf("floor_stats is missing or not an object: %v", body["floor_stats"])
	}
	return stats
}

// TestTrendFloorStatsIsAlwaysPresent: with no store, and with an empty one,
// floor_stats still appears, undetermined and explained, never omitted.
func TestTrendFloorStatsIsAlwaysPresent(t *testing.T) {
	empty, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, store := range map[string]runstore.Store{"empty store": empty, "nil store": nil} {
		t.Run(name, func(t *testing.T) {
			status, body := getJSON(t, trendServer(t, store).URL+"/api/corridor/trend?to=NGNC")
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200: %v", status, body)
			}
			stats := floorStats(t, body)
			if stats["known_count"] != float64(0) || stats["unknown_count"] != float64(0) {
				t.Errorf("known/unknown = %v/%v, want 0/0", stats["known_count"], stats["unknown_count"])
			}
			if stats["determined"] != false || stats["reason"] == nil {
				t.Errorf("determined = %v, reason = %v; want undetermined with a reason",
					stats["determined"], stats["reason"])
			}
		})
	}
}

// TestTrendFloorStatsOnFixtureChain is #921's endpoint criterion: on a chain
// mixing known floors with unscored, NO-MARKET and unmeasurable runs, the
// block counts every run once, computes its statistics from the known floors
// alone, and carries no regime.
func TestTrendFloorStatsOnFixtureChain(t *testing.T) {
	var kinds []floorRunKind
	for i := 0; i < 30; i++ {
		kinds = append(kinds, floorScored)
	}
	for i := 0; i < 4; i++ {
		kinds = append(kinds, floorUnscored, floorNoMarket, floorUnknown)
	}
	srv := trendServer(t, floorFixtureChain(t, kinds, func(int) string { return "24.50" }))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	stats := floorStats(t, body)
	if stats["known_count"] != float64(30) || stats["unknown_count"] != float64(12) {
		t.Errorf("known/unknown = %v/%v, want 30/12", stats["known_count"], stats["unknown_count"])
	}
	if got := stats["known_count"].(float64) + stats["unknown_count"].(float64); got != body["count"] {
		t.Errorf("known + unknown = %v, but the response carries %v runs", got, body["count"])
	}
	if stats["determined"] != true {
		t.Fatalf("determined = %v (%v), want true with 30 known floors", stats["determined"], stats["reason"])
	}
	// Twelve unknown runs each store "0.00" or a stale floor; averaged in,
	// they would have pulled this below 24.50.
	if stats["mean_pct"] != "24.5000" || stats["stddev_pct"] != "0.0000" {
		t.Errorf("mean/stddev = %v/%v, want 24.5000/0.0000 from the known floors alone",
			stats["mean_pct"], stats["stddev_pct"])
	}
	if stats["first_at"] != "2026-09-01T00:00:00Z" || stats["last_at"] != "2026-09-08T06:00:00Z" {
		t.Errorf("first/last = %v/%v, want the known floors' bounds", stats["first_at"], stats["last_at"])
	}
	if _, ok := stats["trend_direction"]; ok {
		t.Error("trend_direction present with 30 known floors; a trend needs 60")
	}
	if _, ok := stats["regime"]; ok {
		t.Error("floor_stats carries a regime; the thresholds doc does not cover the floor")
	}
}

// TestTrendFloorStatsUnknownsDoNotPadTheSample: 29 known floors beside many
// unknown runs is still too few to state a mean.
func TestTrendFloorStatsUnknownsDoNotPadTheSample(t *testing.T) {
	var kinds []floorRunKind
	for i := 0; i < 29; i++ {
		kinds = append(kinds, floorScored, floorNoMarket)
	}
	srv := trendServer(t, floorFixtureChain(t, kinds, func(int) string { return "24.50" }))
	_, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	stats := floorStats(t, body)
	if stats["determined"] != false {
		t.Errorf("determined with %v known floors; unknown runs padded the sample", stats["known_count"])
	}
	if _, ok := stats["mean_pct"]; ok {
		t.Error("mean_pct present while undetermined")
	}
}

// TestTrendFloorStatsCorruptValueIsAnError: a stored floor on a scored,
// measurable run that does not parse is a corrupt record and fails the
// request with its own code, rather than vanishing into unknown_count.
func TestTrendFloorStatsCorruptValueIsAnError(t *testing.T) {
	srv := trendServer(t, floorFixtureChain(t, []floorRunKind{floorScored, floorScored},
		func(i int) string { return []string{"24.50", "garbled"}[i] }))
	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for a corrupt stored floor: %v", status, body)
	}
	if body["code"] != codeFloorHistory {
		t.Errorf("code = %v, want %s", body["code"], codeFloorHistory)
	}
}

// TestTrendFloorStatsGolden pins the floor_stats block's wire shape and values
// on a fixed chain with enough known floors for every field to be present.
func TestTrendFloorStatsGolden(t *testing.T) {
	srv := trendServer(t, floorFixtureChain(t, floorGoldenKinds(), floorRising))
	status, raw := rawGet(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", status, raw)
	}
	var doc struct {
		FloorStats json.RawMessage `json:"floor_stats"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	var got bytes.Buffer
	if err := json.Indent(&got, doc.FloorStats, "", "  "); err != nil {
		t.Fatalf("floor_stats is not JSON: %v", err)
	}
	got.WriteByte('\n')

	path := filepath.Join("testdata", "golden", "trend-floor-stats.json")
	if *updateTrendFloor {
		if err := os.WriteFile(path, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", path)
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden file: %v\nRun: go test ./server/ -run TrendFloorStatsGolden -update-trend-floor", err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if got.String() != string(want) {
		t.Errorf("floor_stats does not match %s.\n got: %s\nwant: %s\n\n"+
			"This pins the block's wire shape. Confirm the new output is intended "+
			"before regenerating with -update-trend-floor.", path, got.String(), want)
	}
}
