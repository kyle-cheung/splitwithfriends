<script lang="ts">
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import SplitPopover, { type SplitDraft } from './SplitPopover.svelte';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
  } from '../currency';
  import type {
    Expense,
    ExpenseSplitInput,
    Group,
    GroupMember,
    Settlement,
    UpdateExpensePayload,
  } from '../types';

  interface Props {
    expense: Expense;
    group: Group;
    members: GroupMember[];
    currentMemberId: string | null;
    settlements: Settlement[];
    saving?: boolean;
    onClose: () => void;
    onUpdateExpense: (expenseId: string, patch: UpdateExpensePayload) => void | Promise<void>;
    onDeleteExpense: (expense: Expense) => void | Promise<void>;
    onSettleSplit: (expense: Expense, memberId: string) => void;
    onVoidSettlement: (settlement: Settlement) => void | Promise<void>;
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
  }: Props = $props();

  let title = $state('');
  let paidCurrency = $state('USD');
  let paidAmountInput = $state('');
  let manualFxEnabled = $state(false);
  let settleCurrency = $state('USD');
  let settleAmountInput = $state('');
  let expenseDate = $state('');
  let paidByMemberId = $state('');
  let splitResetNonce = $state(0);
  let voidingSettlementId = $state<string | null>(null);

  let splitDraft = $state<SplitDraft>({
    split_type: 'equal',
    split_scope: 'all_group',
    splits: [],
    isValid: true,
    selectedMemberIds: [],
  });

  let lastExpenseSig = '';

  function hydrateFromExpense(exp: Expense): void {
    title = exp.title;
    paidCurrency = exp.paid_currency;
    paidAmountInput = minorToInputString(exp.paid_amount_minor, exp.paid_currency);
    const hasFx =
      exp.paid_currency !== exp.settle_currency ||
      exp.paid_amount_minor !== exp.settle_amount_minor;
    manualFxEnabled = hasFx;
    settleCurrency = exp.settle_currency;
    settleAmountInput = hasFx
      ? minorToInputString(exp.settle_amount_minor, exp.settle_currency)
      : '';
    expenseDate = exp.expense_date ? exp.expense_date.slice(0, 10) : '';
    paidByMemberId = exp.paid_by_member_id;
    splitResetNonce += 1;
  }

  $effect(() => {
    const sig = `${expense.id}:${expense.updated_at}:${expense.paid_amount_minor}:${expense.settle_amount_minor}:${expense.paid_by_member_id}:${expense.split_type}:${expense.split_scope}:${expense.splits.map((s) => `${s.member_id}=${s.share_minor}/${s.settled_minor}`).join(',')}`;
    if (sig !== lastExpenseSig) {
      lastExpenseSig = sig;
      hydrateFromExpense(expense);
    }
  });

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
    // Preserve historical currencies on this expense so editing never drops them
    if (expense.paid_currency) raw.push(expense.paid_currency);
    if (expense.settle_currency) raw.push(expense.settle_currency);
    const unique = Array.from(new Set(raw.map((c) => c.trim().toUpperCase()).filter(Boolean)));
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

  let initialSplitsForEditor = $derived<ExpenseSplitInput[]>(
    (expense.splits ?? []).map((s) => ({
      member_id: s.member_id,
      share_minor: s.share_minor,
      input_value_minor: s.input_value_minor ?? undefined,
    })),
  );

  let parsedPaidMinor = $derived(parseToMinor(paidAmountInput, paidCurrency) ?? 0);
  let parsedSettleMinor = $derived(
    manualFxEnabled
      ? (parseToMinor(settleAmountInput, settleCurrency) ?? 0)
      : parsedPaidMinor,
  );
  let effectiveSettleCurrency = $derived(
    manualFxEnabled ? settleCurrency : paidCurrency,
  );
  let effectiveSettleMinor = $derived(
    manualFxEnabled ? parsedSettleMinor : parsedPaidMinor,
  );

  function splitsSignature(
    list: Array<{ member_id: string; share_minor?: number; input_value_minor?: number | null }>,
  ): string {
    return [...list]
      .sort((a, b) => (a.member_id < b.member_id ? -1 : a.member_id > b.member_id ? 1 : 0))
      .map((s) => `${s.member_id}:${s.share_minor ?? ''}:${s.input_value_minor ?? ''}`)
      .join('|');
  }

  let isDirty = $derived.by(() => {
    if (title.trim() !== expense.title) return true;
    if (paidCurrency !== expense.paid_currency) return true;
    if (parsedPaidMinor !== expense.paid_amount_minor) return true;
    if (effectiveSettleCurrency !== expense.settle_currency) return true;
    if (effectiveSettleMinor !== expense.settle_amount_minor) return true;
    if (expenseDate !== (expense.expense_date?.slice(0, 10) ?? '')) return true;
    if (paidByMemberId !== expense.paid_by_member_id) return true;
    if (splitDraft.split_type !== expense.split_type) return true;
    if (splitDraft.split_scope !== expense.split_scope) return true;
    if (splitsSignature(splitDraft.splits) !== splitsSignature(expense.splits ?? [])) {
      return true;
    }
    return false;
  });

  let canSave = $derived(
    !saving &&
      isDirty &&
      title.trim().length > 0 &&
      parsedPaidMinor > 0 &&
      effectiveSettleMinor > 0 &&
      Boolean(paidByMemberId) &&
      splitDraft.isValid &&
      splitDraft.splits.length > 0,
  );

  function computeFxRateMicros(): number | null {
    if (!manualFxEnabled || parsedPaidMinor <= 0 || effectiveSettleMinor <= 0) return null;
    if (paidCurrency === effectiveSettleCurrency) return null;
    const paidFactor = Math.pow(10, getCurrencyInfo(paidCurrency).decimals);
    const settleFactor = Math.pow(10, getCurrencyInfo(effectiveSettleCurrency).decimals);
    const paidMajor = parsedPaidMinor / paidFactor;
    const settleMajor = effectiveSettleMinor / settleFactor;
    if (paidMajor <= 0) return null;
    return Math.round((settleMajor / paidMajor) * 1_000_000);
  }

  async function handleSave(): Promise<void> {
    if (!canSave) return;
    const patch: UpdateExpensePayload = {
      title: title.trim(),
      paid_currency: paidCurrency,
      paid_amount_minor: parsedPaidMinor,
      settle_currency: effectiveSettleCurrency,
      settle_amount_minor: effectiveSettleMinor,
      fx_source:
        manualFxEnabled && paidCurrency !== effectiveSettleCurrency ? 'manual' : null,
      fx_rate_micros: computeFxRateMicros(),
      paid_by_member_id: paidByMemberId,
      split_type: splitDraft.split_type,
      split_scope: splitDraft.split_scope,
      expense_date: expenseDate || undefined,
      splits: splitDraft.splits,
    };
    await onUpdateExpense(expense.id, patch);
  }

  function handleDiscard(): void {
    hydrateFromExpense(expense);
  }

  function toggleManualFx(): void {
    if (manualFxEnabled) {
      manualFxEnabled = false;
      settleCurrency = paidCurrency;
      settleAmountInput = '';
    } else {
      manualFxEnabled = true;
      settleCurrency =
        paidCurrency !== group.default_currency
          ? group.default_currency
          : (currencyCodes.find((c) => c !== paidCurrency) ?? paidCurrency);
      settleAmountInput = '';
    }
  }

  function findMatchingSettlement(memberId: string): Settlement | null {
    for (const s of settlements) {
      if (s.voided_at) continue;
      if (
        s.allocations?.some(
          (a) => a.expense_id === expense.id && a.member_id === memberId,
        )
      ) {
        return s;
      }
    }
    return null;
  }

  function memberDisplayName(memberId: string, fallback?: string): string {
    const m = memberMap.get(memberId);
    const base = m?.display_name ?? fallback ?? 'Member';
    return memberId === currentMemberId ? `${base} (you)` : base;
  }

  async function handleUndoSplitSettlement(s: Settlement): Promise<void> {
    if (voidingSettlementId) return;
    voidingSettlementId = s.id;
    try {
      await onVoidSettlement(s);
    } finally {
      voidingSettlementId = null;
    }
  }

  let paidSymbol = $derived(getCurrencyInfo(paidCurrency).symbol.trim());
  let settleSymbol = $derived(getCurrencyInfo(settleCurrency).symbol.trim());

  let participantRows = $derived.by(() =>
    (expense.splits ?? []).map((sp) => {
      const isPayer = sp.member_id === expense.paid_by_member_id;
      const remaining = Math.max(0, sp.share_minor - sp.settled_minor);
      const isSettled = !isPayer && sp.share_minor > 0 && remaining === 0;
      const matchingSettlement = isSettled ? findMatchingSettlement(sp.member_id) : null;
      return {
        sp,
        isPayer,
        remaining,
        isSettled,
        matchingSettlement,
        displayName: memberDisplayName(sp.member_id, sp.member_name),
      };
    }),
  );
</script>

<div class="ei-root">
  <!-- Header -->
  <header class="ei-header">
    <button type="button" class="ei-back-btn" onclick={onClose}>
      <Icon name="chevron-left" size={14} strokeWidth={2} />
      <span>Balances</span>
    </button>
    <kbd title="Press Esc to return to Balances">Esc</kbd>
  </header>

  <!-- Scrollable Inspector Body -->
  <div class="ei-scroll">
    <!-- Title -->
    <div class="ei-field">
      <label class="ei-label" for="ei-title">Title</label>
      <input
        id="ei-title"
        bind:value={title}
        type="text"
        class="input ei-title-input"
        placeholder="Expense title"
        autocomplete="off"
      />
    </div>

    <!-- Amount + Currency -->
    <div class="ei-row-2">
      <div class="ei-field flex-1">
        <label class="ei-label" for="ei-amount">Amount</label>
        <div class="ei-money-box">
          <span class="ei-sym">{paidSymbol}</span>
          <input
            id="ei-amount"
            bind:value={paidAmountInput}
            type="text"
            inputmode="decimal"
            class="ei-money-input mono-num"
            placeholder="0.00"
          />
        </div>
      </div>

      <div class="ei-field">
        <span class="ei-label">Currency</span>
        <PopoverSelect
          options={currencyOptions}
          value={paidCurrency}
          onSelect={(val) => {
            paidCurrency = val;
            if (!manualFxEnabled) settleCurrency = val;
          }}
          searchable={currencyOptions.length > 6}
          ariaLabel="Paid currency"
          minWidth={142}
        />
      </div>
    </div>

    <!-- Optional Manual FX Conversion -->
    <div class="ei-fx-section">
      {#if !manualFxEnabled}
        {#if currencyCodes.length > 1 || paidCurrency !== group.default_currency}
          <button type="button" class="ei-fx-toggle" onclick={toggleManualFx}>
            <Icon name="arrow-left-right" size={12} />
            <span>
              {paidCurrency !== group.default_currency
                ? `Settle in ${group.default_currency}?`
                : 'Add manual FX conversion'}
            </span>
          </button>
        {/if}
      {:else}
        <div class="ei-fx-card">
          <div class="ei-fx-card-head">
            <span class="ei-fx-card-title">
              <Icon name="arrow-left-right" size={12} />
              Manual FX settlement
            </span>
            <button type="button" class="ei-fx-remove" onclick={toggleManualFx}>
              Reset
            </button>
          </div>
          <div class="ei-row-2">
            <div class="ei-field flex-1">
              <label class="ei-label" for="ei-settle-amt">Settled amount</label>
              <div class="ei-money-box">
                <span class="ei-sym">{settleSymbol}</span>
                <input
                  id="ei-settle-amt"
                  bind:value={settleAmountInput}
                  type="text"
                  inputmode="decimal"
                  class="ei-money-input mono-num"
                  placeholder="0.00"
                />
              </div>
            </div>

            <div class="ei-field">
              <span class="ei-label">Settle in</span>
              <PopoverSelect
                options={currencyOptions}
                value={settleCurrency}
                onSelect={(val) => {
                  settleCurrency = val;
                }}
                ariaLabel="Settle currency"
                minWidth={136}
              />
            </div>
          </div>
        </div>
      {/if}
    </div>

    <!-- Date + Paid By -->
    <div class="ei-row-2">
      <div class="ei-field flex-1">
        <label class="ei-label" for="ei-date">Date</label>
        <input
          id="ei-date"
          bind:value={expenseDate}
          type="date"
          class="input ei-date-input"
        />
      </div>

      <div class="ei-field flex-1">
        <span class="ei-label">Paid by</span>
        <PopoverSelect
          options={memberOptions}
          value={paidByMemberId}
          onSelect={(val) => {
            paidByMemberId = val;
          }}
          searchable={members.length > 6}
          ariaLabel="Paid by member"
          minWidth={154}
        />
      </div>
    </div>

    <!-- Embedded Split Editor -->
    <div class="ei-field">
      <span class="ei-label">Split</span>
      <SplitPopover
        {members}
        totalMinor={effectiveSettleMinor}
        currency={effectiveSettleCurrency}
        splitType={expense.split_type}
        splitScope={expense.split_scope}
        initialSplits={initialSplitsForEditor}
        resetKey={`${expense.id}-${splitResetNonce}`}
        mode="inline"
        onChange={(draft) => {
          splitDraft = draft;
        }}
      />
    </div>

    <!-- Save Changes Bar (Visible When Dirty) -->
    {#if isDirty}
      <div class="ei-save-bar">
        <button
          type="button"
          class="btn btn-sm"
          disabled={saving}
          onclick={handleDiscard}
        >
          Discard
        </button>
        <button
          type="button"
          class="btn btn-sm btn-primary flex-1"
          disabled={!canSave}
          onclick={() => void handleSave()}
        >
          {saving ? 'Saving...' : 'Save changes'}
        </button>
      </div>
    {/if}

    <!-- Per-Participant Settlement Status -->
    <section class="ei-settlements-section">
      <div class="ei-section-head">
        <span class="ei-section-title">Participant settlements</span>
        <span class="ei-section-sub mono-num">{expense.settle_currency}</span>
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
                {#if !row.isPayer && row.sp.settled_minor > 0 && row.remaining > 0}
                  <span class="ei-part-partial">
                    · {formatMinor(row.sp.settled_minor, expense.settle_currency)} paid
                  </span>
                {/if}
              </span>
            </div>

            <div class="ei-part-right">
              {#if row.isPayer}
                <span class="ei-badge payer">Payer</span>
              {:else if row.isSettled}
                <span class="ei-badge settled">Settled ✓</span>
                {#if row.matchingSettlement}
                  <button
                    type="button"
                    class="ei-undo-btn"
                    disabled={voidingSettlementId === row.matchingSettlement.id}
                    title="Undo this settlement"
                    onclick={() => {
                      if (row.matchingSettlement) {
                        void handleUndoSplitSettlement(row.matchingSettlement);
                      }
                    }}
                  >
                    {voidingSettlementId === row.matchingSettlement.id ? '...' : 'Undo'}
                  </button>
                {/if}
              {:else if row.remaining > 0}
                <button
                  type="button"
                  class="ei-settle-share-btn"
                  onclick={() => onSettleSplit(expense, row.sp.member_id)}
                >
                  Settle share
                </button>
              {:else}
                <span class="ei-badge muted">$0</span>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    </section>
  </div>

  <!-- Footer -->
  <footer class="ei-footer">
    <button
      type="button"
      class="ei-delete-btn"
      disabled={saving}
      onclick={() => void onDeleteExpense(expense)}
    >
      <Icon name="trash" size={13} />
      <span>Delete expense</span>
      <kbd>⌫</kbd>
    </button>
  </footer>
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

  .ei-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 14px;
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

  /* Manual FX */
  .ei-fx-section {
    display: flex;
    flex-direction: column;
  }

  .ei-fx-toggle {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    align-self: flex-start;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    padding: 3px 7px;
    border-radius: var(--radius-sm);
    border: 1px dashed var(--border-strong);
    background: var(--bg-canvas);
  }

  .ei-fx-toggle:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ei-fx-card {
    padding: 8px 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ei-fx-card-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .ei-fx-card-title {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .ei-fx-remove {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .ei-fx-remove:hover {
    color: var(--ink-primary);
    text-decoration: underline;
  }

  /* Dirty Save Bar */
  .ei-save-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 8px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    box-shadow: var(--shadow-xs);
  }

  .ei-save-bar .flex-1 {
    flex: 1;
  }

  /* Per-Participant Settlement Section */
  .ei-settlements-section {
    margin-top: 4px;
    padding-top: 12px;
    border-top: 1px solid var(--border-hairline);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ei-section-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .ei-section-title {
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-secondary);
  }

  .ei-section-sub {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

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
    padding: 7px 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .ei-part-left {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .ei-part-name {
    font-size: 12px;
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
    padding: 2px 6px;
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

  .ei-undo-btn {
    font-size: 11px;
    color: var(--ink-muted);
    padding: 2px 4px;
    border-radius: var(--radius-xs);
  }

  .ei-undo-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ei-settle-share-btn {
    height: 24px;
    padding: 0 8px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 11px;
    font-weight: 500;
    white-space: nowrap;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .ei-settle-share-btn:hover {
    background: var(--action-primary);
    border-color: var(--action-primary);
    color: var(--ink-inverse);
  }

  /* Footer */
  .ei-footer {
    padding: 10px 14px;
    border-top: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    flex-shrink: 0;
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
</style>
