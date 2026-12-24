package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// ExitInterrupted is the conventional shell exit code for a run stopped by
// SIGINT: 128 + signal number 2.
const ExitInterrupted = 130

// Interrupted reports whether ctx was cancelled, as SIGINT does. When it was,
// it writes a short message to w so the caller can exit with ExitInterrupted
// instead of printing the cancellation as an error. A deadline that expired
// is not an interruption and returns false.
func Interrupted(ctx context.Context, w io.Writer) bool {
	if !errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	fmt.Fprintln(w, "Interrupted.")
	return true
}
