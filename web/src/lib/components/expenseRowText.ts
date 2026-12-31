import { formatMinor } from '../currency';
import { isFullyPaid } from '../payments';
import type { Expense, ExpenseSplit, GroupMember } from '../types';

/**
 * Wording of the phone's expense row. "Lent" describes one expense only, whatever people have paid back since. Who
 * owes whom overall belongs to BalancesPanel, so these rows never say "owe", "owed" or "unpaid".
 */
export interface ExpenseRowText {
  /** Reads `before name after amount`. The name stands alone because it's the part that may be cut short. */
  before: string;
  name: string;
  after: string;
  amountMinor: number | null;
  tone: 'lent' | 'borrowed' | 'neutral';
  /** The viewer's side of the expense is settled: their share, or everyone else's if they paid. */
  paid: boolean;
  /** Paid so far toward the viewer's share, when that isn't all of it. */
  partlyPaidMinor: number | null;
}

export const ITEMS_UNCLAIMED = 'Some items unclaimed';

export function hasUnclaimedItems(expense: Expense): boolean {
  if (expense.split_type !== 'itemized') return false;
  return (expense.unclaimed_item_count ?? expense.unclaimed_minor ?? 0) > 0;
}

/** First names by member id, or full names for people whose first name is shared. */
export function buildRowNames(members: GroupMember[]): Map<string, string> {
  const firstName = (m: GroupMember) => m.display_name.trim().split(/\s+/)[0];
  const counts = new Map<string, number>();
  for (const m of members) {
    const key = firstName(m).toLowerCase();
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return new Map(
    members.map((m) => [
      m.id,
      counts.get(firstName(m).toLowerCase()) === 1 ? firstName(m) : m.display_name.trim(),
    ]),
  );
}

export function expenseRowText(expense: Expense, viewerId: string | null, payerName: string): ExpenseRowText {
  const nothing: ExpenseRowText = {
    before: '',
    name: '',
    after: '',
    amountMinor: null,
    tone: 'lent',
    paid: false,
    partlyPaidMinor: null,
  };
  if (viewerId === null) return { ...nothing, before: 'Paid by', name: payerName };

  const splits = expense.splits ?? [];
  if (viewerId === expense.paid_by_member_id) {
    const others = splits.filter((s) => s.member_id !== viewerId && s.share_minor > 0);
    if (others.length === 0) {
      return { ...nothing, before: hasUnclaimedItems(expense) ? ITEMS_UNCLAIMED : 'You paid for yourself' };
    }
    const paid = others.every(isFullyPaid);
    return {
      ...nothing,
      before: 'You lent',
      amountMinor: others.reduce((sum, s) => sum + s.share_minor, 0),
      tone: paid ? 'neutral' : 'lent',
      paid,
    };
  }

  const mine = splits.find((s) => s.member_id === viewerId);
  if (!mine || mine.share_minor === 0) {
    // While items are left, the viewer may still pick theirs.
    if (hasUnclaimedItems(expense)) return { ...nothing, before: ITEMS_UNCLAIMED };
    if (!mine) return { ...nothing, before: 'You weren’t in this split' };
    return { ...nothing, before: 'Your part was', amountMinor: 0, tone: 'neutral' };
  }
  const paid = isFullyPaid(mine);
  return {
    ...nothing,
    name: payerName,
    after: 'lent you',
    amountMinor: mine.share_minor,
    tone: paid ? 'neutral' : 'borrowed',
    paid,
    partlyPaidMinor: !paid && mine.paid_minor > 0 ? mine.paid_minor : null,
  };
}

/** "Paid ✓", "$10.00 paid", or null when nothing was paid for this expense specifically. */
export function formatPaidLabel(split: ExpenseSplit, currency: string): string | null {
  if (split.paid_minor <= 0) return null;
  return isFullyPaid(split) ? 'Paid ✓' : `${formatMinor(split.paid_minor, currency)} paid`;
}

/**
 * The desktop table's `Your share` cell: an unsigned amount over a quiet label, plus a hover title with the whole
 * breakdown. Like the phone row, it describes this one expense and never says "owe", "owed" or "unpaid".
 */
export interface DesktopShareCell {
  /** Formatted amount, or null to show `—`. */
  amount: string | null;
  amountTone: 'lent' | 'borrowed' | 'muted';
  /** The lender's name, shown before `label` and cut short before it is, so `lent` always stays visible. */
  labelName: string | null;
  label: string | null;
  labelTone: 'paid' | 'muted' | 'warn';
  title: string;
}

export function desktopShareCell(
  expense: Expense,
  viewerId: string | null,
  names: Map<string, string>,
): DesktopShareCell {
  const cur = expense.settle_currency;
  const payerName = names.get(expense.paid_by_member_id) ?? 'Someone';
  const unclaimed = hasUnclaimedItems(expense)
    ? ` · ${formatMinor(expense.unclaimed_minor ?? 0, expense.paid_currency)} unclaimed`
    : '';
  const empty = { amount: null, amountTone: 'muted', labelName: null, label: null, labelTone: 'muted' } as const;

  if (viewerId === null) {
    return { ...empty, title: `${payerName} paid ${formatMinor(expense.settle_amount_minor, cur)}` };
  }

  const splits = expense.splits ?? [];
  if (viewerId === expense.paid_by_member_id) {
    return payerShareCell(expense, splits, viewerId, unclaimed);
  }

  const paidTitle = `${payerName} paid ${formatMinor(expense.settle_amount_minor, cur)}`;
  const mine = splits.find((s) => s.member_id === viewerId);
  if (mine && mine.share_minor > 0) {
    const amount = formatMinor(mine.share_minor, cur);
    const paidLabel = formatPaidLabel(mine, cur);
    const title = `${paidTitle} · ${payerName} lent you ${amount}${paidLabel ? ` · ${paidLabel}` : ''}${unclaimed}`;
    const cell = { amount, labelName: null, title } as const;
    if (isFullyPaid(mine)) return { ...cell, amountTone: 'muted', label: 'Paid ✓', labelTone: 'paid' };
    if (paidLabel) return { ...cell, amountTone: 'borrowed', label: paidLabel, labelTone: 'paid' };
    return { ...cell, amountTone: 'borrowed', labelName: payerName, label: 'lent', labelTone: 'muted' };
  }

  const paidLabel = mine ? formatPaidLabel(mine, cur) : null;
  if (mine && paidLabel) {
    // Their share was lowered to zero after they paid toward it.
    const title = `${paidTitle} · your share ${formatMinor(0, cur)} · ${paidLabel}${unclaimed}`;
    return { ...empty, label: paidLabel, labelTone: 'paid', title };
  }
  if (unclaimed) return { ...empty, label: 'Unclaimed', labelTone: 'warn', title: `${paidTitle}${unclaimed}` };
  return {
    ...empty,
    title: mine ? `${paidTitle} · your share ${formatMinor(0, cur)}` : `${paidTitle} · you aren’t in this split`,
  };
}

function payerShareCell(
  expense: Expense,
  splits: ExpenseSplit[],
  viewerId: string,
  unclaimed: string,
): DesktopShareCell {
  const cur = expense.settle_currency;
  const others = splits.filter((s) => s.member_id !== viewerId && s.share_minor > 0);
  const lentMinor = others.reduce((sum, s) => sum + s.share_minor, 0);
  const myShareMinor = splits.find((s) => s.member_id === viewerId)?.share_minor ?? 0;
  const paidTitle = `You paid ${formatMinor(expense.settle_amount_minor, cur)}`;

  if (lentMinor === 0) {
    const cell = { amount: null, amountTone: 'muted', labelName: null } as const;
    if (unclaimed) return { ...cell, label: 'Unclaimed', labelTone: 'warn', title: `${paidTitle}${unclaimed}` };
    return { ...cell, label: 'Just you', labelTone: 'muted', title: `${paidTitle} · just you` };
  }

  const amount = formatMinor(lentMinor, cur);
  const paid = others.every(isFullyPaid);
  // Capped per share so a share lowered after someone paid can't inflate the total.
  const paidBackMinor = others.reduce((sum, s) => sum + Math.min(s.paid_minor, s.share_minor), 0);
  const status = paid ? ' · Paid ✓' : paidBackMinor > 0 ? ` · ${formatMinor(paidBackMinor, cur)} paid` : '';
  const title = `${paidTitle} · your share ${formatMinor(myShareMinor, cur)} · you lent ${amount}${status}${unclaimed}`;
  return paid
    ? { amount, amountTone: 'muted', labelName: null, label: 'Paid ✓', labelTone: 'paid', title }
    : { amount, amountTone: 'lent', labelName: null, label: 'You lent', labelTone: 'muted', title };
}
