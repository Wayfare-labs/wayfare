# Cost decomposition

**Status: implemented, on the wire since 2026-08-25** (commit `d762693`,
"route: publish per-rung cost decomposition on the wire"). What the `cost` block
on a priced rung contains, which components are determined today, and —
explicitly — which are not and why. Every claim was checked against the code at
time of writing (2026-12-18).

The single `loss_pct` a rung publishes answers *how much* a route loses against
the reference mid. It does not answer *where the money went*. The cost
decomposition is that second answer: one block per priced rung, breaking the
effective transfer cost into named components.

Production call site: `route/ladder.go` (`summarise`, at the priced-rung loop)
calls `route.Decompose`. Wire conversion: `route.ToCostBlockJSON`. The block is
attached to `RungJSON.Cost` and is omitted entirely for an unpriced rung or an
unavailable decomposition.

## Wire shape

```json
"cost": {
  "parts": [
    { "component": "fx_loss",        "amount": "5.82", "pct": "4.31", "determined": true },
    { "component": "network_fees",   "determined": false, "reason": "network fee not measured; …" },
    { "component": "anchor_fee",     "determined": false, "reason": "anchor fee not available; …" },
    { "component": "slippage",       "determined": false, "reason": "single quote available; …" },
    { "component": "expected_failure","determined": false, "reason": "no failure history exists yet; …" }
  ],
  "total_loss_pct": "4.31"
}
```

Two properties carry the project's discipline:

- **Amounts and percentages are decimal strings**, never JSON numbers, like
  every other money value on the wire (`CostPartJSON`, `route/wire.go`).
- **An undetermined component carries no number at all.** `amount` and `pct`
  are omitted, and `reason` is present. Zero is not used for "not measured":
  an unmeasured component has no amount, and emitting `0` would be the
  default-to-zero failure in a new place.

## Components

| Component | Determined today? | Meaning |
|:---|:---|:---|
| `fx_loss` | **Yes** | The measured loss against the reference mid. |
| `network_fees` | **Yes, when measured** | Stellar fee for the single path-payment operation, valued in the send asset. |
| `anchor_fee` | No | The anchor's own conversion charge, obtainable via SEP-38. |
| `slippage` | No | Cost that appears when a size is compared with another. |
| `expected_failure` | No | The probabilistic cost of a route that fails after being chosen. |

### `fx_loss` — determined

The component's `amount` and `pct` are the rung's `loss_amount` and `loss_pct`
(`route/cost.go`, `Decompose`). The reference mid is the one the rung was
scored against.

**It carries the measured loss after any determined fee takes its share out**,
so the determined components reconcile with the unchanged headline
`total_loss_pct` (`route.ReconcileComponents`). The name describes the residual
it fills; a reader should treat `fx_loss` as "the measured loss left after
separately measured components" rather than as proof that currency movement
accounts for all of it.

### `network_fees` — measured when fee statistics are available

A Stellar `PathPaymentStrictSend` is **one operation** regardless of how many
assets its path contains (up to five intermediate assets). The fee is therefore
one operation's fee — the base fee or the surge-priced inclusion fee — not one
fee per hop. See the Stellar operation reference:
<https://developers.stellar.org/docs/learn/fundamentals/operations>.

`dex.Client.FeeStats` reads Horizon's `/fee_stats` (`last_ledger_base_fee` and
`fee_charged.p50`); the effective per-operation fee is the larger of the two.
For a non-native send asset, `dex.Client.NetworkFee` converts that XLM fee with
one `/paths/strict-send` from native XLM at a fixed size (1 XLM) and retains
the conversion size and rate as evidence. A native send asset needs no
conversion. A ladder shares one fee measurement across its rungs, because the
fee depends on the send asset and not on the trade size.

When measured, `network_fees.amount` is in **send-asset units**, `pct` is
relative to `send_amount`, and the fee's percentage is subtracted from
`fx_loss.pct` (and its reference-mid value from `fx_loss.amount`) so the
determined components still sum to the headline. The fee is reported, never
subtracted from the headline loss.

When `/fee_stats` is missing, fails, or the XLM-to-send-asset conversion
returns no positive rate, the component stays undetermined with the specific
reason from the quote (for example `/fee_stats` unavailable or the conversion
failed). Unavailable is unknown, never zero, and small is not zero.

### `anchor_fee` — undetermined

Reason (DEX route): *anchor fee not available; the anchor does not publish an
ANCHOR_QUOTE_SERVER, so its fee cannot be obtained programmatically.*

`sep38` can price an anchor's fee when the anchor publishes an
`ANCHOR_QUOTE_SERVER`. On the corridors measured today the route is DEX-only,
and an anchor that publishes no quote server has no machine-readable rate — the
absence is a fact about the anchor, not a zero fee.

Reason (when a quote is `kind: anchor-sep38`): *anchor fee available via SEP-38
but the normalized quote is not attached.* When a normalized SEP-38 quote is
attached, `FeeInBuyAsset` is reported as the anchor fee and subtracted from
`fx_loss`, so the determined components do not overlap. The fee is only
determined when its sell/buy assets and amounts match the route quote and the
reference mid is available. `anchor_fee.amount` is in buy-asset units, and its
percentage is relative to the reference value of the send amount. The remaining
`fx_loss` may be negative when a better-than-mid pre-fee rate offsets some or
all of the fee. No production caller currently creates an
anchor-sep38 quote (see the ecosystem map and issue #180), so current measured
corridors remain DEX-only.

### `slippage` — undetermined

Reason: *single quote available; slippage requires a comparison across sizes.*

`Decompose` takes one quote. Slippage is the cost that only appears when one
size is compared with another, so it cannot be seen from a single rung. It
belongs at the ladder level (backlog entry #79). At present, adjacent-rung
execution behaviour is reported separately as `marginal_cost` on the rung
(`route/ladder.go`), which is a measurement of the change, not a decomposed
component.

### `expected_failure` — undetermined

Reason: *no failure history exists yet; runstore is collecting but has not
accumulated enough observations.*

The probability that a route fails after it was chosen is a layer-3 quantity.
The repository records no labelled failure history, so the component stays
explicitly unknown. `TestDecomposeExpectedFailureCostUndetermined` exists so a
later change cannot quietly default it to zero.

## The total

`total_loss_pct` is the rung's loss percentage. `fx_loss` plus any measured
`network_fees` (or anchor fee) take shares of that total, leaving the headline
unchanged. `route.ReconcileComponents` asserts that determined components plus
the explicitly-undetermined remainder reconcile with the published total within
a stated tolerance, so the block cannot silently drift from the headline; its
test lives with the other cost tests (`route/cost_test.go`).

## What it does not do

- It does not compare across sizes, so it does not report slippage.
- It does not report network fees when `/fee_stats` or the XLM fee conversion
  is unavailable; the component then stays undetermined with a reason.
- It does not find an anchor fee without a published SEP-38 quote server.
- It does not estimate failure cost.
- It does not change any verdict or integrity state. Like every check and
  metric, it qualifies the headline and never moves it.

## Related

- [api.md](api.md#get-apicorridor) — the corridor response, including the rung
  `cost` block
- [metrics.md](metrics.md) — the methodology pages for the measured metrics
- [liquidity-venues.md](liquidity-venues.md) — why two venues cannot be
  reconciled by arithmetic
- [market-structure.md](market-structure.md) — the market-structure vocabulary
- [CONTRIBUTING.md](../CONTRIBUTING.md) — the unknown-never-zero invariant this
  document applies
