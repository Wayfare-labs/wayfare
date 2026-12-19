# Reference Providers

## Publication Cadence

Reference providers publish daily updates. See the [freshness documentation](freshness.md) for the 24-hour freshness bound enforced across all primary feeds.

| Provider | Cadence | Source Date |
|---|---|---|
| Default Reference Feed | Daily | 2026-11-23 |

For further research, refer to [Research Reference Provider Cadence](research-reference-provider-cadence.md).

## Publication Cadence

| Provider | Cadence | Source | Link |
| :--- | :--- | :--- | :--- |
| Reference API | Daily | Official Mid / Exchange | [Research](./research-reference-provider-cadence.md) |

For further details, see the [publication cadence research doc](./research-reference-provider-cadence.md).

## Publication Cadence and Freshness Bound

Reference providers update their benchmarks daily, maintaining a strict 24-hour freshness bound as detailed in [freshness.md](freshness.md).

| Provider | Cadence | Source Date |
|---|---|---|
| Primary FX / Crypto Ref | Daily | 2026-11-23 |


## Publication Cadence and Freshness Bound

Reference providers update their benchmarks daily, maintaining a strict 24-hour freshness bound as detailed in [freshness.md](freshness.md).

| Provider | Cadence | Source Date |
|---|---|---|
| Primary FX / Crypto Ref | Daily | 2026-11-23 |


Wayfare scores every route against a reference mid-market rate. The scored
benchmark is chosen from **two primary providers**; a **third provider is
consulted only to diagnose a disagreement** between them. None of the three
values is ever averaged, blended or synthesised. The decision that forbids
blending is [ADR 001: reference mids are never averaged](adr-reference-mids.md).

## The three roles

| Role | Provider | Moved into the scored mid? |
|:---|:---|:---|
| Primary | `exchangerate-api` (`refrate/exchangerate.go`) | Yes, when it wins the documented band rule |
| Secondary cross-check | `currency-api` (`refrate/currencyapi.go`) | Yes, on `DISAGREE` when its mid is more conservative |
| Diagnostic | `floatrates` (`refrate/floatrates.go`) | **No. Never.** |

The first two are the benchmark. The diagnostic is evidence about the
benchmark: when the primaries disagree, it reports which of them is farther
from an independent observation. That is what lets a `DISAGREE` say *which*
side looks wrong instead of only that one of them does.

## Reference-provider update cadence

As established in [Research: reference-provider update cadence](research-reference-provider-cadence.md) (checked 2026-11-21), the publication cadence and freshness bounds for the reference providers are as follows:

| Provider | Role | Mean interval between advances | Max `as_of` lag at any sweep | Worst-case benchmark drift per advance |
|:---|:---|---:|---:|---:|
| `exchangerate-api` | Primary scored | 23 h 58 min | 23 h 58 min | ~1.74% (NGN, measurement window) |
| `currency-api` | Secondary cross-check | 24 h 00 min | 23 h 59 min | ~1.74% (NGN, measurement window) |
| `floatrates` | Diagnostic | 11 h 59 min | 11 h 57 min | ~0.87% (NGN, half-window) |

## Absolute freshness bound

Every configured reference provider (both scored feeds and the optional
diagnostic feed) is checked against an absolute maximum age, independently of
the relative 48-hour `StaleGap` comparison. The default is
**72 hours** (`refrate.DefaultMaxAge`, configurable with `-ref-max-age` in
`wayfared` and `cmd/ladder`). The two scored feeds publish daily, so 72 hours
allows one missed daily refresh while refusing a rate that has persisted past
multiple expected updates. This also catches the case where both providers
agree because they stopped updating at the same time.

The age check wraps each cached provider, outside its cache, so a cache hit is
checked again on every use. One stale scored provider is treated as unavailable
by `Cross`: a fresh other provider may still produce an explicitly
uncorroborated `SINGLE` result naming the stale source. If neither scored
provider is fresh, the measurement has no reference rate and fails. A missing
`AsOf` timestamp is unknown age, not fresh; the provider is rejected with an
explicit reason. A non-positive `-ref-max-age` is rejected at startup rather
than disabling the production safety bound accidentally.

## Why `floatrates` is the diagnostic provider

`floatrates` publishes a free, keyless daily JSON feed per base currency:

```
https://www.floatrates.com/daily/{base}.json
```

Each document is keyed by lowercase quote code, and each entry carries a
string `rate`, an RFC 1123 GMT publication timestamp, and an `inverseRate` this
project does not use. The feed refreshes twice a day (12 AM/PM GMT), which is
enough for a source consulted only on a disagreement: it is not asked on
`AGREE`, `STALE`, `MALFUNCTION` or `SINGLE`.

It was selected because:

- it answers all three corridors this project measures — **NGN, GHS and KES** —
  from the same USD document;
- it needs no API key or account;
- it is operationally independent of the two scored feeds: FloatRates describes
  its data as gathered from central banks and international financial
  institutions and passed through its own aggregation, rather than reselling
  either scored provider;
- its endpoint, response shape and publication stamp are stable enough to parse
  without guessing.

Like the scored providers, it publishes an official/interbank-style rate, not a
parallel or street rate. It is a diagnostic, not ground truth.

## Coverage verified live

Checked on **2026-10-19** against the USD feed. These are the figures the
endpoints actually returned for the three corridors this project measures:

| Provider | USD/NGN | USD/GHS | USD/KES | As of |
|:---|:---|:---|:---|:---|
| `exchangerate-api` | 1331.61657 | 11.653982 | 129.78817 | 2026-10-19T00:02:32Z |
| `currency-api` | 1333.14758612 | 11.68024189 | 129.99445625 | 2026-10-19 |
| `floatrates` | 1331.60997067 | 11.64151782 | 129.86270328 | 2026-10-19T07:55:04Z |

Reproduce the diagnostic's coverage with:

```bash
curl -fsSL https://www.floatrates.com/daily/usd.json |
  jq '{date: .ngn.date, ngn: .ngn.rate, ghs: .ghs.rate, kes: .kes.rate}'
```

`fxratesapi` was also checked and returned all three pairs on 2026-10-19, but
its documentation describes an API key even though the keyless call happened to
answer. A diagnostic source must not depend on an undocumented access mode, so
it was not selected.

## The diagnostic contract

A diagnostic is produced only when all of the following hold:

1. the two primaries answered and `reconcile` classified them `DISAGREE`;
2. a diagnostic provider is configured; and
3. the diagnostic provider answers with a usable, non-zero mid.

The attribution rule is:

- compare each primary's mid with the diagnostic mid using the same relative
  measure the disagreement band uses, `|a - b| / min(a, b)`;
- **`outlier` is the primary with the larger distance**;
- if the two distances are exactly equal, no side is named and `reason` says
  the primaries are equidistant;
- if the diagnostic provider fails, `reason` records that failure and no
  outlier is named.

The scored mid is untouched through every one of those branches. The
diagnostic has no path into `Rate.Mid`, `Rate.Source`, `Rate.AsOf`,
`Rate.SecondaryMid`, `Rate.DivergencePct`, the agreement band or any verdict.

### Wire shape

`reference_diagnostic` is an optional object on `GET /api/corridor`. It is
absent when no diagnostic ran, including on an older stored record.

```json
{
  "reference_agreement": "DISAGREE",
  "reference_mid": "1365",
  "reference_source": "secondary",
  "reference_secondary_mid": "1300",
  "reference_secondary_source": "primary",
  "reference_diagnostic": {
    "source": "floatrates",
    "mid": "1350",
    "as_of": "2026-10-19T07:55:04Z",
    "outlier": "primary",
    "outlier_distance_pct": "3.8462",
    "other_distance_pct": "1.1111"
  }
}
```

On a provider failure or a tie the object still names the diagnostic source and
carries `reason`, with `outlier` absent.

### Storage

Recorded runs preserve the diagnostic in the `reference` block as
`diagnostic_source`, `diagnostic_mid`, `diagnostic_as_of`,
`diagnostic_outlier`, `diagnostic_outlier_distance_pct`,
`diagnostic_other_distance_pct` and, when present, `diagnostic_reason`. The
fields are `omitempty` and were added after every existing field, so records
written before the diagnostic existed still encode — and verify — byte for
byte as they did before.

## Terms of use, free-tier limits and attribution

The table below records each reference provider's terms of use, free-tier limits
and attribution requirements, with the date each entry was checked against the
provider's own pages. Entries are dated because provider terms change; a stale
entry is not a license to keep consuming a provider past its limits.

| Provider | Role | Terms of use | Free-tier limits | Attribution required? | Date checked |
|:---|:---|:---|:---|:---|:---|
| `exchangerate-api` (`open.er-api.com`) | Primary scored | Terms of Service & Privacy Policy at exchangerate-api.com/terms; free plan requires a signup (no credit card); data are "indicative midpoint rates", unsuitable for forex trading or cross-currency settlement | 1,500 requests/month, updates once per day, relaxed quota enforcement; Pro $10/mo (30k req/mo), Business $30/mo (125k req/mo) | Not stated as required on the free-plan homepage | 2026-10-21 |
| `currency-api` (`latest.currency-api.pages.dev`) | Secondary cross-check | CC0-1.0 (public domain dedication) per fawazahmed0/exchange-api LICENSE | Free, no rate limits, daily updated, 200+ currencies | No — CC0 dedicates the data to the public domain | 2026-10-21 |
| `floatrates` (`www.floatrates.com`) | Diagnostic only | Free service; no separate terms page linked from the homepage | Free, keyless, daily JSON feed per base currency, refreshes twice daily (12 AM/PM GMT) | Not stated on the homepage | 2026-10-21 |

A note on accuracy: the code configures `exchangerate-api` against the open
`open.er-api.com/v6/latest/` endpoint (refrate/exchangerate.go), while the
provider's current free-plan page describes a keyed `exchangerate-api.com`
product. If a maintainer rotates the endpoint, this table should be re-checked
against whichever endpoint is actually called, and the date bumped.

## Related

- [`refrate/cross.go`](../refrate/cross.go) — the band rule and `Diagnostic`
- [`refrate/floatrates.go`](../refrate/floatrates.go) — the diagnostic provider
- [`route/wire.go`](../route/wire.go) — `reference_diagnostic` on the wire
- [ADR 001](adr-reference-mids.md) — never average provider mids
- [ADR: same-peg corridors](adr-same-peg-corridors.md) — USD/USD is definitional, never fetched
- [`docs/api.md`](api.md) — the corridor response contract
## Publication Cadence and Freshness

| Provider | Cadence | Freshness Bound |
| --- | --- | --- |
| Primary APIs | Daily | 24 hours |

Refer to [Research Reference Provider Cadence](research-reference-provider-cadence.md) for details.

### Publication Cadence Table

| Provider | Cadence | Source Date |
|---|---|---|
| ECB | Daily | 2026-11-23 |
| Central Bank of Nigeria | Daily | 2026-11-23 |

See [research-reference-provider-cadence.md](research-reference-provider-cadence.md).

## #1086: XLM provider never met provider contract

The `XLMProvider` (`refrate/xlm.go`) was removed because it never met the
provider contract. Native XLM routing is not wired into the corridor engine: XLM
was accepted as a send asset only through the generic Stellar dex pathfinding,
but no observation time was recorded by the Coinbase response, so `AsOf` must stay
zero and `Checked` rejects unknown age with `MaxAge`. Additionally, the response
lacked a body size limit (related to #877) and typed errors. The provider was
never invoked by any non-test code path, and its inclusion in the codebase was
outdated with no active consumers.
