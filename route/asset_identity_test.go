package route

import (
	"math/rand"
	"reflect"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
)

// Two unregistered tokens that share a code and differ only by issuer: the
// case an asset code alone cannot tell apart.
var (
	fooGA = asset.Stellar("FOO", "GAFOOAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	fooGB = asset.Stellar("FOO", "GBFOOBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB")
)

func pathVia(hops ...asset.Asset) dex.Path {
	return dex.Path{
		SourceAsset:  asset.USDC(),
		SourceAmount: decimal.NewFromInt(100),
		DestAsset:    asset.NGNC(),
		DestAmount:   decimal.NewFromInt(150000),
		Hops:         hops,
	}
}

// TestPathCountDistinguishesIssuers pins #879: two paths whose hops share a
// code but not an issuer are two paths, even though Describe renders them
// identically.
func TestPathCountDistinguishesIssuers(t *testing.T) {
	a, b := pathVia(fooGA), pathVia(fooGB)
	if a.Describe() != b.Describe() {
		t.Fatalf("fixture no longer exercises the bug: Describe gives %q and %q", a.Describe(), b.Describe())
	}
	if got := distinctPathCount([]dex.Path{a, b}); got != 2 {
		t.Errorf("distinctPathCount = %d for two paths through different issuers' FOO; want 2", got)
	}

	// Negative: the same issuer-qualified path seen twice is still one path.
	if got := distinctPathCount([]dex.Path{a, pathVia(fooGA)}); got != 1 {
		t.Errorf("distinctPathCount = %d for one path seen twice; want 1", got)
	}
}

// TestUnknownHopOrderIsDeterministic shuffles the input 100 times and expects
// same-code unknown hops to come out in one order every time, ordered by
// issuer after code.
func TestUnknownHopOrderIsDeterministic(t *testing.T) {
	paths := []dex.Path{pathVia(fooGB), pathVia(fooGA), pathVia(asset.Native())}
	want := []asset.Asset{fooGA, fooGB}

	rng := rand.New(rand.NewSource(879))
	for run := 0; run < 100; run++ {
		rng.Shuffle(len(paths), func(i, j int) { paths[i], paths[j] = paths[j], paths[i] })
		_, _, unknown := classify(paths, asset.NGNC())
		if !reflect.DeepEqual(unknown, want) {
			t.Fatalf("run %d: unknown hops = %v; want %v", run, unknown, want)
		}
	}
}

// TestDependencyOrderIsDeterministic does the same for the aggregated
// depends_on and chain lists, which feed the record's hash input and are
// compared by runstore.TransitionsFromRecords.
func TestDependencyOrderIsDeterministic(t *testing.T) {
	deps := []asset.Asset{fooGB, fooGA}
	chain := []DependencyNode{
		{Asset: fooGB, Integrity: IntegrityDirect, Measured: true},
		{Asset: fooGA, Integrity: IntegrityDirect, Measured: true},
	}

	rng := rand.New(rand.NewSource(879))
	for run := 0; run < 100; run++ {
		rng.Shuffle(len(deps), func(i, j int) { deps[i], deps[j] = deps[j], deps[i] })
		rng.Shuffle(len(chain), func(i, j int) { chain[i], chain[j] = chain[j], chain[i] })
		l := &LadderResult{
			Request: LadderRequest{SendAsset: asset.USDC(), ReceiveAsset: asset.NGNC()},
			Rungs: []Rung{{SendAmount: decimal.NewFromInt(1), Result: &Result{
				Integrity: IntegrityDerivative,
				DependsOn: append([]asset.Asset(nil), deps...),
				Chain:     append([]DependencyNode(nil), chain...),
			}}},
		}
		l.summarise()

		if !reflect.DeepEqual(l.DependsOn, []asset.Asset{fooGA, fooGB}) {
			t.Fatalf("run %d: DependsOn = %v; want FOO:GA… before FOO:GB…", run, l.DependsOn)
		}
		if len(l.Chain) != 2 || l.Chain[0].Asset != fooGA || l.Chain[1].Asset != fooGB {
			t.Fatalf("run %d: Chain order = %v; want FOO:GA… before FOO:GB…", run, l.Chain)
		}
	}
}

// TestAssetLessOrdersByCodeThenIssuer pins the comparator itself, including
// that code still decides before issuer.
func TestAssetLessOrdersByCodeThenIssuer(t *testing.T) {
	cases := []struct {
		a, b asset.Asset
		want bool
	}{
		{fooGA, fooGB, true},
		{fooGB, fooGA, false},
		{fooGA, fooGA, false},
		{asset.Stellar("AAA", "GZ"), asset.Stellar("BBB", "GA"), true},
		{asset.Stellar("BBB", "GA"), asset.Stellar("AAA", "GZ"), false},
	}
	for _, tc := range cases {
		if got := assetLess(tc.a, tc.b); got != tc.want {
			t.Errorf("assetLess(%s:%s, %s:%s) = %v; want %v",
				tc.a.Code, tc.a.Issuer, tc.b.Code, tc.b.Issuer, got, tc.want)
		}
	}
}
