package checks

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/snapshot"
)

const wellKnown = "/.well-known/stellar.toml"

func serveTOML(origins ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for _, o := range origins {
			w.Header().Add("Access-Control-Allow-Origin", o)
		}
		_, _ = io.WriteString(w, "ORG_NAME=\"x\"\n")
	}
}

func redirectTo(target string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	}
}

func TestTOMLServedPerSEP1(t *testing.T) {
	other := httptest.NewTLSServer(serveTOML("*"))
	defer other.Close()

	// A plain-HTTP listener answering for the same hostname, on its own port.
	insecure := httptest.NewServer(serveTOML("*"))
	defer insecure.Close()

	cases := []struct {
		name     string
		routes   map[string]http.HandlerFunc
		passed   bool
		contains string
		final    string // suffix of the URL the evidence must name
	}{
		{
			name:     "correct headers",
			routes:   map[string]http.HandlerFunc{wellKnown: serveTOML("*")},
			passed:   true,
			contains: "Access-Control-Allow-Origin: *",
			final:    wellKnown,
		},
		{
			name:     "missing CORS",
			routes:   map[string]http.HandlerFunc{wellKnown: serveTOML()},
			contains: "no Access-Control-Allow-Origin header",
			final:    wellKnown,
		},
		{
			name:     "CORS for one origin only",
			routes:   map[string]http.HandlerFunc{wellKnown: serveTOML("https://wallet.example")},
			contains: "https://wallet.example",
			final:    wellKnown,
		},
		{
			name:     "CORS sent twice, which browsers reject",
			routes:   map[string]http.HandlerFunc{wellKnown: serveTOML("*", "*")},
			contains: "*, *",
			final:    wellKnown,
		},
		{
			name: "same-host redirect passes and is noted",
			routes: map[string]http.HandlerFunc{
				wellKnown:     redirectTo("/moved.toml"),
				"/moved.toml": serveTOML("*"),
			},
			passed:   true,
			contains: "redirect on the same host",
			final:    "/moved.toml",
		},
		{
			name:     "cross-host redirect",
			routes:   map[string]http.HandlerFunc{wellKnown: redirectTo(other.URL + "/elsewhere.toml")},
			contains: "redirected to another host",
			final:    "/elsewhere.toml",
		},
		{
			name:     "downgrade to HTTP",
			routes:   map[string]http.HandlerFunc{wellKnown: redirectTo(insecure.URL + "/plain.toml")},
			contains: "not HTTPS",
			final:    "/plain.toml",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			for path, h := range tc.routes {
				mux.HandleFunc(path, h)
			}
			server := httptest.NewTLSServer(mux)
			defer server.Close()

			p, err := (&anchor.Resolver{HTTPClient: server.Client()}).Resolve(ctx(), strings.TrimPrefix(server.URL, "https://"))
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			r := Run(ctx(), TOMLServedPerSEP1{}, Subject{Domain: p.Domain, Profile: p})
			if !r.Determined || r.Passed != tc.passed {
				t.Fatalf("determined=%v passed=%v, want true/%v (%s%s)", r.Determined, r.Passed, tc.passed, r.Summary, r.Reason)
			}
			if !strings.Contains(r.Summary, tc.contains) {
				t.Errorf("summary %q does not mention %q", r.Summary, tc.contains)
			}
			if len(r.Evidence) == 0 || !strings.Contains(r.Evidence[0].Source, tc.final+" →") {
				t.Errorf("evidence %+v does not name the final URL …%s", r.Evidence, tc.final)
			}
			if redirected := tc.final != wellKnown; redirected != (len(r.Evidence) == 2) {
				t.Errorf("evidence %+v: the redirect chain must be recorded exactly when there is one", r.Evidence)
			}
		})
	}
}

func TestTOMLServedPerSEP1UndeterminedWhenNotFetched(t *testing.T) {
	for name, s := range map[string]Subject{
		"no profile":                    {Domain: "a.example"},
		"profile not fetched over HTTP": {Domain: "a.example", Profile: &anchor.Profile{Domain: "a.example"}},
	} {
		t.Run(name, func(t *testing.T) {
			if r := Run(ctx(), TOMLServedPerSEP1{}, s); r.Determined || r.Reason == "" {
				t.Errorf("determined=%v reason=%q, want undetermined with a reason", r.Determined, r.Reason)
			}
		})
	}
}

// TestTOMLServedPerSEP1SurvivesRecording: the scheduler measures through a
// snapshot.Recorder, whose header allowlist once applied to the live response as
// well. The result must not depend on whether recording is on.
func TestTOMLServedPerSEP1SurvivesRecording(t *testing.T) {
	server := httptest.NewTLSServer(serveTOML("*"))
	defer server.Close()

	client := &http.Client{Transport: &snapshot.Recorder{Transport: server.Client().Transport}}
	p, err := (&anchor.Resolver{HTTPClient: client}).Resolve(ctx(), strings.TrimPrefix(server.URL, "https://"))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if r := Run(ctx(), TOMLServedPerSEP1{}, Subject{Profile: p}); !r.Passed {
		t.Errorf("a correctly served document fails when recorded: %s%s", r.Summary, r.Reason)
	}
}

func TestTOMLServedPerSEP1RunsByDefault(t *testing.T) {
	for _, c := range (&Runner{}).Default() {
		if _, ok := c.(TOMLServedPerSEP1); ok {
			return
		}
	}
	t.Error("TOMLServedPerSEP1 is not in the default check set")
}

// TestUnreadCurrencyLinkIsNotReportedAsUnlisted is the checks' half of #903: an
// asset that may be described in a file nobody could read is unknown, and the
// result says which file.
func TestUnreadCurrencyLinkIsNotReportedAsUnlisted(t *testing.T) {
	const link = "https://ngnc.online/.well-known/NGNC.toml"
	const doc = "TRANSFER_SERVER=\"https://ngnc.online/sep6\"\n" +
		"TRANSFER_SERVER_SEP0024=\"https://ngnc.online/sep24\"\n" +
		"[[CURRENCIES]]\ntoml=\"" + link + "\"\n"
	const linked = "code=\"NGNC\"\nissuer=\"" + asset.NGNCIssuer + "\"\nanchor_asset=\"NGN\"\n"
	const info = `{"deposit":{"NGN":{"enabled":true}},"withdraw":{"NGN":{"enabled":true}}}`

	run := func(linkResponse recordedResponse) map[string]CheckResult {
		client := &http.Client{Transport: recordedTransport{
			"GET https://ngnc.online" + wellKnown:                          recordedResponse{body: doc},
			"GET " + link:                                                  linkResponse,
			"GET https://ngnc.online/sep6/info":                            recordedResponse{body: info},
			"GET https://ngnc.online/sep24/info":                           recordedResponse{body: info},
			"GET https://horizon.stellar.org/accounts/" + asset.NGNCIssuer: recordedResponse{body: `{"home_domain":"ngnc.online"}`},
		}}
		r := &Runner{HTTPClient: client, Checks: []Check{
			AnchorAssetISO4217{},
			SEP6InfoListsAsset{HTTPClient: client},
			SEP24InfoListsAsset{HTTPClient: client},
			HomeDomainRoundTrip{HTTPClient: client},
		}}
		out := map[string]CheckResult{}
		for _, res := range r.ForAsset(ctx(), asset.NGNC()).Checks {
			out[res.ID] = res
		}
		return out
	}

	for id, res := range run(recordedResponse{status: http.StatusNotFound}) {
		if res.Determined || !strings.Contains(res.Reason, "HTTP 404") {
			t.Errorf("%s: determined=%v reason=%q summary=%q; want undetermined naming the unread file",
				id, res.Determined, res.Reason, res.Summary)
		}
		if n := len(res.Evidence); n == 0 || !strings.Contains(res.Evidence[n-1].Source, link) {
			t.Errorf("%s: evidence %+v does not name %s", id, res.Evidence, link)
		}
	}
	// The same anchor with a readable file passes every one of them.
	for id, res := range run(recordedResponse{body: linked}) {
		if !res.Passed {
			t.Errorf("%s did not pass once the linked file was readable: %s%s", id, res.Summary, res.Reason)
		}
	}
}
