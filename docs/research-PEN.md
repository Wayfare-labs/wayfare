# Corridor research: USDC → PEN via Anclap

**Status:** completed, 2026-12-18. **Finding:** **ISSUER VERIFIED, CORRIDOR NOT VIABLE.** Anclap's `PEN` (`GA4TDPNU…BPEN`) is declared `live` by its own `stellar.toml`, the same document and the same anchor account as `ARS`. Its USDC market on Horizon is degenerate: the direct book has one ask at an absurd price and the only route that prices is a liquidity-pool path that loses almost everything above 1 USDC.

> Research issue: [#1078](https://github.com/Wayfare-labs/wayfare/issues/1078). Method: [`docs/corridor-research-template.md`](corridor-research-template.md). Related: [`docs/research-ARS.md`](research-ARS.md) (#948).

All on-chain figures were read live from Horizon (`https://horizon.stellar.org`) on **2026-12-18** around 11:50Z. Nothing is estimated or rounded toward a better result.

---

## Why this matters

The Stellar fiat-token discovery CSV (`data/candidate-fiat-tokens-2026-11-20.csv`) lists Anclap's `PEN` (`api.anclap.com`, `live`, ~41,436 holders). It is the same anchor and the same SEP-1 document as the `ARS` corridor studied in [`research-ARS.md`](research-ARS.md) (#948). One anchor, several pegs: a second Anclap corridor tests whether ARS's healthy direct market is a property of the anchor or of that one token.

The hypothesis is narrower than "is PEN cheap": it is whether the anchor's second fiat token has a priceable USDC market at all, and whether its issuer dependency is shared with ARS for `/api/market-structure`.

---

## Issuer identity

| Field | Value |
|:---|:---|
| Code / issuer | `PEN` / `GA4TDPNUCZPTOHB3TKUYMDCRVATXKEADH7ZEYEBWJKQKE2UBFCYNBPEN` |
| Declared home domain | `api.anclap.com` |
| Account flags | `auth_required`, `auth_revocable`, `auth_immutable`, `auth_clawback_enabled` all false |
| Thresholds / signers | 0/0/0 |
| Holders (CSV, 2026-11-20) | ~41,436 |

**SEP-1 check.** `https://api.anclap.com/.well-known/stellar.toml` returned HTTP 200. It declares both fiat tokens in the same document:

```toml
NETWORK_PASSPHRASE = "Public Global Stellar Network ; September 2015"
TRANSFER_SERVER = "https://api.anclap.com/transfer6"
TRANSFER_SERVER_SEP0024 = "https://api.anclap.com/transfer24"
WEB_AUTH_ENDPOINT = "https://api.anclap.com/auth"
KYC_SERVER = "https://api.anclap.com/kycserver12"

[[CURRENCIES]]
code="PEN"
issuer="GA4TDPNUCZPTOHB3TKUYMDCRVATXKEADH7ZEYEBWJKQKE2UBFCYNBPEN"
name="Sol Digital"
anchor_asset_type="fiat"
anchor_asset="PEN"
status="live"
```

The issuer is verified from its own document. No `ANCHOR_QUOTE_SERVER` is declared (same as ARS), so the off-ramp leg is not machine-priceable and is omitted.

---

## Horizon path data (USDC → PEN)

`GET /paths/strict-send` with `source_asset` USDC (`GA5ZSEJYB37…KZVN`) and `destination_assets=PEN:GA4TDPNU…BPEN`, on 2026-12-18. "Best" is the highest `destination_amount` among the returned paths.

| Send (USDC) | Best receive (PEN) | Best path | Implied PEN/USDC |
|---:|---:|:---|---:|
| 0.1 | 0.2794358 | yUSDC → pool | 2.79 |
| 1 | 2.7315051 | yUSDC → pool | 2.73 |
| 5 | 12.4226112 | pool | 2.48 |
| 10 | 22.3243938 | pool | 2.23 |
| 25 | 42.7872378 | pool | 1.71 |
| 50 | 61.6120542 | pool | 1.23 |
| 100 | 78.9879573 | pool | 0.79 |
| 250 | 95.0760285 | pool | 0.38 |
| 500 | 102.0011417 | pool | 0.20 |
| 1000 | 105.8563031 | pool | 0.11 |
| 2500 | 108.3125243 | pool | 0.043 |
| 5000 | 109.1567921 | pool | 0.022 |

The direct path exists but returns almost nothing at size: 0.2058724 PEN at 100 USDC, 0.2060090 at 1,000, 0.2060211 at 5,000.

### Direct order book (PEN sold for USDC)

`GET /order_book` for selling `PEN`, buying `USDC`: **1 ask** at price `2147483647` USDC per PEN for amount `0.0000001`, and 5 bids whose best is `0.241` USDC per PEN for `0.96` PEN. The direct market is degenerate: a single placeholder ask and a bid book 0.96 PEN deep.

The market that prices at all is a liquidity-pool path, and it is exhausted almost immediately: the implied rate falls from ~2.8 to ~0.02 PEN/USDC across the ladder.

---

## Comparison with ARS (#948)

| | Anclap `ARS` ([`research-ARS.md`](research-ARS.md)) | Anclap `PEN` (this note) |
|:---|:---|:---|
| Issuer account | `GCYE7C77…DARS` | `GA4TDPNU…BPEN` |
| SEP-1 document | `api.anclap.com`, status `live` | same document, status `live` |
| Direct USDC market | flat to ~1,000 USDC, exhausts by 2,500 | 1 placeholder ask; degenerate |
| Best route at size | DIRECT | liquidity pool, ~99% loss above 100 USDC |

**Conclusion for `/api/market-structure`:** depth is a property of the token, not of the anchor. Both corridors share the same issuing account (Anclap's `api.anclap.com`), so the issuer-concentration view must group `ARS` and `PEN` under one issuer: a failure of Anclap's domain or keys affects both corridors together. A reader must not read ARS's healthy direct market as evidence for PEN.

---

## Finding & Conclusion

**Issuer verified, corridor not viable.** Anclap's `PEN` passes identity verification: its issuer's own SEP-1 document declares it `PEN` / `live` / `anchor_asset="PEN"`. But Horizon has no usable USDC → PEN market:

- **Not priceable at any ladder rung above 1 USDC** without a double-digit loss.
- **Direct book is degenerate** (one placeholder ask, ~0.96 PEN of bids).
- **Shared issuer dependency** with ARS: the same account and home domain, so one operational failure hits both corridors.

---

## Recommendation

1. **Do not register `PEN` as a corridor.** Re-evaluate if a direct USDC book with two-sided depth near a stable rate appears, or if the pool's depth grows enough to hold a flat price across adjacent rungs.
2. **Keep the issuer dependency explicit.** When either Anclap corridor is registered, record that they share the `api.anclap.com` issuer so concentration reporting names both.
3. **Re-run this note's checks** before any future registration of a second token from the same anchor: ARS's result does not transfer to PEN.

---

## How to reproduce

```bash
# Issuer account (home_domain, flags)
curl -s https://horizon.stellar.org/accounts/GA4TDPNUCZPTOHB3TKUYMDCRVATXKEADH7ZEYEBWJKQKE2UBFCYNBPEN

# SEP-1 document (declares ARS and PEN)
curl -s https://api.anclap.com/.well-known/stellar.toml

# Path data (repeat over 0.1 … 5000)
curl -sG https://horizon.stellar.org/paths/strict-send \
  --data-urlencode source_asset_type=credit_alphanum4 \
  --data-urlencode source_asset_code=USDC \
  --data-urlencode source_asset_issuer=GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN \
  --data-urlencode source_amount=100 \
  --data-urlencode "destination_assets=PEN:GA4TDPNUCZPTOHB3TKUYMDCRVATXKEADH7ZEYEBWJKQKE2UBFCYNBPEN"

# Direct book (PEN sold for USDC)
curl -sG https://horizon.stellar.org/order_book \
  --data-urlencode selling_asset_type=credit_alphanum4 --data-urlencode selling_asset_code=PEN \
  --data-urlencode selling_asset_issuer=GA4TDPNUCZPTOHB3TKUYMDCRVATXKEADH7ZEYEBWJKQKE2UBFCYNBPEN \
  --data-urlencode buying_asset_type=credit_alphanum4 --data-urlencode buying_asset_code=USDC \
  --data-urlencode buying_asset_issuer=GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN \
  --data-urlencode limit=200
```

---

## Related

- Issue [#1078](https://github.com/Wayfare-labs/wayfare/issues/1078): this research task
- Issue [#948](https://github.com/Wayfare-labs/wayfare/issues/948) / [`docs/research-ARS.md`](research-ARS.md): the same anchor's ARS corridor
- [`docs/adding-a-corridor.md`](adding-a-corridor.md): what registration requires
- [`docs/corridor-research-template.md`](corridor-research-template.md): the method
