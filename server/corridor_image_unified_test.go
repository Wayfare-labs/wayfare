package server

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/route"
)

// rootTokens resolves the light :root block of app.css to concrete values,
// following var() chains, so a test can compare what the UI actually paints
// with the table the corridor image mirrors.
func rootTokens(t *testing.T) map[string]string {
	t.Helper()
	css := cssComment.ReplaceAllString(styleBlock(t), "")
	start := strings.Index(css, ":root {")
	if start < 0 {
		t.Fatal("app.css has no :root block")
	}
	end := strings.Index(css[start:], "}")
	block := css[start+len(":root {") : start+end]

	raw := map[string]string{}
	for _, m := range regexp.MustCompile(`(--[A-Za-z0-9_-]+)\s*:\s*([^;]+);`).FindAllStringSubmatch(block, -1) {
		raw[m[1]] = strings.TrimSpace(m[2])
	}
	ref := regexp.MustCompile(`^var\(\s*(--[A-Za-z0-9_-]+)\s*\)$`)
	resolved := map[string]string{}
	for name := range raw {
		v := raw[name]
		for i := 0; i < 10; i++ {
			m := ref.FindStringSubmatch(v)
			if m == nil {
				break
			}
			v = raw[m[1]]
		}
		resolved[name] = v
	}
	return resolved
}

// TestCorridorImagePaletteMatchesUITokens is #894's tie between the image and
// the UI: every colour the image paints with names a UI token and carries that
// token's light :root value. Changing a token in app.css without the image
// table, or the reverse, fails here.
func TestCorridorImagePaletteMatchesUITokens(t *testing.T) {
	root := rootTokens(t)
	for _, tok := range route.ImageTokens() {
		got, ok := root[tok.Name]
		if !ok {
			t.Errorf("image token %s is not declared in app.css :root", tok.Name)
			continue
		}
		if !strings.EqualFold(got, tok.Light) {
			t.Errorf("image token %s = %s, but app.css :root resolves it to %s", tok.Name, tok.Light, got)
		}
	}
}

// TestCorridorImageIntegrityColourIsTheUIRole: each integrity state is painted
// with the role the UI's own badge uses, never a verdict colour.
func TestCorridorImageIntegrityColourIsTheUIRole(t *testing.T) {
	css := styleBlock(t)
	for state, class := range map[string]string{
		"DIRECT": "b-direct", "DERIVATIVE": "b-derivative", "NO-MARKET": "b-nomarket",
	} {
		tok := route.IntegrityImageToken(state)
		rule := "." + class + " { color: var(" + tok.Name + ");"
		if !strings.Contains(css, rule) {
			t.Errorf("%s is painted with %s in the image, but the UI badge rule %q is not in app.css", state, tok.Name, rule)
		}
	}
	if got := route.IntegrityImageToken("UNKNOWN").Name; got != "--availability-undetermined" {
		t.Errorf("UNKNOWN integrity uses %s, want the undetermined role", got)
	}

	root := rootTokens(t)
	for _, state := range []string{"DIRECT", "DERIVATIVE", "NO-MARKET", "UNKNOWN"} {
		fill := route.IntegrityImageToken(state).Light
		for _, verdict := range []string{"--ok", "--success", "--warn", "--bad", "--accent"} {
			if strings.EqualFold(fill, root[verdict]) {
				t.Errorf("%s is drawn in %s, the colour of %s; an integrity state must not borrow a verdict or brand-accent colour",
					state, fill, verdict)
			}
		}
	}
}

// TestCorridorImageOnePathOneRenderer: /og/corridor.svg and
// /api/v1/corridor/image serve the same document for the same corridor, and
// the same JSON error when nothing is recorded.
func TestCorridorImageOnePathOneRenderer(t *testing.T) {
	at := time.Date(2026, 8, 22, 12, 34, 56, 0, time.UTC)
	srv := trendServer(t, seedTrendStore(t, []trendSeed{{
		at: at, integrity: "NO-MARKET", mid: "1350", source: "currency-api", loss: "24.75", verdict: "UNUSABLE",
	}}))

	get := func(path string) (int, string, string) {
		t.Helper()
		resp, err := httpGet(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}

	ogStatus, ogType, og := get("/og/corridor.svg?from=USDC&to=NGNC")
	apiStatus, apiType, api := get("/api/v1/corridor/image?from=USDC&to=NGNC")
	if ogStatus != http.StatusOK || apiStatus != http.StatusOK {
		t.Fatalf("status og=%d api=%d, want 200/200", ogStatus, apiStatus)
	}
	if ogType != apiType {
		t.Errorf("Content-Type og=%q api=%q, want the same", ogType, apiType)
	}
	if og != api {
		t.Errorf("the two paths rendered different SVGs:\nog:  %s\napi: %s", og, api)
	}
	noMarket := route.IntegrityImageToken("NO-MARKET").Light
	if !strings.Contains(og, `fill="`+noMarket+`"`) {
		t.Errorf("NO-MARKET corridor is not painted %s: %s", noMarket, og)
	}
	if strings.Contains(og, `fill="#10B981">∅ NO-MARKET`) || strings.Contains(og, `fill="#10B981">NO-MARKET`) {
		t.Error("NO-MARKET is drawn in the healthy-state green")
	}

	empty := trendServer(t, seedTrendStore(t, nil))
	for _, path := range []string{"/og/corridor.svg?to=NGNC", "/api/v1/corridor/image?to=NGNC", "/api/corridor/image?to=NGNC"} {
		resp, err := httpGet(empty.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		decodeErr := json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, resp.StatusCode)
		}
		if decodeErr != nil {
			t.Errorf("%s: 404 body is not JSON: %v", path, decodeErr)
			continue
		}
		if got, _ := body["code"].(string); got != "no_corridor_data" {
			t.Errorf("%s: code = %q, want no_corridor_data", path, got)
		}
	}
}
