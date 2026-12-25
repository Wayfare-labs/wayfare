package server

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// fetchJSONSource returns the shared request helper and the constants it
// reads, so these assertions cannot be satisfied by an unrelated timeout
// elsewhere in the page.
func fetchJSONSource(t *testing.T, page string) string {
	t.Helper()
	from := strings.Index(page, "const FETCH_TIMEOUT_MS")
	to := strings.Index(page, "// wakeRetryable decides")
	if from < 0 || to < 0 || to <= from {
		t.Fatal("fetchJSON is not between FETCH_TIMEOUT_MS and wakeRetryable")
	}
	return page[from:to]
}

func fetchTimeoutConstant(t *testing.T, page, name string) int {
	t.Helper()
	m := regexp.MustCompile(regexp.QuoteMeta(name) + ` = ([0-9]+);`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("app.js does not declare %s as a millisecond literal", name)
	}
	ms, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("parsing %s: %v", name, err)
	}
	return ms
}

// TestUIFetchHasOneTimedPath guards #1096. The point is not merely that a
// timeout exists somewhere: every request must go through the one helper that
// installs it, including the boot paths that fetchWithWake retries.
func TestUIFetchHasOneTimedPath(t *testing.T) {
	page := uiSource(t)
	helper := fetchJSONSource(t, page)

	for _, want := range []string{
		"async function fetchJSON(url, ms = FETCH_TIMEOUT_MS",
		"const timeoutSignal = AbortSignal.timeout(timeoutMs);",
		"response = await fetch(url, { signal: fetchSignal });",
		"function combinedAbortSignal(timeoutSignal, externalSignal)",
		"err.code = 'client_timeout';",
		"err.timeout = true;",
		"if (timedOut(e)) throw fetchTimeoutError(timeoutMs);",
	} {
		if !strings.Contains(helper, want) {
			t.Errorf("fetchJSON is missing %q; a stalled response could bypass the timeout", want)
		}
	}

	if got := strings.Count(page, "await fetch("); got != 1 {
		t.Errorf("the UI contains %d direct await fetch( calls, want exactly one inside fetchJSON", got)
	}

	for _, want := range []string{
		"await fetchJSON('/api/thresholds')",
		"await fetchJSON(corridorStreamURL(to, sizes), LIVE_MEASUREMENT_TIMEOUT_MS, { signal: controller.signal, stream: true })",
		"return fetchJSON(url, LIVE_MEASUREMENT_TIMEOUT_MS, { signal });",
		"fetchCorridorJSON(corridorQuery(to, sizes, true), controller.signal)",
		"await fetchJSON('/api/market-structure')",
		"fetchJSON('/healthz')",
		"fetchJSON('/api/chain-heads')",
		"fetchJSON(corridorQuery(code, parseSizesInput('')))",
		"await fetchJSON(trendURL)",
		"await fetchJSON(url, FETCH_TIMEOUT_MS, { raw: true })",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("request path does not use the timed helper: %q", want)
		}
	}
}

// TestUIFetchTimeoutsKeepServerBudget guards the two timeout values. The
// ordinary client timeout must stay inside the QA settle window so a hung
// response becomes an error quickly; the live timeout must stay above the
// server's advertised measurement ceiling so the client does not preempt it.
func TestUIFetchTimeoutsKeepServerBudget(t *testing.T) {
	page := uiSource(t)

	defaultMs := fetchTimeoutConstant(t, page, "FETCH_TIMEOUT_MS")
	if defaultMs <= 0 || defaultMs >= 15000 {
		t.Errorf("FETCH_TIMEOUT_MS = %dms, want a positive timeout under the 15s QA settle window", defaultMs)
	}

	liveMs := fetchTimeoutConstant(t, page, "LIVE_MEASUREMENT_TIMEOUT_MS")
	if liveMs < 90000 {
		t.Errorf("LIVE_MEASUREMENT_TIMEOUT_MS = %dms, want at least the server's 90s measurement ceiling", liveMs)
	}
}

// TestUIWakeRetryDoesNotRetryTimeouts guards the interaction between #880 and
// #1096. A cold instance may be retried on the bounded wake schedule, but a
// request that has already waited for the client timeout must fail at once;
// retrying it would multiply the timeout by the retry schedule.
func TestUIWakeRetryDoesNotRetryTimeouts(t *testing.T) {
	helper := wakeHelperSource(t, uiSource(t))

	timeoutAt := strings.Index(helper, "if (e && e.timeout) {")
	retrySleepAt := strings.Index(helper, "await sleep(wait);")
	if timeoutAt < 0 {
		t.Fatal("fetchWithWake does not special-case a client timeout")
	}
	if retrySleepAt >= 0 && timeoutAt > retrySleepAt {
		t.Error("fetchWithWake can sleep and retry after a timeout; the timeout must short-circuit the wake schedule")
	}
	for _, want := range []string{
		"response = await fetchJSON(url, FETCH_TIMEOUT_MS, { raw: true });",
		"narrate('');",
		"throw e;",
	} {
		if !strings.Contains(helper, want) {
			t.Errorf("fetchWithWake timeout path is missing %q", want)
		}
	}
}

// TestUIFetchFailuresReachErrorSurfaces pins the timeout mapping at the
// surfaces a hung request can strand: the corridor list replaces the loading
// panel with the existing error panel, while the other views report through
// the existing banner. The browser harness proves the rendered state; this
// source contract proves the paths are wired when the timeout fires.
func TestUIFetchFailuresReachErrorSurfaces(t *testing.T) {
	page := uiSource(t)

	if !strings.Contains(page, "setOut(errorPanel('Could not load corridors', e));") {
		t.Error("loadAssets does not replace the loading panel with errorPanel on failure")
	}
	for _, want := range []string{
		"showErrorBanner(`Could not measure: ${esc(e.message)}`, e.code);",
		"showErrorBanner(`Could not load market structure: ${esc(e.message)}`);",
		"showErrorBanner(`Could not load history: ${esc(e.message)}`);",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("fetch failure surface is missing %q", want)
		}
	}
}
