//go:build !windows

package main

import (
	"bytes"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/internal/cli"
)

const helperArgsEnv = "WAYFARE_TEST_CORRIDOR_RESEARCH_ARGS"

// TestMain lets the test binary run the real main() as a subprocess when the
// helper environment variable is set, so the SIGINT test delivers a real
// signal to a real process without building a second binary.
func TestMain(m *testing.M) {
	if raw, ok := os.LookupEnv(helperArgsEnv); ok {
		flag.CommandLine = flag.NewFlagSet("corridor-research", flag.ExitOnError)
		os.Args = append([]string{"corridor-research"}, strings.Split(raw, "\x1f")...)
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestSIGINTExitsPromptlyWithCode130 starts the real corridor-research command
// against a local Horizon stub that never answers, sends SIGINT, and checks
// the process stops within one second with exit code 130 and the short
// message.
func TestSIGINTExitsPromptlyWithCode130(t *testing.T) {
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	const issuer = "GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6"
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(),
		helperArgsEnv+"="+strings.Join([]string{"-horizon=" + srv.URL, "NGNC", issuer}, "\x1f"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("starting corridor-research: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("corridor-research never reached the local Horizon stub")
	}

	start := time.Now()
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatalf("sending SIGINT: %v", err)
	}
	err := cmd.Wait()
	elapsed := time.Since(start)

	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("Wait() error = %v, want an exit error; stderr: %s", err, stderr.String())
	}
	if got := exit.ExitCode(); got != cli.ExitInterrupted {
		t.Fatalf("exit code = %d, want %d; stderr: %s", got, cli.ExitInterrupted, stderr.String())
	}
	if elapsed > time.Second {
		t.Errorf("process took %v to exit after SIGINT, want under 1s", elapsed)
	}
	got := stderr.String()
	if strings.TrimSpace(got) == "" || !strings.Contains(got, "Interrupted.") {
		t.Errorf("stderr = %q, want the Interrupted. message", got)
	}
}
