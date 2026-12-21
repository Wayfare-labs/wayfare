package checks

import (
	"context"
	"github.com/Wayfare-labs/wayfare/anchor"
	"strconv"
	"time"
)

// AssetAnchored reports only the issuer's explicit SEP-1 declaration.
type AssetAnchored struct{}

func (AssetAnchored) Describe() Descriptor {
	return Descriptor{
		ID: "toml.is-asset-anchored", Scope: ScopeAsset, Cost: CostFree, Severity: SeverityNotice,
		Title: "Issuer declares the asset anchored", CanDetermine: "Whether the matching currency explicitly declares is_asset_anchored.",
		CannotDetermine: "Whether the issuer holds reserves or honours redemption.",
	}
}
func (c AssetAnchored) Run(_ context.Context, s Subject) CheckResult {
	d := c.Describe()
	if s.Profile == nil || s.Asset.Code == "" || s.Asset.Issuer == "" {
		return Undetermined(d, s, "no resolved issuer and asset")
	}
	entry, ok := findCurrency(s.Profile, s.Asset.Code, s.Asset.Issuer)
	if !ok || entry.IsAssetAnchored == nil {
		return Undetermined(d, s, "no matching currency declares is_asset_anchored")
	}
	at := s.Profile.FetchedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	ev := Evidence{Source: anchor.TOMLURL(s.Profile.Domain) + " [[CURRENCIES]] " + entry.Code + " is_asset_anchored", Observed: strconv.FormatBool(*entry.IsAssetAnchored), ObservedAt: at}
	if *entry.IsAssetAnchored {
		return Pass(d, s, "issuer declares the asset anchored", ev)
	}
	return Fail(d, s, "issuer declares the asset unanchored", ev)
}
