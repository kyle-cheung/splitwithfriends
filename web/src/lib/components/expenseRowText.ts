import { isFullyPaid } from '../payments';
import type { Expense, GroupMember } from '../types';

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
  return expense.split_type === 'itemized' && (expense.unclaimed_minor ?? 0) > 0;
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
