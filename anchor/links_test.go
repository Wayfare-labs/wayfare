package anchor

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wayfare-labs/wayfare/asset"
)

// linkedAnchor serves a stellar.toml built by doc, which is given the server's
// base URL so it can link to itself, and the files named in files.
func linkedAnchor(t *testing.T, doc func(base string) string, files map[string]http.HandlerFunc) (*httptest.Server, *Profile) {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/stellar.toml" {
			_, _ = io.WriteString(w, doc(server.URL))
			return
		}
		if h, ok := files[r.URL.Path]; ok {
			h(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)

	p, err := (&Resolver{HTTPClient: server.Client()}).Resolve(context.Background(), strings.TrimPrefix(server.URL, "https://"))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return server, p
}

func body(s string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, s) }
}

const linkedKESC = `code="KESC"
issuer="GLINKED"
status="live"
is_asset_anchored=true
anchor_asset="KES"
`

// TestResolveFollowsLinkedCurrency is #903: an anchor with one inline and one
// linked currency lists both.
func TestResolveFollowsLinkedCurrency(t *testing.T) {
	docs := map[string]string{
		"valid": `[[CURRENCIES]]
code="NGNC"
issuer="GINLINE"

[[CURRENCIES]]
toml="%s/.well-known/KESC.toml"
`,
		// The stray "s" makes a strict parser reject the document, so the
		// entries come from the salvage pass, which has to see links too.
		"malformed": `ORG_NAME="x" s
[[CURRENCIES]]
code="NGNC"
issuer="GINLINE"

[[CURRENCIES]]
toml="%s/.well-known/KESC.toml"
`,
	}
	for name, doc := range docs {
		t.Run(name, func(t *testing.T) {
			server, p := linkedAnchor(t,
				func(base string) string { return fmt.Sprintf(doc, base) },
				map[string]http.HandlerFunc{"/.well-known/KESC.toml": body(linkedKESC)})

			live := p.LiveCurrencies()
			if len(live) != 2 || live[0].Code != "NGNC" || live[1].Code != "KESC" {
				t.Fatalf("LiveCurrencies = %+v, want NGNC and KESC", live)
			}
			if !p.SupportsAsset(asset.Stellar("KESC", "GLINKED")) {
				t.Error("the linked currency is not reported as supported")
			}
			if live[1].AnchorAsset != "KES" || live[1].IsAssetAnchored == nil || !*live[1].IsAssetAnchored {
				t.Errorf("linked fields were not merged: %+v", live[1])
			}
			want := CurrencyLink{Index: 1, URL: server.URL + "/.well-known/KESC.toml"}
			if len(p.CurrencyLinks) != 1 || p.CurrencyLinks[0] != want {
				t.Errorf("CurrencyLinks = %+v, want [%+v]", p.CurrencyLinks, want)
			}
		})
	}
}

// TestLinkedAnchoringKeepsUnstatedDistinct: an entry's own is_asset_anchored,
// false included, outranks the linked file's, and a flag neither states stays
// unstated rather than becoming false.
func TestLinkedAnchoringKeepsUnstatedDistinct(t *testing.T) {
	cases := []struct {
		name          string
		entry, linked *bool
		want          *bool
	}{
		{"only the linked file states it", nil, new(false), new(false)},
		{"the entry's false is kept", new(false), new(true), new(false)},
		{"neither states it", nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := Currency{Code: "KESC", IsAssetAnchored: tc.entry}
			if err := c.merge(Currency{Code: "KESC", IsAssetAnchored: tc.linked}); err != nil {
				t.Fatalf("merge: %v", err)
			}
			got := c.IsAssetAnchored
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Errorf("IsAssetAnchored = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLinkedCurrencyStatusIsHonoured(t *testing.T) {
	_, p := linkedAnchor(t,
		func(base string) string { return "[[CURRENCIES]]\ntoml=\"" + base + "/OLD.toml\"\n" },
		map[string]http.HandlerFunc{"/OLD.toml": body("code=\"OLD\"\nissuer=\"GOLD\"\nstatus=\"dead\"\n")})
	if live := p.LiveCurrencies(); len(live) != 0 {
		t.Errorf("a linked currency marked dead is reported live: %+v", live)
	}
}

// TestFailedCurrencyLinksAreRecorded: a link that cannot be followed is a
// recorded failure. It never vanishes, never fails the whole resolve, and never
// leaves a nameless currency in LiveCurrencies.
func TestFailedCurrencyLinksAreRecorded(t *testing.T) {
	var foreignHits atomic.Int32
	foreign := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		foreignHits.Add(1)
		_, _ = io.WriteString(w, linkedKESC)
	}))
	defer foreign.Close()

	cases := []struct {
		name  string
		entry func(base string) string
		files map[string]http.HandlerFunc
		want  string
	}{
		{
			name:  "cross-host link",
			entry: func(string) string { return `toml="` + foreign.URL + `/KESC.toml"` },
			want:  "not on the anchor's own host",
		},
		{
			name:  "same-host link redirecting to another host",
			entry: func(base string) string { return `toml="` + base + `/KESC.toml"` },
			files: map[string]http.HandlerFunc{"/KESC.toml": func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, foreign.URL+"/KESC.toml", http.StatusFound)
			}},
			want: "not on the anchor's own host",
		},
		{
			name: "http link",
			entry: func(base string) string {
				return `toml="` + strings.Replace(base, "https:", "http:", 1) + `/KESC.toml"`
			},
			want: "not an https URL",
		},
		{
			name:  "oversized",
			entry: func(base string) string { return `toml="` + base + `/KESC.toml"` },
			files: map[string]http.HandlerFunc{"/KESC.toml": body(linkedKESC + "#" + strings.Repeat("x", maxTOMLBytes))},
			want:  "byte limit",
		},
		{
			name:  "404",
			entry: func(base string) string { return `toml="` + base + `/KESC.toml"` },
			want:  "HTTP 404",
		},
		{
			name:  "not TOML",
			entry: func(base string) string { return `toml="` + base + `/KESC.toml"` },
			files: map[string]http.HandlerFunc{"/KESC.toml": body("<html>")},
			want:  "not valid TOML",
		},
		{
			name:  "no code in the linked file",
			entry: func(base string) string { return `toml="` + base + `/KESC.toml"` },
			files: map[string]http.HandlerFunc{"/KESC.toml": body(`status="live"`)},
			want:  "states no currency code",
		},
		{
			name:  "identity conflict",
			entry: func(base string) string { return "issuer=\"GOTHER\"\ntoml=\"" + base + `/KESC.toml"` },
			files: map[string]http.HandlerFunc{"/KESC.toml": body(linkedKESC)},
			want:  "states issuer",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, p := linkedAnchor(t, func(base string) string {
				return "[[CURRENCIES]]\ncode=\"NGNC\"\nissuer=\"GINLINE\"\n\n[[CURRENCIES]]\n" + tc.entry(base) + "\n"
			}, tc.files)

			if len(p.CurrencyLinks) != 1 {
				t.Fatalf("CurrencyLinks = %+v, want one record", p.CurrencyLinks)
			}
			if got := p.CurrencyLinks[0].Failure; !strings.Contains(got, tc.want) {
				t.Errorf("Failure = %q, want it to mention %q", got, tc.want)
			}
			if live := p.LiveCurrencies(); len(live) != 1 || live[0].Code != "NGNC" {
				t.Errorf("LiveCurrencies = %+v, want only the inline NGNC", live)
			}
			if !strings.Contains(p.Explain(), p.CurrencyLinks[0].URL) {
				t.Error("Explain does not mention the currency file that could not be read")
			}
		})
	}
	if n := foreignHits.Load(); n != 0 {
		t.Errorf("another host received %d requests, want none", n)
	}
}

func TestUnresolvedLinkIsRuledOutByInlineIdentity(t *testing.T) {
	p := Profile{
		TOML:          TOML{Currencies: []Currency{{Code: "KESC", TOML: "https://a.example/KESC.toml"}}},
		CurrencyLinks: []CurrencyLink{{Index: 0, URL: "https://a.example/KESC.toml", Failure: "HTTP 404"}},
	}
	if _, unread := p.UnresolvedLink("KESC", "GANY"); !unread {
		t.Error("the unread file names KESC, so it could describe this asset")
	}
	if _, unread := p.UnresolvedLink("NGNC", "GANY"); unread {
		t.Error("the entry states code KESC, so its unread file cannot describe NGNC")
	}
	p.CurrencyLinks[0].Failure = ""
	if _, unread := p.UnresolvedLink("KESC", "GANY"); unread {
		t.Error("a link that was followed is not unresolved")
	}
}

// TestCurrencyLinkCountIsBounded: one document cannot turn a resolve into an
// unbounded number of requests, and the links past the bound are still reported.
func TestCurrencyLinkCountIsBounded(t *testing.T) {
	const extra = 3
	var fetched atomic.Int32
	_, p := linkedAnchor(t, func(base string) string {
		return strings.Repeat("[[CURRENCIES]]\ntoml=\""+base+"/C.toml\"\n", maxCurrencyLinks+extra)
	}, map[string]http.HandlerFunc{"/C.toml": func(w http.ResponseWriter, _ *http.Request) {
		fetched.Add(1)
		_, _ = io.WriteString(w, linkedKESC)
	}})

	if got := fetched.Load(); got != maxCurrencyLinks {
		t.Errorf("%d linked files were fetched, want exactly %d", got, maxCurrencyLinks)
	}
	if got := len(p.CurrencyLinks); got != maxCurrencyLinks+extra {
		t.Fatalf("%d links recorded, want %d", got, maxCurrencyLinks+extra)
	}
	for i, l := range p.CurrencyLinks {
		if refused := strings.Contains(l.Failure, "more than"); refused != (i >= maxCurrencyLinks) {
			t.Errorf("link %d: Failure = %q", i, l.Failure)
		}
	}
}

func TestProfileFromRawRecordsUnfollowedLinks(t *testing.T) {
	p := ProfileFromRaw("a.example", []byte("[[CURRENCIES]]\ntoml=\"https://a.example/KESC.toml\"\n"))
	if _, unread := p.UnresolvedLink("KESC", "GANY"); !unread {
		t.Error("a link ProfileFromRaw cannot follow must be recorded as unread")
	}
}

// TestResolveKeepsTheClientsRedirectPolicy: observing redirects must not
// replace the limits a guarded client sets, nor alter the shared client.
func TestResolveKeepsTheClientsRedirectPolicy(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer server.Close()

	client := server.Client()
	calls := 0
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		calls++
		return fmt.Errorf("policy says no")
	}
	_, err := (&Resolver{HTTPClient: client}).Resolve(context.Background(), strings.TrimPrefix(server.URL, "https://"))
	if err == nil || !strings.Contains(err.Error(), "policy says no") || calls != 1 {
		t.Errorf("err = %v after %d policy calls, want the client's own refusal once", err, calls)
	}

	client.CheckRedirect = nil
	if _, err := (&Resolver{HTTPClient: client}).Resolve(context.Background(), strings.TrimPrefix(server.URL, "https://")); err == nil ||
		!strings.Contains(err.Error(), "10 redirects") {
		t.Errorf("err = %v, want a redirect loop to stop at net/http's default limit", err)
	}
	if client.CheckRedirect != nil {
		t.Error("Resolve installed a hook on the caller's client")
	}
}
