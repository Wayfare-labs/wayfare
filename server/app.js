const $ = (id) => document.getElementById(id);

// --- Script failure during boot (#878) -----------------------------------------
//
// A throw before or during boot() used to leave the loading panel on screen
// indefinitely (#832 was one): the reader saw "Loading corridors…" and the
// wake-up copy, which reads as a slow cold start. For a page that publishes
// figures, "something broke" must look different from "still waking up". So
// these listeners are registered before anything below can throw, and the
// first failure replaces the loading panel with a failure state that says
// what failed, that no figure is shown, and how to reload.
//
// After the first failure nothing else is rendered: setOut, showErrorBanner
// and announce all check scriptFailed, so a fetch that settles later cannot
// paint a partial result beneath the failure.
//
// Once boot() has settled the listeners stand down. A page that loaded and is
// showing a reading keeps it; later failures go through the error banners the
// fetch paths already raise.
let scriptFailed = false;
let bootSettled = false;

function failScript(err) {
  if (scriptFailed || bootSettled) return;
  scriptFailed = true;
  console.error('Wayfare: the page script failed during startup; no figure is shown.', err);

  const reason = err && err.message ? String(err.message) : String(err || 'unknown error');
  const title = 'The page failed to load';
  const body = `The page script stopped with an error before it finished starting (${reason}). ` +
    'No figure is shown: nothing on this page was measured or loaded. This is a fault in the page, not a slow start.';
  // The failure may fire before emptyState and announce, declared further
  // down, are initialised. Each is used when it can be and replaced with the
  // same output written directly when it cannot, so the failure state never
  // depends on the part of the script that failed.
  let panel;
  try {
    panel = emptyState({ glyph: '!', title, body });
  } catch (_) {
    panel = `<div class="empty-state"><div class="es-copy"><p class="es-title">${esc(title)}</p><p class="es-body">${esc(body)}</p></div></div>`;
  }
  const out = $('out');
  if (out) {
    // role="alert", as showErrorBanner sets it, is what announces the state
    // to assistive technology; announce() below mirrors it into the polite
    // live region where one exists.
    out.innerHTML = `<div class="panel err" data-code="script_error" role="alert">${panel}` +
      '<p><a href="" style="color:inherit">Reload the page</a></p></div>';
  }
  for (const id of ['to', 'compare-to']) {
    const select = $(id);
    if (!select) continue;
    select.innerHTML = '<option value="">Unavailable: the page failed to load</option>';
    select.disabled = true;
  }

  const spoken = `${title}. ${body} Reload the page to try again.`;
  try {
    announce(spoken, { afterFailure: true });
  } catch (_) {
    const region = $('out-status');
    if (region) region.textContent = spoken;
  }
}

window.addEventListener('error', (e) => {
  // Errors from other scripts — a browser extension, theme.js — are not this
  // page failing to start, and must not replace a page that may be working.
  if (e.filename && !/\/app\.js(\?|#|$)/.test(e.filename)) return;
  failScript(e.error || e.message);
});
window.addEventListener('unhandledrejection', (e) => failScript(e.reason));

// setOut replaces the results region. It exists for focus (issue #303):
// replacing content that holds the keyboard's focus drops focus to the
// document body, which strands a keyboard reader at the top of the page with
// no indication of where they were. So when focus was inside #out — the
// reader followed the skip link, or was working through the results — it
// lands back on the region and the next Tab continues from the new content.
// Pointer readers are untouched: their focus sits on a control outside #out,
// so the branch does not fire and nothing moves under the cursor.
function setOut(html) {
  if (scriptFailed) return;
  const out = $('out');
  const focusWasInside = out.contains(document.activeElement);
  $('print-report-button').disabled = true;
  out.innerHTML = html;
  if (focusWasInside) out.focus();
}

// formatPct rounds a loss percentage string to 2 decimal places for display.
// The server publishes full-precision decimals (per issue #83) so the verdict
// always reconciles with the published number; the UI rounds for readability.


// formatAmount groups the integer part of an exact amount string with
// locale-aware digit grouping (#634). NGN amounts run to five and six
// digits, and ungrouped digits are easy to misread by an order of
// magnitude. The decimal tail is appended exactly as the server published
// it — this helper never parses to a float and never rounds, so
// 62900.1234567 displays as 62,900.1234567 and not one digit is lost. The
// grouping separator itself comes from Intl.NumberFormat so the grouping
// follows the reader's locale, not a hard-coded comma. Anything that is
// not a plain decimal string passes through untouched: a malformed figure
// must be shown as the server sent it, never reformatted into something
// that looks valid.
const formatAmount = (s) => {
  if (typeof s !== 'string' || s === '') return s;
  const negative = s.startsWith('-');
  const body = negative ? s.slice(1) : s;
  const dot = body.indexOf('.');
  const intPart = dot === -1 ? body : body.slice(0, dot);
  const tail = dot === -1 ? '' : body.slice(dot);
  if (!/^\d+$/.test(intPart)) return s;
  let sep = ',';
  try {
    const parts = new Intl.NumberFormat().formatToParts(12345);
    const found = parts.find((p) => p.type === 'group');
    if (found) sep = found.value;
  } catch (e) {
    // Intl unavailable: the default comma grouping still satisfies the
    // readability goal, so carry on rather than dropping the format.
  }
  const grouped = intPart.replace(/\B(?=(\d{3})+(?!\d))/g, sep);
  return (negative ? '-' : '') + grouped + tail;
};

// amountCell renders an exact amount for display: the grouped figure in the
// cell, the exact server string preserved in the tooltip (and therefore
// available for copy), so grouping never costs the reader precision.
const amountCell = (s) =>
  `<span class="amount" title="${esc(String(s))}">${esc(formatAmount(s))}</span>`;

// emptyState renders a labelled absence of data (issue #300). Seven distinct
// causes route through this one component so "empty" is never ambiguous: the
// six #300 established, plus the no-history state #614 added. The
// cause is named in the title and explained in the body. It is
// deliberately neutral — an absence of data is not a verdict — so it uses the
// availability-undetermined role, never a severity colour. The glyph is
// aria-hidden because the words already say everything: it is decoration, and
// removing colour (or the glyph) leaves a fully meaningful state (WCAG SC 1.4.1).
const emptyState = ({ glyph = '—', title, body = '', structural = false }) =>
  `<div class="empty-state${structural ? ' es-structural' : ''}">
    <span class="es-glyph" aria-hidden="true">${esc(glyph)}</span>
    <div class="es-copy">
      <p class="es-title">${esc(title)}</p>
      ${body ? `<p class="es-body">${esc(body)}</p>` : ''}
    </div>
  </div>`;

// capabilityGap is the one empty state that is not an absence of *data* but an
// absence of *implementation*: a request this build cannot serve at all. It is
// kept visually distinct (its own glyph) so it is never mistaken for a corridor
// that was measured and found empty.
const capabilityGap = (what) => emptyState({
  glyph: '∅',
  title: 'Not available in this build',
  body: what,
});

const badgeClass = (i) =>
  i === 'NO-MARKET' ? 'b-nomarket' : i === 'DERIVATIVE' ? 'b-derivative' : 'b-direct';

const integrityInfo = (state, dependsOn = []) => {
  if (state === 'NO-MARKET') return {
    title: 'No market exists',
    help: 'No path exists at the tested size. This is the absence of a price — not a bad price.',
    tooltip: 'NO-MARKET means no path exists at all: there is no loss percentage to compute.'
  };
  if (state === 'DERIVATIVE') {
    const via = dependsOn.length ? dependsOn.map(a => a.code || a).join(' and ') : 'another fiat token';
    return {
      title: 'Depends on an upstream corridor',
      help: `Every path routes through ${via}; there is no independent market.`,
      dependency: `depends on ${via}`,
      tooltip: `DERIVATIVE means every available path traverses another fiat-pegged token, so this corridor inherits its liquidity and failure modes.`
    };
  }
  return {
    title: 'Independent market found',
    help: 'At least one path reaches the destination without another fiat token in between.',
    tooltip: 'DIRECT means an independent market exists: at least one path reaches the destination without routing through another fiat token.'
  };
};

function integrityElement(state, dependsOn = '') {
  const info = integrityInfo(state, Array.isArray(dependsOn) ? dependsOn : []);
  const dependency = info.dependency ? `<p class="integrity-dependency">${esc(info.dependency)}</p>` : '';
  // The structural state badge comes first, then the explanation: the state
  // is the finding, the copy qualifies it.
  return `<div class="integrity-card">
    <span class="badge ${badgeClass(state)}" title="${esc(info.tooltip)}" aria-label="${esc(state)}: ${esc(info.tooltip)}">${esc(state)}</span>${helpLink('integrity', state)}
    <div class="integrity-copy"><p class="integrity-title">${esc(info.title)}</p><p class="integrity-help">${esc(info.help)}</p>${dependency}</div>
  </div>`;
}

// Compact form for table cells: the state badge plus a short dependency
// note, with the full explanation kept in the hover tooltip. The headline
// and trend views carry the complete card; inside a nowrap table cell the
// card's description would overflow the row.
function integrityCell(state, dependsOn = []) {
  const info = integrityInfo(state, Array.isArray(dependsOn) ? dependsOn : []);
  const tip = info.tooltip + (info.dependency ? ' — ' + info.dependency : '');
  const dependency = info.dependency
    ? `<span class="integrity-via">${esc(info.dependency)}</span>` : '';
  return `<span class="badge ${badgeClass(state)}" title="${esc(tip)}"
    aria-label="${esc(state)}: ${esc(tip)}">${esc(state)}</span>${dependency}`;
}

const verdictClass = (v) => 'v-' + String(v).toLowerCase();

// The mark beside a verdict. Colour was the only thing separating GOOD from
// POOR once the word was out of view, and a hue is exactly what a greyscale
// print, a forced-colors mode and some readers remove. The mark is that
// second channel: a shape per grade, always printed next to the word, so
// neither one has to carry the verdict alone.
//
// The four keys are the four grades the engine publishes. Nothing else gets a
// mark: an unrecognised verdict is rendered as the bare word the API sent,
// with no colour and no mark, because dressing a grade this client has never
// heard of would be inventing one.
const VERDICT_MARKS = { GOOD: '✓', FAIR: '≈', POOR: '!', UNUSABLE: '✕' };

const verdictMark = (v) => {
  const m = VERDICT_MARKS[String(v).toUpperCase()];
  // aria-hidden: the word beside it is what assistive tech should read, and
  // announcing both would say the grade twice.
  return m ? `<span class="v-mark" aria-hidden="true">${m}</span>` : '';
};

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun',
                'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

// --- Assistive technology announcements (#302) ------------------------------
// An innerHTML replacement is silent to assistive technology, so results are
// mirrored into the polite live region above: nothing is interrupted, the
// message lands after the paint, and every figure in it is one the engine
// produced — read straight off the served document, never derived here. An
// undetermined state is announced as exactly that: unknown, not failure.
const announce = (message, { afterFailure = false } = {}) => {
  if (scriptFailed && !afterFailure) return;
  const region = $('out-status');
  if (!region) return;
  // Clearing first makes an identical message re-announce.
  region.textContent = '';
  window.setTimeout(() => { region.textContent = message; }, 50);
};

// The tab title tracks what the reader is looking at (#635): the corridor
// and its verdict after a measurement, the corridor and the window's latest
// integrity in the trend view. Static fallback is the head <title>.
const setDocTitle = (corridor, state) => {
  document.title = `${corridor} — ${state} — Wayfare`;
};

// One announcement for a measurement document: the integrity state the
// engine issued, the finding in the engine's own words, then the
// recommendation or its explicit absence.
const announceResult = (d) => {
  const send = (d.send_asset && d.send_asset.code) || '';
  const recv = (d.receive_asset && d.receive_asset.code) || '';
  const corridor = [send, recv].filter(Boolean).join(' → ');
  if (d.recommended) {
    announce(`${corridor}: ${d.integrity}. ${d.finding} Recommended at ` +
      `${d.recommended_size} ${send}: ${d.recommended.loss_pct}% below mid, ` +
      `graded ${d.recommended.verdict}.`);
  } else if (d.scored) {
    announce(`${corridor}: ${d.integrity}. ${d.finding} No size tested is worth taking.`);
  } else {
    announce(`${corridor}: no verdict could be issued. ${d.finding}`);
  }
};

// Same for the trend view: the window and the latest state, read off the
// stored runs.
const announceTrend = (d) => {
  const runs = d.runs || [];
  if (runs.length === 0) {
    announce(`No stored runs for the ${d.corridor} corridor yet.`);
    return;
  }
  const latest = runs[runs.length - 1];
  let msg = `Trend for the ${d.corridor} corridor: ${runs.length} stored ` +
    `run${runs.length === 1 ? '' : 's'} from ${fmtRunTime(runs[0].recorded_at)} ` +
    `to ${fmtRunTime(latest.recorded_at)} UTC. Latest integrity ${latest.integrity}.`;
  // Movement decomposition in words (#637): both components named for the
  // most recent pair that established one, so the text alternative carries
  // the same two series the chart draws.
  const moves = d.movements || [];
  const last = moves.length ? moves[moves.length - 1] : null;
  if (last) {
    const corridor = last.corridor_pct ? `corridor moved ${last.corridor_pct}%` :
      'corridor move unknown';
    const bench = last.benchmark_pct ? `benchmark moved ${last.benchmark_pct}%` :
      'benchmark move unknown';
    msg += ` Latest pair: ${corridor}, ${bench}` +
      (last.loss_pct_change ? `, headline change ${last.loss_pct_change} percentage points.` : '.');
  }
  announce(msg);
};

let thresholdData = null;

function validThresholds(data) {
  const verdict = data && data.verdict_thresholds;
  const divergence = data && data.divergence_thresholds;
  return !!(verdict && divergence &&
    isDecimal(verdict.good) && isDecimal(verdict.fair) && isDecimal(verdict.poor) &&
    isDecimal(divergence.agree) && isDecimal(divergence.malfunction));
}

async function loadThresholds() {
  try {
    const data = await fetchJSON('/api/thresholds');
    if (!validThresholds(data)) throw new Error('invalid thresholds response');
    thresholdData = data;
  } catch (e) {
    thresholdData = null;
  }
}

// --- Asset / corridor selector -----------------------------------------------
//
// Everything the selector shows comes from GET /api/assets (issue #290): the
// set of corridors from `can_be_destination`, the send asset at the head of
// each label from the one entry that is not a destination, and the peg in the
// label from the entry itself. This file names no asset code, so a corridor
// the endpoint starts returning appears here without a UI change and one it
// stops returning disappears with it.

// The free instance sleeps after fifteen minutes and takes about a minute to
// wake (docs/cold-start-reliability.md, QA artifact 258). Most first visits
// therefore land on a cold instance, and the platform proxy answers 502 or 503
// until the container is listening. Before #880 that produced "Could not load
// corridors" and an invitation to reload by hand — an error state for a
// condition that resolves itself.
//
// WAKE_BACKOFF_MS is the schedule between attempts: six attempts, five waits,
// about 60 s of waiting and a little over 90 s in total once the requests
// themselves are counted. It is bounded on purpose. A cold start that has not
// finished inside that window is not a cold start, and the reader is better
// told so than left watching a spinner.
const WAKE_BACKOFF_MS = [2000, 4000, 8000, 16000, 30000];

// WAKE_RETRY_STATUS is the platform proxy saying the container is not up yet.
// Nothing else is retried: a 4xx is the request being wrong, and retrying it
// would be wrong six times instead of once.
const WAKE_RETRY_STATUS = [502, 503, 504];

const sleep = (ms) => new Promise(resolve => setTimeout(resolve, ms));

// fetchJSON is the one place the page sends an HTTP request. Every fetch has
// a client-side deadline (issue #1096): a stalled response must reach the
// existing error state instead of leaving the loading panel up forever.
//
// The default stays inside the QA harness's settle window. A live measurement
// is the exception: the server advertises its own X-Measurement-Budget (up to
// the default 90s ceiling) and must be allowed to be the deadline for a
// measurement, so the client only aborts a live run after that ceiling.
const FETCH_TIMEOUT_MS = 10000;
const LIVE_MEASUREMENT_TIMEOUT_MS = 120000;

function fetchTimeoutError(ms) {
  const err = new Error(`Request timed out after ${Math.round(ms / 1000)}s.`);
  err.name = 'TimeoutError';
  err.code = 'client_timeout';
  err.timeout = true;
  return err;
}

function isFetchAbort(e) {
  return !!e && (e.name === 'TimeoutError' || e.name === 'AbortError');
}

// combinedAbortSignal merges an external abort signal (for example the live
// measurement cancel control, #640) with this helper's own timeout. Whichever
// fires first aborts the request; the timeout signal is returned separately by
// fetchJSON's local timeoutSignal so a user cancel (AbortError) is not
// rewritten as a timeout and vice versa.
function combinedAbortSignal(timeoutSignal, externalSignal) {
  if (!externalSignal) return timeoutSignal;
  if (typeof AbortSignal.any === 'function') {
    return AbortSignal.any([externalSignal, timeoutSignal]);
  }
  const controller = new AbortController();
  const propagateExternal = () => controller.abort(externalSignal.reason);
  if (externalSignal.aborted) propagateExternal();
  else externalSignal.addEventListener('abort', propagateExternal, { once: true });
  const propagateTimeout = () => controller.abort(timeoutSignal.reason);
  if (timeoutSignal.aborted) propagateTimeout();
  else timeoutSignal.addEventListener('abort', propagateTimeout, { once: true });
  return controller.signal;
}

async function fetchJSON(url, ms = FETCH_TIMEOUT_MS, { raw = false, signal = null, stream = false } = {}) {
  const timeoutMs = Number.isFinite(ms) && ms > 0 ? ms : FETCH_TIMEOUT_MS;
  const timeoutSignal = AbortSignal.timeout(timeoutMs);
  const fetchSignal = combinedAbortSignal(timeoutSignal, signal);
  const timedOut = (e) => timeoutSignal.aborted || (e && e.name === 'TimeoutError');
  let response;
  try {
    response = await fetch(url, { signal: fetchSignal });
  } catch (e) {
    if (timedOut(e)) throw fetchTimeoutError(timeoutMs);
    throw e;
  }
  if (stream) return response;
  let body;
  try {
    body = await response.text();
  } catch (e) {
    if (timedOut(e)) throw fetchTimeoutError(timeoutMs);
    throw e;
  }
  if (raw) {
    return new Response(body === '' ? null : body, {
      status: response.status,
      statusText: response.statusText,
      headers: response.headers,
    });
  }
  let data = null;
  if (body !== '') {
    try {
      data = JSON.parse(body);
    } catch (e) {
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      throw new Error('The response was not valid JSON.');
    }
  }
  if (!response.ok) {
    const err = new Error((data && data.error) || `HTTP ${response.status}`);
    err.status = response.status;
    err.code = data && data.code;
    err.body = body;
    throw err;
  }
  if (data === null) throw new Error('The response was empty.');
  return data;
}

// wakeRetryable decides whether a response is the proxy stalling or Wayfare
// answering.
//
// The status alone is not enough. Wayfare returns 503 itself when an upstream
// it depends on is unreachable, and that is a measurement result, not a cold
// start — it carries a Wayfare error `code` in a JSON body and must reach the
// reader on the first attempt, with the reason the API gave. So a retryable
// status is only retried when the body is *not* a Wayfare error: a proxy 502
// is HTML or empty, never our wire shape.
function wakeRetryable(status, body) {
  if (!WAKE_RETRY_STATUS.includes(status)) return false;
  try {
    const parsed = JSON.parse(body);
    return !(parsed && typeof parsed === 'object' && parsed.code);
  } catch (e) {
    return true; // not JSON at all: the proxy, not us
  }
}

// fetchWithWake is fetch for the boot-time, history-first requests only:
// /api/assets, /api/chain-heads and /api/corridor without live=1. It retries a
// network error or a proxy 502/503/504 on the bounded schedule above and tells
// the reader what it is doing, then hands back a Response the caller reads
// exactly as it would read fetch's.
//
// A live measurement is never retried. Each size in a live run is its own
// round trip to Horizon, so a silent second attempt would re-measure the
// market at a different moment and hand the reader two readings merged into
// one — which is the opposite of what this tool is for. The guard is here
// rather than at the call sites so a later caller cannot opt into it by
// accident.
async function fetchWithWake(url, label, { quiet = false } = {}) {
  if (String(url).includes('live=1')) {
    throw new Error('fetchWithWake must not be used for a live measurement');
  }
  // boot() starts the chain-head request without awaiting it, so on a cold
  // start it is retrying at the same time as the request the reader is
  // actually waiting for. Two writers on one live region would interleave into
  // nonsense, so the unawaited one retries without narrating: its failure is
  // already silent, and the block it fills is supplementary.
  const narrate = (text) => { if (!quiet) wakeProgress(text); };
  const started = Date.now();
  const attempts = WAKE_BACKOFF_MS.length + 1;

  for (let attempt = 1; ; attempt++) {
    let response = null, failure = null;
    try {
      response = await fetchJSON(url, FETCH_TIMEOUT_MS, { raw: true });
    } catch (e) {
      failure = e; // a network error: DNS, refused, reset, offline
      if (e && e.timeout) {
        // A stalled response is not a sleeping instance: retrying it would
        // leave the reader waiting through the whole wake schedule.
        narrate('');
        throw e;
      }
    }

    if (response) {
      // The body is only read when the status is one that could be retried,
      // so the ordinary path consumes nothing and the caller's .json() still
      // works on the Response it is given.
      if (!WAKE_RETRY_STATUS.includes(response.status)) {
        if (attempt > 1) narrate('');
        return response;
      }
      const body = await response.text();
      if (!wakeRetryable(response.status, body)) {
        if (attempt > 1) narrate('');
        // Rebuilt because the body above has already been consumed, and the
        // caller is owed the response Wayfare actually sent.
        return new Response(body, {
          status: response.status,
          statusText: response.statusText,
          headers: response.headers,
        });
      }
      failure = new Error(`HTTP ${response.status}`);
    }

    if (attempt >= attempts) {
      narrate('');
      throw failure; // the existing error state takes it from here
    }

    const wait = WAKE_BACKOFF_MS[attempt - 1];
    const elapsed = Math.round((Date.now() - started) / 1000);
    narrate(`the instance looks asleep — retrying ${label} `
      + `(attempt ${attempt} of ${attempts}, ${elapsed}s elapsed), `
      + `next try in ${Math.round(wait / 1000)}s…`);
    await sleep(wait);
  }
}

// wakeProgress writes to the one live region the page already has. It is
// role="status", so the retry is announced rather than only drawn, and an
// empty string clears it without leaving an empty announcement behind.
function wakeProgress(text) {
  const el = $('status');
  if (el) el.textContent = text;
}

let assetData = null; // cached /api/assets response

// loadAssets fills the selector and resolves to whether a corridor is
// actually selectable. boot() uses that to tell "the list loaded" apart from
// "the list could not be loaded", instead of substituting a corridor the
// endpoint never confirmed.
async function loadAssets() {
  try {
    const r = await fetchWithWake('/api/assets', 'the corridor list');
    const data = await r.json();
    if (!r.ok) throw new Error(data.error || `HTTP ${r.status}`);
    assetData = data;
    buildSelector(data);
  } catch (e) {
    // No default is substituted here: the reader is told the list could not
    // be loaded rather than handed a corridor this build never verified, and
    // the reason stays available to boot() as a false return.
    const sel = $('to');
    sel.innerHTML = '<option value="" disabled selected>Could not load corridors</option>';
    setOut(errorPanel('Could not load corridors', e));
    return false;
  }
  return $('to').value !== '';
}

function buildSelector(data) {
  const sel = $('to');
  const compareSel = $('compare-to');
  const all = data.assets || [];
  const assets = all.filter(a => a.can_be_destination);
  // The send side of every label is the settlement asset: the one entry the
  // endpoint reports with can_be_destination false (server/api.go). Read from
  // the response rather than written into this file, so the label is wrong
  // only if the API is. When no such entry exists the prefix is omitted — an
  // unknown send asset is unknown, never assumed to be USDC.
  const settlement = (all.find(a => !a.can_be_destination) || {}).code || '';
  settlementCode = settlement;
  if (assets.length === 0) {
    // Nothing measurable: say so as its own state rather than leaving an empty
    // dropdown that looks like a loading bug (issue #300).
    sel.innerHTML = '<option value="" disabled selected>No corridors available</option>';
    setOut(`<div class="panel">${emptyState({
      title: 'No corridors to measure',
      body: 'This instance has verified no destination assets.',
    })}</div>`);
    return;
  }
  // Sort: corridors with history first, then alphabetically.
  assets.sort((a, b) => {
    const ah = a.state && a.state.has_history ? 0 : 1;
    const bh = b.state && b.state.has_history ? 0 : 1;
    if (ah !== bh) return ah - bh;
    return a.code.localeCompare(b.code);
  });

  const options = assets.map((a, i) => {
    // Destination from the entry's own code, the peg it reports beside it,
    // and the settlement asset found above: `USDC \u2192 NGNC (NGN)` built
    // entirely from the response. The optional bracketed note is the stored
    // integrity state the endpoint attached, not a figure this file knows.
    const dest = `${a.code}${a.peg ? ` (${a.peg})` : ''}`;
    const label = settlement ? `${settlement} \u2192 ${dest}` : dest;
    const note = a.state && a.state.has_history
      ? ` [${a.state.last_integrity}]` : '';
    return `<option value="${esc(a.code)}"${i === 0 ? ' selected' : ''}>` +
      `${esc(label)}${esc(note)}</option>`;
  }).join('');
  sel.innerHTML = options;
  compareSel.innerHTML = '<option value="" disabled>Select a different corridor</option>' + options;
  compareSel.value = assets.find(a => a.code !== sel.value)?.code || '';
  compareSel.disabled = assets.length < 2;
  $('compare').disabled = assets.length < 2;
  if (assets.length < 2) {
    compareSel.innerHTML = '<option value="">A second corridor is not available</option>';
  }

  // Show the detail line for the initially selected corridor.
  updateCorridorDetail(sel.value);
  sel.addEventListener('change', () => {
    updateCorridorDetail(sel.value);
    // A corridor change is a navigation: stop any live ladder still running
    // (#639), silently, so the browser lets go of the request rather than
    // holding the connection open for a corridor the reader has left.
    cancelActiveMeasurement('');
    // URL-first (issue #292): a corridor change is a navigation. The sizes
    // the reader typed carry over — they describe how to measure, not which
    // corridor — and the URL bar is updated through the shared path.
    navigationLive = false;
    navigateTo();
  });
}

function updateCorridorDetail(code) {
  const el = $('cs-detail');
  if (!assetData || !code) { el.innerHTML = ''; return; }
  if (typeof isExitDirection === 'function' && isExitDirection()) {
    el.innerHTML = `<span class="case">Exit leg (${esc(code)} \u2192 ${esc(settlementCode)})</span>`;
    return;
  }
  const asset = assetData.assets.find(a => a.code === code);
  if (!asset || !asset.state) { el.innerHTML = ''; return; }
  const st = asset.state;
  if (!st.has_history) {
    el.innerHTML = '<span class="case">No measurements yet</span>';
    return;
  }
  const stateClass = {
    'DIRECT': 'cs-direct', 'DERIVATIVE': 'cs-derivative', 'NO-MARKET': 'cs-nomarket',
  }[st.last_integrity] || '';
  const when = st.last_measured ? fmtISOTime(st.last_measured) : '';
  el.innerHTML = `<span class="cs-state ${stateClass}">${esc(st.last_integrity)}</span>` +
    (when ? ` <span class="case">measured ${esc(when)}</span>` : '');
}

function fmtISOTime(v) {
  const d = new Date(v);
  if (isNaN(d.getTime())) return String(v);
  const p = (n) => String(n).padStart(2, '0');
  return `${MONTHS[d.getUTCMonth()]} ${p(d.getUTCDate())} ${p(d.getUTCHours())}:${p(d.getUTCMinutes())} UTC`;
}

// --- Error presentation ------------------------------------------------------

// showErrorBanner drops an error banner at the top of #out without clearing
// what is already there (issue #293). A failed live measurement or history
// load must never leave an empty page: the reader keeps the reading that was
// on screen and their corridor and size selections stay intact, so recovery
// is a retry, not re-entering everything. Any earlier banner is removed
// first, so banners never stack when a reader retries and fails again.
//
// The banner is role="alert" (announced to assistive tech) and always
// carries the failure reason in text, never colour alone. The machine-readable
// error code is also kept on the element so the DOM distinguishes one cause
// from another without reading the English prose.
function errorBannerClass(code) {
  switch (code) {
    case 'measurement_failed':
    case 'upstream_timeout':
    case 'internal_error':
    case 'store_read_error':
    case 'divergence_history_error':
      return 'err';
    case 'unknown_send_asset':
    case 'unknown_receive_asset':
    case 'no_fiat_peg':
    case 'invalid_query':
    case 'invalid_sizes':
    case 'invalid_limit':
    case 'invalid_cursor':
    case 'method_not_allowed':
    case 'rate_limited':
      return 'warn';
    default:
      return 'err';
  }
}

function showErrorBanner(message, code = '') {
  if (scriptFailed) return;
  const out = $('out');
  const prior = out.querySelector('.panel[data-code]');
  if (prior) prior.remove();
  const bannerClass = errorBannerClass(code);
  out.insertAdjacentHTML('afterbegin',
    `<div class="panel ${bannerClass}" data-code="${esc(code)}" role="alert">${message}</div>`);
}

// The sizes control lets the reader choose the send amounts a live ladder
// prices (issue #291). The engine owns the semantics: parseSizes on the
// server accepts at most 24 positive decimal amounts, sorts them ascending,
// and falls back to DefaultSizes when the parameter is absent — the control
// only decides which of those requests to send. Whatever the API answers
// with is what is rendered: rungs the engine could not price stay unpriced,
// and nothing here fabricates or reorders a figure (docs/ladder-sizes.md
// documents the default set).

function saveCorridorReading(code, data) {
  const recordedAt = readingRecordedAt(data);
  if (!validCorridorReading(data, code) || !validTimestamp(recordedAt)) return;
  try {
    localStorage.setItem(corridorCacheKey(code), JSON.stringify({
      version: 1,
      corridor: code,
      fetched_at: new Date().toISOString(),
      recorded_at: recordedAt,
      reading: data,
    }));
  } catch (e) {
    // A full or unavailable store must not prevent the reading from rendering.
  }
}

function readCorridorReading(code) {
  try {
    const raw = localStorage.getItem(corridorCacheKey(code));
    if (!raw) return null;
    const cached = JSON.parse(raw);
    if (cached?.version !== 1 || cached.corridor !== code ||
      !validTimestamp(cached.fetched_at) || !validTimestamp(cached.recorded_at) ||
        !validCorridorReading(cached.reading, code) ||
        readingRecordedAt(cached.reading) !== cached.recorded_at) return null;
    return cached;
  } catch (e) {
    return null;
  }
}


// formatLocalDateTime formats a timestamp in the reader's local timezone.
function formatLocalDateTime(isoString) {
  try {
    const d = new Date(isoString);
    if (isNaN(d.getTime())) return isoString;
    return new Intl.DateTimeFormat(undefined, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      timeZoneName: 'short'
    }).format(d);
  } catch (e) {
    return isoString;
  }
}

// formatRelativeAge calculates the relative age in the reader's timezone/locale
// using Intl.RelativeTimeFormat, falling back to formatReadingAge.
function formatRelativeAge(isoString) {
  try {
    const ms = Date.now() - Date.parse(isoString);
    if (isNaN(ms)) return formatReadingAge(isoString);
    const seconds = Math.max(0, Math.floor(ms / 1000));
    if (seconds < 60) return 'just now';
    if (typeof Intl !== 'undefined' && Intl.RelativeTimeFormat) {
      const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' });
      if (seconds < 3600) return rtf.format(-Math.floor(seconds / 60), 'minute');
      if (seconds < 86400) return rtf.format(-Math.floor(seconds / 3600), 'hour');
      if (seconds < 30 * 86400) return rtf.format(-Math.floor(seconds / 86400), 'day');
      if (seconds < 365 * 86400) return rtf.format(-Math.floor(seconds / (30 * 86400)), 'month');
      return rtf.format(-Math.floor(seconds / (365 * 86400)), 'year');
    }
    return formatReadingAge(isoString);
  } catch (e) {
    return formatReadingAge(isoString);
  }
}

// observationAge renders when a counterparty fact was observed, as a relative
// age with the exact local time on hover (issue #647). A check result is a
// fact observed at a time, and an old observation means less than a fresh
// one, so the age is shown rather than left for the reader to work out. A
// missing or zero timestamp (Go's zero time encodes as year 1) is reported as
// unrecorded — never as "2025 years ago", and never as fresh.
function observationAge(iso) {
  const ms = Date.parse(iso || '');
  if (isNaN(ms) || new Date(ms).getUTCFullYear() < 2000) {
    return '<span class="f-age">time not recorded</span>';
  }
  return `<time class="f-age" datetime="${esc(iso)}" title="${esc(formatLocalDateTime(iso))}">${esc(formatRelativeAge(iso))}</time>`;
}


let corridorRequest = 0;
let navigationLive = false;
let settlementCode = '';
let compareFetching = false;


function isExitDirection() {
  return Boolean($('direction') && $('direction').value === 'exit' && settlementCode);
}

function currentCorridorLeg() {
  const token = $('to').value;
  if (!token) return { from: '', to: '', cacheKey: '', isExit: false };
  if (isExitDirection()) {
    return {
      from: token,
      to: settlementCode,
      cacheKey: `${token}\u2192${settlementCode}`,
      isExit: true,
    };
  }
  return { from: '', to: token, cacheKey: token, isExit: false };
}

function refreshDirectionLabels() {
  const sel = $('to');
  if (!sel || !assetData || !Array.isArray(assetData.assets)) return;
  const exit = isExitDirection();
  const byCode = new Map(assetData.assets.map(a => [a.code, a]));
  for (const opt of Array.from(sel.options)) {
    const a = byCode.get(opt.value);
    if (!a) continue;
    const dest = `${a.code}${a.peg ? ` (${a.peg})` : ''}`;
    if (exit) {
      opt.textContent = settlementCode ? `${dest} \u2192 ${settlementCode}` : dest;
    } else {
      const label = settlementCode ? `${settlementCode} \u2192 ${dest}` : dest;
      const note = a.state && a.state.has_history ? ` [${a.state.last_integrity}]` : '';
      opt.textContent = `${label}${note}`;
    }
  }
}

// readURLState restores only a corridor the loaded asset list actually offers.
// A stale or hand-edited ?to= never silently selects an unverified asset.
function readURLState() {
  const params = new URLSearchParams(location.search);
  const to = params.get('to');
  const from = params.get('from');
  if (from && settlementCode && to === settlementCode) {
    const fromAvailable = Array.from($('to').options).some(option => option.value === from && from);
    if (!fromAvailable) return null;
    if ($('direction')) $('direction').value = 'exit';
    refreshDirectionLabels();
    const sizes = params.get('sizes') || '';
    $('to').value = from;
    updateCorridorDetail(from);
    $('sizes').value = sizes;
    navigationLive = params.get('live') === '1';
    return { from, to: settlementCode, sizes, live: navigationLive };
  }
  const available = Array.from($('to').options).some(option => option.value === to && to);
  if (!available) return null;
  if ($('direction')) $('direction').value = 'entry';
  refreshDirectionLabels();
  const sizes = params.get('sizes') || '';
  $('to').value = to;
  updateCorridorDetail(to);
  $('sizes').value = sizes;
  navigationLive = params.get('live') === '1';
  return { to, sizes, live: navigationLive };
}

// writeURLState keeps measurement state shareable without adding browser
// history entries for every selector or size change.
function writeURLState({ to, from = '', sizes = '', live = false }) {
  const url = new URL(location.href);
  const q = url.searchParams;
  q.delete('from');
  q.delete('to');
  q.delete('sizes');
  q.delete('live');
  if (from) q.set('from', from);
  if (to) q.set('to', to);
  if (sizes && sizes !== DEFAULT_SIZES_STR) q.set('sizes', sizes);
  if (live) q.set('live', '1');
  navigationLive = live;
  const query = q.toString();
  history.replaceState(null, '', `${url.pathname}${query ? `?${query}` : ''}${url.hash}`);
}

// readSizes returns the trimmed input, or '' when it is empty. The UI mirrors
// the server's validation for immediate feedback; the server remains the
// authoritative boundary for every request.
function readSizes() {
  return $('sizes').value.trim();
}


// sizesValidation reports why the current input cannot be sent, or '' when it
// can. Kept as a small adapter for existing validation consumers.
function sizesValidation(raw) {
  const parsed = parseSizesInput(raw);
  return parsed.ok ? '' : parsed.error;
}

// --- Measurement -------------------------------------------------------------

// A live ladder is a dozen round trips to Horizon and can take 30-90 seconds.
// The JSON corridor endpoint blocks for all of it, so the UI reads the
// streaming variant: /api/corridor/stream sends a `rung` event as each size
// resolves, a `final` event whose payload is the body the JSON endpoint would
// have returned, and a `done` event (#639). The stream is read with fetch(),
// not EventSource, so one AbortController aborts it - which is what the cancel
// control is specified as (#640), and what lets a corridor change stop a
// ladder the reader has left.
let activeMeasurement = null;

// cancelActiveMeasurement aborts whatever measurement is in flight, if any,
// and restores the idle controls. When message is non-empty it is shown in the
// status line: a reader who pressed Cancel should see that it was their
// action, not a failure. A silent cancel (message '') is used when a new
// measurement or a navigation has already superseded this one. Safe to call
// when nothing is running.
function cancelActiveMeasurement(message) {
  if (!activeMeasurement) return;
  const { controller } = activeMeasurement;
  activeMeasurement = null;
  controller.abort();
  setMeasuring(false);
  if (message) $('status').textContent = message;
}

// streamError turns a non-2xx corridor response into the Error measure()
// handles. A refused stream (an unknown asset, bad sizes, too many streams)
// carries the same JSON error body the JSON endpoint sends before the stream
// begins, so the API's own code and message survive.
async function streamError(r) {
  const data = await r.json().catch(() => ({}));
  return Object.assign(new Error(data.error || `HTTP ${r.status}`), { code: data.code });
}

// readCorridorStream consumes the SSE body and resolves with the `final`
// event's payload. onProgress is called with (priced, total) as rungs arrive.
// An `error` event is thrown; a stream that ends without a `final` is a
// failure, never silently treated as empty.
async function readCorridorStream(r, onProgress) {
  const reader = r.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  let final = null;
  let priced = 0;
  let total = 0;
  let failed = null;

  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });
    const parsed = parseSSE(buffer);
    buffer = parsed.rest;
    for (const ev of parsed.events) {
      if (ev.name === 'start') {
        total = ev.data.total_rungs || 0;
        if (onProgress) onProgress(0, total);
      } else if (ev.name === 'rung') {
        priced += 1;
        if (onProgress) onProgress(priced, ev.data.total || total);
      } else if (ev.name === 'final') {
        final = ev.data;
      } else if (ev.name === 'error') {
        failed = ev.data;
      }
    }
  }

  if (failed) throw Object.assign(new Error(failed.error || 'measurement failed'), { code: failed.code });
  if (final === null) throw new Error('The measurement stream ended without a result.');
  return final;
}

// fetchCorridorJSON is the non-streaming path, used only when the response
// carries no readable stream. It goes through fetchJSON with the live
// measurement timeout and the caller's abort signal, so a cancel still stops
// it and a stalled response still reaches the measurement error state (#1096).
async function fetchCorridorJSON(url, signal) {
  return fetchJSON(url, LIVE_MEASUREMENT_TIMEOUT_MS, { signal });
}

// setMeasuring toggles the in-flight controls: the measure button is disabled,
// the cancel button appears, and the status line explains why this takes time.
function setMeasuring(on) {
  const run = $('run');
  const cancel = $('cancel-measure');
  if (run) run.disabled = on;
  if (cancel) cancel.hidden = !on;
  $('status').textContent = on
    ? 'measuring live — each size is its own round trip to Horizon, so more sizes take longer…'
    : '';
}

async function measure() {
  const to = $('to').value;
  if (!to) {
    // No corridor selected is its own empty state — distinct from a corridor
    // that was measured and returned nothing (issue #300).
    setOut(`<div class="panel">${emptyState({
      title: 'No corridor selected',
      body: 'Choose a destination asset above, then measure it.',
    })}</div>`);
    return;
  }
  const sizesRaw = readSizes();
  const sizes = parseSizesInput(sizesRaw);
  const sizesInput = $('sizes');
  if (!sizes.ok) {
    sizesInput.setAttribute('aria-invalid', 'true');
    $('status').textContent = sizes.error;
    return;
  }
  sizesInput.removeAttribute('aria-invalid');
  const leg = currentCorridorLeg();
  lastRequestedSizes = sizes.norm === DEFAULT_SIZES_STR ? '' : sizes.norm;
  // A new measurement supersedes any in flight: abort it (silently) first so
  // two ladders never run at once against Horizon.
  cancelActiveMeasurement('');
  const requestId = ++corridorRequest;
  const controller = new AbortController();
  activeMeasurement = { controller };
  setMeasuring(true);
  try {
    const onProgress = (priced, total) => {
      if (requestId !== corridorRequest || $('to').value !== to) return;
      $('status').textContent = total
        ? `measuring live - ${priced} of ${total} sizes priced.`
        : 'measuring live.';
    };
    // Prefer the streaming endpoint so progress shows as rungs resolve (#639).
    // The fetch still carries the live-measurement timeout (#1096) alongside
    // the cancel controller's signal.
    const r = await fetchJSON(corridorStreamURL(to, sizes), LIVE_MEASUREMENT_TIMEOUT_MS, { signal: controller.signal, stream: true });
    if (!r.ok) throw await streamError(r);
    const ctype = r.headers.get('Content-Type') || '';
    const data = ctype.startsWith('text/event-stream') && r.body && r.body.getReader
      ? await readCorridorStream(r, onProgress)
      // No streaming body (an old browser, or a proxy that stripped it): fall
      // back to the plain JSON endpoint so the measurement still happens.
      : await fetchCorridorJSON(corridorQuery(to, sizes, true), controller.signal);
    if (!validCorridorReading(data, to)) throw new Error('The corridor response was incomplete or invalid.');
    saveCorridorReading(to, data);
    if (requestId !== corridorRequest || $('to').value !== to) return;
    if (currentCorridorLeg().isExit !== leg.isExit) return;
    render(data);
    // Reflect the exact request that produced this reading.
    if (typeof writeURLState === 'function') {
      writeURLState({ from: leg.from, to: leg.to, sizes: sizes.norm, live: true });
    }
    $('status').textContent = '';
  } catch (e) {
    // An intentional cancel is not a failure (#640): the previous state stays
    // on screen and cancelActiveMeasurement has already set the message. A
    // timeout abort arrives on the helper's own signal, with the cancel
    // controller itself un-aborted, and is a failure the banner must show.
    if (e.name === 'AbortError' && controller.signal.aborted) return;
    if (!e.timeout && (e.name === 'TimeoutError' || e.name === 'AbortError')) {
      e = fetchTimeoutError(LIVE_MEASUREMENT_TIMEOUT_MS);
    }
    if (requestId !== corridorRequest || $('to').value !== to) return;
    if (currentCorridorLeg().isExit !== leg.isExit) return;
    if (e.code === 'invalid_sizes') $('sizes').setAttribute('aria-invalid', 'true');
    const cached = readCorridorReading(to);
    if (cached) {
      render(cached.reading, {
        cached: true,
        recordedAt: cached.recorded_at,
        fetchedAt: cached.fetched_at,
      });
      showErrorBanner(`Could not measure: ${esc(e.message)}. Showing cached corridor data (${formatReadingAge(cached.recorded_at)}).`, e.code);
      announce(`Could not measure: ${e.message}. Showing cached reading from ${formatReadingAge(cached.recorded_at)}.`);
    } else {
      showErrorBanner(`Could not measure: ${esc(e.message)}`, e.code);
      announce(`Could not measure: ${e.message}`);
    }
    $('status').textContent = '';
  } finally {
    // Only the measurement that is still current may reset the controls: a
    // superseding measurement, or a cancel that already cleared it, owns the
    // UI now and must not be clobbered by this one finishing.
    if (activeMeasurement && activeMeasurement.controller === controller) {
      activeMeasurement = null;
      setMeasuring(false);
    }
  }
}

// errorPanel turns a fetch/measurement failure into the right absence. A code
// the server uses to say "this build cannot service that request at all" is a
// capability gap, not a corridor that measured empty, so it renders as one;
// everything else is a genuine unavailable-data error naming the cause.
//
// Most fetch paths show errors through showErrorBanner (which preserves the
// page, #293) rather than replacing it. The boot asset list is the exception:
// when it fails there is no reading to preserve, so its failure replaces the
// loading panel with this error panel instead of leaving "loading" on screen.
function errorPanel(prefix, e) {
  if (e.code === 'unknown_receive_asset') {
    return `<div class="panel" role="alert">${capabilityGap(
      'Wayfare measures a fixed set of verified corridors and cannot price an ' +
      'arbitrary asset. Choose a verified destination from the selector.')}</div>`;
  }
  return `<div class="panel err" role="alert">${esc(prefix)}: ${esc(e.message)}</div>`;
}

// The sizes the last live measurement asked for, '' when it used the default
// ladder. Purely a display label: the rendered figures are always the rungs
// the API actually returned, whatever was requested.
let lastRequestedSizes = '';
let currentCorridorReading = null;
let currentChainHeads = null;
let printProvenancePromise = Promise.resolve();
let printProvenanceRequest = 0;

function copyText(text, btn) {
  if (!text) return;
  const original = btn ? btn.textContent : '';
  const announceCopy = (msg) => {
    announce(msg);
    if (btn) {
      btn.textContent = 'Copied!';
      setTimeout(() => { btn.textContent = original; }, 2000);
    }
  };
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).then(() => announceCopy('Hash copied to clipboard.')).catch(() => announceCopy('Copy failed.'));
  } else {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try {
      document.execCommand('copy');
      announceCopy('Hash copied to clipboard.');
    } catch (e) {
      announceCopy('Copy failed.');
    }
    document.body.removeChild(ta);
  }
}


function downloadLadderCSV() {
  if (!currentCorridorReading || !Array.isArray(currentCorridorReading.rungs)) return;
  const d = currentCorridorReading;
  const corridor = (d.send_asset && d.receive_asset)
    ? `${d.send_asset.code}-${d.receive_asset.code}`
    : ($('to').value ? `USDC-${$('to').value}` : 'corridor');
  const headers = ['send_amount', 'receive_amount', 'effective_rate', 'loss_pct', 'verdict', 'path_count', 'path', 'integrity', 'priced', 'error'];
  const lines = [headers.join(',')];
  for (const r of d.rungs) {
    const q = r.quote || {};
    const pathCount = (typeof r.path_count === 'number' && r.path_count > 0)
      ? String(r.path_count)
      : (typeof q.path_count === 'number' && q.path_count > 0 ? String(q.path_count) : '');
    const row = [
      csvCell(r.send_amount),
      csvCell(q.receive_amount),
      csvCell(q.effective_rate),
      csvCell(q.loss_pct),
      csvCell(q.verdict),
      csvCell(pathCount),
      csvCell(q.description),
      csvCell(r.integrity),
      csvCell(r.priced),
      csvCell(r.error)
    ];
    lines.push(row.join(','));
  }
  const blob = new Blob([lines.join('\r\n')], { type: 'text/csv;charset=utf-8;' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = `${corridor.toLowerCase()}-ladder.csv`;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
  announce(`Downloaded ${corridor} ladder CSV.`);
}

function downloadLadderJSON() {
  if (!currentCorridorReading) return;
  const d = currentCorridorReading;
  const corridor = (d.send_asset && d.receive_asset)
    ? `${d.send_asset.code}-${d.receive_asset.code}`
    : ($('to').value ? `USDC-${$('to').value}` : 'corridor');
  const jsonStr = JSON.stringify(d, null, 2);
  const blob = new Blob([jsonStr], { type: 'application/json;charset=utf-8;' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = `${corridor.toLowerCase()}-ladder.json`;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
  announce(`Downloaded ${corridor} ladder JSON.`);
}

async function fetchChainHeads() {
  try {
    const r = await fetchWithWake('/api/chain-heads', 'the chain heads', { quiet: true });
    if (!r.ok) return null;
    const data = await r.json();
    currentChainHeads = data.heads || [];
    return currentChainHeads;
  } catch (e) {
    return null;
  }
}

function renderChainHeadBlock(d) {
  const corridor = (d.send_asset && d.receive_asset)
    ? `${d.send_asset.code}-${d.receive_asset.code}`
    : ($('to').value ? `USDC-${$('to').value}` : '');
  let head = null;
  if (currentChainHeads && corridor) {
    head = currentChainHeads.find(h => h.corridor === corridor);
  }
  if (!head || !head.hash) {
    return `<div class="chain-head-block" aria-label="Chain head verification">
      <span class="m-state">UNDETERMINED</span>
      <span class="sub">Chain head unknown for this corridor.</span>
      <a href="docs/verify-store.md" target="_blank" rel="noopener">How to verify</a>
    </div>`;
  }
  const fullHash = head.hash;
  const shortHash = fullHash.length > 23 ? fullHash.slice(0, 20) + '…' : fullHash;
  return `<div class="chain-head-block" aria-label="Chain head verification">
    <span>Chain head:</span>
    <code class="chain-head-hash" title="${esc(fullHash)}">${esc(shortHash)}</code>
    <button type="button" class="btn-copy" data-action="copy-hash" data-hash="${esc(fullHash)}">Copy hash</button>
    <a href="docs/verify-store.md" target="_blank" rel="noopener">How to verify</a>
  </div>`;
}

function renderMarketStructure(d) {
  const parts = [];
  const corridorCount = typeof d.corridor_count === 'number'
    ? String(d.corridor_count)
    : '<span class="m-state">UNDETERMINED</span>';
  const concentratedCount = typeof d.concentrated_corridor_count === 'number'
    ? String(d.concentrated_corridor_count)
    : '<span class="m-state">UNDETERMINED</span>';
  const generatedAt = d.generated_at ? esc(d.generated_at) : '<span class="m-state">UNDETERMINED</span>';

  parts.push(`<section class="panel" aria-label="Market structure overview">
    <h2>Market structure</h2>
    <p class="meta">Analysis of shared counterparty dependencies across corridors from the verified asset registry.</p>
    <div>
      <div><span class="sub">Corridors</span><div class="m-value">${corridorCount}</div></div>
      <div><span class="sub">Concentrated corridors</span><div class="m-value">${concentratedCount}</div></div>
      <div><span class="sub">Generated at</span><div class="m-value">${generatedAt}</div></div>
    </div>
  </section>`);

  const concentrations = d.issuer_concentrations || {};
  const issuers = Object.keys(concentrations);

  if (issuers.length === 0) {
    parts.push(`<section class="panel" aria-label="Concentrated issuers">
      <h2>Issuer concentrations</h2>
      ${emptyState({
        glyph: '∅',
        structural: true,
        title: 'No concentrated issuers',
        body: 'All registered corridors have distinct issuers. No single issuer backs multiple destinations.'
      })}
    </section>`);
  } else {
    const rows = issuers.map(issuer => {
      const corridors = concentrations[issuer] || [];
      const corridorBadges = corridors.map(c => `<code>${esc(c)}</code>`).join(' ');
      return `<tr>
        <td><code>${esc(issuer)}</code></td>
        <td class="num">${corridors.length}</td>
        <td>${corridorBadges}</td>
      </tr>`;
    }).join('');

    parts.push(`<section class="panel" aria-label="Concentrated issuers">
      <h2>Issuer concentrations</h2>
      <div class="scroll">
        <table aria-label="Issuers backing multiple corridor destinations">
          <thead><tr>
            <th scope="col">Issuer Account</th>
            <th scope="col" class="num">Corridor count</th>
            <th scope="col">Concentrated Corridors</th>
          </tr></thead>
          <tbody>${rows}</tbody>
        </table>
      </div>
    </section>`);
  }

  setOut(parts.join(''));
  announce('Market structure view loaded.');
}

async function loadMarketStructure() {
  const btn = $('market-structure');
  if (btn) btn.disabled = true;
  if ($('print-report-button')) $('print-report-button').disabled = true;
  $('status').textContent = 'loading market structure…';
  try {
    const data = await fetchJSON('/api/market-structure');
    renderMarketStructure(data);
    $('status').textContent = '';
  } catch (e) {
    showErrorBanner(`Could not load market structure: ${esc(e.message)}`);
    announce(`Could not load market structure: ${e.message}`);
    $('status').textContent = '';
  } finally {
    if (btn) btn.disabled = false;
  }
}

function render(d, options = {}) {
  currentCorridorReading = d;
  const parts = [];
  const cached = options.cached === true;
  const recordedAt = cached ? options.recordedAt : (d.stale?.recorded_at || d.measured_at);
  const fetchedAt = cached ? options.fetchedAt : '';
  const relAge = formatRelativeAge(recordedAt);
  const localTime = formatLocalDateTime(recordedAt);
  const timeDisplay = recordedAt
    ? `<time datetime="${esc(recordedAt)}" title="UTC: ${esc(recordedAt)}">${esc(localTime)} (${esc(relAge)})</time>`
    : '';
  const chainHead = (!d.live) ? renderChainHeadBlock(d) : '';
  const provenance = cached
    ? `<div class="provenance"><p><strong>CACHED READING — NOT CURRENT MARKET DATA</strong> · ${esc(ageHuman)} · recorded ${timeDisplay || esc(recordedAt)} · browser cached ${esc(fetchedAt)}</p>${chainHead}</div>`
    : d.live
    ? `<p class="provenance provenance-live"><strong>LIVE MEASUREMENT</strong> · measured ${esc(d.measured_at)}</p>`
    : `<div class="provenance"><p><strong>RECORDED — NOT CURRENT MARKET DATA</strong> · ${esc(d.stale?.age_human || 'historical reading')} (${esc(relAge)}) · recorded ${timeDisplay || esc(d.stale?.recorded_at || d.measured_at)}</p>${chainHead}</div>`;
  $('footer-provenance').textContent = cached
    ? `The reading below was originally recorded ${ageHuman} (${recordedAt}) and this browser cached it at ${fetchedAt}; it is not a live market measurement. Wayfare is non-custodial and read-only: it never holds funds, issues tokens, or moves money.`
    : d.live
    ? `Every figure below was fetched live from Horizon pathfinding and an independent rate provider at ${d.measured_at}. Nothing is cached, estimated, or interpolated. Wayfare is non-custodial and read-only: it never holds funds, issues tokens, or moves money.`
    : `The reading below was recorded ${d.stale?.age_human || 'in the past'} at ${d.stale?.recorded_at || d.measured_at}; it is not a live market measurement. Wayfare is non-custodial and read-only: it never holds funds, issues tokens, or moves money.`;

  // Headline: integrity state and the finding, before any numbers.
  const refKindBadge = d.reference_kind === 'definitional'
    ? ' <span class="ref-kind ref-kind-definitional" title="Same-peg par benchmark holds by definition; no external rate provider was consulted">definitional</span>'
    : '';
  const refKindNote = d.reference_kind === 'definitional' && d.reference_note
    ? `<p class="meta ref-note">${esc(d.reference_note)}</p>`
    : '';
  parts.push(`${provenance}<section class="panel" aria-label="Corridor integrity and verdict">
    ${integrityElement(d.integrity, d.depends_on || [])}
    <p class="finding">${esc(d.finding)}</p>
    ${d.scored ? recommendationBlock(d) : unscoredBlock(d)}
    <p class="meta">Reference ${esc(d.reference_pair)} mid
      <strong>${esc(d.reference_mid)}</strong> via ${esc(d.reference_source)}${refKindBadge} ·
      measured ${esc(d.measured_at)}</p>${refKindNote}
  </section>`);

  const priced = d.rungs.filter(r => r.priced);
  if (d.scored && priced.length) {
    // The heading names the ladder that was actually measured: the sizes
    // requested when the reader chose them, the default set otherwise
    // (dex.DefaultSizes — 0.1 through 5000, documented in
    // docs/ladder-sizes.md). The rungs below are the API's own.
    const ladderNote = lastRequestedSizes
      ? `at the sizes you asked for: ${esc(lastRequestedSizes)}`
      : 'at the default sizes (0.1 to 5000)';
    parts.push(`<div class="panel"><h2>Loss against mid, by size</h2><p class="meta">Measured ${esc(ladderNote)}.</p>${curve(priced)}</div>`);
  }

  const downloadBar = `<div class="panel-actions">
    <button id="download-csv" type="button" class="btn-download" data-action="download-csv">Download CSV</button>
    <button id="download-json" type="button" class="btn-download" data-action="download-json">Download JSON</button>
  </div>`;

  parts.push(`<div class="panel"><h2 id="measurements">Measurements</h2>${downloadBar}<div class="scroll">${table(d.rungs, d.scored)}</div></div>`);
  parts.push(`<section class="panel" aria-label="Ladder measurements"><h2>Measurements</h2>${downloadBar}<div class="scroll">${table(d.rungs, d.scored, d.depends_on || [])}</div></section>`);

  if (d.scored) parts.push(legend());

  if (d.findings) parts.push(findings(d.findings));

  parts.push(caseStudy(d));
  parts.unshift(printReport(d, { cached, fetchedAt, recordedAt }));
  setOut(parts.join(''));
  $('print-report-button').disabled = false;
  printProvenancePromise = refreshPrintProvenance(d);

  // Per-corridor tab title (#635): name the corridor and the verdict the
  // reader just received, so a tab bar of measurements stays navigable.
  const sendCode = (d.send_asset && d.send_asset.code) || '';
  const recvCode = (d.receive_asset && d.receive_asset.code) || '';
  const corridorName = [sendCode, recvCode].filter(Boolean).join(' → ') || 'Corridor';
  const verdictName = !d.scored ? `integrity ${d.integrity}`
    : d.recommended ? `recommended ${d.recommended.verdict}`
    : 'no size worth taking';
  setDocTitle(corridorName, verdictName);
}

function printReport(d, options) {
  const from = d.send_asset?.code || 'USDC';
  const to = d.receive_asset?.code || 'Unknown';
  const recordedAt = d.stale?.recorded_at || options.recordedAt || d.measured_at || 'not supplied';
  const recordedLabel = options.cached || !d.live ? 'Recorded at' : 'Measured at';
  const floor = d.scored ? (d.floor ?? d.floor_loss_pct ?? 'not supplied') : 'not scored';
  const floorSize = d.scored ? (d.floor_size || 'not supplied') : 'not scored';
  const worst = d.scored ? (d.worst_loss ?? d.worst_loss_pct ?? 'not supplied') : 'not scored';
  const worstSize = d.scored ? (d.worst_size || 'not supplied') : 'not scored';
  const dependencies = (d.depends_on || []).map(a => a.code || a).filter(Boolean).join(', ') || 'None recorded';
  const refKindSuffix = d.reference_kind === 'definitional' ? ' (definitional)' : '';
  const reference = `${d.reference_pair || 'Reference'} · ${d.reference_mid || 'not supplied'} · ${d.reference_source || 'provider not supplied'}${refKindSuffix}`;
  const secondary = d.reference_secondary_mid
    ? `<p><strong>Secondary:</strong> ${esc(d.reference_secondary_mid)} via ${esc(d.reference_secondary_source || 'provider not supplied')} · as of ${esc(d.reference_secondary_as_of || 'not supplied')}</p>`
    : '';
  const cachedAt = options.cached && options.fetchedAt
    ? `<p><strong>Browser cached at:</strong> ${esc(options.fetchedAt)}</p>` : '';

  return `<article class="print-report" aria-label="Printable corridor report">
    <div class="print-report-header">
      <div><p class="print-kicker">WAYFARE / CORRIDOR REPORT</p><h1>${esc(from)} &rarr; ${esc(to)}</h1></div>
      <p>${esc(d.integrity || 'Integrity not determined')}</p>
    </div>
    <dl class="print-summary">
      <div><dt>Integrity</dt><dd>${esc(d.integrity || 'Not determined')}</dd></div>
      <div><dt>Floor loss${helpLink('floor', 'floor loss')}</dt><dd>${esc(floor)}${d.scored ? '%' : ''}</dd></div>
      <div><dt>Floor size</dt><dd>${esc(floorSize)}${d.scored ? ` ${esc(from)}` : ''}</dd></div>
      <div><dt>Worst loss / size</dt><dd>${esc(worst)}${d.scored ? `% / ${esc(worstSize)} ${esc(from)}` : ''}</dd></div>
      <div><dt>Depends on</dt><dd>${esc(dependencies)}</dd></div>
    </dl>
    <section class="print-provenance" aria-label="Reference and recorded time provenance">
      <div><h2>Reference</h2><p>${esc(reference)}</p>${secondary}<p><strong>As of:</strong> ${esc(d.reference_as_of || 'not supplied')} · <strong>Fetched:</strong> ${esc(d.reference_fetched_at || 'not supplied')}</p></div>
      <div><h2>Measurement</h2><p>${esc(recordedLabel)}: <strong>${esc(recordedAt)}</strong></p><p>${esc(d.live ? 'Live measurement' : 'Stored reading; not current market data')}</p>${cachedAt}</div>
      <div><h2>Finding</h2><p>${esc(d.finding || 'Not supplied')}</p><p>${esc(d.reference_agreement || 'Reference agreement not supplied')}${helpLink('reference-agreement', 'reference agreement')}${d.reference_divergence_pct ? ` · ${esc(d.reference_divergence_pct)}% divergence` : ''}</p></div>
    </section>
    <section class="print-ladder" aria-label="Measured ladder"><h2>Measured ladder</h2>${table(d.rungs || [], d.scored === true, d.depends_on || [])}</section>
    <div class="print-chain" aria-label="Network and stored chain heads">
      <span>Horizon network ledger: <strong id="print-network-head">Loading</strong></span>
      <span>Stored chain head: <strong id="print-record-chain-head">Loading</strong></span>
      <span>Lookup started: <strong id="print-head-observed">Loading</strong></span>
    </div>
    <p class="print-footnote">Wayfare corridor data is non-custodial and read-only. Network ledger and stored chain head are independently reported provenance values.</p>
  </article>`;
}

function refreshPrintProvenance(d) {
  const request = ++printProvenanceRequest;
  const startedAt = new Date().toISOString();
  const networkHead = $('print-network-head');
  const recordHead = $('print-record-chain-head');
  const observedAt = $('print-head-observed');
  if (!networkHead || !recordHead || !observedAt) return Promise.resolve();
  networkHead.textContent = 'Unavailable';
  recordHead.textContent = 'Unavailable';
  observedAt.textContent = startedAt;

  const health = fetchJSON('/healthz').then(data => {
    if (request !== printProvenanceRequest) return;
    const head = data.freshness?.chain_head;
    networkHead.textContent = Number.isSafeInteger(head) ? String(head) : 'Unavailable';
  }).catch(() => {});

  const stored = fetchJSON('/api/chain-heads').then(data => {
    if (request !== printProvenanceRequest) return;
    const corridor = `${d.send_asset?.code || 'USDC'}-${d.receive_asset?.code || 'NGNC'}`.toUpperCase();
    const head = (data.heads || []).find(item => item.corridor === corridor);
    recordHead.textContent = head ? `#${head.seq} · ${head.hash}` : 'No stored chain head';
  }).catch(() => {});

  return Promise.all([health, stored]);
}

// The comparison is deliberately narrow: loss percentages are dimensionless
// and comparable only when both API responses scored the same send size and
// both produced a priced quote. Receive amounts and effective rates use
// different destination currencies, so they are not compared across corridors.
function sharedLosses(a, b) {
  const leftAsset = a.send_asset || {};
  const rightAsset = b.send_asset || {};
  if (!leftAsset.code || leftAsset.code !== rightAsset.code ||
      (leftAsset.issuer || '') !== (rightAsset.issuer || '') ||
      (leftAsset.asset && rightAsset.asset && leftAsset.asset !== rightAsset.asset) ||
      a.scored !== true || b.scored !== true || !Array.isArray(a.rungs) || !Array.isArray(b.rungs)) return [];
  const right = new Map(b.rungs
    .filter(r => typeof r.send_amount === 'string' && r.send_amount !== '')
    .map(r => [r.send_amount, r]));
  return a.rungs.flatMap(left => {
    if (typeof left.send_amount !== 'string' || left.send_amount === '') return [];
    const other = right.get(left.send_amount);
    const lq = left.priced === true && left.quote;
    const rq = other && other.priced === true && other.quote;
    if (!lq || !rq || typeof lq.loss_pct !== 'string' || !lq.loss_pct ||
        typeof rq.loss_pct !== 'string' || !rq.loss_pct) return [];
    return [{ size: left.send_amount, left: lq.loss_pct, right: rq.loss_pct }];
  });
}

function comparisonSide(d) {
  const source = d.send_asset?.code || 'source asset';
  const destination = d.receive_asset?.code || 'Unknown corridor';
  const freshness = d.live
    ? `Live measurement · ${d.measured_at || 'time not supplied'}`
    : `Recorded, not current · ${d.stale?.age_human || 'historical reading'} · ${d.stale?.recorded_at || d.measured_at || 'time not supplied'}`;
  const dependency = (d.depends_on || []).map(a => a.code || a).filter(Boolean).join(', ');
  const structure = dependency ? `${d.integrity} · depends on ${dependency}` : String(d.integrity || 'Not supplied');
  return `<section class="compare-side" aria-label="${esc(destination)} response details">
    <h3>${esc(source)} → ${esc(destination)}</h3>
    <p>Market structure: ${esc(structure)}</p>
    <p>${esc(freshness)}</p>
  </section>`;
}

function compareRender(a, b) {
  const common = sharedLosses(a, b);
  const sendCode = a.send_asset?.code || 'source token';
  const left = a.receive_asset?.code || 'first corridor';
  const right = b.receive_asset?.code || 'second corridor';
  const rows = common.map(row => `<tr>
    <td class="num">${esc(row.size)} ${esc(sendCode)}</td>
    <td class="num compare-value">${esc(formatPct(row.left))}%</td>
    <td class="num compare-value">${esc(formatPct(row.right))}%</td>
  </tr>`).join('');
  const unscored = [
    a.scored === false ? left : '',
    b.scored === false ? right : '',
  ].filter(Boolean);
  const table = common.length
    ? `<div class="scroll"><table><thead><tr><th>Shared send amount (${esc(sendCode)})</th><th>${esc(left)} loss against mid</th><th>${esc(right)} loss against mid</th></tr></thead><tbody>${rows}</tbody></table></div>`
    : `<p class="compare-note">${unscored.length ? '<span class="m-state">UNDETERMINED</span>' : ''}No shared scored loss measurements are available for the same source asset and send amounts.${unscored.length ? ` The API reports no scored loss for ${esc(unscored.join(' and '))}.` : ''} Nothing has been filled in or inferred.</p>`;
  return `<section class="panel compare-panel" aria-labelledby="compare-heading">
    <h2 id="compare-heading">Shared measurements</h2>
    <div class="compare-grid">${comparisonSide(a)}${comparisonSide(b)}</div>
    ${table}
    <p class="meta">Only API-produced loss percentages for identical send sizes appear here. Values are shown as returned by each corridor; no difference, ranking, or recommendation is calculated.</p>
  </section>`;
}

async function compareCorridors() {
  const first = $('to').value;
  const second = $('compare-to').value;
  const status = $('compare-status');
  const button = $('compare');
  if (!first || !second || first === second) {
    status.textContent = 'Choose two different corridors.';
    $('compare-out').innerHTML = '';
    return;
  }
  button.disabled = true;
  status.textContent = 'Loading corridor responses…';
  $('compare-out').innerHTML = '';
  try {
    compareFetching = true;
    const responses = await Promise.all([first, second].map(code =>
      fetchJSON(corridorQuery(code, parseSizesInput('')))));
    $('compare-out').innerHTML = compareRender(responses[0], responses[1]);
    status.textContent = '';
  } catch (e) {
    $('compare-out').innerHTML = `<p class="compare-note" role="alert">Could not load both corridor responses: ${esc(e.message)}</p>`;
    status.textContent = '';
  } finally {
    compareFetching = false;
    button.disabled = false;
  }
}

function unscoredBlock(d) {
  const primary = `${esc(d.reference_mid)} (${esc(d.reference_source)})`;
  let secondary = '';
  if (d.reference_secondary_mid) {
    secondary = ` and ${esc(d.reference_secondary_mid)} (${esc(d.reference_secondary_source)})`;
  }
  const divergence = d.reference_divergence_pct
    ? ` — ${esc(d.reference_divergence_pct)}% apart` : '';
  return `<div class="rec-none" role="note">No verdict can be issued. The two reference providers
    disagreed: ${primary}${secondary}${divergence}. Per the scoring contract,
    no loss figure or recommendation is derived from a benchmark the engine
    could not trust.</div>`;
}

function isExitCorridor(d) {
  if (!d || !d.send_asset || !d.receive_asset) return false;
  if (settlementCode) {
    return d.receive_asset.code === settlementCode && d.send_asset.code !== settlementCode;
  }
  if (assetData && Array.isArray(assetData.assets) && assetData.assets.length > 0) {
    const sendEntry = assetData.assets.find(a => a.code === d.send_asset.code);
    const recvEntry = assetData.assets.find(a => a.code === d.receive_asset.code);
    if (sendEntry && recvEntry) {
      return Boolean(sendEntry.can_be_destination) && !recvEntry.can_be_destination;
    }
  }
  return isExitDirection();
}

// The recommendation block is the one place the tool could mislead, so it
// never falls back to "the best of a bad set".
function recommendationBlock(d) {
  if (d.integrity === 'NO-MARKET') {
    // A no-market corridor is a structural absence, not a bad price, so it
    // renders as the no-market empty state rather than a red recommendation
    // box — the distinction issue #299 makes binding (issue #300).
    return emptyState({
      glyph: '∅',
      structural: true,
      title: 'No market exists',
      body: 'No route reaches this destination at any size tested. There is no ' +
        'price to grade here, which is a different result from an expensive one.',
    });
  }
  const exit = isExitCorridor(d);
  const pricedRungs = (d.rungs || []).filter(r => r.priced && r.quote);
  if (!d.recommended) {
    if (exit && pricedRungs.length > 0) {
      const floor = pricedRungs[0];
      const worst = pricedRungs[pricedRungs.length - 1];
      const range = pricedRungs.length > 1
        ? ` (${formatPct(floor.quote.loss_pct)}% at ${esc(floor.send_amount)} ${esc(d.send_asset.code)} to ${formatPct(worst.quote.loss_pct)}% at ${esc(worst.send_amount)} ${esc(d.send_asset.code)})`
        : ` (${formatPct(floor.quote.loss_pct)}% at ${esc(floor.send_amount)} ${esc(d.send_asset.code)})`;
      return `<div class="rec-none rec-exit" role="note">No usable exit recommendation. ` +
        `This exit corridor exists on-ledger${range}, but every size tested is graded ` +
        `${verdictMark('UNUSABLE')}UNUSABLE &mdash; the exit book cannot clear within the threshold ` +
        `(this is an execution cost reading, not a reference pricing failure).</div>`;
    }
    return `<div class="rec-none" role="note">No recommendation. Every size tested is graded
      Unusable, so presenting a &ldquo;best&rdquo; route here would imply one is
      worth taking.</div>`;
  }
  const q = d.recommended;
  if (exit && String(q.verdict).toUpperCase() === 'POOR') {
    const worst = pricedRungs.length > 0 ? pricedRungs[pricedRungs.length - 1] : null;
    const worstNote = worst && String(worst.quote.verdict).toUpperCase() === 'UNUSABLE'
      ? ` Degrades to ${formatPct(worst.quote.loss_pct)}% (${verdictMark('UNUSABLE')}UNUSABLE) at ${esc(worst.send_amount)} ${esc(d.send_asset.code)}.`
      : '';
    const ceilingNote = d.recommended_ceiling
      ? ` Usable cap is ${esc(d.recommended_ceiling)} ${esc(d.send_asset.code)}; larger sizes fail the threshold rather than failing to price.`
      : '';
    return `<div class="rec-exit rec-exit-poor" role="note">Exit corridor exists only at micro size &mdash; ` +
      `best is ${esc(d.recommended_size)} ${esc(d.send_asset.code)} (${esc(q.description)}): ` +
      `${formatPct(q.loss_pct)}% below mid, graded ${verdictMark(q.verdict)}${esc(q.verdict)}${helpLink('verdict', q.verdict)}.` +
      `${worstNote}${ceilingNote}</div>`;
  }
  return `<div class="rec-some">Recommended at ${esc(d.recommended_size)}
    ${esc(d.send_asset.code)}: ${esc(q.description)} &mdash; ${formatPct(q.loss_pct)}%
    below mid, graded ${verdictMark(q.verdict)}${esc(q.verdict)}${helpLink('verdict', q.verdict)}.</div>`;
}

// A log-x line chart. Loss is clamped to 0–100 so the shape of the curve, not
// an outlier, sets the scale.
//
// The chart is not left as a picture of numbers. It carries a text
// alternative built from these same rungs and named by the SVG, plus a link to
// the table that holds them in full, so the association between the drawing
// and its numbers is announced and followable rather than merely true of the
// markup.
function curve(rungs) {
  const W = 640, H = 220, P = 34;
  const xs = rungs.map(r => Math.log10(geometryNumber(r.send_amount)));
  const ys = rungs.map(r => Math.min(100, Math.max(0, geometryNumber(r.quote.loss_pct))));
  const x0 = Math.min(...xs), x1 = Math.max(...xs);
  const sx = v => P + (x1 === x0 ? 0.5 : (v - x0) / (x1 - x0)) * (W - P * 2);
  const sy = v => H - P - (v / 100) * (H - P * 2);

  const pts = xs.map((x, i) => `${sx(x).toFixed(1)},${sy(ys[i]).toFixed(1)}`);
  const grid = [0, 20, 50, 100].map(v =>
    `<line x1="${P}" y1="${sy(v)}" x2="${W - P}" y2="${sy(v)}"
       stroke="var(--grid)" stroke-width="1"/>
     <text class="axis" x="4" y="${sy(v) + 3}">${v}%</text>`).join('');

  // The 20% line is the Unusable threshold; everything above it is refused.
  const thresh = `<line x1="${P}" y1="${sy(20)}" x2="${W - P}" y2="${sy(20)}"
      stroke="var(--chart-threshold)" stroke-width="1" stroke-dasharray="4 3" opacity="0.7"/>
    <text class="axis" x="${W - P - 96}" y="${sy(20) - 5}" fill="var(--chart-threshold)">unusable above</text>`;

  const dots = xs.map((x, i) =>
    `<circle cx="${sx(x).toFixed(1)}" cy="${sy(ys[i]).toFixed(1)}" r="3"
       fill="var(--chart-point)"><title>${esc(rungs[i].send_amount)} → ${formatPct(rungs[i].quote.loss_pct)}% loss</title></circle>`).join('');

  const labels = rungs.map((r, i) =>
    (i === 0 || i === rungs.length - 1 || i === Math.floor(rungs.length / 2))
      ? `<text class="axis" x="${sx(xs[i]).toFixed(1)}" y="${H - P + 14}"
           text-anchor="middle">${esc(r.send_amount)}</text>` : '').join('');

  return `<figure class="chart">
    <svg viewBox="0 0 ${W} ${H}" role="img" aria-labelledby="loss-curve-alt">
      ${grid}${thresh}
      <polyline points="${pts.join(' ')}" fill="none" stroke="var(--chart-line)" stroke-width="2"/>
      ${dots}${labels}
      <text class="axis" x="${W / 2}" y="${H - 4}" text-anchor="middle">send amount (log scale)</text>
    </svg>
    <figcaption id="loss-curve-alt">${curveAlt(rungs)}</figcaption>
  </figure>
  <a class="to-table" href="#measurements">Read these same sizes in the Measurements table</a>`;
}

// The text alternative for the loss curve, and the whole of its description
// for a reader who cannot see the shape.
//
// Every figure below is read off a rung the engine priced and published. The
// shape itself is deliberately not characterised: comparing the first and last
// point says where the curve ends up, not what it did in between, so a
// sentence claiming a trend would be a claim these measurements do not carry.
// What is given instead is the range the curve spans, where the unusable
// threshold falls against that range, the sizes that could not be graded, and
// the structural state the loss was measured under.
function curveAlt(rungs) {
  // A rung can be priced and still ungraded: the quote is real but the engine
  // had no reference mid to score it against, so its verdict is UNKNOWN and
  // its loss is the zero value, not a measurement. Those rungs are drawn on
  // the chart, so they are accounted for here — but as ungraded, never as a
  // loss of 0% and never as a failure.
  const graded = rungs.filter(r => r.quote && r.quote.verdict !== 'UNKNOWN');
  const ungraded = rungs.length - graded.length;
  const unusable = graded.filter(r => r.quote.verdict === 'UNUSABLE').length;

  const at = (r) => `${formatPct(r.quote.loss_pct)}% at send ${r.send_amount}`;
  const byLoss = graded.slice().sort((a, b) =>
    compareDecimalStrings(a.quote.loss_pct, b.quote.loss_pct));

  let body;
  if (!graded.length) {
    body = `None of the ${rungs.length} plotted ${rungs.length === 1 ? 'size' : 'sizes'}
      could be graded against the reference mid, so the chart plots a price
      without a loss to grade it.`;
  } else if (graded.length === 1) {
    body = `One size was priced and graded: ${at(byLoss[0])}.`;
  } else {
    body = `Loss spans ${at(byLoss[0])} to ${at(byLoss[byLoss.length - 1])}.`;
  }

  // A single plotted size is a point, not a span, so "all 1 of the 1" is
  // arithmetic dressed as prose. Say it plainly instead.
  let threshold = '';
  if (graded.length === 1) {
    threshold = unusable
      ? 'It is UNUSABLE, above the 20% threshold against mid.'
      : 'It is below the 20% unusable threshold.';
  } else if (graded.length) {
    threshold = unusable
      ? `${unusable} of the ${graded.length} plotted sizes ${unusable === 1 ? 'is' : 'are'}
         UNUSABLE, above the 20% threshold against mid.`
      : `All ${graded.length} plotted sizes are below the 20% unusable threshold.`;
  }

  // Suppressed when nothing was graded: the opening sentence has already said
  // so, and saying it twice would read as two separate facts.
  const ungradedNote = ungraded && graded.length
    ? ` ${ungraded} plotted ${ungraded === 1 ? 'size' : 'sizes'} could not be graded and
       ${ungraded === 1 ? 'is' : 'are'} not counted above; ungraded is not a failure.`
    : '';

  // Rung cost decompositions and marginal costs are listed in the table below.
  const costNote = 'Detailed cost decompositions (FX loss, fees, slippage, expected failure) and marginal costs for each size are listed in the table below.';

  // The rungs are the only source, and every figure above came off one of
  // them, so there is nothing in this caption the engine did not publish.
  return `${body} ${threshold}${ungradedNote} ${costNote} ${curveStructure(rungs)}`
    .replace(/\s+/g, ' ').trim();
}

// The structural state the plotted rungs were measured under. DIRECT,
// DERIVATIVE and NO-MARKET are facts about a corridor's shape, not grades of
// it, and the chart draws all of them the same way — so the one fact a reader
// cannot see in the drawing is the one the caption has to name.
const STRUCTURE_OF_ROUTE = {
  'DIRECT': 'The plotted route is DIRECT: a market exists between the two assets.',
  'DERIVATIVE': 'The plotted route is DERIVATIVE: every path routes through an ' +
    'intermediate asset, so the loss is measured through a dependency.',
  'NO-MARKET': 'The plotted route is NO-MARKET.',
};

function curveStructure(rungs) {
  const states = [...new Set(rungs.map(r => r.integrity))];
  if (states.length > 1) {
    // The sizes of one corridor normally share a state. If they do not, say
    // so rather than naming one of them and implying the rest agree.
    return `The plotted sizes were measured under more than one structural state: ${states.map(esc).join(', ')}.`;
  }
  // The lookup is guarded rather than trusted: a key that is not one of the
  // three would otherwise fall through to Object.prototype and yield a
  // function, which is the sort of thing that renders as nothing at all.
  const known = STRUCTURE_OF_ROUTE[states[0]];
  return typeof known === 'string' ? known
    : 'The structural state of the plotted route was not established.';
}

function costDecompositionBlock(rung) {
  if (!rung.cost && !rung.marginal_cost) return '';
  const parts = [];
  if (rung.marginal_cost) {
    const from = rung.marginal_from ? ` from ${esc(rung.marginal_from)}` : '';
    parts.push(`<li class="cost-item"><span class="cost-item-name">Marginal cost${from}</span><span>${esc(rung.marginal_cost)}</span></li>`);
  }
  if (rung.cost) {
    const c = rung.cost;
    const names = {
      fx_loss: 'FX loss',
      network_fees: 'Network fees',
      anchor_fee: 'Anchor fee',
      slippage: 'Slippage',
      expected_failure: 'Expected failure'
    };
    (c.parts || []).forEach(p => {
      const name = names[p.component] || p.component;
      if (p.determined) {
        const pct = p.pct ? `${formatPct(p.pct)}%` : '';
        const amt = p.amount ? `${esc(p.amount)}` : '';
        const val = pct && amt ? `${pct} (${amt})` : pct || amt || '0';
        parts.push(`<li class="cost-item"><span class="cost-item-name">${esc(name)}</span><span>${val}</span></li>`);
      } else {
        const reason = p.reason ? `: ${esc(p.reason)}` : '';
        parts.push(`<li class="cost-item cost-undetermined"><span class="cost-item-name">${esc(name)}</span><span>undetermined${reason}</span></li>`);
      }
    });
    if (c.total_loss_pct) {
      parts.push(`<li class="cost-item cost-reconcile"><span class="cost-item-name">Total loss (reconciled)</span><span>${formatPct(c.total_loss_pct)}%</span></li>`);
    }
  }
  if (!parts.length) return '';
  return `<details class="cost-decomp"><summary>Cost breakdown</summary><ul class="cost-list">${parts.join('')}</ul></details>`;
}

function routeHops(quote) {
  if (!Array.isArray(quote.hops) || quote.hops.length === 0) {
    const message = quote.hops === null
      ? 'Hop details were not recorded with this stored quote.'
      : Array.isArray(quote.hops)
      ? 'This quote contains no structured hop records.'
      : 'Hop details were not included in this quote.';
    return `<p class="route-hops-unavailable">${message}</p>`;
  }

  const hops = quote.hops.map(hop => {
    const identity = [];
    if (hop.issuer) identity.push(`Issuer ${esc(hop.issuer)}`);
    else if (hop.issuer_unknown) identity.push('Issuer not established');
    if (hop.peg) identity.push(`Peg ${esc(hop.peg)}`);
    if (!hop.issuer && !hop.issuer_unknown && hop.asset)
      identity.push(`Asset ${esc(hop.asset)}`);

    return `<li><strong>${esc(hop.code)}</strong>${identity.length
      ? `<span class="route-hop-identity">${identity.join(' · ')}</span>`
      : ''}</li>`;
  }).join('');

  return `<details class="route-hops">
    <summary>Explore route hops</summary>
    <ol class="route-hop-list" aria-label="Route hops in execution order">${hops}</ol>
  </details>`;
}

function table(rungs, scored, depends) {
  const rows = rungs.map(r => {
    if (!r.priced) {
      const why = r.error ? esc(r.error)
        : r.integrity === 'NO-MARKET' ? 'no path exists at this size'
        : 'not priced';
      // An unpriced rung still reports the corridor's structural state, so a
      // DERIVATIVE rung names what it routes through; the compact cell keeps
      // the row from overflowing the table.
      const cell = integrityCell(r.integrity, depends);
      if (scored) {
        return `<tr><td class="num" data-label="Send">${esc(r.send_amount)}</td>
          <td colspan="4" class="err" data-label="Status">${why}</td>
          <td class="integrity-cell" data-label="Integrity">${cell}</td></tr>`;
      }
      return `<tr><td class="num" data-label="Send">${esc(r.send_amount)}</td>
        <td colspan="2" class="err" data-label="Status">${why}</td>
        <td class="integrity-cell" data-label="Integrity">${cell}</td></tr>`;
    }
    const q = r.quote;
    const pathCount = (typeof r.path_count === 'number' && r.path_count > 0)
      ? String(r.path_count)
      : (q && typeof q.path_count === 'number' && q.path_count > 0)
      ? String(q.path_count)
      : '&mdash;';
    const decomp = scored ? costDecompositionBlock(r) : '';
    if (scored) {
      // The loss figure keeps its colour as a scanning aid, but the grade
      // beside it is what the row asserts — the number is the engine's, the
      // word and the mark are the verdict, and only the last two survive
      // the loss of colour.
      return `<tr>
        <td class="num" data-label="Send">${esc(r.send_amount)}</td>
        <td class="num" data-label="Receive">${amountCell(q.receive_amount)}</td>
        <td class="num" data-label="Rate">${esc(q.effective_rate)}</td>
        <td class="num ${verdictClass(q.verdict)}" data-label="Loss">${formatPct(q.loss_pct)}%</td>
        <td class="${verdictClass(q.verdict)}" data-label="Verdict"><span class="v-cell">${verdictMark(q.verdict)}${esc(q.verdict)}</span>${helpMark('verdict', q.verdict)}</td>
        <td class="num" data-label="Paths">${pathCount}</td>
        <td data-label="Path"><span>${esc(q.description)}</span>${routeHops(q)}${decomp}</td>
      </tr>`;
    }
    // When not scored, show structural facts only: send, receive, rate, paths, path.
    // Loss and verdict are omitted — they are derived from a benchmark the
    // engine refused to stand behind.
    return `<tr>
      <td class="num" data-label="Send">${esc(r.send_amount)}</td>
      <td class="num" data-label="Receive">${amountCell(q.receive_amount)}</td>
      <td class="num" data-label="Rate">${esc(q.effective_rate)}</td>
      <td class="num" data-label="Paths">${pathCount}</td>
      <td data-label="Path"><span>${esc(q.description)}</span>${routeHops(q)}${decomp}</td>
    </tr>`;
  }).join('');

  const pathCountHeader = `<th scope="col" class="num" title="Number of distinct candidate payment paths Horizon found for this size (different hop asset sequences). A rung priced through a single path is more fragile than one with multiple independent routes.">Paths</th>`;

  if (scored) {
    return `<table>
      <caption>Every size measured, and the loss and verdict the curve plots</caption>
      <thead><tr>
        <th scope="col">Send</th><th scope="col">Receive</th><th scope="col">Rate</th><th scope="col">Loss</th><th scope="col">Verdict</th>${pathCountHeader}
      </tr></thead>
      <tbody>${rows}</tbody>
    </table>`;
  }
  return `<table>
    <caption>Every size measured. No loss or verdict: the reference providers
      disagreed, so none was derived</caption>
    <thead><tr>
      <th scope="col">Send</th><th scope="col">Receive</th><th scope="col">Rate</th>${pathCountHeader}
    </tr></thead>
    <tbody>${rows}</tbody>
  </table>`;
}

// Findings are counterparty facts. They sit below the measurement on purpose:
// they qualify what the numbers mean, and never change them.
function findings(f) {
  const rows = f.checks.map(c => {
    // Three states, never two. An undetermined check is not a failure — an
    // anchor publishing no endpoint differs from one publishing a dead one,
    // and collapsing them would throw away the distinction the whole check
    // contract exists to preserve.
    const state = !c.determined ? ['UNKNOWN', 'f-unknown']
                : c.passed      ? ['PASS', 'f-pass']
                :                 ['FAIL', 'f-fail'];

    const text = c.determined ? c.summary : (c.reason || c.summary);

    // Each evidence line names its source (linked when it is a URL) and how
    // old the observation is, behind a disclosure so the check list stays
    // scannable (issues #294, #647).
    const ev = c.evidence || [];
    const evidence = ev.map(e =>
      `<li class="f-evidence">${evidenceSource(e.source)} → ${esc(e.observed)} · observed ${observationAge(e.observed_at)}</li>`).join('');
    const evidenceBlock = evidence
      ? `<details class="f-ev"><summary>Evidence (${ev.length})</summary><ul class="f-evidence-list">${evidence}</ul></details>`
      : '';

    return `<li class="finding-row">
      <span class="f-state ${state[1]}">${state[0]}</span>
      <div class="f-body">
        <div class="f-summary">${esc(text)}</div>
        <div class="f-id">${esc(c.id)}${c.determined && !c.passed ? ' · ' + esc(c.severity) : ''} · checked ${observationAge(c.observed_at)}</div>
        ${evidenceBlock}
      </div>
    </li>`;
  }).join('');

  const counts = [];
  if (f.failed) counts.push(`${f.failed} failed`);
  if (f.undetermined) counts.push(`${f.undetermined} undetermined`);
  if (f.passed) counts.push(`${f.passed} passed`);

  // Metrics are a distinct shape and get a distinct section: a value with a
  // unit, never a verdict. The section is absent — not empty — when no metric
  // was run, so "no metrics" and "metrics, nothing found" cannot look alike.
  const metricsBlock = (f.metrics && f.metrics.length) ? metrics(f.metrics) : '';

  return `${metricsBlock}<section class="panel" aria-label="Counterparty checks">
    <h2>Counterparty checks &mdash; ${esc(counts.join(', '))}</h2>
    <ul class="finding-list">${rows}</ul>
    <p class="meta">These describe the issuer and anchor this corridor depends on.
    They qualify the result above and never change it: the integrity state and every
    verdict are computed from pathfinding and the reference rate alone.
    <strong>Undetermined is not a failure</strong> &mdash; an anchor that publishes
    nothing is a different fact from one that publishes something broken.</p>
  </section>`;
}

// Metrics are measured quantities, reported alongside checks. They are not
// checks: there is no pass or fail to attach to a number, so there is no
// badge and no colour that implies good or bad. No threshold exists for any
// metric, and inventing one in CSS would be inventing a verdict. A metric
// that could not be measured shows why instead, styled as unknown — a number
// that was not produced is a different fact from a check that failed, and
// must not look like one.
function metrics(ms) {
  const measured = ms.filter(m => m.determined).length;
  const undetermined = ms.length - measured;

  const rows = ms.map(m => {
    // The undetermined branch comes first: a metric that did not produce a
    // value shows its reason in the value's place, never an empty value.
    const value = !m.determined
      ? `<div class="m-value m-unknown"><span class="m-state">UNDETERMINED</span>${esc(m.reason || m.summary)}</div>`
      : `<div class="m-value">${esc(m.value)}<span class="m-unit">${esc(m.unit)}</span></div>`;

    const evidence = (m.evidence || []).map(e =>
      `<li class="f-evidence">${esc(e.source)} &rarr; ${esc(e.observed)} &middot; ${esc(e.observed_at)}</li>`).join('');

    return `<li class="finding-row">
      <div class="f-body">
        ${m.determined ? `<div class="f-summary">${esc(m.summary)}</div>` : ''}
        ${value}
        <div class="f-id">${esc(m.id)} &middot; ${esc(m.subject)} &middot; observed ${esc(m.observed_at)}</div>
        ${evidence ? `<ul class="f-evidence-list">${evidence}</ul>` : ''}
      </div>
    </li>`;
  }).join('');

  const count = undetermined
    ? `${measured} measured, ${undetermined} undetermined`
    : `${measured} measured`;

  return `<section class="panel" aria-label="Metrics">
    <h2>Metrics &mdash; ${count}</h2>
    <ul class="finding-list">${rows}</ul>
    <p class="meta">These are measured quantities, not verdicts: each is a
    number with its unit, and a metric that could not be measured says why
    instead of reporting a number. No threshold exists for any of them, so
    none is graded good or bad, and <strong>undetermined is not a
    failure</strong>.</p>
  </section>`;
}

// The legend is a definition list: verdict thresholds map to their bands,
// and each finding state maps to what it means. STATE/VALUE pairs render
// correctly without the grid, so the semantics survive any stylesheet.
function legend() {
  const thresholds = thresholdData && thresholdData.verdict_thresholds;
  const bands = thresholds
    ? `<p>
      <span class="v-good">${verdictMark('GOOD')}GOOD</span> ≤ ${esc(thresholds.good)}% &middot;
      <span class="v-fair">${verdictMark('FAIR')}FAIR</span> ≤ ${esc(thresholds.fair)}% &middot;
      <span class="v-poor">${verdictMark('POOR')}POOR</span> ≤ ${esc(thresholds.poor)}% &middot;
      <span class="v-unusable">${verdictMark('UNUSABLE')}UNUSABLE</span> &gt; ${esc(thresholds.poor)}%
    </p>`
    : `<p>
      <span class="v-good">${verdictMark('GOOD')}GOOD</span> &middot;
      <span class="v-fair">${verdictMark('FAIR')}FAIR</span> &middot;
      <span class="v-poor">${verdictMark('POOR')}POOR</span> &middot;
      <span class="v-unusable">${verdictMark('UNUSABLE')}UNUSABLE</span>
    </p>
    <p class="meta" role="status">Verdict thresholds could not be loaded; numeric bands are unavailable.</p>`;
  return `<section class="panel" aria-label="Verdict thresholds">
    <h2>Verdict thresholds</h2>
    <p>Loss is how far the achieved rate falls below the reference mid.</p>
    ${bands}
    <dl class="legend-grid" aria-label="Finding state legend">
      <div class="legend-item"><dt><span class="f-state f-pass">PASS</span></dt><dd>Observed and clear</dd></div>
      <div class="legend-item"><dt><span class="f-state f-fail">FAIL</span></dt><dd>Observed concern</dd></div>
      <div class="legend-item"><dt><span class="f-state f-unknown">UNKNOWN</span></dt><dd>Could not determine</dd></div>
    </dl>
    <p>When no size produces a verdict of POOR or better, nothing is recommended.</p>
  </section>`;
}

function caseStudy(d) {
  const dep = d.depends_on.map(a => esc(a.code)).join(' and ');
  const extra = d.integrity === 'DERIVATIVE'
    ? ` This corridor has no independent market: every path routes through ${dep},
        so its figures compound ${dep}&rsquo;s cost with its own.`
    : d.integrity === 'NO-MARKET'
    ? ` This corridor has no market at all, which is a different result from
        expensive pricing and is reported as such.`
    : '';

  return `<section class="panel case" aria-label="Case study">
    <h2>Case study #1 &mdash; one issuer&rsquo;s African-fiat set</h2>
    <p>NGNC, GHSC and KESC are issued from a single Stellar account. Their issuer
    declares NGNC <code>status="live"</code> and the other two
    <code>status="pending"</code>. <strong>The corridor its issuer declares live
    still loses about 25% at dust size</strong>, where price impact is negligible
    &mdash; so that figure is the corridor&rsquo;s structural floor rather than a
    depth effect.${extra}</p>
    <p>These are measurements of on-chain DEX liquidity, taken live. They describe
    what the ledger and the issuer&rsquo;s own published SEP-1 document say, and
    nothing about intent. The anchor publishes no <code>ANCHOR_QUOTE_SERVER</code>,
    so its own rails cannot be priced programmatically and are not measured here.
    Wayfare works on any stablecoin &rarr; fiat-token corridor; this set is simply
    the first one measured.</p>
  </section>`;
}

// --- Trend -----------------------------------------------------------------
//
// The trend answers "is this getting worse?" from the stored history: loss at
// one chosen size across recorded runs, the integrity state of each run, and
// the reference each run was scored against. Runs are irregular snapshots,
// not a continuous series, and the chart says so rather than hiding it.

let trendState = null; // { data, size }

async function loadTrend() {
  // Showing the trend leaves the live view, so stop any measurement still in
  // flight rather than letting its ladder run on against Horizon (#639).
  cancelActiveMeasurement('');
  const leg = currentCorridorLeg();
  $('trend').disabled = true;
  $('status').textContent = 'loading stored history…';
  try {
    const trendBase = `/api/corridor/trend?to=${encodeURIComponent(leg.to)}`;
    const trendURL = leg.from ? `${trendBase}&from=${encodeURIComponent(leg.from)}` : trendBase;
    const data = await fetchJSON(trendURL);
    trendState = { data, size: defaultTrendSize(data) };
    renderTrend();
    announceTrend(data);
    $('status').textContent = '';
  } catch (e) {
    // trendState keeps its previous value: the last good history load stays
    // readable (and its size control usable) under the banner.
    showErrorBanner(`Could not load history: ${esc(e.message)}`);
    announce(`Could not load history: ${e.message}`);
    $('status').textContent = '';
  } finally {
    $('trend').disabled = false;
  }
}

// The sizes a trend can be plotted at: every size priced in any stored run,
// falling back to every size tested when nothing was priced at all.
function trendSizes(data) {
  const priced = new Set(), all = new Set();
  for (const run of data.runs)
    for (const rung of run.rungs || []) {
      all.add(rung.send_amount);
      if (rung.priced) priced.add(rung.send_amount);
    }
  const set = priced.size ? priced : all;
  return [...set].sort(compareDecimalStrings);
}

function defaultTrendSize(data) {
  const sizes = trendSizes(data);
  return sizes.length ? sizes[0] : '';
}

// measurabilityBlock renders the trend's measurability figure (#638).
//
// "Measurable" is the engine's own definition (runstore.MeasurabilityOf): a
// sweep that produced at least one priced rung. The rate is always printed
// with the count it stands on, never a bare percentage, and when the count is
// below the sample size the project uses for a mean (30) it says so, because
// "100% of 2 runs" and "100% of 200 runs" are not the same claim. The whole
// block is absent when the API sends no measurability figure: an uptime that
// stands on no runs is unknown, not 0%.
function measurabilityBlock(m) {
  const total = m.total_runs;
  const sample = `${total} stored ${total === 1 ? 'run' : 'runs'}`;
  const counts = `${m.measurable_runs} measurable, ${m.not_measurable_runs} not`;
  const hasRate = m.uptime_pct !== undefined && m.uptime_pct !== '';
  const line = hasRate
    ? `Measurable in <strong>${esc(formatPct(m.uptime_pct))}%</strong> of ${sample} (${counts}).`
    : `No stored run produced a measurable ladder (0 of ${sample}).`;
  const low = m.low_sample
    ? ` <span class="case">Low sample: fewer than 30 runs, so treat this rate as indicative rather than settled.</span>`
    : '';
  return `<section class="panel" aria-label="Measurability">
    <h2>Measurability</h2>
    <p class="meta">${line}${low}</p>
    <p class="meta">Runs from ${esc(fmtRunTime(m.first_run_at))} to ${esc(fmtRunTime(m.last_run_at))} UTC.
    A run that found no market is not measurable, and neither is one that failed
    to reach an upstream; only a priced ladder counts.</p>
  </section>`;
}

function renderTrend() {
  $('print-report-button').disabled = true;
  const d = trendState.data;
  const runs = d.runs || [];
  const parts = [];

  if (runs.length === 0) {
    parts.push(`<section class="panel" aria-label="Trend">
      <h2>Trend &mdash; ${esc(d.corridor)}</h2>
      ${emptyState({
        glyph: '…',
        title: 'No stored runs yet',
        body: 'The scheduler records a run every 6 hours, and the trend appears ' +
          'as history exists. Nothing is interpolated, estimated, or borrowed ' +
          'from another corridor in the meantime.',
      })}</section>`);
    if (scriptFailed) return;
    $('out').innerHTML = parts.join('');
    $('out').focus({ preventScroll: true });
    return;
  }

  const latest = runs[runs.length - 1];
  parts.push(`<section class="panel" aria-label="Trend">
    <h2>Trend &mdash; ${esc(d.corridor)}</h2>
    ${integrityElement(latest.integrity, latest.depends_on || [])}
    <span class="case">&nbsp; latest of ${runs.length} stored run(s) &middot;
    ${esc(fmtRunTime(runs[0].recorded_at))} &rarr; ${esc(fmtRunTime(latest.recorded_at))} UTC</span>
    <p class="meta">${referenceSummary(runs)}</p>
    ${divergenceSummary(d.divergence_stats, runs.length)}
  </div>`);

  // Measurability (#638): how often these runs found a market at all. It sits
  // directly under the header because it qualifies the whole trend - a history
  // of "0% loss" is a different claim when only one run in ten was measurable.
  // The rate is never shown without its denominator, and a sample below the
  // threshold the project uses for a mean (n < 30) is marked as low.
  if (d.measurability) parts.push(measurabilityBlock(d.measurability));

  parts.push(`<section class="panel" aria-label="Loss over time">
    <h2>Loss against mid over time</h2>
    <div class="controls">
      <label for="trend-size">Size</label>
      <select id="trend-size">
        ${trendSizes(d).map(s =>
          `<option value="${esc(s)}"${s === trendState.size ? ' selected' : ''}>${esc(s)}</option>`).join('')}
      </select>
      <span class="case">of ${esc(d.send_asset.code)}</span>
    </div>
    <div id="trend-chart">${trendChart(d, trendState.size)}</div>
    <p class="meta">Each point is one stored run at a named time &mdash;
    irregular snapshots, not a continuous series, so nothing between points
    was measured. Segments across a gap of more than 12 hours (twice the
    normal cadence) are dashed to say so. Dot colour and the strip under the
    axis mark the integrity state at each run; the dashed line is the 20%
    unusable threshold, as on the live curve.</p>
  </section>`);

  // Benchmark vs corridor movement (#637): the decomposition that says which
  // of the two moved. Rendered only when the runstore established one, and
  // its own text alternative names both components.
  if ((d.movements || []).length) {
    parts.push(`<section class="panel" aria-label="Benchmark versus corridor movement">
      <h2>Benchmark vs corridor movement</h2>
      <div id="movement-chart">${movementChart(d)}</div>
      <p class="meta">Each row decomposes one consecutive-run pair: the
      corridor's own move against its previous rate (teal) beside the
      benchmark's move against its own previous mid (slate) &mdash; the
      corridor bar is benchmark-free and the benchmark bar corridor-free, so
      a headline loss change can be attributed to whichever moved. An
      &ldquo;unknown&rdquo; side means that pair could not be measured (no
      priced rung or no scorable mid); it is never drawn as zero.</p>
    </section>`);
  }

  parts.push(`<div class="panel">
    <h2>Integrity transitions</h2>
    <div class="scroll">${integrityTransitionsTable(d.integrity_transitions || [])}</div>
    <p class="meta">Transitions are compared between consecutive runs. Pairs
    involving UNKNOWN are omitted because they do not establish a structural
    change.</p></div>`);

  parts.push(`<div class="panel">
    <h2>Stored runs</h2>
    <div class="scroll" tabindex="0" role="region" aria-label="Stored runs, newest first">${runsTable(runs)}</div>
    <p class="meta">Newest first. The reference column names the provider each
    run was scored against, so a benchmark change sits next to the numbers it
    affects.</p></section>`);

  if (scriptFailed) return;
  $('out').innerHTML = parts.join('');
  $('out').focus({ preventScroll: true });

  // Per-corridor tab title for the trend view (#635): the corridor and the
  // window's latest integrity state.
  setDocTitle(d.corridor || 'Trend', `latest ${latest.integrity}`);

  $('trend-size').addEventListener('change', (e) => {
    trendState.size = e.target.value;
    $('trend-chart').innerHTML = trendChart(d, trendState.size);
    const sendCode = (d.send_asset && d.send_asset.code) || '';
    announce(`Trend chart now shows the ${trendState.size} ${sendCode} size.`.trim());
  });
}

function divergenceBand(meanPct, bands) {
  if (!bands || !isDecimal(bands.agree) || !isDecimal(bands.malfunction))
    return null;
  if (compareDecimalStrings(meanPct, bands.agree) <= 0)
    return { name: 'AGREE', meaning: 'the providers agree within normal range' };
  if (compareDecimalStrings(meanPct, bands.malfunction) <= 0)
    return { name: 'DISAGREE', meaning: 'the providers genuinely disagree' };
  return { name: 'MALFUNCTION', meaning: 'the providers are measuring different things' };
}

// divergenceSummary is the compact benchmark-health line in the trend panel:
// how far the two reference providers have diverged across the stored runs,
// and how many of those runs actually had two providers to compare. Runs
// scored against a single provider carry no divergence and are excluded
// rather than counted as zero.
//
// Older servers predate divergence_stats. An absent object renders nothing:
// no line, no zero, and no invented sample size.
function divergenceSummary(stats, runCount) {
  if (!stats) return '';

  const observed = Number(stats.observation_count) || 0;
  const sample = `${observed} of ${runCount} stored run(s) carried a divergence figure`;
  if (!stats.determined || stats.mean_pct === undefined || stats.mean_pct === null)
    return `<p class="meta trend-divergence">Reference divergence:
      <strong>not determined</strong> &mdash; ${sample}${
      stats.reason ? ` (${esc(stats.reason)})` : ''}. No mean is published
      below the minimum sample size.</p>`;

  // A malformed figure is not a band. Rather than label it MALFUNCTION by
  // falling through the comparisons, omit the line.
  if (!isDecimal(stats.mean_pct)) return '';
  const bands = thresholdData && thresholdData.divergence_thresholds;
  const band = divergenceBand(stats.mean_pct, bands);
  const spread = stats.stddev_pct === undefined || stats.stddev_pct === null
    ? '' : ` (std dev ${formatPct(stats.stddev_pct)}%)`;
  if (!band) return `<p class="meta trend-divergence">Reference divergence:
    <strong>unavailable</strong> (mean ${formatPct(stats.mean_pct)}%${spread})
    &mdash; ${sample}. Reference agreement thresholds could not be loaded.</p>`;
  let trend = '';
  if (stats.trend_direction) {
    const magnitude = stats.trend_magnitude_pct === undefined || stats.trend_magnitude_pct === null
      ? '' : ` by ${formatPct(stats.trend_magnitude_pct)} pp per run`;
    trend = ` The trend is <strong>${esc(stats.trend_direction)}</strong>${magnitude}.`;
  }
  return `<p class="meta trend-divergence">Reference divergence:
    <strong>${band.name}</strong> band (mean ${formatPct(stats.mean_pct)}%${spread})
    &mdash; ${sample}. ${esc(band.meaning)}.${trend}</p>`;
}

// The reference each run was scored against, and whether it changed. A trend
// that spans a provider change is confounded by that change unless the reader
// is told, so a change is named with the time it happened.
function referenceSummary(runs) {
  const src = (r) =>
    (r.reference && (r.reference.scored_against || r.reference.source)) || 'unknown';
  const changes = [];
  for (let i = 1; i < runs.length; i++)
    if (src(runs[i]) !== src(runs[i - 1]))
      changes.push(`${esc(src(runs[i - 1]))} &rarr; ${esc(src(runs[i]))} at ${esc(fmtRunTime(runs[i].recorded_at))}`);
  if (changes.length === 0)
    return `Loss is measured against the <strong>${esc(src(runs[0]))}</strong> mid in every run.`;
  return `Reference source changed &mdash; ${changes.join('; ')}. Loss on either side of a change is scored against a different benchmark and is not strictly comparable.`;
}

function integrityTransitionsTable(transitions) {
  if (transitions.length === 0)
    return `<p>No integrity transitions were established between consecutive runs.</p>`;

  const rows = transitions.map(t => {
    const type = t.transition_type === 'DEPENDS_ON_CHANGED'
      ? 'Dependencies changed'
      : 'Integrity state';
    const change = t.transition_type === 'DEPENDS_ON_CHANGED'
      ? `${(t.previous_depends_on || []).map(esc).join(', ') || 'none'} &rarr; ${(t.current_depends_on || []).map(esc).join(', ') || 'none'}`
      : `${esc(t.previous_integrity)} &rarr; ${esc(t.current_integrity)}`;
    return `<tr>
      <td>${esc(fmtRunTime(t.previous_run_at))} &rarr; ${esc(fmtRunTime(t.current_run_at))}</td>
      <td>${type}: ${change}</td>
    </tr>`;
  }).join('');

  return `<table>
    <thead><tr><th>Recorded (UTC)</th><th>Transition</th></tr></thead>
    <tbody>${rows}</tbody>
  </table>`;
}

function fmtRunTime(v) {
  const d = new Date(v);
  if (isNaN(d.getTime())) return String(v);
  const p = (n) => String(n).padStart(2, '0');
  return `${MONTHS[d.getUTCMonth()]} ${p(d.getUTCDate())} ${p(d.getUTCHours())}:${p(d.getUTCMinutes())}`;
}

function fmtRunDay(ms) {
  const d = new Date(ms);
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}`;
}

// The trend chart. Each point is one stored run: a measurement at a named
// time, not a sample of a continuous series. Straight segments join adjacent
// runs that both priced the size, and a segment spanning a gap longer than
// 12 hours — twice the normal 6h cadence — is dashed, so the chart never
// reads as though the unmeasured interval between two runs was observed.
function trendChart(d, size) {
  const W = 640, H = 272, P = 34, STRIP = 24;
  const plotBottom = H - P - STRIP;
  const stripTop = plotBottom + 5;
  const stripH = STRIP - 8;
  const GAP_HOURS = 12;

  const sendCode = (d.send_asset && d.send_asset.code) || '';
  const pts = d.runs.map(r => {
    const rung = (r.rungs || []).find(x => x.priced && x.send_amount === size);
    const raw = rung ? geometryNumber(rung.loss_pct) : NaN;
    return {
      run: r, rung,
      t: Date.parse(r.recorded_at),
      loss: isNaN(raw) ? null : Math.min(100, Math.max(0, raw)),
    };
  }).filter(p => !isNaN(p.t));

  if (!pts.length)
    return `<div class="panel">
      No usable runs for this corridor.</div>`;

  const t0 = Math.min(...pts.map(p => p.t));
  const t1 = Math.max(...pts.map(p => p.t));
  const span = t1 - t0;
  const pad = span === 0 ? 3600e3 : Math.max(span * 0.05, 3600e3);
  const x0 = t0 - pad, x1 = t1 + pad;
  const sx = (v) => P + ((v - x0) / (x1 - x0)) * (W - 2 * P);
  const sy = (v) => plotBottom - (v / 100) * (plotBottom - P);

  // Grid and y axis, the same convention as curve(): loss clamped to 0-100
  // so the shape of the history, not an outlier, sets the scale.
  const grid = [0, 20, 50, 100].map(v =>
    `<line x1="${P}" y1="${sy(v)}" x2="${W - P}" y2="${sy(v)}"
       stroke="var(--grid)" stroke-width="1"/>
     <text class="axis" x="4" y="${sy(v) + 3}">${v}%</text>`).join('');

  // The 20% line is the Unusable threshold; everything above it is refused.
  const thresh = `<line x1="${P}" y1="${sy(20)}" x2="${W - P}" y2="${sy(20)}"
      stroke="var(--chart-threshold)" stroke-width="1" stroke-dasharray="4 3" opacity="0.7"/>
    <text class="axis" x="${W - P - 96}" y="${sy(20) - 5}" fill="var(--chart-threshold)">unusable above</text>`;

  // Structural integrity states are not severities: they use the chart's own
  // structural roles, never --warn/--bad, so a NO-MARKET run does not read as
  // a failure. Anything the engine did not determine stays neutral --muted.
  const dotFill = (i) =>
    i === 'DIRECT' ? 'var(--chart-direct)'
      : i === 'DERIVATIVE' ? 'var(--chart-derivative)'
      : i === 'NO-MARKET' ? 'var(--chart-nomarket)'
      : 'var(--muted)';

  // One dot per stored run, and its fill alone said which integrity state
  // that run recorded — a channel that disappears the moment colour does,
  // with no second cue anywhere in the plot. The shape says it too: a filled
  // circle for DIRECT, a diamond for DERIVATIVE, a square for NO-MARKET.
  // Colour stays, as a scanning aid, and the key below draws the shapes.
  //
  // An unrecognised state draws the DIRECT circle: it is the neutral shape,
  // and a state the engine has not defined here must not be dressed as one
  // of the three that exist.
  const dotMark = (integrity, cx, cy, r, attrs, title) => {
    const fill = dotFill(integrity);
    const tip = title ? `<title>${title}</title>` : '';
    if (integrity === 'DERIVATIVE')
      return `<rect x="${(cx - r).toFixed(1)}" y="${(cy - r).toFixed(1)}" width="${(r * 2).toFixed(1)}" height="${(r * 2).toFixed(1)}"
        transform="rotate(45 ${cx.toFixed(1)} ${cy.toFixed(1)})" fill="${fill}" ${attrs}>${tip}</rect>`;
    if (integrity === 'NO-MARKET')
      return `<rect x="${(cx - r).toFixed(1)}" y="${(cy - r).toFixed(1)}" width="${(r * 2).toFixed(1)}" height="${(r * 2).toFixed(1)}"
        fill="${fill}" ${attrs}>${tip}</rect>`;
    return `<circle cx="${cx.toFixed(1)}" cy="${cy.toFixed(1)}" r="${r.toFixed(1)}"
       fill="${fill}" ${attrs}>${tip}</circle>`;
  };

  // The same mark at key size, wrapped in its own 12x12 box so the key can
  // sit in a line of text. Hidden from assistive tech: the word beside it
  // already names the state.
  const keySwatch = (integrity) =>
    `<svg class="sw" viewBox="0 0 12 12" aria-hidden="true">${dotMark(integrity, 6, 6, 4, 'class="key-mark"', '')}</svg>`;

  const segments = [];
  for (let i = 1; i < pts.length; i++) {
    const a = pts[i - 1], b = pts[i];
    if (a.loss == null || b.loss == null) continue;
    const gap = (b.t - a.t) / 3600e3;
    segments.push(`<line x1="${sx(a.t).toFixed(1)}" y1="${sy(a.loss).toFixed(1)}"
       x2="${sx(b.t).toFixed(1)}" y2="${sy(b.loss).toFixed(1)}"
       stroke="var(--chart-line)" stroke-width="2"${gap > GAP_HOURS ? ' stroke-dasharray="5 4"' : ''}/>`);
  }

  const priced = pts.filter(p => p.loss != null);

  const dots = priced.map(p => {
    const r = p.run, ref = r.reference || {};
    const title = [
      `run #${r.seq} · ${r.recorded_at}`,
      `${formatPct(p.rung.loss_pct)}% loss (${esc(p.rung.verdict)}) at ${esc(size)} ${esc(sendCode)}`,
      `reference mid ${esc(ref.mid || 'n/a')} via ${esc(ref.scored_against || ref.source || 'unknown')}`,
      `integrity ${esc(r.integrity)}${(r.depends_on || []).length ? ' via ' + esc(r.depends_on.join(', ')) : ''}`,
    ].join('<br/>');
    return dotMark(r.integrity, sx(p.t), sy(p.loss), 3.5,
      `class="run-mark" stroke="var(--panel)" stroke-width="1.25"`, title);
  }).join('');

  const empty = priced.length
    ? ''
    : `<text class="axis" x="${W / 2}" y="${(P + plotBottom) / 2}" text-anchor="middle">no stored run priced this size</text>`;

  // Integrity strip: the state of run i holds from its recording until the
  // next run's, the last one to the edge of the chart. A state is what the
  // most recent measurement established, and that is what this shows.
  const strip = pts.map((p, i) => {
    const end = i + 1 < pts.length ? pts[i + 1].t : x1;
    const xa = sx(p.t), xb = sx(end);
    const w = Math.max(xb - xa, 0);
    const changed = i === 0 || p.run.integrity !== pts[i - 1].run.integrity;
    const state = esc(p.run.integrity);
    const est = state.length * 6.2 + 6; // 10px mono, generous
    let label = '';
    if (w >= 76) {
      label = `<text class="axis" x="${((xa + xb) / 2).toFixed(1)}" y="${stripTop + stripH / 2 + 3}"
        text-anchor="middle">${state}</text>`;
    } else if (changed && xa + 3 + est <= W - P) {
      label = `<text class="axis" x="${(xa + 3).toFixed(1)}" y="${stripTop + stripH / 2 + 3}">${state}</text>`;
    } else if (changed && xb - 3 - est >= P) {
      // Near the right edge the outward label would clip, so anchor it at
      // the segment's end and let it run left over the previous segment
      // rather than past the chart.
      label = `<text class="axis" x="${(xb - 3).toFixed(1)}" y="${stripTop + stripH / 2 + 3}"
        text-anchor="end">${state}</text>`;
    }
    return `<rect x="${xa.toFixed(1)}" y="${stripTop}" width="${w.toFixed(1)}" height="${stripH}"
       fill="${dotFill(p.run.integrity)}" opacity="0.75">
       <title>run #${p.run.seq} · ${esc(p.run.recorded_at)}<br/>integrity ${esc(p.run.integrity)}</title></rect>${label}`;
  }).join('');

  // X ticks: first, middle, last. A time on the tick only while the window
  // is short enough that the date alone would not separate the points.
  const withTime = span < 48 * 3600e3;
  const tick = (t) => `<text class="axis" x="${sx(t).toFixed(1)}" y="${H - P + 16}"
      text-anchor="middle">${esc(withTime ? fmtRunTime(t) : fmtRunDay(t))}</text>`;
  const ticks = span === 0 ? tick(t0) : [t0, (t0 + t1) / 2, t1].map(tick).join('');

  const legend = `<div class="trend-legend">
      <span><span class="sw sw-direct"></span>DIRECT</span>
      <span><span class="sw sw-derivative"></span>DERIVATIVE</span>
      <span><span class="sw sw-nomarket"></span>NO-MARKET</span>
    </div>`;

  return `<svg viewBox="0 0 ${W} ${H}" role="img"
      aria-label="Loss against mid over stored runs, with the integrity state of each run">
      ${grid}${thresh}${segments}${dots}${empty}${strip}${ticks}
      <text class="axis" x="${W / 2}" y="${H - 4}" text-anchor="middle">time (UTC) &mdash; each point one stored run</text>
    </svg>${legend}`;
}

// movementChart plots the benchmark-vs-corridor decomposition the runstore
// now separates (#637): one row per consecutive pair, two bars per row —
// the corridor's own move and the benchmark's move — so a reader can see
// whether a loss change came from the reference rate or the corridor. An
// absent percentage is the explicit unknown: no bar is drawn for it and the
// row says so in its tooltip, never a zero-length bar that reads as "no
// move". Painted only from the chart palette (#284), never a severity
// colour.
function movementChart(d) {
  const moves = (d.movements || []).filter(
    m => (m.corridor_pct && m.corridor_pct !== '') ||
         (m.benchmark_pct && m.benchmark_pct !== ''));
  if (!moves.length)
    return `<div class="panel">
      No pair of stored runs established a benchmark or corridor movement
      in this window — at least two runs with a scorable benchmark and a
      priced rung are needed, and nothing is inferred when they are absent.</div>`;

  const rows = moves.slice(-12);
  const W = 640, H = Math.max(140, 44 + rows.length * 30), P = 110;
  const mid = P + (W - P - 24) / 2;
  const half = (W - P - 24) / 2;
  const rowH = (H - 44) / rows.length;

  const num = (s) => {
    if (!isDecimal(s)) return null;
    const n = geometryNumber(s);
    return isNaN(n) ? null : n;
  };
  const parsed = rows.map(m => ({ m, c: num(m.corridor_pct), b: num(m.benchmark_pct) }));
  const vals = [];
  for (const r of parsed) {
    if (r.c !== null) vals.push(r.c);
    if (r.b !== null) vals.push(r.b);
  }
  const maxAbs = Math.max(...vals.map(Math.abs), 0.1);
  const sx = (v) => mid + (v / maxAbs) * half;

  // Zero axis, then min/0/max labels — the axis the two series share.
  const axis = `<line x1="${mid}" y1="30" x2="${mid}" y2="${H - 14}"
      stroke="var(--chart-grid)" stroke-width="1"/>
    <text class="axis" x="${mid}" y="22" text-anchor="middle">0%</text>
    <text class="axis" x="${P}" y="22" text-anchor="start">−${maxAbs.toFixed(2)}%</text>
    <text class="axis" x="${W - 24}" y="22" text-anchor="end">+${maxAbs.toFixed(2)}%</text>`;

  const bars = parsed.map((r, i) => {
    const y = 34 + i * rowH;
    const bh = Math.max(Math.min(rowH * 0.3, 9), 4);
    const label = esc(fmtRunDay(Date.parse(r.m.current_run_at)));
    const parts = [
      `corridor ${r.m.corridor_pct !== undefined && r.m.corridor_pct !== '' ? r.m.corridor_pct + '%' : 'unknown'}`,
      `benchmark ${r.m.benchmark_pct !== undefined && r.m.benchmark_pct !== '' ? r.m.benchmark_pct + '%' : 'unknown'}`,
      `headline change ${r.m.loss_pct_change !== undefined && r.m.loss_pct_change !== '' ? r.m.loss_pct_change + ' pp' : 'unknown'}`,
    ];
    const tip = `<title>${label} UTC<br/>${parts.join('<br/>')}</title>`;
    const rect = (v, yy, fill) => {
      if (v === null) return '';
      const x = sx(v), w = Math.max(Math.abs(x - mid), 1);
      return `<rect x="${(v < 0 ? x : mid).toFixed(1)}" y="${yy.toFixed(1)}"
        width="${w.toFixed(1)}" height="${bh.toFixed(1)}" fill="${fill}">${tip}</rect>`;
    };
    const unknown = (v, yy, xoff) => v !== null ? '' :
      `<text class="axis" x="${(mid + xoff).toFixed(1)}" y="${(yy + bh).toFixed(1)}"
        text-anchor="middle">unknown</text>`;
    return `<text class="axis" x="${P - 6}" y="${y + bh + 4}" text-anchor="end">${label}</text>` +
      rect(r.c, y, 'var(--chart-move-corridor)') +
      rect(r.b, y + bh + 3, 'var(--chart-move-benchmark)') +
      unknown(r.c, y, 0) + unknown(r.b, y + bh + 3, 0);
  }).join('');

  const legend = `<div class="trend-legend">
      <span><span class="sw sw-move-corridor"></span>corridor move</span>
      <span><span class="sw sw-move-benchmark"></span>benchmark move</span>
    </div>`;

  return `<svg viewBox="0 0 ${W} ${H}" role="img"
      aria-label="Corridor and benchmark percent movement between consecutive stored runs, newest twelve pairs">
      ${axis}${bars}
    </svg>${legend}`;
}

function runsTable(runs) {
  const rows = runs.slice().reverse().map(r => {
    const ref = r.reference || {};
    const src = ref.scored_against || ref.source || 'unknown';
    const div = ref.divergence_pct
      ? ` <span class="case">div ${esc(ref.divergence_pct)}%</span>` : '';
    const scored = Boolean(ref.scored_against);
    let floorCell = scored && r.floor_loss_pct ? `${esc(r.floor_loss_pct)}%` : 'not scored';
    let worstCell = scored && r.worst_loss_pct ? `${esc(r.worst_loss_pct)}%` : 'not scored';
    let seqCell = String(r.seq);

    if (scored && r.correction && r.correction.corrected) {
      seqCell = `${r.seq} <span class="case" title="${esc(r.correction.reason)}">[corrected in #${r.correction.corrected_by_seq}]</span>`;
      floorCell = `<del>${esc(r.correction.original_floor_loss_pct || r.floor_loss_pct)}%</del> <strong>${esc(r.correction.corrected_floor_loss_pct)}%</strong>`;
      if (r.correction.corrected_worst_loss_pct) {
        worstCell = `<del>${esc(r.correction.original_worst_loss_pct || r.worst_loss_pct)}%</del> <strong>${esc(r.correction.corrected_worst_loss_pct)}%</strong>`;
      }
    } else if (scored && r.correction && r.correction.is_correction) {
      seqCell = `${r.seq} <span class="case" title="${esc(r.correction.reason)}">[amends #${r.correction.target_seq}]</span>`;
      floorCell = `<strong>${esc(r.floor_loss_pct)}%</strong> <span class="case" title="${esc(r.correction.reason)}">(was <del>${esc(r.correction.original_floor_loss_pct)}%</del>)</span>`;
      if (r.correction.original_worst_loss_pct) {
        worstCell = `<strong>${esc(r.worst_loss_pct)}%</strong> <span class="case">(was <del>${esc(r.correction.original_worst_loss_pct)}%</del>)</span>`;
      }
    }

    return `<tr>
      <td class="num" data-label="Recorded">${esc(r.recorded_at)}</td>
      <td class="num" data-label="#">${seqCell}</td>
      <td class="integrity-cell" data-label="Integrity">${integrityCell(r.integrity, r.depends_on || [])}</td>
      <td class="num" data-label="Floor loss">${floorCell}</td>
      <td class="num" data-label="Worst loss">${worstCell}</td>
      <td data-label="Reference">${esc(src)}${div}</td>
    </tr>`;
  }).join('');

  return `<table>
    <thead><tr>
      <th scope="col">Recorded (UTC)</th><th scope="col">#</th><th scope="col">Integrity</th><th scope="col">Floor loss${helpMark('floor', 'floor loss')}</th><th scope="col">Worst loss</th><th scope="col">Reference</th>
    </tr></thead>
    <tbody>${rows}</tbody>
  </table>`;
}

$('run').addEventListener('click', measure);
// The cancel control (#640): abort the in-flight measurement and say so.
$('cancel-measure').addEventListener('click', () => cancelActiveMeasurement('measurement cancelled'));
$('trend').addEventListener('click', loadTrend);
if ($('direction')) {
  $('direction').addEventListener('change', () => {
    cancelActiveMeasurement('');
    refreshDirectionLabels();
    updateCorridorDetail($('to').value);
    navigationLive = false;
    navigateTo();
  });
}
$('print-report-button').addEventListener('click', async () => {
  await printProvenancePromise;
  window.print();
});

// --- Theme (#287) ------------------------------------------------------------
// Three states: system (follows prefers-color-scheme - the media query in the
// stylesheet does the work), light and dark (explicit, applied via data-theme).
// The choice persists in localStorage and is applied before first paint by the
// inline script in <head>, so a reload lands on the chosen scheme with no
// flash. The control is a native <select>, so it is keyboard reachable and
// its state is text, not colour alone.

function storedTheme() {
  try {
    const v = localStorage.getItem('wayfare-theme');
    return v === 'light' || v === 'dark' ? v : 'system';
  } catch (e) {
    return 'system';
  }
}

function applyTheme(v) {
  if (v === 'light' || v === 'dark') {
    document.documentElement.setAttribute('data-theme', v);
  } else {
    document.documentElement.removeAttribute('data-theme');
  }
  try {
    localStorage.setItem('wayfare-theme', v === 'system' ? '' : v);
  } catch (e) {
    // Storage unavailable (private mode): the choice still applies now, it
    // just does not persist.
  }
}

const theme = $('theme');
if (theme) {
  theme.value = storedTheme();
  theme.addEventListener('change', (e) => applyTheme(e.target.value));
}
$('compare').addEventListener('click', compareCorridors);
if ($('market-structure')) {
  $('market-structure').addEventListener('click', loadMarketStructure);
}
$('out').addEventListener('click', (e) => {
  const btn = e.target.closest('button[data-action]');
  if (!btn || !$('out').contains(btn)) return;
  const action = btn.dataset.action;
  if (action === 'copy-hash') {
    copyText(btn.dataset.hash || '', btn);
  } else if (action === 'download-csv') {
    downloadLadderCSV();
  } else if (action === 'download-json') {
    downloadLadderJSON();
  }
});

async function navigateTo({ write = true } = {}) {
  const to = $('to').value;
  const leg = currentCorridorLeg();
  const sizes = parseSizesInput(readSizes());
  if (!sizes.ok) {
    $('sizes').setAttribute('aria-invalid', 'true');
    $('status').textContent = sizes.error;
    return;
  }
  $('sizes').removeAttribute('aria-invalid');
  $('status').textContent = '';
  if (write) writeURLState({ from: leg.from, to: leg.to, sizes: sizes.norm, live: navigationLive });
  if (navigationLive) {
    await measure();
    return;
  }
  await loadCorridor(to);
}

async function loadCorridor(to) {
  const sizes = parseSizesInput(readSizes());
  const requestId = ++corridorRequest;
  if (!to) {
    setOut(`<div class="panel">${emptyState({
      title: 'No corridor selected',
      body: 'Choose a destination asset above.',
    })}</div>`);
    return;
  }
  const leg = currentCorridorLeg();
  try {
    const r = await fetchWithWake(corridorQuery(to, sizes), 'the corridor');
    const data = await r.json();
    if (!r.ok) throw Object.assign(new Error(data.error || `HTTP ${r.status}`), { code: data.code });
    if (!validCorridorReading(data, to)) throw new Error('The corridor response was incomplete or invalid.');
    saveCorridorReading(to, data);
    if (requestId !== corridorRequest || $('to').value !== to) return;
    if (currentCorridorLeg().isExit !== leg.isExit) return;
    render(data);
    announceResult(data);
  } catch (e) {
    if (requestId !== corridorRequest || $('to').value !== to) return;
    if (currentCorridorLeg().isExit !== leg.isExit) return;
    const cached = readCorridorReading(to);
    if (cached) {
      render(cached.reading, {
        cached: true,
        recordedAt: cached.recorded_at,
        fetchedAt: cached.fetched_at,
      });
      showErrorBanner(`Could not load corridor data: ${esc(e.message)}. Showing cached data (${formatReadingAge(cached.recorded_at)}).`, e.code);
      announce(`Could not load corridor data: ${e.message}. Showing cached reading from ${formatReadingAge(cached.recorded_at)}.`);
    } else if (e.code === 'no_history') {
      // A history-first instance with nothing recorded for this corridor is
      // neither an outage nor a corridor that measured empty: it is an
      // absence the reader can act on, so it gets its own empty state rather
      // than the "could not load" banner (issue #614).
      setOut(`<div class="panel">${emptyState({
        glyph: '⏳',
        title: 'No measurement recorded yet',
        body: 'This instance answers from recorded history, and the scheduler ' +
          'has not recorded a run for this corridor yet. Nothing is measured ' +
          'on request and nothing is borrowed from another corridor. Choose ' +
          'Measure live to take a reading now, or wait for the next sweep.',
      })}</div>`);
      announce('No measurement recorded yet for this corridor. Choose Measure live to take a reading now.');
    } else {
      showErrorBanner(
        `Could not load corridor data: ${esc(e.message)}. If the instance is still waking up, wait a moment and <a href="">reload</a>.`, e.code);
      announce(`Could not load corridor data: ${e.message}. If the instance is still waking up, wait a moment and reload.`);
    }
  }
}

window.addEventListener('popstate', () => {
  const url = readURLState();
  if (!url) {
    navigationLive = false;
    $('sizes').value = '';
    if ($('direction')) $('direction').value = 'entry';
    refreshDirectionLabels();
    $('to').selectedIndex = 0;
  }
  navigateTo({ write: false });
});

// On page load, populate the corridor selector from /api/assets first, then
// fetch the corridor it selected from recorded history (no &live=1) so the
// loading state disappears as soon as the server responds, whether this is a
// cold start or a warm one. A cold start on Render's free tier can take
// ~60 s; the loading panel explains this to the reader.
//
// The fetch happens only when the endpoint actually offered a corridor: there
// is no hardcoded default here. A failed or empty asset list leaves the state
// buildSelector() wrote — "could not load", or "no corridors to measure" — on
// screen instead of silently measuring a corridor the reader was never given
// (issue #290).
(async function boot() {
  fetchChainHeads();
  const thresholdsReady = loadThresholds();
  const ready = await loadAssets();
  await thresholdsReady;
  if (!ready) return;
  const url = readURLState();
  if (url) {
    await navigateTo();
    return;
  }
  await loadCorridor($('to').value);
})().then(() => { bootSettled = true; }, failScript);
