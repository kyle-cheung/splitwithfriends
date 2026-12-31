import { minorToInputString } from './currency';

/** Pure split arithmetic. Every amount is an integer in minor units; every percentage is in basis points. */

export const TOTAL_BPS = 10000;
const MAX_PCT_BPS = 1_000_000;

/** Stable member order, so leftover minor units always land on the same people. */
export function sortIds(ids: string[]): string[] {
  return [...ids].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
}

export function formatBpsToPercentString(bps: number): string {
  const val = bps / 100;
  if (Number.isInteger(val)) return String(val);
  return val.toFixed(2).replace(/0+$/, '').replace(/\.$/, '');
}

/** A comma is a decimal point here: some phone keypads have no other, and no share needs a thousands separator. */
export function parsePercentToBps(raw: string): number | null {
  const cleaned = raw.trim().replace(/%/g, '').replace(/,/g, '.');
  if (!cleaned) return 0;
  if (!/^\d*(\.\d*)?$/.test(cleaned)) return null;
  const num = Number(cleaned);
  if (!Number.isFinite(num) || num < 0) return null;
  const bps = Math.round(num * 100);
  if (!Number.isSafeInteger(bps) || bps > MAX_PCT_BPS) return null;
  return bps;
}

export function computeEqualShares(total: number, ids: string[]): Map<string, number> {
  const result = new Map<string, number>();
  if (ids.length === 0) return result;
  const sorted = sortIds(ids);
  if (total <= 0) {
    for (const id of sorted) result.set(id, 0);
    return result;
  }
  const n = sorted.length;
  const base = Math.floor(total / n);
  const rem = total % n;
  for (let i = 0; i < n; i++) {
    result.set(sorted[i], base + (i < rem ? 1 : 0));
  }
  return result;
}

export function computeBpsShares(total: number, bpsByMember: Map<string, number>): Map<string, number> {
  const result = new Map<string, number>();
  const ids = sortIds([...bpsByMember.keys()]);
  if (ids.length === 0) return result;
  if (!Number.isSafeInteger(total) || total <= 0) {
    for (const id of ids) result.set(id, 0);
    return result;
  }

  const totalBig = BigInt(total);
  const denom = BigInt(TOTAL_BPS);
  const items = ids.map((id) => {
    const rawBps = Math.trunc(bpsByMember.get(id) ?? 0);
    const safeBps = Number.isSafeInteger(rawBps) && rawBps > 0 ? rawBps : 0;
    const prod = totalBig * BigInt(safeBps);
    const floor = Number(prod / denom);
    const rem = prod % denom;
    return { id, floor, rem };
  });

  const distributed = items.reduce((acc, it) => acc + it.floor, 0);
  const leftover = Math.max(0, total - distributed);

  const order = [...items].sort((a, b) => {
    if (a.rem !== b.rem) return a.rem > b.rem ? -1 : 1;
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  });

  const bonus = new Set<string>();
  for (let i = 0; i < Math.min(leftover, order.length); i++) {
    bonus.add(order[i].id);
  }

  for (const item of items) {
    result.set(item.id, item.floor + (bonus.has(item.id) ? 1 : 0));
  }
  return result;
}

export function computeProportionalBpsPreview(
  total: number,
  bpsByMember: Map<string, number>,
): Map<string, number> {
  const result = new Map<string, number>();
  const validTotal = Number.isSafeInteger(total) && total > 0;
  for (const [id, bps] of bpsByMember.entries()) {
    if (!validTotal) {
      result.set(id, 0);
    } else {
      const rawBps = Math.trunc(bps);
      const safeBps = Number.isSafeInteger(rawBps) && rawBps > 0 ? rawBps : 0;
      // Exact integer half-up rounding via BigInt: Math.round((total * bps) / 10000)
      const roundedBig = (BigInt(total) * BigInt(safeBps) + 5000n) / BigInt(TOTAL_BPS);
      const rounded =
        roundedBig > BigInt(Number.MAX_SAFE_INTEGER)
          ? Number.MAX_SAFE_INTEGER
          : Number(roundedBig);
      result.set(id, rounded);
    }
  }
  return result;
}

export function distributeEvenBps(ids: string[]): Record<string, string> {
  const next: Record<string, string> = {};
  if (ids.length === 0) return next;
  const sorted = sortIds(ids);
  const base = Math.floor(TOTAL_BPS / sorted.length);
  const rem = TOTAL_BPS % sorted.length;
  for (let i = 0; i < sorted.length; i++) {
    next[sorted[i]] = formatBpsToPercentString(base + (i < rem ? 1 : 0));
  }
  return next;
}

export function distributeEvenExact(
  total: number,
  ids: string[],
  currency: string,
): Record<string, string> {
  const next: Record<string, string> = {};
  const shares = computeEqualShares(total, ids);
  for (const id of ids) {
    const val = shares.get(id) ?? 0;
    next[id] = total > 0 ? minorToInputString(val, currency) : '';
  }
  return next;
}
