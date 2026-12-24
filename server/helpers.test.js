// Unit tests for the UI's pure helpers (#643). Run with:
//   node --test server/
// Node's built-in runner and assert only: no npm dependencies.
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const h = require('./helpers.js');

test('esc escapes every HTML-significant character', () => {
  assert.equal(h.esc(`<a href="x" onclick='y'>&</a>`),
    '&lt;a href=&quot;x&quot; onclick=&#39;y&#39;&gt;&amp;&lt;/a&gt;');
  assert.equal(h.esc(42), '42');
});

test('isDecimal accepts plain decimals only', () => {
  for (const ok of ['0', '-1', '+2.5', '0012.3400']) assert.ok(h.isDecimal(ok), ok);
  for (const bad of ['', '1.', '.5', '1e3', 'NaN', '1,000', 5, null]) assert.ok(!h.isDecimal(bad), String(bad));
});

test('compareDecimalStrings orders on the digits, not floats', () => {
  assert.equal(h.compareDecimalStrings('1.50', '1.5'), 0);
  assert.equal(h.compareDecimalStrings('-0', '0.000'), 0);
  assert.equal(h.compareDecimalStrings('9', '10'), -1);
  assert.equal(h.compareDecimalStrings('-10', '-9'), -1);
  assert.equal(h.compareDecimalStrings('-1', '1'), -1);
  // Differs below double precision: parseFloat would call these equal.
  assert.equal(h.compareDecimalStrings('0.30000000000000000001', '0.3'), 1);
  assert.equal(h.compareDecimalStrings('12345678901234567890.1', '12345678901234567890.0'), 1);
});

test('roundDecimal2 rounds half-up on the digits', () => {
  assert.equal(h.roundDecimal2('1.005'), '1.01');
  assert.equal(h.roundDecimal2('1.004'), '1.00');
  assert.equal(h.roundDecimal2('9.995'), '10.00');
  assert.equal(h.roundDecimal2('-0.004'), '0.00');
  assert.equal(h.roundDecimal2('-2.345'), '-2.35');
  assert.equal(h.roundDecimal2('7'), '7.00');
  assert.equal(h.roundDecimal2('n/a'), 'n/a');
  assert.equal(h.formatPct('25.104'), '25.10');
  assert.equal(h.formatPct('unknown'), 'unknown');
});

test('parseSizesInput mirrors the server limits', () => {
  assert.deepEqual(h.parseSizesInput(''), { ok: true, norm: '' });
  assert.deepEqual(h.parseSizesInput(' 1, 5 ,, 10 '), { ok: true, norm: '1,5,10' });
  assert.equal(h.parseSizesInput('1,abc').ok, false);
  assert.match(h.parseSizesInput('1,abc').error, /not a decimal/);
  assert.match(h.parseSizesInput('0').error, /positive/);
  assert.match(h.parseSizesInput('-1').error, /positive/);
  const tooMany = Array.from({ length: h.MAX_SIZES + 1 }, (_, i) => String(i + 1)).join(',');
  assert.match(h.parseSizesInput(tooMany).error, new RegExp(`At most ${h.MAX_SIZES}`));
  const max = Array.from({ length: h.MAX_SIZES }, (_, i) => String(i + 1)).join(',');
  assert.equal(h.parseSizesInput(max).ok, true);
});

test('corridorQuery omits the default ladder and adds live only when asked', () => {
  assert.equal(h.corridorQuery('NGNC', { ok: true, norm: h.DEFAULT_SIZES_STR }), '/api/corridor?to=NGNC');
  assert.equal(h.corridorQuery('NGNC', { ok: true, norm: '1,5' }), '/api/corridor?to=NGNC&sizes=1%2C5');
  assert.equal(h.corridorQuery('NGNC', { ok: false, norm: '' }), '/api/corridor?to=NGNC');
  assert.equal(h.corridorQuery('KES', null, true), '/api/corridor?to=KES&live=1');
});

test('evidenceSource links only http(s) URLs', () => {
  assert.match(h.evidenceSource('https://example.org/.well-known/stellar.toml'),
    /^<a href="https:\/\/example\.org\/\.well-known\/stellar\.toml" target="_blank" rel="noopener noreferrer">/);
  assert.equal(h.evidenceSource('javascript:alert(1)'), 'javascript:alert(1)');
  assert.equal(h.evidenceSource('data:text/html,<b>x</b>'), 'data:text/html,&lt;b&gt;x&lt;/b&gt;');
  assert.equal(h.evidenceSource('GABC…XYZ'), 'GABC…XYZ');
  assert.equal(h.evidenceSource(undefined), '');
});

test('csvCell quotes only when needed', () => {
  assert.equal(h.csvCell(null), '');
  assert.equal(h.csvCell('plain'), 'plain');
  assert.equal(h.csvCell('a,b'), '"a,b"');
  assert.equal(h.csvCell('say "hi"'), '"say ""hi"""');
  assert.equal(h.csvCell('line\nbreak'), '"line\nbreak"');
});

test('offline cache validation rejects malformed readings', () => {
  const good = {
    receive_asset: { code: 'NGNC' }, send_asset: { code: 'USDC' },
    integrity: 'DIRECT', finding: 'ok', live: true, rungs: [{}],
    measured_at: '2026-12-20T10:00:00Z',
  };
  assert.equal(h.validCorridorReading(good, 'NGNC'), true);
  assert.equal(h.validCorridorReading(good, 'KES'), false);
  assert.equal(h.validCorridorReading({ ...good, rungs: [] }, 'NGNC'), false);
  assert.equal(h.validCorridorReading({ ...good, measured_at: '2026-12-20T10:00:00' }, 'NGNC'), false);
  assert.equal(h.validCorridorReading({ ...good, live: false }, 'NGNC'), false);
  const stale = { ...good, live: false, stale: { recorded_at: '2026-12-19T10:00:00+01:00' } };
  assert.equal(h.validCorridorReading(stale, 'NGNC'), true);
  assert.equal(h.readingRecordedAt(stale), '2026-12-19T10:00:00+01:00');
  assert.equal(h.readingRecordedAt(good), '2026-12-20T10:00:00Z');
  assert.equal(h.validCorridorReading([], 'NGNC'), false);
  assert.equal(h.corridorCacheKey('A B'), 'wayfare:corridor-reading:v1:A%20B');
});

test('formatReadingAge keeps the server humanAge buckets', (t) => {
  const now = Date.parse('2026-12-20T12:00:00Z');
  t.mock.method(Date, 'now', () => now);
  const ago = (s) => h.formatReadingAge(new Date(now - s * 1000).toISOString());
  assert.equal(ago(30), 'just now');
  assert.equal(ago(5 * 60), '5m ago');
  assert.equal(ago(3 * 3600), '3h ago');
  assert.equal(ago(47 * 3600), '47h ago');
  assert.equal(ago(3 * 86400), '3d ago');
  assert.equal(h.formatReadingAge('2026-12-21T00:00:00Z'), 'just now'); // future clamps
});

test('helpers.js stays free of browser-only APIs', () => {
  const src = require('node:fs').readFileSync(require('node:path').join(__dirname, 'helpers.js'), 'utf8')
    .split('\n').filter((l) => !l.trim().startsWith('//')).join('\n');
  for (const api of ['document.', 'window.', 'localStorage', 'fetch(', 'location.']) {
    assert.ok(!src.includes(api), `helpers.js uses ${api}`);
  }
});

test('parseSSE returns whole frames and keeps the unfinished remainder', () => {
  const { events, rest } = h.parseSSE(
    ': wayfare live measurement\n\n' +
    'event: start\ndata: {"total_rungs":3}\n\n' +
    'event: rung\ndata: {"index":0}\n\n' +
    'event: fin');
  assert.deepEqual(events, [
    { name: 'start', data: { total_rungs: 3 } },
    { name: 'rung', data: { index: 0 } },
  ]);
  assert.equal(rest, 'event: fin');
});

test('parseSSE drops frames with no data or with data that is not JSON', () => {
  const { events } = h.parseSSE('event: x\n\nevent: y\ndata: not json\n\nevent: z\ndata: {"ok":true}\n\n');
  assert.deepEqual(events, [{ name: 'z', data: { ok: true } }]);
});

test('corridorStreamURL is the corridor query on the stream endpoint, without live', () => {
  const sizes = h.parseSizesInput('10,100');
  const url = h.corridorStreamURL('NGNC', sizes);
  assert.ok(url.startsWith('/api/corridor/stream?'), url);
  assert.ok(url.includes('to=NGNC'), url);
  assert.ok(url.includes('sizes='), url);
  assert.ok(!url.includes('live='), url);
});

test('glossary links name the term and open outside the page safely', () => {
  const link = h.helpLink('verdict', 'GOOD');
  assert.ok(link.includes(`${h.GLOSSARY_BASE}#verdict`));
  assert.ok(link.includes('rel="noopener noreferrer"'));
  assert.ok(link.includes('GOOD in the glossary'));
  assert.ok(h.helpMark('floor', 'floor loss').includes('aria-label="What does floor loss mean?'));
});
