package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/internal/cli"
)

// TestRunReturns130OnInterrupt proves that an interrupted analyse run reports
// the short interrupt message and the SIGINT exit code, not an ordinary error.
func TestRunReturns130OnInterrupt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out, errOut bytes.Buffer
	code := runWithContext(ctx, []string{"-data", t.TempDir(), "-corridor", "USDC-NGNC"}, &out, &errOut)

	if code != cli.ExitInterrupted {
		t.Fatalf("exit code = %d, want %d; errOut: %s", code, cli.ExitInterrupted, errOut.String())
	}
	if got := strings.TrimSpace(errOut.String()); got != "Interrupted." {
		t.Errorf("errOut = %q, want %q", got, "Interrupted.")
	}
}
