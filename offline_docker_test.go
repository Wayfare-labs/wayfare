package wayfare

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestOfflineTestDockerUsesDockerfileGoTag pins the offline Docker recipe
// (#912): the Make target must exist, and docs/offline-testing.md must not
// name a golang image tag that differs from the Dockerfile's build stage.
func TestOfflineTestDockerUsesDockerfileGoTag(t *testing.T) {
	makefile, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(makefile), "\noffline-test-docker:") {
		t.Fatal("Makefile has no offline-test-docker target")
	}

	dockerfile, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	fromRe := regexp.MustCompile(`(?m)^FROM\s+(golang:[^@\s]+)`)
	m := fromRe.FindStringSubmatch(string(dockerfile))
	if m == nil {
		t.Fatal("Dockerfile has no golang build stage")
	}
	wantTag := m[1]

	doc, err := os.ReadFile("docs/offline-testing.md")
	if err != nil {
		t.Fatal(err)
	}
	tagRe := regexp.MustCompile(`golang:[0-9][A-Za-z0-9._-]*`)
	for _, tag := range tagRe.FindAllString(string(doc), -1) {
		if tag != wantTag {
			t.Errorf("docs/offline-testing.md names %q, but the Dockerfile builds on %q", tag, wantTag)
		}
	}
	if !strings.Contains(string(doc), "make offline-test-docker") {
		t.Error("docs/offline-testing.md does not document make offline-test-docker")
	}
}
