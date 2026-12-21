package route

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
)

// Every rung reaches the checks, priced or not, and a hole keeps the reason
// it is a hole.
func TestCorridorRungsKeepsEveryRungAndWhyItIsMissing(t *testing.T) {
	d := decimal.RequireFromString
	var nilLadder *LadderResult
	if got := nilLadder.CorridorRungs(); got != nil {
		t.Errorf("nil ladder gave %v, want nil", got)
	}

	l := &LadderResult{Rungs: []Rung{
		{SendAmount: d("1"), Result: &Result{Quotes: []Quote{{ReceiveAmount: d("1500"), EffectiveRate: d("1500")}}}},
		{SendAmount: d("10"), Result: &Result{Quotes: []Quote{{ReceiveAmount: d("14000")}}}},
		{SendAmount: d("100"), Err: errors.New("upstream down")},
		{SendAmount: d("1000")},
		{SendAmount: d("5000"), Result: &Result{Integrity: IntegrityNoMarket}},
		{SendAmount: d("9000"), Result: &Result{Notes: []string{"thin", "stale"}}},
		{SendAmount: d("9500"), Result: &Result{}},
	}}
	got := l.CorridorRungs()
	if len(got) != len(l.Rungs) {
		t.Fatalf("got %d rungs, want %d", len(got), len(l.Rungs))
	}
	if !got[0].Priced || !got[0].EffectiveRate.Equal(d("1500")) {
		t.Errorf("rung 0 = %+v, want priced at 1500", got[0])
	}
	if !got[1].Priced || !got[1].EffectiveRate.Equal(d("1400")) {
		t.Errorf("rung 1 = %+v, want a derived rate of 1400", got[1])
	}
	for i, want := range map[int]string{
		2: "upstream down",
		3: "rung was not measured",
		4: "no path at this size",
		5: "thin; stale",
		6: "no priced quote at this size",
	} {
		if got[i].Priced || got[i].Reason != want {
			t.Errorf("rung %d = %+v, want unpriced with reason %q", i, got[i], want)
		}
	}
}
