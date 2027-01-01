# Contributing to Wayfare

Wayfare is a corridor-integrity monitor: it prices a stablecoin → fiat-token
corridor across trade sizes, scores every route against an independent
reference rate, and states plainly when none of them are worth taking.

Contributions are welcome. This document covers what the project will and
will not accept, because the constraints here are unusual and worth knowing
before you write code.

**Questions first?** The [contributor FAQ](docs/contributor-faq.md) answers the
ones that come up most, and
[Discussions → Q&A](https://github.com/Wayfare-labs/wayfare/discussions/categories/q-a)
is where to ask the rest. What contributors have already asked is collected in
[docs/discussion-questions.md](docs/discussion-questions.md), with each answer
checked against the code — several are still open. If a question keeps
recurring, it belongs in the FAQ — a PR adding it is welcome.

## Getting set up

```bash
git clone https://github.com/Wayfare-labs/wayfare
cd wayfare
make test
```

Go 1.27 or later. Dependencies are `shopspring/decimal` and `BurntSushi/toml` —
exactly two, pinned, and enforced in CI. The reasoning, and the process for
changing it: **[docs/dependency-policy.md](docs/dependency-policy.md)**.

For a fuller on-ramp — from the clone above to verifying the recorded data and
reproducing a published figure — follow **[docs/first-15-minutes.md](docs/first-15-minutes.md)**.
When a command's output does not behave, **[docs/troubleshooting.md](docs/troubleshooting.md)**
covers the four stumbles people actually hit. The complete register of what
this project refuses to build, and why, is
**[docs/non-goals.md](docs/non-goals.md)**.

Useful targets:

```bash
make          # fmt, vet, test, build
make test     # tests
make race     # tests with the race detector
make cover    # coverage report -> coverage.html
make lint     # golangci-lint
make offline-test # tests inside an isolated network namespace (see docs/offline-testing.md)
make run      # measure USDC -> NGNC against live mainnet
```

`make lint` needs [golangci-lint](https://golangci-lint.run/welcome/install/)
installed separately.

What each target actually runs, what it needs installed, and how the loop maps
onto what CI does: **[docs/development-loop.md](docs/development-loop.md)**.

## Invariants

These are not style preferences. A change that breaks one of them will be
declined regardless of how well it is written.

**Non-custodial, always.** Wayfare never holds funds, issues tokens, signs
transactions, or performs KYC. It is a read-only measurement tool. This is
what keeps it shippable by a small team without a money transmitter licence,
and it is not negotiable.

**Never recommend a route when every route is unusable.** A ranking implies
its winner is worth taking. On a broken corridor that implication is false and
expensive. When nothing clears the threshold, the monitor says so and
recommends nothing.

**Never display a rate that did not come from a live source.** No estimates,
no interpolation, no cached figures presented as current, no fallback to a
plausible-looking constant. If a rate cannot be fetched, the correct output is
an error, not a guess. What that looks like when it happens locally, and how to
tell which upstream refused:
**[docs/live-measurement-failures.md](docs/live-measurement-failures.md)**.

**`decimal.Decimal` for all money. No `float64` in any pricing path.** Binary
floating point cannot represent decimal fractions exactly, and rounding drift
in a tool whose entire purpose is measuring small differences is a
correctness bug.

**Anchors without SEP-38 are omitted, never estimated.** If an anchor
publishes no `ANCHOR_QUOTE_SERVER`, there is no machine-readable rate to
fetch. That fact is reported. It is never filled in with a plausible number.

## Measurement discipline

The project's claims are all reproducible measurements, so:

**Breadth follows evidence.** A corridor, metric, or score is added only when
its underlying observation can be reproduced, evidenced, and evaluated under
the project's measurement contract.

**Verify against live sources; do not encode remembered values.** Issuer
accounts are read from the issuer's own `stellar.toml` per SEP-1, not from a
block explorer or a blog post. Asset code alone never identifies an asset —
anyone can issue a token called `USDC`.

**Record the date and the source with any measurement.** Everything in
`docs/corridor-measurements.md` carries a timestamp, the endpoint it came
from, and the reference mid it was scored against.

**Do not round in a direction that flatters a result.** If a figure is
unflattering to the project's own thesis, publish it unflattering.

**Keep findings descriptive.** Wayfare reports what the ledger and published
SEP-1 documents say. It does not characterise intent, and it distinguishes
what was measured from what was inferred.

## Maintainer-owned areas

Not contributor work, because an error in any of them invalidates published
measurements rather than breaking a feature:

- `dex` pricing arithmetic
- the verdict thresholds
- the integrity taxonomy
- SEP-38 fee handling
- the check engine and how results compose
- the corridor health score, when it exists

**This is about blast radius, not gatekeeping.** Individual checks and metrics
are exactly the contribution this project wants — see
[docs/checks.md](docs/checks.md), the two worked examples
([docs/adding-a-check.md](docs/adding-a-check.md),
[docs/adding-a-metric.md](docs/adding-a-metric.md)) and the issues labelled
`good first issue`.

The per-area reasoning — exactly what is owned, what a mistake in it would
publish, what defends it today, and what is open contribution — is
**[docs/maintainer-owned-areas.md](docs/maintainer-owned-areas.md)**.

Coverage in the packages behind those areas is enforced rather than reported:
`make coverage-floors` compares it against the committed floors in
[`coverage-floors.txt`](coverage-floors.txt), and CI fails below them. The
policy and the ratchet procedure are in
[docs/coverage-floors.md](docs/coverage-floors.md).

### What the labels mean

Contributors have to be able to trust these:

- **`blocked`** — do not start. It waits on something that does not exist yet
- **`needs-maintainer-review`** — the design is not settled, and a PR may be
  rejected on approach rather than on execution. Agree the shape first
- `difficulty:easy` — well-scoped, a few hours
- `difficulty:medium` — multi-file, needs design judgement
- `difficulty:hard` — architectural; discuss before building

The dated audit of the currently open newcomer-labelled issues, including
blockers and scope caveats, is in
[docs/good-first-issue-audit.md](docs/good-first-issue-audit.md).

### Area labels on pull requests

Pull requests are labelled by area automatically, from the paths they change,
so a reviewer can filter the queue by what they own. A pull request gets every
label any of its files match:

| Label | Paths |
|:---|:---|
| `area:ui` | `server/index.html`, `server/app.css`, `server/app.js`, `server/ui*` |
| `area:docs` | `docs/**`, `README.md`, `CONTRIBUTING.md` |
| `area:research` | `docs/*-research*.md`, `docs/research/**` |
| `area:devops` | `.github/**`, `.devcontainer/**`, `Dockerfile`, `render.yaml`, `Makefile` |
| `area:tests` | `**/*_test.go`, `**/testdata/**` |
| `area:data` | `data/**`, `runstore/**`, `analysis/**` |
| `area:pricing` | `dex/**`, `route/**`, `sep38/**`, `refrate/**` |
| `area:corridor` | `asset/**` |

`area:design` and `area:ecosystem` have no path that identifies them and are
applied by hand. Labels are only ever added: one a maintainer applied by hand
stays, even if a later push no longer touches its paths.

The mapping is [`.github/labeler.yml`](.github/labeler.yml), applied by
[`.github/workflows/labeler.yml`](.github/workflows/labeler.yml). That workflow
starts when CI does (`workflow_run`) so it can label pull requests from forks,
and for the same reason it never checks out or runs pull request code: it reads
the changed file names through the API, with `contents: read` and
`pull-requests: write` only. `go test . -run Labeler` checks that every label in
the mapping is an existing `area:*` label, that every glob matches a tracked
file, and that the workflow keeps that shape. Change this table and the mapping
together.

## Code conventions

- Comments explain *why*, not *what*. The code already says what it does.
- Match the surrounding style — comment density, naming, and structure vary
  by package and should stay internally consistent.
- Every exported symbol needs a doc comment.
- Tests for financial logic should use fixtures that can actually falsify the
  implementation. The SEP-38 fee tests use the spec's own worked example for
  exactly this reason; a fixture you derived from your own code proves nothing.

## Before opening a pull request

```bash
make fmt vet test race lint offline-test
```

CI runs `gofmt`, `go vet`, `go test -race`, `go build`, `golangci-lint`, and
`offline-tests` (running the full test suite in an isolated network blackout
namespace). All must pass without outbound network access. See
[docs/offline-testing.md](docs/offline-testing.md); for the loop itself, and
what each target needs installed, [docs/development-loop.md](docs/development-loop.md).

CI also scans the container image it has just built for known vulnerabilities.
If you change the Dockerfile, the base image or the Go toolchain, mirror it
locally with `make docker-build image-scan`.

Changes to `server/index.html` are only covered by the source-text assertions in
`go test`, which cannot tell you how a panel renders. Check them in a browser:
[docs/qa/README.md](docs/qa/README.md) is a harness that drives the real binary in
Chromium, Firefox and WebKit and records what it saw.

Pull requests are also read by the auto-merge gate. It merges a change it can
verify mechanically — every check green, no maintainer-owned path, no new
dependency, a ticked checklist, and a diff inside the scope its issue named —
and labels anything else `needs-maintainer-review` with the exact reasons.
Being held is not a rejection. The gate is exercised offline by
`go test ./automerge`: **[docs/auto-merge.md](docs/auto-merge.md)**.

In the pull request, describe what changed and why. If it touches pricing,
say how you verified correctness — and if you measured something live,
include the raw figures and the timestamp.

If a pull request changes a public wire contract or run-store record shape,
add a dated entry to [CHANGELOG.md](CHANGELOG.md) describing the consumer-visible
change and any compatibility implications.

## Issue closing rule

**An issue is closed only when every acceptance criterion stated in it has been
verified on `main` — not at merge time.**

Auto-merge closes issues by reference, but reference alone does not confirm
the work is correct. Before a PR can close an issue, the PR description must
include an **Acceptance criteria** section that maps each criterion from the
issue to the exact test name, `make` target, or command that proves it, along
with the output or result that was observed.

If a criterion cannot be verified mechanically, state why and name the
maintainer who confirmed it manually.

A PR that omits this section or leaves a criterion unmapped routes to
`needs-maintainer-review` regardless of CI status.

## Opening an issue

Issues should follow the templates in [.github/ISSUE_TEMPLATE/](.github/ISSUE_TEMPLATE/)
(covering features/hardening, spikes/research, documentation, and bug reports).

## Reporting a corridor

Measurements of other corridors are genuinely valuable, and the tool is built
to run against any stablecoin → fiat-token pair, not only the one in the case
study. Open an issue with:

- the send and receive assets, with issuer accounts
- the reference pair you benchmarked against, and the source
- raw `cmd/ladder` output, with its timestamp
- the issuer's `stellar.toml` status for the asset

## Required status checks and branch protection

The `main` branch is protected by an active GitHub ruleset (`protecting my wayfare main`) that enforces branch integrity and quality gates:

- **Branch protections:**
  - Direct pushes to `main` are disabled; all changes must arrive through pull requests.
  - Branch deletion and force-pushes (`non_fast_forward`) are prohibited.
  - Linear git history is required (no merge bubbles; squash or rebase).
  - Strict policy: branches must be up to date with `main` before merging.

- **Required status checks:**
  1. `build and test`: compiles all packages and binaries, checks formatting with `gofmt`, runs `go vet`, and runs `go test -race` with coverage across multiple timezone configurations to prevent platform or calendar drift.
  2. `golangci-lint`: executes the static analysis suite enforcing Go idioms, style consistency, and catching common bugs.
  3. `tests run with no network`: executes the entire test suite in an isolated network blackout environment to guarantee tests rely strictly on committed snapshots and never depend on live external networks.
  4. `container image builds`: verifies the production Dockerfile compiles successfully, runs binary smoke tests inside the container, performs vulnerability scanning (Trivy/Grype), and generates an SBOM.
  5. `Malware scan`: analyzes dependencies and action steps for security threats and supply-chain tampering.

## License

By contributing, you agree that your contributions are licensed under the
Apache License 2.0, the same terms as the project.
