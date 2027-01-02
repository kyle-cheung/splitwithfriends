<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import Modal from './Modal.svelte';
  import GlassButton from './glass/GlassButton.svelte';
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
  import { memberNetMinor } from '../payments';
  import type {
    CreateSettlementPayload,
    Expense,
    FXRateApplied,
    Group,
    GroupBalancesResponse,
    GroupMember,
    PaymentMethod,
  } from '../types';

  const MAX_AMOUNT_MINOR = 1_000_000_000_000_000;

  export type RecordedPaymentMethod = Exclude<PaymentMethod, ''>;

  export interface SettleContext {
    fromMemberId: string;
    toMemberId: string;
    currency: string;
    /** The most that can be recorded: the unpaid share, or the suggested transfer. */
    amountMinor: number;
    /** Set when paying for one expense rather than settling a balance. */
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
    /** Whether the panel this opened over has edits that "View balances" would drop. */
    unsavedBehind?: boolean;
    /** Show inside the nearest positioned ancestor, as the landing page's demo phone does. */
    contained?: boolean;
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
    unsavedBehind = false,
    contained = false,
    autoFocus = true,
    disableExternalLinks = false,
    onExternalLinkBlocked,
    onClose,
    onViewBalances,
    onSubmit,
  }: Props = $props();

  // The same test Modal and Sheet use to choose a phone sheet over a dialog
  let asSheet = $derived(contained || mobileViewport.current);
  let submitLabel = $derived(submitting ? 'Recording...' : 'Record settlement');

  interface SubmitErrorState {
    message: string;
    code?: string;
    showViewBalances: boolean;
  }

  let amountInput = $state('');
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
  let isFromCurrentUser = $derived(
    Boolean(fromMember && currentMemberId && fromMember.id === currentMemberId),
  );
  let isToCurrentUser = $derived(
    Boolean(toMember && currentMemberId && toMember.id === currentMemberId),
  );
  let canLaunchPaymentApp = $derived(isFromCurrentUser || !currentMemberId);

  let recipientPreferredMethod = $derived<RecordedPaymentMethod | null>(
    toMember?.payment_method ? (toMember.payment_method as RecordedPaymentMethod) : null,
  );
  let recipientHandle = $derived((toMember?.payment_handle ?? '').trim());

  let currency = $derived(context?.currency ?? group.default_currency ?? 'USD');
  let currencyInfo = $derived(getCurrencyInfo(currency));
  let currencySymbol = $derived(currencyInfo.symbol.trim());

  // Paying for one expense is always allowed, even when it leaves the payer owed money or the
  // recipient owing it. Say so first so nobody pays twice by accident.
  let resultMessage = $derived.by<string | null>(() => {
    if (!context?.expense || !balances || validMinor <= 0) return null;
    const fromNet = memberNetMinor(balances, currency, context.fromMemberId);
    const toNet = memberNetMinor(balances, currency, context.toMemberId);
    const fromAfter = fromNet + validMinor;
    const toAfter = toNet - validMinor;
    if (fromAfter <= 0 && toAfter >= 0) return null;

    const money = (minor: number) => formatMinor(Math.abs(minor), currency);
    const overpays = fromAfter > 0;
    const member = overpays ? fromMember : toMember;
    const net = overpays ? fromNet : toNet;
    const you = member?.id === currentMemberId;
    const name = you ? 'You' : (member?.display_name ?? 'This member');
    const is = you ? "You're" : `${name} is`;
    const now =
      net === 0
        ? `${is} already settled up in ${currency}.`
        : net > 0
          ? `${is} ${overpays ? 'already' : 'only'} owed ${money(net)} overall.`
          : `${name} ${overpays ? 'only' : 'already'} ${you ? 'owe' : 'owes'} ${money(net)} overall.`;

    const label = (m: GroupMember | null) =>
      m?.id === currentMemberId ? 'you' : (m?.display_name ?? 'this member');
    const after = [
      fromAfter > 0 ? `${label(fromMember)} will be owed ${money(fromAfter)}` : null,
      toAfter < 0 ? `${label(toMember)} will owe ${money(toAfter)}` : null,
    ].filter(Boolean);
    return `${now} After this, ${after.join(' and ')} overall.`;
  });

  let lastContextSig = '';
  let prefilledAmount = $state('');

  // `pre`, so the amount is filled in by the time the dialog mounts and selects it.
  $effect.pre(() => {
    if (!open || !context) return;
    const sig = `${context.fromMemberId}:${context.toMemberId}:${context.currency}:${context.expense?.id ?? ''}`;
    const fullAmount = minorToInputString(context.amountMinor, context.currency);
    const isNewContext = sig !== lastContextSig;
    // A refresh can change the cap while the modal is open: follow it unless the amount was edited.
    if (isNewContext || untrack(() => amountInput === prefilledAmount)) {
      amountInput = fullAmount;
    }
    prefilledAmount = fullAmount;
    if (isNewContext) {
      lastContextSig = sig;
      const pref = toMember?.payment_method;
      selectedMethod = pref ? (pref as RecordedPaymentMethod) : 'cash';
      note = '';
      copiedField = null;
      submitError = null;
      justFocusedAmount = false;
    }
  });

  $effect(() => {
    if (!open) {
      lastContextSig = '';
      submitError = null;
      justFocusedAmount = false;
    }
  });

  let dirty = $derived(
    note.trim() !== '' || amountInput.trim() !== prefilledAmount,
  );

  let parsedMinorRaw = $derived(parseToMinor(amountInput, currency));
  let parsedMinor = $derived(parsedMinorRaw ?? 0);

  let amountValidationError = $derived.by<string | null>(() => {
    if (!context) return null;
    if (context.amountMinor <= 0) {
      return `There's nothing left to ${context.expense ? 'settle for this expense' : 'settle'}.`;
    }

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
    if (parsedMinorRaw > context.amountMinor) {
      return `Exceeds the ${formatMinor(context.amountMinor, currency)} left to ${context.expense ? 'settle for this expense' : 'settle'}.`;
    }
    return null;
  });

  // Zero until the amount can be recorded, so links and notices never use a rejected amount.
  let validMinor = $derived(amountValidationError === null ? parsedMinor : 0);

  let paymentMemo = $derived.by(() => {
    if (context?.expense) return `${group.name}: ${context.expense.title}`;
    return validMinor > 0 ? `${group.name} — ${formatMinor(validMinor, currency)}` : group.name;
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

    if (validMinor <= 0) return null;

    const majorAmount = validMinor / Math.pow(10, currencyInfo.decimals);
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
    const amountPart =
      isUsdCurrency && validMinor > 0
        ? `&amount=${encodeURIComponent(minorToInputString(validMinor, currency))}`
        : '';
    return `${base}${amountPart}&note=${encodeURIComponent(paymentMemo)}`;
  });

  let cashAppUrl = $derived.by<string | null>(() => {
    if (!safeCashTag) return null;
    const base = `https://cash.app/$${encodeURIComponent(safeCashTag)}`;
    return isUsdCurrency && validMinor > 0
      ? `${base}/${encodeURIComponent(minorToInputString(validMinor, currency))}`
      : base;
  });

  // Pills for settlement method: recipient's preferred method (if set and not cash) + Cash, plus PopoverSelect for any other method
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
      validMinor > 0,
  );

  function memberDisplayName(member: GroupMember | null): string {
    return member?.display_name ?? 'Member';
  }

  function showYouSuffix(member: GroupMember | null): boolean {
    return Boolean(
      member &&
        currentMemberId &&
        member.id === currentMemberId &&
        member.display_name.trim().toLowerCase() !== 'you',
    );
  }

  let fromName = $derived(memberDisplayName(fromMember));
  let toName = $derived(memberDisplayName(toMember));
  let showFromYouTag = $derived(showYouSuffix(fromMember));
  let showToYouTag = $derived(showYouSuffix(toMember));
  let routeVerb = $derived(fromName.trim().toLowerCase() === 'you' ? 'pay' : 'pays');

  let paymentDetailsLabel = $derived.by(() => {
    if (isToCurrentUser) return 'Your payment details';
    if (canLaunchPaymentApp) return `Send payment to ${toMember?.display_name ?? 'recipient'}`;
    return toMember ? `Payment details for ${toMember.display_name}` : 'Recipient payment details';
  });

  let noHandleMessage = $derived.by(() => {
    if (isToCurrentUser) return "You haven't saved a payment handle yet.";
    if (toMember) return `${toMember.display_name} hasn't saved a payment handle yet.`;
    return 'No payment handle saved yet.';
  });

  let paymentMethodLabel = $derived.by(() => {
    if (isFromCurrentUser) return 'How did you settle?';
    if (fromMember) return `How did ${fromMember.display_name} settle?`;
    return 'How was this settled?';
  });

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
    if (!contained && (dirty || unsavedBehind) && mobileViewport.current) withdrawQuestion = confirmDiscard(onViewBalances);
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
      from_member_id: context.fromMemberId,
      to_member_id: context.toMemberId,
      currency: context.currency,
      amount_minor: validMinor,
      payment_method: selectedMethod,
      note: note.trim() || undefined,
    };

    if (context.expense) {
      payload.expense_id = context.expense.id;
    }

    submitError = null;
    try {
      await onSubmit(payload);
    } catch (err) {
      // The landing demo throws DemoSettlementError, which carries the same codes as the API.
      const code = (err as { code?: unknown } | null)?.code;
      const isConflictCode = code === 'ALREADY_SETTLED' || code === 'OVERPAYMENT';
      if (err instanceof APIError || isConflictCode) {
        const isBalanceConflict = (err instanceof APIError && err.status === 409) || isConflictCode;
        submitError = {
          message: (err as Error).message || 'Could not record settlement.',
          code: typeof code === 'string' ? code : undefined,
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
  {contained}
  {autoFocus}
  mobile="sheet"
  {dirty}
  busy={submitting}
  size="md"
  title={context?.expense ? 'Settle this expense' : 'Record settlement'}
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
          <span class="sm-person">
            {fromName}{#if showFromYouTag}{' '}<span class="sm-you-tag">(you)</span>{/if}
          </span>
          <span class="sm-pays-tag">{routeVerb}</span>
          <span class="sm-person">
            {toName}{#if showToYouTag}{' '}<span class="sm-you-tag">(you)</span>{/if}
          </span>
        </div>
        <span class="sm-mode-pill">
          {context.expense ? 'Single expense' : 'Balance'}
        </span>
      </div>

      {#if resultMessage}
        <div class="sm-guard-banner advisory" role="status">
          <Icon name="info" size={14} class="sm-guard-ic" />
          <div class="sm-guard-body">
            <p class="sm-guard-copy">{resultMessage}</p>
            {#if onViewBalances}
              <button type="button" class="sm-guard-link" onclick={handleViewBalances}>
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
          {#if validMinor > 0 && validMinor < context.amountMinor}
            <span class="sm-partial-tag">{context.expense ? 'Partial share' : 'Partial settlement'}</span>
          {/if}
        </div>
        <div class="sm-amount-row">
          <div class="sm-amount-box {amountValidationError ? 'invalid' : ''}">
            <span class="sm-sym">{currencySymbol}</span>
            <input
              id="sm-amount"
              data-autofocus
              bind:value={amountInput}
              type="text"
              inputmode={currencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
              class="sm-amount-input mono-num"
              placeholder={amountPlaceholder(currencyInfo.code)}
              autocomplete="off"
              aria-invalid={Boolean(amountValidationError)}
              aria-describedby={amountValidationError ? 'sm-amount-error' : undefined}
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
        {/if}
      </div>

      <!-- Recipient Payment Method Helper -->
      <div class="sm-field">
        <span class="sm-label">{paymentDetailsLabel}</span>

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
                {#if canLaunchPaymentApp && recipientPreferredMethod === 'venmo' && venmoUrl}
                  {#if disableExternalLinks}
                    <button
                      type="button"
                      class="btn btn-sm sm-open-app"
                      onclick={() =>
                        onExternalLinkBlocked?.(
                          METHOD_META.venmo.label,
                          `@${cleanVenmoHandle}`,
                        )}
                    >
                      Open Venmo
                    </button>
                  {:else}
                    <a href={venmoUrl} class="btn btn-sm sm-open-app">
                      Open Venmo
                    </a>
                  {/if}
                {:else if canLaunchPaymentApp && recipientPreferredMethod === 'cashapp' && cashAppUrl}
                  {#if disableExternalLinks}
                    <button
                      type="button"
                      class="btn btn-sm sm-open-app"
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
                      class="btn btn-sm sm-open-app"
                    >
                      Open Cash App
                    </a>
                  {/if}
                {/if}

                <button
                  type="button"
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

            {#if canLaunchPaymentApp && ((recipientPreferredMethod === 'venmo' && !venmoUrl) || (recipientPreferredMethod === 'cashapp' && !cashAppUrl))}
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
            <span>{noHandleMessage}</span>
          </div>
        {/if}
      </div>

      <!-- Settlement Method Pill Selector -->
      <div class="sm-field">
        <span class="sm-label">{paymentMethodLabel}</span>
        <div class="sm-method-pills" role="radiogroup" aria-label="Settlement method">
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
    </form>
  {/if}

  {#snippet footer({ close })}
    <button type="button" class={['btn', asSheet && 'sm-sheet-cancel']} disabled={submitting} onclick={close}>
      Cancel
    </button>
    {#if asSheet}
      <div class="sm-sheet-submit">
        <GlassButton type="submit" form="settle-modal-form" data-demo="settle-submit" disabled={!canSubmit}>
          {submitLabel}
        </GlassButton>
      </div>
    {:else}
      <button type="submit" form="settle-modal-form" class="btn btn-primary" disabled={!canSubmit}>
        {submitLabel}
      </button>
    {/if}
  {/snippet}
</Modal>

<style>
  /* A light tint, so Record settlement stays the one solid blue button */
  .sm-open-app {
    background: var(--chosen-bg);
    border-color: var(--chosen-border);
    color: var(--chosen-ink);
  }

  .sm-open-app:hover {
    border-color: var(--accent-border-strong);
  }

  /* Phone sheet footer: a glass main button beside Cancel */
  .sm-sheet-cancel,
  .sm-sheet-submit {
    height: 44px;
  }

  .sm-sheet-cancel {
    border-radius: 13px;
  }

  .sm-sheet-submit {
    --glass-button-radius: 13px;
    flex: 1;
  }

  .sm-sheet-submit :global(.glass-button) {
    width: 100%;
    height: 100%;
    font-size: 15px;
  }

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

  .sm-you-tag {
    font-weight: 400;
    color: var(--ink-muted);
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

  /* Balance Notice & Submit Error Banners */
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

  .sm-guard-copy {
    font-size: 12px;
    line-height: 1.45;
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
    background: var(--chosen-bg);
    border-color: var(--chosen-border);
    color: var(--chosen-ink);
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
