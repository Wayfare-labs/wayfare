package wayfare

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestWorkflowsUseTheModuleToolchain keeps go.mod's `go` directive the single
// source of the Go version (#896).
//
// ci.yml once collected its toolchain into one env.GO_VERSION after the jobs
// drifted (#564), but every other workflow kept its own copy, and the nightly
// accessibility job stayed on an end-of-life 1.22 that GOTOOLCHAIN=auto then
// had to upgrade to go.mod's version on every run. A run on which that
// download is blocked would fail the WCAG audit for a reason that has nothing
// to do with accessibility.
//
// So every actions/setup-go step must read `go-version-file: go.mod`, no
// workflow may write a Go version down, and the production Dockerfile's
// golang: tag (which cannot read go.mod) must equal the directive exactly.
//
// Source-text assertions, like workflow_pins_test.go: a YAML parser would be a
// third-party dependency, and CONTRIBUTING.md keeps the module at two.
func TestWorkflowsUseTheModuleToolchain(t *testing.T) {
	goVersion := moduleGoVersion(t)
	if goVersion == "" {
		t.Fatal("go.mod has no `go X.Y[.Z]` directive to take the toolchain from")
	}

	files := workflowFiles(t)
	steps := 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("reading %s: %v", file, err)
		}
		n, problems := checkModuleToolchain(string(raw))
		steps += n
		for _, p := range problems {
			t.Errorf("%s:%s", file, p)
		}
	}
	if steps == 0 {
		t.Error("no actions/setup-go step found in any workflow; the parser no longer " +
			"matches the workflows, and this check would pass vacuously")
	}

	dockerfile, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	tags := golangImageTag.FindAllStringSubmatch(string(dockerfile), -1)
	if len(tags) == 0 {
		t.Fatal("Dockerfile: no `FROM golang:<version>` line found; the parser no longer matches it")
	}
	for _, m := range tags {
		if m[1] != goVersion {
			t.Errorf("Dockerfile builds on golang:%s but go.mod says go %s; bump the tag "+
				"(and its digest) together with go.mod", m[1], goVersion)
		}
	}
}

// golangImageTag captures the version in a `FROM golang:<version>[-variant]`
// line of the Dockerfile.
var golangImageTag = regexp.MustCompile(`(?mi)^FROM\s+golang:([0-9]+\.[0-9]+(?:\.[0-9]+)?)[-@\s]`)

// hardCodedGoVersion matches a line that writes a Go version into a workflow:
// `go-version: ...` in any form, or a `GO_VERSION:` env entry.
var hardCodedGoVersion = regexp.MustCompile(`^\s*(-\s+)?(go-version|GO_VERSION)\s*:`)

// checkModuleToolchain returns how many actions/setup-go steps a workflow has
// and a `line: problem` description of every way it departs from go.mod.
func checkModuleToolchain(workflow string) (setupGoSteps int, problems []string) {
	lines := strings.Split(workflow, "\n")
	for i, line := range lines {
		if hardCodedGoVersion.MatchString(line) {
			problems = append(problems, fmt.Sprintf("%d: %q hard-codes a Go version; "+
				"use `go-version-file: go.mod` on the setup-go step instead",
				i+1, strings.TrimSpace(line)))
		}

		ref, _, ok := usesReference(line)
		if !ok || !strings.HasPrefix(ref, "actions/setup-go@") {
			continue
		}
		setupGoSteps++

		// The step is every following line indented deeper than its `- `.
		stepIndent := len(line) - len(strings.TrimLeft(line, " "))
		versionFile := ""
		for _, next := range lines[i+1:] {
			if strings.TrimSpace(next) == "" {
				continue
			}
			if len(next)-len(strings.TrimLeft(next, " ")) <= stepIndent {
				break
			}
			key, value, found := strings.Cut(strings.TrimSpace(next), ":")
			if found && key == "go-version-file" {
				value, _, _ = strings.Cut(value, " #")
				versionFile = strings.Trim(strings.TrimSpace(value), `"'`)
			}
		}
		if versionFile != "go.mod" {
			problems = append(problems, fmt.Sprintf("%d: actions/setup-go does not take "+
				"`go-version-file: go.mod` (found %q); the toolchain must come from go.mod",
				i+1, versionFile))
		}
	}
	return setupGoSteps, problems
}

// TestCheckModuleToolchain pins the checker itself, so a parser that stopped
// recognising a bad workflow cannot turn the test above green.
func TestCheckModuleToolchain(t *testing.T) {
	for _, c := range []struct {
		name     string
		workflow string
		steps    int
		problems int
	}{
		{"go.mod", `
env:
  NODE_VERSION: "22"
jobs:
  a:
    steps:
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.mod
          cache: true
      - run: go test ./...
`, 1, 0},
		{"quoted go.mod", `
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: "go.mod"
`, 1, 0},
		{"env GO_VERSION", `
env:
  GO_VERSION: "1.22"
jobs:
  a:
    steps:
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version: ${{ env.GO_VERSION }}
`, 1, 3},
		{"literal version", `
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version: "1.27.4"
`, 1, 2},
		{"no with block", `
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
      - run: go version
        with:
          go-version-file: go.mod
`, 1, 1},
		{"another file", `
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: tools/go.mod
`, 1, 1},
		{"no setup-go", `
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
`, 0, 0},
	} {
		steps, problems := checkModuleToolchain(c.workflow)
		if steps != c.steps || len(problems) != c.problems {
			t.Errorf("%s: got %d setup-go steps and %d problems %q, want %d and %d",
				c.name, steps, len(problems), problems, c.steps, c.problems)
		}
	}
}

// workflowFiles lists every workflow, failing rather than returning nothing.
func workflowFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, pattern := range []string{".github/workflows/*.yml", ".github/workflows/*.yaml"} {
		more, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatalf("globbing %s: %v", pattern, err)
		}
		files = append(files, more...)
	}
	if len(files) == 0 {
		t.Fatal("no workflow files found under .github/workflows")
	}
	return files
}
