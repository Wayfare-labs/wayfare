package checks

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
)

// tomlServer serves ngnc.online's stellar.toml from a body that a test can
// swap between sweeps, and counts fetches. Safe for concurrent use, unlike
// countingTransport, because the race test below drives it from goroutines.
type tomlServer struct {
	mu    sync.Mutex
	body  string
	calls atomic.Int64
}

func (s *tomlServer) set(body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.body = body
}

func (s *tomlServer) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || req.URL.String() != "https://ngnc.online/.well-known/stellar.toml" {
		return &http.Response{
			StatusCode: http.StatusNotFound, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader("")), Request: req,
		}, nil
	}
	s.calls.Add(1)
	s.mu.Lock()
	body := s.body
	s.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusOK, Header: make(http.Header),
		Body: io.NopCloser(strings.NewReader(body)), Request: req,
	}, nil
}

// profileHashCheck records the TOML hash each subject carried, under a lock
// so it can run from concurrent ForCorridor calls.
type profileHashCheck struct {
	mu     *sync.Mutex
	hashes *[]string
}

func (c profileHashCheck) Describe() Descriptor {
	return Descriptor{
		ID: "test.profile-hash", Title: "test.profile-hash",
		CanDetermine: "x", CannotDetermine: "y",
	}
}

func (c profileHashCheck) Run(_ context.Context, s Subject) CheckResult {
	h := ""
	if s.Profile != nil {
		h = s.Profile.TOMLHash
	}
	c.mu.Lock()
	*c.hashes = append(*c.hashes, h)
	c.mu.Unlock()
	return CheckResult{}
}

func cacheRunner(srv *tomlServer, hashes *[]string, mu *sync.Mutex) *Runner {
	return &Runner{
		Checks:   []Check{profileHashCheck{mu: mu, hashes: hashes}},
		Metrics:  []Metric{},
		Resolver: &anchor.Resolver{HTTPClient: &http.Client{Transport: srv}},
	}
}

// TestRunnerForCorridorIsSafeConcurrently is #893's first criterion: the
// server shares one Runner across request goroutines, so ForCorridor must
// hold no unguarded state. Run under -race (make race) this fails on the
// old Runner.profileCache map, where a concurrent map write is a fatal
// runtime error that crashes the process.
func TestRunnerForCorridorIsSafeConcurrently(t *testing.T) {
	srv := &tomlServer{body: nairaTOML}
	var (
		mu     sync.Mutex
		hashes []string
	)
	r := cacheRunner(srv, &hashes, &mu)

	run := func(base context.Context) {
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r.ForCorridor(base, Corridor{Send: asset.USDC(), Receive: asset.NGNC()})
			}()
		}
		wg.Wait()
	}
	// Live requests carry no sweep; a sweep context may also be shared by
	// goroutines. Both must be clean.
	run(context.Background())
	run(WithSweep(context.Background()))

	if len(hashes) != 16 {
		t.Fatalf("check ran %d times, want 16", len(hashes))
	}
	for _, h := range hashes {
		if h == "" {
			t.Fatal("a concurrent ForCorridor saw no resolved profile")
		}
	}
}

// TestRunnerSeesTOMLChangeOnNextSweep is #893's second criterion: the cache
// lasts one sweep, not the process. A stellar.toml that changes between two
// sweeps run by the same Runner is read again, so issuer.drift (which hashes
// Profile.TOMLHash) can see the change without a restart.
func TestRunnerSeesTOMLChangeOnNextSweep(t *testing.T) {
	srv := &tomlServer{body: nairaTOML}
	var (
		mu     sync.Mutex
		hashes []string
	)
	r := cacheRunner(srv, &hashes, &mu)

	r.ForCorridor(WithSweep(context.Background()), Corridor{Send: asset.USDC(), Receive: asset.NGNC()})
	srv.set(nairaTOML + "\n# republished\n")
	r.ForCorridor(WithSweep(context.Background()), Corridor{Send: asset.USDC(), Receive: asset.NGNC()})

	if len(hashes) != 2 || hashes[0] == "" || hashes[1] == "" {
		t.Fatalf("hashes = %q, want two resolved profiles", hashes)
	}
	if hashes[0] == hashes[1] {
		t.Errorf("second sweep saw TOML hash %s again; the changed stellar.toml was served from a stale cache", hashes[1])
	}
	if got := srv.calls.Load(); got != 2 {
		t.Errorf("stellar.toml fetched %d times over two sweeps, want 2 (once per sweep)", got)
	}
}

// TestRunnerFetchesSharedDomainOncePerSweep is #893's third criterion, kept
// from #600: NGNC, GHSC and KESC share ngnc.online, so each sweep fetches it
// exactly once — and a second sweep fetches it once more, not zero times.
func TestRunnerFetchesSharedDomainOncePerSweep(t *testing.T) {
	srv := &tomlServer{body: nairaTOML}
	var (
		mu     sync.Mutex
		hashes []string
	)
	r := cacheRunner(srv, &hashes, &mu)

	for sweep := 1; sweep <= 2; sweep++ {
		ctx := WithSweep(context.Background())
		for _, a := range []asset.Asset{asset.NGNC(), asset.GHSC(), asset.KESC()} {
			r.ForCorridor(ctx, Corridor{Send: asset.USDC(), Receive: a})
		}
		if got := srv.calls.Load(); got != int64(sweep) {
			t.Fatalf("after sweep %d, ngnc.online fetched %d times, want %d (once per sweep)", sweep, got, sweep)
		}
	}
}

// TestRunnerWithoutSweepKeepsNothing: a call with no sweep on its context —
// a live API request — resolves the profile for itself and leaves nothing on
// the shared Runner for the next request to inherit.
func TestRunnerWithoutSweepKeepsNothing(t *testing.T) {
	srv := &tomlServer{body: nairaTOML}
	var (
		mu     sync.Mutex
		hashes []string
	)
	r := cacheRunner(srv, &hashes, &mu)

	r.ForCorridor(context.Background(), Corridor{Send: asset.USDC(), Receive: asset.NGNC()})
	r.ForCorridor(context.Background(), Corridor{Send: asset.USDC(), Receive: asset.NGNC()})

	if got := srv.calls.Load(); got != 2 {
		t.Errorf("two live calls fetched stellar.toml %d times, want 2: no state may outlive a call", got)
	}
}
