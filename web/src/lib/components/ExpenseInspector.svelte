<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { untrack } from 'svelte';
  import ExpenseItems from './ExpenseItems.svelte';
  import Icon from './Icon.svelte';
  import ExpenseChangeHistory from './ExpenseChangeHistory.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import SplitPopover, { type SplitDraft } from './SplitPopover.svelte';
  import { api } from '../api/client';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
    amountPlaceholder,
  } from '../currency';
  import type { EditState } from '../editState';
  import { confirmDiscard } from '../overlays/stack.svelte';
  import { extractErrorMessage, getPaymentMethodLabel } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type {
    DefaultSplitType,
    Expense,
    ExpenseItemInput,
    ExpenseSplitInput,
    Group,
    GroupBalancesResponse,
    GroupMember,
    ItemizedExpenseDetail,
    Settlement,
    UpdateExpenseItemInput,
    UpdateExpensePayload,
  } from '../types';

  const MAX_AMOUNT_MINOR = 1_000_000_000_000_000;
  const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
  const mobileAmountErrorId = `ei-m-amt-err-${Math.random().toString(36).slice(2, 8)}`;

  function getAmountValidationError(raw: string, currency: string): string | null {
    let s = raw.trim();
    if (!s) return null;

    const info = getCurrencyInfo(currency);
    const sym = info.symbol.trim();
    if (sym && s.startsWith(sym)) {
      s = s.slice(sym.length).trimStart();
    } else if (info.symbol.includes('$') && s.startsWith('$')) {
      s = s.slice(1).trimStart();
    }

    if (!s) return 'Enter a valid amount';
    if (s.startsWith('-')) return 'Enter a positive amount';

    const parsed = parseToMinor(raw, currency);
    if (parsed !== null) {
      if (parsed > MAX_AMOUNT_MINOR) return 'Amount is too large';
      return null;
    }

    if (info.decimals === 0 && s.includes('.')) {
      return `${info.code} has no decimals`;
    }

    if (info.decimals > 0) {
      if (s === '.') return null;
      const dotIdx = s.indexOf('.');
      if (dotIdx !== -1 && s.indexOf('.', dotIdx + 1) === -1) {
        const frac = s.slice(dotIdx + 1);
        if (frac.length > info.decimals && /^\d+$/.test(frac)) {
          return `Max ${info.decimals} decimal places`;
        }
      }
    }

    return 'Enter a valid amount';
  }

  interface Props {
    expense: Expense;
    group: Group;
    members: GroupMember[];
    currentMemberId: string | null;
    settlements: Settlement[];
    balances?: GroupBalancesResponse | null;
    saving?: boolean;
    syncVersion?: number;
    forceMobile?: boolean;
    backLabel?: string;
    hideBackfillNotice?: boolean;
    hideBackfill?: boolean;
    hideSettle?: boolean;
    inertSettle?: boolean;
    hideHistory?: boolean;
    onClose: () => void;
    onUpdateExpense: (
      expenseId: string,
      patch: UpdateExpensePayload,
    ) => boolean | void | Promise<boolean | void>;
    onDeleteExpense: (expense: Expense) => void | Promise<void>;
    onSettleSplit: (
      expense: Expense,
      memberId: string,
      amountMinorOverride?: number,
    ) => void;
    onVoidSettlement: (settlement: Settlement) => void | Promise<void>;
    onRefreshGroup?: () => void | Promise<void>;
  }

  let {
    expense,
    group,
    members,
    currentMemberId,
    settlements,
    balances = null,
    saving = false,
    syncVersion = 0,
    forceMobile = false,
    backLabel = 'Balances',
    hideBackfillNotice = false,
    hideBackfill = false,
    hideSettle = false,
    inertSettle = false,
    hideHistory = false,
    onClose,
    onUpdateExpense,
    onDeleteExpense,
    onSettleSplit,
    onVoidSettlement,
    onRefreshGroup,
  }: Props = $props();

  // Landing demo / read-only mode: settlement actions (Settle, Void) can't run here.
  let disableSettleActions = $derived(hideSettle || inertSettle);

  let voidingSettlementId = $state<string | null>(null);

  // Mobile-only (< 768px) edit mode state
  let mobileEditing = $state(false);
  let editTitle = $state('');
  let editDate = $state('');
  let editCurrency = $state('USD');
  let editAmountInput = $state('');
  let editPaidByMemberId = $state('');
  let splitResetNonce = $state(0);
  let editSplitDraft = $state<SplitDraft>({
    split_type: 'equal',
    split_scope: 'all_group',
    splits: [],
    isValid: true,
    selectedMemberIds: [],
  });
  /** What the form held when it opened. The live expense can change under it while background sync runs. */
  let editBaseline = $state.raw({ title: '', date: '', currency: '', amountMinor: 0, payer: '' });
  /** The split editor's first draft for this form. Null until it reports one. */
  let splitBaseline = $state<string | null>(null);

  // Itemized state (v2)
  let itemizedDetail = $state<ItemizedExpenseDetail | null>(null);
  let loadingItemized = $state(false);
  let itemizedError = $state<string | null>(null);
  let itemsRef = $state<{ editState: () => EditState } | null>(null);

  let itemizedFetchSeq = 0;
  let mutationQueue: Promise<void> = Promise.resolve();
  let mutationSeq = 0;

  let isItemized = $derived(expense.split_type === 'itemized');
  let nonItemizedSplitType = $derived<DefaultSplitType>(
    expense.split_type === 'exact' || expense.split_type === 'percentage'
      ? expense.split_type
      : 'equal',
  );

  onMount(() => {
    const handleResize = () => {
      if (!forceMobile && window.innerWidth >= 768 && mobileEditing) {
        mobileEditing = false;
      }
    };
    window.addEventListener('resize', handleResize, { passive: true });
    return () => window.removeEventListener('resize', handleResize);
  });

  let lastExpenseId = '';
  $effect(() => {
    if (expense.id !== lastExpenseId) {
      lastExpenseId = expense.id;
      mobileEditing = false;
    }
  });

  async function loadItemization(
    expenseId: string,
    opts?: { silent?: boolean },
  ): Promise<void> {
    const seq = ++itemizedFetchSeq;
    const startMutationSeq = mutationSeq;
    if (!opts?.silent) {
      loadingItemized = true;
    }
    itemizedError = null;
    try {
      const detail = await api.itemized.get(expenseId);
      if (
        seq !== itemizedFetchSeq ||
        startMutationSeq !== mutationSeq ||
        expense.id !== expenseId
      ) {
        return;
      }
      itemizedDetail = detail;
    } catch (err) {
      if (seq === itemizedFetchSeq && startMutationSeq === mutationSeq) {
        itemizedError = extractErrorMessage(err, 'Could not load itemized receipt details');
      }
    } finally {
      if (seq === itemizedFetchSeq && !opts?.silent) {
        loadingItemized = false;
      }
    }
  }

  $effect(() => {
    const expId = expense.id;
    const updatedAt = expense.updated_at;
    const settledSig = (expense.splits ?? [])
      .map((s) => `${s.member_id}:${s.settled_minor}`)
      .join(',');
    const itemized = expense.split_type === 'itemized';
    if (!itemized) {
      itemizedDetail = null;
      itemizedError = null;
      return;
    }
    // Skip redundant fetch if our in-memory detail already matches this expense revision and settled state.
    const currentDetail = untrack(() => itemizedDetail);
    const currentSettledSig = currentDetail
      ? (currentDetail.expense.splits ?? [])
          .map((s) => `${s.member_id}:${s.settled_minor}`)
          .join(',')
      : '';
    if (
      currentDetail &&
      currentDetail.expense.id === expId &&
      currentDetail.expense.updated_at === updatedAt &&
      currentSettledSig === settledSig
    ) {
      return;
    }
    const switchingExpense = currentDetail?.expense.id !== expId;
    if (switchingExpense) {
      mutationSeq += 1;
      itemizedDetail = null;
    }
    void untrack(() =>
      loadItemization(expId, { silent: !switchingExpense && currentDetail !== null }),
    );
  });

  async function applyItemizedMutation(
    action: () => Promise<ItemizedExpenseDetail>,
    successToast?: string,
  ): Promise<void> {
    const seq = ++mutationSeq;
    const targetExpenseId = expense.id;
    const task = mutationQueue.then(async () => {
      const next = await action();
      if (seq === mutationSeq && expense.id === targetExpenseId) {
        itemizedFetchSeq += 1;
        itemizedDetail = next;
      }
      if (successToast) toast.success(successToast);
      if (seq === mutationSeq && expense.id === targetExpenseId) {
        void onRefreshGroup?.();
      }
    });
    mutationQueue = task.catch(() => {});
    try {
      await task;
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not update itemized expense'));
      if (seq === mutationSeq && expense.id === targetExpenseId) {
        void loadItemization(targetExpenseId, { silent: true });
      }
      throw err;
    }
  }

  async function copyTextToClipboard(text: string): Promise<boolean> {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      const copied = document.execCommand('copy');
      document.body.removeChild(ta);
      return copied;
    }
  }

  async function handleToggleClaim(
    itemId: string,
    memberId: string,
    on: boolean,
    unitIndex?: number | null,
  ): Promise<void> {
    await applyItemizedMutation(() =>
      api.itemized.setClaims(expense.id, itemId, {
        member_id: memberId,
        on,
        unit_index: unitIndex ?? null,
      }),
    );
  }

  async function handleSetClaims(
    itemId: string,
    memberIds: string[],
    unitIndex?: number | null,
    opts?: { all?: boolean },
  ): Promise<void> {
    await applyItemizedMutation(() =>
      api.itemized.setClaims(
        expense.id,
        itemId,
        opts?.all
          ? { all: true, unit_index: unitIndex ?? null }
          : { member_ids: memberIds, unit_index: unitIndex ?? null },
      ),
    );
  }

  async function handleAddItem(input: ExpenseItemInput): Promise<void> {
    await applyItemizedMutation(
      () => api.itemized.addItem(expense.id, input),
      'Item added',
    );
  }

  async function handleUpdateItem(
    itemId: string,
    input: UpdateExpenseItemInput,
  ): Promise<void> {
    await applyItemizedMutation(() =>
      api.itemized.updateItem(expense.id, itemId, input),
    );
  }

  async function handleDeleteItem(itemId: string): Promise<void> {
    await applyItemizedMutation(
      () => api.itemized.deleteItem(expense.id, itemId),
      'Item removed',
    );
  }

  async function handleUpdateCharges(input: {
    tax_minor: number;
    tip_minor: number;
    fee_minor: number;
    discount_minor: number;
  }): Promise<void> {
    await applyItemizedMutation(
      () => api.itemized.update(expense.id, input),
      'Charges updated',
    );
  }

  async function fetchShareUrl(reset = false): Promise<string> {
    const res = await api.itemized.getOrCreateShareLink(
      expense.id,
      reset ? { reset: true } : undefined,
    );
    return res.share_path
      ? `${window.location.origin}${res.share_path}`
      : (res.share_url || `${window.location.origin}/e/${res.share_token}`);
  }

  async function handleCopyShareLink(reset = false): Promise<boolean> {
    try {
      const url = await fetchShareUrl(reset);
      const copied = await copyTextToClipboard(url);
      if (copied) {
        toast.success(reset ? 'New share link copied' : 'Share link copied');
      } else {
        toast.error('Could not copy share link');
      }
      return copied;
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not create share link'));
      throw err;
    }
  }

  async function handleAddPerson(displayName: string): Promise<void> {
    const trimmed = displayName.trim();
    if (!trimmed) return;
    try {
      await api.members.add(expense.group_id, { display_name: trimmed });
      await Promise.all([
        loadItemization(expense.id, { silent: true }),
        onRefreshGroup?.(),
      ]);
      toast.success(`Added ${trimmed}`);
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not add person'));
      throw err;
    }
  }

  async function handleItemizedDeleteExpense(): Promise<void> {
    if (hasActiveSettlements) {
      toast.error(
        disableSettleActions
          ? "Expenses with active settlements can't be deleted"
          : 'Void active settlements before deleting this expense',
      );
      return;
    }
    await onDeleteExpense(expense);
  }

  function hydrateMobileForm(exp: Expense): void {
    editTitle = exp.title;
    editDate = exp.expense_date ? exp.expense_date.slice(0, 10) : '';
    editCurrency = exp.settle_currency;
    editAmountInput = minorToInputString(exp.settle_amount_minor, exp.settle_currency);
    editPaidByMemberId = exp.paid_by_member_id;
    editBaseline = {
      title: editTitle.trim(),
      date: editDate,
      currency: editCurrency,
      amountMinor: exp.settle_amount_minor,
      payer: editPaidByMemberId,
    };
    splitBaseline = null;
    splitResetNonce += 1;
  }

  function splitSignature(draft: SplitDraft): string {
    const shares = draft.splits.map((s) => [s.member_id, s.share_minor, s.input_value_minor]);
    return JSON.stringify([draft.split_type, draft.split_scope, draft.isValid, shares]);
  }

  function startMobileEdit(): void {
    hydrateMobileForm(expense);
    mobileEditing = true;
  }

  let withdrawQuestion = () => {};
  onDestroy(() => withdrawQuestion());

  function cancelMobileEdit(): void {
    if (saving) return;
    const leave = () => (mobileEditing = false);
    // The question covers the whole page, which the landing demo must not do.
    if (mobileFormDirty && !forceMobile) withdrawQuestion = confirmDiscard(leave);
    else leave();
  }

  /** While true, `expense` should hold still: the split editor would pick up a refreshed split. */
  export function isEditing(): boolean {
    return mobileEditing;
  }

  /** For the sheet around this, which asks before closing or refuses to. */
  export function editState(): EditState {
    const items = itemsRef?.editState() ?? 'clean';
    if (saving || items === 'saving') return 'saving';
    return mobileFormDirty || items === 'dirty' ? 'dirty' : 'clean';
  }

  let memberMap = $derived.by(() => {
    const map = new Map<string, GroupMember>();
    for (const m of members) map.set(m.id, m);
    return map;
  });

  let currencyCodes = $derived.by(() => {
    const raw =
      group.available_currencies && group.available_currencies.length > 0
        ? [...group.available_currencies]
        : [group.default_currency];
    if (expense.settle_currency) raw.push(expense.settle_currency);
    const unique = Array.from(
      new Set(raw.map((c) => c.trim().toUpperCase()).filter(Boolean)),
    );
    return unique.length > 0 ? unique : ['USD'];
  });

  let currencyOptions = $derived<PopoverSelectOption[]>(
    currencyCodes.map((code) => {
      const info = getCurrencyInfo(code);
      return {
        value: info.code,
        label: info.code,
        sublabel: info.name,
        badge: info.symbol.trim(),
      };
    }),
  );

  function formatYouLabel(name: string, isCurrent: boolean): string {
    if (isCurrent && name.trim().toLowerCase() !== 'you') {
      return `${name} (you)`;
    }
    return name;
  }

  let memberOptions = $derived<PopoverSelectOption[]>(
    members.map((m) => ({
      value: m.id,
      label: formatYouLabel(m.display_name, m.id === currentMemberId),
      sublabel: m.user_id ? undefined : 'Unclaimed',
    })),
  );

  function memberDisplayName(memberId: string, fallback?: string): string {
    const m = memberMap.get(memberId);
    const base = m?.display_name ?? fallback ?? 'Member';
    return formatYouLabel(base, memberId === currentMemberId);
  }

  function memberShortName(memberId: string, fallback?: string): string {
    if (memberId === currentMemberId) return 'You';
    return memberMap.get(memberId)?.display_name ?? fallback ?? 'Member';
  }

  function formatExpenseDate(dateStr: string): string {
    if (!dateStr) return '—';
    const parts = dateStr.slice(0, 10).split('-').map(Number);
    if (parts.length !== 3 || parts.some(Number.isNaN)) return dateStr;
    const d = new Date(parts[0], parts[1] - 1, parts[2]);
    return d.toLocaleDateString('en-US', {
      month: 'short',
      day: 'numeric',
      year: 'numeric',
    });
  }

  function formatTimestamp(iso: string): string {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso.slice(0, 10);
    return d.toLocaleDateString('en-US', {
      month: 'short',
      day: 'numeric',
    });
  }

  function formatBps(bps: number): string {
    const val = bps / 100;
    if (Number.isInteger(val)) return `${val}%`;
    return `${val.toFixed(2).replace(/0+$/, '').replace(/\.$/, '')}%`;
  }

  let isAllGroupBackfill = $derived(
    expense.split_type === 'equal' && expense.split_scope === 'all_group',
  );

  let splitBadgeText = $derived.by(() => {
    if (expense.split_type === 'itemized') {
      const n = itemizedDetail?.items.length ?? expense.item_count ?? 0;
      return n > 0 ? `Itemized · ${n}` : 'Itemized';
    }
    const count = expense.splits?.length ?? 0;
    if (expense.split_type === 'equal') return `Equal · ${count}`;
    if (expense.split_type === 'exact') return `Exact · ${count}`;
    return `% · ${count}`;
  });

  let hasFxDiff = $derived(expense.paid_currency !== expense.settle_currency);

  let hasFxBreakdown = $derived(
    hasFxDiff || expense.paid_amount_minor !== expense.settle_amount_minor,
  );

  let fxRateDisplay = $derived.by(() => {
    if (!hasFxBreakdown || !hasFxDiff) {
      return null;
    }
    let rate: number | null = null;
    if (expense.fx_rate_micros && expense.fx_rate_micros > 0) {
      rate = expense.fx_rate_micros / 1_000_000;
    } else if (expense.paid_amount_minor > 0 && expense.settle_amount_minor > 0) {
      const paidFactor = Math.pow(10, getCurrencyInfo(expense.paid_currency).decimals);
      const settleFactor = Math.pow(10, getCurrencyInfo(expense.settle_currency).decimals);
      const paidMajor = expense.paid_amount_minor / paidFactor;
      const settleMajor = expense.settle_amount_minor / settleFactor;
      if (paidMajor > 0) rate = settleMajor / paidMajor;
    }
    if (rate === null || !Number.isFinite(rate)) return null;
    const formatted =
      rate >= 100
        ? rate.toFixed(2)
        : rate >= 1
          ? rate.toFixed(4).replace(/0+$/, '').replace(/\.$/, '')
          : rate.toFixed(6).replace(/0+$/, '').replace(/\.$/, '');
    return `1 ${expense.paid_currency} = ${formatted} ${expense.settle_currency}`;
  });

  let participantRows = $derived.by(() =>
    (expense.splits ?? []).map((sp) => {
      const isPayer = sp.member_id === expense.paid_by_member_id;
      const remaining = Math.max(0, sp.share_minor - sp.settled_minor);
      const isSettled = !isPayer && sp.share_minor > 0 && remaining === 0;
      const pctLabel =
        expense.split_type === 'percentage' && sp.input_value_minor != null
          ? formatBps(sp.input_value_minor)
          : null;
      return {
        sp,
        isPayer,
        remaining,
        isSettled,
        pctLabel,
        displayName: memberDisplayName(sp.member_id, sp.member_name),
      };
    }),
  );

  let settlementSummary = $derived.by(() => {
    const debtors = participantRows.filter((r) => !r.isPayer && r.sp.share_minor > 0);
    if (debtors.length === 0) return null;
    const settled = debtors.filter((r) => r.isSettled).length;
    return { total: debtors.length, settled, allSettled: settled === debtors.length };
  });

  let linkedSettlements = $derived.by(() =>
    settlements
      .map((s) => {
        const matching = (s.allocations ?? []).filter((a) => a.expense_id === expense.id);
        if (matching.length === 0) return null;
        const allocatedMinor = matching.reduce((acc, a) => acc + a.amount_minor, 0);
        return {
          settlement: s,
          allocatedMinor,
          isVoided: Boolean(s.voided_at),
        };
      })
      .filter((item): item is NonNullable<typeof item> => item !== null),
  );

  let hasActiveSettlements = $derived(
    (expense.splits ?? []).some((s) => s.settled_minor > 0) ||
      linkedSettlements.some((item) => !item.isVoided),
  );

  // Mobile edit form derived helpers
  let initialSplitsForEditor = $derived<ExpenseSplitInput[]>(
    (expense.splits ?? []).map((s) => ({
      member_id: s.member_id,
      share_minor: s.share_minor,
      input_value_minor: s.input_value_minor ?? undefined,
    })),
  );

  let settledByMember = $derived.by<Record<string, number>>(() => {
    const map: Record<string, number> = {};
    for (const s of expense.splits ?? []) {
      if (s.settled_minor > 0) map[s.member_id] = s.settled_minor;
    }
    return map;
  });

  let editCurrencyInfo = $derived(getCurrencyInfo(editCurrency));
  let parsedEditMinor = $derived(parseToMinor(editAmountInput, editCurrency) ?? 0);
  let editAmountError = $derived(getAmountValidationError(editAmountInput, editCurrency));

  let detailsPatch = $derived.by<UpdateExpensePayload>(() => ({
    ...(editTitle.trim() !== editBaseline.title && { title: editTitle.trim() }),
    ...(editDate !== editBaseline.date && { expense_date: editDate.trim() }),
    ...(editPaidByMemberId !== editBaseline.payer && { paid_by_member_id: editPaidByMemberId }),
  }));
  let moneyChanged = $derived(
    !isItemized &&
      (editCurrency !== editBaseline.currency ||
        parseToMinor(editAmountInput, editCurrency) !== editBaseline.amountMinor ||
        (splitBaseline !== null && splitSignature(editSplitDraft) !== splitBaseline)),
  );
  let mobileFormDirty = $derived(
    mobileEditing && (Object.keys(detailsPatch).length > 0 || moneyChanged),
  );

  let canSaveMobileEdit = $derived(
    !saving &&
      editTitle.trim().length > 0 &&
      DATE_RE.test(editDate.trim()) &&
      Boolean(editPaidByMemberId) &&
      (isItemized ||
        (!editAmountError &&
          parsedEditMinor > 0 &&
          parsedEditMinor <= MAX_AMOUNT_MINOR &&
          editSplitDraft.isValid &&
          editSplitDraft.splits.length > 0)),
  );

  function computeFxRateMicros(
    paidMinor: number,
    paidCurrency: string,
    settleMinor: number,
    settleCurrency: string,
  ): number | null {
    if (paidMinor <= 0 || settleMinor <= 0 || paidCurrency === settleCurrency) {
      return null;
    }
    const paidFactor = Math.pow(10, getCurrencyInfo(paidCurrency).decimals);
    const settleFactor = Math.pow(10, getCurrencyInfo(settleCurrency).decimals);
    const paidMajor = paidMinor / paidFactor;
    const settleMajor = settleMinor / settleFactor;
    if (paidMajor <= 0) return null;
    const micros = Math.round((settleMajor / paidMajor) * 1_000_000);
    return micros > 0 ? micros : null;
  }

  function moneyPatch(): UpdateExpensePayload {
    const split = {
      split_type: editSplitDraft.split_type,
      split_scope: editSplitDraft.split_scope,
      splits: editSplitDraft.splits,
    };
    if (!hasFxDiff) {
      return {
        ...split,
        paid_currency: editCurrency,
        settle_currency: editCurrency,
        paid_amount_minor: parsedEditMinor,
        settle_amount_minor: parsedEditMinor,
      };
    }
    const fxMicros = computeFxRateMicros(
      expense.paid_amount_minor,
      expense.paid_currency,
      parsedEditMinor,
      expense.settle_currency,
    );
    return {
      ...split,
      settle_amount_minor: parsedEditMinor,
      fx_source: 'manual',
      ...(fxMicros !== null && { fx_rate_micros: fxMicros }),
    };
  }

  /** Sends only what was changed, so someone else's edit to the rest of the expense isn't undone. */
  async function handleSaveMobileEdit(): Promise<void> {
    if (!canSaveMobileEdit) return;
    if (!mobileFormDirty) {
      mobileEditing = false;
      return;
    }
    const patch = { ...detailsPatch, ...(moneyChanged && moneyPatch()) };
    const res = await onUpdateExpense(expense.id, patch);
    if (res !== false) {
      mobileEditing = false;
    }
  }

  async function handleVoidSettlement(s: Settlement): Promise<void> {
    if (voidingSettlementId) return;
    voidingSettlementId = s.id;
    try {
      await onVoidSettlement(s);
    } finally {
      voidingSettlementId = null;
    }
  }
</script>

<div class="ei-root {forceMobile ? 'ei-force-mobile' : ''}">
  <!-- Header -->
  <header class="ei-header" data-sheet-drag>
    <button type="button" class="ei-back-btn" disabled={mobileEditing && saving} onclick={onClose}>
      <Icon name="chevron-left" size={14} strokeWidth={2} />
      <span>{backLabel}</span>
    </button>

    <div class="ei-header-right">
      <button
        type="button"
        class="ei-mobile-edit-btn {mobileEditing ? 'active' : ''}"
        disabled={saving}
        onclick={mobileEditing ? cancelMobileEdit : startMobileEdit}
      >
        {#if mobileEditing}
          <span>Cancel</span>
        {:else}
          <Icon name="edit" size={12} />
          <span>Edit</span>
        {/if}
      </button>
      <kbd class="ei-desktop-only" title="Press Esc to return to Balances">Esc</kbd>
    </div>
  </header>

  <!-- Scrollable Inspector Body -->
  <div class="ei-scroll" data-sheet-scroll>
    {#if mobileEditing}
      <!-- Mobile-Only Edit Form (< 768px) -->
      <section class="ei-mobile-form" aria-label="Edit expense">
        <div class="ei-field">
          <label class="ei-label" for="ei-m-title">Title</label>
          <input
            id="ei-m-title"
            bind:value={editTitle}
            type="text"
            maxlength={200}
            class="input ei-title-input"
            placeholder="Expense title"
            autocomplete="off"
          />
        </div>

        {#if !isItemized}
          <div class="ei-row-2">
            <div class="ei-field flex-1">
              <label class="ei-label" for="ei-m-amount">
                {hasFxDiff ? `Settled amount (${expense.settle_currency})` : 'Amount'}
              </label>
              <div class="ei-money-box {editAmountError ? 'has-error' : ''}">
                <span class="ei-sym">{editCurrencyInfo.symbol.trim()}</span>
                <input
                  id="ei-m-amount"
                  bind:value={editAmountInput}
                  type="text"
                  inputmode={editCurrencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
                  class="ei-money-input mono-num {editAmountError ? 'is-invalid' : ''}"
                  placeholder={amountPlaceholder(editCurrencyInfo.code)}
                  aria-invalid={editAmountError ? 'true' : undefined}
                  aria-describedby={editAmountError ? mobileAmountErrorId : undefined}
                />
              </div>
              {#if editAmountError}
                <p id={mobileAmountErrorId} class="ei-form-err" role="alert">
                  <Icon name="alert-circle" size={11} />
                  <span>{editAmountError}</span>
                </p>
              {/if}
            </div>

            {#if !hasFxDiff}
              <div class="ei-field">
                <span class="ei-label">Currency</span>
                <span
                  title={hasActiveSettlements
                    ? 'Cannot change currency — expense has active settlements'
                    : undefined}
                >
                  <PopoverSelect
                    options={currencyOptions}
                    value={editCurrency}
                    disabled={hasActiveSettlements}
                    ariaLabel="Expense currency"
                    minWidth={136}
                    onSelect={(val) => {
                      editCurrency = val;
                    }}
                  />
                </span>
              </div>
            {/if}
          </div>

          {#if hasFxDiff}
            <p class="ei-form-hint mono-num">
              Originally paid {formatMinor(expense.paid_amount_minor, expense.paid_currency, { showCode: true })}.
            </p>
          {/if}
        {/if}

        <div class="ei-row-2">
          <div class="ei-field flex-1">
            <label class="ei-label" for="ei-m-date">Date</label>
            <input
              id="ei-m-date"
              bind:value={editDate}
              type="date"
              class="input ei-date-input"
            />
          </div>

          <div class="ei-field flex-1">
            <span class="ei-label">Paid by</span>
            <span
              title={hasActiveSettlements
                ? 'Cannot change payer — expense has active settlements'
                : undefined}
            >
              <PopoverSelect
                options={memberOptions}
                value={editPaidByMemberId}
                disabled={hasActiveSettlements}
                ariaLabel="Paid by member"
                minWidth={154}
                onSelect={(val) => {
                  editPaidByMemberId = val;
                }}
              />
            </span>
          </div>
        </div>

        {#if hasActiveSettlements}
          <p class="ei-form-hint">
            {isItemized
              ? 'Payer is locked while settlements are active.'
              : 'Payer and currency are locked while settlements are active.'}
          </p>
        {/if}

        {#if isItemized}
          <p class="ei-form-hint">
            Line items, tax, tip, and claims are edited directly in the itemized view.
          </p>
        {:else}
          <div class="ei-field">
            <span class="ei-label">Split</span>
            <SplitPopover
              {members}
              totalMinor={parsedEditMinor}
              currency={editCurrency}
              splitType={nonItemizedSplitType}
              splitScope={expense.split_scope}
              initialSplits={initialSplitsForEditor}
              resetKey={`${expense.id}-${splitResetNonce}`}
              mode="inline"
              {hideBackfill}
              {settledByMember}
              onChange={(draft) => {
                editSplitDraft = draft;
                splitBaseline ??= splitSignature(draft);
              }}
            />
          </div>
        {/if}
      </section>
    {/if}

    <div
      class="ei-readonly-body {mobileEditing ? 'ei-hidden' : ''}"
      hidden={mobileEditing}
    >
      {#if !isItemized}
      <!-- Compact Read-Only Summary (regular equal/exact/percentage expenses; itemized renders its own header) -->
      <section class="ei-summary" aria-label="Expense summary">
        <div class="ei-summary-top">
          <h2 class="ei-title">{expense.title}</h2>
          <div class="ei-hero-row">
            <span class="ei-hero-amount mono-num">
              {formatMinor(
                isItemized
                  ? (itemizedDetail?.summary.settle_total_minor ?? expense.settle_amount_minor)
                  : expense.settle_amount_minor,
                expense.settle_currency,
              )}
            </span>
            <span class="ei-currency-tag mono-num">{expense.settle_currency}</span>
          </div>
        </div>

        <dl class="ei-meta-grid">
          <div class="ei-meta-item">
            <dt class="ei-meta-label">Date</dt>
            <dd class="ei-meta-value">{formatExpenseDate(expense.expense_date)}</dd>
          </div>
          <div class="ei-meta-item">
            <dt class="ei-meta-label">Paid by</dt>
            <dd class="ei-meta-value">{memberDisplayName(expense.paid_by_member_id)}</dd>
          </div>
          <div class="ei-meta-item">
            <dt class="ei-meta-label">Split</dt>
            <dd class="ei-meta-value ei-meta-split">
              <span class="ei-split-badge">{splitBadgeText}</span>
              {#if isAllGroupBackfill && !hideBackfill && !hideBackfillNotice}
                <span
                  class="ei-backfill-dot"
                  role="img"
                  title="All-group equal split — includes future members with backfill enabled"
                  aria-label="All-group equal split"
                ></span>
              {/if}
            </dd>
          </div>
        </dl>

        {#if isAllGroupBackfill && !hideBackfill && !hideBackfillNotice}
          <p class="ei-backfill-note">
            <span class="ei-backfill-dot" aria-hidden="true"></span>
            <span>All-group equal split — includes future members with backfill enabled.</span>
          </p>
        {/if}
      </section>
      {/if}

      <!-- FX Breakdown (only when paid currency differs from settle currency) -->
      {#if hasFxBreakdown}
        <section class="ei-section" aria-label="FX breakdown">
          <div class="ei-section-head">
            <span class="ei-section-title">FX breakdown</span>
            {#if expense.fx_source}
              <span class="ei-fx-source-pill">
                {expense.fx_source === 'auto' ? 'Auto FX' : 'Manual FX'}
              </span>
            {/if}
          </div>

          <div class="ei-fx-card">
            <div class="ei-fx-row">
              <span class="ei-fx-label">Paid</span>
              <span class="ei-fx-val mono-num">
                {formatMinor(expense.paid_amount_minor, expense.paid_currency, { showCode: true })}
              </span>
            </div>
            <div class="ei-fx-row">
              <span class="ei-fx-label">Settled in</span>
              <span class="ei-fx-val mono-num">
                {formatMinor(expense.settle_amount_minor, expense.settle_currency, { showCode: true })}
              </span>
            </div>
            {#if fxRateDisplay}
              <div class="ei-fx-row ei-fx-rate-row">
                <span class="ei-fx-label">Rate</span>
                <span class="ei-fx-rate mono-num">{fxRateDisplay}</span>
              </div>
            {/if}
          </div>
        </section>
      {/if}

      {#if isItemized}
        <!-- Itemized Expense Section (v2) -->
        <section class="ei-itemized-section" aria-label="Itemized receipt">
          {#if loadingItemized && !itemizedDetail}
            <div class="ei-it-loading">Loading receipt items…</div>
          {:else if itemizedError && !itemizedDetail}
            <div class="ei-it-error">
              <span>{itemizedError}</span>
              <button
                type="button"
                class="btn btn-sm"
                onclick={() => void loadItemization(expense.id)}
              >
                Retry
              </button>
            </div>
          {:else if itemizedDetail}
            <ExpenseItems
              bind:this={itemsRef}
              detail={itemizedDetail}
              currentMemberId={itemizedDetail.viewer_member_id ?? currentMemberId}
              canAssignOthers={itemizedDetail.can_assign_others}
              canSelfClaim={true}
              variant="inspector"
              onToggleClaim={handleToggleClaim}
              onSetClaims={handleSetClaims}
              onAddItem={handleAddItem}
              onUpdateItem={handleUpdateItem}
              onDeleteItem={handleDeleteItem}
              onUpdateCharges={handleUpdateCharges}
              onCopyLink={() => handleCopyShareLink(false)}
              onResetLink={() => handleCopyShareLink(true)}
              onGetShareLink={() => fetchShareUrl()}
              onAddPerson={handleAddPerson}
              onDeleteExpense={handleItemizedDeleteExpense}
              onSettleMember={(memberId, amountMinor) =>
                onSettleSplit(itemizedDetail?.expense ?? expense, memberId, amountMinor)}
            />
          {/if}
        </section>
      {/if}

      <!-- Per-Member Split Breakdown & Settle Actions (regular equal/exact/percentage expenses) -->
      {#if !isItemized}
        <section class="ei-section" aria-label="Split breakdown">
          <div class="ei-section-head">
            <span class="ei-section-title">Split breakdown</span>
            {#if !disableSettleActions && settlementSummary}
              <span
                class="ei-section-sub mono-num {settlementSummary.allSettled ? 'text-pos' : ''}"
              >
                {#if settlementSummary.allSettled}
                  All settled
                {:else}
                  {settlementSummary.settled}/{settlementSummary.total} settled
                {/if}
              </span>
            {:else}
              <span class="ei-section-sub mono-num">{expense.settle_currency}</span>
            {/if}
          </div>

          <div class="ei-part-list">
            {#each participantRows as row (row.sp.member_id)}
              <div class="ei-part-row">
                <div class="ei-part-left">
                  <span class="ei-part-name" title={row.displayName}>
                    {row.displayName}
                  </span>
                  <span class="ei-part-share mono-num">
                    {formatMinor(row.sp.share_minor, expense.settle_currency)}
                    {#if row.pctLabel}
                      <span class="ei-part-pct">({row.pctLabel})</span>
                    {/if}
                    {#if !row.isPayer && row.sp.settled_minor > 0 && row.remaining > 0}
                      <span class="ei-part-partial">
                        · {formatMinor(row.sp.settled_minor, expense.settle_currency)} paid, {formatMinor(row.remaining, expense.settle_currency)} left
                      </span>
                    {/if}
                  </span>
                </div>

                <div class="ei-part-right">
                  {#if row.isPayer}
                    <span class="ei-badge payer">Paid by</span>
                  {:else if row.isSettled}
                    <span class="ei-badge settled">Settled ✓</span>
                  {:else if row.remaining > 0}
                    {#if !hideSettle}
                      {#if inertSettle}
                        <button
                          type="button"
                          class="ei-settle-btn ei-settle-inert"
                          aria-disabled="true"
                          tabindex={-1}
                          onclick={(e) => {
                            e.preventDefault();
                          }}
                        >
                          Settle
                        </button>
                      {:else}
                        <button
                          type="button"
                          class="ei-settle-btn"
                          onclick={() => onSettleSplit(expense, row.sp.member_id)}
                        >
                          Settle
                        </button>
                      {/if}
                    {/if}
                  {:else}
                    <span class="ei-badge muted mono-num">
                      {formatMinor(0, expense.settle_currency)}
                    </span>
                  {/if}
                </div>
              </div>
            {/each}
          </div>
        </section>
      {/if}

      <!-- Linked Settlement History -->
      {#if linkedSettlements.length > 0}
        <section class="ei-section" aria-label="Linked settlements">
          <div class="ei-section-head">
            <span class="ei-section-title">Linked settlements</span>
            <span class="ei-section-sub mono-num">{linkedSettlements.length}</span>
          </div>

          <div class="ei-history-list">
            {#each linkedSettlements as item (item.settlement.id)}
              <div class="ei-history-row {item.isVoided ? 'voided' : ''}">
                <div class="ei-history-main">
                  <div class="ei-history-parties">
                    <span>{memberShortName(item.settlement.from_member_id)}</span>
                    <Icon name="arrow-right" size={11} class="ei-arrow-ic" />
                    <span>{memberShortName(item.settlement.to_member_id)}</span>
                  </div>
                  <div class="ei-history-meta">
                    <span class="ei-history-amt mono-num">
                      {formatMinor(item.allocatedMinor, item.settlement.currency)}
                    </span>
                    {#if item.settlement.payment_method}
                      <span class="ei-meta-sep" aria-hidden="true">·</span>
                      <span>{getPaymentMethodLabel(item.settlement.payment_method)}</span>
                    {/if}
                    <span class="ei-meta-sep" aria-hidden="true">·</span>
                    <span>{formatTimestamp(item.settlement.created_at)}</span>
                  </div>
                  {#if item.settlement.note}
                    <p class="ei-history-note">{item.settlement.note}</p>
                  {/if}
                </div>

                {#if item.isVoided || !disableSettleActions}
                  <div class="ei-history-action">
                    {#if item.isVoided}
                      <span class="ei-badge muted">Voided</span>
                    {:else}
                      <button
                        type="button"
                        class="ei-void-btn"
                        disabled={voidingSettlementId === item.settlement.id}
                        title="Void this settlement"
                        onclick={() => void handleVoidSettlement(item.settlement)}
                      >
                        {voidingSettlementId === item.settlement.id ? '...' : 'Void'}
                      </button>
                    {/if}
                  </div>
                {/if}
              </div>
            {/each}
          </div>
        </section>
      {/if}

      <!-- Change History Timeline -->
      {#if !hideHistory}
        <ExpenseChangeHistory
          groupId={group.id}
          {expense}
          {members}
          {currentMemberId}
          simplifyDebts={group.simplify_debts}
          {settlements}
          {balances}
          {syncVersion}
        />
      {/if}
    </div>
  </div>

  {#if mobileEditing}
    <footer class="ei-footer ei-mobile-save-bar">
      <button type="button" class="btn btn-sm" disabled={saving} onclick={cancelMobileEdit}>
        Cancel
      </button>
      <button
        type="button"
        class="btn btn-sm btn-primary flex-1"
        disabled={!canSaveMobileEdit}
        onclick={() => void handleSaveMobileEdit()}
      >
        {saving ? 'Saving...' : 'Save changes'}
      </button>
    </footer>
  {/if}

  <!-- Footer Danger Action (regular expenses, or fallback while itemized detail is unavailable) -->
  {#if !mobileEditing && (!isItemized || !itemizedDetail)}
    <footer class="ei-footer">
      {#if hasActiveSettlements}
        <p id="ei-delete-guard" class="ei-delete-guard">
          <Icon name="lock" size={11} />
          <span>
            {disableSettleActions
              ? "Expenses with active settlements can't be deleted."
              : 'Void active settlements above before deleting this expense.'}
          </span>
        </p>
      {/if}
      <button
        type="button"
        class="ei-delete-btn"
        disabled={saving || hasActiveSettlements}
        title={hasActiveSettlements
          ? disableSettleActions
            ? 'Cannot delete an expense with active settlements'
            : 'Cannot delete an expense with active settlements — void settlements first'
          : 'Delete expense'}
        aria-describedby={hasActiveSettlements ? 'ei-delete-guard' : undefined}
        onclick={() => void onDeleteExpense(expense)}
      >
        <Icon name="trash" size={13} />
        <span>Delete expense</span>
        {#if !hasActiveSettlements}
          <kbd class="ei-desktop-only">⌫</kbd>
        {/if}
      </button>
    </footer>
  {/if}
</div>

<style>
  .ei-root {
    width: 100%;
    height: 100%;
    display: flex;
    flex-direction: column;
    background: #fafbfc;
    color: var(--ink-primary);
  }

  .ei-header {
    height: var(--header-height);
    padding: 0 14px 0 10px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-shrink: 0;
  }

  .ei-header-right {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .ei-back-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 28px;
    padding: 0 8px 0 6px;
    border-radius: var(--radius-sm);
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .ei-back-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  /* Mobile-only Edit button (hidden on desktop >= 768px) */
  .ei-mobile-edit-btn {
    display: none;
    align-items: center;
    gap: 5px;
    height: 28px;
    padding: 0 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 12px;
    font-weight: 500;
  }

  .ei-mobile-edit-btn.active {
    background: var(--bg-subtle);
    color: var(--ink-secondary);
  }

  .ei-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 16px 14px 20px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .ei-readonly-body {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .ei-hidden {
    display: none;
  }

  /* Mobile Edit Form */
  .ei-mobile-form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .ei-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }

  .ei-field.flex-1 {
    flex: 1;
  }

  .ei-label {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  .ei-title-input {
    font-weight: 500;
  }

  .ei-row-2 {
    display: flex;
    gap: 8px;
    align-items: flex-end;
  }

  .ei-money-box {
    display: flex;
    align-items: center;
    gap: 4px;
    height: 30px;
    padding: 0 8px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    transition: border-color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  .ei-money-box:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .ei-money-box.has-error {
    border-color: var(--neg-ink);
  }

  .ei-money-box.has-error:focus-within {
    border-color: var(--neg-ink);
    box-shadow: 0 0 0 3px rgba(225, 29, 72, 0.14);
  }

  .ei-money-input.is-invalid {
    color: var(--neg-ink);
  }

  .ei-form-err {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11px;
    font-weight: 500;
    color: var(--neg-ink);
    line-height: 1.3;
  }

  .ei-sym {
    font-size: 11.5px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .ei-money-input {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    text-align: right;
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .ei-date-input {
    height: 30px;
    font-size: 12px;
    padding: 0 7px;
  }

  .ei-form-hint {
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 1.4;
  }

  .ei-footer.ei-mobile-save-bar {
    flex-direction: row;
    align-items: center;
    gap: 8px;
  }

  .ei-mobile-save-bar .flex-1 {
    flex: 1;
  }

  /* Summary Card */
  .ei-summary {
    display: flex;
    flex-direction: column;
    gap: 11px;
    padding: 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .ei-summary-top {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .ei-title {
    font-size: 14.5px;
    font-weight: 600;
    letter-spacing: -0.015em;
    line-height: 1.35;
    color: var(--ink-primary);
    word-break: break-word;
  }

  .ei-hero-row {
    display: flex;
    align-items: baseline;
    gap: 6px;
  }

  .ei-hero-amount {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.025em;
    color: var(--ink-primary);
  }

  .ei-currency-tag {
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-muted);
    background: var(--bg-subtle);
    padding: 1px 5px;
    border-radius: var(--radius-xs);
  }

  .ei-meta-grid {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding-top: 8px;
    border-top: 1px solid var(--border-subtle);
  }

  .ei-meta-item {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    min-height: 20px;
  }

  .ei-meta-label {
    font-size: 11.5px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .ei-meta-value {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    text-align: right;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-meta-split {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .ei-split-badge {
    display: inline-flex;
    align-items: center;
    height: 20px;
    padding: 0 7px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 11px;
    font-weight: 500;
  }

  .ei-backfill-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--pos-ink);
    opacity: 0.82;
    flex-shrink: 0;
    box-shadow: 0 0 0 2px var(--pos-bg);
  }

  .ei-backfill-note {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    background: var(--pos-bg);
    color: var(--pos-ink);
    font-size: 11px;
    line-height: 1.35;
  }

  /* Sections */
  .ei-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ei-section-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .ei-section-title {
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-secondary);
  }

  .ei-section-sub {
    font-size: 11px;
    color: var(--ink-muted);
  }

  /* FX Breakdown */
  .ei-fx-source-pill {
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    padding: 1px 6px;
    border-radius: var(--radius-full);
  }

  .ei-fx-card {
    padding: 9px 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .ei-fx-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .ei-fx-label {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .ei-fx-val {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .ei-fx-rate-row {
    padding-top: 5px;
    border-top: 1px solid var(--border-subtle);
  }

  .ei-fx-rate {
    font-size: 11px;
    color: var(--ink-secondary);
  }

  /* Split Breakdown List */
  .ei-part-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .ei-part-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .ei-part-left {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  .ei-part-name {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-part-share {
    font-size: 11px;
    color: var(--ink-secondary);
  }

  .ei-part-pct {
    color: var(--ink-muted);
    margin-left: 2px;
  }

  .ei-part-partial {
    color: var(--pos-ink);
  }

  .ei-part-right {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex-shrink: 0;
  }

  .ei-badge {
    font-size: 10.5px;
    font-weight: 500;
    padding: 2px 7px;
    border-radius: var(--radius-full);
    white-space: nowrap;
  }

  .ei-badge.payer {
    background: var(--bg-subtle);
    color: var(--ink-secondary);
  }

  .ei-badge.settled {
    background: var(--pos-bg);
    color: var(--pos-ink);
  }

  .ei-badge.muted {
    background: var(--bg-subtle);
    color: var(--ink-muted);
  }

  .ei-settle-btn {
    height: 24px;
    padding: 0 9px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 11px;
    font-weight: 500;
    white-space: nowrap;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .ei-settle-btn:hover {
    background: var(--action-primary);
    border-color: var(--action-primary);
    color: var(--ink-inverse);
  }

  .ei-settle-btn.ei-settle-inert {
    cursor: default;
  }

  .ei-settle-btn.ei-settle-inert:hover {
    background: var(--bg-canvas);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
  }

  /* Linked Settlement History */
  .ei-history-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .ei-history-row {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .ei-history-row.voided {
    opacity: 0.6;
  }

  .ei-history-row.voided .ei-history-parties,
  .ei-history-row.voided .ei-history-amt {
    text-decoration: line-through;
  }

  .ei-history-main {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .ei-history-parties {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    flex-wrap: wrap;
  }

  .ei-history-main :global(.ei-arrow-ic) {
    color: var(--ink-muted);
  }

  .ei-history-meta {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11px;
    color: var(--ink-muted);
    flex-wrap: wrap;
  }

  .ei-history-amt {
    color: var(--ink-secondary);
    font-weight: 500;
  }

  .ei-meta-sep {
    opacity: 0.6;
  }

  .ei-history-note {
    font-size: 11px;
    color: var(--ink-secondary);
    margin-top: 2px;
    word-break: break-word;
  }

  .ei-history-action {
    flex-shrink: 0;
  }

  .ei-void-btn {
    height: 22px;
    padding: 0 7px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 11px;
    font-weight: 500;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .ei-void-btn:hover:not(:disabled) {
    background: var(--neg-bg);
    border-color: var(--neg-border);
    color: var(--neg-ink);
  }

  /* Footer */
  .ei-scroll:last-child {
    padding-bottom: calc(20px + var(--panel-bottom-inset, 0px));
  }

  .ei-footer {
    padding: 10px 14px calc(10px + var(--panel-bottom-inset, 0px));
    border-top: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: flex;
    flex-direction: column;
    gap: 7px;
    flex-shrink: 0;
  }

  .ei-delete-guard {
    display: flex;
    align-items: flex-start;
    gap: 5px;
    font-size: 11px;
    line-height: 1.35;
    color: var(--ink-muted);
  }

  .ei-delete-guard :global(.ic) {
    margin-top: 2px;
  }

  .ei-delete-btn {
    width: 100%;
    height: 30px;
    padding: 0 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--neg-ink);
    font-size: 12px;
    font-weight: 500;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease;
  }

  .ei-delete-btn:hover:not(:disabled) {
    background: var(--neg-bg);
    border-color: var(--neg-border);
  }

  /* Itemized Section Styles */
  .ei-itemized-section {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .ei-it-loading,
  .ei-it-error {
    padding: 14px 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    font-size: 12px;
    color: var(--ink-secondary);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .ei-it-error {
    color: var(--neg-ink);
    border-color: var(--neg-border);
    background: var(--neg-bg);
  }

  /* Touch targets in the mobile sheet. The landing phone is a scaled drawing and keeps its own sizes. */
  :global(.rp-sheet) .ei-scroll {
    overscroll-behavior: contain;
  }

  :global(.rp-sheet) .ei-header {
    padding: 0 8px 0 4px;
  }

  :global(.rp-sheet) .ei-back-btn,
  :global(.rp-sheet) .ei-mobile-edit-btn {
    height: 44px;
    min-width: 44px;
    padding-inline: 10px;
    font-size: 14px;
  }

  :global(.rp-sheet) .ei-mobile-edit-btn {
    border-color: transparent;
    background: transparent;
  }

  :global(.rp-sheet) .ei-footer .btn,
  :global(.rp-sheet) .ei-delete-btn {
    height: 44px;
    padding-inline: 16px;
    font-size: 14px;
  }

  :global(.rp-sheet) .ei-mobile-form .input,
  :global(.rp-sheet) .ei-money-box,
  :global(.rp-sheet) .ei-money-input,
  :global(.rp-sheet) .ei-mobile-form :global(.ps-trigger) {
    height: 44px;
  }

  .ei-root.ei-force-mobile .ei-mobile-edit-btn {
    display: inline-flex;
  }

  .ei-root.ei-force-mobile .ei-desktop-only {
    display: none;
  }

  @media (max-width: 767px) {
    .ei-mobile-edit-btn {
      display: inline-flex;
    }

    .ei-desktop-only {
      display: none;
    }
  }
</style>
