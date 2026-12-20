package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/runstore"
)

// floorRun is a measurable, scored run with a known floor (mirrors the
// analysis package fixture).
func floorRun(i int, floor string) *runstore.Record {
	return &runstore.Record{
		Version:    1,
		RecordedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * 6 * time.Hour),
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

func analyse(t *testing.T, recs ...*runstore.Record) (int, string, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := runstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if err := store.Append(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	code := run([]string{"-data", dir, "-corridor", "USDC-NGNC"}, &out, &errOut)
	return code, out.String(), errOut.String()
}

// #1105: a short chain prints the floor block as UNDETERMINED with a reason,
// and a run with no floor is counted as excluded, not as zero.
func TestAnalysePrintsUndeterminedFloorOnShortChain(t *testing.T) {
	noMarket := floorRun(2, "0.00")
	noMarket.Integrity = "NO-MARKET"
	noMarket.Rungs = []runstore.Rung{{SendAmount: "0.1", Integrity: "NO-MARKET", ReceiveAmount: "0.00", LossPct: "0.00"}}

	code, out, errOut := analyse(t, floorRun(0, "25.10"), floorRun(1, "25.40"), noMarket)
	if code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, errOut)
	}
	for _, want := range []string{
		"--- Structural Floor Analysis ---",
		"Known floors: 2/3 (excluded, no floor: 1)",
		"Status: UNDETERMINED (",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Mean floor loss") {
		t.Errorf("an undetermined floor must not print a mean:\n%s", out)
	}
}

// #1105: with enough known floors the mean, spread and trend are printed.
func TestAnalysePrintsDeterminedFloor(t *testing.T) {
	recs := make([]*runstore.Record, 0, 40)
	for i := 0; i < 40; i++ {
		recs = append(recs, floorRun(i, "25.10"))
	}
	code, out, errOut := analyse(t, recs...)
	if code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, errOut)
	}
	for _, want := range []string{"Known floors: 40/40 (excluded, no floor: 0)", "Mean floor loss: 25.1000% (n=40/40)"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Regime:") && strings.Index(out, "Regime:") > strings.Index(out, "Structural Floor") {
		t.Errorf("the floor block must not print a regime:\n%s", out)
	}
}

// A negative stored floor is a corrupt record and fails the run.
func TestAnalyseRejectsCorruptFloor(t *testing.T) {
	code, _, errOut := analyse(t, floorRun(0, "-1.00"))
	if code != 1 || !strings.Contains(errOut, "structural-floor analysis error") {
		t.Fatalf("exit %d, stderr %q; want 1 and a floor error", code, errOut)
	}
}
