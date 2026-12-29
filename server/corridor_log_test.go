package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestCorridorRequestLog(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		outcome string
	}{
		{"measured", http.StatusOK, "measured"},
		{"stored", http.StatusOK, "stale"},
		{"not modified", http.StatusNotModified, "stale"},
		{"fallback", http.StatusOK, "stale"},
		{"failed", http.StatusBadGateway, "failed"},
		{"timeout", http.StatusGatewayTimeout, "timeout"},
		{"invalid", http.StatusBadRequest, "failed"},
		{"method", http.StatusMethodNotAllowed, "failed"},
		{"no history", http.StatusNotFound, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := pkgLogger
			SetLogger(slog.New(slog.NewJSONHandler(&logs, nil)))
			t.Cleanup(func() { SetLogger(previous) })

			s := &Server{}
			const path = "/api/v1/corridor"
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path+"?sizes=10,100", nil)
			req.Header.Set(requestIDHeader, "corridor-log")
			from := "USDC"
			switch tc.name {
			case "measured":
				s.Engine = newEngine(pricedHorizonURL(t), "1500")
			case "stored", "not modified", "fallback":
				s.Store = storedRun(t, t.TempDir(), time.Now().UTC().Add(-time.Hour))
				s.HistoryFirst = tc.name != "fallback"
				s.Engine = newEngine(closedHorizonURL(t), "1500")
				if tc.name == "not modified" {
					req.Header.Set("If-None-Match", "*")
				}
			case "failed":
				s.Engine = newEngine(closedHorizonURL(t), "1500")
			case "timeout":
				s.Engine = newEngine(slowHorizonURL(t), "1500")
				s.Timeout = 50 * time.Millisecond
			case "invalid":
				from = "UNKNOWN"
				req.URL.RawQuery += "&from=" + from
			case "method":
				req.Method = http.MethodPost
			case "no history":
				s.Store = emptyStore(t)
				s.HistoryFirst = true
			}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body)
			}

			// Unmarshal one object: a missing or duplicate log line is an error.
			var entry map[string]any
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatalf("expected one request log: %v, got %q", err, logs.String())
			}
			for key, want := range map[string]any{
				"msg": "corridor measured", "request_id": "corridor-log",
				"method": req.Method, "path": path, "from": from, "to": "NGNC",
				"sizes": "10,100", "outcome": tc.outcome, "status": float64(w.Code),
				"live": tc.outcome == "measured",
			} {
				if entry[key] != want {
					t.Errorf("%s = %v, want %v", key, entry[key], want)
				}
			}
			duration, _ := entry["duration"].(string)
			if _, err := time.ParseDuration(duration); err != nil {
				t.Errorf("duration = %q: %v", duration, err)
			}
			if tc.status < 400 {
				if entry["integrity"] == nil || entry["error"] != nil || entry["rungs_completed"] != nil {
					t.Errorf("unexpected reading log: %s", logs.String())
				}
				return
			}
			var body map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if entry["error"] == nil || entry["error"] != body["error"] || entry["integrity"] != nil {
				t.Errorf("failure log = %s, response = %s", logs.String(), w.Body)
			}
			if (entry["rungs_completed"] != nil) != (tc.status == http.StatusGatewayTimeout) ||
				!reflect.DeepEqual(entry["rungs_completed"], body["rungs_completed"]) {
				t.Errorf("rungs_completed = %v, want %v", entry["rungs_completed"], body["rungs_completed"])
			}
		})
	}
}
