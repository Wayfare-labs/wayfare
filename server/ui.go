package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/runstore"
)

// uiFS holds the UI: the page, its stylesheet and its script. It is embedded
// so the binary is the whole deployment: no build step, no asset pipeline, no
// separately-served static directory that can drift out of sync with the API
// it talks to.
//
// The UI is five files rather than one (helpers.js holds the pure logic
// app.js calls, so it can be unit-tested under Node: #643) because they change for different
// reasons and are reviewed by different people. What was never the point is
// the single-file count itself; the invariants are no build step and one
// embedded binary, and both hold either way. Source-text tests read the same
// files through uiFS, so they target the split files directly.
//
//go:embed index.html app.css theme.js helpers.js app.js
var uiFS embed.FS

// uiAssets maps a URL path to the embedded file that answers it and the
// content type that file must be served with. Only these paths are served;
// anything else 404s, as before.
var uiAssets = map[string]struct {
	file        string
	contentType string
}{
	"/":           {"index.html", "text/html; charset=utf-8"},
	"/app.css":    {"app.css", "text/css; charset=utf-8"},
	"/theme.js":   {"theme.js", "text/javascript; charset=utf-8"},
	"/helpers.js": {"helpers.js", "text/javascript; charset=utf-8"},
	"/app.js":     {"app.js", "text/javascript; charset=utf-8"},
}

// defaultCorridorKey is the corridor the page opens on (the API's default
// from/to pair). The <noscript> summary is rendered for it, so text browsers
// and crawlers see the same history-first record the API would serve.
const defaultCorridorKey = "USDC-NGNC"

// uiSummary is the data the <noscript> block renders (issue #636). Every
// value is already in the record's stored form — nothing here derives,
// rounds, or fills an absent figure; an empty struct renders the explicit
// no-history message instead.
type uiSummary struct {
	Corridor     string
	Integrity    string
	FloorLossPct string
	WorstLossPct string
	RecordedAt   string
	Age          string
}

// uiPageData is the template data for the served page.
type uiPageData struct {
	Summary *uiSummary
	// SocialMeta is the per-corridor Open Graph block for link previews
	// (#744). It is already escaped, so the template emits it verbatim.
	SocialMeta template.HTML
}

var uiTemplate = template.Must(template.ParseFS(uiFS, "index.html"))

// summaryFor renders the noscript summary from the latest stored record for
// the default corridor, or nil when there is no store or no history yet.
func (s *Server) summaryFor(ctx context.Context) *uiSummary {
	if s.Store == nil {
		return nil
	}
	rec, err := s.Store.Latest(ctx, defaultCorridorKey)
	if err != nil || rec == nil {
		return nil
	}
	floor, worst := rec.FloorLossPct, rec.WorstLossPct
	if !staleScored(&rec.Reference) {
		floor, worst = "not scored", "not scored"
	}
	age := time.Since(rec.RecordedAt)
	if age < 0 {
		age = 0
	}
	return &uiSummary{
		Corridor:     defaultCorridorKey,
		Integrity:    rec.Integrity,
		FloorLossPct: floor,
		WorstLossPct: worst,
		RecordedAt:   rec.RecordedAt.UTC().Format(time.RFC3339),
		Age:          uiHumanAge(age),
	}
}

// uiHumanAge renders a duration the way the stored reading is described in
// prose: one unit, coarse enough to read at a glance.
func uiHumanAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		m := int(d.Minutes())
		return uiPlural(m, "minute")
	case d < 48*time.Hour:
		h := int(d.Hours())
		return uiPlural(h, "hour")
	default:
		days := int(d.Hours() / 24)
		return uiPlural(days, "day")
	}
}

func uiPlural(n int, unit string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s ago", unit)
	}
	return fmt.Sprintf("%d %ss ago", n, unit)
}

var (
	uiContentSecurityPolicy string
	cspOnce                 sync.Once
)

// computeScriptHashes parses HTML bytes and computes the base64-encoded SHA-256
// hashes of the contents of all inline <script>...</script> blocks.
func computeScriptHashes(html []byte) []string {
	var hashes []string
	const openTag = "<script"
	const closeTag = "</script>"
	idx := 0
	for {
		start := bytes.Index(html[idx:], []byte(openTag))
		if start == -1 {
			break
		}
		start += idx
		tagEnd := bytes.IndexByte(html[start:], '>')
		if tagEnd == -1 {
			break
		}
		bodyStart := start + tagEnd + 1
		bodyEnd := bytes.Index(html[bodyStart:], []byte(closeTag))
		if bodyEnd == -1 {
			break
		}
		content := html[bodyStart : bodyStart+bodyEnd]
		if len(bytes.TrimSpace(content)) > 0 {
			// HTML5 preprocessing normalizes CRLF and CR to LF before hashing
			// inline <script> text, so normalize before SHA-256 (#831).
			normalized := bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
			normalized = bytes.ReplaceAll(normalized, []byte("\r"), []byte("\n"))
			h := sha256.Sum256(normalized)
			hashes = append(hashes, fmt.Sprintf("'sha256-%s'", base64.StdEncoding.EncodeToString(h[:])))
		}
		idx = bodyStart + bodyEnd + len(closeTag)
	}
	return hashes
}

// uiCSP returns the Content-Security-Policy header for the UI.
//
// Allows only 'self', with SHA-256 hashes for the inline scripts in index.html
// (theme initialization and application code) and frame-ancestors 'none' to
// prevent clickjacking (issue #611).
func uiCSP() string {
	cspOnce.Do(func() {
		body, err := uiFS.ReadFile("index.html")
		if err != nil {
			uiContentSecurityPolicy = "default-src 'self'; frame-ancestors 'none'"
			return
		}
		hashes := computeScriptHashes(body)
		var rendered bytes.Buffer
		if err := uiTemplate.Execute(&rendered, uiPageData{}); err == nil {
			for _, rh := range computeScriptHashes(rendered.Bytes()) {
				found := false
				for _, eh := range hashes {
					if eh == rh {
						found = true
						break
					}
				}
				if !found {
					hashes = append(hashes, rh)
				}
			}
		}
		scriptSrc := "'self'"
		if len(hashes) > 0 {
			scriptSrc += " " + strings.Join(hashes, " ")
		}
		uiContentSecurityPolicy = fmt.Sprintf(
			"default-src 'self'; script-src %s; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'",
			scriptSrc,
		)
	})
	return uiContentSecurityPolicy
}

// uiHandler serves the single-page UI, rendering the <noscript> summary from
// the history-first record when one exists. A template failure falls back to
// the raw embedded page: the UI must never 500 because a summary field
// could not be rendered. Security headers from issue #611 (CSP, X-Frame,
// nosniff, no-referrer) are applied to every success path.
func (s *Server) uiHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asset, ok := uiAssets[r.URL.Path]
		if !ok {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "only GET and HEAD are supported")
			return
		}
		w.Header().Set("Content-Type", asset.contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", uiCSP())

		// For non-HTML assets (CSS, JS), serve the raw embedded file.
		if asset.file != "index.html" {
			body, err := uiFS.ReadFile(asset.file)
			if err != nil {
				http.Error(w, "ui unavailable", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write(body)
			return
		}

		// Render the page with the server-side summary (noscript fallback
		// and head metadata, #635/#636). If rendering fails, serve the raw
		// page rather than an error: it is still a working UI.
		data := uiPageData{
			Summary: s.summaryFor(r.Context()),
			// socialMetadata HTML-escapes every value it interpolates (#744).
			SocialMeta: template.HTML(socialMetadata(r, s.Store, s.PublicURL)), //nolint:gosec // values escaped in socialMetadata
		}
		var buf bytes.Buffer
		if err := uiTemplate.Execute(&buf, data); err != nil {
			body, err := uiFS.ReadFile("index.html")
			if err != nil {
				http.Error(w, "ui unavailable", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write(body)
			return
		}
		_, _ = w.Write(buf.Bytes())
	})
}

// socialMetadata renders the head's link-preview block for the corridor a
// request names, falling back to USDC-NGNC when it names none it can resolve. A valid
// publicURL replaces the request's scheme and host for the page URL and is required
// for og:image: without a configured public origin no image URL is emitted, so the
// image origin can never be forged through the request Host (#1097).
func socialMetadata(r *http.Request, store runstore.Store, publicURL string) string {
	from, to, key, ok := previewCorridor(r)
	if !ok {
		from, to, key = "USDC", "NGNC", runstore.CorridorKey("USDC", "NGNC")
	}

	title := key + " | Wayfare corridor integrity"
	description := "Recorded corridor integrity and floor data."
	if store != nil {
		record, err := store.Latest(r.Context(), key)
		if err == nil && record != nil {
			if !staleScored(&record.Reference) {
				description = "Recorded " + record.Integrity +
					" integrity; no scored floor loss is available. Recorded at " +
					record.RecordedAt.UTC().Format(time.RFC3339Nano) + "."
			} else {
				description = "Recorded " + record.Integrity + " integrity; floor loss " + record.FloorLossPct +
					"% at " + record.FloorSize + " USDC. Recorded at " + record.RecordedAt.UTC().Format(time.RFC3339Nano) + "."
			}
		}
	}

	// Page URLs (canonical and og:url) name the host that served the request
	// unless a public origin is configured: a deployment is wherever it is
	// running, and an unfurler that honours og:url would otherwise attribute a
	// shared link to a site this one does not serve (#874). The image is the
	// exception: a cacheable preview image must never take its origin from the
	// request Host, so og:image is emitted only from the configured public
	// origin (#1097).
	scheme := "https"
	if r.TLS == nil && !strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "http"
	}
	corridor := url.Values{"from": {from}, "to": {to}}.Encode()
	pageURL := &url.URL{Scheme: scheme, Host: r.Host, Path: "/", RawQuery: corridor}
	image := ""
	if u, err := url.Parse(publicURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" {
		pageURL.Scheme, pageURL.Host = u.Scheme, u.Host
		imageURL := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/og/corridor.svg", RawQuery: corridor}
		image = `<meta property="og:image" content="` + html.EscapeString(imageURL.String()) + `">` +
			`<meta property="og:image:type" content="image/svg+xml">`
	}
	page := html.EscapeString(pageURL.String())

	// This is the only place the head's Open Graph block is written, so each
	// og:* property appears exactly once when present: scrapers resolve
	// duplicates differently, and the per-corridor title must not depend on
	// which one a given scraper keeps.
	return `<meta property="og:type" content="website">` +
		`<meta property="og:site_name" content="Wayfare">` +
		`<meta property="og:title" content="` + html.EscapeString(title) + `">` +
		`<meta property="og:description" content="` + html.EscapeString(description) + `">` +
		`<meta property="og:url" content="` + page + `">` +
		image +
		`<meta name="twitter:card" content="summary">` +
		`<link rel="canonical" href="` + page + `">`
}

func previewCorridor(r *http.Request) (string, string, string, bool) {
	from := r.URL.Query().Get("from")
	if from == "" {
		from = "USDC"
	}
	to := r.URL.Query().Get("to")
	if to == "" {
		to = "NGNC"
	}
	send, sendOK := asset.Lookup(from)
	receive, receiveOK := asset.Lookup(to)
	if !sendOK || !receiveOK {
		return "", "", "", false
	}
	from, to = send.Code, receive.Code
	return from, to, runstore.CorridorKey(from, to), true
}

// noscriptSummary extracts the rendered <noscript> block from a page body.
// Used by tests to assert on what a reader without JavaScript sees.
func noscriptSummary(page string) string {
	start := strings.Index(page, "<noscript>")
	end := strings.Index(page, "</noscript>")
	if start < 0 || end < 0 || end < start {
		return ""
	}
	return page[start : end+len("</noscript>")]
}
