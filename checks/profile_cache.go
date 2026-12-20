package checks

import (
	"context"
	"sync"

	"github.com/Wayfare-labs/wayfare/anchor"
)

// A sweep is one pass over a set of corridors: the scheduler's RunOnce, or a
// snapshot recording of one corridor. Within a sweep, assets that share a home
// domain share one resolved stellar.toml (#600): NGNC, GHSC and KESC are all
// published at ngnc.online, so a sweep measuring all three fetches the
// document once instead of three times.
//
// The cache lives on the context, not on the Runner (#893). A Runner is built
// once and shared for the life of the process — by the HTTP server across
// concurrent requests and by the scheduler across every sweep — so a cache
// held on it was both a data race (an unguarded map written from request
// goroutines, a fatal runtime error rather than a recoverable panic) and
// process-lifetime: after the first fetch a domain's stellar.toml was never
// read again, so FetchedAt froze and issuer.drift could not see a TOML change
// until restart.
//
// Scoping it to a context makes its lifetime the caller's decision:
//
//   - the scheduler calls WithSweep once per RunOnce, so each sweep starts
//     empty and the next one re-reads every document;
//   - a call made with no sweep on its context (a live API request, a
//     one-off ForAsset) resolves the profile once for that call and keeps
//     nothing afterwards.

type sweepKey struct{}

// profileCache holds stellar.toml profiles resolved during one sweep, keyed
// by home domain. It is safe for concurrent use: a sweep's context may be
// shared by goroutines.
type profileCache struct {
	mu       sync.Mutex
	profiles map[string]*anchor.Profile
}

// WithSweep returns a context carrying a new, empty profile cache. Every
// Runner call made with it, or with a context derived from it, shares the
// stellar.toml profiles resolved through it. Call it once per sweep; a
// context outliving the sweep would carry stale documents into the next one.
func WithSweep(ctx context.Context) context.Context {
	return context.WithValue(ctx, sweepKey{}, &profileCache{profiles: map[string]*anchor.Profile{}})
}

// sweepCache returns the context's sweep cache, or nil when the call is not
// part of a sweep.
func sweepCache(ctx context.Context) *profileCache {
	c, _ := ctx.Value(sweepKey{}).(*profileCache)
	return c
}

// lookup returns the sweep's profile for domain. A nil cache (no sweep on the
// context) never hits.
func (c *profileCache) lookup(domain string) (*anchor.Profile, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.profiles[domain]
	return p, ok
}

// store records a profile unless another goroutine stored one for the domain
// first, and returns whichever profile the sweep now holds, so every subject
// in a sweep sees the same document and the same FetchedAt. A nil cache keeps
// nothing and returns p.
func (c *profileCache) store(domain string, p *anchor.Profile) *anchor.Profile {
	if c == nil {
		return p
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.profiles[domain]; ok {
		return existing
	}
	c.profiles[domain] = p
	return p
}
