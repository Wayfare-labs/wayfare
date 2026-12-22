package refrate

import (
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

// normalizePair canonicalises a currency pair to uppercase ISO-4217 codes
// with surrounding whitespace removed, so every provider queries and stamps
// the same canonical base and quote regardless of caller casing.
func normalizePair(base, quote string) (string, string) {
	return strings.ToUpper(strings.TrimSpace(base)), strings.ToUpper(strings.TrimSpace(quote))
}

// validateResponseBase ensures an upstream payload's declared base currency
// matches the normalised requested base. A feed returning rates for a
// different base (or omitting base identity where one is expected) would
// corrupt every downstream loss figure.
func validateResponseBase(source, requestedBase, responseBase string) error {
	normResp := strings.ToUpper(strings.TrimSpace(responseBase))
	if normResp != requestedBase {
		return &ErrUnparseable{
			Source: source,
			Err:    fmt.Errorf("response base %q does not match requested base %q", responseBase, requestedBase),
		}
	}
	return nil
}

// validateProviderRate enforces the shared identity and positivity contract
// across all reference providers: response base must match the requested base
// and mid must be strictly positive (zero and negative rates are refused).
func validateProviderRate(source, base, quote, responseBase string, mid decimal.Decimal) error {
	if err := validateResponseBase(source, base, responseBase); err != nil {
		return err
	}
	// A non-positive rate is not a usable quote: zero divides by zero in
	// spread calculations, and a negative rate inverts the economics.
	if !mid.IsPositive() {
		return &ErrNoRate{Base: base, Quote: quote, Source: source}
	}
	return nil
}
