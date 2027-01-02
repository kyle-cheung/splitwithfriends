<script lang="ts">
  import { tick } from 'svelte';
  import Icon, { type IconName } from './Icon.svelte';
  import { useOverlay } from '../overlays/stack.svelte';
  import { formatMinor, minorToInputString } from '../currency';
  import { resolveGroupEmoji } from '../groupEmoji';
  import type { Expense, Group, GroupMember } from '../types';

  interface CommandItem {
    id: string;
    section: 'Groups' | 'Expenses' | 'Actions';
    label: string;
    sublabel?: string;
    keywords: string;
    shortcut?: string;
    meta?: string;
    icon: IconName;
    emoji?: string;
    active?: boolean;
    archived?: boolean;
    onSelect: () => void;
  }

  interface Props {
    open: boolean;
    groups: Group[];
    activeGroupId: string | null;
    expenses?: Expense[];
    members?: GroupMember[];
    balancesOpen?: boolean;
    onClose: () => void;
    onSelectGroup: (groupId: string) => void;
    onSelectExpense?: (expenseId: string) => void;
    onOpenGroupSettings?: () => void;
    onSettleUp?: () => void;
    onNewExpense: () => void;
    onAttachReceiptPhoto?: () => void;
    onScanReceipt?: () => void;
    onNewGroup: () => void;
    onCopyInviteLink: () => void;
    onToggleBalances: () => void;
    onOpenProfile: () => void;
    onOpenShortcuts: () => void;
  }

  let {
    open,
    groups,
    activeGroupId,
    expenses = [],
    members = [],
    balancesOpen = true,
    onClose,
    onSelectGroup,
    onSelectExpense,
    onOpenGroupSettings,
    onSettleUp,
    onNewExpense,
    onAttachReceiptPhoto,
    onScanReceipt,
    onNewGroup,
    onCopyInviteLink,
    onToggleBalances,
    onOpenProfile,
    onOpenShortcuts,
  }: Props = $props();

  useOverlay(() => ({ open, onClose }));

  let query = $state('');
  let highlightedIndex = $state(0);
  let inputEl = $state<HTMLInputElement | null>(null);
  let listEl = $state<HTMLDivElement | null>(null);

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) node.parentNode.removeChild(node);
    };
  }

  function fuzzyScore(text: string, q: string): number {
    const t = text.toLowerCase();
    const s = q.toLowerCase();
    if (!s) return 1;
    const directIdx = t.indexOf(s);
    if (directIdx === 0) return 100;
    if (directIdx > 0) return 80 - directIdx * 0.2;

    // Subsequence match
    let qi = 0;
    let score = 0;
    let streak = 0;
    for (let ti = 0; ti < t.length && qi < s.length; ti++) {
      if (t[ti] === s[qi]) {
        qi++;
        streak++;
        score += 4 + streak * 2;
      } else {
        streak = 0;
      }
    }
    return qi === s.length ? score : 0;
  }

  let memberNameById = $derived.by(() => {
    const map = new Map<string, string>();
    for (const m of members) {
      map.set(m.id, m.display_name);
    }
    return map;
  });

  function resolvePayerName(expense: Expense): string {
    const fromMembers = memberNameById.get(expense.paid_by_member_id);
    if (fromMembers) return fromMembers;
    const fromSplit = expense.splits.find(
      (s) => s.member_id === expense.paid_by_member_id && s.member_name,
    )?.member_name;
    return fromSplit ?? '';
  }

  let groupItems = $derived<CommandItem[]>(
    groups.map((g) => ({
      id: `group:${g.id}`,
      section: 'Groups',
      label: g.name,
      keywords: `switch group ${g.name} ${g.default_currency}${g.status === 'archived' ? ' archived' : ''}`,
      meta: g.default_currency,
      icon: 'users',
      emoji: resolveGroupEmoji(g),
      active: g.id === activeGroupId,
      archived: g.status === 'archived',
      onSelect: () => onSelectGroup(g.id),
    })),
  );

  let actionItems = $derived.by<CommandItem[]>(() => {
    const items: CommandItem[] = [
      {
        id: 'action:new-expense',
        section: 'Actions',
        label: 'New expense',
        keywords: 'add create expense quick add spend',
        shortcut: 'C',
        icon: 'plus',
        onSelect: onNewExpense,
      },
      ...(onAttachReceiptPhoto
        ? [
            {
              id: 'action:attach-receipt-photo',
              section: 'Actions' as const,
              label: 'Attach receipt photo',
              keywords: 'attach upload receipt photo camera image composer',
              shortcut: 'R',
              icon: 'camera' as IconName,
              onSelect: onAttachReceiptPhoto,
            },
          ]
        : []),
      ...(onScanReceipt
        ? [
            {
              id: 'action:scan-receipt',
              section: 'Actions' as const,
              label: 'Scan receipt / itemize',
              keywords: 'scan receipt photo ai itemized bill split items',
              icon: 'camera' as IconName,
              onSelect: onScanReceipt,
            },
          ]
        : []),
      {
        id: 'action:new-group',
        section: 'Actions',
        label: 'New group',
        keywords: 'create group trip household',
        shortcut: 'G',
        icon: 'users',
        onSelect: onNewGroup,
      },
    ];

    if (activeGroupId) {
      items.push({
        id: 'action:settle-up',
        section: 'Actions',
        label: 'Settle up',
        sublabel: 'Open Balances panel',
        keywords: 'settle up pay balance transfer debt owed',
        icon: 'wallet',
        onSelect: () => {
          if (onSettleUp) {
            onSettleUp();
          } else if (!balancesOpen) {
            onToggleBalances();
          }
        },
      });
    }

    if (activeGroupId && onOpenGroupSettings) {
      items.push({
        id: 'action:group-settings',
        section: 'Actions',
        label: 'Group settings',
        sublabel: 'Open group defaults & currencies',
        keywords: 'group settings defaults currencies rename split',
        icon: 'settings',
        onSelect: () => onOpenGroupSettings(),
      });
    }

    items.push(
      {
        id: 'action:copy-invite',
        section: 'Actions',
        label: 'Copy invite link',
        keywords: 'share invite link member join url',
        shortcut: '⌘I',
        icon: 'link',
        onSelect: onCopyInviteLink,
      },
      {
        id: 'action:toggle-balances',
        section: 'Actions',
        label: 'Toggle Balances panel',
        keywords: 'balances sidebar panel right hide show',
        shortcut: 'B',
        meta: balancesOpen ? 'Visible' : 'Hidden',
        icon: 'scale',
        onSelect: onToggleBalances,
      },
      {
        id: 'action:profile',
        section: 'Actions',
        label: 'Profile & API Tokens',
        keywords: 'profile settings payment handle api tokens keys account',
        icon: 'key',
        onSelect: onOpenProfile,
      },
      {
        id: 'action:shortcuts',
        section: 'Actions',
        label: 'Keyboard shortcuts',
        keywords: 'help hotkeys keys shortcuts reference',
        shortcut: '?',
        icon: 'keyboard',
        onSelect: onOpenShortcuts,
      },
    );

    return items;
  });

  function scoreCommandItem(item: CommandItem, q: string): number {
    return Math.max(
      fuzzyScore(item.label, q) * 1.2,
      item.sublabel ? fuzzyScore(item.sublabel, q) * 0.95 : 0,
      fuzzyScore(item.keywords, q),
    );
  }

  let matchingExpenses = $derived.by<CommandItem[]>(() => {
    const q = query.trim();
    if (!q || expenses.length === 0 || !onSelectExpense) return [];

    const scored: Array<{ item: CommandItem; score: number; date: string }> = [];
    for (const exp of expenses) {
      const payer = resolvePayerName(exp);
      const settleFmt = formatMinor(exp.settle_amount_minor, exp.settle_currency);
      const settlePlain = minorToInputString(exp.settle_amount_minor, exp.settle_currency);
      const paidFmt =
        exp.paid_currency !== exp.settle_currency
          ? formatMinor(exp.paid_amount_minor, exp.paid_currency)
          : '';
      const paidPlain =
        exp.paid_currency !== exp.settle_currency
          ? minorToInputString(exp.paid_amount_minor, exp.paid_currency)
          : '';
      const amountSearch = `${settleFmt} ${settlePlain} ${exp.settle_currency} ${paidFmt} ${paidPlain} ${exp.paid_currency}`;

      const score = Math.max(
        fuzzyScore(exp.title, q) * 1.25,
        payer ? fuzzyScore(payer, q) * 1.05 : 0,
        fuzzyScore(amountSearch, q) * 0.95,
        fuzzyScore(exp.expense_date, q) * 0.7,
      );

      if (score > 0) {
        const subParts: string[] = [];
        if (payer) subParts.push(`Paid by ${payer}`);
        if (exp.expense_date) subParts.push(exp.expense_date);
        scored.push({
          score,
          date: exp.expense_date,
          item: {
            id: `expense:${exp.id}`,
            section: 'Expenses',
            label: exp.title,
            sublabel: subParts.join(' · '),
            keywords: `${exp.title} ${payer} ${amountSearch}`,
            meta: settleFmt,
            icon: 'receipt',
            onSelect: () => onSelectExpense(exp.id),
          },
        });
      }
    }

    return scored
      .sort((a, b) => b.score - a.score || b.date.localeCompare(a.date))
      .slice(0, 6)
      .map((x) => x.item);
  });

  // Build visually ordered sections and derive flatItems in exact display order for ↑/↓ nav
  let sections = $derived.by(() => {
    const q = query.trim();

    const matchedGroups = q
      ? groupItems
          .map((item) => ({ item, score: scoreCommandItem(item, q) }))
          .filter((x) => x.score > 0)
          .sort((a, b) => b.score - a.score)
          .map((x) => x.item)
      : groupItems;

    const matchedActions = q
      ? actionItems
          .map((item) => ({ item, score: scoreCommandItem(item, q) }))
          .filter((x) => x.score > 0)
          .sort((a, b) => b.score - a.score)
          .map((x) => x.item)
      : actionItems;

    const out: Array<{ title: string; rows: Array<{ item: CommandItem; flatIndex: number }> }> = [];
    let cursor = 0;

    if (matchedGroups.length > 0) {
      out.push({
        title: 'Groups',
        rows: matchedGroups.map((item) => ({ item, flatIndex: cursor++ })),
      });
    }
    if (matchingExpenses.length > 0) {
      out.push({
        title: 'Expenses',
        rows: matchingExpenses.map((item) => ({ item, flatIndex: cursor++ })),
      });
    }
    if (matchedActions.length > 0) {
      out.push({
        title: 'Actions',
        rows: matchedActions.map((item) => ({ item, flatIndex: cursor++ })),
      });
    }

    return out;
  });

  let filteredItems = $derived<CommandItem[]>(
    sections.flatMap((sec) => sec.rows.map((r) => r.item)),
  );

  function scrollHighlightedIntoView(): void {
    tick().then(() => {
      const el = listEl?.querySelector<HTMLElement>(
        `[data-cmd-index="${highlightedIndex}"]`,
      );
      el?.scrollIntoView({ block: 'nearest' });
    });
  }

  function runItem(item: CommandItem): void {
    onClose();
    item.onSelect();
  }

  function handleKeydown(e: KeyboardEvent): void {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (filteredItems.length > 0) {
        highlightedIndex = (highlightedIndex + 1) % filteredItems.length;
        scrollHighlightedIntoView();
      }
      return;
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (filteredItems.length > 0) {
        highlightedIndex =
          (highlightedIndex - 1 + filteredItems.length) % filteredItems.length;
        scrollHighlightedIntoView();
      }
      return;
    }
    if (e.key === 'Enter') {
      e.preventDefault();
      const target = filteredItems[highlightedIndex];
      if (target) runItem(target);
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      onClose();
    }
  }

  $effect(() => {
    if (!open) return;
    query = '';
    highlightedIndex = 0;
    tick().then(() => {
      inputEl?.focus({ preventScroll: true });
    });
  });

  let lastQuery = '';
  $effect(() => {
    const q = query;
    const len = filteredItems.length;
    if (q !== lastQuery) {
      lastQuery = q;
      highlightedIndex = len > 0 ? 0 : -1;
      return;
    }
    if (highlightedIndex >= len) {
      highlightedIndex = len > 0 ? 0 : -1;
    }
  });
</script>

{#if open}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    {@attach portal}
    class="cp-backdrop"
    onclick={(e) => {
      if (e.target === e.currentTarget) onClose();
    }}
  >
    <div
      class="cp-card"
      role="dialog"
      aria-modal="true"
      aria-label="Command palette"
      tabindex="-1"
      onkeydown={handleKeydown}
    >
      <div class="cp-input-row">
        <span class="cp-search-icon" aria-hidden="true">
          <Icon name="search" size={15} />
        </span>
        <input
          bind:this={inputEl}
          bind:value={query}
          type="text"
          class="cp-input"
          placeholder="Search groups, expenses, or commands..."
          aria-label="Search groups, expenses, and commands"
          autocomplete="off"
          spellcheck="false"
        />
        <kbd>Esc</kbd>
      </div>

      <div bind:this={listEl} class="cp-list" role="listbox">
        {#if filteredItems.length === 0}
          <div class="cp-empty">No matching groups, expenses, or commands</div>
        {:else}
          {#each sections as sec (sec.title)}
            <div class="cp-section-label">{sec.title}</div>
            {#each sec.rows as row (row.item.id)}
              <button
                type="button"
                role="option"
                data-cmd-index={row.flatIndex}
                aria-selected={row.flatIndex === highlightedIndex}
                class="cp-row {row.flatIndex === highlightedIndex ? 'highlighted' : ''}"
                onmouseenter={() => (highlightedIndex = row.flatIndex)}
                onclick={() => runItem(row.item)}
              >
                <span class="cp-row-left">
                  {#if row.item.emoji}
                    <span class="cp-emoji" aria-hidden="true">{row.item.emoji}</span>
                  {:else}
                    <span class="cp-row-icon">
                      <Icon name={row.item.icon} size={14} />
                    </span>
                  {/if}
                  <span class="cp-row-copy">
                    <span class="cp-row-label">{row.item.label}</span>
                    {#if row.item.sublabel}
                      <span class="cp-row-sublabel">{row.item.sublabel}</span>
                    {/if}
                  </span>
                  {#if row.item.active}
                    <span class="cp-active-pill">Current</span>
                  {/if}
                  {#if row.item.archived}
                    <span class="cp-archived-pill">Archived</span>
                  {/if}
                </span>

                <span class="cp-row-right">
                  {#if row.item.meta}
                    <span class="cp-row-meta mono-num">{row.item.meta}</span>
                  {/if}
                  {#if row.item.shortcut}
                    <kbd>{row.item.shortcut}</kbd>
                  {/if}
                </span>
              </button>
            {/each}
          {/each}
        {/if}
      </div>

      <div class="cp-footer">
        <span class="cp-hint"><kbd>↑</kbd><kbd>↓</kbd> navigate</span>
        <span class="cp-hint"><kbd>↵</kbd> select</span>
        <span class="cp-hint"><kbd>Esc</kbd> close</span>
      </div>
    </div>
  </div>
{/if}

<style>
  :global(.cp-backdrop) {
    position: fixed;
    inset: 0;
    z-index: var(--z-modal);
    display: flex;
    align-items: flex-start;
    justify-content: center;
    padding: 14vh 16px 16px;
    background: rgba(17, 24, 39, 0.3);
    backdrop-filter: blur(2px);
    animation: cpFade 110ms ease-out;
  }

  @keyframes cpFade {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  :global(.cp-card) {
    width: 100%;
    max-width: 520px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-modal);
    overflow: hidden;
    display: flex;
    flex-direction: column;
    animation: cpPop 130ms var(--ease-out);
  }

  @keyframes cpPop {
    from {
      opacity: 0;
      transform: translateY(-6px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  :global(.cp-input-row) {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px 14px;
    border-bottom: 1px solid var(--border-hairline);
  }

  :global(.cp-search-icon) {
    display: inline-flex;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  :global(.cp-input) {
    flex: 1;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    font-size: 14px;
    color: var(--ink-primary);
  }

  :global(.cp-input::placeholder) {
    color: var(--ink-muted);
  }

  :global(.cp-list) {
    max-height: 340px;
    overflow-y: auto;
    padding: 6px;
  }

  :global(.cp-empty) {
    padding: 28px 12px;
    text-align: center;
    font-size: 12.5px;
    color: var(--ink-muted);
  }

  :global(.cp-section-label) {
    padding: 6px 8px 4px;
    font-size: 10.5px;
    font-weight: 600;
    color: var(--ink-muted);
    letter-spacing: 0.02em;
  }

  :global(.cp-row) {
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 7px 9px;
    border-radius: var(--radius-sm);
    text-align: left;
    color: var(--ink-primary);
    transition: background 75ms ease;
  }

  :global(.cp-row.highlighted) {
    background: var(--bg-subtle);
  }

  :global(.cp-row-left) {
    display: inline-flex;
    align-items: center;
    gap: 9px;
    min-width: 0;
    flex: 1;
  }

  :global(.cp-row-icon) {
    width: 16px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--ink-secondary);
    flex-shrink: 0;
  }

  :global(.cp-emoji) {
    width: 16px;
    font-size: 14px;
    line-height: 1;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  :global(.cp-row.highlighted .cp-row-icon) {
    color: var(--ink-primary);
  }

  :global(.cp-row-copy) {
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 1px;
  }

  :global(.cp-row-label) {
    font-size: 13px;
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.cp-row-sublabel) {
    font-size: 11px;
    color: var(--ink-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.cp-active-pill) {
    font-size: 10px;
    font-weight: 500;
    color: var(--pos-ink);
    background: var(--pos-bg);
    padding: 1px 6px;
    border-radius: var(--radius-full);
    flex-shrink: 0;
  }

  :global(.cp-archived-pill) {
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
    padding: 0 6px;
    line-height: 16px;
    border-radius: var(--radius-full);
    flex-shrink: 0;
  }

  :global(.cp-row-right) {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex-shrink: 0;
  }

  :global(.cp-row-meta) {
    font-size: 11px;
    color: var(--ink-muted);
  }

  :global(.cp-footer) {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 8px 14px;
    border-top: 1px solid var(--border-subtle);
    background: var(--bg-sidebar);
    font-size: 11px;
    color: var(--ink-muted);
  }

  :global(.cp-hint) {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  @media (max-width: 767px) {
    :global(.cp-input-row) {
      padding: 4px 14px;
    }

    :global(.cp-input),
    :global(.cp-row) {
      min-height: 44px;
    }
  }
</style>
