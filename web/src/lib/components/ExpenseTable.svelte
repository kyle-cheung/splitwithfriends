<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import { formatMinor } from '../currency';
  import type {
    Expense,
    GroupMember,
    UpdateExpensePayload,
  } from '../types';

  interface Props {
    expenses: Expense[];
    members: GroupMember[];
    currentMemberId: string | null;
    focusedIndex?: number;
    selectedIds?: string[];
    inspectedExpenseId?: string | null;
    loading?: boolean;
    emptyHint?: string;
    onRowClick: (expense: Expense, index: number) => void;
    onToggleSelect: (id: string, shiftKey: boolean) => void;
    onToggleSelectAll: () => void;
    onInlineUpdate: (id: string, patch: UpdateExpensePayload) => void | Promise<void>;
    onQuickSettleSplit: (expense: Expense, memberId: string) => void;
  }

  let {
    expenses,
    members,
    currentMemberId,
    focusedIndex = -1,
    selectedIds = [],
    inspectedExpenseId = null,
    loading = false,
    emptyHint = 'Add your first expense above to start tracking.',
    onRowClick,
    onToggleSelect,
    onToggleSelectAll,
    onInlineUpdate,
    onQuickSettleSplit,
  }: Props = $props();

  let containerEl = $state<HTMLDivElement | null>(null);
  let headerCheckEl = $state<HTMLInputElement | null>(null);

  let selectedSet = $derived(new Set(selectedIds));
  let allSelected = $derived(
    expenses.length > 0 && expenses.every((e) => selectedSet.has(e.id)),
  );
  let someSelected = $derived(
    selectedIds.length > 0 && !allSelected,
  );

  $effect(() => {
    if (headerCheckEl) {
      headerCheckEl.indeterminate = someSelected;
    }
  });

  // Scroll focused row into view when navigating with arrow keys
  $effect(() => {
    const idx = focusedIndex;
    if (idx < 0 || !containerEl) return;
    tick().then(() => {
      const row = containerEl?.querySelector<HTMLElement>(`[data-row-index="${idx}"]`);
      row?.scrollIntoView({ block: 'nearest' });
    });
  });

  let memberMap = $derived.by(() => {
    const map = new Map<string, GroupMember>();
    for (const m of members) map.set(m.id, m);
    return map;
  });

  let payerOptions = $derived<PopoverSelectOption[]>(
    members.map((m) => ({
      value: m.id,
      label: m.id === currentMemberId ? `${m.display_name} (you)` : m.display_name,
      sublabel: m.user_id ? undefined : 'Unclaimed',
    })),
  );

  function memberName(memberId: string): string {
    const m = memberMap.get(memberId);
    if (!m) return 'Unknown';
    return m.id === currentMemberId ? 'You' : m.display_name;
  }

  function formatShortDate(dateStr: string): string {
    if (!dateStr) return '';
    // Parse YYYY-MM-DD cleanly without timezone shift
    const parts = dateStr.slice(0, 10).split('-').map(Number);
    if (parts.length !== 3 || parts.some(Number.isNaN)) return dateStr;
    const d = new Date(parts[0], parts[1] - 1, parts[2]);
    return d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  }

  function splitLabel(expense: Expense): string {
    const count = expense.splits?.length ?? 0;
    if (expense.split_type === 'equal') return `Equal · ${count}`;
    if (expense.split_type === 'exact') return `Exact · ${count}`;
    return `% · ${count}`;
  }

  interface SettlementProgress {
    totalDebtors: number;
    settledDebtors: number;
    allSettled: boolean;
  }

  function getSettlementProgress(expense: Expense): SettlementProgress {
    const debtorSplits = (expense.splits ?? []).filter(
      (s) => s.member_id !== expense.paid_by_member_id && s.share_minor > 0,
    );
    const totalDebtors = debtorSplits.length;
    if (totalDebtors === 0) {
      return { totalDebtors: 0, settledDebtors: 0, allSettled: false };
    }
    const settledDebtors = debtorSplits.filter(
      (s) => s.settled_minor >= s.share_minor,
    ).length;
    return {
      totalDebtors,
      settledDebtors,
      allSettled: settledDebtors === totalDebtors,
    };
  }

  interface YourShareInfo {
    kind: 'owed' | 'owe' | 'settled' | 'none';
    minor: number;
    canQuickSettle: boolean;
  }

  function getYourShare(expense: Expense): YourShareInfo {
    if (!currentMemberId) {
      return { kind: 'none', minor: 0, canQuickSettle: false };
    }
    const splits = expense.splits ?? [];
    if (expense.paid_by_member_id === currentMemberId) {
      let owedRemaining = 0;
      let hadOtherShares = false;
      for (const s of splits) {
        if (s.member_id === currentMemberId) continue;
        if (s.share_minor > 0) hadOtherShares = true;
        const rem = Math.max(0, s.share_minor - s.settled_minor);
        owedRemaining += rem;
      }
      if (owedRemaining > 0) {
        return { kind: 'owed', minor: owedRemaining, canQuickSettle: false };
      }
      if (hadOtherShares) {
        return { kind: 'settled', minor: 0, canQuickSettle: false };
      }
      return { kind: 'none', minor: 0, canQuickSettle: false };
    }

    const mySplit = splits.find((s) => s.member_id === currentMemberId);
    if (!mySplit || mySplit.share_minor <= 0) {
      return { kind: 'none', minor: 0, canQuickSettle: false };
    }

    const remaining = Math.max(0, mySplit.share_minor - mySplit.settled_minor);
    if (remaining > 0) {
      return { kind: 'owe', minor: remaining, canQuickSettle: true };
    }
    return { kind: 'settled', minor: 0, canQuickSettle: false };
  }

  function handleCheckboxClick(e: MouseEvent, expenseId: string): void {
    e.stopPropagation();
    onToggleSelect(expenseId, e.shiftKey);
  }

  let expenseRows = $derived.by(() =>
    expenses.map((expense, idx) => ({
      expense,
      idx,
      isSelected: selectedSet.has(expense.id),
      isFocused: idx === focusedIndex,
      isInspected: expense.id === inspectedExpenseId,
      progress: getSettlementProgress(expense),
      share: getYourShare(expense),
      hasFxDiff: expense.paid_currency !== expense.settle_currency,
    })),
  );
</script>

<div bind:this={containerEl} class="et-wrap">
  {#if loading && expenses.length === 0}
    <div class="et-empty">
      <div class="et-skeleton-list">
        {#each [0, 1, 2, 3] as row (row)}
          <div class="et-skeleton-row">
            <span class="sk sk-title"></span>
            <span class="sk sk-meta"></span>
            <span class="sk sk-amt"></span>
          </div>
        {/each}
      </div>
    </div>
  {:else if expenses.length === 0}
    <div class="et-empty">
      <div class="et-empty-card">
        <span class="et-empty-icon">
          <Icon name="receipt" size={18} />
        </span>
        <p class="et-empty-title">No expenses yet</p>
        <p class="et-empty-desc">{emptyHint}</p>
      </div>
    </div>
  {:else}
    <!-- Desktop Flat Linear Table -->
    <div class="et-desktop {selectedIds.length > 0 ? 'has-selection' : ''}" role="table" aria-label="Expenses">
      <div class="et-thead" role="rowgroup">
        <div class="et-header-row" role="row">
          <div class="et-col et-col-check" role="columnheader">
            <input
              bind:this={headerCheckEl}
              type="checkbox"
              class="et-checkbox"
              checked={allSelected}
              aria-label="Select all expenses"
              onclick={onToggleSelectAll}
            />
          </div>
          <div class="et-col et-col-title" role="columnheader">Expense</div>
          <div class="et-col et-col-paid" role="columnheader">Paid by</div>
          <div class="et-col et-col-split" role="columnheader">Split</div>
          <div class="et-col et-col-amount" role="columnheader">Amount</div>
          <div class="et-col et-col-share" role="columnheader">Your share</div>
        </div>
      </div>

      <div class="et-tbody" role="rowgroup">
        {#each expenseRows as row (row.expense.id)}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <div
            role="row"
            tabindex="-1"
            data-row-index={row.idx}
            aria-selected={row.isSelected}
            class="et-row {row.isSelected ? 'selected' : ''} {row.isFocused ? 'focused' : ''} {row.isInspected ? 'inspected' : ''}"
            onclick={() => onRowClick(row.expense, row.idx)}
          >
            <!-- Checkbox -->
            <div class="et-col et-col-check" role="cell">
              <input
                type="checkbox"
                class="et-checkbox"
                checked={row.isSelected}
                aria-label="Select {row.expense.title}"
                onclick={(e) => handleCheckboxClick(e, row.expense.id)}
              />
            </div>

            <!-- Expense Title + Date + All-Group Dot -->
            <div class="et-col et-col-title" role="cell">
              <div class="et-title-main">
                <span class="et-title-text" title={row.expense.title}>{row.expense.title}</span>
                {#if row.expense.split_scope === 'all_group'}
                  <span
                    class="et-allgroup-dot"
                    title="Split across all group members (auto-backfill eligible)"
                    aria-label="All group"
                  ></span>
                {/if}
              </div>
              <span class="et-date">{formatShortDate(row.expense.expense_date)}</span>
            </div>

            <!-- Inline Paid By PopoverSelect -->
            <div class="et-col et-col-paid" role="cell">
              <!-- svelte-ignore a11y_click_events_have_key_events -->
              <!-- svelte-ignore a11y_no_static_element_interactions -->
              <span class="et-stop-wrap" onclick={(e) => e.stopPropagation()}>
                <PopoverSelect
                  options={payerOptions}
                  value={row.expense.paid_by_member_id}
                  compact
                  searchable={members.length > 6}
                  ariaLabel="Change payer for {row.expense.title}"
                  minWidth={164}
                  onSelect={(newPayerId) => {
                    if (newPayerId !== row.expense.paid_by_member_id) {
                      void onInlineUpdate(row.expense.id, { paid_by_member_id: newPayerId });
                    }
                  }}
                />
              </span>
            </div>

            <!-- Split Pill + Settlement Progress -->
            <div class="et-col et-col-split" role="cell">
              <button
                type="button"
                class="et-split-pill"
                title="Inspect or edit split"
                onclick={(e) => {
                  e.stopPropagation();
                  onRowClick(row.expense, row.idx);
                }}
              >
                {splitLabel(row.expense)}
              </button>
              {#if row.progress.totalDebtors > 0}
                {#if row.progress.allSettled}
                  <span class="et-progress-badge settled">Settled ✓</span>
                {:else if row.progress.settledDebtors > 0}
                  <span class="et-progress-badge partial mono-num">
                    {row.progress.settledDebtors}/{row.progress.totalDebtors} settled
                  </span>
                {/if}
              {/if}
            </div>

            <!-- Amount -->
            <div class="et-col et-col-amount" role="cell">
              <span class="et-amt-main mono-num">
                {formatMinor(row.expense.settle_amount_minor, row.expense.settle_currency)}
              </span>
              {#if row.hasFxDiff}
                <span class="et-amt-fx mono-num">
                  paid {formatMinor(row.expense.paid_amount_minor, row.expense.paid_currency)} → {formatMinor(row.expense.settle_amount_minor, row.expense.settle_currency)}
                </span>
              {/if}
            </div>

            <!-- Your Share + Inline Quick Settle -->
            <div class="et-col et-col-share" role="cell">
              {#if row.share.kind === 'owed'}
                <span class="et-share-val text-pos mono-num">
                  +{formatMinor(row.share.minor, row.expense.settle_currency)}
                </span>
              {:else if row.share.kind === 'owe'}
                <div class="et-owe-cell">
                  {#if row.share.canQuickSettle && currentMemberId}
                    <button
                      type="button"
                      class="et-settle-btn"
                      title="Settle your share of this expense (S)"
                      onclick={(e) => {
                        e.stopPropagation();
                        if (currentMemberId) onQuickSettleSplit(row.expense, currentMemberId);
                      }}
                    >
                      <span>Settle</span>
                      <kbd class="et-settle-kbd" aria-hidden="true">S</kbd>
                    </button>
                  {/if}
                  <span class="et-share-val text-neg mono-num">
                    -{formatMinor(row.share.minor, row.expense.settle_currency)}
                  </span>
                </div>
              {:else if row.share.kind === 'settled'}
                <span class="et-share-settled">Settled ✓</span>
              {:else}
                <span class="et-share-none">—</span>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    </div>

    <!-- Mobile Compact 2-Line Cards (< 768px) -->
    <div class="et-mobile" role="list" aria-label="Expenses">
      {#each expenseRows as row (row.expense.id)}
        <div role="listitem">
          <div
            role="button"
            tabindex="0"
            class="et-m-card {row.isInspected ? 'inspected' : ''}"
            onclick={() => onRowClick(row.expense, row.idx)}
            onkeydown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                onRowClick(row.expense, row.idx);
              }
            }}
          >
            <div class="et-m-line1">
              <div class="et-m-title-wrap">
                <span class="et-m-title">{row.expense.title}</span>
                {#if row.expense.split_scope === 'all_group'}
                  <span class="et-allgroup-dot" aria-label="All group"></span>
                {/if}
              </div>
              <span class="et-m-amount mono-num">
                {formatMinor(row.expense.settle_amount_minor, row.expense.settle_currency)}
              </span>
            </div>

            <div class="et-m-line2">
              <div class="et-m-meta">
                <span>{formatShortDate(row.expense.expense_date)}</span>
                <span class="et-m-sep">·</span>
                <span>{memberName(row.expense.paid_by_member_id)}</span>
                <span class="et-m-sep">·</span>
                <span>{splitLabel(row.expense)}</span>
                {#if row.hasFxDiff}
                  <span class="et-m-sep">·</span>
                  <span class="mono-num">{formatMinor(row.expense.paid_amount_minor, row.expense.paid_currency)}</span>
                {/if}
                {#if row.progress.allSettled}
                  <span class="et-m-sep">·</span>
                  <span class="text-pos">Settled ✓</span>
                {/if}
              </div>

              <div class="et-m-share">
                {#if row.share.kind === 'owed'}
                  <span class="et-share-val text-pos mono-num">
                    +{formatMinor(row.share.minor, row.expense.settle_currency)}
                  </span>
                {:else if row.share.kind === 'owe'}
                  <span class="et-share-val text-neg mono-num">
                    -{formatMinor(row.share.minor, row.expense.settle_currency)}
                  </span>
                  {#if row.share.canQuickSettle && currentMemberId}
                    <button
                      type="button"
                      class="et-m-settle-btn"
                      onclick={(e) => {
                        e.stopPropagation();
                        if (currentMemberId) onQuickSettleSplit(row.expense, currentMemberId);
                      }}
                    >
                      Settle
                    </button>
                  {/if}
                {:else if row.share.kind === 'settled'}
                  <span class="et-share-settled">Settled ✓</span>
                {:else}
                  <span class="et-share-none">—</span>
                {/if}
              </div>
            </div>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .et-wrap {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    overflow-x: hidden;
    background: var(--bg-canvas);
  }

  /* Empty / Loading States */
  .et-empty {
    padding: 48px 24px;
    display: flex;
    justify-content: center;
  }

  .et-empty-card {
    max-width: 320px;
    text-align: center;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
  }

  .et-empty-icon {
    width: 36px;
    height: 36px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    color: var(--ink-muted);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-bottom: 4px;
  }

  .et-empty-title {
    font-size: 13.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .et-empty-desc {
    font-size: 12.5px;
    color: var(--ink-secondary);
  }

  .et-skeleton-list {
    width: 100%;
    max-width: 720px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .et-skeleton-row {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 10px 0;
    border-bottom: 1px solid var(--border-subtle);
  }

  .sk {
    height: 12px;
    border-radius: 4px;
    background: var(--bg-subtle);
  }

  .sk-title {
    flex: 1;
    max-width: 240px;
  }

  .sk-meta {
    width: 90px;
  }

  .sk-amt {
    width: 70px;
    margin-left: auto;
  }

  /* Desktop Grid Table */
  .et-desktop {
    width: 100%;
    padding-bottom: 76px;
  }

  .et-header-row,
  .et-row {
    display: grid;
    grid-template-columns: 36px minmax(180px, 1.8fr) 144px 148px 118px 180px;
    align-items: center;
    padding: 0 22px 0 14px;
    gap: 10px;
  }

  .et-thead {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    background: rgba(255, 255, 255, 0.94);
    backdrop-filter: blur(6px);
    border-bottom: 1px solid var(--border-hairline);
  }

  .et-header-row {
    height: 32px;
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
    letter-spacing: 0.01em;
    user-select: none;
  }

  .et-row {
    min-height: 44px;
    padding-top: 6px;
    padding-bottom: 6px;
    border-bottom: 1px solid var(--border-subtle);
    cursor: pointer;
    position: relative;
    transition: background 90ms ease;
  }

  .et-row:hover {
    background: #f9fafb;
  }

  .et-row.focused {
    background: #f8fafc;
    box-shadow: inset 2px 0 0 var(--focus-ring);
  }

  .et-row.selected {
    background: var(--bg-selected);
  }

  .et-row.selected:hover {
    background: #e8f1fe;
  }

  .et-row.inspected {
    background: #f4f6f9;
    box-shadow: inset 2px 0 0 var(--action-primary);
  }

  .et-col {
    min-width: 0;
  }

  .et-col-check {
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .et-checkbox {
    width: 14px;
    height: 14px;
    accent-color: var(--action-primary);
    cursor: pointer;
    opacity: 0;
    transition: opacity 90ms ease;
  }

  .et-thead .et-checkbox,
  .et-desktop.has-selection .et-checkbox,
  .et-row:hover .et-checkbox,
  .et-row.focused .et-checkbox,
  .et-row.selected .et-checkbox,
  .et-checkbox:focus-visible {
    opacity: 1;
  }

  .et-col-title {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }

  .et-title-main {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    overflow: hidden;
  }

  .et-title-text {
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .et-allgroup-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--pos-ink);
    opacity: 0.7;
    flex-shrink: 0;
  }

  .et-date {
    font-size: 11.5px;
    color: var(--ink-muted);
    white-space: nowrap;
    flex-shrink: 0;
  }

  .et-col-paid {
    display: flex;
    align-items: center;
  }

  .et-stop-wrap {
    display: inline-flex;
    max-width: 100%;
  }

  .et-col-split {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: nowrap;
    overflow: hidden;
  }

  .et-split-pill {
    display: inline-flex;
    align-items: center;
    height: 22px;
    padding: 0 7px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    white-space: nowrap;
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .et-split-pill:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .et-progress-badge {
    font-size: 10.5px;
    font-weight: 500;
    white-space: nowrap;
  }

  .et-progress-badge.settled {
    color: var(--pos-ink);
  }

  .et-progress-badge.partial {
    color: var(--ink-muted);
  }

  .et-col-amount {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    justify-content: center;
    text-align: right;
  }

  .et-amt-main {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .et-amt-fx {
    font-size: 10.5px;
    color: var(--ink-muted);
    white-space: nowrap;
  }

  .et-col-share {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    text-align: right;
  }

  .et-owe-cell {
    display: inline-flex;
    align-items: center;
    justify-content: flex-end;
    gap: 6px;
    max-width: 100%;
  }

  .et-share-val {
    font-size: 12.5px;
    font-weight: 500;
    white-space: nowrap;
  }

  .et-share-settled {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--pos-ink);
    background: var(--pos-bg);
    padding: 2px 7px;
    border-radius: var(--radius-full);
  }

  .et-share-none {
    font-size: 12px;
    color: var(--ink-muted);
  }

  .et-settle-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 22px;
    padding: 0 5px 0 7px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 11px;
    font-weight: 500;
    white-space: nowrap;
    flex-shrink: 0;
    opacity: 0;
    pointer-events: none;
    transition: opacity 90ms ease, background var(--dur-fast) ease, border-color var(--dur-fast) ease;
  }

  .et-settle-kbd {
    min-width: 15px;
    height: 15px;
    padding: 1px 4px;
    font-size: 10px;
    line-height: 1;
    color: var(--ink-muted);
    background: var(--bg-sidebar);
    border-color: var(--border-hairline);
    box-shadow: none;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .et-row:hover .et-settle-btn,
  .et-row.focused .et-settle-btn,
  .et-row.inspected .et-settle-btn,
  .et-settle-btn:focus-visible {
    opacity: 1;
    pointer-events: auto;
  }

  .et-settle-btn:hover {
    background: var(--action-primary);
    border-color: var(--action-primary);
    color: var(--ink-inverse);
  }

  .et-settle-btn:hover .et-settle-kbd {
    background: rgba(255, 255, 255, 0.16);
    border-color: rgba(255, 255, 255, 0.28);
    color: var(--ink-inverse);
  }

  /* Compact desktop breakpoint */
  @media (max-width: 1040px) {
    .et-header-row,
    .et-row {
      grid-template-columns: 32px minmax(140px, 1.5fr) 120px 124px 104px 162px;
      padding: 0 14px 0 10px;
      gap: 8px;
    }
  }

  /* Mobile Card Layout */
  .et-mobile {
    display: none;
  }

  @media (max-width: 767px) {
    .et-desktop {
      display: none;
    }

    .et-mobile {
      display: flex;
      flex-direction: column;
      padding-bottom: 84px;
    }

    .et-m-card {
      padding: 11px 14px;
      border-bottom: 1px solid var(--border-subtle);
      display: flex;
      flex-direction: column;
      gap: 5px;
      background: var(--bg-canvas);
      cursor: pointer;
    }

    .et-m-card:active,
    .et-m-card.inspected {
      background: var(--bg-sidebar);
    }

    .et-m-line1 {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
    }

    .et-m-title-wrap {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      min-width: 0;
      flex: 1;
    }

    .et-m-title {
      font-size: 13.5px;
      font-weight: 500;
      color: var(--ink-primary);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }

    .et-m-amount {
      font-size: 13px;
      font-weight: 600;
      color: var(--ink-primary);
      flex-shrink: 0;
    }

    .et-m-line2 {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      min-width: 0;
    }

    .et-m-meta {
      display: inline-flex;
      align-items: center;
      gap: 4px;
      font-size: 11.5px;
      color: var(--ink-muted);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      min-width: 0;
      flex: 1;
    }

    .et-m-sep {
      opacity: 0.6;
    }

    .et-m-share {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      flex-shrink: 0;
    }

    .et-m-settle-btn {
      height: 22px;
      padding: 0 8px;
      border-radius: var(--radius-xs);
      border: 1px solid var(--border-hairline);
      background: var(--bg-canvas);
      color: var(--ink-primary);
      font-size: 11px;
      font-weight: 600;
    }
  }
</style>
