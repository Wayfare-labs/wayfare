package wayfare

import (
	"os"
	"strings"
	"testing"
)

func TestSorobanWatchSeparatesReadOnlyPRTestsFromIssueWriter(t *testing.T) {
	raw, err := os.ReadFile(".github/workflows/soroban-liquidity-watch.yml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "pull_request_target") {
		t.Fatal("watcher must not run PR code with elevated target permissions")
	}
	permissions, ok := topLevelBlock(text, "permissions:")
	if !ok || !hasNormalisedLine(normalise(permissions), "contents:read") {
		t.Fatal("default permissions must include contents: read")
	}
	for _, line := range strings.Split(permissions, "\n") {
		setting := strings.SplitN(line, "#", 2)[0]
		if strings.HasSuffix(strings.TrimSpace(normalise(setting)), ":write") {
			t.Fatal("default permissions must remain read-only")
		}
	}
	parts := strings.Split(text, "  capture:")
	if len(parts) != 2 {
		t.Fatal("expected a separate capture job")
	}
	tests, capture := parts[0], parts[1]
	if strings.Contains(tests, "issues: write") || strings.Contains(tests, "--publish-report") {
		t.Fatal("PR test job can publish issues")
	}
	if !strings.Contains(normalise(capture), "if:github.event_name!=pull_request") {
		t.Fatal("capture/issue writer must exclude pull requests")
	}
	if !strings.Contains(capture, "issues: write") || !strings.Contains(capture, "needs: tests") {
		t.Fatal("trusted writer must follow offline tests")
	}
	concurrency, ok := topLevelBlock(text, "concurrency:")
	if !ok || !strings.Contains(concurrency, "'capture'") || !strings.Contains(concurrency, "cancel-in-progress: false") {
		t.Fatal("schedule and manual issue writers must serialize")
	}
}
