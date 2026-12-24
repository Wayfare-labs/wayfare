// Package cli holds helpers shared by the command-line tools.
package cli

import (
	"context"
	"time"
)

// Sleep waits for d, but returns as soon as ctx is done. It returns ctx.Err()
// when the wait was cut short by cancellation, and nil when the full delay
// elapsed. A non-positive d waits only long enough to notice an already-done
// context.
func Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
