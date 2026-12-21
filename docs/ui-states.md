# Interactive states — focus, hover, active, disabled

The four interaction states of the interface's controls, specified concretely
enough to implement without guessing (issue #285, backlog #227).

> **Dependency note (issue #230, dark mode).** Dark mode is specified here as
> a designed palette, not an inversion of light mode. The tokens in the table
> below are tuned per scheme; the dark block is not derived from the light one.
> Surface, border and chart intent for dark mode is owned by the theming
> section of this file, and this spec defers to that section for any surface
> colour. Dark-mode focus and press tokens already follow the designed values
> above and are not inverted from light.

**Status: implemented.** The canonical rules live in `server/index.html` in
the block titled *"Interactive state contract (issue #285)"*. This document is
the spec that block implements; when the two disagree, the code is wrong.

---

## The boundary

The issue's constraints are explicit, and they set the line this spec stays
behind:

- **How a state looks is design. When it fires is not.** Every rule below is
  a pure CSS pseudo-class on the browser's own semantics. There is no class
  toggling, no script-driven state, and no measurement in the UI that decides
  when a control looks pressed, focused or disabled. A control is disabled
  exactly when the markup says `disabled` — which is driven by the fetch
  lifecycle (`measure()` and `loadTrend()` disable their buttons while a
  request is in flight), never by style.
- **No brand colour carries financial meaning here.** The tokens these rules
  use — `--accent`, `--border`, `--panel`, `--panel-alt`, `--focus-ring`,
  `--press-shadow`, `--muted` — say "this control can be acted on" and
  nothing else. Verdict colours (`--ok`, `--warn`, `--bad`), the integrity
  palette and the UNDETERMINED styling are never referenced by a state rule,
  so no hover or focus could ever read as GOOD or UNUSABLE.
- **States never alter what the control does.** Focus rings do not change
  handlers; pressed styling does not fire events early. The measurement
  engine's verdicts and the check contract are untouched by this file.

## The four states

Every interactive control (`button`, `select`) is specified for five
positions — the four the issue names plus rest, so the transitions are
closed:

| State | Fires when | Looks like |
|:---|:---|:---|
| **Rest** | no interaction | `--panel` background, 1px `--border`, ink text |
| **Hover** | pointer over an enabled control | accent border, `--panel-alt` background. Guarded by `@media (hover: hover)` so touch devices never get a hover that sticks |
| **Focus** | keyboard focus (`:focus-visible`) | 2px `--focus-outline` ring at 2px offset (≥ 3:1 in both schemes), plus accent border and 3px `--focus-ring` halo on controls. A mouse click does **not** trigger this |
| **Active** | the control is being pressed | `--panel-alt` background + inset `--press-shadow` depression. No translate/offset — moving the element under the finger shifts the press target mid-press |
| **Disabled** | `disabled` attribute set | opacity .55, `--muted` ink, `cursor: default`, and **no hover or active feedback** — an explicit cancel rule resets border, background and shadow so a pointer resting on a disabled control sees rest styling |

Tokens are defined per colour scheme in the `:root` blocks:

| Token | Light | Dark |
|:---|:---|:---|
| `--focus-ring` | `rgba(15, 118, 110, 0.28)` | `rgba(110, 231, 183, 0.35)` |
| `--focus-outline` | `#0F766E` (≥ 3:1 on `--panel` and `--bg`) | `#5EEAD4` (≥ 3:1 on `--panel` and `--bg`) |
| `--press-shadow` | `inset 0 1px 2px rgba(15, 23, 42, 0.18)` | `inset 0 1px 2px rgba(0, 0, 0, 0.5)` |

Both schemes carry the states because the states are one contract rendered
twice; the dark values are tuned for the dark panel colours, not derived by
inversion.

## Where each state applies

- **Buttons** (`Measure live`, `Show trend`) — all four states. These are the
  only elements that can be `:active` in this interface.
- **Selects** (corridor selector, trend size) — hover, focus and disabled
  parity with buttons. A `select` never gets `:active` styling: the press
  opens the platform's own picker, whose chrome is the browser's, not this
  stylesheet's.
- **Links** — the reload link inside an error banner (issue #293 made it
  keyboard-focusable; this change makes the focus *visible*: 2px
  `--focus-outline` ring with 2px offset, so it reads on any background, and
  underlines it so it is not body text that happens to go somewhere). Hover
  and active are left to the browser default because the link inherits its
  colour explicitly already.

## Keyboard navigation and visible focus (issue #303)

The four states above say when a control responds. This section says how a
keyboard reader gets around the page, and what focus looks like when they do.
It is the same boundary: the browser decides *when* focus lands (tab order,
fragment navigation, `:focus-visible`); this file decides *how it looks* and
where the focus is handed when content is replaced.

| Piece | What it does | Fires because |
|:---|:---|:---|
| **Skip link** | The first thing in the tab order: `Skip to the results`, a real link to `#out`. Pushed above the viewport (not `display:none`, which would remove it from the tab order) and slid into view by `:focus`. | Native tab order and `:focus` |
| **Results region** | `#out` carries `tabindex="-1"` — focusable by the skip link and by script, never a tab stop of its own — and takes the focus outline when the browser deems it visible. | Fragment navigation / script |
| **One focus indicator** | `button`, `select`, `a` and `#out` all draw `2px solid var(--focus-outline)` with a 2px offset; controls add the accent border and the `--focus-ring` halo on top. One indicator, four targets. | `:focus-visible` |
| **Focus handoff** | `setOut()` re-renders the results and, only when focus was already inside `#out`, returns it to the region. Replacing focused content otherwise drops focus to `<body>`, which strands a keyboard reader at the top of the page. | Script, once, at the replacement |
| **Inline links** | A link inside running text is underlined (`a:not(.skip-link)`), so it is not body text that happens to be clickable. | CSS, always |

**Why the outline is a separate token.** `--focus-ring` is a 28% wash — it
gives the indicator area, but a wash over a white panel cannot reach the 3:1
that SC 1.4.11 asks of a focus indicator (and 2.4.11 asks for it in every
colour scheme, not just the flattering one). `--focus-outline` is the solid
edge: `#0F766E` on light, `#5EEAD4` on dark, each above 3:1 against the
surface it sits on, and the two flip together with the scheme. The rule that
uses it never changes.

**What is deliberately untouched.** Tab order is the DOM's, which is the
reading order: controls, then results, then footer. Nothing is reordered with
`tabindex` above 0, nothing hijacks a key, and no focus moves on load or on a
pointer click — the handoff branch runs only when focus was already inside the
region being replaced, so a mouse reader never sees the page move under them.

## Motion

The state changes ride on the existing 150ms transition on border-colour,
background and box-shadow — short enough not to lag a fast tab-through, long
enough to read as a change rather than a flicker.

`prefers-reduced-motion: reduce` is honoured globally: transitions and
animations collapse to .01ms, and the loading dots freeze at a steady 70%
opacity instead of pulsing, so the cold-start state still reads. The state
*changes* remain under reduced motion — the feedback is the point; only the
travel between states is removed. This is the I5 (accessibility and motion)
half of the issue.

## Breakpoints

The states are size-independent: the same rules apply at every defined
breakpoint (640px, 520px) and at full width, because the states belong to
elements, not layouts. The only interaction with breakpoints is the existing
one — controls stretch full-width below 640px — which changes where the
target is, not how its states look.

## What was already there, and what this adds

The design-system pass had already landed a hover rule and a
`button:focus-visible`/`select:focus-visible` rule. This change completes the
contract from that base:

- **`:active`** — did not exist at all; added for buttons with the inset
  depression.
- **`select` parity** — hover and disabled previously applied to `button`
  only; a hovered or disabled select fell through to rest styling.
- **Disabled hover cancel** — previously a pointer resting on a disabled
  control kept the hover styling, implying the control was about to act.
- **Link focus visibility** — the banner reload link was focusable but its
  focus was the browser default outline, inconsistent with the controls.
- **Reduced-motion support** — did not exist; the loading animation ran for
  every reader regardless of the OS setting.
- **Touch hover guard** — `hover: hover` stops the sticky hover a first tap
  leaves on a touch screen.

## Testing this

`server/ui_states_test.go` pins the contract as source-text assertions in
`go test` (the same approach the other UI contracts use — the page is one
embedded file with no build step and no JS test runner in CI):

- all four states exist for the right selectors;
- hover and focus are scoped to enabled controls;
- the skip link, its target's `tabindex`, and the focus outline token in both
  schemes (`server/ui_keyboard_test.go`);
- no result render bypasses `setOut()`, so focus is never dropped silently;
- disabled cancels hover feedback, and disabled applies to selects too;
- no state rule references a verdict/integrity/undetermined colour token;
- the focus ring and press tokens are defined in **both** schemes;
- the reduced-motion block exists and the dots freeze at non-zero opacity;
- the hover rule is inside a `(hover: hover)` guard;
- `:active` sets no transform (the press-target rule).

Rendering cannot be proven from Go: `docs/qa/README.md` is the harness that
drives the real binary in Chromium, Firefox and WebKit, and a states pass
there is the follow-up for visual confirmation.

## Theme persistence (backlog #231)

The theme choice (System / Light / Dark) is persisted in `localStorage` under
a single key, defaulting to System when nothing is stored. The stored value is
read defensively: if `localStorage` is unavailable (blocked, disabled, or
throwing on access) or the stored string is not one of the three known values,
the UI silently falls back to System and never surfaces an error. The choice
only controls the page's colour scheme; it has no bearing on verdicts,
integrity, or check semantics, and no state in this file is keyed to it.

This work is blocked on #287 (backlog `#229`) as the issue states. The
persistence contract itself is pure client-side preference storage, so it does
not depend on any API field; the section is recorded here so the theme-related
states above (both schemes carry the same interactive contract) have a
documented home.

## Corridor comparison on shared fields only

Blocked on #198 (backlog `#127`): the corridor comparison needs a per-field contract the API does not yet expose. Until that lands, no comparison may fill a blank cell with a synthetic score. Where a corridor lacks a field another corridor has, the cell renders as missing, not zero, and the comparison is restricted to the fields both corridors share. UNDETERMINED is not failure and is not styled as failure. This section is a spec placeholder only; no rendering change is made here.

## Execution-curve visualisation (issue #238, backlog #228)

The execution-curve panel (`P_exec(q)`, `Loss(q)`, `MC(q)`) is blocked on
issue #98 (backlog `#73`), which supplies the measured-size contract. Until
that lands, this file specifies only the interaction rules the curve must
follow, so the eventual implementation does not guess:

- **Measured points only.** Hover reveals the value at a size that actually
  priced. Between two priced sizes the curve is not drawn as a continuous line;
  a size that did not price is shown as a gap, never interpolated.
- **Hover is informational, not state.** Hover and focus on a point surface
  its measured values; they do not change any verdict or integrity state.
- **Keyboard reachable.** Each priced point is focusable in order of size and
  announces its values; the curve is not conveyed by colour alone.
- **Structural states are not severities.** DIRECT, DERIVATIVE and NO-MARKET
  render as structure (a note in place of a curve), never as a warning colour.
  UNDETERMINED is neutral, not failure.

The panel itself is not implemented here; `server/index.html` is unchanged.

## Exit corridors (reverse legs) (issue #1082)

Reverse (exit) corridors send a registered fiat token back toward the settlement asset (for example `NGNC → USDC`). Unlike entry corridors where liquidity often improves or degrades gradually from small sizes, an exit leg can have a real, verifiable on-ledger path (`DIRECT`) whose book depth collapses quickly: every micro rung prices on-ledger (`! POOR`, e.g. ~10% loss at tiny size), while commercial sizes blow past the threshold (`✕ UNUSABLE`, e.g. ~97% loss at 5,000 USDC equivalent) and leave no usable size above ~\$10.

Hiding the exit leg or presenting it as a pricing failure misstates what was measured. Exit corridors therefore render the same verdict panel using the existing five state families — no new colour token, severity name, or glyph is introduced:

- **Structural vs. severity separation stays intact.** `NO-MARKET` continues to render as the neutral `--structural-*` `emptyState` card (`∅ No market exists`): no route reached the destination at any tested size. An exit corridor with priced rungs never uses `NO-MARKET` or neutral structural styling to describe bad pricing.
- **All priced rungs `UNUSABLE` (`!d.recommended`).** Renders `.rec-none.rec-exit` (`--bad`, non-colour carrier `✕ UNUSABLE`) so the reader sees that the exit path exists and priced across sizes, notes the measured loss span, and explains that no size is recommended because every size fails the usability threshold — not because reference pricing failed.
- **Only `! POOR` micro rungs usable (`d.recommended` with `verdict === 'POOR'`).** Renders `.rec-exit.rec-exit-poor` (`--warn`, non-colour carriers `! POOR` and `✕ UNUSABLE`) instead of `.rec-some` (`--ok`). The banner states both endpoints directly: the lowest-size `! POOR` reading that is best on the book and the ceiling above which larger sizes degrade to `✕ UNUSABLE`, so a `! POOR` micro quote is never framed in green as a healthy recommendation.
- **`GOOD` or `FAIR` recommended exit (`d.recommended` with `GOOD`/`FAIR`).** Uses the standard `.rec-some` (`--ok`) recommendation card, keeping entry and exit legs symmetric whenever exit liquidity is genuinely usable.
- **Both colour schemes.** `.rec-exit-poor` uses `--warn` on `--panel` (`#A16207` on `#FFFFFF` = 4.91:1 light; `#FCD34D` on `#0F172A` = 12.4:1 dark) and `.rec-none.rec-exit` uses `--bad` on `--panel` (`#B91C1C` on `#FFFFFF` = 6.47:1 light; `#FCA5A5` on `#0F172A` = 9.24:1 dark), both exceeding WCAG AA 4.5:1 while carrying explicit `✕` / `!` / `✓` text labels.
## Page states: loading versus failed to start (issue #878)

Until the page has something to show, the results region is in one of two
states, and they must never look alike:

| State | Fires when | Looks like |
|:---|:---|:---|
| **Loading** | the page has loaded and `boot()` is waiting on `/api/assets` or the first corridor | the loading panel (`#loading`): what Wayfare does, and that a free-tier instance may take under a minute to wake. The corridor selectors read "Loading corridors…" |
| **Failed to start** | the application script throws, or rejects without a handler, before `boot()` has settled | a failure panel in place of the loading panel: what failed (the error's message), that no figure is shown, and a **Reload the page** link. The selectors are disabled and read "Unavailable: the page failed to load" |

The second state exists because the first used to stand in for it. When a
missing element threw at the top of the script (#832), `boot()` never ran and
the reader saw the loading copy indefinitely, which reads as a slow cold
start. For a page that publishes figures, "something broke" has to look
different from "still waking up".

How it is wired, in `server/app.js`:

- `error` and `unhandledrejection` listeners are registered in the first
  lines of the script, before anything that can throw. `boot()` also routes its
  own rejection to the same handler, `failScript()`.
- Only the first failure renders. The panel goes through the empty-state
  component (`emptyState`) when it is already initialised, with the same
  markup written directly when the failure struck before it was.
- It carries `role="alert"`, as the error banners do, so assistive technology
  announces it, and it is mirrored through `announce()`. The error is logged
  to the console.
- After it fires nothing else is rendered: `setOut`, `showErrorBanner`,
  `announce` and every direct write to `#out` check `scriptFailed` first, so a
  fetch that settles later cannot paint a partial result beneath it.
- Errors whose source is another script (a browser extension, `theme.js`) are
  ignored, and once `boot()` has settled the listeners stand down: a page that
  loaded and is showing a reading keeps it, and later failures go through the
  existing error banners.

`go test ./server/ -run BootFailure` pins all of this in the source. To see it,
add `throw new Error('x')` at the top of `boot()` and load the page.

## Related

- [docs/qa/README.md](qa/README.md) — browser harness for visual confirmation
- [docs/qa/artifacts/272-color-schemes.md](qa/artifacts/272-color-schemes.md) — the recorded palette both schemes implement
- [docs/checks.md](checks.md) — the check contract these styles never touch
- [CONTRIBUTING.md](../CONTRIBUTING.md) — the invariants this stays behind