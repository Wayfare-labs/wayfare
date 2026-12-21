package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthcheckHealthyServerExitsZero(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("path = %q, want /healthz", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ts.Close()

	if code := runHealthcheck(ts.URL+"/healthz", ""); code != 0 {
		t.Fatalf("runHealthcheck(healthy) = %d, want 0", code)
	}
}

func TestHealthcheckStoppedServerExitsOne(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := ts.URL + "/healthz"
	ts.Close()

	if code := runHealthcheck(url, ""); code != 1 {
		t.Fatalf("runHealthcheck(stopped) = %d, want 1", code)
	}
}

func TestHealthcheckNonOKStatusExitsOne(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"degraded"}`))
	}))
	defer ts.Close()

	if code := runHealthcheck(ts.URL+"/healthz", ""); code != 1 {
		t.Fatalf("runHealthcheck(degraded) = %d, want 1", code)
	}
}

func TestHealthcheckTargetUsesPortFromAddr(t *testing.T) {
	if got := healthcheckTarget("", "0.0.0.0:9123"); got != "http://127.0.0.1:9123/healthz" {
		t.Fatalf("healthcheckTarget = %q", got)
	}
	if got := healthcheckTarget("http://example.test/healthz", ":9123"); got != "http://example.test/healthz" {
		t.Fatalf("explicit URL was not used: %q", got)
	}
}
