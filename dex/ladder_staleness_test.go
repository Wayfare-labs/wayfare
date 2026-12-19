package dex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLadderHorizonStaleness(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"history_latest_ledger": 12345,
			"history_latest_ledger_closed_at": "` + time.Now().Add(-10*time.Minute).Format(time.RFC3339) + `",
			"core_ledger_seq": 12345
		}`))
		_ = r
	}))
	defer srv.Close()

	c := &Client{HorizonURL: srv.URL}
	ctx := context.Background()

	meas, err := c.MeasureLadder(ctx, 1*time.Minute)
	if err != nil {
		t.Fatalf("unexpected measure ladder error: %v", err)
	}
	if meas.LedgerSequence != 12345 {
		t.Fatalf("got ledger %d, want 12345", meas.LedgerSequence)
	}
	if !meas.Stale {
		t.Fatalf("expected ladder measurement to be marked stale")
	}
	if meas.StalenessNote == "" {
		t.Fatalf("expected staleness note to be populated")
	}
}
