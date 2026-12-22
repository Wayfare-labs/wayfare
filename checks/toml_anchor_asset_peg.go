package checks

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
)

// AnchorAssetMatchesPeg compares a token's declared anchor_asset with the
// currency the Wayfare registry scores it against.
//
// The ISO-4217 check answers whether the value looks like a currency code; this
// check answers whether it names the same currency the corridor benchmark uses.
// It reads only the already-fetched stellar.toml and the compiled-in registry.
type AnchorAssetMatchesPeg struct{}

// Describe implements Check.
func (AnchorAssetMatchesPeg) Describe() Descriptor {
	return Descriptor{
		ID:       "toml.anchor-asset-matches-peg",
		Scope:    ScopeAsset,
		Cost:     CostFree,
		Severity: SeverityNotice,
		Title:    "Declared anchor_asset matches the registry peg",
		CanDetermine: "Whether the token's stellar.toml anchor_asset equals the ISO-4217 " +
			"currency Wayfare scores it against in the registry.",
		CannotDetermine: "Whether the peg is real in economic terms, or whether a registered " +
			"token's peg is itself correct; only the two declarations are compared.",
	}
}

// Run implements Check.
func (c AnchorAssetMatchesPeg) Run(_ context.Context, s Subject) CheckResult {
	d := c.Describe()

	if s.Profile == nil {
		return Undetermined(d, s,
			"no stellar.toml has been resolved for this asset, so no anchor_asset can be compared")
	}
	if s.Asset.Code == "" {
		return Undetermined(d, s, "no asset was named in the subject")
	}

	peg, registered := asset.FiatPeg(s.Asset)
	entry, hasEntry := asset.LookupEntry(s.Asset)
	if !registered || !hasEntry || peg == "" {
		return Undetermined(d, s,
			"the asset is not a registered fiat peg in the Wayfare registry, so there is no peg to compare against")
	}

	at := s.Profile.FetchedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}

	currency, found := findCurrency(s.Profile, s.Asset.Code, s.Asset.Issuer)
	if !found {
		return Undetermined(d, s,
			"the resolved stellar.toml lists no [[CURRENCIES]] entry matching this code and issuer, so no anchor_asset was declared",
			Evidence{
				Source:     anchor.TOMLURL(s.Profile.Domain),
				Observed:   "no matching [[CURRENCIES]] entry",
				ObservedAt: at,
			})
	}

	declared := strings.TrimSpace(currency.AnchorAsset)
	ev := Evidence{
		Source: anchor.TOMLURL(s.Profile.Domain) + " → [[CURRENCIES]] code=" + currency.Code + " anchor_asset",
		Observed: fmt.Sprintf("anchor_asset=%q registry_peg=%q registry_verified=%s",
			declared, peg, entry.VerificationDate),
		ObservedAt: at,
	}
	registryEv := Evidence{
		Source:     "wayfare registry → asset " + s.Asset.Code + ":" + s.Asset.Issuer,
		Observed:   fmt.Sprintf("peg=%q verification_date=%s status=%s", peg, entry.VerificationDate, entry.Status),
		ObservedAt: at,
	}

	if declared == "" || !isISO4217Shaped(declared) {
		return Undetermined(d, s,
			"the declared anchor_asset is missing or malformed; toml.anchor-asset-iso4217 owns that finding", ev, registryEv)
	}

	if !strings.EqualFold(declared, peg) {
		return Fail(d, s,
			fmt.Sprintf("anchor_asset is %q but the registry scores this token against %q (verified %s)",
				declared, peg, entry.VerificationDate), ev, registryEv)
	}

	return Pass(d, s,
		fmt.Sprintf("anchor_asset is %q and matches the registry peg %q (verified %s)",
			strings.ToUpper(declared), peg, entry.VerificationDate), ev, registryEv)
}
