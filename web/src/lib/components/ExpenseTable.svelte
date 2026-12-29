<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import SplitPopover, { type SplitDraft } from './SplitPopover.svelte';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
  } from '../currency';
  import { getInitials } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type {
    DefaultSplitType,
    Expense,
    ExpenseSplitInput,
    GroupMember,
    SplitType,
    UpdateExpensePayload,
  } from '../types';

  const MAX_AMOUNT_MINOR = 1_000_000_000_000_000;
  const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
  const inlineAmountErrorId = `et-amt-err-${Math.random().toString(36).slice(2, 8)}`;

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

  interface MemberAvatarTheme {
    bg: string;
    ink: string;
    ring: string;
    dot: string;
  }

  const MEMBER_AVATAR_PALETTE: MemberAvatarTheme[] = [
    { bg: '#eff6ff', ink: '#1d4ed8', ring: '#bfdbfe', dot: '#2563eb' },
    { bg: '#ecfdf5', ink: '#047857', ring: '#a7f3d0', dot: '#059669' },
    { bg: '#f5f3ff', ink: '#6d28d9', ring: '#ddd6fe', dot: '#7c3aed' },
    { bg: '#fffbeb', ink: '#b45309', ring: '#fde68a', dot: '#d97706' },
    { bg: '#ecfeff', ink: '#0e7490', ring: '#a5f3fc', dot: '#0891b2' },
    { bg: '#fdf2f8', ink: '#be185d', ring: '#fbcfe8', dot: '#db2777' },
    { bg: '#eef2ff', ink: '#4338ca', ring: '#c7d2fe', dot: '#4f46e5' },
    { bg: '#f0fdfa', ink: '#0f766e', ring: '#99f6e4', dot: '#0d9488' },
  ];

  const FALLBACK_AVATAR_THEME: MemberAvatarTheme = {
    bg: '#f3f4f6',
    ink: '#4b5563',
    ring: '#d1d5db',
    dot: '#9ca3af',
  };

  function getMemberAvatarTheme(memberId: string | undefined | null): MemberAvatarTheme {
    if (!memberId) return FALLBACK_AVATAR_THEME;
    let hash = 0;
    for (let i = 0; i < memberId.length; i++) {
      hash = (hash * 31 + memberId.charCodeAt(i)) | 0;
    }
    return MEMBER_AVATAR_PALETTE[Math.abs(hash) % MEMBER_AVATAR_PALETTE.length];
  }

  interface SplitParticipantAvatar {
    id: string;
    name: string;
    initials: string;
    unclaimed: boolean;
    theme: MemberAvatarTheme;
  }

  interface SplitHoverParticipant {
    id: string;
    name: string;
    initials: string;
    isYou: boolean;
    isPayer: boolean;
    unclaimed: boolean;
    theme: MemberAvatarTheme;
    shareMinor: number;
    pctLabel: string | null;
    isSettled: boolean;
  }

  type InlineField = 'title' | 'date' | 'split' | 'amount';

  interface PopoverSelectHandle {
    openMenu: () => Promise<void>;
    closeMenu: (returnFocus?: boolean) => void;
  }

  interface PendingAmountPatch {
    expenseId: string;
    patch: UpdateExpensePayload;
    totalMinor: number;
    currency: string;
  }

  interface Props {
    expenses: Expense[];
    members: GroupMember[];
    currentMemberId: string | null;
    availableCurrencies?: string[];
    defaultCurrency?: string;
    focusedIndex?: number;
    hotkeysActive?: boolean;
    selectedIds?: string[];
    inspectedExpenseId?: string | null;
    loading?: boolean;
    emptyHint?: string;
    onRowClick: (expense: Expense, index: number) => void;
    onToggleSelect: (id: string, shiftKey: boolean) => void;
    onToggleSelectAll: () => void;
    onInlineUpdate: (
      id: string,
      patch: UpdateExpensePayload,
    ) => boolean | void | Promise<boolean | void>;
    onQuickSettleSplit: (expense: Expense, memberId: string) => void;
  }

  let {
    expenses,
    members,
    currentMemberId,
    availableCurrencies = [],
    defaultCurrency = 'USD',
    focusedIndex = -1,
    hotkeysActive = true,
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

  // Hovered row state (takes priority over keyboard focus while pointer actively hovers a row)
  let hoveredExpenseId = $state<string | null>(null);

  // Instant split participant hover card state
  let splitHoverExpenseId = $state<string | null>(null);
  let splitHoverAnchorEl = $state<HTMLButtonElement | null>(null);
  let splitHoverCardEl = $state<HTMLDivElement | null>(null);
  let splitHoverStyle = $state('');
  let splitHoverPlacedAbove = $state(false);
  let splitHoverTimer: ReturnType<typeof setTimeout> | null = null;

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function hideSplitHoverCard(): void {
    if (splitHoverTimer) {
      clearTimeout(splitHoverTimer);
      splitHoverTimer = null;
    }
    splitHoverExpenseId = null;
    splitHoverAnchorEl = null;
  }

  function updateSplitHoverPosition(anchor: HTMLButtonElement | null = splitHoverAnchorEl): void {
    if (!anchor || !anchor.isConnected) return;
    const rect = anchor.getBoundingClientRect();
    const margin = 10;
    const gap = 6;
    const cardWidth = splitHoverCardEl?.offsetWidth ?? 260;
    const cardHeight = splitHoverCardEl?.offsetHeight ?? 180;

    const spaceBelow = window.innerHeight - rect.bottom - margin - gap;
    const spaceAbove = rect.top - margin - gap;
    const shouldFlip = spaceBelow < cardHeight && spaceAbove > spaceBelow;
    splitHoverPlacedAbove = shouldFlip;

    const availableHeight = Math.max(120, shouldFlip ? spaceAbove : spaceBelow);
    let left = rect.left;
    left = Math.max(margin, Math.min(left, window.innerWidth - cardWidth - margin));

    if (shouldFlip) {
      const bottom = window.innerHeight - rect.top + gap;
      splitHoverStyle = `left:${Math.round(left)}px;bottom:${Math.round(bottom)}px;max-height:${Math.round(availableHeight)}px;`;
    } else {
      const top = rect.bottom + gap;
      splitHoverStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;max-height:${Math.round(availableHeight)}px;`;
    }
  }

  function scheduleSplitHoverCard(expenseId: string, anchorEl: HTMLButtonElement): void {
    if (!hotkeysActive || editingCell !== null || openPayerExpenseId !== null) {
      hideSplitHoverCard();
      return;
    }
    if (splitHoverExpenseId === expenseId && splitHoverAnchorEl === anchorEl) return;
    if (splitHoverTimer) {
      clearTimeout(splitHoverTimer);
      splitHoverTimer = null;
    }
    const delay = splitHoverExpenseId ? 40 : 120;
    splitHoverTimer = setTimeout(() => {
      splitHoverTimer = null;
      if (
        !hotkeysActive ||
        editingCell !== null ||
        openPayerExpenseId !== null ||
        !anchorEl.isConnected
      ) {
        return;
      }
      splitHoverAnchorEl = anchorEl;
      updateSplitHoverPosition(anchorEl);
      splitHoverExpenseId = expenseId;
      tick().then(() => updateSplitHoverPosition(anchorEl));
    }, delay);
  }

  // Active inline editor state
  let editingCell = $state<{ expenseId: string; field: InlineField } | null>(null);
  let activeSplitAnchorEl = $state<HTMLButtonElement | null>(null);
  let openPayerExpenseId = $state<string | null>(null);
  let pendingAmountPatch = $state<PendingAmountPatch | null>(null);
  let editTitleValue = $state('');
  let editDateValue = $state('');
  let editAmountValue = $state('');
  let editCurrencyValue = $state('USD');
  let editSaving = $state(false);
  let editCommitted = false;

  let editAmountError = $derived(
    editingCell?.field === 'amount'
      ? getAmountValidationError(editAmountValue, editCurrencyValue)
      : null,
  );

  // Input / container refs for inline editors
  let titleInputEl = $state<HTMLInputElement | null>(null);
  let dateInputEl = $state<HTMLInputElement | null>(null);
  let amountInputEl = $state<HTMLInputElement | null>(null);
  let amountEditorEl = $state<HTMLDivElement | null>(null);

  // Non-reactive registries for per-row popovers & anchor elements
  const payerRefs: Record<string, PopoverSelectHandle | null> = {};
  const splitPillEls: Record<string, HTMLButtonElement | null> = {};

  function resolveSplitPillEl(expenseId: string): HTMLButtonElement | null {
    return (
      splitPillEls[expenseId] ??
      containerEl?.querySelector<HTMLButtonElement>(
        `[data-split-pill-id="${CSS.escape(expenseId)}"]`,
      ) ??
      null
    );
  }

  let selectedSet = $derived(new Set(selectedIds));
  let allSelected = $derived(
    expenses.length > 0 && expenses.every((e) => selectedSet.has(e.id)),
  );
  let someSelected = $derived(selectedIds.length > 0 && !allSelected);

  $effect(() => {
    if (headerCheckEl) {
      headerCheckEl.indeterminate = someSelected;
    }
  });

  // Clear hovered row when keyboard focus moves so ↑/↓ navigation immediately wins over a stationary mouse
  let lastFocusedIndex = -1;
  $effect(() => {
    const idx = focusedIndex;
    if (idx !== lastFocusedIndex) {
      lastFocusedIndex = idx;
      if (idx >= 0) {
        hoveredExpenseId = null;
        hideSplitHoverCard();
      }
    }
    if (idx < 0 || !containerEl) return;
    tick().then(() => {
      const row = containerEl?.querySelector<HTMLElement>(`[data-row-index="${idx}"]`);
      row?.scrollIntoView({ block: 'nearest' });
    });
  });

  // Cancel active inline edit if its expense disappears
  $effect(() => {
    if (!editingCell) return;
    const exists = expenses.some((e) => e.id === editingCell?.expenseId);
    if (!exists) {
      editingCell = null;
      activeSplitAnchorEl = null;
      pendingAmountPatch = null;
      editSaving = false;
      editCommitted = false;
    }
  });

  // Immediately hide split hover card when hotkeys deactivate or any inline editor / payer dropdown opens
  $effect(() => {
    if (!hotkeysActive || editingCell !== null || openPayerExpenseId !== null) {
      hideSplitHoverCard();
    }
  });

  // Reposition on mount and dismiss immediately on scroll/resize while hover card is open
  $effect(() => {
    if (!splitHoverExpenseId) return;
    tick().then(() => updateSplitHoverPosition());

    const handleDismiss = () => hideSplitHoverCard();
    window.addEventListener('scroll', handleDismiss, { capture: true, passive: true });
    window.addEventListener('resize', handleDismiss, { passive: true });
    return () => {
      window.removeEventListener('scroll', handleDismiss, true);
      window.removeEventListener('resize', handleDismiss);
    };
  });

  // Clean up any pending hover-intent timer on unmount
  $effect(() => {
    return () => {
      if (splitHoverTimer) {
        clearTimeout(splitHoverTimer);
        splitHoverTimer = null;
      }
    };
  });

  // Capture-phase Escape & outside-click guards for inline text/date/amount editors
  $effect(() => {
    const cell = editingCell;
    if (!cell || cell.field === 'split') return;

    const handleEscapeCapture = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      // Let an open PopoverSelect (e.g. inline currency picker) close first
      if (document.querySelector('.ps-menu')) return;
      e.preventDefault();
      e.stopPropagation();
      cancelEdit();
    };

    const handlePointerDown = (e: PointerEvent) => {
      if (cell.field !== 'amount') return;
      const target = e.target as Node | null;
      if (!target) return;
      if (amountEditorEl?.contains(target)) return;
      if ((target as Element).closest?.('.ps-menu')) return;
      const exp = expenses.find((ex) => ex.id === cell.expenseId);
      if (exp) {
        void commitAmountEdit(exp, { fromBlur: true });
      } else {
        cancelEdit();
      }
    };

    window.addEventListener('keydown', handleEscapeCapture, true);
    window.addEventListener('pointerdown', handlePointerDown, true);
    return () => {
      window.removeEventListener('keydown', handleEscapeCapture, true);
      window.removeEventListener('pointerdown', handlePointerDown, true);
    };
  });

  let memberMap = $derived.by(() => {
    const map = new Map<string, GroupMember>();
    for (const m of members) map.set(m.id, m);
    return map;
  });

  let memberOrder = $derived.by(() => {
    const map = new Map<string, number>();
    members.forEach((m, i) => map.set(m.id, i));
    return map;
  });

  let payerOptions = $derived<PopoverSelectOption[]>(
    members.map((m) => ({
      value: m.id,
      label: m.id === currentMemberId ? `${m.display_name} (you)` : m.display_name,
      sublabel: m.user_id ? undefined : 'Unclaimed seat',
      badge: getInitials(m.display_name),
      dotColor: getMemberAvatarTheme(m.id).dot,
    })),
  );

  let baseAllowedCurrencies = $derived.by(() => {
    const raw =
      availableCurrencies && availableCurrencies.length > 0
        ? availableCurrencies
        : [defaultCurrency || 'USD'];
    const unique = Array.from(
      new Set(raw.map((c) => c.trim().toUpperCase()).filter(Boolean)),
    );
    return unique.length > 0 ? unique : ['USD'];
  });

  function getCurrencyOptionsForExpense(expense: Expense): PopoverSelectOption[] {
    const codes = Array.from(
      new Set([...baseAllowedCurrencies, expense.settle_currency.toUpperCase()]),
    );
    return codes.map((code) => {
      const info = getCurrencyInfo(code);
      return {
        value: info.code,
        label: info.code,
        sublabel: info.name,
        badge: info.symbol.trim(),
      };
    });
  }

  function memberName(memberId: string): string {
    const m = memberMap.get(memberId);
    if (!m) return 'Unknown';
    return m.id === currentMemberId ? 'You' : m.display_name;
  }

  function formatShortDate(dateStr: string): string {
    if (!dateStr) return '';
    const parts = dateStr.slice(0, 10).split('-').map(Number);
    if (parts.length !== 3 || parts.some(Number.isNaN)) return dateStr;
    const d = new Date(parts[0], parts[1] - 1, parts[2]);
    return d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  }

  function splitLabel(expense: Expense): string {
    if (expense.split_type === 'itemized') {
      const n = expense.item_count ?? 0;
      return n > 0 ? `Itemized · ${n}` : 'Itemized';
    }
    const count = expense.splits?.length ?? 0;
    return `${splitModeBadge(expense.split_type)} · ${count}`;
  }

  function splitModeBadge(splitType: SplitType): string {
    if (splitType === 'equal') return '=';
    if (splitType === 'exact') return '#';
    if (splitType === 'itemized') return 'Itemized';
    return '%';
  }

  function formatBps(bps: number): string {
    const val = bps / 100;
    if (Number.isInteger(val)) return `${val}%`;
    return `${val.toFixed(2).replace(/0+$/, '').replace(/\.$/, '')}%`;
  }

  function splitModeName(splitType: SplitType): string {
    if (splitType === 'equal') return 'Equal split';
    if (splitType === 'exact') return 'Exact split';
    if (splitType === 'itemized') return 'Itemized split';
    return 'Percentage split';
  }

  function getSplitParticipants(expense: Expense): SplitParticipantAvatar[] {
    const seen = new Set<string>();
    const list: SplitParticipantAvatar[] = [];
    for (const split of expense.splits ?? []) {
      if (seen.has(split.member_id)) continue;
      seen.add(split.member_id);
      const m = memberMap.get(split.member_id);
      const name = m ? m.display_name : 'Unknown';
      list.push({
        id: split.member_id,
        name,
        initials: m ? getInitials(m.display_name) : '?',
        unclaimed: m ? !m.user_id : true,
        theme: m ? getMemberAvatarTheme(m.id) : FALLBACK_AVATAR_THEME,
      });
    }
    list.sort((a, b) => {
      const ia = memberOrder.get(a.id) ?? Number.MAX_SAFE_INTEGER;
      const ib = memberOrder.get(b.id) ?? Number.MAX_SAFE_INTEGER;
      return ia - ib;
    });
    return list;
  }

  function formatPayerTooltip(
    payer: GroupMember | undefined,
    hasSettledSplits: boolean,
  ): string {
    const label = !payer
      ? 'Unknown'
      : payer.id === currentMemberId
        ? `${payer.display_name} (you)`
        : !payer.user_id
          ? `${payer.display_name} (unclaimed)`
          : payer.display_name;
    if (hasSettledSplits) {
      return `Paid by ${label} — locked while expense has active settlements`;
    }
    return `Paid by ${label} — click or press P to change`;
  }

  function formatSplitSummary(
    expense: Expense,
    participants: SplitParticipantAvatar[],
    hasBackfillDot: boolean,
  ): string {
    if (expense.split_type === 'itemized') {
      const itemCount = expense.item_count ?? 0;
      const itemsText =
        itemCount > 0 ? `${itemCount} ${itemCount === 1 ? 'item' : 'items'}` : 'itemized';
      if (isPendingItemized(expense)) {
        return `Itemized (${itemsText}) · ${pendingItemizedLabel(expense)}`;
      }
      const count = participants.length;
      const names = participants.map((p) => p.name).join(', ');
      const memberUnit = count === 1 ? 'member' : 'members';
      return `Itemized (${itemsText}) across ${count} ${memberUnit}${names ? ` (${names})` : ''}`;
    }
    const count = participants.length;
    const names = participants.map((p) => p.name).join(', ');
    const memberUnit = count === 1 ? 'member' : 'members';
    const base = `${splitModeName(expense.split_type)} across ${count} ${memberUnit}${names ? ` (${names})` : ''}`;
    return hasBackfillDot ? `${base} · All-group backfill enabled` : base;
  }

  function expenseHasSettledSplits(expense: Expense): boolean {
    return (expense.splits ?? []).some((s) => s.settled_minor > 0);
  }

  function isPendingItemized(expense: Expense): boolean {
    return expense.split_type === 'itemized' && expense.allocation_status === 'pending';
  }

  function pendingItemizedLabel(expense: Expense): string {
    const unalloc = expense.unallocated_item_count ?? 0;
    if (unalloc > 0) {
      return `${unalloc} ${unalloc === 1 ? 'item' : 'items'} unclaimed`;
    }
    return 'Ready to finalize';
  }

  function pendingItemizedShortLabel(expense: Expense): string {
    const unalloc = expense.unallocated_item_count ?? 0;
    if (unalloc > 0) {
      return `${unalloc} unclaimed`;
    }
    return 'Ready';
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
    kind: 'owed' | 'owe' | 'settled' | 'pending' | 'none';
    minor: number;
    canQuickSettle: boolean;
  }

  function getYourShare(expense: Expense): YourShareInfo {
    if (isPendingItemized(expense)) {
      return { kind: 'pending', minor: 0, canQuickSettle: false };
    }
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

  function getQuickSettleMemberId(expense: Expense): string | null {
    if (isPendingItemized(expense)) return null;
    const splits = expense.splits ?? [];
    if (currentMemberId && expense.paid_by_member_id !== currentMemberId) {
      const mySplit = splits.find((s) => s.member_id === currentMemberId);
      if (mySplit && mySplit.share_minor - mySplit.settled_minor > 0) {
        return currentMemberId;
      }
    }
    const debtor = splits.find(
      (s) =>
        s.member_id !== expense.paid_by_member_id &&
        s.share_minor - s.settled_minor > 0,
    );
    return debtor?.member_id ?? null;
  }

  // Single source of truth for the active hotkey target row (hovered takes priority over focused)
  let activeHotkeyExpenseId = $derived.by<string | null>(() => {
    if (!hotkeysActive || editingCell !== null || openPayerExpenseId !== null) {
      return null;
    }
    if (hoveredExpenseId && expenses.some((e) => e.id === hoveredExpenseId)) {
      return hoveredExpenseId;
    }
    if (focusedIndex >= 0 && focusedIndex < expenses.length) {
      return expenses[focusedIndex].id;
    }
    return null;
  });

  // Inline edit lifecycle helpers
  function cancelEdit(): void {
    editCommitted = true;
    editingCell = null;
    activeSplitAnchorEl = null;
    pendingAmountPatch = null;
    editSaving = false;
  }

  async function startTitleEdit(expense: Expense): Promise<void> {
    if (loading || editSaving) return;
    hideSplitHoverCard();
    editCommitted = false;
    activeSplitAnchorEl = null;
    pendingAmountPatch = null;
    editTitleValue = expense.title;
    editingCell = { expenseId: expense.id, field: 'title' };
    await tick();
    titleInputEl?.focus({ preventScroll: true });
    titleInputEl?.select();
  }

  async function commitTitleEdit(
    expense: Expense,
    options?: { fromBlur?: boolean },
  ): Promise<void> {
    if (editCommitted || editSaving || loading) {
      if (loading && options?.fromBlur) cancelEdit();
      return;
    }
    const nextTitle = editTitleValue.trim();
    if (!nextTitle) {
      if (options?.fromBlur) {
        cancelEdit();
      } else {
        toast.error('Expense title cannot be empty');
        titleInputEl?.focus({ preventScroll: true });
      }
      return;
    }
    if (nextTitle === expense.title) {
      cancelEdit();
      return;
    }

    editCommitted = true;
    editSaving = true;
    let rejected = false;
    try {
      const res = await onInlineUpdate(expense.id, { title: nextTitle });
      if (res === false) {
        rejected = true;
      } else {
        editingCell = null;
      }
    } finally {
      editSaving = false;
    }

    if (
      rejected &&
      editingCell?.expenseId === expense.id &&
      editingCell?.field === 'title'
    ) {
      editCommitted = false;
      await tick();
      titleInputEl?.focus({ preventScroll: true });
      titleInputEl?.select();
    }
  }

  async function startDateEdit(expense: Expense): Promise<void> {
    if (loading || editSaving) return;
    hideSplitHoverCard();
    editCommitted = false;
    activeSplitAnchorEl = null;
    pendingAmountPatch = null;
    editDateValue = expense.expense_date ? expense.expense_date.slice(0, 10) : '';
    editingCell = { expenseId: expense.id, field: 'date' };
    await tick();
    dateInputEl?.focus({ preventScroll: true });
  }

  async function commitDateEdit(
    expense: Expense,
    options?: { fromBlur?: boolean },
  ): Promise<void> {
    if (editCommitted || editSaving || loading) {
      if (loading && options?.fromBlur) cancelEdit();
      return;
    }
    const nextDate = editDateValue.trim();
    const origDate = expense.expense_date ? expense.expense_date.slice(0, 10) : '';
    if (!DATE_RE.test(nextDate)) {
      if (options?.fromBlur) {
        cancelEdit();
      } else {
        toast.error('Date must be formatted as YYYY-MM-DD');
        dateInputEl?.focus({ preventScroll: true });
      }
      return;
    }
    if (nextDate === origDate) {
      cancelEdit();
      return;
    }

    editCommitted = true;
    editSaving = true;
    let rejected = false;
    try {
      const res = await onInlineUpdate(expense.id, { expense_date: nextDate });
      if (res === false) {
        rejected = true;
      } else {
        editingCell = null;
      }
    } finally {
      editSaving = false;
    }

    if (
      rejected &&
      editingCell?.expenseId === expense.id &&
      editingCell?.field === 'date'
    ) {
      editCommitted = false;
      await tick();
      dateInputEl?.focus({ preventScroll: true });
    }
  }

  function startSplitEdit(expense: Expense): void {
    if (loading || editSaving) return;
    hideSplitHoverCard();
    if (expense.split_type === 'itemized') {
      const idx = expenses.findIndex((e) => e.id === expense.id);
      onRowClick(expense, idx >= 0 ? idx : 0);
      return;
    }
    if (editingCell?.expenseId === expense.id && editingCell.field === 'split') {
      cancelEdit();
      return;
    }
    editCommitted = false;
    pendingAmountPatch = null;
    activeSplitAnchorEl = resolveSplitPillEl(expense.id);
    editingCell = { expenseId: expense.id, field: 'split' };
  }

  function splitsSignature(
    list: Array<{
      member_id: string;
      share_minor?: number;
      input_value_minor?: number | null;
    }>,
  ): string {
    return [...list]
      .sort((a, b) => (a.member_id < b.member_id ? -1 : a.member_id > b.member_id ? 1 : 0))
      .map((s) => `${s.member_id}:${s.share_minor ?? ''}:${s.input_value_minor ?? ''}`)
      .join('|');
  }

  async function commitSplitEdit(expense: Expense, draft: SplitDraft): Promise<void> {
    if (editSaving || loading || !draft.isValid || draft.splits.length === 0) return;

    const pending =
      pendingAmountPatch?.expenseId === expense.id ? pendingAmountPatch : null;

    const unchanged =
      !pending &&
      draft.split_type === expense.split_type &&
      draft.split_scope === expense.split_scope &&
      splitsSignature(draft.splits) === splitsSignature(expense.splits ?? []);

    if (unchanged) {
      cancelEdit();
      return;
    }

    editSaving = true;
    try {
      const mergedPatch: UpdateExpensePayload = {
        ...(pending ? pending.patch : {}),
        split_type: draft.split_type,
        split_scope: draft.split_scope,
        splits: draft.splits,
      };
      const res = await onInlineUpdate(expense.id, mergedPatch);
      if (res !== false) {
        editingCell = null;
        activeSplitAnchorEl = null;
        pendingAmountPatch = null;
      }
    } finally {
      editSaving = false;
    }
  }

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

  async function startAmountEdit(expense: Expense): Promise<void> {
    if (loading || editSaving) return;
    hideSplitHoverCard();
    if (expense.split_type === 'itemized') {
      const idx = expenses.findIndex((e) => e.id === expense.id);
      onRowClick(expense, idx >= 0 ? idx : 0);
      return;
    }
    editCommitted = false;
    activeSplitAnchorEl = null;
    pendingAmountPatch = null;
    editCurrencyValue = expense.settle_currency;
    editAmountValue = minorToInputString(
      expense.settle_amount_minor,
      expense.settle_currency,
    );
    editingCell = { expenseId: expense.id, field: 'amount' };
    await tick();
    amountInputEl?.focus({ preventScroll: true });
    amountInputEl?.select();
  }

  async function commitAmountEdit(
    expense: Expense,
    options?: { fromBlur?: boolean },
  ): Promise<void> {
    if (editCommitted || editSaving || loading) {
      if (loading && options?.fromBlur) cancelEdit();
      return;
    }

    const raw = editAmountValue.trim();
    const targetCurrency = editCurrencyValue;
    const hasFxDiff = expense.paid_currency !== expense.settle_currency;

    if (!raw) {
      if (options?.fromBlur) {
        cancelEdit();
      } else {
        toast.error('Enter an amount greater than 0');
        amountInputEl?.focus({ preventScroll: true });
      }
      return;
    }

    const validationMsg = getAmountValidationError(raw, targetCurrency);
    const parsedMinor = parseToMinor(raw, targetCurrency);
    if (
      validationMsg ||
      parsedMinor === null ||
      parsedMinor <= 0 ||
      parsedMinor > MAX_AMOUNT_MINOR
    ) {
      const info = getCurrencyInfo(targetCurrency);
      const errMsg =
        validationMsg ??
        (info.decimals === 0
          ? `Enter a valid whole-number ${info.code} amount`
          : `Enter a valid ${info.code} amount`);
      if (options?.fromBlur) {
        cancelEdit();
      } else {
        toast.error(errMsg);
        amountInputEl?.focus({ preventScroll: true });
        amountInputEl?.select();
      }
      return;
    }

    const amountChanged = parsedMinor !== expense.settle_amount_minor;
    const currencyChanged = !hasFxDiff && targetCurrency !== expense.settle_currency;

    if (!amountChanged && !currencyChanged) {
      cancelEdit();
      return;
    }

    const patch: UpdateExpensePayload = {};
    if (hasFxDiff) {
      patch.settle_amount_minor = parsedMinor;
      patch.fx_source = 'manual';
      const fxMicros = computeFxRateMicros(
        expense.paid_amount_minor,
        expense.paid_currency,
        parsedMinor,
        expense.settle_currency,
      );
      if (fxMicros !== null) {
        patch.fx_rate_micros = fxMicros;
      }
    } else {
      if (currencyChanged) {
        patch.paid_currency = targetCurrency;
        patch.settle_currency = targetCurrency;
      }
      if (amountChanged) {
        patch.paid_amount_minor = parsedMinor;
        patch.settle_amount_minor = parsedMinor;
      }
    }

    // Exact-split handoff: adjust exact shares before committing one atomic PATCH
    if (expense.split_type === 'exact' && amountChanged) {
      editCommitted = true;
      pendingAmountPatch = {
        expenseId: expense.id,
        patch,
        totalMinor: parsedMinor,
        currency: targetCurrency,
      };
      scrollExpenseRowIntoView(expense.id);
      activeSplitAnchorEl = resolveSplitPillEl(expense.id);
      editingCell = { expenseId: expense.id, field: 'split' };
      toast.info(
        `Adjust exact shares to match ${formatMinor(parsedMinor, targetCurrency)}`,
      );
      return;
    }

    editCommitted = true;
    editSaving = true;
    let rejected = false;
    try {
      const res = await onInlineUpdate(expense.id, patch);
      if (res === false) {
        rejected = true;
      } else {
        editingCell = null;
      }
    } finally {
      editSaving = false;
    }

    if (
      rejected &&
      editingCell?.expenseId === expense.id &&
      editingCell?.field === 'amount'
    ) {
      editCommitted = false;
      await tick();
      amountInputEl?.focus({ preventScroll: true });
      amountInputEl?.select();
    }
  }

  function handleAmountEditorFocusOut(e: FocusEvent, expense: Expense): void {
    const next = e.relatedTarget as Node | null;
    if (next && amountEditorEl?.contains(next)) return;
    if (next && (next as Element).closest?.('.ps-menu')) return;
    if (document.querySelector('.ps-menu')) return;
    void commitAmountEdit(expense, { fromBlur: true });
  }

  function scrollExpenseRowIntoView(expenseId: string): void {
    if (!containerEl) return;
    const idx = expenses.findIndex((e) => e.id === expenseId);
    if (idx < 0) return;
    const row = containerEl.querySelector<HTMLElement>(`[data-row-index="${idx}"]`);
    row?.scrollIntoView({ block: 'nearest' });
  }

  // Exported imperative hooks for strictly row-scoped hotkeys (E/D/P/T/A/S)
  export function getActiveTargetExpense(): Expense | null {
    const targetId = activeHotkeyExpenseId;
    if (!targetId) return null;
    return expenses.find((e) => e.id === targetId) ?? null;
  }

  export function isEditingInline(): boolean {
    return editingCell !== null;
  }

  export function triggerRowHotkey(key: 'e' | 'd' | 'p' | 't' | 'a'): boolean {
    const target = getActiveTargetExpense();
    if (!target || loading || editSaving) return false;

    hideSplitHoverCard();
    scrollExpenseRowIntoView(target.id);

    if (key === 'e') {
      void startTitleEdit(target);
      return true;
    }
    if (key === 'd') {
      void startDateEdit(target);
      return true;
    }
    if (key === 'p') {
      if (expenseHasSettledSplits(target)) {
        toast.info(
          'Cannot change payer while expense has active settlements — void them in the inspector first',
        );
        return true;
      }
      const handle = payerRefs[target.id];
      if (handle) {
        void handle.openMenu();
        return true;
      }
      return false;
    }
    if (key === 't') {
      startSplitEdit(target);
      return true;
    }
    if (key === 'a') {
      void startAmountEdit(target);
      return true;
    }
    return false;
  }

  function handleCheckboxClick(e: MouseEvent, expenseId: string): void {
    e.stopPropagation();
    onToggleSelect(expenseId, e.shiftKey);
  }

  let expenseRows = $derived.by(() =>
    expenses.map((expense, idx) => {
      const isItemized = expense.split_type === 'itemized';
      const pendingItemized = isPendingItemized(expense);
      const hasSettledSplits = expenseHasSettledSplits(expense);
      const hasFxDiff = expense.paid_currency !== expense.settle_currency;
      const isEditingRow = editingCell?.expenseId === expense.id;
      const isEditingAmount = isEditingRow && editingCell?.field === 'amount';
      const hasBackfillDot =
        expense.split_type === 'equal' && expense.split_scope === 'all_group';
      const payerMember = memberMap.get(expense.paid_by_member_id);
      const payerUnclaimed = payerMember ? !payerMember.user_id : true;
      const payerTheme = payerMember
        ? getMemberAvatarTheme(payerMember.id)
        : FALLBACK_AVATAR_THEME;
      const payerTooltip = formatPayerTooltip(payerMember, hasSettledSplits);
      const splitParticipants = getSplitParticipants(expense);
      const splitSummary = formatSplitSummary(expense, splitParticipants, hasBackfillDot);
      return {
        expense,
        idx,
        isSelected: selectedSet.has(expense.id),
        isFocused: idx === focusedIndex,
        isInspected: expense.id === inspectedExpenseId,
        isItemized,
        pendingItemized,
        isEditingTitle: isEditingRow && editingCell?.field === 'title',
        isEditingDate: isEditingRow && editingCell?.field === 'date',
        isEditingSplit: isEditingRow && editingCell?.field === 'split',
        isEditingAmount,
        currencyOptions: isEditingAmount ? getCurrencyOptionsForExpense(expense) : [],
        hasSettledSplits,
        hasBackfillDot,
        payerUnclaimed,
        payerTheme,
        payerTooltip,
        splitModeBadge: splitModeBadge(expense.split_type),
        visibleParticipants: splitParticipants.slice(0, 3),
        overflowParticipants: Math.max(0, splitParticipants.length - 3),
        splitSummary,
        splitTooltip: isItemized
          ? `${splitSummary} — click to open itemized receipt`
          : `${splitSummary} — click or press T to edit`,
        splitAriaLabel: isItemized
          ? `Inspect itemized split for ${expense.title}: ${splitSummary}`
          : `Edit split for ${expense.title}: ${splitSummary}`,
        progress: getSettlementProgress(expense),
        share: getYourShare(expense),
        quickSettleMemberId: getQuickSettleMemberId(expense),
        hasFxDiff,
      };
    }),
  );

  // Anchored SplitPopover context for whichever row is currently editing split
  let editingSplitExpense = $derived.by<Expense | null>(() => {
    if (editingCell?.field !== 'split') return null;
    const found = expenses.find((e) => e.id === editingCell?.expenseId) ?? null;
    return found && found.split_type !== 'itemized' ? found : null;
  });

  let editingSplitType = $derived<DefaultSplitType>(
    editingSplitExpense?.split_type === 'exact' ||
      editingSplitExpense?.split_type === 'percentage'
      ? editingSplitExpense.split_type
      : 'equal',
  );

  let activePendingAmount = $derived<PendingAmountPatch | null>(
    editingSplitExpense && pendingAmountPatch?.expenseId === editingSplitExpense.id
      ? pendingAmountPatch
      : null,
  );

  let editingSplitInitial = $derived<ExpenseSplitInput[]>(
    (editingSplitExpense?.splits ?? []).map((s) => ({
      member_id: s.member_id,
      share_minor: s.share_minor,
      input_value_minor: s.input_value_minor ?? undefined,
    })),
  );

  let editingSplitSettledMap = $derived.by<Record<string, number>>(() => {
    const map: Record<string, number> = {};
    for (const s of editingSplitExpense?.splits ?? []) {
      if (s.settled_minor > 0) {
        map[s.member_id] = s.settled_minor;
      }
    }
    return map;
  });

  const SPLIT_HOVER_MAX_ROWS = 12;

  let splitHoverData = $derived.by(() => {
    if (
      !hotkeysActive ||
      !splitHoverExpenseId ||
      editingCell !== null ||
      openPayerExpenseId !== null
    ) {
      return null;
    }
    const expense = expenses.find((e) => e.id === splitHoverExpenseId);
    if (!expense) return null;
    if (expense.split_type === 'itemized' && (expense.splits?.length ?? 0) === 0) {
      return null;
    }

    const participants: SplitHoverParticipant[] = (expense.splits ?? []).map((sp) => {
      const m = memberMap.get(sp.member_id);
      const name = m?.display_name ?? sp.member_name ?? 'Unknown';
      const isPayer = sp.member_id === expense.paid_by_member_id;
      const isSettled = !isPayer && sp.share_minor > 0 && sp.settled_minor >= sp.share_minor;
      const pctLabel =
        expense.split_type === 'percentage' && sp.input_value_minor != null
          ? formatBps(sp.input_value_minor)
          : null;
      return {
        id: sp.member_id,
        name,
        initials: m ? getInitials(m.display_name) : '?',
        isYou: sp.member_id === currentMemberId,
        isPayer,
        unclaimed: m ? !m.user_id : true,
        theme: m ? getMemberAvatarTheme(m.id) : FALLBACK_AVATAR_THEME,
        shareMinor: sp.share_minor,
        pctLabel,
        isSettled,
      };
    });

    participants.sort((a, b) => {
      const ia = memberOrder.get(a.id) ?? Number.MAX_SAFE_INTEGER;
      const ib = memberOrder.get(b.id) ?? Number.MAX_SAFE_INTEGER;
      return ia - ib;
    });

    const count = participants.length;
    const hasBackfill = expense.split_type === 'equal' && expense.split_scope === 'all_group';
    const countLabel = count === 1 ? '1 person' : `${count} people`;

    return {
      expense,
      modeName: splitModeName(expense.split_type),
      countLabel,
      hasBackfill,
      visibleParticipants: participants.slice(0, SPLIT_HOVER_MAX_ROWS),
      hiddenCount: Math.max(0, count - SPLIT_HOVER_MAX_ROWS),
    };
  });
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
    <div
      class="et-desktop {selectedIds.length > 0 ? 'has-selection' : ''}"
      role="table"
      aria-label="Expenses"
    >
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

      <div
        class="et-tbody"
        role="rowgroup"
        onmouseleave={() => {
          hoveredExpenseId = null;
          hideSplitHoverCard();
        }}
      >
        {#each expenseRows as row (row.expense.id)}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <div
            role="row"
            tabindex="-1"
            data-row-index={row.idx}
            aria-selected={row.isSelected}
            class="et-row {row.isSelected ? 'selected' : ''} {row.isFocused ? 'focused' : ''} {row.isInspected ? 'inspected' : ''} {row.expense.id === activeHotkeyExpenseId ? 'hotkey-target' : ''}"
            onpointerenter={() => {
              hoveredExpenseId = row.expense.id;
            }}
            onpointermove={() => {
              if (hoveredExpenseId !== row.expense.id) {
                hoveredExpenseId = row.expense.id;
              }
            }}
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

            <!-- Inline Expense Title (E) + Date (D) -->
            <div class="et-col et-col-title" role="cell">
              {#if row.isEditingTitle}
                <!-- svelte-ignore a11y_click_events_have_key_events -->
                <!-- svelte-ignore a11y_no_static_element_interactions -->
                <div class="et-inline-editor et-title-editor" onclick={(e) => e.stopPropagation()}>
                  <input
                    bind:this={titleInputEl}
                    bind:value={editTitleValue}
                    type="text"
                    maxlength={200}
                    autocomplete="off"
                    class="et-inline-input et-title-input {editSaving ? 'is-saving' : ''}"
                    aria-label="Edit expense title"
                    aria-busy={editSaving ? 'true' : undefined}
                    readonly={editSaving}
                    onkeydown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        e.stopPropagation();
                        if (!editSaving) void commitTitleEdit(row.expense);
                      } else if (e.key === 'Escape') {
                        e.preventDefault();
                        e.stopPropagation();
                        cancelEdit();
                      }
                    }}
                    onblur={() => void commitTitleEdit(row.expense, { fromBlur: true })}
                  />
                </div>
              {:else}
                <button
                  type="button"
                  class="et-inline-trigger et-title-btn"
                  title="Edit title (E): {row.expense.title}"
                  aria-label="Edit title: {row.expense.title}"
                  onclick={(e) => {
                    e.stopPropagation();
                    void startTitleEdit(row.expense);
                  }}
                >
                  <span class="et-title-text">{row.expense.title}</span>
                  <kbd class="et-kbd" aria-hidden="true">E</kbd>
                </button>
              {/if}

              {#if row.isEditingDate}
                <!-- svelte-ignore a11y_click_events_have_key_events -->
                <!-- svelte-ignore a11y_no_static_element_interactions -->
                <div class="et-inline-editor et-date-editor" onclick={(e) => e.stopPropagation()}>
                  <input
                    bind:this={dateInputEl}
                    bind:value={editDateValue}
                    type="date"
                    class="et-inline-input et-date-input mono-num {editSaving ? 'is-saving' : ''}"
                    aria-label="Edit date for {row.expense.title}"
                    aria-busy={editSaving ? 'true' : undefined}
                    readonly={editSaving}
                    onkeydown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        e.stopPropagation();
                        if (!editSaving) void commitDateEdit(row.expense);
                      } else if (e.key === 'Escape') {
                        e.preventDefault();
                        e.stopPropagation();
                        cancelEdit();
                      }
                    }}
                    onblur={() => void commitDateEdit(row.expense, { fromBlur: true })}
                  />
                </div>
              {:else}
                <button
                  type="button"
                  class="et-inline-trigger et-date-btn"
                  title="Edit date (D): {row.expense.expense_date.slice(0, 10)}"
                  aria-label="Edit date: {formatShortDate(row.expense.expense_date)}"
                  onclick={(e) => {
                    e.stopPropagation();
                    void startDateEdit(row.expense);
                  }}
                >
                  <span class="et-date">{formatShortDate(row.expense.expense_date)}</span>
                  <kbd class="et-kbd" aria-hidden="true">D</kbd>
                </button>
              {/if}
            </div>

            <!-- Inline Paid By (P) Circular Avatar PopoverSelect -->
            <div class="et-col et-col-paid" role="cell">
              <!-- svelte-ignore a11y_click_events_have_key_events -->
              <!-- svelte-ignore a11y_no_static_element_interactions -->
              <span
                class="et-paid-wrap {row.payerUnclaimed ? 'is-unclaimed' : ''} {row.hasSettledSplits ? 'is-locked' : ''}"
                style="--avatar-bg:{row.payerTheme.bg};--avatar-ink:{row.payerTheme.ink};--avatar-ring:{row.payerTheme.ring};"
                title={row.payerTooltip}
                onclick={(e) => e.stopPropagation()}
              >
                <PopoverSelect
                  bind:this={payerRefs[row.expense.id]}
                  options={payerOptions}
                  value={row.expense.paid_by_member_id}
                  compact
                  placeholder="?"
                  disabled={row.hasSettledSplits || loading}
                  searchable={members.length > 6}
                  title={row.payerTooltip}
                  ariaLabel={row.payerTooltip}
                  minWidth={196}
                  class="et-payer-select"
                  onOpenChange={(isOpen) => {
                    if (isOpen) {
                      hideSplitHoverCard();
                      openPayerExpenseId = row.expense.id;
                    } else if (openPayerExpenseId === row.expense.id) {
                      openPayerExpenseId = null;
                    }
                  }}
                  onSelect={(newPayerId) => {
                    if (!loading && newPayerId !== row.expense.paid_by_member_id) {
                      void onInlineUpdate(row.expense.id, { paid_by_member_id: newPayerId });
                    }
                  }}
                />
                <kbd
                  class="et-kbd {row.hasSettledSplits ? 'et-kbd-locked' : ''}"
                  aria-hidden="true"
                >
                  P
                </kbd>
              </span>
            </div>

            <!-- Inline Split Pill (T) with Internal Backfill Dot + Mini Avatar Stack (or Itemized Label) -->
            <div class="et-col et-col-split" role="cell">
              <button
                bind:this={splitPillEls[row.expense.id]}
                data-split-pill-id={row.expense.id}
                type="button"
                class="et-split-pill {row.hasBackfillDot ? 'has-backfill' : ''} {row.isItemized ? 'is-itemized' : ''} {row.isEditingSplit ? 'active' : ''}"
                aria-haspopup={row.isItemized ? undefined : 'dialog'}
                aria-expanded={row.isItemized ? undefined : row.isEditingSplit}
                aria-label={row.splitAriaLabel}
                title={row.isItemized ? row.splitTooltip : undefined}
                onpointerenter={(e) => {
                  if (e.pointerType !== 'touch' && !row.pendingItemized) {
                    scheduleSplitHoverCard(row.expense.id, e.currentTarget);
                  }
                }}
                onpointerleave={() => hideSplitHoverCard()}
                onclick={(e) => {
                  e.stopPropagation();
                  hideSplitHoverCard();
                  startSplitEdit(row.expense);
                }}
              >
                {#if row.isItemized}
                  <span class="et-split-itemized-label mono-num">
                    {splitLabel(row.expense)}
                  </span>
                {:else}
                  {#if row.hasBackfillDot}
                    <span class="et-backfill-dot" aria-hidden="true"></span>
                  {/if}
                  <span class="et-split-mode mono-num">
                    {row.splitModeBadge}
                  </span>
                  <span class="et-mini-stack" aria-hidden="true">
                    {#each row.visibleParticipants as p (p.id)}
                      <span
                        class="et-mini-avatar {p.unclaimed ? 'unclaimed' : ''}"
                        style={!p.unclaimed
                          ? `--ma-bg:${p.theme.bg};--ma-ink:${p.theme.ink};--ma-ring:${p.theme.ring};`
                          : undefined}
                      >
                        {p.initials}
                      </span>
                    {/each}
                    {#if row.overflowParticipants > 0}
                      <span class="et-mini-avatar overflow mono-num">
                        +{row.overflowParticipants}
                      </span>
                    {/if}
                  </span>
                  <kbd class="et-kbd et-pill-kbd" aria-hidden="true">T</kbd>
                {/if}
              </button>
              {#if row.pendingItemized}
                <span class="et-progress-badge pending" title={pendingItemizedLabel(row.expense)}>
                  {pendingItemizedShortLabel(row.expense)}
                </span>
              {:else if row.progress.totalDebtors > 0}
                {#if row.progress.allSettled}
                  <span
                    class="et-progress-badge settled"
                    title="All {row.progress.totalDebtors} shares settled"
                  >
                    ✓
                  </span>
                {:else if row.progress.settledDebtors > 0}
                  <span
                    class="et-progress-badge partial mono-num"
                    title="{row.progress.settledDebtors} of {row.progress.totalDebtors} shares settled"
                  >
                    {row.progress.settledDebtors}/{row.progress.totalDebtors}
                  </span>
                {/if}
              {/if}
            </div>

            <!-- Inline Amount (A) Unified Capsule Editor -->
            <div class="et-col et-col-amount" role="cell">
              {#if row.isEditingAmount}
                <!-- svelte-ignore a11y_click_events_have_key_events -->
                <!-- svelte-ignore a11y_no_static_element_interactions -->
                <div
                  bind:this={amountEditorEl}
                  class="et-inline-editor et-amount-editor {editAmountError ? 'has-error' : ''} {editSaving ? 'is-saving' : ''}"
                  onmousedown={(e) => {
                    if (e.target !== amountInputEl) e.preventDefault();
                  }}
                  onclick={(e) => e.stopPropagation()}
                  onfocusout={(e) => handleAmountEditorFocusOut(e, row.expense)}
                >
                  {#if !row.hasFxDiff && row.currencyOptions.length > 1}
                    <span
                      class="et-cur-wrap {row.hasSettledSplits ? 'is-locked' : ''}"
                      title={row.hasSettledSplits
                        ? 'Cannot change currency — expense has active settlements'
                        : `Currency: ${editCurrencyValue} — click to change`}
                    >
                      <PopoverSelect
                        options={row.currencyOptions}
                        value={editCurrencyValue}
                        compact
                        align="right"
                        minWidth={156}
                        disabled={row.hasSettledSplits || editSaving}
                        title={row.hasSettledSplits
                          ? 'Cannot change currency — expense has active settlements'
                          : `Currency: ${editCurrencyValue} — click to change`}
                        ariaLabel={row.hasSettledSplits
                          ? `Currency locked for ${row.expense.title} due to active settlements`
                          : `Change currency for ${row.expense.title} (${editCurrencyValue})`}
                        class="et-cur-select"
                        onSelect={(val) => {
                          editCurrencyValue = val;
                          tick().then(() => amountInputEl?.focus({ preventScroll: true }));
                        }}
                      />
                    </span>
                  {:else}
                    <span
                      class="et-inline-sym mono-num"
                      title={row.hasFxDiff
                        ? `Settled in ${editCurrencyValue}`
                        : editCurrencyValue}
                    >
                      {getCurrencyInfo(editCurrencyValue).symbol.trim()}
                    </span>
                  {/if}
                  <input
                    bind:this={amountInputEl}
                    bind:value={editAmountValue}
                    type="text"
                    inputmode={getCurrencyInfo(editCurrencyValue).decimals === 0 ? 'numeric' : 'decimal'}
                    autocomplete="off"
                    class="et-amount-input mono-num {editAmountError ? 'is-invalid' : ''}"
                    aria-label="Edit amount for {row.expense.title}"
                    aria-invalid={editAmountError ? 'true' : undefined}
                    aria-describedby={editAmountError ? inlineAmountErrorId : undefined}
                    aria-busy={editSaving ? 'true' : undefined}
                    readonly={editSaving}
                    onkeydown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        e.stopPropagation();
                        if (!editSaving) void commitAmountEdit(row.expense);
                      } else if (e.key === 'Escape') {
                        e.preventDefault();
                        e.stopPropagation();
                        cancelEdit();
                      }
                    }}
                  />
                </div>
                {#if editAmountError}
                  <span id={inlineAmountErrorId} class="et-inline-err" role="alert">
                    {editAmountError}
                  </span>
                {/if}
              {:else}
                <button
                  type="button"
                  class="et-inline-trigger et-amount-btn"
                  title={row.isItemized
                    ? 'Itemized total — click to edit line items & charges in inspector'
                    : 'Edit amount (A)'}
                  aria-label={row.isItemized
                    ? `Inspect itemized total for ${row.expense.title}: ${formatMinor(row.expense.settle_amount_minor, row.expense.settle_currency)}`
                    : `Edit amount for ${row.expense.title}: ${formatMinor(row.expense.settle_amount_minor, row.expense.settle_currency)}`}
                  onclick={(e) => {
                    e.stopPropagation();
                    void startAmountEdit(row.expense);
                  }}
                >
                  <span class="et-amt-main mono-num">
                    {formatMinor(row.expense.settle_amount_minor, row.expense.settle_currency)}
                  </span>
                  {#if !row.isItemized}
                    <kbd class="et-kbd" aria-hidden="true">A</kbd>
                  {/if}
                </button>
                {#if row.hasFxDiff}
                  <span class="et-amt-fx mono-num">
                    paid {formatMinor(row.expense.paid_amount_minor, row.expense.paid_currency)} → {formatMinor(row.expense.settle_amount_minor, row.expense.settle_currency)}
                  </span>
                {/if}
              {/if}
            </div>

            <!-- Your Share + Inline Quick Settle (S) + Quiet Details Affordance -->
            <div class="et-col et-col-share" role="cell">
              <div class="et-share-cell">
                {#if row.share.kind === 'owed'}
                  <span class="et-share-val text-pos mono-num">
                    +{formatMinor(row.share.minor, row.expense.settle_currency)}
                  </span>
                  {#if row.quickSettleMemberId}
                    <button
                      type="button"
                      class="et-settle-kbd-btn"
                      title="Settle expense (S)"
                      aria-label="Settle {row.expense.title}"
                      onclick={(e) => {
                        e.stopPropagation();
                        if (row.quickSettleMemberId) {
                          onQuickSettleSplit(row.expense, row.quickSettleMemberId);
                        }
                      }}
                    >
                      S
                    </button>
                  {/if}
                {:else if row.share.kind === 'owe'}
                  <span class="et-share-val text-neg mono-num">
                    -{formatMinor(row.share.minor, row.expense.settle_currency)}
                  </span>
                  {#if row.share.canQuickSettle && currentMemberId}
                    <button
                      type="button"
                      class="et-settle-kbd-btn"
                      title="Settle expense (S)"
                      aria-label="Settle {row.expense.title}"
                      onclick={(e) => {
                        e.stopPropagation();
                        if (currentMemberId) onQuickSettleSplit(row.expense, currentMemberId);
                      }}
                    >
                      S
                    </button>
                  {/if}
                {:else if row.share.kind === 'settled'}
                  <span class="et-share-settled">Settled ✓</span>
                {:else if row.share.kind === 'pending'}
                  <span class="et-share-pending">Pending</span>
                {:else}
                  <span class="et-share-none">—</span>
                  {#if row.quickSettleMemberId}
                    <button
                      type="button"
                      class="et-settle-kbd-btn"
                      title="Settle expense (S)"
                      aria-label="Settle {row.expense.title}"
                      onclick={(e) => {
                        e.stopPropagation();
                        if (row.quickSettleMemberId) {
                          onQuickSettleSplit(row.expense, row.quickSettleMemberId);
                        }
                      }}
                    >
                      S
                    </button>
                  {/if}
                {/if}
                <button
                  type="button"
                  class="et-details-btn {row.isInspected ? 'active' : ''}"
                  title="Open expense details"
                  aria-label="Open details for {row.expense.title}"
                  onclick={(e) => {
                    e.stopPropagation();
                    onRowClick(row.expense, row.idx);
                  }}
                >
                  <Icon name="chevron-right" size={12} strokeWidth={2} />
                </button>
              </div>
            </div>
          </div>
        {/each}
      </div>
    </div>

    <!-- Portaled Split Participant & Share Breakdown Hover Card -->
    {#if splitHoverData}
      <div
        {@attach portal}
        bind:this={splitHoverCardEl}
        class="et-split-hover-card {splitHoverPlacedAbove ? 'above' : 'below'}"
        style={splitHoverStyle}
        aria-hidden="true"
      >
        <div class="et-shc-header">
          <span class="et-shc-title">
            {splitHoverData.modeName} · {splitHoverData.countLabel}
          </span>
          {#if splitHoverData.hasBackfill}
            <span class="et-shc-backfill-pill">
              <span class="et-shc-backfill-dot"></span>
              All-group backfill
            </span>
          {/if}
        </div>
        <div class="et-shc-list">
          {#each splitHoverData.visibleParticipants as p (p.id)}
            <div class="et-shc-row">
              <div class="et-shc-member">
                <span
                  class="et-shc-avatar {p.unclaimed ? 'unclaimed' : ''}"
                  style={!p.unclaimed
                    ? `--ma-bg:${p.theme.bg};--ma-ink:${p.theme.ink};--ma-ring:${p.theme.ring};`
                    : undefined}
                >
                  {p.initials}
                </span>
                <span class="et-shc-name-wrap">
                  <span class="et-shc-name">{p.name}</span>
                  {#if p.isYou}
                    <span class="et-shc-note">(you)</span>
                  {:else if p.unclaimed}
                    <span class="et-shc-note">Unclaimed</span>
                  {/if}
                </span>
              </div>
              <div class="et-shc-amount-wrap">
                {#if p.pctLabel}
                  <span class="et-shc-pct mono-num">{p.pctLabel}</span>
                {/if}
                <span class="et-shc-share mono-num">
                  {formatMinor(p.shareMinor, splitHoverData.expense.settle_currency)}
                </span>
                {#if p.isSettled}
                  <span class="et-shc-settled" aria-label="Settled">✓</span>
                {/if}
              </div>
            </div>
          {/each}
          {#if splitHoverData.hiddenCount > 0}
            <div class="et-shc-more">
              +{splitHoverData.hiddenCount} more {splitHoverData.hiddenCount === 1 ? 'person' : 'people'}
            </div>
          {/if}
        </div>
      </div>
    {/if}

    <!-- Single Anchored Inline SplitPopover -->
    {#if editingSplitExpense}
      <SplitPopover
        {members}
        totalMinor={activePendingAmount
          ? activePendingAmount.totalMinor
          : editingSplitExpense.settle_amount_minor}
        currency={activePendingAmount
          ? activePendingAmount.currency
          : editingSplitExpense.settle_currency}
        splitType={editingSplitType}
        splitScope={editingSplitExpense.split_scope}
        initialSplits={editingSplitInitial}
        resetKey={`${editingSplitExpense.id}-${editingSplitExpense.updated_at}-${activePendingAmount ? 'pending' : 'direct'}`}
        mode="anchored"
        anchorEl={activeSplitAnchorEl}
        align="left"
        saving={editSaving}
        settledByMember={editingSplitSettledMap}
        headerHint={activePendingAmount
          ? `Adjust exact shares to match ${formatMinor(activePendingAmount.totalMinor, activePendingAmount.currency)}`
          : undefined}
        ariaLabel="Edit split for {editingSplitExpense.title}"
        onConfirm={(draft) => void commitSplitEdit(editingSplitExpense, draft)}
        onCancel={cancelEdit}
      />
    {/if}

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
                <span class="et-m-split-pill" title={row.splitSummary}>
                  {#if row.hasBackfillDot}
                    <span class="et-backfill-dot" aria-hidden="true"></span>
                  {/if}
                  <span class="mono-num" aria-hidden="true">{splitLabel(row.expense)}</span>
                  <span class="sr-only">{row.splitSummary}</span>
                </span>
                {#if row.hasFxDiff}
                  <span class="et-m-sep">·</span>
                  <span class="mono-num">
                    {formatMinor(row.expense.paid_amount_minor, row.expense.paid_currency)}
                  </span>
                {/if}
                {#if row.pendingItemized}
                  <span class="et-m-sep">·</span>
                  <span class="text-warn">{pendingItemizedLabel(row.expense)}</span>
                {:else if row.progress.allSettled}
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
                {:else if row.share.kind === 'pending'}
                  <span class="et-share-pending">Pending</span>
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
    overflow-x: auto;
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
    min-width: 744px;
    padding-bottom: 76px;
  }

  .et-header-row,
  .et-row {
    display: grid;
    grid-template-columns:
      28px
      minmax(180px, 2.3fr)
      minmax(58px, 68px)
      minmax(168px, 192px)
      minmax(112px, 138px)
      minmax(130px, 156px);
    align-items: center;
    padding: 0 14px 0 10px;
    gap: 8px;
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

  /* Subtle Linear Light row hotkey micro-kbd (zero resting dead space, smooth glide & fade) */
  .et-kbd {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    max-width: 0;
    min-width: 0;
    height: 16px;
    padding: 0;
    margin-left: 0;
    font-family: var(--font-mono);
    font-size: 9.5px;
    font-weight: 500;
    line-height: 1;
    color: var(--ink-muted);
    background: var(--bg-canvas);
    border: none;
    border-radius: 3px;
    box-shadow: inset 0 0 0 1px var(--border-hairline);
    overflow: hidden;
    flex-shrink: 0;
    opacity: 0;
    transform: scale(0.88);
    transform-origin: center;
    pointer-events: none;
    user-select: none;
    transition:
      max-width 170ms cubic-bezier(0.16, 1, 0.3, 1),
      margin-left 170ms cubic-bezier(0.16, 1, 0.3, 1),
      opacity 170ms cubic-bezier(0.16, 1, 0.3, 1),
      transform 170ms cubic-bezier(0.16, 1, 0.3, 1),
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .et-row.hotkey-target .et-kbd {
    max-width: 16px;
    margin-left: 5px;
    opacity: 1;
    transform: scale(1);
  }

  .et-row.hotkey-target .et-kbd.et-pill-kbd {
    max-width: 15px;
  }

  .et-row.hotkey-target .et-kbd.et-kbd-locked {
    opacity: 0.38;
  }

  /* Inline editable triggers */
  .et-inline-trigger {
    display: inline-flex;
    align-items: center;
    gap: 0;
    max-width: 100%;
    min-width: 0;
    padding: 2px 5px;
    margin: -2px -5px;
    border-radius: var(--radius-xs);
    text-align: left;
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .et-inline-trigger:hover {
    background: var(--bg-hover);
  }

  .et-inline-trigger:hover .et-kbd {
    color: var(--ink-secondary);
    box-shadow: inset 0 0 0 1px var(--border-strong);
  }

  .et-inline-editor {
    display: inline-flex;
    align-items: center;
    min-width: 0;
  }

  .et-inline-input {
    height: 26px;
    padding: 0 7px;
    border: 1px solid var(--focus-ring);
    border-radius: var(--radius-xs);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 12.5px;
    outline: none;
    box-shadow: 0 0 0 2.5px var(--focus-ring-soft);
  }

  .et-inline-input.is-saving,
  .et-amount-editor.is-saving {
    opacity: 0.72;
  }

  /* Title + Date column */
  .et-col-title {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .et-title-btn {
    min-width: 0;
    flex: 0 1 auto;
  }

  .et-title-text {
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .et-title-editor {
    flex: 1 1 160px;
    max-width: 100%;
  }

  .et-title-input {
    width: 100%;
    font-weight: 500;
  }

  .et-date-btn {
    flex-shrink: 0;
  }

  .et-date {
    font-size: 11.5px;
    color: var(--ink-muted);
    white-space: nowrap;
  }

  .et-date-btn:hover .et-date {
    color: var(--ink-secondary);
  }

  .et-date-editor {
    flex-shrink: 0;
  }

  .et-date-input {
    width: 124px;
    font-size: 11.5px;
    padding: 0 6px;
  }

  /* Paid by column (Circular Avatar PopoverSelect Trigger, chevron permanently removed) */
  .et-col-paid {
    display: flex;
    align-items: center;
  }

  .et-paid-wrap {
    display: inline-flex;
    align-items: center;
    gap: 0;
    max-width: 100%;
    min-width: 0;
  }

  .et-paid-wrap:not(.is-locked):hover .et-kbd {
    color: var(--ink-secondary);
    box-shadow: inset 0 0 0 1px var(--border-strong);
  }

  .et-paid-wrap :global(button.ps-trigger.et-payer-select) {
    height: 28px;
    width: 28px;
    padding: 1px;
    gap: 0;
    justify-content: center;
    border-radius: var(--radius-full);
    border: 1px solid transparent;
    background: transparent;
    color: var(--ink-primary);
    min-width: 0;
    flex-shrink: 0;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .et-paid-wrap :global(button.ps-trigger.et-payer-select:hover:not(:disabled)) {
    background: var(--bg-hover);
    border-color: var(--border-hairline);
    box-shadow: 0 0 0 2px rgba(15, 23, 42, 0.04);
  }

  .et-paid-wrap :global(button.ps-trigger.et-payer-select:hover:not(:disabled) .ps-trigger-badge),
  .et-paid-wrap :global(button.ps-trigger.et-payer-select:hover:not(:disabled) .ps-placeholder) {
    box-shadow: 0 0 0 1px var(--avatar-ring, var(--border-strong));
  }

  .et-paid-wrap :global(button.ps-trigger.et-payer-select:focus-visible),
  .et-paid-wrap :global(button.ps-trigger.et-payer-select.open) {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 2.5px var(--focus-ring-soft);
    background: var(--bg-canvas);
  }

  .et-paid-wrap :global(button.ps-trigger.et-payer-select:disabled) {
    opacity: 0.9;
    cursor: not-allowed;
  }

  .et-paid-wrap :global(.ps-trigger.et-payer-select .ps-trigger-content) {
    gap: 0;
    overflow: visible;
  }

  .et-paid-wrap :global(.ps-trigger.et-payer-select .ps-dot),
  .et-paid-wrap :global(.ps-trigger.et-payer-select .ps-label),
  .et-paid-wrap :global(.ps-trigger.et-payer-select .ps-chevron) {
    display: none;
  }

  .et-paid-wrap :global(.ps-trigger.et-payer-select .ps-trigger-badge),
  .et-paid-wrap :global(.ps-trigger.et-payer-select .ps-placeholder) {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-family: var(--font-sans);
    font-size: 9.5px;
    font-weight: 600;
    letter-spacing: -0.01em;
    line-height: 1;
    background: var(--avatar-bg, var(--bg-subtle));
    color: var(--avatar-ink, var(--ink-primary));
    border: 1.5px solid var(--avatar-ring, var(--border-hairline));
    flex-shrink: 0;
    transition: border-color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  .et-paid-wrap.is-unclaimed :global(.ps-trigger.et-payer-select .ps-trigger-badge),
  .et-paid-wrap.is-unclaimed :global(.ps-trigger.et-payer-select .ps-placeholder) {
    background: var(--bg-canvas);
    border: 1.5px dashed #9ca3af;
    color: #6b7280;
  }

  /* Split column (Internal Backfill Dot + Split Mode + Mini Avatar Stack) */
  .et-col-split {
    display: flex;
    align-items: center;
    gap: 5px;
    flex-wrap: nowrap;
    overflow: hidden;
  }

  .et-split-pill {
    --pill-bg: var(--bg-subtle);
    display: inline-flex;
    align-items: center;
    gap: 0;
    height: 25px;
    padding: 0 5px 0 7px;
    border-radius: var(--radius-full);
    border: 1px solid transparent;
    background: var(--pill-bg);
    color: var(--ink-secondary);
    font-size: 11px;
    font-weight: 500;
    white-space: nowrap;
    flex-shrink: 0;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .et-split-pill.has-backfill {
    padding-left: 6px;
  }

  .et-split-pill.is-itemized {
    padding: 0 8px;
  }

  .et-split-itemized-label {
    font-size: 11px;
    font-weight: 500;
    line-height: 1;
    white-space: nowrap;
  }

  .et-split-pill:hover,
  .et-split-pill.active {
    --pill-bg: var(--bg-hover);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
  }

  .et-split-pill:hover .et-pill-kbd {
    color: var(--ink-secondary);
    box-shadow: inset 0 0 0 1px var(--border-strong);
  }

  .et-split-pill.active {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 2.5px var(--focus-ring-soft);
  }

  .et-split-mode {
    font-size: 11px;
    font-weight: 600;
    color: var(--ink-secondary);
    line-height: 1;
    margin-right: 5px;
    flex-shrink: 0;
  }

  .et-split-pill:hover .et-split-mode,
  .et-split-pill.active .et-split-mode {
    color: var(--ink-primary);
  }

  .et-mini-stack {
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
  }

  .et-mini-avatar {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 8.5px;
    font-weight: 600;
    letter-spacing: -0.02em;
    line-height: 1;
    background: var(--ma-bg, var(--bg-canvas));
    color: var(--ma-ink, var(--ink-primary));
    border: 1px solid var(--ma-ring, var(--border-hairline));
    box-shadow: 0 0 0 1.5px var(--pill-bg);
    margin-left: -2px;
    flex-shrink: 0;
    transition: box-shadow var(--dur-fast) ease;
  }

  .et-mini-avatar:first-child {
    margin-left: 0;
  }

  .et-mini-avatar.unclaimed {
    background: var(--bg-canvas);
    border: 1px dashed #9ca3af;
    color: #6b7280;
  }

  .et-mini-avatar.overflow {
    width: auto;
    min-width: 20px;
    padding: 0 4px;
    border-radius: var(--radius-full);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    font-size: 8.5px;
  }

  .et-pill-kbd {
    height: 15px;
    width: 15px;
    font-size: 9px;
  }

  .et-backfill-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--pos-ink);
    opacity: 0.88;
    margin-right: 4px;
    flex-shrink: 0;
    box-shadow: 0 0 0 1.5px var(--pos-bg);
    transition: opacity var(--dur-fast) ease;
  }

  .et-split-pill:hover .et-backfill-dot {
    opacity: 1;
  }

  .et-progress-badge {
    font-size: 10.5px;
    font-weight: 500;
    white-space: nowrap;
    flex-shrink: 0;
  }

  .et-progress-badge.settled {
    width: 18px;
    height: 18px;
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    color: var(--pos-ink);
    font-size: 10px;
    font-weight: 600;
    line-height: 1;
  }

  .et-progress-badge.partial {
    color: var(--ink-muted);
  }

  .et-progress-badge.pending {
    color: var(--warn-ink);
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    padding: 1px 6px;
    border-radius: var(--radius-full);
    overflow: hidden;
    text-overflow: ellipsis;
  }

  /* Amount column */
  .et-col-amount {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    justify-content: center;
    text-align: right;
  }

  .et-amount-btn {
    justify-content: flex-end;
  }

  .et-amt-main {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    white-space: nowrap;
  }

  .et-amt-fx {
    font-size: 10.5px;
    color: var(--ink-muted);
    white-space: nowrap;
    margin-top: 1px;
  }

  /* Unified Inline Amount Capsule Editor */
  .et-amount-editor {
    display: flex;
    align-items: center;
    height: 26px;
    width: 100%;
    max-width: 100%;
    padding: 0 5px 0 3px;
    gap: 2px;
    border: 1px solid var(--focus-ring);
    border-radius: var(--radius-xs);
    background: var(--bg-canvas);
    box-shadow: 0 0 0 2.5px var(--focus-ring-soft);
  }

  .et-amount-editor.has-error {
    border-color: var(--neg-ink);
    box-shadow: 0 0 0 2.5px rgba(225, 29, 72, 0.14);
  }

  .et-inline-err {
    margin-top: 3px;
    font-size: 10.5px;
    font-weight: 500;
    line-height: 1.25;
    color: var(--neg-ink);
    text-align: right;
  }

  .et-cur-wrap {
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
  }

  .et-amount-editor :global(button.ps-trigger.et-cur-select) {
    height: 20px;
    padding: 0 3px 0 4px;
    gap: 1px;
    border-radius: 3px;
    border: 1px solid transparent;
    background: transparent;
    color: var(--ink-muted);
    font-size: 11px;
    font-weight: 500;
  }

  .et-amount-editor :global(.ps-trigger.et-cur-select .ps-trigger-content) {
    gap: 0;
  }

  .et-amount-editor :global(.ps-trigger.et-cur-select .ps-label) {
    display: none;
  }

  .et-amount-editor :global(.ps-trigger.et-cur-select .ps-trigger-badge) {
    font-family: var(--font-mono);
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
    letter-spacing: -0.02em;
    transition: color var(--dur-fast) ease;
  }

  .et-amount-editor :global(.ps-trigger.et-cur-select .ps-chevron) {
    width: 0;
    opacity: 0;
    overflow: hidden;
    transition:
      width 110ms ease,
      opacity 110ms ease,
      color var(--dur-fast) ease;
  }

  .et-amount-editor :global(button.ps-trigger.et-cur-select:hover:not(:disabled)) {
    background: var(--bg-hover);
    border-color: var(--border-hairline);
    box-shadow: none;
  }

  .et-amount-editor :global(button.ps-trigger.et-cur-select:focus-visible),
  .et-amount-editor :global(button.ps-trigger.et-cur-select.open) {
    background: var(--bg-hover);
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 2px var(--focus-ring-soft);
  }

  .et-amount-editor :global(button.ps-trigger.et-cur-select:hover:not(:disabled) .ps-trigger-badge),
  .et-amount-editor :global(button.ps-trigger.et-cur-select:focus-visible .ps-trigger-badge),
  .et-amount-editor :global(button.ps-trigger.et-cur-select.open .ps-trigger-badge) {
    color: var(--ink-primary);
  }

  .et-amount-editor :global(button.ps-trigger.et-cur-select:hover:not(:disabled) .ps-chevron),
  .et-amount-editor :global(button.ps-trigger.et-cur-select:focus-visible .ps-chevron),
  .et-amount-editor :global(button.ps-trigger.et-cur-select.open .ps-chevron) {
    width: 11px;
    opacity: 0.85;
  }

  .et-amount-editor :global(button.ps-trigger.et-cur-select:disabled) {
    opacity: 0.72;
    cursor: not-allowed;
  }

  .et-inline-sym {
    padding-left: 4px;
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
    flex-shrink: 0;
    user-select: none;
  }

  .et-amount-input {
    flex: 1 1 0;
    min-width: 0;
    width: 0;
    height: 100%;
    border: none;
    background: transparent;
    outline: none;
    box-shadow: none;
    text-align: right;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    padding: 0 2px;
  }

  .et-amount-input.is-invalid {
    color: var(--neg-ink);
  }

  /* Your Share + Quick Settle column */
  .et-col-share {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    text-align: right;
  }

  .et-share-cell {
    display: inline-flex;
    align-items: center;
    justify-content: flex-end;
    gap: 0;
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

  .et-share-pending {
    font-size: 11px;
    font-weight: 500;
    color: var(--warn-ink);
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    padding: 1px 7px;
    border-radius: var(--radius-full);
    white-space: nowrap;
  }

  .et-share-none {
    font-size: 12px;
    color: var(--ink-muted);
  }

  /* Compact interactive [S] keycap button (1:1 visual language & glide motion with .et-kbd) */
  .et-settle-kbd-btn {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    max-width: 0;
    min-width: 0;
    height: 16px;
    padding: 0;
    margin-left: 0;
    font-family: var(--font-mono);
    font-size: 9.5px;
    font-weight: 500;
    line-height: 1;
    color: var(--ink-muted);
    background: var(--bg-canvas);
    border: none;
    border-radius: 3px;
    box-shadow: inset 0 0 0 1px var(--border-hairline);
    overflow: hidden;
    flex-shrink: 0;
    opacity: 0;
    transform: scale(0.88);
    transform-origin: center;
    pointer-events: none;
    user-select: none;
    transition:
      max-width 170ms cubic-bezier(0.16, 1, 0.3, 1),
      margin-left 170ms cubic-bezier(0.16, 1, 0.3, 1),
      opacity 170ms cubic-bezier(0.16, 1, 0.3, 1),
      transform 170ms cubic-bezier(0.16, 1, 0.3, 1),
      background var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .et-settle-kbd-btn::after {
    content: '';
    position: absolute;
    inset: -4px;
  }

  .et-row.hotkey-target .et-settle-kbd-btn,
  .et-settle-kbd-btn:focus-visible {
    max-width: 16px;
    margin-left: 5px;
    opacity: 1;
    transform: scale(1);
    overflow: visible;
    pointer-events: auto;
  }

  .et-settle-kbd-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
    box-shadow: inset 0 0 0 1px var(--border-strong);
  }

  .et-settle-kbd-btn:focus-visible {
    outline: none;
    color: var(--ink-primary);
    box-shadow:
      inset 0 0 0 1px var(--focus-ring),
      0 0 0 2px var(--focus-ring-soft);
  }

  .et-settle-kbd-btn:active {
    transform: scale(0.94);
  }

  /* Whisper-quiet hover/focus Details chevron button (0px resting layout impact) */
  .et-details-btn {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 18px;
    max-width: 0;
    min-width: 0;
    height: 18px;
    padding: 0;
    margin-left: 0;
    border-radius: var(--radius-xs);
    color: var(--ink-muted);
    background: transparent;
    overflow: hidden;
    flex-shrink: 0;
    opacity: 0;
    transform: translateX(-2px);
    pointer-events: none;
    transition:
      max-width 170ms cubic-bezier(0.16, 1, 0.3, 1),
      margin-left 170ms cubic-bezier(0.16, 1, 0.3, 1),
      opacity 170ms cubic-bezier(0.16, 1, 0.3, 1),
      transform 170ms cubic-bezier(0.16, 1, 0.3, 1),
      background var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .et-details-btn::after {
    content: '';
    position: absolute;
    inset: -4px;
  }

  .et-row:hover .et-details-btn,
  .et-row.focused .et-details-btn,
  .et-row.inspected .et-details-btn,
  .et-details-btn:focus-visible {
    max-width: 18px;
    margin-left: 4px;
    opacity: 1;
    transform: translateX(0);
    overflow: visible;
    pointer-events: auto;
  }

  .et-details-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .et-details-btn.active {
    color: var(--ink-primary);
  }

  .et-details-btn:focus-visible {
    outline: none;
    color: var(--ink-primary);
    box-shadow: 0 0 0 2px var(--focus-ring);
  }

  /* Portaled Split Participant Hover Card */
  .et-split-hover-card {
    position: fixed;
    z-index: var(--z-popover);
    pointer-events: none;
    min-width: 232px;
    max-width: 304px;
    overflow: hidden;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-popover);
    padding: 8px 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    animation: etSplitHoverIn 140ms cubic-bezier(0.16, 1, 0.3, 1);
  }

  .et-split-hover-card.below {
    transform-origin: top left;
  }

  .et-split-hover-card.above {
    transform-origin: bottom left;
    animation-name: etSplitHoverInAbove;
  }

  @keyframes etSplitHoverIn {
    from {
      opacity: 0;
      transform: translateY(-3px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  @keyframes etSplitHoverInAbove {
    from {
      opacity: 0;
      transform: translateY(3px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  .et-shc-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    flex-shrink: 0;
    padding-bottom: 6px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .et-shc-title {
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-primary);
    letter-spacing: -0.01em;
    white-space: nowrap;
  }

  .et-shc-backfill-pill {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 1px 6px;
    border-radius: var(--radius-full);
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    color: var(--pos-ink);
    font-size: 10px;
    font-weight: 500;
    line-height: 1.3;
    white-space: nowrap;
  }

  .et-shc-backfill-dot {
    width: 5px;
    height: 5px;
    border-radius: 50%;
    background: var(--pos-ink);
    flex-shrink: 0;
  }

  .et-shc-list {
    display: flex;
    flex-direction: column;
    gap: 5px;
    min-height: 0;
    overflow: hidden;
  }

  .et-shc-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-width: 0;
  }

  .et-shc-member {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
    flex: 1;
  }

  .et-shc-avatar {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 8.5px;
    font-weight: 600;
    letter-spacing: -0.02em;
    line-height: 1;
    background: var(--ma-bg, var(--bg-subtle));
    color: var(--ma-ink, var(--ink-primary));
    border: 1px solid var(--ma-ring, var(--border-hairline));
    flex-shrink: 0;
  }

  .et-shc-avatar.unclaimed {
    background: var(--bg-canvas);
    border: 1px dashed #9ca3af;
    color: #6b7280;
  }

  .et-shc-name-wrap {
    display: inline-flex;
    align-items: baseline;
    gap: 4px;
    min-width: 0;
    overflow: hidden;
  }

  .et-shc-name {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .et-shc-note {
    font-size: 10.5px;
    font-weight: 400;
    color: var(--ink-muted);
    white-space: nowrap;
    flex-shrink: 0;
  }

  .et-shc-amount-wrap {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex-shrink: 0;
  }

  .et-shc-pct {
    font-size: 10.5px;
    color: var(--ink-muted);
    white-space: nowrap;
  }

  .et-shc-share {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    white-space: nowrap;
  }

  .et-shc-settled {
    font-size: 11px;
    font-weight: 600;
    color: var(--pos-ink);
    line-height: 1;
  }

  .et-shc-more {
    font-size: 11px;
    color: var(--ink-muted);
    padding-top: 2px;
  }

  @media (prefers-reduced-motion: reduce) {
    .et-kbd,
    .et-settle-kbd-btn,
    .et-details-btn {
      transition: none;
    }

    .et-split-hover-card {
      animation: none;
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

    .et-m-split-pill {
      display: inline-flex;
      align-items: center;
      gap: 4px;
      height: 18px;
      padding: 0 6px;
      border-radius: var(--radius-full);
      background: var(--bg-subtle);
      color: var(--ink-secondary);
      font-size: 10.5px;
      font-weight: 500;
      flex-shrink: 0;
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
      min-height: 34px;
      padding: 0 12px;
      border-radius: var(--radius-sm);
      border: 1px solid var(--border-hairline);
      background: var(--bg-canvas);
      color: var(--ink-primary);
      font-size: 12px;
      font-weight: 600;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease;
    }

    .et-m-settle-btn:active {
      background: var(--bg-hover);
      border-color: var(--border-strong);
    }
  }
</style>
