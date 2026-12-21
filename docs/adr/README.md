# Architecture Decision Records

This directory contains Architecture Decision Records (ADRs) for Wayfare.
ADRs capture significant architectural decisions along with their context and
consequences.

## Format

Each ADR follows a lightweight format:

- **Status:** Proposed / Accepted / Deprecated / Superseded
- **Context:** What is the issue that motivates this decision?
- **Decision:** What is the change being proposed or decided?
- **Consequences:** What are the trade-offs and outcomes?

## Index

| ADR | Decision | Status |
|:----|:---------|:-------|
| [001](001-why-reference-mids-are-never-averaged.md) | Why reference mids are never averaged | Accepted |
| [002](002-why-checks-never-move-the-headline.md) | Why checks never move the headline | Accepted |
| [003](003-why-layers-3-and-4-have-no-packages.md) | Why layers 3 and 4 have no packages | Accepted |
| 004 | Why a monitor and not a router | *See [#244](https://github.com/Wayfare-labs/wayfare/issues/244)* |
| [005](005-why-the-scheduler-does-not-depend-on-the-server.md) | Why the scheduler does not depend on the server | Accepted |
| [006](006-why-money-crosses-the-wire-as-decimal-strings.md) | Why money crosses the wire as decimal strings | Accepted |
| [007](007-why-the-committed-chain-is-a-rolling-window.md) | Why the committed chain is a rolling window | Accepted |
| [008](008-why-measurements-stay-on-main.md) | Why measurements stay on main | Accepted |
| [009](009-why-the-health-score-stays-off-the-wire.md) | Why the health score stays off the wire | Accepted |
| [010](010-why-pathfinder-defers-horizon-replacement.md) | Keep Horizon behind a Pathfinder seam until a trigger appears | Accepted |
| [011](011-one-sided-integrity-state.md) | ONE-SIDED corridor integrity state | Approved |
| [012](012-unregistered-hop-integrity-unknown.md) | Unregistered intermediate hops yield UNKNOWN integrity rather than DIRECT | Accepted |
