package anchor

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// SEP-1 lets a [[CURRENCIES]] entry be nothing but a link:
//
//	[[CURRENCIES]]
//	toml="https://DOMAIN/.well-known/CURRENCY.toml"
//
// with the currency's fields in that file. Read without following the link,
// the entry is a currency with no code and no issuer, and a conformant anchor
// looks like one that does not list its own asset. That is a false statement
// about a counterparty, so links are followed, and one that cannot be followed
// is recorded rather than dropped.
//
// The links are written by the party being audited, so following them is
// bounded: HTTPS only, the anchor's own host only (including after redirects),
// the same size limit as the parent document, a fixed number of links, and a
// fixed amount of time for all of them together.

// maxCurrencyLinks bounds how many linked documents one stellar.toml can make
// this package fetch.
const maxCurrencyLinks = 50

// currencyLinkBudget bounds the time spent on all of one document's links, so
// that slow linked files cannot use up a sweep whose other checks do not need
// them.
const currencyLinkBudget = 10 * time.Second

// CurrencyLink is one [[CURRENCIES]] entry that points at a separate document.
type CurrencyLink struct {
	// Index is the entry's position in TOML.Currencies.
	Index int

	// URL is the link as published.
	URL string

	// Failure says why the document's fields are not in the entry. Empty
	// means the link was followed and its fields were merged.
	Failure string
}

// UnresolvedLink returns a failed link that could have been the entry for this
// asset, if there is one.
//
// It is the question to ask before reporting that an anchor does not list an
// asset: when it returns true, the honest answer is that nobody knows. An entry
// that states a different code or issuer inline is ruled out by what it says.
func (p Profile) UnresolvedLink(code, issuer string) (CurrencyLink, bool) {
	for _, l := range p.CurrencyLinks {
		if l.Failure == "" || l.Index < 0 || l.Index >= len(p.TOML.Currencies) {
			continue
		}
		c := p.TOML.Currencies[l.Index]
		if c.Code != "" && c.Code != code {
			continue
		}
		if c.Issuer != "" && c.Issuer != issuer {
			continue
		}
		return l, true
	}
	return CurrencyLink{}, false
}

// followCurrencyLinks fetches every linked currency document and merges its
// fields into the entry that named it, recording the outcome of each.
func (r *Resolver) followCurrencyLinks(ctx context.Context, p *Profile) {
	ctx, cancel := context.WithTimeout(ctx, currencyLinkBudget)
	defer cancel()

	for i := range p.TOML.Currencies {
		c := &p.TOML.Currencies[i]
		link := strings.TrimSpace(c.TOML)
		if link == "" {
			continue
		}
		record := CurrencyLink{Index: i, URL: link}
		if len(p.CurrencyLinks) >= maxCurrencyLinks {
			record.Failure = fmt.Sprintf("not followed: the document links more than %d currency files", maxCurrencyLinks)
		} else if err := r.followCurrencyLink(ctx, p.Domain, link, c); err != nil {
			record.Failure = err.Error()
		}
		p.CurrencyLinks = append(p.CurrencyLinks, record)
	}
}

func (r *Resolver) followCurrencyLink(ctx context.Context, domain, link string, c *Currency) error {
	parent, err := url.Parse(TOMLURL(domain))
	if err != nil {
		return fmt.Errorf("parsing the anchor's domain: %w", err)
	}
	ownHTTPS := func(u *url.URL) error {
		if u.Scheme != "https" {
			return fmt.Errorf("refused: %s is not an https URL", u)
		}
		if !sameHost(parent, u) {
			return fmt.Errorf("refused: %s is not on the anchor's own host %s", u, parent.Host)
		}
		return nil
	}

	target, err := url.Parse(link)
	if err != nil {
		return fmt.Errorf("parsing the link: %w", err)
	}
	if err := ownHTTPS(target); err != nil {
		return err
	}
	raw, _, err := r.fetch(ctx, target.String(), ownHTTPS)
	if err != nil {
		return err
	}

	var linked Currency
	if _, err := toml.Decode(string(raw), &linked); err != nil {
		return fmt.Errorf("not valid TOML: %w", err)
	}
	return c.merge(linked)
}

// merge fills the fields the entry leaves empty from its linked document.
//
// SEP-1 expects the link to be the entry's only field. When an entry states an
// identity as well and the two disagree, there is no telling which asset is
// meant, so nothing is merged.
func (c *Currency) merge(linked Currency) error {
	if c.Code != "" && linked.Code != "" && c.Code != linked.Code {
		return fmt.Errorf("the entry states code %q but the linked file states %q", c.Code, linked.Code)
	}
	if c.Issuer != "" && linked.Issuer != "" && c.Issuer != linked.Issuer {
		return fmt.Errorf("the entry states issuer %q but the linked file states %q", c.Issuer, linked.Issuer)
	}
	if c.Code == "" && linked.Code == "" {
		return fmt.Errorf("the linked file states no currency code")
	}

	for _, f := range []struct {
		entry  *string
		linked string
	}{
		{&c.Code, linked.Code},
		{&c.Issuer, linked.Issuer},
		{&c.Status, linked.Status},
		{&c.AnchorAsset, linked.AnchorAsset},
		{&c.AnchorAssetType, linked.AnchorAssetType},
		{&c.Desc, linked.Desc},
		{&c.AttestationOfReserve, linked.AttestationOfReserve},
		{&c.RedemptionInstructions, linked.RedemptionInstructions},
	} {
		if *f.entry == "" {
			*f.entry = f.linked
		}
	}
	if c.IsAssetAnchored == nil {
		c.IsAssetAnchored = linked.IsAssetAnchored
	}
	return nil
}
