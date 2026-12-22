package dex

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/transport"
)

func TestHorizonResponseBodyOverLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(strings.Repeat("a", maxResponseBytes+1)))
	}))
	defer srv.Close()

	c := &Client{HorizonURL: srv.URL}
	_, err := c.LiquidityPool(context.Background(), "1")
	if err == nil {
		t.Fatal("expected an error for an oversized Horizon response")
	}
	if !errors.Is(err, transport.ErrBodyTooLarge) {
		t.Fatalf("error %q does not unwrap to transport.ErrBodyTooLarge", err)
	}
}
