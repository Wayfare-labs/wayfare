package measure

import (
	"os"
	"strings"
	"testing"
)

// A sweep is saved before anything optional is done with it. From 2026-12-22
// every sweep was measured, verified and then lost, because signing ran before
// the push and had no permission to sign.
func TestASweepIsPushedBeforeItIsSigned(t *testing.T) {
	raw, err := os.ReadFile(workflowRel)
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(raw)
	at := func(step string) int {
		t.Helper()
		i := strings.Index(workflow, "- name: "+step+"\n")
		if i < 0 {
			t.Fatalf("%s has no step named %q", workflowRel, step)
		}
		return i
	}

	last := at("Commit and push the sweep")
	for _, step := range []string{
		"Export chain heads", "Install cosign", "Sign chain heads", "Upload Sigstore artifacts",
	} {
		here := at(step)
		if here < last {
			t.Errorf("%q runs too early: an error in it would lose the sweep", step)
		}
		// Signing still runs when the pull request could not be opened.
		body, _, _ := strings.Cut(workflow[here+1:], "\n      - ")
		if !strings.Contains(body, "if: ${{ !cancelled() && steps.push.outputs.pushed == 'true' }}") {
			t.Errorf("%q must run exactly when a sweep was pushed", step)
		}
		last = here
	}
	if at("Alert on repeated failure") < last {
		t.Error("the alert has to come last, or it cannot report a signing failure")
	}
}

func TestSigningIsAllowedToAskForAnIdentity(t *testing.T) {
	raw, err := os.ReadFile(workflowRel)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\n  id-token: write\n") {
		t.Error("cosign cannot sign without id-token: write")
	}
}
