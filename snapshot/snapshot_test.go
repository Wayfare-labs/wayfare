package snapshot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ngncCorridor is the corridor every fixture in this file describes.
func ngncCorridor() Corridor {
	return Corridor{
		Send:          AssetRef{Code: "USDC", Issuer: "GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN"},
		Receive:       AssetRef{Code: "NGNC", Issuer: "GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6"},
		ReferencePair: "USD/NGN",
	}
}

// recordAgainst runs a recorder over a stub server and saves the result.
func recordAgainst(t *testing.T, handler http.HandlerFunc, paths ...string) (string, *Recorder) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	rec := &Recorder{Corridor: ngncCorridor(), Sizes: []string{"100"}}
	client := &http.Client{Transport: rec}
	for _, p := range paths {
		resp, err := clientGet(client, srv.URL+p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		if _, err := io.ReadAll(resp.Body); err != nil {
			t.Fatalf("reading body: %v", err)
		}
		resp.Body.Close()
	}

	dir := filepath.Join(t.TempDir(), DirName(ngncCorridor(), time.Now()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rec.Save(dir); err != nil {
		t.Fatalf("Save: %v", err)
	}
	return dir, rec
}

func TestRoundTripPreservesBytesExactly(t *testing.T) {
	// Deliberately awkward: significant trailing digits and unusual spacing,
	// the kind of thing a reformatting round trip would quietly normalise.
	const body = `{"_embedded":{"records":[{"destination_amount":"62890.8300000"}]}}`

	dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/hal+json; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}, "/paths/strict-send?source_amount=100")

	m, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	u, _ := url.Parse("https://horizon.stellar.org/paths/strict-send?source_amount=100")
	got, ok := m.Body(Key("GET", u))
	if !ok {
		t.Fatalf("no body recorded; keys were %v", m.Keys())
	}
	if string(got) != body {
		t.Errorf("body was not preserved verbatim:\n got %s\nwant %s", got, body)
	}
}

func TestKeyIsHostIndependentAndQuerySorted(t *testing.T) {
	a, _ := url.Parse("https://horizon.stellar.org/paths/strict-send?source_amount=100&destination_assets=NGNC")
	b, _ := url.Parse("http://127.0.0.1:54321/paths/strict-send?destination_assets=NGNC&source_amount=100")

	if Key("GET", a) != Key("GET", b) {
		t.Errorf("keys differ across host and query order:\n%s\n%s", Key("GET", a), Key("GET", b))
	}
	// The host must not appear at all — this is what lets one snapshot drive
	// an httptest.Server and a live-shaped URL alike.
	if strings.Contains(Key("GET", a), "horizon.stellar.org") {
		t.Errorf("key leaked the host: %s", Key("GET", a))
	}
}

func TestReplayServesRecordedResponse(t *testing.T) {
	const body = `{"result":"success","rates":{"NGN":1348.058467}}`
	dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, body)
	}, "/v6/latest/USD")

	m, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Replayed against a completely different base URL, which is the point.
	resp, err := clientGet(m.HTTPClient(), "https://open.er-api.com/v6/latest/USD")
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	defer resp.Body.Close()

	got, _ := io.ReadAll(resp.Body)
	if string(got) != body {
		t.Errorf("replayed body = %s, want %s", got, body)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
}

func TestUnrecordedRequestErrorsRatherThanReachingTheNetwork(t *testing.T) {
	dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}, "/paths/strict-send?source_amount=100")

	m, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	_, err = clientGet(m.HTTPClient(), "https://horizon.stellar.org/paths/strict-send?source_amount=999")
	if err == nil {
		t.Fatal("a request the snapshot does not contain returned no error; " +
			"a silent passthrough would make replayed tests intermittently live")
	}

	var notRecorded *ErrNotRecorded
	if !errors.As(err, &notRecorded) {
		t.Fatalf("error was %T (%v), want *ErrNotRecorded", err, err)
	}
	if !strings.Contains(notRecorded.Key, "source_amount=999") {
		t.Errorf("error does not name the missing request: %v", notRecorded)
	}
}

// TestLoadRefusesHashMismatch verifies the negative path of body-hash
// verification. Each sub-case corrupts a body file or the manifest hash in a
// different way so that Load must refuse the snapshot. The cases are named so
// that a specific mutation can be traced to a specific failure, and each one
// can actually fail independently: removing the bodyHash comparison from Load
// would break every case here.
func TestLoadRefusesHashMismatch(t *testing.T) {
	const original = `{"destination_amount":"62890.83"}`

	tests := []struct {
		name        string
		corrupt     func(dir string)
		wantContain string // substring the error must contain
	}{
		{
			name: "body content replaced",
			corrupt: func(dir string) {
				body := filepath.Join(dir, "responses", "001-paths-strict-send-100.json")
				if err := os.WriteFile(body, []byte(`{"destination_amount":"92890.83"}`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantContain: "does not match",
		},
		{
			name: "single byte appended",
			corrupt: func(dir string) {
				body := filepath.Join(dir, "responses", "001-paths-strict-send-100.json")
				b, err := os.ReadFile(body)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(body, append(b, '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantContain: "does not match",
		},
		{
			name: "body truncated to empty",
			corrupt: func(dir string) {
				body := filepath.Join(dir, "responses", "001-paths-strict-send-100.json")
				if err := os.WriteFile(body, nil, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantContain: "does not match",
		},
		{
			name: "manifest hash replaced with a wrong literal",
			corrupt: func(dir string) {
				mPath := filepath.Join(dir, ManifestFile)
				raw, err := os.ReadFile(mPath)
				if err != nil {
					t.Fatal(err)
				}
				var m map[string]any
				if err := json.Unmarshal(raw, &m); err != nil {
					t.Fatal(err)
				}
				interactions := m["interactions"].([]any)
				first := interactions[0].(map[string]any)
				first["body_sha256"] = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
				edited, _ := json.Marshal(m)
				if err := os.WriteFile(mPath, edited, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantContain: "does not match",
		},
		{
			name: "body replaced with unrelated JSON",
			corrupt: func(dir string) {
				body := filepath.Join(dir, "responses", "001-paths-strict-send-100.json")
				if err := os.WriteFile(body, []byte(`{"unrelated":true}`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantContain: "does not match",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, original)
			}, "/paths/strict-send?source_amount=100")

			tc.corrupt(dir)

			_, err := Load(dir)
			if err == nil {
				t.Fatalf("%s: Load succeeded; the hash pin is not enforced", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantContain) {
				t.Errorf("%s: error %q does not contain %q", tc.name, err, tc.wantContain)
			}
		})
	}
}

func TestUnknownVersionIsRefused(t *testing.T) {
	dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}, "/paths/strict-send?source_amount=100")

	path := filepath.Join(dir, ManifestFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatal(err)
	}
	generic["version"] = Version + 1
	edited, _ := json.Marshal(generic)
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err = Load(dir)
	if err == nil {
		t.Fatal("a future format version loaded; old snapshots would misparse silently")
	}
	if !strings.Contains(err.Error(), "version") {
		t.Errorf("error should name the version mismatch, got: %v", err)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("version %d", Version+1)) {
		t.Errorf("error should name the specific version found (%d), got: %v", Version+1, err)
	}
}

// TestSnapshotVersion0IsRefused guards against treating a zero-value version
// as a default to be filled in. An absent or zero version is unknown.
func TestSnapshotVersion0IsRefused(t *testing.T) {
	dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}, "/paths/strict-send?source_amount=100")

	path := filepath.Join(dir, ManifestFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatal(err)
	}
	generic["version"] = 0
	edited, _ := json.Marshal(generic)
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err = Load(dir)
	if err == nil {
		t.Fatal("a snapshot with version 0 loaded; zero is not a known version")
	}
	if !strings.Contains(err.Error(), "version 0") {
		t.Errorf("error should name version 0, got: %v", err)
	}
}

// TestOldSnapshotVersion1StillLoads ensures backwards compatibility with version 1 snapshots.
func TestOldSnapshotVersion1StillLoads(t *testing.T) {
	dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "10")
		_, _ = io.WriteString(w, `{}`)
	}, "/paths/strict-send?source_amount=100")

	path := filepath.Join(dir, ManifestFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatal(err)
	}
	generic["version"] = 1
	edited, _ := json.Marshal(generic)
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := Load(dir)
	if err != nil {
		t.Fatalf("failed to load version 1 snapshot: %v", err)
	}
	if m.Version != 1 {
		t.Errorf("loaded version = %d, want 1", m.Version)
	}

	// Verify headers replay
	client := m.HTTPClient()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://horizon.stellar.org/paths/strict-send?source_amount=100", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("replaying request: %v", err)
	}
	_ = resp.Body.Close()
	if got := resp.Header.Get("Retry-After"); got != "10" {
		t.Errorf("replayed Retry-After = %q, want %q", got, "10")
	}
}

func TestRepeatedRequestsAreRecordedOnce(t *testing.T) {
	// A ladder prices a size and then re-prices it as a slippage probe, so
	// the same key genuinely recurs within one run.
	_, rec := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	},
		"/paths/strict-send?source_amount=100",
		"/paths/strict-send?source_amount=100",
		"/paths/strict-send?source_amount=10",
	)

	if got := rec.Count(); got != 2 {
		t.Errorf("recorded %d interactions, want 2 (the duplicate should collapse)", got)
	}
}

func TestSaveRefusesToOverwriteASnapshot(t *testing.T) {
	dir, rec := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}, "/paths/strict-send?source_amount=100")

	if err := rec.Save(dir); err == nil {
		t.Fatal("Save overwrote an existing snapshot; provenance of anything " +
			"derived from the original would be destroyed")
	}
}

func TestManifestCarriesNoMoney(t *testing.T) {
	dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"destination_amount":"62890.83"}`)
	}, "/paths/strict-send?source_amount=100")

	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	// Every figure must come from reparsing the bodies. A measured amount
	// cached in the manifest is a second source of truth that can drift.
	if strings.Contains(string(raw), "62890.83") {
		t.Error("manifest contains a measured amount; provenance only belongs there")
	}
}

func TestSizesSurviveAsDecimalStrings(t *testing.T) {
	dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}, "/paths/strict-send?source_amount=0.1")

	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"100"`) {
		t.Errorf("sizes should be decimal strings, manifest was:\n%s", raw)
	}
}

func TestDirNameConvention(t *testing.T) {
	at := time.Date(2026, 8, 21, 14, 3, 55, 0, time.UTC)
	if got, want := DirName(ngncCorridor(), at), "usdc-ngnc-20260821T140355Z"; got != want {
		t.Errorf("DirName = %q, want %q", got, want)
	}
}

func TestContentHashVerifiesArtifactAndAllowsMissingArtifact(t *testing.T) {
	dir, _ := recordAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"value":1}`)
	}, "/info")

	want, err := ContentHash(dir)
	if err != nil {
		t.Fatalf("ContentHash: %v", err)
	}
	if ok, err := VerifyContentHash(dir, want); err != nil || !ok {
		t.Fatalf("VerifyContentHash present artifact = %v, %v", ok, err)
	}
	if ok, err := VerifyContentHash(filepath.Join(t.TempDir(), "absent"), want); err != nil || ok {
		t.Errorf("VerifyContentHash missing artifact = %v, %v; want false, nil", ok, err)
	}

	bodyPath := filepath.Join(dir, "responses", "001-info.json")
	if err := os.WriteFile(bodyPath, []byte(`{"value":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyContentHash(dir, want); err == nil {
		t.Fatal("edited artifact verified against its original content hash")
	}
}

func TestSaveContentAddressed(t *testing.T) {
	rec := &Recorder{Corridor: ngncCorridor(), Sizes: []string{"100"}}
	rec.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"value":1}`)),
			Request:    req,
		}, nil
	})
	client := &http.Client{Transport: rec}
	resp, err := clientGet(client, "https://example.test/info")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	parent := t.TempDir()
	want, err := SaveContentAddressed(parent, rec)
	if err != nil {
		t.Fatalf("SaveContentAddressed: %v", err)
	}
	path := filepath.Join(parent, strings.TrimPrefix(want, "sha256:"))
	if ok, err := VerifyContentHash(path, want); err != nil || !ok {
		t.Fatalf("saved artifact verification = %v, %v", ok, err)
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// clientGet is client.Get with an explicit context. The noctx linter rejects
// the context-free helpers; the tests route through this one function rather
// than suppressing it.
func clientGet(client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return client.Do(req)
}

func recordedGet(t *testing.T, rec *Recorder, url string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return (&http.Client{Transport: rec}).Do(req)
}

// An issuer's page can arrive with CRLF line endings. The bytes are the
// evidence, so they are kept as they came, and a snapshot that was just written
// has to load.
func TestABodyWithCRLFLoadsAsItWasRecorded(t *testing.T) {
	page := []byte("<html>\r\n<body>reserves</body>\r\n</html>\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(page)
	}))
	defer srv.Close()

	rec := &Recorder{Corridor: Corridor{}}
	resp, err := recordedGet(t, rec, srv.URL+"/transparency")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	dir := filepath.Join(t.TempDir(), "snap")
	if err := rec.Save(dir); err != nil {
		t.Fatal(err)
	}

	m, err := Load(dir)
	if err != nil {
		t.Fatalf("a snapshot that was just written does not load: %v", err)
	}
	got, ok := m.Body("GET /transparency")
	if !ok || !bytes.Equal(got, page) {
		t.Errorf("body = %q, want the recorded bytes %q", got, page)
	}
}

// Git can rewrite line endings in both directions: a Windows checkout turns LF
// into CRLF, and committing a page without `-text` turns CRLF into LF. Either way
// Load gives back the bytes that were recorded.
func TestLineEndingsRewrittenByGitStillLoad(t *testing.T) {
	const lf, crlf = "{\n\"a\": 1\n}\n", "{\r\n\"a\": 1\r\n}\r\n"
	for name, tc := range map[string]struct {
		recorded, onDisk string
		refused          bool
	}{
		"checkout made it CRLF":  {recorded: lf, onDisk: crlf},
		"commit made it LF":      {recorded: crlf, onDisk: lf},
		"the content is changed": {recorded: crlf, onDisk: "{\n\"a\": 2\n}\n", refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.recorded))
			}))
			defer srv.Close()

			rec := &Recorder{Corridor: Corridor{}}
			resp, err := recordedGet(t, rec, srv.URL+"/x")
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			dir := filepath.Join(t.TempDir(), "snap")
			if err := rec.Save(dir); err != nil {
				t.Fatal(err)
			}
			files, err := filepath.Glob(filepath.Join(dir, responsesDir, "*"))
			if err != nil || len(files) != 1 {
				t.Fatalf("files = %v, %v", files, err)
			}
			if err := os.WriteFile(files[0], []byte(tc.onDisk), 0o600); err != nil {
				t.Fatal(err)
			}

			m, err := Load(dir)
			if tc.refused {
				if err == nil {
					t.Fatal("an edited body was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := m.Body("GET /x"); string(got) != tc.recorded {
				t.Errorf("body = %q, want %q", got, tc.recorded)
			}

			// Migration keeps the page, not what git made of it.
			store := NewStore(t.TempDir())
			if err := MigrateSnapshotDir(dir, store); err != nil {
				t.Fatal(err)
			}
			if got, err := store.Get(strings.TrimPrefix(bodyHash([]byte(tc.recorded)), "sha256:")); err != nil || string(got) != tc.recorded {
				t.Errorf("migrated body = %q (%v), want %q", got, err, tc.recorded)
			}
		})
	}
}
