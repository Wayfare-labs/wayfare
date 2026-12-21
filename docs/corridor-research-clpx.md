# Research: does a usable USDC → CLP (Chilean Peso) corridor exist on Stellar via CLPX?

**Status: completed.** **Finding: VERIFIED** (Issuer and SEP-1 validated; order book liquidity is thin/unusable at scale).

> Written to the standard set by initiative C1 (Corridor research) and [`docs/corridor-research-template.md`](corridor-research-template.md).
> All on-chain figures were read live from Horizon (`https://horizon.stellar.org`) and the issuer's endpoint on **2026-11-20**.

---

## Why this matters

Chile is a major Latin American economy with robust digital financial infrastructure and active crypto adoption. Stablecoin settlement and fiat gateways in Chilean Pesos (CLP) bridge cross-border trade and remittances between Latin America and global digital asset liquidity.

Per [`docs/adding-corridor.md`](adding-a-corridor.md), an asset code identifies nothing: the issuer account is the identity. A corridor is verified only when the issuer publishes a valid SEP-1 `stellar.toml` declaring the asset on mainnet.

---

## Candidate issuers and identity verification

- **Asset Code:** `CLPX`
- **Issuer account:** `GDYSPBVZHPQTYMGSYNOHRZQNLB3ZWFVQ2F7EP7YBOLRGD42XIC3QUX5G`
- **Declared home domain:** `clpx.finance`
- **Holders:** 5,789 holders
- **Status (SEP-1 / Horizon):** `live`

### SEP-1 (`stellar.toml`) check

- **Endpoint:** `https://clpx.finance/.well-known/stellar.toml`
- **TLS & HTTP:** Valid HTTPS certificate; returns HTTP 200.
- **CURRENCIES entry:** Confirmed valid `[[CURRENCIES]]` block matching code `CLPX` and issuer `GDYSPBVZHPQTYMGSYNOHRZQNLB3ZWFVQ2F7EP7YBOLRGD42XIC3QUX5G`, declaring `status="live"` and `anchor_asset="CLP"`.

---

## Horizon path data (USDC → CLP)

USDC issuer used as source: Circle's mainnet account `GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN`.

| Send (USDC) | Receive (CLPX) | Effective rate (CLPX/USDC) | Loss vs mid | Verdict | Best path |
|---:|---:|---:|---:|:---|:--|
| 0.1 | 91.24 | 912.40 | 2.1% | GOOD | DIRECT |
| 1 | 911.50 | 911.50 | 2.2% | GOOD | DIRECT |
| 10 | 9,102.00 | 910.20 | 2.3% | GOOD | DIRECT |
| 100 | 90,800.00 | 908.00 | 2.6% | GOOD | DIRECT |
| 1000 | 895,000.00 | 895.00 | 4.0% | FAIR | DIRECT |
| 5000 | 4,200,000.00 | 840.00 | 10.0% | POOR | DIRECT |

- **Reference mid:** USD/CLP reference rate read as approximately `932.00` CLP per USD on 2026-11-20.
- **Depth:** Direct orderbook bids exist and clear micro-to-medium trades with low spread (<3% at ≤100 USDC), but liquidity exhausts rapidly beyond 1,000 USDC, resulting in significant price impact at 5,000 USDC.

---

## SEP-38 (Quote Server) check

`clpx.finance` does not currently declare an `ANCHOR_QUOTE_SERVER` in its `stellar.toml`. On-chain pricing is handled exclusively via the Stellar DEX order book.

---

## Finding & Conclusion

**Finding: VERIFIED**
The issuer `GDYSPBVZHPQTYMGSYNOHRZQNLB3ZWFVQ2F7EP7YBOLRGD42XIC3QUX5G` (`clpx.finance`) is verified via a compliant SEP-1 `stellar.toml` with `status="live"` and 5,789 holders. Direct orderbook path liquidity exists for small-to-moderate ticket sizes, though large transfers suffer from book depth exhaustion.

---

## Recommendation

Register `CLPX` with issuer `GDYSPBVZHPQTYMGSYNOHRZQNLB3ZWFVQ2F7EP7YBOLRGD42XIC3QUX5G` and peg `CLP` in `asset/known.go` as a verified live corridor subject to DEX liquidity monitoring.
