package server

import (
	"net/http"
	"testing"
	"time"
)

func TestTrendReturnsEffectiveLimit(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  int
	}{{"", 100}, {"&limit=25", 25}, {"&limit=500", 500}, {"&limit=1000", 500}} {
		t.Run(tc.query, func(t *testing.T) {
			srv := trendServer(t, nil)
			status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC"+tc.query)
			if status != http.StatusOK {
				t.Fatalf("status %d: %v", status, body)
			}
			if body["limit"] != float64(tc.want) {
				t.Errorf("limit=%v, want %d", body["limit"], tc.want)
			}
			if body["count"] != float64(0) {
				t.Errorf("count=%v, want zero available history", body["count"])
			}
		})
	}
}

func TestTrendLimitIsIndependentOfStoredCount(t *testing.T) {
	st := seedTrendStore(t, []trendSeed{{at: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), integrity: "DIRECT", mid: "1300", source: "recorded", loss: "25", verdict: "UNUSABLE"}})
	srv := trendServer(t, st)
	status, body := getJSON(t, srv.URL+"/api/corridor/trend?to=NGNC&limit=1000")
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, body)
	}
	if body["limit"] != float64(500) || body["count"] != float64(1) {
		t.Fatalf("limit/count=%v/%v", body["limit"], body["count"])
	}
}
