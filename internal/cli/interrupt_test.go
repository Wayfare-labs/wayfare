package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestInterruptedReportsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var buf bytes.Buffer
	if !Interrupted(ctx, &buf) {
		t.Fatal("Interrupted() = false for a cancelled context, want true")
	}
	if got := strings.TrimSpace(buf.String()); got != "Interrupted." {
		t.Errorf("message = %q, want %q", got, "Interrupted.")
	}
}

func TestInterruptedIgnoresLiveAndExpiredContexts(t *testing.T) {
	var buf bytes.Buffer
	if Interrupted(context.Background(), &buf) {
		t.Error("Interrupted() = true for a live context, want false")
	}

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if Interrupted(ctx, &buf) {
		t.Error("Interrupted() = true for an expired deadline, want false")
	}
	if buf.Len() != 0 {
		t.Errorf("message written when not interrupted: %q", buf.String())
	}
}
