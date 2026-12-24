package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/runstore"
)

// badgeServer returns a Server backed by a fresh store holding recs.
func badgeServer(t *testing.T, recs ...*runstore.Record) *Server {
	t.Helper()
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		if err := st.Append(context.Background(), rec); err != nil {
			t.Fatal(err)
		}
	}
	return &Server{Store: st}
}

// badgeRecord builds a stored measurement for badge tests. scoredAgainst
// empty makes the record unscored (Reference.Scorable false).
func badgeRecord(corridor, integrity, floor, scoredAgainst string) *runstore.Record {
	return &runstore.Record{
		Version:    runstore.Version,
		Seq:        1,
		RecordedAt: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC),
		Corridor:   corridor,
		Integrity:  integrity,
		Reference: runstore.Reference{
			Mid:           "1349.67",
			Source:        "exchangerate-api",
			AsOf:          "2026-12-18T12:00:00Z",
			ScoredAgainst: scoredAgainst,
		},
		FloorLossPct: floor,
		FloorSize:    "0.1",
		WorstLossPct: "97.52",
		WorstSize:    "5000",
		Finding:      "badge test record",
		Rungs:        []runstore.Rung{},
	}
}

func badgeGet(t *testing.T, s *Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, target, nil))
	return rec
}

// A scored 0.00% is a measurement (the engine clamps better-than-reference to
// zero), not an absent answer. Only empty or unscored records say "no data".
func TestBadgeFloorLossIsNotCollapsed(t *testing.T) {
	cases := []struct {
		name          string
		floor         string
		scoredAgainst string
		want          string
	}{
		{"scored zero", "0.00", "exchangerate-api", "0.00%"},
		{"scored nonzero", "0.42", "exchangerate-api", "0.42%"},
		{"empty", "", "exchangerate-api", "no data"},
		{"unscored", "0.00", "", "no data"},
		{"unscored nonzero", "0.42", "", "no data"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := badgeServer(t, badgeRecord("USDC-NGNC", "DIRECT", c.floor, c.scoredAgainst))
			rec := badgeGet(t, s, "/badge/USDC-NGNC.svg")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if !strings.Contains(body, c.want) {
				t.Errorf("body does not contain %q", c.want)
			}
			if c.want != "no data" && strings.Contains(body, "no data") {
				t.Error("scored floor loss must not read as no data")
			}
		})
	}
}

func TestBadgeIntegrityStatesColoursAndLabels(t *testing.T) {
	states := []struct {
		integrity string
		colour    string
	}{
		{"DIRECT", "#2e7d32"},
		{"DERIVATIVE", "#f57c00"},
		{"NO-MARKET", "#c62828"},
		{"UNKNOWN", "#757575"},
	}
	for _, st := range states {
		t.Run(st.integrity, func(t *testing.T) {
			s := badgeServer(t, badgeRecord("USDC-NGNC", st.integrity, "0.42", "exchangerate-api"))
			rec := badgeGet(t, s, "/badge/USDC-NGNC.svg")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			body := rec.Body.String()
			if !strings.Contains(body, st.integrity) {
				t.Errorf("label %q missing from badge", st.integrity)
			}
			if !strings.Contains(body, "fill=\""+st.colour+"\"") {
				t.Errorf("colour %q missing from badge", st.colour)
			}
		})
	}
}

func TestBadgeUnknownCorridorIs404NoHistory(t *testing.T) {
	s := badgeServer(t)
	rec := badgeGet(t, s, "/badge/USDC-NGNC.svg")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != codeNoHistory {
		t.Errorf("code = %q, want %q", body["code"], codeNoHistory)
	}
}

func TestBadgeNoStoreIs404(t *testing.T) {
	s := &Server{}
	rec := badgeGet(t, s, "/badge/USDC-NGNC.svg")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != codeNoHistory {
		t.Errorf("code = %q, want %q", body["code"], codeNoHistory)
	}
}

func TestBadgeEmptyPathIs400(t *testing.T) {
	s := badgeServer(t)
	rec := badgeGet(t, s, "/badge/")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != codeInvalidQuery {
		t.Errorf("code = %q, want %q", body["code"], codeInvalidQuery)
	}
}

func TestBadgeLowercaseCorridorAndOptionalSVGSuffix(t *testing.T) {
	for _, target := range []string{"/badge/usdc-ngnc", "/badge/usdc-ngnc.svg", "/badge/USDC-NGNC"} {
		t.Run(target, func(t *testing.T) {
			s := badgeServer(t, badgeRecord("USDC-NGNC", "DIRECT", "0.42", "exchangerate-api"))
			rec := badgeGet(t, s, target)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
		})
	}
}

func TestBadgeSVGIsWellFormedXML(t *testing.T) {
	s := badgeServer(t, badgeRecord("USDC-NGNC", "DIRECT", "0.42", "exchangerate-api"))
	rec := badgeGet(t, s, "/badge/USDC-NGNC.svg")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var doc struct {
		XMLName xml.Name `xml:"svg"`
		Width   string   `xml:"width,attr"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("badge is not well-formed XML: %v", err)
	}
	if doc.XMLName.Local != "svg" {
		t.Errorf("root element = %q, want svg", doc.XMLName.Local)
	}
}

func TestBadgeHeaders(t *testing.T) {
	s := badgeServer(t, badgeRecord("USDC-NGNC", "DIRECT", "0.42", "exchangerate-api"))
	rec := badgeGet(t, s, "/badge/USDC-NGNC.svg")
	if got := rec.Header().Get("Content-Type"); got != "image/svg+xml; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=300" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
}

// A badge is a read of stored data only: Engine nil must not panic for either
// a hit or a miss.
func TestBadgeNeverTriggersMeasurement(t *testing.T) {
	bs := badgeServer(t, badgeRecord("USDC-NGNC", "DIRECT", "0.42", "exchangerate-api"))
	s := &Server{Store: bs.Store} // Engine nil
	if rec := badgeGet(t, s, "/badge/USDC-NGNC.svg"); rec.Code != http.StatusOK {
		t.Fatalf("hit: status = %d, want 200", rec.Code)
	}
	if rec := badgeGet(t, s, "/badge/USDC-XXX"); rec.Code != http.StatusNotFound {
		t.Fatalf("miss: status = %d, want 404", rec.Code)
	}
}

// TestBadgeAgeUsesPinnedClock checks that the badge's age text is computed
// from Server.clock(), so a pinned clock makes it deterministic.
func TestBadgeAgeUsesPinnedClock(t *testing.T) {
	bs := badgeServer(t, badgeRecord("USDC-NGNC", "DIRECT", "0.42", "exchangerate-api"))
	pinned := time.Date(2026, 12, 18, 12, 5, 0, 0, time.UTC)
	s := &Server{Store: bs.Store, now: func() time.Time { return pinned }}
	rec := badgeGet(t, s, "/badge/USDC-NGNC.svg")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "5m ago") {
		t.Fatalf("badge body does not contain the pinned age %q; want it to contain \"5m ago\"", "5m ago")
	}
}
