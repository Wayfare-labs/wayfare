package checks

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
	"github.com/Wayfare-labs/wayfare/refrate"
)

// bookMetrics returns every metric that reads the order book, each pointed at
// a Horizon serving body for /order_book.
func bookMetrics(t *testing.T, body string) map[string]Metric {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/hal+json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c := &dex.Client{HorizonURL: srv.URL, HTTPClient: srv.Client()}
	return map[string]Metric{
		"spread":        SpreadMetric{DEX: c},
		"depth":         DepthMetric{DEX: c},
		"concentration": ConcentrationMetric{DEX: c},
		"deviation": DeviationMetric{DEX: c, Reference: refrate.Rate{
			Base: "USD", Quote: "NGN", Mid: decimal.RequireFromString("100"),
			Source: "static", AsOf: time.Now().UTC(),
		}},
	}
}

// TestBookMetricsRefuseMalformedLevels is #891: a malformed level is a fact
// about the response, not the market. No book metric may turn one into
// "empty", "one-sided" or a value computed from the levels that survived;
// each reports undetermined, names the malformed count, and carries it in
// evidence.
func TestBookMetricsRefuseMalformedLevels(t *testing.T) {
	cases := []struct {
		name, body, count string
	}{
		{
			"one malformed price among valid levels",
			`{"bids":[{"price":"oops","amount":"1"},{"price":"99","amount":"1"}],
			  "asks":[{"price":"101","amount":"1"}]}`,
			"1 malformed levels (bids: 1, asks: 0)",
		},
		{
			"one malformed amount among valid levels",
			`{"bids":[{"price":"99","amount":"1"}],
			  "asks":[{"price":"101","amount":"-5"},{"price":"102","amount":"1"}]}`,
			"1 malformed levels (bids: 0, asks: 1)",
		},
		{
			"every level malformed",
			`{"bids":[{"price":"oops","amount":"1"},{"price":"99","amount":"x"}],
			  "asks":[{"price":"1e999999999","amount":"1"}]}`,
			"3 malformed levels (bids: 2, asks: 1)",
		},
		{
			"malformed bids beside a clean ask side",
			`{"bids":[{"price":"","amount":"1"}],
			  "asks":[{"price":"101","amount":"1"}]}`,
			"1 malformed levels (bids: 1, asks: 0)",
		},
	}
	for _, tc := range cases {
		for name, m := range bookMetrics(t, tc.body) {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				r := RunMetric(ctx(), m, Subject{Send: asset.Native(), Receive: asset.NGNC()})
				if r.Determined {
					t.Fatalf("determined %s from a book with malformed levels", r.Value)
				}
				for _, word := range []string{"empty", "one-sided", "nobody is"} {
					if strings.Contains(r.Reason, word) {
						t.Errorf("reason %q calls a malformed book %q; it is unreadable, not a market fact", r.Reason, word)
					}
				}
				if !strings.Contains(r.Reason, "unreadable") || !strings.Contains(r.Reason, tc.count) {
					t.Errorf("reason = %q, want it to say unreadable with %q", r.Reason, tc.count)
				}
				var inEvidence bool
				for _, e := range r.Evidence {
					if strings.Contains(e.Observed, "malformed:") {
						inEvidence = true
					}
				}
				if !inEvidence {
					t.Errorf("evidence %+v does not carry the malformed count", r.Evidence)
				}
			})
		}
	}
}

// TestBookMetricsUnchangedOnCleanBook: the guard costs nothing on a book with
// no malformed levels — an empty book is still "empty", a clean book is still
// priced.
func TestBookMetricsUnchangedOnCleanBook(t *testing.T) {
	empty := bookMetrics(t, `{"bids":[],"asks":[]}`)
	r := RunMetric(ctx(), empty["spread"], Subject{Send: asset.Native(), Receive: asset.NGNC()})
	if r.Determined || !strings.Contains(r.Reason, "empty") {
		t.Errorf("empty book: determined=%v reason=%q, want undetermined and empty", r.Determined, r.Reason)
	}

	clean := bookMetrics(t, `{"bids":[{"price":"99","amount":"1"}],"asks":[{"price":"101","amount":"1"}]}`)
	r = RunMetric(ctx(), clean["spread"], Subject{Send: asset.Native(), Receive: asset.NGNC()})
	if !r.Determined {
		t.Errorf("clean book: undetermined (%s), want a spread", r.Reason)
	}
}
