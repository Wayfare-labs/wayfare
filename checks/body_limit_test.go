package checks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
)

func TestHorizonAccountReadsRejectOversizedBodies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(strings.Repeat("a", maxAccountResponseBytes+1)))
	}))
	defer srv.Close()

	subject := Subject{
		Asset:   asset.Stellar("USDC", asset.LinkIOIssuer),
		Profile: &anchor.Profile{TOMLHash: strings.Repeat("a", 64)},
	}

	checks := map[string]Check{
		"issuer.auth-flags":          IssuerAuthFlags{HorizonURL: srv.URL, HTTPClient: srv.Client()},
		"issuer.drift":               IssuerDrift{HorizonURL: srv.URL, HTTPClient: srv.Client(), Baseline: &IssuerDriftBaseline{}},
		"issuer.auth-immutable":      IssuerFlagImmutability{HorizonURL: srv.URL, HTTPClient: srv.Client()},
		"toml.home-domain-roundtrip": HomeDomainRoundTrip{HorizonURL: srv.URL, HTTPClient: srv.Client()},
	}

	for name, c := range checks {
		t.Run(name, func(t *testing.T) {
			res := c.Run(context.Background(), subject)
			if res.Determined {
				t.Fatalf("expected Undetermined for an oversized Horizon response, got %+v", res)
			}
			if !strings.Contains(res.Reason, "size limit") {
				t.Fatalf("reason = %q, want a size-limit reason", res.Reason)
			}
		})
	}
}
