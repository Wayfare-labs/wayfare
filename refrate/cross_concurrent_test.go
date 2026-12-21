package refrate

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// slowProvider answers after delay, or with ctx.Err() if the context ends
// first. It counts the fetches in flight so a test can see whether any
// outlived the call that started them.
type slowProvider struct {
	name     string
	mid      string
	delay    time.Duration
	inFlight *atomic.Int32
	started  chan<- struct{}
}

func (p *slowProvider) Name() string { return p.name }

func (p *slowProvider) Rate(ctx context.Context, base, quote string) (Rate, error) {
	p.inFlight.Add(1)
	defer p.inFlight.Add(-1)
	if p.started != nil {
		p.started <- struct{}{}
	}
	select {
	case <-time.After(p.delay):
	case <-ctx.Done():
		return Rate{}, ctx.Err()
	}
	return Rate{
		Base: base, Quote: quote,
		Mid:    decimal.RequireFromString(p.mid),
		AsOf:   time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC),
		Source: p.name,
	}, nil
}

// TestCrossFetchesBothProvidersConcurrently pins #873: the two primary
// fetches are independent, so a cold request costs the slower one, not both.
func TestCrossFetchesBothProvidersConcurrently(t *testing.T) {
	var inFlight atomic.Int32
	c := &Cross{
		Primary:   &slowProvider{name: "primary", mid: "1348.0585", delay: 200 * time.Millisecond, inFlight: &inFlight},
		Secondary: &slowProvider{name: "secondary", mid: "1350.2568", delay: 200 * time.Millisecond, inFlight: &inFlight},
	}

	start := time.Now()
	r, err := c.Rate(context.Background(), "USD", "NGN")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Cross.Rate: %v", err)
	}
	if elapsed >= 300*time.Millisecond {
		t.Errorf("Cross.Rate took %s with two 200ms providers; want under 300ms (the fetches ran in sequence)", elapsed)
	}
	// Reconciliation is unchanged by running the fetches concurrently.
	if r.Agreement != AgreementAgree || r.Source != "primary" || r.SecondarySource != "secondary" {
		t.Errorf("got agreement %s, source %q, secondary %q; want AGREE scored against primary",
			r.Agreement, r.Source, r.SecondarySource)
	}
	if n := inFlight.Load(); n != 0 {
		t.Errorf("%d fetch(es) still running after Cross.Rate returned", n)
	}
}

// TestCrossCancellationStopsBothFetches cancels the caller's context while
// both providers are mid-fetch. Both must see the cancellation, Rate must
// return ctx.Err(), and no fetch may outlive the call.
func TestCrossCancellationStopsBothFetches(t *testing.T) {
	var inFlight atomic.Int32
	started := make(chan struct{}, 2)
	c := &Cross{
		Primary:   &slowProvider{name: "primary", mid: "1", delay: time.Hour, inFlight: &inFlight, started: started},
		Secondary: &slowProvider{name: "secondary", mid: "1", delay: time.Hour, inFlight: &inFlight, started: started},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-started
		<-started
		cancel()
	}()

	done := make(chan error, 1)
	go func() {
		_, err := c.Rate(ctx, "USD", "NGN")
		done <- err
	}()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Cross.Rate returned %v after cancellation; want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Cross.Rate did not return after its context was cancelled")
	}
	if n := inFlight.Load(); n != 0 {
		t.Errorf("%d fetch(es) still running after Cross.Rate returned: a goroutine leaked", n)
	}
}

// panicProvider panics instead of answering.
type panicProvider struct{ name string }

func (p *panicProvider) Name() string { return p.name }

func (p *panicProvider) Rate(context.Context, string, string) (Rate, error) {
	panic(p.name + " exploded")
}

// TestCrossProviderPanicReachesCaller is the negative case. A panic in the
// concurrently-run secondary must surface on the caller's goroutine, as it
// did when the fetches were sequential, rather than crash the process from a
// goroutine nothing can recover. A panicking primary must still wait for the
// secondary, so no fetch outlives the call.
func TestCrossProviderPanicReachesCaller(t *testing.T) {
	cases := []struct {
		name      string
		primary   func(*atomic.Int32) Provider
		secondary func(*atomic.Int32) Provider
		want      string
	}{
		{
			name:    "secondary panics",
			primary: func(n *atomic.Int32) Provider { return &slowProvider{name: "primary", mid: "1", inFlight: n} },
			secondary: func(*atomic.Int32) Provider {
				return &panicProvider{name: "secondary"}
			},
			want: "secondary exploded",
		},
		{
			name:    "primary panics",
			primary: func(*atomic.Int32) Provider { return &panicProvider{name: "primary"} },
			secondary: func(n *atomic.Int32) Provider {
				return &slowProvider{name: "secondary", mid: "1", delay: 50 * time.Millisecond, inFlight: n}
			},
			want: "primary exploded",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var inFlight atomic.Int32
			c := &Cross{Primary: tc.primary(&inFlight), Secondary: tc.secondary(&inFlight)}

			var got any
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { got = recover() }()
				_, _ = c.Rate(context.Background(), "USD", "NGN")
			}()
			wg.Wait()

			if got != tc.want {
				t.Errorf("recovered %v from Cross.Rate; want the provider's panic %q", got, tc.want)
			}
			if n := inFlight.Load(); n != 0 {
				t.Errorf("%d fetch(es) still running after the panic unwound Cross.Rate", n)
			}
		})
	}
}
