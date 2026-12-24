package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCORSAllowsOnlyDocumentedRequestHeaders(t *testing.T) {
	for _, requested := range []string{"Authorization", "Cookie, X-Consumer-Token", "if-none-match, CONTENT-TYPE, x-request-id", "Accept", ""} {
		t.Run(requested, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/api/corridor", nil)
			req.Header.Set("Origin", "https://consumer.example")
			req.Header.Set("Access-Control-Request-Headers", requested)
			rec := httptest.NewRecorder()
			withCORS(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("preflight reached handler") })).ServeHTTP(rec, req)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status %d", rec.Code)
			}
			allowed := strings.ToLower(rec.Header().Get("Access-Control-Allow-Headers"))
			if allowed != "accept, if-none-match, content-type, x-request-id" {
				t.Fatalf("allowed headers: %q", allowed)
			}
			if strings.Contains(allowed, "authorization") || strings.Contains(allowed, "cookie") || strings.Contains(allowed, "x-consumer-token") {
				t.Fatal("disallowed header was echoed")
			}
			if rec.Header().Get("Access-Control-Allow-Credentials") != "" {
				t.Fatal("credentials unexpectedly allowed")
			}
		})
	}
}
