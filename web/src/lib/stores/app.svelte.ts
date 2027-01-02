import { api, APIError, isPendingSignup } from '../api/client';
import type {
  AddMemberPayload,
  AddMemberResponse,
  AuthProvidersResponse,
  BulkUpdateExpensesPayload,
  CreateExpensePayload,
  CreateGroupPayload,
  CreateReceiptFirstResponse,
  CreateSettlementPayload,
  Expense,
  Group,
  GroupBalancesResponse,
  GroupMember,
  LoginPayload,
  PaymentMethod,
  PendingSignup,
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

function sortExpensesChronologically(list: Expense[]): Expense[] {
  return [...list].sort((a, b) => {
    const byDate = (b.expense_date || '').localeCompare(a.expense_date || '');
    if (byDate !== 0) return byDate;
    const byCreated = (b.created_at || '').localeCompare(a.created_at || '');
    if (byCreated !== 0) return byCreated;
    return b.id.localeCompare(a.id);
  });
}

async function restoreSoftDeletedExpense(snapshot: Expense): Promise<Expense> {
  try {
    return await api.expenses.restore(snapshot.id);
  } catch (err) {
    if (
      err instanceof APIError &&
      err.status === 404 &&
      snapshot.split_type !== 'itemized'
    ) {
      return api.expenses.create(snapshot.group_id, expenseToCreatePayload(snapshot));
    }
    throw err;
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
    ...(expense.receipt_id ? { receipt_id: expense.receipt_id } : {}),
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
  authProviders = $state<AuthProvidersResponse>({
    google: false,
    password: true,
    email_verification: false,
  });
  groups = $state<Group[]>([]);
  /** False until this session's groups have been fetched, so an empty list can be trusted */
  groupsLoaded = $state(false);
  activeGroupId = $state<string | null>(null);
  members = $state<GroupMember[]>([]);
  expenses = $state<Expense[]>([]);
  balances = $state<GroupBalancesResponse | null>(null);
  settlements = $state<Settlement[]>([]);
  loadingGroup = $state(false);
  rightPanelMode = $state<RightPanelMode>(
    typeof window !== 'undefined' && window.innerWidth >= 768 && window.innerWidth < 1180
      ? 'hidden'
      : 'balances',
  );
  inspectedExpenseId = $state<string | null>(null);
  selectedExpenseIds = $state<string[]>([]);
  focusedExpenseId = $state<string | null>(null);
  focusedExpenseIndex = $state(-1);
  lastCreatedExpenseId = $state<string | null>(null);
  lastGroupSyncAt = $state(0);

  private refreshSeq = 0;
  private groupsSyncSeq = 0;
  private sessionEpoch = 0;
  private silentSyncInFlight = false;
  private archiveToastIds = new Map<string, string>();
  private archiveMutationSeq = new Map<string, number>();
  private receiptMutationSeq = 0;
  private receiptMutations = new Map<
    string,
    { seq: number; receipt_id: string | null; updated_at: string }
  >();

  get activeGroups(): Group[] {
    return this.groups.filter((g) => g.status !== 'archived');
  }

  get archivedGroups(): Group[] {
    return this.groups
      .filter((g) => g.status === 'archived')
      .sort(
        (a, b) =>
          (Date.parse(b.last_activity_at || b.created_at) || 0) -
            (Date.parse(a.last_activity_at || a.created_at) || 0) ||
          b.id.localeCompare(a.id),
      );
  }

  get orderedGroups(): Group[] {
    return [...this.activeGroups, ...this.archivedGroups];
  }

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
    this.focusedExpenseId = null;
    this.focusedExpenseIndex = -1;
    this.lastCreatedExpenseId = null;
    this.lastGroupSyncAt = 0;
    if (this.rightPanelMode === 'inspector') {
      this.rightPanelMode = 'balances';
    }
  }

  private mergeGroupFields(updated: Group, prev?: Group): Group {
    if (!prev) return updated;
    return {
      ...prev,
      ...updated,
      members: updated.members ?? prev.members,
      total_spend_by_currency:
        updated.total_spend_by_currency ?? prev.total_spend_by_currency,
    };
  }

  private upsertGroupInList(updated: Group): void {
    this.groupsSyncSeq++;
    const idx = this.groups.findIndex((g) => g.id === updated.id);
    if (idx >= 0) {
      const next = [...this.groups];
      next[idx] = this.mergeGroupFields(updated, this.groups[idx]);
      this.groups = next;
    } else {
      this.groups = [...this.groups, updated];
    }
  }

  private async syncGroupsQuietly(): Promise<void> {
    if (!this.user) return;
    const epoch = this.sessionEpoch;
    const seq = ++this.groupsSyncSeq;
    try {
      const res = await api.groups.list();
      if (!this.user || epoch !== this.sessionEpoch || seq !== this.groupsSyncSeq) return;
      const existingById = new Map(this.groups.map((g) => [g.id, g]));
      // The open group's settings (currencies, split type, members, spend) arrived in the same snapshot as the
      // balances and expenses on screen. A newer copy from this list could pair, say, a changed default currency
      // with balances computed under the old one, so keep the open group as its snapshot left it; the next
      // snapshot brings any change. Other groups, and removal of the open group, still come from the list.
      const activeId = this.activeGroupId;
      const activeSnapshotLoaded = activeId !== null && this.lastGroupSyncAt > 0;
      this.groups = res.groups.map((g) => {
        const prev = existingById.get(g.id);
        if (activeSnapshotLoaded && g.id === activeId && prev) return prev;
        return this.mergeGroupFields(g, prev);
      });

      // Reconcile selection if the open group was deleted or the user's seat was released.
      if (this.activeGroupId && !this.groups.some((g) => g.id === this.activeGroupId)) {
        const fallbackId = this.activeGroups[0]?.id ?? this.archivedGroups[0]?.id ?? null;
        if (fallbackId) {
          void this.selectGroup(fallbackId, { force: true });
        } else {
          this.activeGroupId = null;
          writeSavedGroupId(null);
          this.resetGroupData();
        }
      }
    } catch {
      // Best-effort sidebar spend & status sync.
    }
  }

  async init(): Promise<void> {
    const providersPromise = api.auth
      .providers()
      .then((res) => {
        this.authProviders = {
          google: Boolean(res?.google),
          password: res?.password !== false,
          email_verification: Boolean(res?.email_verification),
          turnstile_site_key: res?.turnstile_site_key || undefined,
        };
      })
      .catch(() => {
        this.authProviders = { google: false, password: true, email_verification: false };
      });

    try {
      const [meRes] = await Promise.all([api.auth.me(), providersPromise]);
      this.user = meRes.user;
      await this.loadGroups();
    } catch {
      await providersPromise;
      this.sessionEpoch++;
      this.user = null;
      this.groups = [];
      this.activeGroupId = null;
      this.resetGroupData();
    } finally {
      this.authChecked = true;
    }
  }

  async login(payload: LoginPayload): Promise<User> {
    const { user } = await api.auth.login(payload);
    await this.startSession(user, `Signed in as ${user.name}`);
    return user;
  }

  /** Returns the pending signup when the server wants a code first. Nobody is signed in until it's verified. */
  async register(payload: RegisterPayload): Promise<PendingSignup | null> {
    const res = await api.auth.register(payload);
    if (isPendingSignup(res)) return res;
    await this.startSession(res.user, `Welcome, ${res.user.name}`);
    return null;
  }

  async verifySignup(verificationId: string, code: string): Promise<void> {
    const { user } = await api.auth.verifySignup(verificationId, code);
    await this.startSession(user, `Welcome, ${user.name}`);
  }

  private async startSession(user: User, greeting: string): Promise<void> {
    this.sessionEpoch++;
    this.user = user;
    this.authChecked = true;
    await this.loadGroups();
    toast.success(greeting);
  }

  async logout(): Promise<void> {
    try {
      await api.auth.logout();
    } catch {
      // Clear local session state even if server session already expired.
    }
    this.sessionEpoch++;
    this.refreshSeq++;
    this.groupsSyncSeq++;
    for (const toastId of this.archiveToastIds.values()) {
      toast.dismiss(toastId);
    }
    this.archiveToastIds.clear();
    this.archiveMutationSeq.clear();
    this.receiptMutations.clear();
    this.user = null;
    this.groups = [];
    this.groupsLoaded = false;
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
    const seq = ++this.groupsSyncSeq;
    const res = await api.groups.list();
    if (seq === this.groupsSyncSeq) {
      this.groups = res.groups;
    }
    this.groupsLoaded = true;

    const candidates = [
      preferredGroupId ?? null,
      this.activeGroupId,
      readSavedGroupId(),
      this.activeGroups[0]?.id ?? null,
      this.archivedGroups[0]?.id ?? null,
    ];

    const targetId =
      candidates.find((id) => id !== null && this.groups.some((g) => g.id === id)) ?? null;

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

  async refreshActiveGroup(options?: { silent?: boolean }): Promise<void> {
    const groupId = this.activeGroupId;
    if (!groupId) return;

    const silent = Boolean(options?.silent);
    if (silent && this.loadingGroup) return;

    const epoch = this.sessionEpoch;
    const seq = ++this.refreshSeq;
    const archiveSeqAtStart = this.archiveMutationSeq.get(groupId) ?? 0;
    const receiptSeqAtStart = this.receiptMutationSeq;
    if (!silent) {
      this.loadingGroup = true;
    }

    try {
      // One request, one consistent read: group, members, expenses, balances and settlements all
      // reflect the same database state, so the screen never mixes data from before and after a write.
      const snapshot = await api.groups.snapshot(groupId);

      // Discard stale responses if the user switched groups, signed out, or a newer refresh started mid-flight.
      if (epoch !== this.sessionEpoch || seq !== this.refreshSeq || this.activeGroupId !== groupId) {
        return;
      }

      const spendByCurrency: Record<string, number> = {};
      for (const cur of snapshot.balances.currencies) {
        spendByCurrency[cur.currency] = cur.total_spend_minor;
      }

      // Preserve a newer archive/unarchive status if the user toggled archiving while this load was in flight.
      const currentEntry = this.groups.find((g) => g.id === groupId);
      const statusChangedMidFlight =
        (this.archiveMutationSeq.get(groupId) ?? 0) !== archiveSeqAtStart;

      const group = snapshot.group;
      const mergedGroup: Group = {
        ...group,
        status: statusChangedMidFlight && currentEntry ? currentEntry.status : group.status,
        members: snapshot.members,
        total_spend_by_currency:
          group.total_spend_by_currency && Object.keys(group.total_spend_by_currency).length > 0
            ? group.total_spend_by_currency
            : spendByCurrency,
      };

      this.upsertGroupInList(mergedGroup);

      this.members = snapshot.members;
      const mergedExpenses =
        this.receiptMutationSeq !== receiptSeqAtStart
          ? snapshot.expenses.map((exp) => {
              const mut = this.receiptMutations.get(exp.id);
              if (!mut || mut.seq <= receiptSeqAtStart) return exp;
              return { ...exp, receipt_id: mut.receipt_id, updated_at: mut.updated_at };
            })
          : snapshot.expenses;
      this.expenses = sortExpensesChronologically(mergedExpenses);
      this.balances = snapshot.balances;
      this.settlements = snapshot.settlements;
      this.lastGroupSyncAt = Date.now();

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
      if (this.lastCreatedExpenseId && !validIds.has(this.lastCreatedExpenseId)) {
        this.lastCreatedExpenseId = null;
      }
      this.syncFocusedExpenseFromId();
    } catch (err) {
      if (!silent && seq === this.refreshSeq) {
        toast.error(extractErrorMessage(err, 'Failed to load group data'));
      }
    } finally {
      if (!silent && seq === this.refreshSeq) {
        this.loadingGroup = false;
      }
    }
  }

  async syncActiveGroupIfStale(minIntervalMs = 5000): Promise<void> {
    if (!this.user || !this.activeGroupId || this.loadingGroup || this.silentSyncInFlight) {
      return;
    }
    if (Date.now() - this.lastGroupSyncAt < minIntervalMs) {
      return;
    }
    this.silentSyncInFlight = true;
    try {
      await this.refreshActiveGroup({ silent: true });
      await this.syncGroupsQuietly();
    } finally {
      this.silentSyncInFlight = false;
    }
  }

  async createGroup(payload: CreateGroupPayload): Promise<Group> {
    const group = await api.groups.create(payload);
    this.upsertGroupInList(group);
    await this.selectGroup(group.id, { force: true });
    await this.syncGroupsQuietly();
    toast.success(`Created "${group.name}"`);
    return group;
  }

  async updateGroup(
    groupId: string,
    payload: UpdateGroupPayload,
    options?: { silent?: boolean },
  ): Promise<Group> {
    const updated = await api.groups.update(groupId, payload);
    this.upsertGroupInList(updated);
    if (groupId === this.activeGroupId) {
      const affectsLedger =
        payload.default_currency !== undefined ||
        payload.available_currencies !== undefined ||
        payload.default_split_type !== undefined;
      if (affectsLedger) {
        await this.refreshActiveGroup({ silent: true });
      }
    }
    if (!options?.silent) {
      toast.success('Group defaults saved');
    }
    return updated;
  }

  async archiveGroup(groupId: string): Promise<Group> {
    const epoch = this.sessionEpoch;
    const from = this.groups.findIndex((g) => g.id === groupId);
    const orderedRest =
      from >= 0
        ? [...this.groups.slice(from + 1), ...this.groups.slice(0, from)]
        : this.groups;
    const nextActive = orderedRest.find(
      (g) => g.id !== groupId && g.status !== 'archived',
    );

    const updated = await api.groups.setArchived(groupId, true);
    if (epoch !== this.sessionEpoch) return updated;

    this.archiveMutationSeq.set(groupId, (this.archiveMutationSeq.get(groupId) ?? 0) + 1);
    this.upsertGroupInList(updated);

    const existingToastId = this.archiveToastIds.get(groupId);
    if (existingToastId) {
      toast.dismiss(existingToastId);
    }

    const toastId = toast.success(`${updated.name} archived`, {
      durationMs: 7000,
      action: {
        label: 'Undo',
        onClick: async () => {
          if (epoch !== this.sessionEpoch) return;
          try {
            await this.unarchiveGroup(groupId, { open: true });
          } catch (err) {
            toast.error(extractErrorMessage(err, 'Could not undo archive'));
          }
        },
      },
    });
    this.archiveToastIds.set(groupId, toastId);

    if (this.activeGroupId === groupId && nextActive) {
      await this.selectGroup(nextActive.id);
    }

    return updated;
  }

  async unarchiveGroup(
    groupId: string,
    opts?: { open?: boolean },
  ): Promise<Group> {
    const epoch = this.sessionEpoch;
    const updated = await api.groups.setArchived(groupId, false);
    if (epoch !== this.sessionEpoch) return updated;

    this.archiveMutationSeq.set(groupId, (this.archiveMutationSeq.get(groupId) ?? 0) + 1);
    this.upsertGroupInList(updated);

    const toastId = this.archiveToastIds.get(groupId);
    if (toastId) {
      toast.dismiss(toastId);
      this.archiveToastIds.delete(groupId);
    }

    if (opts?.open && this.activeGroupId !== groupId) {
      await this.selectGroup(groupId);
    }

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

  async handleReceiptExpenseCreated(result: CreateReceiptFirstResponse): Promise<void> {
    if (result.created_group) {
      this.upsertGroupInList(result.group);
      await this.selectGroup(result.group.id, { force: true });
      await this.syncGroupsQuietly();
    } else if (this.activeGroupId === result.group.id) {
      await this.refreshActiveGroup();
      await this.syncGroupsQuietly();
    } else {
      await this.selectGroup(result.group.id, { force: true });
      await this.syncGroupsQuietly();
    }
    this.inspectExpense(result.detail.expense.id);
    this.setFocusedExpenseById(result.detail.expense.id);
  }

  async createExpense(payload: CreateExpensePayload, groupId?: string): Promise<Expense> {
    const targetGroupId = groupId ?? this.activeGroupId;
    if (!targetGroupId) {
      throw new Error('No active group selected');
    }
    const created = await api.expenses.create(targetGroupId, payload);
    if (targetGroupId === this.activeGroupId) {
      this.lastCreatedExpenseId = created.id;
      this.focusedExpenseId = null;
      this.focusedExpenseIndex = -1;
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
      this.expenses = sortExpensesChronologically(
        this.expenses.map((e) => (e.id === id ? updated : e)),
      );
      this.syncFocusedExpenseFromId();
      await this.refreshActiveGroup();
    }
    await this.syncGroupsQuietly();
    toast.success('Expense updated');
    return updated;
  }

  async setExpenseReceipt(
    expenseId: string,
    receiptId: string,
    expectedReceiptId?: string,
  ): Promise<Expense> {
    const updated = await api.expenses.setReceipt(expenseId, receiptId, expectedReceiptId);
    if (this.activeGroupId === updated.group_id) {
      const seq = ++this.receiptMutationSeq;
      this.receiptMutations.set(expenseId, {
        seq,
        receipt_id: updated.receipt_id ?? null,
        updated_at: updated.updated_at,
      });
      if (this.expenses.some((e) => e.id === expenseId)) {
        this.expenses = this.expenses.map((e) => (e.id === expenseId ? updated : e));
      }
      this.lastGroupSyncAt = Date.now();
    }
    return updated;
  }

  async deleteExpenseReceipt(
    expenseId: string,
    expectedReceiptId?: string,
  ): Promise<Expense> {
    const updated = await api.expenses.deleteReceipt(expenseId, expectedReceiptId);
    if (this.activeGroupId === updated.group_id) {
      const seq = ++this.receiptMutationSeq;
      this.receiptMutations.set(expenseId, {
        seq,
        receipt_id: updated.receipt_id ?? null,
        updated_at: updated.updated_at,
      });
      if (this.expenses.some((e) => e.id === expenseId)) {
        this.expenses = this.expenses.map((e) => (e.id === expenseId ? updated : e));
      }
      this.lastGroupSyncAt = Date.now();
    }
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
    const snapshotIdx = this.expenses.findIndex((e) => e.id === id);
    const snapshot = snapshotIdx >= 0 ? this.expenses[snapshotIdx] : null;
    if (!snapshot || snapshot.group_id !== activeGroupId) {
      throw new Error('Expense does not belong to the active group');
    }

    const wasFocused =
      this.focusedExpenseId === id ||
      (this.focusedExpenseId === null && this.focusedExpenseIndex === snapshotIdx);
    const neighborFocusId = wasFocused
      ? (this.expenses[snapshotIdx + 1]?.id ?? this.expenses[snapshotIdx - 1]?.id ?? null)
      : this.focusedExpenseId;

    await api.expenses.delete(id);

    if (this.activeGroupId === activeGroupId) {
      if (this.inspectedExpenseId === id) {
        this.inspectExpense(null);
      }
      if (this.selectedExpenseIds.includes(id)) {
        this.selectedExpenseIds = this.selectedExpenseIds.filter((eid) => eid !== id);
      }
      if (this.lastCreatedExpenseId === id) {
        this.lastCreatedExpenseId = null;
      }
      if (wasFocused) {
        this.focusedExpenseId = neighborFocusId;
      }
      await this.refreshActiveGroup();
    }
    await this.syncGroupsQuietly();

    toast.info(`Deleted "${snapshot.title}"`, {
      action: {
        label: 'Undo',
        onClick: async () => {
          try {
            await restoreSoftDeletedExpense(snapshot);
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
    const focusedIdx = this.focusedExpenseId
      ? this.expenses.findIndex((e) => e.id === this.focusedExpenseId)
      : this.focusedExpenseIndex;
    const focusedBeingDeleted = Boolean(
      (this.focusedExpenseId && idSet.has(this.focusedExpenseId)) ||
        (focusedIdx >= 0 && this.expenses[focusedIdx] && idSet.has(this.expenses[focusedIdx].id)),
    );
    let nextFocusId: string | null = this.focusedExpenseId;
    if (focusedBeingDeleted) {
      nextFocusId = null;
      for (let i = Math.max(0, focusedIdx) + 1; i < this.expenses.length; i++) {
        if (!idSet.has(this.expenses[i].id)) {
          nextFocusId = this.expenses[i].id;
          break;
        }
      }
      if (!nextFocusId) {
        for (let i = Math.min(this.expenses.length - 1, focusedIdx) - 1; i >= 0; i--) {
          if (!idSet.has(this.expenses[i].id)) {
            nextFocusId = this.expenses[i].id;
            break;
          }
        }
      }
    }

    const res = await api.expenses.bulkDelete(groupId, { expense_ids: ids });
    if (this.activeGroupId === groupId) {
      this.clearSelection();
      if (this.inspectedExpenseId && idSet.has(this.inspectedExpenseId)) {
        this.inspectExpense(null);
      }
      if (this.lastCreatedExpenseId && idSet.has(this.lastCreatedExpenseId)) {
        this.lastCreatedExpenseId = null;
      }
      if (focusedBeingDeleted) {
        this.focusedExpenseId = nextFocusId;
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
                let restoredCount = 0;
                try {
                  for (const snap of snapshots) {
                    await restoreSoftDeletedExpense(snap);
                    restoredCount += 1;
                  }
                  toast.success(
                    `Restored ${restoredCount} expense${restoredCount === 1 ? '' : 's'}`,
                  );
                } catch (err) {
                  toast.error(extractErrorMessage(err, 'Could not restore expenses'));
                } finally {
                  if (restoredCount > 0) {
                    if (this.activeGroupId === groupId) {
                      await this.refreshActiveGroup();
                    }
                    await this.syncGroupsQuietly();
                  }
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
    const voided = await api.settlements.void(id);
    await this.refreshActiveGroup();
    toast.info('Settlement voided');
    return voided;
  }

  setRightPanelMode(mode: RightPanelMode): void {
    if (mode !== 'inspector') {
      this.inspectedExpenseId = null;
    }
    this.rightPanelMode = mode;
  }

  setFocusedExpenseById(id: string | null): void {
    if (!id) {
      this.focusedExpenseId = null;
      this.focusedExpenseIndex = -1;
      return;
    }
    const idx = this.expenses.findIndex((e) => e.id === id);
    if (idx >= 0) {
      this.focusedExpenseId = id;
      this.focusedExpenseIndex = idx;
    } else {
      this.focusedExpenseId = null;
      this.focusedExpenseIndex = -1;
    }
  }

  setFocusedExpenseByIndex(index: number): void {
    if (index < 0 || index >= this.expenses.length) {
      this.focusedExpenseId = null;
      this.focusedExpenseIndex = -1;
      return;
    }
    this.focusedExpenseIndex = index;
    this.focusedExpenseId = this.expenses[index].id;
  }

  syncFocusedExpenseFromId(): void {
    if (this.expenses.length === 0) {
      this.focusedExpenseId = null;
      this.focusedExpenseIndex = -1;
      return;
    }
    if (this.focusedExpenseId) {
      const idx = this.expenses.findIndex((e) => e.id === this.focusedExpenseId);
      if (idx >= 0) {
        this.focusedExpenseIndex = idx;
        return;
      }
      const fallbackIdx =
        this.focusedExpenseIndex >= 0
          ? Math.min(this.focusedExpenseIndex, this.expenses.length - 1)
          : -1;
      this.focusedExpenseIndex = fallbackIdx;
      this.focusedExpenseId = fallbackIdx >= 0 ? this.expenses[fallbackIdx].id : null;
      return;
    }
    if (this.focusedExpenseIndex >= 0) {
      const clamped = Math.min(this.focusedExpenseIndex, this.expenses.length - 1);
      this.focusedExpenseIndex = clamped;
      this.focusedExpenseId = this.expenses[clamped].id;
    }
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
