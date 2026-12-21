package checks

import (
	"context"
	"strings"
	"time"
)

// TOMLServedPerSEP1 checks how an anchor serves its stellar.toml, as opposed to
// what the document says.
//
// SEP-1 requires Access-Control-Allow-Origin: * so that a wallet running in a
// browser can read the file, and requires HTTPS. A document that arrives from a
// different host after a redirect is that host's claim rather than the domain's.
// None of this is visible in the parsed document, so without this check an
// anchor that gets it wrong looks identical to one that gets it right.
//
// Costs nothing: it reads what the resolver recorded while fetching.
type TOMLServedPerSEP1 struct{}

// Describe implements Check.
func (TOMLServedPerSEP1) Describe() Descriptor {
	return Descriptor{
		ID:       "toml.served-per-sep1",
		Scope:    ScopeAnchor,
		Cost:     CostFree,
		Severity: SeverityNotice,
		Title:    "stellar.toml is served the way SEP-1 requires",
		CanDetermine: "Whether the anchor's stellar.toml was sent with " +
			"Access-Control-Allow-Origin: *, and whether the request stayed on HTTPS and on " +
			"the requested host through any redirects.",
		CannotDetermine: "Whether the document's contents are correct, whether a redirect to " +
			"another host was intended by the domain's owner, or whether other clients, " +
			"regions or later requests are served the same headers.",
	}
}

// Run implements Check.
func (c TOMLServedPerSEP1) Run(_ context.Context, s Subject) CheckResult {
	d := c.Describe()
	if s.Profile == nil {
		return Undetermined(d, s, "no stellar.toml has been resolved for this anchor, so how it is served was not observed")
	}
	served := s.Profile.Served
	if served == nil {
		return Undetermined(d, s, "the stellar.toml was not fetched over HTTP in this sweep, so how it is served was not observed")
	}

	at := s.Profile.FetchedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	ev := []Evidence{{
		Source:     served.FinalURL + " → Access-Control-Allow-Origin",
		Observed:   quoteOrAbsent(served.AllowOrigin),
		ObservedAt: at,
	}}
	if len(served.Redirects) > 0 {
		ev = append(ev, Evidence{
			Source:     served.RequestedURL + " → redirects",
			Observed:   strings.Join(served.Redirects, " → "),
			ObservedAt: at,
		})
	}

	// Every problem is named, so one sweep is enough to learn all of them.
	var problems []string
	if hop, crossed := served.CrossHostRedirect(); crossed {
		problems = append(problems, "it was redirected to another host ("+hop+"), so the document is not the domain's own claim")
	}
	if hop, insecure := served.InsecureHop(); insecure {
		problems = append(problems, "it was requested over a URL that is not HTTPS ("+hop+")")
	}
	switch strings.TrimSpace(served.AllowOrigin) {
	case "*":
	case "":
		problems = append(problems, "it carries no Access-Control-Allow-Origin header, so a browser wallet cannot read it")
	default:
		problems = append(problems, "its Access-Control-Allow-Origin is \""+served.AllowOrigin+"\" rather than \"*\"")
	}
	if len(problems) > 0 {
		return Fail(d, s, "stellar.toml is not served as SEP-1 requires: "+strings.Join(problems, "; "), ev...)
	}

	summary := "stellar.toml is served over HTTPS with Access-Control-Allow-Origin: *"
	if len(served.Redirects) > 0 {
		summary += ", after a redirect on the same host to " + served.FinalURL
	}
	return Pass(d, s, summary, ev...)
}
