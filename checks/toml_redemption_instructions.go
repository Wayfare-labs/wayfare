package checks

import (
	"context"
	"strings"
	"time"

	"github.com/Wayfare-labs/wayfare/anchor"
)

// RedemptionInstructions checks that a fiat-anchored currency's [[CURRENCIES]]
// entry in stellar.toml publishes non-empty redemption_instructions.
//
// # Why this matters
//
// A fiat-pegged token is only as useful as its exit to fiat. SEP-1 provides
// redemption_instructions so an anchor can tell holders how to redeem the
// asset. For a fiat-anchored currency, publishing those instructions is a
// basic counterparty fact; for unanchored or non-fiat currencies, the field
// does not apply and this check reports undetermined rather than failing.
//
// # What it can determine
//
// Whether a currency declared as is_asset_anchored=true and
// anchor_asset_type="fiat" publishes non-empty redemption_instructions in
// stellar.toml.
//
// # What it cannot determine
//
// Whether the published instructions are accurate, complete, affordable, or
// honoured when a holder tries to redeem. This check reads only the presence
// of non-empty text in stellar.toml; it never tests a redemption.
//
// Costs nothing: it reads a stellar.toml that has already been fetched.
type RedemptionInstructions struct{}

// Describe implements Check.
func (RedemptionInstructions) Describe() Descriptor {
	return Descriptor{
		ID:       "toml.redemption-instructions",
		Scope:    ScopeAsset,
		Cost:     CostFree,
		Severity: SeverityNotice,
		Title:    "Fiat-anchored asset publishes redemption_instructions in stellar.toml",
		CanDetermine: "Whether a fiat-anchored currency's [[CURRENCIES]] entry in " +
			"stellar.toml (is_asset_anchored=true and anchor_asset_type=\"fiat\") " +
			"declares non-empty redemption_instructions.",
		CannotDetermine: "Whether the published instructions are accurate, complete, " +
			"affordable, or actually honoured by the anchor. This check observes only " +
			"that non-empty text is published; it does not evaluate terms or attempt " +
			"a redemption.",
	}
}

// Run implements Check.
func (c RedemptionInstructions) Run(_ context.Context, s Subject) CheckResult {
	d := c.Describe()

	if s.Profile == nil {
		return Undetermined(d, s,
			"no stellar.toml has been resolved for this asset, so no redemption_instructions were declared to check")
	}
	if s.Asset.Code == "" {
		return Undetermined(d, s, "no asset was named in the subject")
	}

	at := s.Profile.FetchedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	tomlURL := anchor.TOMLURL(s.Profile.Domain)

	entry, found := findCurrency(s.Profile, s.Asset.Code, s.Asset.Issuer)
	if !found {
		return Undetermined(d, s,
			"the resolved stellar.toml lists no [[CURRENCIES]] entry matching this code and issuer, "+
				"so the anchor declares nothing about it",
			Evidence{
				Source:     tomlURL,
				Observed:   "no matching [[CURRENCIES]] entry",
				ObservedAt: at,
			})
	}

	assetType := strings.TrimSpace(entry.AnchorAssetType)
	if !entry.IsAssetAnchored {
		if entry.IsAssetAnchoredSet {
			return Undetermined(d, s,
				"the [[CURRENCIES]] entry is not declared as an anchored asset (is_asset_anchored=false), "+
					"so fiat redemption_instructions do not apply",
				Evidence{
					Source:     tomlURL + " → [[CURRENCIES]] code=" + entry.Code + " is_asset_anchored",
					Observed:   "false",
					ObservedAt: at,
				})
		}
		return Undetermined(d, s,
			"the [[CURRENCIES]] entry does not declare a valid is_asset_anchored value, "+
				"so it cannot be identified as a fiat-anchored currency",
			Evidence{
				Source:     tomlURL + " → [[CURRENCIES]] code=" + entry.Code + " is_asset_anchored",
				Observed:   "(field absent or invalid)",
				ObservedAt: at,
			})
	}
	if !strings.EqualFold(assetType, "fiat") {
		reason := "the [[CURRENCIES]] entry declares no anchor_asset_type, so it cannot be identified as a fiat-anchored currency"
		if assetType != "" {
			reason = "the [[CURRENCIES]] entry declares anchor_asset_type=\"" + assetType +
				"\", not \"fiat\", so this check does not apply"
		}
		return Undetermined(d, s, reason, Evidence{
			Source:     tomlURL + " → [[CURRENCIES]] code=" + entry.Code + " anchor_asset_type",
			Observed:   quoteOrAbsent(assetType),
			ObservedAt: at,
		})
	}

	instructions := strings.TrimSpace(entry.RedemptionInstructions)
	ev := Evidence{
		Source:     tomlURL + " → [[CURRENCIES]] code=" + entry.Code + " redemption_instructions",
		Observed:   quoteOrAbsent(instructions),
		ObservedAt: at,
	}

	if instructions == "" {
		return Fail(d, s,
			"the fiat-anchored currency entry publishes no redemption_instructions in stellar.toml",
			ev)
	}

	return Pass(d, s,
		"the fiat-anchored currency entry publishes redemption_instructions in stellar.toml",
		ev)
}
