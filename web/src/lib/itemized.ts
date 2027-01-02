import type {
  ExpenseItem,
  ExpenseItemClaim,
  ExpenseSplit,
  GroupMember,
  ItemizedMemberBreakdown,
  ItemizedSummary,
} from './types';

export const MAX_ITEM_QUANTITY = 999;
export const MAX_ITEMS_PER_EXPENSE = 200;

export interface CompileItemInput {
  id?: string;
  quantity: number;
  amount_minor: number;
  claims?: ExpenseItemClaim[];
  unit_claimants?: Map<number, string[]> | Record<number, string[]>;
}

export interface CompileItemizedInput {
  expense_id?: string;
  paid_by_member_id: string;
  items: CompileItemInput[];
  tax_minor?: number;
  tip_minor?: number;
  fee_minor?: number;
  discount_minor?: number;
  settle_amount_minor?: number;
}

/**
 * Lexicographical code-unit comparator matching Go's `sort.Strings`
 * (deterministic, locale-independent).
 */
function compareStrings(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

function normalizeQuantity(quantity: number): number {
  if (!Number.isFinite(quantity)) return 1;
  const truncated = Math.trunc(quantity);
  return truncated >= 1 ? truncated : 1;
}

function toNonNegBigInt(value: number | undefined): bigint {
  if (value === undefined || !Number.isFinite(value)) return 0n;
  const truncated = Math.trunc(value);
  return truncated > 0 ? BigInt(truncated) : 0n;
}

/**
 * Exact BigInt `floor((a * b) / denom)` matching `floorMulDiv64` in `internal/split/itemized.go`.
 * Overflow-safe up to `domain.MaxAmountMinor` (`1_000_000_000_000_000`).
 */
function floorMulDiv(a: bigint, b: bigint, denom: bigint): bigint {
  if (a <= 0n || b <= 0n || denom <= 0n) return 0n;
  if (b === denom) return a;
  return (a * b) / denom;
}

function dedupeAndSortClaimants(raw: readonly string[] | undefined): string[] {
  if (!raw || raw.length === 0) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const id of raw) {
    const trimmed = id.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  out.sort(compareStrings);
  return out;
}

/**
 * Groups an item's discrete claims into `Map<unit_index (1..quantity), sorted unique member_ids>`.
 * Only units with at least one valid claim are included in the returned map.
 */
export function getUnitClaimants(
  item: Pick<ExpenseItem, 'quantity' | 'claims'>,
): Map<number, string[]> {
  const out = new Map<number, string[]>();
  const claims = item.claims;
  if (!claims || claims.length === 0) return out;

  const qty = normalizeQuantity(item.quantity);
  const byUnit = new Map<number, Set<string>>();

  for (const claim of claims) {
    const unit = Math.trunc(claim.unit_index);
    if (!Number.isFinite(claim.unit_index) || unit < 1 || unit > qty) continue;
    const memberId = claim.member_id.trim();
    if (!memberId) continue;

    let set = byUnit.get(unit);
    if (!set) {
      set = new Set<string>();
      byUnit.set(unit, set);
    }
    set.add(memberId);
  }

  for (const [unit, members] of byUnit.entries()) {
    out.set(unit, Array.from(members).sort(compareStrings));
  }
  return out;
}

/**
 * Returns how many distinct units (`0..item.quantity`) `memberId` has claimed on `item`.
 * Drives full circle (`count === quantity`) vs partial ring (`0 < count < quantity`) vs empty (`0`).
 */
export function getMemberUnitCount(
  item: Pick<ExpenseItem, 'quantity' | 'claims'>,
  memberId: string,
): number {
  const target = memberId.trim();
  const claims = item.claims;
  if (!target || !claims || claims.length === 0) return 0;

  const qty = normalizeQuantity(item.quantity);
  const units = new Set<number>();
  for (const claim of claims) {
    if (claim.member_id.trim() !== target) continue;
    const unit = Math.trunc(claim.unit_index);
    if (Number.isFinite(claim.unit_index) && unit >= 1 && unit <= qty) {
      units.add(unit);
    }
  }
  return units.size;
}

/**
 * Returns sorted unique member IDs that have claimed at least 1 unit of `item`.
 */
export function getItemClaimedMemberIds(
  item: Pick<ExpenseItem, 'quantity' | 'claims'>,
): string[] {
  const claims = item.claims;
  if (!claims || claims.length === 0) return [];

  const qty = normalizeQuantity(item.quantity);
  const seen = new Set<string>();
  for (const claim of claims) {
    const unit = Math.trunc(claim.unit_index);
    if (!Number.isFinite(claim.unit_index) || unit < 1 || unit > qty) continue;
    const memberId = claim.member_id.trim();
    if (memberId) {
      seen.add(memberId);
    }
  }
  return Array.from(seen).sort(compareStrings);
}

/**
 * Returns true if every non-empty ID in `memberIds` is assigned to every unit `1..item.quantity`.
 */
export function areAllMembersOnAllUnits(
  item: Pick<ExpenseItem, 'quantity' | 'claims'>,
  memberIds: readonly string[],
): boolean {
  const uniqueIds = dedupeAndSortClaimants(memberIds);
  if (uniqueIds.length === 0) return false;

  const qty = normalizeQuantity(item.quantity);
  for (const id of uniqueIds) {
    if (getMemberUnitCount(item, id) !== qty) {
      return false;
    }
  }
  return true;
}

/**
 * Smart increment target for tapping a member's circle on a multi-unit item (`qty >= 2`).
 * - First looks for the lowest 1-indexed unit (`1..quantity`) with ZERO claimants first (so tapping Alex claims #1,
 *   tapping Sam claims #2, never dumping 1 person onto all units).
 * - If every unit has at least one claimant, looks for the lowest 1-indexed unit (`1..quantity`)
 *   that `memberId` has NOT claimed yet.
 * - If `memberId` is already on all `1..quantity` units, returns `null` (signaling wrap back to 0 / clear).
 */
export function getNextWalkUnit(
  item: Pick<ExpenseItem, 'quantity' | 'claims'>,
  memberId: string,
): number | null {
  const target = memberId.trim();
  if (!target) return null;

  const qty = normalizeQuantity(item.quantity);
  const byUnit = getUnitClaimants(item);

  // Prefer the lowest completely unclaimed unit, regardless of who is asking.
  for (let unit = 1; unit <= qty; unit++) {
    if ((byUnit.get(unit)?.length ?? 0) === 0) return unit;
  }

  // Every unit has a claimant: take the lowest unit this member has not claimed yet.
  for (let unit = 1; unit <= qty; unit++) {
    if (!byUnit.get(unit)?.includes(target)) return unit;
  }

  return null;
}

/**
 * Returns the highest 1-indexed unit currently claimed by `memberId` on `item`,
 * or `null` if `memberId` has 0 units claimed. Used by the desktop hover-over `−` decrement chip
 * and large-quantity stepper.
 */
export function getLastClaimedUnit(
  item: Pick<ExpenseItem, 'quantity' | 'claims'>,
  memberId: string,
): number | null {
  const target = memberId.trim();
  if (!target) return null;

  let last: number | null = null;
  for (const [unit, claimants] of getUnitClaimants(item).entries()) {
    if (claimants.includes(target) && (last === null || unit > last)) {
      last = unit;
    }
  }
  return last;
}

/**
 * Returns true if every non-empty ID in `memberIds` is assigned to 1-indexed `unitIndex`.
 */
export function areAllMembersOnUnit(
  item: Pick<ExpenseItem, 'quantity' | 'claims'>,
  unitIndex: number,
  memberIds: readonly string[],
): boolean {
  const uniqueIds = dedupeAndSortClaimants(memberIds);
  if (uniqueIds.length === 0) return false;

  const qty = normalizeQuantity(item.quantity);
  const unit = Math.trunc(unitIndex);
  if (!Number.isFinite(unitIndex) || unit < 1 || unit > qty) return false;

  const claimants = new Set(getUnitClaimants(item).get(unit) ?? []);
  return uniqueIds.every((id) => claimants.has(id));
}

/**
 * When `members.length >= 4` and exactly `N - 1` members are assigned (with the single remaining
 * member completely excluded), returns that excluded `GroupMember` for compact `"All except Bob"`
 * rendering. Returns `null` otherwise.
 *
 * - If `unitIndex` is provided, checks that specific 1-indexed unit.
 * - If `unitIndex` is omitted, requires `N - 1` members on all `1..quantity` units and the
 *   excluded member on `0` units.
 */
export function getSingleExcludedMember(
  item: Pick<ExpenseItem, 'quantity' | 'claims'>,
  members: readonly GroupMember[],
  unitIndex?: number,
): GroupMember | null {
  if (members.length < 4) return null;

  if (unitIndex !== undefined) {
    const qty = normalizeQuantity(item.quantity);
    const unit = Math.trunc(unitIndex);
    if (!Number.isFinite(unitIndex) || unit < 1 || unit > qty) return null;

    const claimants = new Set(getUnitClaimants(item).get(unit) ?? []);
    let excluded: GroupMember | null = null;
    for (const member of members) {
      if (!claimants.has(member.id)) {
        if (excluded !== null) return null;
        excluded = member;
      }
    }
    return excluded;
  }

  const qty = normalizeQuantity(item.quantity);
  let excluded: GroupMember | null = null;
  for (const member of members) {
    const count = getMemberUnitCount(item, member.id);
    if (count === qty) continue;
    if (count === 0) {
      if (excluded !== null) return null;
      excluded = member;
    } else {
      // A member with a partial multi-unit claim is neither on all units nor excluded.
      return null;
    }
  }
  return excluded;
}

/**
 * Exact integer partition of `item.amount_minor` across discrete units `1..item.quantity`.
 * Units `1..rem` receive `base + 1`, remaining units receive `base`, conserving the total.
 */
export function getUnitAmounts(
  item: Pick<ExpenseItem, 'quantity' | 'amount_minor'>,
): number[] {
  const qty = normalizeQuantity(item.quantity);
  const amt = toNonNegBigInt(item.amount_minor);
  const qtyBig = BigInt(qty);
  const base = amt / qtyBig;
  const rem = amt % qtyBig;

  const amounts = new Array<number>(qty);
  for (let i = 0; i < qty; i++) {
    amounts[i] = Number(BigInt(i) < rem ? base + 1n : base);
  }
  return amounts;
}

/**
 * Formats a discrete receipt item quantity for compact display (e.g. `4×`).
 */
export function formatReceiptQuantity(quantity: number): string {
  return `${normalizeQuantity(quantity)}×`;
}

/**
 * Cent-for-cent BigInt mirror of `CompileItemized` in `internal/split/itemized.go`.
 *
 * Invariants:
 * - Zero floating-point arithmetic; overflow-safe up to `domain.MaxAmountMinor`.
 * - Unclaimed units default financially to `paid_by_member_id` (derived sparsely
 *   without iterating unclaimed unit indices).
 * - Settlement-stable rounding: every non-payer claimant always receives
 *   `floor(unitMinor / n)` on units and single-pass
 *   `floor(total * memberItems / itemsSubtotal)`, and `paid_by_member_id` absorbs
 *   all `0..(n-1)` rounding remainder cents regardless of whether the payer
 *   co-claimed that unit.
 * - `sum(members[i].total_minor) === total_minor` and
 *   `sum(splits[i].share_minor) === settle_total_minor` (when `paid_by_member_id` is non-empty).
 */
export function compileItemized(input: CompileItemizedInput): ItemizedSummary {
  const payerID = input.paid_by_member_id.trim();
  const expenseID = input.expense_id ?? '';
  const taxMinor = toNonNegBigInt(input.tax_minor);
  const tipMinor = toNonNegBigInt(input.tip_minor);
  const feeMinor = toNonNegBigInt(input.fee_minor);
  const discountMinor = toNonNegBigInt(input.discount_minor);
  const settleAmountMinor = toNonNegBigInt(input.settle_amount_minor);

  let itemsSubtotal = 0n;
  let unclaimedItemsMinor = 0n;
  const memberItems = new Map<string, bigint>();
  const activeMembers = new Set<string>();
  if (payerID !== '') {
    activeMembers.add(payerID);
  }

  for (const item of input.items) {
    const qty = normalizeQuantity(item.quantity);
    const qtyBig = BigInt(qty);
    const amtBig = toNonNegBigInt(item.amount_minor);
    itemsSubtotal += amtBig;

    const unitMap = new Map<number, readonly string[]>();
    if (item.unit_claimants !== undefined) {
      if (item.unit_claimants instanceof Map) {
        for (const [rawUnit, rawClaimants] of item.unit_claimants.entries()) {
          const u = Math.trunc(rawUnit);
          if (Number.isFinite(rawUnit) && u >= 1 && u <= qty) {
            unitMap.set(u, rawClaimants);
          }
        }
      } else {
        for (const key of Object.keys(item.unit_claimants)) {
          const parsed = Number(key);
          const u = Math.trunc(parsed);
          if (Number.isFinite(parsed) && u === parsed && u >= 1 && u <= qty) {
            unitMap.set(u, item.unit_claimants[u]);
          }
        }
      }
    } else {
      for (const [u, claimants] of getUnitClaimants(item).entries()) {
        unitMap.set(u, claimants);
      }
    }

    const base = amtBig / qtyBig;
    const rem = amtBig % qtyBig;

    // Process only claimed units sparsely and derive unclaimed amount in O(1)
    // from (amtBig - claimedItemMinor) when unclaimedUnits > 0.
    const unitIndices = Array.from(unitMap.keys()).sort((a, b) => a - b);
    let claimedUnits = 0;
    let claimedItemMinor = 0n;

    for (const u of unitIndices) {
      const claimants = dedupeAndSortClaimants(unitMap.get(u));
      if (claimants.length === 0) {
        continue;
      }

      const unitMinor = BigInt(u) <= rem ? base + 1n : base;
      claimedUnits += 1;
      claimedItemMinor += unitMinor;

      const n = BigInt(claimants.length);
      const uBase = unitMinor / n;
      const uRem = unitMinor % n;

      // Settlement-stable rounding: every non-payer claimant always receives
      // floor(unitMinor / n); the payer absorbs all 0..(n-1) remainder cents
      // regardless of whether the payer co-claimed this unit.
      for (const m of claimants) {
        activeMembers.add(m);
        memberItems.set(m, (memberItems.get(m) ?? 0n) + uBase);
      }
      if (uRem > 0n && payerID !== '') {
        memberItems.set(payerID, (memberItems.get(payerID) ?? 0n) + uRem);
      }
    }

    if (qty - claimedUnits > 0) {
      unclaimedItemsMinor += amtBig - claimedItemMinor;
    }
  }

  const grossTotal = itemsSubtotal + taxMinor + tipMinor + feeMinor;
  const totalMinor = grossTotal > discountMinor ? grossTotal - discountMinor : 0n;
  const targetTotal = settleAmountMinor > 0n ? settleAmountMinor : totalMinor;

  const sortedMembers = Array.from(activeMembers).sort(compareStrings);
  const paidShares = new Map<string, bigint>();
  const settleShares = new Map<string, bigint>();
  let sumNonPayerPaid = 0n;
  let sumNonPayerSettle = 0n;

  for (const m of sortedMembers) {
    if (m === payerID) continue;
    const sub = memberItems.get(m) ?? 0n;
    if (sub <= 0n || itemsSubtotal <= 0n) {
      paidShares.set(m, 0n);
      settleShares.set(m, 0n);
      continue;
    }
    const pShare = floorMulDiv(totalMinor, sub, itemsSubtotal);
    const sShare =
      targetTotal === totalMinor
        ? pShare
        : floorMulDiv(targetTotal, sub, itemsSubtotal);
    paidShares.set(m, pShare);
    settleShares.set(m, sShare);
    sumNonPayerPaid += pShare;
    sumNonPayerSettle += sShare;
  }

  // Payer absorbs all remaining cents (unclaimed items + proportional extras + rounding).
  if (payerID !== '') {
    paidShares.set(payerID, totalMinor - sumNonPayerPaid);
    settleShares.set(payerID, targetTotal - sumNonPayerSettle);
  }

  const breakdowns: ItemizedMemberBreakdown[] = [];
  const splits: ExpenseSplit[] = [];

  for (const m of sortedMembers) {
    const sub = memberItems.get(m) ?? 0n;
    const pShare = paidShares.get(m) ?? 0n;
    const sShare = settleShares.get(m) ?? 0n;
    const extras =
      m === payerID ? pShare - sub - unclaimedItemsMinor : pShare - sub;

    breakdowns.push({
      member_id: m,
      item_subtotal_minor: Number(sub),
      extras_minor: Number(extras),
      total_minor: Number(pShare),
      settle_minor: Number(sShare),
    });

    if (sShare > 0n) {
      splits.push({
        expense_id: expenseID,
        member_id: m,
        share_minor: Number(sShare),
        paid_minor: 0,
      });
    }
  }

  const unclaimedWithExtras =
    unclaimedItemsMinor > 0n && itemsSubtotal > 0n
      ? floorMulDiv(totalMinor, unclaimedItemsMinor, itemsSubtotal)
      : 0n;

  const extrasNet = taxMinor + tipMinor + feeMinor - discountMinor;

  return {
    items_subtotal_minor: Number(itemsSubtotal),
    unclaimed_minor: Number(unclaimedItemsMinor),
    unclaimed_with_extras_minor: Number(unclaimedWithExtras),
    tax_minor: Number(taxMinor),
    tip_minor: Number(tipMinor),
    fee_minor: Number(feeMinor),
    discount_minor: Number(discountMinor),
    extras_net_minor: Number(extrasNet),
    total_minor: Number(totalMinor),
    settle_total_minor: Number(targetTotal),
    members: breakdowns,
    splits,
  };
}
