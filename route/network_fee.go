package route

import (
	"context"
	"fmt"
	"sync"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/dex"
)

// networkFeeInterface is the optional capability of a pathfinder that can
// measure a path payment's network fee. *dex.Client implements it; lightweight
// test doubles that only implement Pathfinder simply leave network_fees
// undetermined with a reason instead of failing the quote.
type networkFeeInterface interface {
	NetworkFee(ctx context.Context, sendAsset asset.Asset) (dex.NetworkFee, error)
}

// networkFeeCacheKey carries one ladder's shared fee measurement through the
// per-rung quote calls. A ladder has many sizes of one corridor: the network
// fee depends on the send asset, not on the trade size, so it is fetched once
// per ladder rather than once per rung.
type networkFeeCacheKey struct{}

func withNetworkFeeCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, networkFeeCacheKey{}, &networkFeeCache{})
}

type networkFeeCache struct {
	mu      sync.Mutex
	entries map[string]*networkFeeEntry
}

type networkFeeEntry struct {
	ready  chan struct{}
	fee    *dex.NetworkFee
	reason string
}

func (e *Engine) measureNetworkFee(ctx context.Context, sendAsset asset.Asset) (*dex.NetworkFee, string) {
	cache, _ := ctx.Value(networkFeeCacheKey{}).(*networkFeeCache)
	if cache == nil {
		fee, reason := e.fetchNetworkFee(ctx, sendAsset)
		return fee, reason
	}

	key := sendAsset.SEP38()
	cache.mu.Lock()
	if cache.entries == nil {
		cache.entries = make(map[string]*networkFeeEntry)
	}
	if ent, ok := cache.entries[key]; ok {
		cache.mu.Unlock()
		<-ent.ready
		return ent.fee, ent.reason
	}
	ent := &networkFeeEntry{ready: make(chan struct{})}
	cache.entries[key] = ent
	cache.mu.Unlock()

	ent.fee, ent.reason = e.fetchNetworkFee(ctx, sendAsset)
	close(ent.ready)
	return ent.fee, ent.reason
}

func (e *Engine) fetchNetworkFee(ctx context.Context, sendAsset asset.Asset) (*dex.NetworkFee, string) {
	if e.DEX == nil {
		return nil, "network fee not measured; no DEX client is available"
	}
	fp, ok := e.DEX.(networkFeeInterface)
	if !ok {
		return nil, "network fee not measured; the pathfinder does not provide fee statistics"
	}
	nf, err := fp.NetworkFee(ctx, sendAsset)
	if err != nil {
		return nil, fmt.Sprintf("network fee not measured: %v", err)
	}
	if !nf.SendAmount.IsPositive() {
		return nil, "network fee not measured: the fee conversion returned no positive amount"
	}
	return &nf, ""
}
