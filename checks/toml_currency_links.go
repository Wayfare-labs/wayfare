package checks

import (
	"time"

	"github.com/Wayfare-labs/wayfare/anchor"
)

// unreadCurrencyLink is what a check returns instead of "not listed" when the
// asset was not found but a linked currency file that could describe it was not
// read. The second result is false when there is no such link, and the check's
// own answer stands.
func unreadCurrencyLink(d Descriptor, s Subject, p *anchor.Profile, at time.Time, ev ...Evidence) (CheckResult, bool) {
	link, unread := p.UnresolvedLink(s.Asset.Code, s.Asset.Issuer)
	if !unread {
		return CheckResult{}, false
	}
	return Undetermined(d, s,
		"the stellar.toml links a currency file that could not be read, so whether it lists this asset is unknown: "+link.Failure,
		append(ev, Evidence{
			Source:     anchor.TOMLURL(p.Domain) + " → [[CURRENCIES]] toml=" + link.URL,
			Observed:   link.Failure,
			ObservedAt: at,
		})...), true
}
