package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
)

// registryFixtures is the directory of stellar.toml documents recorded on
// 2026-11-22 (see its SOURCES.md). Every test here reads those bytes or an
// inline document; none reaches the network.
const registryFixtures = "testdata/registry/2026-11-22"

// docTransport serves stellar.toml documents by host and records how many
// times each host was asked. A host it has no document for fails like an
// unreachable server would, so a test cannot pass by accident of the network.
type docTransport struct {
	mu    sync.Mutex
	docs  map[string]string // host -> document body
	codes map[string]int    // host -> non-200 status to serve instead
	hits  map[string]int
}

func (d *docTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hits == nil {
		d.hits = map[string]int{}
	}
	d.hits[r.URL.Host]++
	if code, ok := d.codes[r.URL.Host]; ok {
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}, nil
	}
	body, ok := d.docs[r.URL.Host]
	if !ok {
		return nil, errors.New("no recorded document for " + r.URL.Host)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
}

func (d *docTransport) resolver() *anchor.Resolver {
	return &anchor.Resolver{HTTPClient: &http.Client{Transport: d}}
}

// recordedDocs loads every recorded document, keyed by the host it was served
// from (the file name without its .toml suffix).
func recordedDocs(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(registryFixtures, "*.toml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no recorded documents under %s: %v", registryFixtures, err)
	}
	docs := map[string]string{}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		docs[strings.TrimSuffix(filepath.Base(p), ".toml")] = string(raw)
	}
	return docs
}

const (
	testIssuer = "GAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	otherIssue = "GBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
)

func inlineEntry(code, issuer, status string) asset.Entry {
	return asset.Entry{Code: code, Issuer: issuer, Status: status, HomeDomain: "anchor.test"}
}

func inlineDoc(code, issuer, status string) string {
	doc := "[[CURRENCIES]]\ncode = \"" + code + "\"\nissuer = \"" + issuer + "\"\n"
	if status != "" {
		doc += "status = \"" + status + "\"\n"
	}
	return doc
}

// Every registry entry is checked against the recorded documents, with no
// network. The assertion is that each document was read (nothing unreachable)
// and that the verdicts are the ones the recordings support, whatever the
// registry would prefer.
func TestVerifyRegistryAgainstRecordedDocuments(t *testing.T) {
	docs := recordedDocs(t)
	// The registry names circle.com; that host redirects to www.circle.com,
	// where the recording was taken (see SOURCES.md).
	docs["circle.com"] = docs["www.circle.com"]
	tr := &docTransport{docs: docs}
	entries := asset.Registry()
	checks := verifyRegistry(context.Background(), entries, tr.resolver())

	if len(checks) != len(entries) {
		t.Fatalf("got %d checks for %d entries", len(checks), len(entries))
	}
	// What the 2026-11-22 recordings support. Two entries do not match their
	// document, and the test records that rather than the registry's
	// preference: USDC is registered "unverified" while Circle's document
	// declares it without a status (read as live), and Montelibero's document
	// lists no EURMTL currency. Re-recording a document means re-reading these.
	want := map[string]registryOutcome{
		"USDC": registryChanged, "EURMTL": registryChanged,
		"NGNC": registryStillVerified, "GHSC": registryStillVerified, "KESC": registryStillVerified,
		"NGNT": registryStillVerified, "USDZ": registryStillVerified, "ZARZ": registryStillVerified,
		"PYUSD": registryStillVerified,
	}
	for _, c := range checks {
		if w, ok := want[c.Entry.Code]; !ok {
			t.Errorf("%s: registry entry with no expected outcome; add it to want", c.Entry.Code)
		} else if c.Outcome != w {
			t.Errorf("%s: %s (%s), want %s", c.Entry.Code, c.Outcome, c.Detail, w)
		}
		if c.Outcome == registryUnreachable {
			t.Errorf("%s: unreachable (%s); every registered domain has a recording", c.Entry.Code, c.Detail)
		}
		if c.TOMLURL == "" {
			t.Errorf("%s: report names no document", c.Entry.Code)
		}
		if c.Outcome != registryStillVerified && c.Detail == "" {
			t.Errorf("%s: %s with no explanation", c.Entry.Code, c.Outcome)
		}
	}
}

// Several entries share one issuer document; it is read once, not once per
// entry.
func TestVerifyRegistryFetchesEachDomainOnce(t *testing.T) {
	tr := &docTransport{docs: map[string]string{
		"anchor.test": inlineDoc("AAA", testIssuer, "") + inlineDoc("BBB", testIssuer, ""),
	}}
	entries := []asset.Entry{
		inlineEntry("AAA", testIssuer, "live"),
		inlineEntry("BBB", testIssuer, "live"),
		inlineEntry("AAA", testIssuer, "live"),
	}
	verifyRegistry(context.Background(), entries, tr.resolver())
	if got := tr.hits["anchor.test"]; got != 1 {
		t.Errorf("anchor.test fetched %d times, want 1", got)
	}
}

func TestCheckRegistryOutcomes(t *testing.T) {
	cases := []struct {
		name       string
		entry      asset.Entry
		doc        string
		code       int // non-200 served instead of the document
		want       registryOutcome
		wantDetail string
	}{
		{
			name:  "code and issuer match, status omitted reads as live",
			entry: inlineEntry("AAA", testIssuer, "live"),
			doc:   inlineDoc("AAA", testIssuer, ""),
			want:  registryStillVerified,
		},
		{
			name:  "declared status matches",
			entry: inlineEntry("AAA", testIssuer, "test"),
			doc:   inlineDoc("AAA", testIssuer, "test"),
			want:  registryStillVerified,
		},
		{
			// Anyone can issue a token with this code; a different issuer is
			// a change, not a match.
			name:       "same code under a different issuer",
			entry:      inlineEntry("AAA", testIssuer, "live"),
			doc:        inlineDoc("AAA", otherIssue, ""),
			want:       registryChanged,
			wantDetail: "now declared by issuer " + otherIssue,
		},
		{
			name:       "entry no longer listed",
			entry:      inlineEntry("AAA", testIssuer, "live"),
			doc:        inlineDoc("ZZZ", testIssuer, ""),
			want:       registryChanged,
			wantDetail: "declares no [[CURRENCIES]] entry with code AAA",
		},
		{
			name:       "status differs from the registry",
			entry:      inlineEntry("AAA", testIssuer, "live"),
			doc:        inlineDoc("AAA", testIssuer, "disabled"),
			want:       registryChanged,
			wantDetail: `registry records status "live", stellar.toml declares "disabled"`,
		},
		{
			name:       "document retrieved but not valid TOML",
			entry:      inlineEntry("AAA", testIssuer, "live"),
			doc:        "[[CURRENCIES\ncode = ",
			want:       registryChanged,
			wantDetail: "not valid TOML",
		},
		{
			// Unknown stays unknown: no document, so no claim of drift.
			name:       "document not served",
			entry:      inlineEntry("AAA", testIssuer, "live"),
			code:       http.StatusNotFound,
			want:       registryUnreachable,
			wantDetail: "HTTP 404",
		},
		{
			name:       "entry records no home domain",
			entry:      asset.Entry{Code: "AAA", Issuer: testIssuer, Status: "live"},
			want:       registryUnreachable,
			wantDetail: "no home domain",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := &docTransport{
				docs:  map[string]string{"anchor.test": tc.doc},
				codes: map[string]int{},
			}
			if tc.code != 0 {
				tr.codes["anchor.test"] = tc.code
			}
			got := verifyRegistry(context.Background(), []asset.Entry{tc.entry}, tr.resolver())
			if len(got) != 1 {
				t.Fatalf("got %d checks, want 1", len(got))
			}
			if got[0].Outcome != tc.want {
				t.Fatalf("outcome = %s (%s), want %s", got[0].Outcome, got[0].Detail, tc.want)
			}
			if !strings.Contains(got[0].Detail, tc.wantDetail) {
				t.Errorf("detail = %q, want it to contain %q", got[0].Detail, tc.wantDetail)
			}
		})
	}
}

// TestCheckRegistryUnreadLinkIsNotAChange: an entry that may sit in a linked
// currency file nobody could read has not been contradicted by anything.
func TestCheckRegistryUnreadLinkIsNotAChange(t *testing.T) {
	e := inlineEntry("NGNC", "GREGISTERED", "live")
	p := &anchor.Profile{
		TOML: anchor.TOML{Currencies: []anchor.Currency{
			{Code: "NGNC", Issuer: "GOTHER"},
			{TOML: "https://a.example/NGNC.toml"},
		}},
		CurrencyLinks: []anchor.CurrencyLink{{Index: 1, URL: "https://a.example/NGNC.toml", Failure: "returned HTTP 404"}},
	}
	got := checkRegistryEntry(e, p)
	if got.Outcome != registryUnreachable || !strings.Contains(got.Detail, "https://a.example/NGNC.toml") {
		t.Errorf("outcome = %v, detail = %q; want unreachable, naming the linked file", got.Outcome, got.Detail)
	}
}

func TestVerifyRegistryCmdExitCodes(t *testing.T) {
	good := inlineEntry("AAA", testIssuer, "live")
	moved := inlineEntry("BBB", testIssuer, "live")
	lost := asset.Entry{Code: "CCC", Issuer: testIssuer, Status: "live", HomeDomain: "down.test"}

	docs := map[string]string{
		"anchor.test": inlineDoc("AAA", testIssuer, "") + inlineDoc("BBB", otherIssue, ""),
	}
	cases := []struct {
		name    string
		entries []asset.Entry
		want    int
		out     string
	}{
		{"every entry still verified", []asset.Entry{good}, 0, "1 of 1 assets still verified"},
		{"one entry changed", []asset.Entry{good, moved}, 1, "1 changed"},
		{"one document unreachable", []asset.Entry{good, lost}, 2, "1 unreachable"},
		// A definite finding outranks an unknown: it is the actionable one.
		{"changed outranks unreachable", []asset.Entry{moved, lost}, 1, "1 changed, 1 unreachable"},
		{"nothing to check", nil, 2, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := &docTransport{docs: docs}
			var buf bytes.Buffer
			got := verifyRegistryCmd(context.Background(), tc.entries, tr.resolver(), &buf, quietLogger())
			if got != tc.want {
				t.Fatalf("exit = %d, want %d\n%s", got, tc.want, buf.String())
			}
			if !strings.Contains(buf.String(), tc.out) {
				t.Errorf("report missing %q:\n%s", tc.out, buf.String())
			}
		})
	}
}
