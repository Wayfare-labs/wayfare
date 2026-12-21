package checks

import (
	"strings"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
)

func TestRedemptionInstructions(t *testing.T) {
	const issuer = "GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6"
	ngnc := asset.Stellar("NGNC", issuer)
	fetchedAt := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	profileWith := func(currencies ...anchor.Currency) *anchor.Profile {
		return &anchor.Profile{
			Domain:    "ngnc.online",
			FetchedAt: fetchedAt,
			TOML:      anchor.TOML{Currencies: currencies},
		}
	}

	boolPtr := func(v bool) *bool { return &v }

	cases := []struct {
		name       string
		subject    Subject
		determined bool
		passed     bool
		contains   string
		observed   string
	}{
		{
			name:       "nil profile is undetermined",
			subject:    Subject{Asset: ngnc},
			determined: false,
			contains:   "no stellar.toml",
		},
		{
			name: "empty asset code is undetermined",
			subject: Subject{
				Profile: profileWith(anchor.Currency{Code: "NGNC", Issuer: issuer}),
			},
			determined: false,
			contains:   "no asset",
		},
		{
			name: "missing currency entry is undetermined",
			subject: Subject{
				Asset: ngnc,
				Profile: profileWith(anchor.Currency{
					Code:                   "GHSC",
					Issuer:                 issuer,
					IsAssetAnchored:        boolPtr(true),
					AnchorAssetType:        "fiat",
					RedemptionInstructions: "Redeem via SEP-24.",
				}),
			},
			determined: false,
			contains:   "[[CURRENCIES]]",
		},
		{
			name: "explicitly unanchored asset is undetermined with false evidence",
			subject: Subject{
				Asset: ngnc,
				Profile: profileWith(anchor.Currency{
					Code:            "NGNC",
					Issuer:          issuer,
					IsAssetAnchored: boolPtr(false),
					AnchorAssetType: "fiat",
				}),
			},
			determined: false,
			contains:   "is_asset_anchored=false",
			observed:   "false",
		},
		{
			name: "absent is_asset_anchored is undetermined without claiming false",
			subject: Subject{
				Asset: ngnc,
				Profile: profileWith(anchor.Currency{
					Code:            "NGNC",
					Issuer:          issuer,
					IsAssetAnchored: nil,
					AnchorAssetType: "fiat",
				}),
			},
			determined: false,
			contains:   "does not declare a valid is_asset_anchored",
			observed:   "(field absent or invalid)",
		},
		{
			name: "non-fiat anchored asset is undetermined",
			subject: Subject{
				Asset: ngnc,
				Profile: profileWith(anchor.Currency{
					Code:            "NGNC",
					Issuer:          issuer,
					IsAssetAnchored: boolPtr(true),
					AnchorAssetType: "crypto",
				}),
			},
			determined: false,
			contains:   `anchor_asset_type="crypto"`,
		},
		{
			name: "anchored asset with missing anchor_asset_type is undetermined",
			subject: Subject{
				Asset: ngnc,
				Profile: profileWith(anchor.Currency{
					Code:            "NGNC",
					Issuer:          issuer,
					IsAssetAnchored: boolPtr(true),
				}),
			},
			determined: false,
			contains:   "anchor_asset_type",
		},
		{
			name: "fiat-anchored currency with empty instructions fails",
			subject: Subject{
				Asset: ngnc,
				Profile: profileWith(anchor.Currency{
					Code:                   "NGNC",
					Issuer:                 issuer,
					IsAssetAnchored:        boolPtr(true),
					AnchorAssetType:        "fiat",
					RedemptionInstructions: "   ",
				}),
			},
			determined: true,
			passed:     false,
			contains:   "no redemption_instructions",
		},
		{
			name: "fiat-anchored currency with non-empty instructions passes",
			subject: Subject{
				Asset: ngnc,
				Profile: profileWith(anchor.Currency{
					Code:                   "NGNC",
					Issuer:                 issuer,
					IsAssetAnchored:        boolPtr(true),
					AnchorAssetType:        "FIAT",
					RedemptionInstructions: "Redeem 1:1 to a Nigerian bank account via SEP-24.",
				}),
			},
			determined: true,
			passed:     true,
			contains:   "publishes redemption_instructions",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Run(ctx(), RedemptionInstructions{}, tc.subject)
			if res.Determined != tc.determined {
				t.Fatalf("determined = %v, want %v (summary=%q reason=%q)",
					res.Determined, tc.determined, res.Summary, res.Reason)
			}
			if tc.determined && res.Passed != tc.passed {
				t.Fatalf("passed = %v, want %v (summary=%q)", res.Passed, tc.passed, res.Summary)
			}
			if !tc.determined && res.Failed() {
				t.Error("undetermined result must not report Failed()")
			}
			if !strings.Contains(res.Summary+" "+res.Reason, tc.contains) {
				t.Errorf("summary/reason %q / %q does not contain %q", res.Summary, res.Reason, tc.contains)
			}
			if tc.observed != "" {
				if len(res.Evidence) == 0 || res.Evidence[0].Observed != tc.observed {
					t.Errorf("evidence = %+v, want Observed %q", res.Evidence, tc.observed)
				}
			}
			if tc.determined {
				if len(res.Evidence) == 0 {
					t.Fatal("determined result must carry evidence")
				}
				if !res.Evidence[0].ObservedAt.Equal(fetchedAt) {
					t.Errorf("evidence ObservedAt = %v, want profile FetchedAt %v",
						res.Evidence[0].ObservedAt, fetchedAt)
				}
			}
		})
	}
}
