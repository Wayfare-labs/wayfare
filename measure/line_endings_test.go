package measure

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A sweep commits the pages it was served, and the next sweep reads them back out
// of git. On 2026-12-30 git turned the CRLF in three of them into LF on the way
// in, and every run after that refused to start.
//
// This uses the repository's own .gitattributes, because that is what decides.
func TestAPageSurvivesBeingCommittedAndReadBack(t *testing.T) {
	r := newRepo(t)
	attributes, err := os.ReadFile("../.gitattributes")
	if err != nil {
		t.Fatal(err)
	}
	sweep := r.clone()
	page := "<html>\r\n<body>reserves</body>\r\n</html>\n"
	name := filepath.Join("data", "snapshots", "abc", "responses", "001-transparency.json")
	if err := os.MkdirAll(filepath.Join(sweep, filepath.Dir(name)), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{".gitattributes": string(attributes), name: page} {
		if err := os.WriteFile(filepath.Join(sweep, path), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.git(sweep, "add", "-A")
	r.git(sweep, "commit", "-m", "sweep")
	r.git(sweep, "push", "origin", "HEAD:main")

	if got := readFile(filepath.Join(r.clone(), name)); got != page {
		t.Errorf("on %s the page came back as %q, want %q", runtime.GOOS, got, page)
	}
}
