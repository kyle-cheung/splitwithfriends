export const QUANTITY_SCALE = 1000;

const QUANTITY_SCALE_BIG = BigInt(QUANTITY_SCALE);
const MAX_SAFE_BIG = BigInt(Number.MAX_SAFE_INTEGER);

export type ExtraChargeMode = 'proportional' | 'equal';

export interface ItemAllocationCalcInput {
  id: string;
  quantity_milli: number;
  member_ids: string[];
}

export interface ItemCalcInput {
  id: string;
  quantity_milli: number;
  amount_minor: number;
  allocations: ItemAllocationCalcInput[];
}

export interface ItemizedCalcInput {
  items: ItemCalcInput[];
  tax_minor: number;
  tip_minor: number;
  fee_minor: number;
  discount_minor: number;
  extra_charge_mode: ExtraChargeMode;
}

export interface ItemizedMemberShareCalc {
  member_id: string;
  subtotal_minor: number;
  tax_minor: number;
  tip_minor: number;
  fee_minor: number;
  discount_minor: number;
  total_minor: number;
}

export interface ItemAllocationSummaryCalc {
  item_id: string;
  quantity_milli: number;
  allocated_quantity_milli: number;
  remaining_quantity_milli: number;
  allocated_amount_minor: number;
  unallocated_amount_minor: number;
  allocation_amounts: Record<string, number>;
}

export interface ItemizedCalcResult {
  items_subtotal_minor: number;
  allocated_subtotal_minor: number;
  unallocated_subtotal_minor: number;
  tax_minor: number;
  tip_minor: number;
  fee_minor: number;
  discount_minor: number;
  total_minor: number;
  unallocated_total_minor: number;
  total_items: number;
  unallocated_items: number;
  is_complete: boolean;
  item_summaries: Record<string, ItemAllocationSummaryCalc>;
  member_shares: ItemizedMemberShareCalc[];
}

/**
 * Format milli-unit quantities (1000 = 1 unit) cleanly without trailing zeros.
 * Examples: 1000 -> "1", 4000 -> "4", 1500 -> "1.5", 250 -> "0.25", 333 -> "0.333".
 */
export function formatQuantityMilli(qtyMilli: number): string {
  const safe = Number.isFinite(qtyMilli) ? Math.trunc(qtyMilli) : 0;
  const sign = safe < 0 ? '-' : '';
  const absBig = BigInt(Math.abs(safe));
  const whole = absBig / QUANTITY_SCALE_BIG;
  const rem = Number(absBig % QUANTITY_SCALE_BIG);
  if (rem === 0) {
    return `${sign}${whole.toString()}`;
  }
  const frac = String(rem).padStart(3, '0').replace(/0+$/, '');
  return `${sign}${whole.toString()}.${frac}`;
}

/**
 * Strictly parse a positive integer or decimal quantity string (up to 3 fractional digits)
 * into integer milli-units using exact BigInt arithmetic.
 * Returns null if the input is empty, non-positive, or invalid.
 */
export function parseQuantityToMilli(input: string): number | null {
  const s = input.trim();
  if (!s) return null;

  if (s.startsWith('-') || s.startsWith('+')) {
    return null;
  }

  const firstDot = s.indexOf('.');
  let wholePart = s;
  let fracPart = '';

  if (firstDot !== -1) {
    if (s.indexOf('.', firstDot + 1) !== -1) {
      return null;
    }
    wholePart = s.slice(0, firstDot);
    fracPart = s.slice(firstDot + 1);
    if (fracPart.length > 3) {
      return null;
    }
    if (fracPart.length > 0 && !/^\d+$/.test(fracPart)) {
      return null;
    }
  }

  if (wholePart === '' && fracPart === '') {
    return null;
  }
  if (wholePart !== '' && !/^\d+$/.test(wholePart)) {
    return null;
  }

  const wholeBig = wholePart ? BigInt(wholePart) : 0n;
  const fracBig = BigInt(fracPart.padEnd(3, '0'));
  const milliBig = wholeBig * QUANTITY_SCALE_BIG + fracBig;

  if (milliBig <= 0n || milliBig > MAX_SAFE_BIG) {
    return null;
  }

  return Number(milliBig);
}

/**
 * Lexicographical code-unit comparator matching Go's `<` and `sort.Strings`
 * (deterministic, locale-independent).
 */
function compareStrings(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

function toNonNegBigInt(value: number): bigint {
  if (!Number.isFinite(value)) return 0n;
  const truncated = Math.trunc(value);
  return truncated > 0 ? BigInt(truncated) : 0n;
}

/**
 * Deterministically partition `totalMinor` (>= 0) across buckets proportional to
 * non-negative `weights` summing to `totalWeight` (> 0) using exact BigInt arithmetic
 * and the Hamilton largest-remainder method with caller-provided deterministic tie-breaking.
 * Mirrors `distributeHamilton` in `internal/split/itemized.go`.
 */
function distributeHamilton(
  totalMinor: bigint,
  weights: bigint[],
  totalWeight: bigint,
  compareTie: (i: number, j: number) => number,
): bigint[] {
  const n = weights.length;
  const floors: bigint[] = new Array<bigint>(n).fill(0n);
  if (n === 0 || totalMinor <= 0n || totalWeight <= 0n) {
    return floors;
  }

  const rems: bigint[] = new Array<bigint>(n).fill(0n);
  let distributed = 0n;

  for (let i = 0; i < n; i++) {
    const w = weights[i];
    if (w <= 0n) {
      continue;
    }
    const numer = totalMinor * w;
    const quo = numer / totalWeight;
    const rem = numer % totalWeight;
    floors[i] = quo;
    rems[i] = rem;
    distributed += quo;
  }

  const leftover = totalMinor - distributed;
  if (leftover <= 0n) {
    return floors;
  }

  const order: number[] = Array.from({ length: n }, (_, idx) => idx);
  order.sort((ia, ib) => {
    if (rems[ia] !== rems[ib]) {
      return rems[ia] > rems[ib] ? -1 : 1;
    }
    return compareTie(ia, ib);
  });

  const leftoverCount = Number(leftover);
  for (let i = 0; i < leftoverCount && i < n; i++) {
    floors[order[i]] += 1n;
  }

  return floors;
}

function buildMemberWeights(
  activeMembers: string[],
  subtotals: Map<string, bigint>,
  mode: ExtraChargeMode,
  allocatedSubtotal: bigint,
): { weights: bigint[]; totalWeight: bigint } {
  const n = activeMembers.length;
  if (mode === 'proportional' && allocatedSubtotal > 0n) {
    const weights = activeMembers.map((id) => subtotals.get(id) ?? 0n);
    return { weights, totalWeight: allocatedSubtotal };
  }
  const weights = new Array<bigint>(n).fill(1n);
  return { weights, totalWeight: BigInt(n) };
}

interface ValidatedAlloc {
  key: string;
  id: string;
  pos: number;
  qtyMilli: bigint;
  memberIDs: string[];
}

/**
 * Deterministic BigInt mirror of `ComputeItemized` in `internal/split/itemized.go`.
 * Computes per-item allocation summaries, per-member subtotals, and exact
 * tax/tip/fee/discount distributions with zero floating-point arithmetic.
 */
export function computeItemizedShares(input: ItemizedCalcInput): ItemizedCalcResult {
  const mode: ExtraChargeMode =
    input.extra_charge_mode === 'equal' ? 'equal' : 'proportional';
  const taxMinor = toNonNegBigInt(input.tax_minor);
  const tipMinor = toNonNegBigInt(input.tip_minor);
  const feeMinor = toNonNegBigInt(input.fee_minor);
  const discountMinor = toNonNegBigInt(input.discount_minor);

  const itemSummaries: Record<string, ItemAllocationSummaryCalc> = {};
  const memberSubtotals = new Map<string, bigint>();

  let itemsSubtotal = 0n;
  let allocatedSubtotal = 0n;
  let unallocatedSubtotal = 0n;
  let unallocatedItems = 0;
  let hasInvalidItem = false;

  for (let itemIdx = 0; itemIdx < input.items.length; itemIdx++) {
    const item = input.items[itemIdx];
    const itemKey = item.id || `item_${itemIdx}`;
    const itemQty = toNonNegBigInt(item.quantity_milli);
    const itemAmt = toNonNegBigInt(item.amount_minor);
    itemsSubtotal += itemAmt;

    const allocs: ValidatedAlloc[] = [];
    let allocatedQty = 0n;

    for (let allocIdx = 0; allocIdx < item.allocations.length; allocIdx++) {
      const alloc = item.allocations[allocIdx];
      const qtyMilli = toNonNegBigInt(alloc.quantity_milli);
      const uniqueMembers = Array.from(
        new Set(alloc.member_ids.filter((id) => id.trim() !== '')),
      ).sort(compareStrings);

      if (qtyMilli <= 0n || uniqueMembers.length === 0) {
        continue;
      }

      allocatedQty += qtyMilli;
      const allocKey = alloc.id || `${itemKey}_alloc_${allocIdx}`;
      allocs.push({
        key: allocKey,
        id: alloc.id,
        pos: allocIdx,
        qtyMilli,
        memberIDs: uniqueMembers,
      });
    }

    if (itemQty <= 0n) {
      hasInvalidItem = true;
      unallocatedItems++;
      unallocatedSubtotal += itemAmt;
      itemSummaries[itemKey] = {
        item_id: itemKey,
        quantity_milli: 0,
        allocated_quantity_milli: Number(allocatedQty),
        remaining_quantity_milli: Number(-allocatedQty),
        allocated_amount_minor: 0,
        unallocated_amount_minor: Number(itemAmt),
        allocation_amounts: {},
      };
      continue;
    }

    const remainingQty = itemQty - allocatedQty;
    if (remainingQty > 0n) {
      unallocatedItems++;
    } else if (remainingQty < 0n) {
      hasInvalidItem = true;
    }

    const unallocWeight = remainingQty > 0n ? remainingQty : 0n;
    const totalWeight = allocatedQty + unallocWeight;

    // Partition itemAmt across [alloc_0..alloc_{k-1}, unallocated_bucket]
    // proportionally to quantity_milli / itemQty (or allocatedQty if over-allocated in draft).
    const unallocBucketIdx = allocs.length;
    const weights: bigint[] = new Array<bigint>(allocs.length + 1);
    for (let i = 0; i < allocs.length; i++) {
      weights[i] = allocs[i].qtyMilli;
    }
    weights[unallocBucketIdx] = unallocWeight;

    const bucketAmounts = distributeHamilton(itemAmt, weights, totalWeight, (i, j) => {
      const iUnalloc = i === unallocBucketIdx;
      const jUnalloc = j === unallocBucketIdx;
      if (iUnalloc !== jUnalloc) {
        return iUnalloc ? 1 : -1; // allocations always win tie-breaks over unallocated bucket
      }
      if (iUnalloc) {
        return 0;
      }
      const idCmp = compareStrings(allocs[i].id, allocs[j].id);
      if (idCmp !== 0) {
        return idCmp;
      }
      return allocs[i].pos - allocs[j].pos;
    });

    const allocAmounts: Record<string, number> = {};
    let itemAllocatedAmount = 0n;
    for (let i = 0; i < allocs.length; i++) {
      const a = allocs[i];
      const amt = bucketAmounts[i];
      allocAmounts[a.key] = Number(amt);
      itemAllocatedAmount += amt;

      // Split amt equally across sorted a.memberIDs (canonical ComputeEqual remainder rule).
      const n = BigInt(a.memberIDs.length);
      const base = amt / n;
      const rem = amt % n;
      for (let mIdx = 0; mIdx < a.memberIDs.length; mIdx++) {
        const memberID = a.memberIDs[mIdx];
        const share = BigInt(mIdx) < rem ? base + 1n : base;
        memberSubtotals.set(memberID, (memberSubtotals.get(memberID) ?? 0n) + share);
      }
    }

    const itemUnallocAmount = bucketAmounts[unallocBucketIdx];
    allocatedSubtotal += itemAllocatedAmount;
    unallocatedSubtotal += itemUnallocAmount;

    itemSummaries[itemKey] = {
      item_id: itemKey,
      quantity_milli: Number(itemQty),
      allocated_quantity_milli: Number(allocatedQty),
      remaining_quantity_milli: Number(remainingQty),
      allocated_amount_minor: Number(itemAllocatedAmount),
      unallocated_amount_minor: Number(itemUnallocAmount),
      allocation_amounts: allocAmounts,
    };
  }

  const grossTotal = itemsSubtotal + taxMinor + tipMinor + feeMinor;
  const computedTotal = grossTotal - discountMinor;

  const activeMembers = Array.from(memberSubtotals.keys()).sort(compareStrings);
  const isComplete =
    input.items.length > 0 && unallocatedItems === 0 && !hasInvalidItem;

  let taxDist: bigint[] = [];
  let tipDist: bigint[] = [];
  let feeDist: bigint[] = [];
  let discountDist: bigint[] = [];

  if (activeMembers.length > 0) {
    if (isComplete) {
      const { weights, totalWeight } = buildMemberWeights(
        activeMembers,
        memberSubtotals,
        mode,
        allocatedSubtotal,
      );
      const tieBreak = (i: number, j: number) =>
        compareStrings(activeMembers[i], activeMembers[j]);
      taxDist = distributeHamilton(taxMinor, weights, totalWeight, tieBreak);
      tipDist = distributeHamilton(tipMinor, weights, totalWeight, tieBreak);
      feeDist = distributeHamilton(feeMinor, weights, totalWeight, tieBreak);
      discountDist = distributeHamilton(discountMinor, weights, totalWeight, tieBreak);
    } else if (mode === 'proportional' && itemsSubtotal > 0n) {
      // Include an implicit unallocated bucket weighted by unallocatedSubtotal so early
      // claimers see realistic proportional tax/tip instead of 100% of table extras.
      const n = activeMembers.length;
      const weights: bigint[] = new Array<bigint>(n + 1);
      for (let i = 0; i < n; i++) {
        weights[i] = memberSubtotals.get(activeMembers[i]) ?? 0n;
      }
      weights[n] = unallocatedSubtotal;
      const tieBreak = (i: number, j: number): number => {
        const iUnalloc = i === n;
        const jUnalloc = j === n;
        if (iUnalloc !== jUnalloc) {
          return iUnalloc ? 1 : -1; // members beat unallocated on tie
        }
        if (iUnalloc) {
          return 0;
        }
        return compareStrings(activeMembers[i], activeMembers[j]);
      };
      taxDist = distributeHamilton(taxMinor, weights, itemsSubtotal, tieBreak);
      tipDist = distributeHamilton(tipMinor, weights, itemsSubtotal, tieBreak);
      feeDist = distributeHamilton(feeMinor, weights, itemsSubtotal, tieBreak);
      discountDist = distributeHamilton(discountMinor, weights, itemsSubtotal, tieBreak);
    } else {
      // Equal mode (or all-$0 items with non-zero extras): split equally across current active claimants.
      const n = activeMembers.length;
      const weights = new Array<bigint>(n).fill(1n);
      const totalWeight = BigInt(n);
      const tieBreak = (i: number, j: number) =>
        compareStrings(activeMembers[i], activeMembers[j]);
      taxDist = distributeHamilton(taxMinor, weights, totalWeight, tieBreak);
      tipDist = distributeHamilton(tipMinor, weights, totalWeight, tieBreak);
      feeDist = distributeHamilton(feeMinor, weights, totalWeight, tieBreak);
      discountDist = distributeHamilton(discountMinor, weights, totalWeight, tieBreak);
    }
  }

  let sumMemberTotals = 0n;
  const memberShares: ItemizedMemberShareCalc[] = activeMembers.map((memberID, i) => {
    const sub = memberSubtotals.get(memberID) ?? 0n;
    const tax = taxDist[i] ?? 0n;
    const tip = tipDist[i] ?? 0n;
    const fee = feeDist[i] ?? 0n;
    const disc = discountDist[i] ?? 0n;
    const total = sub + tax + tip + fee - disc;
    sumMemberTotals += total;
    return {
      member_id: memberID,
      subtotal_minor: Number(sub),
      tax_minor: Number(tax),
      tip_minor: Number(tip),
      fee_minor: Number(fee),
      discount_minor: Number(disc),
      total_minor: Number(total),
    };
  });

  const unallocatedTotalMinor = isComplete ? 0n : computedTotal - sumMemberTotals;

  return {
    items_subtotal_minor: Number(itemsSubtotal),
    allocated_subtotal_minor: Number(allocatedSubtotal),
    unallocated_subtotal_minor: Number(unallocatedSubtotal),
    tax_minor: Number(taxMinor),
    tip_minor: Number(tipMinor),
    fee_minor: Number(feeMinor),
    discount_minor: Number(discountMinor),
    total_minor: Number(computedTotal),
    unallocated_total_minor: Number(unallocatedTotalMinor),
    total_items: input.items.length,
    unallocated_items: unallocatedItems,
    is_complete: isComplete,
    item_summaries: itemSummaries,
    member_shares: memberShares,
  };
}
