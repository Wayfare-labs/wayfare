package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/checks"
	"github.com/Wayfare-labs/wayfare/dex"
	"github.com/Wayfare-labs/wayfare/refrate"
	"github.com/Wayfare-labs/wayfare/route"
	"github.com/Wayfare-labs/wayfare/runstore"
)

// liveNGNCPaths is the real Horizon strict-send body for USDC -> NGNC,
// mainnet, 2026-08-04. The XLM-bridged path pays 65,100 NGNC.
const liveNGNCPaths = `{
  "_embedded": {
    "records": [
      {
        "source_asset_type": "credit_alphanum4", "source_asset_code": "USDC",
        "source_asset_issuer": "GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN",
        "source_amount": "100.0000000",
        "destination_asset_type": "credit_alphanum4", "destination_asset_code": "NGNC",
        "destination_asset_issuer": "GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6",
        "destination_amount": "65100.1379550",
        "path": [ { "asset_type": "native" } ]
      }
    ]
  }
}`

const noPaths = `{"_embedded":{"records":[]}}`

func testServer(t *testing.T, horizonBody, mid string) *httptest.Server {
	t.Helper()
	horizon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(horizonBody))
	}))
	t.Cleanup(horizon.Close)

	s := &Server{
		Engine: &route.Engine{
			DEX: &dex.Client{HorizonURL: horizon.URL},
			RefRate: refrate.NewStatic(map[string]decimal.Decimal{
				"USD/NGN": decimal.RequireFromString(mid),
				"USD/GHS": decimal.RequireFromString("11.7625"),
				"USD/KES": decimal.RequireFromString("129.4263"),
			}),
		},
	}
	api := httptest.NewServer(s.Handler())
	t.Cleanup(api.Close)
	return api
}

func rawGet(t *testing.T, url string) (int, []byte) {
	t.Helper()
	resp, err := httpGet(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading %s: %v", url, err)
	}
	return resp.StatusCode, raw
}

func getJSON(t *testing.T, url string) (int, map[string]any) {
	t.Helper()
	resp, err := httpGet(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decoding %s: %v", url, err)
	}
	return resp.StatusCode, body
}

// TestBrokenCorridorReturnsNullRecommendation is the API's headline invariant.
//
// The engine refuses to recommend an unusable route; this proves the refusal
// survives serialisation. A client reading `recommended` must get JSON null,
// not the best-scoring quote demoted to a field it might render anyway.
func TestBrokenCorridorReturnsNullRecommendation(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	status, body := getJSON(t, srv.URL+"/api/corridor?to=NGNC&sizes=100")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}

	rec, present := body["recommended"]
	if !present {
		t.Fatal("the recommended field must always be present, so a client cannot miss it")
	}
	if rec != nil {
		t.Errorf("recommended = %v, want null on a corridor losing 56%% of the money", rec)
	}
	if _, ok := body["recommended_size"]; ok {
		t.Error("recommended_size must be omitted when there is no recommendation")
	}

	finding, _ := body["finding"].(string)
	if !strings.Contains(finding, "No usable size") {
		t.Errorf("finding = %q, want it to state that no size is usable", finding)
	}
}

// TestGoodCorridorIsRecommended is the control: the same pipeline must produce
// a non-null recommendation when the rate is actually acceptable. Without it,
// a server that always returned null would pass the test above.
func TestGoodCorridorIsRecommended(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "660")

	_, body := getJSON(t, srv.URL+"/api/corridor?to=NGNC&sizes=100")
	rec, _ := body["recommended"].(map[string]any)
	if rec == nil {
		t.Fatal("expected a recommendation when the route is within 3% of mid")
	}
	if got := rec["verdict"]; got != "GOOD" {
		t.Errorf("verdict = %v, want GOOD", got)
	}
	if body["recommended_size"] != "100" {
		t.Errorf("recommended_size = %v, want 100", body["recommended_size"])
	}
}

// TestNoMarketIsReportedAsItsOwnState covers the KESC shape: the response must
// say NO-MARKET rather than grading an absent price as merely unusable.
func TestNoMarketIsReportedAsItsOwnState(t *testing.T) {
	srv := testServer(t, noPaths, "1500")

	_, body := getJSON(t, srv.URL+"/api/corridor?to=KESC&sizes=1,100")
	if got := body["integrity"]; got != "NO-MARKET" {
		t.Errorf("integrity = %v, want NO-MARKET", got)
	}
	if body["recommended"] != nil {
		t.Error("recommended must be null when no market exists")
	}

	finding, _ := body["finding"].(string)
	if !strings.Contains(finding, "No market") {
		t.Errorf("finding = %q, want it to name the no-market state", finding)
	}
	if !strings.Contains(finding, "absence of a price") {
		t.Errorf("finding = %q, want absence distinguished from bad pricing", finding)
	}

	rungs, _ := body["rungs"].([]any)
	if len(rungs) != 2 {
		t.Fatalf("expected 2 rungs, got %d", len(rungs))
	}
	for _, r := range rungs {
		rung, _ := r.(map[string]any)
		if rung["priced"] != false {
			t.Error("a no-market rung must report priced=false")
		}
		if rung["integrity"] != "NO-MARKET" {
			t.Errorf("rung integrity = %v, want NO-MARKET", rung["integrity"])
		}
	}
}

// getCorridor fetches a corridor document from an API server and decodes it
// into the shared wire type, so boundary tests walk exactly what a client
// receives: the same JSON, parsed the same way. A money field that crossed
// the wire as a JSON number would fail this decode with a type error.
func getCorridor(t *testing.T, url string) route.CorridorJSON {
	t.Helper()
	resp, err := httpGet(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var doc route.CorridorJSON
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatalf("decoding %s as a corridor document: %v", url, err)
	}
	return doc
}

// assertMoneyFieldsParse is the assertion half of the boundary test: every
// money-valued string a corridor document carries must parse as a decimal.
// The walk is route.MoneyStrings, the single source of truth for which wire
// fields carry money, so one walk guards all three producers of the shape —
// live, stale and cmd/ladder -json.
func assertMoneyFieldsParse(t *testing.T, doc route.CorridorJSON) {
	t.Helper()
	for _, s := range route.MoneyStrings(doc) {
		if _, err := decimal.NewFromString(s); err != nil {
			t.Errorf("money field %q is not a parseable decimal: %v", s, err)
		}
	}
}

// TestMoneyCrossesTheWireAsStrings is the boundary test the README refers
// to: every amount, rate and percentage in a corridor document is a decimal
// string, never a JSON number. It walks the live document (backlog #6); the
// stale and CLI documents are walked by TestStaleDocumentMoneyFieldsParse
// and cmd/ladder's TestLadderDocumentMoneyFieldsParse, using the same
// route.MoneyStrings walk.
func TestMoneyCrossesTheWireAsStrings(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	// A real ladder run against the recorded Horizon fixture, so the walk
	// sees the per-rung quotes and the cost blocks the engine attaches.
	doc := getCorridor(t, srv.URL+"/api/corridor?to=NGNC&sizes=100")
	assertMoneyFieldsParse(t, doc)
}

// TestUnknownQueryParamsAreRejected pins the A5 strictness contract: a typo
// like ?tp=NGNC must be an explicit 400, never a silent measurement of the
// default corridor. Each case is rejected before any asset or size parsing,
// so the error names the parameter, not the value it was meant to carry.
func TestUnknownQueryParamsAreRejected(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	cases := map[string]struct {
		path    string
		wantMsg string
	}{
		"corridor typo": {
			path:    "/api/corridor?tp=NGNC",
			wantMsg: `"tp"`,
		},
		// "pretty" is deliberately NOT listed here: it is a supported
		// parameter with its own test (TestPrettyOptInIndents). An earlier
		// merge left both a test asserting it returns 200 and this one
		// asserting it returns 400, which cannot both hold.
		"corridor extra param": {
			// Deliberately not "pretty": that is a real, supported parameter
			// (the opt-in for indented JSON). Strictness rejects a parameter
			// the endpoint does not know, not one it honours.
			path:    "/api/corridor?to=NGNC&debug=1",
			wantMsg: `"debug"`,
		},
		"corridor multiple unknown": {
			path:    "/api/corridor?to=NGNC&tp=NGNC&fmt=json",
			wantMsg: `"fmt", "tp"`,
		},
		"assets unknown": {
			path:    "/api/assets?foo=bar",
			wantMsg: `"foo"`,
		},
		"healthz unknown": {
			path:    "/healthz?foo=bar",
			wantMsg: `"foo"`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			status, body := getJSON(t, srv.URL+tc.path)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", status)
			}
			msg, _ := body["error"].(string)
			if !strings.Contains(msg, "unknown query parameter") {
				t.Errorf("error = %q, want it to say unknown query parameter", msg)
			}
			if !strings.Contains(msg, tc.wantMsg) {
				t.Errorf("error = %q, want it to name the unknown parameter(s) %s", msg, tc.wantMsg)
			}
		})
	}
}

// TestKnownQueryParamsAreAccepted is the control for the strictness test: the
// documented parameters on each endpoint must still pass. Without it, a
// server that rejected everything would pass the test above.
func TestKnownQueryParamsAreAccepted(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	cases := map[string]string{
		"corridor all params": "/api/corridor?from=USDC&to=NGNC&sizes=100&live=1&pretty=1",
		"corridor default":    "/api/corridor",
		"assets":              "/api/assets",
		"healthz":             "/healthz",
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			status, body := getJSON(t, srv.URL+path)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200: %v", status, body)
			}
		})
	}
}

// TestUnknownAssetIsRejected checks that an unverified asset code is an error
// rather than a guess at an issuer.
func TestUnknownAssetIsRejected(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	status, body := getJSON(t, srv.URL+"/api/corridor?to=SCAMC")
	if status != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", status)
	}
	msg, _ := body["error"].(string)
	if !strings.Contains(msg, "unknown receive asset") {
		t.Errorf("error = %q, want it to name the unknown asset", msg)
	}
}

// TestBadSizesAreRejected covers the request bounds: a non-numeric size, a
// non-positive one, and more sizes than the endpoint will accept.
func TestBadSizesAreRejected(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	cases := map[string]string{
		"not a number": "sizes=abc",
		"zero":         "sizes=0",
		"negative":     "sizes=-5",
		"too many":     "sizes=" + strings.TrimSuffix(strings.Repeat("1,", maxSizes+1), ","),
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			status, _ := getJSON(t, srv.URL+"/api/corridor?to=NGNC&"+q)
			if status != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", status)
			}
		})
	}
}

// TestSizesRejectDuplicatesEmptyAndOverPrecise checks that a size list naming
// one value twice, an empty segment, or a size finer than the 7-decimal Stellar
// precision is a 400 invalid_sizes rather than priced.
func TestSizesRejectDuplicatesEmptyAndOverPrecise(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	cases := map[string]string{
		"duplicate":          "sizes=1,1",
		"duplicate by value": "sizes=1,1.0",
		"empty segment":      "sizes=1,,2",
		"trailing comma":     "sizes=1,2,",
		"over 7 decimals":    "sizes=0.00000000000000000001",
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			status, body := getJSON(t, srv.URL+"/api/corridor?to=NGNC&"+q)
			if status != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", status)
			}
			if body["code"] != "invalid_sizes" {
				t.Errorf("code = %v, want invalid_sizes", body["code"])
			}
		})
	}
}

// TestRungsAreOrderedBySize pins deterministic output. The ladder prices
// concurrently, so without an explicit sort the rows would arrive in whatever
// order Horizon happened to answer.
func TestRungsAreOrderedBySize(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	_, body := getJSON(t, srv.URL+"/api/corridor?to=NGNC&sizes=1000,1,100,10")
	rungs, _ := body["rungs"].([]any)
	if len(rungs) != 4 {
		t.Fatalf("expected 4 rungs, got %d", len(rungs))
	}

	want := []string{"1", "10", "100", "1000"}
	for i, r := range rungs {
		rung, _ := r.(map[string]any)
		if rung["send_amount"] != want[i] {
			t.Errorf("rung %d send_amount = %v, want %s", i, rung["send_amount"], want[i])
		}
	}
}

// TestUIIsServed checks the embedded UI reaches the browser and
// carries no external dependencies, since a build step is what it exists to
// avoid.
func TestV1RoutesAndDeprecationHeaders(t *testing.T) {
	srv := testServer(t, `{"core_ledger_seq": 123}`, "1364.50")
	defer srv.Close()

	// Test v1 corridor endpoint returns OK
	resp, err := httpGet(srv.URL + "/api/v1/corridor?to=NGNC")
	if err != nil {
		t.Fatalf("GET /api/v1/corridor: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /api/v1/corridor status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	// Test unversioned alias returns deprecation headers
	respAlias, err := httpGet(srv.URL + "/api/corridor?to=NGNC")
	if err != nil {
		t.Fatalf("GET /api/corridor: %v", err)
	}
	defer respAlias.Body.Close()
	if respAlias.StatusCode != http.StatusOK {
		t.Errorf("GET /api/corridor status = %d, want %d", respAlias.StatusCode, http.StatusOK)
	}
	if respAlias.Header.Get("Deprecation") != "true" {
		t.Errorf("Deprecation header missing or incorrect: %q", respAlias.Header.Get("Deprecation"))
	}
	if respAlias.Header.Get("Sunset") == "" {
		t.Error("Sunset header missing on deprecated route")
	}
	if respAlias.Header.Get("Link") == "" {
		t.Error("Link header missing on deprecated route")
	}
}

func TestUIIsServed(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	resp, err := httpGet(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}
	page := string(raw)

	if !strings.Contains(page, "corridor integrity monitor") {
		t.Error("UI does not identify itself")
	}
	// "cdn-cgi" is a root-relative path that only exists behind Cloudflare; it
	// is a network fetch the project does not control and a 404 elsewhere
	// (issue #477), and the prefixes above do not catch it.
	// The canonical link (#874) is the one absolute href the page carries, and
	// it is not an asset: a browser never fetches it. It is exempted only when
	// it names the server's own origin, so it cannot hide a real external one.
	assets := strings.Replace(page, `<link rel="canonical" href="`+srv.URL+`/?from=USDC&amp;to=NGNC">`, "", 1)
	for _, external := range []string{"src=\"http", "href=\"http", "cdn.", "cdn-cgi", "challenge-platform"} {
		if strings.Contains(assets, external) {
			t.Errorf("UI references an external asset (%q); it must be self-contained", external)
		}
	}

	// The legend must not widen the document on a phone (issue #476): its
	// columns must be allowed to shrink below their content, and it must drop
	// to two columns at the narrow breakpoint.
	css := styleBlock(t)
	for _, want := range []string{
		".legend-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr))",
		".legend-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }",
		".legend-item { display: flex; align-items: center; gap: var(--space-2); min-width: 0;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("UI legend CSS missing %q; the legend could overflow a phone viewport", want)
		}
	}
}

func TestHealthz(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")
	status, body := getJSON(t, srv.URL+"/healthz")
	if status != http.StatusOK || body["status"] != "ok" {
		t.Errorf("healthz = %d %v", status, body)
	}
	// No store configured: data must be null — the age of the data is
	// unknown, never a fabricated zero or "now".
	if data, ok := body["data"]; !ok || data != nil {
		t.Errorf("data = %v, want null when no history is configured", data)
	}
}

// TestHeadMatchesGetOnHealthAndUI pins the issue #612 contract: HEAD on the
// health and UI routes returns the same status and headers as GET, with no
// body. Go's http server suppresses the HEAD body while preserving status and
// headers, including Content-Length; this test guards against a future method
// check silently reintroducing a 405 or a body.
func TestHeadMatchesGetOnHealthAndUI(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")
	for _, path := range []string{"/healthz", "/"} {
		t.Run(path, func(t *testing.T) {
			getResp, err := httpGet(srv.URL + path)
			if err != nil {
				t.Fatalf("GET %s: %v", path, err)
			}
			_, err = io.ReadAll(getResp.Body)
			getResp.Body.Close()
			if err != nil {
				t.Fatalf("reading GET %s: %v", path, err)
			}

			headReq, err := http.NewRequestWithContext(context.Background(), http.MethodHead, srv.URL+path, nil)
			if err != nil {
				t.Fatalf("building HEAD %s: %v", path, err)
			}
			headResp, err := http.DefaultClient.Do(headReq)
			if err != nil {
				t.Fatalf("HEAD %s: %v", path, err)
			}
			headBody, err := io.ReadAll(headResp.Body)
			headResp.Body.Close()
			if err != nil {
				t.Fatalf("reading HEAD %s: %v", path, err)
			}

			if getResp.StatusCode != http.StatusOK {
				t.Errorf("GET %s status = %d, want 200", path, getResp.StatusCode)
			}
			if headResp.StatusCode != http.StatusOK {
				t.Errorf("HEAD %s status = %d, want 200", path, headResp.StatusCode)
			}
			if headResp.StatusCode != getResp.StatusCode {
				t.Errorf("HEAD %s status = %d, want GET status %d", path, headResp.StatusCode, getResp.StatusCode)
			}
			if len(headBody) != 0 {
				t.Errorf("HEAD %s returned a %d-byte body; HEAD must carry no body", path, len(headBody))
			}
			compareHeaders(t, path, getResp.Header, headResp.Header)
		})
	}
}

// compareHeaders asserts that every header present in the GET response (except
// Date and the per-request ID) is present with the same values in the HEAD
// response, and vice versa.
func compareHeaders(t *testing.T, path string, getH, headH http.Header) {
	t.Helper()
	for k, vv := range getH {
		if k == "Date" || k == requestIDHeader {
			continue
		}
		hv, ok := headH[k]
		if !ok {
			t.Errorf("HEAD %s header %q present in GET (%v) absent in HEAD", path, k, vv)
			continue
		}
		if !equalStringSlices(vv, hv) {
			t.Errorf("HEAD %s header %q mismatch: GET=%v HEAD=%v", path, k, vv, hv)
		}
	}
	for k := range headH {
		if k == "Date" || k == requestIDHeader {
			continue
		}
		if _, ok := getH[k]; !ok {
			t.Errorf("HEAD %s header %q (%v) absent in GET", path, k, headH[k])
		}
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestNonGetNonHeadRejectedOnHealthAndUI is the negative side of the #612
// contract: anything that is not GET or HEAD on the health and UI routes is
// method-not-allowed, matching the convention every other endpoint follows.
func TestNonGetNonHeadRejectedOnHealthAndUI(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")
	for _, path := range []string{"/healthz", "/"} {
		t.Run(path, func(t *testing.T) {
			code, status := errorCode(t, http.MethodPost, srv.URL+path)
			if code != codeMethodNotAllowed {
				t.Errorf("POST %s code = %q, want %q", path, code, codeMethodNotAllowed)
			}
			if status != http.StatusMethodNotAllowed {
				t.Errorf("POST %s status = %d, want 405", path, status)
			}
		})
	}
}

// TestHealthzReportsBuildProvenance pins that /healthz exposes the code and
// data commits that built the binary, so a consumer can tell which provenance
// is serving. Dev and test builds are unstamped and report the empty string,
// but the keys are always present.
func TestHealthzReportsBuildProvenance(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")
	_, body := getJSON(t, srv.URL+"/healthz")

	code, ok := body["code_commit"]
	if !ok {
		t.Fatal("healthz body lacks code_commit")
	}
	if _, isString := code.(string); !isString {
		t.Errorf("code_commit = %v (%T), want a string", code, code)
	}

	data, ok := body["data_commit"]
	if !ok {
		t.Fatal("healthz body lacks data_commit")
	}
	if _, isString := data.(string); !isString {
		t.Errorf("data_commit = %v (%T), want a string", data, data)
	}
}

// TestHealthzReportsDataAge is the A6 contract: on a -history-first
// deployment the thing at risk is the age of the data, and /healthz must say
// it. Each corridor's newest record is reported with its recorded_at and age;
// a corridor with no history is absent rather than guessed.
func TestHealthzReportsDataAge(t *testing.T) {
	base := time.Now().UTC().Add(-6 * time.Hour).Truncate(time.Second)
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appendHealthRecord(t, st, "USDC-NGNC", base)
	appendHealthRecord(t, st, "USDC-GHSC", base.Add(-1*time.Hour))

	srv := trendServer(t, st)
	status, body := getJSON(t, srv.URL+"/healthz")
	if status != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("healthz = %d %v", status, body)
	}

	data, _ := body["data"].(map[string]any)
	if data == nil {
		t.Fatal("data is null; the age of the data must be reported on a history-first deployment")
	}

	ngnc, _ := data["USDC-NGNC"].(map[string]any)
	if ngnc == nil {
		t.Fatalf("data lacks USDC-NGNC: %v", data)
	}
	if ngnc["recorded_at"] != base.Format(time.RFC3339) {
		t.Errorf("recorded_at = %v, want %s", ngnc["recorded_at"], base.Format(time.RFC3339))
	}
	age, _ := ngnc["age_seconds"].(float64)
	if age < 6*3600 || age > 6*3600+60 {
		t.Errorf("age_seconds = %v, want roughly 6h", age)
	}
	if ngnc["age_human"] != "6h ago" {
		t.Errorf("age_human = %v, want 6h ago", ngnc["age_human"])
	}

	ghsc, _ := data["USDC-GHSC"].(map[string]any)
	if ghsc == nil {
		t.Fatalf("data lacks USDC-GHSC: %v", data)
	}
	ageGHSC, _ := ghsc["age_seconds"].(float64)
	if ageGHSC < 7*3600 || ageGHSC > 7*3600+60 {
		t.Errorf("GHSC age_seconds = %v, want roughly 7h", ageGHSC)
	}
	if ghsc["age_human"] != "7h ago" {
		t.Errorf("GHSC age_human = %v, want 7h ago", ghsc["age_human"])
	}
}

// TestHealthzEmptyStoreIsUnknown is the other half of the unknown case: a
// store exists but holds nothing. The age must be null, never a fabricated
// zero or "now" — an unavailable quantity is unknown, never a default.
func TestHealthzEmptyStoreIsUnknown(t *testing.T) {
	empty, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := trendServer(t, empty)
	status, body := getJSON(t, srv.URL+"/healthz")
	if status != http.StatusOK {
		t.Fatalf("healthz = %d %v", status, body)
	}
	if data, ok := body["data"]; !ok || data != nil {
		t.Errorf("data = %v, want null when the store is empty", data)
	}
}

// freshnessServer wires a store plus a Horizon root fake serving rootBody,
// the two inputs the /healthz freshness block reads.
func freshnessServer(t *testing.T, st runstore.Store, rootBody string) *httptest.Server {
	t.Helper()
	horizon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.Error(w, "not recorded", http.StatusServiceUnavailable)
			return
		}
		if rootBody == "" {
			http.Error(w, "horizon down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/hal+json")
		_, _ = w.Write([]byte(rootBody))
	}))
	t.Cleanup(horizon.Close)

	s := &Server{
		Store:  st,
		Engine: &route.Engine{DEX: &dex.Client{HorizonURL: horizon.URL}},
	}
	api := httptest.NewServer(s.Handler())
	t.Cleanup(api.Close)
	return api
}

// TestHealthzFreshnessReported is the issue #311 contract: chain head,
// newest record and total record count are readable straight off /healthz,
// without parsing any corridor response.
func TestHealthzFreshnessReported(t *testing.T) {
	base := time.Now().UTC().Add(-6 * time.Hour).Truncate(time.Second)
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appendHealthRecord(t, st, "USDC-NGNC", base)
	appendHealthRecord(t, st, "USDC-NGNC", base.Add(time.Hour))
	appendHealthRecord(t, st, "USDC-GHSC", base.Add(-time.Hour))

	srv := freshnessServer(t, st, `{"core_ledger_seq": 55101724}`)
	_, body := getJSON(t, srv.URL+"/healthz")

	f, _ := body["freshness"].(map[string]any)
	if f == nil {
		t.Fatalf("freshness = %v, want an object", body["freshness"])
	}
	if f["chain_head"] != float64(55101724) {
		t.Errorf("chain_head = %v, want 55101724", f["chain_head"])
	}
	if f["record_count"] != float64(3) {
		t.Errorf("record_count = %v, want 3 (two NGNC runs plus one GHSC)", f["record_count"])
	}
	if f["newest_record_at"] != base.Add(time.Hour).Format(time.RFC3339) {
		t.Errorf("newest_record_at = %v, want %s", f["newest_record_at"],
			base.Add(time.Hour).Format(time.RFC3339))
	}
}

// TestHealthzFreshnessAdvancesAfterSweep is the issue #563 contract: a new
// committed record (a sweep that lands on data/, then a redeploy) advances the
// freshness block, so the served history stops being stale. Verified once here.
func TestHealthzFreshnessAdvancesAfterSweep(t *testing.T) {
	base := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appendHealthRecord(t, st, "USDC-NGNC", base)

	srv := freshnessServer(t, st, `{"core_ledger_seq": 1}`)
	newest := func() string {
		_, body := getJSON(t, srv.URL+"/healthz")
		f, _ := body["freshness"].(map[string]any)
		ts, _ := f["newest_record_at"].(string)
		return ts
	}
	if got := newest(); got != base.Format(time.RFC3339) {
		t.Errorf("before sweep newest_record_at = %v, want %s", got, base.Format(time.RFC3339))
	}

	// A sweep lands: a newer record for NGNT.
	appendHealthRecord(t, st, "USDC-NGNT", base.Add(time.Hour))

	if got := newest(); got != base.Add(time.Hour).Format(time.RFC3339) {
		t.Errorf("after sweep newest_record_at = %v, want %s", got, base.Add(time.Hour).Format(time.RFC3339))
	}
}

// TestHealthzFreshnessChainHeadUnknown covers the unknown half: Horizon
// refusing the root lookup must null the field, never fill it with 0 — a
// reader must not be able to mistake "unaskable" for "ledger zero". The
// store-derived fields keep reporting what they know.
func TestHealthzFreshnessChainHeadUnknown(t *testing.T) {
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appendHealthRecord(t, st, "USDC-NGNC", time.Now().UTC().Add(-time.Hour))

	srv := freshnessServer(t, st, "")
	_, body := getJSON(t, srv.URL+"/healthz")
	f, _ := body["freshness"].(map[string]any)
	if f == nil {
		t.Fatalf("freshness = %v, want an object even when parts are unknown", body["freshness"])
	}
	if head, ok := f["chain_head"]; !ok || head != nil {
		t.Errorf("chain_head = %v, want null when Horizon refused", head)
	}
	if f["record_count"] != float64(1) {
		t.Errorf("record_count = %v, want 1", f["record_count"])
	}
	if ts, ok := f["newest_record_at"].(string); !ok || ts == "" {
		t.Errorf("newest_record_at = %v, want the stored run's timestamp", f["newest_record_at"])
	}
}

// TestHealthzFreshnessNoStoreIsUnknown pins the deployment with no history:
// the whole freshness block is present and every field is null. Presence
// with nulls means "looked, unknown" — the honest state a consumer can
// alert on — where an absent block could be read as "this version does not
// report it".
func TestHealthzFreshnessNoStoreIsUnknown(t *testing.T) {
	srv := freshnessServer(t, nil, `{"core_ledger_seq": 1}`)
	_, body := getJSON(t, srv.URL+"/healthz")
	f, _ := body["freshness"].(map[string]any)
	if f == nil {
		t.Fatalf("freshness = %v, want an object", body["freshness"])
	}
	if f["chain_head"] != float64(1) {
		t.Errorf("chain_head = %v, want 1", f["chain_head"])
	}
	if count, ok := f["record_count"]; !ok || count != nil {
		t.Errorf("record_count = %v, want null without a store", count)
	}
	if ts, ok := f["newest_record_at"]; !ok || ts != nil {
		t.Errorf("newest_record_at = %v, want null without a store", ts)
	}
}

// appendHealthRecord appends one record for the given corridor and time.
func appendHealthRecord(t *testing.T, st runstore.Store, corridor string, at time.Time) {
	t.Helper()
	rec := &runstore.Record{
		RecordedAt: at,
		Corridor:   corridor,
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
			LossPct: "24.65", Verdict: "UNUSABLE", Path: "USDC -> " + corridor,
		}},
	}
	if err := st.Append(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
}

// isIndented reports whether a JSON body was emitted with SetIndent.
// json.Encoder always appends a terminal newline, so a compact body is one
// line plus that newline; an indented body has interior newlines too.
func isIndented(raw []byte) bool {
	return strings.Count(string(raw), "\n") > 1
}

// TestJSONIsCompactByDefault pins the payload-size contract behind backlog
// #39: writeJSON emits a single line unless the caller opts into ?pretty. An
// indented body roughly doubles the bytes every programmatic consumer pays.
func TestJSONIsCompactByDefault(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	for _, path := range []string{"/healthz", "/api/corridor?to=NGNC&sizes=100"} {
		status, raw := rawGet(t, srv.URL+path)
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", path, status)
		}
		if isIndented(raw) {
			t.Errorf("%s: default response is multi-line; the body must be compact", path)
		}
	}
}

// TestPrettyOptInIndents covers the flip side of the same contract: ?pretty
// (bare, =1, or =true) indents the body for a human reader, while ?pretty=0
// and ?pretty=false stay compact. The indented form must decode to the same
// document as the plain one — pretty changes the bytes, never the meaning.
func TestPrettyOptInIndents(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	// The corridor URL already carries a query, so the pretty parameter is
	// appended with & rather than ?.
	cases := []struct {
		name       string
		query      string
		wantIndent bool
	}{
		{"absent", "", false},
		{"zero", "&pretty=0", false},
		{"false", "&pretty=false", false},
		{"bare", "&pretty", true},
		{"one", "&pretty=1", true},
		{"true", "&pretty=true", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := srv.URL + "/api/corridor?to=NGNC&sizes=100"
			status, raw := rawGet(t, base+tc.query)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200", status)
			}
			if got := isIndented(raw); got != tc.wantIndent {
				t.Errorf("body indented = %v, want %v", got, tc.wantIndent)
			}

			// Formatting must never change the document.
			//
			// The two bodies come from two independent measurements, so the
			// fields that record when each one was taken legitimately differ:
			// measured_at is formatted with RFC3339 second precision, and two
			// requests milliseconds apart straddle a second tick often enough
			// to fail this comparison for a reason that has nothing to do with
			// ?pretty. They are asserted present and then set aside, so the
			// comparison covers the measurement itself rather than the clock.
			var prettyDoc, plainDoc map[string]any
			if err := json.Unmarshal(raw, &prettyDoc); err != nil {
				t.Fatalf("parsing body: %v", err)
			}
			_, plain := rawGet(t, base)
			if err := json.Unmarshal(plain, &plainDoc); err != nil {
				t.Fatalf("parsing plain body: %v", err)
			}
			for _, doc := range []map[string]any{prettyDoc, plainDoc} {
				if _, ok := doc["measured_at"]; !ok {
					t.Fatal("the corridor body has no measured_at; a reading with no time on it is not verifiable")
				}
			}
			for _, field := range []string{"measured_at", "reference_fetched_at"} {
				delete(prettyDoc, field)
				delete(plainDoc, field)
			}
			if !reflect.DeepEqual(prettyDoc, plainDoc) {
				t.Error("?pretty changed the document, not just the formatting")
			}
		})
	}
}

// TestPrettyAppliesToErrors pins that the opt-in is honoured on error
// responses too: a human debugging with ?pretty=1 gets a readable 400, and
// a programmatic caller still gets the compact form by default.
func TestPrettyAppliesToErrors(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	status, raw := rawGet(t, srv.URL+"/api/corridor?to=SCAMC")
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
	if isIndented(raw) {
		t.Error("default error body is multi-line; it should be compact")
	}

	status, raw = rawGet(t, srv.URL+"/api/corridor?to=SCAMC&pretty=1")
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
	if !isIndented(raw) {
		t.Error("?pretty=1 error body is compact; the opt-in must apply to errors too")
	}
}

// TestUIScoredTrueRendersVerdicts checks that when scored is true (the normal
// path through NewStatic), the UI source contains the code to render verdicts,
// loss curve, and recommendation block.
func TestUIScoredTrueRendersVerdicts(t *testing.T) {
	page := uiSource(t)

	for _, want := range []string{
		"recommendationBlock(d)",
		"curve(priced)",
		"verdictClass(q.verdict)",
		"loss_pct",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("UI missing %q; scored=true rendering would be incomplete", want)
		}
	}
}

// TestUIScoredFalseSuppressesVerdicts checks that the UI has all the code
// paths needed to suppress verdicts, loss curve, and recommendation when
// scored is false. It also checks that the unscoredBlock function exists and
// shows both provider mids and the divergence percentage.
func TestUIScoredFalseSuppressesVerdicts(t *testing.T) {
	page := uiSource(t)

	// The unscored block function must exist and show both mids.
	for _, want := range []string{
		"unscoredBlock(d)",
		"reference_secondary_mid",
		"reference_divergence_pct",
		"No verdict can be issued",
		"The two reference providers",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("UI missing %q; scored=false path would be incomplete", want)
		}
	}

	// The render function must branch on d.scored for the recommendation.
	if !strings.Contains(page, "d.scored ? recommendationBlock(d) : unscoredBlock(d)") {
		t.Error("render() does not branch on d.scored; verdicts would render when unscored")
	}

	// The curve must be gated on d.scored.
	if !strings.Contains(page, "d.scored && priced.length") {
		t.Error("loss curve is not gated on d.scored; it would render when unscored")
	}

	// The table function must accept a scored parameter and the corridor's
	// dependencies (so an unpriced DERIVATIVE rung can name what it routes
	// through without overflowing the row).
	if !strings.Contains(page, "function table(rungs, scored, depends)") {
		t.Error("table() does not accept a scored parameter")
	}

	// The table must suppress loss and verdict columns when unscored.
	if !strings.Contains(page, "Loss and verdict are omitted") {
		t.Error("table() does not document the unscored column suppression")
	}

	// The verdict threshold legend must be gated on d.scored.
	if !strings.Contains(page, "if (d.scored) parts.push(legend())") {
		t.Error("legend is not gated on d.scored; it would render when unscored")
	}
}

// TestAPIAnswersCrossOriginRequests pins the CORS decision from backlog
// #38: the API is public, keyless and read-only, so any origin may read it,
// and no credentials are ever attached. A browser consumer on another
// origin must be able to call every endpoint.
func TestAPIAnswersCrossOriginRequests(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	for _, path := range []string{
		"/healthz",
		"/api/assets",
		"/api/corridor?to=NGNC&sizes=100",
	} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "https://consumer.example")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()

		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
			t.Errorf("%s: Access-Control-Allow-Origin = %q, want *", path, got)
		}
		// The wildcard is only safe because nothing here is credentials.
		// Its absence is the point: a browser must never attach stored
		// auth to a cross-origin read of this API.
		if creds := resp.Header.Get("Access-Control-Allow-Credentials"); creds != "" {
			t.Errorf("%s: Access-Control-Allow-Credentials = %q; this API carries no credentials", path, creds)
		}
	}
}

// TestCORSPreflightIsAnswered covers the OPTIONS handshake a browser sends
// before a cross-origin request that adds custom headers.
func TestCORSPreflightIsAnswered(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	req, err := http.NewRequestWithContext(context.Background(), http.MethodOptions, srv.URL+"/api/corridor?to=NGNC&sizes=100", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://consumer.example")
	req.Header.Set("Access-Control-Request-Method", "GET")
	req.Header.Set("Access-Control-Request-Headers", "X-Consumer-Token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("OPTIONS: %v", err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("preflight status = %d, want 204", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want *", got)
	}
	if methods := resp.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(methods, "GET") {
		t.Errorf("Access-Control-Allow-Methods = %q, want it to include GET", methods)
	}
	if got := resp.Header.Get("Access-Control-Allow-Headers"); got != "Accept, If-None-Match, Content-Type, X-Request-Id" {
		t.Errorf("Access-Control-Allow-Headers = %q, want only the documented allow-list", got)
	}
	if got := resp.Header.Get("Access-Control-Max-Age"); got == "" {
		t.Error("Access-Control-Max-Age is unset; the preflight answer should be cacheable")
	}
}

// dexClientAt builds a dex client pointed at a test Horizon.
func dexClientAt(url string) *dex.Client {
	return &dex.Client{HorizonURL: url}
}

// TestFindingsMetricsSchema pins the findings.metrics wire shape — the field
// checks.FindingsJSON already declares and ToJSON already serialises, but that
// has never been exercised on the corridor response because nothing yet
// produces metrics. Until a measurement is on the wire it does not exist for a
// consumer, and a client that starts rendering metrics against a shape that
// quietly changed would misread every number; this test makes the shape a
// contract that fails on drift.
//
// It exercises the same composition the live handler uses: a rendered corridor
// passed through route.WithFindings, exactly as handleCorridor calls it with
// the checks runner's output. The runner now produces metrics (#577), so this
// test pins the shape they cross the wire in rather than a shape that might
// one day be used.
func TestFindingsMetricsSchema(t *testing.T) {
	t.Run("corridor with metrics returns them under findings.metrics", func(t *testing.T) {
		corridor := route.WithFindings(
			route.ToCorridorJSON(wellPopulatedLadderResult(), "USD/NGN"),
			metricsSchemaFixture())

		metrics := corridorMetrics(t, corridor)
		if len(metrics) != 2 {
			t.Fatalf("findings.metrics carries %d entries, want 2", len(metrics))
		}

		// The determined metric carries every field MetricJSON declares,
		// value as a decimal string, and no reason — a measured quantity
		// has nothing to explain.
		det := metrics[0]
		assertMetricKeys(t, det, map[string]bool{
			"id": true, "scope": true, "subject": true, "determined": true,
			"value": true, "unit": true, "summary": true,
			"evidence": true, "observed_at": true,
		})
		if string(det["determined"]) != "true" {
			t.Errorf("determined metric: determined = %s, want true", det["determined"])
		}
		if got := metricString(t, det, "value"); got != "0.0004" {
			t.Errorf("determined metric: value = %q, want the decimal string \"0.0004\"", got)
		}
		if got := metricString(t, det, "unit"); got != "ratio" {
			t.Errorf("determined metric: unit = %q, want ratio", got)
		}
		if _, ok := det["reason"]; ok {
			t.Error("determined metric must not carry a reason key")
		}
		// Evidence must be present and an array — a measurement without
		// evidence is an assertion, and the array must survive even when
		// empty.
		var evidence []json.RawMessage
		if err := json.Unmarshal(det["evidence"], &evidence); err != nil {
			t.Errorf("determined metric: evidence = %s, want a JSON array", det["evidence"])
		}

		// The undetermined metric is the same field set minus value, plus
		// reason. Absence of the entry would mean the metric was not run;
		// presence with no value means it ran and could not determine.
		// Those are different facts, and the response must keep them
		// different — the same tri-state the checks carry.
		und := metrics[1]
		assertMetricKeys(t, und, map[string]bool{
			"id": true, "scope": true, "subject": true, "determined": true,
			"unit": true, "summary": true, "reason": true,
			"evidence": true, "observed_at": true,
		})
		if string(und["determined"]) != "false" {
			t.Errorf("undetermined metric: determined = %s, want false", und["determined"])
		}
		if _, ok := und["value"]; ok {
			t.Error("undetermined metric must not carry a value key — a missing measurement must not read as zero")
		}
		if got := metricString(t, und, "reason"); got == "" {
			t.Error("undetermined metric: reason is empty")
		}
	})

	t.Run("a metric that was not run does not appear at all", func(t *testing.T) {
		f := &checks.Findings{}
		f.Add(schemaCheck())

		corridor := route.WithFindings(
			route.ToCorridorJSON(wellPopulatedLadderResult(), "USD/NGN"),
			f)

		raw, err := json.Marshal(corridor)
		if err != nil {
			t.Fatalf("marshaling the corridor: %v", err)
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshaling the corridor: %v", err)
		}
		findings, ok := doc["findings"]
		if !ok {
			t.Fatal("the findings block must be present when checks ran")
		}
		var fblock map[string]json.RawMessage
		if err := json.Unmarshal(findings, &fblock); err != nil {
			t.Fatalf("unmarshaling findings: %v", err)
		}
		if _, ok := fblock["metrics"]; ok {
			t.Error("findings.metrics must be absent when no metric ran — presence would read as \"measured, nothing found\"")
		}
	})
}

// TestLiveCorridorCarriesMetrics is the acceptance criterion for #577 on the
// server side: a live response must carry a non-empty findings.metrics block,
// not merely a shape able to hold one. The runner is pointed at a Horizon that
// serves an order book, so the default metric set measures a value instead of
// reporting undetermined for a fetch that never happened.
func TestLiveCorridorCarriesMetrics(t *testing.T) {
	horizon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/order_book") {
			_, _ = w.Write([]byte(`{"bids":[{"price":"0.0007400","amount":"100.0"}],"asks":[{"price":"0.0007600","amount":"100.0"}]}`))
			return
		}
		_, _ = w.Write([]byte(liveNGNCPaths))
	}))
	t.Cleanup(horizon.Close)

	s := &Server{
		Engine: &route.Engine{
			DEX: &dex.Client{HorizonURL: horizon.URL},
			RefRate: refrate.NewStatic(map[string]decimal.Decimal{
				"USD/NGN": decimal.RequireFromString("1500"),
			}),
		},
		// The explicit client bypasses the guarded default so the mock
		// Horizon is reachable, exactly as a snapshot replayer does.
		Checks: &checks.Runner{HorizonURL: horizon.URL, HTTPClient: horizon.Client()},
	}
	api := httptest.NewServer(s.Handler())
	t.Cleanup(api.Close)

	corridor := getCorridor(t, api.URL+"/api/corridor?to=NGNC&live=1&sizes=100")
	if corridor.Findings == nil {
		t.Fatal("the live response carries no findings block")
	}
	if len(corridor.Findings.Metrics) == 0 {
		t.Fatal("the live response carries no findings.metrics; a metric ran " +
			"nowhere on the production path")
	}

	var sawSpread, sawFloorLoss bool
	for _, m := range corridor.Findings.Metrics {
		if m.ID == "spread.bid-ask" && m.Determined && m.Value != "" {
			sawSpread = true
		}
		if m.ID == "floor-loss.reference-mid" && m.Determined && m.Value != "" &&
			len(m.Evidence) == 2 &&
			strings.Contains(m.Evidence[0].Observed, "size=100") &&
			strings.Contains(m.Evidence[1].Observed, "mid=1500") {
			sawFloorLoss = true
		}
	}
	if !sawSpread {
		t.Errorf("findings.metrics = %v, want a determined spread.bid-ask from the "+
			"served order book", corridor.Findings.Metrics)
	}
	if !sawFloorLoss {
		t.Errorf("findings.metrics = %v, want floor-loss.reference-mid with rung and "+
			"reference evidence", corridor.Findings.Metrics)
	}
}

// metricsSchemaFixture returns findings carrying one determined metric and one
// undetermined metric — the two shapes findings.metrics can contain — plus one
// passing check so the block is anchored the way a real sweep's is.
func metricsSchemaFixture() *checks.Findings {
	at := time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC)
	f := &checks.Findings{}
	f.Add(schemaCheck())

	f.AddMetric(checks.MetricResult{
		Observation: checks.Observation{
			ID: "spread.bid-ask", Scope: checks.ScopeAsset, Subject: "NGNC",
			At: at, Determined: true,
			Evidence: []checks.Evidence{{
				Source:     "https://horizon.stellar.org/order_book",
				Observed:   "0.0004",
				ObservedAt: at,
			}},
		},
		Value: decimal.RequireFromString("0.0004"), Unit: checks.UnitRatio,
		Summary: "bid-ask spread on the USDC/NGNC book",
	})
	f.AddMetric(checks.MetricResult{
		Observation: checks.Observation{
			ID: "depth.observed-executable", Scope: checks.ScopeAsset, Subject: "NGNC",
			At: at, Determined: false,
			Reason: "no executable side at 5000 USDC",
		},
		Unit:    checks.UnitAmount,
		Summary: "could not determine: no executable side at 5000 USDC",
	})
	return f
}

// schemaCheck builds one passing check result, the checks-side anchor every
// findings fixture here carries.
func schemaCheck() checks.CheckResult {
	return checks.Pass(
		checks.Descriptor{
			ID: "anchor-asset-iso4217", Scope: checks.ScopeAnchor,
			Severity: checks.SeverityNotice, Title: "anchor_asset names a fiat currency",
			CanDetermine:    "the anchor names its fiat currency",
			CannotDetermine: "when the asset is not a fiat currency",
		},
		checks.Subject{Domain: "ngnc.online"},
		"anchor_asset names the shilling",
	)
}

// corridorMetrics decodes a rendered corridor and returns its findings.metrics
// entries as raw JSON, failing if the findings block or the metrics array is
// missing.
func corridorMetrics(t *testing.T, corridor route.CorridorJSON) []map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(corridor)
	if err != nil {
		t.Fatalf("marshaling the corridor: %v", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshaling the corridor: %v", err)
	}
	findings, ok := doc["findings"]
	if !ok {
		t.Fatal("the corridor response carries no findings block")
	}
	var f map[string]json.RawMessage
	if err := json.Unmarshal(findings, &f); err != nil {
		t.Fatalf("unmarshaling findings: %v", err)
	}
	metrics, ok := f["metrics"]
	if !ok {
		t.Fatal("findings carries no metrics key")
	}
	var out []map[string]json.RawMessage
	if err := json.Unmarshal(metrics, &out); err != nil {
		t.Fatalf("unmarshaling findings.metrics: %v", err)
	}
	return out
}

// assertMetricKeys fails unless the entry's keys are exactly want — no more,
// no fewer. That is what makes the test fail on drift: rename a JSON tag, add
// a field, or drop one, and the set stops matching.
func assertMetricKeys(t *testing.T, entry map[string]json.RawMessage, want map[string]bool) {
	t.Helper()
	for k := range entry {
		if !want[k] {
			t.Errorf("metric entry carries unexpected key %q — the wire shape has drifted", k)
		}
	}
	for k := range want {
		if _, ok := entry[k]; !ok {
			t.Errorf("metric entry is missing key %q — the wire shape has drifted", k)
		}
	}
}

// metricString decodes a metric entry field as a JSON string, failing if the
// field is missing or is not a string — a JSON number would slip past a
// client that expects decimal strings.
func metricString(t *testing.T, entry map[string]json.RawMessage, field string) string {
	t.Helper()
	raw, ok := entry[field]
	if !ok {
		t.Fatalf("metric entry is missing %q", field)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("%s = %s, want a JSON string (decimal strings cross the wire, never numbers)", field, raw)
	}
	return s
}

// TestMarketStructureEndpoint verifies the /api/market-structure endpoint
// returns the issuer concentration analysis. The known registry has one
// issuer (LinkIOIssuer) backing three corridors (NGNC, GHSC, KESC), which
// is the concentration the endpoint must surface.
func TestMarketStructureEndpoint(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	status, body := getJSON(t, srv.URL+"/api/market-structure")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}

	// Verify issuer_concentrations has the LinkIOIssuer entry.
	concentrations, ok := body["issuer_concentrations"].(map[string]any)
	if !ok {
		t.Fatal("issuer_concentrations missing or not a map")
	}

	linkIOCorridors, ok := concentrations["GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6"].([]any)
	if !ok {
		t.Fatalf("LinkIOIssuer not found in concentrations: %v", concentrations)
	}
	if len(linkIOCorridors) != 3 {
		t.Errorf("LinkIOIssuer corridors = %v, want 3", linkIOCorridors)
	}

	// Verify the three expected corridors are present.
	expected := map[string]bool{"NGNC": false, "GHSC": false, "KESC": false}
	for _, c := range linkIOCorridors {
		if code, ok := c.(string); ok {
			expected[code] = true
		}
	}
	for code, found := range expected {
		if !found {
			t.Errorf("missing corridor %q in LinkIOIssuer concentration", code)
		}
	}

	// Verify corridor_count and concentrated_corridor_count.
	if got := body["corridor_count"]; got != float64(9) { // 9 corridors with pegs excluding USDC
		t.Errorf("corridor_count = %v, want 9", got)
	}
	if got := body["concentrated_corridor_count"]; got != float64(3) {
		t.Errorf("concentrated_corridor_count = %v, want 3", got)
	}

	// Verify generated_at is present and parseable.
	generatedAt, ok := body["generated_at"].(string)
	if !ok {
		t.Fatal("generated_at missing or not a string")
	}
	if _, err := time.Parse(time.RFC3339, generatedAt); err != nil {
		t.Errorf("generated_at = %q, want RFC3339 timestamp: %v", generatedAt, err)
	}

	// No other issuer should have a concentration.
	for issuer := range concentrations {
		if issuer != "GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6" {
			t.Errorf("unexpected issuer in concentration map: %q", issuer)
		}
	}
}

// TestMarketStructureUnknownParamsAreRejected verifies the endpoint enforces
// the same strict parameter handling as other endpoints.
func TestMarketStructureUnknownParamsAreRejected(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	status, body := getJSON(t, srv.URL+"/api/market-structure?foo=bar")
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
	msg, _ := body["error"].(string)
	if !strings.Contains(msg, "unknown query parameter") {
		t.Errorf("error = %q, want it to say unknown query parameter", msg)
	}
	if !strings.Contains(msg, `"foo"`) {
		t.Errorf("error = %q, want it to name the unknown parameter", msg)
	}
}

// TestMarketStructureKnownParamsAreAccepted verifies the documented
// parameters are accepted.
func TestMarketStructureKnownParamsAreAccepted(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")

	status, _ := getJSON(t, srv.URL+"/api/market-structure")
	if status != http.StatusOK {
		t.Errorf("status = %d, want 200", status)
	}

	status, _ = getJSON(t, srv.URL+"/api/market-structure?pretty=1")
	if status != http.StatusOK {
		t.Errorf("status = %d, want 200 with pretty=1", status)
	}
}
