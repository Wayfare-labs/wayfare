package asset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The form rules ValidateEntry applies beyond presence (#897). Each field is
// evidence that a corridor was verified, so each is checked for what it says,
// accepted and rejected, against a fixed clock.

// fixedNow pins ValidateEntry's clock for the duration of a test.
func fixedNow(t *testing.T, at time.Time) {
	t.Helper()
	prev := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = prev })
}

// wellFormedEntry passes every rule; each case changes one field.
func wellFormedEntry() Entry {
	return Entry{
		Code:             "TESTC",
		Issuer:           LinkIOIssuer,
		Peg:              "NGN",
		Status:           "live",
		VerificationDate: "2026-08-08",
		SourceURL:        "https://example.com/.well-known/stellar.toml",
		HomeDomain:       "example.com",
	}
}

func TestValidateEntryFormRules(t *testing.T) {
	// 2026-12-17 10:00 UTC: already 2026-12-18 in UTC+14, not yet 2026-12-19
	// anywhere.
	fixedNow(t, time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC))

	cases := []struct {
		name      string
		mutate    func(*Entry)
		wantError string // empty: accepted
	}{
		{"well formed", func(e *Entry) {}, ""},

		// VerificationDate
		{"date today", func(e *Entry) { e.VerificationDate = "2026-12-17" }, ""},
		{"date today in UTC+14", func(e *Entry) { e.VerificationDate = "2026-12-18" }, ""},
		{"date in the future", func(e *Entry) { e.VerificationDate = "2026-12-19" }, "is in the future"},
		{"date next year", func(e *Entry) { e.VerificationDate = "2027-01-01" }, "is in the future"},
		{"date in prose", func(e *Entry) { e.VerificationDate = "last week" }, "not a YYYY-MM-DD date"},
		{"date day first", func(e *Entry) { e.VerificationDate = "08-08-2026" }, "not a YYYY-MM-DD date"},
		{"date with time", func(e *Entry) { e.VerificationDate = "2026-08-08T00:00:00Z" }, "not a YYYY-MM-DD date"},
		{"date impossible", func(e *Entry) { e.VerificationDate = "2026-02-30" }, "not a YYYY-MM-DD date"},
		{"date unpadded", func(e *Entry) { e.VerificationDate = "2026-8-8" }, "not a YYYY-MM-DD date"},

		// Status
		{"status live", func(e *Entry) { e.Status = "live" }, ""},
		{"status dead", func(e *Entry) { e.Status = "dead" }, ""},
		{"status test", func(e *Entry) { e.Status = "test" }, ""},
		{"status private", func(e *Entry) { e.Status = "private" }, ""},
		{"status unverified", func(e *Entry) { e.Status = "unverified" }, ""},
		{"status pending", func(e *Entry) { e.Status = "pending" }, ""},
		{"status misspelt", func(e *Entry) { e.Status = "lvie" }, `status "lvie" is not one of`},
		{"status capitalised", func(e *Entry) { e.Status = "Live" }, `status "Live" is not one of`},
		{"status padded", func(e *Entry) { e.Status = " live" }, `is not one of`},

		// Peg
		{"peg ISO code", func(e *Entry) { e.Peg = "GHS" }, ""},
		{"peg empty on USDC", func(e *Entry) { e.Code, e.Peg = "USDC", "" }, ""},
		{"peg as a name", func(e *Entry) { e.Peg = "naira" }, `peg "naira" is not an ISO-4217 code`},
		{"peg lower case", func(e *Entry) { e.Peg = "ngn" }, `peg "ngn" is not an ISO-4217 code`},
		{"peg too long", func(e *Entry) { e.Peg = "NGNC" }, `peg "NGNC" is not an ISO-4217 code`},
		{"peg too short", func(e *Entry) { e.Peg = "NG" }, `peg "NG" is not an ISO-4217 code`},
		{"peg with digit", func(e *Entry) { e.Peg = "NG1" }, `is not an ISO-4217 code`},

		// SourceURL against HomeDomain
		{"source on home domain, host case differs",
			func(e *Entry) { e.SourceURL = "https://Example.COM/.well-known/stellar.toml" }, ""},
		{"source on another host",
			func(e *Entry) { e.SourceURL = "https://elsewhere.org/.well-known/stellar.toml" }, "is not https://example.com/.well-known/stellar.toml"},
		{"source on a subdomain without exception",
			func(e *Entry) { e.SourceURL = "https://www.example.com/.well-known/stellar.toml" }, "record why not in SourceURLException"},
		{"source on a lookalike suffix",
			func(e *Entry) { e.SourceURL = "https://notexample.com/.well-known/stellar.toml" }, "is not https://example.com"},
		{"source at another path",
			func(e *Entry) { e.SourceURL = "https://example.com/stellar.toml" }, "is not https://example.com"},
		{"source over http",
			func(e *Entry) { e.SourceURL = "http://example.com/.well-known/stellar.toml" }, "must be a plain https URL"},
		{"source with a query",
			func(e *Entry) { e.SourceURL = "https://example.com/.well-known/stellar.toml?v=1" }, "must be a plain https URL"},
		{"source with a port",
			func(e *Entry) { e.SourceURL = "https://example.com:8443/.well-known/stellar.toml" }, "must be a plain https URL"},
		{"source with userinfo",
			func(e *Entry) { e.SourceURL = "https://example.com@evil.test/.well-known/stellar.toml" }, "must be a plain https URL"},
		{"source not a URL",
			func(e *Entry) { e.SourceURL = "example.com" }, "must be a plain https URL"},
		{"home domain written as a URL, normalised as anchor.TOMLURL does",
			func(e *Entry) { e.HomeDomain = "https://example.com/" }, ""},
		{"home domain with a path",
			func(e *Entry) { e.HomeDomain = "example.com/usdc" }, "is not a bare domain name"},

		// SourceURLException
		{"exception, source on a subdomain at another path",
			func(e *Entry) {
				e.SourceURL = "https://www.example.com/usdc/.well-known/stellar.toml"
				e.SourceURLException = "example.com redirects to www.example.com"
			}, ""},
		{"exception does not allow another host",
			func(e *Entry) {
				e.SourceURL = "https://elsewhere.org/.well-known/stellar.toml"
				e.SourceURLException = "it moved"
			}, "not on home domain example.com or a subdomain"},
		{"exception does not allow a lookalike suffix",
			func(e *Entry) {
				e.SourceURL = "https://notexample.com/.well-known/stellar.toml"
				e.SourceURLException = "it moved"
			}, "not on home domain example.com or a subdomain"},
		{"exception does not allow http",
			func(e *Entry) {
				e.SourceURL = "http://www.example.com/.well-known/stellar.toml"
				e.SourceURLException = "it moved"
			}, "must be a plain https URL"},
		{"blank exception is no exception",
			func(e *Entry) {
				e.SourceURL = "https://www.example.com/.well-known/stellar.toml"
				e.SourceURLException = "   "
			}, "record why not in SourceURLException"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := wellFormedEntry()
			c.mutate(&e)
			err := ValidateEntry(e)
			switch {
			case c.wantError == "" && err != nil:
				t.Fatalf("ValidateEntry(%+v) = %v, want it accepted", e, err)
			case c.wantError != "" && err == nil:
				t.Fatalf("ValidateEntry(%+v) accepted, want an error containing %q", e, c.wantError)
			case c.wantError != "" && !strings.Contains(err.Error(), c.wantError):
				t.Fatalf("ValidateEntry error = %q, want it to contain %q", err, c.wantError)
			}
		})
	}
}

// TestRegistryExceptionsAreExplained: an entry whose SourceURL departs from the
// well-known URL on its home domain carries the reason next to it, and an entry
// that does not depart carries no stale exception that would loosen the check
// for its next edit.
func TestRegistryExceptionsAreExplained(t *testing.T) {
	for _, e := range Registry() {
		exact := strings.EqualFold(e.SourceURL, wellKnownTOMLURL(e.HomeDomain))
		hasException := strings.TrimSpace(e.SourceURLException) != ""
		switch {
		case !exact && !hasException:
			t.Errorf("%s: SourceURL %s is not %s and no SourceURLException says why",
				e.Code, e.SourceURL, wellKnownTOMLURL(e.HomeDomain))
		case exact && hasException:
			t.Errorf("%s: SourceURL is the well-known URL, so SourceURLException %q is stale; remove it",
				e.Code, e.SourceURLException)
		}
	}
}

// TestValidationRulesAreDocumented keeps docs/adding-a-corridor.md in step
// with the rules ValidateEntry enforces: every accepted status, the date
// layout, and the exception field are named there.
func TestValidationRulesAreDocumented(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "docs", "adding-a-corridor.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	want := []string{"`YYYY-MM-DD`", "`SourceURLException`", "ValidateEntry`"}
	for _, s := range Statuses {
		want = append(want, "`"+s+"`")
	}
	for _, w := range want {
		if !strings.Contains(doc, w) {
			t.Errorf("docs/adding-a-corridor.md does not mention %s", w)
		}
	}
}
