package checks

import (
	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
	"testing"
)

func TestAssetAnchored(t *testing.T) {
	a := asset.NGNC()
	for _, tc := range []struct {
		field              string
		determined, passed bool
	}{{"is_asset_anchored=true", true, true}, {"is_asset_anchored=false", true, false}, {"", false, false}} {
		profile := anchor.ProfileFromRaw("example.org", []byte("[[CURRENCIES]]\ncode=\""+a.Code+"\"\nissuer=\""+a.Issuer+"\"\n"+tc.field))
		r := Run(ctx(), AssetAnchored{}, Subject{Asset: a, Profile: profile})
		if r.Determined != tc.determined || r.Passed != tc.passed {
			t.Errorf("%q: %+v", tc.field, r)
		}
	}
}
