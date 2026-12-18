package wayfare

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestGoVersionConsistency(t *testing.T) {
	modBytes, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	modMatch := regexp.MustCompile(`(?m)^go ([0-9.]+)\s*$`).FindSubmatch(modBytes)
	if modMatch == nil {
		t.Fatal("go.mod has no go version directive")
	}
	goModVersion := string(modMatch[1])

	cIBytes, err := os.ReadFile(".github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	ciMatch := regexp.MustCompile(`(?m)^\s*GO_VERSION:\s*"([0-9.]+)"\s*$`).FindSubmatch(cIBytes)
	if ciMatch == nil {
		t.Fatal("ci.yml has no GO_VERSION env definition")
	}
	ciVersion := string(ciMatch[1])

	if ciVersion != goModVersion {
		t.Errorf("ci.yml GO_VERSION (%s) does not match go.mod go directive (%s)", ciVersion, goModVersion)
	}

	dockerfileBytes, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	dockerMatch := regexp.MustCompile(`FROM golang:([0-9.]+)-alpine`).FindSubmatch(dockerfileBytes)
	if dockerMatch == nil {
		t.Fatal("Dockerfile does not specify golang:X.Y.Z-alpine")
	}
	dockerVersion := string(dockerMatch[1])

	if dockerVersion != goModVersion {
		t.Errorf("Dockerfile go version (%s) does not match go.mod go directive (%s)", dockerVersion, goModVersion)
	}

	workflowFiles := []string{
		".github/workflows/govulncheck.yml",
		".github/workflows/measure.yml",
	}
	for _, file := range workflowFiles {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		content := string(raw)
		hasGoVersion := strings.Contains(content, "go-version: \""+goModVersion+"\"") || strings.Contains(content, "go-version-file: go.mod")
		if !hasGoVersion {
			t.Errorf("%s does not use go-version-file: go.mod or matching go-version \"%s\"", file, goModVersion)
		}
	}
}
