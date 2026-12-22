package checks

import (
	"context"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
)

func TestAnchorAssetMatchesPeg(t *testing.T) {
	ngnc := asset.Stellar("NGNC", asset.LinkIOIssuer)
	unregistered := asset.Stellar("TESTC", "GISSUER")

	profile := func(currency anchor.Currency) *anchor.Profile {
		return &anchor.Profile{
			Domain:    "ngnc.online",
			FetchedAt: time.Date(2026, 8, 8, 0, 0, 0, 0, time.UTC),
			TOML: anchor.TOML{
				Currencies: []anchor.Currency{currency},
			},
		}
	}

	tests := []struct {
		name       string
		subject    Subject
		determined bool
		passed     bool
		wantText   string
	}{
		{
			name: "pass when anchor_asset matches registry peg",
			subject: Subject{
				Asset: ngnc,
				Profile: profile(anchor.Currency{
					Code: "NGNC", Issuer: asset.LinkIOIssuer, AnchorAsset: "NGN",
				}),
			},
			determined: true,
			passed:     true,
			wantText:   "2026-08-08",
		},
		{
			name: "fail when anchor_asset names a different well-formed code",
			subject: Subject{
				Asset: ngnc,
				Profile: profile(anchor.Currency{
					Code: "NGNC", Issuer: asset.LinkIOIssuer, AnchorAsset: "USD",
				}),
			},
			determined: true,
			passed:     false,
			wantText:   "USD",
		},
		{
			name: "undetermined when token is unregistered",
			subject: Subject{
				Asset: unregistered,
				Profile: profile(anchor.Currency{
					Code: "TESTC", Issuer: "GISSUER", AnchorAsset: "USD",
				}),
			},
			determined: false,
		},
		{
			name: "undetermined when TOML lacks the currency entry",
			subject: Subject{
				Asset:   ngnc,
				Profile: &anchor.Profile{Domain: "ngnc.online"},
			},
			determined: false,
		},
		{
			name: "undetermined when anchor_asset is malformed",
			subject: Subject{
				Asset: ngnc,
				Profile: profile(anchor.Currency{
					Code: "NGNC", Issuer: asset.LinkIOIssuer, AnchorAsset: "N1",
				}),
			},
			determined: false,
		},
		{
			name: "undetermined with no profile",
			subject: Subject{
				Asset: ngnc,
			},
			determined: false,
		},
	}

	check := AnchorAssetMatchesPeg{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := check.Run(context.Background(), tt.subject)
			if res.Determined != tt.determined {
				t.Fatalf("Determined = %v, want %v (%s)", res.Determined, tt.determined, res.Summary)
			}
			if tt.determined && res.Passed != tt.passed {
				t.Fatalf("Passed = %v, want %v (%s)", res.Passed, tt.passed, res.Summary)
			}
			if tt.wantText != "" && !containsString(res.Summary, tt.wantText) && !evidenceContains(res, tt.wantText) {
				t.Fatalf("result does not mention %q: summary=%q evidence=%+v", tt.wantText, res.Summary, res.Evidence)
			}
		})
	}
}

func containsString(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func evidenceContains(res CheckResult, sub string) bool {
	for _, ev := range res.Evidence {
		if containsString(ev.Observed, sub) || containsString(ev.Source, sub) {
			return true
		}
	}
	return false
}
