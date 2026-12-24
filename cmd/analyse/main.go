package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/Wayfare-labs/wayfare/analysis"
	"github.com/Wayfare-labs/wayfare/internal/cli"
	"github.com/Wayfare-labs/wayfare/runstore"
)

// run is the command entry point. It installs SIGINT/SIGTERM cancellation and
// hands off to runWithContext.
func run(args []string, out io.Writer, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runWithContext(ctx, args, out, errOut)
}

// runWithContext is run with a caller-supplied context, so tests can exercise
// the interrupted path without delivering a real signal.
func runWithContext(ctx context.Context, args []string, out io.Writer, errOut io.Writer) int {
	flags := flag.NewFlagSet("analyse", flag.ContinueOnError)
	flags.SetOutput(errOut)

	dataDir := flags.String("data", "./data", "path to runstore data directory")
	corridor := flags.String("corridor", "USDC-NGNC", "corridor key to analyse, e.g. USDC-NGNC")

	if err := flags.Parse(args); err != nil {
		return 2
	}

	if *dataDir == "" || *corridor == "" {
		fmt.Fprintf(errOut, "usage: analyse -data <dir> -corridor <corridor>\n")
		return 2
	}

	store, err := runstore.Open(*dataDir)
	if err != nil {
		fmt.Fprintf(errOut, "refusing to analyse unverified chain: opening runstore at %s: %v\n", *dataDir, err)
		return 1
	}

	// Refuse to analyse an unverified chain.
	if err := store.Verify(ctx, *corridor); err != nil {
		if cli.Interrupted(ctx, errOut) {
			return cli.ExitInterrupted
		}
		fmt.Fprintf(errOut, "refusing to analyse unverified chain for %s: %v\n", *corridor, err)
		return 1
	}

	records, err := store.All(ctx, *corridor)
	if err != nil {
		if cli.Interrupted(ctx, errOut) {
			return cli.ExitInterrupted
		}
		fmt.Fprintf(errOut, "error reading records for %s: %v\n", *corridor, err)
		return 1
	}

	total := len(records)
	if total == 0 {
		fmt.Fprintf(out, "Corridor: %s\nStatus: verified\nTotal records: 0/0\nResult: no records to analyse\n", *corridor)
		return 0
	}

	fmt.Fprintf(out, "Corridor: %s (chain verified intact)\n", *corridor)
	fmt.Fprintf(out, "Total observations: %d/%d (100.0%%)\n\n", total, total)

	divStats, err := analysis.DivergenceHistory(records)
	if err != nil {
		fmt.Fprintf(errOut, "divergence analysis error: %v\n", err)
		return 1
	}

	if divStats != nil {
		fmt.Fprintln(out, "--- Reference Divergence Analysis ---")
		fmt.Fprintf(out, "Sample size: %d/%d observations (denominator: %d total records)\n", divStats.ObservationCount, total, total)
		if !divStats.Undetermined && divStats.Mean != nil {
			fmt.Fprintf(out, "Mean divergence: %s%% (n=%d/%d)\n", divStats.Mean.StringFixed(4), divStats.ObservationCount, total)
			if divStats.StdDev != nil {
				fmt.Fprintf(out, "StdDev divergence: %s%% (n=%d/%d)\n", divStats.StdDev.StringFixed(4), divStats.ObservationCount, total)
			}
			fmt.Fprintf(out, "Regime: %s (n=%d/%d)\n", divStats.Regime, divStats.ObservationCount, total)
			if divStats.Trend != nil {
				fmt.Fprintf(out, "Trend: %s (slope=%s%%/obs, n=%d/%d)\n", divStats.Trend.Direction, divStats.Trend.Slope.StringFixed(4), divStats.ObservationCount, total)
			} else {
				fmt.Fprintf(out, "Trend: UNDETERMINED (%s)\n", divStats.TrendReason)
			}
		} else {
			fmt.Fprintf(out, "Status: UNDETERMINED (n=%d/%d < minimum sample threshold %d)\n", divStats.ObservationCount, total, analysis.MinSampleSizeForMeanStdDev)
		}
	}

	floor, err := analysis.FloorHistory(records)
	if err != nil {
		// A stored floor that does not parse, or is negative, is a corrupt
		// record: the same rule /api/v1/corridor/trend applies.
		fmt.Fprintf(errOut, "structural-floor analysis error: %v\n", err)
		return 1
	}
	printFloor(out, floor, total)

	return 0
}

// printFloor prints the structural-floor history (#1105), the same analysis
// /api/v1/corridor/trend publishes as floor_stats. Runs without a known floor
// are counted as excluded, never as zero. No regime is printed: the regime
// thresholds are defined for mean loss, not the floor (see FloorHistory).
func printFloor(out io.Writer, floor analysis.FloorTrack, total int) {
	fmt.Fprintln(out, "\n--- Structural Floor Analysis ---")
	fmt.Fprintf(out, "Known floors: %d/%d (excluded, no floor: %d)\n", floor.Known, total, floor.Unknown)
	st := floor.Stats
	if st == nil || st.Undetermined || st.Mean == nil {
		reason := "no known floor observations"
		if st != nil && st.Reason != "" {
			reason = st.Reason
		}
		fmt.Fprintf(out, "Status: UNDETERMINED (%s)\n", reason)
		return
	}
	fmt.Fprintf(out, "Mean floor loss: %s%% (n=%d/%d)\n", st.Mean.StringFixed(4), floor.Known, total)
	if st.StdDev != nil {
		fmt.Fprintf(out, "StdDev floor loss: %s%% (n=%d/%d)\n", st.StdDev.StringFixed(4), floor.Known, total)
	}
	if st.Trend != nil {
		fmt.Fprintf(out, "Trend: %s (slope=%s pp/day, n=%d/%d)\n", st.Trend.Direction, st.Trend.Slope.StringFixed(4), floor.Known, total)
	} else if st.TrendReason != "" {
		fmt.Fprintf(out, "Trend: UNDETERMINED (%s)\n", st.TrendReason)
	} else {
		fmt.Fprintln(out, "Trend: UNDETERMINED (too few known floors for a trend)")
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
