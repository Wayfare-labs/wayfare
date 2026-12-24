# Glossary

Every state a reader can meet in a Wayfare response, across five vocabularies.
Each vocabulary answers a different question; none is a substitute for another.

**Verified against:** the code at commit `b36a3af`, 2026-08-25.

---

## Vocabulary map

| Vocabulary | Question answered | Where it lives |
|:---|:---|:---|
| [Verdict](#verdict) | How far below fair value does this route fall? | `route/route.go` |
| [Integrity](#integrity) | Does this corridor have an independent market? | `route/route.go` |
| [Reference agreement](#reference-agreement) | Do the two benchmark providers agree? | `refrate/cross.go` |
| [Check result](#check-result) | Did the check establish the fact, and what was it? | `checks/checks.go` |
| [Freshness](#freshness) | Is this measurement live or served from history? | `route/wire.go` |

Supplementary vocabularies appear alongside them but are not primary
classifications:

| Vocabulary | Question answered | Where it lives |
|:---|:---|:---|
| [Severity](#severity) | How bad is a check failure? | `checks/checks.go` |
| [Parallel status](#parallel-status) | Was a street-market rate available? | `refrate/parallel.go` |
| [Quote kind](#quote-kind) | Which rail priced this quote — on-chain DEX or an anchor's own rate? | `route/route.go` |
| [Divergence trend](#divergence-trend) | Are the two reference providers agreeing more or less over time? | `analysis/divergence.go` |
| [Benchmark movement / Corridor movement](#benchmark-movement--corridor-movement) | Did the headline loss change because the benchmark moved, or because the corridor moved? | `runstore/movement.go` |
| [Measurability](#measurability) | Did a scheduled sweep produce a priced ladder? | `runstore/measurability.go` |

---

## Verdict

**Question:** How far below fair value does this route fall?

Grades a single route's effective rate against the independent mid-market
rate. Loss is measured as the percentage gap between what the route delivers
and what the mid-market rate promises.

| Verdict | Loss range | Meaning |
|:---|:---|:---|
| `GOOD` | ≤ 3% | Comparable to a competitive remittance service |
| `FAIR` | ≤ 8% | Worse than the best providers, not unreasonable |
| `POOR` | ≤ 20% | Expensive, and the user should be told so clearly |
| `UNUSABLE` | > 20% | Not a fee — value destruction. The tool recommends against it |
| `UNKNOWN` | — | Could not be scored, normally because no reference rate was available. Never presented as a recommendation |

**Thresholds are anchored to the incumbent market.** Established remittance
corridors run a total cost in the 3–8% band, so `GOOD` means "as good as
what already exists" rather than "good for a DEX."

A route scoring better than mid is reported as 0% loss rather than a negative
cost, because a negative "cost" reads as profit and invites misplaced
confidence in a thin market.

**`VerdictUnusable` means "recommend nothing"** — when every size across the
ladder grades UNUSABLE, the result carries `recommended: null`. Not the best
of a bad set. Nothing.

**Source:** `route/route.go` — `Verdict`, `verdictFor()`, `ThresholdGood`
(3), `ThresholdFair` (8), `ThresholdPoor` (20).
Checked 2026-08-25.

---

## Integrity

**Question:** Does this corridor have an independent market?

Describes the corridor's structural state — a different question from how
good its pricing is. Carried alongside the verdict, never folded into it,
because collapsing them discards the reason a corridor failed.

| Integrity | Meaning |
|:---|:---|
| `DIRECT` | At least one path reaches the destination without routing through another fiat-pegged token, with two-sided executable liquidity. An independent market exists. |
| `ONE-SIDED` | At least one path reaches the destination without routing through another fiat-pegged token, but liquidity exists only on entry (no exit bids). |
| `DERIVATIVE` | Every available path traverses another fiat-pegged token. The corridor inherits that token's liquidity and failure modes on top of its own. `depends_on` names what it depends on. |
| `NO-MARKET` | Horizon returned no path at any size. The absence of a price, not a bad one. |
| `UNKNOWN` | Structure not established — normally an unreachable upstream or a request that never landed. Nothing was learned about the corridor. |

`DERIVATIVE` examines **every path**, not the best one. A single path that
avoids fiat intermediaries proves an independent market exists, regardless of
what the other paths do.

`UNKNOWN` separates "nothing was learned" from "nothing exists". Both produce
identical zero-valued figures, so a caller that conflated them would publish
"0.00% floor loss" as a measurement of the corridor when it was a measurement
of the network.

`NO-MARKET` is a finding about the corridor. `UNKNOWN` is an absence of
information.

**`Priceable()`** returns true for `DIRECT` and `DERIVATIVE` — the states
where pricing is possible.

**Source:** `route/route.go` — `Integrity`, `classify()`.
`route/ladder.go` — `Failed()`, `PartiallyFailed()`.
Checked 2026-08-25.

---

## Reference agreement

**Question:** Do the two benchmark providers agree?

Two providers are queried per measurement. Rates are **never averaged** — a
blended mid names no provider, and every figure must be traceable to a source
a reader can check. One mid is chosen; the record says which.

| Agreement | Divergence | Scored against | Meaning |
|:---|:---|:---|:---|
| `AGREE` | ≤ 2% | The primary | Both providers agree within normal range |
| `DISAGREE` | 2–10% | The **more conservative** mid (the one producing the higher loss) | Genuine disagreement, scored conservatively |
| `STALE` | any, >48h apart | The fresher feed | The gap measures lag, not disagreement |
| `MALFUNCTION` | > 10% | **Nothing.** No verdict is issued | The two are not disagreeing about the rate — they are measuring different things |
| `SINGLE` | — | The one that answered | Only one provider answered; uncorroborated, and says so |

**Why 2% for agreement.** Two feeds quoting the same official rate should
agree to well inside one percent. Measured live on 2026-08-21,
exchangerate-api and currency-api quoted USD/NGN at 1348.0585 and 1350.2568
— 0.16% apart. Two percent is an order of magnitude above observed normal.

**Why 10% for malfunction.** Beyond 10% the feeds are not disagreeing about
the rate, they are measuring different things — a different pair, an official
rate against a parallel-market one, or a misplaced decimal. Wayfare cannot
adjudicate which is the benchmark, and a verdict would be an artefact of that
choice rather than a measurement.

**Conservative scoring on DISAGREE.** The larger mid produces the larger
loss. Choosing it ensures the project's bias against flattering a corridor
holds even when providers disagree.

**Diagnosing DISAGREE.** The conservative rule can say a disagreement exists,
not which side is wrong. An optional third provider (`floatrates`) is consulted
only on `DISAGREE` and reports which primary is farther from it in
`reference_diagnostic`. It is never averaged into the benchmark and never moves
the scored mid; see [reference providers](reference-providers.md).

**`Scorable()`** returns false for `MALFUNCTION` — a verdict derived from
a malfunctioning benchmark is not a measurement.

**Source:** `refrate/cross.go` — `Agreement`, `reconcile()`,
`DivergenceAgree` (2%), `DivergenceMalfunction` (10%), `StaleGap` (48h).
Checked 2026-08-25.

---

## Check result

**Question:** Did the check establish the fact, and what was it?

Every check produces one of three results. The third is the point.

| State | `Determined` | `Passed` | Meaning |
|:---|:---|:---|:---|
| **Determined and passed** | `true` | `true` | The check ran and the fact holds |
| **Determined and failed** | `true` | `false` | The check ran and the fact does not hold |
| **Not determined** | `false` | (meaningless) | The check could not establish either way — **not a failure** |

**Undetermined is not a failure.** An anchor that publishes no SEP-10
endpoint is a different fact from one whose endpoint is dead, and both differ
from one that works. `Determined` is a separate field from `Passed`, so
"unknown" cannot be expressed as a zero, a default, or a false.

Every undetermined result carries a **`Reason`** explaining what could not be
established and why. "Could not determine" with no explanation is an
assertion, not an observation.

`Failed()` is a method that returns `true` only for determined failures.
`!Passed` is also true for undetermined results — the distinction this
system exists to preserve.

**Checks qualify the headline. They never move it.** No check result, at any
severity, may change integrity or a verdict. Those are derived from
pathfinding and a reference rate; letting observations about third parties
rewrite them would make the headline unfalsifiable.

**Source:** `checks/checks.go` — `CheckResult`, `Determined`, `Passed`,
`Failed()`, `Undetermined()`.
`docs/checks.md` — the full contract.
Checked 2026-08-25.

---

## Freshness

**Question:** Is this measurement live or served from history?

Every API response carries a `live` boolean. The case where it is false is
unmistakable by design.

| State | `live` | `stale` | Meaning |
|:---|:---|:---|:---|
| **Live** | `true` | absent | Measured now against live upstreams |
| **Stale** | `false` | present | Served from the run store because a live fetch failed |

`live` is **always present and never omitted**, so a client that ignores the
field cannot mistake a stored reading for a fresh one by its absence.

When `live` is false, the `stale` block carries:
- `recorded_at` — when the measurement was taken
- `age_seconds` — how old it is
- `age_human` — human-readable age

**Nothing is ever fabricated to fill a gap.** When a live fetch fails and no
stored run exists, the request errors rather than returning a plausible
number. The `stale` block exists so the case where a stored run *does* exist
is unmistakable.

**Source:** `route/wire.go` — `CorridorJSON.Live`, `StaleJSON`.
`server/api.go` — `staleJSON()`.
Checked 2026-08-25.

---

## Severity

**Question:** How bad is a check failure?

Orders what a reader sees first. Carries no arithmetic weight and never feeds
back into a verdict.

| Severity | Meaning | Example |
|:---|:---|:---|
| `critical` | A failure that can cost a user their funds | Clawback enabled, authorization revocable |
| `warning` | A failure that makes a route less reliable | Dead declared endpoint |
| `notice` | A discrepancy worth knowing | Declared behaviour differs from observed |
| `info` | Context; not a problem | An issuer's auth_immutable flag is set |

`Worst()` returns the highest severity among **failed** checks only.
Undetermined results are excluded: not knowing something is not a finding
against the subject.

**Source:** `checks/checks.go` — `Severity`, `SeverityCritical`,
`SeverityWarning`, `SeverityNotice`, `SeverityInfo`.
`docs/checks.md` — severity table.
Checked 2026-08-25.

---

## Parallel status

**Question:** Was a street-market rate available?

The parallel/street-market rate is reported alongside the official mid and
**never blended into it**. The official rate and the parallel rate answer two
different questions: a user converting through a bank cares about the
official rate; a user converting on the street cares about the parallel one.

| Status | Meaning |
|:---|:---|
| `REPORTED` | A defensible parallel mid was obtained. `parallel_mid` and `parallel_gap_pct` are meaningful. |
| `UNABLE-TO-DETERMINE` | No parallel mid could be reported — no source configured, source failed, or the number cannot be defended. `parallel_reason` explains which. |

The gap (`parallel_gap_pct`) is a signed percentage of the official mid:
positive when the parallel rate quotes more units of quote per base than the
official rate — the usual direction when a currency's street value is weaker
than its official one.

**The official verdict and every loss figure are scored without reference to
the parallel rate.** It is a second reference dimension, not a replacement.

**Source:** `refrate/parallel.go` — `ParallelStatus`, `Parallel`,
`ParallelAgainst()`.
Checked 2026-08-25.

---

## Metric determination

**Question:** Was the metric measured, and what was it?

Metrics (spread, depth, price impact, concentration, deviation) follow the
same three-valued discipline as checks, applied to quantities rather than
booleans.

| State | `Determined` | `Value` | Meaning |
|:---|:---|:---|:---|
| **Determined** | `true` | meaningful | The metric was measured. `Value` and `Unit` carry the result. |
| **Not determined** | `false` | (omitted) | The metric could not be measured. `Reason` explains why. |

An unmeasurable metric carries `Determined: false`, never `Value: 0`. A
spread of nothing and a spread that could not be read are different facts,
and zero is a plausible-looking number for the second.

**Source:** `checks/metric.go` — `MetricResult`, `RunMetric()`.
[docs/checks.md](checks.md) — the two-shape contract.
Checked 2026-08-25.

---

## Quote kind

**Question:** Which rail priced this quote — on-chain DEX or an anchor's own rate?

Wayfare measures on-chain DEX liquidity. An anchor's own SEP-38 rails can price
the same pair differently, and a client that could not tell the two apart
would risk attributing loss to the wrong one.

| Kind | Meaning |
|:---|:---|
| `dex` | Settled entirely on-chain through Horizon path payments. Ends in a token, not a bank account — a separate redemption step still has its own cost. |
| `anchor-sep38` | A quote from an anchor's RFQ endpoint, which can terminate in an actual bank account. |

**Every quote in a response is `dex` today.** Live pathfinding is the only
thing this project prices; anchor pricing is tracked separately (a live
SEP-38 round-trip has never been performed — see the verification status in
[README.md](../README.md)). `kind` is on the wire from the start anyway, so a
client is never in the position of having to guess which rail a number came
from once anchor pricing lands, or of silently comparing two different
products as though they were one.

`Source` (a free-form string — an anchor's domain, or `"stellar-dex"`) already
names *where* a quote came from. `Kind` is the structured, closed-set answer
to *what kind of rail that is*, which a client can switch on without parsing
a domain name.

**Source:** `route/route.go` — `Kind`, `KindDEX`, `KindAnchorSEP38`, `Quote`.
`route/wire.go` — `QuoteJSON.Kind`, `ToQuoteJSON()`.

---

## Floor

**Question:** What does the corridor lose at its smallest measured size?

The **floor** is the loss percentage at the smallest size the ladder priced
(`floor_loss_pct`), and `floor_size` is the size it was measured at. At dust
size price impact is negligible, so what remains is the corridor's **spread**
— its structural floor — rather than a depth effect. A floor above the
[unusable](#verdict) threshold (20%) means no size can be acceptable, because
every larger size stacks slippage on top of it.

The floor is a summary of the ladder, not a verdict. It is read from the priced
rungs; `worst_loss_pct` / `worst_size` name the other end of the same ladder.
When nothing priced — a `NO-MARKET` or `UNKNOWN` run — there is no floor to
report, and the zero is the absence of a measurement rather than a 0% loss.

**Source:** `route/ladder.go` — `Floor`, `FloorSize`, `WorstLoss`,
`WorstSize`. `route/wire.go` — `floor_loss_pct`, `floor_size`.
Checked 2026-10-19.

---

## Divergence trend

**Question:** Are the two reference providers agreeing more or less over time?

`DivergencePct` is recorded on every run that had two providers to compare —
see [Reference agreement](#reference-agreement). A single run's divergence is
a fact about that measurement; whether it is *widening* across many runs is a
fact about the **benchmark itself**, not about the corridor it happened to be
scoring. `GET /api/corridor/trend` reports this as `divergence_stats`,
computed over the same window of runs the trend response carries.

| Field | Meaning |
|:---|:---|
| `observation_count` | How many of the runs in this response actually carried a divergence figure |
| `determined` | Same three-valued discipline as [Metric determination](#metric-determination): `false` below the minimum sample size |
| `mean_pct` / `stddev_pct` | Present only when `determined` |
| `trend_direction` | `improving`, `stable`, or `worsening`; present only with enough observations for a trend, a higher bar than `determined` alone |

**A run scored against a single provider (`SINGLE` agreement) is excluded
from the sample, not counted as zero.** That run had nothing to diverge
from — folding it into a zero would understate how often, and how far, the
benchmark has actually disagreed. `observation_count` can therefore be
smaller than the number of runs in the response.

**Regime is not reported here.** `analysis.DefaultRegimeThresholds` is
calibrated to loss percentages, an unrelated scale — applying it to a
divergence series would publish a classification against thresholds nobody
chose for that purpose. The thresholds themselves, and the justification for
them, are in [regime-classification.md](regime-classification.md).

**Never moves a verdict or an integrity state.** Like every check and metric
in this project, this is a measurement of the benchmark's own behaviour,
reported alongside the corridor's history and never fed back into it.

**Source:** `analysis/divergence.go` — `DivergencePctSeries()`,
`DivergenceHistory()`. `server/trend.go` — `DivergenceStatsJSON`.
Checked 2026-08-30.

---

## Benchmark movement / Corridor movement

**Question:** Did the headline floor-loss change because the benchmark moved, or because the corridor moved?

A loss figure can worsen in two completely different ways: the exchange rate offered by the corridor fell, or the independent mid used to score it rose. Without separating them, a corridor that is holding its rate looks broken when the benchmark moves against it. `runstore/movement.go` reads both mids already stored per run and attributes each change.

| Field | Meaning |
|:---|:---|
| `benchmark_pct` | How much the benchmark's own mid moved: (mid₂ − mid₁) / mid₁ × 100. A positive value means the reference rate appreciated. |
| `corridor_pct` | How much the corridor's own effective rate moved: (rate₂ − rate₁) / rate₁ × 100, measured against the corridor's earlier rate so a benchmark move cannot appear in it. |
| `loss_pct_change` | The change in the headline floor loss between the two runs (loss₂ − loss₁). |

**Most often confused with `loss_pct_change`.** Corridor movement is measured
against the corridor's own earlier rate, so benchmark movement cannot appear
in `corridor_pct`. A `loss_pct_change` that worsened while `corridor_pct` held
at zero means the yardstick moved, not the corridor. A `corridor_pct` drop
with a stable `benchmark_pct` means the corridor itself deteriorated.

**An unknown is never zero.** An unpriced run carries no effective rate, so
`corridor_pct` and `loss_pct_change` are left empty. A run whose benchmark was
never scorable leaves `benchmark_pct` empty. A measured `"0"` (both runs
priced, corridor genuinely still) is distinct from an empty field (no price to
compare).

**Derived on read.** The comparison appends nothing to the run chain, so no record hash changes and no migration is required.

**Source:** `runstore/movement.go` — `BenchmarkMoved()`, `BenchmarkMovement()`,
`MovementsFromRecords()`.
Checked 2026-12-18.

---

## Measurability

**Question:** Did a scheduled sweep produce a priced ladder?

Uptime of the *measurement*, not of the service. A sweep can complete successfully and still produce no measurement — if Horizon returned no path, there is no price and no loss figure to analyse. Measurability tracks how often the corridor is *priceable*, distinct from how often the service is *reachable*.

| State | `measurable` | Meaning |
|:---|:---|:---|
| **Measurable** | `true` | The sweep produced at least one priced rung. A ladder whose smaller sizes failed while larger ones answered is still measurable. |
| **Not measurable** | `false` | No priced rung was obtained — a `NO-MARKET` corridor (Horizon answered that no path exists), an `UNKNOWN` outage (nothing was learned), or a ladder where every rung failed to price. |

`uptime_pct` is the fraction of recorded runs that were measurable. With no
recorded history it is absent (uptime unknown), never zero — a corridor that
*was not measured* is not a corridor that was *never measurable*.

**Most often confused with [Integrity](#integrity).** A `NO-MARKET` corridor is
not measurable. A service that is up while Horizon is down scores 100% HTTP
uptime and 0% measurement uptime. The distinction is the point: `DIRECT` means
an independent market exists; *measurable* means a sweep priced it in this
run. A `DIRECT` corridor that prices badly is measurable; a `NO-MARKET`
corridor is not, regardless of its integrity state.

**Derived on read.** No run-record field is added; the reader classifies existing records from their stored integrity string and rung data.

**Source:** `runstore/measurability.go` — `Measurable()`, `MeasurabilityOf()`,
`MeasurabilityHistory()`, `SummarizeMeasurability()`.
Checked 2026-12-18.

---

## How the vocabularies interact

The vocabularies are deliberately independent. A corridor can be:

- `DIRECT` + `GOOD` + `AGREE` — an independent market, a good price, and
  the benchmarks agree. The best case.
- `DIRECT` + `UNUSABLE` + `AGREE` — an independent market, but every route
  destroys value. The corridor is broken; the benchmark is fine.
- `DERIVATIVE` + `POOR` + `DISAGREE` — no independent market, an expensive
  price, and the benchmarks disagree (scored conservatively).
- `NO-MARKET` + `UNKNOWN` + `SINGLE` — no path exists, no verdict to grade,
  one benchmark answered.

**No vocabulary may override another.** Integrity and verdict are derived from
pathfinding and a reference rate. Check results qualify them without moving
them. Agreement determines whether verdicts may be derived at all. Freshness
labels the measurement's provenance. Each answers its own question.

---

## Related

- [README.md](../README.md) — shared contracts section, where these
  vocabularies are first mentioned
- [docs/checks.md](checks.md) — the full check contract, including the
  three-valued result and the composition rule
- [docs/snapshot-format.md](snapshot-format.md) — how recorded bytes make
  these states testable
- [CONTRIBUTING.md](../CONTRIBUTING.md) — project invariants, including the
  verdict thresholds and the recommendation rule
