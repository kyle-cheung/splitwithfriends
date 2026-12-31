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
  SplitScope,
  SplitType,
  SuggestedTransfer,
  UnifiedBalancesSummary,
  UnifiedCurrencyNet,
  UnifiedMemberSummary,
  UnifiedOwedByItem,
  UnifiedOwesItem,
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

export interface SimpleTransfer {
  from_member_id: string;
  to_member_id: string;
  currency: string;
  amount_minor: number;
}

/** Settlement failure carrying the same code the API returns. */
export class DemoSettlementError extends Error {
  constructor(
    readonly code: 'ALREADY_SETTLED' | 'OVERPAYMENT',
    message: string,
  ) {
    super(message);
    this.name = 'DemoSettlementError';
  }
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

export function currencyDecimals(currency: string): 0 | 2 {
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

/* ── Balance ledger computation ───────────────────────────────────────── */

/** `paid_minor` is derived from settlements on read, so stored splits leave it out. */
type StoredSplit = Omit<ExpenseSplit, 'paid_minor'>;
type StoredExpense = Omit<Expense, 'splits'> & { splits: StoredSplit[] };

/** Fills in what each member already paid the current payer for this expense. */
function withPaidMinor(expense: StoredExpense, settlements: readonly Settlement[]): Expense {
  const payments = settlements.filter(
    (st) =>
      !st.voided_at &&
      st.expense_id === expense.id &&
      st.to_member_id === expense.paid_by_member_id &&
      st.currency === expense.settle_currency,
  );
  return {
    ...expense,
    splits: expense.splits.map((sp) => ({
      ...sp,
      paid_minor: payments
        .filter((st) => st.from_member_id === sp.member_id)
        .reduce((sum, st) => sum + st.amount_minor, 0),
    })),
  };
}

interface ComputedLedgerState {
  balances: GroupBalancesResponse;
  /** currency -> member -> `paid - shares + sent - received` */
  netsByCurrency: Record<string, Record<string, number>>;
  totalSpendByCurrency: Record<string, number>;
}

function computeLedgerState(
  group: Group,
  members: readonly GroupMember[],
  expenses: readonly StoredExpense[],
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

  interface CurrencyAcc {
    totalSpendMinor: number;
    nets: Record<string, number>;
  }

  const accumulators = new Map<string, CurrencyAcc>();
  const getAcc = (rawCur: string): CurrencyAcc => {
    const cur = rawCur.trim().toUpperCase();
    let acc = accumulators.get(cur);
    if (!acc) {
      acc = { totalSpendMinor: 0, nets: Object.fromEntries(memberIds.map((id) => [id, 0])) };
      accumulators.set(cur, acc);
    }
    return acc;
  };

  for (const exp of expenses) {
    if (exp.deleted_at) continue;
    const acc = getAcc(exp.settle_currency);
    acc.totalSpendMinor += exp.settle_amount_minor;
    acc.nets[exp.paid_by_member_id] += exp.settle_amount_minor;
    for (const sp of exp.splits) {
      acc.nets[sp.member_id] -= sp.share_minor;
    }
  }

  for (const st of settlements) {
    if (st.voided_at) continue;
    const { nets } = getAcc(st.currency);
    nets[st.from_member_id] += st.amount_minor;
    nets[st.to_member_id] -= st.amount_minor;
  }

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

  const enrichTransfer = (t: SimpleTransfer): SuggestedTransfer => {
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
    };
  };

  const currencySections: CurrencyBalances[] = [];
  const netsByCurrency: Record<string, Record<string, number>> = {};
  const totalSpendByCurrency: Record<string, number> = {};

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
    const netByMember = acc.nets;
    netsByCurrency[cur] = netByMember;
    if (acc.totalSpendMinor > 0) {
      totalSpendByCurrency[cur] = acc.totalSpendMinor;
    }

    // Throws if the nets don't sum to zero.
    const transfers = computeSimplifiedTransfers(cur, netByMember).map(enrichTransfer);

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

    currencySections.push({
      currency: cur,
      total_spend_minor: acc.totalSpendMinor,
      total_spend_formatted: formatMinor(acc.totalSpendMinor, cur),
      member_balances: memberBalances,
      transfers,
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

    for (const tr of transfers) {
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
      currencies: currencySections,
      unified_summary: unifiedSummary,
    },
    netsByCurrency,
    totalSpendByCurrency,
  };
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
  expenses: StoredExpense[];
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
}): StoredExpense {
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

  const splits: StoredSplit[] = Object.keys(shareMap)
    .sort(cmpCodepoint)
    .map((memberId) => ({
      expense_id: opts.id,
      member_id: memberId,
      share_minor: shareMap[memberId],
      input_value_minor: inputMap ? (inputMap[memberId] ?? null) : null,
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

  const expenses: StoredExpense[] = [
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

  const settlements: Settlement[] = [
    {
      id: 'stl-night-1',
      group_id: groupId,
      from_member_id: 'm-you',
      to_member_id: 'm-devon',
      currency: 'USD',
      amount_minor: 2500,
      expense_id: 'exp-night-3',
      payment_method: 'cashapp',
      note: 'Jazz club cover',
      created_by: 'u-demo-m-you',
      created_at: '2026-06-12T22:45:00Z',
      voided_at: null,
    },
  ];

  const expenses: StoredExpense[] = [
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
    settlements: s.settlements.map((st) => ({ ...st })),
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

  let expensesWithPaid = $derived(
    activeState.expenses.map((e) => withPaidMinor(e, activeState.settlements)),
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
  ): { splits: StoredSplit[]; splitScope: SplitScope } {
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

    const splits: StoredSplit[] = Object.keys(shareMap)
      .sort(cmpCodepoint)
      .map((memberId) => ({
        expense_id: expenseId,
        member_id: memberId,
        share_minor: shareMap[memberId],
        input_value_minor: inputMap ? (inputMap[memberId] ?? null) : null,
        member_name: memberById.get(memberId)?.display_name ?? 'Member',
      }));

    return { splits, splitScope: resolvedScope };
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
    const expense: StoredExpense = {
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
    return withPaidMinor(expense, activeState.settlements);
  }

  function updateExpense(id: string, input: UpdateExpenseInput): Expense {
    const idx = activeState.expenses.findIndex((e) => e.id === id && !e.deleted_at);
    if (idx === -1) {
      throw new Error('Expense not found.');
    }
    const existing = activeState.expenses[idx];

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

    const splitType = input.split_type ?? existing.split_type;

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
      );
      nextSplits = built.splits;
      nextSplitScope = built.splitScope;
    }

    const updated: StoredExpense = {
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
    return withPaidMinor(updated, activeState.settlements);
  }

  function deleteExpense(id: string): void {
    const existing = activeState.expenses.find((e) => e.id === id && !e.deleted_at);
    if (!existing) {
      throw new Error('Expense not found.');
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
    const inputCurrency = input.currency?.trim().toUpperCase();
    const expense = input.expense_id
      ? expensesWithPaid.find((e) => e.id === input.expense_id && !e.deleted_at)
      : undefined;
    if (input.expense_id && !expense) {
      throw new Error('Expense not found.');
    }

    const toMemberId = expense ? expense.paid_by_member_id : (input.to_member_id ?? '');
    const currency = expense?.settle_currency ?? inputCurrency ?? activeState.group.default_currency;
    if (expense && input.to_member_id && input.to_member_id !== toMemberId) {
      throw new Error('A payment for an expense must go to the member who paid for it.');
    }
    if (expense && inputCurrency && inputCurrency !== currency) {
      throw new Error(`A payment for this expense must be in ${currency}.`);
    }
    const toMember = resolveMemberOrThrow(toMemberId, 'Recipient');
    if (toMember.id === fromMember.id) {
      throw new Error('Cannot record a settlement to yourself.');
    }

    let maxAllowed: number;
    if (expense) {
      const split = expense.splits.find((sp) => sp.member_id === fromMember.id);
      if (!split) {
        throw new Error(`${fromMember.display_name} does not have a share on this expense.`);
      }
      maxAllowed = split.share_minor - split.paid_minor;
    } else {
      const nets = computed.netsByCurrency[currency] ?? {};
      maxAllowed = Math.min(-(nets[fromMember.id] ?? 0), nets[toMember.id] ?? 0);
    }
    if (maxAllowed <= 0) {
      throw new DemoSettlementError('ALREADY_SETTLED', 'Nothing left to pay.');
    }
    const amountMinor = input.amount_minor ?? maxAllowed;
    assertPositiveMinor(amountMinor, 'Settlement amount');
    if (amountMinor > maxAllowed) {
      throw new DemoSettlementError(
        'OVERPAYMENT',
        `That's more than the ${formatMinor(maxAllowed, currency)} left to pay.`,
      );
    }

    const settlement: Settlement = {
      id: `stl-demo-${++settleSeq}`,
      group_id: activeState.group.id,
      from_member_id: fromMember.id,
      to_member_id: toMember.id,
      currency,
      amount_minor: amountMinor,
      expense_id: expense?.id ?? null,
      payment_method: input.payment_method,
      note: input.note?.trim() || null,
      created_by: 'u-demo-m-you',
      created_at: new Date().toISOString(),
      voided_at: null,
    };

    pushUndoSnapshot();
    activeState = { ...activeState, settlements: [settlement, ...activeState.settlements] };
    persistIfPreset();

    const toLabel = toMember.id === 'm-you' ? 'you' : toMember.display_name;
    showToast(
      `${fromMember.display_name} paid ${toLabel} ${formatMinor(amountMinor, currency)}`,
      { undoable: true, kind: 'success' },
    );
    return settlement;
  }

  function voidSettlement(id: string): void {
    if (!activeState.settlements.some((s) => s.id === id && !s.voided_at)) {
      throw new Error('Settlement not found or already voided.');
    }
    const voidedAt = new Date().toISOString();

    pushUndoSnapshot();
    activeState = {
      ...activeState,
      settlements: activeState.settlements.map((s) =>
        s.id === id ? { ...s, voided_at: voidedAt } : s,
      ),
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
      return expensesWithPaid;
    },
    get settlements() {
      return activeState.settlements;
    },
    get balances() {
      return computed.balances;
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
