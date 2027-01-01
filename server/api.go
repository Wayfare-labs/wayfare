package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/buildinfo"
	"github.com/Wayfare-labs/wayfare/checks"
	"github.com/Wayfare-labs/wayfare/failover"
	"github.com/Wayfare-labs/wayfare/metrics"
	"github.com/Wayfare-labs/wayfare/refrate"
	"github.com/Wayfare-labs/wayfare/route"
	"github.com/Wayfare-labs/wayfare/runstore"
	"github.com/Wayfare-labs/wayfare/transport"
)

// Server serves the monitor API and its UI.
type Server struct {
	Engine *route.Engine

	// streamSem bounds concurrent live measurement streams (#639); built on
	// first use so a Server literal needs no constructor.
	streamOnce sync.Once
	streamSem  chan struct{}

	// Store is the measurement history. Optional: with none, a failed live
	// measurement is an error, exactly as it was before history existed.
	Store runstore.Store

	// Budget is the shared outbound Horizon quota, reported by /healthz. It is
	// the same instance the DEX client spends from, so the numbers answer "is
	// this process rationing itself" rather than describing a second limiter
	// nothing uses. Nil means unlimited.
	Budget *transport.Budget

	// Checks runs counterparty checks alongside a measurement. Nil disables
	// them, and the response then carries no findings block at all — absent
	// and empty must not look the same, since one means "not checked" and
	// the other means "checked, nothing found".
	Checks *checks.Runner

	// History-first serves the most recent stored run instead of measuring,
	// unless the caller asks for a live reading with ?live=1.
	//
	// This is for deployments that cannot hold a request open long enough to
	// price a twelve-rung ladder — a serverless function, typically. The
	// honesty properties are unchanged either way: a stored reading is
	// labelled live:false and carries its age, and with no stored run the
	// request answers 404 no_history rather than inventing one or silently
	// becoming the measurement this mode exists to avoid. What changes is
	// only which is tried first.
	HistoryFirst bool

	// Timeout bounds a single corridor measurement. One Horizon call per
	// rung — twelve with route.DefaultSizes, with the thin-liquidity warning
	// derived from those rungs — so the count scales with route.DefaultSizes;
	// this is still generous by HTTP standards. It is the ceiling: the budget
	// a request actually gets is derived from its rung count (see budgetFor)
	// and never exceeds this.
	Timeout time.Duration

	// Limiter bounds what each client can cost the service (issue #320). A
	// live measurement is twelve Horizon round trips, more with sizes=, and
	// the free deployment has no platform rate limiting in front of it. Nil
	// disables limiting, which keeps the zero-value Server's behaviour
	// unchanged; wayfared installs one by default and -rate-limit=0 removes
	// it. Tests that hammer one endpoint build their own Server or call
	// NewRateLimiter with a disabled configuration.
	Limiter *RateLimiter

	// Metrics receives the counters served at /metrics (issue #705): how each
	// live measurement attempt ended, and how long it took. Nil makes every
	// observation a no-op — the collector's methods are nil-safe — so a Server
	// built without one behaves exactly as it did before the field existed,
	// and /metrics answers with declared families and nothing observed.
	//
	// The server owns only the live-request series. Upstream exchanges are
	// counted by the instrumented clients in cmd/wayfared, because that is
	// where every request — sweep or live — is visible with its status
	// intact; see metrics.Transport.
	Metrics *metrics.Collector

	// Verification is what the process proved about the history it serves,
	// before it started listening. It is the input to `/readyz` and to
	// nothing else: `/healthz` reports liveness and freshness, which stay
	// true of a process serving a chain that failed verification — and a
	// probe that reads liveness should not be told the process is down
	// because the data is not one this project will stand behind (issue
	// #704).
	//
	// Nil means no verdict was recorded, which is reported as its own state
	// rather than folded into "verified": the claim `/readyz` makes needs a
	// source, and an absent one cannot supply it. wayfared always records a
	// verdict, because opening the store is what produces it; the nil case
	// is a Server assembled by something else.
	Verification *Verification

	// PublicURL is the absolute, path-less origin this instance is reachable
	// at (for example https://wayfare.example), set by wayfared -public-url.
	// Atom feed links and Open Graph URLs use it. Empty falls back to the
	// scheme and host of the request.
	PublicURL string

	// now is the clock the handlers stamp a "generated at" field with. It is
	// swapped in tests, which pin it so the timestamp can be frozen in a
	// golden file; nil means time.Now, and production never sets it.
	now func() time.Time
}

// pkgLogger is the package-level logger for request and upstream logging.
// Set via SetLogger; nil means slog.Default().
var pkgLogger *slog.Logger

// SetLogger configures the package-level logger for the server package.
func SetLogger(l *slog.Logger) { pkgLogger = l }

func log() *slog.Logger {
	if pkgLogger != nil {
		return pkgLogger
	}
	return slog.Default()
}

func (s *Server) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return 90 * time.Second
}

// clock returns the current time in UTC. It reads the swappable now field so
// a test can pin the clock; production leaves that nil and gets time.Now.
func (s *Server) clock() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// Live-measurement budget: a fixed allowance for the reference rate and
// checks, plus a per-rung allowance for the Horizon round trips. The twelve
// default rungs come to 82s, inside the 90s default ceiling.
const (
	budgetBase    = 10 * time.Second
	budgetPerRung = 6 * time.Second
)

// budgetFor derives the time a live measurement of n rungs may take, capped
// at the server's Timeout, so adding rungs adds time instead of timing out a
// valid request by construction.
func (s *Server) budgetFor(n int) time.Duration {
	if n <= 0 {
		n = len(route.DefaultSizes)
	}
	b := budgetBase + time.Duration(n)*budgetPerRung
	if ceiling := s.timeout(); b > ceiling {
		return ceiling
	}
	return b
}

// Handler returns the routed handler for the whole service.
//
// The limiter wraps every route, including /healthz: a deployment probe and
// a browser page load are both requests a client chose to make, and the
// free instance's cost is upstream calls plus CPU regardless of path.
// withGzip serves compressed responses when accepted (issue #610), skipping
// tiny bodies. Request IDs stay outermost so every response, including CORS
// preflight and rate-limit rejection, carries one. CORS also stays outside
// the compressed and limited handlers so its policy remains readable.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// v1 API routes
	mux.HandleFunc("/api/v1/corridor", s.handleCorridor)
	mux.HandleFunc("/api/v1/corridor/stream", s.handleCorridorStream)
	mux.HandleFunc("/api/v1/corridor/trend", s.handleTrend)
	mux.HandleFunc("/api/v1/corridor/image", s.handleCorridorImage)
	mux.HandleFunc("/api/v1/chain-heads", s.handleChainHeads)
	mux.HandleFunc("/api/v1/assets", s.handleAssets)
	mux.HandleFunc("/api/v1/market-structure", s.handleMarketStructure)
	mux.HandleFunc("/api/v1/thresholds", s.handleThresholds)

	// Deprecated unversioned aliases with deprecation headers
	mux.HandleFunc("/api/corridor", s.handleDeprecatedAlias("/api/v1/corridor", s.handleCorridor))
	mux.HandleFunc("/api/corridor/stream", s.handleDeprecatedAlias("/api/v1/corridor/stream", s.handleCorridorStream))
	mux.HandleFunc("/api/corridor/trend", s.handleDeprecatedAlias("/api/v1/corridor/trend", s.handleTrend))
	mux.HandleFunc("/api/corridor/image", s.handleDeprecatedAlias("/api/v1/corridor/image", s.handleCorridorImage))
	mux.HandleFunc("/api/chain-heads", s.handleDeprecatedAlias("/api/v1/chain-heads", s.handleChainHeads))
	mux.HandleFunc("/api/assets", s.handleDeprecatedAlias("/api/v1/assets", s.handleAssets))
	mux.HandleFunc("/api/market-structure", s.handleDeprecatedAlias("/api/v1/market-structure", s.handleMarketStructure))
	mux.HandleFunc("/api/thresholds", s.handleDeprecatedAlias("/api/v1/thresholds", s.handleThresholds))

	// The page's og:image. One renderer serves it and /api/v1/corridor/image
	// (#894), so the two can never disagree on colours or on the error shape.
	mux.HandleFunc("/og/corridor.svg", s.handleCorridorImage)
	mux.HandleFunc("/badge/", s.handleBadge)
	mux.HandleFunc("/feed.atom", s.handleFeed)
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.HandleFunc("/readyz", s.handleReady)
	mux.Handle("/", s.uiHandler())
	observeBudget(s.Metrics, s.Budget)
	return withRequestID(withCORS(withGzip(s.limit(mux))))
}

func (s *Server) handleDeprecatedAlias(target string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Sunset", "Sat, 31 Dec 2028 23:59:59 GMT")
		w.Header().Set("Link", fmt.Sprintf("<%s>; rel=\"successor-version\"", target))
		next(w, r)
	}
}

// limit applies the configured rate limiter, or passes through unchanged
// when none is set. The nil case is the zero-value Server: every existing
// constructor that does not mention limiting keeps its old behaviour.
//
// The limiter reports its own rejections, and the collector a process has is
// the server's, so the two are joined here rather than at every call site: an
// operator watching wayfare_rate_limit_rejections_total cannot tell "the limit
// is never hit" from "nobody wired the counter", and the second one is silent.
// A limiter that was given its own collector keeps it.
func (s *Server) limit(next http.Handler) http.Handler {
	if s.Limiter == nil {
		return next
	}
	if s.Limiter.Metrics == nil {
		s.Limiter.Metrics = s.Metrics
	}
	return s.Limiter.middleware(next)
}

// withCORS makes the API callable from any origin, and records the policy
// rather than leaving it implicit (backlog #38 / issue #139).
//
// The decision is Access-Control-Allow-Origin: * because there is nothing
// here to protect: the API is public, keyless and read-only, and the
// corridor figures it serves are data this project exists to publish. A
// wildcard origin is only unsafe when a response can carry credentials,
// and this surface carries none — there is deliberately no
// Access-Control-Allow-Credentials header, so a browser cannot attach
// cookies or stored auth to a cross-origin request even if one existed.
// If the API ever grows a write path or credentials, this middleware is
// the single place that policy must change.
//
// Preflight (OPTIONS) is answered here so a client that adds custom
// headers can still call the API; the methods list is exactly what the
// mux supports.
//
// Access-Control-Expose-Headers names the response headers a browser may
// read. ETag is listed because the conditional-request contract (issue #613)
// is useless to a browser consumer otherwise. X-Request-Id is listed so a
// browser can correlate a failed fetch with the server log.
func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Expose-Headers", "ETag, X-Request-Id")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Accept, If-None-Match, Content-Type, X-Request-Id")
			w.Header().Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handlers -------------------------------------------------------------------

// corridorRequest is one validated corridor measurement request: the assets,
// the reference pair they are scored against, the sizes and the optional
// adaptive rule. The JSON endpoint and the streaming endpoint (#639) both
// build it with parseCorridorRequest, so they accept and refuse exactly the
// same requests with the same error codes.
type corridorRequest struct {
	from, to          string
	send, recv        asset.Asset
	pegBase, pegQuote string
	sizes             []decimal.Decimal
	adaptive          *route.AdaptiveRule
	onRung            func(index int, rung route.Rung)
}

// pair is the reference pair, "USD/NGN" for example.
func (q corridorRequest) pair() string { return q.pegBase + "/" + q.pegQuote }

// rungCount is how many rungs the request asks for.
func (q corridorRequest) rungCount() int {
	if len(q.sizes) == 0 {
		return len(route.DefaultSizes)
	}
	return len(q.sizes)
}

// parseCorridorRequest validates the query against the allowed parameter
// names and writes the error response itself when it is invalid; ok is false
// then and the caller returns.
func (s *Server) parseCorridorRequest(w http.ResponseWriter, r *http.Request, allowed ...string) (corridorRequest, bool) {
	if err := checkParams(r, allowed...); err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidQuery, err.Error())
		return corridorRequest{}, false
	}

	from := param(r, "from", "USDC")
	to := param(r, "to", "NGNC")

	sendAsset, ok := asset.Lookup(from)
	if !ok {
		writeError(w, r, http.StatusBadRequest, codeUnknownSendAsset, fmt.Sprintf(
			"unknown send asset %q; verified assets are %s",
			from, strings.Join(asset.KnownCodes(), ", ")))
		return corridorRequest{}, false
	}
	recvAsset, ok := asset.Lookup(to)
	if !ok {
		writeError(w, r, http.StatusBadRequest, codeUnknownReceiveAsset, fmt.Sprintf(
			"unknown receive asset %q; verified assets are %s",
			to, strings.Join(asset.KnownCodes(), ", ")))
		return corridorRequest{}, false
	}

	pegBase, pegQuote, ok := corridorReferencePair(sendAsset, recvAsset)
	if !ok {
		writeError(w, r, http.StatusBadRequest, codeNoFiatPeg, fmt.Sprintf(
			"no verified fiat peg for %s, so there is no independent rate to score it against",
			recvAsset.Code))
		return corridorRequest{}, false
	}

	sizes, err := parseSizes(r.URL.Query().Get("sizes"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidSizes, err.Error())
		return corridorRequest{}, false
	}

	// Adaptive sampling is opt-in and uses the documented default rule. The
	// extra rungs are capped in route and share this request's measurement
	// budget: the X-Measurement-Budget header still describes the requested
	// ladder, and adaptive work is abandoned rather than extending it.
	var adaptive *route.AdaptiveRule
	if r.URL.Query().Get("adaptive") != "" {
		rule := route.DefaultAdaptiveRule()
		adaptive = &rule
	}

	return corridorRequest{
		from: from, to: to, send: sendAsset, recv: recvAsset,
		pegBase: pegBase, pegQuote: pegQuote, sizes: sizes, adaptive: adaptive,
	}, true
}

func (s *Server) handleCorridor(w http.ResponseWriter, r *http.Request) {
	started := time.Now()

	if !requireGetOrHead(w, r) {
		return
	}
	req, ok := s.parseCorridorRequest(w, r, "from", "to", "sizes", "live", "adaptive", "pretty")
	if !ok {
		return
	}
	from, to := req.from, req.to
	sendAsset, recvAsset := req.send, req.recv
	pegBase, pegQuote := req.pegBase, req.pegQuote
	// History-first: answer from the chain unless a live reading was asked
	// for. The stored document is the same shape, so a client needs no
	// special casing — see staleJSON.
	if s.HistoryFirst && r.URL.Query().Get("live") == "" {
		rec, found, err := s.latestRun(r.Context(), sendAsset.Code, recvAsset.Code)
		pair := pegBase + "/" + pegQuote
		switch {
		case err == nil && found:
			stale := staleJSON(rec, pair, time.Now().UTC())
			// The record is the response's validator: a client holding
			// this record can be answered 304 rather than sent the same
			// body again. See writeHistoryJSON.
			writeHistoryJSON(w, r, rec, stale)
			requestLog(r.Context()).Info("corridor measured",
				"method", r.Method,
				"path", r.URL.Path,
				"from", from,
				"to", to,
				"sizes", r.URL.Query().Get("sizes"),
				"live", false,
				"integrity", stale.Integrity,
				"duration", time.Since(started).Round(time.Millisecond).String())
			return
		case err == nil && !found && s.Store != nil:
			// A history-first instance with no run for this corridor. This is
			// neither an outage nor a finding about the market: nothing has
			// been swept yet, so there is nothing to report. Say exactly
			// that, and name how to ask for a reading that does not exist
			// (live=1) instead of spending a live measurement on a request
			// the deployment mode says should be served from history.
			writeError(w, r, http.StatusNotFound, codeNoHistory, fmt.Sprintf(
				"no stored measurement for corridor %s on this history-first instance; request with live=1 to measure it now",
				runstore.CorridorKey(sendAsset.Code, recvAsset.Code)))
			return
		}
		// The store could not be read, or none is configured. Neither is a
		// statement that history is absent, so measure as an instance without
		// history does.
	}

	rungs := req.rungCount()
	budget := s.budgetFor(rungs)
	w.Header().Set("X-Measurement-Budget", budget.String())
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()

	res, err := s.measureLadder(ctx, req)
	if err != nil {
		// A live measurement failed. If history exists, serve the most
		// recent stored run with an explicit stale envelope; if it does
		// not, error. Nothing is ever synthesised to fill the gap — this
		// is the one place a continuous monitor can quietly betray the
		// project, by returning a plausible number instead of admitting
		// it does not currently know.
		if rec, stale, ok := s.staleFor(ctx, sendAsset.Code, recvAsset.Code, pegBase+"/"+pegQuote); ok {
			// The reader got a number, and it is not current. That is a
			// distinct operational outcome from a measurement that worked,
			// and the only way to see it without reading the log: the
			// response itself carries the stale envelope, the counter says
			// how often it is being needed.
			s.Metrics.LiveRequest(metrics.LiveStale, time.Since(started))
			writeHistoryJSON(w, r, rec, stale)
			requestLog(r.Context()).Info("corridor measured",
				"method", r.Method,
				"path", r.URL.Path,
				"from", from,
				"to", to,
				"sizes", r.URL.Query().Get("sizes"),
				"live", false,
				"integrity", stale.Integrity,
				"duration", time.Since(started).Round(time.Millisecond).String())
			return
		}
		status, body := liveFailure(err, res, budget, rungs)
		if status == http.StatusGatewayTimeout {
			// Recorded before the response is written so the duration is the
			// measurement's, not the write's.
			s.Metrics.LiveRequest(metrics.LiveTimeout, time.Since(started))
		} else {
			s.Metrics.LiveRequest(metrics.LiveError, time.Since(started))
		}
		writeJSON(w, r, status, body)
		return
	}

	out := s.corridorBody(ctx, req, res)

	// The attempt produced a measurement, which is the one outcome whose
	// absence is the alert. Duration includes the checks, because the reader
	// waited through both.
	s.Metrics.LiveRequest(metrics.LiveMeasured, time.Since(started))

	writeJSON(w, r, http.StatusOK, out)

	// Request log: corridor, sizes, duration, and status. Upstream attribution
	// happens inside the engine; this boundary log attributes the overall
	// measurement to the HTTP request that asked for it.
	// actualLive tracks whether this response came from a live measurement
	// rather than a stale/history response. It is set after the measurement
	// succeeds, not derived from the query parameter.
	actualLive := true
	requestLog(r.Context()).Info("corridor measured",
		"method", r.Method,
		"path", r.URL.Path,
		"from", from,
		"to", to,
		"sizes", r.URL.Query().Get("sizes"),
		"live", actualLive,
		"integrity", out.Integrity,
		"duration", time.Since(started).Round(time.Millisecond).String())
}

// measureLadder prices the request's ladder. It is the one place a live
// measurement runs, for the JSON endpoint and the stream alike.
func (s *Server) measureLadder(ctx context.Context, req corridorRequest) (*route.LadderResult, error) {
	// One Horizon per ladder (issue #701). The scope covers the measurement and
	// nothing else: a price curve compares sizes, so a rung priced by a fallback
	// host would report the two providers' differences as well as the corridor's.
	// The checks below stay outside it on purpose — they describe an anchor, not
	// a curve, and a Horizon outage is not this reader's finding to chase.
	// Which host answered is in the failover transport's log line.
	ladderCtx, _ := failover.WithPin(ctx)

	res, err := s.Engine.Ladder(ladderCtx, route.LadderRequest{
		SendAsset:      req.send,
		ReceiveAsset:   req.recv,
		Sizes:          req.sizes,
		Adaptive:       req.adaptive,
		ReferenceBase:  req.pegBase,
		ReferenceQuote: req.pegQuote,
		OnRung:         req.onRung,
	})
	// A ladder whose every rung errored is not a measurement, even though
	// Ladder itself returns no error: the figures would all be zero and the
	// body would look exactly like a corridor that priced at nothing. Treat
	// it as the failure it is.
	if err == nil && res.Failed() {
		err = fmt.Errorf("no size could be measured; every request failed to reach an upstream")
	}
	return res, err
}

// liveFailure is the status and body of a live measurement that failed with no
// stored run to fall back on. Nothing is synthesised to fill the gap.
func liveFailure(err error, res *route.LadderResult, budget time.Duration, rungs int) (int, map[string]any) {
	if errors.Is(err, context.DeadlineExceeded) {
		// The attempt ran out of the budget the rung count was given.
		completed := []string{}
		if res != nil {
			for _, d := range res.CompletedSizes() {
				completed = append(completed, d.String())
			}
		}
		return http.StatusGatewayTimeout, map[string]any{
			"error": fmt.Sprintf("measuring corridor: timed out after %s with %d of %d rungs completed",
				budget, len(completed), rungs),
			"code":            codeUpstreamTimeout,
			"budget":          budget.String(),
			"rungs_requested": rungs,
			"rungs_completed": completed,
		}
	}
	return http.StatusBadGateway, map[string]any{
		"error": "measuring corridor: " + err.Error(),
		"code":  codeMeasurementFailed,
	}
}

// corridorBody renders a measured ladder and attaches the checks. Checks and
// metrics run after the measurement and cannot alter it. route.WithFindings is
// the only composition point and branches on nothing — see the composition
// rule in docs/checks.md.
func (s *Server) corridorBody(ctx context.Context, req corridorRequest, res *route.LadderResult) route.CorridorJSON {
	out := route.ToCorridorJSON(res, req.pair())
	if s.Checks != nil {
		out = route.WithFindings(out, s.Checks.ForCorridor(ctx, checks.Corridor{
			Send:               req.send,
			Receive:            req.recv,
			Integrity:          res.Integrity.String(),
			Underlying:         underlyingPair(res),
			Reference:          res.Reference,
			Baseline:           s.issuerDriftBaseline(ctx, req.send.Code, req.recv.Code),
			FloorSize:          res.FloorSize,
			FloorEffectiveRate: res.FloorEffectiveRate,
			Rungs:              res.CorridorRungs(),
		}))
	}
	return out
}

// underlyingPair names the pair a DERIVATIVE corridor's paths traverse, when
// the ladder identified exactly one. It exists so a book metric measures the
// market that actually exists instead of reporting "no book" for a corridor
// whose liquidity sits one hop away. More than one dependency stays empty:
// there is no single pair to measure, and guessing one would attribute that
// market's spread to this corridor.
func underlyingPair(res *route.LadderResult) asset.Asset {
	if res == nil || res.Integrity != route.IntegrityDerivative || len(res.DependsOn) != 1 {
		return asset.Asset{}
	}
	return res.DependsOn[0]
}

func (s *Server) handleAssets(w http.ResponseWriter, r *http.Request) {
	if !requireGetOrHead(w, r) {
		return
	}
	if err := checkParams(r, "pretty"); err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidQuery, err.Error())
		return
	}
	// corridorState is the pricing history for a receive asset. The UI needs
	// this to build a corridor selector that reflects what has actually been
	// measured rather than what is theoretically possible.
	type corridorState struct {
		HasHistory    bool   `json:"has_history"`
		LastIntegrity string `json:"last_integrity,omitempty"`
		LastMeasured  string `json:"last_measured,omitempty"`
	}
	type entry struct {
		route.AssetJSON
		Corridor bool           `json:"can_be_destination"`
		State    *corridorState `json:"state,omitempty"`
	}

	// Build a set of corridor keys that have stored history, so we can
	// annotate each asset in O(1) per lookup. When the store is not
	// configured, historySet stays nil and state is omitted from every
	// entry — the UI renders "No measurements yet" rather than a
	// fabricated false.
	historySet, storeAvail := (map[string]bool)(nil), false
	if s.Store != nil {
		corridors, err := s.Store.Corridors(r.Context())
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, codeInternalError,
				"listing stored corridors: "+err.Error())
			return
		}
		historySet = make(map[string]bool, len(corridors))
		for _, c := range corridors {
			historySet[c] = true
		}
		storeAvail = true
	}

	out := make([]entry, 0)
	for _, code := range asset.KnownCodes() {
		a, _ := asset.Lookup(code)
		_, hasPeg := asset.FiatPeg(a)
		e := entry{AssetJSON: route.ToAssetJSON(a), Corridor: hasPeg}

		// For corridor destinations, check whether USDC → CODE has been
		// priced before. The store key uses the same CorridorKey format
		// as the monitor and the measurement workflow.
		if hasPeg && storeAvail {
			key := runstore.CorridorKey("USDC", code)
			st := &corridorState{HasHistory: historySet[key]}
			if st.HasHistory {
				rec, err := s.Store.Latest(r.Context(), key)
				if err != nil {
					writeError(w, r, http.StatusInternalServerError, codeInternalError,
						fmt.Sprintf("loading history for %s: %v", code, err))
					return
				}
				if rec != nil {
					st.LastIntegrity = rec.Integrity
					st.LastMeasured = rec.RecordedAt.UTC().Format(time.RFC3339)
				}
			}
			e.State = st
		}

		out = append(out, e)
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"assets": out})
}

// healthData reports how old the newest stored run is for every corridor with
// history, or nil when no history is configured or the store is empty.
//
// On a -history-first deployment the thing at risk is not whether the process
// is up but whether the data it serves has gone stale, so /healthz answers that
// question rather than only reporting liveness. A corridor with no stored run is
// omitted rather than reported as fresh: an unavailable age is unknown, never a
// fabricated zero or "now".
func (s *Server) healthData(ctx context.Context) map[string]healthCorridorJSON {
	if s.Store == nil {
		return nil
	}
	corridors, err := s.Store.Corridors(ctx)
	if err != nil || len(corridors) == 0 {
		return nil
	}
	now := time.Now().UTC()
	out := make(map[string]healthCorridorJSON, len(corridors))
	for _, c := range corridors {
		rec, err := s.Store.Latest(ctx, c)
		if err != nil || rec == nil {
			continue
		}
		age := now.Sub(rec.RecordedAt.UTC())
		if age < 0 {
			age = 0
		}
		out[c] = healthCorridorJSON{
			RecordedAt: rec.RecordedAt.UTC().Format(time.RFC3339),
			AgeSeconds: int64(age.Seconds()),
			AgeHuman:   humanAge(age),
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// healthCorridorJSON is one corridor's newest stored run, as reported on
// /healthz.
type healthCorridorJSON struct {
	RecordedAt string `json:"recorded_at"`
	AgeSeconds int64  `json:"age_seconds"`
	AgeHuman   string `json:"age_human"`
}

// chainHeadBudget bounds the Horizon root lookup inside /healthz. The health
// endpoint must stay cheap and fast for deployment probes, so a slow chain
// head becomes an unknown after this budget rather than a slow answer.
const chainHeadBudget = 5 * time.Second

// healthFreshnessJSON is the cross-corridor freshness block on /healthz:
// chain head, newest stored record and total record count, so a reader can
// tell how old the served data is without parsing any corridor response
// (backlog #257 / issue #311).
//
// Every field is a pointer because every field can be unknown, and unknown
// is never rendered as zero: a nil chain_head means "could not ask Horizon",
// not ledger 0; a nil newest_record_at means the store holds nothing or
// could not be read, not "now".
type healthFreshnessJSON struct {
	ChainHead      *int64  `json:"chain_head"`
	NewestRecordAt *string `json:"newest_record_at"`
	RecordCount    *int64  `json:"record_count"`
}

// chainHeadSource is the optional capability /healthz asks the configured
// pathfinder for: the current ledger sequence. It is deliberately not part of
// route.Pathfinder, whose surface is exactly the pricing contract. Keeping it
// optional means a replacement pathfinder is not required to expose Horizon's
// root endpoint for the route seam to be satisfied.
type chainHeadSource interface {
	ChainHead(ctx context.Context) (int64, error)
}

// healthFreshness assembles the freshness block. The store is small by
// construction — the run window is capped by rotation — so reading the full
// history for a count is deliberate rather than something to optimise away.
func (s *Server) healthFreshness(ctx context.Context) healthFreshnessJSON {
	f := healthFreshnessJSON{}

	if s.Engine != nil {
		if ch, ok := s.Engine.DEX.(chainHeadSource); ok {
			headCtx, cancel := context.WithTimeout(ctx, chainHeadBudget)
			defer cancel()
			if head, err := ch.ChainHead(headCtx); err == nil {
				f.ChainHead = &head
			} else {
				requestLog(ctx).Debug("healthz: chain head unavailable, reporting unknown", "error", err)
			}
		}
	}

	if s.Store != nil {
		corridors, err := s.Store.Corridors(ctx)
		if err != nil {
			requestLog(ctx).Debug("healthz: corridor listing failed, reporting unknown", "error", err)
			return f
		}
		var count int64
		var newest time.Time
		for _, c := range corridors {
			recs, err := s.Store.All(ctx, c)
			if err != nil {
				// A partial count of an unknown total would be a fabricated
				// figure; one unreadable corridor makes the whole block's
				// store-derived fields unknown.
				requestLog(ctx).Debug("healthz: corridor history unreadable, reporting unknown",
					"corridor", c, "error", err)
				return f
			}
			count += int64(len(recs))
			for _, r := range recs {
				if r.RecordedAt.After(newest) {
					newest = r.RecordedAt
				}
			}
		}
		f.RecordCount = &count
		if !newest.IsZero() {
			ts := newest.UTC().Format(time.RFC3339)
			f.NewestRecordAt = &ts
		}
	}
	return f
}

// budgetStats reports the shared Horizon budget, or nil when the client has
// none configured — absent means unlimited, and that must not look like a
// budget of zero.
func (s *Server) budgetStats() any {
	if s == nil || s.Budget == nil {
		return nil
	}
	return s.Budget.Stats()
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "only GET and HEAD are supported")
		return
	}
	if err := checkParams(r, "pretty"); err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidQuery, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"status":      "ok",
		"code_commit": buildinfo.CodeCommit(),
		"data_commit": buildinfo.DataCommit(),
		"data":        s.healthData(r.Context()),
		"freshness":   s.healthFreshness(r.Context()),
		// Outbound budget, so a slow answer can be told apart from a slow
		// upstream: "we are rationing ourselves" and "Horizon is slow" look the
		// same to a caller otherwise (issue #700).
		"budget": s.budgetStats(),
	})
}

// Verification is what the process proved about the history it serves,
// recorded by whoever opened the store before anything started listening.
//
// It describes the store as opened, not as it reads now. Verification is a
// property of the bytes loaded at startup, and re-walking every chain to
// answer a probe would make readiness cost what the published history is
// worth; whether the store still answers a read is a separate question, asked
// live on every request (issue #704).
type Verification struct {
	// ChainVerified reports that every chain the store loaded was walked at
	// open and passed. A false value is a verdict, not a missing measurement:
	// the process knows the history it is serving is not one this project
	// will stand behind, and says so on /readyz rather than serving it
	// quietly.
	ChainVerified bool

	// Note is the verdict in the caller's own words — the error that made the
	// process fall back to serving nothing, or what it checked and passed.
	// /readyz reports it verbatim so a negative answer is diagnosable from
	// outside the box.
	Note string
}

// Readiness answers, as reported by /readyz. Two states per gate because the
// gates fail for different reasons and one boolean would hide which.
const (
	statusReady    = "ready"
	statusNotReady = "not_ready"

	stateVerified   = "verified"
	stateUnverified = "unverified"
	stateUnrecorded = "unrecorded"

	stateReadable   = "readable"
	stateUnreadable = "unreadable"
	stateAbsent     = "absent"
)

// readinessJSON is the /readyz document, with the same shape whatever the
// answer.
//
// A negative readiness is not a request error, so it does not use the error
// envelope: the probe asked a valid question and received a complete answer.
// One shape also means one parser, which is the reason /healthz reports an
// unknown as a null field rather than as a different document.
type readinessJSON struct {
	Status     string          `json:"status"`
	CodeCommit string          `json:"code_commit"`
	DataCommit string          `json:"data_commit"`
	Checks     readinessChecks `json:"checks"`
}

// readinessChecks are the two gates /readyz is made of, named for the two
// conditions issue #704 lists.
type readinessChecks struct {
	Verification verificationCheck `json:"verification"`
	Store        storeCheck        `json:"store"`
}

type verificationCheck struct {
	// State is verified, unverified, or unrecorded. The third is separate
	// from the second on purpose: "the chain failed" and "nobody checked"
	// are different facts, and both refuse traffic for different reasons.
	State string `json:"state"`
	Note  string `json:"note,omitempty"`
}

type storeCheck struct {
	// State is readable, unreadable, or absent.
	State string `json:"state"`
	// Corridors is nil when the store could not be asked at all, so an
	// unreadable store never reports a count of zero as though it were a
	// measurement.
	Corridors *int   `json:"corridors"`
	Error     string `json:"error,omitempty"`
}

// readiness answers /readyz: the verdict recorded at startup, plus one cheap
// read of the store asked now.
func (s *Server) readiness(ctx context.Context) readinessJSON {
	verified := s.Verification != nil && s.Verification.ChainVerified

	state := stateUnrecorded
	note := "no store was opened, so nothing was verified"
	if s.Verification != nil {
		note = s.Verification.Note
		if verified {
			state = stateVerified
		} else {
			state = stateUnverified
		}
	}

	readable := false
	store := storeCheck{State: stateAbsent, Error: "no run store is configured"}
	if s.Store != nil {
		corridors, err := s.Store.Corridors(ctx)
		if err != nil {
			store = storeCheck{State: stateUnreadable, Error: err.Error()}
			requestLog(ctx).Debug("readyz: corridor listing failed", "error", err)
		} else {
			count := len(corridors)
			store = storeCheck{State: stateReadable, Corridors: &count}
			readable = true
		}
	}

	status := statusNotReady
	if verified && readable {
		status = statusReady
	}

	return readinessJSON{
		Status:     status,
		CodeCommit: buildinfo.CodeCommit(),
		DataCommit: buildinfo.DataCommit(),
		Checks: readinessChecks{
			Verification: verificationCheck{State: state, Note: note},
			Store:        store,
		},
	}
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "only GET and HEAD are supported")
		return
	}
	if err := checkParams(r, "pretty"); err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidQuery, err.Error())
		return
	}
	doc := s.readiness(r.Context())
	status := http.StatusOK
	if doc.Status != statusReady {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, r, status, doc)
}

// helpers --------------------------------------------------------------------

const maxSizes = 24

// stellarSizeDecimals is the most decimal places a size may carry: the Stellar
// amount precision (one stroop is 1e-7).
const stellarSizeDecimals = 7

// Machine-readable codes carried in error responses. Clients should switch on
// code, not on the human-readable message.
const (
	codeMethodNotAllowed    = "method_not_allowed"
	codeUnknownSendAsset    = "unknown_send_asset"
	codeUnknownReceiveAsset = "unknown_receive_asset"
	codeNoFiatPeg           = "no_fiat_peg"
	codeInvalidSizes        = "invalid_sizes"
	codeMeasurementFailed   = "measurement_failed"
	codeTooManyStreams      = "too_many_streams"
	codeUpstreamTimeout     = "upstream_timeout"
	codeInvalidQuery        = "invalid_query"
	codeInternalError       = "internal_error"
	codeInvalidLimit        = "invalid_limit"
	codeInvalidCursor       = "invalid_cursor"
	codeStoreRead           = "store_read_error"
	codeDivergenceHistory   = "divergence_history_error"
	codeFloorHistory        = "floor_history_error"
	codeRateLimited         = "rate_limited"
	codeNoHistory           = "no_history"
)

// checkParams rejects any query parameter outside the endpoint's allow-list.
//
// A typo like ?tp=NGNC used to be silently ignored — the request then
// measured the default corridor and answered with a confident body that was
// not what was asked for. Strict handling turns that silent wrong answer
// into an explicit error, which is the whole point of the API-surface
// hardening: a client that asks the wrong question is told so, not given a
// plausible answer to a different question.
func checkParams(r *http.Request, allowed ...string) error {
	ok := make(map[string]bool, len(allowed))
	for _, a := range allowed {
		ok[a] = true
	}
	var unknown []string
	for k := range r.URL.Query() {
		if !ok[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	quoted := make([]string, len(unknown))
	for i, k := range unknown {
		quoted[i] = fmt.Sprintf("%q", k)
	}
	if len(allowed) == 0 {
		return fmt.Errorf("unknown query parameter(s): %s; this endpoint accepts none",
			strings.Join(quoted, ", "))
	}
	return fmt.Errorf("unknown query parameter(s): %s; supported parameters are %s",
		strings.Join(quoted, ", "), strings.Join(allowed, ", "))
}

func param(r *http.Request, key, fallback string) string {
	if v := strings.TrimSpace(r.URL.Query().Get(key)); v != "" {
		return v
	}
	return fallback
}

func parseSizes(raw string) ([]decimal.Decimal, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > maxSizes {
		return nil, fmt.Errorf("too many sizes: %d requested, limit is %d", len(parts), maxSizes)
	}
	out := make([]decimal.Decimal, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return nil, fmt.Errorf("empty size in the list: remove the extra comma")
		}
		d, err := decimal.NewFromString(p)
		if err != nil {
			return nil, fmt.Errorf("bad size %q: not a number", p)
		}
		if !d.IsPositive() {
			return nil, fmt.Errorf("bad size %q: must be positive", p)
		}
		// A Stellar amount carries at most 7 decimal places (one stroop is
		// 1e-7), so a finer size cannot be a real payment.
		if !d.Equal(d.Round(stellarSizeDecimals)) {
			return nil, fmt.Errorf("bad size %q: more than %d decimal places", p, stellarSizeDecimals)
		}
		for _, prev := range out {
			if prev.Equal(d) {
				return nil, fmt.Errorf("duplicate size %q: each size may be listed once", p)
			}
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// wantsPretty reports whether the request asked for an indented JSON body
// via ?pretty=1 (or ?pretty=true, or a bare ?pretty). The default is
// compact: an indented body roughly doubles the payload for consumers that
// only parse it, so the readable form is opt-in rather than the price every
// programmatic caller pays.
//
// Presence and value are read separately because a bare ?pretty is a
// request and an absent parameter is not, and url.Values.Get collapses the
// two into the same empty string.
func wantsPretty(r *http.Request) bool {
	raw, ok := r.URL.Query()["pretty"]
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(raw[0])) {
	case "", "1", "true":
		return true
	default:
		return false
	}
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	if wantsPretty(r) {
		enc.SetIndent("", "  ")
	}
	_ = enc.Encode(body)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	writeJSON(w, r, status, map[string]string{
		"error": msg,
		"code":  code,
	})
}

// requireGetOrHead is the method check every JSON route shares. GET and HEAD
// are allowed (HEAD gets the GET status and headers with no body, which Go's
// http server enforces); anything else answers 405 with an Allow header.
// It reports whether the handler should continue.
func requireGetOrHead(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	writeError(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "only GET and HEAD are supported")
	return false
}

// staleFor returns the most recent stored run for a corridor, labelled as
// stale, or false when there is no history to serve.
//
// The returned document is deliberately the same shape as a live one, with two
// differences a client cannot miss: live is false, and stale carries the age.
// Serving a different shape would mean every consumer needed two parsers, and
// the one that forgot would be the one that rendered a six-hour-old reading as
// current.
//
// The record is returned alongside the document because the response's entity
// tag is the record's own seal hash. The validator and the body are the same
// bytes read two ways, and neither can be derived from the other.
func (s *Server) staleFor(ctx context.Context, send, recv, pair string) (*runstore.Record, route.CorridorJSON, bool) {
	rec, found, err := s.latestRun(ctx, send, recv)
	if err != nil || !found {
		return nil, route.CorridorJSON{}, false
	}
	return rec, staleJSON(rec, pair, time.Now().UTC()), true
}

// latestRun reads a corridor's most recent record and separates the three
// answers a store can give, which staleFor deliberately collapses: a reading
// to serve, no reading, and no answer.
//
// found is true only when a record exists. An unreadable store is an error
// rather than an absence — "I could not tell" is not "there is nothing" — and
// a caller that reports no history from a read failure would turn its own
// outage into a finding about the corridor.
func (s *Server) latestRun(ctx context.Context, send, recv string) (*runstore.Record, bool, error) {
	if s.Store == nil {
		return nil, false, nil
	}
	rec, err := s.Store.Latest(ctx, runstore.CorridorKey(send, recv))
	if err != nil {
		return nil, false, err
	}
	if rec == nil {
		return nil, false, nil
	}
	return rec, true, nil
}

func (s *Server) issuerDriftBaseline(ctx context.Context, send, recv string) *checks.IssuerDriftBaseline {
	if s.Store == nil {
		return nil
	}
	corridor := runstore.CorridorKey(send, recv)
	records, err := s.Store.Recent(ctx, corridor, checks.IssuerDriftBaselineLookback)
	if err != nil {
		requestLog(ctx).Warn("loading issuer drift baseline failed", "corridor", runstore.CorridorKey(send, recv), "error", err)
		return nil
	}
	for _, record := range records {
		if record == nil {
			continue
		}
		if baseline := checks.IssuerDriftBaselineFromChecksAt(record.Checks, record.Seq, record.RecordedAt); baseline != nil {
			return baseline
		}
	}
	return nil
}

// staleJSON renders a stored record in the wire shape, marked not live.
func staleJSON(rec *runstore.Record, pair string, now time.Time) route.CorridorJSON {
	age := now.Sub(rec.RecordedAt.UTC())
	if age < 0 {
		age = 0
	}
	scored := staleScored(&rec.Reference)

	// Prefer the identity recorded at measurement time; older records fall
	// back to the current registry.
	sendAsset := assetFromCode(rec.Corridor, 0)
	if rec.SendAsset != "" {
		sendAsset.Asset = rec.SendAsset
	}
	receiveAsset := assetFromCode(rec.Corridor, 1)
	if rec.ReceiveAsset != "" {
		receiveAsset.Asset = rec.ReceiveAsset
	}

	out := route.CorridorJSON{
		SendAsset:                sendAsset,
		ReceiveAsset:             receiveAsset,
		Integrity:                rec.Integrity,
		DependsOn:                []route.AssetJSON{},
		ReferenceMid:             rec.Reference.Mid,
		ReferenceSource:          rec.Reference.Source,
		ReferenceAsOf:            rec.Reference.AsOf,
		ReferencePair:            pair,
		ReferenceSecondaryMid:    rec.Reference.SecondaryMid,
		ReferenceSecondarySource: rec.Reference.SecondarySource,
		ReferenceSecondaryAsOf:   rec.Reference.SecondaryAsOf,
		ReferenceDivergencePct:   rec.Reference.DivergencePct,
		// ReferenceAgreement and Scored are recorded when the record
		// version supports it (v5+). For older records (v4 and below),
		// they are reconstructed from divergence and as-of timestamps,
		// which may differ from what was true at measurement time.
		ReferenceAgreement: func() string {
			if rec.Reference.Agreement != "" {
				return rec.Reference.Agreement
			}
			return staleAgreement(&rec.Reference)
		}(),
		Scored: scored,
		// ReferenceFetchedAt is carried from the record so a reader can tell
		// how old the benchmark was when the reading was taken — recorded
		// from the live path since Version 3, and absent on an older record
		// that predates it, which is the honest "unknown" rather than a guess.
		ReferenceFetchedAt: rec.Reference.FetchedAt,
		Finding:            rec.Finding,
		Rungs:              make([]route.RungJSON, 0, len(rec.Rungs)),
		MeasuredAt:         rec.RecordedAt.UTC().Format(time.RFC3339),

		Live: false,
		Stale: &route.StaleJSON{
			RecordedAt: rec.RecordedAt.UTC().Format(time.RFC3339),
			AgeSeconds: int64(age.Seconds()),
			AgeHuman:   humanAge(age),
		},
	}
	// The record stores no kind field; a definitional reference is
	// recognisable from its source alone, so it is recovered rather than
	// read back as an observation.
	out.ReferenceKind = route.ReferenceKindOf(rec.Reference.Source, refrate.KindOfSource(rec.Reference.Source))
	if scored {
		out.RecommendedSize = rec.RecommendedSize
		out.Floor = rec.FloorLossPct
		out.FloorSize = rec.FloorSize
		out.WorstLoss = rec.WorstLossPct
		out.WorstSize = rec.WorstSize
	}
	if !scored {
		out.Finding = storedUnscoredFinding(rec, out.SendAsset.Code+" to "+out.ReceiveAsset.Code)
	}

	if rec.IsCorrection() {
		out.Correction = &route.CorrectionJSON{
			TargetSeq:    rec.Correction.TargetSeq,
			Reason:       rec.Correction.Reason,
			IsCorrection: true,
		}
		if scored {
			out.Correction.CorrectedFloorLossPct = rec.FloorLossPct
			out.Correction.CorrectedWorstLossPct = rec.WorstLossPct
		}
	}

	// The diagnostic is served back from storage when the run carried one, so
	// a history-served DISAGREE keeps the attribution the live document had.
	// An older record predates the field and honestly carries none.
	if rec.Reference.DiagnosticSource != "" || rec.Reference.DiagnosticReason != "" {
		out.ReferenceDiagnostic = &route.ReferenceDiagnosticJSON{
			Source:             rec.Reference.DiagnosticSource,
			Mid:                rec.Reference.DiagnosticMid,
			AsOf:               rec.Reference.DiagnosticAsOf,
			Outlier:            rec.Reference.DiagnosticOutlier,
			OutlierDistancePct: rec.Reference.DiagnosticOutlierDistancePct,
			OtherDistancePct:   rec.Reference.DiagnosticOtherDistancePct,
			Reason:             rec.Reference.DiagnosticReason,
		}
	}

	// DependsOn entries are stored as codes alone, but an asset code
	// identifies nothing — the issuer is the identity — so each is resolved
	// back through the verified registry to carry the same identity the
	// live document did. See assetFromStoredCode.
	for _, code := range rec.DependsOn {
		out.DependsOn = append(out.DependsOn, assetFromStoredCode(code))
	}
	if rec.DependencyChain != nil {
		out.DependencyChain = rec.DependencyChain
	}
	// The ledger range is served back as recorded; a record written before
	// Version 6 has none and honestly serves none.
	if lr := rec.LedgerRange; lr != nil {
		out.LedgerRange = &route.LedgerRangeJSON{First: lr.First, Last: lr.Last, Span: lr.Last - lr.First}
	}
	for _, r := range rec.Rungs {
		rj := route.RungJSON{
			SendAmount: r.SendAmount,
			Priced:     r.Priced,
			Integrity:  r.Integrity,
			Notes:      []string{},
			Ledger:     r.Ledger,
		}
		if r.Priced {
			rj.Quote = &route.QuoteJSON{
				// Hardcoded for the same reason Source is: runstore.Rung
				// carries no kind of its own, and every record in the store
				// today was priced on-chain. See route.QuoteJSON.Kind.
				Kind:          string(route.KindDEX),
				Description:   r.Path,
				Source:        "stellar-dex",
				ReceiveAmount: r.ReceiveAmount,
				EffectiveRate: r.EffectiveRate,
				Verdict:       "UNKNOWN",
				Warnings:      []string{},
			}
			if scored {
				rj.Quote.LossPct = r.LossPct
				rj.Quote.Verdict = r.Verdict
			}
		}
		out.Rungs = append(out.Rungs, rj)
	}

	// A stored run's recommendation is carried exactly as recorded — null
	// stays null. Promoting a stored quote here would recreate, on the
	// stale path, the recommendation the monitor refused to make live.
	if scored && rec.Recommended != nil {
		out.Recommended = &route.QuoteJSON{
			Kind:          string(route.KindDEX),
			Description:   rec.Recommended.Path,
			Source:        "stellar-dex",
			ReceiveAmount: rec.Recommended.ReceiveAmount,
			EffectiveRate: rec.Recommended.EffectiveRate,
			LossPct:       rec.Recommended.LossPct,
			Verdict:       rec.Recommended.Verdict,
			Warnings:      []string{},
		}
	}

	// Findings are served back from storage, so a history-served corridor
	// shows the same counterparty facts the live one did. Absent when the
	// record carried none — a Version 1 record, or a live measurement taken
	// without a checks runner — which is the honest "not checked".
	if f := storedFindingsJSON(rec); f != nil {
		out.Findings = f
	}
	return out
}

// staleScored reconstructs the wire's scored bool from a stored record.
//
// New records capture whether verdicts were derived in ScoredAgainst. Older
// monitor records also set that field for MALFUNCTION references, so the
// runstore reference helper additionally reconstructs that known-invalid band
// from its persisted divergence.
func staleScored(ref *runstore.Reference) bool {
	return ref.Scorable()
}

func storedUnscoredFinding(rec *runstore.Record, corridor string) string {
	if staleScored(&rec.Reference) ||
		!strings.Contains(rec.Finding, "Every size tested is graded Unusable") {
		return rec.Finding
	}
	finding := fmt.Sprintf(
		"No verdict or recommendation was derived for %s. The recorded ladder tested %d sizes; "+
			"integrity is %s. Reference cross-check: %s.",
		corridor, len(rec.Rungs), rec.Integrity, staleAgreement(&rec.Reference))
	if len(rec.DependsOn) > 0 {
		finding += " Depends on " + strings.Join(rec.DependsOn, " and ") + "."
	}
	return finding
}

// staleAgreement reconstructs the wire's reference_agreement from a stored
// record the way refrate.reconcile originally classified it, rather than
// dropping it.
//
// The record's reference block is the state reconcile produced, persisted:
//   - No secondary implies only one provider answered: SINGLE.
//   - Otherwise the recorded DivergencePct and as-of moments reproduce the
//     band reconcile assigned at measurement time: beyond the malfunction
//     threshold is MALFUNCTION, as-of moments far apart in time is STALE, and
//     below the agree ceiling is AGREE, with DISAGREE between the two. This
//     is the same classification order refrate.reconcile used, so a corridor
//     whose providers agreed does not read back as scored:false, and one that
//     malformed reads back as MALFUNCTION rather than as a plausible band.
//   - Where the stored record genuinely cannot answer — a divergence that was
//     never recorded, or one that is not a number — the honest output is the
//     explicit UNKNOWN below rather than "" or a guessed band.
func staleAgreement(ref *runstore.Reference) string {
	if ref.SecondaryMid == "" && ref.SecondarySource == "" {
		// Only one provider answered: uncorroborated by construction.
		return refrate.AgreementSingle.String()
	}

	d, err := decimal.NewFromString(ref.DivergencePct)
	if err != nil {
		// Divergence was never recorded, or is not a number on this build.
		// Older records predate the cross-check, or the field is corrupted —
		// the stored record genuinely cannot answer, so an explicit UNKNOWN
		// is the honest output rather than "" or a guessed band.
		return "UNKNOWN"
	}

	// A divergence past the malfunction threshold is a broken feed, exactly
	// as reconcile judged it at measurement time.
	if d.GreaterThan(refrate.DivergenceMalfunction) {
		return refrate.AgreementMalfunction.String()
	}
	// Two providers answering quotes far enough apart in time that their
	// difference measured lag rather than disagreement is STALE, again
	// reconstructed from the stored as-of moments the way reconcile did.
	// Below the malfunction threshold and not stale, the band is decided by
	// whether the recorded divergence crosses the agreement ceiling.
	if asOfGap(ref) > refrate.StaleGap {
		return refrate.AgreementStale.String()
	}
	if d.GreaterThan(refrate.DivergenceAgree) {
		return refrate.AgreementDisagree.String()
	}
	return refrate.AgreementAgree.String()
}

// asOfGap returns how far apart two providers' as-of moments were, or zero
// when either stamp is absent or unreadable. A missing stamp is treated as no
// gap (not stale): the record that lacks the times cannot claim STALE on
// reconstruction, and the bordering divergences (AGREE/DISAGREE) still answer
// faithfully from the recorded numbers alone.
func asOfGap(ref *runstore.Reference) time.Duration {
	a, errA := time.Parse(time.RFC3339, ref.AsOf)
	b, errB := time.Parse(time.RFC3339, ref.SecondaryAsOf)
	if errA != nil || errB != nil {
		return 0
	}
	gap := a.Sub(b)
	if gap < 0 {
		gap = -gap
	}
	return gap
}

// storedFindingsJSON rebuilds the wire findings block from a stored record,
// or returns nil when the record carried no checks or metrics.
//
// The record stores the per-item CheckJSON/MetricJSON arrays; the summary
// counts and worst severity that appear on a live findings block are derived
// from those and must be recomputed here so a stale response matches the live
// shape field-for-field. Absence (no stored findings at all) stays absent —
// "not checked" must not read back as "checked, nothing found".
func storedFindingsJSON(rec *runstore.Record) *checks.FindingsJSON {
	if len(rec.Checks) == 0 && len(rec.Metrics) == 0 {
		return nil
	}
	f := &checks.FindingsJSON{
		Checks:  rec.Checks,
		Metrics: rec.Metrics,
	}
	worstRank, haveWorst := -1, false
	for _, c := range rec.Checks {
		switch {
		case !c.Determined:
			f.Undetermined++
		case c.Passed:
			f.Passed++
		default:
			f.Failed++
		}
		if c.Determined && !c.Passed {
			if rank := severityRank(c.Severity); !haveWorst || rank > worstRank {
				worstRank, haveWorst = rank, true
			}
		}
	}
	if haveWorst {
		f.WorstSeverity = severityName(worstRank)
	}
	return f
}

// severityRank maps a severity string to its ordering, lowest first.
// Unknown severities sort below everything and never become WorstSeverity
// unless nothing higher is present.
func severityRank(s string) int {
	switch s {
	case "critical":
		return 4
	case "warning":
		return 3
	case "notice":
		return 2
	case "info":
		return 1
	default:
		return -1
	}
}

func severityName(rank int) string {
	switch rank {
	case 4:
		return "critical"
	case 3:
		return "warning"
	case 2:
		return "notice"
	case 1:
		return "info"
	default:
		return ""
	}
}

// assetFromStoredCode resolves a stored asset code to its verified wire
// identity, or reports the bare code when the registry does not know it.
//
// Backlog #8: a code identifies nothing, and the issuer is the identity, so
// a document rebuilt from storage must carry the issuer the live one did.
// Resolving through the registry is reconstruction, not synthesis: a code
// only reaches DependsOn by being a registered fiat token — classify()
// counts exactly those — so this recovers the identity that was measured.
// A code the registry does not know stays a bare code; no issuer is guessed.
func assetFromStoredCode(code string) route.AssetJSON {
	if a, ok := asset.Lookup(code); ok {
		return route.ToAssetJSON(a)
	}
	return route.AssetJSON{Code: code}
}

// assetFromCode splits a stored corridor key like "USDC-NGNC".
func assetFromCode(corridor string, idx int) route.AssetJSON {
	parts := strings.SplitN(corridor, "-", 2)
	if idx >= len(parts) {
		return route.AssetJSON{}
	}
	return assetFromStoredCode(parts[idx])
}

// humanAge renders a duration the way a reader thinks about staleness.
func humanAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// MarketStructureJSON is the wire shape for the market structure endpoint.
// It reports issuer concentrations — cases where a single issuer backs
// multiple corridor destination tokens. This is a structural fact about the
// corridor set, not a measurement, and it does not change between runs.
type MarketStructureJSON struct {
	// IssuerConcentrations maps each issuer account ID to the list of
	// corridor asset codes it issues. Only issuers with two or more
	// corridors are included.
	IssuerConcentrations map[string][]string `json:"issuer_concentrations"`

	// CorridorCount is the total number of registered corridor destinations
	// (assets with a fiat peg, excluding USDC).
	CorridorCount int `json:"corridor_count"`

	// ConcentratedCorridorCount is the number of corridors that share an
	// issuer with at least one other corridor.
	ConcentratedCorridorCount int `json:"concentrated_corridor_count"`

	// GeneratedAt is when this analysis was produced.
	GeneratedAt string `json:"generated_at"`
}

// handleMarketStructure serves the market structure analysis.
// It is a read endpoint that computes issuer concentrations from the
// verified asset registry. No store or live measurement is required.
func (s *Server) handleMarketStructure(w http.ResponseWriter, r *http.Request) {
	if !requireGetOrHead(w, r) {
		return
	}
	if err := checkParams(r, "pretty"); err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidQuery, err.Error())
		return
	}

	concentration := asset.IssuerConcentration()

	// Count total corridor destinations (assets with a peg, excluding USDC).
	corridorCount := 0
	for _, e := range asset.Registry() {
		if e.Code != "USDC" && e.Peg != "" {
			corridorCount++
		}
	}

	// Count corridors that are in a concentration.
	concentratedCount := 0
	for _, corridors := range concentration {
		concentratedCount += len(corridors)
	}

	out := MarketStructureJSON{
		IssuerConcentrations:      concentration,
		CorridorCount:             corridorCount,
		ConcentratedCorridorCount: concentratedCount,
		GeneratedAt:               s.clock().Format(time.RFC3339),
	}

	writeJSON(w, r, http.StatusOK, out)
}

// ThresholdsJSON publishes the project's code constants for divergence bands
// and verdict thresholds on the wire (issue #626). Exposing them directly from
// code constants ensures consumers do not have to hardcode them and makes any
// change detectable.
type ThresholdsJSON struct {
	VerdictThresholds    VerdictThresholdsJSON    `json:"verdict_thresholds"`
	DivergenceThresholds DivergenceThresholdsJSON `json:"divergence_thresholds"`
}

type VerdictThresholdsJSON struct {
	Good string `json:"good"`
	Fair string `json:"fair"`
	Poor string `json:"poor"`
}

type DivergenceThresholdsJSON struct {
	Agree       string `json:"agree"`
	Malfunction string `json:"malfunction"`
}

// handleThresholds serves the verdict and divergence thresholds directly from
// the constants defined in route and refrate packages.
func (s *Server) handleThresholds(w http.ResponseWriter, r *http.Request) {
	if !requireGetOrHead(w, r) {
		return
	}
	if err := checkParams(r, "pretty"); err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidQuery, err.Error())
		return
	}

	out := ThresholdsJSON{
		VerdictThresholds: VerdictThresholdsJSON{
			Good: route.ThresholdGood.String(),
			Fair: route.ThresholdFair.String(),
			Poor: route.ThresholdPoor.String(),
		},
		DivergenceThresholds: DivergenceThresholdsJSON{
			Agree:       refrate.DivergenceAgree.String(),
			Malfunction: refrate.DivergenceMalfunction.String(),
		},
	}

	writeJSON(w, r, http.StatusOK, out)
}
