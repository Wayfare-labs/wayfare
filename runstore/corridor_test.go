package runstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCorridorKeyGrammar pins the accepted keys and the refused ones.
//
// The refused set is the reason this check exists: before it, each of these
// reached filepath.Join and became a path, so "../x" was a file outside the
// store's directory. A test that only listed valid keys would pass with no
// validation at all, so every traversal shape is asserted to fail.
func TestCorridorKeyGrammar(t *testing.T) {
	valid := []string{
		"USDC-NGNC",
		"USDC-EURMTL",
		"USD-NGN",
		"A-B",
		"usdc-ngnc", // lower case is normalised, not refused
		"ABCDEFGHIJKL-ABCDEFGHIJKL",
	}
	for _, key := range valid {
		if _, err := normalizeCorridor("Test", key); err != nil {
			t.Errorf("normalizeCorridor(%q) = %v, want it accepted", key, err)
		}
	}

	invalid := []string{
		"",
		"USDC",
		"USDC-NGNC-X",
		"-NGNC",
		"USDC-",
		"../x",
		"USDC-NGNC/../x",
		`..\x`,
		"../../etc/passwd",
		"/etc/passwd",
		"USDC NGNC",
		"USDC_NGNC",
		"USDC-NGNC\x00",
		"ABCDEFGHIJKLM-NGNC", // code over 12 characters
		"USDC-ABCDEFGHIJKLM",
	}
	for _, key := range invalid {
		if _, err := normalizeCorridor("Test", key); err == nil {
			t.Errorf("normalizeCorridor(%q) accepted it, want a refusal", key)
		}
	}
}

// TestInvalidCorridorIsTypedByEveryMethod walks the public FileStore methods
// with a traversal key.
//
// Typed matters as much as refused: a caller distinguishes "you asked for
// something that is not a corridor" from "that corridor has no history" and
// from an I/O failure, and a plain fmt.Errorf would collapse them. The check is
// per-method because a method that forgot it is exactly the hole this closes.
func TestInvalidCorridorIsTypedByEveryMethod(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const bad = "../escape"

	// Each method must refuse the key, and nothing may appear on disk
	// outside dir as a side effect of asking.
	methods := map[string]func() error{
		"Append": func() error {
			return s.Append(ctx(), &Record{Corridor: bad})
		},
		"Latest": func() error {
			_, err := s.Latest(ctx(), bad)
			return err
		},
		"Recent": func() error {
			_, err := s.Recent(ctx(), bad, 1)
			return err
		},
		"RecentBefore": func() error {
			_, err := s.RecentBefore(ctx(), bad, 1, 0)
			return err
		},
		"All": func() error {
			_, err := s.All(ctx(), bad)
			return err
		},
		"Verify": func() error {
			return s.Verify(ctx(), bad)
		},
		"VerifySnapshots": func() error {
			return s.VerifySnapshots(ctx(), bad, dir)
		},
	}
	// Recent is RecentBefore with no cursor, so the key is checked there and
	// the error names that method.
	wantOp := map[string]string{"Recent": "RecentBefore"}
	for name, call := range methods {
		t.Run(name, func(t *testing.T) {
			err := call()
			var invalid *ErrInvalidCorridor
			if !errors.As(err, &invalid) {
				t.Fatalf("%s(%q) = %v, want *ErrInvalidCorridor", name, bad, err)
			}
			want := name
			if op, ok := wantOp[name]; ok {
				want = op
			}
			if invalid.Operation != want {
				t.Errorf("Operation = %q, want %q", invalid.Operation, want)
			}
		})
	}

	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape"+FileExt)); !os.IsNotExist(err) {
		t.Errorf("a traversal key created a file outside the store: %v", err)
	}
}

// TestValidCorridorStillWorks is the other half of the acceptance criteria:
// the grammar must not refuse the keys the store already serves.
func TestValidCorridorStillWorks(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"USDC-NGNC", "usdc-ngnc", "USDC-EURMTL", "A-B", "USD-NGN"} {
		// Reuse the pinned record instead of a new fixture built from the wire
		// structs: only Corridor changes here.
		r := fixedRecord()
		r.Corridor = key
		if err := s.Append(ctx(), r); err != nil {
			t.Fatalf("Append(%q): %v", key, err)
		}
		got, err := s.Latest(ctx(), key)
		if err != nil {
			t.Fatalf("Latest(%q): %v", key, err)
		}
		if got == nil {
			t.Fatalf("Latest(%q) = nil after Append", key)
		}
		if err := s.Verify(ctx(), key); err != nil {
			t.Fatalf("Verify(%q): %v", key, err)
		}
	}
}

// TestOpenRefusesNonCorridorFileName covers the key that arrives without a
// caller: a file in the store directory whose name is not a corridor.
//
// Loading it would put a chain in memory under a key no method accepts, so the
// failure would surface later, on some unrelated read, rather than at the point
// where the bad file was trusted.
func TestOpenRefusesNonCorridorFileName(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "not-a-key"+FileExt), []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Open(dir)
	var invalid *ErrInvalidCorridor
	if !errors.As(err, &invalid) {
		t.Fatalf("Open = %v, want *ErrInvalidCorridor", err)
	}
	if invalid.Operation != "Open" {
		t.Errorf("Operation = %q, want Open", invalid.Operation)
	}
}

// TestOpenRefusesLowercaseFileName covers a name that normalizes fine but is
// not the file path() reads: on a case-sensitive filesystem usdc-ngnc.ndjson
// would load no history, silently, and a later append would start a second
// chain under the uppercase name.
func TestOpenRefusesLowercaseFileName(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "usdc-ngnc"+FileExt), []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Open(dir)
	var invalid *ErrInvalidCorridor
	if !errors.As(err, &invalid) {
		t.Fatalf("Open = %v, want *ErrInvalidCorridor", err)
	}
	if invalid.Key != "usdc-ngnc" {
		t.Errorf("Key = %q, want the raw stem usdc-ngnc", invalid.Key)
	}
}

// TestRecentBeforeValidatesBeforeTheCountGuard pins that a malformed key is
// reported as such even when n would short-circuit the read: otherwise a
// caller cannot tell a bad key from an empty history.
func TestRecentBeforeValidatesBeforeTheCountGuard(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	for _, n := range []int{0, -1} {
		if _, err := s.RecentBefore(ctx, "../escape", n, 0); err == nil {
			t.Errorf("RecentBefore(n=%d, bad key) = nil error, want *ErrInvalidCorridor", n)
		}
		if _, err := s.Recent(ctx, "../escape", n); err == nil {
			t.Errorf("Recent(n=%d, bad key) = nil error, want *ErrInvalidCorridor", n)
		}
		got, err := s.RecentBefore(ctx, "USDC-NGNC", n, 0)
		if err != nil || got != nil {
			t.Errorf("RecentBefore(n=%d, valid key) = %v, %v; want nil, nil", n, got, err)
		}
	}
}

// TestErrInvalidCorridorMessage names the key and the expected shape, because
// a log line is all an operator sees.
func TestErrInvalidCorridorMessage(t *testing.T) {
	err := &ErrInvalidCorridor{Key: "../x", Operation: "Latest"}
	msg := err.Error()
	for _, want := range []string{"Latest", `"../x"`, "SEND-RECEIVE"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q does not contain %q", msg, want)
		}
	}
}
