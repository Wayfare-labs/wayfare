package anchor

import (
	"net/url"
	"strings"
)

// Served is how a stellar.toml arrived, as opposed to what it says.
//
// SEP-1 has rules about both. A document without the CORS header cannot be read
// by a wallet running in a browser, and one that arrived from another host after
// a redirect is not the domain's own claim. Neither is visible in the body.
type Served struct {
	// RequestedURL is the well-known URL that was asked for.
	RequestedURL string

	// FinalURL is the URL that answered. Equal to RequestedURL when there was
	// no redirect.
	FinalURL string

	// Redirects is every URL the request was redirected to, in order, ending
	// with FinalURL. Empty when there was no redirect.
	Redirects []string

	// AllowOrigin is the Access-Control-Allow-Origin header, with repeated
	// headers joined by ", ". Empty when it was not sent.
	AllowOrigin string

	// ContentType is the Content-Type header, empty when it was not sent.
	ContentType string
}

// CrossHostRedirect returns the first redirect target on a host other than the
// requested one. A chain that leaves the host and comes back still left it.
func (s Served) CrossHostRedirect() (string, bool) {
	from, err := url.Parse(s.RequestedURL)
	if err != nil {
		return "", false
	}
	for _, hop := range s.Redirects {
		if to, err := url.Parse(hop); err != nil || !sameHost(from, to) {
			return hop, true
		}
	}
	return "", false
}

// InsecureHop returns the first URL in the chain that was not HTTPS.
func (s Served) InsecureHop() (string, bool) {
	for _, hop := range append([]string{s.RequestedURL}, s.Redirects...) {
		if u, err := url.Parse(hop); err != nil || u.Scheme != "https" {
			return hop, true
		}
	}
	return "", false
}

// sameHost compares host and port, ignoring case. A non-default port is part of
// who is answering. The default ports of http and https match each other,
// because a downgrade on one host is a scheme problem and is reported as one.
func sameHost(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "80" && p != "443" {
			return p
		}
		return ""
	}
	return strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}
