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

// ladderFlagDoc holds the table of every cmd/ladder flag.
const ladderFlagDoc = "../../docs/snapshot-record-replay.md"

// The table reader and checker below are the same as cmd/wayfared's
// flags_doc_test.go. Both commands are package main, so they cannot share a
// test helper without a new internal package, and a new package is an edge in
// ADR 005's import graph; two copies of a test-only reader are the smaller
// cost. A change to one belongs in the other.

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
		t.Errorf("%s: no row for %s; add one with its default", doc, strings.Join(missing, ", "))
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

func freshLadderFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("ladder", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerFlags(fs)
	return fs
}

// TestDocFlagTable holds the flag table in docs/snapshot-record-replay.md to
// the flags cmd/ladder actually registers (issue #920): a missing row, a row
// for a removed flag, or a default that differs from the code's fails here.
func TestDocFlagTable(t *testing.T) {
	rows := readFlagTable(t, ladderFlagDoc, "### Flags")
	checkFlagTable(t, ladderFlagDoc, freshLadderFlags(), rows)
}

// TestDocFlagTableNoEnv pins the reason the ladder table has no Env column:
// the command reads no environment variable. One added later needs a column.
func TestDocFlagTableNoEnv(t *testing.T) {
	read := regexp.MustCompile(`(?:Getenv|LookupEnv)\("([A-Z0-9_]+)"`)
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range sources {
		if strings.HasSuffix(src, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range read.FindAllStringSubmatch(string(raw), -1) {
			t.Errorf("%s reads $%s; add an Env column to the flag table in %s", src, m[1], ladderFlagDoc)
		}
	}
}

// TestDocFlagTableCheckerFails is the negative test: the checker must reject a
// missing row, a stale row and a wrong default.
func TestDocFlagTableCheckerFails(t *testing.T) {
	doc := filepath.Join(t.TempDir(), "doc.md")
	table := "### Flags\n\n| Flag | Default | Purpose |\n|:--|:--|:--|\n" +
		"| `-to` | `GHSC` | wrong default |\n| `-gone` | | removed |\n\n### Output\n"
	if err := os.WriteFile(doc, []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.String("to", "NGNC", "")
	fs.Bool("json", false, "")

	rec := &recordingT{T: t}
	checkFlagTable(rec, doc, fs, readFlagTable(t, doc, "### Flags"))
	for _, want := range []string{"-to is documented with default", "no row for -json", "rows for -gone"} {
		if !strings.Contains(strings.Join(rec.errs, "\n"), want) {
			t.Errorf("checker did not report %q; got:\n%s", want, strings.Join(rec.errs, "\n"))
		}
	}
}
