// contrast.mjs — WCAG 2.2 contrast for the UI palette, parsed from source.
//
// Backlog H3, issue #273. This reads the actual custom-property values out of
// the stylesheet rather than re-typing hexes, so the numbers in the audit
// artifact cannot silently drift from the stylesheet they describe. It needs
// only Node — no browser, no network — which is why the colour half of the
// audit is reproducible here even though the browser/AT half is not.
//
//   node contrast.mjs            # print the table
//   node contrast.mjs --json     # also write results/contrast.json
//
// Source: server/app.css. It used to be server/index.html, which held the
// whole stylesheet in a <style> block; the UI was since split into
// index.html / app.css / app.js and this script was not moved with it, so it
// had been resolving every token to null and dying in rgb(). Reading the file
// the tokens actually live in is what makes `npm run contrast` run again.
//
// Schemes: light and dark, and since #892 the same two under
// `prefers-contrast: more`. The contrast layer overrides tokens only, so it
// composes here exactly as it does in the browser — merge it over the scheme
// it strengthens and re-resolve.
//
// Contrast method: WCAG 2.x relative luminance; sRGB over-alpha composite for
// the translucent pairings, whose text sits on a tint, not a solid fill.
// Thresholds: 4.5:1 normal text (1.4.3), 3:1 large text / non-text (1.4.11,
// 1.4.3 large-text) — and 7:1 for text in the `more` schemes, which is the
// AAA floor (1.4.6) #892 asks those two to clear.

import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const here = dirname(fileURLToPath(import.meta.url));
const css = readFileSync(join(here, '..', '..', '..', 'server', 'app.css'), 'utf8');

// Grab every `name: value;` declaration from a CSS block into a map.
//
// Comments are stripped first, and that is not tidiness. The token prose names
// roles by name — "deliberately distinct from --ok/--warn/--bad: NO-MARKET must
// not read as failure" — and without the strip that sentence parsed as a
// declaration of --bad whose value ran to the next semicolon, so --bad resolved
// through --structural-direct to the ink colour and this script reported the
// unusable verdict at 17.85:1 in light instead of 6.47:1. server's
// ui_tokens_test.go strips comments for the same reason.
const parseTokens = (block) => {
  const map = {};
  const re = /(--[a-z0-9-]+)\s*:\s*([^;]+);/g;
  let m;
  const body = block.replace(/\/\*[\s\S]*?\*\//g, '');
  while ((m = re.exec(body))) map[m[1]] = m[2].trim();
  return map;
};

// The light :root is the first block; dark is inside the colour-scheme media
// query and only overrides primitives. Merging lets a primitive added to light
// fall through when dark does not redefine it.
//
// Each slice is bounded by the block that follows it, so a token added to one
// block cannot leak into the next — which is how the `more` overrides stay out
// of the two baseline schemes they are measured against.
const contrastAt = css.indexOf('@media (prefers-contrast: more)');
if (contrastAt < 0) throw new Error('the prefers-contrast layer is missing from server/app.css');

const lightBlock = css.slice(css.indexOf(':root {'), css.indexOf('@media (prefers-color-scheme'));
const darkBlock = css.slice(css.indexOf('prefers-color-scheme: dark'), contrastAt);
const contrastBlock = css.slice(contrastAt);
// Inside the contrast layer the light overrides come first, then the nested
// colour-scheme query holds the dark ones.
const contrastDarkAt = contrastBlock.indexOf('@media (prefers-color-scheme: dark)');
if (contrastDarkAt < 0) throw new Error('the prefers-contrast layer has no dark half');
const contrastLightTokens = parseTokens(contrastBlock.slice(0, contrastDarkAt));
const contrastDarkTokens = parseTokens(contrastBlock.slice(contrastDarkAt));

const lightTokens = parseTokens(lightBlock);
const darkTokens = { ...lightTokens, ...parseTokens(darkBlock) };
// `more` is a token-only layer over the scheme beneath it, so it composes by
// merging — the same thing the cascade does at computed-value time.
const lightMoreTokens = { ...lightTokens, ...contrastLightTokens };
const darkMoreTokens = { ...darkTokens, ...contrastLightTokens, ...contrastDarkTokens };

const TOKENS = {
  light: lightTokens,
  dark: darkTokens,
  'light-more': lightMoreTokens,
  'dark-more': darkMoreTokens,
};
// A `more` scheme is held to the AAA text floor; the baselines keep AA.
const NEEDS = { text: 4.5, 'non-text': 3 };
const NEEDS_MORE = { text: 7, 'non-text': 3 };

// Resolve a custom property through its var() chain to a hex literal,
// compositing rgba values over the panel background.
const hex = (scheme, name, bgRef = '--panel') => {
  const tokens = TOKENS[scheme];
  let value = tokens[name];
  if (!value && name === '--availability-undetermined') {
    value = tokens['--unknown'] || tokens['--neutral'];
  }
  const seen = new Set();
  while (value && !value.startsWith('#') && !value.startsWith('rgba')) {
    const ref = value.match(/var\((--[a-z0-9-]+)/);
    if (!ref || seen.has(ref[1])) break;
    seen.add(ref[1]);
    value = tokens[ref[1]];
  }
  if (!value) return null;
  if (value.startsWith('#')) return value;
  const m = value.match(/rgba\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*([\d.]+)\s*\)/);
  if (m) {
    const [r, g, b] = [parseInt(m[1], 10), parseInt(m[2], 10), parseInt(m[3], 10)];
    const alpha = parseFloat(m[4]);
    const bgHex = hex(scheme, bgRef, null) || (scheme.startsWith('dark') ? '#0F172A' : '#FFFFFF');
    const bgRgb = rgb(bgHex);
    return '#' + [r, g, b].map((c, i) => Math.round(c * alpha + bgRgb[i] * (1 - alpha)).toString(16).padStart(2, '0')).join('');
  }
  return null;
};

const rgb = (h) => {
  h = h.replace('#', '');
  if (h.length === 3) h = h.split('').map((c) => c + c).join('');
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16));
};
const chan = (c) => { c /= 255; return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4; };
const lum = (h) => { const [r, g, b] = rgb(h); return 0.2126 * chan(r) + 0.7152 * chan(g) + 0.0722 * chan(b); };
const ratio = (a, b) => { const x = lum(a), y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
const over = (fg, alpha, bg) => {
  const f = rgb(fg), g = rgb(bg);
  return '#' + f.map((c, i) => Math.round(c * alpha + g[i] * (1 - alpha)).toString(16).padStart(2, '0')).join('');
};

// name, foreground token, background (token | {mix:[token,alpha]}), role.
const PAIRINGS = [
  ['body / headings (ink on panel)', '--ink', '--panel', 'text'],
  ['.sub .meta th .axis (muted on panel)', '--muted', '--panel', 'text'],
  ['.v-poor .cs-derivative (warn on panel)', '--warn', '--panel', 'text'],
  ['.v-good .v-fair .rec-some (ok on panel)', '--ok', '--panel', 'text'],
  ['.err .rec-none .v-unusable (bad on panel)', '--bad', '--panel', 'text'],
  ['.f-pass .b-direct (ok on ok-soft)', '--ok', '--ok-soft', 'text'],
  ['.f-fail .b-nomarket (bad on bad-soft)', '--bad', '--bad-soft', 'text'],
  ['.f-unknown .m-state (neutral on neutral-tint)', '--unknown', '--unknown-soft', 'text'],
  ['.b-derivative (warn on 12% warn over panel)', '--warn', { mix: ['--warn', 0.12, '--panel'] }, 'text'],
  ['.provenance RECORDED banner (warn on 10% warn over bg)', '--warn', { mix: ['--warn', 0.10, '--bg'] }, 'text'],
  ['empty-state glyph (neutral on panel, non-text)', '--availability-undetermined', '--panel', 'non-text'],
  ['panel border vs panel (non-text)', '--border', '--panel', 'non-text'],
];

const bgOf = (scheme, bg) => (typeof bg === 'string' ? hex(scheme, bg) : over(hex(scheme, bg.mix[0]), bg.mix[1], hex(scheme, bg.mix[2])));

const out = [];
for (const scheme of Object.keys(TOKENS)) {
  const needs = scheme.endsWith('-more') ? NEEDS_MORE : NEEDS;
  for (const [name, fg, bg, role] of PAIRINGS) {
    const r = ratio(hex(scheme, fg), bgOf(scheme, bg));
    const need = needs[role];
    out.push({ scheme, element: name, ratio: +r.toFixed(2), need, pass: r >= need });
  }
}

for (const row of out) {
  const flag = row.pass ? 'pass' : 'FAIL';
  console.log(`${row.scheme.padEnd(10)} ${row.ratio.toFixed(2).padStart(6)} (need ${row.need}) ${flag.padEnd(4)} ${row.element}`);
}

const failed = out.filter((r) => !r.pass);
const moreFailed = failed.filter((r) => r.scheme.endsWith('-more'));
const baselineFailed = failed.filter((r) => !r.scheme.endsWith('-more'));

console.log(`\n${out.length - failed.length}/${out.length} pairings pass`);
if (moreFailed.length) {
  console.log('\nFAILING under prefers-contrast: more (#892 requires 7:1 for text):');
  for (const r of moreFailed) console.log(`  ${r.scheme} ${r.element} — ${r.ratio} < ${r.need}`);
}
if (baselineFailed.length) {
  // These are the margins docs/qa/artifacts/286-token-contrast.md audited and
  // left in place: #286 was a design handoff and explicitly did not change the
  // production palette. They are reported, not gated, because #892 raises the
  // `more` schemes and does not touch the defaults — gating on them here would
  // fail the command for a state the repository has already accepted.
  console.log('\nKnown baseline gaps (pre-existing, audited in docs/qa/artifacts/286-token-contrast.md):');
  for (const r of baselineFailed) console.log(`  ${r.scheme} ${r.element} — ${r.ratio} < ${r.need}`);
}

if (process.argv.includes('--json')) {
  mkdirSync(join(here, 'results'), { recursive: true });
  writeFileSync(join(here, 'results', 'contrast.json'), JSON.stringify({
    generatedFrom: 'server/app.css', method: 'WCAG 2.x relative luminance',
    schemes: Object.keys(TOKENS), thresholds: { baseline: NEEDS, more: NEEDS_MORE },
    results: out,
  }, null, 2) + '\n');
  console.log('\nwrote results/contrast.json');
}

// The `more` schemes are a gate: #892 states them as a contract, and a palette
// edit that drops one below 7:1 should fail the command rather than print a
// number nobody reads. The baseline gaps above are reported and not gated, for
// the reason given there.
process.exit(moreFailed.length ? 1 : 0);
