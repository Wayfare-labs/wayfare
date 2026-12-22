# prefers-contrast: more — issue #892

Checked 2026-12-21 against `server/app.css` at
`63eb858fa7da898b6d90be1e9d99149b1ac961e3` (source SHA-256 `e461707062541e017f67d797e75828d97b80973c1702e8526163ca9586c7f159`;
checkout-byte specific, so an LF/CRLF change alters it). Backlog **#228**;
builds on #281 (token layers), #283 and the audit in
[286-token-contrast.md](286-token-contrast.md).

This records what the contrast layer measures. It is not a claim that the
application is WCAG AAA: it covers the token palette and the offline style
specimens, not live API responses, full-page reading order or assistive
technology.

## What the layer is

`@media (prefers-contrast: more)` in `server/app.css`, overriding **tokens
only** — no rule bodies, no new rules, no layout difference. A reader who asks
the OS for more contrast sees the same interface painted from a palette that
clears **7:1** for text (WCAG 1.4.6) instead of 4.5:1, with every translucent
fill in the token layer made opaque.

`server/ui_prefers_contrast_test.go` pins that property: it balances the
query's braces, and fails if any declaration inside is not a custom property or
any selector inside is not a `:root` form.

## Reproduce

```sh
cd docs/qa/browser
npm ci --ignore-scripts
node contrast.mjs --json
node token-contrast.mjs --executable=/path/to/chrome
```

`node contrast.mjs` resolves the tokens itself and needs no browser.
`token-contrast.mjs` drives real specimens and is the authority on anything
involving the cascade or alpha compositing, because the browser resolves those
rather than this project predicting them.

Both scripts previously read `server/index.html`, which held the whole
stylesheet in a `<style>` block before the UI was split into
`index.html` / `app.css` / `app.js`. Neither was moved with it:
`contrast.mjs` resolved every token to `null` and died in `rgb()`, and
`token-contrast.mjs` threw on the missing `<style>`. Both now read
`server/app.css`, which is what makes `npm run contrast` run again.

## Token-resolved figures (contrast.mjs)

WCAG 2.x relative luminance, sRGB over-alpha compositing for the tinted
pairings. Baselines need 4.5:1 text / 3:1 non-text; the `more` schemes need
**7:1** text / 3:1 non-text. ✗ marks a pairing below its own threshold.

| Pairing | Role | light | light `more` | dark | dark `more` |
|---|---|---|---|---|---|
| body / headings (ink on panel) | text | 17.85 | 17.85 | 17.06 | 17.85 |
| .sub .meta th .axis (muted on panel) | text | 7.58 | 14.68 | 12.02 | 14.48 |
| .v-poor .cs-derivative (warn on panel) | text | 4.92 | 10.85 | 12.38 | 12.38 |
| .v-good .v-fair .rec-some (ok on panel) | text | 5.47 | 9.41 | 11.71 | 11.71 |
| .err .rec-none .v-unusable (bad on panel) | text | 6.47 | 9.19 | 9.41 | 9.41 |
| .f-pass .b-direct (ok on ok-soft) | text | 4.83 | 8.30 | 9.08 | 10.89 |
| .f-fail .b-nomarket (bad on bad-soft) | text | 5.30 | 7.52 | 8.78 | 9.36 |
| .f-unknown .m-state (neutral on neutral-tint) | text | 8.40 | 11.91 | 9.54 | 10.44 |
| .b-derivative (warn on 12% warn over panel) | text | **4.20** ✗ | 8.81 | 9.50 | 9.50 |
| .provenance RECORDED (warn on 10% warn over bg) | text | **4.14** ✗ | 8.71 | 11.85 | 11.85 |
| empty-state glyph (neutral on panel) | non-text | 10.35 | 14.68 | 12.02 | 12.02 |
| panel border vs panel | non-text | **1.48** ✗ | 7.58 | **1.72** ✗ | 6.96 |

**light `more`: 12/12 pass, lowest text 7.52:1.
dark `more`: 12/12 pass, lowest text 9.36:1.**

The two acceptance figures #892 names:

| | light | light `more` | dark | dark `more` |
|---|---|---|---|---|
| Body text | 17.85 | **17.85** | 17.06 | **17.85** |
| Muted text | 7.58 | **14.68** | 12.02 | **14.48** |

Raw: [results/contrast.json](../browser/results/contrast.json).

## Browser-measured figures (token-contrast.mjs)

Chromium **159.0.8154.113**, Playwright from the committed lockfile, no new
dependencies. Browser requests are aborted, fonts and scripts included. The
specimens carry state names and explanatory text, never invented corridor
figures or API responses.

`prefers-contrast` is emulated with Playwright's own
`emulateMedia({ contrast })`, so the browser applies the layer — cascade,
`color-mix`, ancestor alpha compositing and all — rather than this project
predicting what it would do. Every combination is measured twice, at
`no-preference` and at `more`: 2 OS schemes × 3 theme settings × 16 width
boundaries × 2 contrast modes = 96 combinations, 1392 text samples per mode.

| Contrast mode | Samples passing | Threshold | Lowest |
|---|---|---|---|
| `no-preference` | 1232 / 1392 | 4.5:1 | 1.80:1 (pass chip on row, dark) |
| `more` | **1392 / 1392** | **7:1** | **7.52:1** (fail chip on row) |

Under `more`, all six OS/theme combinations report *all pass* at every width.

The 160 `no-preference` failures are unchanged by this layer — the count was
1232/1392 before it and 1232/1392 after — so the default palette is untouched.
They are the margins #286 audited and deliberately left: #286 was a design
handoff that did not change the production palette.

Raw: [results/token-contrast.json](../browser/results/token-contrast.json).

## What the layer changed beyond the issue's list

#892 names muted text, lines, focus and translucent fills. Two more moved,
both because the browser measurement showed the listed changes alone would not
have been enough.

**The finding chips and selector states paint from primitives.**
`.f-pass`, `.f-fail`, `.f-unknown` and `.cs-nomarket` use
`--success`, `--critical`, `--neutral` and `--structural-nomarket` —
not the `--ok` / `--bad` aliases the dark block re-specifies. On dark they
were therefore drawing a light-scheme foreground on a dark tint: **1.80:1** for
the pass chip, measured. That is a defect of its own and predates this layer.
Raising the page around a chip that stayed unreadable would have been the wrong
half of the job, so `more` raises those primitives too. The three structural
states stay three distinct values on one grey ramp — DIRECT, DERIVATIVE and
NO-MARKET are different states, not shades of one, and a test pins that.

**`--accent` is link text.** `a.to-table` and the cost-disclosure
`summary` take their colour from it, and the default teal is the weakest text
on the light page at **2.54:1** — below even the 4.5:1 baseline. The whole teal
ramp moves under `more` so the accent, the focus outline and the corridor
movement series stay one colour.

## Known gaps and caveats

- **The baseline failures above are not fixed.** This layer raises `more`
  and does not touch the defaults. `npm run contrast` therefore reports them
  and exits 0; it exits 1 only when a `more` pairing drops below its
  threshold, because that is the contract #892 states.
- **Two `contrast.mjs` pairings model rule bodies that have since changed.**
  `.b-derivative` is listed as warn on a 12% warn tint, but the rule is now
  `color: var(--structural-derivative); background: var(--neutral-soft)`.
  The figure in that row is a real measurement of the pairing as described,
  not of the rule as written. The browser harness measures the real rule and
  reports it passing under `more`. Correcting `PAIRINGS` belongs to #273,
  which owns that list.
- **`token-contrast.mjs` reports 16 theme-selection failures.** The
  `:root[data-theme="dark"]` block sits *inside* the
  `@media (prefers-color-scheme: dark)` query, so choosing Dark in the theme
  selector has no effect while the OS is in light mode — despite the comment
  above it saying it "applies whatever the OS says". This predates #892 and is
  not fixed here. The contrast layer deliberately mirrors the same nesting, so
  it never has wider reach than the palette it strengthens; if that block is
  lifted out, this layer's dark half should be lifted with it.
- **Not covered:** live API responses, reading order, assistive technology,
  Firefox and WebKit (`prefers-contrast` emulation was run in Chromium only),
  and `forced-colors`, which was already handled separately.
