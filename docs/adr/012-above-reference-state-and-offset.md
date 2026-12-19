# ADR 012: Above-Reference State and Offset for Negative Loss Rungs

**Status:** Accepted

## Context

A corridor that delivers more than the reference mid shows 0.00% loss and grades GOOD. EURC and Anclap ARS hit this condition, hiding reference offset information.

## Decision

1. Keep `loss_pct` clamped at `0.00%`.
2. Add `reference_offset_pct` (signed decimal string) to rungs when applicable.
3. Add state `ABOVE-REFERENCE` for rungs with negative loss (where effective rate exceeds the reference mid).
4. Update UI and finding text to present this signed, labelled state.
