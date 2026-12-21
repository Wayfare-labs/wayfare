package server

import (
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The token set is closed (#890): every var(--x) the UI reads resolves to a
// declared --x, and every declared token is read somewhere or allow-listed
// below with a reason. An undefined var() makes its whole declaration invalid
// at computed-value time, so the rule silently falls back to inherited or
// initial values; nothing in a browser reports it. An orphaned token is the
// same drift seen from the other side: a role that no rule paints with.

// unusedTokenAllowList holds the tokens deliberately declared but not yet
// read. Each entry needs a reason; an entry that becomes used, or whose token
// is removed, fails the test so the list cannot rot.
var unusedTokenAllowList = map[string]string{
	"--space-12":  "a step of the spacing ladder, reserved for larger surfaces in docs/spacing-and-radius.md and pinned by TestUISpacingAndRadiusScale",
	"--radius-lg": "a step of the radius scale, reserved for the larger surfaces in docs/spacing-and-radius.md and pinned by TestUISpacingAndRadiusScale",
}

var (
	cssComment  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	tokenDecl   = regexp.MustCompile(`(?:^|[{;\s"'])(--[A-Za-z0-9_-]+)\s*:`)
	tokenUse    = regexp.MustCompile(`var\(\s*(--[A-Za-z0-9_-]+)`)
	uiTokenSrcs = []string{"app.css", "index.html", "helpers.js", "app.js", "theme.js"}
)

// tokenSets returns the custom properties declared and read across sources.
// CSS comments are stripped first so prose that names a token (the header of
// app.css mentions roles by name) counts as neither.
func tokenSets(sources map[string]string) (declared, used map[string][]string) {
	declared, used = map[string][]string{}, map[string][]string{}
	for name, src := range sources {
		src = cssComment.ReplaceAllString(src, "")
		for _, m := range tokenDecl.FindAllStringSubmatch(src, -1) {
			declared[m[1]] = append(declared[m[1]], name)
		}
		for _, m := range tokenUse.FindAllStringSubmatch(src, -1) {
			used[m[1]] = append(used[m[1]], name)
		}
	}
	return declared, used
}

// tokenProblems is the check itself, separated from the embedded files so it
// can be shown to fail on a broken stylesheet (TestTokenProblemsDetectsDrift).
func tokenProblems(sources map[string]string, allow map[string]string) []string {
	declared, used := tokenSets(sources)
	var problems []string
	for tok, where := range used {
		if _, ok := declared[tok]; !ok {
			problems = append(problems, "undefined: "+tok+" is read in "+strings.Join(dedupe(where), ", ")+" but never declared")
		}
	}
	for tok := range declared {
		_, isUsed := used[tok]
		reason, allowed := allow[tok]
		switch {
		case !isUsed && !allowed:
			problems = append(problems, "orphaned: "+tok+" is declared but never read; use it, remove it, or allow-list it with a reason")
		case isUsed && allowed:
			problems = append(problems, "stale allow-list: "+tok+" is now read; drop it from the allow-list")
		case allowed && strings.TrimSpace(reason) == "":
			problems = append(problems, "allow-list: "+tok+" has no reason")
		}
	}
	for tok := range allow {
		if _, ok := declared[tok]; !ok {
			problems = append(problems, "stale allow-list: "+tok+" is no longer declared")
		}
	}
	sort.Strings(problems)
	return problems
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func TestUITokensAreClosed(t *testing.T) {
	sources := map[string]string{}
	for _, name := range uiTokenSrcs {
		raw, err := uiFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(raw)
	}
	for _, p := range tokenProblems(sources, unusedTokenAllowList) {
		t.Error(p)
	}
}

// TestTokenProblemsDetectsDrift proves the check bites: an undefined
// reference, an orphaned declaration and a stale allow-list entry each fail.
func TestTokenProblemsDetectsDrift(t *testing.T) {
	cases := []struct {
		name  string
		css   string
		allow map[string]string
		want  string
	}{
		{"closed", ":root { --a: 1px; } p { margin: var(--a); }", nil, ""},
		{"undefined", ":root { --a: 1px; } p { margin: var(--a); color: var(--b); }", nil, "undefined: --b"},
		{"orphaned", ":root { --a: 1px; --c: red; } p { margin: var(--a); }", nil, "orphaned: --c"},
		{"allow-listed", ":root { --a: 1px; --c: red; } p { margin: var(--a); }", map[string]string{"--c": "reserved"}, ""},
		{"stale allow", ":root { --a: 1px; } p { margin: var(--a); }", map[string]string{"--a": "reserved"}, "stale allow-list: --a"},
		{"comment is not a use", ":root { --a: 1px; } /* var(--a) */", nil, "orphaned: --a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tokenProblems(map[string]string{"app.css": tc.css}, tc.allow)
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("want no problems, got %q", got)
				}
				return
			}
			if len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
				t.Fatalf("want one problem starting %q, got %q", tc.want, got)
			}
		})
	}
}

// TestUISkipLinkFontIsValid: `inherit` is not allowed inside the `font`
// shorthand, so `font: 600 … inherit` is dropped whole. The skip link spells
// its font as longhands instead.
func TestUISkipLinkFontIsValid(t *testing.T) {
	css := cssComment.ReplaceAllString(styleBlock(t), "")
	for _, decl := range regexp.MustCompile(`(?:^|[;{\s])font\s*:\s*([^;}]*)`).FindAllStringSubmatch(css, -1) {
		v := strings.Fields(decl[1])
		if len(v) > 1 && containsWord(v, "inherit") {
			t.Errorf("font shorthand %q mixes inherit with other values; the declaration is invalid", strings.TrimSpace(decl[1]))
		}
	}
}

func containsWord(words []string, w string) bool {
	for _, x := range words {
		if x == w {
			return true
		}
	}
	return false
}
