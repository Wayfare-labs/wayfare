# Research Note: Tokens with SEP-1 status='test' (IDRT, XCHF, KRW)

## Overview

This note examines tokens discovered via `kbtrading.org` and other SEP-1 directories that declare `status="test"` in their `stellar.toml` file (specifically IDRT, XCHF, and KRW).

## Findings

- **IDRT, XCHF, KRW**: Inspected via their published SEP-1 files and network inspection. Each specifies `status="test"`.
- **Market Presence**: No active or liquid trading pairs with significant economic volume or reliable quoting exist on the decentralized exchange (DEX) or via SEP-38 quote servers for these test instances.
- **Policy Decision**: SEP-1 explicitly defines `status="test"` as non-production. Wayfare policy refuses to register or measure test-status tokens as live corridors to preserve the integrity and relevance of monitored production assets.
