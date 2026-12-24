# Adding a corridor

Wayfare measures any stablecoin → fiat-token corridor. The LINK.IO African-fiat
set is case study #1, not the product, and adding a new corridor is the most
useful contribution you can make: every corridor added is a claim the monitor
can check.

To propose a new corridor, open a [Corridor Proposal](https://github.com/Wayfare-labs/wayfare/issues/new?template=corridor_proposal.yml)
issue to record the candidate issuers, toml URLs, and economic rationale.

This guide walks the whole path, from reading an issuer's `stellar.toml` to
seeing a verdict curve in the UI. It should take under an hour.

---

## What "verified" means here

**Verified means you read it live from the issuer's own published document,
and recorded the date.** Not copied from a block explorer, a blog post, a
wallet's asset list, or this repository's existing entries.

The reason is blunt: an asset code identifies nothing. Anyone can issue a token
called `USDC` from any account, and a monitor that matched on code alone would
happily price a worthless lookalike and report the result as fact. The issuer
account is the identity. The code is a label on it.

SEP-1 is the standard that makes this checkable: an issuer publishes
`https://<domain>/.well-known/stellar.toml` listing its accounts and its
currencies. That document is the source of truth for this project, and
`anchor/` exists to read it.

Issuers also rotate accounts, so an entry that was correct is not permanently
correct. That is why every entry carries a verification date.

---

## Step 1 — Read the issuer's stellar.toml

Find the issuer's domain, then read it directly:

```bash
curl -s https://ngnc.online/.well-known/stellar.toml
```

You are looking for four things:

| Field | Why it matters |
|:---|:---|
| `NETWORK_PASSPHRASE` | Must be `Public Global Stellar Network ; September 2015`. A testnet token is not a corridor. |
| `[[CURRENCIES]]` → `issuer` | The account that actually issues the token. This is the identity you record. |
| `[[CURRENCIES]]` → `status` | Per SEP-1 only `live` means in service. `pending`, `dead`, `test` and `private` do not. Tokens with `status=test` are omitted from live corridors as they carry no live market value. |
| `[[CURRENCIES]]` → `anchor_asset` | The ISO-4217 code the token claims to track. This becomes the benchmark. |

Also note `ANCHOR_QUOTE_SERVER`. If it is absent the anchor publishes no
SEP-38 quote server, so its own rails cannot be priced programmatically and
Wayfare will measure only the on-chain leg. That absence is itself a finding —
record it, never fill it in with an estimate.

Two real-world cautions, both hit while building the existing entries:

- **The document may not be valid TOML.** `ngnc.online` serves a stray `s`
  after a quoted URL, which makes a conforming parser reject the whole file.
  `anchor/salvage.go` recovers from this and records that the document was
  malformed. If you hit something similar, report it upstream rather than
  quietly working around it.
- **Published fields may be wrong.** The KESC entry sets
  `anchor_asset="KESC"`, naming its own token rather than the ISO-4217 code
  `KES` that SEP-1 intends. Record what the document says *and* what you read
  it as, in the comment.

A `status` that is not `live` does not disqualify a corridor. GHSC and KESC are
both `pending` and both are measured — the pending status is part of the
finding. What matters is that you report the status rather than skip it.

---

## Step 2 — Register the corridor entry

Everything lives in [`asset/known.go`](../asset/known.go). Corridor registration
is consolidated into a single `registry` slice, so adding an asset defines its
identity, peg, and verification status in one place.

**a. The issuer account constant.** If the issuer is new, add it. If several
tokens share one account, name the constant for the issuer rather than for one
of its tokens — `LinkIOIssuer` issues NGNC, GHSC and KESC:

```go
const LinkIOIssuer = "GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6"
```

**b. The registry entry.** Add a single `Entry` struct to the `registry` slice
in `asset/known.go`. Use the existing entries as templates:

```go
{
	Code:             "GHSC",
	Issuer:           LinkIOIssuer,
	Peg:              "GHS",
	Status:           "pending",
	VerificationDate: "2026-08-08",
	SourceURL:        "https://ngnc.online/.well-known/stellar.toml",
	HomeDomain:       "ngnc.online",
},
```

The fields do several crucial jobs:

- **`Code` & `Issuer`** identify the asset unambiguously on Stellar.
- **`Peg`** supplies the benchmark fiat currency (ISO-4217) and makes derivative corridors detectable. A token with no registered peg cannot be measured.
- **`Status`** records the issuer-declared SEP-1 status (`live`, `pending`, etc.).
- **`VerificationDate` & `SourceURL`** record when and where the issuer document was verified.
- **`HomeDomain`** binds the asset to the domain publishing its `stellar.toml`.

Lookup maps (`known`, `fiatPegs`, and `homeDomains`) are derived automatically from `registry` at startup.

**The rules each entry must meet.** The registry is the maintainer-owned trust
root, so `asset.ValidateEntry` checks what each field says, not only that it is
filled in, and a mistake panics at `init` — every test and binary fails —
rather than waiting for review (#897):

| Field | Rule | Rejected, for example |
|:------|:-----|:----------------------|
| `VerificationDate` | parses as `YYYY-MM-DD` and is not in the future (the latest calendar date anywhere, UTC+14, counts as today) | `"last week"`, `"08-08-2026"`, tomorrow |
| `Status` | one of the SEP-1 `[[CURRENCIES]]` statuses `live`, `dead`, `test`, `private`, or the project's own `unverified` (issuer not yet confirmed from its own document, e.g. USDC) and `pending` (the issuer declares the asset not yet in service, e.g. GHSC) — lower case, as SEP-1 writes them | `"lvie"`, `"Live"` |
| `Peg` | empty (USDC only) or an ISO-4217 code: three upper-case letters | `"naira"`, `"ngn"`, `"NGNC"` |
| `SourceURL` | exactly `https://<HomeDomain>/.well-known/stellar.toml` — the document every check fetches, `anchor.TOMLURL(HomeDomain)` — with the host compared case-insensitively | another host, `www.` without an exception, `http://`, a query or port |

`SourceURL` may depart from that URL only when `SourceURLException` on the same
entry says why, in words a reviewer can check. Even then it must be an `https`
URL on `HomeDomain` or one of its subdomains. The one entry that needs it today
is USDC: `circle.com` redirects to `www.circle.com`, and the document was cited
at `/usdc/.well-known/stellar.toml` (#6, #23). `TestRegistryExceptionsAreExplained`
fails on an entry that departs without an exception, and on a stale exception
left on an entry that no longer needs it.

The scheduled monitor derives its sweep automatically from this registry. Any
entry with a fiat Peg other than USD is paired with the USDC settlement asset
and measured on the next sweep; pending entries are included so their declared
status remains visible in the findings. There is no separate monitor list to
update. USD-pegged destinations (such as USDZ and PYUSD) are excluded until the
USD-to-USD measurement rule is settled in [issue #671](https://github.com/Wayfare-labs/wayfare/issues/671).

**c. The constructor (optional).** Add a convenience constructor if the token is
referenced directly across packages and tests:

```go
// GHSC is the Ghanaian cedi token from the same issuer as NGNC.
func GHSC() Asset { return Stellar("GHSC", LinkIOIssuer) }
```

### The fiat-peg registry and bridge assets

The `Peg` field of a registry entry is what makes a token count as a fiat
*dependency* in `route.classify` (via `asset.ClassifyHop`, which splits hops
into fiat / bridge / unknown). A corridor whose every path traverses a
registered fiat token is classified `DERIVATIVE`; a token that is not in the
registry is not a dependency, whatever its code looks like. That makes the
registry the boundary between `DIRECT` and `DERIVATIVE`, so its rules matter:

- **A peg is added only after it is read from the issuer's own published
  stellar.toml** — same bar as the issuer account, per SEP-1. Never from a
  block explorer, an aggregator, or a blog post. Record `SourceURL` and
  `VerificationDate` exactly as the existing entries do.
- **`status` that is not `live` is a finding, not an invitation to skip the
  entry.** GHSC and KESC are `pending` and are registered; the status is
  carried on the entry and reported. A token whose issuer declares it wound
  down or dead is *not* registered as tradeable.
- **The identity key is `CODE:ISSUER`.** Asset code alone identifies
  nothing; anyone can issue a token called `USDC`. The registry lookups that
  decide classification (`entries`, and therefore `fiatPegs`) are keyed by
  `Code` + `Issuer`. Two convenience maps are derived differently and must
  not be mistaken for identity: `known` is keyed by `Code` alone (a
  pre-verification lookup that is only safe because the registry has one
  entry per code), and `homeDomains` is keyed by `Issuer`.

**Bridge assets** are tokens a path routes through that are deliberately
*not* fiat dependencies: native XLM by construction, and any issued token
registered without a peg. The category is a stated decision — see the
"Bridge assets" section of `asset/known.go` — not an absence from a map.

**Unknown hops** are the known, bounded false-negative this registry exists to
shrink: a hop that is neither native nor registered is treated as evidence of
an independent market, because an unrecognised fiat stablecoin is
indistinguishable from XLM. The gap is never silent — `route.classify`
surfaces every unregistered hop it sees as an `Unregistered hop asset(s) …`
note on the result and the wire. When you record a corridor, check those
notes: each name is a candidate for the registry, verified by the same bar as
anything else.

---

## Step 3 — Confirm both providers serve the fiat

A corridor's verdict is scored against an independent reference mid, and that
mid comes from cross-checking **two** reference providers — `exchangerate-api`
(primary) and `currency-api` (secondary), reconciled by
`refrate.Cross` (`refrate/cross.go`). The cross-check is what makes an `AGREE`
verdict mean anything: one feed alone cannot corroborate itself.

So a fiat that only one provider publishes is a corridor that can *never*
reach `AGREE`. `refrate.Cross` degrades it to `SINGLE` on every measurement —
the mid still gets scored, but uncorroborated, silently, and permanently. That
is not a transient failure anyone gets paged for; it is a structural property
of the corridor, so it should surface when the corridor is **registered**, not
in production.

Ask both providers directly:

```bash
./scripts/check-provider-coverage.sh
```

It reads the corridor list from `asset/known.go` (the same registry the
monitor classifies paths with), asks both providers for `USD/<peg>` for every
registered corridor's fiat, and prints one row per fiat with each provider's
answer. It reports three outcomes, and keeps them apart on purpose:

| Cell | Meaning |
|:---|:---|
| `ok <mid>` | The provider publishes the fiat. |
| `GAP` | The provider answered and has **no rate** for the fiat. A structural fact about the corridor. |
| `ERROR` / `RATE-LIMITED` | The provider did not answer. Coverage is **unknown**, not absent — re-run. |

Absence and failure are different findings, so the exit codes separate them:
`0` all covered, `1` at least one gap, `2` inconclusive (a provider did not
answer). A gap means the corridor can never reach `AGREE`; it is worth
recording in the PR the same way any other finding is — but a gap on its own
is not a reason to drop the corridor, and the guide does not treat it as one.

This script is deliberately **not** part of the offline suite. It queries the
live providers, which is exactly the egress `make offline-test` and the CI
blackout exist to forbid — see [`docs/offline-testing.md`](offline-testing.md).
Run it yourself when you add or change a corridor; nothing in CI will run it
for you.

---

## Step 4 — Measure it

```bash
go run ./cmd/ladder -to GHSC
```

This prices the corridor across the default size ladder and prints the
effective rate, loss against the reference mid, verdict, and integrity state at
each size. It needs live network access to Horizon and the reference rate
provider; there are no cached figures to fall back on, by design.

Read the `INTEGRITY` column first:

| State | Meaning |
|:---|:---|
| `DIRECT` | An independent market exists — at least one path avoids other fiat tokens. |
| `DERIVATIVE` | Every path routes through another fiat token. The corridor has no market of its own. |
| `NO-MARKET` | Horizon returns no path at all. This is the absence of a price, not a bad one. |

Then read the bottom rung. At 0.1 units price impact is negligible, so whatever
loss remains there is the corridor's **structural floor** — its spread rather
than its depth. A floor above 20% means no size can be acceptable, because the
zero-size limit is already unacceptable.

To see it in the UI:

```bash
go run ./cmd/wayfared      # then open http://localhost:8080
```

Custom sizes, if the default ladder is the wrong shape for your corridor:

```bash
go run ./cmd/ladder -to GHSC -sizes 0.1,1,10,100,1000
```

---

## Step 5 — Record what you measured

If you are adding a corridor to the repository, add its figures to
[`docs/corridor-measurements.md`](corridor-measurements.md) in the same form as
the existing entries: raw ladder output, the timestamp, the endpoint, and the
reference mid each size was scored against.

Two rules on that document:

**Do not round in a direction that flatters the result.** If a figure is
unflattering — including to this project's own thesis — publish it unflattering.

**Keep it descriptive.** Report what the ledger and the published SEP-1
document say. Do not characterise intent, and keep what you measured separate
from what you inferred.

---

## Step 6 — Test and open the PR

```bash
make fmt vet test race
```

If your corridor exercises a new classification path — a derivative corridor
with a different dependency shape, or a token whose peg is unusual — add a test
with the real Horizon response as the fixture. See the `TestDerivativeCorridorIsFlagged`
and `TestNoMarketIsDistinctFromUnusable` cases in
[`route/route_test.go`](../route/route_test.go) for the pattern: real measured
data, not a payload derived from the implementation you are testing.

In the PR, include the raw `cmd/ladder` output with its timestamp, and the
issuer's `stellar.toml` status for the asset.

---

## Checklist

- [ ] Issuer account read live from the issuer's own `stellar.toml`, not copied
- [ ] `NETWORK_PASSPHRASE` confirmed as public mainnet
- [ ] Registered in `asset/known.go` `registry` with `Code`, `Issuer`, `Peg`, `Status`, `VerificationDate`, `SourceURL`, and `HomeDomain`, meeting [the rules each entry must meet](#step-2--register-the-corridor-entry) (`go test ./asset ./anchor` passes)
- [ ] `./scripts/check-provider-coverage.sh` exits `0` — both providers serve the corridor's fiat (a `GAP` is recorded, not hidden)
- [ ] `go run ./cmd/ladder -to CODE` produces a sane curve
- [ ] Integrity state is what you expect, and you can say why
- [ ] Figures recorded in `docs/corridor-measurements.md` with a timestamp
- [ ] `make fmt vet test race` clean

## Related

- [CONTRIBUTING.md](../CONTRIBUTING.md) — the project's invariants. They are
  hard constraints, not style preferences.
- [docs/corridor-measurements.md](corridor-measurements.md) — what has been
  measured so far, and what the figures showed.
