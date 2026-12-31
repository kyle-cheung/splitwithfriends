# Financial Model, Split Engine & Settlement Ledger

All monetary math is deterministic and exact using integer minor units (`int64` in Go, `BigInt` → safe integer in TypeScript). Floating-point arithmetic is never used for money storage, splitting, or ledger conservation.

## Currency Registry & Parsing Parity

[`internal/domain/currency.go`](../internal/domain/currency.go) is the single source of truth for the registry: all **153 active ISO 4217 currencies** (per CLDR 48 territory data, every one priced by the FX provider). `go generate ./internal/domain` runs [`cmd/gencurrencies`](../cmd/gencurrencies/main.go) to write the frontend copy, [`web/src/lib/currencyData.generated.ts`](../web/src/lib/currencyData.generated.ts), which [`web/src/lib/currency.ts`](../web/src/lib/currency.ts) consumes; `TestGeneratedFileIsCurrent` fails if it is stale.

- **Ordering:** the 15 launch currencies first (`USD`, `CAD`, `EUR`, `GBP`, `AUD`, `CHF`, `SGD`, `NZD`, `MXN`, `THB`, `VND`, `JPY`, `KRW`, `IDR`, `TWD`), then the rest alphabetically.
- **Decimals:** from CLDR (`0`, `2`, or `3` — e.g. `KWD`, `BHD`, `JOD`, `OMR`, `TND`, `LYD` use 3). The launch entries are frozen (`TWD` stays `0`); **never change `Decimals` for an existing currency** because stored `*_minor` amounts depend on it.
- **Symbols:** CLDR `en` standard symbol, or the narrow symbol when it is unique in the registry (`₹`, `zł`, `₺`); otherwise the ISO code. Formatting (Go `symbolNeedsSpace` / TS `symbolPrefix`) keeps currency-sign symbols tight (`$12.50`, `₹12.50`) and separates letter symbols with a space (`CHF 12.50`, `Rp 250,000`, `KWD 12.345`).
- **Country map:** `domain.CurrencyForCountry` (ISO 3166 alpha-2 → main tender currency from CLDR; `PA`/`ZW` map to `USD`) powers user default-currency inference (see below) and is generated into the same TS file.

### User Default Currency
- `users.default_currency` (`007_user_default_currency.sql`, default `'USD'`) prefills `default_currency` / `available_currencies` in `CreateGroupModal`. It never affects existing groups or ledgers.
- **Detection at signup (frontend, `web/src/lib/detectCurrency.ts`):** time zone country first (`Intl` time zone → country via `timezoneCountry.generated.ts`, built from CLDR BCP 47 zone keys by `web/scripts/gen-timezone-country.mjs`, including legacy aliases like `Asia/Calcutta`), then `navigator.languages` regions, then `USD`. Sent as `default_currency` on register and as `?currency=` on `GET /api/v1/auth/google/start`.
- **Server fallback:** when register omits `default_currency` (API clients), or a new Google account has no `currency` in its state cookie, `domain.InferCurrencyFromAcceptLanguage` uses the first `Accept-Language` tag with a known region, else `USD`.

### Bounds & Exact Parsing
- **Upper cap:** `domain.MaxAmountMinor = 1_000_000_000_000_000` (1 quadrillion minor units) prevents `int64` overflow during ledger accumulation while supporting large 0-decimal totals (e.g., VND).
- **Go (`ParseAmountToMinor` / `ParseNonNegativeAmountToMinor`):** Strict digit-by-digit integer parsing with overflow checks. Rejects negative numbers, explicit `+`, multiple decimal points, lone `"."`, fractional digits or decimal points on 0-decimal currencies (`"50000.5"` or `"100."` VND/JPY → `ErrTooManyDecimals`), or >2 decimals on 2-decimal currencies. For decimal currencies (`Decimals > 0`), a trailing decimal point with a whole part (e.g. `"3212."`, `"100."`, `"0."`) is accepted and treated as `.00`.
- **TypeScript (`parseToMinor`):** Uses `BigInt` scaling (`wholeBig * 10n**decimals + fracBig`) capped at `Number.MAX_SAFE_INTEGER`. Matches Go's strict rejection rules while allowing a single leading currency symbol and standard 3-digit thousand-grouped commas (`1,234.50`).
- **Receipt extraction & reconciliation (`internal/receipt/`):** Multimodal extraction returns plain decimal strings in a single receipt currency (leaving `currency: ""` when only an ambiguous bare `$` appears, folding indented POS modifiers/upcharges into their parent line item, and using extended line totals for multi-quantity lines). `ValidateAndReconcile` populates `detected_currency` only when a supported ISO 4217 currency was explicitly extracted (falling back to the group/request currency with `MISSING_CURRENCY` or `UNSUPPORTED_CURRENCY` otherwise), cleans leading `+` upcharges and accounting-parenthesis discounts (`(5.00)`, `($5.00)`, `$(5.00)`) while still rejecting European decimal commas (`14,50`), derives `amount_minor` from `quantity * unit_price` only when `total_price` is blank and `quantity` parsed validly (never mutating a non-empty extracted total), emits an `INVALID_AMOUNT_FIELD` error when a valid total cannot be parsed or derived, and accepts an exact pre-tip printed total (`computed_total_minor - extracted_total_minor == tip_minor` when `tip_minor > 0`) without mutating either total.
- **Group `available_currencies` enforcement:** Every group maintains `default_currency` (always included in `available_currencies`). `internal/store/expenses.go` (`validateExpenseCurrencies`) enforces that `settle_currency` is in `group.available_currencies`; `paid_currency` must also be in `available_currencies` unless `fx_source == 'manual'` (allowing any valid ISO currency paid abroad and converted to a group settle currency).
- **Exact integer FX fields:** Expenses store both `(paid_currency, paid_amount_minor)` and `(settle_currency, settle_amount_minor)` plus optional `fx_rate_micros` (rate × `1_000_000`) and `fx_source` (`manual` | `auto`). All splits and balances operate exclusively on `(settle_currency, settle_amount_minor)`. When an itemized expense uses FX (`paid_currency != settle_currency`), updating items or extra charges recomputes `settle_amount_minor` via exact integer arithmetic from `paid_amount_minor` and `fx_rate_micros` (accounting for currency decimal-place differences without floating-point drift) and recompiles itemized splits directly against the updated `settle_amount_minor`. See [Currency Edits](#currency-edits) for changes to the currencies or rate.

### Currency Edits
- **Currencies become the same:** the settle amount becomes the paid amount unless one is sent (single and bulk). Exact shares that no longer sum are rejected with `400 SPLIT_SUM_MISMATCH`.
- **Either currency changes and they still differ:** `PATCH /api/v1/expenses/{id}` needs `settle_amount_minor` or `fx_rate_micros`; itemized expenses need `fx_rate_micros`, since their amounts come from the items. Otherwise it returns `400 VALIDATION_ERROR`. Bulk edits carry neither, so they are always rejected.
- **Rate:** a sent `settle_amount_minor` wins. Otherwise a new `fx_rate_micros` reconverts the settle amount from the paid amount, even when neither currency changed. Changing only `paid_amount_minor` reconverts with the stored rate, or returns `400 VALIDATION_ERROR` when none is stored. Changing the currencies without a rate clears the stored one, because it belonged to the old pair. A rate that converts to zero or past the cap returns `400 INVALID_AMOUNT`.

## Split Engine (`internal/split/split.go`, `internal/split/itemized.go`)

Standard modes use unified entrypoint `ComputeSplits(totalMinor, splitType, memberIDs, inputs)`; itemized expenses use always-live `CompileItemized(input)` (mirrored cent-for-cent by `compileItemized` in [`web/src/lib/itemized.ts`](../web/src/lib/itemized.ts) using exact `BigInt` math). Every split mode guarantees `SUM(share_minor) == settle_amount_minor` with deterministic ordering by `member_id ASC`.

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
4. **Itemized (`split_type = 'itemized'` — `CompileItemized`):**
   - **Always-live compilation (no pending/finalized state machine):** Every itemized expense compiles directly into canonical `expense_splits` upon creation and recompiles in place on every item, claim, payer, or extra-charge mutation (including `PATCH /api/v1/expenses/{id}` payer updates). There is no `pending`/`finalized` lifecycle, no ledger exclusion, and no equal extra-charge mode.
   - **Item & quantity bounds and sparse compilation:** Item counts are capped at `MaxItemsPerExpense = 200` and discrete integer quantities at `MaxItemQuantity = 999` (`1 <= quantity <= 999`) in both Go (`internal/split/itemized.go`) and TypeScript (`web/src/lib/itemized.ts`). Valid `$0.00` complimentary lines are allowed as long as the overall expense total is strictly positive. Unclaimed amounts are computed sparsely from the set of claimed unit indices in $O(\text{claimedUnits})$ without iterating across unclaimed indices.
   - **Discrete unit claims & stable unit rounding:** Each item's `amount_minor` is partitioned across discrete units `1..quantity` (units `1..rem` receive `base + 1`, remaining units receive `base`). Claimants on unit `u` (`expense_item_claims`) split `unitMinor` with **stable non-payer rounding**: every non-payer claimant ALWAYS receives `floor(unitMinor / n)`, and `paid_by_member_id` absorbs all `0..(n-1)` remainder cents regardless of whether the payer co-claimed that unit.
   - **Unclaimed units:** The ledger assigns units with zero claimants to `paid_by_member_id` until someone claims them, keeping $\sum_{m} \text{net}_C[m] = 0$. The expense Breakdown displays `unclaimed_with_extras_minor` on its own Unclaimed row and subtracts the same amount from the payer’s displayed share.
   - **Single-pass proportional net-total distribution & FX recompile:** Net total is `totalMinor = itemsSubtotal + tax_minor + tip_minor + fee_minor - discount_minor` (must be `> 0`; discounts exceeding gross total or reducing total to `<= 0` fail with `INVALID_DISCOUNT`). Each non-payer member's share is computed in a single pass as `floor((totalMinor * memberItems) / itemsSubtotal)` (and identically against `settle_amount_minor` when an FX conversion applies) using exact 128-bit `math/bits.Mul64`/`bits.Div64` in Go and `BigInt` in TypeScript. `paid_by_member_id` absorbs all remaining cents (unclaimed units + proportional extras + all unit and net-total rounding cents), so another member claiming an unclaimed item or a unit **never** shifts another non-payer's share by ±1¢.

## Double-Entry Ledger & Conservation (`internal/split/ledger.go`)

`ComputeGroupBalances(members, expenses, settlements)` is recomputed on every read and is the only answer to who owes whom. It evaluates each `settle_currency` independently (currencies are never auto-blended):

- Ignores soft-deleted expenses (`deleted_at != nil`) and voided settlements (`voided_at != nil`). Live itemized expenses participate immediately in balances, `total_spend_by_currency`, cross-group balance search, and `GET /api/v1/groups/{id}/digest`.
- For each active expense:
  - `net[payer] += settle_amount_minor`
  - For each split `(member, share)`: `net[member] -= share`
- For each active settlement `(from -> to, amount)`:
  - `net[from] += amount`, `net[to] -= amount` (`expense_id` is ignored)
- **Conservation invariant:** For every currency `C`:
  $$\sum_{m \in \text{group}} \text{net}_C[m] = 0$$
  where $\text{net}_C[m] = \text{paid}_C(m) - \text{owed\_shares}_C(m) + \text{settlements\_sent}_C(m) - \text{settlements\_received}_C(m)$. Positive = owed money (creditor); negative = owes money (debtor).

### Suggested Transfers
`Transfers` greedily simplifies `net_by_member`: repeatedly match the largest debtor (`net < 0`) with the largest creditor (`net > 0`) for `min(|debt|, credit)`, breaking ties by lexicographically smallest `member_id`. It produces at most `N - 1` transfers (not always the fewest possible), and someone may be asked to pay a person they never shared an expense with.

## Historical FX Cache & Unified Default-Currency Summary (`internal/fx/`, `internal/api/balances.go`)

Canonical per-currency minor-unit ledgers (`currencies[]`) and settlements are **never** altered by FX conversion — all settlements execute strictly in each debt's original `settle_currency`. Alongside `currencies[]`, `GET /api/v1/groups/{id}/balances` (and `GET /api/v1/groups/{id}/digest`) returns an additive `unified_summary` converted into `group.default_currency`:

- **Providers & Persistent SQLite Cache (`fx_rates` table, `002_fx_rates.sql`):**
  - Primary provider: jsDelivr `@fawazahmed0/currency-api@{date}/v1/currencies/{base}.json` (covers every supported currency, including `VND` and `TWD`), with automatic fallback to the Cloudflare Pages mirror (`{date}.currency-api.pages.dev`) and Frankfurter/ECB (`api.frankfurter.app`, historical data back to 1999 for 13 ECB currencies).
  - Rates are fetched using `group.default_currency` as base so multiple foreign currencies on the same date share a single HTTP request, stored as exact decimal strings (`rate_decimal`) preserving >=12 significant digits (avoiding micro-unit precision loss on `VND`/`IDR`), and persisted in both `(base, quote)` and `(quote, base)` directions in SQLite.
  - All outbound HTTP fetches run strictly outside SQLite transactions with singleflight deduplication, strict per-attempt (`1.5s`), per-fetch (`4s`), and batch (`4.5s`) timeouts, 1 MiB body caps, same-host HTTPS redirect enforcement, and graceful offline fallback to the nearest cached date in SQLite (`is_stale: true`) or `missing_currencies` without ever failing the balances endpoint.
- **Zero Ghost FX Balances & Historical Weighting (`split.ComputeCurrencyDateWeights`):**
  - Any currency where all members have `net == 0` (fully settled) is skipped completely (zero FX lookup, zero ghost converted balance).
  - For each remaining foreign currency `C != default_currency`, all active expenses are weighted by `settle_amount_minor` per `expense_date` (falling back to settlement dates when there are no active expenses) to compute an exact `*big.Rat` weighted historical rate $R_C = \frac{\sum w_j r_j}{\sum w_j}$.
- **Exact Scaling & Zero-Sum Conservation (`internal/fx/math.go`):**
  - Exact rational conversion handles 0-decimal vs 2-decimal pairs without float drift: $\text{minor}_{\text{to}} = \text{minor}_{\text{from}} \cdot R_C \cdot 10^{(d_{\text{to}} - d_{\text{from}})}$.
  - Per-currency converted member balances are allocated using **Hamilton largest-remainder zero-sum rounding** (`ConvertMinorZeroSum`), guaranteeing $\sum_m \text{unified.net\_minor}[m] = 0$ across the group whenever all currencies convert, never flipping signs, and setting `has_nonzero_balance: true` if a member has any non-zero net in any currency (even when a tiny foreign debt rounds to `0` in `default_currency`).

## Payments

Implemented transactionally in [`internal/store/settlements.go`](../internal/store/settlements.go). A settlement is a payment: from, to, amount, currency, and an optional `expense_id` naming the expense it was for. Every active payment counts in full in the ledger, tagged or not.

`CreateSettlement` checks one of two limits against live data inside the transaction. When the limit is `<= 0` it returns `409 ALREADY_SETTLED`; above it, `409 OVERPAYMENT` with `{max_allowed_minor, requested_minor}`.

| Payment | Limit |
| :--- | :--- |
| For one expense (`expense_id` set) | The sender's `share_minor - paid_minor`. Their overall net does not matter, so they can pay for a dinner early even if the group owes them. Recipient and currency come from the expense; amount defaults to the limit. |
| General settle-up | `min(-net[from], net[to])`, so it can never flip either side's balance. |

### `paid_minor`
Each split's `paid_minor` is summed on read (`loadSplitsForExpenses`) from active settlements with that `expense_id`, sent by that member **to the current payer in the current `settle_currency`**. It is never stored. It only answers "did they pay for this one?": general settle-ups do not change it, so `paid_minor = 0` does not mean the member owes anything.

The shared expense page (`GET /api/v1/shared/{token}`) returns two figures to any viewer who is a member, even without a split on the expense:
- `viewer_net_minor`: their net in the expense's settle currency, positive when the group owes them.
- `viewer_payable_minor`: how much to suggest they pay the payer, `max(0, min(share_minor - paid_minor, -net[viewer], net[payer]))`. The suggestion is stricter than the limit above so it never leaves the viewer in credit or the payer in debt.

### Changing an Expense After a Payment
Edits and deletes are never blocked by payments. The payment stays in the ledger and balances follow the new shares:
- **Share lowered below what was paid, or expense deleted:** the excess counts in the sender's favour overall.
- **Payer or settle currency changed:** the old payment still counts between the two people involved, in its own currency, but no longer counts toward `paid_minor`. Changing back restores it.
- **Bulk currency changes** keep stored `*_minor` integers, so they are rejected with `409 CURRENCY_PRECISION_MISMATCH` when a kept amount's currency would change decimal places (`JPY` → `USD`/`KWD`); `JPY` → `KRW` is allowed. Removing FX is also allowed, because the settle amount becomes the paid amount.
- **Payment voided (`VoidSettlement`):** sets `voided_at`; balances and `paid_minor` stop counting it, with nothing else to reverse. A second void returns `409 ALREADY_VOIDED`.

## Placeholder Seat Claiming & Late-Joiner Backfill

Implemented in [`internal/store/invites.go`](../internal/store/invites.go), [`internal/store/groups.go`](../internal/store/groups.go), and [`internal/split/split.go`](../internal/split/split.go) (`BackfillEqualExpense`):
- **Seat claiming (`JoinGroupClaimSeat`):** Atomically executes `UPDATE group_members SET user_id = ?, claimed_at = ? WHERE id = ? AND group_id = ? AND user_id IS NULL`. Because all expenses, splits, and settlements reference `group_members.id`, claiming inherits the full ledger history instantly with zero ledger rewrites. Rejects race losses with `409 SEAT_ALREADY_CLAIMED`.
- **Joining as new member or adding a placeholder member + optional backfill (`JoinGroupAsNewMember`, `AddPlaceholderMemberWithBackfill`):**
  - Inserts a new `group_members` row (`role = 'member'`; claimed with `user_id` when joining via invite, or unclaimed placeholder when added via `POST /api/v1/groups/{id}/members`).
  - If `add_to_historical_equal_expenses` (or `backfill_historical`) is `true`, recalculates splits in the same transaction for every eligible historical expense in the group:
    - `deleted_at IS NULL`
    - `split_type == 'equal'` (**itemized**, exact, and percentage expenses are **never** altered by backfill)
    - `split_scope == 'all_group'` (expenses with `selected_members` are **never** altered)
    - **No active payment made for that expense** (`settlements.expense_id`). A late joiner is never added to an expense someone has paid toward until that payment is voided. General settle-ups do not exclude an expense, so backfilling can reopen balances in a group that had settled up.
  - Upserts recalculated equal splits across `existing_participants ∪ {new_member}` using canonical `ComputeEqual`.

## Transactional Expense Audit Trail (`internal/store/audit.go`)

- **Atomic same-transaction logging & tamper evidence:** Every expense mutation (`CreateExpense`, `CreateItemizedExpense`, `CreateReceiptFirstExpense`, `PatchExpense`, `UpdateExpense`, `UpdateItemizedExpense`, item and claim writes, `BulkUpdateExpenses`, `SoftDeleteExpense`, `BulkSoftDeleteExpenses`, `RestoreExpense`), payment made for an expense or its undo (`CreateSettlement`, `VoidSettlement`), and historical equal-expense backfill (`JoinGroupAsNewMember`, `AddPlaceholderMemberWithBackfill`) inserts `expense_audit_events` rows inside the **same SQLite transaction** as the underlying mutation. Rows form a per-expense SHA-256 hash chain (`prev_hash` → `event_hash`, verified via `VerifyExpenseAuditChain`) protected by the `BEFORE UPDATE` immutability trigger `trg_expense_audit_events_no_update` (permitting only FK `ON DELETE SET NULL` updates to `actor_user_id`/`actor_member_id`).
- **Complete diffs & zero events on rollback/no-op:** Expense update diffs capture title, date, paid/settle amounts, FX metadata (`fx_source`, `fx_rate_micros`), payer, split type/scope, and per-member share + input-value (`InputValueMinor`) changes. Failed or rejected mutations (e.g., `409 OVERPAYMENT`, `409 ALREADY_SETTLED`, `409 ALREADY_VOIDED`, validation failure) roll back cleanly with zero persisted audit rows; no-op edits with no field, FX, or split diff also emit no audit event.
- **Payments in the history:** `split_settled` and `settlement_voided` are written only for payments with an `expense_id`, with the amount and the before/after total paid toward the expense (`split_settled_before_minor`, `split_settled_after_minor`; the names predate `paid_minor`). Voiding a payment that no longer counts toward the split (the payer or settle currency changed since) leaves out those totals and `split_share_minor`. `is_fully_settled` is omitted when the share is only partly paid. General settle-ups write no per-expense events. Rows written before migration 008 also carry `settlement_mode` and `settlement_total_minor`.
