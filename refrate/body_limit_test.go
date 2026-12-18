package refrate

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/transport"
)

func TestReferenceProvidersRejectOversizedBodies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(strings.Repeat("a", maxResponseBytes+1)))
	}))
	defer srv.Close()

	providers := map[string]Provider{
		"exchangerate-api": &ExchangeRateAPI{BaseURL: srv.URL + "/"},
		"currency-api":     &CurrencyAPI{BaseURL: srv.URL + "/"},
		"floatrates":       &FloatRates{BaseURL: srv.URL + "/"},
	}

	for name, p := range providers {
		t.Run(name, func(t *testing.T) {
			_, err := p.Rate(context.Background(), "USD", "NGN")
			if err == nil {
				t.Fatal("expected an error for an oversized reference response")
			}
			var unparseable *ErrUnparseable
			if !errors.As(err, &unparseable) {
				t.Fatalf("error %q does not wrap to *ErrUnparseable", err)
			}
			if !errors.Is(err, transport.ErrBodyTooLarge) {
				t.Fatalf("error %q does not unwrap to transport.ErrBodyTooLarge", err)
			}
		})
	}
}
