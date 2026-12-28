<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import SplitPopover, { type SplitDraft } from './SplitPopover.svelte';
  import { formatMinor, getCurrencyInfo, parseToMinor } from '../currency';
  import type {
    CreateExpensePayload,
    Group,
    GroupMember,
  } from '../types';

  interface Props {
    group: Group;
    members: GroupMember[];
    currentMemberId: string | null;
    submitting?: boolean;
    onCreateExpense: (payload: CreateExpensePayload) => boolean | void | Promise<boolean | void>;
  }

  let {
    group,
    members,
    currentMemberId,
    submitting = false,
    onCreateExpense,
  }: Props = $props();

  let title = $state('');
  let amountInput = $state('');
  let paidCurrency = $state('USD');
  let paidByMemberId = $state('');
  let manualFxOpen = $state(false);
  let settleAmountInput = $state('');
  let splitResetNonce = $state(0);
  let mobileSheetOpen = $state(false);

  let splitDraft = $state<SplitDraft>({
    split_type: 'equal',
    split_scope: 'all_group',
    splits: [],
    isValid: true,
    selectedMemberIds: [],
  });

  let desktopTitleEl = $state<HTMLInputElement | null>(null);
  let mobileTitleEl = $state<HTMLInputElement | null>(null);
  let fxInputEl = $state<HTMLInputElement | null>(null);

  let lastGroupId = '';

  function defaultPayerId(): string {
    if (currentMemberId && members.some((m) => m.id === currentMemberId)) {
      return currentMemberId;
    }
    return members[0]?.id ?? '';
  }

  function groupCurrencyList(): string[] {
    const raw =
      group.available_currencies && group.available_currencies.length > 0
        ? group.available_currencies
        : [group.default_currency];
    const unique = Array.from(new Set(raw.map((c) => c.trim().toUpperCase()).filter(Boolean)));
    return unique.length > 0 ? unique : ['USD'];
  }

  function resetToDefaults(): void {
    title = '';
    amountInput = '';
    paidCurrency = group.default_currency || groupCurrencyList()[0];
    paidByMemberId = defaultPayerId();
    manualFxOpen = false;
    settleAmountInput = '';
    splitResetNonce += 1;
  }

  // Sync defaults whenever active group changes or payer hasn't been initialized yet
  $effect(() => {
    const gid = group.id;
    if (gid !== lastGroupId) {
      lastGroupId = gid;
      resetToDefaults();
      return;
    }
    if (!paidByMemberId || !members.some((m) => m.id === paidByMemberId)) {
      paidByMemberId = defaultPayerId();
    }
    const allowed = groupCurrencyList();
    if (!allowed.includes(paidCurrency)) {
      paidCurrency = group.default_currency || allowed[0];
    }
  });

  // Reset manual FX override if paidCurrency becomes group.default_currency
  $effect(() => {
    if (paidCurrency === group.default_currency) {
      manualFxOpen = false;
      settleAmountInput = '';
    }
  });

  export async function focusTitle(): Promise<void> {
    if (typeof window !== 'undefined' && window.innerWidth < 768) {
      mobileSheetOpen = true;
      await tick();
      mobileTitleEl?.focus();
      return;
    }
    await tick();
    desktopTitleEl?.focus();
  }

  let currencyOptions = $derived<PopoverSelectOption[]>(
    groupCurrencyList().map((code) => {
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

  let paidMinor = $derived(parseToMinor(amountInput, paidCurrency) ?? 0);
  let showFxPrompt = $derived(
    Boolean(group.default_currency) && paidCurrency !== group.default_currency,
  );
  let manualSettleMinor = $derived(
    manualFxOpen && showFxPrompt
      ? (parseToMinor(settleAmountInput, group.default_currency) ?? 0)
      : 0,
  );
  let hasActiveManualFx = $derived(
    manualFxOpen && showFxPrompt && manualSettleMinor > 0,
  );

  let effectiveSettleCurrency = $derived(
    hasActiveManualFx ? group.default_currency : paidCurrency,
  );
  let effectiveSettleMinor = $derived(
    hasActiveManualFx ? manualSettleMinor : paidMinor,
  );

  let impliedFxSummary = $derived.by(() => {
    if (!hasActiveManualFx || paidMinor <= 0 || manualSettleMinor <= 0) return '';
    return `${formatMinor(paidMinor, paidCurrency)} → ${formatMinor(manualSettleMinor, group.default_currency)}`;
  });

  let canSubmit = $derived(
    !submitting &&
      title.trim().length > 0 &&
      paidMinor > 0 &&
      Boolean(paidByMemberId) &&
      splitDraft.isValid &&
      splitDraft.splits.length > 0 &&
      (!manualFxOpen || settleAmountInput.trim() === '' || manualSettleMinor > 0),
  );

  function computeFxRateMicros(): number | null {
    if (!hasActiveManualFx || paidMinor <= 0 || manualSettleMinor <= 0) return null;
    const paidFactor = Math.pow(10, getCurrencyInfo(paidCurrency).decimals);
    const settleFactor = Math.pow(10, getCurrencyInfo(group.default_currency).decimals);
    const paidMajor = paidMinor / paidFactor;
    const settleMajor = manualSettleMinor / settleFactor;
    if (paidMajor <= 0) return null;
    return Math.round((settleMajor / paidMajor) * 1_000_000);
  }

  function formatLocalDate(d: Date = new Date()): string {
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }

  async function handleSubmit(): Promise<void> {
    if (!canSubmit) return;

    const today = formatLocalDate();
    const payload: CreateExpensePayload = {
      title: title.trim(),
      paid_currency: paidCurrency,
      paid_amount_minor: paidMinor,
      paid_by_member_id: paidByMemberId,
      split_type: splitDraft.split_type,
      split_scope: splitDraft.split_scope,
      expense_date: today,
      splits: splitDraft.splits,
    };

    if (hasActiveManualFx) {
      payload.settle_currency = group.default_currency;
      payload.settle_amount_minor = manualSettleMinor;
      payload.fx_source = 'manual';
      payload.fx_rate_micros = computeFxRateMicros();
    } else {
      payload.settle_currency = paidCurrency;
      payload.settle_amount_minor = paidMinor;
    }

    const created = await onCreateExpense(payload);
    if (created === false) {
      return;
    }

    resetToDefaults();
    mobileSheetOpen = false;
    await tick();
    if (typeof window !== 'undefined' && window.innerWidth >= 768) {
      desktopTitleEl?.focus();
    }
  }

  function handleFormKeydown(e: KeyboardEvent): void {
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey || !(e.target instanceof HTMLButtonElement))) {
      if (canSubmit) {
        e.preventDefault();
        void handleSubmit();
      }
    }
  }

  async function enableManualFx(): Promise<void> {
    manualFxOpen = true;
    await tick();
    fxInputEl?.focus();
  }

  function clearManualFx(): void {
    manualFxOpen = false;
    settleAmountInput = '';
  }

  let paidSymbol = $derived(getCurrencyInfo(paidCurrency).symbol.trim());
  let defaultSymbol = $derived(getCurrencyInfo(group.default_currency).symbol.trim());
</script>

<!-- Desktop Always-Ready Inline Composer -->
<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<form
  class="qa-bar"
  onsubmit={(e) => {
    e.preventDefault();
    void handleSubmit();
  }}
  onkeydown={handleFormKeydown}
>
  <div class="qa-main-row">
    <div class="qa-title-wrap">
      <span class="qa-plus-icon" aria-hidden="true">
        <Icon name="plus" size={14} strokeWidth={2} />
      </span>
      <input
        bind:this={desktopTitleEl}
        bind:value={title}
        type="text"
        class="qa-title-input"
        placeholder="Add an expense..."
        aria-label="Expense title"
        autocomplete="off"
      />
      {#if !title}
        <kbd class="qa-key-hint" aria-hidden="true">C</kbd>
      {/if}
    </div>

    <div class="qa-divider" aria-hidden="true"></div>

    <div class="qa-amount-wrap">
      <span class="qa-currency-sym" aria-hidden="true">{paidSymbol}</span>
      <input
        bind:value={amountInput}
        type="text"
        inputmode="decimal"
        class="qa-amount-input mono-num"
        placeholder={getCurrencyInfo(paidCurrency).decimals === 0 ? '0' : '0.00'}
        aria-label="Expense amount"
        autocomplete="off"
      />
    </div>

    <PopoverSelect
      options={currencyOptions}
      value={paidCurrency}
      onSelect={(val) => {
        paidCurrency = val;
      }}
      compact
      searchable={currencyOptions.length > 6}
      ariaLabel="Expense currency"
      minWidth={148}
    />

    <div class="qa-paidby">
      <span class="qa-field-prefix">by</span>
      <PopoverSelect
        options={memberOptions}
        value={paidByMemberId}
        onSelect={(val) => {
          paidByMemberId = val;
        }}
        compact
        searchable={members.length > 6}
        placeholder="Paid by"
        ariaLabel="Paid by member"
        minWidth={168}
      />
    </div>

    {#if !mobileSheetOpen}
      <SplitPopover
        {members}
        totalMinor={effectiveSettleMinor}
        currency={effectiveSettleCurrency}
        splitType={group.default_split_type}
        splitScope="all_group"
        resetKey={`${group.id}-${splitResetNonce}`}
        compact
        align="right"
        onChange={(draft) => {
          splitDraft = draft;
        }}
      />
    {/if}

    <button
      type="submit"
      class="btn btn-sm btn-primary qa-submit-btn"
      disabled={!canSubmit}
    >
      <span>{submitting ? 'Adding...' : 'Add'}</span>
      <span class="qa-enter-glyph" aria-hidden="true">↵</span>
    </button>
  </div>

  <!-- Optional Manual FX Secondary Pill -->
  {#if showFxPrompt}
    <div class="qa-fx-row">
      {#if !manualFxOpen}
        <button type="button" class="qa-fx-pill" onclick={enableManualFx}>
          <Icon name="arrow-left-right" size={12} />
          <span>Settle in {group.default_currency}?</span>
          <span class="qa-fx-muted">Optional manual conversion</span>
        </button>
      {:else}
        <div class="qa-fx-editor">
          <span class="qa-fx-label">
            <Icon name="arrow-left-right" size={12} />
            Settle in {group.default_currency}
          </span>
          <div class="qa-fx-input-box">
            <span class="qa-currency-sym">{defaultSymbol}</span>
            <input
              bind:this={fxInputEl}
              bind:value={settleAmountInput}
              type="text"
              inputmode="decimal"
              class="qa-fx-input mono-num"
              placeholder={getCurrencyInfo(group.default_currency).decimals === 0 ? '0' : '0.00'}
              aria-label="Settled amount in {group.default_currency}"
            />
          </div>
          {#if impliedFxSummary}
            <span class="qa-fx-preview mono-num">{impliedFxSummary}</span>
          {/if}
          <button
            type="button"
            class="qa-fx-clear"
            onclick={clearManualFx}
            title="Keep settled in {paidCurrency}"
          >
            <Icon name="x" size={12} />
            <span>Keep {paidCurrency}</span>
          </button>
        </div>
      {/if}
    </div>
  {/if}
</form>

<!-- Mobile Compact Trigger -->
<div class="qa-mobile-trigger-wrap">
  <button
    type="button"
    class="qa-mobile-trigger"
    onclick={async () => {
      mobileSheetOpen = true;
      await tick();
      mobileTitleEl?.focus();
    }}
  >
    <span class="qa-plus-icon">
      <Icon name="plus" size={15} strokeWidth={2.1} />
    </span>
    <span class="qa-mobile-placeholder">Add an expense...</span>
    <span class="qa-mobile-cur mono-num">{paidCurrency}</span>
  </button>
</div>

<!-- Mobile Bottom-Sheet Composer -->
{#if mobileSheetOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="qa-sheet-backdrop"
    onclick={(e) => {
      if (e.target === e.currentTarget) mobileSheetOpen = false;
    }}
  >
    <form
      class="qa-sheet"
      onsubmit={(e) => {
        e.preventDefault();
        void handleSubmit();
      }}
    >
      <div class="qa-sheet-header">
        <span class="qa-sheet-title">New expense</span>
        <button
          type="button"
          class="btn-icon"
          aria-label="Close composer"
          onclick={() => (mobileSheetOpen = false)}
        >
          <Icon name="x" size={15} />
        </button>
      </div>

      <div class="qa-sheet-body">
        <label class="qa-sheet-field">
          <span class="qa-sheet-label">Description</span>
          <input
            bind:this={mobileTitleEl}
            bind:value={title}
            type="text"
            class="input"
            placeholder="Dinner, flights, groceries..."
            autocomplete="off"
          />
        </label>

        <div class="qa-sheet-row-2">
          <label class="qa-sheet-field flex-1">
            <span class="qa-sheet-label">Amount</span>
            <div class="qa-sheet-amount-box">
              <span class="qa-currency-sym">{paidSymbol}</span>
              <input
                bind:value={amountInput}
                type="text"
                inputmode="decimal"
                class="qa-amount-input mono-num"
                placeholder={getCurrencyInfo(paidCurrency).decimals === 0 ? '0' : '0.00'}
              />
            </div>
          </label>

          <div class="qa-sheet-field">
            <span class="qa-sheet-label">Currency</span>
            <PopoverSelect
              options={currencyOptions}
              value={paidCurrency}
              onSelect={(val) => {
                paidCurrency = val;
              }}
              ariaLabel="Expense currency"
              minWidth={136}
            />
          </div>
        </div>

        {#if showFxPrompt}
          <div class="qa-sheet-fx">
            {#if !manualFxOpen}
              <button type="button" class="qa-fx-pill" onclick={enableManualFx}>
                <Icon name="arrow-left-right" size={12} />
                <span>Settle in {group.default_currency}?</span>
              </button>
            {:else}
              <div class="qa-sheet-fx-open">
                <div class="qa-sheet-fx-top">
                  <span class="qa-sheet-label">Settle in {group.default_currency}</span>
                  <button type="button" class="qa-fx-clear" onclick={clearManualFx}>
                    Keep {paidCurrency}
                  </button>
                </div>
                <div class="qa-sheet-amount-box">
                  <span class="qa-currency-sym">{defaultSymbol}</span>
                  <input
                    bind:value={settleAmountInput}
                    type="text"
                    inputmode="decimal"
                    class="qa-amount-input mono-num"
                    placeholder={getCurrencyInfo(group.default_currency).decimals === 0 ? '0' : '0.00'}
                  />
                </div>
              </div>
            {/if}
          </div>
        {/if}

        <div class="qa-sheet-field">
          <span class="qa-sheet-label">Paid by</span>
          <PopoverSelect
            options={memberOptions}
            value={paidByMemberId}
            onSelect={(val) => {
              paidByMemberId = val;
            }}
            placeholder="Paid by"
            ariaLabel="Paid by member"
          />
        </div>

        <div class="qa-sheet-field">
          <span class="qa-sheet-label">Split</span>
          <SplitPopover
            {members}
            totalMinor={effectiveSettleMinor}
            currency={effectiveSettleCurrency}
            splitType={group.default_split_type}
            splitScope="all_group"
            resetKey={`${group.id}-${splitResetNonce}`}
            mode="inline"
            onChange={(draft) => {
              splitDraft = draft;
            }}
          />
        </div>
      </div>

      <div class="qa-sheet-footer">
        <button
          type="button"
          class="btn"
          onclick={() => (mobileSheetOpen = false)}
        >
          Cancel
        </button>
        <button
          type="submit"
          class="btn btn-primary"
          disabled={!canSubmit}
        >
          {submitting ? 'Adding...' : 'Add expense'}
        </button>
      </div>
    </form>
  </div>
{/if}

<style>
  .qa-bar {
    padding: 10px 22px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: flex;
    flex-direction: column;
    gap: 8px;
    flex-shrink: 0;
  }

  .qa-main-row {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 36px;
    padding: 3px 6px 3px 10px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    box-shadow: var(--shadow-xs);
    transition: border-color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  .qa-main-row:focus-within {
    border-color: var(--border-strong);
    box-shadow: 0 0 0 3px rgba(17, 24, 39, 0.04);
  }

  .qa-title-wrap {
    flex: 1;
    min-width: 140px;
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .qa-plus-icon {
    display: inline-flex;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .qa-title-input {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    font-size: 13px;
    color: var(--ink-primary);
  }

  .qa-title-input::placeholder {
    color: var(--ink-muted);
  }

  .qa-key-hint {
    flex-shrink: 0;
    opacity: 0.7;
  }

  .qa-divider {
    width: 1px;
    height: 18px;
    background: var(--border-hairline);
    flex-shrink: 0;
  }

  .qa-amount-wrap {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    width: 96px;
    padding: 0 4px;
    flex-shrink: 0;
  }

  .qa-currency-sym {
    font-size: 12px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .qa-amount-input {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    text-align: right;
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .qa-amount-input::placeholder {
    color: var(--ink-muted);
    font-weight: 400;
  }

  .qa-paidby {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex-shrink: 0;
  }

  .qa-field-prefix {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .qa-submit-btn {
    flex-shrink: 0;
    gap: 4px;
  }

  .qa-enter-glyph {
    font-size: 11px;
    opacity: 0.65;
  }

  /* Manual FX Bar */
  .qa-fx-row {
    display: flex;
    align-items: center;
    padding-left: 2px;
  }

  .qa-fx-pill {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 24px;
    padding: 0 9px;
    border-radius: var(--radius-full);
    border: 1px dashed var(--border-strong);
    background: var(--bg-sidebar);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .qa-fx-pill:hover {
    background: var(--bg-hover);
    border-color: var(--ink-muted);
    color: var(--ink-primary);
  }

  .qa-fx-muted {
    color: var(--ink-muted);
    font-weight: 400;
  }

  .qa-fx-editor {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 3px 8px;
    border-radius: var(--radius-sm);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
    font-size: 12px;
  }

  .qa-fx-label {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    color: var(--ink-secondary);
    font-weight: 500;
  }

  .qa-fx-input-box {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 24px;
    padding: 0 6px;
    width: 96px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-xs);
    background: var(--bg-canvas);
  }

  .qa-fx-input-box:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 2px var(--focus-ring-soft);
  }

  .qa-fx-input {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    text-align: right;
    font-size: 12px;
    color: var(--ink-primary);
  }

  .qa-fx-preview {
    font-size: 11.5px;
    color: var(--pos-ink);
    font-weight: 500;
  }

  .qa-fx-clear {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    font-size: 11.5px;
    color: var(--ink-muted);
    padding: 2px 5px;
    border-radius: var(--radius-xs);
  }

  .qa-fx-clear:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  /* Mobile Trigger & Sheet */
  .qa-mobile-trigger-wrap {
    display: none;
  }

  @media (max-width: 767px) {
    .qa-bar {
      display: none;
    }

    .qa-mobile-trigger-wrap {
      display: block;
      padding: 10px 14px;
      border-bottom: 1px solid var(--border-hairline);
      background: var(--bg-canvas);
      flex-shrink: 0;
    }

    .qa-mobile-trigger {
      width: 100%;
      height: 38px;
      padding: 0 12px;
      display: flex;
      align-items: center;
      gap: 8px;
      border: 1px solid var(--border-hairline);
      border-radius: var(--radius-md);
      background: var(--bg-sidebar);
      color: var(--ink-secondary);
      text-align: left;
    }

    .qa-mobile-placeholder {
      flex: 1;
      font-size: 13px;
      color: var(--ink-muted);
    }

    .qa-mobile-cur {
      font-size: 11px;
      font-weight: 500;
      padding: 2px 6px;
      border-radius: var(--radius-xs);
      background: var(--bg-canvas);
      border: 1px solid var(--border-hairline);
      color: var(--ink-secondary);
    }
  }

  .qa-sheet-backdrop {
    position: fixed;
    inset: 0;
    z-index: var(--z-modal);
    background: rgba(17, 24, 39, 0.36);
    display: flex;
    align-items: flex-end;
    justify-content: center;
  }

  .qa-sheet {
    width: 100%;
    max-height: 90vh;
    background: var(--bg-canvas);
    border-top-left-radius: 14px;
    border-top-right-radius: 14px;
    display: flex;
    flex-direction: column;
    overflow: hidden;
    box-shadow: var(--shadow-modal);
  }

  .qa-sheet-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 12px 16px;
    border-bottom: 1px solid var(--border-hairline);
  }

  .qa-sheet-title {
    font-size: 14px;
    font-weight: 600;
  }

  .qa-sheet-body {
    padding: 14px 16px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .qa-sheet-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .qa-sheet-field.flex-1 {
    flex: 1;
    min-width: 0;
  }

  .qa-sheet-label {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .qa-sheet-row-2 {
    display: flex;
    gap: 10px;
    align-items: flex-end;
  }

  .qa-sheet-amount-box {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 32px;
    padding: 0 9px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
  }

  .qa-sheet-amount-box:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .qa-sheet-fx-open {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
  }

  .qa-sheet-fx-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .qa-sheet-footer {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    padding: 12px 16px;
    border-top: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
  }
</style>
