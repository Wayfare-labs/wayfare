package server

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// These tests guard issue #880: the free instance sleeps after fifteen minutes
// and takes about a minute to wake (docs/cold-start-reliability.md, QA
// artifact 258), so most first visits used to land on an error state for a
// condition that resolves itself.
//
// Issue #880 asks for the retry policy to be unit-tested with the node --test
// setup from #643 "if it has landed, otherwise as a source test". #643 has not
// landed — the repository has no node --test runner and no package.json
// outside docs/qa/browser, which is the Playwright harness — so these are
// source tests, in the same shape as the other UI contracts here. They cannot
// prove a retry happens in a browser; docs/qa/README.md is the harness for
// that. They pin the policy, and above all they pin what must never be
// retried, which is the half that a later edit could get expensively wrong.

// wakeHelperSource returns fetchWithWake and the two constants it reads, and
// nothing else, so the assertions below cannot be satisfied by an unrelated
// fetch elsewhere in the page.
func wakeHelperSource(t *testing.T, page string) string {
	t.Helper()
	from := strings.Index(page, "const WAKE_BACKOFF_MS")
	to := strings.Index(page, "let assetData = null;")
	if from < 0 || to < 0 || to <= from {
		t.Fatal("the cold-start retry helper is no longer between WAKE_BACKOFF_MS " +
			"and the asset cache")
	}
	return page[from:to]
}

// TestWakeRetryIsBounded is the schedule. An unbounded retry is worse than the
// error it replaces: the reader is given no state at all and no way to tell a
// cold start from a dead instance.
func TestWakeRetryIsBounded(t *testing.T) {
	helper := wakeHelperSource(t, uiSource(t))

	if !strings.Contains(helper, "const WAKE_BACKOFF_MS = [2000, 4000, 8000, 16000, 30000];") {
		t.Error("the backoff schedule is not the bounded ladder #880 specifies")
	}

	// The loop has to stop. An attempt ceiling derived from the schedule is
	// what makes the total bounded by construction rather than by review.
	for _, want := range []string{
		"const attempts = WAKE_BACKOFF_MS.length + 1;",
		"if (attempt >= attempts) {",
		"throw failure",
	} {
		if !strings.Contains(helper, want) {
			t.Errorf("the retry loop is missing %q; it would not terminate on its own", want)
		}
	}

	// The waits sum to 60s, so the ceiling the issue names (~90s) holds with
	// the requests themselves counted. Read off the declaration rather than
	// restated here, so the two cannot drift.
	m := regexp.MustCompile(`WAKE_BACKOFF_MS = \[([0-9, ]+)\]`).FindStringSubmatch(helper)
	if m == nil {
		t.Fatal("the backoff schedule is not a literal array; its total cannot be read")
	}
	total := 0
	for _, f := range strings.Split(m[1], ",") {
		ms, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil {
			t.Fatalf("backoff step %q is not a number: %v", f, err)
		}
		total += ms
	}
	if total > 90000 {
		t.Errorf("the backoff schedule waits %dms in total, over the ~90s ceiling #880 sets", total)
	}
	if total < 30000 {
		t.Errorf("the backoff schedule waits only %dms in total; a wake takes about a minute", total)
	}
}

// TestWakeRetryOnlyOnProxyFailure is the positive half of the policy: a
// network error, and the three statuses the platform proxy returns while the
// container is not yet listening.
func TestWakeRetryOnlyOnProxyFailure(t *testing.T) {
	helper := wakeHelperSource(t, uiSource(t))

	if !strings.Contains(helper, "const WAKE_RETRY_STATUS = [502, 503, 504];") {
		t.Error("the retryable statuses are not the 502/503/504 set #880 specifies")
	}
	// A network error reaches the catch, not the status check, so it has to be
	// retried from there or it is not retried at all.
	if !strings.Contains(helper, "failure = e;") {
		t.Error("a network error is not carried into the retry loop; a refused " +
			"connection to a waking instance would fail on the first attempt")
	}
}

// TestWakeRetryNeverRetriesAnAPIError is the negative test, and the one that
// matters most.
//
// Wayfare returns 503 itself when an upstream it depends on is unreachable.
// That is a measurement result carrying a Wayfare error `code`, not a cold
// start, and retrying it would hide a real outage behind a minute and a half
// of "still waking up" and then report it late. A 4xx is the request being
// wrong, and retrying it is wrong six times instead of once.
func TestWakeRetryNeverRetriesAnAPIError(t *testing.T) {
	helper := wakeHelperSource(t, uiSource(t))

	// The status set is the gate, so anything outside it — every 4xx included
	// — returns on the first attempt without the body being touched.
	if !strings.Contains(helper, "if (!WAKE_RETRY_STATUS.includes(response.status)) {") {
		t.Error("the helper does not return non-retryable statuses immediately; a " +
			"4xx could be retried")
	}
	// And within the set, a Wayfare error body is Wayfare answering.
	for _, want := range []string{
		"function wakeRetryable(status, body)",
		"parsed.code",
		"return !(parsed && typeof parsed === 'object' && parsed.code);",
	} {
		if !strings.Contains(helper, want) {
			t.Errorf("the helper is missing %q; a Wayfare error carrying a code "+
				"would be retried as though it were a cold start", want)
		}
	}
	// A body that is not JSON at all is the proxy, and is retried: the
	// fallback must not invert the rule it is the default for.
	if !strings.Contains(helper, "return true; // not JSON at all: the proxy, not us") {
		t.Error("a non-JSON proxy body is not treated as retryable")
	}
}

// TestWakeRetryNeverTouchesALiveMeasurement is the invariant this page cannot
// break. Each size in a live run is its own round trip to Horizon, so a silent
// second attempt would re-measure the market at a different moment and hand
// the reader two readings merged into one.
func TestWakeRetryNeverTouchesALiveMeasurement(t *testing.T) {
	page := uiSource(t)
	helper := wakeHelperSource(t, page)

	// The guard is in the helper, not at the call sites, so a later caller
	// cannot opt into it by accident.
	for _, want := range []string{
		"if (String(url).includes('live=1')) {",
		"fetchWithWake must not be used for a live measurement",
	} {
		if !strings.Contains(helper, want) {
			t.Errorf("the helper is missing %q; a live measurement could be retried", want)
		}
	}

	// The live path never goes through fetchWithWake: the stream (#639) goes
	// through fetchJSON with the cancel signal and the live timeout (#1096),
	// and the JSON fallback whose URL carries live=1 reads through
	// fetchCorridorJSON, which is the same timed helper with the same signal.
	for _, want := range []string{
		"await fetchJSON(corridorStreamURL(to, sizes), LIVE_MEASUREMENT_TIMEOUT_MS, { signal: controller.signal, stream: true })",
		"fetchCorridorJSON(corridorQuery(to, sizes, true), controller.signal)",
		"return fetchJSON(url, LIVE_MEASUREMENT_TIMEOUT_MS, { signal });",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the live measurement no longer uses the timed, non-retrying path (%q missing); "+
				"if it was routed through fetchWithWake, a live reading could be retried", want)
		}
	}
}

// TestWakeRetryIsUsedByTheBootRequests pins the three endpoints #880 names,
// and only those three.
func TestWakeRetryIsUsedByTheBootRequests(t *testing.T) {
	page := uiSource(t)

	for _, want := range []string{
		"fetchWithWake('/api/assets', 'the corridor list')",
		"fetchWithWake('/api/chain-heads', 'the chain heads', { quiet: true })",
		"fetchWithWake(corridorQuery(to, sizes), 'the corridor')",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the boot path does not use the retry helper for %q", want)
		}
	}

	// boot() starts the chain-head request without awaiting it, so it retries
	// alongside the request the reader is waiting on. Two writers on one live
	// region would interleave, which is why that one is quiet.
	if !strings.Contains(page, "const narrate = (text) => { if (!quiet) wakeProgress(text); };") {
		t.Error("the unawaited boot request is not silenced; its retry messages " +
			"would interleave with the one the reader is waiting for")
	}
}

// TestWakeRetryTellsTheReader is the third acceptance criterion: the reader
// sees the retry rather than an apparently frozen page.
func TestWakeRetryTellsTheReader(t *testing.T) {
	page := uiSource(t)
	helper := wakeHelperSource(t, page)

	for _, want := range []string{
		"attempt ${attempt} of ${attempts}", // attempt N
		"${elapsed}s elapsed",               // and how long it has been
		"Math.round((Date.now() - started) / 1000)",
	} {
		if !strings.Contains(helper, want) {
			t.Errorf("the retry does not report %q in #status", want)
		}
	}

	// It has to be announced, not only drawn, which is why it writes to the
	// element the page already marks as a live region.
	if !strings.Contains(helper, "$('status')") {
		t.Error("the retry progress is not written to the page's live region")
	}
	if !strings.Contains(page, `<span id="status" class="sub" role="status">`) {
		t.Error(`#status is not role="status"; the retry would not be announced`)
	}

	// And the existing error state is still what the reader ends on, so a
	// failure after the retries reads the same as a failure without them.
	if !strings.Contains(page, "If the instance is still waking up, wait a moment and") {
		t.Error("the final failure no longer shows the existing corridor error state")
	}
	if !strings.Contains(page, "Could not load corridors") {
		t.Error("the final failure no longer shows the existing selector error state")
	}
}
