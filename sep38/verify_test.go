package sep38

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/asset"
)

// quoteNow is the injected clock. Nothing here reads wall time.
var quoteNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

// firmQuote is a complete POST /quote response to "sell 100 USDC for BRL", with
// the given fields replaced. A nil value removes the field.
func firmQuote(t *testing.T, change map[string]any) string {
	t.Helper()
	body := map[string]any{
		"id":          "q-1",
		"expires_at":  quoteNow.Add(time.Minute).Format(time.RFC3339),
		"total_price": "0.2",
		"price":       "0.18",
		"sell_asset":  asset.USDC().SEP38(),
		"sell_amount": "100",
		"buy_asset":   "iso4217:BRL",
		"buy_amount":  "500",
		"fee":         map[string]string{"total": "10.00", "asset": asset.USDC().SEP38()},
	}
	for k, v := range change {
		if v == nil {
			delete(body, k)
		} else {
			body[k] = v
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func postQuote(t *testing.T, response string) (*Quote, error) {
	t.Helper()
	srv := newTestServer(t, response)
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, AuthToken: "test-jwt", Now: func() time.Time { return quoteNow }}
	return c.PostQuote(context.Background(), asset.USDC(), asset.Fiat("BRL"), mustDec(t, "100"), ContextSEP31)
}

func TestPostQuoteAcceptsAnAnswerToTheRequest(t *testing.T) {
	for name, change := range map[string]map[string]any{
		"exact":                     nil,
		"amount in another scale":   {"sell_amount": "100.00"},
		"expiry with a zone offset": {"expires_at": "2026-12-18T13:00:01+01:00"},
	} {
		t.Run(name, func(t *testing.T) {
			q, err := postQuote(t, firmQuote(t, change))
			if err != nil {
				t.Fatalf("PostQuote: %v", err)
			}
			if !q.SellAsset.Equal(asset.USDC()) || !q.BuyAsset.Equal(asset.Fiat("BRL")) {
				t.Errorf("assets = %v -> %v", q.SellAsset, q.BuyAsset)
			}
			if !q.ExpiresAt.After(quoteNow) {
				t.Errorf("ExpiresAt = %v, want the anchor's expiry", q.ExpiresAt)
			}
		})
	}
}

// TestPostQuoteRejectsAnAnswerToAnotherRequest is #901. USDC from another
// issuer is the case worth having: the code matches and the asset does not.
func TestPostQuoteRejectsAnAnswerToAnotherRequest(t *testing.T) {
	cases := []struct {
		name  string
		field string
		value any
	}{
		{"different sell asset", "sell_asset", "iso4217:USD"},
		{"sell asset from another issuer", "sell_asset", "stellar:USDC:" + asset.NGNCIssuer},
		{"missing sell asset", "sell_asset", nil},
		{"different buy asset", "buy_asset", "iso4217:NGN"},
		{"missing buy asset", "buy_asset", nil},
		{"different sell amount", "sell_amount", "99.99"},
		{"zero sell amount", "sell_amount", "0"},
		{"missing sell amount", "sell_amount", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, err := postQuote(t, firmQuote(t, map[string]any{tc.field: tc.value}))
			var mismatch *MismatchError
			if !errors.As(err, &mismatch) {
				t.Fatalf("want a *MismatchError, got quote %+v, error %v", q, err)
			}
			want, _ := tc.value.(string)
			if mismatch.Field != tc.field || mismatch.Returned != want {
				t.Errorf("mismatch = %+v, want field %s returned %q", mismatch, tc.field, want)
			}
			if q != nil {
				t.Errorf("a quote was returned alongside the error: %+v", q)
			}
		})
	}

	t.Run("unparseable asset", func(t *testing.T) {
		if q, err := postQuote(t, firmQuote(t, map[string]any{"sell_asset": "USDC"})); err == nil {
			t.Errorf("accepted a sell_asset that is not a SEP-38 identifier: %+v", q)
		}
	})
}

func TestPostQuoteRejectsUnusableExpiry(t *testing.T) {
	cases := []struct {
		name    string
		value   any
		expired bool
	}{
		{"missing", nil, false},
		{"blank", " ", false},
		{"unparseable", "in five minutes", false},
		{"no zone, so not RFC 3339", "2026-12-18T12:05:00", false},
		{"past", "2026-12-18T11:59:59Z", true},
		{"exactly now", "2026-12-18T12:00:00Z", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, err := postQuote(t, firmQuote(t, map[string]any{"expires_at": tc.value}))
			var expiry *ExpiryError
			if !errors.As(err, &expiry) {
				t.Fatalf("want an *ExpiryError, got quote %+v, error %v", q, err)
			}
			if got := errors.Is(err, ErrExpired); got != tc.expired {
				t.Errorf("errors.Is(err, ErrExpired) = %v, want %v (%v)", got, tc.expired, err)
			}
			if q != nil {
				t.Errorf("a quote was returned alongside the error: %+v", q)
			}
		})
	}
}

// TestGetPriceVerifiesTheAmountEcho: an indicative price has no expiry and
// echoes no assets, but one for a different amount is still the wrong answer.
// Leaving sell_amount out is refused as a missing field (#899), not backfilled.
func TestGetPriceVerifiesTheAmountEcho(t *testing.T) {
	get := func(response string) (*Quote, error) {
		srv := newTestServer(t, response)
		defer srv.Close()
		return (&Client{BaseURL: srv.URL}).GetPrice(context.Background(),
			asset.USDC(), asset.Fiat("BRL"), mustDec(t, "100"), ContextSEP31)
	}

	for _, amount := range []string{"50", "0"} {
		var mismatch *MismatchError
		if q, err := get(firmQuote(t, map[string]any{"sell_amount": amount})); !errors.As(err, &mismatch) || mismatch.Field != "sell_amount" {
			t.Errorf("sell_amount %s: want a *MismatchError, got quote %+v, error %v", amount, q, err)
		}
	}
	var missing *MissingFieldError
	if q, err := get(firmQuote(t, map[string]any{"sell_amount": nil})); !errors.As(err, &missing) || missing.Field != "sell_amount" {
		t.Errorf("no sell_amount: want a *MissingFieldError, got quote %+v, error %v", q, err)
	}
	// The fields GET /price does not define are not required of it.
	q, err := get(firmQuote(t, map[string]any{"expires_at": nil, "sell_asset": nil, "buy_asset": nil}))
	if err != nil {
		t.Fatalf("a price without the firm-quote fields was refused: %v", err)
	}
	if got := q.SellAmount.String(); got != "100" {
		t.Errorf("SellAmount = %s, want the requested 100", got)
	}
}
