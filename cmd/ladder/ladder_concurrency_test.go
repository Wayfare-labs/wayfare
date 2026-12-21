package main

import (
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLadderConcurrencyFlag(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	o := registerFlags(fs)
	if *o.ladderConcurrency != 4 {
		t.Fatalf("default=%d want 4", *o.ladderConcurrency)
	}
	if err := fs.Parse([]string{"-ladder-concurrency=7"}); err != nil {
		t.Fatal(err)
	}
	if *o.ladderConcurrency != 7 {
		t.Fatalf("value=%d want 7", *o.ladderConcurrency)
	}
}

func TestLadderConcurrencyFlagRejectsNonPositive(t *testing.T) {
	if value := os.Getenv("WAYFARE_TEST_LADDER_CONCURRENCY"); value != "" {
		flag.CommandLine = flag.NewFlagSet("wayfare-test", flag.ContinueOnError)
		os.Args = []string{"wayfare-test", "-ladder-concurrency=" + value}
		main()
		return
	}
	for _, value := range []string{"0", "-1"} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLadderConcurrencyFlagRejectsNonPositive$")
		cmd.Env = append(os.Environ(), "WAYFARE_TEST_LADDER_CONCURRENCY="+value)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 {
			t.Fatalf("%s: error=%v output=%s", value, err, out)
		}
		if !strings.Contains(string(out), "-ladder-concurrency must be positive") {
			t.Fatalf("%s: missing flag validation: %s", value, out)
		}
	}
}
