package server

import (
	"regexp"
	"strings"
	"testing"
)

// These tests guard issue #892: a reader who asks the OS for more contrast got
// the default palette. Several roles sit close to the AA floor by design —
// muted text, grid lines, the state tints, the translucent focus halo — and
// docs/qa/artifacts/286-token-contrast.md records those margins. forced-colors
// was handled; prefers-contrast was not referenced anywhere.
//
// Source-text assertions cannot measure a ratio. The figures live in
// docs/qa/artifacts/892-prefers-contrast.md, measured by the browser through
// docs/qa/browser/token-contrast.mjs and recomputed from the tokens by
// docs/qa/browser/contrast.mjs. What these pin is the property that makes the
// layer safe to ship: it moves tokens and nothing else.

// contrastLayer returns the body of the prefers-contrast media query, matched
// by balancing braces so a nested query is included rather than cutting the
// block short at the first closing brace.
func contrastLayer(t *testing.T, css string) string {
	t.Helper()
	at := strings.Index(css, "@media (prefers-contrast: more)")
	if at < 0 {
		t.Fatal("server/app.css has no prefers-contrast layer; a reader asking " +
			"the OS for more contrast still gets the default palette")
	}
	open := strings.Index(css[at:], "{")
	if open < 0 {
		t.Fatal("the prefers-contrast query has no body")
	}
	depth := 0
	for i := at + open; i < len(css); i++ {
		switch css[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return css[at+open+1 : i]
			}
		}
	}
	t.Fatal("the prefers-contrast query is unbalanced")
	return ""
}

// TestPrefersContrastLayerExists is the first acceptance criterion, and the
// reach of the layer: a contrast layer that covered only one scheme would
// leave the other reader where they started.
func TestPrefersContrastLayerExists(t *testing.T) {
	css := styleBlock(t)
	layer := contrastLayer(t, css)

	// Light, OS dark, and the explicit dark the theme selector sets.
	for _, want := range []string{
		":root {",
		"@media (prefers-color-scheme: dark)",
		`:root:not([data-theme="light"])`,
		`:root[data-theme="dark"]`,
	} {
		if !strings.Contains(layer, want) {
			t.Errorf("the contrast layer does not reach %q; that scheme keeps the "+
				"default palette under prefers-contrast: more", want)
		}
	}
}

// TestPrefersContrastOverridesTokensOnly is the first criterion's second half,
// and the whole safety argument. A rule body changed inside a media query is a
// different interface for one reader: a layout that only some people see, and
// that no screenshot in review would show. Tokens cannot do that.
func TestPrefersContrastOverridesTokensOnly(t *testing.T) {
	layer := contrastLayer(t, styleBlock(t))

	// Strip comments and nested at-rules' own text, then every declaration left
	// must be a custom property.
	body := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(layer, "")
	for _, decl := range strings.Split(body, ";") {
		decl = strings.TrimSpace(decl)
		if decl == "" {
			continue
		}
		// Keep only the part after the last brace: that is the declaration
		// itself rather than the selector that opened the block.
		if i := strings.LastIndexAny(decl, "{}"); i >= 0 {
			decl = strings.TrimSpace(decl[i+1:])
		}
		if decl == "" {
			continue
		}
		if !strings.HasPrefix(decl, "--") {
			t.Errorf("the contrast layer declares %q, which is not a token; the "+
				"layer must override tokens only so a reader in `more` sees the "+
				"same interface, not a different one", decl)
		}
	}

	// And no selector inside it paints an element: only the :root forms, and the
	// nested colour-scheme query that groups them. The selector for each block
	// is the text between the previous brace or semicolon and the brace that
	// opens it, which is read directly rather than matched line by line: the
	// dark half's selector list spans two lines.
	rest := body
	for {
		open := strings.Index(rest, "{")
		if open < 0 {
			break
		}
		sel := rest[:open]
		if i := strings.LastIndexAny(sel, "{};"); i >= 0 {
			sel = sel[i+1:]
		}
		rest = rest[open+1:]
		sel = strings.TrimSpace(sel)
		if sel == "" || strings.HasPrefix(sel, "@media") {
			continue
		}
		for _, part := range strings.Split(sel, ",") {
			part = strings.TrimSpace(part)
			if part != "" && !strings.HasPrefix(part, ":root") {
				t.Errorf("the contrast layer opens a rule for %q; it may only "+
					"target :root, because anything else is a rule body change", part)
			}
		}
	}
}

// TestPrefersContrastRaisesTheRolesNamed is the second half of the issue's
// "what": the roles it names are the ones measured closest to the floor.
func TestPrefersContrastRaisesTheRolesNamed(t *testing.T) {
	layer := contrastLayer(t, styleBlock(t))

	// #892 writes "--line"; the stylesheet's line roles are --border, --grid
	// and --chart-grid, and all three are raised.
	for _, token := range []string{
		"--border:", "--grid:", "--chart-grid:", // lines and grids
		"--muted:",      // muted text, in the dark half
		"--neutral:",    // muted text in light, which resolves through it
		"--focus-ring:", // the translucent halo
		"--focus-outline:",
	} {
		if !strings.Contains(layer, token) {
			t.Errorf("the contrast layer does not raise %q; #892 names it", token)
		}
	}
}

// TestPrefersContrastRemovesTranslucentFills is the issue's third instruction.
// A wash over a surface is the one thing a reader asking for more contrast is
// explicitly asking to be rid of, and it is also where a ratio is easiest to
// lose: the fill resolves against whatever is behind it.
func TestPrefersContrastRemovesTranslucentFills(t *testing.T) {
	layer := contrastLayer(t, styleBlock(t))
	body := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(layer, "")

	if strings.Contains(body, "rgba(") {
		t.Error("the contrast layer still sets a translucent token; `more` is " +
			"asked to remove translucent fills, not re-declare them")
	}
	if strings.Contains(body, "transparent") {
		t.Error("the contrast layer sets a token to transparent")
	}

	// Every state tint the dark palette declares as an rgba() wash has an
	// opaque replacement here.
	for _, token := range []string{
		"--ok-soft:", "--bad-soft:", "--unknown-soft:",
		"--success-soft:", "--critical-soft:", "--warning-soft:", "--neutral-soft:",
	} {
		if !strings.Contains(layer, token) {
			t.Errorf("the contrast layer leaves %q translucent in dark", token)
		}
	}
}

// TestPrefersContrastRaisesTheChipPrimitives is the one thing #892 did not
// anticipate, kept honest by a test.
//
// The finding chips and the selector states paint from the primitives
// (--success, --critical, --neutral), not from the --ok/--bad aliases that the
// dark block re-specifies. On dark they were therefore drawing a light-scheme
// foreground on a dark tint — 1.8:1 for the pass chip, measured. Raising the
// page around a chip that stayed unreadable would have been the wrong half of
// the job, so the primitives are raised too.
func TestPrefersContrastRaisesTheChipPrimitives(t *testing.T) {
	layer := contrastLayer(t, styleBlock(t))

	for _, token := range []string{"--success:", "--critical:", "--warning:"} {
		if !strings.Contains(layer, token) {
			t.Errorf("the contrast layer does not raise %q; the finding chips "+
				"paint from it and would stay at the ratio #286 measured", token)
		}
	}

	// The three structural states stay three values. Collapsing them would
	// raise contrast by losing the distinction the colour carries.
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`--structural-(direct|derivative|nomarket):\s*([^;]+);`).FindAllStringSubmatch(layer, -1) {
		seen[strings.TrimSpace(m[2])] = true
	}
	if len(seen) != 0 && len(seen) != 3 {
		t.Errorf("the contrast layer gives the three structural states %d distinct "+
			"values, want 3: DIRECT, DERIVATIVE and NO-MARKET are different "+
			"states, not shades of one", len(seen))
	}
}
