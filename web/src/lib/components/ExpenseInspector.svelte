<script lang="ts">
  import { onMount } from 'svelte';
  import ExpenseSharePopover from './ExpenseSharePopover.svelte';
  import Icon from './Icon.svelte';
  import ItemizedAllocator from './ItemizedAllocator.svelte';
  import ItemizedTotalsSummary from './ItemizedTotalsSummary.svelte';
  import Modal from './Modal.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import SplitPopover, { type SplitDraft } from './SplitPopover.svelte';
  import { api } from '../api/client';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
  } from '../currency';
  import { extractErrorMessage, getPaymentMethodLabel } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type {
    DefaultSplitType,
    Expense,
    ExpenseSplitInput,
    ExtraChargeMode,
    Group,
    GroupMember,
    ItemizedDetailResponse,
    ResolveUnallocatedStrategy,
    Settlement,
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
    saving?: boolean;
    onClose: () => void;
    onUpdateExpense: (
      expenseId: string,
      patch: UpdateExpensePayload,
    ) => boolean | void | Promise<boolean | void>;
    onDeleteExpense: (expense: Expense) => void | Promise<void>;
    onSettleSplit: (expense: Expense, memberId: string) => void;
    onVoidSettlement: (settlement: Settlement) => void | Promise<void>;
    onRefreshGroup?: () => void | Promise<void>;
  }

  let {
    expense,
    group,
    members,
    currentMemberId,
    settlements,
    saving = false,
    onClose,
    onUpdateExpense,
    onDeleteExpense,
    onSettleSplit,
    onVoidSettlement,
    onRefreshGroup,
  }: Props = $props();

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

  // Itemized state
  let itemizedDetail = $state<ItemizedDetailResponse | null>(null);
  let loadingItemized = $state(false);
  let itemizedBusy = $state(false);
  let itemizedError = $state<string | null>(null);
  let receiptLightboxOpen = $state(false);
  let chargesOpen = $state(false);
  let taxEdit = $state('');
  let tipEdit = $state('');
  let feeEdit = $state('');
  let discountEdit = $state('');

  let itemizedFetchSeq = 0;

  let isItemized = $derived(expense.split_type === 'itemized');
  let nonItemizedSplitType = $derived<DefaultSplitType>(
    expense.split_type === 'exact' || expense.split_type === 'percentage'
      ? expense.split_type
      : 'equal',
  );
  let isItemizedFinalized = $derived(
    (itemizedDetail?.allocation_status ?? expense.allocation_status) === 'finalized',
  );
  let settleCurrencyInfo = $derived(getCurrencyInfo(expense.settle_currency));
  let settleSymbol = $derived(settleCurrencyInfo.symbol.trim());

  onMount(() => {
    const handleResize = () => {
      if (window.innerWidth >= 768 && mobileEditing) {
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

  function syncChargeInputsFromDetail(d: ItemizedDetailResponse): void {
    const cur = d.expense.settle_currency;
    taxEdit = d.tax_minor > 0 ? minorToInputString(d.tax_minor, cur) : '';
    tipEdit = d.tip_minor > 0 ? minorToInputString(d.tip_minor, cur) : '';
    feeEdit = d.fee_minor > 0 ? minorToInputString(d.fee_minor, cur) : '';
    discountEdit = d.discount_minor > 0 ? minorToInputString(d.discount_minor, cur) : '';
  }

  async function loadItemization(expenseId: string): Promise<void> {
    const seq = ++itemizedFetchSeq;
    loadingItemized = true;
    itemizedError = null;
    try {
      const detail = await api.itemized.get(expenseId);
      if (seq !== itemizedFetchSeq || expense.id !== expenseId) return;
      itemizedDetail = detail;
      syncChargeInputsFromDetail(detail);
    } catch (err) {
      if (seq === itemizedFetchSeq) {
        itemizedError = extractErrorMessage(err, 'Could not load itemized receipt details');
      }
    } finally {
      if (seq === itemizedFetchSeq) {
        loadingItemized = false;
      }
    }
  }

  $effect(() => {
    const expId = expense.id;
    const updatedAt = expense.updated_at;
    const itemized = expense.split_type === 'itemized';
    if (!itemized) {
      itemizedDetail = null;
      itemizedError = null;
      chargesOpen = false;
      receiptLightboxOpen = false;
      return;
    }
    void updatedAt;
    void loadItemization(expId);
  });

  async function runItemizedMutation(
    action: () => Promise<ItemizedDetailResponse>,
    successToast?: string,
  ): Promise<void> {
    if (itemizedBusy) return;
    itemizedBusy = true;
    try {
      const next = await action();
      itemizedDetail = next;
      syncChargeInputsFromDetail(next);
      if (successToast) toast.success(successToast);
      await onRefreshGroup?.();
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not update itemization'));
    } finally {
      itemizedBusy = false;
    }
  }

  async function handleSaveCharges(): Promise<void> {
    if (!itemizedDetail) return;
    const cur = expense.settle_currency;
    const tax = taxEdit.trim() === '' ? 0 : parseToMinor(taxEdit, cur);
    const tip = tipEdit.trim() === '' ? 0 : parseToMinor(tipEdit, cur);
    const fee = feeEdit.trim() === '' ? 0 : parseToMinor(feeEdit, cur);
    const discount = discountEdit.trim() === '' ? 0 : parseToMinor(discountEdit, cur);
    if (tax === null || tip === null || fee === null || discount === null) {
      toast.error('Please enter valid non-negative amounts');
      return;
    }
    await runItemizedMutation(
      () =>
        api.itemized.update(expense.id, {
          tax_minor: tax,
          tip_minor: tip,
          fee_minor: fee,
          discount_minor: discount,
        }),
      'Charges updated',
    );
    chargesOpen = false;
  }

  async function handleChangeExtraChargeMode(mode: ExtraChargeMode): Promise<void> {
    await runItemizedMutation(() =>
      api.itemized.update(expense.id, { extra_charge_mode: mode }),
    );
  }

  async function handleFinalize(
    strategy: ResolveUnallocatedStrategy,
    fallbackMemberId?: string,
  ): Promise<void> {
    await runItemizedMutation(
      () =>
        api.itemized.finalize(expense.id, {
          resolve_unallocated: strategy,
          ...(fallbackMemberId ? { fallback_member_id: fallbackMemberId } : {}),
        }),
      'Itemized splits finalized',
    );
  }

  async function handleUnfinalize(): Promise<void> {
    await runItemizedMutation(
      () => api.itemized.unfinalize(expense.id),
      'Allocations reopened',
    );
  }

  function hydrateMobileForm(exp: Expense): void {
    editTitle = exp.title;
    editDate = exp.expense_date ? exp.expense_date.slice(0, 10) : '';
    editCurrency = exp.settle_currency;
    editAmountInput = minorToInputString(exp.settle_amount_minor, exp.settle_currency);
    editPaidByMemberId = exp.paid_by_member_id;
    splitResetNonce += 1;
  }

  function toggleMobileEdit(): void {
    if (mobileEditing) {
      mobileEditing = false;
    } else {
      hydrateMobileForm(expense);
      mobileEditing = true;
    }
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

  let memberOptions = $derived<PopoverSelectOption[]>(
    members.map((m) => ({
      value: m.id,
      label: m.id === currentMemberId ? `${m.display_name} (you)` : m.display_name,
      sublabel: m.user_id ? undefined : 'Unclaimed',
    })),
  );

  function memberDisplayName(memberId: string, fallback?: string): string {
    const m = memberMap.get(memberId);
    const base = m?.display_name ?? fallback ?? 'Member';
    return memberId === currentMemberId ? `${base} (you)` : base;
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
      const n = itemizedDetail?.progress.total_items ?? expense.item_count ?? 0;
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

  async function handleSaveMobileEdit(): Promise<void> {
    if (!canSaveMobileEdit) return;
    if (isItemized) {
      const res = await onUpdateExpense(expense.id, {
        title: editTitle.trim(),
        expense_date: editDate.trim(),
        paid_by_member_id: editPaidByMemberId,
      });
      if (res !== false) {
        mobileEditing = false;
      }
      return;
    }
    const patch: UpdateExpensePayload = {
      title: editTitle.trim(),
      expense_date: editDate.trim(),
      paid_by_member_id: editPaidByMemberId,
      split_type: editSplitDraft.split_type,
      split_scope: editSplitDraft.split_scope,
      splits: editSplitDraft.splits,
    };

    if (hasFxDiff) {
      patch.settle_amount_minor = parsedEditMinor;
      patch.fx_source = 'manual';
      const fxMicros = computeFxRateMicros(
        expense.paid_amount_minor,
        expense.paid_currency,
        parsedEditMinor,
        expense.settle_currency,
      );
      if (fxMicros !== null) {
        patch.fx_rate_micros = fxMicros;
      }
    } else {
      patch.paid_currency = editCurrency;
      patch.settle_currency = editCurrency;
      patch.paid_amount_minor = parsedEditMinor;
      patch.settle_amount_minor = parsedEditMinor;
    }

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

<div class="ei-root">
  <!-- Header -->
  <header class="ei-header">
    <button type="button" class="ei-back-btn" onclick={onClose}>
      <Icon name="chevron-left" size={14} strokeWidth={2} />
      <span>Balances</span>
    </button>

    <div class="ei-header-right">
      <button
        type="button"
        class="ei-mobile-edit-btn {mobileEditing ? 'active' : ''}"
        onclick={toggleMobileEdit}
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
  <div class="ei-scroll">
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
                  placeholder={editCurrencyInfo.decimals === 0 ? '0' : '0.00'}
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
                    searchable={currencyOptions.length > 6}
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
                searchable={members.length > 6}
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
              {settledByMember}
              onChange={(draft) => {
                editSplitDraft = draft;
              }}
            />
          </div>
        {/if}

        <div class="ei-mobile-save-bar">
          <button
            type="button"
            class="btn btn-sm"
            disabled={saving}
            onclick={() => (mobileEditing = false)}
          >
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
        </div>
      </section>
    {:else}
      <!-- Compact Read-Only Summary -->
      <section class="ei-summary" aria-label="Expense summary">
        <div class="ei-summary-top">
          <h2 class="ei-title">{expense.title}</h2>
          <div class="ei-hero-row">
            <span class="ei-hero-amount mono-num">
              {formatMinor(
                isItemized
                  ? (itemizedDetail?.total_minor ?? expense.settle_amount_minor)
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
              {#if isAllGroupBackfill}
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

        {#if isAllGroupBackfill}
          <p class="ei-backfill-note">
            <span class="ei-backfill-dot" aria-hidden="true"></span>
            <span>All-group equal split — includes future members with backfill enabled.</span>
          </p>
        {/if}

        <p class="ei-inline-tip">
          {#if isItemized}
            Edit title, date, or payer inline in the table (<kbd>E</kbd>
            <kbd>D</kbd> <kbd>P</kbd>).
          {:else}
            Edit title, date, payer, split, or amount inline in the table (<kbd>E</kbd>
            <kbd>D</kbd> <kbd>P</kbd> <kbd>T</kbd> <kbd>A</kbd>).
          {/if}
        </p>
      </section>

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
        <!-- Itemized Expense Section -->
        <section class="ei-itemized-section" aria-label="Itemized receipt allocation">
          <!-- Status + Receipt Photo + Share Link Bar -->
          <div class="ei-it-toolbar">
            <div class="ei-it-status-group">
              {#if isItemizedFinalized}
                <span class="ei-it-status finalized">
                  <Icon name="lock" size={11} />
                  <span>Finalized</span>
                </span>
              {:else}
                <span class="ei-it-status pending">
                  <Icon name="receipt" size={11} />
                  <span>Pending claiming</span>
                </span>
              {/if}

              <span class="ei-it-total-chip mono-num">
                {formatMinor(
                  itemizedDetail?.total_minor ?? expense.settle_amount_minor,
                  expense.settle_currency,
                )}
              </span>
            </div>

            <div class="ei-it-actions">
              {#if itemizedDetail?.receipt_image_url}
                <button
                  type="button"
                  class="btn btn-sm"
                  onclick={() => (receiptLightboxOpen = true)}
                >
                  <Icon name="image" size={12} />
                  <span>Receipt</span>
                </button>
              {/if}

              <ExpenseSharePopover
                expenseId={expense.id}
                activeCount={itemizedDetail?.active_share_link_count ?? 0}
                onLinksChanged={(cnt) => {
                  if (itemizedDetail) {
                    itemizedDetail = { ...itemizedDetail, active_share_link_count: cnt };
                  }
                }}
              />
            </div>
          </div>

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
            <!-- Collapsible Edit Charges (Tax / Tip / Fees / Discount) -->
            {#if !isItemizedFinalized}
              <div class="ei-charges-wrap">
                <button
                  type="button"
                  class="ei-charges-toggle"
                  aria-expanded={chargesOpen}
                  onclick={() => (chargesOpen = !chargesOpen)}
                >
                  <span class="ei-charges-toggle-left">
                    <Icon name="sliders" size={12} />
                    <span>Edit tax, tip &amp; fees</span>
                  </span>
                  <Icon name={chargesOpen ? 'chevron-up' : 'chevron-down'} size={13} />
                </button>

                {#if chargesOpen}
                  <form
                    class="ei-charges-form"
                    onsubmit={(e) => {
                      e.preventDefault();
                      void handleSaveCharges();
                    }}
                  >
                    <div class="ei-charges-grid">
                      <label class="ei-field">
                        <span class="ei-label">Tax</span>
                        <div class="ei-money-box">
                          <span class="ei-sym">{settleSymbol}</span>
                          <input
                            type="text"
                            inputmode={settleCurrencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
                            class="ei-money-input mono-num"
                            bind:value={taxEdit}
                            placeholder={settleCurrencyInfo.decimals === 0 ? '0' : '0.00'}
                          />
                        </div>
                      </label>
                      <label class="ei-field">
                        <span class="ei-label">Tip</span>
                        <div class="ei-money-box">
                          <span class="ei-sym">{settleSymbol}</span>
                          <input
                            type="text"
                            inputmode={settleCurrencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
                            class="ei-money-input mono-num"
                            bind:value={tipEdit}
                            placeholder={settleCurrencyInfo.decimals === 0 ? '0' : '0.00'}
                          />
                        </div>
                      </label>
                      <label class="ei-field">
                        <span class="ei-label">Fees</span>
                        <div class="ei-money-box">
                          <span class="ei-sym">{settleSymbol}</span>
                          <input
                            type="text"
                            inputmode={settleCurrencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
                            class="ei-money-input mono-num"
                            bind:value={feeEdit}
                            placeholder={settleCurrencyInfo.decimals === 0 ? '0' : '0.00'}
                          />
                        </div>
                      </label>
                      <label class="ei-field">
                        <span class="ei-label">Discount</span>
                        <div class="ei-money-box">
                          <span class="ei-sym">-{settleSymbol}</span>
                          <input
                            type="text"
                            inputmode={settleCurrencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
                            class="ei-money-input mono-num"
                            bind:value={discountEdit}
                            placeholder={settleCurrencyInfo.decimals === 0 ? '0' : '0.00'}
                          />
                        </div>
                      </label>
                    </div>

                    <div class="ei-charges-actions">
                      <button
                        type="button"
                        class="btn btn-sm"
                        onclick={() => {
                          if (itemizedDetail) syncChargeInputsFromDetail(itemizedDetail);
                          chargesOpen = false;
                        }}
                      >
                        Cancel
                      </button>
                      <button
                        type="submit"
                        class="btn btn-sm btn-primary"
                        disabled={itemizedBusy}
                      >
                        Save charges
                      </button>
                    </div>
                  </form>
                {/if}
              </div>
            {/if}

            <!-- Line Item Allocator -->
            <div class="ei-field">
              <span class="ei-label">
                Line items ({itemizedDetail.progress.total_items})
              </span>
              <ItemizedAllocator
                items={itemizedDetail.items}
                {members}
                currency={expense.settle_currency}
                {currentMemberId}
                mode="editor"
                readonly={isItemizedFinalized}
                busy={itemizedBusy}
                onCreateAllocation={(itemId, quantityMilli, memberIds) =>
                  runItemizedMutation(async () => {
                    const res = await api.itemized.addAllocation(expense.id, itemId, {
                      quantity_milli: quantityMilli,
                      member_ids: memberIds,
                    });
                    return res.itemization;
                  })}
                onUpdateAllocation={(allocationId, quantityMilli, memberIds) =>
                  runItemizedMutation(async () => {
                    const res = await api.itemized.updateAllocation(expense.id, allocationId, {
                      quantity_milli: quantityMilli,
                      member_ids: memberIds,
                    });
                    return res.itemization;
                  })}
                onDeleteAllocation={(allocationId) =>
                  runItemizedMutation(() =>
                    api.itemized.deleteAllocation(expense.id, allocationId),
                  )}
                onAddItem={(description, quantityMilli, amountMinor) =>
                  runItemizedMutation(
                    async () => {
                      const res = await api.itemized.addItem(expense.id, {
                        description,
                        quantity_milli: quantityMilli,
                        amount_minor: amountMinor,
                      });
                      return res.itemization;
                    },
                    'Item added',
                  )}
                onUpdateItem={(itemId, patch) =>
                  runItemizedMutation(
                    async () => {
                      const res = await api.itemized.updateItem(expense.id, itemId, patch);
                      return res.itemization;
                    },
                    'Item updated',
                  )}
                onDeleteItem={(itemId) =>
                  runItemizedMutation(
                    () => api.itemized.deleteItem(expense.id, itemId),
                    'Item removed',
                  )}
              />
            </div>

            <!-- Totals & Live Per-Member Shares -->
            <ItemizedTotalsSummary
              currency={expense.settle_currency}
              subtotalMinor={itemizedDetail.subtotal_minor}
              taxMinor={itemizedDetail.tax_minor}
              tipMinor={itemizedDetail.tip_minor}
              feeMinor={itemizedDetail.fee_minor}
              discountMinor={itemizedDetail.discount_minor}
              totalMinor={itemizedDetail.total_minor}
              extraChargeMode={itemizedDetail.extra_charge_mode}
              memberShares={itemizedDetail.member_shares}
              unallocatedTotalMinor={itemizedDetail.progress.unallocated_total_minor}
              isComplete={itemizedDetail.progress.is_complete}
              allocationStatus={itemizedDetail.allocation_status}
              {currentMemberId}
              readonly={isItemizedFinalized}
              busy={itemizedBusy}
              onChangeExtraChargeMode={handleChangeExtraChargeMode}
            />

            <!-- Finalization / Reopen Controls -->
            {#if !isItemizedFinalized}
              <div class="ei-finalize-card">
                {#if itemizedDetail.progress.unallocated_items === 0}
                  <p class="ei-finalize-copy">
                    All items are allocated. Finalize to lock shares and update group balances.
                  </p>
                  <button
                    type="button"
                    class="btn btn-primary ei-finalize-btn"
                    disabled={itemizedBusy}
                    onclick={() => void handleFinalize('none')}
                  >
                    <Icon name="check-circle" size={14} />
                    <span>{itemizedBusy ? 'Finalizing…' : 'Finalize splits'}</span>
                  </button>
                {:else}
                  <p class="ei-finalize-copy warn">
                    {itemizedDetail.progress.unallocated_items}
                    {itemizedDetail.progress.unallocated_items === 1 ? 'item still has' : 'items still have'}
                    unclaimed quantity. Allocate above or finalize remaining items:
                  </p>
                  <div class="ei-finalize-options">
                    <button
                      type="button"
                      class="btn btn-sm btn-primary"
                      disabled={itemizedBusy}
                      onclick={() => void handleFinalize('split_equally')}
                    >
                      Split remaining equally
                    </button>
                    <button
                      type="button"
                      class="btn btn-sm"
                      disabled={itemizedBusy}
                      onclick={() =>
                        void handleFinalize('assign_to_member', expense.paid_by_member_id)}
                    >
                      Assign remaining to payer
                    </button>
                  </div>
                {/if}
              </div>
            {:else}
              <div class="ei-reopen-bar">
                <button
                  type="button"
                  class="btn btn-sm"
                  disabled={itemizedBusy || hasActiveSettlements}
                  title={hasActiveSettlements
                    ? 'Void active settlements below before reopening allocations'
                    : 'Reopen item allocations for editing'}
                  onclick={() => void handleUnfinalize()}
                >
                  <Icon name="unlock" size={12} />
                  <span>Reopen allocations</span>
                </button>
                {#if hasActiveSettlements}
                  <span class="ei-reopen-hint">
                    Void settlements below to reopen.
                  </span>
                {/if}
              </div>
            {/if}
          {/if}
        </section>
      {/if}

      <!-- Per-Member Split Breakdown & Settle Actions (shown for standard expenses & finalized itemized expenses) -->
      {#if !isItemized || isItemizedFinalized}
        <section class="ei-section" aria-label="Split breakdown">
          <div class="ei-section-head">
            <span class="ei-section-title">
              {isItemized ? 'Participant settlements' : 'Split breakdown'}
            </span>
            {#if settlementSummary}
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
                    <button
                      type="button"
                      class="ei-settle-btn"
                      onclick={() => onSettleSplit(expense, row.sp.member_id)}
                    >
                      Settle
                    </button>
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
              </div>
            {/each}
          </div>
        </section>
      {/if}
    {/if}
  </div>

  <!-- Receipt Image Lightbox Modal -->
  {#if itemizedDetail?.receipt_image_url}
    <Modal
      open={receiptLightboxOpen}
      onClose={() => (receiptLightboxOpen = false)}
      size="lg"
      title="{expense.title} — Receipt"
    >
      <div class="ei-lightbox-wrap">
        <img
          src={itemizedDetail.receipt_image_url}
          alt="Receipt for {expense.title}"
          class="ei-lightbox-img"
        />
      </div>
    </Modal>
  {/if}

  <!-- Footer Danger Action -->
  {#if !mobileEditing}
    <footer class="ei-footer">
      {#if hasActiveSettlements}
        <p id="ei-delete-guard" class="ei-delete-guard">
          <Icon name="lock" size={11} />
          <span>Void active settlements above before deleting this expense.</span>
        </p>
      {/if}
      <button
        type="button"
        class="ei-delete-btn"
        disabled={saving || hasActiveSettlements}
        title={hasActiveSettlements
          ? 'Cannot delete an expense with active settlements — void settlements first'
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

  .ei-mobile-save-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding-top: 6px;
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

  .ei-inline-tip {
    padding-top: 8px;
    border-top: 1px solid var(--border-subtle);
    font-size: 11px;
    line-height: 1.5;
    color: var(--ink-muted);
  }

  .ei-inline-tip kbd {
    min-width: 15px;
    height: 15px;
    padding: 0 3px;
    font-size: 9.5px;
    box-shadow: none;
    vertical-align: 1px;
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
  .ei-footer {
    padding: 10px 14px;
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
    gap: 11px;
    padding-top: 8px;
    border-top: 1px solid var(--border-subtle);
  }

  .ei-it-toolbar {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ei-it-status-group {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .ei-it-status {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11px;
    font-weight: 600;
    padding: 2px 8px;
    border-radius: var(--radius-full);
  }

  .ei-it-status.pending {
    color: var(--warn-ink);
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
  }

  .ei-it-status.finalized {
    color: var(--pos-ink);
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
  }

  .ei-it-total-chip {
    font-size: 13px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .ei-it-actions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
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

  .ei-charges-wrap {
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    overflow: hidden;
  }

  .ei-charges-toggle {
    width: 100%;
    height: 32px;
    padding: 0 10px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .ei-charges-toggle:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ei-charges-toggle-left {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .ei-charges-form {
    padding: 9px 10px 10px;
    border-top: 1px solid var(--border-subtle);
    background: var(--bg-sidebar);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ei-charges-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 7px;
  }

  .ei-charges-actions {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }

  .ei-finalize-card {
    padding: 10px 11px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ei-finalize-copy {
    font-size: 11.5px;
    line-height: 1.45;
    color: var(--ink-secondary);
  }

  .ei-finalize-copy.warn {
    color: var(--warn-ink);
  }

  .ei-finalize-btn {
    width: 100%;
  }

  .ei-finalize-options {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .ei-reopen-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  }

  .ei-reopen-hint {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .ei-lightbox-wrap {
    display: flex;
    justify-content: center;
    padding: 8px;
    border-radius: var(--radius-md);
    background: var(--bg-sidebar);
  }

  .ei-lightbox-img {
    max-width: 100%;
    max-height: 70vh;
    object-fit: contain;
    border-radius: var(--radius-sm);
  }

  @media (max-width: 767px) {
    .ei-mobile-edit-btn {
      display: inline-flex;
    }

    .ei-desktop-only,
    .ei-inline-tip {
      display: none;
    }
  }
</style>
