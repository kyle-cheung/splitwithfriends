# Financial Model, Split Engine & Settlement Ledger

All monetary math is deterministic and exact using integer minor units (`int64` in Go, `BigInt` → safe integer in TypeScript). Floating-point arithmetic is never used for money storage, splitting, or ledger conservation.

## Currency Registry & Parsing Parity

Both [`internal/domain/currency.go`](../internal/domain/currency.go) and [`web/src/lib/currency.ts`](../web/src/lib/currency.ts) share an identical 15-currency registry:

- **2-decimal currencies (minor unit = 1/100):** `USD` (`$`), `CAD` (`CA$`), `EUR` (`€`), `GBP` (`£`), `AUD` (`A$`), `CHF` (`CHF`), `SGD` (`S$`), `NZD` (`NZ$`), `MXN` (`MX$`), `THB` (`฿`).
- **0-decimal currencies (minor unit = 1 whole unit):** `VND` (`₫`), `JPY` (`¥`), `KRW` (`₩`), `IDR` (`Rp`), `TWD` (`NT$`).

### Bounds & Exact Parsing
- **Upper cap:** `domain.MaxAmountMinor = 1_000_000_000_000_000` (1 quadrillion minor units) prevents `int64` overflow during ledger accumulation while supporting large 0-decimal totals (e.g., VND).
- **Go (`ParseAmountToMinor` / `ParseNonNegativeAmountToMinor`):** Strict digit-by-digit integer parsing with overflow checks. Rejects negative numbers, explicit `+`, multiple decimal points, lone `"."`, fractional digits or decimal points on 0-decimal currencies (`"50000.5"` or `"100."` VND/JPY → `ErrTooManyDecimals`), or >2 decimals on 2-decimal currencies. For decimal currencies (`Decimals > 0`), a trailing decimal point with a whole part (e.g. `"3212."`, `"100."`, `"0."`) is accepted and treated as `.00`.
- **TypeScript (`parseToMinor`):** Uses `BigInt` scaling (`wholeBig * 10n**decimals + fracBig`) capped at `Number.MAX_SAFE_INTEGER`. Matches Go's strict rejection rules while allowing a single leading currency symbol and standard 3-digit thousand-grouped commas (`1,234.50`).
- **Group `available_currencies` enforcement:** Every group maintains `default_currency` (always included in `available_currencies`). `internal/store/expenses.go` (`validateExpenseCurrencies`) enforces that `settle_currency` is in `group.available_currencies`; `paid_currency` must also be in `available_currencies` unless `fx_source == 'manual'` (allowing any valid ISO currency paid abroad and converted to a group settle currency).
- **Future-ready FX fields:** Expenses store both `(paid_currency, paid_amount_minor)` and `(settle_currency, settle_amount_minor)` plus optional `fx_rate_micros` (rate × `1_000_000`) and `fx_source` (`manual` | `auto`). All splits and balances operate exclusively on `(settle_currency, settle_amount_minor)`.

## Split Engine (`internal/split/split.go`, `internal/split/itemized.go`)

Standard modes use unified entrypoint `ComputeSplits(totalMinor, splitType, memberIDs, inputs)`; itemized expenses use `ComputeItemized(in)` (mirrored in [`web/src/lib/itemized.ts`](../web/src/lib/itemized.ts) using exact `BigInt` math). Every finalized mode guarantees `SUM(share_minor) == totalMinor` with deterministic ordering by `member_id ASC`.

1. **Equal (`split_type = 'equal'` — `ComputeEqual`):**
   - Sorts unique `memberIDs` lexicographically (`A < B < C`).
   - `base = totalMinor / N`, `rem = totalMinor % N`.
   - First `rem` members in sorted order receive `base + 1`; remaining members receive `base`.
   - Example: `$10.00` (`1000`) across 3 sorted members → `334, 333, 333`.
2. **Exact (`split_type = 'exact'` — `ComputeExact`):**
   - Every participant share must be `>= 0` (0 allowed to record explicit non-zero/zero splits) and `SUM(share) == totalMinor`; mismatches fail with `SPLIT_SUM_MISMATCH` including `{expected_minor, actual_minor, diff_minor}`.
   - Persists `input_value_minor = share_minor`.
3. **Percentage (`split_type = 'percentage'` — `ComputePercentage`):**
   - Inputs are integer **basis points** summing to `TotalBasisPoints = 10000` (`100.00%`; `1 bp = 0.01%`). Mismatches fail with `PERCENTAGE_SUM_MISMATCH`.
   - Uses exact 128-bit `math/bits.Mul64` + `bits.Div64` to compute `(floor, remainder)` without `int64` overflow.
   - Distributes `leftover = totalMinor - SUM(floor)` via **largest-remainder (Hamilton) method**, breaking remainder ties deterministically by `member_id ASC`.
   - Persists `input_value_minor = bps`.
4. **Itemized (`split_type = 'itemized'` — `ComputeItemized`):**
   - **Milli-unit quantities (`QuantityScale = 1000`):** Every line item and allocation stores integer `quantity_milli > 0` where `1000 = 1.000` unit (e.g., `4` pitchers = `4000`, `0.5` = `500`), supporting up to 3 decimal places with zero floating-point arithmetic. Go (`domain.QuantityScale`) and TypeScript (`QUANTITY_SCALE` + `parseQuantityToMilli` via `BigInt`) stay in exact parity.
   - **Multi-quantity partial allocation slices:** An item with `quantity_milli` and `amount_minor` accepts multiple `expense_item_allocations` slices `(quantity_milli, member_ids[])` constrained to `SUM(slice.quantity_milli) <= item.quantity_milli` (excess fails with `OVER_ALLOCATED`). For example, `4` pitchers (`4000`) can be allocated as a `3`-pitcher slice (`3000`) shared by `{A, B, C}` plus a `1`-pitcher slice (`1000`) claimed by `{D}`. Item `amount_minor` is partitioned across slices + remaining unallocated bucket via 128-bit Hamilton largest-remainder (allocations win tie-breaks over the unallocated bucket, then `allocation_id ASC` / position); each slice is then split equally across its sorted `member_ids` using `ComputeEqual` remainder rules.
   - **Extra charges (`tax_minor`, `tip_minor`, `fee_minor`, `discount_minor`):** Total is `itemsSubtotal + tax + tip + fee - discount` (must be `> 0`; discounts exceeding gross total or causing a negative finalized member total fail with `INVALID_DISCOUNT`). Each extra charge is distributed independently via exact 128-bit Hamilton largest-remainder (`bits.Mul64`/`bits.Div64` in Go; `BigInt` in TS) with `member_id ASC` tie-breaking:
     - `extra_charge_mode = 'proportional'` (default): weighted by each active member's item subtotal (falls back to equal if `allocatedSubtotal == 0`).
     - `extra_charge_mode = 'equal'`: weighted equally (`1` per active participant).
   - **Provisional preview vs. finalized compilation:** While `allocation_status = 'pending'`, no `expense_splits` rows are written, and proportional mode includes an implicit unallocated bucket weighted by `unallocatedSubtotal` so early claimers preview realistic tax/tip shares instead of absorbing 100% of table extras. Finalization (`FinalizeItemizedExpense`) requires full allocation (or an explicit `resolve_unallocated` strategy: `assign_to_member` or `split_equally`), compiles `MemberShares` into canonical `expense_splits` rows summing strictly to `settle_amount_minor`, and sets `allocation_status = 'finalized'`.

## Double-Entry Ledger & Conservation (`internal/split/ledger.go`)

`ComputeGroupBalances(members, expenses, settlements, simplifyDebts)` evaluates each `settle_currency` independently (currencies are never auto-blended):

- Ignores soft-deleted expenses (`deleted_at != nil`), **pending itemized expenses (`allocation_status == 'pending'`)**, and voided settlements (`voided_at != nil`). Pending itemized expenses are likewise excluded from group `total_spend_by_currency`, cross-group balance search, and `GET /api/v1/groups/{id}/digest` until finalized.
- For each active expense:
  - `net[payer] += settle_amount_minor`
  - For each split `(member, share)`: `net[member] -= share`, and if `member != payer`, `pairNet[member -> payer] += share`.
- For each active settlement `(from -> to, amount)`:
  - `net[from] += amount`, `net[to] -= amount`
  - `pairNet[from -> to] -= amount`
- **Conservation invariant:** For every currency `C`:
  $$\sum_{m \in \text{group}} \text{net}_C[m] = 0$$
  where $\text{net}_C[m] = \text{paid}_C(m) - \text{owed\_shares}_C(m) + \text{settlements\_sent}_C(m) - \text{settlements\_received}_C(m)$. Positive = owed money (creditor); negative = owes money (debtor).

### Simplify Debts (`ON` vs `OFF`)
Both transfer graphs are always computed and returned in `GET /api/v1/groups/{id}/balances`:
- **`simplify_debts = true` (`SimplifiedTransfers`):** Greedy minimum-transfer matching on `net_by_member` — repeatedly matches the largest debtor (`net < 0`) with the largest creditor (`net > 0`) for `min(|debt|, credit)`, breaking ties by lexicographically smallest `member_id`. Produces at most `N - 1` transfers.
- **`simplify_debts = false` (`DirectTransfers`):** Netted direct pairwise edges from `pairNet`, sorted by `amount_minor DESC, from_member_id ASC, to_member_id ASC`.
- `Transfers` reflects whichever mode is active on the group.

## Historical FX Cache & Unified Default-Currency Summary (`internal/fx/`, `internal/api/balances.go`)

Canonical per-currency minor-unit ledgers (`currencies[]`) and settlements are **never** altered by FX conversion — all settlements execute strictly in each debt's original `settle_currency`. Alongside `currencies[]`, `GET /api/v1/groups/{id}/balances` (and `GET /api/v1/groups/{id}/digest`) returns an additive `unified_summary` converted into `group.default_currency`:

- **Providers & Persistent SQLite Cache (`fx_rates` table, `002_fx_rates.sql`):**
  - Primary provider: jsDelivr `@fawazahmed0/currency-api@{date}/v1/currencies/{base}.json` (covers all 15 supported currencies including `VND` and `TWD`), with automatic fallback to the Cloudflare Pages mirror (`{date}.currency-api.pages.dev`) and Frankfurter/ECB (`api.frankfurter.app`, historical data back to 1999 for 13 ECB currencies).
  - Rates are fetched using `group.default_currency` as base so multiple foreign currencies on the same date share a single HTTP request, stored as exact decimal strings (`rate_decimal`) preserving >=12 significant digits (avoiding micro-unit precision loss on `VND`/`IDR`), and persisted in both `(base, quote)` and `(quote, base)` directions in SQLite.
  - All outbound HTTP fetches run strictly outside SQLite transactions with singleflight deduplication, strict per-attempt (`1.5s`), per-fetch (`4s`), and batch (`4.5s`) timeouts, 1 MiB body caps, same-host HTTPS redirect enforcement, and graceful offline fallback to the nearest cached date in SQLite (`is_stale: true`) or `missing_currencies` without ever failing the balances endpoint.
- **Zero Ghost FX Balances & Historical Weighting (`split.ComputeCurrencyDateWeights`):**
  - Any currency where all members have `net == 0` (fully settled) is skipped completely (zero FX lookup, zero ghost converted balance).
  - For each active foreign currency `C != default_currency`, unsettled expense splits (not cleared by ledger) are weighted by `remaining = share_minor - settled_minor` per `expense_date` (falling back to active expenses or settlements if needed) to compute an exact `*big.Rat` weighted historical rate $R_C = \frac{\sum w_j r_j}{\sum w_j}$.
- **Exact Scaling & Zero-Sum Conservation (`internal/fx/math.go`):**
  - Exact rational conversion handles 0-decimal vs 2-decimal pairs without float drift: $\text{minor}_{\text{to}} = \text{minor}_{\text{from}} \cdot R_C \cdot 10^{(d_{\text{to}} - d_{\text{from}})}$.
  - Per-currency converted member balances are allocated using **Hamilton largest-remainder zero-sum rounding** (`ConvertMinorZeroSum`), guaranteeing $\sum_m \text{unified.net\_minor}[m] = 0$ across the group whenever all currencies convert, never flipping signs, and setting `has_nonzero_balance: true` if a member has any non-zero net in any currency (even when a tiny foreign debt rounds to `0` in `default_currency`).

## Settlements, FIFO Allocation & Void Rollback

Implemented transactionally in [`internal/store/settlements.go`](../internal/store/settlements.go):

### Settlement Modes
1. **`expense_split` (`CreateExpenseSplitSettlement`):**
   - Rejects pending itemized expenses (`allocation_status == 'pending'`) with `409 EXPENSE_PENDING_ALLOCATION` (`ErrExpensePendingAllocation`).
   - Settles all (default) or part of one debtor's share on one expense (`from_member_id != expense.paid_by_member_id`).
   - **Simplified-settlement double-pay guard:** Recomputes live group balances inside the transaction. If the debtor's net balance is already `>= 0` (e.g., cleared via a simplified settlement to another creditor), rejects with `409 ALREADY_SETTLED` (`ErrMemberNetSettled`). Caps `maxPayable = min(splitRemaining, -netFrom)` when `netFrom < 0`, rejecting excess amounts with `400 AMOUNT_EXCEEDS_REMAINING`.
   - Inserts into `settlements`, records the allocation in `settlement_splits`, and increments `expense_splits.settled_minor` (setting `settled_at` once `settled_minor >= share_minor`).
2. **`balance_total` / `partial` (`CreateBalanceSettlement`):**
   - Recomputes live group balances inside the transaction to determine `maxOwed` from `from_member_id` to `to_member_id` (considering `DirectTransfers`, plus `SimplifiedTransfers` when `simplify_debts` is enabled).
   - Rejects if `maxOwed <= 0` (`409 ALREADY_SETTLED`) or `amount_minor > maxOwed` (`409 OVERPAYMENT` with `{max_allowed_minor, requested_minor}`).
   - **FIFO split allocation (`split.AllocatePairwiseSettlement`):** Allocates up to `amount_minor` across unsettled direct splits owed by `from_member_id` to `to_member_id` in that currency, ordered by `(expense_date ASC, created_at ASC, expense_id ASC)`. Note: simplified cross-party settlements may have unallocated remainder (`settlement.amount_minor > SUM(settlement_splits.amount_minor)`); balance & digest queries treat splits as cleared by ledger via `isSplitClearedByLedger`.

### Atomic Void Rollback (`VoidSettlement`)
- Marks `settlements.voided_at = NOW()` (rejects double-void with `409 ALREADY_VOIDED`).
- Iterates every linked `settlement_splits` row and subtracts `alloc.amount_minor` from `expense_splits.settled_minor` (clearing `settled_at` if now `< share_minor`) in the same transaction.

## Active-Settlement Edit & Delete Guards

Implemented in [`internal/store/expenses.go`](../internal/store/expenses.go) (`PatchExpense`, `UpdateExpense`, `SoftDeleteExpense`, `BulkUpdateExpenses`, `BulkSoftDeleteExpenses`) and [`internal/store/itemized.go`](../internal/store/itemized.go) (`recomputeItemizedExpenseTx`, `UnfinalizeItemizedExpense`):
- **Never silently clamp `settled_minor`.**
- If an expense has any `settled_minor > 0` or any active non-voided row in `settlement_splits`:
  - Rejects edits changing `paid_by_member_id` or `settle_currency` (`409 EXPENSE_HAS_SETTLEMENTS`).
  - Rejects removing any participant with `settled_minor > 0` or reducing any participant's `share_minor < settled_minor` (`409 EXPENSE_HAS_SETTLEMENTS`).
  - Rejects `SoftDeleteExpense` and `BulkSoftDeleteExpenses` (`409 EXPENSE_HAS_SETTLEMENTS`).
  - Rejects `BulkUpdateExpenses` changing `paid_by_member_id`, `settle_currency`, or `split_type` on any settled expense (and always rejects bulk converting `split_type` to/from `itemized` with `409 CANNOT_BULK_CONVERT_ITEMIZED`).
  - **Itemized expenses:** Editing items, allocations, or extra charges on a finalized itemized expense reconciles `expense_splits` in place and rejects (`409 EXPENSE_HAS_SETTLEMENTS`) any change that removes a settled participant, lowers `share_minor < settled_minor`, or leaves items unallocated while settled. `UnfinalizeItemizedExpense` strictly rejects with `409 EXPENSE_HAS_SETTLEMENTS` if any active settlement exists (otherwise clears `expense_splits` and reverts `allocation_status` to `'pending'`).
  - Users must void linked settlements first before making destructive edits, unfinalizing, or deleting.
- Kept splits are updated **in place** (via `UPDATE expense_splits`, not delete-and-reinsert) to preserve `settlement_splits` foreign-key references.

## Placeholder Seat Claiming & Late-Joiner Backfill

Implemented in [`internal/store/invites.go`](../internal/store/invites.go), [`internal/store/groups.go`](../internal/store/groups.go), and [`internal/split/split.go`](../internal/split/split.go) (`BackfillEqualExpense`):
- **Seat claiming (`JoinGroupClaimSeat`):** Atomically executes `UPDATE group_members SET user_id = ?, claimed_at = ? WHERE id = ? AND group_id = ? AND user_id IS NULL`. Because all expenses, splits, and settlements reference `group_members.id`, claiming inherits the full ledger history instantly with zero ledger rewrites. Rejects race losses with `409 SEAT_ALREADY_CLAIMED`.
- **Joining as new member or adding a placeholder member + optional backfill (`JoinGroupAsNewMember`, `AddPlaceholderMemberWithBackfill`):**
  - Inserts a new `group_members` row (`role = 'member'`; claimed with `user_id` when joining via invite, or unclaimed placeholder when added via `POST /api/v1/groups/{id}/members`).
  - If `add_to_historical_equal_expenses` (or `backfill_historical`) is `true`, recalculates splits in the same transaction for every eligible historical expense in the group:
    - `deleted_at IS NULL`
    - `split_type == 'equal'` (**itemized**, exact, and percentage expenses are **never** altered by backfill)
    - `split_scope == 'all_group'` (expenses with `selected_members` are **never** altered)
    - **Zero non-payer settled splits** (`settled_minor == 0` for all `member_id != paid_by_member_id`)
  - Upserts recalculated equal splits across `existing_participants ∪ {new_member}` using canonical `ComputeEqual`.
