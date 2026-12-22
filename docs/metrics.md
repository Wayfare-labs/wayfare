# Metrics methodology

**Status: v1, current as of 2026-12-18.** *(Metric `#119` — structural floor over time — is blocked on #93 and not yet measured; no figure is published for it here.)* One page per metric: definition, unit,
data source, what it cannot determine, and what undetermined means for it.

Every claim about the code is checked against the code at time of writing. Future
capabilities are marked as future. A negative or inconclusive finding is a valid
result and is reported as one.

**Adding a metric** is a separate document:
[docs/adding-a-metric.md](adding-a-metric.md) walks the interface, the evidence
rules, the tests and how a metric reaches the wire. A metric's page belongs here
once it is measured: this document is the figure's provenance, the guide is the
implementation's.

**Where these are measured.** Since 2026-10-22 every corridor sweep runs metrics
beside its checks (`checks.Runner.ForCorridor`, [#577](https://github.com/Wayfare-labs/wayfare/issues/577)),
so a measured corridor's `findings.metrics` block is non-empty. The default set
includes the four order-book metrics below — `spread.bid-ask`,
`concentration.liquidity`, `depth.observed`, and `deviation.book-vs-reference` —
plus three free metrics fed from the ladder's measured rungs:
`floor-loss.reference-mid`, `depth.executable`, and `price-impact.size`. Those
three reuse the rungs the ladder already priced and make no additional
pathfinding request. The probing variants of executable depth and price impact
remain available for standalone use, and `fragmentation.paths` is reachable but
not in the default set: it costs one pathfinding request per corridor, and
adding it is the budget decision described in
[maintainer-owned-areas.md](maintainer-owned-areas.md#5-check-engine-and-composition). A metric reported as
undetermined was run and could not be measured; a metric absent from the block
was not run at all, and the two are different facts.

---

## Verdict metrics

### loss_pct — Loss against mid

**Definition.** How far the achieved (effective) rate falls below the reference
mid-market rate, as a percentage:

```
loss_pct = (mid - effective_rate) / mid × 100
```

Clamped to zero: a route better than mid is reported as 0% loss rather than
negative, since a negative "cost" reads as profit and invites misplaced
confidence in a thin market.

**Unit.** Percent (decimal string on the wire, full precision).

**Data source.** `route/route.go`, `Quote.score()`. The effective rate comes
from Horizon pathfinding (send amount / receive amount). The reference mid comes
from a cross-checked pair of independent rate providers (see `refrate`).

**What it cannot determine.** Whether the loss reflects a fair comparison — the
reference mid itself may be stale, divergent between providers, or unavailable
entirely. When the cross-check is unscorable, no loss figure is published (see
`scored`).

**Undetermined.** When `scored` is false, `loss_pct` is not published at all.
The corridor is reported with no verdict and no loss figure.

**Source checked:** `route/route.go` lines 241–253, `route/wire.go` line 179.

---

### verdict — Route grade

**Definition.** A qualitative grade derived from `loss_pct` against fixed
thresholds:

| Verdict | Loss | Meaning |
|:---|:---|:---|
| `GOOD` | ≤ 3% | Comparable to a competitive remittance service |
| `FAIR` | ≤ 8% | Worse than the best providers, not unreasonable |
| `POOR` | ≤ 20% | Expensive, and the user is told so plainly |
| `UNUSABLE` | > 20% | Not a fee — value destruction |

**Unit.** Enum string: `GOOD`, `FAIR`, `POOR`, `UNUSABLE`, `UNKNOWN`.

**Data source.** `route/route.go`, `verdictFor()`. Grades the full-precision
`loss_pct` value — the same value published on the wire, so the number and the
grade always reconcile.

**What it cannot determine.** Whether the grade is appropriate for the
corridor's risk profile. A thin market with a 2% loss may be less reliable than
a deep market with a 5% loss; verdict captures cost, not certainty.

**Undetermined.** `UNKNOWN` when no reference rate was available. Never presented
as a recommendation.

**Source checked:** `route/route.go` lines 97–108, `route/route_test.go`
`TestLossPctReconcilesWithVerdict`.

---

### floor-loss.reference-mid — Smallest priced rung vs reference mid

**Definition.** The loss at the smallest priced ladder rung, computed against
the scorable reference mid:

```
loss = max(0, (reference_mid - effective_rate) / reference_mid × 100)
```

**Unit.** Percent (decimal).

**Data source.** The effective rate and send size of the ladder's smallest
priced rung, plus the mid and provider from `refrate`. The metric reuses the
ladder measurement and makes no additional pathfinding request. Its evidence
records the rung size, effective rate, reference mid, and provider.

**What it cannot determine.** Whether the observed floor is caused by market
pricing or route structure. It measures the loss at one rung; it does not
attribute that loss to spread or depth.

**Undetermined.** When no rung was priced, the reference mid is missing or
unscorable, or the reference provider is unavailable. An unscorable reference
is never treated as a valid benchmark.

**Source checked:** `checks/metric_floor_loss.go`, `route/ladder.go`.

---

### floor_loss_pct — Best-case loss

**Definition.** The lowest `loss_pct` across all priced sizes in the ladder,
typically at the smallest size where price impact is negligible.

**Unit.** Percent (decimal string, 2dp on the wire).

**Data source.** `route/ladder.go`, computed as the minimum `LossPct` across
all priced rungs.

**What it cannot determine.** Whether the floor is representative — it is
measured at a specific point in time and may change with market conditions.

**Undetermined.** When no size produces a priced quote (NO-MARKET corridor).

**Source checked:** `route/ladder.go`, `route/wire.go` line 194.

---

### worst_loss_pct — Worst-case loss

**Definition.** The highest `loss_pct` across all priced sizes in the ladder,
typically at the largest size where price impact is greatest.

**Unit.** Percent (decimal string, 2dp on the wire).

**Data source.** `route/ladder.go`, computed as the maximum `LossPct` across
all priced rungs.

**What it cannot determine.** Whether the worst case would be even worse at
sizes beyond the ladder — the ladder samples discrete sizes, not the full curve.

**Undetermined.** When no size produces a priced quote (NO-MARKET corridor).

**Source checked:** `route/ladder.go`, `route/wire.go` line 196.

---

## Reference rate metrics

### reference_mid — Independent mid-market rate

**Definition.** The mid-market exchange rate for the corridor's fiat pair
(e.g. USD/NGN), sourced from an independent provider and cross-checked against
a second provider.

**Unit.** Decimal string (units of quote currency per unit of base currency).

**Data source.** `refrate` package. Two providers are queried; their mids are
compared for divergence.

**What it cannot determine.** Whether the mid is the "true" rate — different
providers may use different data sources, time windows, or methodologies.

**Undetermined.** When neither provider answers, or the cross-check is
unscorable (divergence exceeds tolerance).

**Source checked:** `refrate/provider.go`, `refrate/crosscheck.go`.

---

### reference_agreement — Cross-check result

**Definition.** Whether the two reference providers agree on the mid-market rate.

| Value | Meaning |
|:---|:---|
| `AGREE` | Both providers' mids are within tolerance |
| `DISAGREE` | Mids diverge beyond tolerance |
| `STALE` | One provider's data is too old |
| `MALFUNCTION` | One or both providers returned errors |
| `SINGLE` | Only one provider is configured |

**Unit.** Enum string.

**Data source.** `refrate/crosscheck.go`.

**What it cannot determine.** Which provider is "right" when they disagree —
the divergence is a measurement of disagreement, not an explanation.

**Undetermined.** N/A — this is always determined when a reference rate is
fetched.

**Source checked:** `refrate/crosscheck.go`.

---

### reference_divergence_pct — Provider disagreement

**Definition.** The signed percentage gap between the two reference mids:

```
divergence = (mid_a - mid_b) / mid_a × 100
```

**Unit.** Percent (decimal string, 4dp on the wire).

**Data source.** `refrate/crosscheck.go`.

**What it cannot determine.** Why the providers disagree — it is a measurement
of disagreement, not an explanation.

**Undetermined.** When fewer than two providers are configured, or when the
cross-check could not complete.

**Source checked:** `refrate/crosscheck.go`.

---

### parallel_mid — Street-market rate

**Definition.** A parallel/street-market mid-market rate, reported as a second
dimension alongside the official rate and never blended into it.

**Unit.** Decimal string (same units as `reference_mid`).

**Data source.** An optional `refrate.Provider` configured as `Parallel` on the
engine.

**What it cannot determine.** Whether the parallel rate is more or less accurate
than the official rate — it is reported as a separate dimension, not a
correction.

**Undetermined.** `UNABLE-TO-DETERMINE` with a reason when a parallel source was
configured but could not be defended. Absent entirely when no parallel source is
configured.

**Source checked:** `refrate/parallel.go`.

---

## Order book metrics

**Malformed levels make a book unreadable (#891).** Every level of a Horizon
`/order_book` response is exactly one of: *priced* (price and amount parse, the
amount is positive, the price is above the dust threshold, and neither carries
an exponent beyond any Stellar value), *dust* (a parseable price at or near
zero — abandoned offers, a fact about the market), or *malformed* (anything
else — a fact about the response). `dex.BookHealth` counts malformed levels in
`MalformedLevels`, split into `MalformedBidLevels` and `MalformedAskLevels`.

If any level is malformed, every order-book metric below (spread, depth,
concentration, deviation) reports **undetermined** with the reason
`order book response is unreadable: N malformed levels (bids: B, asks: A)` and
the counts in its evidence, before any empty, one-sided or priced branch runs.
A corrupt response is therefore never published as "order book is empty", as
a one-sided market, or as a spread or mid computed from whichever levels
happened to survive. `BookHealth.Functional` reports false and
`BookHealth.Summary` says "unreadable order book", and the order-book
cross-check reports `UNREADABLE` rather than `BOTH_EMPTY` or a divergence.
The decoder still returns the book (not an error), so the counts and the
readable levels remain available as a diagnostic.

### spread.bid-ask — Bid/ask spread

**Definition.** The cheapest possible signal of whether a market is real,
measured as `(ask - bid) / mid` on the direct order book.

**Unit.** Percent (decimal).

**Data source.** Horizon `/order_book` endpoint for the corridor's direct pair.

**What it cannot determine.** Whether the spread reflects executable depth or
only the top of book. Horizon's order_book endpoint does not expose AMM
liquidity, so the spread measures the book alone.

**Undetermined.** When either side of the book is empty, when any level of the
book is malformed (see above), or the corridor has no direct pair by
construction (NO-MARKET, or DERIVATIVE without an Underlying).

**Source checked:** `checks/metric_spread.go`.

---

### depth.observed-executable — Order book depth

> **On the wire as two metrics.** A registered `DepthMetric` publishes
> `depth.observed` from `RunObserved`; the default set runs that half from the
> book and publishes `depth.executable` from `LadderDepthMetric`, which reuses
> the ladder rungs. The probing `DepthMetric.RunExecutable` remains available
> for standalone callers and is not in the default set.

**Definition.** Two measurements of depth:
- **Observed:** the number of bid and ask levels on the direct order book.
- **Executable (ladder-fed):** the maximum destination amount reachable across
  the ladder's priced rungs, and the send size where it peaks. Unpriced rungs
  stay holes with their reason; no value is interpolated.

**Unit.** Count (observed) and amount (executable).

**Data source.** Horizon `/order_book` for observed; the ladder's already
measured strict-send rungs for executable. The default metric makes no
additional Horizon request. The standalone probing variant measures executable
depth from Horizon pathfinding across its probe sizes.

**What it cannot determine.** Whether those levels represent executable
liquidity or stale offers. Horizon's order_book does not distinguish live from
passive offers. The ladder-fed variant cannot determine depth at an unpriced
rung.

**Undetermined.** When the corridor has no direct pair by construction, or when
no ladder rung was priced. A standalone probing metric is undetermined when
pathfinding returns no usable result at any probed size.

**Source checked:** `checks/metric_ladder.go`, `checks/metric_depth.go`.

---

### concentration.liquidity — Liquidity concentration

**Definition.** How concentrated the order book is across price levels, measured
as the Herfindahl-Hirschman Index (HHI).

**Unit.** Ratio (0 to 1, where 1 is fully concentrated in one level).

**Data source.** Horizon `/order_book` endpoint.

**What it cannot determine.** Account-level concentration — Horizon's
/order_book does not expose the offering account, so whether a single party
controls the book is unknown.

**Undetermined.** When the corridor has no direct pair by construction, or
the order book is empty.

**Source checked:** `checks/metric_concentration.go`.

---

### price-impact.size — Price impact by trade size

**Definition.** The signed change in effective rate for each priced rung
relative to the smallest priced rung, as a percentage. The published value is
the maximum impact across those rungs.

**Unit.** Percent (decimal).

**Data source.** The ladder's already measured rungs (`LadderPriceImpactMetric`,
in the default set), which make no additional Horizon request. Unpriced rungs
stay holes and are never interpolated. The standalone probing variant
(`PriceImpactMetric`) sweeps Horizon pathfinding at every size it is given and
remains available for callers that opt into that cost.

**What it cannot determine.** The complete curve shape between rungs, and any
unpriced size. The percentage is signed: a negative value is an observed
improvement at that size, not a value clamped or sorted into a monotonic curve.

**Undetermined.** When no ladder rung was priced. The standalone probing
variant is undetermined when the corridor has NO-MARKET integrity or
pathfinding fails at every size.

**Source checked:** `checks/metric_ladder.go`, `checks/metric_price_impact.go`.

---

### deviation.book-vs-reference — Book mid vs reference mid

**Definition.** The signed percentage gap between the mid implied by the
corridor's direct order book and the independent reference mid:

```
deviation = (book_mid - reference_mid) / reference_mid × 100
```

**Unit.** Percent (decimal, signed).

**Data source.** Horizon `/order_book` for the book mid; `refrate` for the
reference mid.

**What it cannot determine.** Whether a deviation reflects manipulation, a stale
reference, or a genuinely different local price. This is a measurement of
disagreement, not an explanation — and it says nothing about what a route
through this corridor actually costs; see `price-impact.size` and
`depth.observed-executable` for that half.

**Undetermined.** When either side of the book is empty, the corridor has no
direct pair, no reference rate was supplied, or the reference cross-check came
back unscorable.

**Source checked:** `checks/metric_deviation.go`.

---

### imbalance.bid-ask-depth — Bid/ask depth imbalance

**Definition.** The ratio of bid-side depth to ask-side depth on the direct
order book, measured within a percentage band around the independent reference
mid:

```
imbalance = bid_depth_in_band / ask_depth_in_band
```

The band extends `BandPct` percent above and below the reference mid (default
5%). Depth is the sum of base-asset amounts of offers on each side whose price
falls within the band. Both depths are reported as evidence.

**Unit.** Ratio (decimal, where 1.0 means equal depth, > 1 means bid side
deeper, < 1 means ask side deeper). A measured zero means the bid side has no
depth in the band while the ask side has depth; a measured extreme (1,000,000)
means the ask side has no depth in the band while the bid side has depth. This
sentinel value (1,000,000) represents an infinite ratio and is a fixed upper
bound for one-sided markets — it is a **measured extreme**, not an undetermined
result.

**Data source.** Horizon `/order_book` endpoint for the corridor's direct pair;
`refrate` for the reference mid that defines the band.

**What it cannot determine.** Whether the imbalance reflects executable
liquidity or stale offers. Horizon's `/order_book` does not expose AMM
liquidity, so the metric measures the book alone. The band is defined against
the reference mid; a different reference would produce a different band and
potentially a different ratio.

**Undetermined.** When the corridor has no direct pair by construction
(NO-MARKET, or DERIVATIVE without an Underlying), no reference rate was
supplied, or the reference cross-check came back unscorable. An empty book
(no bids and no asks) is also undetermined. A one-sided book (bids only or
asks only) produces a determined extreme (0 or 1,000,000), not undetermined.

**Source checked:** `checks/metric_imbalance.go`.

---

### exit-liquidity.reverse-send-loss — Reverse strict-send loss

**Definition.** The cost of converting the fiat token back to USDC, measured as
the loss against the inverse reference mid at two reverse sizes (small and
medium). The reverse direction prices the corridor's receive asset (the fiat
token the recipient holds) back to the send asset (USDC):

```
reverse_loss = (inverse_mid - effective_rate) / inverse_mid × 100
```

where `inverse_mid = 1 / reference_mid`. Two rungs are priced: a small size
(default 0.1 send units) that isolates the spread, and a medium size (default
10 send units) that exposes depth. The headline value is the medium-size loss
when it prices, otherwise the small-size loss. Both rungs are reported as
evidence with their effective rates and loss percentages.

**Unit.** Percent (decimal).

**Data source.** Horizon `/paths/strict-send` for the reverse pair (fiat token
→ USDC); `refrate` for the reference mid whose inverse prices the reverse
direction.

**What it cannot determine.** Whether the recipient can actually redeem the
token for fiat through the anchor — that redemption step is off-chain and not
priced here. The reference cross-check must be scorable: an unscorable
benchmark is never treated as a valid inverse mid, and a missing reference
produces undetermined rather than a guessed loss.

**Undetermined.** When no reference rate was supplied, or the reference
cross-check came back unscorable. NO-MARKET (no reverse path at either size)
is a **determined** result with value zero, reported as "no reverse path ...
the token cannot be exited (NO-MARKET)". This is a measured finding, not an
absence of measurement.

**Source checked:** `checks/metric_exit_liquidity.go`.

---

## Route structure metrics

### fragmentation.paths — Concentration of executable value across paths

**Definition.** At one send size, how unevenly the distinct paths Horizon's
strict-send pathfinding returned would pay. Each path is an alternative way to
send the same amount, so a path's share is its destination amount over the sum
of every distinct path's destination amount, and the figure is the
Herfindahl-Hirschman index over those shares:

```
hhi = Σ destᵢ² / (Σ destᵢ)²
```

computed as one division of exact decimal sums and rounded once, to 16 places.
The evidence also carries the path count, the sum, the best path's amount and
its share (`top_share = max(dest) / Σ dest`), and every destination amount.

**Unit.** Ratio, in (0, 1]. `1` is all executable value on one path — a single
path is a measured `1`, not an unknown; `1/n` is `n` paths paying exactly the
same. Higher is more concentrated.

**Data source.** Horizon `/paths/strict-send` for the corridor's pair, at
`Size` (default 100 send units). One request.

**Distinct paths.** A path is identified by its hops with their issuers, not by
the code-only display string, so `AQUA` from two issuers is two paths. An exact
repeat in the response is one path and is counted in `duplicates_dropped`; the
same path listed twice with different amounts makes the reading undetermined,
because choosing either amount would be a guess.

**What it cannot determine.** Whether the paths are independent. Alternatives
can draw on the same offers or the same pool, so a share is of the
alternatives' outcomes — not of liquidity, not of volume, and not a venue
split. It says nothing about paths Horizon did not return, or about any size
other than the one probed.

**Over time.** The metric is measured per run and stored in the run record's
existing `metrics` block, so a corridor's history is its series:
`runstore.FragmentationHistory` and `runstore.FragmentationOf` read it back and
say whether the figure rose (`CONCENTRATING`) or fell (`DISPERSING`) between
the first and last comparable reading. See
[run-store.md](run-store.md#path-concentration-over-time).

**Undetermined.** When the corridor is NO-MARKET, Horizon returns no path at
the probed size, the request fails, no DEX client or pair is configured, or the
response contradicts itself. No paths is **unknown, never zero**: a zero would
read as perfectly dispersed. DERIVATIVE corridors are measured — their paths
exist, they route through an intermediate.

On the recorded USDC → NGNC ladder of 2026-08-21
(`testdata/snapshots/usdc-ngnc-20260821T223040Z`) the figure is 0.2500 at 1
USDC (four paths within 3% of each other), 0.3877 at 100 and 0.7675 at 5000,
where the XLM-bridged path delivers 86.6% of the alternatives' combined value.

**Source checked:** `checks/metric_fragmentation.go`.

---

## What is not yet measured

The following capabilities are described in the backlog but are not yet
implemented. They are documented here to prevent confusion between what the
repository supports today and what is planned.

- **SEP-38 live pricing** (backlog #106, issue #180) — a live round-trip through
  an anchor's SEP-38 quote server. Blocked on a corridor where an anchor
  publishes `ANCHOR_QUOTE_SERVER`.

- **Account-level concentration** — whether a single party controls the order
  book. Horizon's `/order_book` does not expose the offering account, so this
  cannot be measured from the current data source.

- **Historical trend metrics** — how loss, spread, or depth change over time.
  The run store records per-run data, but trend analysis is not yet computed.
  The one cross-run reader that exists, `runstore.FragmentationOf`, compares
  two stored `fragmentation.paths` readings and fits no trend.

---

## Related

- [adding-a-metric.md](adding-a-metric.md) — how to add a metric, and how one
  reaches the wire
- [checks.md](checks.md) — the two-shape contract metrics and checks share
- [adding-a-check.md](adding-a-check.md) — the other shape, for facts
- [liquidity-venues.md](liquidity-venues.md) — why two venues cannot be
  reconciled by arithmetic
- [glossary.md](glossary.md) — undetermined, and what it means for a metric
