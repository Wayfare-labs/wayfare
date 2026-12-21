# Data licence

Wayfare's code and its measurement data are licensed separately. The code is
Apache-2.0 ([`LICENSE`](../LICENSE)). The measurements are Wayfare's most
reusable output, and they are **CC BY 4.0** ([`data/LICENSE`](../data/LICENSE)):
anyone may copy, redistribute and adapt them, commercially or not, if they
credit the source and say whether they changed it.

Some values inside the records are not Wayfare's to license. A record keeps
the reference rate each figure was scored against, as evidence, and
reference-rate providers set their own terms for their rates. This page lists
what the data licence covers, what it does not, and the provider terms behind
each exclusion (#657).

---

## What is covered

| Data | Where |
|:-----|:------|
| Run records: every field Wayfare measured or derived | `data/*.ndjson` |
| Compiled research tables | other files in `data/`, e.g. `data/candidate-fiat-tokens-*.csv` |
| Snapshot manifests: what was recorded, when, from where | `testdata/snapshots/*/manifest.json`, `testdata/chain-snapshots/*/manifest.json` |

A figure Wayfare **derives** is covered even when it was computed against a
third-party rate. These include `loss_pct`, `effective_rate`, `floor_loss_pct`,
`worst_loss_pct`, `divergence_pct`, verdicts, integrity states and `finding`
text. The measurement is Wayfare's. The rate it was measured against is not.

Because `data/` is embedded in the binary (`embed.go`), the licence travels
with the records it covers.

## What is not covered

| Value | Where it appears | Source | Reuse governed by |
|:------|:-----------------|:-------|:------------------|
| exchangerate-api mids | `reference.mid`, `reference.secondary_mid` or `reference.diagnostic_mid` when the matching `source` / `secondary_source` / `diagnostic_source` is `exchangerate-api`; snapshot responses `responses/*-v6-latest-*.json` | ExchangeRate-API (`open.er-api.com`) | the provider's terms; see below |
| floatrates mids | `reference.diagnostic_mid` when `diagnostic_source` is `floatrates` | FloatRates (`www.floatrates.com`) | no published terms; see below |
| currency-api mids | any mid whose source field is `currency-api`; snapshot responses `responses/*-v1-currencies-*.json` | fawazahmed0/exchange-api | CC0 1.0, from the publisher |
| Horizon responses | snapshot `responses/*-paths-strict-send-*.json`, `*-accounts-*.json`, `*-root.json` | Stellar network via `horizon.stellar.org` | the network's public ledger, as recorded |
| Anchor publications | snapshot `responses/*stellar.toml*`, SEP-6/10/24/31/38 responses | each anchor | the anchor's own document |

These values are reproduced exactly as recorded, because a record whose
reference had been removed could not be re-scored or verified. Keeping them as
evidence is not a grant of rights in them.

## Provider terms, checked 2026-12-18

[reference-providers.md](reference-providers.md#terms-of-use-free-tier-limits-and-attribution)
records each provider's terms for *consuming* its rates. This section is about
*redistributing* them, which is the question a data licence raises.

- **exchangerate-api.** The terms at <https://www.exchangerate-api.com/terms>
  (which `open.er-api.com` names in its own `terms_of_use` field) grant a
  "non-transferable, non-exclusive, revocable and limited license", and add:
  "this license does not permit re-distribution of our data. ExchangeRate-API
  data may only be used for your end purposes and not in any product or service
  that offers programmatic or automatic access to exchange rate data." Its mids
  are therefore excluded from the data licence. Someone who wants those rates
  should fetch them from the provider under its terms, not take them from
  Wayfare's records.
- **floatrates.** The site, its FAQ and its about page publish no terms of
  use or licence for the feed. With no licence, nothing permits
  redistribution, so its diagnostic mids are excluded as well.
- **currency-api.** The publisher's `LICENSE` is CC0 1.0 Universal: the rates
  are dedicated to the public domain. They need no exclusion for reuse, but
  Wayfare does not relicense them under CC BY: they are not Wayfare's.
- **Coinbase** (`refrate/xlm.go`). Nothing that records data reads this
  provider today. If a recorded field ever carries its price, add it to this
  page and to `data/LICENSE` before that data is committed.

### An open question this page does not settle

ExchangeRate-API's terms also bear on the *service*: the HTTP API publishes
each run's reference mid, which is programmatic access to a rate the provider
says it does not license for redistribution. A data licence cannot change what
another party's terms allow. Whether to seek written permission from the
provider (its terms invite this: "contact us if you're unsure of a specific use
case"), to move the scored reference to a provider whose rates may be
redistributed, or to stop publishing the raw mid is a decision for the
maintainers. Until that decision is made, it is recorded here rather than
assumed away.

## Attributing the data

A credit line that satisfies CC BY 4.0:

> Measurement data by Wayfare (<https://github.com/Wayfare-labs/wayfare>),
> licensed under CC BY 4.0.

Say whether you changed the data. Keep the `source`, `secondary_source` and
`diagnostic_source` fields with any reference rate you carry over, so a reader
can tell whose rate it is and whose terms apply.

## Keeping this page true

Provider terms change, so each entry above is dated. When a reference provider
is added, swapped or re-checked, update this page, the table in
[reference-providers.md](reference-providers.md), and the NOT COVERED list in
[`data/LICENSE`](../data/LICENSE) in the same change.

## Related

- [`data/LICENSE`](../data/LICENSE): the licence text and its scope
- [reference-providers.md](reference-providers.md): which providers are used, and their terms of use
- [snapshot-format.md](snapshot-format.md): what a recorded snapshot contains
- [embedded-history.md](embedded-history.md): how `data/` ships inside the binary
