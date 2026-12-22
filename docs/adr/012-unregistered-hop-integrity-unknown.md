# ADR 012: Unregistered intermediate hops yield UNKNOWN integrity rather than DIRECT

- **Status:** Accepted
- **Date:** 2026-12-21
- **Motivating issue:** [#1084](https://github.com/Wayfare-labs/wayfare/issues/1084), following [spike-adversarial-review.md](../spike-adversarial-review.md) (Finding 2 / §3c) and [#733](https://github.com/Wayfare-labs/wayfare/issues/733)

## Context

`route.classify` determines whether a corridor is `DIRECT`, `DERIVATIVE`, or `NO-MARKET` from the full set of Horizon `/paths/strict-send` paths. A corridor was previously marked `DIRECT` if **any** path avoided registered fiat tokens (`asset.HopFiat`).

`asset.ClassifyHop` assigns every hop to one of three categories:

1. `HopFiat` — a registered fiat-pegged token.
2. `HopBridge` — native XLM or a registered non-fiat asset (such as `USDC`).
3. `HopUnknown` — any issued token not in `asset/known.go`.

Previously, `classify` treated `HopUnknown` identically to `HopBridge`: any path without a registered fiat hop set `independent = true` and classified the corridor as `DIRECT`, surfacing the unregistered asset only in an informational note and the `asset.unverified-intermediate` counterparty check (which by [ADR 002](002-why-checks-never-move-the-headline.md) cannot move `Integrity`).

As documented in `docs/spike-adversarial-review.md` (§3c and Finding 2), that rule was the cheapest open integrity game in the tree: an issuer on a `DERIVATIVE` corridor could deploy an unregistered fiat token, seed a liquidity pool, and have Horizon route through it. Because the new token was unregistered, `classify` saw zero `HopFiat` hops and upgraded the corridor's headline `integrity` from `DERIVATIVE` to `DIRECT`.

## Options considered

### A. Unchanged (`DIRECT` with coverage note and counterparty check)

Keep classifying paths with unregistered hops as `DIRECT`, relying on `unknownHopNote` and `asset.unverified-intermediate` to warn readers.

- **Rejected.** Notes and counterparty checks qualify a headline; they do not fix a false headline. Consumers switching on `integrity == "DIRECT"` would treat an unverified route as an independent market.

### B. `UNKNOWN` (`IntegrityUnknown`) until registered (chosen)

Require at least one **verified independent** path — a path with zero `HopFiat` hops **and** zero `HopUnknown` hops (direct, native XLM, or registered non-fiat bridge hops only) — to earn `DIRECT`.

- If at least one verified independent path exists, the corridor is `DIRECT`, even if other paths (or even the highest-paying path) use unregistered intermediates. Those unregistered hops continue to be surfaced via `unknownHopNote` and `asset.unverified-intermediate`.
- If every path contains a registered fiat hop (`HopFiat`), the corridor remains `DERIVATIVE` with `DependsOn` populated.
- Otherwise — when no verified independent path exists and at least one fiat-free path routes through an unregistered intermediate (`HopUnknown`) — the corridor's structural independence is **`UNKNOWN`** (`IntegrityUnknown`) until the intermediate asset is verified and registered.

### C. Introduce a new integrity state (e.g. `UNVERIFIED`)

Add a sixth integrity state specifically for unverified intermediate hops.

- **Rejected.** Adding a state expands the closed integrity vocabulary across `route`, `runstore`, `docs/state-vocabulary.md`, `docs/glossary.md`, UI palettes, and downstream API consumers. `IntegrityUnknown` already exists with the exact meaning "the corridor's structure was not established", and `runstore.DetectTransitions` already excludes `UNKNOWN` so transient or unverified states do not trigger false structural transition alerts while an asset awaits registry review.

## Decision

1. **Classifier gate (`route.classify`).** A path proves an independent (`DIRECT`) market only when every intermediate hop is `HopBridge` (or there are no intermediates). An unregistered hop (`HopUnknown`) never counts as proof of independence. When no path is verified independent and at least one fiat-free path contains an unregistered hop, `classify` returns `IntegrityUnknown` and surfaces the unregistered assets in `Notes`.
2. **Distinction from upstream failure (`route.Rung.Unmeasured`).** A rung whose paths were returned by Horizon but classified `IntegrityUnknown` due to unregistered hops still holds a priced quote (`len(Result.Quotes) > 0`). Only rungs with an error, a nil result, or `IntegrityUnknown` with **no** quotes count as unmeasured / failed upstream probes.
3. **Ladder roll-up (`route.LadderResult.summarise`).** Across a ladder, `anyDirect` (a verified independent path at any rung) still establishes `DIRECT`. If no rung is `DIRECT` and any priced rung is `IntegrityUnknown` (due to an unregistered hop), the ladder reports `IntegrityUnknown` rather than claiming `DERIVATIVE` or `DIRECT`.
4. **Counterparty checks unchanged.** `checks.UnverifiedIntermediates` continues to run independently after pricing and never alters verdicts or integrity (ADR 002).

## Consequences

- Issuing an unregistered token and routing through it can no longer turn a `DERIVATIVE` corridor into `DIRECT`. At best it moves the corridor to `UNKNOWN` until a maintainer verifies and registers the token in `asset/known.go`.
- Legitimate corridors that already have a direct or XLM-bridged path (such as `USDC -> NGNC`, even when its best-paying path at small sizes hops through `AQUA`, `yUSDC`, or `BTC`) remain `DIRECT` because a verified independent path exists.
- A corridor whose only fiat-free paths pass exclusively through unregistered assets (such as an unverified bridge) reports `UNKNOWN` with the unregistered asset named in `Notes`, prompting registry verification rather than guessing.

## Evidence

- `route/route.go` (`classify`, `unknownHopNote`)
- `route/ladder.go` (`Rung.Unmeasured`, `LadderResult.summarise`, `LadderResult.finding`)
- `route/route_test.go` (`TestUnknownOnlyPathCannotClaimDirect`)
- `route/integrity_snapshot_test.go` (snapshot verification for mixed direct+unregistered and unregistered-only paths)
