package route_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
	"github.com/Wayfare-labs/wayfare/refrate"
	"github.com/Wayfare-labs/wayfare/route"
)

// ingestionEngine prices USDC -> NGNC one path per rung and serves Horizon's
// root with the given body (empty answers the root with an error).
func ingestionEngine(t *testing.T, root string) *route.Engine {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			if root == "" {
				http.Error(w, "down", http.StatusInternalServerError)
				return
			}
			_, _ = fmt.Fprint(w, root)
			return
		}
		amount := r.URL.Query().Get("source_amount")
		d, err := decimal.NewFromString(amount)
		if err != nil {
			http.Error(w, "bad amount", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintf(w, `{"_embedded":{"records":[{
			"source_asset_type":"credit_alphanum4","source_asset_code":"USDC",
			"source_asset_issuer":"GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN",
			"source_amount":%q,
			"destination_asset_type":"credit_alphanum4","destination_asset_code":"NGNC",
			"destination_asset_issuer":"GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6",
			"destination_amount":%q,"path":[]}]}}`, amount, d.Mul(decimal.RequireFromString("1500")).String())
	}))
	t.Cleanup(srv.Close)
	return &route.Engine{
		DEX: &dex.Client{HorizonURL: srv.URL},
		RefRate: refrate.NewStatic(map[string]decimal.Decimal{
			"USD/NGN": decimal.RequireFromString("1500"),
		}),
	}
}

func rootAt(closed time.Time) string {
	return fmt.Sprintf(`{"history_latest_ledger":61000000,"core_ledger_seq":61000001,"history_latest_ledger_closed_at":%q}`,
		closed.UTC().Format(time.RFC3339))
}

func ladderOf(t *testing.T, e *route.Engine) *route.LadderResult {
	t.Helper()
	l, err := e.Ladder(context.Background(), route.LadderRequest{
		SendAsset:      asset.USDC(),
		ReceiveAsset:   asset.NGNC(),
		Sizes:          []decimal.Decimal{decimal.RequireFromString("100")},
		ReferenceBase:  "USD",
		ReferenceQuote: "NGN",
	})
	if err != nil {
		t.Fatalf("Ladder: %v", err)
	}
	return l
}

// A root whose newest ledger closed long ago qualifies the Finding and
// records the lag; the verdict and integrity are untouched.
func TestStaleIngestionQualifiesTheFindingOnly(t *testing.T) {
	fresh := ladderOf(t, ingestionEngine(t, rootAt(time.Now())))
	stale := ladderOf(t, ingestionEngine(t, rootAt(time.Now().Add(-time.Hour))))

	if fresh.Ingestion == nil || fresh.Ingestion.Stale {
		t.Fatalf("fresh root: Ingestion = %+v, want a reading that is not stale", fresh.Ingestion)
	}
	if strings.Contains(fresh.Finding, "ingested ledger") {
		t.Errorf("fresh ladder's Finding was qualified: %q", fresh.Finding)
	}
	if stale.Ingestion == nil || !stale.Ingestion.Stale {
		t.Fatalf("stale root: Ingestion = %+v, want stale", stale.Ingestion)
	}
	if !strings.Contains(stale.Finding, "newest ingested ledger closed") {
		t.Errorf("stale ladder's Finding is not qualified: %q", stale.Finding)
	}
	if stale.Integrity != fresh.Integrity || stale.Rungs[0].Result.Quotes[0].Verdict != fresh.Rungs[0].Result.Quotes[0].Verdict {
		t.Error("staleness changed the integrity or a verdict; it may only qualify the Finding")
	}
}

// An unreadable root, or one with no close time, is unknown: no reading and
// no qualification, never a zero lag that would read as fresh.
func TestUnknownIngestionIsNotReportedAsFresh(t *testing.T) {
	for name, root := range map[string]string{
		"root failing":  "",
		"no close time": `{"history_latest_ledger":61000000,"core_ledger_seq":61000001}`,
	} {
		l := ladderOf(t, ingestionEngine(t, root))
		if l.Ingestion != nil {
			t.Errorf("%s: Ingestion = %+v, want nil (unknown)", name, l.Ingestion)
		}
		if strings.Contains(l.Finding, "ingested ledger") {
			t.Errorf("%s: Finding was qualified: %q", name, l.Finding)
		}
	}
}
