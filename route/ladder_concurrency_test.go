package route_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
	"github.com/Wayfare-labs/wayfare/refrate"
	"github.com/Wayfare-labs/wayfare/route"
	"github.com/shopspring/decimal"
)

type concurrencyPathfinder struct {
	active  atomic.Int32
	peak    atomic.Int32
	calls   atomic.Int32
	started chan struct{}
	release <-chan struct{}
}

func (p *concurrencyPathfinder) StrictSendPaths(ctx context.Context, _ asset.Asset, _ decimal.Decimal, _ asset.Asset) ([]dex.Path, error) {
	p.calls.Add(1)
	active := p.active.Add(1)
	defer p.active.Add(-1)
	for old := p.peak.Load(); active > old; old = p.peak.Load() {
		if p.peak.CompareAndSwap(old, active) {
			break
		}
	}
	p.started <- struct{}{}
	select {
	case <-p.release:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (*concurrencyPathfinder) MeasureSlippage(context.Context, asset.Asset, decimal.Decimal, asset.Asset, decimal.Decimal) (*dex.Slippage, error) {
	return nil, nil
}

func TestLadderHonorsConfiguredConcurrency(t *testing.T) {
	for _, tc := range []struct {
		name        string
		field, want int
	}{{"default", 0, 4}, {"serial", 1, 1}, {"two", 2, 2}, {"six", 6, 6}, {"larger than ladder", 1000, 10}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			p := &concurrencyPathfinder{started: make(chan struct{}, 10), release: release}
			e := &route.Engine{Concurrency: tc.field, DEX: p, RefRate: refrate.NewStatic(map[string]decimal.Decimal{"USD/NGN": decimal.NewFromInt(1300)})}
			sizes := make([]decimal.Decimal, 10)
			for i := range sizes {
				sizes[i] = decimal.NewFromInt(int64(i + 1))
			}
			done := make(chan error, 1)
			go func() {
				_, err := e.Ladder(ctx, route.LadderRequest{SendAsset: asset.USDC(), ReceiveAsset: asset.NGNC(), Sizes: sizes, ReferenceBase: "USD", ReferenceQuote: "NGN"})
				done <- err
			}()
			for i := 0; i < tc.want; i++ {
				select {
				case <-p.started:
				case <-ctx.Done():
					t.Fatalf("only started %d of %d allowed calls", i, tc.want)
				}
			}
			if tc.want < 10 {
				select {
				case <-p.started:
					t.Fatal("exceeded concurrency while earlier calls were blocked")
				case <-time.After(30 * time.Millisecond):
				}
			}
			unblock()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if got := p.peak.Load(); got != int32(tc.want) {
				t.Errorf("peak=%d want %d", got, tc.want)
			}
			if got := p.calls.Load(); got != 10 {
				t.Errorf("calls=%d want 10", got)
			}
		})
	}
}

func TestLadderRejectsNegativeConcurrency(t *testing.T) {
	e := &route.Engine{Concurrency: -1}
	if _, err := e.Ladder(context.Background(), route.LadderRequest{}); err == nil {
		t.Fatal("negative concurrency accepted")
	}
}
