package route_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
	"github.com/Wayfare-labs/wayfare/refrate"
	"github.com/Wayfare-labs/wayfare/route"
	"github.com/Wayfare-labs/wayfare/snapshot"
)

// The integrity taxonomy re-driven from recorded mainnet responses.
//
// route_test.go covers the same states with hand-built path sets, which is
// what a unit test should do. These run the classifier over the actual bodies
// Horizon returned for the three corridors, so the states the project
// publishes are the states its own recorded evidence produces — not just the
// states its fixtures were written to produce.
//
// If these ever disagree with the hand-built cases, the fixtures are wrong.

func loadSnap(t *testing.T, prefix string) *snapshot.Manifest {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join("../testdata/snapshots", prefix+"-*"))
	if err != nil || len(matches) == 0 {
		t.Skipf("no snapshot matching %q; capture one with cmd/ladder -record", prefix)
	}
	m, err := snapshot.Load(matches[0])
	if err != nil {
		t.Fatalf("loading %s: %v", matches[0], err)
	}
	return m
}

// engineOver builds an engine answering only from a snapshot, with the
// reference mid pinned so the assertions are about integrity rather than about
// whatever the rate provider says today.
func engineOver(m *snapshot.Manifest, pair, mid string) *route.Engine {
	return &route.Engine{
		DEX: &dex.Client{
			HorizonURL: "https://horizon.stellar.org",
			HTTPClient: m.HTTPClient(),
		},
		RefRate: refrate.NewStatic(map[string]decimal.Decimal{
			pair: decimal.RequireFromString(mid),
		}),
	}
}

func quoteAt(t *testing.T, e *route.Engine, recv asset.Asset, quoteCode, amount string) *route.Result {
	t.Helper()
	res, err := e.Quote(context.Background(), route.Request{
		SendAsset:      asset.USDC(),
		SendAmount:     decimal.RequireFromString(amount),
		ReceiveAsset:   recv,
		ReferenceBase:  "USD",
		ReferenceQuote: quoteCode,
	})
	if err != nil {
		t.Fatalf("Quote(%s): %v", amount, err)
	}
	return res
}

// TestRecordedNGNCIsDirect: every path reaches NGNC without traversing another
// fiat token, so an independent market exists.
func TestRecordedNGNCIsDirect(t *testing.T) {
	e := engineOver(loadSnap(t, "usdc-ngnc"), "USD/NGN", "1350.2568")

	res := quoteAt(t, e, asset.NGNC(), "NGN", "100")
	if res.Integrity != route.IntegrityDirect {
		t.Errorf("Integrity = %s, want DIRECT (XLM is a bridge asset, not a fiat token)",
			res.Integrity)
	}
	if len(res.DependsOn) != 0 {
		t.Errorf("DependsOn = %v, want empty for a direct corridor", res.DependsOn)
	}
	if res.Recommended != nil {
		t.Error("a corridor measured at a ~54% loss must not be recommended")
	}
}

// TestRecordedGHSCIsDerivative: every recorded path traverses NGNC, at every
// size. This is the case a loss percentage alone cannot express.
func TestRecordedGHSCIsDerivative(t *testing.T) {
	e := engineOver(loadSnap(t, "usdc-ghsc"), "USD/GHS", "11.0912")

	// Checked across the ladder rather than at one size, because the claim
	// is that GHSC has no independent market anywhere — not that it happened
	// to lack one at 100 USDC.
	for _, amount := range []string{"0.1", "1", "100", "5000"} {
		res := quoteAt(t, e, asset.GHSC(), "GHS", amount)

		if res.Integrity != route.IntegrityDerivative {
			t.Errorf("at %s USDC: Integrity = %s, want DERIVATIVE",
				amount, res.Integrity)
			continue
		}
		if len(res.DependsOn) != 1 || res.DependsOn[0].Code != "NGNC" {
			t.Errorf("at %s USDC: DependsOn = %v, want exactly NGNC",
				amount, res.DependsOn)
		}
		if len(res.Quotes) > 0 {
			warnings := strings.Join(res.Quotes[0].Warnings, " ")
			if !strings.Contains(warnings, "derivative corridor") {
				t.Errorf("at %s USDC: quote does not carry the dependency warning: %v",
					amount, res.Quotes[0].Warnings)
			}
		}
	}
}

// TestRecordedKESCHasNoMarket: zero paths at every recorded size. Distinct
// from bad pricing, and the reason a loss grade cannot carry this state.
func TestRecordedKESCHasNoMarket(t *testing.T) {
	e := engineOver(loadSnap(t, "usdc-kesc"), "USD/KES", "129.4263")

	for _, amount := range []string{"0.1", "100", "5000"} {
		res := quoteAt(t, e, asset.KESC(), "KES", amount)

		if res.Integrity != route.IntegrityNoMarket {
			t.Errorf("at %s USDC: Integrity = %s, want NO-MARKET", amount, res.Integrity)
		}
		if len(res.Quotes) != 0 {
			t.Errorf("at %s USDC: got %d quotes, want none", amount, len(res.Quotes))
		}
		if res.Recommended != nil {
			t.Errorf("at %s USDC: Recommended must be nil where there is no market", amount)
		}
		if res.Integrity.Priceable() {
			t.Errorf("at %s USDC: a corridor with no paths must not report as priceable", amount)
		}
	}
}

// TestRecordedNewHopsAreClassifiedFromSnapshots drives the expanded fiat-peg
// registry (#23) over the recorded USDC->NGNC paths. The 2026-08-21
// recording hops through USDZ at 5 USDC, PYUSD at 50 and 100 USDC, AQUA at
// 0.1 and 1, yUSDC at 1, and BTC at 10. USDZ and PYUSD are now registered
// fiat tokens, so those sizes must produce no unregistered-hop note; the
// others must be surfaced by name.
func TestRecordedNewHopsAreClassifiedFromSnapshots(t *testing.T) {
	e := engineOver(loadSnap(t, "usdc-ngnc"), "USD/NGN", "1350.2568")

	// Recorded paths through a now-registered fiat token (USDZ, PYUSD).
	// Before #23 these hops were unregistered and would have been surfaced
	// as a coverage gap; the registry now recognises them.
	for _, amount := range []string{"5", "50", "100"} {
		res := quoteAt(t, e, asset.NGNC(), "NGN", amount)
		if res.Integrity != route.IntegrityDirect {
			t.Errorf("at %s USDC: Integrity = %s, want DIRECT (XLM paths prove "+
				"independence)", amount, res.Integrity)
		}
		if joined := strings.Join(res.Notes, " "); strings.Contains(joined, "Unregistered hop") {
			t.Errorf("at %s USDC: USDZ/PYUSD is registered now, but the result "+
				"still reports an unregistered hop: %v", amount, res.Notes)
		}
	}

	// Recorded paths through tokens that remain unregistered (AQUA, yUSDC,
	// BTC). The coverage gap must be surfaced by name, not silent.
	unknown := map[string][]string{
		"0.1": {"AQUA"},
		"1":   {"AQUA", "yUSDC"},
		"10":  {"BTC"},
	}
	for amount, codes := range unknown {
		res := quoteAt(t, e, asset.NGNC(), "NGN", amount)
		if res.Integrity != route.IntegrityDirect {
			t.Errorf("at %s USDC: Integrity = %s, want DIRECT", amount, res.Integrity)
		}
		joined := strings.Join(res.Notes, " ")
		if !strings.Contains(joined, "Unregistered hop") {
			t.Errorf("at %s USDC: expected an unregistered-hop note, got notes: %v",
				amount, res.Notes)
		}
		for _, code := range codes {
			if !strings.Contains(joined, code) {
				t.Errorf("at %s USDC: note does not name %s: %v", amount, code, res.Notes)
			}
		}
	}
}

// TestRecordedLadderFindingsMatchTheirState checks the ladder-level summary
// each corridor produces, since that string is what the UI and the API lead
// with and is the most likely place for a state to be described as the wrong
// kind of failure.
func TestRecordedLadderFindingsMatchTheirState(t *testing.T) {
	cases := []struct {
		prefix   string
		recv     asset.Asset
		pair     string
		mid      string
		quote    string
		want     route.Integrity
		contains string
	}{
		{"usdc-ngnc", asset.NGNC(), "USD/NGN", "1350.2568", "NGN",
			route.IntegrityDirect, "No usable size"},
		{"usdc-ghsc", asset.GHSC(), "USD/GHS", "11.0912", "GHS",
			route.IntegrityDerivative, "Derivative corridor"},
		{"usdc-kesc", asset.KESC(), "USD/KES", "129.4263", "KES",
			route.IntegrityNoMarket, "absence of a price"},
	}

	for _, tc := range cases {
		t.Run(tc.prefix, func(t *testing.T) {
			m := loadSnap(t, tc.prefix)
			e := engineOver(m, tc.pair, tc.mid)

			res, err := e.Ladder(context.Background(), route.LadderRequest{
				SendAsset:      asset.USDC(),
				ReceiveAsset:   tc.recv,
				Sizes:          route.DefaultSizes,
				ReferenceBase:  "USD",
				ReferenceQuote: tc.quote,
			})
			if err != nil {
				t.Fatalf("Ladder: %v", err)
			}

			if res.Integrity != tc.want {
				t.Errorf("ladder Integrity = %s, want %s", res.Integrity, tc.want)
			}
			if !strings.Contains(res.Finding, tc.contains) {
				t.Errorf("finding = %q, want it to contain %q", res.Finding, tc.contains)
			}
			if res.Viable() {
				t.Errorf("no corridor in the recorded set is viable, but %s reported one",
					tc.prefix)
			}
		})
	}
}

// TestNoMarketIsNotAFailedMeasurement separates the two ways a ladder comes
// back with no prices.
//
// KESC genuinely has no market: Horizon answered, and the answer was that no
// path exists. An unreachable Horizon produces an identically-shaped result —
// no quotes, zero figures — but has learned nothing about the corridor. A
// caller that conflated them would publish "0.00% floor loss" as a measurement
// of the corridor when it was a measurement of the network.
func TestNoMarketIsNotAFailedMeasurement(t *testing.T) {
	m := loadSnap(t, "usdc-kesc")
	e := engineOver(m, "USD/KES", "129.4263")

	res, err := e.Ladder(context.Background(), route.LadderRequest{
		SendAsset:      asset.USDC(),
		ReceiveAsset:   asset.KESC(),
		Sizes:          route.DefaultSizes,
		ReferenceBase:  "USD",
		ReferenceQuote: "KES",
	})
	if err != nil {
		t.Fatalf("Ladder: %v", err)
	}

	if res.Integrity != route.IntegrityNoMarket {
		t.Fatalf("Integrity = %s, want NO-MARKET", res.Integrity)
	}
	if res.Failed() {
		t.Error("a corridor Horizon answered about is a measurement, not a failure; " +
			"reporting it as failed would discard a real finding")
	}
}

// TestUnreachableUpstreamIsAFailedMeasurement is the other side: every request
// failing at the transport must report as a failure even though the engine
// records it as a note rather than an error.
func TestUnreachableUpstreamIsAFailedMeasurement(t *testing.T) {
	e := &route.Engine{
		// A port nothing is listening on.
		DEX: &dex.Client{HorizonURL: "http://127.0.0.1:1"},
		RefRate: refrate.NewStatic(map[string]decimal.Decimal{
			"USD/NGN": decimal.RequireFromString("1350"),
		}),
	}

	res, err := e.Ladder(context.Background(), route.LadderRequest{
		SendAsset:      asset.USDC(),
		ReceiveAsset:   asset.NGNC(),
		Sizes:          []decimal.Decimal{decimal.RequireFromString("100")},
		ReferenceBase:  "USD",
		ReferenceQuote: "NGN",
	})
	if err != nil {
		t.Fatalf("Ladder returned an error: %v", err)
	}

	if !res.Failed() {
		t.Error("every request failed at the transport, but the ladder reports a measurement")
	}
	if res.Integrity != route.IntegrityUnknown {
		t.Errorf("Integrity = %s, want UNKNOWN: nothing was learned about the corridor",
			res.Integrity)
	}
}

type strictSendCounter struct {
	inner http.RoundTripper
	calls int64
}

func (c *strictSendCounter) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path == "/paths/strict-send" {
		atomic.AddInt64(&c.calls, 1)
	}
	return c.inner.RoundTrip(req)
}

type rejectProbeTransport struct {
	inner http.RoundTripper
	probe string
}

func (t *rejectProbeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Query().Get("source_amount") == t.probe {
		return nil, fmt.Errorf("probe rung unavailable")
	}
	return t.inner.RoundTrip(req)
}

func thinWarnings(q route.Quote) []string {
	var out []string
	for _, w := range q.Warnings {
		if strings.HasPrefix(w, "thin liquidity:") {
			out = append(out, w)
		}
	}
	return out
}

func TestDefaultLadderMakesOneStrictSendCallPerRung(t *testing.T) {
	m := loadSnap(t, "usdc-ngnc")
	e := engineOver(m, "USD/NGN", "1350.2568")
	counter := &strictSendCounter{inner: m.Replay()}
	e.DEX = &dex.Client{
		HorizonURL: "https://horizon.stellar.org",
		HTTPClient: &http.Client{Transport: counter},
	}

	res, err := e.Ladder(context.Background(), route.LadderRequest{
		SendAsset:      asset.USDC(),
		ReceiveAsset:   asset.NGNC(),
		ReferenceBase:  "USD",
		ReferenceQuote: "NGN",
	})
	if err != nil {
		t.Fatalf("Ladder: %v", err)
	}
	if got := atomic.LoadInt64(&counter.calls); got != int64(len(route.DefaultSizes)) {
		t.Errorf("strict-send calls = %d, want %d (one per rung)",
			got, len(route.DefaultSizes))
	}
	priced := 0
	for _, rung := range res.Rungs {
		if rung.Priced() {
			priced++
		}
	}
	if priced != len(route.DefaultSizes) {
		t.Errorf("priced rungs = %d, want %d", priced, len(route.DefaultSizes))
	}
}

func TestLadderThinLiquidityWarningsMatchRecordedSingleQuotes(t *testing.T) {
	m := loadSnap(t, "usdc-ngnc")
	e := engineOver(m, "USD/NGN", "1350.2568")

	want := make(map[string]string)
	for _, size := range route.DefaultSizes {
		res := quoteAt(t, e, asset.NGNC(), "NGN", size.String())
		if len(res.Quotes) == 0 {
			t.Fatalf("single Quote at %s priced no route", size)
		}
		want[size.String()] = strings.Join(thinWarnings(res.Quotes[0]), "|")
	}

	ladder, err := e.Ladder(context.Background(), route.LadderRequest{
		SendAsset:      asset.USDC(),
		ReceiveAsset:   asset.NGNC(),
		Sizes:          route.DefaultSizes,
		ReferenceBase:  "USD",
		ReferenceQuote: "NGN",
	})
	if err != nil {
		t.Fatalf("Ladder: %v", err)
	}

	sawWarning := false
	for _, rung := range ladder.Rungs {
		if !rung.Priced() {
			t.Fatalf("rung %s did not price", rung.SendAmount)
		}
		got := strings.Join(thinWarnings(rung.Result.Quotes[0]), "|")
		if got != "" {
			sawWarning = true
		}
		if key := rung.SendAmount.String(); got != want[key] {
			t.Errorf("rung %s warnings = %q, want %q", key, got, want[key])
		}
	}
	if !sawWarning {
		t.Fatal("the recorded snapshot produced no thin-liquidity warning; " +
			"this parity test would prove nothing")
	}
}

func TestLadderOmitsThinLiquidityWarningWhenProbeDidNotPrice(t *testing.T) {
	m := loadSnap(t, "usdc-ngnc")
	e := engineOver(m, "USD/NGN", "1350.2568")
	e.DEX = &dex.Client{
		HorizonURL: "https://horizon.stellar.org",
		HTTPClient: &http.Client{Transport: &rejectProbeTransport{
			inner: m.Replay(),
			probe: "10",
		}},
	}

	res, err := e.Ladder(context.Background(), route.LadderRequest{
		SendAsset:      asset.USDC(),
		ReceiveAsset:   asset.NGNC(),
		Sizes:          route.DefaultSizes,
		ReferenceBase:  "USD",
		ReferenceQuote: "NGN",
	})
	if err != nil {
		t.Fatalf("Ladder: %v", err)
	}

	pricedAboveProbe := 0
	for _, rung := range res.Rungs {
		if !rung.Priced() {
			continue
		}
		if rung.SendAmount.GreaterThan(decimal.NewFromInt(10)) {
			pricedAboveProbe++
		}
		if w := thinWarnings(rung.Result.Quotes[0]); len(w) > 0 {
			t.Errorf("rung %s warned without a priced probe rung: %v", rung.SendAmount, w)
		}
	}
	if pricedAboveProbe == 0 {
		t.Fatal("no rung above the probe priced; the negative case would prove nothing")
	}
}

// unregisteredOnlyTransport filters recorded Horizon path records to keep only
// paths that contain at least one unregistered hop, exercising ADR 012 against
// real recorded mainnet paths (Cleanshave, AQUA, yUSDC, BTC) without any
// direct or XLM-only fallback path.
type unregisteredOnlyTransport struct {
	inner http.RoundTripper
}

func (u *unregisteredOnlyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := u.inner.RoundTrip(req)
	if err != nil || !strings.HasSuffix(req.URL.Path, "/paths/strict-send") {
		return resp, err
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	var payload struct {
		Embedded struct {
			Records []struct {
				Path []struct {
					AssetType   string `json:"asset_type"`
					AssetCode   string `json:"asset_code"`
					AssetIssuer string `json:"asset_issuer"`
				} `json:"path"`
				Raw json.RawMessage `json:"-"`
			} `json:"records"`
		} `json:"_embedded"`
	}
	var generic struct {
		Embedded struct {
			Records []json.RawMessage `json:"records"`
		} `json:"_embedded"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || json.Unmarshal(raw, &generic) != nil {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return resp, nil
	}
	var kept []json.RawMessage
	for i, rec := range payload.Embedded.Records {
		hasUnknown := false
		for _, h := range rec.Path {
			if h.AssetType == "native" {
				continue
			}
			a := asset.Stellar(h.AssetCode, h.AssetIssuer)
			if asset.ClassifyHop(a) == asset.HopUnknown {
				hasUnknown = true
				break
			}
		}
		if hasUnknown {
			kept = append(kept, generic.Embedded.Records[i])
		}
	}
	out, err := json.Marshal(map[string]any{
		"_embedded": map[string]any{"records": kept},
	})
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(out))
	resp.ContentLength = int64(len(out))
	return resp, nil
}

// TestRecordedUnregisteredOnlyPathsReportUnknown drives ADR 012 against the
// recorded mainnet snapshot paths (0.1, 1, 10 USDC) with the verified direct/XLM
// paths removed, confirming that unregistered-only paths report IntegrityUnknown
// rather than DIRECT while still pricing and not reporting Failed().
func TestRecordedUnregisteredOnlyPathsReportUnknown(t *testing.T) {
	m := loadSnap(t, "usdc-ngnc")
	e := &route.Engine{
		DEX: &dex.Client{
			HorizonURL: "https://horizon.stellar.org",
			HTTPClient: &http.Client{Transport: &unregisteredOnlyTransport{inner: m.Replay()}},
		},
		RefRate: refrate.NewStatic(map[string]decimal.Decimal{
			"USD/NGN": decimal.RequireFromString("1350.2568"),
		}),
	}

	sizes := []decimal.Decimal{
		decimal.RequireFromString("0.1"),
		decimal.RequireFromString("1"),
		decimal.RequireFromString("10"),
	}
	lr, err := e.Ladder(context.Background(), route.LadderRequest{
		SendAsset:      asset.USDC(),
		ReceiveAsset:   asset.NGNC(),
		Sizes:          sizes,
		ReferenceBase:  "USD",
		ReferenceQuote: "NGN",
	})
	if err != nil {
		t.Fatalf("Ladder: %v", err)
	}
	if lr.Integrity != route.IntegrityUnknown {
		t.Errorf("ladder Integrity = %s, want UNKNOWN when only unregistered-hop paths exist", lr.Integrity)
	}
	if lr.Failed() {
		t.Error("ladder reported Failed()=true even though Horizon priced every rung")
	}
	for _, r := range lr.Rungs {
		if !r.Priced() {
			t.Errorf("rung %s did not price", r.SendAmount)
		}
		if r.Unmeasured() {
			t.Errorf("rung %s reported Unmeasured()=true despite priced quote", r.SendAmount)
		}
		if r.Result.Integrity != route.IntegrityUnknown {
			t.Errorf("rung %s Integrity = %s, want UNKNOWN", r.SendAmount, r.Result.Integrity)
		}
	}
}
