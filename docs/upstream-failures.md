# Upstream failures: what each shape means

Wayfare measures by asking third parties — Horizon for pathfinding, two FX
feeds for the reference rate. Those parties fail in different ways, and the
project's rule that *nothing is ever synthesised to fill a gap* only works if
each failure shape has a defined contract. This page records them.

## A ladder where some sizes fail

`Engine.Ladder` prices a corridor at several sizes. Three outcomes are
possible, and they are distinct states, not shades of one:

| Outcome | Signal | Meaning |
|:---|:---|:---|
| Every size measured | `Failed() == false`, `PartiallyFailed() == false` | A complete measurement |
| Some sizes measured | `PartiallyFailed() == true`, `UnmeasuredSizes()` names them | A real measurement **of the sizes that answered**, qualified |
| No size measured | `Failed() == true` | Nothing was learned; every figure on the result is a zero-value artefact, not a number |

For the partial case the contract is:

- **Figures describe only measured sizes.** Floor, worst loss and the
  recommendation come from rungs that priced. An unmeasured size is unknown —
  never zero loss, never NO-MARKET.
- **Integrity reflects every rung that answered.** One dead size cannot erase
  a direct path found at another.
- **The Finding qualifies itself.** A partial ladder appends how many sizes
  could not be measured, so a reader never mistakes a partial curve for a
  complete one.

## Horizon throttling vs Horizon failing

A `429` from Horizon surfaces as [`dex.ErrRateLimited`](../dex/dex.go), with
the endpoint and whatever interval the `Retry-After` header requested. Any
other status stays a generic error carrying the code.

The distinction matters because the remedies differ: under a monitoring
schedule a 429 is routine and transient — wait for the interval and retry —
while a 500 means the upstream is unhealthy and no interval fixes it. A
corridor that was merely throttled must not read as one that is broken.

When Horizon sends no usable `Retry-After`, the reported interval is zero:
unknown, not guessed.

## When a second Horizon is configured

`-horizon-secondary` ([deployment.md](deployment.md#configuration)) re-issues a
ladder's pathfinding on another Horizon, and only for the two shapes a different
provider can fix: no HTTP response at all, or a 5xx. A 4xx is the upstream
answering this request specifically, so it comes back unchanged and a 429 still
surfaces as `dex.ErrRateLimited` with whatever interval it asked for; failing
over on either would be a way of ignoring a quota, and doubles load on somebody
else's service. A ladder whose own budget expired is not re-issued either,
because there is no time left to spend on a second try.

Three shapes stay outside it on purpose:

- **One host per ladder.** A price curve is a comparison across sizes, so a rung
  priced by the other provider would report the two hosts' differences as well
  as the corridor's. Rungs still fail individually: failover is a host choice,
  not a retry budget.
- **The counterparty checks and the reference rates** describe an anchor rather
  than a curve, and each has the contracts documented above.
- **Both hosts down** is the same UNKNOWN as one host down. Nothing here makes a
  corridor measurable that no Horizon can price; the log line at `error` and the
  failover note in the snapshot are what tell an operator the stopgap was tried.

## Upstream response body limits

Every upstream JSON decoder reads through a bounded body. The limit is applied
by `transport.ReadBody`, which reads at most `limit+1` bytes and returns a
`*transport.BodyTooLargeError` (unwrapping to `transport.ErrBodyTooLarge`) when
the body is longer than the limit. Each limit is derived from the largest
recorded body for that upstream, multiplied by twenty and rounded up to the
next power of two:

| Upstream | Limit | Measurement |
|:---|:---|:---|
| Horizon pathfinding (`dex`) | 64 KiB | Largest recorded `/paths/strict-send` body is 2,846 bytes (`testdata/snapshots/ngnc-usdc-20261022T113542Z/responses/006-paths-strict-send-10.json`); ×20 = 56,920 bytes |
| Horizon account reads (`checks`) | 512 KiB | Largest recorded `/accounts` body is 14,892 bytes (`testdata/snapshots/usdc-eurmtl-20261122T043036Z/responses/016-accounts-GACKTN5DAZGWXRWB2WLM6OPBDHAMT6SJNGLJZPQMEZBUR4JUGBX2UK7V.json`); ×20 = 297,840 bytes |
| Reference feeds (`refrate`) | 256 KiB | Largest recorded reference body is 7,508 bytes (`testdata/snapshots/usdc-ghsc-20260821T222915Z/responses/001-v1-currencies-usd.json`, currency-api); ×20 = 150,160 bytes |
| SEP-38 quote server (`sep38`) | 512 KiB | Largest recorded quote fixture is 505 bytes (`sep38/testdata/golden/fee-in-sell-reversed.json`); the package's 2,000-fee-detail response test produces 157,000 bytes, and 512 KiB leaves roughly 3× headroom over it |

A body that exceeds its limit is mapped into the owning package's error
taxonomy: `refrate` reports `ErrUnparseable` wrapping the body-too-large error;
the `checks` account probes report `Undetermined` with a "response body too
large" observation; `dex` and `sep38` return a wrapped request error carrying
`transport.ErrBodyTooLarge`.

## Reference providers

The reference rate has its own contracts, documented at the definitions:

- **Agreement bands** (`refrate/cross.go`) — AGREE / DISAGREE / STALE /
  MALFUNCTION / SINGLE, what is scored against in each band, and why a
  benchmark the feeds cannot agree on is refused rather than adjudicated.
- **The cache age bound** (`refrate/cached.go`) — a cached rate is served
  only inside its TTL even when the provider is down; past the bound a failed
  refetch is an error, because presenting a stale figure as current is the
  one thing the bound exists to prevent. Rate limits unwrap to
  `refrate.ErrRateLimited` rather than flattening into a generic failure.

## Related

- [deployment.md](deployment.md) — serving when a whole measurement fails
- [snapshot-format.md](snapshot-format.md) — testing these paths offline
- [CONTRIBUTING.md](../CONTRIBUTING.md) — project invariants
