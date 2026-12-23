package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/runstore"
)

// trendSeed is one stored run, customised where the trend reads it.
type trendSeed struct {
	at        time.Time
	integrity string
	dependsOn []string
	mid       string
	source    string
	loss      string
	verdict   string
	unscored  bool

	// divergencePct is the reference cross-check divergence to store, left
	// empty for the common case (a SINGLE-provider run has none to report).
	divergencePct string
}

// seedTrendStore builds a store holding the given runs for USDC-NGNC, in the
// order given (oldest first).
func seedTrendStore(t *testing.T, seeds []trendSeed) runstore.Store {
	t.Helper()
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range seeds {
		rec := &runstore.Record{
			RecordedAt: s.at,
			Corridor:   "USDC-NGNC",
			Integrity:  s.integrity,
			DependsOn:  s.dependsOn,
			Reference: runstore.Reference{
				Mid:           s.mid,
				Source:        s.source,
				AsOf:          s.at.UTC().Format(time.RFC3339),
				DivergencePct: s.divergencePct,
			},
			FloorLossPct: s.loss, FloorSize: "0.1",
			WorstLossPct: s.loss, WorstSize: "0.1",
			Recommended: nil,
			Finding:     "seeded run",
			Rungs: []runstore.Rung{{
				SendAmount: "0.1", Priced: true, Integrity: s.integrity,
				ReceiveAmount: "100", EffectiveRate: "1000",
				LossPct: s.loss, Verdict: s.verdict, Path: "USDC -> NGNC",
			}},
		}
		if !s.unscored {
			rec.Reference.ScoredAgainst = s.source
		}
		if err := st.Append(context.Background(), rec); err != nil {
			t.Fatalf("seeding run %d: %v", i, err)
		}
	}
	return st
}

// trendServer stands up the API with a store and no live engine: the trend
// endpoint must answer from storage alone, and a nil engine proves it does
// not secretly measure.
func trendServer(t *testing.T, store runstore.Store) *httptest.Server {
	t.Helper()
	s := &Server{Store: store}
	api := httptest.NewServer(s.Handler())
	t.Cleanup(api.Close)
	return api
}

// TestTrendServesHistoryOldestFirst is the core of the trend contract: the
// runs come back as a timeline (oldest first), and the two axes besides loss
// — integrity state and the reference each run was scored against — come
// through on every run.
func TestTrendServesHistoryOldestFirst(t *testing.T) {
	base := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	seeds := []trendSeed{
		{at: base, integrity: "DIRECT", mid: "1350.00", source: "exchangerate-api", loss: "25.00", verdict: "UNUSABLE"},
		{at: base.Add(6 * time.Hour), integrity: "DERIVATIVE", mid: "1351.00", source: "currency-api", loss: "26.50", verdict: "UNUSABLE"},
		{at: base.Add(12 * time.Hour), integrity: "DIRECT", mid: "1349.00", source: "exchangerate-api", loss: "24.75", verdict: "UNUSABLE"},
	}
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	if body["corridor"] != "USDC-NGNC" {
		t.Errorf("corridor = %v, want USDC-NGNC", body["corridor"])
	}
	if body["count"] != float64(3) {
		t.Errorf("count = %v, want 3", body["count"])
	}

	runs, _ := body["runs"].([]any)
	if len(runs) != 3 {
		t.Fatalf("runs = %d, want 3", len(runs))
	}

	wantAt := []time.Time{base, base.Add(6 * time.Hour), base.Add(12 * time.Hour)}
	wantIntegrity := []string{"DIRECT", "DERIVATIVE", "DIRECT"}
	wantSource := []string{"exchangerate-api", "currency-api", "exchangerate-api"}
	for i, runAny := range runs {
		run := runAny.(map[string]any)
		if run["recorded_at"] != wantAt[i].Format(time.RFC3339) {
			t.Errorf("run %d recorded_at = %v, want %s (the timeline must read oldest first)",
				i, run["recorded_at"], wantAt[i].Format(time.RFC3339))
		}
		if run["integrity"] != wantIntegrity[i] {
			t.Errorf("run %d integrity = %v, want %s", i, run["integrity"], wantIntegrity[i])
		}
		ref, _ := run["reference"].(map[string]any)
		if ref == nil {
			t.Fatalf("run %d carries no reference; the trend cannot show which mid it was scored against", i)
		}
		if ref["scored_against"] != wantSource[i] {
			t.Errorf("run %d scored_against = %v, want %s", i, ref["scored_against"], wantSource[i])
		}
		rungs, _ := run["rungs"].([]any)
		if len(rungs) != 1 {
			t.Fatalf("run %d rungs = %d, want 1", i, len(rungs))
		}
		rung := rungs[0].(map[string]any)
		if rung["send_amount"] != "0.1" || rung["loss_pct"] != seeds[i].loss {
			t.Errorf("run %d rung = %v, want 0.1 at %s%%", i, rung, seeds[i].loss)
		}
	}
}

func TestTrendOmitsLossesForUnscoredStoredRuns(t *testing.T) {
	at := time.Date(2026, 11, 25, 1, 0, 0, 0, time.UTC)
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &runstore.Record{
		RecordedAt:   at,
		Corridor:     "USDC-NGNC",
		Integrity:    "DIRECT",
		DependsOn:    []string{"KESC"},
		FloorLossPct: "0.00",
		FloorSize:    "0.1",
		WorstLossPct: "0.00",
		WorstSize:    "5000",
		Reference: runstore.Reference{
			Mid: "1350", Source: "primary",
			SecondaryMid: "135", SecondarySource: "secondary",
			DivergencePct: "900", ScoredAgainst: "primary",
		},
		Finding: "No usable size. Loss against the USD/NGN mid is 0.00%. Every size tested is graded Unusable, so nothing is recommended.",
		Rungs: []runstore.Rung{{
			SendAmount: "0.1", Priced: true, Integrity: "DIRECT",
			LossPct: "0", Verdict: "UNKNOWN",
		}},
	}
	if err := st.Append(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	srv := trendServer(t, st)

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	runs, _ := body["runs"].([]any)
	if len(runs) != 1 {
		t.Fatalf("runs = %v, want one run", body["runs"])
	}
	run, _ := runs[0].(map[string]any)
	for _, field := range []string{
		"floor_loss_pct", "floor_size", "worst_loss_pct", "worst_size",
		"recommended_size",
	} {
		if _, ok := run[field]; ok {
			t.Errorf("unscored trend run contains %q: %v", field, run[field])
		}
	}
	ref, _ := run["reference"].(map[string]any)
	if _, ok := ref["scored_against"]; ok {
		t.Errorf("unscored trend reference contains scored_against: %v", ref)
	}
	finding, _ := run["finding"].(string)
	if strings.Contains(finding, "Unusable") || strings.Contains(finding, "Loss against") ||
		!strings.Contains(finding, "No verdict") || !strings.Contains(finding, "Depends on KESC") {
		t.Errorf("legacy unscored trend finding is not safely reconstructed: %q", finding)
		rungs, _ := run["rungs"].([]any)
		if len(rungs) != 1 {
			t.Fatalf("trend rungs = %v, want one rung", run["rungs"])
		}
		rung, _ := rungs[0].(map[string]any)
		for _, field := range []string{"loss_pct", "verdict"} {
			if _, ok := rung[field]; ok {
				t.Errorf("unscored trend rung contains %q: %v", field, rung[field])
			}
		}
	}
}

func TestTrendServesIntegrityTransitions(t *testing.T) {
	base := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	seeds := []trendSeed{
		{at: base, integrity: "DIRECT", mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
		{at: base.Add(6 * time.Hour), integrity: "DERIVATIVE", dependsOn: []string{"NGNC"}, mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
		{at: base.Add(12 * time.Hour), integrity: "DERIVATIVE", dependsOn: []string{"NGNC", "KESC"}, mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
		{at: base.Add(18 * time.Hour), integrity: "NO-MARKET", mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
		{at: base.Add(24 * time.Hour), integrity: "UNKNOWN", mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
		{at: base.Add(30 * time.Hour), integrity: "DIRECT", mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
	}
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	transitions, ok := body["integrity_transitions"].([]any)
	if !ok {
		t.Fatal("integrity_transitions must be an array")
	}
	if len(transitions) != 3 {
		t.Fatalf("integrity_transitions = %d, want 3 (UNKNOWN-adjacent pairs excluded)", len(transitions))
	}

	wantTypes := []string{"INTEGRITY_STATE_CHANGE", "DEPENDS_ON_CHANGED", "INTEGRITY_STATE_CHANGE"}
	wantPrevious := []string{"DIRECT", "DERIVATIVE", "DERIVATIVE"}
	wantCurrent := []string{"DERIVATIVE", "DERIVATIVE", "NO-MARKET"}
	for i, transitionAny := range transitions {
		transition := transitionAny.(map[string]any)
		if transition["transition_type"] != wantTypes[i] {
			t.Errorf("transition %d type = %v, want %s", i, transition["transition_type"], wantTypes[i])
		}
		if transition["previous_integrity"] != wantPrevious[i] || transition["current_integrity"] != wantCurrent[i] {
			t.Errorf("transition %d = %v -> %v, want %s -> %s", i,
				transition["previous_integrity"], transition["current_integrity"], wantPrevious[i], wantCurrent[i])
		}
		if transition["current_run_at"] != seeds[i+1].at.Format(time.RFC3339) {
			t.Errorf("transition %d current_run_at = %v, want %s", i, transition["current_run_at"], seeds[i+1].at.Format(time.RFC3339))
		}
	}
	dependencyChange := transitions[1].(map[string]any)
	if got := dependencyChange["previous_depends_on"].([]any); len(got) != 1 || got[0] != "NGNC" {
		t.Errorf("previous_depends_on = %v, want [NGNC]", got)
	}
	if got := dependencyChange["current_depends_on"].([]any); len(got) != 2 || got[1] != "KESC" {
		t.Errorf("current_depends_on = %v, want [NGNC KESC]", got)
	}
}

// TestTrendExposesLatestTransition pins the field issue #579 asks for: the
// most recent structural change, named with both states, so a reader does not
// have to diff two records by hand to learn that a corridor moved kind.
//
// It is the same event as the last element of integrity_transitions, so the
// two can never disagree.
func TestTrendExposesLatestTransition(t *testing.T) {
	base := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	seeds := []trendSeed{
		{at: base, integrity: "DIRECT", mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
		{at: base.Add(6 * time.Hour), integrity: "DERIVATIVE", dependsOn: []string{"NGNC"}, mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
		{at: base.Add(12 * time.Hour), integrity: "NO-MARKET", mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
	}
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	latest, ok := body["latest_transition"].(map[string]any)
	if !ok {
		t.Fatalf("latest_transition must be an object when the window establishes a transition, got %v", body["latest_transition"])
	}
	if latest["previous_integrity"] != "DERIVATIVE" || latest["current_integrity"] != "NO-MARKET" {
		t.Errorf("latest_transition = %v -> %v, want DERIVATIVE -> NO-MARKET",
			latest["previous_integrity"], latest["current_integrity"])
	}
	if latest["transition_type"] != "INTEGRITY_STATE_CHANGE" {
		t.Errorf("transition_type = %v, want INTEGRITY_STATE_CHANGE", latest["transition_type"])
	}
	if latest["current_run_at"] != seeds[2].at.Format(time.RFC3339) {
		t.Errorf("current_run_at = %v, want %s", latest["current_run_at"], seeds[2].at.Format(time.RFC3339))
	}

	// The named transition and the series must be the same event.
	transitions, _ := body["integrity_transitions"].([]any)
	if len(transitions) != 2 {
		t.Fatalf("integrity_transitions = %d, want 2", len(transitions))
	}
	last := transitions[len(transitions)-1].(map[string]any)
	if last["previous_integrity"] != latest["previous_integrity"] || last["current_integrity"] != latest["current_integrity"] {
		t.Errorf("latest_transition %v disagrees with the last entry of integrity_transitions %v",
			latest, last)
	}
}

// TestTrendLatestTransitionIsNullWhenNoneEstablished covers the honest
// absence: a window that establishes no transition reports null rather than
// omitting the field, so a client can tell "nothing changed" from "this
// build does not report transitions". A single run has nothing to compare,
// and that is a different answer from a transition.
func TestTrendLatestTransitionIsNullWhenNoneEstablished(t *testing.T) {
	base := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	seeds := []trendSeed{
		{at: base, integrity: "DIRECT", mid: "1350", source: "currency-api", loss: "5", verdict: "FAIR"},
	}
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	raw, present := body["latest_transition"]
	if !present {
		t.Fatal("latest_transition must always be present, so a client cannot miss it")
	}
	if raw != nil {
		t.Errorf("latest_transition = %v, want null for a history of one run", raw)
	}
}

// TestTrendWithNoHistoryIsEmptyNotError covers both halves of the empty case:
// an opened-but-empty store, and no store at all. Both must answer 200 with
// an empty array, because a missing history is the answer, not a failure,
// and the first day of a deployment is exactly when a monitor is most read.
func TestTrendWithNoHistoryIsEmptyNotError(t *testing.T) {
	empty, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	for name, store := range map[string]runstore.Store{"empty store": empty, "nil store": nil} {
		t.Run(name, func(t *testing.T) {
			srv := trendServer(t, store)
			status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200 for an empty history: %v", status, body)
			}
			if body["count"] != float64(0) {
				t.Errorf("count = %v, want 0", body["count"])
			}
			runs, _ := body["runs"].([]any)
			if runs == nil {
				t.Fatal("runs must be an empty array, not null, so a client can iterate it without a nil check")
			}
			if len(runs) != 0 {
				t.Errorf("runs = %d, want 0", len(runs))
			}
			transitions, ok := body["integrity_transitions"].([]any)
			if !ok || transitions == nil || len(transitions) != 0 {
				t.Errorf("integrity_transitions = %v, want an empty array", body["integrity_transitions"])
			}
		})
	}
}

// TestTrendRejectsUnknownQueryParams pins the A5 strictness contract on the
// trend endpoint too: a typo like ?t=NGNC must be a 400 rather than a
// silently-read history for the default corridor.
func TestTrendRejectsUnknownQueryParams(t *testing.T) {
	srv := trendServer(t, nil)

	cases := map[string]string{
		"typo":     "?t=NGNC",
		"extra":    "?to=NGNC&debug=1",
		"multiple": "?to=NGNC&t=NGNC&page=2",
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			status, body := getJSON(t, srv.URL+"/api/corridor/trend"+q)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", status)
			}
			msg, _ := body["error"].(string)
			if !strings.Contains(msg, "unknown query parameter") {
				t.Errorf("error = %q, want it to say unknown query parameter", msg)
			}
		})
	}
}

// TestTrendRejectsUnknownAssets pins that the trend endpoint validates its
// corridor exactly as the measurement endpoint does: an unverified asset is
// an error rather than a guess at whose history to read.
func TestTrendRejectsUnknownAssets(t *testing.T) {
	srv := trendServer(t, nil)
	for name, q := range map[string]string{
		"unknown receive": "?to=SCAMC",
		"unknown send":    "?from=BOGUS",
		"no fiat peg":     "?to=USDC",
	} {
		t.Run(name, func(t *testing.T) {
			status, _ := getJSON(t, srv.URL+"/api/corridor/trend"+q)
			if status != http.StatusBadRequest {
				t.Errorf("%s: status = %d, want 400", name, status)
			}
		})
	}
}

// TestTrendLimitBoundsTheRead checks that a limit keeps the most recent runs
// (the trend is about the present) and that a bad limit is a client error.
func TestTrendLimitBoundsTheRead(t *testing.T) {
	base := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	seeds := make([]trendSeed, 0, 4)
	for i := 0; i < 4; i++ {
		seeds = append(seeds, trendSeed{
			at:        base.Add(time.Duration(i) * 6 * time.Hour),
			integrity: "DIRECT", mid: "1350", source: "currency-api",
			loss: "25.00", verdict: "UNUSABLE",
		})
	}
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=2")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	runs, _ := body["runs"].([]any)
	if len(runs) != 2 {
		t.Fatalf("limit=2 returned %d runs, want 2", len(runs))
	}
	runs0 := runs[0].(map[string]any)
	runs1 := runs[1].(map[string]any)
	if runs0["seq"] != float64(3) || runs1["seq"] != float64(4) {
		t.Errorf("limit=2 kept seqs %v, %v, want the two most recent (3, 4)", runs0["seq"], runs1["seq"])
	}

	for name, q := range map[string]string{
		"not a number": "limit=abc",
		"zero":         "limit=0",
		"negative":     "limit=-1",
	} {
		t.Run(name, func(t *testing.T) {
			status, _ := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&"+q)
			if status != http.StatusBadRequest {
				t.Errorf("%s: status = %d, want 400", name, status)
			}
		})
	}
}

// TestTrendCursorRejectsInvalidValues pins the typed 400 contract for invalid cursors.
func TestTrendCursorRejectsInvalidValues(t *testing.T) {
	srv := trendServer(t, nil)

	cases := map[string]string{
		"not a number":   "before=abc",
		"zero":           "before=0",
		"negative":       "before=-1",
		"large negative": "before=-99999",
		"decimal":        "before=1.5",
		"empty":          "before=",
		"whitespace":     "before=%20",
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&"+q)
			if status != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400", name, status)
			}
			if body["code"] != codeInvalidCursor {
				t.Errorf("%s: code = %v, want %s", name, body["code"], codeInvalidCursor)
			}
			msg, _ := body["error"].(string)
			if !strings.Contains(msg, "bad cursor") {
				t.Errorf("%s: error = %q, want it to mention bad cursor", name, msg)
			}
		})
	}
}

// TestTrendCursorPagination verifies walking multiple pages backward using before=seq.
func TestTrendCursorPagination(t *testing.T) {
	base := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	seeds := make([]trendSeed, 0, 10)
	for i := 0; i < 10; i++ {
		seeds = append(seeds, trendSeed{
			at:        base.Add(time.Duration(i) * 6 * time.Hour),
			integrity: "DIRECT", mid: "1350", source: "currency-api",
			loss: "25.00", verdict: "UNUSABLE",
		})
	}
	srv := trendServer(t, seedTrendStore(t, seeds))

	// Page 1: 3 newest runs (seq 8, 9, 10), oldest first. Next cursor should be 8.
	status, p1 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=3")
	if status != http.StatusOK {
		t.Fatalf("p1 status = %d, want 200: %v", status, p1)
	}
	if p1["count"] != float64(3) {
		t.Errorf("p1 count = %v, want 3", p1["count"])
	}
	if p1["next"] != float64(8) {
		t.Errorf("p1 next = %v, want 8", p1["next"])
	}
	runs1 := p1["runs"].([]any)
	if runs1[0].(map[string]any)["seq"] != float64(8) ||
		runs1[1].(map[string]any)["seq"] != float64(9) ||
		runs1[2].(map[string]any)["seq"] != float64(10) {
		t.Errorf("p1 runs = %v, want seqs [8 9 10]", runs1)
	}

	// Page 2: before=8 -> runs 5, 6, 7. Next cursor should be 5.
	status, p2 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=3&before=8")
	if status != http.StatusOK {
		t.Fatalf("p2 status = %d, want 200: %v", status, p2)
	}
	if p2["count"] != float64(3) {
		t.Errorf("p2 count = %v, want 3", p2["count"])
	}
	if p2["next"] != float64(5) {
		t.Errorf("p2 next = %v, want 5", p2["next"])
	}
	runs2 := p2["runs"].([]any)
	if runs2[0].(map[string]any)["seq"] != float64(5) ||
		runs2[1].(map[string]any)["seq"] != float64(6) ||
		runs2[2].(map[string]any)["seq"] != float64(7) {
		t.Errorf("p2 runs = %v, want seqs [5 6 7]", runs2)
	}

	// Page 3: before=5 -> runs 2, 3, 4. Next cursor should be 2.
	status, p3 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=3&before=5")
	if status != http.StatusOK {
		t.Fatalf("p3 status = %d, want 200: %v", status, p3)
	}
	if p3["count"] != float64(3) {
		t.Errorf("p3 count = %v, want 3", p3["count"])
	}
	if p3["next"] != float64(2) {
		t.Errorf("p3 next = %v, want 2", p3["next"])
	}
	runs3 := p3["runs"].([]any)
	if runs3[0].(map[string]any)["seq"] != float64(2) ||
		runs3[1].(map[string]any)["seq"] != float64(3) ||
		runs3[2].(map[string]any)["seq"] != float64(4) {
		t.Errorf("p3 runs = %v, want seqs [2 3 4]", runs3)
	}

	// Page 4: before=2 -> run 1. Next cursor should be omitted (end of history).
	status, p4 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=3&before=2")
	if status != http.StatusOK {
		t.Fatalf("p4 status = %d, want 200: %v", status, p4)
	}
	if p4["count"] != float64(1) {
		t.Errorf("p4 count = %v, want 1", p4["count"])
	}
	if p4["next"] != nil {
		t.Errorf("p4 next = %v, want nil (omitted at genesis)", p4["next"])
	}
	runs4 := p4["runs"].([]any)
	if runs4[0].(map[string]any)["seq"] != float64(1) {
		t.Errorf("p4 run = %v, want seq 1", runs4[0])
	}

	// Page 5: requesting before=1 yields empty history and no next.
	status, p5 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=3&before=1")
	if status != http.StatusOK {
		t.Fatalf("p5 status = %d, want 200: %v", status, p5)
	}
	if p5["count"] != float64(0) {
		t.Errorf("p5 count = %v, want 0", p5["count"])
	}
	if p5["next"] != nil {
		t.Errorf("p5 next = %v, want nil on empty page", p5["next"])
	}
}

// TestTrendCursorBoundaryAtPageEdge pins boundary edge cases:
// exact page size matches, single-item remnants, and cursor beyond tip.
func TestTrendCursorBoundaryAtPageEdge(t *testing.T) {
	base := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	makeSeeds := func(n int) []trendSeed {
		s := make([]trendSeed, 0, n)
		for i := 0; i < n; i++ {
			s = append(s, trendSeed{
				at:        base.Add(time.Duration(i) * 6 * time.Hour),
				integrity: "DIRECT", mid: "1350", source: "currency-api",
				loss: "25.00", verdict: "UNUSABLE",
			})
		}
		return s
	}

	// Case 1: Exact limit match. 3 records with limit=3.
	// All records returned in page 1. No older records exist. Next must be omitted.
	t.Run("exact page edge has no next", func(t *testing.T) {
		srv := trendServer(t, seedTrendStore(t, makeSeeds(3)))
		status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=3")
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200: %v", status, body)
		}
		if body["count"] != float64(3) {
			t.Errorf("count = %v, want 3", body["count"])
		}
		if body["next"] != nil {
			t.Errorf("next = %v, want nil when all runs fit on the page", body["next"])
		}
	})

	// Case 2: limit + 1 items. 4 records with limit=3.
	// Page 1 gets seq [2 3 4] and next=2. Page 2 gets seq [1] and next=nil.
	t.Run("limit plus one boundary", func(t *testing.T) {
		srv := trendServer(t, seedTrendStore(t, makeSeeds(4)))
		status, p1 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=3")
		if status != http.StatusOK {
			t.Fatalf("p1 status = %d, want 200: %v", status, p1)
		}
		if p1["count"] != float64(3) {
			t.Errorf("p1 count = %v, want 3", p1["count"])
		}
		if p1["next"] != float64(2) {
			t.Errorf("p1 next = %v, want 2", p1["next"])
		}

		status, p2 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=3&before=2")
		if status != http.StatusOK {
			t.Fatalf("p2 status = %d, want 200: %v", status, p2)
		}
		if p2["count"] != float64(1) {
			t.Errorf("p2 count = %v, want 1", p2["count"])
		}
		if p2["next"] != nil {
			t.Errorf("p2 next = %v, want nil at end", p2["next"])
		}
		runs := p2["runs"].([]any)
		if runs[0].(map[string]any)["seq"] != float64(1) {
			t.Errorf("p2 run = %v, want seq 1", runs[0])
		}
	})

	// Case 3: limit = 1 walks record by record.
	t.Run("limit of one single-step walk", func(t *testing.T) {
		srv := trendServer(t, seedTrendStore(t, makeSeeds(3)))
		// Step 1: latest (seq 3), next=3
		status, s1 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=1")
		if status != http.StatusOK || s1["next"] != float64(3) {
			t.Fatalf("s1 next = %v, want 3", s1["next"])
		}
		// Step 2: before=3 -> seq 2, next=2
		status, s2 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=1&before=3")
		if status != http.StatusOK || s2["next"] != float64(2) {
			t.Fatalf("s2 next = %v, want 2", s2["next"])
		}
		// Step 3: before=2 -> seq 1, next=nil
		status, s3 := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=1&before=2")
		if status != http.StatusOK || s3["next"] != nil {
			t.Fatalf("s3 next = %v, want nil", s3["next"])
		}
	})

	// Case 4: cursor beyond highest sequence returns the most recent runs up to limit.
	t.Run("cursor beyond head seq", func(t *testing.T) {
		srv := trendServer(t, seedTrendStore(t, makeSeeds(4)))
		status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=2&before=100")
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200: %v", status, body)
		}
		if body["count"] != float64(2) {
			t.Errorf("count = %v, want 2", body["count"])
		}
		if body["next"] != float64(3) {
			t.Errorf("next = %v, want 3", body["next"])
		}
		runs := body["runs"].([]any)
		if runs[0].(map[string]any)["seq"] != float64(3) || runs[1].(map[string]any)["seq"] != float64(4) {
			t.Errorf("runs = %v, want seqs [3 4]", runs)
		}
	})

	// Case 5: Single run store.
	t.Run("single run store has no next", func(t *testing.T) {
		srv := trendServer(t, seedTrendStore(t, makeSeeds(1)))
		status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=5")
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200: %v", status, body)
		}
		if body["count"] != float64(1) {
			t.Errorf("count = %v, want 1", body["count"])
		}
		if body["next"] != nil {
			t.Errorf("next = %v, want nil for single run", body["next"])
		}
	})
}

// buildTrendSeeds returns n runs, oldest first, each carrying divergencePct
// where wantDivergence[i] is true and empty otherwise — simulating a mix of
// cross-checked and SINGLE-provider runs.
func buildTrendSeeds(n int, divergencePct string, wantDivergence func(i int) bool) []trendSeed {
	base := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	seeds := make([]trendSeed, 0, n)
	for i := 0; i < n; i++ {
		s := trendSeed{
			at:        base.Add(time.Duration(i) * 6 * time.Hour),
			integrity: "DIRECT", mid: "1350", source: "currency-api",
			loss: "5.00", verdict: "FAIR",
		}
		if wantDivergence(i) {
			s.divergencePct = divergencePct
		}
		seeds = append(seeds, s)
	}
	return seeds
}

// TestTrendDivergenceStatsIsAlwaysPresent covers the case with no store and
// the case with an empty store: divergence_stats must still appear, reported
// as undetermined rather than left off the response for a client to infer
// from its absence.
func TestTrendDivergenceStatsIsAlwaysPresent(t *testing.T) {
	empty, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, store := range map[string]runstore.Store{"empty store": empty, "nil store": nil} {
		t.Run(name, func(t *testing.T) {
			srv := trendServer(t, store)
			status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200: %v", status, body)
			}
			stats, ok := body["divergence_stats"].(map[string]any)
			if !ok {
				t.Fatal("divergence_stats must always be present, even with no history")
			}
			if stats["determined"] != false {
				t.Errorf("determined = %v, want false with no runs", stats["determined"])
			}
			if stats["observation_count"] != float64(0) {
				t.Errorf("observation_count = %v, want 0", stats["observation_count"])
			}
			if stats["reason"] == nil || stats["reason"] == "" {
				t.Error("expected a reason explaining why divergence could not be determined")
			}
		})
	}
}

// TestTrendDivergenceStatsUndeterminedBelowMinimumSample pins that a handful
// of divergence-bearing runs is reported as undetermined rather than a mean
// that looks precise but is not meaningful — the same discipline
// analysis.AnalyzeDecimal already enforces, now reachable over the API.
func TestTrendDivergenceStatsUndeterminedBelowMinimumSample(t *testing.T) {
	seeds := buildTrendSeeds(10, "1.50", func(i int) bool { return true })
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	stats, ok := body["divergence_stats"].(map[string]any)
	if !ok {
		t.Fatal("expected a divergence_stats object")
	}
	if stats["observation_count"] != float64(10) {
		t.Errorf("observation_count = %v, want 10", stats["observation_count"])
	}
	if stats["determined"] != false {
		t.Error("expected undetermined with only 10 divergence observations")
	}
	if stats["mean_pct"] != nil {
		t.Error("mean_pct must be absent when undetermined, not a misleadingly precise figure")
	}
}

// TestTrendDivergenceStatsSkipsRunsWithNoDivergence is the test named in the
// issue: a corridor whose providers increasingly disagree is a fact about
// the benchmark, and a run scored against a single provider has nothing to
// contribute to that fact. Mixing 30 divergence-bearing runs with 10
// SINGLE-provider runs must produce observation_count 30, not 40, and must
// cross the minimum-sample threshold to a determined result.
func TestTrendDivergenceStatsSkipsRunsWithNoDivergence(t *testing.T) {
	seeds := buildTrendSeeds(40, "2.00", func(i int) bool { return i < 30 })
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	stats, ok := body["divergence_stats"].(map[string]any)
	if !ok {
		t.Fatal("expected a divergence_stats object")
	}
	if stats["observation_count"] != float64(30) {
		t.Errorf("observation_count = %v, want 30 (40 runs, 10 with no divergence to report)",
			stats["observation_count"])
	}
	if stats["determined"] != true {
		t.Errorf("determined = %v, want true with 30 divergence observations", stats["determined"])
	}
	if stats["mean_pct"] != "2.0000" {
		t.Errorf("mean_pct = %v, want 2.0000 (every divergence-bearing run reported 2.00)", stats["mean_pct"])
	}
	if stats["first_at"] != "2026-08-01T00:00:00Z" {
		t.Errorf("first_at = %v, want first divergence timestamp", stats["first_at"])
	}
	if stats["last_at"] != "2026-08-08T06:00:00Z" {
		t.Errorf("last_at = %v, want last divergence timestamp", stats["last_at"])
	}
}

// TestTrendDivergenceStatsTrendReasonBetweenMeanAndTrend pins #1055: with 30
// to 59 divergence observations the mean and spread are determined but no
// trend is produced, so trend_reason must say why. With 60 a trend is produced
// and trend_reason must be absent.
func TestTrendDivergenceStatsTrendReasonBetweenMeanAndTrend(t *testing.T) {
	seeds := buildTrendSeeds(45, "2.00", func(i int) bool { return true })
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	stats, ok := body["divergence_stats"].(map[string]any)
	if !ok {
		t.Fatal("expected a divergence_stats object")
	}
	if stats["determined"] != true {
		t.Fatalf("determined = %v, want true with 45 divergence observations", stats["determined"])
	}
	if stats["trend_direction"] != nil {
		t.Errorf("trend_direction = %v, want absent with 45 observations", stats["trend_direction"])
	}
	want := "trend needs 60 observations; 45 recorded"
	if stats["trend_reason"] != want {
		t.Errorf("trend_reason = %v, want %q", stats["trend_reason"], want)
	}

	full := buildTrendSeeds(60, "2.00", func(i int) bool { return true })
	srv = trendServer(t, seedTrendStore(t, full))
	status, body = getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	stats, ok = body["divergence_stats"].(map[string]any)
	if !ok {
		t.Fatal("expected a divergence_stats object")
	}
	if stats["trend_reason"] != nil {
		t.Errorf("trend_reason = %v, want absent once a trend is produced", stats["trend_reason"])
	}
}

// TestTrendDivergenceStatsMalformedValueIsAnError pins the "nothing is ever
// synthesised to fill a gap" constraint at this boundary: a stored
// divergence_pct that fails to parse is a corrupt record, not a missing
// observation, and must fail the request rather than silently drop the run
// or report a plausible-looking number.
func TestTrendDivergenceStatsMalformedValueIsAnError(t *testing.T) {
	seeds := buildTrendSeeds(1, "not-a-decimal", func(i int) bool { return true })
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for a corrupt stored divergence_pct: %v", status, body)
	}
	if body["error"] == nil {
		t.Error("expected an error message")
	}
}

// TestTrendDivergenceStatsNegativeValueIsAnError covers the same defect class
// as the malformed-value test above: DivergencePct is a magnitude and cannot
// legitimately be negative, so a stored negative figure must fail the
// request rather than be allowed to quietly pull the reported mean down.
func TestTrendDivergenceStatsNegativeValueIsAnError(t *testing.T) {
	seeds := buildTrendSeeds(1, "-2.50", func(i int) bool { return true })
	srv := trendServer(t, seedTrendStore(t, seeds))

	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC")
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for a corrupt stored divergence_pct: %v", status, body)
	}
	if body["error"] == nil {
		t.Error("expected an error message")
	}
}

// TestTrendMoneyCrossesTheWireAsStrings guards the float64 invariant at the
// trend boundary, the same way the measurement endpoint is guarded.
func TestTrendMoneyCrossesTheWireAsStrings(t *testing.T) {
	base := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	srv := trendServer(t, seedTrendStore(t, []trendSeed{{
		at: base, integrity: "DIRECT", mid: "1350.00", source: "currency-api",
		loss: "25.00", verdict: "UNUSABLE",
	}}))

	resp, err := httpGet(srv.URL + "/api/corridor/trend?to=NGNC")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var body map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}

	var runs []map[string]json.RawMessage
	if err := json.Unmarshal(body["runs"], &runs); err != nil {
		t.Fatalf("decoding runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}

	var rungs []json.RawMessage
	if err := json.Unmarshal(runs[0]["rungs"], &rungs); err != nil {
		t.Fatalf("decoding rungs: %v", err)
	}
	var rung map[string]json.RawMessage
	_ = json.Unmarshal(rungs[0], &rung)

	var ref map[string]json.RawMessage
	_ = json.Unmarshal(runs[0]["reference"], &ref)

	for field, raw := range map[string]json.RawMessage{
		"floor_loss_pct": runs[0]["floor_loss_pct"],
		"worst_loss_pct": runs[0]["worst_loss_pct"],
		"reference.mid":  ref["mid"],
		"rung.loss_pct":  rung["loss_pct"],
	} {
		if !strings.HasPrefix(string(raw), `"`) {
			t.Errorf("%s = %s, want a quoted string so clients cannot parse it as a float", field, raw)
		}
	}
}

// TestTrendRejectsOtherMethods pins that the endpoint is a read.
func TestTrendRejectsOtherMethods(t *testing.T) {
	srv := trendServer(t, nil)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/api/corridor/trend?to=NGNC", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d, want 405", resp.StatusCode)
	}
}

// TestUITrendIsSelfContained guards the trend view the way TestUIIsServed
// guards the page: it must read from this server only, and it must say what
// its data is. A chart that implied a continuous series out of irregular
// snapshots would be the one dishonesty this project exists to refuse, so
// the honesty caption is pinned too.
func TestUITrendIsSelfContained(t *testing.T) {
	page := uiSource(t)

	for _, want := range []string{
		"/api/corridor/trend",                          // the endpoint the trend reads
		"unusable above",                               // the 20% threshold, as on the live curve
		"irregular snapshots, not a continuous series", // the honesty caption
		"scored_against",                               // which mid a run was scored against
		"prefers-color-scheme",                         // the trend must live in the theme
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the trend view lacks %q; it would render incompletely or mislead", want)
		}
	}
}

func TestTrendShowsCorrectedRecordsWithBothValues(t *testing.T) {
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	corridor := "USDC-NGNC"
	ctx := context.Background()

	// Run 1: original buggy run
	r1 := &runstore.Record{
		Corridor:     corridor,
		RecordedAt:   time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC),
		Integrity:    "DIRECT",
		FloorLossPct: "80.00", // buggy value
		WorstLossPct: "95.00",
		Finding:      "Original faulty calculation",
		Reference: runstore.Reference{
			Mid:           "1500.00",
			Source:        "currency-api",
			AsOf:          "2026-11-20T10:00:00Z",
			ScoredAgainst: "currency-api",
		},
		Rungs: []runstore.Rung{{
			SendAmount: "0.1", Priced: true, Integrity: "DIRECT",
			ReceiveAmount: "30", EffectiveRate: "300", LossPct: "80.00",
		}},
	}
	if err := st.Append(ctx, r1); err != nil {
		t.Fatalf("Append r1: %v", err)
	}

	// Run 2: correction record targeting run 1
	r2 := &runstore.Record{
		Corridor:     corridor,
		RecordedAt:   time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
		Integrity:    "DIRECT",
		FloorLossPct: "20.00", // corrected value
		WorstLossPct: "25.00",
		Finding:      "Corrected calculation",
		Reference: runstore.Reference{
			Mid:           "1500.00",
			Source:        "currency-api",
			AsOf:          "2026-11-20T10:00:00Z",
			ScoredAgainst: "currency-api",
		},
		Correction: &runstore.Correction{
			TargetSeq: 1,
			Reason:    "fixed decimal precision error in quote calculation",
		},
		Rungs: []runstore.Rung{{
			SendAmount: "0.1", Priced: true, Integrity: "DIRECT",
			ReceiveAmount: "120", EffectiveRate: "1200", LossPct: "20.00",
		}},
	}
	if err := st.Append(ctx, r2); err != nil {
		t.Fatalf("Append r2: %v", err)
	}

	api := trendServer(t, st)
	resp, err := httpGet(api.URL + "/api/corridor/trend?to=NGNC")
	if err != nil {
		t.Fatalf("GET /api/corridor/trend: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", resp.StatusCode)
	}

	var data TrendJSON
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		t.Fatalf("decoding trend JSON: %v", err)
	}

	if len(data.Runs) != 2 {
		t.Fatalf("expected 2 runs, got %d", len(data.Runs))
	}

	// Run 1: original record should reflect that it was corrected and show both values
	run1 := data.Runs[0]
	if run1.Correction == nil {
		t.Fatalf("expected run 1 to have Correction metadata, got nil")
	}
	if !run1.Correction.Corrected {
		t.Errorf("expected run 1 Correction.Corrected == true")
	}
	if run1.Correction.CorrectedBySeq != 2 {
		t.Errorf("expected CorrectedBySeq == 2, got %d", run1.Correction.CorrectedBySeq)
	}
	if run1.Correction.OriginalFloorLossPct != "80.00" {
		t.Errorf("expected OriginalFloorLossPct 80.00, got %s", run1.Correction.OriginalFloorLossPct)
	}
	if run1.Correction.CorrectedFloorLossPct != "20.00" {
		t.Errorf("expected CorrectedFloorLossPct 20.00, got %s", run1.Correction.CorrectedFloorLossPct)
	}

	// Run 2: correction record should show that it amends seq 1 and show both values
	run2 := data.Runs[1]
	if run2.Correction == nil {
		t.Fatalf("expected run 2 to have Correction metadata, got nil")
	}
	if !run2.Correction.IsCorrection {
		t.Errorf("expected run 2 Correction.IsCorrection == true")
	}
	if run2.Correction.TargetSeq != 1 {
		t.Errorf("expected TargetSeq == 1, got %d", run2.Correction.TargetSeq)
	}
	if run2.Correction.OriginalFloorLossPct != "80.00" {
		t.Errorf("expected OriginalFloorLossPct 80.00, got %s", run2.Correction.OriginalFloorLossPct)
	}
	if run2.Correction.CorrectedFloorLossPct != "20.00" {
		t.Errorf("expected CorrectedFloorLossPct 20.00, got %s", run2.Correction.CorrectedFloorLossPct)
	}
}
