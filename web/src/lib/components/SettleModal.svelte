<script lang="ts">
  import { onDestroy } from 'svelte';
  import Modal from './Modal.svelte';
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import { APIError } from '../api/client';
  import { confirmDiscard } from '../overlays/stack.svelte';
  import { mobileViewport } from '../overlays/viewport';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
    amountPlaceholder,
  } from '../currency';
  import type {
    CreateSettlementPayload,
    Expense,
    FXRateApplied,
    Group,
    GroupBalancesResponse,
    GroupMember,
    PaymentMethod,
    SettlementMode,
  } from '../types';

  const MAX_AMOUNT_MINOR = 1_000_000_000_000_000;

  export type RecordedPaymentMethod = Exclude<PaymentMethod, ''>;

  export interface SettleContext {
    mode: SettlementMode;
    fromMemberId: string;
    toMemberId: string;
    currency: string;
    amountMinor: number;
    expense?: Expense;
  }

  interface Props {
    open: boolean;
    context: SettleContext | null;
    group: Group;
    members: GroupMember[];
    currentMemberId?: string | null;
    balances?: GroupBalancesResponse | null;
    submitting?: boolean;
    portalTarget?: HTMLElement | null;
    variant?: 'dialog' | 'sheet';
    autoFocus?: boolean;
    disableExternalLinks?: boolean;
    onExternalLinkBlocked?: (provider: string, handle: string) => void;
    onClose: () => void;
    onViewBalances?: () => void;
    onSubmit: (payload: CreateSettlementPayload) => void | Promise<void>;
  }

  let {
    open,
    context,
    group,
    members,
    currentMemberId = null,
    balances = null,
    submitting = false,
    portalTarget = null,
    variant = 'dialog',
    autoFocus = true,
    disableExternalLinks = false,
    onExternalLinkBlocked,
    onClose,
    onViewBalances,
    onSubmit,
  }: Props = $props();

  interface SubmitErrorState {
    message: string;
    code?: string;
    showViewBalances: boolean;
  }

  let amountInput = $state('');
  let amountManuallyEdited = $state(false);
  let suggestedAmount = $state('');
  let selectedMethod = $state<RecordedPaymentMethod>('cash');
  let note = $state('');
  let copiedField = $state<string | null>(null);
  let submitError = $state<SubmitErrorState | null>(null);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;
  let justFocusedAmount = false;

  const METHOD_META: Record<
    RecordedPaymentMethod,
    { label: string; shortLabel: string; copyLabel: string }
  > = {
    etransfer: {
      label: 'Interac e-Transfer',
      shortLabel: 'e-Transfer',
      copyLabel: 'Copy email',
    },
    venmo: {
      label: 'Venmo',
      shortLabel: 'Venmo',
      copyLabel: 'Copy handle',
    },
    cashapp: {
      label: 'Cash App',
      shortLabel: 'Cash App',
      copyLabel: 'Copy tag',
    },
    zelle: {
      label: 'Zelle',
      shortLabel: 'Zelle',
      copyLabel: 'Copy handle',
    },
    cash: {
      label: 'Cash',
      shortLabel: 'Cash',
      copyLabel: 'Copy',
    },
  };

  let fromMember = $derived(
    context ? (members.find((m) => m.id === context.fromMemberId) ?? null) : null,
  );
  let toMember = $derived(
    context ? (members.find((m) => m.id === context.toMemberId) ?? null) : null,
  );

  let recipientPreferredMethod = $derived<RecordedPaymentMethod | null>(
    toMember?.payment_method ? (toMember.payment_method as RecordedPaymentMethod) : null,
  );
  let recipientHandle = $derived((toMember?.payment_handle ?? '').trim());

  let currency = $derived(context?.currency ?? group.default_currency ?? 'USD');
  let currencyInfo = $derived(getCurrencyInfo(currency));
  let currencySymbol = $derived(currencyInfo.symbol.trim());

  type ExpenseNetGuard =
    | { kind: 'none' }
    | { kind: 'blocked'; netFrom: number; netTo: number }
    | { kind: 'creditor'; netFrom: number; netTo: number }
    | { kind: 'net_zero'; netFrom: number; netTo: number }
    | { kind: 'net_capped'; netFrom: number; netTo: number; maxPayableMinor: number };

  // Mirror internal/store/settlements.go CreateExpenseSplitSettlement exact net-owed guard:
  //   if netFrom >= 0 && (netTo <= 0 || unallocatedPaidFrom > 0) -> 409 ALREADY_SETTLED (ErrMemberNetSettled)
  //   if netFrom < 0 && -netFrom < remaining -> capped at -netFrom (400 AMOUNT_EXCEEDS_REMAINING)
  let expenseNetGuard = $derived.by<ExpenseNetGuard>(() => {
    if (!context || context.mode !== 'expense_split' || !balances) {
      return { kind: 'none' };
    }
    const curUpper = currency.trim().toUpperCase();
    const curSection = balances.currencies?.find(
      (c) => c.currency.trim().toUpperCase() === curUpper,
    );
    if (!curSection) return { kind: 'none' };

    const fromBal = curSection.member_balances?.find(
      (mb) => mb.member_id === context.fromMemberId,
    );
    const toBal = curSection.member_balances?.find(
      (mb) => mb.member_id === context.toMemberId,
    );
    const netFrom = fromBal?.net_minor ?? 0;
    const netTo = toBal?.net_minor ?? 0;

    // Backend balances response omits splits cleared by unallocated settlements from unsettled_splits.
    const unsettledSplits = curSection.unsettled_splits;
    const clearedByUnallocated =
      Array.isArray(unsettledSplits) &&
      Boolean(context.expense?.id) &&
      !unsettledSplits.some(
        (sp) =>
          sp.expense_id === context.expense?.id &&
          sp.from_member_id === context.fromMemberId,
      );

    if (netFrom >= 0 && (netTo <= 0 || clearedByUnallocated)) {
      return { kind: 'blocked', netFrom, netTo };
    }
    if (netFrom > 0) {
      return { kind: 'creditor', netFrom, netTo };
    }
    if (netFrom === 0) {
      return { kind: 'net_zero', netFrom, netTo };
    }
    const netOwed = -netFrom;
    if (netOwed < context.amountMinor) {
      return { kind: 'net_capped', netFrom, netTo, maxPayableMinor: netOwed };
    }
    return { kind: 'none' };
  });

  let isBlockedByNetGuard = $derived(expenseNetGuard.kind === 'blocked');

  let remainingCapMinor = $derived.by(() => {
    if (!context) return 0;
    if (expenseNetGuard.kind === 'net_capped') {
      return expenseNetGuard.maxPayableMinor;
    }
    return context.amountMinor;
  });

  let lastContextSig = '';

  // `pre`, so the amount is filled in by the time the dialog mounts and selects it.
  $effect.pre(() => {
    if (!open || !context) return;
    const sig = `${context.mode}:${context.fromMemberId}:${context.toMemberId}:${context.currency}:${context.amountMinor}:${context.expense?.id ?? ''}`;
    if (sig !== lastContextSig) {
      lastContextSig = sig;
      const defaultMinor =
        expenseNetGuard.kind === 'net_capped'
          ? expenseNetGuard.maxPayableMinor
          : context.amountMinor;
      amountInput = minorToInputString(defaultMinor, context.currency);
      suggestedAmount = amountInput;
      amountManuallyEdited = false;
      const pref = toMember?.payment_method;
      selectedMethod = pref ? (pref as RecordedPaymentMethod) : 'cash';
      note = '';
      copiedField = null;
      submitError = null;
      justFocusedAmount = false;
    }
  });

  // If a late balance refresh transitions into net_capped before the user edits the amount, sync cleanly to the new cap.
  $effect(() => {
    if (!open || !context || amountManuallyEdited) return;
    if (expenseNetGuard.kind === 'net_capped') {
      const cappedStr = minorToInputString(expenseNetGuard.maxPayableMinor, context.currency);
      if (amountInput !== cappedStr) {
        amountInput = cappedStr;
      }
      suggestedAmount = cappedStr;
    }
  });

  $effect(() => {
    if (!open) {
      lastContextSig = '';
      amountManuallyEdited = false;
      submitError = null;
      justFocusedAmount = false;
    }
  });

  let dirty = $derived(
    note.trim() !== '' || (amountManuallyEdited && amountInput.trim() !== suggestedAmount),
  );

  let parsedMinorRaw = $derived(parseToMinor(amountInput, currency));
  let parsedMinor = $derived(parsedMinorRaw ?? 0);

  let amountValidationError = $derived.by<string | null>(() => {
    if (!context || isBlockedByNetGuard) return null;

    const raw = amountInput.trim();
    if (!raw) {
      return 'Enter an amount to record this settlement.';
    }

    let cleaned = raw;
    const sym = currencyInfo.symbol.trim();
    if (sym && cleaned.startsWith(sym)) {
      cleaned = cleaned.slice(sym.length).trimStart();
    } else if (currencyInfo.symbol.includes('$') && cleaned.startsWith('$')) {
      cleaned = cleaned.slice(1).trimStart();
    }

    if (!cleaned) {
      return 'Enter an amount to record this settlement.';
    }
    if (cleaned.startsWith('-')) {
      return 'Amount must be greater than zero.';
    }
    if (currencyInfo.decimals === 0 && cleaned.includes('.')) {
      return `${currencyInfo.code} doesn't use decimals.`;
    }
    if (currencyInfo.decimals > 0 && cleaned.includes('.')) {
      const firstDot = cleaned.indexOf('.');
      if (firstDot !== -1 && cleaned.indexOf('.', firstDot + 1) === -1) {
        const frac = cleaned.slice(firstDot + 1);
        if (frac.length > currencyInfo.decimals && /^\d+$/.test(frac)) {
          return `${currencyInfo.code} uses at most ${currencyInfo.decimals} decimal places.`;
        }
      }
    }
    if (parsedMinorRaw === null) {
      return `Enter a valid ${currencyInfo.code} amount.`;
    }
    if (parsedMinorRaw <= 0) {
      return 'Amount must be greater than zero.';
    }
    if (parsedMinorRaw > MAX_AMOUNT_MINOR) {
      return 'Amount exceeds the maximum supported limit.';
    }
    if (remainingCapMinor > 0 && parsedMinorRaw > remainingCapMinor) {
      if (expenseNetGuard.kind === 'net_capped') {
        return `Exceeds remaining net balance of ${formatMinor(remainingCapMinor, currency)} in ${currencyInfo.code}.`;
      }
      return `Exceeds remaining ${context.mode === 'expense_split' ? 'share' : 'balance'} of ${formatMinor(remainingCapMinor, currency)}.`;
    }
    return null;
  });

  let effectiveMode = $derived.by<SettlementMode>(() => {
    if (!context) return 'balance_total';
    if (context.mode === 'expense_split') return 'expense_split';
    if (parsedMinor > 0 && parsedMinor < context.amountMinor) return 'partial';
    return context.mode;
  });

  let formattedCurrentAmount = $derived(
    formatMinor(parsedMinor > 0 ? parsedMinor : (context?.amountMinor ?? 0), currency),
  );

  let majorAmountForDeepLink = $derived.by(() => {
    const minor = parsedMinor > 0 ? parsedMinor : (context?.amountMinor ?? 0);
    return minorToInputString(minor, currency);
  });

  let paymentMemo = $derived.by(() => {
    const label = context?.expense
      ? `${group.name}: ${context.expense.title}`
      : `${group.name} — ${formattedCurrentAmount}`;
    return label;
  });

  function sanitizePaymentHandle(raw: string, kind: 'venmo' | 'cashapp'): string | null {
    const trimmed = raw.trim();
    const stripped =
      kind === 'venmo' ? trimmed.replace(/^@+/, '') : trimmed.replace(/^\$+/, '');
    if (!stripped) return null;
    // Reject protocol prefixes, whitespace, slashes, colons, query/fragment/delimiter/control characters.
    if (
      stripped.includes('://') ||
      /^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(stripped) ||
      /[\s/\\:?#&%<>'"`\u0000-\u001f\u007f]/.test(stripped)
    ) {
      return null;
    }
    if (kind === 'cashapp' && !/^[A-Za-z0-9_-]+$/.test(stripped)) {
      return null;
    }
    return stripped;
  }

  function pickFXPair(
    rates: FXRateApplied[],
    base: string,
    quote: string,
    preferredDate?: string,
  ): { rate: number; isStale: boolean } | null {
    const matches = rates
      .filter(
        (r) =>
          r.base_currency.trim().toUpperCase() === base &&
          r.quote_currency.trim().toUpperCase() === quote,
      )
      .map((r) => ({
        entry: r,
        num: Number.parseFloat(r.rate),
        dateKey: r.effective_date || r.rate_date || '',
      }))
      .filter((m) => Number.isFinite(m.num) && m.num > 0);

    if (matches.length === 0) return null;

    if (preferredDate) {
      const exact = matches.find((m) => m.entry.rate_date === preferredDate);
      if (exact) return { rate: exact.num, isStale: exact.entry.is_stale };
    }

    matches.sort((a, b) => b.dateKey.localeCompare(a.dateKey));
    return { rate: matches[0].num, isStale: matches[0].entry.is_stale };
  }

  function resolveRateToUsd(
    sourceCur: string,
    defaultCur: string,
    rates: FXRateApplied[],
    preferredDate?: string,
  ): { rate: number; isStale: boolean } | null {
    if (rates.length === 0 || sourceCur === 'USD') return null;

    // 1. Direct rate (e.g. CAD -> USD when default currency is USD)
    const direct = pickFXPair(rates, sourceCur, 'USD', preferredDate);
    if (direct) return direct;

    // 2. Inverse rate (e.g. USD -> CAD when default currency is CAD)
    const inverse = pickFXPair(rates, 'USD', sourceCur, preferredDate);
    if (inverse) {
      return { rate: 1 / inverse.rate, isStale: inverse.isStale };
    }

    // 3. Cross-rate via group's default currency (e.g. CAD -> EUR and USD -> EUR)
    if (defaultCur && defaultCur !== sourceCur && defaultCur !== 'USD') {
      const curToDef =
        pickFXPair(rates, sourceCur, defaultCur, preferredDate) ??
        (() => {
          const inv = pickFXPair(rates, defaultCur, sourceCur, preferredDate);
          return inv ? { rate: 1 / inv.rate, isStale: inv.isStale } : null;
        })();

      const usdToDef =
        pickFXPair(rates, 'USD', defaultCur, preferredDate) ??
        (() => {
          const inv = pickFXPair(rates, defaultCur, 'USD', preferredDate);
          return inv ? { rate: 1 / inv.rate, isStale: inv.isStale } : null;
        })();

      if (curToDef && usdToDef) {
        return {
          rate: curToDef.rate / usdToDef.rate,
          isStale: curToDef.isStale || usdToDef.isStale,
        };
      }
    }

    return null;
  }

  let isUsdCurrency = $derived(currency.trim().toUpperCase() === 'USD');

  // Display-only USD estimate for Venmo/Cash App when settling a non-USD currency.
  // Never passed to deep links or onSubmit payload.
  let usdEstimate = $derived.by<{ formatted: string; isStale: boolean } | null>(() => {
    if (isUsdCurrency || !context) return null;
    const summary = balances?.unified_summary;
    const rates = summary?.fx_status?.rates_applied ?? [];
    if (rates.length === 0) return null;

    const sourceCur = currency.trim().toUpperCase();
    const defCur = (summary?.default_currency || group.default_currency || '').trim().toUpperCase();
    const resolved = resolveRateToUsd(sourceCur, defCur, rates, context.expense?.expense_date);
    if (!resolved) return null;

    const targetMinor = parsedMinor > 0 ? parsedMinor : context.amountMinor;
    if (targetMinor <= 0) return null;

    const majorAmount = targetMinor / Math.pow(10, currencyInfo.decimals);
    const usdMinor = Math.round(majorAmount * resolved.rate * 100);
    if (!Number.isFinite(usdMinor) || usdMinor <= 0) return null;

    return {
      formatted: formatMinor(usdMinor, 'USD'),
      isStale: resolved.isStale,
    };
  });

  let cleanVenmoHandle = $derived(recipientHandle.replace(/^@+/, ''));
  let cleanCashTag = $derived(recipientHandle.replace(/^\$+/, ''));

  let safeVenmoHandle = $derived(sanitizePaymentHandle(recipientHandle, 'venmo'));
  let safeCashTag = $derived(sanitizePaymentHandle(recipientHandle, 'cashapp'));

  let venmoUrl = $derived.by<string | null>(() => {
    if (!safeVenmoHandle) return null;
    const base = `venmo://paycharge?txn=pay&recipients=${encodeURIComponent(safeVenmoHandle)}`;
    const amountPart = isUsdCurrency
      ? `&amount=${encodeURIComponent(majorAmountForDeepLink)}`
      : '';
    return `${base}${amountPart}&note=${encodeURIComponent(paymentMemo)}`;
  });

  let cashAppUrl = $derived.by<string | null>(() => {
    if (!safeCashTag) return null;
    const base = `https://cash.app/$${encodeURIComponent(safeCashTag)}`;
    return isUsdCurrency
      ? `${base}/${encodeURIComponent(majorAmountForDeepLink)}`
      : base;
  });

  // Pills for "How did you pay?": recipient's preferred method (if set and not cash) + Cash, plus PopoverSelect for any other method
  let otherMethodOptions = $derived<PopoverSelectOption[]>(
    (['etransfer', 'venmo', 'cashapp', 'zelle'] as RecordedPaymentMethod[])
      .filter((m) => m !== recipientPreferredMethod)
      .map((m) => ({
        value: m,
        label: METHOD_META[m].label,
      })),
  );

  let isOtherMethodSelected = $derived(
    selectedMethod !== 'cash' && selectedMethod !== recipientPreferredMethod,
  );

  let canSubmit = $derived(
    Boolean(context) &&
      !submitting &&
      !isBlockedByNetGuard &&
      amountValidationError === null &&
      parsedMinor > 0 &&
      (remainingCapMinor <= 0 || parsedMinor <= remainingCapMinor),
  );

  let isFromCurrentUser = $derived(
    Boolean(context && currentMemberId && context.fromMemberId === currentMemberId),
  );

  function formatMemberLabel(member: GroupMember | null): string {
    if (!member) return 'Member';
    if (
      member.id === currentMemberId &&
      member.display_name.trim().toLowerCase() !== 'you'
    ) {
      return `${member.display_name} (you)`;
    }
    return member.display_name;
  }

  function fromLabel(): string {
    return formatMemberLabel(fromMember);
  }

  function toLabel(): string {
    return formatMemberLabel(toMember);
  }

  function handleAmountFocus(e: FocusEvent & { currentTarget: HTMLInputElement }): void {
    justFocusedAmount = true;
    e.currentTarget.select();
  }

  function handleAmountMouseUp(e: MouseEvent): void {
    if (justFocusedAmount) {
      justFocusedAmount = false;
      e.preventDefault();
    }
  }

  let withdrawQuestion = () => {};
  onDestroy(() => withdrawQuestion());

  function handleViewBalances(): void {
    if (submitting || !onViewBalances) return;
    if (dirty && mobileViewport.current) withdrawQuestion = confirmDiscard(onViewBalances);
    else onViewBalances();
  }

  async function copyText(text: string, key: string): Promise<void> {
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      copiedField = key;
      if (copyTimer) clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copiedField = null;
      }, 1800);
    } catch {
      // Clipboard may be unavailable in restricted contexts
    }
  }

  async function handleSubmit(): Promise<void> {
    if (!context || !canSubmit) return;

    const payload: CreateSettlementPayload = {
      mode: effectiveMode,
      from_member_id: context.fromMemberId,
      to_member_id: context.toMemberId,
      currency: context.currency,
      amount_minor: parsedMinor,
      payment_method: selectedMethod,
      note: note.trim() || undefined,
    };

    if (context.mode === 'expense_split' && context.expense) {
      payload.expense_id = context.expense.id;
    }

    submitError = null;
    try {
      await onSubmit(payload);
    } catch (err) {
      if (err instanceof APIError) {
        const isBalanceConflict =
          err.status === 409 ||
          err.code === 'ALREADY_SETTLED' ||
          err.code === 'OVERPAYMENT' ||
          err.code === 'AMOUNT_EXCEEDS_REMAINING';
        submitError = {
          message: err.message || 'Could not record settlement.',
          code: err.code,
          showViewBalances: isBalanceConflict,
        };
      } else if (err instanceof Error) {
        submitError = {
          message: err.message || 'Could not record settlement.',
          showViewBalances: /settled|balance|overpayment/i.test(err.message),
        };
      } else {
        submitError = {
          message: 'Could not record settlement.',
          showViewBalances: false,
        };
      }
    }
  }
</script>

<Modal
  {open}
  {onClose}
  {portalTarget}
  {variant}
  {autoFocus}
  mobile="sheet"
  {dirty}
  busy={submitting}
  size="md"
  title={context?.mode === 'expense_split' ? 'Settle expense share' : 'Record settlement'}
  subtitle={context?.expense ? context.expense.title : group.name}
>
  {#if context}
    <form
      id="settle-modal-form"
      class="sm-form"
      onsubmit={(e) => {
        e.preventDefault();
        void handleSubmit();
      }}
    >
      <!-- Payer -> Recipient Banner -->
      <div class="sm-route">
        <div class="sm-route-names">
          <span class="sm-person">{fromLabel()}</span>
          <span class="sm-pays-tag">pays</span>
          <span class="sm-person">{toLabel()}</span>
        </div>
        <span class="sm-mode-pill">
          {context.mode === 'expense_split' ? 'Single expense' : 'Balance'}
        </span>
      </div>

      <!-- Expense-Level Net-Creditor & Offset Guard Notices -->
      {#if expenseNetGuard.kind === 'blocked'}
        <div id="sm-net-blocked" class="sm-guard-banner blocked" role="status">
          <Icon name="info" size={14} class="sm-guard-ic" />
          <div class="sm-guard-body">
            <p class="sm-guard-title">No net balance owed in {currencyInfo.code}</p>
            <p class="sm-guard-copy">
              {#if isFromCurrentUser}
                Other expenses or settlements in this group already offset this share.
              {:else}
                {fromMember?.display_name ?? 'This member'} has no remaining net balance owed in {currencyInfo.code} — other expenses or settlements in this group already offset this share.
              {/if}
            </p>
            {#if onViewBalances}
              <div class="sm-guard-actions">
                <button
                  type="button"
                  data-autofocus
                  class="btn btn-sm sm-guard-btn"
                  onclick={handleViewBalances}
                >
                  View balances
                </button>
              </div>
            {/if}
          </div>
        </div>
      {:else if expenseNetGuard.kind === 'creditor'}
        <div class="sm-guard-banner advisory" role="status">
          <Icon name="alert-circle" size={14} class="sm-guard-ic" />
          <div class="sm-guard-body">
            <p class="sm-guard-copy">
              {#if isFromCurrentUser}
                Heads up: overall you're owed <span class="mono-num sm-guard-amt">{formatMinor(expenseNetGuard.netFrom, currency)}</span> in {currencyInfo.code} across the group — settling this individual expense increases what others owe you.
              {:else}
                Heads up: overall {fromMember?.display_name ?? 'this member'} is owed <span class="mono-num sm-guard-amt">{formatMinor(expenseNetGuard.netFrom, currency)}</span> in {currencyInfo.code} across the group — settling this individual expense increases what others owe them.
              {/if}
            </p>
            {#if onViewBalances}
              <button
                type="button"
                class="sm-guard-link"
                onclick={handleViewBalances}
              >
                View balances
              </button>
            {/if}
          </div>
        </div>
      {:else if expenseNetGuard.kind === 'net_zero'}
        <div class="sm-guard-banner advisory" role="status">
          <Icon name="info" size={14} class="sm-guard-ic" />
          <div class="sm-guard-body">
            <p class="sm-guard-copy">
              {#if isFromCurrentUser}
                Heads up: overall you're net zero in {currencyInfo.code} across the group — other expenses already offset this share.
              {:else}
                Heads up: overall {fromMember?.display_name ?? 'this member'} is net zero in {currencyInfo.code} across the group — other expenses already offset this share.
              {/if}
            </p>
            {#if onViewBalances}
              <button
                type="button"
                class="sm-guard-link"
                onclick={handleViewBalances}
              >
                View balances
              </button>
            {/if}
          </div>
        </div>
      {/if}

      <!-- Live Submit Error Banner (e.g. stale 409 ALREADY_SETTLED / OVERPAYMENT) -->
      {#if submitError}
        <div class="sm-submit-error" role="alert">
          <Icon name="alert-circle" size={14} class="sm-guard-ic" />
          <div class="sm-guard-body">
            <p class="sm-guard-copy">{submitError.message}</p>
            {#if submitError.showViewBalances && onViewBalances}
              <div class="sm-guard-actions">
                <button
                  type="button"
                  class="btn btn-sm sm-guard-btn"
                  onclick={handleViewBalances}
                >
                  View balances
                </button>
              </div>
            {/if}
          </div>
        </div>
      {/if}

      <!-- Editable Amount + Currency Badge -->
      <div class="sm-field">
        <div class="sm-field-head">
          <label class="sm-label" for="sm-amount">Amount</label>
          {#if !isBlockedByNetGuard && amountValidationError === null}
            {#if context.mode !== 'expense_split' && parsedMinor > 0 && parsedMinor < context.amountMinor}
              <span class="sm-partial-tag">Partial settlement</span>
            {:else if context.mode === 'expense_split' && parsedMinor > 0 && parsedMinor < context.amountMinor}
              <span class="sm-partial-tag">Partial share</span>
            {/if}
          {/if}
        </div>
        <div class="sm-amount-row">
          <div class="sm-amount-box {amountValidationError ? 'invalid' : ''} {isBlockedByNetGuard ? 'disabled' : ''}">
            <span class="sm-sym">{currencySymbol}</span>
            <input
              id="sm-amount"
              data-autofocus={!isBlockedByNetGuard ? '' : undefined}
              bind:value={amountInput}
              type="text"
              inputmode={currencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
              class="sm-amount-input mono-num"
              placeholder={amountPlaceholder(currencyInfo.code)}
              autocomplete="off"
              disabled={isBlockedByNetGuard}
              aria-invalid={Boolean(amountValidationError)}
              aria-describedby={amountValidationError
                ? 'sm-amount-error'
                : expenseNetGuard.kind === 'net_capped'
                  ? 'sm-amount-cap-hint'
                  : isBlockedByNetGuard
                    ? 'sm-net-blocked'
                    : undefined}
              onfocus={handleAmountFocus}
              onmouseup={handleAmountMouseUp}
              onkeydown={() => {
                justFocusedAmount = false;
              }}
              onblur={() => {
                justFocusedAmount = false;
              }}
              oninput={() => {
                justFocusedAmount = false;
                amountManuallyEdited = true;
                submitError = null;
              }}
            />
          </div>
          <span class="sm-cur-badge mono-num">{currency}</span>
        </div>

        {#if amountValidationError}
          <p id="sm-amount-error" class="sm-field-error" aria-live="polite">
            <Icon name="alert-circle" size={12} />
            <span>{amountValidationError}</span>
          </p>
        {:else if expenseNetGuard.kind === 'net_capped'}
          <p id="sm-amount-cap-hint" class="sm-field-hint">
            Capped at <span class="mono-num">{formatMinor(expenseNetGuard.maxPayableMinor, currency)}</span> — remaining net balance owed in {currencyInfo.code} (out of <span class="mono-num">{formatMinor(context.amountMinor, currency)}</span> share).
          </p>
        {/if}
      </div>

      <!-- Recipient Payment Method Helper (hidden when blocked so user does not send unrecordable funds) -->
      {#if !isBlockedByNetGuard}
        <div class="sm-field">
          <span class="sm-label">Send payment to {toMember?.display_name ?? 'recipient'}</span>

          {#if recipientPreferredMethod && recipientPreferredMethod !== 'cash' && recipientHandle}
            <div class="sm-helper-card">
              <div class="sm-helper-top">
                <div class="sm-helper-info">
                  <span class="sm-helper-brand">
                    {METHOD_META[recipientPreferredMethod].label}
                  </span>
                  <span class="sm-helper-handle mono-num">
                    {#if recipientPreferredMethod === 'venmo'}
                      @{cleanVenmoHandle}
                    {:else if recipientPreferredMethod === 'cashapp'}
                      ${cleanCashTag}
                    {:else}
                      {recipientHandle}
                    {/if}
                  </span>
                </div>

                <div class="sm-helper-actions">
                  {#if recipientPreferredMethod === 'venmo' && venmoUrl}
                    {#if disableExternalLinks}
                      <button
                        type="button"
                        class="btn btn-sm btn-primary"
                        onclick={() =>
                          onExternalLinkBlocked?.(
                            METHOD_META.venmo.label,
                            `@${cleanVenmoHandle}`,
                          )}
                      >
                        Open Venmo
                      </button>
                    {:else}
                      <a href={venmoUrl} class="btn btn-sm btn-primary">
                        Open Venmo
                      </a>
                    {/if}
                  {:else if recipientPreferredMethod === 'cashapp' && cashAppUrl}
                    {#if disableExternalLinks}
                      <button
                        type="button"
                        class="btn btn-sm btn-primary"
                        onclick={() =>
                          onExternalLinkBlocked?.(
                            METHOD_META.cashapp.label,
                            `$${cleanCashTag}`,
                          )}
                      >
                        Open Cash App
                      </button>
                    {:else}
                      <a
                        href={cashAppUrl}
                        target="_blank"
                        rel="noopener noreferrer"
                        class="btn btn-sm btn-primary"
                      >
                        Open Cash App
                      </a>
                    {/if}
                  {/if}

                  <button
                    type="button"
                    data-demo="settle-copy"
                    class="btn btn-sm"
                    onclick={() =>
                      void copyText(
                        recipientPreferredMethod === 'venmo'
                          ? `@${cleanVenmoHandle}`
                          : recipientPreferredMethod === 'cashapp'
                            ? `$${cleanCashTag}`
                            : recipientHandle,
                        'handle',
                      )}
                  >
                    <Icon name={copiedField === 'handle' ? 'check' : 'copy'} size={12} />
                    <span>
                      {copiedField === 'handle'
                        ? 'Copied'
                        : METHOD_META[recipientPreferredMethod].copyLabel}
                    </span>
                  </button>
                </div>
              </div>

              {#if (recipientPreferredMethod === 'venmo' || recipientPreferredMethod === 'cashapp') && !isUsdCurrency}
                <div class="sm-currency-note">
                  <Icon name="info" size={12} />
                  <div class="sm-currency-note-copy">
                    <span>
                      Currency is {currencyInfo.code} — enter the converted USD amount in {recipientPreferredMethod === 'venmo' ? 'Venmo' : 'Cash App'}.
                    </span>
                    {#if usdEstimate}
                      <span class="sm-fx-estimate mono-num">
                        Approx. {usdEstimate.formatted} USD ({usdEstimate.isStale
                          ? 'using cached FX rate'
                          : 'approximate FX rate'})
                      </span>
                    {/if}
                  </div>
                </div>
              {/if}

              {#if (recipientPreferredMethod === 'venmo' && !venmoUrl) || (recipientPreferredMethod === 'cashapp' && !cashAppUrl)}
                <div class="sm-currency-note">
                  <Icon name="alert-circle" size={12} />
                  <span>Handle contains unsupported characters for a direct app link.</span>
                </div>
              {/if}

              {#if recipientPreferredMethod === 'etransfer'}
                <div class="sm-memo-row">
                  <span class="sm-memo-label">Memo:</span>
                  <span class="sm-memo-text">{paymentMemo}</span>
                  <button
                    type="button"
                    class="sm-memo-copy"
                    onclick={() => void copyText(paymentMemo, 'memo')}
                  >
                    {copiedField === 'memo' ? 'Copied' : 'Copy'}
                  </button>
                </div>
              {/if}
            </div>
          {:else}
            <div class="sm-no-handle">
              <Icon name="info" size={13} />
              <span>No payment handle saved yet.</span>
            </div>
          {/if}
        </div>

        <!-- How Did You Pay? Pill Selector -->
        <div class="sm-field">
          <span class="sm-label">How did you pay?</span>
          <div class="sm-method-pills" role="radiogroup" aria-label="Payment method">
            {#if recipientPreferredMethod && recipientPreferredMethod !== 'cash'}
              <button
                type="button"
                role="radio"
                aria-checked={selectedMethod === recipientPreferredMethod}
                class="sm-pill {selectedMethod === recipientPreferredMethod ? 'active' : ''}"
                onclick={() => {
                  selectedMethod = recipientPreferredMethod;
                  submitError = null;
                }}
              >
                {#if selectedMethod === recipientPreferredMethod}
                  <Icon name="check" size={12} strokeWidth={2.2} />
                {/if}
                <span>{METHOD_META[recipientPreferredMethod].label}</span>
              </button>
            {/if}

            <button
              type="button"
              role="radio"
              aria-checked={selectedMethod === 'cash'}
              class="sm-pill {selectedMethod === 'cash' ? 'active' : ''}"
              onclick={() => {
                selectedMethod = 'cash';
                submitError = null;
              }}
            >
              {#if selectedMethod === 'cash'}
                <Icon name="check" size={12} strokeWidth={2.2} />
              {/if}
              <span>Cash</span>
            </button>

            <PopoverSelect
              options={otherMethodOptions}
              value={isOtherMethodSelected ? selectedMethod : ''}
              placeholder="Other method"
              compact
              ariaLabel="Other payment method"
              minWidth={168}
              onSelect={(val) => {
                selectedMethod = val as RecordedPaymentMethod;
                submitError = null;
              }}
            />
          </div>
        </div>

        <!-- Optional Short Note -->
        <div class="sm-field">
          <label class="sm-label" for="sm-note">Note (optional)</label>
          <input
            id="sm-note"
            bind:value={note}
            type="text"
            class="input"
            placeholder="Reference #, cash handed over, etc."
            maxlength="200"
            autocomplete="off"
            oninput={() => {
              submitError = null;
            }}
          />
        </div>
      {/if}
    </form>
  {/if}

  {#snippet footer({ close })}
    <button type="button" class="btn" disabled={submitting} onclick={close}>
      Cancel
    </button>
    <button
      type="submit"
      form="settle-modal-form"
      data-demo="settle-submit"
      class="btn btn-primary"
      disabled={!canSubmit}
    >
      {submitting ? 'Recording...' : 'Record settlement'}
    </button>
  {/snippet}
</Modal>

<style>
  .sm-form {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  .sm-route {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
  }

  .sm-route-names {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    font-size: 13px;
  }

  .sm-person {
    font-weight: 600;
    color: var(--ink-primary);
  }

  .sm-pays-tag {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .sm-mode-pill {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    padding: 2px 7px;
    border-radius: var(--radius-full);
    white-space: nowrap;
  }

  /* Net-Creditor / Offset Guard & Submit Error Banners */
  .sm-guard-banner,
  .sm-submit-error {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    font-size: 12px;
    line-height: 1.45;
  }

  .sm-guard-banner.blocked {
    background: var(--bg-sidebar);
    border: 1px solid var(--border-strong);
    color: var(--ink-secondary);
  }

  .sm-guard-banner.advisory {
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--warn-ink);
  }

  .sm-submit-error {
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    color: var(--neg-ink);
  }

  .sm-guard-banner :global(.sm-guard-ic),
  .sm-submit-error :global(.sm-guard-ic) {
    flex-shrink: 0;
    margin-top: 2px;
  }

  .sm-guard-body {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    flex: 1;
  }

  .sm-guard-title {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
    line-height: 1.3;
  }

  .sm-guard-copy {
    font-size: 12px;
    line-height: 1.45;
  }

  .sm-guard-amt {
    font-weight: 600;
  }

  .sm-guard-actions {
    margin-top: 4px;
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .sm-guard-btn {
    background: var(--bg-canvas);
  }

  .sm-guard-link {
    align-self: flex-start;
    margin-top: 2px;
    font-size: 11.5px;
    font-weight: 600;
    color: inherit;
    text-decoration: underline;
    text-underline-offset: 2px;
  }

  .sm-guard-link:hover {
    opacity: 0.8;
  }

  .sm-field {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .sm-field-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .sm-label {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .sm-partial-tag {
    font-size: 11px;
    font-weight: 500;
    color: var(--warn-ink);
    background: var(--warn-bg);
    padding: 1px 6px;
    border-radius: var(--radius-full);
  }

  .sm-amount-row {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .sm-amount-box {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 6px;
    height: 36px;
    padding: 0 10px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    transition: border-color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  .sm-amount-box:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .sm-amount-box.invalid {
    border-color: var(--neg-ink);
  }

  .sm-amount-box.invalid:focus-within {
    border-color: var(--neg-ink);
    box-shadow: 0 0 0 3px rgba(225, 29, 72, 0.14);
  }

  .sm-amount-box.disabled {
    background: var(--bg-subtle);
    color: var(--ink-muted);
    cursor: not-allowed;
  }

  .sm-amount-box.disabled .sm-amount-input {
    color: var(--ink-muted);
    cursor: not-allowed;
  }

  .sm-field-error {
    display: flex;
    align-items: flex-start;
    gap: 5px;
    font-size: 11.5px;
    line-height: 1.35;
    color: var(--neg-ink);
  }

  .sm-field-error :global(.ic) {
    flex-shrink: 0;
    margin-top: 2px;
  }

  .sm-field-hint {
    font-size: 11.5px;
    line-height: 1.35;
    color: var(--ink-muted);
  }

  .sm-sym {
    font-size: 13px;
    color: var(--ink-muted);
  }

  .sm-amount-input {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    font-size: 16px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .sm-cur-badge {
    height: 36px;
    padding: 0 11px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
  }

  /* Recipient Payment Helper Card */
  .sm-helper-card {
    padding: 10px 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .sm-helper-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }

  .sm-helper-info {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  .sm-helper-brand {
    font-size: 11px;
    font-weight: 600;
    color: var(--ink-secondary);
  }

  .sm-helper-handle {
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
    word-break: break-all;
  }

  .sm-helper-actions {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }

  .sm-currency-note {
    display: flex;
    align-items: flex-start;
    gap: 6px;
    padding-top: 7px;
    border-top: 1px solid var(--border-hairline);
    font-size: 11.5px;
    line-height: 1.4;
    color: var(--warn-ink);
  }

  .sm-currency-note-copy {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .sm-fx-estimate {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .sm-currency-note :global(svg) {
    flex-shrink: 0;
    margin-top: 2px;
  }

  .sm-memo-row {
    display: flex;
    align-items: center;
    gap: 6px;
    padding-top: 7px;
    border-top: 1px solid var(--border-hairline);
    font-size: 11.5px;
  }

  .sm-memo-label {
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .sm-memo-text {
    color: var(--ink-secondary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    flex: 1;
  }

  .sm-memo-copy {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    flex-shrink: 0;
  }

  .sm-memo-copy:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .sm-no-handle {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 9px 11px;
    border-radius: var(--radius-sm);
    border: 1px dashed var(--border-strong);
    background: var(--bg-sidebar);
    color: var(--ink-muted);
    font-size: 12px;
  }

  /* Payment Method Pills */
  .sm-method-pills {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }

  .sm-pill {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 28px;
    padding: 0 10px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .sm-pill:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .sm-pill.active {
    background: var(--action-primary);
    border-color: var(--action-primary);
    color: var(--ink-inverse);
  }

  @media (max-width: 767px) {
    .sm-amount-box,
    .sm-cur-badge {
      height: 46px;
    }

    .sm-amount-input {
      height: 44px;
    }

    .sm-method-pills {
      gap: 8px;
    }

    .sm-method-pills .sm-pill,
    .sm-method-pills :global(.ps-trigger.compact) {
      height: 36px;
      padding: 0 12px;
    }
  }
</style>
