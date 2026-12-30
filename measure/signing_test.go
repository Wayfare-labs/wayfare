package measure

import (
	"os"
	"path/filepath"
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

	// Each step runs only when what it needs exists. Signing does not depend on
	// the pull request step, which fails when no token for it is configured.
	last := at("Commit and push the sweep")
	for _, step := range []struct{ name, runsIf string }{
		{"Export chain heads", "steps.push.outputs.pushed == 'true'"},
		{"Open or update the measurement pull request", "${{ !cancelled() && steps.push.outputs.pushed == 'true' }}"},
		{"Install cosign", "${{ !cancelled() && steps.chain-heads.outcome == 'success' }}"},
		{"Sign chain heads", "${{ !cancelled() && steps.cosign.outcome == 'success' }}"},
		{"Upload Sigstore artifacts", "${{ !cancelled() && steps.sign.outcome == 'success' }}"},
	} {
		here := at(step.name)
		if here < last {
			t.Errorf("%q runs too early", step.name)
		}
		body, _, _ := strings.Cut(workflow[here+1:], "\n      - ")
		if !strings.Contains(body, "if: "+step.runsIf+"\n") {
			t.Errorf("%q must run if %s", step.name, step.runsIf)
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

func TestAPushIsReportedOnlyAfterItHappened(t *testing.T) {
	script := stepScript(t, "Commit and push the sweep")
	if strings.LastIndex(script, "git push") > strings.Index(script, "pushed=true") {
		t.Error("pushed=true is written before the push, so a rejected push would be reported as saved")
	}
}

// The branch was last written before main gained or changed these files, so
// adopting its data/ wholesale would propose deleting or reverting them.
func TestASweepKeepsTheFilesMainOwns(t *testing.T) {
	r := newRepo(t)
	const kept = "data/rescore-acknowledgements.json"
	if _, push := r.sweep(t); push.err != nil {
		t.Fatalf("the first sweep failed: %v\n%s", push.err, push.all())
	}

	work := r.clone()
	if err := os.WriteFile(filepath.Join(work, kept), []byte("[]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.git(work, "add", "-A")
	r.git(work, "commit", "-m", "acknowledge")
	r.git(work, "push", "origin", "main")

	if _, push := r.sweep(t); push.err != nil {
		t.Fatalf("the second sweep failed: %v\n%s", push.err, push.all())
	}
	if deleted := r.git(r.bare, "diff", "--name-only", "--diff-filter=D", "main", branch); deleted != "" {
		t.Errorf("the sweep would delete %s from main", deleted)
	}
	if got := r.show(branch, kept); got != "[]" {
		t.Errorf("%s = %q, want main's copy", kept, got)
	}
	if got := r.lines(branch, "data/USDC-NGNC.ndjson"); got != 3 {
		t.Errorf("the branch holds %d records, want 3", got)
	}
}
