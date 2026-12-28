<script lang="ts">
  import Modal from './Modal.svelte';
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
  } from '../currency';
  import type {
    CreateSettlementPayload,
    Expense,
    Group,
    GroupMember,
    PaymentMethod,
    SettlementMode,
  } from '../types';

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
    submitting?: boolean;
    onClose: () => void;
    onSubmit: (payload: CreateSettlementPayload) => void | Promise<void>;
  }

  let {
    open,
    context,
    group,
    members,
    currentMemberId = null,
    submitting = false,
    onClose,
    onSubmit,
  }: Props = $props();

  let amountInput = $state('');
  let selectedMethod = $state<RecordedPaymentMethod>('cash');
  let note = $state('');
  let copiedField = $state<string | null>(null);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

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

  let lastContextSig = '';

  $effect(() => {
    if (!open || !context) return;
    const sig = `${context.mode}:${context.fromMemberId}:${context.toMemberId}:${context.currency}:${context.amountMinor}:${context.expense?.id ?? ''}`;
    if (sig !== lastContextSig) {
      lastContextSig = sig;
      amountInput = minorToInputString(context.amountMinor, context.currency);
      const pref = toMember?.payment_method;
      selectedMethod = pref ? (pref as RecordedPaymentMethod) : 'cash';
      note = '';
      copiedField = null;
    }
  });

  $effect(() => {
    if (!open) {
      lastContextSig = '';
    }
  });

  let currency = $derived(context?.currency ?? group.default_currency ?? 'USD');
  let currencySymbol = $derived(getCurrencyInfo(currency).symbol.trim());
  let parsedMinor = $derived(parseToMinor(amountInput, currency) ?? 0);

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

  let isUsdCurrency = $derived(currency.trim().toUpperCase() === 'USD');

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
    Boolean(context) && !submitting && parsedMinor > 0,
  );

  function fromLabel(): string {
    if (!fromMember) return 'Member';
    return fromMember.id === currentMemberId
      ? `${fromMember.display_name} (you)`
      : fromMember.display_name;
  }

  function toLabel(): string {
    if (!toMember) return 'Member';
    return toMember.id === currentMemberId
      ? `${toMember.display_name} (you)`
      : toMember.display_name;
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

    await onSubmit(payload);
  }
</script>

<Modal
  {open}
  {onClose}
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

      <!-- Editable Amount + Currency Badge -->
      <div class="sm-field">
        <div class="sm-field-head">
          <label class="sm-label" for="sm-amount">Amount</label>
          {#if context.mode !== 'expense_split' && parsedMinor > 0 && parsedMinor < context.amountMinor}
            <span class="sm-partial-tag">Partial settlement</span>
          {:else if context.mode === 'expense_split' && parsedMinor > 0 && parsedMinor < context.amountMinor}
            <span class="sm-partial-tag">Partial share</span>
          {/if}
        </div>
        <div class="sm-amount-row">
          <div class="sm-amount-box">
            <span class="sm-sym">{currencySymbol}</span>
            <input
              id="sm-amount"
              data-autofocus
              bind:value={amountInput}
              type="text"
              inputmode="decimal"
              class="sm-amount-input mono-num"
              placeholder="0.00"
              autocomplete="off"
            />
          </div>
          <span class="sm-cur-badge mono-num">{currency}</span>
        </div>
      </div>

      <!-- Recipient Payment Method Helper -->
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
                  <a href={venmoUrl} class="btn btn-sm btn-primary">
                    Open Venmo
                  </a>
                {:else if recipientPreferredMethod === 'cashapp' && cashAppUrl}
                  <a
                    href={cashAppUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="btn btn-sm btn-primary"
                  >
                    Open Cash App
                  </a>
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
                <span>
                  Currency is {currency} — enter the converted USD amount in {recipientPreferredMethod === 'venmo' ? 'Venmo' : 'Cash App'}
                </span>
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
              onclick={() => (selectedMethod = recipientPreferredMethod)}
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
            onclick={() => (selectedMethod = 'cash')}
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
        />
      </div>
    </form>
  {/if}

  {#snippet footer()}
    <button type="button" class="btn" disabled={submitting} onclick={onClose}>
      Cancel
    </button>
    <button
      type="submit"
      form="settle-modal-form"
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
</style>
