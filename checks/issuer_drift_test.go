package checks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
)

func TestIssuerDrift_Run(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"flags":{"auth_required":false,"auth_revocable":false,"auth_immutable":true,"auth_clawback_enabled":false}}`))
	}))
	defer ts.Close()

	check := IssuerDrift{
		HorizonURL: ts.URL,
		HTTPClient: ts.Client(),
	}

	sub := Subject{
		Asset: asset.Asset{
			Code:   "USDC",
			Issuer: "GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN",
		},
		Profile: &anchor.Profile{TOMLHash: strings.Repeat("a", 64)},
	}

	res := check.Run(context.Background(), sub)
	if res.Determined || res.Passed {
		t.Fatalf("expected undetermined without a baseline, got determined=%v passed=%v: %s",
			res.Determined, res.Passed, res.Summary)
	}

	check.Baseline = &IssuerDriftBaseline{
		AuthImmutable: true,
		TOMLHash:      strings.Repeat("a", 64),
	}
	res = check.Run(context.Background(), sub)
	if !res.Determined || !res.Passed {
		t.Fatalf("expected a determined pass against the matching baseline, got determined=%v passed=%v: %s",
			res.Determined, res.Passed, res.Summary)
	}

	check.Baseline.TOMLHash = strings.Repeat("b", 64)
	res = check.Run(context.Background(), sub)
	if !res.Determined || res.Passed {
		t.Fatalf("expected TOML drift to fail, got determined=%v passed=%v: %s",
			res.Determined, res.Passed, res.Summary)
	}

	check.Baseline.TOMLHash = strings.Repeat("a", 64)
	check.Baseline.AuthRevocable = true
	res = check.Run(context.Background(), sub)
	if !res.Determined || res.Passed {
		t.Fatalf("expected flag drift to fail, got determined=%v passed=%v: %s",
			res.Determined, res.Passed, res.Summary)
	}
}

func TestIssuerDriftBaselineFromChecks(t *testing.T) {
	want := IssuerDriftBaseline{
		AuthRequired:        true,
		AuthClawbackEnabled: true,
		TOMLHash:            strings.Repeat("a", 64),
	}
	findings := []CheckJSON{{
		ID: "issuer.drift",
		Evidence: []EvidenceJSON{{
			Source:   "https://horizon.stellar.org/accounts/issuer → drift-check",
			Observed: issuerDriftObservation(want),
		}},
	}}
	got := IssuerDriftBaselineFromChecks(findings)
	if got == nil || *got != want {
		t.Fatalf("restored baseline = %#v, want %#v", got, want)
	}
	if got := IssuerDriftBaselineFromChecks(nil); got != nil {
		t.Fatalf("baseline without stored findings = %#v, want nil", got)
	}
}

func TestIssuerDriftNamesChangedFieldsAndHandlesCurrency(t *testing.T) {
	base := IssuerDriftBaseline{
		AuthRequired:        false,
		AuthRevocable:       false,
		AuthClawbackEnabled: false,
		AuthImmutable:       false,
		TOMLHash:            strings.Repeat("a", 64),
		HasCurrency:         true,
		CurrencyCode:        "NGNC",
		CurrencyStatus:      "live",
		CurrencyAnchorAsset: "NGN",
		CurrencyIssuer:      "GISSUER",
	}

	flagFlip := base
	flagFlip.AuthClawbackEnabled = true
	changes, docOnly := issuerDriftChanges(base, flagFlip)
	if docOnly || len(changes) != 1 || !strings.Contains(changes[0], "auth_clawback_enabled") || !strings.Contains(changes[0], "false -> true") {
		t.Fatalf("flag flip changes = %v docOnly=%v", changes, docOnly)
	}

	statusChange := base
	statusChange.CurrencyStatus = "pending"
	changes, docOnly = issuerDriftChanges(base, statusChange)
	if docOnly || len(changes) != 1 || !strings.Contains(changes[0], "currency.status") || !strings.Contains(changes[0], "live") || !strings.Contains(changes[0], "pending") {
		t.Fatalf("status change changes = %v docOnly=%v", changes, docOnly)
	}

	documentChange := base
	documentChange.TOMLHash = strings.Repeat("b", 64)
	changes, docOnly = issuerDriftChanges(base, documentChange)
	if len(changes) != 0 || !docOnly {
		t.Fatalf("unrelated document edit changes = %v docOnly=%v, want pass-with-note", changes, docOnly)
	}
}

func TestIssuerDriftObservationOldFormatParsesWithoutCurrency(t *testing.T) {
	old := "auth_required=true auth_revocable=false auth_clawback_enabled=true auth_immutable=false toml_sha256=" + strings.Repeat("a", 64)
	state, ok := parseIssuerDriftObservation(old)
	if !ok {
		t.Fatal("old-format observation did not parse")
	}
	if state.HasCurrency {
		t.Fatalf("old observation reported HasCurrency=true: %#v", state)
	}
	if !state.AuthRequired || !state.AuthClawbackEnabled {
		t.Fatalf("old observation flags = %#v", state)
	}
}

func TestIssuerDriftObservationRoundTripsCurrencyFields(t *testing.T) {
	want := IssuerDriftBaseline{
		AuthRequired:            true,
		TOMLHash:                strings.Repeat("c", 64),
		HasCurrency:             true,
		CurrencyCode:            "NGNC",
		CurrencyStatus:          "live",
		CurrencyAnchorAsset:     "NGN",
		CurrencyIsAssetAnchored: true,
		CurrencyIssuer:          "GISSUER",
	}
	got, ok := parseIssuerDriftObservation(issuerDriftObservation(want))
	if !ok {
		t.Fatal("new-format observation did not parse")
	}
	if got != want {
		t.Fatalf("round trip = %#v, want %#v", got, want)
	}
}
