package checks

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/asset"
)

func TestIssuerSignersFromFixtures(t *testing.T) {
	const issuer = "GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6"
	const horizon = "https://horizon.example.test"
	ngnc := asset.Stellar("NGNC", issuer)

	cases := []struct {
		name             string
		fixture          string
		determined       bool
		passed           bool
		summaryContains  string
		evidenceContains []string
	}{
		{
			name:            "locked master key passes",
			fixture:         "locked.json",
			determined:      true,
			passed:          true,
			summaryContains: "locked",
			evidenceContains: []string{
				"signers=1",
				"active_signers=0",
				"master_weight=0",
				"thresholds=low:0/med:0/high:0",
			},
		},
		{
			name:            "2-of-3 multisig with locked master passes",
			fixture:         "multisig_2of3.json",
			determined:      true,
			passed:          true,
			summaryContains: "multisig required",
			evidenceContains: []string{
				"signers=4",
				"active_signers=3",
				"master_weight=0",
				"max_signer_weight=1",
				"total_weight=3",
				"thresholds=low:1/med:2/high:3",
			},
		},
		{
			name:            "unreachable combined weight passes as locked",
			fixture:         "insufficient_total_weight.json",
			determined:      true,
			passed:          true,
			summaryContains: "locked",
			evidenceContains: []string{
				"signers=3",
				"active_signers=2",
				"master_weight=0",
				"total_weight=2",
				"thresholds=low:1/med:3/high:3",
			},
		},
		{
			name:            "default single master key fails",
			fixture:         "single_master.json",
			determined:      true,
			passed:          false,
			summaryContains: "master key",
			evidenceContains: []string{
				"signers=1",
				"active_signers=1",
				"master_weight=1",
				"thresholds=low:0/med:0/high:0",
			},
		},
		{
			name:            "master key meeting med_threshold fails even with second signer",
			fixture:         "master_meets_med.json",
			determined:      true,
			passed:          false,
			summaryContains: "master key",
			evidenceContains: []string{
				"signers=2",
				"active_signers=2",
				"master_weight=2",
				"thresholds=low:1/med:2/high:3",
			},
		},
		{
			name:            "single signer meeting high_threshold fails",
			fixture:         "low_high_threshold_bypass.json",
			determined:      true,
			passed:          false,
			summaryContains: "high_threshold",
			evidenceContains: []string{
				"signers=3",
				"active_signers=2",
				"master_weight=0",
				"thresholds=low:1/med:2/high:1",
			},
		},
		{
			name:            "missing signers and thresholds is undetermined",
			fixture:         "missing_signers_and_thresholds.json",
			determined:      false,
			summaryContains: "missing signers or thresholds",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "issuer_signers", tc.fixture))
			if err != nil {
				t.Fatalf("reading fixture %s: %v", tc.fixture, err)
			}
			client := &http.Client{Transport: recordedTransport{
				http.MethodGet + " " + horizon + "/accounts/" + issuer: recordedResponse{
					body: string(raw),
				},
			}}
			res := Run(ctx(), IssuerSigners{HorizonURL: horizon, HTTPClient: client}, Subject{Asset: ngnc})
			if res.Determined != tc.determined {
				t.Fatalf("determined = %v, want %v (summary=%q reason=%q)",
					res.Determined, tc.determined, res.Summary, res.Reason)
			}
			if tc.determined && res.Passed != tc.passed {
				t.Fatalf("passed = %v, want %v (summary=%q)", res.Passed, tc.passed, res.Summary)
			}
			if !tc.determined && res.Failed() {
				t.Error("undetermined must not report Failed()")
			}
			if !strings.Contains(res.Summary+" "+res.Reason, tc.summaryContains) {
				t.Errorf("summary/reason %q / %q does not contain %q", res.Summary, res.Reason, tc.summaryContains)
			}
			if tc.determined {
				if len(res.Evidence) == 0 {
					t.Fatal("determined result must carry evidence")
				}
				obs := res.Evidence[0].Observed
				for _, want := range tc.evidenceContains {
					if !strings.Contains(obs, want) {
						t.Errorf("evidence %q missing %q", obs, want)
					}
				}
			}
		})
	}
}

func TestIssuerSignersEdgeCases(t *testing.T) {
	const issuer = "GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6"
	const horizon = "https://horizon.example.test"
	ngnc := asset.Stellar("NGNC", issuer)

	t.Run("no issuer is undetermined", func(t *testing.T) {
		res := Run(ctx(), IssuerSigners{}, Subject{Asset: asset.Native()})
		if res.Determined || res.Failed() {
			t.Fatalf("expected undetermined for native asset, got %+v", res)
		}
		if !strings.Contains(res.Reason, "no issuing account") {
			t.Errorf("reason = %q, want mention of no issuing account", res.Reason)
		}
	})

	t.Run("unreachable Horizon is undetermined", func(t *testing.T) {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial tcp timeout")
		})}
		res := Run(ctx(), IssuerSigners{HorizonURL: horizon, HTTPClient: client}, Subject{Asset: ngnc})
		if res.Determined || res.Failed() {
			t.Fatalf("unreachable Horizon must be undetermined, got %+v", res)
		}
		if !strings.Contains(res.Reason, "Horizon was unreachable") {
			t.Errorf("reason = %q, want Horizon was unreachable", res.Reason)
		}
	})

	t.Run("HTTP 404 from Horizon fails", func(t *testing.T) {
		client := &http.Client{Transport: recordedTransport{
			http.MethodGet + " " + horizon + "/accounts/" + issuer: recordedResponse{
				status: http.StatusNotFound,
				body:   `{"status":404}`,
			},
		}}
		res := Run(ctx(), IssuerSigners{HorizonURL: horizon, HTTPClient: client}, Subject{Asset: ngnc})
		if !res.Failed() {
			t.Fatalf("HTTP 404 must fail, got %+v", res)
		}
	})

	t.Run("HTTP 500 from Horizon is undetermined", func(t *testing.T) {
		client := &http.Client{Transport: recordedTransport{
			http.MethodGet + " " + horizon + "/accounts/" + issuer: recordedResponse{
				status: http.StatusInternalServerError,
				body:   `{"status":500}`,
			},
		}}
		res := Run(ctx(), IssuerSigners{HorizonURL: horizon, HTTPClient: client}, Subject{Asset: ngnc})
		if res.Determined || res.Failed() {
			t.Fatalf("HTTP 500 must be undetermined, got %+v", res)
		}
	})

	t.Run("invalid JSON is undetermined", func(t *testing.T) {
		client := &http.Client{Transport: recordedTransport{
			http.MethodGet + " " + horizon + "/accounts/" + issuer: recordedResponse{
				body: `{not json`,
			},
		}}
		res := Run(ctx(), IssuerSigners{HorizonURL: horizon, HTTPClient: client}, Subject{Asset: ngnc})
		if res.Determined || res.Failed() {
			t.Fatalf("invalid JSON must be undetermined, got %+v", res)
		}
	})

	t.Run("missing or null signer weight is undetermined rather than locked", func(t *testing.T) {
		for _, body := range []string{
			`{"id":"` + issuer + `","thresholds":{"low_threshold":1,"med_threshold":2,"high_threshold":2},"signers":[{"key":"GOTHER"}]}`,
			`{"id":"` + issuer + `","thresholds":{"low_threshold":1,"med_threshold":2,"high_threshold":2},"signers":[{"key":"GOTHER","weight":null}]}`,
		} {
			client := &http.Client{Transport: recordedTransport{
				http.MethodGet + " " + horizon + "/accounts/" + issuer: recordedResponse{body: body},
			}}
			res := Run(ctx(), IssuerSigners{HorizonURL: horizon, HTTPClient: client}, Subject{Asset: ngnc})
			if res.Determined || res.Failed() {
				t.Fatalf("missing/null signer weight must be undetermined, got %+v for %s", res, body)
			}
			if !strings.Contains(res.Reason, "missing weight") {
				t.Errorf("reason = %q, want mention of missing weight", res.Reason)
			}
		}
	})

	t.Run("missing or null threshold field is undetermined", func(t *testing.T) {
		for _, body := range []string{
			`{"id":"` + issuer + `","thresholds":{"low_threshold":1,"high_threshold":2},"signers":[{"key":"` + issuer + `","weight":1}]}`,
			`{"id":"` + issuer + `","thresholds":{"low_threshold":1,"med_threshold":null,"high_threshold":2},"signers":[{"key":"` + issuer + `","weight":1}]}`,
		} {
			client := &http.Client{Transport: recordedTransport{
				http.MethodGet + " " + horizon + "/accounts/" + issuer: recordedResponse{body: body},
			}}
			res := Run(ctx(), IssuerSigners{HorizonURL: horizon, HTTPClient: client}, Subject{Asset: ngnc})
			if res.Determined || res.Failed() {
				t.Fatalf("missing/null threshold must be undetermined, got %+v for %s", res, body)
			}
			if !strings.Contains(res.Reason, "missing one or more threshold") {
				t.Errorf("reason = %q, want mention of missing threshold", res.Reason)
			}
		}
	})

	t.Run("descriptor documents limits", func(t *testing.T) {
		d := IssuerSigners{}.Describe()
		if err := d.Validate(); err != nil {
			t.Fatalf("descriptor invalid: %v", err)
		}
		for _, limit := range []string{"off-chain", "distribution", "reserve"} {
			if !strings.Contains(strings.ToLower(d.CannotDetermine), limit) {
				t.Errorf("CannotDetermine %q should document limit involving %q", d.CannotDetermine, limit)
			}
		}
	})
}
