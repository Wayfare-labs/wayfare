package server

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// TestUIHeadMetadata guards issue #635: the page must carry an inline SVG
// favicon (no external icon request, nothing third-party to block or track)
// and Open Graph tags so shared links unfurl with a name and a plain
// description instead of a bare URL. Since #874 those tags are rendered per
// request; TestServedHeadMetadata checks the served page. The rendered tab title is set per
// corridor from client-side code — these assertions pin that the fallback
// <title> and the OG tags exist and the title is updated where a measurement
// and a trend document are shown.
func TestUIHeadMetadata(t *testing.T) {
	page := uiSource(t)

	headEnd := strings.Index(page, "</head>")
	if headEnd < 0 {
		t.Fatal("page has no </head>; metadata placement cannot be verified")
	}
	head := page[:headEnd]

	if !strings.Contains(head, `rel="icon"`) {
		t.Error("head has no favicon link; the tab falls back to a default icon")
	}
	if !strings.Contains(head, `href="data:image/svg+xml,`) {
		t.Error("favicon is not an inline data: URI; the browser would make an extra request for the icon")
	}

	// The Open Graph block is rendered per request by socialMetadata (#874);
	// the page source must carry none of its own, or every served page would
	// emit each property twice.
	if !strings.Contains(head, "{{.SocialMeta}}") {
		t.Error("head no longer renders {{.SocialMeta}}; shared links will not unfurl")
	}
	for _, tag := range []string{`property="og:`, `name="twitter:`, `rel="canonical"`, "wayfare.app"} {
		if strings.Contains(head, tag) {
			t.Errorf("page source head contains %s; it duplicates or contradicts the per-request block from socialMetadata", tag)
		}
	}

	// The per-corridor title: set from render() with the corridor and the
	// verdict the reader just received, and from the trend view with the
	// corridor and the window's latest integrity.
	if !strings.Contains(page, "const setDocTitle") {
		t.Error("UI missing setDocTitle; the tab title never tracks the corridor shown")
	}
	if n := strings.Count(page, "setDocTitle("); n < 2 {
		// definition + render() + renderTrend()
		t.Errorf("setDocTitle call sites = %d, want at least 2 (definition plus render and/or renderTrend)", n)
	}
}

// TestServedHeadMetadata guards #874 on the page as served: each og:*
// property present appears exactly once, og:url and the canonical link follow
// the request's host, scheme and corridor, and no absolute URL in the head
// names any other host. These cases configure no public URL, so #1097 also
// requires og:image and og:image:type to be absent.
func TestServedHeadMetadata(t *testing.T) {
	cases := []struct {
		name    string
		target  string
		host    string
		proto   string
		wantURL string
	}{
		{
			name:    "requested corridor behind a TLS proxy",
			target:  "/?from=USDC&to=GHSC",
			host:    "monitor.example.test",
			proto:   "https",
			wantURL: "https://monitor.example.test/?from=USDC&amp;to=GHSC",
		},
		{
			name:    "default corridor over plain HTTP",
			target:  "/",
			host:    "127.0.0.1:8080",
			wantURL: "http://127.0.0.1:8080/?from=USDC&amp;to=NGNC",
		},
		{
			// Negative: an unresolvable corridor must not be echoed into the
			// head; the page falls back to the default corridor.
			name:    "unknown corridor falls back",
			target:  "/?from=USDC&to=%22%3E%3Cscript%3E",
			host:    "monitor.example.test",
			wantURL: "http://monitor.example.test/?from=USDC&amp;to=NGNC",
		},
	}

	propRe := regexp.MustCompile(`property="(og:[a-z:_]+)"`)
	absRe := regexp.MustCompile(`(?:content|href)="(https?://[^"/]+)`)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.target, nil)
			req.Host = tc.host
			if tc.proto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			rec := httptest.NewRecorder()
			(&Server{}).Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			page := rec.Body.String()
			headEnd := strings.Index(page, "</head>")
			if headEnd < 0 {
				t.Fatal("served page has no </head>")
			}
			head := page[:headEnd]

			counts := map[string]int{}
			for _, m := range propRe.FindAllStringSubmatch(head, -1) {
				counts[m[1]]++
			}
			for _, prop := range []string{"og:type", "og:site_name", "og:title", "og:description", "og:url"} {
				if counts[prop] != 1 {
					t.Errorf("%s appears %d time(s) in the served head; want exactly 1", prop, counts[prop])
				}
			}
			for _, prop := range []string{"og:image", "og:image:type"} {
				if counts[prop] != 0 {
					t.Errorf("%s appears %d time(s) without a public URL; want 0 (#1097)", prop, counts[prop])
				}
			}
			for prop, n := range counts {
				if n != 1 {
					t.Errorf("%s appears %d times in the served head; every og:* property must appear once", prop, n)
				}
			}
			if n := strings.Count(head, `name="twitter:card"`); n != 1 {
				t.Errorf("twitter:card appears %d time(s); want exactly 1", n)
			}

			if want := `<meta property="og:url" content="` + tc.wantURL + `">`; !strings.Contains(head, want) {
				t.Errorf("served head lacks %s", want)
			}
			if want := `<link rel="canonical" href="` + tc.wantURL + `">`; !strings.Contains(head, want) {
				t.Errorf("served head lacks %s", want)
			}
			if n := strings.Count(head, `rel="canonical"`); n != 1 {
				t.Errorf("canonical link appears %d time(s); want exactly 1", n)
			}

			scheme := "http"
			if tc.proto == "https" {
				scheme = "https"
			}
			origin := scheme + "://" + tc.host
			for _, m := range absRe.FindAllStringSubmatch(head, -1) {
				if m[1] != origin {
					t.Errorf("head names absolute URL origin %q; want only the request's own origin %q", m[1], origin)
				}
			}
			if strings.Contains(head, "<script>") {
				t.Error("an unresolved corridor parameter was echoed into the head")
			}
		})
	}
}
