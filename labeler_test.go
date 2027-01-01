package wayfare

// The pull request area labeler (issue #918), held to the repository it labels.
//
// .github/labeler.yml maps paths to area:* labels and .github/workflows/
// labeler.yml applies them. Neither is exercised by any other test, and both
// fail quietly: a misspelt label is applied as a label nobody filters on, a
// glob for a directory that was renamed simply never matches, and the run
// stays green either way. Source-text checks rather than a YAML parser, for the
// reason workflow_pins_test.go gives: a parser would be a third dependency.

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const (
	labelerConfig   = ".github/labeler.yml"
	labelerWorkflow = ".github/workflows/labeler.yml"
)

// areaLabels is the repository's set of area:* labels, as listed by
// `gh label list --search area:` at https://github.com/Wayfare-labs/wayfare/labels.
// It is written once, here, because the label set lives in GitHub rather than
// in the tree, and a test cannot read it with no network. A new area label is
// added to GitHub first and to this list second; labeler.yml may then use it.
var areaLabels = []string{
	"area:corridor",
	"area:data",
	"area:design",
	"area:devops",
	"area:docs",
	"area:ecosystem",
	"area:pricing",
	"area:research",
	"area:tests",
	"area:ui",
}

// labelerRules reads labeler.yml into label -> globs.
//
// It understands exactly the shape the file uses — a top-level label, then
// changed-files / any-glob-to-any-file, then one glob per list item — and
// reports anything else, so the file cannot drift into a form this reader
// silently misreads.
func labelerRules(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(labelerConfig)
	if err != nil {
		t.Fatalf("reading %s: %v", labelerConfig, err)
	}
	label := regexp.MustCompile(`^([a-z]+:[a-z-]+):\s*$`)
	item := regexp.MustCompile(`^\s+-\s+(.+?)\s*$`)

	rules := map[string][]string{}
	current := ""
	for i, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "" || strings.HasPrefix(trimmed, "#"):
		case label.MatchString(line):
			current = label.FindStringSubmatch(line)[1]
			if _, dup := rules[current]; dup {
				t.Errorf("%s:%d: %s is defined twice", labelerConfig, i+1, current)
			}
			rules[current] = nil
		case trimmed == "- changed-files:" || trimmed == "- any-glob-to-any-file:":
		case item.MatchString(line) && current != "":
			glob := strings.Trim(item.FindStringSubmatch(line)[1], `"'`)
			rules[current] = append(rules[current], glob)
		default:
			t.Errorf("%s:%d: %q is not a shape this test reads (label, changed-files, "+
				"any-glob-to-any-file, one glob per item); keep the file in that form", labelerConfig, i+1, line)
		}
	}
	if len(rules) == 0 {
		t.Fatalf("%s defines no labels; a check with nothing to read would pass vacuously", labelerConfig)
	}
	return rules
}

// globRegexp translates the subset of minimatch syntax labeler.yml may use —
// `**` as a whole path segment, `*` and `?` within one — into a regexp, with
// dot files matched as the action matches them (its `dot` input defaults to
// true). Anything else (braces, classes, negation, extglobs) is refused, so a
// glob is never judged by a matcher that reads it differently from the action.
func globRegexp(glob string) (*regexp.Regexp, bool) {
	if strings.ContainsAny(glob, "{}[]!()+@") || glob == "" {
		return nil, false
	}
	var b strings.Builder
	b.WriteString("^")
	segs := strings.Split(glob, "/")
	for i, seg := range segs {
		last := i == len(segs)-1
		if seg == "**" {
			if last {
				b.WriteString(".*")
			} else {
				b.WriteString("(?:[^/]+/)*")
			}
			continue
		}
		if strings.Contains(seg, "**") {
			return nil, false
		}
		for _, r := range seg {
			switch r {
			case '*':
				b.WriteString("[^/]*")
			case '?':
				b.WriteString("[^/]")
			default:
				b.WriteString(regexp.QuoteMeta(string(r)))
			}
		}
		if !last {
			b.WriteString("/")
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String()), true
}

// TestLabelerGlobMatcher pins the matcher the next test relies on, including
// the cases where a sloppier translation would agree with too much.
func TestLabelerGlobMatcher(t *testing.T) {
	for _, c := range []struct {
		glob, path string
		want       bool
	}{
		{"docs/**", "docs/api.md", true},
		{"docs/**", "docs/adr/005.md", true},
		{"docs/**", "mydocs/api.md", false},
		{"**/*_test.go", "labeler_test.go", true},
		{"**/*_test.go", "runstore/file_test.go", true},
		{"**/*_test.go", "runstore/file.go", false},
		{"**/testdata/**", "testdata/snapshots/a.json", true},
		{"**/testdata/**", "cmd/ladder/testdata/x", true},
		{"**/testdata/**", "testdatax/a", false},
		{".github/**", ".github/workflows/ci.yml", true},
		{"Dockerfile", "Dockerfile", true},
		{"Dockerfile", ".devcontainer/Dockerfile", false},
		{"docs/*-research*.md", "docs/cop-corridor-research.md", true},
		{"docs/*-research*.md", "docs/research/x/a.md", false},
		{"server/app.?s", "server/app.js", true},
	} {
		re, ok := globRegexp(c.glob)
		if !ok {
			t.Fatalf("globRegexp(%q) refused a supported glob", c.glob)
		}
		if got := re.MatchString(c.path); got != c.want {
			t.Errorf("%q matching %q = %v, want %v", c.glob, c.path, got, c.want)
		}
	}
	for _, unsupported := range []string{"docs/{a,b}.md", "!docs/**", "src/[ab].go", "a**/b", ""} {
		if _, ok := globRegexp(unsupported); ok {
			t.Errorf("globRegexp(%q) accepted syntax this test cannot judge", unsupported)
		}
	}
}

// TestLabelerLabelsAndGlobs is #918's guard: every label in labeler.yml is an
// existing area:* label, and every glob matches at least one tracked file.
func TestLabelerLabelsAndGlobs(t *testing.T) {
	rules := labelerRules(t)

	known := map[string]bool{}
	for _, l := range areaLabels {
		known[l] = true
	}

	out, err := exec.CommandContext(context.Background(), "git", "ls-files").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	tracked := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(tracked) < 100 {
		t.Fatalf("git ls-files listed %d files; expected the whole repository", len(tracked))
	}

	labels := make([]string, 0, len(rules))
	for l := range rules {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	for _, l := range labels {
		if !known[l] {
			t.Errorf("%s labels PRs %q, which is not one of the repository's area labels %v",
				labelerConfig, l, areaLabels)
		}
		if len(rules[l]) == 0 {
			t.Errorf("%s: %s has no globs, so it can never be applied", labelerConfig, l)
		}
		for _, glob := range rules[l] {
			re, ok := globRegexp(glob)
			if !ok {
				t.Errorf("%s: %s glob %q uses syntax this test cannot check; "+
					"use `**` segments, `*` and `?` only", labelerConfig, l, glob)
				continue
			}
			matched := false
			for _, f := range tracked {
				if re.MatchString(f) {
					matched = true
					break
				}
			}
			if !matched {
				t.Errorf("%s: %s glob %q matches no tracked file; it is stale or misspelt",
					labelerConfig, l, glob)
			}
		}
	}
}

// TestLabelerWorkflowNeverRunsPullRequestCode holds the labeler workflow to
// the rules its header states. workflow_run hands a write token to a workflow
// triggered by anyone's pull request, so the only safe shape is one that never
// checks out or runs that pull request's code, with nothing beyond the two
// permissions the action needs.
func TestLabelerWorkflowNeverRunsPullRequestCode(t *testing.T) {
	raw, err := os.ReadFile(labelerWorkflow)
	if err != nil {
		t.Fatalf("reading %s: %v", labelerWorkflow, err)
	}
	text := string(raw)
	var code []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			code = append(code, line)
		}
	}
	flat := normalise(strings.Join(code, "\n"))

	on, ok := topLevelBlock(text, "on:")
	if !ok || !hasNormalisedLine(normalise(on), "workflow_run:") || !hasNormalisedLine(normalise(on), "workflows:[CI]") {
		t.Errorf("%s must trigger on workflow_run of CI, which has a token that can label a fork's PR", labelerWorkflow)
	}
	// GitHub refuses pull_request_target on public repositories by default, and
	// says so only as a startup_failure on a run nobody is waiting for (#1010).
	if strings.Contains(flat, "pull_request_target") {
		t.Errorf("%s triggers on pull_request_target, which GitHub blocks on public repositories by default", labelerWorkflow)
	}

	// The one shell step finds the pull request by head SHA. Everything else a
	// pull request controls — branch, title, body, commit message — stays out of
	// the file, and no expression is expanded inside a script.
	// Inline and folded scripts count too, so a second step in any form fails.
	shellSteps := 0
	for _, line := range strings.Split(flat, "\n") {
		if strings.HasPrefix(strings.TrimPrefix(line, "-"), "run:") {
			shellSteps++
		}
	}
	if shellSteps != 1 || !strings.Contains(flat, "run:|") {
		t.Errorf("%s has %d shell steps, want only the pull request lookup, as a literal block", labelerWorkflow, shellSteps)
	}
	if _, script, found := strings.Cut(flat, "run:|"); found {
		script, _, _ = strings.Cut(script, "\n-")
		if strings.Contains(script, "${{") {
			t.Errorf("%s expands an expression inside its script; pass it through env instead", labelerWorkflow)
		}
	}

	for _, forbidden := range []string{"actions/checkout", "head_branch", "head_commit", "display_title", "issues:write", "contents:write", "secrets."} {
		if strings.Contains(flat, forbidden) {
			t.Errorf("%s contains %q; it must not check out or run anything, and needs no "+
				"other scope or secret", labelerWorkflow, forbidden)
		}
	}

	perms, ok := topLevelBlock(text, "permissions:")
	if !ok {
		t.Fatalf("%s has no top-level permissions block, so it would get the default token scopes", labelerWorkflow)
	}
	var got []string
	for _, line := range strings.Split(normalise(perms), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			got = append(got, line)
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "contents:read,pull-requests:write" {
		t.Errorf("%s permissions are %v, want exactly contents: read and pull-requests: write", labelerWorkflow, got)
	}
	if strings.Count(flat, "permissions:") != 1 {
		t.Errorf("%s declares permissions more than once; a job-level block could widen them", labelerWorkflow)
	}

	if !hasNormalisedLine(flat, "sync-labels:false") {
		t.Errorf("%s must set sync-labels: false, so labels applied by hand are never removed", labelerWorkflow)
	}
	if !strings.Contains(flat, "configuration-path:"+labelerConfig) {
		t.Errorf("%s must read its mapping from %s", labelerWorkflow, labelerConfig)
	}
	if !regexp.MustCompile(`uses:actions/labeler@[0-9a-f]{40}#`).MatchString(flat) {
		t.Errorf("%s must use actions/labeler pinned by commit SHA", labelerWorkflow)
	}
}

// TestLabelerMappingIsDocumented keeps the table in CONTRIBUTING.md equal to
// labeler.yml, label for label and glob for glob, so contributors read the
// mapping the workflow applies rather than an older one.
func TestLabelerMappingIsDocumented(t *testing.T) {
	rules := labelerRules(t)
	raw, err := os.ReadFile("CONTRIBUTING.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	const heading = "\n### Area labels on pull requests\n"
	at := strings.Index(text, heading)
	if at < 0 {
		t.Fatalf("CONTRIBUTING.md has no %q section documenting %s", strings.TrimSpace(heading), labelerConfig)
	}
	text = text[at+len(heading):]
	if end := strings.Index(text, "\n#"); end >= 0 {
		text = text[:end]
	}

	row := regexp.MustCompile("^\\| `(area:[a-z-]+)` \\| (.+) \\|$")
	code := regexp.MustCompile("`([^`]+)`")
	documented := map[string][]string{}
	for _, line := range strings.Split(text, "\n") {
		m := row.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		for _, g := range code.FindAllStringSubmatch(m[2], -1) {
			documented[m[1]] = append(documented[m[1]], g[1])
		}
	}

	for label, globs := range rules {
		want := append([]string(nil), globs...)
		got := append([]string(nil), documented[label]...)
		sort.Strings(want)
		sort.Strings(got)
		if strings.Join(want, " ") != strings.Join(got, " ") {
			t.Errorf("CONTRIBUTING.md documents %s as %v, but %s applies it for %v", label, got, labelerConfig, want)
		}
	}
	for label := range documented {
		if _, ok := rules[label]; !ok {
			t.Errorf("CONTRIBUTING.md documents %s, which %s does not apply", label, labelerConfig)
		}
	}
}
