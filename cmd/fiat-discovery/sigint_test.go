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
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/internal/cli"
)

const (
	helperArgsEnv    = "WAYFARE_TEST_FIAT_DISCOVERY_ARGS"
	helperTimeoutEnv = "WAYFARE_TEST_DISCOVERY_TIMEOUT"
)

// TestMain lets the test binary run the real main() as a subprocess when the
// helper environment variable is set. That way the SIGINT tests deliver a
// real signal to a real process without building a second binary.
func TestMain(m *testing.M) {
	if raw, ok := os.LookupEnv(helperArgsEnv); ok {
		if d := os.Getenv(helperTimeoutEnv); d != "" {
			timeout, err := time.ParseDuration(d)
			if err != nil {
				os.Exit(2)
			}
			discoveryTimeout = timeout
		}
		flag.CommandLine = flag.NewFlagSet("fiat-discovery", flag.ExitOnError)
		os.Args = append([]string{"fiat-discovery"}, strings.Split(raw, "\x1f")...)
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// discoverySubprocess returns a command that runs main() with args.
func discoverySubprocess(t *testing.T, args []string, extraEnv ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), helperArgsEnv+"="+strings.Join(args, "\x1f"))
	cmd.Env = append(cmd.Env, extraEnv...)
	return cmd
}

// TestSIGINTExitsPromptlyWithCode130 starts the real fiat-discovery command
// against a local server that never answers, sends SIGINT, and checks the
// process stops within one second with exit code 130 and the short message.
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

	cmd := discoverySubprocess(t, []string{
		"-source=stellarexpert",
		"-stellarexpert=" + srv.URL,
		"-limit=1",
		"-delay-ms=0",
		"-output=" + filepath.Join(t.TempDir(), "candidates.csv"),
	})
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("starting fiat-discovery: %v", err)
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
		t.Fatal("fiat-discovery never reached the local directory server")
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
	if !strings.Contains(got, "Interrupted.") {
		t.Errorf("stderr = %q, want the Interrupted. message", got)
	}
	if strings.Contains(got, "Error:") {
		t.Errorf("stderr = %q, must not report the cancellation as an Error", got)
	}
}

// TestTimeoutStillExitsWithCode1 shortens the discovery timeout and lets it
// expire against the same kind of silent local server. An ordinary timeout is
// not an interrupt: it must exit 1 and print an Error, not the interrupt path.
func TestTimeoutStillExitsWithCode1(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	cmd := discoverySubprocess(t, []string{
		"-source=stellarexpert",
		"-stellarexpert=" + srv.URL,
		"-limit=1",
		"-delay-ms=0",
		"-output=" + filepath.Join(t.TempDir(), "candidates.csv"),
	}, helperTimeoutEnv+"=200ms")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("error = %v, stderr: %s, want exit code 1", err, stderr.String())
	}
	got := stderr.String()
	if strings.Contains(got, "Interrupted.") {
		t.Errorf("timeout printed the interrupt message: %q", got)
	}
	if !strings.Contains(got, "Error:") || !strings.Contains(got, "context deadline exceeded") {
		t.Errorf("stderr = %q, want an ordinary Error naming the deadline", got)
	}
}
