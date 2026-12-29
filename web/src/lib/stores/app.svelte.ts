import { api, APIError } from '../api/client';
import type {
  AddMemberPayload,
  AddMemberResponse,
  BulkUpdateExpensesPayload,
  CreateExpensePayload,
  CreateGroupPayload,
  CreateSettlementPayload,
  Expense,
  Group,
  GroupBalancesResponse,
  GroupMember,
  LoginPayload,
  PaymentMethod,
  RegisterPayload,
  Settlement,
  UpdateExpensePayload,
  UpdateGroupPayload,
  UpdateProfilePayload,
  User,
} from '../types';
import type { PopoverSelectOption } from '../components/PopoverSelect.svelte';
import { toast } from './toast.svelte';

export type RightPanelMode = 'balances' | 'inspector' | 'hidden';

const ACTIVE_GROUP_STORAGE_KEY = 'swf_active_group_id';

const GROUP_DOT_PALETTE = [
  '#2563eb', // blue
  '#059669', // emerald
  '#7c3aed', // violet
  '#d97706', // amber
  '#0891b2', // cyan
  '#db2777', // pink
  '#4f46e5', // indigo
  '#0d9488', // teal
];

export interface PaymentMethodMeta {
  value: PaymentMethod;
  label: string;
  shortLabel: string;
  handleLabel: string;
  handlePlaceholder: string;
}

export const PAYMENT_METHODS: Record<PaymentMethod, PaymentMethodMeta> = {
  '': {
    value: '',
    label: 'None',
    shortLabel: '',
    handleLabel: 'Payment handle',
    handlePlaceholder: '',
  },
  etransfer: {
    value: 'etransfer',
    label: 'Interac e-Transfer',
    shortLabel: 'e-Transfer',
    handleLabel: 'e-Transfer email',
    handlePlaceholder: 'you@example.com',
  },
  venmo: {
    value: 'venmo',
    label: 'Venmo',
    shortLabel: 'Venmo',
    handleLabel: 'Venmo handle',
    handlePlaceholder: '@yourhandle',
  },
  zelle: {
    value: 'zelle',
    label: 'Zelle',
    shortLabel: 'Zelle',
    handleLabel: 'Zelle email or phone',
    handlePlaceholder: 'you@example.com or phone',
  },
  cashapp: {
    value: 'cashapp',
    label: 'Cash App',
    shortLabel: 'Cash App',
    handleLabel: 'Cash App $Cashtag',
    handlePlaceholder: '$yourtag',
  },
  cash: {
    value: 'cash',
    label: 'Cash',
    shortLabel: 'Cash',
    handleLabel: 'Cash note (optional)',
    handlePlaceholder: 'Optional note',
  },
};

export const AUTH_PAYMENT_METHOD_OPTIONS: PopoverSelectOption[] = (
  ['', 'etransfer', 'venmo', 'zelle', 'cashapp'] as PaymentMethod[]
).map((key) => ({
  value: key,
  label: PAYMENT_METHODS[key].label,
}));

export const ALL_PAYMENT_METHOD_OPTIONS: PopoverSelectOption[] = (
  ['etransfer', 'venmo', 'zelle', 'cashapp', 'cash', ''] as PaymentMethod[]
).map((key) => ({
  value: key,
  label: PAYMENT_METHODS[key].label,
}));

export function getPaymentMethodLabel(method: PaymentMethod | undefined | null): string {
  if (!method) return '';
  return PAYMENT_METHODS[method]?.shortLabel ?? method;
}

export function getPaymentHandlePlaceholder(method: PaymentMethod | undefined | null): string {
  if (!method) return '';
  return PAYMENT_METHODS[method]?.handlePlaceholder ?? '';
}

export function getPaymentHandleLabel(method: PaymentMethod | undefined | null): string {
  if (!method) return 'Payment handle';
  return PAYMENT_METHODS[method]?.handleLabel ?? 'Payment handle';
}

export function getGroupColor(seed: string): string {
  let hash = 0;
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) | 0;
  }
  return GROUP_DOT_PALETTE[Math.abs(hash) % GROUP_DOT_PALETTE.length];
}

export function getInitials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return '?';
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
}

export function extractErrorMessage(err: unknown, fallback = 'Something went wrong'): string {
  if (err instanceof APIError) return err.message;
  if (err instanceof Error && err.message) return err.message;
  return fallback;
}

function readSavedGroupId(): string | null {
  try {
    return window.localStorage.getItem(ACTIVE_GROUP_STORAGE_KEY);
  } catch {
    return null;
  }
}

function writeSavedGroupId(id: string | null): void {
  try {
    if (id) {
      window.localStorage.setItem(ACTIVE_GROUP_STORAGE_KEY, id);
    } else {
      window.localStorage.removeItem(ACTIVE_GROUP_STORAGE_KEY);
    }
  } catch {
    // Ignore storage errors in restricted environments.
  }
}

function expenseToCreatePayload(expense: Expense): CreateExpensePayload {
  return {
    title: expense.title,
    paid_currency: expense.paid_currency,
    paid_amount_minor: expense.paid_amount_minor,
    settle_currency: expense.settle_currency,
    settle_amount_minor: expense.settle_amount_minor,
    fx_rate_micros: expense.fx_rate_micros ?? null,
    fx_source: expense.fx_source ?? null,
    paid_by_member_id: expense.paid_by_member_id,
    split_type: expense.split_type,
    split_scope: expense.split_scope,
    expense_date: expense.expense_date,
    splits: expense.splits.map((s) => ({
      member_id: s.member_id,
      share_minor: s.share_minor,
      ...(s.input_value_minor != null ? { input_value_minor: s.input_value_minor } : {}),
    })),
  };
}

export class AppStore {
  user = $state<User | null>(null);
  authChecked = $state(false);
  groups = $state<Group[]>([]);
  activeGroupId = $state<string | null>(null);
  members = $state<GroupMember[]>([]);
  expenses = $state<Expense[]>([]);
  balances = $state<GroupBalancesResponse | null>(null);
  settlements = $state<Settlement[]>([]);
  loadingGroup = $state(false);
  rightPanelMode = $state<RightPanelMode>('balances');
  inspectedExpenseId = $state<string | null>(null);
  selectedExpenseIds = $state<string[]>([]);
  focusedExpenseIndex = $state(-1);

  private refreshSeq = 0;

  get activeGroup(): Group | null {
    if (!this.activeGroupId) return null;
    return this.groups.find((g) => g.id === this.activeGroupId) ?? null;
  }

  get currentMember(): GroupMember | null {
    const uid = this.user?.id;
    if (!uid) return null;
    return this.members.find((m) => m.user_id === uid) ?? null;
  }

  get inspectedExpense(): Expense | null {
    if (!this.inspectedExpenseId) return null;
    return this.expenses.find((e) => e.id === this.inspectedExpenseId) ?? null;
  }

  private resetGroupData(): void {
    this.members = [];
    this.expenses = [];
    this.balances = null;
    this.settlements = [];
    this.inspectedExpenseId = null;
    this.selectedExpenseIds = [];
    this.focusedExpenseIndex = -1;
    if (this.rightPanelMode === 'inspector') {
      this.rightPanelMode = 'balances';
    }
  }

  private async syncGroupsQuietly(): Promise<void> {
    try {
      const res = await api.groups.list();
      this.groups = res.groups;
    } catch {
      // Best-effort sidebar spend sync.
    }
  }

  async init(): Promise<void> {
    try {
      const res = await api.auth.me();
      this.user = res.user;
      await this.loadGroups();
    } catch {
      this.user = null;
      this.groups = [];
      this.activeGroupId = null;
      this.resetGroupData();
    } finally {
      this.authChecked = true;
    }
  }

  async login(payload: LoginPayload): Promise<User> {
    const res = await api.auth.login(payload);
    this.user = res.user;
    this.authChecked = true;
    await this.loadGroups();
    toast.success(`Signed in as ${res.user.name}`);
    return res.user;
  }

  async register(payload: RegisterPayload): Promise<User> {
    const res = await api.auth.register(payload);
    this.user = res.user;
    this.authChecked = true;
    await this.loadGroups();
    toast.success(`Welcome, ${res.user.name}`);
    return res.user;
  }

  async logout(): Promise<void> {
    try {
      await api.auth.logout();
    } catch {
      // Clear local session state even if server session already expired.
    }
    this.user = null;
    this.groups = [];
    this.activeGroupId = null;
    writeSavedGroupId(null);
    this.resetGroupData();
    toast.info('Signed out');
  }

  async updateProfile(payload: UpdateProfilePayload): Promise<User> {
    const res = await api.auth.updateProfile(payload);
    this.user = res.user;
    if (this.activeGroupId) {
      await this.refreshActiveGroup();
    }
    toast.success('Profile updated');
    return res.user;
  }

  async loadGroups(preferredGroupId?: string | null): Promise<Group[]> {
    const res = await api.groups.list();
    this.groups = res.groups;

    const candidates = [
      preferredGroupId ?? null,
      this.activeGroupId,
      readSavedGroupId(),
      res.groups[0]?.id ?? null,
    ];

    const targetId =
      candidates.find((id) => id !== null && res.groups.some((g) => g.id === id)) ?? null;

    if (targetId) {
      await this.selectGroup(targetId, { force: true });
    } else {
      this.activeGroupId = null;
      writeSavedGroupId(null);
      this.resetGroupData();
    }

    return this.groups;
  }

  async selectGroup(groupId: string, options?: { force?: boolean }): Promise<void> {
    if (!options?.force && this.activeGroupId === groupId && this.members.length > 0) {
      return;
    }

    const switchingGroup = this.activeGroupId !== groupId;
    this.activeGroupId = groupId;
    writeSavedGroupId(groupId);

    if (switchingGroup) {
      this.resetGroupData();
    }

    await this.refreshActiveGroup();
  }

  async refreshActiveGroup(): Promise<void> {
    const groupId = this.activeGroupId;
    if (!groupId) return;

    const seq = ++this.refreshSeq;
    this.loadingGroup = true;

    try {
      const [group, membersRes, expensesRes, balancesRes, settlementsRes] = await Promise.all([
        api.groups.get(groupId),
        api.members.list(groupId),
        api.expenses.list(groupId),
        api.balances.getGroup(groupId),
        api.settlements.list(groupId),
      ]);

      // Discard stale responses if the user switched groups mid-flight.
      if (seq !== this.refreshSeq || this.activeGroupId !== groupId) return;

      const spendByCurrency: Record<string, number> = {};
      for (const cur of balancesRes.currencies) {
        spendByCurrency[cur.currency] = cur.total_spend_minor;
      }

      const mergedGroup: Group = {
        ...group,
        members: membersRes.members,
        total_spend_by_currency:
          group.total_spend_by_currency && Object.keys(group.total_spend_by_currency).length > 0
            ? group.total_spend_by_currency
            : spendByCurrency,
      };

      const existingIdx = this.groups.findIndex((g) => g.id === groupId);
      if (existingIdx >= 0) {
        const next = [...this.groups];
        next[existingIdx] = mergedGroup;
        this.groups = next;
      } else {
        this.groups = [...this.groups, mergedGroup];
      }

      this.members = membersRes.members;
      this.expenses = expensesRes.expenses;
      this.balances = balancesRes;
      this.settlements = settlementsRes.settlements;

      const validIds = new Set(this.expenses.map((e) => e.id));
      if (this.selectedExpenseIds.length > 0) {
        this.selectedExpenseIds = this.selectedExpenseIds.filter((id) => validIds.has(id));
      }
      if (this.inspectedExpenseId && !validIds.has(this.inspectedExpenseId)) {
        this.inspectedExpenseId = null;
        if (this.rightPanelMode === 'inspector') {
          this.rightPanelMode = 'balances';
        }
      }
    } catch (err) {
      if (seq === this.refreshSeq) {
        toast.error(extractErrorMessage(err, 'Failed to load group data'));
      }
    } finally {
      if (seq === this.refreshSeq) {
        this.loadingGroup = false;
      }
    }
  }

  async createGroup(payload: CreateGroupPayload): Promise<Group> {
    const group = await api.groups.create(payload);
    this.groups = [...this.groups, group];
    await this.selectGroup(group.id, { force: true });
    await this.syncGroupsQuietly();
    toast.success(`Created "${group.name}"`);
    return group;
  }

  async updateGroup(groupId: string, payload: UpdateGroupPayload): Promise<Group> {
    const updated = await api.groups.update(groupId, payload);
    this.groups = this.groups.map((g) => (g.id === groupId ? { ...g, ...updated } : g));
    if (groupId === this.activeGroupId) {
      await this.refreshActiveGroup();
    }
    toast.success('Group defaults saved');
    return updated;
  }

  async addMember(groupId: string, payload: AddMemberPayload): Promise<AddMemberResponse> {
    const member = await api.members.add(groupId, payload);
    if (groupId === this.activeGroupId) {
      this.members = [...this.members, member];
      await this.refreshActiveGroup();
    }
    await this.syncGroupsQuietly();
    const backfilled = member.backfilled_expense_count ?? 0;
    const backfillSuffix =
      backfilled > 0
        ? ` (+${backfilled} backfilled ${backfilled === 1 ? 'expense' : 'expenses'})`
        : '';
    toast.success(`Added ${member.display_name}${backfillSuffix}`);
    return member;
  }

  async addMembers(
    groupId: string,
    displayNames: string[],
    options?: { backfillHistorical?: boolean },
  ): Promise<AddMemberResponse[]> {
    const seen = new Set<string>();
    const names: string[] = [];
    for (const raw of displayNames) {
      const trimmed = raw.trim();
      if (!trimmed) continue;
      const lower = trimmed.toLowerCase();
      if (seen.has(lower)) continue;
      seen.add(lower);
      names.push(trimmed);
    }
    if (names.length === 0) return [];

    const added: AddMemberResponse[] = [];
    try {
      for (const displayName of names) {
        const payload: AddMemberPayload = {
          display_name: displayName,
          ...(options?.backfillHistorical !== undefined
            ? { backfill_historical: options.backfillHistorical }
            : {}),
        };
        const member = await api.members.add(groupId, payload);
        added.push(member);
      }
    } finally {
      if (added.length > 0) {
        if (groupId === this.activeGroupId) {
          await this.refreshActiveGroup();
        }
        await this.syncGroupsQuietly();
      }
    }

    const backfilled = added.reduce(
      (max, m) => Math.max(max, m.backfilled_expense_count ?? 0),
      0,
    );
    const backfillSuffix =
      backfilled > 0
        ? ` (+${backfilled} backfilled ${backfilled === 1 ? 'expense' : 'expenses'})`
        : '';
    const label =
      added.length <= 3
        ? added.map((m) => m.display_name).join(', ')
        : `${added
            .slice(0, 3)
            .map((m) => m.display_name)
            .join(', ')} +${added.length - 3} more`;
    toast.success(`Added ${label}${backfillSuffix}`);
    return added;
  }

  async removeMember(groupId: string, memberId: string): Promise<void> {
    const target = this.members.find((m) => m.id === memberId);
    await api.members.remove(groupId, memberId);
    if (groupId === this.activeGroupId) {
      this.members = this.members.filter((m) => m.id !== memberId);
      await this.refreshActiveGroup();
    }
    await this.syncGroupsQuietly();
    toast.info(`Removed ${target?.display_name ?? 'member'}`);
  }

  async createExpense(payload: CreateExpensePayload, groupId?: string): Promise<Expense> {
    const targetGroupId = groupId ?? this.activeGroupId;
    if (!targetGroupId) {
      throw new Error('No active group selected');
    }
    const created = await api.expenses.create(targetGroupId, payload);
    if (targetGroupId === this.activeGroupId) {
      await this.refreshActiveGroup();
    }
    await this.syncGroupsQuietly();
    toast.success(`Added "${created.title}"`);
    return created;
  }

  async updateExpense(id: string, payload: UpdateExpensePayload): Promise<Expense> {
    if (this.loadingGroup) {
      throw new Error('Group is still loading. Please try again in a moment.');
    }
    const activeGroupId = this.activeGroupId;
    if (!activeGroupId) {
      throw new Error('No active group selected');
    }
    const target = this.expenses.find((e) => e.id === id);
    if (!target || target.group_id !== activeGroupId) {
      throw new Error('Expense does not belong to the active group');
    }

    const updated = await api.expenses.update(id, payload);
    if (this.activeGroupId === activeGroupId) {
      await this.refreshActiveGroup();
    }
    await this.syncGroupsQuietly();
    toast.success('Expense updated');
    return updated;
  }

  async deleteExpense(id: string): Promise<void> {
    if (this.loadingGroup) {
      throw new Error('Group is still loading. Please try again in a moment.');
    }
    const activeGroupId = this.activeGroupId;
    if (!activeGroupId) {
      throw new Error('No active group selected');
    }
    const snapshot = this.expenses.find((e) => e.id === id) ?? null;
    if (!snapshot || snapshot.group_id !== activeGroupId) {
      throw new Error('Expense does not belong to the active group');
    }

    await api.expenses.delete(id);

    if (this.activeGroupId === activeGroupId) {
      if (this.inspectedExpenseId === id) {
        this.inspectExpense(null);
      }
      if (this.selectedExpenseIds.includes(id)) {
        this.selectedExpenseIds = this.selectedExpenseIds.filter((eid) => eid !== id);
      }
      await this.refreshActiveGroup();
    }
    await this.syncGroupsQuietly();

    toast.info(`Deleted "${snapshot.title}"`, {
      action: {
        label: 'Undo',
        onClick: async () => {
          try {
            await api.expenses.create(snapshot.group_id, expenseToCreatePayload(snapshot));
            if (this.activeGroupId === snapshot.group_id) {
              await this.refreshActiveGroup();
            }
            await this.syncGroupsQuietly();
            toast.success(`Restored "${snapshot.title}"`);
          } catch (err) {
            toast.error(extractErrorMessage(err, 'Could not restore expense'));
          }
        },
      },
    });
  }

  async bulkUpdateExpenses(payload: BulkUpdateExpensesPayload): Promise<Expense[]> {
    if (this.loadingGroup) {
      throw new Error('Group is still loading. Please try again in a moment.');
    }
    const groupId = this.activeGroupId;
    if (!groupId) throw new Error('No active group selected');
    if (payload.expense_ids.length === 0) {
      throw new Error('No expenses selected');
    }

    const expenseById = new Map(this.expenses.map((e) => [e.id, e]));
    for (const expenseId of payload.expense_ids) {
      const exp = expenseById.get(expenseId);
      if (!exp || exp.group_id !== groupId) {
        throw new Error('Selected expenses do not belong to the active group');
      }
    }

    const res = await api.expenses.bulkUpdate(groupId, payload);
    if (this.activeGroupId === groupId) {
      await this.refreshActiveGroup();
    }
    await this.syncGroupsQuietly();
    const count = payload.expense_ids.length;
    toast.success(`Updated ${count} expense${count === 1 ? '' : 's'}`);
    return res.expenses;
  }

  async bulkDeleteExpenses(ids: string[]): Promise<number> {
    if (this.loadingGroup) {
      throw new Error('Group is still loading. Please try again in a moment.');
    }
    const groupId = this.activeGroupId;
    if (!groupId || ids.length === 0) return 0;

    const expenseById = new Map(this.expenses.map((e) => [e.id, e]));
    const snapshots: Expense[] = [];
    for (const expenseId of ids) {
      const exp = expenseById.get(expenseId);
      if (!exp || exp.group_id !== groupId) {
        throw new Error('Selected expenses do not belong to the active group');
      }
      snapshots.push(exp);
    }

    const idSet = new Set(ids);
    const res = await api.expenses.bulkDelete(groupId, { expense_ids: ids });
    if (this.activeGroupId === groupId) {
      this.clearSelection();
      if (this.inspectedExpenseId && idSet.has(this.inspectedExpenseId)) {
        this.inspectExpense(null);
      }
      await this.refreshActiveGroup();
    }
    await this.syncGroupsQuietly();

    const deletedCount = res.deleted_count;
    toast.info(`Deleted ${deletedCount} expense${deletedCount === 1 ? '' : 's'}`, {
      action:
        snapshots.length > 0
          ? {
              label: 'Undo',
              onClick: async () => {
                try {
                  for (const snap of snapshots) {
                    await api.expenses.create(snap.group_id, expenseToCreatePayload(snap));
                  }
                  if (this.activeGroupId === groupId) {
                    await this.refreshActiveGroup();
                  }
                  await this.syncGroupsQuietly();
                  toast.success(
                    `Restored ${snapshots.length} expense${snapshots.length === 1 ? '' : 's'}`,
                  );
                } catch (err) {
                  toast.error(extractErrorMessage(err, 'Could not restore expenses'));
                }
              },
            }
          : undefined,
    });

    return deletedCount;
  }

  async createSettlement(payload: CreateSettlementPayload, groupId?: string): Promise<Settlement> {
    const targetGroupId = groupId ?? this.activeGroupId;
    if (!targetGroupId) throw new Error('No active group selected');

    const created = await api.settlements.create(targetGroupId, payload);
    if (targetGroupId === this.activeGroupId) {
      await this.refreshActiveGroup();
    }

    toast.success('Settlement recorded', {
      action: {
        label: 'Undo',
        onClick: async () => {
          try {
            await this.voidSettlement(created.id);
          } catch (err) {
            toast.error(extractErrorMessage(err, 'Could not undo settlement'));
          }
        },
      },
    });

    return created;
  }

  async voidSettlement(id: string): Promise<Settlement> {
    const snapshot = this.settlements.find((s) => s.id === id) ?? null;
    const voided = await api.settlements.void(id);
    await this.refreshActiveGroup();

    toast.info('Settlement voided', {
      action: snapshot
        ? {
            label: 'Undo',
            onClick: async () => {
              try {
                const recreatePayload: CreateSettlementPayload = {
                  mode: snapshot.mode,
                  from_member_id: snapshot.from_member_id,
                  to_member_id: snapshot.to_member_id,
                  currency: snapshot.currency,
                  amount_minor: snapshot.amount_minor,
                  payment_method: snapshot.payment_method,
                  ...(snapshot.note ? { note: snapshot.note } : {}),
                  ...(snapshot.mode === 'expense_split' && snapshot.allocations?.[0]?.expense_id
                    ? { expense_id: snapshot.allocations[0].expense_id }
                    : {}),
                };
                await api.settlements.create(snapshot.group_id, recreatePayload);
                await this.refreshActiveGroup();
                toast.success('Settlement restored');
              } catch (err) {
                toast.error(extractErrorMessage(err, 'Could not restore settlement'));
              }
            },
          }
        : undefined,
    });

    return voided;
  }

  inspectExpense(id: string | null): void {
    if (id) {
      this.inspectedExpenseId = id;
      this.rightPanelMode = 'inspector';
    } else {
      this.inspectedExpenseId = null;
      if (this.rightPanelMode === 'inspector') {
        this.rightPanelMode = 'balances';
      }
    }
  }

  toggleBalancesPanel(): void {
    if (this.rightPanelMode === 'hidden') {
      this.inspectedExpenseId = null;
      this.rightPanelMode = 'balances';
    } else {
      this.inspectedExpenseId = null;
      this.rightPanelMode = 'hidden';
    }
  }

  setSelectedExpenseIds(ids: string[]): void {
    this.selectedExpenseIds = Array.from(new Set(ids));
  }

  clearSelection(): void {
    this.selectedExpenseIds = [];
  }
}

export const appState = new AppStore();
