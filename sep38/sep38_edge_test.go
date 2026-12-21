package sep38

// Edge-case coverage for the SEP-38 client's failure modes: what happens when
// the anchor sends back something other than a clean, well-formed quote. These
// tests deliberately assert on the client's *actual* contract — malformed data
// is rejected, never silently repaired into a plausible-looking quote — rather
// than on any hoped-for behaviour. None of them touch sep38.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
)

// TestGetPriceRejectsMalformedJSON verifies that a 200 response whose body is
// not valid JSON surfaces a decode error and yields no quote. A partially
// populated Quote here would be worse than an error: corridor analysis would
// proceed on fabricated pricing.
func TestGetPriceRejectsMalformedJSON(t *testing.T) {
	cases := map[string]string{
		"truncated object": `{"price": "5.00", "sell_amount":`,
		"not json":         `not json at all`,
		"price wrong type": `{"price": 5.00}`, // number where a string is expected
		"array not object": `["price", "5.00"]`,
		"trailing garbage": `{"price":"5.00"} and then some`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			srv := newTestServer(t, body)
			defer srv.Close()

			c := &Client{BaseURL: srv.URL}
			q, err := c.GetPrice(context.Background(),
				asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
			if err == nil {
				t.Fatalf("expected a decode error, got quote %+v", q)
			}
			if q != nil {
				t.Errorf("expected nil quote on malformed JSON, got %+v", q)
			}
		})
	}
}

// TestGetPriceTimeoutReturnsError verifies that a client-side deadline produces
// a clear, wrapped error rather than hanging or panicking. The server blocks
// until the client abandons the request, so the only way out is the timeout.
func TestGetPriceTimeoutReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done() // never respond; unblock only when the client gives up
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	c := &Client{BaseURL: srv.URL}
	q, err := c.GetPrice(ctx, asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
	if err == nil {
		t.Fatalf("expected a timeout error, got quote %+v", q)
	}
	if q != nil {
		t.Errorf("expected nil quote on timeout, got %+v", q)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap context.DeadlineExceeded", err)
	}
}

// TestGetPriceRejectsEmptyResponse covers empty and contentless bodies.
//
// This client exposes no pair-listing endpoint, so the "empty pairs array"
// failure mode from the issue has no literal analogue here; the equivalent is
// an empty or field-less price response. The property under test is the same
// one that matters for an empty pairs list: the client must refuse rather than
// fabricate a zero-valued quote and present it as a real price.
func TestGetPriceRejectsEmptyResponse(t *testing.T) {
	cases := map[string]string{
		"empty body":      ``,
		"empty object":    `{}`,
		"whitespace only": "   \n\t ",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			srv := newTestServer(t, body)
			defer srv.Close()

			c := &Client{BaseURL: srv.URL}
			q, err := c.GetPrice(context.Background(),
				asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
			if err == nil {
				t.Fatalf("expected an error for an empty response, got quote %+v", q)
			}
		})
	}
}

// TestGetPriceRejectsMissingRequiredFields verifies that a response missing the
// field the derivation cannot proceed without — price — errors instead of
// dividing by an implicit zero. TestRequiredFieldsAbsentVersusZero covers every
// other required field.
func TestGetPriceRejectsMissingRequiredFields(t *testing.T) {
	cases := map[string]string{
		"no price field":     `{"sell_amount":"542","buy_amount":"100","fee":{"total":"42","asset":"iso4217:BRL"}}`,
		"empty price string": `{"price":"","sell_amount":"542","buy_amount":"100"}`,
		"fee only":           `{"fee":{"total":"42","asset":"iso4217:BRL"}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			srv := newTestServer(t, body)
			defer srv.Close()

			c := &Client{BaseURL: srv.URL}
			_, err := c.GetPrice(context.Background(),
				asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
			var missing *MissingFieldError
			if !errors.As(err, &missing) || missing.Field != "price" {
				t.Fatalf("want a *MissingFieldError for price, got %v", err)
			}
		})
	}
}

// requiredFieldBody is a complete, consistent response — 542 BRL for 100 USDC
// at price 5, gross 108.4, so an 8.4 USDC fee — with every field the SEP-38
// schema requires, plus one itemised fee detail. Each case below removes,
// blanks or zeroes one field of a fresh copy.
func requiredFieldBody() map[string]any {
	return map[string]any{
		"id":          "q-1",
		"expires_at":  "2026-12-17T12:00:00Z",
		"total_price": "5.42",
		"price":       "5.00",
		"sell_asset":  "iso4217:BRL",
		"sell_amount": "542",
		"buy_asset":   "stellar:USDC:" + asset.USDCIssuer,
		"buy_amount":  "100",
		"fee": map[string]any{
			"total": "42",
			"asset": "iso4217:BRL",
			"details": []any{
				map[string]any{"name": "Service fee", "amount": "42"},
			},
		},
	}
}

// setField changes the field at a dotted path in body ("fee.total",
// "fee.details.0.amount"): it deletes the field when absent is set, and
// otherwise sets it to value.
func setField(t *testing.T, body map[string]any, path, value string, absent bool) {
	t.Helper()
	parts := strings.Split(path, ".")
	var node any = body
	for _, part := range parts[:len(parts)-1] {
		switch n := node.(type) {
		case map[string]any:
			node = n[part]
		case []any:
			node = n[0] // the fixture's only detail; paths use ".0."
		default:
			t.Fatalf("path %s: cannot descend into %T", path, node)
		}
	}
	m, ok := node.(map[string]any)
	if !ok {
		t.Fatalf("path %s: parent is %T, not an object", path, node)
	}
	last := parts[len(parts)-1]
	if absent {
		delete(m, last)
	} else {
		m[last] = value
	}
}

// TestRequiredFieldsAbsentVersusZero is #899: an unavailable quantity is
// unknown, never zero. For each field SEP-38 requires on GET /price and
// POST /quote, an absent or blank value is refused with a *MissingFieldError
// naming it, and an explicit "0" — where the spec allows one — is parsed as the
// zero the anchor stated rather than refused or replaced.
func TestRequiredFieldsAbsentVersusZero(t *testing.T) {
	type check func(t *testing.T, q *Quote, err error)

	accepted := func(want func(t *testing.T, q *Quote)) check {
		return func(t *testing.T, q *Quote, err error) {
			t.Helper()
			if err != nil {
				t.Fatalf("an explicit \"0\" was refused: %v", err)
			}
			want(t, q)
		}
	}

	cases := []struct {
		field string
		// zero, when set, is the explicit-"0" case: other fields it needs to
		// stay consistent, and what the quote must then carry.
		zero      map[string]string
		zeroCheck check
	}{
		{field: "price",
			// A zero price is stated, not missing — and refused, because the
			// identity divides by it. The error must say so, not "missing".
			zero: map[string]string{"price": "0"},
			zeroCheck: func(t *testing.T, q *Quote, err error) {
				var missing *MissingFieldError
				if err == nil || errors.As(err, &missing) {
					t.Fatalf("price \"0\": want a non-positive-price error, got quote %+v, error %v", q, err)
				}
			},
		},
		{field: "sell_amount",
			// A zero sell_amount is stated, not missing — and refused, because
			// it answers a request for a different amount (#901).
			zero: map[string]string{"sell_amount": "0", "buy_amount": "0", "fee.total": "0", "fee.details.0.amount": "0"},
			zeroCheck: func(t *testing.T, q *Quote, err error) {
				var mismatch *MismatchError
				var missing *MissingFieldError
				if !errors.As(err, &mismatch) || mismatch.Returned != "0" || errors.As(err, &missing) {
					t.Fatalf("sell_amount \"0\": want a *MismatchError stating 0, got quote %+v, error %v", q, err)
				}
			},
		},
		{field: "buy_amount",
			zero: map[string]string{"buy_amount": "0"},
			zeroCheck: accepted(func(t *testing.T, q *Quote) {
				if !q.BuyAmount.IsZero() {
					t.Errorf("BuyAmount = %s, want the stated 0", q.BuyAmount)
				}
				if !q.FeeInBuyAsset.Equal(q.GrossBuyAmount) {
					t.Errorf("FeeInBuyAsset = %s, want the whole gross %s for a stated buy_amount of 0",
						q.FeeInBuyAsset, q.GrossBuyAmount)
				}
			}),
		},
		{field: "fee.total",
			zero: map[string]string{"fee.total": "0"},
			zeroCheck: accepted(func(t *testing.T, q *Quote) {
				if !q.Fee.Total.IsZero() {
					t.Errorf("Fee.Total = %s, want the stated 0", q.Fee.Total)
				}
			}),
		},
		// fee.asset is an identifier; there is no "0" to state.
		{field: "fee.asset"},
		{field: "fee.details.0.amount",
			zero: map[string]string{"fee.details.0.amount": "0"},
			zeroCheck: accepted(func(t *testing.T, q *Quote) {
				if len(q.Fee.Details) != 1 || !q.Fee.Details[0].Amount.IsZero() {
					t.Errorf("Fee.Details = %+v, want one detail with the stated amount 0", q.Fee.Details)
				}
			}),
		},
	}

	endpoints := []struct {
		name string
		call func(c *Client) (*Quote, error)
	}{
		{"GET /price", func(c *Client) (*Quote, error) {
			return c.GetPrice(context.Background(),
				asset.Fiat("BRL"), asset.USDC(), decimal.RequireFromString("542"), ContextSEP31)
		}},
		{"POST /quote", func(c *Client) (*Quote, error) {
			c.AuthToken = "test-jwt"
			return c.PostQuote(context.Background(),
				asset.Fiat("BRL"), asset.USDC(), decimal.RequireFromString("542"), ContextSEP31)
		}},
	}

	run := func(t *testing.T, call func(*Client) (*Quote, error), body map[string]any) (*Quote, error) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		srv := newTestServer(t, string(raw))
		defer srv.Close()
		// requiredFieldBody's expires_at is a fixed date; judge it against a
		// fixed clock so the fixture does not expire.
		now := time.Date(2026, 12, 17, 11, 59, 0, 0, time.UTC)
		return call(&Client{BaseURL: srv.URL, Now: func() time.Time { return now }})
	}

	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			if _, err := run(t, ep.call, requiredFieldBody()); err != nil {
				t.Fatalf("the complete fixture is refused: %v", err)
			}
			for _, c := range cases {
				wantField := strings.Replace(c.field, ".details.0.", ".details[0].", 1)
				for _, form := range []struct {
					name   string
					value  string
					absent bool
				}{
					{name: "absent", absent: true},
					{name: "blank", value: ""},
					{name: "whitespace", value: "  "},
				} {
					t.Run(c.field+"/"+form.name, func(t *testing.T) {
						body := requiredFieldBody()
						setField(t, body, c.field, form.value, form.absent)
						q, err := run(t, ep.call, body)
						var missing *MissingFieldError
						if !errors.As(err, &missing) {
							t.Fatalf("want a *MissingFieldError, got quote %+v, error %v", q, err)
						}
						if missing.Field != wantField {
							t.Errorf("MissingFieldError.Field = %q, want %q", missing.Field, wantField)
						}
						if q != nil {
							t.Errorf("want no quote alongside the error, got %+v", q)
						}
					})
				}
				if c.zero == nil {
					continue
				}
				t.Run(c.field+"/explicit zero", func(t *testing.T) {
					body := requiredFieldBody()
					for path, v := range c.zero {
						setField(t, body, path, v, false)
					}
					q, err := run(t, ep.call, body)
					c.zeroCheck(t, q, err)
				})
			}
		})
	}
}

// TestFeeAbsentIsMissing: SEP-38 requires the fee object. A response without
// one used to parse as a disclosed fee of zero, which would publish "this
// anchor charges nothing" from a field the anchor never sent.
func TestFeeAbsentIsMissing(t *testing.T) {
	srv := newTestServer(t, `{"price":"5.00","sell_amount":"542","buy_amount":"100"}`)
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	q, err := c.GetPrice(context.Background(),
		asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
	var missing *MissingFieldError
	if !errors.As(err, &missing) || missing.Field != "fee.total" {
		t.Fatalf("want a *MissingFieldError for fee.total, got quote %+v, error %v", q, err)
	}
}

// TestGetPriceStatusCodesAreDistinguishable verifies that transient upstream
// failures (429 rate limiting, 503 unavailable) each surface an error that
// names the status code, so a caller can tell one from the other and decide
// whether to back off or fail over.
func TestGetPriceStatusCodesAreDistinguishable(t *testing.T) {
	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))

		c := &Client{BaseURL: srv.URL}
		_, err := c.GetPrice(context.Background(),
			asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
		srv.Close()

		if err == nil {
			t.Fatalf("HTTP %d: expected an error", code)
		}
		if want := fmt.Sprintf("%d", code); !strings.Contains(err.Error(), want) {
			t.Errorf("HTTP %d: error %q does not name the status code", code, err.Error())
		}
	}
}

// TestGetPriceSurfacesErrorBodyOnStatusCode verifies that when a 429/503 also
// carries the anchor's JSON {"error": ...} body, that message reaches the
// caller — the same contract the 400 path already relies on.
func TestGetPriceSurfacesErrorBodyOnStatusCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"quote server under maintenance"}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	_, err := c.GetPrice(context.Background(),
		asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
	if err == nil {
		t.Fatal("expected an error")
	}
	if got := err.Error(); !strings.Contains(got, "quote server under maintenance") {
		t.Errorf("error %q does not surface the anchor's message", got)
	}
}

// TestGetPricePartialResponses: a field that is present but malformed is bad
// data, distinct from a missing one (TestRequiredFieldsAbsentVersusZero).
func TestGetPricePartialResponses(t *testing.T) {
	// A field that is present but malformed must error, not be silently coerced
	// to zero: a non-numeric fee total is bad data, not a missing section.
	t.Run("malformed fee total errors", func(t *testing.T) {
		srv := newTestServer(t, `{"price":"5.00","sell_amount":"542","buy_amount":"100","fee":{"total":"not-a-number","asset":"iso4217:BRL"}}`)
		defer srv.Close()

		c := &Client{BaseURL: srv.URL}
		_, err := c.GetPrice(context.Background(),
			asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
		var missing *MissingFieldError
		if err == nil || errors.As(err, &missing) {
			t.Fatalf("want a parse error for a non-numeric fee total, got %v", err)
		}
	})
}

// TestGetPriceHandlesLargeResponseBody verifies that a well-formed but very
// large body parses in full without panicking or truncating. Thousands of
// line-item fee details are the natural way for a response to balloon.
func TestGetPriceHandlesLargeResponseBody(t *testing.T) {
	const n = 2000

	var b strings.Builder
	b.WriteString(`{"price":"5.00","sell_amount":"542","buy_amount":"100",`)
	b.WriteString(`"fee":{"total":"42","asset":"iso4217:BRL","details":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"name":"charge-%d","description":"padding padding padding","amount":"0.01"}`, i)
	}
	b.WriteString(`]}}`)

	srv := newTestServer(t, b.String())
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	q, err := c.GetPrice(context.Background(),
		asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
	if err != nil {
		t.Fatalf("GetPrice on large body: %v", err)
	}
	if got := len(q.Fee.Details); got != n {
		t.Errorf("parsed %d fee details, want %d (body truncated?)", got, n)
	}
}

// TestGetPriceIgnoresUnknownFields verifies forward compatibility: a newer
// anchor that adds fields an older client does not know about must remain
// readable, not rejected wholesale.
func TestGetPriceIgnoresUnknownFields(t *testing.T) {
	body := `{
	  "price": "5.00",
	  "sell_amount": "542",
	  "buy_amount": "100",
	  "fee": {"total": "42", "asset": "iso4217:BRL", "surcharge_v2": {"x": 1}},
	  "total_price": "5.42",
	  "future_field": {"nested": [1, 2, 3]},
	  "experimental_flags": ["a", "b"],
	  "extra_number": 99
	}`
	srv := newTestServer(t, body)
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	q, err := c.GetPrice(context.Background(),
		asset.Fiat("BRL"), asset.USDC(), mustDec(t, "542"), ContextSEP6)
	if err != nil {
		t.Fatalf("GetPrice: %v", err)
	}
	if got, want := q.Price.String(), "5"; got != want {
		t.Errorf("Price = %s, want %s", got, want)
	}
	if got, want := q.BuyAmount.String(), "100"; got != want {
		t.Errorf("BuyAmount = %s, want %s", got, want)
	}
}

// TestPostQuoteRejectsMalformedJSON pins the firm-quote path separately from
// GetPrice. It shares transport, but it is the authenticated call, and a
// malformed 200 body must still fail closed rather than return a half-built
// quote that carries an ID and nothing trustworthy after it.
func TestPostQuoteRejectsMalformedJSON(t *testing.T) {
	srv := newTestServer(t, `{"id": "q-1", "price":`) // truncated mid-object
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, AuthToken: "test-jwt"}
	q, err := c.PostQuote(context.Background(),
		asset.USDC(), asset.NGN(), mustDec(t, "100"), ContextSEP31)
	if err == nil {
		t.Fatalf("expected a decode error, got quote %+v", q)
	}
	if q != nil {
		t.Errorf("expected nil quote on malformed JSON, got %+v", q)
	}
}
