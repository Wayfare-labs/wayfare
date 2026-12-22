package wayfare

import (
	"os"
	"strings"
	"testing"
)

func TestMakefileDocumentedTargetsArePhony(t *testing.T) {
	data, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	phony := map[string]bool{}
	var docs []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\\\n", " "), "\n") {
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		head, tail, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if head == ".PHONY" {
			for _, target := range strings.Fields(tail) {
				phony[target] = true
			}
		} else if strings.Contains(tail, "##") {
			docs = append(docs, strings.Fields(head)...)
		}
	}
	if len(docs) == 0 {
		t.Fatal("no documented targets")
	}
	for _, target := range docs {
		if !phony[target] {
			t.Errorf("%s is missing from .PHONY", target)
		}
	}
}
func TestDataContainsOnlyChains(t *testing.T) {
	files, err := os.ReadDir("data")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		// The measurement data's licence travels with it (#657).
		if file.Name() == "LICENSE" && file.Type().IsRegular() {
			continue
		}
		// The re-score job reads its accepted differences from here.
		if file.Name() == "rescore-acknowledgements.json" && file.Type().IsRegular() {
			continue
		}
		if !file.Type().IsRegular() || !strings.HasSuffix(file.Name(), ".ndjson") {
			t.Errorf("unexpected store entry %s", file.Name())
		}
	}
}
