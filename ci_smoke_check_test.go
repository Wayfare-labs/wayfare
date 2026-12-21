package wayfare

import (
	"os"
	"strings"
	"testing"
)

// TestCISmokeChecksTheBuiltImage pins #904: CI runs scripts/smoke-check.sh over
// HTTP against the image it just built.
//
// Without it the docker job only proves the binary starts far enough to verify
// an empty store. An image whose server panics on the first request, or that
// embeds no history, would pass and be deployed.
//
// Source-text assertions, for the reason ci_image_scan_test.go gives.
func TestCISmokeChecksTheBuiltImage(t *testing.T) {
	raw, err := os.ReadFile(".github/workflows/ci.yml")
	if err != nil {
		t.Fatalf("reading the CI workflow: %v", err)
	}

	_, job, found := strings.Cut(string(raw), "\n  docker:\n")
	if !found {
		t.Fatal("ci.yml has no docker job")
	}

	built := false
	for _, step := range strings.Split(job, "\n      - ") {
		if strings.Contains(step, "docker build -t wayfare:ci") {
			built = true
		}
		if !strings.Contains(step, "scripts/smoke-check.sh") {
			continue
		}
		if !built {
			t.Error("the smoke check runs before the image is built")
		}
		for want, why := range map[string]string{
			"--name wf wayfare:ci\n":        "the container must run the built image with its default CMD",
			"/healthz":                      "the server must be up before the script runs",
			"docker logs wf":                "a failure must print what the server said",
			"timeout-minutes:":              "a hung server must not hold the job",
			"set -euo pipefail":             "a failing check must fail the step",
			`exit "$status"`:                "cleaning up must not replace the failing status",
			"bash scripts/smoke-check.sh h": "the script is not committed executable, so it needs an interpreter",
		} {
			if !strings.Contains(step, want) {
				t.Errorf("the smoke step lacks %q: %s", want, why)
			}
		}
		if strings.Contains(step, "continue-on-error") {
			t.Error("the smoke step is allowed to fail")
		}
		return
	}
	t.Error("no step of the docker job runs scripts/smoke-check.sh")
}
