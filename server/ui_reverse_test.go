package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/dex"
	"github.com/Wayfare-labs/wayfare/refrate"
	"github.com/Wayfare-labs/wayfare/route"
	"github.com/Wayfare-labs/wayfare/runstore"
	"github.com/Wayfare-labs/wayfare/snapshot"
)

// TestUIExitCorridorStatesAreDocumentedAndWired checks the #1082 design and UI
// contract: exit corridors use existing state/severity tokens and glyphs,
// never introducing unverified colors or hiding priced exit rungs behind
// NO-MARKET or pricing failure.
func TestUIExitCorridorStatesAreDocumentedAndWired(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "docs", "ui-states.md"))
	if err != nil {
		t.Fatalf("read docs/ui-states.md: %v", err)
	}
	docText := string(doc)
	for _, want := range []string{
		"Exit corridors (reverse legs)",
		".rec-none.rec-exit",
		".rec-exit.rec-exit-poor",
		"--warn",
		"--bad",
		"4.91:1 light",
		"12.4:1 dark",
	} {
		if !strings.Contains(docText, want) {
			t.Errorf("docs/ui-states.md missing %q", want)
		}
	}

	htmlDoc := indexHTML(t)
	if !strings.Contains(htmlDoc, `<select id="direction"`) ||
		!strings.Contains(htmlDoc, `value="exit"`) {
		t.Errorf("server/index.html missing exit direction selector")
	}
	cssBytes, err := uiFS.ReadFile("app.css")
	if err != nil {
		t.Fatalf("read app.css: %v", err)
	}
	if !strings.Contains(string(cssBytes), ".rec-exit-poor") {
		t.Errorf("server/app.css missing .rec-exit-poor styling rule")
	}
	jsBytes, err := uiFS.ReadFile("app.js")
	if err != nil {
		t.Fatalf("read app.js: %v", err)
	}
	jsText := string(jsBytes)
	for _, want := range []string{
		"function isExitDirection()",
		"function isExitCorridor(d)",
		"rec-none rec-exit",
		"rec-exit rec-exit-poor",
		"corridorCacheKey(code)",
	} {
		if !strings.Contains(jsText, want) {
			t.Errorf("server/app.js missing %q", want)
		}
	}
}

// TestUIDefinitionalReferenceLabelIsRendered checks #1083: same-peg corridors
// surface reference_kind == "definitional" in the reference line and report.
func TestUIDefinitionalReferenceLabelIsRendered(t *testing.T) {
	jsBytes, err := uiFS.ReadFile("app.js")
	if err != nil {
		t.Fatalf("read app.js: %v", err)
	}
	jsText := string(jsBytes)
	for _, want := range []string{
		"d.reference_kind === 'definitional'",
		"refKindBadge",
		"refKindNote",
		"ref-kind",
		"ref-note",
	} {
		if !strings.Contains(jsText, want) {
			t.Errorf("server/app.js missing %q", want)
		}
	}
	cssBytes, err := uiFS.ReadFile("app.css")
	if err != nil {
		t.Fatalf("read app.css: %v", err)
	}
	cssText := string(cssBytes)
	if !strings.Contains(cssText, ".ref-kind") || !strings.Contains(cssText, ".ref-note") {
		t.Errorf("server/app.css missing .ref-kind / .ref-note styles")
	}
}

// TestUIReverseCorridorReplayServesRecordedReading verifies #1082 end to end:
// a recorded NGNC -> USDC snapshot renders through /api/corridor?from=NGNC&to=USDC
// as DIRECT with POOR micro-rung grading deteriorating to UNUSABLE, while
// /api/corridor?to=USDC still returns no_fiat_peg.
func TestUIReverseCorridorReplayServesRecordedReading(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join("..", "testdata", "snapshots", "ngnc-usdc-*"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("missing ngnc-usdc snapshot in testdata/snapshots (err=%v)", err)
	}
	m, err := snapshot.Load(matches[0])
	if err != nil {
		t.Fatalf("snapshot.Load(%s): %v", matches[0], err)
	}

	eng := &route.Engine{
		DEX:     &dex.Client{HorizonURL: dex.DefaultHorizonURL, HTTPClient: m.HTTPClient()},
		RefRate: &refrate.Checked{Inner: &refrate.ExchangeRateAPI{Client: m.HTTPClient()}},
	}
	store, err := runstore.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatalf("runstore.Open: %v", err)
	}
	srv := (&Server{Engine: eng, Store: store}).Handler()

	q := url.Values{}
	q.Set("from", "NGNC")
	q.Set("to", "USDC")
	q.Set("sizes", strings.Join(m.Sizes, ","))
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/corridor?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/corridor exit reading status=%d body=%s", rec.Code, rec.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got := body["integrity"]; got != "DIRECT" {
		t.Errorf("integrity = %v, want DIRECT", got)
	}
	if got := body["reference_pair"]; got != "NGN/USD" {
		t.Errorf("reference_pair = %v, want NGN/USD", got)
	}
	sendMap, _ := body["send_asset"].(map[string]any)
	recvMap, _ := body["receive_asset"].(map[string]any)
	if sendMap["code"] != "NGNC" || recvMap["code"] != "USDC" {
		t.Errorf("assets = %v -> %v, want NGNC -> USDC", sendMap["code"], recvMap["code"])
	}
	recQuote, _ := body["recommended"].(map[string]any)
	if recQuote == nil || recQuote["verdict"] != "POOR" {
		t.Errorf("recommended.verdict = %v, want POOR micro recommendation", recQuote)
	}
	rungs, _ := body["rungs"].([]any)
	if len(rungs) == 0 {
		t.Fatalf("expected priced exit rungs in payload")
	}
	last, _ := rungs[len(rungs)-1].(map[string]any)
	lastQuote, _ := last["quote"].(map[string]any)
	if lastQuote["verdict"] != "UNUSABLE" {
		t.Errorf("largest rung verdict = %v, want UNUSABLE", lastQuote["verdict"])
	}

	// Trend accepts exit corridors without rejecting USDC as destination.
	trendRec := httptest.NewRecorder()
	srv.ServeHTTP(trendRec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/corridor/trend?from=NGNC&to=USDC", nil))
	if trendRec.Code != http.StatusOK {
		t.Fatalf("GET /api/corridor/trend?from=NGNC&to=USDC status=%d body=%s", trendRec.Code, trendRec.Body.String())
	}

	// Default from=USDC with to=USDC still fails with no_fiat_peg.
	badRec := httptest.NewRecorder()
	srv.ServeHTTP(badRec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/corridor?to=USDC", nil))
	if badRec.Code != http.StatusBadRequest {
		t.Errorf("GET /api/corridor?to=USDC status=%d, want 400", badRec.Code)
	}
}
