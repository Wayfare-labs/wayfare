# Browser QA

Reusable browser QA for the Wayfare UI. Backlog section **H — Cross-cutting: QA
and reproducibility**: issues
[#266](https://github.com/Wayfare-labs/wayfare/issues/266) (every error path),
[#269](https://github.com/Wayfare-labs/wayfare/issues/269) (cross-browser),
[#270](https://github.com/Wayfare-labs/wayfare/issues/270) (mobile and touch)
and [#272](https://github.com/Wayfare-labs/wayfare/issues/272) (both colour
schemes).

The integration passes drive the **real server binary** and a **real browser
engine**: their responses are bytes `server/api.go` actually produced. The
#268 metric matrix additionally calls the real renderer with labelled schema
fixtures; those passes are explicitly separate from API/navigation evidence.

Recorded results live in [`browser/results/`](browser/results/), and the written
findings in:

| Issue | Written artifact |
|:---|:---|
| #266 error paths in the browser | [`artifacts/266-error-paths.md`](artifacts/266-error-paths.md) |
| #268 metric rendering, including undetermined | [`artifacts/268-metric-rendering.md`](artifacts/268-metric-rendering.md) |
| #269 cross-browser matrix | [`artifacts/269-cross-browser.md`](artifacts/269-cross-browser.md) |
| #270 mobile device QA | [`artifacts/270-mobile.md`](artifacts/270-mobile.md) |
| #272 QA both colour schemes | [`artifacts/272-color-schemes.md`](artifacts/272-color-schemes.md) |
| #286 token contrast audit (offline CSS specimens) | [`artifacts/286-token-contrast.md`](artifacts/286-token-contrast.md) |
| #293 errors preserve the page | [`artifacts/293-error-preservation.md`](artifacts/293-error-preservation.md) |
| #304 state legible without colour | [`artifacts/304-state-legibility.md`](artifacts/304-state-legibility.md) |
| #751 scheduled accessibility re-audit | [`artifacts/751-scheduled-wcag-audit.md`](artifacts/751-scheduled-wcag-audit.md) |
| #667 mutation catalogue for the pricing path | [`artifacts/667-mutation-catalogue.md`](artifacts/667-mutation-catalogue.md) |

## CI self-tests

On every pull request that touches [`docs/qa/**`](#-browser-qa) or
[`.github/scripts/**](self-tests), the CI workflow runs two dependency-free
self-tests:

* [`node docs/qa/browser/run-accessibility_test.mjs`](#751-scheduled-wcag-audit)
* [`python3 -B .github/scripts/test_malware_scan.py`](#malware-scanner-self-test)

These tests are also released via [Dependabot](#dependabot) for the
`docs/qa/browser` npm ecosystem.

## Setup

Go 1.22+, Node 18+ and the ability to download browser binaries.

```bash
cd docs/qa/browser
npm install
npx playwright install --with-deps chromium firefox webkit
```

`npx playwright install --with-deps` needs root (or `sudo`) because it installs
the system libraries each engine links against. On a machine that already has
them, plain `npx playwright install chromium firefox webkit` is enough.

## Run

Three server instances are started, because the causes the UI has to display
come from the server's own behaviour rather than from a stand-in:

| Port | Role | What it produces |
|:---|:---|:---|
| 8099 | `-history-first` over the embedded history | serves the UI and the deterministic 400s, with no network access |
| 8098 | empty store, `-horizon` pointed at a closed port | a real `502 measurement_failed` |
| 8097 | empty store, `-horizon` black-holed, `-timeout=2s` | a real `504 upstream_timeout` |

```bash
cd docs/qa/browser
./servers.sh start
node run-error-paths.mjs --engine=chromium,firefox,webkit   # #266
node run-cross-browser.mjs                                  # #269
node run-mobile.mjs                                         # #270
node run-color-schemes.mjs                                  # #272
node run-error-preservation.mjs                             # #293
node run-state-legibility.mjs                               # #304
./servers.sh stop
```

Each script writes `results/<name>.json` and screenshots into
`results/screenshots/`. The scripts do not fail the shell on a failed check —
they record it, because a recorded failure is the deliverable. Read the summary
each one prints.

Flags: `--base=URL`, `--upstream-down=URL`, `--upstream-slow=URL`,
`--engine=`/`--engines=` (comma separated), `--devices=` (mobile only).
`--executable=PATH` points an engine at an installed browser instead of
Playwright's own download, for a machine that cannot fetch one.

## Scope limits, stated up front

**#268 records two different sources of evidence.**
`node run-metric-rendering.mjs --base=URL` reads real recorded API responses,
then calls the production `findings()` renderer with explicitly labelled
metric-schema fixtures. The committed history has no metrics, so those fixture
passes are renderer-only evidence, not measurements or end-to-end navigation
results. The runner also records startup failures; it never silently repairs
them. See the artifact for exact setup, raw results, screenshots, and separately
filed defects. `--result=metric-rendering-crlf.json` preserves a second run.

These are properties of the environment, not of the harness, and the artifacts
repeat them where they apply:

- **Chromium is not Microsoft Edge and WebKit is not Safari.** They share
  rendering engines, which is what matters for a static page, but no Edge binary
  and  no macOS Safari were available. See `artifacts/269-cross-browser.md`.
- **No physical mobile device was available.** Every mobile result is device
  emulation, which can speak to layout and to whether a touch gesture reaches the
  right element, and cannot speak to momentum, overscroll or real font metrics.
  See `artifacts/270-mobile.md`.
- **`display: none` is not exercised.** The UI has no such states today.
- **#272 runs Chromium only.** The colour variables are engine-independent CSS
  values, but only one engine was measured; see `artifacts/272-color-schemes.md`.
- The harness never writes to the repository under test; it only reads the UI and
  the API.

## HTTP API QA

A sibling, dependency-free harness drives the deployed HTTP API directly, from a
consumer's perspective rather than the UI's: endpoint and parameter fixtures, a
served-history-versus-committed-chain check, and a cold-start measurement. See
[`api/README.md`](api/README.md); the written findings are
[`artifacts/258-cold-start-distribution.md`](artifacts/258-cold-start-distribution.md),
[`artifacts/259-served-history-vs-committed.md`](artifacts/259-served-history-vs-committed.md),
[`artifacts/260-api-consumer-qa.md`](artifacts/260-api-consumer-qa.md) and
[`artifacts/262-healthz-cold-start.md`](artifacts/262-healthz-cold-start.md).
