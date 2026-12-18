package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/refrate"
	"github.com/Wayfare-labs/wayfare/route"
	"github.com/Wayfare-labs/wayfare/runstore"
)

// deadServer builds an API whose upstream Horizon is unreachable, so every
// live measurement fails.
func deadServer(t *testing.T, store runstore.Store) *httptest.Server {
	t.Helper()

	// A server that closes immediately: any request to it fails at the
	// transport, which is what an upstream outage looks like.
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	s := &Server{
		Engine: newEngine(deadURL, "1350"),
		Store:  store,
	}
	api := httptest.NewServer(s.Handler())
	t.Cleanup(api.Close)
	return api
}

func newEngine(horizonURL, mid string) *route.Engine {
	return &route.Engine{
		DEX: dexClientAt(horizonURL),
		RefRate: refrate.NewStatic(map[string]decimal.Decimal{
			"USD/NGN": decimal.RequireFromString(mid),
		}),
	}
}

// storedRun appends one record for USDC-NGNC, recorded at the given time.
func storedRun(t *testing.T, dir string, at time.Time) runstore.Store {
	t.Helper()
	st, err := runstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := &runstore.Record{
		RecordedAt: at,
		Corridor:   "USDC-NGNC",
		Integrity:  "DIRECT",
		Reference: runstore.Reference{
			Mid: "1350.2568", Source: "currency-api",
			AsOf: at.UTC().Format(time.RFC3339), ScoredAgainst: "currency-api",
		},
		FloorLossPct: "25.02", FloorSize: "0.1",
		WorstLossPct: "97.68", WorstSize: "5000",
		Recommended: nil,
		Finding:     "No usable size.",
		Rungs: []runstore.Rung{{
			SendAmount: "0.1", Priced: true, Integrity: "DIRECT",
			ReceiveAmount: "102.78", EffectiveRate: "1027.84",
			LossPct: "24.65", Verdict: "UNUSABLE", Path: "USDC -> NGNC",
		}},
	}
	if err := st.Append(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	return st
}

// TestStaleReadingIsLabelled is the core of the stale contract. A stored
// reading may be served when a live measurement fails, but it must be
// impossible to mistake for a fresh one.
func TestStaleReadingIsLabelled(t *testing.T) {
	recorded := time.Now().UTC().Add(-6 * time.Hour)
	srv := deadServer(t, storedRun(t, t.TempDir(), recorded))

	status, body := getJSON(t, srv.URL+"/api/corridor?to=NGNC&sizes=100")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 when history can be served: %v", status, body)
	}

	live, present := body["live"]
	if !present {
		t.Fatal("the live field must always be present, so its absence cannot be read as freshness")
	}
	if live != false {
		t.Errorf("live = %v, want false for a reading served from history", live)
	}

	stale, ok := body["stale"].(map[string]any)
	if !ok {
		t.Fatal("a non-live response must carry a stale envelope")
	}
	if stale["recorded_at"] == nil || stale["recorded_at"] == "" {
		t.Error("stale.recorded_at must name when the reading was taken")
	}
	age, _ := stale["age_seconds"].(float64)
	if age < 5*3600 || age > 7*3600 {
		t.Errorf("stale.age_seconds = %v, want roughly 6h", age)
	}
	if got, _ := stale["age_human"].(string); !strings.Contains(got, "h ago") {
		t.Errorf("stale.age_human = %q, want a human age like \"6h ago\"", got)
	}

	// The figures are the stored ones, not invented.
	if body["floor_loss_pct"] != "25.02" {
		t.Errorf("floor_loss_pct = %v, want the stored 25.02", body["floor_loss_pct"])
	}
	if body["recommended"] != nil {
		t.Error("a stored null recommendation must stay null on the stale path")
	}
}

func TestStaleUnscoredReadingOmitsLegacyZeroMeasurements(t *testing.T) {
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &runstore.Record{
		RecordedAt: time.Date(2026, 11, 25, 1, 0, 0, 0, time.UTC),
		Corridor:   "USDC-NGNC",
		Integrity:  "DIRECT",
		Reference: runstore.Reference{
			Mid: "1350.2568", Source: "primary",
			SecondaryMid: "135.02568", SecondarySource: "secondary",
			DivergencePct: "900", ScoredAgainst: "primary",
		},
		FloorLossPct: "0.00", FloorSize: "0.1",
		WorstLossPct: "0.00", WorstSize: "5000",
		Finding: "No usable size. Loss against the USD/NGN mid is 0.00%. Every size tested is graded Unusable, so nothing is recommended.",
		Rungs: []runstore.Rung{{
			SendAmount: "0.1", Priced: true, Integrity: "DIRECT",
			ReceiveAmount: "100", EffectiveRate: "1000",
			LossPct: "0", Verdict: "UNKNOWN", Path: "USDC -> NGNC",
		}},
	}
	if err := st.Append(context.Background(), rec); err != nil {
		t.Fatal(err)
	}

	status, body := getJSON(t, deadServer(t, st).URL+"/api/corridor?to=NGNC&sizes=100")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	if body["scored"] != false || body["reference_agreement"] != "MALFUNCTION" {
		t.Errorf("reference state = scored %v, agreement %v; want false/MALFUNCTION",
			body["scored"], body["reference_agreement"])
	}
	for _, field := range []string{"floor_loss_pct", "floor_size", "worst_loss_pct", "worst_size"} {
		if _, ok := body[field]; ok {
			t.Errorf("unscored stale response contains %q: %v", field, body[field])
		}
	}
	finding, _ := body["finding"].(string)
	for _, forbidden := range []string{"Unusable", "0.00%", "Loss against"} {
		if strings.Contains(finding, forbidden) {
			t.Errorf("stale finding contains %q: %s", forbidden, finding)
		}
	}
	if !strings.Contains(finding, "No verdict") {
		t.Errorf("stale finding does not identify the absent verdict: %s", finding)
	}
	rungs, _ := body["rungs"].([]any)
	if len(rungs) != 1 {
		t.Fatalf("rungs = %v, want one rung", body["rungs"])
	}
	rung, _ := rungs[0].(map[string]any)
	quote, _ := rung["quote"].(map[string]any)
	if quote["verdict"] != "UNKNOWN" {
		t.Errorf("stale unscored verdict = %v, want UNKNOWN", quote["verdict"])
	}
	for _, field := range []string{"loss_pct", "loss_amount"} {
		if _, ok := quote[field]; ok {
			t.Errorf("unscored stale quote contains %q: %v", field, quote[field])
		}
	}
}

// TestStaleHTTPServesStoredFindings covers the full history response path for
// issue #112. It is not enough for staleJSON to reconstruct findings in
// isolation: the record conversion and HTTP fallback must preserve the block
// a client uses to explain counterparty facts after a live fetch fails.
func TestStaleHTTPServesStoredFindings(t *testing.T) {
	live := route.WithFindings(
		route.ToCorridorJSON(wellPopulatedLadderResult(), "USD/NGN"),
		findingsFixture(),
	)
	rec := runstore.FromCorridorJSON(live)
	if len(rec.Checks) == 0 && len(rec.Metrics) == 0 {
		t.Fatal("test setup: findings were not carried into the stored record")
	}

	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Append(context.Background(), rec); err != nil {
		t.Fatal(err)
	}

	status, body := getJSON(t, deadServer(t, st).URL+"/api/corridor?to=NGNC&sizes=100")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}

	findings, ok := body["findings"].(map[string]any)
	if !ok {
		t.Fatal("stale response omitted the stored findings block")
	}
	checks, ok := findings["checks"].([]any)
	if !ok || len(checks) != len(live.Findings.Checks) {
		t.Fatalf("stale findings checks = %v, want %d entries", findings["checks"], len(live.Findings.Checks))
	}
	metrics, ok := findings["metrics"].([]any)
	if !ok || len(metrics) != len(live.Findings.Metrics) {
		t.Fatalf("stale findings metrics = %v, want %d entries", findings["metrics"], len(live.Findings.Metrics))
	}
}

// TestStaleServesReferenceFetchedAt covers backlog #7: a stored reading must
// carry reference_fetched_at so a reader can tell how old the benchmark was
// when the reading was taken — a rate reused from the cache is older than the
// measurement itself, and hiding that would make stored history look current.
func TestStaleServesReferenceFetchedAt(t *testing.T) {
	fetchedAt := time.Date(2026, 8, 21, 21, 0, 0, 0, time.UTC)
	recorded := fetchedAt.Add(2 * time.Hour)

	// A record that carries the fetch timestamp: the field must round-trip.
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &runstore.Record{
		RecordedAt: recorded,
		Corridor:   "USDC-NGNC",
		Integrity:  "DIRECT",
		Reference: runstore.Reference{
			Mid: "1350.2568", Source: "currency-api",
			AsOf:      "2026-08-21T00:00:00Z",
			FetchedAt: fetchedAt.UTC().Format(time.RFC3339),
		},
		FloorLossPct: "25.02", FloorSize: "0.1",
		WorstLossPct: "97.68", WorstSize: "5000",
		Finding: "No usable size.",
		Rungs:   []runstore.Rung{},
	}
	if err := st.Append(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	srv := deadServer(t, st)
	_, body := getJSON(t, srv.URL+"/api/corridor?to=NGNC&sizes=100")

	want := fetchedAt.UTC().Format(time.RFC3339)
	if got, _ := body["reference_fetched_at"].(string); got != want {
		t.Errorf("reference_fetched_at = %q, want %q", got, want)
	}

	// A record without it (a pre-Version-3 chain) must omit the field, not
	// invent a timestamp — an absent benchmark age is unknown, and claiming
	// one would be the default-to-current failure in a new place.
	st2, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recNoFetch := *rec
	recNoFetch.Reference.FetchedAt = ""
	if err := st2.Append(context.Background(), &recNoFetch); err != nil {
		t.Fatal(err)
	}
	srv2 := deadServer(t, st2)
	_, body2 := getJSON(t, srv2.URL+"/api/corridor?to=NGNC&sizes=100")
	if _, present := body2["reference_fetched_at"]; present {
		t.Error("reference_fetched_at present on a record that never stored one; " +
			"an unknown benchmark age must stay absent")
	}
}

// TestStaleReconstructsReferenceRoundTrip covers the reason for the
// reference_agreement/scored gap on the stale path: staleJSON was leaving
// ReferenceAgreement at "" and Scored at its zero value, so every
// history-served corridor read as unscored even when the providers agreed.
// The record carries everything needed to reconstruct the state — ScoredAgainst
// records whether verdicts were derived at all, and DivergencePct plus the
// as-of stamps decide the band — so the round trip must reproduce AGREE,
// DISAGREE, SINGLE and MALFUNCTION as they were measured.
func TestStaleReconstructsReferenceRoundTrip(t *testing.T) {
	asOf := time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)

	// Each case is the reference that reconcile would have persisted for that
	// agreement state, through FromCorridorJSON into a stored record.
	base := func() runstore.Record {
		return runstore.Record{
			RecordedAt:   asOf.Add(time.Hour),
			Corridor:     "USDC-NGNC",
			Integrity:    "DIRECT",
			FloorLossPct: "25.02", FloorSize: "0.1",
			WorstLossPct: "97.68", WorstSize: "5000",
			Finding: "No usable size.",
			Rungs:   []runstore.Rung{},
		}
	}

	cases := []struct {
		name       string
		ref        runstore.Reference
		wantAgree  string
		wantScored bool
	}{
		{
			name: "AGREE",
			// Providers agreed within tolerance: divergence below the agree
			// ceiling, scored against the primary.
			ref: runstore.Reference{
				Mid: "1350.2568", Source: "currency-api", AsOf: asOf.Format(time.RFC3339),
				SecondaryMid: "1348.0585", SecondarySource: "exchangerate-api",
				SecondaryAsOf: asOf.Format(time.RFC3339),
				DivergencePct: "0.16", ScoredAgainst: "currency-api",
			},
			wantAgree:  "AGREE",
			wantScored: true,
		},
		{
			name: "DISAGREE",
			// Providers differ beyond the agree ceiling but below malfunction,
			// scored conservatively against one of them.
			ref: runstore.Reference{
				Mid: "1350.2568", Source: "currency-api", AsOf: asOf.Format(time.RFC3339),
				SecondaryMid: "1417.7696", SecondarySource: "exchangerate-api",
				SecondaryAsOf: asOf.Format(time.RFC3339),
				DivergencePct: "5.00", ScoredAgainst: "currency-api",
			},
			wantAgree:  "DISAGREE",
			wantScored: true,
		},
		{
			name: "SINGLE",
			// Only one provider answered: usable and uncorroborated, scored
			// against it.
			ref: runstore.Reference{
				Mid: "1350.2568", Source: "currency-api", AsOf: asOf.Format(time.RFC3339),
				ScoredAgainst: "currency-api",
			},
			wantAgree:  "SINGLE",
			wantScored: true,
		},
		{
			name: "MALFUNCTION",
			// Providers diverge beyond the malfunction threshold: a broken
			// feed, nothing scored against either.
			ref: runstore.Reference{
				Mid: "1350.2568", Source: "currency-api", AsOf: asOf.Format(time.RFC3339),
				SecondaryMid: "1620.3081", SecondarySource: "exchangerate-api",
				SecondaryAsOf: asOf.Format(time.RFC3339),
				DivergencePct: "20.00",
			},
			wantAgree:  "MALFUNCTION",
			wantScored: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := base()
			rec.Reference = tc.ref
			out := staleJSON(&rec, "USD/NGN", time.Now().UTC())
			if out.ReferenceAgreement != tc.wantAgree {
				t.Errorf("reference_agreement = %q, want %q", out.ReferenceAgreement, tc.wantAgree)
			}
			if out.Scored != tc.wantScored {
				t.Errorf("scored = %v, want %v for %s", out.Scored, tc.wantScored, tc.name)
			}
		})
	}
}

// TestStaleReferenceHasExplicitUnknownWhenUnrecordable pins the other half of
// the contract: a record that genuinely cannot answer (no divergence recorded)
// must report an explicit UNKNOWN, never "" and never a guessed band.
func TestStaleReferenceHasExplicitUnknownWhenUnrecordable(t *testing.T) {
	// A secondary exists but no divergence was recorded — an older record
	// predating the cross-check, or a corrupted one. The record cannot say
	// whether the providers agreed, so it says so.
	rec := runstore.Record{
		RecordedAt: time.Date(2026, 8, 21, 1, 0, 0, 0, time.UTC),
		Corridor:   "USDC-NGNC", Integrity: "DIRECT",
		FloorLossPct: "25.02", FloorSize: "0.1",
		WorstLossPct: "97.68", WorstSize: "5000",
		Finding: "No usable size.", Rungs: []runstore.Rung{},
		Reference: runstore.Reference{
			Mid: "1350.2568", Source: "currency-api", AsOf: "2026-08-21T00:00:00Z",
			SecondaryMid: "1348.0585", SecondarySource: "exchangerate-api",
		},
	}

	out := staleJSON(&rec, "USD/NGN", time.Now().UTC())
	if out.ReferenceAgreement != "UNKNOWN" {
		t.Errorf("reference_agreement = %q, want explicit UNKNOWN for an unrecordable band", out.ReferenceAgreement)
	}
}

// TestNoHistoryIsAnErrorNotANumber is the other half, and the more important
// one. With nothing stored, a failed measurement must error rather than return
// a plausible figure.
func TestNoHistoryIsAnErrorNotANumber(t *testing.T) {
	empty, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := deadServer(t, empty)

	status, body := getJSON(t, srv.URL+"/api/corridor?to=NGNC&sizes=100")
	if status == http.StatusOK {
		t.Fatalf("status = 200 with no history and no live measurement; body: %v", body)
	}
	if body["error"] == nil {
		t.Error("expected an error message rather than a measurement-shaped body")
	}
	for _, forbidden := range []string{"floor_loss_pct", "rungs", "finding"} {
		if _, present := body[forbidden]; present {
			t.Errorf("error response carries %q; it must not resemble a measurement", forbidden)
		}
	}
}

// TestNilStoreBehavesAsBefore pins that history is optional: a server without
// one errors on a failed measurement exactly as it did before the store
// existed.
func TestNilStoreBehavesAsBefore(t *testing.T) {
	srv := deadServer(t, nil)

	status, body := getJSON(t, srv.URL+"/api/corridor?to=NGNC&sizes=100")
	if status == http.StatusOK {
		t.Errorf("status = 200 with no store configured; body: %v", body)
	}
}

// TestLiveMeasurementIsMarkedLive is the control. Without it, a server that
// always reported live:false would pass the tests above.
func TestLiveMeasurementIsMarkedLive(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	resp, err := httpGet(srv.URL + "/api/corridor?to=NGNC&sizes=100")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}

	if body["live"] != true {
		t.Errorf("live = %v, want true for a fresh measurement", body["live"])
	}
	if _, present := body["stale"]; present {
		t.Error("a live measurement must not carry a stale envelope")
	}
}

// TestStaleShapeMatchesLiveShape checks the two documents parse the same way.
// A different shape would mean every consumer needed two parsers, and the one
// that forgot would render a six-hour-old reading as current.
func TestStaleShapeMatchesLiveShape(t *testing.T) {
	staleSrv := deadServer(t, storedRun(t, t.TempDir(), time.Now().UTC().Add(-time.Hour)))
	_, staleBody := getJSON(t, staleSrv.URL+"/api/corridor?to=NGNC&sizes=100")

	liveSrv := testServer(t, liveNGNCPaths, "1500")
	_, liveBody := getJSON(t, liveSrv.URL+"/api/corridor?to=NGNC&sizes=100")

	// Every field a client reads off a live document must exist on a stale
	// one, so switching between them needs no special casing.
	for _, field := range []string{
		"send_asset", "receive_asset", "integrity", "reference_mid",
		"reference_source", "floor_loss_pct", "worst_loss_pct",
		"recommended", "finding", "rungs", "measured_at", "live",
	} {
		if _, ok := staleBody[field]; !ok {
			t.Errorf("stale response is missing %q, which a live response carries", field)
		}
		if _, ok := liveBody[field]; !ok {
			t.Errorf("live response is missing %q", field)
		}
	}
}

// TestStaleQuoteCarriesDEXKind pins that a stored quote's kind survives the
// stale path, both for a priced rung and for the recommendation, matching
// route.QuoteJSON.Kind on the live path. See issue #181: conflating an
// anchor's own rails with on-chain DEX execution would misattribute the
// loss, and a stale reading dropping the distinction would be exactly that.
func TestStaleQuoteCarriesDEXKind(t *testing.T) {
	dir := t.TempDir()
	st, err := runstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-3 * time.Hour)
	rec := &runstore.Record{
		RecordedAt: at,
		Corridor:   "USDC-NGNC",
		Integrity:  "DIRECT",
		Reference: runstore.Reference{
			Mid: "1350.2568", Source: "currency-api",
			AsOf: at.Format(time.RFC3339), ScoredAgainst: "currency-api",
		},
		FloorLossPct: "4.46", FloorSize: "100",
		WorstLossPct: "4.46", WorstSize: "100",
		RecommendedSize: "100",
		Finding:         "USDC to NGNC prices directly.",
		Rungs: []runstore.Rung{{
			SendAmount: "100", Priced: true, Integrity: "DIRECT",
			ReceiveAmount: "129000", EffectiveRate: "1290",
			LossPct: "4.46", Verdict: "FAIR", Path: "USDC -> NGNC",
		}},
		Recommended: &runstore.Rung{
			SendAmount: "100", Priced: true, Integrity: "DIRECT",
			ReceiveAmount: "129000", EffectiveRate: "1290",
			LossPct: "4.46", Verdict: "FAIR", Path: "USDC -> NGNC",
		},
	}
	if err := st.Append(context.Background(), rec); err != nil {
		t.Fatal(err)
	}

	srv := deadServer(t, st)
	status, body := getJSON(t, srv.URL+"/api/corridor?to=NGNC&sizes=100")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}

	rungs, _ := body["rungs"].([]any)
	if len(rungs) == 0 {
		t.Fatal("expected at least one rung")
	}
	rung, _ := rungs[0].(map[string]any)
	quote, _ := rung["quote"].(map[string]any)
	if quote == nil {
		t.Fatal("expected the rung to carry a quote")
	}
	if quote["kind"] != "dex" {
		t.Errorf(`rung quote kind = %v, want "dex"`, quote["kind"])
	}

	recommended, _ := body["recommended"].(map[string]any)
	if recommended == nil {
		t.Fatal("expected a recommended quote")
	}
	if recommended["kind"] != "dex" {
		t.Errorf(`recommended kind = %v, want "dex"`, recommended["kind"])
	}
}

// TestHumanAge covers the rendering directly, including the boundaries.
func TestHumanAge(t *testing.T) {
	cases := map[time.Duration]string{
		30 * time.Second: "just now",
		5 * time.Minute:  "5m ago",
		6 * time.Hour:    "6h ago",
		47 * time.Hour:   "47h ago",
		72 * time.Hour:   "3d ago",
	}
	for d, want := range cases {
		if got := humanAge(d); got != want {
			t.Errorf("humanAge(%s) = %q, want %q", d, got, want)
		}
	}
}

// TestUIRendersAllThreeFindingStates guards the distinction in the surface a
// human actually reads.
//
// A UI that showed only pass and fail would render "this anchor publishes no
// SEP-10 endpoint" identically to "this anchor's SEP-10 endpoint is dead" —
// discarding, at the last step, the distinction the whole check contract
// exists to preserve.
func TestUIRendersAllThreeFindingStates(t *testing.T) {
	page := uiSource(t)

	for _, want := range []string{"UNKNOWN", "PASS", "FAIL", "f-unknown", "f-pass", "f-fail"} {
		if !strings.Contains(page, want) {
			t.Errorf("the UI has no %q state; findings would render incompletely", want)
		}
	}

	// The undetermined branch must come first, so a check that did not run
	// cannot fall through into the passed/failed comparison.
	unknownAt := strings.Index(page, "!c.determined")
	passedAt := strings.Index(page, "c.passed")
	if unknownAt == -1 || passedAt == -1 || unknownAt > passedAt {
		t.Error("the UI tests c.passed before c.determined; an undetermined check " +
			"would be rendered as a failure")
	}

	// It must also say that undetermined is not a failure, since that is the
	// least intuitive part of the model.
	if !strings.Contains(page, "Undetermined is not a failure") {
		t.Error("the UI does not explain that undetermined is not a failure")
	}
}

// TestUIRendersMetrics guards the metric surface the way the finding states
// are guarded. Metrics are a different shape from checks — a value with a
// unit, not a verdict — and an undetermined metric must not look like a
// failed check.
func TestUIRendersMetrics(t *testing.T) {
	page := uiSource(t)

	// The renderer must read f.metrics at all, and every metric must reach
	// the page as a value with its unit.
	for _, want := range []string{
		"function metrics", "f.metrics",
		"m-value", "m-unit", "m-state", "m-unknown", "UNDETERMINED",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the UI has no %q; metrics would render incompletely", want)
		}
	}

	// An undetermined metric shows its reason in place of the value, so the
	// undetermined branch must come first — a metric that did not produce a
	// value must never fall through into the value renderer.
	undeterminedAt := strings.Index(page, "!m.determined")
	valueAt := strings.Index(page, "m.value")
	if undeterminedAt == -1 || valueAt == -1 || undeterminedAt > valueAt {
		t.Error("the UI renders a metric value before testing m.determined; " +
			"an undetermined metric would render as though it had a value")
	}

	// The panel is absent, not empty, when no metrics were run.
	if !strings.Contains(page, "f.metrics.length") {
		t.Error("the metrics panel is not gated on metrics existing; it would render empty")
	}

	// Evidence source and timestamp must be reachable for each metric.
	if !strings.Contains(page, "m.observed_at") || !strings.Contains(page, "e.observed_at") {
		t.Error("the UI does not surface a metric's evidence source and timestamp")
	}

	// No metric is graded. No threshold exists for any of them, and the panel
	// must say so rather than let a colour imply a verdict.
	if !strings.Contains(page, "No threshold") {
		t.Error("the UI does not say that metrics carry no threshold")
	}
}

// TestStaleJSONRecoversDefinitionalReferenceKind pins that a stored same-peg
// reading, which carries no kind field, reads back as definitional rather
// than being presented as an observed market rate.
func TestStaleJSONRecoversDefinitionalReferenceKind(t *testing.T) {
	rec := runstore.Record{
		Corridor: "USDC->PYUSD", Integrity: "DIRECT",
		FloorLossPct: "0.00", FloorSize: "0.1",
		WorstLossPct: "0.00", WorstSize: "5000",
		Finding: "Par.", Rungs: []runstore.Rung{},
		Reference: runstore.Reference{Mid: "1", Source: refrate.DefinitionalSource},
	}
	if got := staleJSON(&rec, "USD/USD", time.Now().UTC()).ReferenceKind; got != "definitional" {
		t.Errorf("reference_kind = %q, want definitional", got)
	}

	rec.Reference = runstore.Reference{Mid: "1350.2568", Source: "currency-api"}
	if got := staleJSON(&rec, "USD/NGN", time.Now().UTC()).ReferenceKind; got != "observed" {
		t.Errorf("reference_kind = %q, want observed", got)
	}
}

// TestStaleReplayOfUnscoredSweepIsNotScored is #913 acceptance: a stored
// MALFUNCTION record built by FromCorridorJSON has no scored_against, and
// staleJSON renders it as scored: false with reference_agreement MALFUNCTION.
func TestStaleReplayOfUnscoredSweepIsNotScored(t *testing.T) {
	rec := runstore.FromCorridorJSON(route.CorridorJSON{
		SendAsset:                route.AssetJSON{Code: "USDC"},
		ReceiveAsset:             route.AssetJSON{Code: "NGNC"},
		Integrity:                "DIRECT",
		ReferenceMid:             "1350.2568",
		ReferenceSource:          "primary",
		ReferenceSecondaryMid:    "135.02568",
		ReferenceSecondarySource: "secondary",
		ReferenceDivergencePct:   "900",
		ReferenceAgreement:       "MALFUNCTION",
		Scored:                   false,
	})
	rec.RecordedAt = time.Now().UTC()
	if rec.Reference.ScoredAgainst != "" {
		t.Fatalf("ScoredAgainst = %q, want empty for an unscored wire document", rec.Reference.ScoredAgainst)
	}
	out := staleJSON(rec, "USD/NGN", time.Now().UTC())
	if out.Scored {
		t.Error("stale replay of an unscored MALFUNCTION record reports scored: true")
	}
	if out.ReferenceAgreement != "MALFUNCTION" {
		t.Errorf("reference_agreement = %q, want MALFUNCTION", out.ReferenceAgreement)
	}
}
