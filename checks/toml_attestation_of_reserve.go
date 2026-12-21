package checks

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wayfare-labs/wayfare/anchor"
)

// AttestationOfReserve checks that an asset's [[CURRENCIES]] entry in
// stellar.toml publishes an HTTPS attestation_of_reserve URL that answers
// HTTP 200.
//
// # Why this matters
//
// SEP-1 defines attestation_of_reserve so an issuer can link readers to a
// reserve attestation page or document. Whether an issuer publishes a working
// HTTPS link is an observable counterparty fact.
//
// # What it can determine
//
// Whether the matching [[CURRENCIES]] entry declares attestation_of_reserve,
// whether that URL uses https, and whether a GET request returns HTTP 200.
//
// # What it cannot determine
//
// Anything about the content at that URL — whether it is a genuine, current,
// or independent audit, or whether reserves actually back the issued supply.
// This check deliberately never reads or judges the response body.
type AttestationOfReserve struct {
	// HTTPClient is the seam that makes this check offline-testable and
	// replayable from a snapshot. Nil uses GuardedClient.
	HTTPClient *http.Client

	// ProbeTimeout bounds this single probe so a stalled attestation host
	// cannot consume the entire sweep deadline and starve later checks.
	// Zero defaults to 5s.
	ProbeTimeout time.Duration
}

const defaultAttestationProbeTimeout = 5 * time.Second

// Describe implements Check.
func (AttestationOfReserve) Describe() Descriptor {
	return Descriptor{
		ID:       "toml.attestation-of-reserve",
		Scope:    ScopeAsset,
		Cost:     CostOneRequest,
		Severity: SeverityNotice,
		Title:    "Asset publishes a reachable HTTPS attestation_of_reserve URL",
		CanDetermine: "Whether the asset's [[CURRENCIES]] entry in stellar.toml " +
			"declares an attestation_of_reserve URL using https, and whether that " +
			"URL answers HTTP 200.",
		CannotDetermine: "Whether the linked document is a genuine, current, or " +
			"independent audit, or whether reserves actually back the issued supply. " +
			"This check observes only that the URL exists, uses https, and returns " +
			"HTTP 200; it never reads or judges the content.",
	}
}

func (c AttestationOfReserve) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	// Guarded by default: this probes a URL published by the audited party.
	return GuardedClient(15 * time.Second)
}

func (c AttestationOfReserve) probeTimeout() time.Duration {
	if c.ProbeTimeout > 0 {
		return c.ProbeTimeout
	}
	return defaultAttestationProbeTimeout
}

// httpsOnlyClient returns a shallow copy of the selected client whose
// CheckRedirect policy rejects any non-HTTPS target before the redirect
// request is sent, while preserving the base client's redirect limits.
func (c AttestationOfReserve) httpsOnlyClient() *http.Client {
	base := c.client()
	clientCopy := *base
	prevCheck := base.CheckRedirect
	clientCopy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !strings.EqualFold(req.URL.Scheme, "https") {
			return fmt.Errorf("checks: refusing redirect to non-https scheme %q", req.URL.Scheme)
		}
		if prevCheck != nil {
			return prevCheck(req, via)
		}
		if len(via) >= 5 {
			return fmt.Errorf("checks: too many redirects (%d)", len(via))
		}
		return nil
	}
	return &clientCopy
}

// Run implements Check.
func (c AttestationOfReserve) Run(ctx context.Context, s Subject) CheckResult {
	d := c.Describe()

	if s.Profile == nil {
		return Undetermined(d, s,
			"no stellar.toml has been resolved for this asset, so no attestation_of_reserve was declared to check")
	}
	if s.Asset.Code == "" {
		return Undetermined(d, s, "no asset was named in the subject")
	}

	tomlAt := s.Profile.FetchedAt
	if tomlAt.IsZero() {
		tomlAt = time.Now().UTC()
	}
	tomlURL := anchor.TOMLURL(s.Profile.Domain)

	entry, found := findCurrency(s.Profile, s.Asset.Code, s.Asset.Issuer)
	if !found {
		return Undetermined(d, s,
			"the resolved stellar.toml lists no [[CURRENCIES]] entry matching this code and issuer, "+
				"so the anchor declares nothing about it",
			Evidence{
				Source:     tomlURL,
				Observed:   "no matching [[CURRENCIES]] entry",
				ObservedAt: tomlAt,
			})
	}

	rawURL := strings.TrimSpace(entry.AttestationOfReserve)
	tomlEv := Evidence{
		Source:     tomlURL + " → [[CURRENCIES]] code=" + entry.Code + " attestation_of_reserve",
		Observed:   quoteOrAbsent(rawURL),
		ObservedAt: tomlAt,
	}

	if rawURL == "" {
		return Fail(d, s,
			"the [[CURRENCIES]] entry does not publish an attestation_of_reserve URL",
			tomlEv)
	}

	parsed, err := url.Parse(rawURL)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" {
		return Fail(d, s,
			"attestation_of_reserve must be an https URL with a host",
			tomlEv)
	}

	probeCtx, cancel := context.WithTimeout(ctx, c.probeTimeout())
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return Undetermined(d, s, "could not build the request: "+err.Error(), tomlEv)
	}

	probeAt := time.Now().UTC()
	resp, err := c.httpsOnlyClient().Do(req)
	if err != nil {
		// If the caller's own context expired or was cancelled, we stopped the
		// observation — that is undetermined, not a finding against the asset.
		if ctx.Err() != nil {
			return Undetermined(d, s,
				"attestation_of_reserve probe was stopped by caller context: "+ctx.Err().Error(),
				tomlEv)
		}
		// Otherwise the anchor published this URL and it failed to answer (or
		// tried to redirect off HTTPS / to a disallowed address).
		return Fail(d, s,
			"the declared attestation_of_reserve URL did not respond: "+err.Error(),
			tomlEv,
			Evidence{Source: parsed.String(), Observed: "request failed", ObservedAt: probeAt})
	}
	defer resp.Body.Close()

	// Belt-and-suspenders check in case a custom RoundTripper mutated the URL.
	if resp.Request != nil && resp.Request.URL != nil && !strings.EqualFold(resp.Request.URL.Scheme, "https") {
		return Fail(d, s,
			fmt.Sprintf("the declared attestation_of_reserve URL redirected to non-https scheme %q", resp.Request.URL.Scheme),
			tomlEv,
			Evidence{
				Source:     resp.Request.URL.String(),
				Observed:   fmt.Sprintf("HTTP %d via %s", resp.StatusCode, resp.Request.URL.Scheme),
				ObservedAt: probeAt,
			})
	}

	probeEv := Evidence{
		Source:     parsed.String(),
		Observed:   fmt.Sprintf("HTTP %d", resp.StatusCode),
		ObservedAt: probeAt,
	}
	if resp.StatusCode != http.StatusOK {
		return Fail(d, s,
			fmt.Sprintf("the declared attestation_of_reserve URL returned HTTP %d rather than 200", resp.StatusCode),
			tomlEv, probeEv)
	}

	return Pass(d, s,
		"the asset publishes an https attestation_of_reserve URL that answered HTTP 200",
		tomlEv, probeEv)
}
