package wayfare

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The devcontainer (#664) reads every version it installs from the workflows
// and go.mod rather than restating it (#467). These tests keep that true: if a workflow
// is reformatted so .devcontainer/install-toolchain.sh can no longer read it,
// or a version is written into the container definition directly, the build
// goes red here instead of a contributor's container silently drifting.
//
// Source-text assertions, like workflow_pins_test.go: a YAML or JSON-with-
// comments parser would be a third-party dependency.

// workflowEnv mirrors install-toolchain.sh's workflow_env: a two-space
// indented, double-quoted top-level env entry.
func workflowEnv(t *testing.T, path, key string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(key) + `: "([^"]+)"[ \t]*$`)
	var out []string
	for _, m := range re.FindAllStringSubmatch(string(raw), -1) {
		out = append(out, m[1])
	}
	return out
}

func TestDevcontainerVersionSourcesAreReadable(t *testing.T) {
	for _, c := range []struct{ file, key string }{
		{".github/workflows/qa-accessibility.yml", "NODE_VERSION"},
	} {
		got := workflowEnv(t, c.file, c.key)
		if len(got) != 1 {
			t.Errorf("%s: want exactly one `  %s: \"...\"` line for install-toolchain.sh to read, found %d",
				c.file, c.key, len(got))
		}
	}

	if moduleGoVersion(t) == "" {
		t.Error("go.mod: no `go X.Y.Z` directive for install-toolchain.sh to read")
	}

	ci, err := os.ReadFile(".github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	lint := regexp.MustCompile(`(?s)golangci-lint-action@.*?\n\s+version:\s*(v[0-9.]+)\s*\n`).FindSubmatch(ci)
	if lint == nil {
		t.Error("ci.yml: no `version: vX.Y.Z` under golangci-lint-action for install-toolchain.sh to read")
	}
}

// moduleGoVersion returns go.mod's go directive: the one Go version every
// workflow (go-version-file), the devcontainer (install-toolchain.sh) and the
// Dockerfile's golang: tag follow (#896). It mirrors install-toolchain.sh's
// sed expression, so a go.mod the script could not read fails here too.
func moduleGoVersion(t *testing.T) string {
	t.Helper()
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^go ([0-9]+\.[0-9]+(?:\.[0-9]+)?)[ \t]*$`).FindSubmatch(mod)
	if m == nil {
		return ""
	}
	return string(m[1])
}

// TestDevcontainerRestatesNoVersion: a literal Go or Node version in the
// container definition is a second source of truth, which is what #467 removed.
func TestDevcontainerRestatesNoVersion(t *testing.T) {
	literal := regexp.MustCompile(`(?i)(golang:|go_?version\s*[:=]\s*"?\d|node_?version\s*[:=]\s*"?\d|features/(go|node))`)
	for _, f := range []string{".devcontainer/Dockerfile", ".devcontainer/devcontainer.json"} {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if literal.MatchString(line) {
				t.Errorf("%s:%d restates a toolchain version: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// TestDevcontainerContextAllowsEveryCopy: the root .dockerignore excludes
// .github/ and docs/, so the devcontainer has its own allow-list. A COPY whose
// source is not on it fails only when someone builds the container; this
// fails on the next go test instead.
func TestDevcontainerContextAllowsEveryCopy(t *testing.T) {
	ignore, err := os.ReadFile(".devcontainer/Dockerfile.dockerignore")
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{}
	for _, line := range strings.Split(string(ignore), "\n") {
		if p, ok := strings.CutPrefix(strings.TrimSpace(line), "!"); ok {
			allowed[p] = true
		}
	}

	dockerfile, err := os.ReadFile(".devcontainer/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	copies := 0
	for _, line := range strings.Split(string(dockerfile), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "COPY" {
			continue
		}
		for _, src := range fields[1 : len(fields)-1] {
			copies++
			if _, err := os.Stat(src); err != nil {
				t.Errorf("Dockerfile copies %s, which does not exist", src)
			}
			if !allowed[src] {
				t.Errorf("Dockerfile copies %s, which Dockerfile.dockerignore does not allow", src)
			}
		}
	}
	if copies == 0 {
		t.Error("found no COPY sources; the parser no longer matches the Dockerfile")
	}
}
