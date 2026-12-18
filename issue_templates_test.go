package wayfare

// The issue templates and the issue-area workflow (issue #1063).
//
// Every template used to set a static area:ecosystem label, so a pricing bug
// arrived labelled ecosystem. The templates now ask a required Area dropdown
// and .github/workflows/issue-area.yml applies the chosen area label. These
// source-text checks keep the two halves in step without a YAML dependency.

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestIssueTemplatesAskForAreaAndDoNotHardcodeIt(t *testing.T) {
	templates := []string{
		".github/ISSUE_TEMPLATE/bug_report.yml",
		".github/ISSUE_TEMPLATE/feature_or_hardening.yml",
		".github/ISSUE_TEMPLATE/docs.yml",
		".github/ISSUE_TEMPLATE/spike_or_research.yml",
	}
	for _, path := range templates {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		text := string(raw)

		// Static labels may not carry an area:* label; Stellar Wave handling is
		// untouched by this check.
		labels := regexp.MustCompile(`(?m)^labels:.*$`).FindString(text)
		if strings.Contains(labels, "area:") {
			t.Errorf("%s still hardcodes an area label in labels: %q", path, labels)
		}

		// The Area dropdown must exist, be required, and offer every known area.
		const marker = "  - type: dropdown\n    id: area\n"
		at := strings.Index(text, marker)
		if at < 0 {
			t.Errorf("%s has no dropdown with id: area", path)
			continue
		}
		block := text[at:]
		if end := strings.Index(block[len(marker):], "\n  - type:"); end >= 0 {
			block = block[:len(marker)+end]
		}
		if !strings.Contains(block, "required: true") {
			t.Errorf("%s: Area dropdown is not required", path)
		}
		for _, label := range areaLabels {
			if !strings.Contains(block, `"`+label+`"`) {
				t.Errorf("%s: Area dropdown is missing option %s", path, label)
			}
		}
	}
}

func TestIssueAreaWorkflowAppliesChosenArea(t *testing.T) {
	raw, err := os.ReadFile(".github/workflows/issue-area.yml")
	if err != nil {
		t.Fatalf("reading issue-area workflow: %v", err)
	}
	text := string(raw)
	flat := normalise(text)

	for _, want := range []string{
		"issues:",
		"issues:write",
		"ghissueedit",
		"--add-label",
		"###Area",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf(".github/workflows/issue-area.yml is missing %q", want)
		}
	}
	// Every label the workflow may apply must be one of the repository's known
	// area labels; a misspelt one would be applied silently or rejected.
	for _, match := range regexp.MustCompile(`area:[a-z-]+`).FindAllString(text, -1) {
		known := false
		for _, label := range areaLabels {
			if match == label {
				known = true
				break
			}
		}
		if !known {
			t.Errorf("issue-area workflow names unknown label %q", match)
		}
	}
	for _, label := range areaLabels {
		if !strings.Contains(text, label) {
			t.Errorf("issue-area workflow does not allow %s", label)
		}
	}
}
