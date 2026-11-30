# Research: ARS Corridor (Anclap)

- **Issuer:** `GCYE7C77EB5AWAA25R5XMWNI2EDOKTTFTTPZKM2SR5DI4B4WFD52DARS`
- **Home Domain:** `api.anclap.com`
- **Verified Date:** 2026-11-22
- **Status:** Registered as a live corridor (`ARS`) per SEP-1 verification.

## Presentation & Reference Rate Question

The corridor pays a flat ~1,746 ARS/USDC from 5 to 1,000 USDC, which compares to official mid reference rates around 1,571–1,575 ARS/USD (exchangerate-api / currency-api, 2026-11-22). This represents a premium of ~10.8% over the official mid, which the engine clamps to `0.00%` loss and grades as `GOOD` due to scoring against the official rate.

Per issue #948 guidelines, this finding explicitly records the premium over the official mid in the finding text, maintaining consistency with parallel-rate research considerations (similar to the NGN parallel-rate research in `docs/parallel-rate-research.md`).

## Snapshot

Generated via:
```bash
go run ./cmd/ladder -to ARS -record testdata/snapshots
```