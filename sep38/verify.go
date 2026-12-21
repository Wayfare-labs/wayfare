package sep38

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
)

// A response can be well-formed, internally consistent and still not be an
// answer to the question. Nothing downstream can catch that: route/cost.go
// reconciles a quote against a route by comparing the assets on the Quote, so
// if this package copied them from the request the comparison could not fail.
// The echo is therefore verified here, where both sides are still in hand.

// MismatchError reports a response that answers a different request from the one
// that was sent, or that does not say which request it answers.
type MismatchError struct {
	// Field is the response field: "sell_asset", "buy_asset" or "sell_amount".
	Field string
	// Requested is what was asked for, in wire form.
	Requested string
	// Returned is what the anchor sent, verbatim. Empty when it sent nothing.
	Returned string
}

func (e *MismatchError) Error() string {
	if strings.TrimSpace(e.Returned) == "" {
		return fmt.Sprintf("sep38: response states no %s; %s was requested", e.Field, e.Requested)
	}
	return fmt.Sprintf("sep38: response %s is %q, but %s was requested", e.Field, e.Returned, e.Requested)
}

// Unwrap exposes a field the anchor sent nothing for as the *MissingFieldError
// it also is, so a caller checking for missing fields need not know that this
// one identifies the request. A field with a value has no further cause.
func (e *MismatchError) Unwrap() error {
	if strings.TrimSpace(e.Returned) == "" {
		return &MissingFieldError{Field: e.Field}
	}
	return nil
}

// ErrExpired is the cause of an ExpiryError whose expires_at was readable and
// has passed, for callers that want to ask for a fresh quote.
var ErrExpired = errors.New("quote has expired")

// errNoExpiry is the cause of an ExpiryError for an absent expires_at.
var errNoExpiry = errors.New("no expires_at, which a firm quote must state")

// ExpiryError reports a firm quote with no usable expires_at.
type ExpiryError struct {
	// Returned is expires_at as the anchor sent it.
	Returned string
	// Err is the cause: ErrExpired, a missing value, or a parse error.
	Err error
}

func (e *ExpiryError) Error() string {
	return fmt.Sprintf("sep38: firm quote expires_at %q: %v", e.Returned, e.Err)
}

func (e *ExpiryError) Unwrap() error { return e.Err }

// echoedAsset parses an asset the anchor echoed and requires it to be the one
// requested.
func echoedAsset(field string, requested asset.Asset, returned string) (asset.Asset, error) {
	mismatch := &MismatchError{Field: field, Requested: requested.SEP38(), Returned: returned}
	if strings.TrimSpace(returned) == "" {
		return asset.Asset{}, mismatch
	}
	got, err := asset.ParseSEP38(returned)
	if err != nil {
		return asset.Asset{}, fmt.Errorf("sep38: parsing %s: %w", field, err)
	}
	if !got.Equal(requested) {
		return asset.Asset{}, mismatch
	}
	return got, nil
}

// checkSellAmount requires the echoed amount to be the one requested. The
// comparison is numeric: "100.00" answers a request for 100.
func checkSellAmount(requested, returned decimal.Decimal, raw string) error {
	if strings.TrimSpace(raw) == "" || !returned.Equal(requested) {
		return &MismatchError{Field: "sell_amount", Requested: requested.String(), Returned: raw}
	}
	return nil
}

// parseExpiry requires an RFC 3339 time after now. A quote expiring at this
// instant cannot be acted on, so it counts as expired.
func parseExpiry(raw string, now time.Time) (time.Time, error) {
	if strings.TrimSpace(raw) == "" {
		return time.Time{}, &ExpiryError{Returned: raw, Err: errNoExpiry}
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, &ExpiryError{Returned: raw, Err: err}
	}
	if !t.After(now) {
		return time.Time{}, &ExpiryError{Returned: raw, Err: ErrExpired}
	}
	return t, nil
}
