package server

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestRequestIDAcceptedAndExposed(t *testing.T) {
	const incoming = "valid-id-1"
	var contextID string
	handler := withRequestID(withCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contextID = requestID(r.Context())
		w.WriteHeader(http.StatusNoContent)
	})))

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	req.Header.Set(requestIDHeader, incoming)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get(requestIDHeader); got != incoming {
		t.Errorf("%s = %q, want accepted incoming ID %q", requestIDHeader, got, incoming)
	}
	if contextID != incoming {
		t.Errorf("context request ID = %q, want %q", contextID, incoming)
	}
	exposed := rec.Header().Get("Access-Control-Expose-Headers")
	if !strings.Contains(exposed, "X-Request-Id") {
		t.Errorf("Access-Control-Expose-Headers = %q, want X-Request-Id", exposed)
	}
}

func TestRequestIDReplacesHostileIncoming(t *testing.T) {
	invalid := []string{
		"",
		"short",
		strings.Repeat("x", 65),
		"bad\nid",
	}
	for _, incoming := range invalid {
		t.Run(regexp.QuoteMeta(incoming), func(t *testing.T) {
			handler := withRequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
			req.Header.Set(requestIDHeader, incoming)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			got := rec.Header().Get(requestIDHeader)
			if got == incoming {
				t.Fatalf("%s echoed hostile input %q", requestIDHeader, incoming)
			}
			if len(got) != 32 || !requestIDPattern.MatchString(got) {
				t.Errorf("%s = %q, want a 32-character generated ID", requestIDHeader, got)
			}
		})
	}
}

func TestRequestIDEveryResponse(t *testing.T) {
	handler := (&Server{}).Handler()
	for _, tc := range []struct {
		name   string
		method string
		path   string
		status int
	}{
		{name: "404", method: http.MethodGet, path: "/missing", status: http.StatusNotFound},
		{name: "405", method: http.MethodPost, path: "/api/v1/corridor", status: http.StatusMethodNotAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get(requestIDHeader); !requestIDPattern.MatchString(got) {
				t.Errorf("%s = %q, want a generated ID", requestIDHeader, got)
			}
		})
	}

	limited := (&Server{Limiter: NewRateLimiter(1, 1)}).Handler()
	for i, want := range []int{http.StatusNotFound, http.StatusTooManyRequests} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/missing", nil)
		rec := httptest.NewRecorder()
		limited.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("rate-limit request %d status = %d, want %d", i+1, rec.Code, want)
		}
		if got := rec.Header().Get(requestIDHeader); !requestIDPattern.MatchString(got) {
			t.Errorf("rate-limit request %d %s = %q, want a generated ID", i+1, requestIDHeader, got)
		}
	}

	internal := withRequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "failure", http.StatusInternalServerError)
	}))
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	internal.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("500 status = %d, want 500", rec.Code)
	}
	if got := rec.Header().Get(requestIDHeader); !requestIDPattern.MatchString(got) {
		t.Errorf("%s = %q, want a generated ID", requestIDHeader, got)
	}
}

func TestRequestIDCorridorLog(t *testing.T) {
	var logs bytes.Buffer
	SetLogger(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { SetLogger(nil) })

	const incoming = "corridor-id"
	srv := testServer(t, liveNGNCPaths, "660")
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		srv.URL+"/api/corridor?from=USDC&to=NGNC&sizes=100", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(requestIDHeader, incoming)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(logs.String(), `msg="corridor measured"`) ||
		!strings.Contains(logs.String(), "request_id="+incoming) {
		t.Errorf("corridor log = %q, want request_id=%s", logs.String(), incoming)
	}
}

func TestRequestIDRateLimitLog(t *testing.T) {
	var logs bytes.Buffer
	SetLogger(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { SetLogger(nil) })

	const incoming = "limited-id"
	handler := (&Server{Limiter: NewRateLimiter(1, 1)}).Handler()
	for i := 0; i < 2; i++ {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/missing", nil)
		req.Header.Set(requestIDHeader, incoming)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if i == 1 && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("second status = %d, want 429", rec.Code)
		}
	}

	if !strings.Contains(logs.String(), `msg="request rate limited"`) ||
		!strings.Contains(logs.String(), "request_id="+incoming) {
		t.Errorf("rate-limit log = %q, want request_id=%s", logs.String(), incoming)
	}
}
