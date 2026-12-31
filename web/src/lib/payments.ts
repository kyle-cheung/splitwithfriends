import type {
  Expense,
  ExpenseSplit,
  GroupBalancesResponse,
  Settlement,
  UpdateExpensePayload,
} from './types';

/** What a member can still pay toward an expense: their share minus what they already paid for it. */
export function remainingShareMinor(split: Pick<ExpenseSplit, 'share_minor' | 'paid_minor'>): number {
  return Math.max(0, split.share_minor - split.paid_minor);
}

export function isFullyPaid(split: Pick<ExpenseSplit, 'share_minor' | 'paid_minor'>): boolean {
  return split.paid_minor > 0 && remainingShareMinor(split) === 0;
}

/** Active payments made for one expense, including any sent to a previous payer. */
export function activePaymentsFor(expenseId: string, settlements: Settlement[]): Settlement[] {
  return settlements.filter((s) => s.expense_id === expenseId && !s.voided_at);
}

/** Late joiners are added to equal, all-group expenses that nobody has paid toward yet. */
export function includesFutureMembers(expense: Expense, settlements: Settlement[]): boolean {
  return (
    expense.split_type === 'equal' &&
    expense.split_scope === 'all_group' &&
    activePaymentsFor(expense.id, settlements).length === 0
  );
}

/** A member's net in one currency: positive when the group owes them, negative when they owe. */
export function memberNetMinor(
  balances: GroupBalancesResponse,
  currency: string,
  memberId: string,
): number {
  const code = currency.trim().toUpperCase();
  const section = balances.currencies?.find((c) => c.currency.trim().toUpperCase() === code);
  return section?.member_balances?.find((mb) => mb.member_id === memberId)?.net_minor ?? 0;
}

/** Whether saving a patch would change who paid, the amounts, or anyone's share. */
export function changesShares(expense: Expense, patch: UpdateExpensePayload): boolean {
  const scalarKeys = [
    'paid_by_member_id',
    'paid_currency',
    'paid_amount_minor',
    'settle_currency',
    'settle_amount_minor',
    'split_type',
  ] as const;
  if (scalarKeys.some((key) => patch[key] !== undefined && patch[key] !== expense[key])) return true;
  if (!patch.splits) return false;
  if (patch.splits.length !== expense.splits.length) return true;

  const current = new Map(expense.splits.map((sp) => [sp.member_id, sp]));
  return patch.splits.some((next) => {
    const prev = current.get(next.member_id);
    if (!prev) return true;
    if (next.share_minor !== undefined && next.share_minor !== prev.share_minor) return true;
    return (
      next.input_value_minor !== undefined &&
      next.input_value_minor !== (prev.input_value_minor ?? undefined)
    );
  });
}
