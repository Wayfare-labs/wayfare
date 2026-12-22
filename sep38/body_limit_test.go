package sep38

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/transport"
)

func TestClientRejectsOversizedResponseBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(strings.Repeat("a", maxResponseBytes+1)))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	_, err := c.GetPrice(context.Background(), asset.Fiat("BRL"), asset.Stellar("USDC", asset.USDCIssuer), decimal.NewFromInt(1), ContextSEP6)
	if err == nil {
		t.Fatal("expected an error for an oversized SEP-38 response")
	}
	if !errors.Is(err, transport.ErrBodyTooLarge) {
		t.Fatalf("error %q does not unwrap to transport.ErrBodyTooLarge", err)
	}
}

func TestClientBoundsOversizedErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(strings.Repeat("a", maxResponseBytes+1)))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	_, err := c.GetPrice(context.Background(), asset.Fiat("BRL"), asset.Stellar("USDC", asset.USDCIssuer), decimal.NewFromInt(1), ContextSEP6)
	if err == nil {
		t.Fatal("expected an error for an HTTP 400 SEP-38 response")
	}
	if !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("error = %q, want an HTTP 400 status error", err)
	}
}
