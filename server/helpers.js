// helpers.js holds the UI's pure helpers (#643): no DOM, no storage, no
// network. The page loads it as a classic script before app.js, so every
// name below is a global app.js uses as before. Node loads the same file
// through the CommonJS guard at the bottom, so server/helpers.test.js can
// unit-test the logic with `node --test` and no npm dependencies.
//
// Keep this file free of `document`, `window`, `localStorage` and `fetch`:
// anything that needs them stays in app.js.

const esc = (s) => String(s).replace(/[&<>"']/g, c => (
  {'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));

// --- decimal strings, never binary floating point (issue #699) ---------------
//
// The server publishes money and percentage figures as decimal strings, and
// CONTRIBUTING's invariant is that no binary floating point touches money.
// Parsing one with parseFloat and comparing the result mis-orders values whose
// difference is below double precision, and rounds a displayed figure away from
// the verdict it sits beside (#83). These helpers keep the digits.

const DECIMAL_RE = /^[+-]?\d+(\.\d+)?$/;

// isDecimal reports whether s is a plain decimal string.
const isDecimal = (s) => typeof s === 'string' && DECIMAL_RE.test(s);

function compareDigits(a, b) {
  const x = a.replace(/^0+(?=\d)/, '');
  const y = b.replace(/^0+(?=\d)/, '');
  if (x.length !== y.length) return x.length < y.length ? -1 : 1;
  return x === y ? 0 : x < y ? -1 : 1;
}

// compareDecimalStrings orders two decimal strings: -1, 0 or 1. Values of
// different scale compare equal, so "1.50" and "1.5" are the same number, and
// "-0" is zero rather than less than it.
function compareDecimalStrings(a, b) {
  if (!isDecimal(a) || !isDecimal(b)) return String(a).localeCompare(String(b));
  const signA = a[0] === '-' ? -1 : 1;
  const signB = b[0] === '-' ? -1 : 1;
  const [ia, fa = ''] = a.replace(/^[+-]/, '').split('.');
  const [ib, fb = ''] = b.replace(/^[+-]/, '').split('.');
  const zeroA = /^0*$/.test(ia) && /^0*$/.test(fa);
  const zeroB = /^0*$/.test(ib) && /^0*$/.test(fb);
  if (zeroA && zeroB) return 0;
  if (signA !== signB) return signA < signB ? -1 : 1;
  const width = Math.max(fa.length, fb.length);
  const cmp =
    compareDigits(ia, ib) || compareDigits(fa.padEnd(width, '0'), fb.padEnd(width, '0'));
  return signA * cmp;
}

// roundDecimal2 rounds a decimal string to two places, half-up, working on the
// digits. The result is a string, so the figure it is shown beside and the
// figure displayed still denote the same value at display precision.
function roundDecimal2(s) {
  if (!isDecimal(s)) return s;
  const negative = s[0] === '-';
  const body = s.replace(/^[+-]/, '');
  const [whole, frac = ''] = body.split('.');
  const keep = (frac + '00').slice(0, 2);
  const rounded = frac.length > 2 && Number(frac[2]) >= 5;
  let digits = whole + keep;
  if (rounded) {
    const arr = digits.split('');
    let i = arr.length - 1;
    while (i >= 0) {
      const next = arr[i] === '9' ? 0 : Number(arr[i]) + 1;
      arr[i] = String(next);
      if (next !== 0) break;
      i--;
    }
    if (i < 0) arr.unshift('1');
    digits = arr.join('');
  }
  const cut = digits.length - 2;
  const out = `${(digits.slice(0, cut) || '0').replace(/^0+(?=\d)/, '')}.${digits.slice(cut)}`;
  const isZero = /^0+\.0+$/.test(out);
  return `${negative && !isZero ? '-' : ''}${out}`;
}

// geometryNumber converts a decimal string for drawing only: chart coordinates
// are pixels, which is the one place a float is the right type. It is never used
// for a comparison, a verdict or a displayed figure.
const geometryNumber = (s) => {
  const n = Number(s);
  return Number.isFinite(n) ? n : NaN;
};

// formatPct rounds a loss percentage for display, on the digits.
const formatPct = (s) => (isDecimal(s) ? roundDecimal2(s) : s);

const MAX_SIZES = 24;

const CORRIDOR_CACHE_PREFIX = 'wayfare:corridor-reading:v1:';

function corridorCacheKey(code) {
  if (typeof isExitDirection === 'function' && isExitDirection() && settlementCode) {
    return `${CORRIDOR_CACHE_PREFIX}${encodeURIComponent(`${code}\u2192${settlementCode}`)}`;
  }
  return `${CORRIDOR_CACHE_PREFIX}${encodeURIComponent(code)}`;
}

function readingRecordedAt(data) {
  return data.live === false ? data.stale?.recorded_at : data.measured_at;
}

function validTimestamp(value) {
  return typeof value === 'string' && /(?:Z|[+-]\d\d:\d\d)$/i.test(value) &&
    Number.isFinite(Date.parse(value));
}

function validCorridorReading(data, code) {
  if (!data || typeof data !== 'object' || Array.isArray(data) ||
      data.receive_asset?.code !== code || typeof data.send_asset?.code !== 'string' ||
      !data.send_asset.code || typeof data.integrity !== 'string' ||
      typeof data.finding !== 'string' || typeof data.live !== 'boolean' ||
      !Array.isArray(data.rungs) || data.rungs.length === 0 ||
      !validTimestamp(data.measured_at)) {
    return false;
  }
  if (!data.live && (!data.stale || !validTimestamp(data.stale.recorded_at))) return false;
  return true;
}

// Keep the server's humanAge buckets and labels for browser-cached readings.
function formatReadingAge(recordedAt) {
  const seconds = Math.max(0, Math.floor((Date.now() - Date.parse(recordedAt)) / 1000));
  if (seconds < 60) return 'just now';
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ago`;
  if (seconds < 48 * 3600) return `${Math.floor(seconds / 3600)}h ago`;
  return `${Math.floor(seconds / 86400)}d ago`;
}

// evidenceSource renders an evidence source, linking it only when it is an
// http(s) URL. Sources are also account IDs and TOML field paths, which must
// stay text; and a javascript: or data: "source" must never become a link.
// Links open in a new tab with rel=noopener so the opened page cannot reach
// back into this one.
function evidenceSource(source) {
  const text = String(source ?? '');
  let url;
  try { url = new URL(text); } catch (e) { return esc(text); }
  if (url.protocol !== 'https:' && url.protocol !== 'http:') return esc(text);
  return `<a href="${esc(url.href)}" target="_blank" rel="noopener noreferrer">${esc(text)}</a>`;
}

const DEFAULT_SIZES_STR = '0.1,1,5,10,25,50,100,250,500,1000,2500,5000';

// corridorQuery is the one builder for measurement requests. The default
// ladder is the API default, so spelling it out would only make shared URLs
// longer and risk drifting from the server's canonical sizes.
function corridorQuery(to, sizes, live = false) {
  const q = new URLSearchParams({ to });
  if (sizes && sizes.ok && sizes.norm !== DEFAULT_SIZES_STR) {
    if (sizes.norm) q.set('sizes', sizes.norm);
  }
  if (live) q.set('live', '1');
  // The page globals only exist in the browser; the guard keeps this pure
  // for node --test, where an exit-direction request cannot arise.
  if (typeof isExitDirection === 'function' && isExitDirection() && !compareFetching &&
      settlementCode && to === $('to')?.value) {
    q.set('from', to);
    q.set('to', settlementCode);
  }
  return `/api/corridor?${q}`;
}

// parseSizesInput mirrors the server's positive-decimal and 24-size limits.
// Invalid values are explained before any request is sent.
function parseSizesInput(raw) {
  if (raw === '') return { ok: true, norm: '' };
  const parts = raw.split(',');
  if (parts.length > MAX_SIZES) {
    return { ok: false, norm: '', error: `At most ${MAX_SIZES} sizes can be measured in one request.` };
  }
  for (const part of parts) {
    const size = part.trim();
    if (size === '') continue;
    if (!isDecimal(size)) {
      return { ok: false, norm: '', error: `“${size}” is not a decimal number.` };
    }
    if (compareDecimalStrings(size, '0') <= 0) {
      return { ok: false, norm: '', error: 'Every size must be a positive amount.' };
    }
  }
  const norm = parts.map(part => part.trim()).filter(Boolean).join(',');
  return { ok: true, norm };
}

function csvCell(val) {
  if (val === null || val === undefined) return '';
  const s = String(val);
  if (s.includes(',') || s.includes('"') || s.includes('\n') || s.includes('\r')) {
    return `"${s.replace(/"/g, '""')}"`;
  }
  return s;
}

// Glossary help links (issue #641). The glossary lives in the repository and
// GitHub renders each heading as a stable anchor, so a label in the UI can
// point straight at the definition of the state beside it. Every label a
// reader could misread - a verdict grade, an integrity state, the reference
// agreement, the floor loss - carries one; the anchor is the heading's slug,
// and ui_glossary_test.go checks each anchor the UI links to has a matching
// heading in docs/glossary.md.
const GLOSSARY_BASE = 'https://github.com/Wayfare-labs/wayfare/blob/main/docs/glossary.md';

// helpLink renders the small "what's this?" link. The visible text is short so
// it does not crowd the figure; the accessible name names the term, so a
// screen reader hears what the link explains rather than a page of identical
// "what's this?" links.
function helpLink(anchor, label) {
  return ` <a class="help-link" href="${GLOSSARY_BASE}#${esc(anchor)}"
    target="_blank" rel="noopener noreferrer"
    title="What does ${esc(label)} mean? Open the glossary definition.">what&rsquo;s this?<span class="sr-only">: ${esc(label)} in the glossary</span></a>`;
}

// helpMark is the compact form for a table cell: a single "?" whose accessible
// name still spells out the term. A row of full "what's this?" links would
// overpower the figures they sit beside.
function helpMark(anchor, label) {
  return ` <a class="help-link" href="${GLOSSARY_BASE}#${esc(anchor)}"
    target="_blank" rel="noopener noreferrer"
    title="What does ${esc(label)} mean? Open the glossary definition."
    aria-label="What does ${esc(label)} mean? Opens the glossary.">?</a>`;
}

// corridorStreamURL is the streaming twin of corridorQuery(to, sizes): the same
// request, to the endpoint that sends each rung as it prices (#639). The stream
// is always live, so it is built without the live flag, which the endpoint
// does not accept.
function corridorStreamURL(to, sizes) {
  return corridorQuery(to, sizes, false).replace('/api/corridor?', '/api/corridor/stream?');
}

// parseSSE reads one buffer of Server-Sent Events and returns the complete
// frames plus the unconsumed remainder. Frames are separated by a blank line;
// only `event:` and `data:` are used. A comment frame (a line starting ":")
// carries no data - it is the server's heartbeat that the stream is live - and
// is dropped here rather than surfaced.
function parseSSE(buffer) {
  const frames = buffer.split('\n\n');
  const rest = frames.pop();
  const events = [];
  for (const frame of frames) {
    let name = 'message';
    let data = '';
    for (const line of frame.split('\n')) {
      if (line.startsWith('event:')) name = line.slice(6).trim();
      else if (line.startsWith('data:')) data += line.slice(5).trim();
    }
    if (data === '') continue;
    let parsed;
    try { parsed = JSON.parse(data); } catch (err) { continue; }
    events.push({ name, data: parsed });
  }
  return { events, rest };
}

/* global module */
if (typeof module === 'object' && module.exports) {
  module.exports = {
    esc,
    DECIMAL_RE,
    isDecimal,
    compareDigits,
    compareDecimalStrings,
    roundDecimal2,
    geometryNumber,
    formatPct,
    MAX_SIZES,
    CORRIDOR_CACHE_PREFIX,
    corridorCacheKey,
    readingRecordedAt,
    validTimestamp,
    validCorridorReading,
    formatReadingAge,
    evidenceSource,
    DEFAULT_SIZES_STR,
    corridorQuery,
    parseSizesInput,
    csvCell,
    GLOSSARY_BASE,
    helpLink,
    helpMark,
    corridorStreamURL,
    parseSSE,
  };
}
