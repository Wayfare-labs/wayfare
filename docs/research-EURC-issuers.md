# Research: the same code from two issuers — `EURC` from Circle and from Mykobo

**Status:** completed, 2026-12-18. **Finding:** two live `EURC` issuers exist on pubnet and identity is the issuer, not the code. **Circle's `EURC`** (`GDHU6WRG…NPP2`) is verified from `circle.com`'s SEP-1 document and has a flat DIRECT USDC market from 1 to 5,000 USDC at ~0.935 EURC/USDC. **Mykobo's `EURC`** (`GAQRF3UG…XZ7N`) is also verified from its own `mykobo.co` document, but its direct USDC book is degenerate (top bid 0.138, top ask 0.553 USDC/EURC) and its best routes at size go through `sUSD`/`AQUA`, not the direct book. No sampled path crossed between the two issuers.

> Research issue: [#1080](https://github.com/Wayfare-labs/wayfare/issues/1080). Related: [`docs/eurc-corridor-research.md`](eurc-corridor-research.md) (Circle's EURC), [`docs/adding-a-corridor.md`](adding-a-corridor.md).

All on-chain figures were read live from Horizon (`https://horizon.stellar.org`) on **2026-12-18** around 11:50Z.

---

## Candidate issuers

The discovery CSV (`data/candidate-fiat-tokens-2026-11-20.csv`) lists two live `EURC` issuers:

| Code | Issuer | Home domain | Holders (CSV) |
|:---|:---|:---|---:|
| `EURC` | `GDHU6WRG4IEQXM5NZ4BMPKOXHW76MZM4Y2IEMFDVXBSDP6SJY4ITNPP2` | `circle.com` | 54,963 |
| `EURC` | `GAQRF3UGHBT6JYQZ7YSUYCIYWAF4T2SAA5237Q5LIQYJOHHFAWDXZ7NM` | `mykobo.co` | 12,812 |

Horizon also returns many tiny `EURC` issuers; only these two have a market worth probing.

### Circle `EURC`

- **Account flags:** `auth_revocable=true`, others false; thresholds 2/2/2.
- **SEP-1 (`https://circle.com/.well-known/stellar.toml`):** lists `EURC` with issuer `GDHU6WRG…NPP2`, `anchor_asset_type="fiat"`, `anchor_asset="EUR"`.

### Mykobo `EURC`

- **Account flags:** none set; thresholds 0/0/0.
- **SEP-1 (`https://mykobo.co/.well-known/stellar.toml`):** lists `EURC` with issuer `GAQRF3UG…XZ7N`, `name="EURo Coin"`, `anchor_asset_type="fiat"`, `anchor_asset="EUR"`, `status="live"`.

Both issuers are therefore identity-verified by their own documents. The code `EURC` alone identifies neither: matching a path hop by code would accept Mykobo's token wherever Circle's is meant, and the other way round.

---

## USDC → EURC ladders

`GET /paths/strict-send` with `source_asset` USDC (`GA5ZSEJYB37…KZVN`), destination `EURC:<issuer>`.

### Circle's `EURC` (`GDHU6WRG…NPP2`)

| Send (USDC) | Best receive (EURC) | Path |
|---:|---:|:---|
| 0.1 | 0.0935288 | VELO → SHX (DIRECT also priced) |
| 1 | 0.9352087 | DIRECT |
| 5 | 4.6759746 | DIRECT |
| 10 | 9.3518481 | DIRECT |
| 25 | 23.3794686 | DIRECT |
| 50 | 46.7588361 | DIRECT |
| 100 | 93.5175711 | DIRECT |
| 250 | 233.7937761 | DIRECT |
| 500 | 467.5874426 | DIRECT |
| 1000 | 935.1747575 | DIRECT |
| 2500 | 2337.4477124 | DIRECT |
| 5000 | 4672.3994380 | DIRECT |

### Mykobo's `EURC` (`GAQRF3UG…XZ7N`)

| Send (USDC) | Best receive (EURC) | Path |
|---:|---:|:---|
| 0.1 | 0.2101887 | DIRECT |
| 1 | 2.0918210 | DIRECT |
| 10 | 20.2924430 | native XLM (19.96 DIRECT) |
| 100 | 175.2029805 | sUSD → AQUA (137.01 DIRECT) |
| 1000 | 861.0059737 | sUSD (331.19 DIRECT) |
| 5000 | 4300.3989936 | sUSD (378.93 DIRECT) |

Direct order book for Mykobo `EURC` sold for USDC: top ask **0.553** USDC/EURC (size 0.0000020), top bid **0.1378904** USDC/EURC (30.38 EURC). A ~4× spread: the direct book is degenerate, and the routes that price at size are not the direct book.

---

## Do paths cross between the two?

At the sampled sizes (0.1, 1, 10, 100, 1000, 5000 USDC) **no returned path for one issuer passed through the other `EURC`**. Circle's best path is DIRECT throughout; Mykobo's routes at size go through `sUSD` and `AQUA`, and at 10 USDC through native XLM. So the lookalike risk here is not a crossing route today; it is identity: a consumer that resolves `EURC` by code would pick Circle's or Mykobo's market indiscriminately, and the registry must carry the issuer.

---

## The unregistered-intermediate check and the lookalike path

Wayfare's registry (`asset/known.go`) carries **neither** `EURC`. The `asset.unverified-intermediate` check classifies a hop by code **and** issuer; an unregistered issuer is a determined warning that names the issuer verbatim.

`checks/eurc_lookalike_test.go` pins the lookalike case:

- A path whose receive asset is Circle's `EURC` and whose intermediate hop is Mykobo's `EURC` (same code, second issuer) fails the check, and the evidence names `GAQRF3UG…XZ7N` — not Circle's issuer.
- The reverse (receive Mykobo's `EURC`, intermediate Circle's `EURC`) fails and names `GDHU6WRG…NPP2`.
- A registered issuer in the same position passes, so the warning is about the issuer, not about the code.

This is the "#733 lookalike" case in test form: registering one issuer's `EURC` must never let the other issuer's same-code token pass as verified.

---

## Finding & Conclusion

1. **Two live `EURC` issuers, both SEP-1 verified, one code.** Identity is the issuer.
2. **Circle's `EURC` is the liquid one:** a DIRECT USDC market at ~0.935 EURC/USDC from 1 to 5,000 USDC.
3. **Mykobo's `EURC` is not price-stable:** a 4× direct spread; best routes at size run through `sUSD`/`AQUA` and lose relative to Circle's direct rate.
4. **No sampled path crosses between the two issuers.**
5. **Neither is registered today.** Whenever one is registered, the unregistered-intermediate check must flag the other by issuer (pinned by the test above).

---

## Recommendation

- Register `EURC` only as a code-and-issuer pair (Circle's `GDHU6WRG…NPP2`, if registered at all). Never resolve `EURC` by code alone.
- Do not register Mykobo's `EURC`; revisit only if its direct book becomes two-sided near a stable EUR rate.
- When either is added to `asset/known.go`, re-run `go test ./checks/ -run EURCLookalike` to confirm the other issuer is still flagged.

---

## How to reproduce

```bash
# Issuers and their SEP-1 documents
curl -s https://horizon.stellar.org/accounts/GDHU6WRG4IEQXM5NZ4BMPKOXHW76MZM4Y2IEMFDVXBSDP6SJY4ITNPP2
curl -s https://horizon.stellar.org/accounts/GAQRF3UGHBT6JYQZ7YSUYCIYWAF4T2SAA5237Q5LIQYJOHHFAWDXZ7NM
curl -s https://circle.com/.well-known/stellar.toml
curl -s https://mykobo.co/.well-known/stellar.toml

# Paths (repeat over 0.1 … 5000)
curl -sG https://horizon.stellar.org/paths/strict-send \
  --data-urlencode source_asset_type=credit_alphanum4 \
  --data-urlencode source_asset_code=USDC \
  --data-urlencode source_asset_issuer=GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN \
  --data-urlencode source_amount=100 \
  --data-urlencode "destination_assets=EURC:GAQRF3UGHBT6JYQZ7YSUYCIYWAF4T2SAA5237Q5LIQYJOHHFAWDXZ7NM"

# Direct book for Mykobo EURC sold for USDC
curl -sG https://horizon.stellar.org/order_book \
  --data-urlencode selling_asset_type=credit_alphanum4 --data-urlencode selling_asset_code=EURC \
  --data-urlencode selling_asset_issuer=GAQRF3UGHBT6JYQZ7YSUYCIYWAF4T2SAA5237Q5LIQYJOHHFAWDXZ7NM \
  --data-urlencode buying_asset_type=credit_alphanum4 --data-urlencode buying_asset_code=USDC \
  --data-urlencode buying_asset_issuer=GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN \
  --data-urlencode limit=200

# Lookalike test
go test ./checks/ -run EURCLookalike -v
```

---

## Related

- Issue [#1080](https://github.com/Wayfare-labs/wayfare/issues/1080): this research task
- Issue [#733](https://github.com/Wayfare-labs/wayfare/issues/733): the lookalike-path question
- [`docs/eurc-corridor-research.md`](eurc-corridor-research.md): Circle's `EURC` corridor
- [`docs/adding-a-corridor.md`](adding-a-corridor.md): the issuer-is-identity rule
