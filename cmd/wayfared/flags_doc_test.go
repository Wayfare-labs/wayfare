package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// deploymentDoc holds the operator-facing table of every wayfared flag.
const deploymentDoc = "../../docs/deployment.md"

// docFlagRow is one row of a markdown flag table.
type docFlagRow struct {
	env, def string
}

// readFlagTable returns the rows of the first table under heading in doc,
// keyed by flag name without its dash. Columns are found by header name, so
// the same reader serves tables with and without an Env column.
func readFlagTable(t *testing.T, doc, heading string) map[string]docFlagRow {
	t.Helper()
	raw, err := os.ReadFile(doc)
	if err != nil {
		t.Fatalf("reading %s: %v", doc, err)
	}
	text := "\n" + string(raw) // so a heading on the first line is found too
	at := strings.Index(text, "\n"+heading+"\n")
	if at < 0 {
		t.Fatalf("%s has no %q heading", doc, heading)
	}
	text = text[at+len(heading)+2:]
	level := heading[:strings.IndexByte(heading, ' ')+1]
	if end := strings.Index(text, "\n"+level); end >= 0 {
		text = text[:end]
	}

	cells := func(line string) []string {
		parts := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		return parts
	}

	rows := map[string]docFlagRow{}
	col := map[string]int{}
	name := regexp.MustCompile("^`-([a-z0-9-]+)`$")
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "|") {
			if len(col) > 0 {
				break // the first table has ended
			}
			continue
		}
		c := cells(line)
		if len(col) == 0 {
			for i, h := range c {
				col[strings.ToLower(h)] = i
			}
			if _, ok := col["flag"]; !ok {
				t.Fatalf("%s: the table under %q has no Flag column", doc, heading)
			}
			continue
		}
		if strings.Trim(c[0], ":-") == "" {
			continue // the alignment row
		}
		m := name.FindStringSubmatch(c[col["flag"]])
		if m == nil {
			t.Errorf("%s: row %q does not start with a single `-flag`", doc, line)
			continue
		}
		if _, dup := rows[m[1]]; dup {
			t.Errorf("%s: -%s has two rows", doc, m[1])
		}
		row := docFlagRow{def: c[col["default"]]}
		if i, ok := col["env"]; ok {
			row.env = strings.Trim(c[i], "`")
		}
		rows[m[1]] = row
	}
	if len(rows) == 0 {
		t.Fatalf("%s: no flag rows under %q", doc, heading)
	}
	return rows
}

// defaultMatches reports whether a documented default states the flag's real
// one. Empty values may be written as a blank cell, "none" or "(empty)"; false
// booleans as a blank cell; durations in any form time.ParseDuration reads.
func defaultMatches(f *flag.Flag, doc string) bool {
	doc = strings.Trim(doc, "`")
	code := f.DefValue
	switch {
	case code == "" || code == "false":
		return doc == "" || doc == "none" || doc == "(empty)" || doc == code
	case doc == code:
		return true
	}
	if want, err := time.ParseDuration(code); err == nil {
		got, err := time.ParseDuration(doc)
		return err == nil && got == want
	}
	return false
}

// reporter is the part of *testing.T checkFlagTable uses, so the negative test
// can capture what it reports instead of failing.
type reporter interface {
	Helper()
	Errorf(format string, args ...any)
}

// recordingT collects errors rather than failing the test.
type recordingT struct {
	*testing.T
	errs []string
}

func (r *recordingT) Errorf(format string, args ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

// checkFlagTable is the two-way check #920 asks for: every flag has a row whose
// default is the code's, and every row names a flag that still exists.
func checkFlagTable(t reporter, doc string, fs *flag.FlagSet, rows map[string]docFlagRow) {
	t.Helper()
	var missing []string
	fs.VisitAll(func(f *flag.Flag) {
		row, ok := rows[f.Name]
		if !ok {
			missing = append(missing, "-"+f.Name)
			return
		}
		if !defaultMatches(f, row.def) {
			t.Errorf("%s: -%s is documented with default %q, but the code's default is %q",
				doc, f.Name, row.def, f.DefValue)
		}
	})
	if len(missing) > 0 {
		t.Errorf("%s: no row for %s; add one with its env var and default", doc, strings.Join(missing, ", "))
	}
	var stale []string
	for name := range rows {
		if fs.Lookup(name) == nil {
			stale = append(stale, "-"+name)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("%s: rows for %s name flags that no longer exist", doc, strings.Join(stale, ", "))
	}
}

// wayfaredEnv lists the environment variables a wayfared flag default reads.
// Unset here so the defaults the test compares are the code's own.
var wayfaredEnv = []string{"PORT", "WAYFARE_DATA_DIR", "WAYFARE_LOG_LEVEL"}

func freshWayfaredFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("wayfared", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerFlags(fs)
	return fs
}

// TestDocConfigurationTable holds docs/deployment.md's Configuration table to
// the flags wayfared actually registers (issue #920).
func TestDocConfigurationTable(t *testing.T) {
	for _, env := range wayfaredEnv {
		t.Setenv(env, "")
	}
	rows := readFlagTable(t, deploymentDoc, "## Configuration")
	checkFlagTable(t, deploymentDoc, freshWayfaredFlags(), rows)
}

// TestDocConfigurationTableEnv checks the Env column both ways: a variable a
// row names really changes that flag's default, and every variable the
// command reads to default a flag is named on that flag's row.
func TestDocConfigurationTableEnv(t *testing.T) {
	for _, env := range wayfaredEnv {
		t.Setenv(env, "")
	}
	rows := readFlagTable(t, deploymentDoc, "## Configuration")
	base := map[string]string{}
	freshWayfaredFlags().VisitAll(func(f *flag.Flag) { base[f.Name] = f.DefValue })

	// Every env var the command's source reads, so a new envOr(...) or
	// os.Getenv(...) cannot slip past the list above.
	read := regexp.MustCompile(`(?:envOr|Getenv|LookupEnv)\("([A-Z0-9_]+)"`)
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, src := range sources {
		if strings.HasSuffix(src, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range read.FindAllStringSubmatch(string(raw), -1) {
			seen[m[1]] = true
		}
	}
	for env := range seen {
		known := false
		for _, e := range wayfaredEnv {
			known = known || e == env
		}
		if !known {
			t.Errorf("cmd/wayfared reads $%s but wayfaredEnv does not list it; add it there and to the table", env)
		}
	}

	const sentinel = "wayfare-doc-test"
	for _, env := range wayfaredEnv {
		t.Setenv(env, sentinel)
		var moved []string
		freshWayfaredFlags().VisitAll(func(f *flag.Flag) {
			if f.DefValue != base[f.Name] {
				moved = append(moved, f.Name)
			}
		})
		t.Setenv(env, "")

		for _, name := range moved {
			if rows[name].env != env {
				t.Errorf("%s: $%s sets -%s's default, but its row's Env column says %q",
					deploymentDoc, env, name, rows[name].env)
			}
		}
		for name, row := range rows {
			if row.env == env && !contains(moved, name) {
				t.Errorf("%s: -%s's row names $%s, but setting it does not change the flag's default",
					deploymentDoc, name, env)
			}
		}
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// TestDocFlagTableCheckerFails is the negative test: the checker must reject a
// table with a missing row, a stale row and a wrong default, or a green run of
// the two tests above would prove nothing.
func TestDocFlagTableCheckerFails(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "doc.md")
	table := "# T\n\n## Configuration\n\n| Flag | Env | Default | Meaning |\n|:---|:---|:---|:---|\n" +
		"| `-schedule` | | `5h` | wrong default |\n" +
		"| `-gone` | | | a flag that no longer exists |\n\n## Next\n"
	if err := os.WriteFile(doc, []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}

	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.Duration("schedule", 6*time.Hour, "")
	fs.Bool("once", false, "")

	rec := &recordingT{T: t}
	checkFlagTable(rec, doc, fs, readFlagTable(t, doc, "## Configuration"))
	for _, want := range []string{"-schedule is documented with default", "no row for -once", "rows for -gone"} {
		if !strings.Contains(strings.Join(rec.errs, "\n"), want) {
			t.Errorf("checker did not report %q; got:\n%s", want, strings.Join(rec.errs, "\n"))
		}
	}
}
