package cli

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSleepWaitsForDuration(t *testing.T) {
	start := time.Now()
	if err := Sleep(context.Background(), 20*time.Millisecond); err != nil {
		t.Fatalf("Sleep returned %v, want nil", err)
	}
	if elapsed := time.Since(start); elapsed < 20*time.Millisecond {
		t.Errorf("Sleep returned after %v, want at least 20ms", elapsed)
	}
}

func TestSleepZeroAndNegativeReturnImmediately(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		start := time.Now()
		if err := Sleep(context.Background(), d); err != nil {
			t.Fatalf("Sleep(%v) returned %v, want nil", d, err)
		}
		if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
			t.Errorf("Sleep(%v) took %v, want an immediate return", d, elapsed)
		}
	}
}

func TestSleepReturnsContextErrorWhenAlreadyDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := Sleep(ctx, time.Hour)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Sleep returned %v, want context.Canceled", err)
	}
}

// TestSleepStopsWithinASecondOfCancel is the acceptance check for #1099: a
// long wait must end promptly when the context is cancelled, as SIGINT does.
func TestSleepStopsWithinASecondOfCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	err := Sleep(ctx, time.Hour)
	elapsed := time.Since(start)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Sleep returned %v, want context.Canceled", err)
	}
	if elapsed > time.Second {
		t.Errorf("Sleep took %v to stop after cancellation, want under 1s", elapsed)
	}
}
