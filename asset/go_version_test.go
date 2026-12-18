package asset

import (
	"os"
	"strings"
	"testing"
)

func TestGoVersionSync(t *testing.T) {
	goModBytes, err := os.ReadFile("../go.mod")
	if err != nil {
		t.Fatalf("failed to read go.mod: %v", err)
	}
	goModContent := string(goModBytes)
	var expectedVersion string
	for _, line := range strings.Split(goModContent, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "go ") {
			expectedVersion = strings.TrimSpace(strings.TrimPrefix(line, "go "))
			break
		}
	}
	if expectedVersion == "" {
		t.Fatalf("could not find go version in go.mod")
	}

	workflowFiles := []string{
		"../.github/workflows/ci.yml",
		"../.github/workflows/govulncheck.yml",
		"../.github/workflows/measure.yml",
	}
	for _, wf := range workflowFiles {
		content, err := os.ReadFile(wf)
		if err != nil {
			continue
		}
		if !strings.Contains(string(content), expectedVersion) {
			t.Errorf("workflow %s does not contain go version %s", wf, expectedVersion)
		}
	}
}
