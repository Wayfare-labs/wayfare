package checks

import (
	"context"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/asset"
)

// Two live EURC issuers exist on pubnet (research-EURC-issuers.md, #1080):
// Circle's and Mykobo's. Identity is the issuer, not the code, so the
// unregistered-intermediate check must judge each hop by its own issuer: a
// path that holds one EURC and routes through the other must fail, naming the
// issuer it actually saw.
const (
	circleEURCIssuer = "GDHU6WRG4IEQXM5NZ4BMPKOXHW76MZM4Y2IEMFDVXBSDP6SJY4ITNPP2"
	mykoboEURCIssuer = "GAQRF3UGHBT6JYQZ7YSUYCIYWAF4T2SAA5237Q5LIQYJOHHFAWDXZ7NM"
)

func TestEURCLookalikeMykoboHopOnCirclePath(t *testing.T) {
	circle := asset.Stellar("EURC", circleEURCIssuer)
	mykobo := asset.Stellar("EURC", mykoboEURCIssuer)

	s := Subject{
		Send:          asset.USDC(),
		Receive:       circle,
		Intermediates: []asset.Asset{mykobo},
	}
	res := Run(context.Background(), UnverifiedIntermediates{}, s)

	if !res.Failed() {
		t.Fatalf("a Mykobo EURC hop on a Circle EURC path was not flagged: %s", res.Summary)
	}
	if !strings.Contains(res.Summary, "EURC") || !strings.Contains(res.Summary, mykoboEURCIssuer) {
		t.Errorf("summary must name the EURC code and the unverified issuer: %q", res.Summary)
	}
	if len(res.Evidence) != 1 || !strings.Contains(res.Evidence[0].Observed, mykoboEURCIssuer) {
		t.Errorf("evidence = %+v, want the Mykobo issuer verbatim", res.Evidence)
	}
}

// Circle's issuer is registered (#1075), so a Circle hop on a Mykobo path is
// a verified hop and passes: the check judges each hop by its own issuer, and
// only the unregistered Mykobo issuer is a lookalike (see the test above).
func TestEURCLookalikeCircleHopOnMykoboPathPasses(t *testing.T) {
	circle := asset.Stellar("EURC", circleEURCIssuer)
	mykobo := asset.Stellar("EURC", mykoboEURCIssuer)

	s := Subject{
		Send:          asset.USDC(),
		Receive:       mykobo,
		Intermediates: []asset.Asset{circle},
	}
	res := Run(context.Background(), UnverifiedIntermediates{}, s)

	if !res.Determined || !res.Passed {
		t.Fatalf("a registered Circle EURC hop = determined=%v passed=%v: %s", res.Determined, res.Passed, res.Summary)
	}
}

// The control: the same position filled by a registered issuer passes. The
// warning above is about the issuer, not about the code EURC.
func TestEURCLookalikeRegisteredIssuerPasses(t *testing.T) {
	s := Subject{
		Send:          asset.USDC(),
		Receive:       asset.Stellar("EURC", circleEURCIssuer),
		Intermediates: []asset.Asset{asset.USDZ()},
	}
	res := Run(context.Background(), UnverifiedIntermediates{}, s)

	if !res.Determined || !res.Passed {
		t.Fatalf("a verified hop = determined=%v passed=%v: %s", res.Determined, res.Passed, res.Summary)
	}
}
