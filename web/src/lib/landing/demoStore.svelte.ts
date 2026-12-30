/**
 * Isolated, zero-network, exact-integer-math demo store for the interactive
 * landing page phone demo.
 *
 * Produces authentic `Group`, `GroupMember`, `Expense`, `Settlement`, and
 * `GroupBalancesResponse` shapes typed directly against `web/src/lib/types.ts`
 * so real production components (`ExpenseTable`, `BalancesPanel`, `QuickAddBar`,
 * `ExpenseInspector`, `SettleModal`) work without modification or API calls.
 */

import { formatMinor, getCurrencyInfo, parseToMinor } from '../currency';
import type {
  CreateExpensePayload,
  CreateSettlementPayload,
  CurrencyBalances,
  Expense,
  ExpenseSplit,
  FXRateApplied,
  Group,
  GroupBalancesResponse,
  GroupMember,
  MemberBalance,
  PaymentMethod,
  Settlement,
  SettlementSplitAllocation,
  SplitScope,
  SplitType,
  SuggestedTransfer,
  UnifiedBalancesSummary,
  UnifiedCurrencyNet,
  UnifiedMemberSummary,
  UnifiedOwedByItem,
  UnifiedOwesItem,
  UnifiedTransferMode,
  UnsettledSplitItem,
  UpdateExpensePayload,
} from '../types';
import type { MapSceneId } from './maps';

export type CreateExpenseInput = CreateExpensePayload;
export type UpdateExpenseInput = UpdateExpensePayload;
export type CreateSettlementInput = CreateSettlementPayload;

export type DemoPresetScenarioId = 'tokyo' | 'night';
export type LandingScenarioId = DemoPresetScenarioId | 'custom';

export interface LandingDemoToast {
  id: number;
  message: string;
  undoable: boolean;
  kind: 'success' | 'error' | 'info';
}

export interface DemoActionScript {
  title: string;
  amount: string;
  currency: string;
  paidByMemberId: string;
}

export interface MemberCurrencyLedger {
  member_id: string;
  currency: string;
  paid_minor: number;
  owed_minor: number;
  settled_out_minor: number;
  settled_in_minor: number;
  net_minor: number;
}

export interface SimpleTransfer {
  from_member_id: string;
  to_member_id: string;
  currency: string;
  amount_minor: number;
}

export interface LandingDemoStore {
  readonly scenarioId: LandingScenarioId;
  readonly scenarioEmoji: string;
  readonly mapScene: MapSceneId;
  readonly clock: string;
  readonly today: string;
  readonly defaultExpenseDate: string;
  readonly quickAddInitialCurrency: string;
  readonly demoAction: DemoActionScript | null;
  readonly group: Group;
  readonly members: GroupMember[];
  readonly currentMemberId: string;
  readonly currentUserId: string;
  readonly expenses: Expense[];
  readonly settlements: Settlement[];
  readonly balances: GroupBalancesResponse;
  readonly memberLedgerByCurrency: Record<string, Record<string, MemberCurrencyLedger>>;
  readonly totalSpendByCurrency: Record<string, number>;
  readonly lastAddedExpenseId: string | null;
  readonly canUndo: boolean;
  readonly toast: LandingDemoToast | null;

  switchScenario(id: DemoPresetScenarioId, options?: { reset?: boolean }): void;
  resetScenario(target?: DemoPresetScenarioId): void;
  startCustomClub(name: string): void;
  addExpense(input: CreateExpenseInput): Expense;
  updateExpense(id: string, input: UpdateExpenseInput): Expense;
  deleteExpense(id: string): void;
  recordSettlement(input: CreateSettlementInput): Settlement;
  voidSettlement(id: string): void;
  undo(): void;
  clearLastAddedHighlight(): void;
  showToast(
    message: string,
    options?: { undoable?: boolean; kind?: 'success' | 'error' | 'info'; durationMs?: number },
  ): void;
  dismissToast(): void;
  destroy(): void;
}

/* ── Constants & exact integer helpers ────────────────────────────────── */

export const MAX_AMOUNT_MINOR = 1_000_000_000_000_000;
export const TOTAL_BASIS_POINTS = 10_000;

export function currencyDecimals(currency: string): number {
  return getCurrencyInfo(currency).decimals;
}

function cmpCodepoint(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

function assertPositiveMinor(amount: number, label = 'Amount'): void {
  if (!Number.isSafeInteger(amount) || amount <= 0) {
    throw new Error(`${label} must be a positive integer amount.`);
  }
  if (amount > MAX_AMOUNT_MINOR) {
    throw new Error(`${label} exceeds the maximum supported limit.`);
  }
}

function validateUniqueMemberIds(memberIds: readonly string[]): string[] {
  if (memberIds.length === 0) {
    throw new Error('At least one participant is required.');
  }
  const seen = new Set<string>();
  const sorted: string[] = [];
  for (const id of memberIds) {
    const trimmed = id.trim();
    if (!trimmed) {
      throw new Error('Participant member ID must not be empty.');
    }
    if (seen.has(trimmed)) {
      throw new Error(`Duplicate participant "${trimmed}".`);
    }
    seen.add(trimmed);
    sorted.push(trimmed);
  }
  sorted.sort(cmpCodepoint);
  return sorted;
}

/**
 * Exact equal split in integer minor units matching `internal/split/split.go`.
 * Participants are sorted lexicographically by member ID and the first
 * `(totalMinor % N)` participants receive `+1` minor unit.
 */
export function splitEqualMinor(
  totalMinor: number,
  memberIds: readonly string[],
): Record<string, number> {
  assertPositiveMinor(totalMinor, 'Expense amount');
  const sorted = validateUniqueMemberIds(memberIds);
  const n = sorted.length;
  const base = Math.floor(totalMinor / n);
  const rem = totalMinor % n;

  const out: Record<string, number> = {};
  for (let i = 0; i < sorted.length; i++) {
    out[sorted[i]] = base + (i < rem ? 1 : 0);
  }
  return out;
}

/**
 * Exact per-member minor-unit split validation matching `internal/split/split.go`.
 */
export function splitExactMinor(
  totalMinor: number,
  exactByMember: Record<string, number>,
): Record<string, number> {
  assertPositiveMinor(totalMinor, 'Expense amount');
  const ids = Object.keys(exactByMember);
  if (ids.length === 0) {
    throw new Error('At least one participant is required.');
  }
  ids.sort(cmpCodepoint);

  let sum = 0;
  const out: Record<string, number> = {};
  for (const id of ids) {
    const share = exactByMember[id];
    if (!Number.isSafeInteger(share) || share < 0) {
      throw new Error(`Exact share for "${id}" must be a non-negative integer.`);
    }
    sum += share;
    out[id] = share;
  }

  if (sum !== totalMinor) {
    throw new Error(`Exact splits sum to ${sum}, expected ${totalMinor}.`);
  }
  return out;
}

/**
 * Exact percentage split using basis points (10000 = 100.00%) and the
 * largest-remainder (Hamilton) method with lexicographical member ID
 * tie-breaking, matching `internal/split/split.go`.
 */
export function splitPercentMinor(
  totalMinor: number,
  bpsByMember: Record<string, number>,
): Record<string, number> {
  assertPositiveMinor(totalMinor, 'Expense amount');
  const ids = Object.keys(bpsByMember);
  if (ids.length === 0) {
    throw new Error('At least one participant is required.');
  }
  ids.sort(cmpCodepoint);

  let sumBps = 0;
  for (const id of ids) {
    const bps = bpsByMember[id];
    if (!Number.isSafeInteger(bps) || bps < 0) {
      throw new Error(`Percentage for "${id}" must be non-negative.`);
    }
    sumBps += bps;
  }
  if (sumBps !== TOTAL_BASIS_POINTS) {
    throw new Error(
      `Percentages must sum to 100% (${TOTAL_BASIS_POINTS} bps), got ${sumBps} bps.`,
    );
  }

  const totalBig = BigInt(totalMinor);
  const bpsTotalBig = BigInt(TOTAL_BASIS_POINTS);

  interface AllocationRow {
    id: string;
    floor: number;
    rem: bigint;
  }

  const rows: AllocationRow[] = [];
  let distributed = 0;
  for (const id of ids) {
    const prod = totalBig * BigInt(bpsByMember[id]);
    const floor = Number(prod / bpsTotalBig);
    const rem = prod % bpsTotalBig;
    distributed += floor;
    rows.push({ id, floor, rem });
  }

  const leftover = totalMinor - distributed;
  const order = rows
    .map((row, index) => ({ row, index }))
    .sort((a, b) => {
      if (a.row.rem !== b.row.rem) {
        return a.row.rem > b.row.rem ? -1 : 1;
      }
      return cmpCodepoint(a.row.id, b.row.id);
    });

  for (let i = 0; i < leftover; i++) {
    rows[order[i].index].floor += 1;
  }

  const out: Record<string, number> = {};
  for (const row of rows) {
    out[row.id] = row.floor;
  }
  return out;
}

/**
 * Greedy minimum-transfer debt simplification matching `internal/split/ledger.go`.
 * Strictly requires `SUM(netByMember) === 0`.
 */
export function computeSimplifiedTransfers(
  currency: string,
  netByMember: Record<string, number>,
): SimpleTransfer[] {
  const cur = currency.trim().toUpperCase();
  let sum = 0;
  const debtors: Array<{ memberId: string; amount: number }> = [];
  const creditors: Array<{ memberId: string; amount: number }> = [];

  for (const [memberId, net] of Object.entries(netByMember)) {
    sum += net;
    if (net < 0) {
      debtors.push({ memberId, amount: -net });
    } else if (net > 0) {
      creditors.push({ memberId, amount: net });
    }
  }

  if (sum !== 0) {
    throw new Error(`Ledger conservation violated in ${cur}: sum=${sum}`);
  }

  const pickLargest = (nodes: Array<{ memberId: string; amount: number }>): number => {
    let best = 0;
    for (let i = 1; i < nodes.length; i++) {
      if (
        nodes[i].amount > nodes[best].amount ||
        (nodes[i].amount === nodes[best].amount &&
          cmpCodepoint(nodes[i].memberId, nodes[best].memberId) < 0)
      ) {
        best = i;
      }
    }
    return best;
  };

  const transfers: SimpleTransfer[] = [];
  while (debtors.length > 0 && creditors.length > 0) {
    const dIdx = pickLargest(debtors);
    const cIdx = pickLargest(creditors);
    const pay = Math.min(debtors[dIdx].amount, creditors[cIdx].amount);

    transfers.push({
      from_member_id: debtors[dIdx].memberId,
      to_member_id: creditors[cIdx].memberId,
      currency: cur,
      amount_minor: pay,
    });

    debtors[dIdx].amount -= pay;
    if (debtors[dIdx].amount === 0) {
      debtors.splice(dIdx, 1);
    }
    creditors[cIdx].amount -= pay;
    if (creditors[cIdx].amount === 0) {
      creditors.splice(cIdx, 1);
    }
  }

  return transfers;
}

/* ── Fixed realistic demo FX rates (exact rational arithmetic to USD) ── */

interface DemoFxSpec {
  /** Exact minor-unit numerator to convert 1 source minor unit into USD minor units. */
  toUsdNum: bigint;
  /** Exact minor-unit denominator to convert 1 source minor unit into USD minor units. */
  toUsdDen: bigint;
  /** Display rate for `1 <base> = <rate> USD` used in FX tooltips & SettleModal estimates. */
  rateToUsdStr: string;
}

/**
 * Fixed demo FX table:
 * - 1 USD = 1.00 USD
 * - 1 USD = 149.80 JPY  -> 1 JPY (0 dec) = 100 / 149.80 USD cents = 10000 / 14980
 * - 1 USD = 1.36 CAD    -> 1 CAD cent = 100 / 136 USD cents
 * - 1 USD = 0.92 EUR    -> 1 EUR cent = 100 / 92 USD cents
 * - 1 USD = 0.79 GBP    -> 1 GBP cent = 100 / 79 USD cents
 */
const DEMO_FX_TO_USD: Record<string, DemoFxSpec> = {
  USD: { toUsdNum: 1n, toUsdDen: 1n, rateToUsdStr: '1' },
  JPY: { toUsdNum: 10000n, toUsdDen: 14980n, rateToUsdStr: '0.006676' },
  CAD: { toUsdNum: 100n, toUsdDen: 136n, rateToUsdStr: '0.7353' },
  EUR: { toUsdNum: 100n, toUsdDen: 92n, rateToUsdStr: '1.0870' },
  GBP: { toUsdNum: 100n, toUsdDen: 79n, rateToUsdStr: '1.2658' },
};

function floorDivBigInt(a: bigint, b: bigint): bigint {
  return a >= 0n ? a / b : -((-a + b - 1n) / b);
}

/** Half-up exact BigInt conversion from `currency` minor units to `USD` minor units. */
export function convertMinorToUsd(minor: number, currency: string): number | null {
  const spec = DEMO_FX_TO_USD[currency.trim().toUpperCase()];
  if (!spec) return null;
  if (minor === 0) return 0;
  const sign = minor < 0 ? -1n : 1n;
  const abs = BigInt(Math.abs(minor));
  const rounded = (abs * spec.toUsdNum * 2n + spec.toUsdDen) / (2n * spec.toUsdDen);
  return Number(sign * rounded);
}

/**
 * Convert a zero-sum map of per-member nets in `currency` to zero-sum USD minor
 * units via exact floor-division + largest-remainder distribution.
 */
function convertNetsZeroSumToUsd(
  netByMember: Record<string, number>,
  currency: string,
  memberIds: readonly string[],
): Record<string, number> | null {
  const spec = DEMO_FX_TO_USD[currency.trim().toUpperCase()];
  if (!spec) return null;

  const rows = memberIds.map((id) => {
    const net = netByMember[id] ?? 0;
    const x = BigInt(net) * spec.toUsdNum;
    const q = floorDivBigInt(x, spec.toUsdDen);
    const r = x - q * spec.toUsdDen;
    return { id, q: Number(q), r };
  });

  const sumQ = rows.reduce((acc, row) => acc + row.q, 0);
  const shortfall = -sumQ;

  const boostIds = new Set(
    [...rows]
      .sort((a, b) => {
        if (a.r !== b.r) return a.r > b.r ? -1 : 1;
        return cmpCodepoint(a.id, b.id);
      })
      .slice(0, Math.max(0, shortfall))
      .map((row) => row.id),
  );

  const out: Record<string, number> = {};
  for (const row of rows) {
    out[row.id] = row.q + (boostIds.has(row.id) ? 1 : 0);
  }
  return out;
}

/* ── Pairwise & balance ledger computation ────────────────────────────── */

interface PairKeyParts {
  a: string;
  b: string;
}

function makePairKey(a: string, b: string): string {
  return `${a}\u0000${b}`;
}

function splitPairKey(k: string): PairKeyParts {
  const idx = k.indexOf('\u0000');
  return { a: k.slice(0, idx), b: k.slice(idx + 1) };
}

function addPairDebt(
  pairNet: Map<string, number>,
  fromMemberId: string,
  toMemberId: string,
  delta: number,
): void {
  if (fromMemberId === toMemberId || delta === 0) return;
  if (cmpCodepoint(fromMemberId, toMemberId) < 0) {
    const key = makePairKey(fromMemberId, toMemberId);
    pairNet.set(key, (pairNet.get(key) ?? 0) + delta);
  } else {
    const key = makePairKey(toMemberId, fromMemberId);
    pairNet.set(key, (pairNet.get(key) ?? 0) - delta);
  }
}

function computeDirectTransfers(
  currency: string,
  pairNet: Map<string, number>,
): SimpleTransfer[] {
  const transfers: SimpleTransfer[] = [];
  for (const [key, net] of pairNet.entries()) {
    const { a, b } = splitPairKey(key);
    if (net > 0) {
      transfers.push({
        from_member_id: a,
        to_member_id: b,
        currency,
        amount_minor: net,
      });
    } else if (net < 0) {
      transfers.push({
        from_member_id: b,
        to_member_id: a,
        currency,
        amount_minor: -net,
      });
    }
  }

  transfers.sort((x, y) => {
    if (x.amount_minor !== y.amount_minor) return y.amount_minor - x.amount_minor;
    const fromCmp = cmpCodepoint(x.from_member_id, y.from_member_id);
    if (fromCmp !== 0) return fromCmp;
    return cmpCodepoint(x.to_member_id, y.to_member_id);
  });

  return transfers;
}

function computeUnallocatedPaidByCurrency(
  settlements: readonly Settlement[],
): Record<string, Record<string, number>> {
  const out: Record<string, Record<string, number>> = {};
  for (const st of settlements) {
    if (st.voided_at) continue;
    const allocated = (st.allocations ?? []).reduce((acc, a) => acc + a.amount_minor, 0);
    if (st.amount_minor <= allocated) continue;
    const cur = st.currency.trim().toUpperCase();
    if (!out[cur]) out[cur] = {};
    out[cur][st.from_member_id] = (out[cur][st.from_member_id] ?? 0) + (st.amount_minor - allocated);
  }
  return out;
}

function isSplitClearedByLedger(
  currency: string,
  fromMemberId: string,
  toMemberId: string,
  netByMember: Record<string, number>,
  unallocatedByCur: Record<string, Record<string, number>>,
): boolean {
  const netFrom = netByMember[fromMemberId] ?? 0;
  const netTo = netByMember[toMemberId] ?? 0;
  const unallocFrom = unallocatedByCur[currency]?.[fromMemberId] ?? 0;
  return netFrom >= 0 && (netTo <= 0 || unallocFrom > 0);
}

interface ComputedLedgerState {
  balances: GroupBalancesResponse;
  memberLedgerByCurrency: Record<string, Record<string, MemberCurrencyLedger>>;
  totalSpendByCurrency: Record<string, number>;
  directDebtByCurrency: Record<string, Map<string, number>>;
  unallocatedByCurrency: Record<string, Record<string, number>>;
}

function computeLedgerState(
  group: Group,
  members: readonly GroupMember[],
  expenses: readonly Expense[],
  settlements: readonly Settlement[],
  rateDate: string,
): ComputedLedgerState {
  const memberById = new Map<string, GroupMember>();
  const memberIds: string[] = [];
  for (const m of members) {
    memberById.set(m.id, m);
    memberIds.push(m.id);
  }

  const defCur = (group.default_currency || 'USD').trim().toUpperCase();
  const simplifyDebts = group.simplify_debts;
  const transferMode: UnifiedTransferMode = simplifyDebts ? 'simplified' : 'direct';

  interface CurrencyAcc {
    currency: string;
    totalSpendMinor: number;
    ledger: Record<string, MemberCurrencyLedger>;
    pairNet: Map<string, number>;
  }

  const accumulators = new Map<string, CurrencyAcc>();
  const getAcc = (rawCur: string): CurrencyAcc => {
    const cur = rawCur.trim().toUpperCase();
    let acc = accumulators.get(cur);
    if (!acc) {
      const ledger: Record<string, MemberCurrencyLedger> = {};
      for (const m of members) {
        ledger[m.id] = {
          member_id: m.id,
          currency: cur,
          paid_minor: 0,
          owed_minor: 0,
          settled_out_minor: 0,
          settled_in_minor: 0,
          net_minor: 0,
        };
      }
      acc = {
        currency: cur,
        totalSpendMinor: 0,
        ledger,
        pairNet: new Map<string, number>(),
      };
      accumulators.set(cur, acc);
    }
    return acc;
  };

  for (const exp of expenses) {
    if (exp.deleted_at) continue;
    const acc = getAcc(exp.settle_currency);
    acc.totalSpendMinor += exp.settle_amount_minor;
    if (acc.ledger[exp.paid_by_member_id]) {
      acc.ledger[exp.paid_by_member_id].paid_minor += exp.settle_amount_minor;
      acc.ledger[exp.paid_by_member_id].net_minor += exp.settle_amount_minor;
    }

    for (const sp of exp.splits) {
      if (acc.ledger[sp.member_id]) {
        acc.ledger[sp.member_id].owed_minor += sp.share_minor;
        acc.ledger[sp.member_id].net_minor -= sp.share_minor;
      }
      if (sp.member_id !== exp.paid_by_member_id && sp.share_minor !== 0) {
        addPairDebt(acc.pairNet, sp.member_id, exp.paid_by_member_id, sp.share_minor);
      }
    }
  }

  for (const st of settlements) {
    if (st.voided_at) continue;
    const acc = getAcc(st.currency);
    if (acc.ledger[st.from_member_id]) {
      acc.ledger[st.from_member_id].settled_out_minor += st.amount_minor;
      acc.ledger[st.from_member_id].net_minor += st.amount_minor;
    }
    if (acc.ledger[st.to_member_id]) {
      acc.ledger[st.to_member_id].settled_in_minor += st.amount_minor;
      acc.ledger[st.to_member_id].net_minor -= st.amount_minor;
    }
    addPairDebt(acc.pairNet, st.from_member_id, st.to_member_id, -st.amount_minor);
  }

  const unallocatedByCurrency = computeUnallocatedPaidByCurrency(settlements);

  const availOrder = new Map<string, number>();
  group.available_currencies.forEach((c, idx) => availOrder.set(c.trim().toUpperCase(), idx));

  const sortedCurrencies = Array.from(accumulators.keys()).sort((a, b) => {
    if (a === defCur && b !== defCur) return -1;
    if (b === defCur && a !== defCur) return 1;
    const ai = availOrder.get(a) ?? Number.MAX_SAFE_INTEGER;
    const bi = availOrder.get(b) ?? Number.MAX_SAFE_INTEGER;
    if (ai !== bi) return ai - bi;
    return cmpCodepoint(a, b);
  });

  const enrichTransfer = (t: SimpleTransfer, mode: UnifiedTransferMode): SuggestedTransfer => {
    const fromM = memberById.get(t.from_member_id);
    const toM = memberById.get(t.to_member_id);
    return {
      from_member_id: t.from_member_id,
      from_name: fromM?.display_name ?? 'Member',
      to_member_id: t.to_member_id,
      to_name: toM?.display_name ?? 'Member',
      to_payment_method: toM?.payment_method ?? '',
      to_payment_handle: toM?.payment_handle ?? '',
      currency: t.currency,
      amount_minor: t.amount_minor,
      formatted: formatMinor(t.amount_minor, t.currency),
      mode,
    };
  };

  const currencySections: CurrencyBalances[] = [];
  const memberLedgerByCurrency: Record<string, Record<string, MemberCurrencyLedger>> = {};
  const totalSpendByCurrency: Record<string, number> = {};
  const directDebtByCurrency: Record<string, Map<string, number>> = {};

  // Unified summary accumulators
  const unifiedCurrencyNetsByMember = new Map<string, UnifiedCurrencyNet[]>();
  const unifiedOwesByMember = new Map<string, UnifiedOwesItem[]>();
  const unifiedOwedByMember = new Map<string, UnifiedOwedByItem[]>();
  const unifiedNetMinorByMember = new Map<string, number>();
  const ratesAppliedMap = new Map<string, FXRateApplied>();
  const missingCurrencies = new Set<string>();

  for (const m of members) {
    unifiedCurrencyNetsByMember.set(m.id, []);
    unifiedOwesByMember.set(m.id, []);
    unifiedOwedByMember.set(m.id, []);
    unifiedNetMinorByMember.set(m.id, 0);
  }

  for (const cur of sortedCurrencies) {
    const acc = accumulators.get(cur)!;
    const netByMember: Record<string, number> = {};
    let conservationSum = 0;

    for (const m of members) {
      const net = acc.ledger[m.id]?.net_minor ?? 0;
      netByMember[m.id] = net;
      conservationSum += net;
    }

    if (conservationSum !== 0) {
      throw new Error(`Ledger conservation violated in ${cur}: SUM(net)=${conservationSum}`);
    }

    memberLedgerByCurrency[cur] = acc.ledger;
    if (acc.totalSpendMinor > 0) {
      totalSpendByCurrency[cur] = acc.totalSpendMinor;
    }
    directDebtByCurrency[cur] = acc.pairNet;

    const simplifiedRaw = computeSimplifiedTransfers(cur, netByMember);
    const directRaw = computeDirectTransfers(cur, acc.pairNet);

    const simplifiedTransfers = simplifiedRaw.map((t) => enrichTransfer(t, 'simplified'));
    const directTransfers = directRaw.map((t) => enrichTransfer(t, 'direct'));
    const activeTransfers = simplifyDebts ? simplifiedTransfers : directTransfers;

    const memberBalances: MemberBalance[] = members.map((m) => {
      const net = netByMember[m.id] ?? 0;
      return {
        member_id: m.id,
        display_name: m.display_name,
        currency: cur,
        net_minor: net,
        formatted: formatMinor(net, cur),
      };
    });

    const unsettledSplits: UnsettledSplitItem[] = [];
    for (const exp of expenses) {
      if (exp.deleted_at) continue;
      if (exp.settle_currency.trim().toUpperCase() !== cur) continue;
      const toM = memberById.get(exp.paid_by_member_id);
      for (const sp of exp.splits) {
        if (sp.member_id === exp.paid_by_member_id) continue;
        const remaining = sp.share_minor - sp.settled_minor;
        if (remaining <= 0) continue;
        if (
          isSplitClearedByLedger(
            cur,
            sp.member_id,
            exp.paid_by_member_id,
            netByMember,
            unallocatedByCurrency,
          )
        ) {
          continue;
        }
        const fromM = memberById.get(sp.member_id);
        unsettledSplits.push({
          expense_id: exp.id,
          title: exp.title,
          expense_date: exp.expense_date,
          currency: cur,
          from_member_id: sp.member_id,
          from_name: fromM?.display_name ?? sp.member_name ?? 'Member',
          to_member_id: exp.paid_by_member_id,
          to_name: toM?.display_name ?? 'Member',
          to_payment_method: toM?.payment_method ?? '',
          to_payment_handle: toM?.payment_handle ?? '',
          share_minor: sp.share_minor,
          settled_minor: sp.settled_minor,
          remaining_minor: remaining,
          formatted: formatMinor(remaining, cur),
        });
      }
    }

    currencySections.push({
      currency: cur,
      total_spend_minor: acc.totalSpendMinor,
      total_spend_formatted: formatMinor(acc.totalSpendMinor, cur),
      member_balances: memberBalances,
      transfers: activeTransfers.map((t) => ({ ...t })),
      simplified_transfers: simplifiedTransfers,
      pairwise_transfers: directTransfers.map((t) => ({ ...t })),
      direct_transfers: directTransfers,
      unsettled_splits: unsettledSplits,
    });

    // Convert currency balances into default_currency ('USD') for unified_summary
    const isDef = cur === defCur;
    const fxSpec = defCur === 'USD' ? DEMO_FX_TO_USD[cur] : undefined;
    const convertedZeroSum = isDef
      ? netByMember
      : defCur === 'USD'
        ? convertNetsZeroSumToUsd(netByMember, cur, memberIds)
        : null;

    let hasAnyNonZeroInCur = false;
    for (const m of members) {
      const net = netByMember[m.id] ?? 0;
      if (net === 0) continue;
      hasAnyNonZeroInCur = true;

      const convMinor = convertedZeroSum ? convertedZeroSum[m.id] : null;
      const list = unifiedCurrencyNetsByMember.get(m.id)!;
      list.push({
        currency: cur,
        net_minor: net,
        formatted: formatMinor(net, cur),
        converted_minor: convMinor,
        converted_formatted: convMinor != null ? formatMinor(convMinor, defCur) : undefined,
        rate_used: !isDef && fxSpec ? fxSpec.rateToUsdStr : undefined,
        rate_date: !isDef && fxSpec ? rateDate : undefined,
        is_estimated: !isDef && convMinor != null,
      });

      if (convMinor != null) {
        unifiedNetMinorByMember.set(m.id, (unifiedNetMinorByMember.get(m.id) ?? 0) + convMinor);
      }
    }

    if (hasAnyNonZeroInCur && !isDef) {
      if (fxSpec) {
        ratesAppliedMap.set(cur, {
          base_currency: cur,
          quote_currency: defCur,
          rate_date: rateDate,
          effective_date: rateDate,
          rate: fxSpec.rateToUsdStr,
          source: 'demo',
          is_stale: false,
        });
      } else {
        missingCurrencies.add(cur);
      }
    }

    for (const tr of activeTransfers) {
      const convMinor = isDef
        ? tr.amount_minor
        : defCur === 'USD'
          ? convertMinorToUsd(tr.amount_minor, cur)
          : null;
      const convFormatted = convMinor != null ? formatMinor(convMinor, defCur) : undefined;

      const owesList = unifiedOwesByMember.get(tr.from_member_id);
      if (owesList) {
        owesList.push({
          to_member_id: tr.to_member_id,
          to_display_name: tr.to_name ?? memberById.get(tr.to_member_id)?.display_name ?? 'Member',
          to_payment_method: tr.to_payment_method,
          to_payment_handle: tr.to_payment_handle,
          currency: tr.currency,
          amount_minor: tr.amount_minor,
          formatted: tr.formatted ?? formatMinor(tr.amount_minor, tr.currency),
          converted_minor: convMinor,
          converted_formatted: convFormatted,
          mode: transferMode,
        });
      }

      const owedList = unifiedOwedByMember.get(tr.to_member_id);
      if (owedList) {
        owedList.push({
          from_member_id: tr.from_member_id,
          from_display_name:
            tr.from_name ?? memberById.get(tr.from_member_id)?.display_name ?? 'Member',
          currency: tr.currency,
          amount_minor: tr.amount_minor,
          formatted: tr.formatted ?? formatMinor(tr.amount_minor, tr.currency),
          converted_minor: convMinor,
          converted_formatted: convFormatted,
          mode: transferMode,
        });
      }
    }
  }

  const unifiedMembers: UnifiedMemberSummary[] = members.map((m) => {
    const cNets = unifiedCurrencyNetsByMember.get(m.id) ?? [];
    const netMinor = unifiedNetMinorByMember.get(m.id) ?? 0;
    return {
      member_id: m.id,
      display_name: m.display_name,
      user_id: m.user_id,
      is_claimed: m.user_id !== null,
      payment_method: m.payment_method,
      payment_handle: m.payment_handle,
      net_minor: netMinor,
      formatted: formatMinor(netMinor, defCur),
      has_nonzero_balance: cNets.length > 0,
      currency_nets: cNets,
      owes: unifiedOwesByMember.get(m.id) ?? [],
      owed_by: unifiedOwedByMember.get(m.id) ?? [],
    };
  });

  const missingList = Array.from(missingCurrencies).sort(cmpCodepoint);
  const unifiedSummary: UnifiedBalancesSummary = {
    default_currency: defCur,
    members: unifiedMembers,
    fx_status: {
      all_converted: missingList.length === 0,
      has_stale_rates: false,
      missing_currencies: missingList,
      rates_applied: Array.from(ratesAppliedMap.values()),
    },
  };

  return {
    balances: {
      group_id: group.id,
      simplify_debts: simplifyDebts,
      currencies: currencySections,
      unified_summary: unifiedSummary,
    },
    memberLedgerByCurrency,
    totalSpendByCurrency,
    directDebtByCurrency,
    unallocatedByCurrency,
  };
}

/* ── FIFO pairwise settlement allocation (mirrors internal/split/ledger.go) ── */

function allocatePairwiseSettlement(
  expenses: readonly Expense[],
  fromMemberId: string,
  toMemberId: string,
  currency: string,
  amountMinor: number,
): Array<{ expense_id: string; member_id: string; amount_minor: number }> {
  if (amountMinor <= 0 || !fromMemberId || !toMemberId || fromMemberId === toMemberId) {
    return [];
  }
  const normCur = currency.trim().toUpperCase();

  interface Candidate {
    expenseId: string;
    memberId: string;
    expenseDate: string;
    createdAt: string;
    remaining: number;
  }

  const candidates: Candidate[] = [];
  for (const exp of expenses) {
    if (exp.deleted_at) continue;
    if (exp.settle_currency.trim().toUpperCase() !== normCur) continue;
    if (exp.paid_by_member_id !== toMemberId) continue;

    for (const sp of exp.splits) {
      if (sp.member_id !== fromMemberId) continue;
      const remaining = sp.share_minor - sp.settled_minor;
      if (remaining <= 0) continue;
      candidates.push({
        expenseId: exp.id,
        memberId: sp.member_id,
        expenseDate: exp.expense_date,
        createdAt: exp.created_at,
        remaining,
      });
    }
  }

  candidates.sort((a, b) => {
    const dateCmp = cmpCodepoint(a.expenseDate, b.expenseDate);
    if (dateCmp !== 0) return dateCmp;
    const createdCmp = cmpCodepoint(a.createdAt, b.createdAt);
    if (createdCmp !== 0) return createdCmp;
    return cmpCodepoint(a.expenseId, b.expenseId);
  });

  const allocations: Array<{ expense_id: string; member_id: string; amount_minor: number }> = [];
  let budget = amountMinor;
  for (const c of candidates) {
    if (budget <= 0) break;
    const take = Math.min(budget, c.remaining);
    allocations.push({
      expense_id: c.expenseId,
      member_id: c.memberId,
      amount_minor: take,
    });
    budget -= take;
  }
  return allocations;
}

/* ── Curated seed scenarios (faithful to Opus 5.6) ────────────────────── */

interface ScenarioState {
  scenarioId: LandingScenarioId;
  mapScene: MapSceneId;
  clock: string;
  today: string;
  defaultExpenseDate: string;
  quickAddInitialCurrency: string;
  demoAction: DemoActionScript | null;
  group: Group;
  members: GroupMember[];
  expenses: Expense[];
  settlements: Settlement[];
}

function localTodayIso(): string {
  const now = new Date();
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, '0');
  const d = String(now.getDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

function makeMember(
  id: string,
  groupId: string,
  displayName: string,
  role: 'owner' | 'member',
  paymentMethod: PaymentMethod,
  paymentHandle: string,
  joinedAt: string,
): GroupMember {
  return {
    id,
    group_id: groupId,
    user_id: `u-demo-${id}`,
    display_name: displayName,
    role,
    payment_method: paymentMethod,
    payment_handle: paymentHandle,
    joined_at: joinedAt,
    claimed_at: joinedAt,
  };
}

function buildSeedExpense(opts: {
  id: string;
  groupId: string;
  title: string;
  date: string;
  createdAt: string;
  payerId: string;
  currency: string;
  amountMinor: number;
  splitType: SplitType;
  memberMap: Map<string, GroupMember>;
  allMemberIds: string[];
  participantIds?: string[];
  exactShares?: Record<string, number>;
  bpsShares?: Record<string, number>;
}): Expense {
  let shareMap: Record<string, number>;
  let inputMap: Record<string, number> | null = null;
  let splitScope: SplitScope = 'selected_members';

  if (opts.splitType === 'equal') {
    const ids = opts.participantIds ?? opts.allMemberIds;
    shareMap = splitEqualMinor(opts.amountMinor, ids);
    const idSet = new Set(ids);
    splitScope =
      ids.length === opts.allMemberIds.length && opts.allMemberIds.every((id) => idSet.has(id))
        ? 'all_group'
        : 'selected_members';
  } else if (opts.splitType === 'exact') {
    const exact = opts.exactShares ?? {};
    shareMap = splitExactMinor(opts.amountMinor, exact);
    inputMap = exact;
    splitScope = 'selected_members';
  } else {
    const bps = opts.bpsShares ?? {};
    shareMap = splitPercentMinor(opts.amountMinor, bps);
    inputMap = bps;
    splitScope = 'selected_members';
  }

  const splits: ExpenseSplit[] = Object.keys(shareMap)
    .sort(cmpCodepoint)
    .map((memberId) => ({
      expense_id: opts.id,
      member_id: memberId,
      share_minor: shareMap[memberId],
      input_value_minor: inputMap ? (inputMap[memberId] ?? null) : null,
      settled_minor: 0,
      settled_at: null,
      member_name: opts.memberMap.get(memberId)?.display_name ?? 'Member',
    }));

  return {
    id: opts.id,
    group_id: opts.groupId,
    title: opts.title,
    paid_currency: opts.currency,
    paid_amount_minor: opts.amountMinor,
    settle_currency: opts.currency,
    settle_amount_minor: opts.amountMinor,
    fx_rate_micros: null,
    fx_source: null,
    paid_by_member_id: opts.payerId,
    split_type: opts.splitType,
    split_scope: splitScope,
    expense_date: opts.date,
    created_by: 'u-demo-m-you',
    created_at: opts.createdAt,
    updated_at: opts.createdAt,
    deleted_at: null,
    splits,
  };
}

function createTokyoScenario(): ScenarioState {
  const groupId = 'vhnk';
  const createdAt = '2026-03-11T09:00:00Z';
  const members: GroupMember[] = [
    makeMember('m-you', groupId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-maya', groupId, 'Maya', 'member', 'venmo', '@maya-chen', createdAt),
    makeMember('m-kenji', groupId, 'Kenji', 'member', 'zelle', 'kenji@example.com', createdAt),
    makeMember('m-sora', groupId, 'Sora', 'member', 'cashapp', '$sora-k', createdAt),
  ];
  const memberMap = new Map(members.map((m) => [m.id, m]));
  const allIds = members.map((m) => m.id);

  const expenses: Expense[] = [
    buildSeedExpense({
      id: 'exp-tokyo-1',
      groupId,
      title: 'Karaoke in Shibuya',
      date: '2026-03-14',
      createdAt: '2026-03-14T22:15:00Z',
      payerId: 'm-sora',
      currency: 'JPY',
      amountMinor: 9600,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-2',
      groupId,
      title: 'Omakase in Ginza',
      date: '2026-03-14',
      createdAt: '2026-03-14T19:30:00Z',
      payerId: 'm-maya',
      currency: 'JPY',
      amountMinor: 88000,
      splitType: 'exact',
      memberMap,
      allMemberIds: allIds,
      exactShares: { 'm-you': 24000, 'm-maya': 24000, 'm-kenji': 20000, 'm-sora': 20000 },
    }),
    buildSeedExpense({
      id: 'exp-tokyo-3',
      groupId,
      title: 'teamLab & Airport Express',
      date: '2026-03-13',
      createdAt: '2026-03-13T16:00:00Z',
      payerId: 'm-maya',
      currency: 'USD',
      amountMinor: 16000,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-4',
      groupId,
      title: 'Izakaya in Golden Gai',
      date: '2026-03-13',
      createdAt: '2026-03-13T13:45:00Z',
      payerId: 'm-kenji',
      currency: 'JPY',
      amountMinor: 23650,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-5',
      groupId,
      title: 'Ryokan in Hakone',
      date: '2026-03-12',
      createdAt: '2026-03-12T18:20:00Z',
      payerId: 'm-maya',
      currency: 'CAD',
      amountMinor: 42000,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-6',
      groupId,
      title: 'Suica top-ups',
      date: '2026-03-12',
      createdAt: '2026-03-12T10:05:00Z',
      payerId: 'm-you',
      currency: 'JPY',
      amountMinor: 12000,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-7',
      groupId,
      title: '7-Eleven snack run',
      date: '2026-03-11',
      createdAt: '2026-03-11T21:10:00Z',
      payerId: 'm-kenji',
      currency: 'JPY',
      amountMinor: 2140,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
      participantIds: ['m-you', 'm-kenji', 'm-sora'],
    }),
    buildSeedExpense({
      id: 'exp-tokyo-8',
      groupId,
      title: 'Hotel in Shinjuku',
      date: '2026-03-11',
      createdAt: '2026-03-11T15:00:00Z',
      payerId: 'm-maya',
      currency: 'JPY',
      amountMinor: 148000,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
  ];

  const group: Group = {
    id: groupId,
    name: 'Tokyo Trip',
    default_currency: 'USD',
    available_currencies: ['JPY', 'USD', 'CAD'],
    default_split_type: 'equal',
    simplify_debts: true,
    created_by: 'u-demo-m-you',
    created_at: createdAt,
    members,
  };

  return {
    scenarioId: 'tokyo',
    mapScene: 'tokyo',
    clock: '9:41',
    today: '2026-03-14',
    defaultExpenseDate: '2026-03-14',
    quickAddInitialCurrency: 'JPY',
    demoAction: {
      title: 'Ramen in Ebisu',
      amount: '6400',
      currency: 'JPY',
      paidByMemberId: 'm-you',
    },
    group,
    members,
    expenses,
    settlements: [],
  };
}

function createNightScenario(): ScenarioState {
  const groupId = 'mb1x';
  const createdAt = '2026-06-12T20:00:00Z';
  const members: GroupMember[] = [
    makeMember('m-you', groupId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-alex', groupId, 'Alex', 'member', 'venmo', '@alex-rivera', createdAt),
    makeMember('m-priya', groupId, 'Priya', 'member', 'venmo', '@priya-patel', createdAt),
    makeMember('m-devon', groupId, 'Devon', 'member', 'cashapp', '$devon-m', createdAt),
  ];
  const memberMap = new Map(members.map((m) => [m.id, m]));
  const allIds = members.map((m) => m.id);

  const jazzExpense = buildSeedExpense({
    id: 'exp-night-3',
    groupId,
    title: 'Jazz club cover',
    date: '2026-06-12',
    createdAt: '2026-06-12T22:15:00Z',
    payerId: 'm-devon',
    currency: 'USD',
    amountMinor: 8000,
    splitType: 'exact',
    memberMap,
    allMemberIds: allIds,
    exactShares: { 'm-you': 2500, 'm-alex': 2500, 'm-priya': 1500, 'm-devon': 1500 },
  });

  const jazzSettledAt = '2026-06-12T22:45:00Z';
  const youJazzSplit = jazzExpense.splits.find((sp) => sp.member_id === 'm-you');
  if (youJazzSplit) {
    youJazzSplit.settled_minor = 2500;
    youJazzSplit.settled_at = jazzSettledAt;
  }

  const settlements: Settlement[] = [
    {
      id: 'stl-night-1',
      group_id: groupId,
      from_member_id: 'm-you',
      to_member_id: 'm-devon',
      currency: 'USD',
      amount_minor: 2500,
      mode: 'expense_split',
      payment_method: 'cashapp',
      note: 'Jazz club cover',
      created_by: 'u-demo-m-you',
      created_at: jazzSettledAt,
      voided_at: null,
      allocations: [
        {
          settlement_id: 'stl-night-1',
          expense_id: jazzExpense.id,
          member_id: 'm-you',
          amount_minor: 2500,
        },
      ],
    },
  ];

  const expenses: Expense[] = [
    buildSeedExpense({
      id: 'exp-night-1',
      groupId,
      title: 'Uber home',
      date: '2026-06-12',
      createdAt: '2026-06-12T23:55:00Z',
      payerId: 'm-priya',
      currency: 'USD',
      amountMinor: 3860,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
      participantIds: ['m-you', 'm-priya', 'm-devon'],
    }),
    buildSeedExpense({
      id: 'exp-night-2',
      groupId,
      title: 'Late-night ramen',
      date: '2026-06-12',
      createdAt: '2026-06-12T23:15:00Z',
      payerId: 'm-you',
      currency: 'USD',
      amountMinor: 7450,
      splitType: 'percentage',
      memberMap,
      allMemberIds: allIds,
      bpsShares: { 'm-you': 3000, 'm-alex': 3000, 'm-priya': 2000, 'm-devon': 2000 },
    }),
    jazzExpense,
    buildSeedExpense({
      id: 'exp-night-4',
      groupId,
      title: 'Oysters & fries',
      date: '2026-06-12',
      createdAt: '2026-06-12T21:10:00Z',
      payerId: 'm-priya',
      currency: 'USD',
      amountMinor: 6725,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-night-5',
      groupId,
      title: 'Round of cocktails',
      date: '2026-06-12',
      createdAt: '2026-06-12T20:40:00Z',
      payerId: 'm-alex',
      currency: 'USD',
      amountMinor: 9200,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
  ];

  const group: Group = {
    id: groupId,
    name: 'Night Out Downtown',
    default_currency: 'USD',
    available_currencies: ['USD'],
    default_split_type: 'equal',
    simplify_debts: true,
    created_by: 'u-demo-m-you',
    created_at: createdAt,
    members,
  };

  return {
    scenarioId: 'night',
    mapScene: 'night',
    clock: '1:24',
    today: '2026-06-12',
    defaultExpenseDate: '2026-06-12',
    quickAddInitialCurrency: 'USD',
    demoAction: {
      title: 'Nightcap',
      amount: '64.00',
      currency: 'USD',
      paidByMemberId: 'm-devon',
    },
    group,
    members,
    expenses,
    settlements,
  };
}

function createCustomClubScenario(
  rawName: string,
  customId: string,
  mapScene: MapSceneId,
): ScenarioState {
  const name = rawName.trim().slice(0, 60) || 'Weekend Trip';
  const today = localTodayIso();
  const createdAt = new Date().toISOString();
  const members: GroupMember[] = [
    makeMember('m-you', customId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-maya', customId, 'Maya', 'member', 'venmo', '@maya-chen', createdAt),
    makeMember('m-alex', customId, 'Alex', 'member', 'venmo', '@alex-rivera', createdAt),
  ];

  const group: Group = {
    id: customId,
    name,
    default_currency: 'USD',
    available_currencies: ['USD', 'EUR', 'JPY', 'CAD', 'GBP'],
    default_split_type: 'equal',
    simplify_debts: true,
    created_by: 'u-demo-m-you',
    created_at: createdAt,
    members,
  };

  return {
    scenarioId: 'custom',
    mapScene,
    clock: mapScene === 'night' ? '1:24' : '9:41',
    today,
    defaultExpenseDate: today,
    quickAddInitialCurrency: 'USD',
    demoAction: null,
    group,
    members,
    expenses: [],
    settlements: [],
  };
}

function cloneScenarioState(s: ScenarioState): ScenarioState {
  return {
    ...s,
    demoAction: s.demoAction ? { ...s.demoAction } : null,
    group: {
      ...s.group,
      available_currencies: [...s.group.available_currencies],
      members: s.members.map((m) => ({ ...m })),
      total_spend_by_currency: s.group.total_spend_by_currency
        ? { ...s.group.total_spend_by_currency }
        : undefined,
    },
    members: s.members.map((m) => ({ ...m })),
    expenses: s.expenses.map((e) => ({
      ...e,
      splits: e.splits.map((sp) => ({ ...sp })),
    })),
    settlements: s.settlements.map((st) => ({
      ...st,
      allocations: st.allocations ? st.allocations.map((a) => ({ ...a })) : undefined,
    })),
  };
}

/* ── Store factory ────────────────────────────────────────────────────── */

const MAX_UNDO_DEPTH = 25;
const DEFAULT_TOAST_MS = 3800;

export function createLandingDemoStore(
  initialScenario: DemoPresetScenarioId = 'tokyo',
): LandingDemoStore {
  const presets: Record<DemoPresetScenarioId, ScenarioState> = {
    tokyo: createTokyoScenario(),
    night: createNightScenario(),
  };

  let activeState = $state<ScenarioState>(cloneScenarioState(presets[initialScenario]));
  let lastAddedExpenseId = $state<string | null>(null);
  let undoStack = $state<Array<{ state: ScenarioState; lastAddedExpenseId: string | null }>>([]);
  let toast = $state<LandingDemoToast | null>(null);

  let expSeq = 100;
  let settleSeq = 100;
  let customSeq = 0;
  let toastSeq = 0;
  let toastTimer: ReturnType<typeof setTimeout> | null = null;

  let computed = $derived.by<ComputedLedgerState>(() =>
    computeLedgerState(
      activeState.group,
      activeState.members,
      activeState.expenses,
      activeState.settlements,
      activeState.today,
    ),
  );

  let groupWithTotals = $derived.by<Group>(() => ({
    ...activeState.group,
    members: activeState.members,
    total_spend_by_currency: computed.totalSpendByCurrency,
  }));

  function persistIfPreset(): void {
    if (activeState.scenarioId === 'tokyo' || activeState.scenarioId === 'night') {
      presets[activeState.scenarioId] = cloneScenarioState(activeState);
    }
  }

  function pushUndoSnapshot(): void {
    const snap = {
      state: cloneScenarioState(activeState),
      lastAddedExpenseId,
    };
    const next = [...undoStack, snap];
    undoStack = next.length > MAX_UNDO_DEPTH ? next.slice(next.length - MAX_UNDO_DEPTH) : next;
  }

  function dismissToast(): void {
    if (toastTimer !== null) {
      clearTimeout(toastTimer);
      toastTimer = null;
    }
    toast = null;
  }

  function showToast(
    message: string,
    options: { undoable?: boolean; kind?: 'success' | 'error' | 'info'; durationMs?: number } = {},
  ): void {
    if (toastTimer !== null) {
      clearTimeout(toastTimer);
      toastTimer = null;
    }
    const id = ++toastSeq;
    const durationMs = options.durationMs ?? DEFAULT_TOAST_MS;
    toast = {
      id,
      message,
      undoable: Boolean(options.undoable),
      kind: options.kind ?? 'success',
    };
    if (durationMs > 0) {
      toastTimer = setTimeout(() => {
        if (toast?.id === id) {
          toast = null;
        }
        toastTimer = null;
      }, durationMs);
    }
  }

  function assertAllowedCurrency(cur: string): string {
    const normalized = cur.trim().toUpperCase();
    const allowed = activeState.group.available_currencies.map((c) => c.trim().toUpperCase());
    if (!allowed.includes(normalized)) {
      throw new Error(`Currency ${normalized} is not enabled for ${activeState.group.name}.`);
    }
    return normalized;
  }

  function resolveMemberOrThrow(memberId: string, roleLabel = 'Member'): GroupMember {
    const found = activeState.members.find((m) => m.id === memberId);
    if (!found) {
      throw new Error(`${roleLabel} does not belong to this group.`);
    }
    return found;
  }

  function buildExpenseSplits(
    expenseId: string,
    totalMinor: number,
    splitType: SplitType,
    splitScope: SplitScope | undefined,
    rawSplits: CreateExpenseInput['splits'],
    existingSplitsByMember?: Map<string, ExpenseSplit>,
  ): { splits: ExpenseSplit[]; splitScope: SplitScope } {
    const memberById = new Map(activeState.members.map((m) => [m.id, m]));
    const allMemberIds = activeState.members.map((m) => m.id);

    for (const item of rawSplits) {
      if (!memberById.has(item.member_id)) {
        throw new Error(`Participant "${item.member_id}" is not a member of this group.`);
      }
    }

    let shareMap: Record<string, number>;
    let inputMap: Record<string, number> | null = null;
    let resolvedScope: SplitScope = splitScope ?? 'selected_members';

    if (splitType === 'equal') {
      const ids =
        rawSplits.length > 0 ? rawSplits.map((s) => s.member_id) : allMemberIds;
      shareMap = splitEqualMinor(totalMinor, ids);
      if (!splitScope) {
        const idSet = new Set(ids);
        resolvedScope =
          ids.length === allMemberIds.length && allMemberIds.every((id) => idSet.has(id))
            ? 'all_group'
            : 'selected_members';
      }
    } else if (splitType === 'exact') {
      const exact: Record<string, number> = {};
      for (const s of rawSplits) {
        const val = s.share_minor ?? s.input_value_minor ?? 0;
        exact[s.member_id] = val;
      }
      shareMap = splitExactMinor(totalMinor, exact);
      inputMap = exact;
      resolvedScope = 'selected_members';
    } else if (splitType === 'percentage') {
      const bps: Record<string, number> = {};
      for (const s of rawSplits) {
        const val = s.input_value_minor ?? 0;
        bps[s.member_id] = val;
      }
      shareMap = splitPercentMinor(totalMinor, bps);
      inputMap = bps;
      resolvedScope = 'selected_members';
    } else {
      throw new Error(`Unsupported split type "${String(splitType)}".`);
    }

    const splits: ExpenseSplit[] = Object.keys(shareMap)
      .sort(cmpCodepoint)
      .map((memberId) => {
        const prev = existingSplitsByMember?.get(memberId);
        return {
          expense_id: expenseId,
          member_id: memberId,
          share_minor: shareMap[memberId],
          input_value_minor: inputMap ? (inputMap[memberId] ?? null) : null,
          settled_minor: prev?.settled_minor ?? 0,
          settled_at: prev?.settled_at ?? null,
          member_name: memberById.get(memberId)?.display_name ?? 'Member',
        };
      });

    return { splits, splitScope: resolvedScope };
  }

  function expenseHasActiveSettlements(expense: Expense): boolean {
    if (expense.splits.some((sp) => sp.settled_minor > 0)) {
      return true;
    }
    return activeState.settlements.some(
      (st) =>
        !st.voided_at &&
        (st.allocations ?? []).some((alloc) => alloc.expense_id === expense.id && alloc.amount_minor > 0),
    );
  }

  function switchScenario(
    id: DemoPresetScenarioId,
    options: { reset?: boolean } = {},
  ): void {
    persistIfPreset();
    if (options.reset) {
      presets[id] = id === 'tokyo' ? createTokyoScenario() : createNightScenario();
    }
    activeState = cloneScenarioState(presets[id]);
    lastAddedExpenseId = null;
    undoStack = [];
    dismissToast();
  }

  function resetScenario(target?: DemoPresetScenarioId): void {
    const resolvedTarget: DemoPresetScenarioId =
      target ??
      (activeState.scenarioId === 'tokyo' || activeState.scenarioId === 'night'
        ? activeState.scenarioId
        : activeState.mapScene);
    presets[resolvedTarget] =
      resolvedTarget === 'tokyo' ? createTokyoScenario() : createNightScenario();
    activeState = cloneScenarioState(presets[resolvedTarget]);
    lastAddedExpenseId = null;
    undoStack = [];
    dismissToast();
  }

  function startCustomClub(name: string): void {
    persistIfPreset();
    const customId = `custom-${++customSeq}`;
    activeState = createCustomClubScenario(name, customId, activeState.mapScene);
    lastAddedExpenseId = null;
    undoStack = [];
    dismissToast();
  }

  function addExpense(input: CreateExpenseInput): Expense {
    const title = (input.title ?? '').trim();
    if (!title) {
      throw new Error('Give the expense a title.');
    }

    const paidCurrency = assertAllowedCurrency(input.paid_currency);
    const settleCurrency = assertAllowedCurrency(input.settle_currency || paidCurrency);

    assertPositiveMinor(input.paid_amount_minor, 'Paid amount');
    const settleAmountMinor = input.settle_amount_minor ?? input.paid_amount_minor;
    assertPositiveMinor(settleAmountMinor, 'Settlement amount');

    resolveMemberOrThrow(input.paid_by_member_id, 'Payer');

    const expenseId = `exp-demo-${++expSeq}`;
    const { splits, splitScope } = buildExpenseSplits(
      expenseId,
      settleAmountMinor,
      input.split_type,
      input.split_scope,
      input.splits ?? [],
    );

    const nowIso = new Date().toISOString();
    const expense: Expense = {
      id: expenseId,
      group_id: activeState.group.id,
      title,
      paid_currency: paidCurrency,
      paid_amount_minor: input.paid_amount_minor,
      settle_currency: settleCurrency,
      settle_amount_minor: settleAmountMinor,
      fx_rate_micros: input.fx_rate_micros ?? null,
      fx_source: input.fx_source ?? null,
      paid_by_member_id: input.paid_by_member_id,
      split_type: input.split_type,
      split_scope: splitScope,
      expense_date: input.expense_date?.trim() || activeState.defaultExpenseDate,
      created_by: 'u-demo-m-you',
      created_at: nowIso,
      updated_at: nowIso,
      deleted_at: null,
      splits,
    };

    const nextExpenses = [expense, ...activeState.expenses];
    // Verify ledger conservation before committing.
    computeLedgerState(
      activeState.group,
      activeState.members,
      nextExpenses,
      activeState.settlements,
      activeState.today,
    );

    pushUndoSnapshot();
    activeState = {
      ...activeState,
      expenses: nextExpenses,
    };
    lastAddedExpenseId = expense.id;
    persistIfPreset();
    showToast(`Added ${title}`, { undoable: true, kind: 'success' });
    return expense;
  }

  function updateExpense(id: string, input: UpdateExpenseInput): Expense {
    const idx = activeState.expenses.findIndex((e) => e.id === id && !e.deleted_at);
    if (idx === -1) {
      throw new Error('Expense not found.');
    }
    const existing = activeState.expenses[idx];
    const hasSettlements = expenseHasActiveSettlements(existing);

    const title = input.title !== undefined ? input.title.trim() : existing.title;
    if (!title) {
      throw new Error('Expense title cannot be empty.');
    }

    const paidCurrency =
      input.paid_currency !== undefined
        ? assertAllowedCurrency(input.paid_currency)
        : existing.paid_currency;
    const settleCurrency =
      input.settle_currency !== undefined
        ? assertAllowedCurrency(input.settle_currency)
        : input.paid_currency !== undefined && existing.settle_currency === existing.paid_currency
          ? paidCurrency
          : existing.settle_currency;

    const paidAmountMinor =
      input.paid_amount_minor !== undefined ? input.paid_amount_minor : existing.paid_amount_minor;
    const settleAmountMinor =
      input.settle_amount_minor !== undefined
        ? input.settle_amount_minor
        : input.paid_amount_minor !== undefined &&
            existing.settle_amount_minor === existing.paid_amount_minor
          ? paidAmountMinor
          : existing.settle_amount_minor;

    assertPositiveMinor(paidAmountMinor, 'Paid amount');
    assertPositiveMinor(settleAmountMinor, 'Settlement amount');

    const paidByMemberId =
      input.paid_by_member_id !== undefined ? input.paid_by_member_id : existing.paid_by_member_id;
    resolveMemberOrThrow(paidByMemberId, 'Payer');

    if (hasSettlements) {
      if (paidByMemberId !== existing.paid_by_member_id) {
        throw new Error('Expense has recorded settlements; payer cannot be changed.');
      }
      if (settleCurrency !== existing.settle_currency) {
        throw new Error('Expense has recorded settlements; currency cannot be changed.');
      }
    }

    const splitType = input.split_type ?? existing.split_type;
    const existingSplitsByMember = new Map(existing.splits.map((sp) => [sp.member_id, sp]));

    let nextSplits = existing.splits.map((sp) => ({ ...sp }));
    let nextSplitScope = input.split_scope ?? existing.split_scope;

    const needsSplitRecompute =
      input.splits !== undefined ||
      input.split_type !== undefined ||
      input.split_scope !== undefined ||
      settleAmountMinor !== existing.settle_amount_minor;

    if (needsSplitRecompute) {
      const splitInputs =
        input.splits ??
        existing.splits.map((sp) => ({
          member_id: sp.member_id,
          share_minor: sp.share_minor,
          input_value_minor: sp.input_value_minor ?? undefined,
        }));

      const built = buildExpenseSplits(
        existing.id,
        settleAmountMinor,
        splitType,
        input.split_scope ?? (input.split_type === 'equal' ? existing.split_scope : undefined),
        splitInputs,
        existingSplitsByMember,
      );
      nextSplits = built.splits;
      nextSplitScope = built.splitScope;
    }

    // Never silently clamp settled_minor: reject dropping settled participants or lowering share below settled_minor.
    if (hasSettlements) {
      const nextByMember = new Map(nextSplits.map((sp) => [sp.member_id, sp]));
      for (const oldSp of existing.splits) {
        if (oldSp.settled_minor <= 0) continue;
        const newSp = nextByMember.get(oldSp.member_id);
        if (!newSp) {
          throw new Error(
            'Expense has recorded settlements; settled participants cannot be removed.',
          );
        }
        if (newSp.share_minor < oldSp.settled_minor) {
          throw new Error(
            `Expense has recorded settlements; share cannot be lower than ${formatMinor(oldSp.settled_minor, settleCurrency)}.`,
          );
        }
        newSp.settled_minor = oldSp.settled_minor;
        newSp.settled_at =
          newSp.settled_minor >= newSp.share_minor ? (oldSp.settled_at ?? new Date().toISOString()) : null;
      }
    }

    const updated: Expense = {
      ...existing,
      title,
      paid_currency: paidCurrency,
      paid_amount_minor: paidAmountMinor,
      settle_currency: settleCurrency,
      settle_amount_minor: settleAmountMinor,
      fx_rate_micros:
        input.fx_rate_micros !== undefined ? input.fx_rate_micros : existing.fx_rate_micros,
      fx_source: input.fx_source !== undefined ? input.fx_source : existing.fx_source,
      paid_by_member_id: paidByMemberId,
      split_type: splitType,
      split_scope: nextSplitScope,
      expense_date:
        input.expense_date !== undefined ? input.expense_date.trim() : existing.expense_date,
      updated_at: new Date().toISOString(),
      splits: nextSplits,
    };

    const nextExpenses = activeState.expenses.map((e, i) => (i === idx ? updated : e));
    computeLedgerState(
      activeState.group,
      activeState.members,
      nextExpenses,
      activeState.settlements,
      activeState.today,
    );

    pushUndoSnapshot();
    activeState = {
      ...activeState,
      expenses: nextExpenses,
    };
    persistIfPreset();
    showToast(`Updated ${updated.title}`, { undoable: true, kind: 'success' });
    return updated;
  }

  function deleteExpense(id: string): void {
    const existing = activeState.expenses.find((e) => e.id === id && !e.deleted_at);
    if (!existing) {
      throw new Error('Expense not found.');
    }
    if (expenseHasActiveSettlements(existing)) {
      throw new Error(
        'Cannot delete an expense with recorded settlements. Void the settlement first.',
      );
    }

    const nextExpenses = activeState.expenses.filter((e) => e.id !== id);
    computeLedgerState(
      activeState.group,
      activeState.members,
      nextExpenses,
      activeState.settlements,
      activeState.today,
    );

    pushUndoSnapshot();
    activeState = {
      ...activeState,
      expenses: nextExpenses,
    };
    if (lastAddedExpenseId === id) {
      lastAddedExpenseId = null;
    }
    persistIfPreset();
    showToast(`Deleted ${existing.title}`, { undoable: true, kind: 'success' });
  }

  function recordSettlement(input: CreateSettlementInput): Settlement {
    const fromMember = resolveMemberOrThrow(input.from_member_id, 'Payer');
    const currentLedger = computed;
    const nowIso = new Date().toISOString();
    const settlementId = `stl-demo-${++settleSeq}`;

    let toMemberId: string;
    let currency: string;
    let amountMinor: number;
    let allocations: SettlementSplitAllocation[] = [];
    let nextExpenses = activeState.expenses.map((e) => ({
      ...e,
      splits: e.splits.map((sp) => ({ ...sp })),
    }));

    if (input.mode === 'expense_split') {
      if (!input.expense_id) {
        throw new Error('An expense ID is required to settle an expense share.');
      }
      const exp = nextExpenses.find((e) => e.id === input.expense_id && !e.deleted_at);
      if (!exp) {
        throw new Error('Expense not found.');
      }
      toMemberId = input.to_member_id || exp.paid_by_member_id;
      if (toMemberId !== exp.paid_by_member_id) {
        throw new Error('Expense share settlement must pay the member who paid for the expense.');
      }
      if (toMemberId === fromMember.id) {
        throw new Error('Cannot record a settlement to yourself.');
      }

      const targetSplit = exp.splits.find((sp) => sp.member_id === fromMember.id);
      if (!targetSplit) {
        throw new Error(`${fromMember.display_name} does not have a share on this expense.`);
      }

      currency = exp.settle_currency.trim().toUpperCase();
      const remaining = targetSplit.share_minor - targetSplit.settled_minor;
      if (remaining <= 0) {
        throw new Error('This expense share is already settled.');
      }

      const curLedger = currentLedger.memberLedgerByCurrency[currency];
      const netFrom = curLedger?.[fromMember.id]?.net_minor ?? 0;
      const netTo = curLedger?.[toMemberId]?.net_minor ?? 0;
      const unallocFrom = currentLedger.unallocatedByCurrency[currency]?.[fromMember.id] ?? 0;

      if (netFrom >= 0 && (netTo <= 0 || unallocFrom > 0)) {
        throw new Error(
          `No remaining net balance owed in ${currency} — already offset by group balances.`,
        );
      }

      const netCap = netFrom < 0 && -netFrom < remaining ? -netFrom : remaining;
      amountMinor = input.amount_minor ?? netCap;
      assertPositiveMinor(amountMinor, 'Settlement amount');

      if (amountMinor > remaining) {
        throw new Error(
          `Settlement exceeds remaining share of ${formatMinor(remaining, currency)}.`,
        );
      }
      if (netFrom < 0 && amountMinor > -netFrom) {
        throw new Error(
          `Settlement exceeds remaining net balance of ${formatMinor(-netFrom, currency)}.`,
        );
      }

      targetSplit.settled_minor += amountMinor;
      if (targetSplit.settled_minor >= targetSplit.share_minor) {
        targetSplit.settled_at = nowIso;
      }

      allocations = [
        {
          settlement_id: settlementId,
          expense_id: exp.id,
          member_id: fromMember.id,
          amount_minor: amountMinor,
        },
      ];
    } else {
      if (!input.to_member_id) {
        throw new Error('Recipient member is required.');
      }
      toMemberId = input.to_member_id;
      if (toMemberId === fromMember.id) {
        throw new Error('Cannot record a settlement to yourself.');
      }
      const toMemberCheck = resolveMemberOrThrow(toMemberId, 'Recipient');

      currency = (input.currency || activeState.group.default_currency).trim().toUpperCase();
      const curLedger = currentLedger.memberLedgerByCurrency[currency];
      if (!curLedger) {
        throw new Error(`No outstanding balance in ${currency}.`);
      }

      let maxCap: number;
      if (activeState.group.simplify_debts) {
        const netFrom = curLedger[fromMember.id]?.net_minor ?? 0;
        const netTo = curLedger[toMemberId]?.net_minor ?? 0;
        if (netFrom >= 0) {
          throw new Error(`${fromMember.display_name} does not owe anything in ${currency}.`);
        }
        if (netTo <= 0) {
          throw new Error(`${toMemberCheck.display_name} is not owed anything in ${currency}.`);
        }
        maxCap = Math.min(-netFrom, netTo);
      } else {
        const pairNet = currentLedger.directDebtByCurrency[currency];
        const directDebt =
          cmpCodepoint(fromMember.id, toMemberId) < 0
            ? (pairNet?.get(makePairKey(fromMember.id, toMemberId)) ?? 0)
            : -(pairNet?.get(makePairKey(toMemberId, fromMember.id)) ?? 0);
        if (directDebt <= 0) {
          throw new Error(`No balance owed to ${toMemberCheck.display_name} in ${currency}.`);
        }
        maxCap = directDebt;
      }

      amountMinor = input.amount_minor ?? maxCap;
      assertPositiveMinor(amountMinor, 'Settlement amount');

      if (amountMinor > maxCap) {
        throw new Error(
          `That's more than the ${formatMinor(maxCap, currency)} owed.`,
        );
      }

      const rawAllocs = allocatePairwiseSettlement(
        nextExpenses,
        fromMember.id,
        toMemberId,
        currency,
        amountMinor,
      );

      for (const alloc of rawAllocs) {
        const exp = nextExpenses.find((e) => e.id === alloc.expense_id);
        const sp = exp?.splits.find((s) => s.member_id === alloc.member_id);
        if (sp) {
          sp.settled_minor += alloc.amount_minor;
          if (sp.settled_minor >= sp.share_minor) {
            sp.settled_at = nowIso;
          }
        }
        allocations.push({
          settlement_id: settlementId,
          expense_id: alloc.expense_id,
          member_id: alloc.member_id,
          amount_minor: alloc.amount_minor,
        });
      }
    }

    const toMember = resolveMemberOrThrow(toMemberId, 'Recipient');

    const settlement: Settlement = {
      id: settlementId,
      group_id: activeState.group.id,
      from_member_id: fromMember.id,
      to_member_id: toMember.id,
      currency,
      amount_minor: amountMinor,
      mode: input.mode,
      payment_method: input.payment_method,
      note: input.note?.trim() || null,
      created_by: 'u-demo-m-you',
      created_at: nowIso,
      voided_at: null,
      allocations,
    };

    const nextSettlements = [settlement, ...activeState.settlements];
    computeLedgerState(
      activeState.group,
      activeState.members,
      nextExpenses,
      nextSettlements,
      activeState.today,
    );

    pushUndoSnapshot();
    activeState = {
      ...activeState,
      expenses: nextExpenses,
      settlements: nextSettlements,
    };
    persistIfPreset();

    const toLabel = toMember.id === 'm-you' ? 'you' : toMember.display_name;
    showToast(
      `${fromMember.display_name} paid ${toLabel} ${formatMinor(amountMinor, currency)}`,
      { undoable: true, kind: 'success' },
    );

    return settlement;
  }

  function voidSettlement(id: string): void {
    const idx = activeState.settlements.findIndex((s) => s.id === id && !s.voided_at);
    if (idx === -1) {
      throw new Error('Settlement not found or already voided.');
    }
    const target = activeState.settlements[idx];
    const nowIso = new Date().toISOString();

    const nextExpenses = activeState.expenses.map((e) => ({
      ...e,
      splits: e.splits.map((sp) => ({ ...sp })),
    }));

    for (const alloc of target.allocations ?? []) {
      const exp = nextExpenses.find((e) => e.id === alloc.expense_id);
      const sp = exp?.splits.find((s) => s.member_id === alloc.member_id);
      if (sp) {
        sp.settled_minor = Math.max(0, sp.settled_minor - alloc.amount_minor);
        if (sp.settled_minor < sp.share_minor) {
          sp.settled_at = null;
        }
      }
    }

    const nextSettlements = activeState.settlements.map((s, i) =>
      i === idx ? { ...s, voided_at: nowIso } : s,
    );

    computeLedgerState(
      activeState.group,
      activeState.members,
      nextExpenses,
      nextSettlements,
      activeState.today,
    );

    pushUndoSnapshot();
    activeState = {
      ...activeState,
      expenses: nextExpenses,
      settlements: nextSettlements,
    };
    persistIfPreset();
    showToast('Settlement voided', { undoable: true, kind: 'info' });
  }

  function undo(): void {
    if (undoStack.length === 0) return;
    const prev = undoStack[undoStack.length - 1];
    undoStack = undoStack.slice(0, -1);
    activeState = cloneScenarioState(prev.state);
    lastAddedExpenseId = prev.lastAddedExpenseId;
    persistIfPreset();
    dismissToast();
  }

  function clearLastAddedHighlight(): void {
    lastAddedExpenseId = null;
  }

  function destroy(): void {
    dismissToast();
  }

  return {
    get scenarioId() {
      return activeState.scenarioId;
    },
    get scenarioEmoji() {
      return activeState.scenarioId === 'tokyo'
        ? '🗼'
        : activeState.scenarioId === 'night'
          ? '🍸'
          : '✨';
    },
    get mapScene() {
      return activeState.mapScene;
    },
    get clock() {
      return activeState.clock;
    },
    get today() {
      return activeState.today;
    },
    get defaultExpenseDate() {
      return activeState.defaultExpenseDate;
    },
    get quickAddInitialCurrency() {
      return activeState.quickAddInitialCurrency;
    },
    get demoAction() {
      return activeState.demoAction;
    },
    get group() {
      return groupWithTotals;
    },
    get members() {
      return activeState.members;
    },
    get currentMemberId() {
      return 'm-you';
    },
    get currentUserId() {
      return 'u-demo-m-you';
    },
    get expenses() {
      return activeState.expenses;
    },
    get settlements() {
      return activeState.settlements;
    },
    get balances() {
      return computed.balances;
    },
    get memberLedgerByCurrency() {
      return computed.memberLedgerByCurrency;
    },
    get totalSpendByCurrency() {
      return computed.totalSpendByCurrency;
    },
    get lastAddedExpenseId() {
      return lastAddedExpenseId;
    },
    get canUndo() {
      return undoStack.length > 0;
    },
    get toast() {
      return toast;
    },

    switchScenario,
    resetScenario,
    startCustomClub,
    addExpense,
    updateExpense,
    deleteExpense,
    recordSettlement,
    voidSettlement,
    undo,
    clearLastAddedHighlight,
    showToast,
    dismissToast,
    destroy,
  };
}

// Re-export currency utilities so landing consumers stay in lockstep on integer money parsing/formatting.
export { formatMinor, parseToMinor };
