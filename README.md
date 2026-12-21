# Wayfare

A corridor-integrity monitor for Stellar.

Wayfare prices a stablecoin → fiat-token corridor across trade sizes, scores
every route against an independent mid-market rate, and states plainly when
none of them are worth taking — including when the honest answer is *don't
send this*.

**Status:** pre-MVP, read-only. Non-custodial: no funds held, no tokens
issued, no KYC, no keys.

---


## Try Wayfare

| | |
|:---|:---|
| **Live** | **https://wayfare-cdb9.onrender.com/** |
| **Source** | https://github.com/Wayfare-labs/wayfare |
| **Health** | https://wayfare-cdb9.onrender.com/healthz |

That is a real deployed instance of the code in this repository — the same
container image CI builds and verifies. Three things about it are worth knowing
before you read a figure off it:

**It serves recorded measurements, not live ones.** The instance runs with
`-schedule=0 -history-first`, so a request answers from the hash-chained history
embedded in the binary at build time. Every response carries `live: false` and a
`stale` block with the reading's age. Ask for a live measurement explicitly with
`?live=1` — that prices a full ladder against Horizon and takes tens of seconds.

**A recorded response is revalidatable.** Because a stored record is immutable
until the next one lands, a `live: false` response carries the record's seal
hash as an `ETag`; a polling client that sends it back as `If-None-Match` gets a
`304` with no body instead of the document again. A live response carries no
`ETag` — there is nothing about a fresh measurement that can be reused. See
[the API reference](docs/api.md#conditional-requests-on-history-served-responses).

**Freshness depends on the measure workflow, not on the deployment.** New
records are written by `.github/workflows/measure.yml` and committed to `data/`.
The committed history is a bounded window, not the whole chain: each corridor
keeps its newest 366 records and rotates the rest (ADR 007) — the dropped,
older records live on in the repository's git history. No sweep has reached
`main` since 2026-08-22 — the push rejection (#63) was fixed by switching to
pull requests, but the workflow cannot open one because Actions may not create
PRs
([#555](https://github.com/Wayfare-labs/wayfare/issues/555)) — so the served
history is far older than its six-hour cadence implies. Read
`stale.age_human` rather than assuming. The mechanism — history embedded at
build time, so freshness advances by redeploy rather than by scheduler — is
[documented in full](docs/embedded-history.md).

**It sleeps.** The free instance sleeps after fifteen minutes without traffic,
so the first request after a quiet period may take several seconds or fail
outright before the instance wakes. Retry once. The checked observation and
the boundary between manual retry and built behavior are recorded in
**[docs/cold-start-reliability.md](docs/cold-start-reliability.md)**.

It runs the current system, and only the current system. Nothing in the v2–v6
roadmap below is deployed there.

To reproduce it locally, `go run ./cmd/wayfared` and open
`http://127.0.0.1:8080/` — that measures live against mainnet rather than
serving history. Deployment details: **[docs/deployment.md](docs/deployment.md)**.
How the deployed instance serves its embedded history:
**[docs/embedded-history.md](docs/embedded-history.md)**.

---

## Why a monitor and not a router

The project began as a router — find the cheapest path, rank the results. Live
mainnet measurement killed that thesis, and the measurement is the reason the
tool exists in its current form.

Sending 100 USDC to NGNC returns roughly 62,900 NGNC against a USD/NGN mid
near 1,364. The best available route delivers about 46% of fair value. A tool
that displayed *"best route: 62,900 NGNC"* would be accurate, useful-looking,
and would have cost the sender more than half of what they sent.

So a ranking is not enough. A ranking carries a hidden assumption — that its
winner is worth taking — and on this corridor that assumption is false at
every size tested. Every quote is scored against an independent reference
rate, and a corridor whose best option is unusable says so instead of
presenting a winner.

That is also why the reference rate is a required dependency rather than an
optional enrichment. Without it the engine can rank, but it cannot tell a good
deal from a disaster.

The full argument, with the measurements behind it: **[docs/why-wayfare.md](docs/why-wayfare.md)**.
Why Stellar-native and what the code uses: **[docs/why-stellar-native.md](docs/why-stellar-native.md)**.

---

## What the measurements found

Full figures, with timestamps and raw output:
**[docs/corridor-measurements.md](docs/corridor-measurements.md)**

Off-chain context:

- [Remittance benchmark versus World Bank RPW](docs/research-remittance-benchmark.md)
- [MoneyGram Stellar cash-out observability](docs/research-moneygram-cashout-observability.md)

Measured live on 2026-08-08 against Horizon pathfinding, three corridors from
one issuer, all within a 60-second window:

| Corridor | Issuer status | Best result, any size | Mode |
|:---|:---|:---|:---|
| USDC → NGNC | `live` | 25.02% loss at 0.1 USDC, 97.68% at 5000 | Live, value-destroying |
| USDC → GHSC | `pending` | 74.14% loss at 0.1 USDC, 99.47% at 5000 | Derivative — every path runs through NGNC |
| USDC → KESC | `pending` | no route at any size | No market |

Three findings shaped the design:

**The loss has a structural floor.** At 0.1 USDC price impact is negligible,
and NGNC still loses 25%. That floor is the corridor's spread, not its depth —
which means no trade size can be acceptable, because the zero-size limit is
already unacceptable. Slippage then stacks on top, reaching 97.68% at 5000.
Written up as a case study, with the floor reproduced across three dates and
three different route shapes — and an explicit account of which part of it the
tool has measured: **[docs/ngnc-structural-floor.md](docs/ngnc-structural-floor.md)**.

**The three corridors fail in three different ways.** One prices continuously
and prices badly. One has no independent market and inherits another token's
failure modes. One has no market at all. Reporting all three as "Unusable"
would be accurate and would discard the reason each is unusable — so the
monitor carries an integrity state alongside the loss grade.

**The benchmark is the charitable one.** The reference is the official
USD/NGN rate. If the rate people actually transact at is weaker, every figure
above *understates* the loss. Whether a defensible parallel-rate source exists
that could provide a less charitable benchmark was investigated — no usable
source was found. See
[docs/parallel-rate-research.md](docs/parallel-rate-research.md).

The issuer set is case study #1, not the product. Wayfare measures any
stablecoin → fiat-token corridor.

---

## Architecture

Organised by **epistemic status** — what is observed, what is computed from
observation, what is inferred, and what is published. The ordering carries a
rule:

> **A layer can never be more certain than the layer beneath it.**

A layer 2 calculation built on an unavailable layer 1 fact is *unknown*, not a
default. A layer 4 output publishing a layer 3 estimate as fact is the specific
failure this project exists to avoid.

```
LAYER 1 — OBSERVABLE FACTS                                        [live]
  Horizon pathfinding, order books, issuer flags, SEP-1 documents
  packages: dex, anchor, asset, sep38, snapshot

        │  every figure below traces to one of these, or is unknown
        ▼

LAYER 2 — DETERMINISTIC CALCULATION                               [live]
  effective rate, loss vs mid, integrity state,
  divergence between reference providers
  packages: route, refrate, checks

  spread, depth, price impact, concentration
                                             [reachable through corridor sweeps]
  cost decomposition                         [implemented, on the wire]

  Market-structure vocabulary and current limits:
  [docs/market-structure.md](docs/market-structure.md)
  Cost decomposition, component by component:
  [docs/cost-decomposition.md](docs/cost-decomposition.md)
  Regime classification and its documented thresholds:
  [docs/regime-classification.md](docs/regime-classification.md)

        │
        ▼

LAYER 3 — PROBABILISTIC INTELLIGENCE            [not built — needs history]
  failure probability, expected slippage, anomaly detection,
  route deterioration, VaR/CVaR, route optimisation

        │  blocked on months of runstore history that does not exist yet
        ▼

LAYER 4 — VERIFIABLE OUTPUT                 [not built — needs a trust model]
  signed or on-chain corridor attestation consumable by other protocols
```

Layers 3 and 4 have **no packages and no stubs**, deliberately. Speculative
structure is worse than none: an empty package invites code that has no inputs
yet. **[ADR 003](docs/adr/003-why-layers-3-and-4-have-no-packages.md)**

The bounded-history research finding asks what the planned 90-day sample could
and could not support: **[docs/spike-90-day-history.md](docs/spike-90-day-history.md)**.
The value finding asks whether a layer-3 model would add anything over the
deterministic measurements, and answers no on the evidence the repository has:
**[docs/spike-model-vs-deterministic.md](docs/spike-model-vs-deterministic.md)**.

### How the pieces fit

```
     Horizon pathfinding          Reference providers (×2)
     order books, issuer flags    cached, cross-checked for divergence
              │                              │
              └──────────────┬───────────────┘
                             ▼
                   route.Engine  ── ladder sweep 0.1 → 5000
                             │      per size:     rate → loss → verdict
                             │      per corridor: integrity
                             ▼
                        checks.Runner ── counterparty facts and measured
                             │           quantities (qualify; never move
                             │           the headline)
              ┌──────────────┴───────────────┐
              ▼                              ▼
     monitor.Scheduler                 server.Server
     every 6h, headless                /api/corridor, embedded UI
              │                              │ on failure: last stored run,
              ▼                              │ labelled live:false
     runstore ── hash-chained NDJSON ◀───────┘
```

Two things about this shape are deliberate.

**The scheduler does not depend on the server.** `monitor` imports nothing from
`server`, and `wayfared -serve=false` measures with no HTTP at all. A monitor
that only measures while somebody has a page open would leave holes in its
history exactly where nobody was looking.
**[ADR 005](docs/adr/005-why-the-scheduler-does-not-depend-on-the-server.md)**

**Checks sit downstream of the measurement.** They observe the counterparties a
corridor depends on and are attached to the result; nothing they report can
alter an integrity state or a verdict. See the composition rule below.
**[ADR 002](docs/adr/002-why-checks-never-move-the-headline.md)**

Significant architectural decisions are recorded as ADRs in
**[docs/adr/](docs/adr/)**.

---

## Shared contracts

These are the agreements other code and other people depend on. **Changing any
of them is a breaking change**, not a refactor.

A glossary of every state a reader can meet: **[docs/glossary.md](docs/glossary.md)**

New to the project and want the one-page story — what it measures, what it
refuses to do, who it is for, and the non-custodial position stated once?
**[docs/about.md](docs/about.md)**

Completely new to the ideas, and want the prose version — what a reference
rate is, why one corridor is priced at twelve sizes, and what a verdict is
allowed to claim? **[docs/how-wayfare-works.md](docs/how-wayfare-works.md)**

Why the monitor is Stellar-native, grounded in what the code uses (assets,
pathfinding, order books, anchors, SEP-1, SEP-38) without unsupported exclusivity claims:
**[docs/why-stellar-native.md](docs/why-stellar-native.md)**

### Verdict thresholds — breaking if altered

Loss is how far the achieved rate falls below the reference mid.

| Verdict | Loss | |
|:---|:---|:---|
| `GOOD` | ≤ 3% | Comparable to a competitive remittance service |
| `FAIR` | ≤ 8% | Worse than the best providers, not unreasonable |
| `POOR` | ≤ 20% | Expensive, and the user is told so plainly |
| `UNUSABLE` | > 20% | Not a fee — value destruction |

The bands are anchored to what the incumbent market actually achieves.
Established remittance corridors run a total cost of 3–8%, so `GOOD` means
"as good as what already exists" rather than "good for a DEX". Anchoring to
on-chain norms instead would have graded this project's own findings as
acceptable.

### Verdict reconciliation — the published number always matches the grade

The server publishes `loss_pct` as a full-precision decimal string, not
rounded. The verdict is computed against the same full-precision value, so
the two always reconcile: a loss of 20.001% publishes as `"20.001"` and is
graded `UNUSABLE`, never as `"20.00"` graded `UNUSABLE`. The UI rounds for
display, but the wire contract is unambiguous.

`TestLossPctReconcilesWithVerdict` asserts this at every threshold boundary
(2.999, 3.0, 3.001, 7.999, 8.0, 8.001, 19.999, 20.0, 20.001).

### The recommendation rule — breaking if altered

> **When no size produces a verdict of `POOR` or better, the monitor
> recommends nothing.**

Not the best of a bad set. Nothing.

This is the product thesis, so it is stated here rather than left in a doc
comment. On the wire, `recommended` is **always present and `null`** in that
case — never omitted — so a client cannot read its absence as an oversight and
substitute the best-scoring quote.

### Integrity states — breaking if altered

Integrity describes a corridor's structure. It is carried **alongside** the
verdict, never folded into it, because collapsing them discards the reason a
corridor failed — and the reason is the useful part.

| State | Assigned when |
|:---|:---|
| `DIRECT` | At least one path reaches the destination without traversing another fiat-pegged token |
| `DERIVATIVE` | **Every** path traverses another fiat token. `depends_on` names it |
| `NO-MARKET` | Horizon returns no path at any size. The absence of a price, not a bad one |
| `UNKNOWN` | Structure not established — normally an unreachable upstream |

`DERIVATIVE` examines every path, not the best one: a single path avoiding
fiat intermediaries disproves the claim. `UNKNOWN` is what separates "nothing
was learned" from "nothing exists", which matters because both produce
identical zero-valued figures.

### Reference agreement — breaking if altered

The architectural decision behind this contract is documented in **[ADR: reference mids are never averaged](docs/adr-reference-mids.md)**.

Two providers are scored per measurement. Rates are **never averaged**: a
blended mid names no provider, and every figure has to be traceable to a source
a reader can check. When those two disagree, an independent third provider is
consulted only to report which one is the outlier; it never enters the scored
mid ([reference providers](docs/reference-providers.md)).

| Divergence | State | Scored against |
|:---|:---|:---|
| ≤ 2% | `AGREE` | The primary |
| 2–10% | `DISAGREE` | The **more conservative** mid — the one producing the higher loss |
| > 10% | `MALFUNCTION` | **Nothing.** No verdict is issued |
| — | `STALE` | The fresher feed, when the two describe different moments |
| — | `SINGLE` | The one that answered; uncorroborated, and says so |

Beyond 10% the feeds are not disagreeing about the rate, they are measuring
different things, and a verdict would be an artefact of which one was believed.
`scored_against` names the mid that produced the verdicts you are reading.

### Check results — breaking if altered

Checks observe facts about the counterparties a corridor depends on. Three
states, and the third is the point:

| State | Meaning |
|:---|:---|
| determined + passed | The check ran and the fact holds |
| determined + failed | The check ran and the fact does not hold |
| **not determined** | The check could not establish either way — **not a failure** |

An anchor that publishes no SEP-10 endpoint is a different fact from one whose
endpoint is dead, and both differ from one that works. `determined` is a
separate field from `passed`, so unknown cannot be expressed as a zero or a
false, and every undetermined result carries a reason.

> **Checks qualify the headline. They never move it.**

No result, at any severity, may change `integrity` or a verdict. Those are
derived from pathfinding and a reference rate; letting observations about third
parties rewrite them would make the headline unfalsifiable — a reader could no
longer tell whether a corridor was downgraded because its liquidity moved or
because someone added a check. Enforced in code, not documented: `WithFindings`
branches on nothing.

**Metrics are a separate shape from checks.** A quantity like spread or depth
returns a value and a unit, not a verdict. Forcing a measurement through
pass/fail discards the number that carries the meaning. Thresholding a metric
into a verdict is maintainer-owned.

Full spec: **[docs/checks.md](docs/checks.md)**
Methodology: **[docs/metrics.md](docs/metrics.md)**
Writing a check: **[docs/adding-a-check.md](docs/adding-a-check.md)**
Writing a metric: **[docs/adding-a-metric.md](docs/adding-a-metric.md)** — which
opens with the one thing a contributor has to know: a metric is validated and
testable through `RunMetric`, and a corridor sweep runs the default set beside
the checks (`checks.Runner.ForCorridor`), so a metric that is registered there
appears in `findings.metrics` on live responses and in recorded runs.

### Asset identity — breaking if altered

An asset code identifies nothing; **the issuer account is the identity.**
Anyone can issue a token called `USDC`. Every issuer is read from the issuer's
own `stellar.toml` per SEP-1, with the verification date recorded, because
issuers rotate. Wire form is `stellar:CODE:ISSUER`, `stellar:native`, or
`iso4217:CODE` — the same SEP-38 asset identification format used everywhere
else in this project. Every asset object on the wire (`send_asset`,
`receive_asset`, `depends_on` entries) carries this form in its `asset`
field, alongside the separate `code` and `issuer` fields for a reader who
wants one or the other. `asset` is omitted when the producer has only a bare
code to work from and cannot verify the asset's kind or issuer — never
guessed at.

### Money on the wire — breaking if altered

Every amount, rate and percentage is a **decimal string**, never a JSON number.
A JSON number invites a client to parse it into a `float64`, reintroducing the
rounding error the engine avoids internally. There is a test at the boundary.
**[ADR 006](docs/adr/006-why-money-crosses-the-wire-as-decimal-strings.md)**

### Snapshot format — version 1

Recorded upstream bytes, verified by hash on load. A replayer **must refuse a
version it does not know.** Full spec: **[docs/snapshot-format.md](docs/snapshot-format.md)**.
Workflow guide: **[docs/snapshot-record-replay.md](docs/snapshot-record-replay.md)**.
Offline testing requirement and CI network isolation: **[docs/offline-testing.md](docs/offline-testing.md)**.

### Run record — version 3

```
hash = sha256(record JSON with the hash field omitted)
```

`prev_hash` is inside the hashed preimage — that is what makes the history a
chain rather than a pile. **The field set and their declaration order are part
of every hash**, so adding, removing or reordering a field is a version bump
plus a migration, never a tidy-up. `TestRecordHashIsPinned` fails in CI on the
commit that would have broken it.

Version 1 and Version 2 chains still load and still verify under this build:
each migration added its fields with `omitempty` after every earlier field, so
a legacy record encodes byte-for-byte as it did when it was written.
Version 3 added `reference.fetched_at`, which lets a stored reading say how
old its benchmark was when the reading was taken.

The chain also answers longitudinal questions derived on read, appending
nothing: `runstore.DetectTransitions` reconstructs integrity-state
transitions, and `runstore.MeasurabilityOf` reports how often a corridor was
measurable at all — how many scheduled sweeps produced a priced ladder. A
corridor that prices nothing measurable reports that plainly; an unmeasured
one reports unknown, never zero.

Full spec: **[docs/run-store.md](docs/run-store.md)**

What verification looks like — including broken-chain output: **[docs/verify-store.md](docs/verify-store.md)**

---

## Packages

| Package | Responsibility |
|:---|:---|
| `asset` | Corridor endpoints, verified issuers, the fiat-peg registry |
| `refrate` | Reference mid-market rates: two scored providers plus a diagnostic third, cached, cross-checked |
| `anchor` | SEP-1 discovery — can this anchor be priced at all, and which SEPs does it advertise? |
| `sep38` | Anchor RFQ client, with the fee-denomination identity |
| `dex` | On-chain pricing via Horizon pathfinding, plus market health |
| `route` | Ladder sweep, verdicts, integrity, and the shared wire shape |
| `checks` | Counterparty checks and metrics (including bounded upstream request cost classification for metric sweeps across sizes); qualify the headline, never move it |
| `runstore` | Hash-chained measurement history |
| `monitor` | Scheduled measurement, independent of HTTP |
| `snapshot` | Record and replay upstream responses |
| `server` | HTTP surface and the embedded UI (index.html, app.css, theme.js, app.js) |
| `cmd/ladder` | Measurement CLI |
| `cmd/wayfared` | Server and scheduler |
| `examples/api-consumer` | Worked example of reading the API correctly |

`anchor.Profile.SEPs()` returns the numbers of the SEPs an anchor advertises
in its `stellar.toml` — SEP-1 (the document itself), 6, 10, 12, 24, 31, 38 —
derived from the same fields `Priceable`, `SEP24`, `SEP31`, `SEP6`, `SEP10`
and `SEP12` already read, so the capability picture is legible in one call
rather than six separate booleans read by hand. `SEPCapabilities()` renders
the same list with a short name per SEP, and `Explain()` includes it.

---

## Running it

```bash
make run                        # measure USDC -> NGNC against live mainnet
go run ./cmd/ladder -to GHSC    # any verified corridor
go run ./cmd/ladder -to GHSC -json | jq
go run ./cmd/ladder -checks=false    # skip counterparty checks (no findings block)

go run ./cmd/wayfared                       # serve + measure every 6h
go run ./cmd/wayfared -serve=false          # scheduler only, no HTTP
go run ./cmd/wayfared -verify-store -data ./data
go run ./cmd/wayfared -export USDC-NGNC -format csv -data ./data > corridor.csv

make build-stamped && ./bin/wayfared -version   # which build produced this
```

`-version` names the code commit, the `data/` commit embedded at build time and
the Go toolchain, each labelled with the source that supplied it, because a
published figure can only be reproduced against a known build. A value no source
recorded prints as `unknown` rather than as a guess, which is why the stamp comes
from `make build-stamped`: `go run` records neither the release stamp nor VCS
settings, so under `go run` both commits read `unknown (unstamped)`.

`-export` verifies the corridor's hash chain first and refuses to write a CSV
from a chain that does not reconcile; see
[docs/run-store.md](docs/run-store.md#exporting-a-chain-as-csv).

Every `cmd/ladder` run also runs the same counterparty checks the server runs
(anchor toml, SEP-10/SEP-24, issuer flags), so `-json` output and
`/api/corridor` carry the same `findings` block for the same corridor.
`-checks=false` skips them when the extra latency is unwanted, and the JSON
then carries no findings block — the difference is a flag the operator chose,
not an accident of which binary produced the document.

Go 1.27+. Dependencies: `shopspring/decimal` and `BurntSushi/toml` — exactly
two, version-pinned, and enforced in CI so the surface cannot drift quietly
([docs/dependency-policy.md](docs/dependency-policy.md)). Both
binaries need live network access — there are no cached figures to fall back
on, by design.

What each `make` target runs and what CI runs:
**[docs/development-loop.md](docs/development-loop.md)** — including why
`make run` exits 1 on the default corridor.
When a live measurement fails, how to tell which upstream refused, and what to
do next: **[docs/live-measurement-failures.md](docs/live-measurement-failures.md)**.

Deployment, cost and backup: **[docs/deployment.md](docs/deployment.md)**

### HTTP API

```
GET /api/corridor?to=NGNC[&from=USDC][&sizes=1,10,100]
GET /api/corridor/trend?to=NGNC[&from=USDC][&limit=100]
GET /api/assets
GET /healthz
GET /                            embedded UI (index.html + app.css + theme.js + app.js),
                                 no build step
GET /app.css                     UI stylesheet
GET /theme.js                    UI theme bootstrap (runs before first paint)
GET /app.js                      UI script
```

Beyond the contracts above, one field to know: **`live`** is on every response.
`false` means the reading came from history because a live measurement failed,
and `stale` then carries its age. With no stored run, the request errors —
nothing is ever synthesised to fill the gap.
- [GET /healthz](docs/api.md#get-healthz)
- [GET /api/assets](docs/api.md#get-apiassets)
- [GET /api/corridor](docs/api.md#get-apicorridor)
- [GET /api/corridor/trend](docs/api.md#get-apicorridortrend)
- [GET /api/chain-heads](docs/api.md#get-apichain-heads) — pin the current stored chain tips
- Error responses and their machine-readable codes: [docs/errors.md](docs/errors.md)
- `GET /` embedded UI files (`index.html`, `app.css`, `theme.js`, `app.js`), no build step

Beyond the contracts above, two fields to know. **`live`** is on every
response: `false` means the reading came from history because a live
measurement failed, and `stale` then carries its age. With no stored run, the
request errors — nothing is ever synthesised to fill the gap.

Every quote also carries **`kind`** — `"dex"` for value settled entirely
on-chain through path payments, or `"anchor-sep38"` for a priced quote from an
anchor's own RFQ endpoint. The two can price the same pair differently, and a
client that conflated them would misattribute the loss to the wrong rail.
Every quote in a response is `"dex"` today — live pathfinding is the only
thing this project prices — but the field is on the wire from the start so a
caller never has to guess which rail a figure came from once anchor pricing
lands (a live SEP-38 round-trip has never been performed — see
[#180](https://github.com/Wayfare-labs/wayfare/issues/180)).
The API is public, keyless and read-only, and answers cross-origin requests
from any origin (`Access-Control-Allow-Origin: *`), so browser consumers on
another origin can call it directly. No credentials are ever attached to a
cross-origin read. A worked consumer — one small program that reads a corridor,
respects `live` and `scored`, and refuses to render a verdict it should not —
lives in `examples/api-consumer`, and the reading rules it encodes are written
out in **[docs/api-consumer.md](docs/api-consumer.md)**.

The `sizes` parameter overrides the default ladder (0.1 → 5000 USDC across
12 rungs). The default sizes and the rationale for each rung are documented
in **[docs/ladder-sizes.md](docs/ladder-sizes.md)**.

**`/healthz`** answers liveness and data age. `status` is process liveness;
`data` reports each corridor's newest stored record and its age
(`recorded_at`, `age_seconds`, `age_human`) — the thing actually at risk on a
`-history-first` deployment, whose served history is only as fresh as its last
deploy. `data` is `null` when no history exists to describe: unknown, never a
fabricated age. Alongside it, `freshness` reports the cross-corridor view in
one place: `chain_head` (the ledger Horizon is on right now),
`newest_record_at` and `record_count` over the whole run store. Each is
`null` when it cannot be known — Horizon unreachable, store unreadable or
empty — never a zero that would read as "very old" or "ledger 0".

`budget` reports the outbound Horizon quota: `capacity`, `refill_per_second`,
`available`, the waiters on each queue and the grants and refusals since start.
Every Horizon call — the scheduled sweep and each live request — spends from
one token bucket (`-horizon-rate-limit`, default 12/s; `-horizon-rate-burst`,
default 24), because Horizon's public limit is per IP and counts them together.
A sweep may borrow against future tokens so a run always completes; a live
request that cannot get one answers with a typed budget error instead of
waiting until the caller gives up, and `refused_live` counts those. `budget` is
`null` when the budget is disabled with `-horizon-rate-limit=0`.

Bodies are compact by default; append `&pretty=1` (or `?pretty` on an
endpoint with no other parameters) to any of the JSON endpoints to get an
indented body for a human reader.

Query parameters are strict: a parameter an endpoint does not recognise is a
`400`, so a typo like `?tp=NGNC` fails loudly instead of silently measuring
the default corridor.

Beyond the contracts above, key reference timestamps and fields on corridor responses include:
- **`live`**: present on every response. `false` means the reading came from history because a live measurement failed, and `stale` then carries its age. With no stored run, the request errors — nothing is ever synthesised to fill the gap.
- **`reference_as_of`** and **`reference_secondary_as_of`**: RFC3339 timestamps from the primary and secondary reference rate providers indicating when their respective rate was established by the upstream source. Completely omitted if the provider supplied no timestamp.
- **`reference_fetched_at`**: RFC3339 timestamp indicating when Wayfare last obtained the rate from the provider.

**The trend endpoint** answers "is this getting worse?" from the stored runs:
every run comes back oldest first, each carrying its integrity state, its
headline figures, the full reference it was scored against (both mids, the
divergence, and `scored_against`), and each rung's loss and verdict. Runs are
irregular snapshots, not a continuous series — the UI plots them as points at
named times and says so. An empty history is a `200` with zero runs, not an
error: a missing history is the answer, and the first day of a deployment is
exactly when a monitor is most read. `limit` (default 100, max 500) keeps the
most recent runs; the store is read, never measured.

The response also carries `divergence_stats`: how far the corridor's two
reference providers have disagreed across those same runs — a fact about the
**benchmark**, not the corridor, and it never feeds back into any run's
verdict or integrity state above. A run scored against a single provider has
no divergence to report and is excluded from the sample rather than counted
as zero. Below the documented minimum sample size (30 observations —
[docs/glossary.md](docs/glossary.md#metric-determination) has the general
rule), `determined` is `false` and `reason` says why; `mean_pct`, `stddev_pct`
and the trend fields are then absent rather than a precise-looking number.

The response also names the corridor's structural changes: `integrity_transitions`
lists every determined change between consecutive runs in the window, and
`latest_transition` is the most recent of them with both states named — so
"this corridor moved from DIRECT to NO-MARKET" is readable without diffing two
records by hand. A pair involving `UNKNOWN` is never reported: it cannot
establish that structure changed. The scheduler writes the same comparison to
its log after every sweep.

### UI

The interface is composed of embedded files (`server/index.html`, `server/app.css`, `server/theme.js`, `server/app.js`). Their light and dark
colour schemes are recorded, with measured contrast ratios, in
**[docs/qa/artifacts/272-color-schemes.md](docs/qa/artifacts/272-color-schemes.md)**;
the browser QA harness that produced the computed colours lives in
[docs/qa/README.md](docs/qa/README.md). The interactive state contract —
focus, hover, active, disabled, and the reduced-motion behaviour — is
specified in **[docs/ui-states.md](docs/ui-states.md)** and pinned by source
text in `go test`.

---

## Roadmap

Capability-based, no dates. The version names track the layer model above.

Where the project is now, and what moves it:

```
  CURRENT STATE          v1 done, hardening
        ↓                contract fidelity, boundary correctness, coverage
  V1 HARDENING
        ↓                metrics reachable, recorded, and rendered
  V2 COMPLETION
        ↓                statistics over a history that records measurements
  V3 PREPARATION
```

A capability is marked **DONE** only where the repository supports it end to
end — implemented, reachable from the API, and tested. Merged-but-unreachable
code is marked as what it is.

**v1 — Quote engine.** **DONE**, in hardening. Ladder sweep, verdicts, integrity
taxonomy, cross-checked reference rates, recorded snapshots, pinned arithmetic.

**v2 — Corridor intelligence.** **IN PROGRESS**, and further from done than the
merge log suggests. Counterparty checks are **DONE**: seven run per corridor and
appear in every live response (`checks.Runner.Default()`), and
[docs/adding-a-check.md](docs/adding-a-check.md) walks the path to an eighth.
Market-quality metrics are **reachable and recorded**: a corridor sweep runs the
default set — spread, liquidity concentration, observed depth, and the book's
deviation from the reference mid — and they appear in `findings.metrics` on a
live response and in every recorded run ([#577](https://github.com/Wayfare-labs/wayfare/issues/577)).
Two are deliberately not in the default set because each costs a pathfinding
sweep the ladder has already paid for: executable depth
(`DepthMetric.RunExecutable`) and price impact (`PriceImpactMetric`). Those are
reachable to a caller who registers them, and the CLI and UI do not render
metrics yet. Path concentration (`fragmentation.paths`, one pathfinding
request) is reachable the same way, and `runstore.FragmentationOf` reads it
back across stored runs to say whether a corridor's executable value is
concentrating into fewer paths ([docs/run-store.md](docs/run-store.md#path-concentration-over-time)). Effective transfer cost (`route.Decompose`) is still merged with no
caller, and the health score that would blend these numbers is unreachable by
decision ([ADR 009](docs/adr/009-why-the-health-score-stays-off-the-wire.md)).
Layers 1 and 2.

**v3 — Quantitative execution risk.** **BACKLOG.** Effective transfer cost decomposed into
FX loss, fees, slippage and expected failure cost, each computed and reported
separately. A route with a worse headline rate can be cheaper all-in, and
showing that is the point. Expected failure cost stays **explicitly unknown**
until failure history exists.

**v4 — ML-assisted prediction.** **NOT YET.** Layer 3. Failure probability,
expected slippage, anomaly detection, route deterioration. Blocked twice over.
First on months of history: failure prediction needs observed failures, anomaly
detection needs a baseline of normal, and `runstore` has been collecting for
days. Second, and less obviously, on *what* is being collected — a run record
stores headline figures and no metrics, so today's history could not support
this analysis however long it ran. Training on that and publishing the output
would break the project's central rule.

**v5 — Verifiable attestations.** **NOT YET.** Layer 4. Signed or on-chain corridor
integrity a contract could read. Deferred because it introduces a
publisher-trust assumption the project does not currently have: today every
figure is independently reproducible from recorded bytes, and an oracle asks
readers to trust the publisher instead. That trade needs to be worth something
first.

**Explicitly not planned.** Settlement primitives — escrow, custody, payment
execution. Wayfare stopped being a router because measurement proved the
corridor structurally broken at every size. It analyses corridors; it does not
move money through them. If settlement ever earns a place it is a new project
with its own evidence, not an extension of this one.

## Where to start

Issues are labelled by area and by difficulty, and assigned to a roadmap
milestone so you can see which part of the project your work moves. Start with
[`good first issue`](https://github.com/Wayfare-labs/wayfare/labels/good%20first%20issue).

The live source of open work is the
**[issue tracker](https://github.com/Wayfare-labs/wayfare/issues)**.
[docs/backlog.md](docs/backlog.md) is a dated snapshot of the gaps found in the
tree at commit `93f5cda` (2026-08-24), each with the file or response that
evidenced it; much of it has since been done, so check the linked issue before
relying on an entry.
The dated review of the open `good first issue` label set is
**[docs/good-first-issue-audit.md](docs/good-first-issue-audit.md)**.

New here? The **[first 15 minutes](docs/first-15-minutes.md)** walkthrough goes
from a fresh clone to a reproduced measurement, and
**[docs/troubleshooting.md](docs/troubleshooting.md)** answers the four
stumbles people actually hit — rate limits, a sleeping deployment, a
`stellar.toml` that will not resolve, a chain that will not verify.

**Milestones:**

- [V1 — Hardening](https://github.com/Wayfare-labs/wayfare/milestone/1) —
  contract fidelity, boundary correctness, coverage, deployment reliability
- [V2 — Execution economics](https://github.com/Wayfare-labs/wayfare/milestone/2) —
  making the market-quality measurements reachable, recorded and rendered
- [V3 — Market structure & history](https://github.com/Wayfare-labs/wayfare/milestone/3) —
  statistics over recorded history, once records carry measurements
- [V4+ — Future (not active)](https://github.com/Wayfare-labs/wayfare/milestone/4) —
  research spikes only; nothing here is an implementation task

**Labelling convention:**

- `difficulty:easy` — well-scoped, a few hours
- `difficulty:medium` — multi-file, needs design judgement
- `difficulty:hard` — architectural; discuss before building
- `needs-maintainer-review` — the design is **not settled**. A PR may be
  rejected on approach rather than on execution, so agree the shape first
- `blocked` — **do not start.** Waiting on something that does not exist yet

**Maintainer-owned areas.** These are not closed to contribution, but an error
in them invalidates published measurements rather than breaking a feature, so
expect close review and discuss the approach first:

- dex pricing arithmetic
- verdict thresholds
- the integrity taxonomy
- SEP-38 fee handling
- the check engine and how results compose
- the corridor health score — how signals become one published number. Merged
  and **not reachable by decision** (`route/health_score.go` has no non-test
  caller, and its blended value is deliberately absent from the wire). Its
  component metrics are reachable since 2026-10-22, which is why the decision
  is now written down rather than implied: see
  [ADR 009](docs/adr/009-why-the-health-score-stays-off-the-wire.md). It is a
  judgement of the same class as the verdict bands

Each area's blast radius, what defends it, and what is *not* owned:
**[docs/maintainer-owned-areas.md](docs/maintainer-owned-areas.md)**.

Everything else — UI, CLI, docs, tests, new corridors, reference providers,
storage backends — is open. Adding a corridor is the highest-value first
contribution and has its own guide:
**[docs/adding-a-corridor.md](docs/adding-a-corridor.md)**

Read [CONTRIBUTING.md](CONTRIBUTING.md) first. The invariants there are hard
constraints, not style preferences. Submissions follow the templates in
[.github/ISSUE_TEMPLATE/](.github/ISSUE_TEMPLATE/) and
[.github/pull_request_template.md](.github/pull_request_template.md).

**Questions?** The [contributor FAQ](docs/contributor-faq.md) covers what the
project does and does not do, how to get set up, what is not built yet, and how
to check a claim against the code. Ask the rest in
[Discussions → Q&A](https://github.com/Wayfare-labs/wayfare/discussions/categories/q-a).
What contributors have actually asked here, with each answer checked against the
code: **[docs/discussion-questions.md](docs/discussion-questions.md)**.

---

## Non-goals

These keep the project shippable and legal for a small team:

- **Not an anchor.** Never issues tokens or holds reserves.
- **Not custodial.** Never takes possession of funds.
- **Not a money transmitter.** No custody, so no licensing surface.
- **Not a KYC provider.** Delegated to anchors via SEP-12.

The full register — what this project refuses to build, and why, plus the
"not yet, blocked on evidence" items — is **[docs/non-goals.md](docs/non-goals.md)**

---

## Verification status

| Claim | Status |
|---|---|
| NGNC / GHSC / KESC issuer `GASBV6W7…FQGXZY6` | Verified from ngnc.online stellar.toml, 2026-08-08 |
| GHSC and KESC are `status="pending"` | Verified from the same document |
| NGNC anchor lacks SEP-38 | Verified from live stellar.toml |
| Corridor figures in docs/ | Measured, live Horizon strict-send, timestamped |
| Recorded snapshots | Hash-verified on load; provenance refuses a dirty tree |
| Container image scan | Run in CI on the image it has just built. Measured 2026-09-25 on Go 1.22.12: the image's own packages clean; the standard library carried 22 `HIGH`/`CRITICAL` advisories, recorded rather than gated. Measured 2026-10-17 on Go 1.27.2: 0 `HIGH`/`CRITICAL` advisories — every fix is on the 1.24+ line, none on 1.22. See [SECURITY.md](SECURITY.md) |
| SEP-38 fee identity | Verified against SEP-0038 spec text, pinned in golden files |
| USDC issuer is Circle's | **Not yet verified** against circle.com stellar.toml |
| Live SEP-38 round-trip | **Verified** — recorded fixture from testanchor.stellar.org in `sep38/testdata/live/` |
| Public deployment | Running at [wayfare-cdb9.onrender.com](https://wayfare-cdb9.onrender.com/); `/healthz` verified 200 on 2026-08-24 |
| Continuous measurement | **Not yet running** — no sweep has reached `main` since 2026-08-22. The push rejection (#63) was fixed by switching to pull requests; the current blocker is that Actions may not create a pull request ([#555](https://github.com/Wayfare-labs/wayfare/issues/555)), which failed every scheduled run to 2026-10-17. The workflow's steps are exercised offline by `go test ./measure`; **the route is not yet confirmed against a live run** — that needs the `MEASURE_TOKEN` secret ([docs/deployment.md](docs/deployment.md#running-the-ci-path)) and a merged measurement pull request. Until then the served history is frozen at its last successful sweep |

Unverified claims are marked in the code at the point they are used.

Reference rates come from official/interbank figures. For currencies under
exchange controls the rate people actually transact at can diverge, so this is
a defensible benchmark rather than ground truth — and it is the charitable
direction for the corridors measured here.

---

## License

The code is Apache-2.0. See [LICENSE](LICENSE).

The measurement data (`data/`, and the manifests of recorded snapshots) is
CC BY 4.0. See [data/LICENSE](data/LICENSE). Third-party reference rates
embedded in the records are excluded and stay under their providers' terms:
[docs/data-licence.md](docs/data-licence.md) lists what is covered and what is
not.

<!-- wave-stale Cjay-Cyber-2 issues 176 174 -->

- [Endpoints](docs/api.md#endpoints) embedded files, no build step

- [HTTP API Reference](docs/api.md#endpoints)

- [`GET /`](docs/api.md#endpoints) — Health check and cluster readiness.

- [GET /](#endpoints) — returns health status and version info

The UI is served as embedded files with no build step required.

- [`GET /`](docs/api.md#endpoints) — Health and operational overview.
