<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import { APIError, api } from '../api/client';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
    amountPlaceholder,
  } from '../currency';
  import {
    areAllMembersOnAllUnits,
    formatReceiptQuantity,
    getMemberUnitCount,
    getSingleExcludedMember,
    getUnitAmounts,
    getUnitClaimants,
    MAX_ITEM_QUANTITY,
  } from '../itemized';
  import {
    buildMemberBadgeMap,
    FALLBACK_MEMBER_BADGE,
    type MemberBadge,
  } from '../memberBadges';
  import { usesHistory } from '../overlays/popover';
  import { useOverlay } from '../overlays/stack.svelte';
  import { mobileViewport } from '../overlays/viewport';
  import type { EditState } from '../editState';
  import { remainingShareMinor } from '../payments';
  import type {
    ExpenseItem,
    ExpenseItemInput,
    ExpenseSplit,
    GroupMember,
    ItemizedExpenseDetail,
    ItemizedMemberBreakdown,
    UpdateExpenseItemInput,
  } from '../types';
  import { focusInView } from '../focusInView';
  import { canShare, shareLink } from '../share';
  import { shareWidth } from '../shareWidth';

  const MAX_AMOUNT_MINOR = 1_000_000_000_000_000;
  const ARC_RADIUS = 14;
  const ARC_CIRCUMFERENCE = 2 * Math.PI * ARC_RADIUS;

  function firstName(name: string): string {
    const trimmed = name.trim();
    if (!trimmed) return '?';
    return trimmed.split(/\s+/)[0];
  }

  const MONTHS_SHORT = [
    'Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun',
    'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec',
  ];

  function formatExpenseDate(isoDate: string): string {
    const m = /^(\d{4})-(\d{2})-(\d{2})/.exec((isoDate || '').trim());
    if (!m) return isoDate || '';
    const year = Number(m[1]);
    const month = Number(m[2]);
    const day = Number(m[3]);
    if (month < 1 || month > 12 || day < 1 || day > 31) return isoDate;
    const nowYear = new Date().getFullYear();
    const base = `${MONTHS_SHORT[month - 1]} ${day}`;
    return year !== nowYear ? `${base}, ${year}` : base;
  }

  type BrushState =
    | { type: 'member'; memberId: string }
    | { type: 'all' }
    | null;

  interface PickerState {
    itemId: string;
    unitIndex: number | null;
    anchorEl: HTMLElement;
  }

  interface ScopeAvatarEntry {
    member: GroupMember;
    initials: string;
    style: string;
    state: 'on' | 'part' | 'off';
    count: number;
    scopeQty: number;
    isMe: boolean;
    title: string;
    arcDasharray: string;
  }

  interface ScopeViewModel {
    scopeQty: number;
    label: string;
    allOn: boolean;
    pickerOpen: boolean;
    singleExcluded: {
      member: GroupMember;
      initials: string;
      firstName: string;
      style: string;
    } | null;
    allMemberEntries: ScopeAvatarEntry[];
    shownClaimedEntries: ScopeAvatarEntry[];
    extraClaimedCount: number;
    claimedCount: number;
  }

  interface UnitRowViewModel {
    unitIndex: number;
    amountMinor: number;
    formattedAmount: string;
    scope: ScopeViewModel;
    brushState: 'on' | 'part' | 'off';
    selfState: 'on' | 'part' | 'off';
    selfSubtext: string;
  }

  interface ItemRowViewModel {
    item: ExpenseItem;
    qty: number;
    qtyLabel: string;
    isMulti: boolean;
    isExpanded: boolean;
    isUnclaimed: boolean;
    isEditing: boolean;
    formattedAmount: string;
    subtext: string;
    selfSubtext: string;
    scope: ScopeViewModel;
    brushState: 'on' | 'part' | 'off';
    selfState: 'on' | 'part' | 'off';
    units: UnitRowViewModel[];
  }

  interface PersonRowViewModel {
    member: GroupMember;
    initials: string;
    style: string;
    isPayer: boolean;
    isYou: boolean;
    isBrushing: boolean;
    paidShareMinor: number;
    formattedShare: string;
    isZero: boolean;
    subtext: string;
    payState: 'payer' | 'paid' | 'payable' | 'none';
    remainingMinor: number;
  }

  interface PickerRowViewModel {
    member: GroupMember;
    initials: string;
    style: string;
    state: 'on' | 'part' | 'off';
    count: number;
    scopeQty: number;
  }

  interface Props {
    detail: ItemizedExpenseDetail;
    currentMemberId?: string | null;
    canAssignOthers: boolean;
    canSelfClaim?: boolean;
    variant?: 'inspector' | 'sheet';
    hideHeader?: boolean;
    onToggleClaim: (
      itemId: string,
      memberId: string,
      on: boolean,
      unitIndex?: number | null,
    ) => Promise<void>;
    onSetClaims: (
      itemId: string,
      memberIds: string[],
      unitIndex?: number | null,
      opts?: { all?: boolean },
    ) => Promise<void>;
    onAddItem?: (input: ExpenseItemInput) => Promise<void>;
    onUpdateItem?: (itemId: string, input: UpdateExpenseItemInput) => Promise<void>;
    onDeleteItem?: (itemId: string) => Promise<void>;
    onUpdateCharges?: (input: {
      tax_minor: number;
      tip_minor: number;
      fee_minor: number;
      discount_minor: number;
    }) => Promise<void>;
    onCopyLink?: () => Promise<boolean>;
    onResetLink?: () => Promise<boolean | void>;
    /** Returns the share link; enables the native Share button. */
    onGetShareLink?: () => Promise<string>;
    onAddPerson?: (displayName: string) => Promise<void>;
    onDeleteExpense?: () => Promise<void>;
    onSettleMember?: (memberId: string, amountMinor: number) => void;
    onNeedIdentity?: () => void;
  }

  let {
    detail,
    currentMemberId = null,
    canAssignOthers,
    canSelfClaim = false,
    variant = 'inspector',
    hideHeader = false,
    onToggleClaim,
    onSetClaims,
    onAddItem,
    onUpdateItem,
    onDeleteItem,
    onUpdateCharges,
    onCopyLink,
    onResetLink,
    onGetShareLink,
    onAddPerson,
    onDeleteExpense,
    onSettleMember,
    onNeedIdentity,
  }: Props = $props();

  // Derived currencies & summary helpers
  let paidCurrency = $derived(
    detail.expense.paid_currency || detail.expense.settle_currency || 'USD',
  );
  let settleCurrency = $derived(
    detail.expense.settle_currency || paidCurrency,
  );
  let isForeignFx = $derived(
    paidCurrency.trim().toUpperCase() !== settleCurrency.trim().toUpperCase(),
  );
  let paidCurrencyInfo = $derived(getCurrencyInfo(paidCurrency));
  let currencySymbol = $derived(paidCurrencyInfo.symbol.trim());
  let moneyPlaceholder = $derived(amountPlaceholder(paidCurrencyInfo.code));
  let moneyInputMode = $derived<'numeric' | 'decimal'>(
    paidCurrencyInfo.decimals === 0 ? 'numeric' : 'decimal',
  );

  let members = $derived(detail.members ?? []);
  let allMemberIds = $derived(members.map((m) => m.id));
  let memberById = $derived(new Map(members.map((m) => [m.id, m])));
  let badgeMap = $derived(buildMemberBadgeMap(members));
  let payer = $derived(memberById.get(detail.expense.paid_by_member_id) ?? null);

  function getMemberBadge(memberId: string | undefined | null): MemberBadge {
    if (!memberId) return FALLBACK_MEMBER_BADGE;
    return badgeMap.get(memberId) ?? FALLBACK_MEMBER_BADGE;
  }

  let breakdownByMember = $derived.by(() => {
    const map = new Map<string, ItemizedMemberBreakdown>();
    for (const row of detail.summary.members ?? []) {
      map.set(row.member_id, row);
    }
    return map;
  });

  let splitByMember = $derived.by(() => {
    const map = new Map<string, ExpenseSplit>();
    for (const sp of detail.expense.splits ?? []) {
      map.set(sp.member_id, sp);
    }
    for (const sp of detail.summary.splits ?? []) {
      if (!map.has(sp.member_id)) {
        map.set(sp.member_id, sp);
      }
    }
    return map;
  });

  let showOverflowMenu = $derived(
    canAssignOthers && Boolean(onResetLink || onAddPerson || onDeleteExpense),
  );

  // Local UI state
  let copiedLink = $state(false);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  let menuOpen = $state(false);
  let menuEl = $state<HTMLDivElement | null>(null);
  let menuTriggerEl = $state<HTMLButtonElement | null>(null);
  let addingPerson = $state(false);
  let newPersonName = $state('');
  let newPersonInputEl = $state<HTMLInputElement | null>(null);
  let submittingPerson = $state(false);
  let resettingLink = $state(false);
  let confirmDeleteExpense = $state(false);
  let deletingExpense = $state(false);

  let brush = $state<BrushState>(null);
  let expandedItemIds = $state<Record<string, boolean>>({});
  let picker = $state<PickerState | null>(null);
  let pickerEl = $state<HTMLDivElement | null>(null);
  let pickerStyle = $state('');
  let pickerPlacedAbove = $state(false);

  let addingItem = $state(false);
  let addDesc = $state('');
  let addQty = $state('1');
  let addAmount = $state('');
  let addDescEl = $state<HTMLInputElement | null>(null);
  let submittingAddItem = $state(false);

  let editingItemId = $state<string | null>(null);
  let editDesc = $state('');
  let editQty = $state('1');
  let editAmount = $state('');
  let editDescEl = $state<HTMLInputElement | null>(null);
  let submittingEditItem = $state(false);

  let extrasOpen = $state(false);
  let draftTax = $state('');
  let draftTip = $state('');
  let draftFee = $state('');
  let draftDiscount = $state('');
  let savingCharges = $state(false);
  let taxInputEl = $state<HTMLInputElement | null>(null);

  let receiptLightboxOpen = $state(false);
  useOverlay(() => ({
    open: receiptLightboxOpen && Boolean(detail.receipt_id),
    onClose: () => (receiptLightboxOpen = false),
  }));
  const menuOverlay = useOverlay(() => ({
    open: menuOpen && showOverflowMenu,
    onClose: closeMenu,
    back: usesHistory(rootEl),
    dirty: mobileViewport.current && addingPerson && newPersonName.trim() !== '',
    busy: submittingPerson || resettingLink || deletingExpense,
  }));
  // The picker is portaled, so ask the component root whether it may touch browser history (the landing phone may not).
  useOverlay(() => ({
    open: picker !== null && pickerTarget !== null,
    onClose: () => (picker = null),
    back: usesHistory(rootEl),
  }));
  let peopleOpen = $state(false);
  let isNarrowViewport = $state(
    typeof window !== 'undefined' ? window.innerWidth < 640 : false,
  );

  export function openReceipt(): void {
    if (detail.has_receipt && detail.receipt_id) {
      receiptLightboxOpen = true;
    }
  }

  /** Whether an item or the charges are half-edited here, or on their way to the server. */
  export function editState(): EditState {
    if (submittingAddItem || submittingEditItem || savingCharges) return 'saving';
    const adding = addingItem && (addDesc.trim() !== '' || addAmount.trim() !== '' || addQty.trim() !== '1');
    const chargesChanged = extrasOpen && canAssignOthers && Boolean(onUpdateCharges) && chargesDirty;
    return adding || chargesChanged || itemEditDirty ? 'dirty' : 'clean';
  }

  let rootEl = $state<HTMLDivElement | null>(null);
  let pendingCount = $state(0);
  let errorNotice = $state<{ message: string; code?: string } | null>(null);
  let lastExpenseId = $state('');

  $effect(() => {
    const handleViewportResize = () => {
      isNarrowViewport = window.innerWidth < 640;
    };
    handleViewportResize();
    window.addEventListener('resize', handleViewportResize, { passive: true });
    return () => window.removeEventListener('resize', handleViewportResize);
  });

  // Reset transient UI when switching to a different expense
  $effect(() => {
    const id = detail.expense.id;
    if (id !== lastExpenseId) {
      lastExpenseId = id;
      brush = null;
      picker = null;
      menuOpen = false;
      addingPerson = false;
      confirmDeleteExpense = false;
      addingItem = false;
      editingItemId = null;
      extrasOpen = false;
      peopleOpen = false;
      expandedItemIds = {};
      errorNotice = null;
      receiptLightboxOpen = false;
    }
  });

  // Clear brush if selected member is no longer in roster or permissions change
  $effect(() => {
    if (!canAssignOthers && brush) {
      brush = null;
      return;
    }
    if (brush?.type === 'member' && !memberById.has(brush.memberId)) {
      brush = null;
    }
  });

  // Close picker if target item was removed
  $effect(() => {
    if (picker && !detail.items.some((i) => i.id === picker?.itemId)) {
      picker = null;
    }
  });

  // Cleanup timers on destroy
  $effect(() => {
    return () => {
      if (copyTimer) clearTimeout(copyTimer);
    };
  });

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function showError(err: unknown, fallback = 'Could not save change.'): void {
    if (err instanceof APIError) {
      errorNotice = {
        code: err.code !== 'HTTP_ERROR' ? err.code : undefined,
        message: err.message || fallback,
      };
      return;
    }
    if (err instanceof Error && err.message) {
      errorNotice = { message: err.message };
      return;
    }
    errorNotice = { message: fallback };
  }

  async function runMutation<T>(
    fn: () => Promise<T>,
    fallbackError = 'Could not update expense.',
  ): Promise<T | undefined> {
    errorNotice = null;
    pendingCount += 1;
    try {
      return await fn();
    } catch (err) {
      showError(err, fallbackError);
      return undefined;
    } finally {
      pendingCount = Math.max(0, pendingCount - 1);
    }
  }

  let brushDotColor = $derived.by(() => {
    if (!brush) return 'var(--focus-ring)';
    if (brush.type === 'all') return 'var(--focus-ring)';
    return getMemberBadge(brush.memberId).dot;
  });

  let brushedMember = $derived(
    brush?.type === 'member' ? (memberById.get(brush.memberId) ?? null) : null,
  );

  let isInteractiveItemRow = $derived(
    (canAssignOthers && Boolean(brush)) || !canAssignOthers,
  );

  // Picker positioning
  function updatePickerPosition(): void {
    if (!picker) return;
    if (isNarrowViewport) {
      pickerStyle = '';
      pickerPlacedAbove = false;
      return;
    }
    if (!picker.anchorEl.isConnected) return;
    const rect = picker.anchorEl.getBoundingClientRect();
    const margin = 8;
    const gap = 6;
    const width = pickerEl?.offsetWidth ?? 252;
    const height = pickerEl?.offsetHeight ?? 280;

    const spaceBelow = window.innerHeight - rect.bottom - margin - gap;
    const spaceAbove = rect.top - margin - gap;
    const flip = spaceBelow < height && spaceAbove > spaceBelow;
    pickerPlacedAbove = flip;

    let left = rect.left;
    if (left + width > window.innerWidth - margin) {
      left = Math.max(margin, rect.right - width);
    }
    left = Math.max(margin, Math.min(left, window.innerWidth - width - margin));

    const maxH = Math.max(160, Math.min(320, flip ? spaceAbove : spaceBelow));
    if (flip) {
      const bottom = window.innerHeight - rect.top + gap;
      pickerStyle = `left:${Math.round(left)}px;bottom:${Math.round(bottom)}px;max-height:${Math.round(maxH)}px;`;
    } else {
      const top = rect.bottom + gap;
      pickerStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;max-height:${Math.round(maxH)}px;`;
    }
  }

  $effect(() => {
    if (!picker) return;
    tick().then(() => updatePickerPosition());

    const handleReposition = () => updatePickerPosition();
    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (pickerEl?.contains(target)) return;
      if (picker?.anchorEl.contains(target)) return;
      picker = null;
    };

    window.addEventListener('resize', handleReposition);
    window.addEventListener('scroll', handleReposition, true);
    window.addEventListener('pointerdown', handlePointerDown, true);
    return () => {
      window.removeEventListener('resize', handleReposition);
      window.removeEventListener('scroll', handleReposition, true);
      window.removeEventListener('pointerdown', handlePointerDown, true);
    };
  });

  // Overflow menu outside click. As a sheet it has a backdrop, which asks before dropping a typed name.
  $effect(() => {
    if (!menuOpen || isNarrowViewport) return;
    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (menuEl?.contains(target)) return;
      if (menuTriggerEl?.contains(target)) return;
      closeMenu();
    };
    window.addEventListener('pointerdown', handlePointerDown, true);
    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
    };
  });

  // Capture-phase Escape isolation
  let hasEscapeLayer = $derived(
    receiptLightboxOpen ||
      picker !== null ||
      menuOpen ||
      addingItem ||
      editingItemId !== null ||
      brush !== null,
  );

  $effect(() => {
    if (!hasEscapeLayer) return;
    const handleKeydown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      // Leave it to whatever is on top, or to the expense's edit form while that hides these items.
      if (document.querySelector('.modal-backdrop, [data-sheet-blocking]') || !rootEl?.offsetParent) return;
      e.preventDefault();
      e.stopPropagation();
      e.stopImmediatePropagation();
      if (receiptLightboxOpen) {
        receiptLightboxOpen = false;
      } else if (picker) {
        picker = null;
      } else if (menuOpen) {
        closeMenu();
      } else if (addingItem) {
        cancelAddItem();
      } else if (editingItemId !== null) {
        cancelEditItem();
      } else if (brush) {
        brush = null;
      }
    };
    window.addEventListener('keydown', handleKeydown, true);
    return () => {
      window.removeEventListener('keydown', handleKeydown, true);
    };
  });

  function closeMenu(): void {
    menuOpen = false;
    addingPerson = false;
    newPersonName = '';
    confirmDeleteExpense = false;
  }

  async function handleCopyLinkClick(): Promise<void> {
    if (!onCopyLink) return;
    const ok = await runMutation(
      () => onCopyLink(),
      'Could not copy share link.',
    );
    if (ok === true) {
      copiedLink = true;
      if (copyTimer) clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copiedLink = false;
        copyTimer = null;
      }, 1800);
    }
  }

  const sharingAvailable = canShare();
  let preparingShare = $state(false);
  // Set when the fetch outlived the tap: the next tap shares without waiting.
  let readyShare = $state<{ expenseId: string; url: string } | null>(null);
  let shareReady = $derived(readyShare?.expenseId === detail.expense.id);
  /** Goes up when the link is reset, so a share begun before that can't bring the dead link back. */
  let shareLinkVersion = 0;

  async function handleShareClick(): Promise<void> {
    if (!onGetShareLink || preparingShare || resettingLink) return;
    const expenseId = detail.expense.id;
    const version = shareLinkVersion;
    const outdated = () => version !== shareLinkVersion || expenseId !== detail.expense.id;
    const held = readyShare?.expenseId === expenseId ? readyShare.url : null;
    let url = held;
    if (!url) {
      preparingShare = true;
      url = (await runMutation(onGetShareLink, 'Could not create share link.')) ?? null;
      preparingShare = false;
      if (!url || outdated()) return;
    }

    const result = await shareLink(url, detail.expense.title);
    if (outdated()) return;
    const retry = result === 'gesture-expired' && !held;
    readyShare = retry ? { expenseId, url } : null;
    if (result === 'failed' || (result === 'gesture-expired' && held)) {
      showError(null, 'Could not open sharing. Use Copy link instead.');
    }
  }

  async function handleResetLinkClick(): Promise<void> {
    if (!onResetLink || resettingLink || preparingShare) return;
    resettingLink = true;
    shareLinkVersion += 1;
    readyShare = null;
    try {
      const ok = await runMutation(async () => {
        await onResetLink();
        return true;
      }, 'Could not reset share link.');
      if (ok) {
        closeMenu();
      }
    } finally {
      resettingLink = false;
    }
  }

  async function openAddPerson(): Promise<void> {
    addingPerson = true;
    newPersonName = '';
    await tick();
    focusInView(newPersonInputEl);
  }

  async function handleAddPersonSubmit(e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onAddPerson || submittingPerson) return;
    const trimmed = newPersonName.trim();
    if (!trimmed) {
      focusInView(newPersonInputEl);
      return;
    }
    submittingPerson = true;
    try {
      const ok = await runMutation(async () => {
        await onAddPerson(trimmed);
        return true;
      }, 'Could not add person.');
      if (ok) {
        closeMenu();
      }
    } finally {
      submittingPerson = false;
    }
  }

  async function handleDeleteExpenseClick(): Promise<void> {
    if (!onDeleteExpense || deletingExpense) return;
    if (!confirmDeleteExpense) {
      confirmDeleteExpense = true;
      return;
    }
    deletingExpense = true;
    // The menu would cover the question asked about a paid expense.
    closeMenu();
    try {
      await runMutation(() => onDeleteExpense(), 'Could not delete expense.');
    } finally {
      deletingExpense = false;
    }
  }

  // Item claim helpers
  function normalizeQty(item: ExpenseItem): number {
    return Number.isFinite(item.quantity) && item.quantity >= 1
      ? Math.trunc(item.quantity)
      : 1;
  }

  function hasUnclaimedUnit(item: ExpenseItem): boolean {
    const qty = normalizeQty(item);
    const unitMap = getUnitClaimants(item);
    for (let u = 1; u <= qty; u++) {
      if ((unitMap.get(u)?.length ?? 0) === 0) return true;
    }
    return false;
  }

  function getScopeCounts(item: ExpenseItem, unitIndex: number | null): {
    scopeQty: number;
    countByMember: Map<string, number>;
    allOn: boolean;
  } {
    const qty = normalizeQty(item);
    const countByMember = new Map<string, number>();

    if (unitIndex !== null) {
      const unitClaimants = new Set(getUnitClaimants(item).get(unitIndex) ?? []);
      let fullCount = 0;
      for (const m of members) {
        const has = unitClaimants.has(m.id) ? 1 : 0;
        countByMember.set(m.id, has);
        fullCount += has;
      }
      return {
        scopeQty: 1,
        countByMember,
        allOn: members.length > 0 && fullCount === members.length,
      };
    }

    for (const m of members) {
      countByMember.set(m.id, getMemberUnitCount(item, m.id));
    }
    return {
      scopeQty: qty,
      countByMember,
      allOn: areAllMembersOnAllUnits(item, allMemberIds),
    };
  }

  function buildScopeViewModel(
    item: ExpenseItem,
    unitIndex: number | null,
    compact: boolean,
  ): ScopeViewModel {
    const { scopeQty, countByMember, allOn } = getScopeCounts(item, unitIndex);
    const label =
      unitIndex !== null ? `${item.description} #${unitIndex}` : item.description;
    const pickerOpen = Boolean(
      picker && picker.itemId === item.id && picker.unitIndex === unitIndex,
    );
    const singleExcludedMember = getSingleExcludedMember(
      item,
      members,
      unitIndex ?? undefined,
    );

    const allMemberEntries: ScopeAvatarEntry[] = members.map((member) => {
      const count = countByMember.get(member.id) ?? 0;
      const state: 'on' | 'part' | 'off' =
        count === 0 ? 'off' : count === scopeQty ? 'on' : 'part';
      const title =
        scopeQty > 1
          ? `${member.display_name} · ${count} of ${scopeQty}${count === scopeQty ? ' (tap to clear all)' : ' (tap to add to all)'}`
          : `${member.display_name}${count > 0 ? ' · tap to remove' : ' · tap to add'}`;
      const badge = getMemberBadge(member.id);
      return {
        member,
        initials: badge.initials,
        style: badge.style,
        state,
        count,
        scopeQty,
        isMe: Boolean(currentMemberId && member.id === currentMemberId),
        title,
        arcDasharray: `${((count / scopeQty) * ARC_CIRCUMFERENCE).toFixed(2)} ${ARC_CIRCUMFERENCE.toFixed(2)}`,
      };
    });

    const claimedEntries = allMemberEntries.filter((e) => e.count > 0);
    const maxShown = compact ? 3 : 4;
    const shownClaimedEntries = claimedEntries.slice(0, maxShown);
    const extraClaimedCount = Math.max(0, claimedEntries.length - shownClaimedEntries.length);

    const singleExcludedBadge = singleExcludedMember
      ? getMemberBadge(singleExcludedMember.id)
      : null;

    return {
      scopeQty,
      label,
      allOn,
      pickerOpen,
      singleExcluded:
        singleExcludedMember && singleExcludedBadge
          ? {
              member: singleExcludedMember,
              initials: singleExcludedBadge.initials,
              firstName: firstName(singleExcludedMember.display_name),
              style: singleExcludedBadge.style,
            }
          : null,
      allMemberEntries,
      shownClaimedEntries,
      extraClaimedCount,
      claimedCount: claimedEntries.length,
    };
  }

  function computeBrushState(
    item: ExpenseItem,
    unitIndex: number | null,
  ): 'on' | 'part' | 'off' {
    if (!brush) return 'off';
    const scope = getScopeCounts(item, unitIndex);
    if (brush.type === 'all') {
      return scope.allOn ? 'on' : 'off';
    }
    const cnt = scope.countByMember.get(brush.memberId) ?? 0;
    if (cnt === scope.scopeQty) return 'on';
    if (cnt > 0) return 'part';
    return 'off';
  }

  function computeSelfState(
    item: ExpenseItem,
    unitIndex: number | null,
  ): 'on' | 'part' | 'off' {
    if (!currentMemberId) return 'off';
    const scope = getScopeCounts(item, unitIndex);
    const cnt = scope.countByMember.get(currentMemberId) ?? 0;
    if (cnt === scope.scopeQty) return 'on';
    if (cnt > 0) return 'part';
    return 'off';
  }

  function itemSubtext(item: ExpenseItem): string {
    const qty = normalizeQty(item);
    if (qty > 1) {
      const unitAmts = getUnitAmounts(item);
      const exact = item.amount_minor % qty === 0;
      return exact
        ? `${qty} × ${formatMinor(unitAmts[0], paidCurrency)}`
        : `≈ ${formatMinor(unitAmts[0], paidCurrency)} ea`;
    }
    return '';
  }

  function formatNameList(list: GroupMember[]): string {
    if (list.length === 0) return '';
    if (list.length === 1) return firstName(list[0].display_name);
    if (list.length === 2) {
      return `${firstName(list[0].display_name)}, ${firstName(list[1].display_name)}`;
    }
    return `${firstName(list[0].display_name)}, ${firstName(list[1].display_name)} +${list.length - 2}`;
  }

  function selfItemSubtext(item: ExpenseItem, unitIndex: number | null): string {
    const qty = normalizeQty(item);
    const { countByMember } = getScopeCounts(item, unitIndex);
    const myCount = currentMemberId ? (countByMember.get(currentMemberId) ?? 0) : 0;

    if (unitIndex === null && qty > 1) {
      const base = itemSubtext(item);
      if (myCount > 0) {
        return `${base} · you’re on ${myCount} of ${qty}`;
      }
      return base;
    }

    const claimedMembers = members.filter((m) => (countByMember.get(m.id) ?? 0) > 0);
    if (myCount > 0) {
      const others = claimedMembers.filter((m) => m.id !== currentMemberId);
      if (others.length === 0) return 'Just you';
      return `with ${formatNameList(others)}`;
    }

    if (claimedMembers.length === 0) return '';
    return formatNameList(claimedMembers);
  }

  // Precomputed view models (runes-idiomatic, zero {@const} in markup)
  let itemRows = $derived.by<ItemRowViewModel[]>(() =>
    detail.items.map((item) => {
      const qty = normalizeQty(item);
      const isMulti = qty > 1;
      const isExpanded = isMulti && Boolean(expandedItemIds[item.id]);
      const units: UnitRowViewModel[] = isExpanded
        ? getUnitAmounts(item).map((unitAmt, idx) => {
            const unitIndex = idx + 1;
            return {
              unitIndex,
              amountMinor: unitAmt,
              formattedAmount: formatMinor(unitAmt, paidCurrency),
              scope: buildScopeViewModel(item, unitIndex, true),
              brushState: computeBrushState(item, unitIndex),
              selfState: computeSelfState(item, unitIndex),
              selfSubtext: selfItemSubtext(item, unitIndex),
            };
          })
        : [];

      return {
        item,
        qty,
        qtyLabel: formatReceiptQuantity(qty),
        isMulti,
        isExpanded,
        isUnclaimed: hasUnclaimedUnit(item),
        isEditing: editingItemId === item.id,
        formattedAmount: formatMinor(item.amount_minor, paidCurrency),
        subtext: itemSubtext(item),
        selfSubtext: selfItemSubtext(item, null),
        scope: buildScopeViewModel(item, null, false),
        brushState: computeBrushState(item, null),
        selfState: computeSelfState(item, null),
        units,
      };
    }),
  );

  let personRows = $derived.by<PersonRowViewModel[]>(() =>
    members.map((member) => {
      const isPayer = member.id === detail.expense.paid_by_member_id;
      const isYou = Boolean(currentMemberId && member.id === currentMemberId);
      const breakdown = breakdownByMember.get(member.id);
      const split = splitByMember.get(member.id);
      const paidShareMinor = breakdown?.total_minor ?? 0;
      const itemSubMinor = breakdown?.item_subtotal_minor ?? 0;
      const extrasMinor = breakdown?.extras_minor ?? 0;
      const settleShareMinor =
        split?.share_minor ?? breakdown?.settle_minor ?? paidShareMinor;
      const paidTowardMinor = split?.paid_minor ?? 0;
      const remainingMinor = split ? remainingShareMinor(split) : settleShareMinor;
      const isFullyPaid = !isPayer && settleShareMinor > 0 && remainingMinor === 0;
      const isPartlyPaid = !isPayer && paidTowardMinor > 0 && !isFullyPaid;

      let subtext: string;
      if (isPayer && detail.summary.unclaimed_minor > 0) {
        subtext = `Includes ${formatMinor(detail.summary.unclaimed_minor, paidCurrency)} unclaimed`;
      } else if (isPartlyPaid) {
        subtext = `${formatMinor(paidTowardMinor, settleCurrency)} paid`;
      } else if (paidShareMinor === 0 && settleShareMinor === 0) {
        subtext = 'Nothing claimed yet';
      } else if (extrasMinor > 0) {
        subtext = `${formatMinor(itemSubMinor, paidCurrency)} + ${formatMinor(extrasMinor, paidCurrency)} tax & tip`;
      } else if (extrasMinor < 0) {
        subtext = `${formatMinor(itemSubMinor, paidCurrency)} − ${formatMinor(-extrasMinor, paidCurrency)} discount`;
      } else {
        subtext = `${formatMinor(itemSubMinor, paidCurrency)} items`;
      }

      let payState: PersonRowViewModel['payState'] = 'none';
      if (isPayer) payState = 'payer';
      else if (isFullyPaid) payState = 'paid';
      else if (remainingMinor > 0 && canAssignOthers && onSettleMember) payState = 'payable';

      const badge = getMemberBadge(member.id);
      return {
        member,
        initials: badge.initials,
        style: badge.style,
        isPayer,
        isYou,
        isBrushing: brush?.type === 'member' && brush.memberId === member.id,
        paidShareMinor,
        formattedShare: formatMinor(paidShareMinor, paidCurrency),
        isZero: paidShareMinor === 0 && settleShareMinor === 0,
        subtext,
        payState,
        remainingMinor,
      };
    }),
  );

  let pickerTarget = $derived.by(() => {
    if (!picker) return null;
    const item = detail.items.find((i) => i.id === picker?.itemId) ?? null;
    if (!item) return null;
    const { scopeQty, countByMember } = getScopeCounts(item, picker.unitIndex);
    const label =
      picker.unitIndex !== null
        ? `${item.description} #${picker.unitIndex}`
        : item.description;
    const rows: PickerRowViewModel[] = members.map((member) => {
      const count = countByMember.get(member.id) ?? 0;
      const state: 'on' | 'part' | 'off' =
        count === 0 ? 'off' : count === scopeQty ? 'on' : 'part';
      const badge = getMemberBadge(member.id);
      return {
        member,
        initials: badge.initials,
        style: badge.style,
        state,
        count,
        scopeQty,
      };
    });
    return { item, unitIndex: picker.unitIndex, label, rows };
  });

  // Mutations
  async function toggleMemberClaim(
    item: ExpenseItem,
    memberId: string,
    unitIndex: number | null,
  ): Promise<void> {
    const scope = getScopeCounts(item, unitIndex);
    const cnt = scope.countByMember.get(memberId) ?? 0;
    const nextOn = cnt < scope.scopeQty;
    await runMutation(
      () => onToggleClaim(item.id, memberId, nextOn, unitIndex),
      'Could not update item claim.',
    );
  }

  async function toggleAllClaim(
    item: ExpenseItem,
    unitIndex: number | null,
  ): Promise<void> {
    const scope = getScopeCounts(item, unitIndex);
    if (scope.allOn) {
      await runMutation(
        () => onSetClaims(item.id, [], unitIndex),
        'Could not update item claims.',
      );
      return;
    }
    await runMutation(
      () => onSetClaims(item.id, [], unitIndex, { all: true }),
      'Could not update item claims.',
    );
  }

  async function setScopeClaims(
    item: ExpenseItem,
    memberIds: string[],
    unitIndex: number | null,
    opts?: { all?: boolean },
  ): Promise<void> {
    await runMutation(
      () => onSetClaims(item.id, memberIds, unitIndex, opts),
      'Could not update item claims.',
    );
  }

  async function handleItemRowClick(item: ExpenseItem): Promise<void> {
    if (editingItemId === item.id) return;
    if (canAssignOthers && brush) {
      if (brush.type === 'all') {
        await toggleAllClaim(item, null);
      } else {
        await toggleMemberClaim(item, brush.memberId, null);
      }
      return;
    }
    if (!canAssignOthers) {
      if (!canSelfClaim || !currentMemberId) {
        onNeedIdentity?.();
        return;
      }
      await toggleMemberClaim(item, currentMemberId, null);
    }
  }

  async function handleUnitRowClick(item: ExpenseItem, unitIndex: number): Promise<void> {
    if (canAssignOthers && brush) {
      if (brush.type === 'all') {
        await toggleAllClaim(item, unitIndex);
      } else {
        await toggleMemberClaim(item, brush.memberId, unitIndex);
      }
      return;
    }
    if (!canAssignOthers) {
      if (!canSelfClaim || !currentMemberId) {
        onNeedIdentity?.();
        return;
      }
      await toggleMemberClaim(item, currentMemberId, unitIndex);
    }
  }

  function toggleExpandUnits(itemId: string): void {
    expandedItemIds = {
      ...expandedItemIds,
      [itemId]: !expandedItemIds[itemId],
    };
  }

  function openPicker(itemId: string, unitIndex: number | null, anchorEl: HTMLElement): void {
    if (picker && picker.itemId === itemId && picker.unitIndex === unitIndex) {
      picker = null;
      return;
    }
    picker = { itemId, unitIndex, anchorEl };
  }

  function toggleBrushMember(memberId: string): void {
    if (!canAssignOthers) return;
    picker = null;
    closeMenu();
    if (brush?.type === 'member' && brush.memberId === memberId) {
      brush = null;
    } else {
      brush = { type: 'member', memberId };
    }
  }

  function toggleBrushAll(): void {
    if (!canAssignOthers) return;
    picker = null;
    closeMenu();
    if (brush?.type === 'all') {
      brush = null;
    } else {
      brush = { type: 'all' };
    }
  }

  // Add item form
  async function openAddItem(): Promise<void> {
    editingItemId = null;
    addingItem = true;
    addDesc = '';
    addQty = '1';
    addAmount = '';
    await tick();
    focusInView(addDescEl);
  }

  function cancelAddItem(): void {
    addingItem = false;
    addDesc = '';
    addQty = '1';
    addAmount = '';
  }

  let addItemHint = $derived.by(() => {
    const q = Number.parseInt(addQty, 10);
    const parsed = parseToMinor(addAmount, paidCurrency);
    if (q > 1 && q <= MAX_ITEM_QUANTITY && parsed !== null && parsed > 0) {
      const each = Math.floor(parsed / q);
      return `${q} units · ${formatMinor(each, paidCurrency)} each · Enter to add`;
    }
    return 'Enter to add · Esc to cancel';
  });

  async function handleAddItemSubmit(e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onAddItem || submittingAddItem) return;

    const description = addDesc.trim();
    const qty = Number.parseInt(addQty.trim() || '1', 10);
    const amountMinor = parseToMinor(addAmount, paidCurrency);

    if (!description) {
      errorNotice = { message: 'Enter an item name.' };
      focusInView(addDescEl);
      return;
    }
    if (!Number.isFinite(qty) || qty < 1 || qty > MAX_ITEM_QUANTITY) {
      errorNotice = {
        message: `Quantity must be a whole number between 1 and ${MAX_ITEM_QUANTITY}.`,
      };
      return;
    }
    if (amountMinor === null || amountMinor < 0 || amountMinor > MAX_AMOUNT_MINOR) {
      errorNotice = { message: `Enter a valid ${paidCurrencyInfo.code} line total.` };
      return;
    }
    if (detail.summary.total_minor + amountMinor <= 0) {
      errorNotice = { message: 'Expense total must remain greater than zero.' };
      return;
    }

    submittingAddItem = true;
    try {
      const ok = await runMutation(async () => {
        await onAddItem({
          description,
          quantity: qty,
          amount_minor: amountMinor,
        });
        return true;
      }, 'Could not add item.');
      if (ok) {
        addDesc = '';
        addQty = '1';
        addAmount = '';
        await tick();
        focusInView(addDescEl);
      }
    } finally {
      submittingAddItem = false;
    }
  }

  // Inline item edit
  async function startEditItem(item: ExpenseItem): Promise<void> {
    if (!onUpdateItem) return;
    addingItem = false;
    picker = null;
    editingItemId = item.id;
    editDesc = item.description;
    editQty = String(normalizeQty(item));
    editAmount = minorToInputString(item.amount_minor, paidCurrency);
    await tick();
    focusInView(editDescEl);
  }

  let itemEditDirty = $derived.by(() => {
    const item = detail.items.find((i) => i.id === editingItemId);
    if (!item) return false;
    return (
      editDesc.trim() !== item.description ||
      editQty.trim() !== String(normalizeQty(item)) ||
      parseToMinor(editAmount, paidCurrency) !== item.amount_minor
    );
  });

  function cancelEditItem(): void {
    editingItemId = null;
  }

  async function handleEditItemSubmit(item: ExpenseItem, e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onUpdateItem || submittingEditItem) return;

    const description = editDesc.trim();
    const qty = Number.parseInt(editQty.trim() || '1', 10);
    const amountMinor = parseToMinor(editAmount, paidCurrency);

    if (!description) {
      errorNotice = { message: 'Item name cannot be empty.' };
      focusInView(editDescEl);
      return;
    }
    if (!Number.isFinite(qty) || qty < 1 || qty > MAX_ITEM_QUANTITY) {
      errorNotice = {
        message: `Quantity must be a whole number between 1 and ${MAX_ITEM_QUANTITY}.`,
      };
      return;
    }
    if (amountMinor === null || amountMinor < 0 || amountMinor > MAX_AMOUNT_MINOR) {
      errorNotice = { message: `Enter a valid ${paidCurrencyInfo.code} line total.` };
      return;
    }
    if (detail.summary.total_minor - item.amount_minor + amountMinor <= 0) {
      errorNotice = { message: 'Expense total must remain greater than zero.' };
      return;
    }

    const patch: UpdateExpenseItemInput = {};
    if (description !== item.description) patch.description = description;
    if (qty !== normalizeQty(item)) patch.quantity = qty;
    if (amountMinor !== item.amount_minor) patch.amount_minor = amountMinor;

    if (Object.keys(patch).length === 0) {
      editingItemId = null;
      return;
    }

    submittingEditItem = true;
    try {
      const ok = await runMutation(async () => {
        await onUpdateItem(item.id, patch);
        return true;
      }, 'Could not update item.');
      if (ok) {
        editingItemId = null;
      }
    } finally {
      submittingEditItem = false;
    }
  }

  async function handleDeleteItemClick(item: ExpenseItem): Promise<void> {
    if (!onDeleteItem || detail.items.length <= 1) return;
    await runMutation(() => onDeleteItem(item.id), 'Could not remove item.');
  }

  // Collapsed Tax & Tip row
  let extrasTitle = $derived.by(() => {
    const hasFee = detail.summary.fee_minor > 0;
    const hasDiscount = detail.summary.discount_minor > 0;
    if (hasFee && hasDiscount) return 'Tax, tip & extras';
    if (hasFee) return 'Tax, tip & fees';
    if (hasDiscount) return 'Tax, tip & discount';
    return 'Tax & tip';
  });

  let extrasDetailLabel = $derived.by(() => {
    const { items_subtotal_minor, tax_minor, tip_minor, fee_minor, discount_minor } =
      detail.summary;
    const pct = (val: number) =>
      items_subtotal_minor > 0
        ? `${(Math.round((val * 1000) / items_subtotal_minor) / 10).toFixed(1)}%`
        : '';
    const bits: string[] = [];
    if (tax_minor > 0) bits.push(pct(tax_minor) ? `${pct(tax_minor)} tax` : 'tax');
    if (tip_minor > 0) bits.push(pct(tip_minor) ? `${pct(tip_minor)} tip` : 'tip');
    if (fee_minor > 0) bits.push('fees');
    if (discount_minor > 0) bits.push('discount');
    return bits.join(' · ');
  });

  function syncChargesDraft(): void {
    const s = detail.summary;
    draftTax = s.tax_minor > 0 ? minorToInputString(s.tax_minor, paidCurrency) : '';
    draftTip = s.tip_minor > 0 ? minorToInputString(s.tip_minor, paidCurrency) : '';
    draftFee = s.fee_minor > 0 ? minorToInputString(s.fee_minor, paidCurrency) : '';
    draftDiscount =
      s.discount_minor > 0 ? minorToInputString(s.discount_minor, paidCurrency) : '';
  }

  async function toggleExtras(): Promise<void> {
    extrasOpen = !extrasOpen;
    if (extrasOpen) {
      syncChargesDraft();
      if (canAssignOthers && onUpdateCharges) {
        await tick();
        focusInView(taxInputEl);
      }
    }
  }

  function parseOptionalCharge(raw: string): number | null {
    const trimmed = raw.trim();
    if (!trimmed) return 0;
    const parsed = parseToMinor(trimmed, paidCurrency);
    if (parsed === null || parsed < 0 || parsed > MAX_AMOUNT_MINOR) return null;
    return parsed;
  }

  let chargesDirty = $derived.by(() => {
    const t = parseOptionalCharge(draftTax);
    const p = parseOptionalCharge(draftTip);
    const f = parseOptionalCharge(draftFee);
    const d = parseOptionalCharge(draftDiscount);
    const s = detail.summary;
    return (
      t !== s.tax_minor ||
      p !== s.tip_minor ||
      f !== s.fee_minor ||
      d !== s.discount_minor
    );
  });

  async function handleSaveCharges(e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onUpdateCharges || savingCharges) return;
    const tax_minor = parseOptionalCharge(draftTax);
    const tip_minor = parseOptionalCharge(draftTip);
    const fee_minor = parseOptionalCharge(draftFee);
    const discount_minor = parseOptionalCharge(draftDiscount);

    if (
      tax_minor === null ||
      tip_minor === null ||
      fee_minor === null ||
      discount_minor === null
    ) {
      errorNotice = {
        message: `Enter valid ${paidCurrencyInfo.code} amounts for charges.`,
      };
      return;
    }

    if (!chargesDirty) {
      extrasOpen = false;
      return;
    }

    savingCharges = true;
    try {
      const ok = await runMutation(async () => {
        await onUpdateCharges({ tax_minor, tip_minor, fee_minor, discount_minor });
        return true;
      }, 'Could not update charges.');
      if (ok) {
        extrasOpen = false;
      }
    } finally {
      savingCharges = false;
    }
  }

  function cancelCharges(): void {
    syncChargesDraft();
    extrasOpen = false;
  }
</script>

<div
  bind:this={rootEl}
  class={[
    'ei-sheet',
    variant === 'sheet' && 'ei-sheet-variant',
    !canAssignOthers && 'ei-mode-self',
    pendingCount > 0 && 'ei-busy',
  ]}
  style="--brush-dot:{brushDotColor};"
>
  <!-- Header -->
  {#if !hideHeader}
    <div class="ei-head">
      <div class={['ei-title-row', canAssignOthers && onGetShareLink && sharingAvailable && 'ei-has-share']}>
        <h2 class="ei-title" title={detail.expense.title}>{detail.expense.title}</h2>
        {#if canAssignOthers && onGetShareLink && sharingAvailable}
          <button
            type="button"
            class="ei-btn"
            disabled={preparingShare || resettingLink}
            onclick={handleShareClick}
          >
            <Icon name="share" size={13} />
            <span>{shareReady ? 'Tap to share' : 'Share'}</span>
          </button>
        {/if}
        {#if canAssignOthers && onCopyLink}
          <button
            type="button"
            class={['ei-btn', copiedLink && 'ei-btn-copied']}
            onclick={handleCopyLinkClick}
            aria-label="Copy share link"
          >
            <Icon name={copiedLink ? 'check' : 'link'} size={13} />
            <span>{copiedLink ? 'Copied' : 'Copy link'}</span>
          </button>
        {/if}
        {#if showOverflowMenu}
          <button
            bind:this={menuTriggerEl}
            type="button"
            class={['ei-btn', 'ei-btn-icon', menuOpen && 'ei-btn-active']}
            onclick={() => {
              if (menuOpen) closeMenu();
              else menuOpen = true;
            }}
            aria-label="More actions"
            aria-expanded={menuOpen}
            aria-haspopup="menu"
          >
            <Icon name="more-horizontal" size={14} />
          </button>
        {/if}
      </div>

      <div class="ei-total mono-num">
        {formatMinor(detail.summary.total_minor, paidCurrency)}
        {#if isForeignFx}
          <span class="ei-total-fx">
            ≈ {formatMinor(detail.summary.settle_total_minor, settleCurrency)}
          </span>
        {/if}
      </div>

      <div class="ei-meta">
        <span>{formatExpenseDate(detail.expense.expense_date)}</span>
        <span class="ei-dot-sep" aria-hidden="true">·</span>
        <span class="ei-paid-by">
          Paid by
          {#if payer}
            <span
              class="ei-av ei-av-on ei-av-xs"
              style={getMemberBadge(payer.id).style}
              aria-hidden="true"
            >
              {getMemberBadge(payer.id).initials}
            </span>
            <span class="ei-payer-name">{payer.display_name}</span>
          {:else}
            <span class="ei-payer-name">Unknown</span>
          {/if}
        </span>
        {#if detail.has_receipt && detail.receipt_id}
          <span class="ei-dot-sep" aria-hidden="true">·</span>
          <button
            type="button"
            class="ei-receipt-link"
            onclick={() => (receiptLightboxOpen = true)}
          >
            <Icon name="image" size={12} />
            <span>Receipt</span>
          </button>
        {/if}
      </div>

      {#if menuOpen && showOverflowMenu && !isNarrowViewport}
        <div bind:this={menuEl} class="ei-menu" role="menu">
          {@render overflowMenuItems()}
        </div>
      {/if}
    </div>
  {/if}

  <!-- Inline Error Notice -->
  {#if errorNotice}
    <div class="ei-error" role="alert">
      <Icon name="alert-circle" size={14} class="ei-error-ic" />
      <div class="ei-error-body">
        <span>{errorNotice.message}</span>
        {#if errorNotice.code}
          <span class="ei-error-code mono-num">{errorNotice.code}</span>
        {/if}
      </div>
      <button
        type="button"
        class="ei-error-dismiss"
        onclick={() => (errorNotice = null)}
        aria-label="Dismiss error"
      >
        <Icon name="x" size={12} />
      </button>
    </div>
  {/if}

  <!-- Sticky Brush Bar -->
  {#if canAssignOthers && brush}
    <div class="ei-brushbar" role="status">
      {#if brush.type === 'all'}
        <span class="ei-pill ei-pill-sm ei-pill-on">All {members.length}</span>
        <span class="ei-brush-who">Assigning <strong>everyone</strong></span>
      {:else if brushedMember}
        <span
          class="ei-av ei-av-on ei-av-sm"
          style={getMemberBadge(brushedMember.id).style}
          aria-hidden="true"
        >
          {getMemberBadge(brushedMember.id).initials}
        </span>
        <span class="ei-brush-who">
          Assigning <strong>{brushedMember.display_name}</strong>
        </span>
      {/if}
      <span class="ei-brush-muted">· tap any item</span>
      <span class="ei-spacer"></span>
      <button type="button" class="ei-btn ei-btn-sm" onclick={() => (brush = null)}>
        Done
      </button>
    </div>
  {/if}

  <!-- Line Items -->
  <div class="ei-items">
    {#each itemRows as row (row.item.id)}
      {#if row.isEditing}
        <form
          class="ei-add-form"
          onsubmit={(e) => handleEditItemSubmit(row.item, e)}
        >
          <div class="ei-add-grid">
            <input
              bind:this={editDescEl}
              type="text"
              class="ei-inp"
              placeholder="Item name"
              maxlength="120"
              bind:value={editDesc}
              aria-label="Item name"
            />
            <input
              type="text"
              class="ei-inp mono-num"
              inputmode="numeric"
              placeholder="Qty"
              bind:value={editQty}
              aria-label="Quantity"
            />
            <div class="ei-money">
              <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
              <input
                type="text"
                class="ei-inp mono-num"
                inputmode={moneyInputMode}
                placeholder={moneyPlaceholder}
                bind:value={editAmount}
                aria-label="Line total"
              />
            </div>
          </div>
          <div class="ei-add-actions">
            <span class="ei-add-hint">Enter to save · Esc to cancel</span>
            <button type="button" class="ei-btn ei-btn-sm" onclick={cancelEditItem}>
              Cancel
            </button>
            <button
              type="submit"
              class="ei-btn ei-btn-sm ei-btn-primary"
              disabled={submittingEditItem}
            >
              Save
            </button>
          </div>
        </form>
      {:else if !canAssignOthers}
        <!-- Clean Self-Claim Row (Thumb-Zone Right Check Circle) -->
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div
          class={[
            'ei-item',
            'ei-item-selfclaim',
            row.selfState === 'on' && 'ei-item-self-on',
            row.selfState === 'part' && 'ei-item-self-part',
          ]}
          role="button"
          tabindex="0"
          aria-pressed={row.selfState === 'on'}
          onclick={() => handleItemRowClick(row.item)}
          onkeydown={(e) => {
            if (e.target !== e.currentTarget) return;
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              handleItemRowClick(row.item);
            }
          }}
        >
          <div class="ei-sc-row">
            <div class="ei-sc-main">
              <div class="ei-sc-title-line">
                <span class="ei-sc-name">{row.item.description}</span>
                {#if row.isMulti}
                  <button
                    type="button"
                    class={['ei-qty', 'ei-qty-sc', row.isExpanded && 'ei-qty-open']}
                    aria-expanded={row.isExpanded}
                    aria-label="{row.isExpanded ? 'Collapse' : 'Expand'} {row.qty} units of {row.item.description}"
                    onclick={(e) => {
                      e.stopPropagation();
                      toggleExpandUnits(row.item.id);
                    }}
                  >
                    <span>{row.qtyLabel}</span>
                    <Icon name="chevron-down" size={12} class="ei-qty-chev" />
                  </button>
                {/if}
              </div>
              {#if row.selfSubtext}
                <div
                  class={[
                    'ei-sc-sub',
                    row.selfState !== 'off' && 'ei-sc-sub-active',
                  ]}
                >
                  {row.selfSubtext}
                </div>
              {/if}
            </div>

            <div class="ei-sc-right">
              <span class="ei-sc-amt mono-num">{row.formattedAmount}</span>
              {@render selfCheckCircle(row.selfState)}
            </div>
          </div>

          {#if row.isExpanded}
            <div class="ei-units ei-units-self">
              {#each row.units as unit (unit.unitIndex)}
                <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
                <div
                  class={[
                    'ei-unit',
                    'ei-unit-selfclaim',
                    unit.selfState === 'on' && 'ei-unit-self-on',
                  ]}
                  role="button"
                  tabindex="0"
                  aria-pressed={unit.selfState === 'on'}
                  onclick={(e) => {
                    e.stopPropagation();
                    handleUnitRowClick(row.item, unit.unitIndex);
                  }}
                  onkeydown={(e) => {
                    if (e.target !== e.currentTarget) return;
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault();
                      e.stopPropagation();
                      handleUnitRowClick(row.item, unit.unitIndex);
                    }
                  }}
                >
                  <span class="ei-unit-n mono-num">#{unit.unitIndex}</span>
                  <span
                    class={[
                      'ei-unit-sc-sub',
                      unit.selfState === 'on' && 'ei-sc-sub-active',
                    ]}
                  >
                    {unit.selfSubtext}
                  </span>
                  <div class="ei-sc-right">
                    <span class="ei-unit-amt mono-num">{unit.formattedAmount}</span>
                    {@render selfCheckCircle(unit.selfState)}
                  </div>
                </div>
              {/each}
            </div>
          {/if}
        </div>
      {:else}
        <!-- Organizer Item Row (Price Flush Right) -->
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div
          data-demo="ei-item-{row.item.id}"
          class={[
            'ei-item',
            row.isUnclaimed && !brush && 'ei-item-unc',
            Boolean(brush) && 'ei-item-brushable',
            row.brushState === 'on' && 'ei-item-brush-on',
            row.brushState === 'part' && 'ei-item-brush-part',
          ]}
          role={isInteractiveItemRow ? 'button' : undefined}
          tabindex={isInteractiveItemRow ? 0 : undefined}
          title={row.isUnclaimed && !brush && payer
            ? `Unclaimed parts rest on ${firstName(payer.display_name)}`
            : undefined}
          onclick={() => {
            if (isInteractiveItemRow) handleItemRowClick(row.item);
          }}
          onkeydown={(e) => {
            if (e.target !== e.currentTarget) return;
            if (isInteractiveItemRow && (e.key === 'Enter' || e.key === ' ')) {
              e.preventDefault();
              handleItemRowClick(row.item);
            }
          }}
        >
          <div class="ei-item-top">
            {#if row.isMulti}
              <button
                type="button"
                class={['ei-qty', row.isExpanded && 'ei-qty-open']}
                aria-expanded={row.isExpanded}
                aria-label="{row.isExpanded ? 'Collapse' : 'Expand'} {row.qty} units of {row.item.description}"
                onclick={(e) => {
                  e.stopPropagation();
                  toggleExpandUnits(row.item.id);
                }}
              >
                <span>{row.qtyLabel}</span>
                <Icon name="chevron-down" size={12} class="ei-qty-chev" />
              </button>
            {/if}

            <span class="ei-item-name" title={row.item.description}>
              {row.item.description}
            </span>

            {#if row.brushState === 'on'}
              <span class="ei-brush-check" aria-hidden="true">
                <Icon name="check" size={12} strokeWidth={2.4} />
              </span>
            {/if}

            <span class="ei-item-amt mono-num">{row.formattedAmount}</span>
          </div>

          <!-- Claimants strip + quiet right-aligned subtext & edit/delete actions -->
          <div class="ei-item-avs">
            {@render organizerStrip(row.item, null, row.scope, false)}
            {#if row.subtext || (!brush && (onUpdateItem || (onDeleteItem && detail.items.length > 1)))}
              <div class="ei-item-avs-right">
                {#if row.subtext}
                  <span class="ei-item-sub mono-num">{row.subtext}</span>
                {/if}
                {#if !brush && (onUpdateItem || (onDeleteItem && detail.items.length > 1))}
                  <div class="ei-item-actions">
                    {#if onUpdateItem}
                      <button
                        type="button"
                        class="ei-item-act"
                        aria-label="Edit {row.item.description}"
                        title="Edit item"
                        onclick={(e) => {
                          e.stopPropagation();
                          startEditItem(row.item);
                        }}
                      >
                        <Icon name="edit" size={12} />
                      </button>
                    {/if}
                    {#if onDeleteItem && detail.items.length > 1}
                      <button
                        type="button"
                        class="ei-item-x"
                        aria-label="Remove {row.item.description}"
                        title="Remove item"
                        onclick={(e) => {
                          e.stopPropagation();
                          handleDeleteItemClick(row.item);
                        }}
                      >
                        <Icon name="x" size={12} />
                      </button>
                    {/if}
                  </div>
                {/if}
              </div>
            {/if}
          </div>

          <!-- Expanded discrete units -->
          {#if row.isExpanded}
            <div class="ei-units">
              {#each row.units as unit (unit.unitIndex)}
                <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
                <div
                  class={[
                    'ei-unit',
                    Boolean(brush) && 'ei-unit-brushable',
                    unit.brushState === 'on' && 'ei-unit-brush-on',
                  ]}
                  role={isInteractiveItemRow ? 'button' : undefined}
                  tabindex={isInteractiveItemRow ? 0 : undefined}
                  onclick={(e) => {
                    e.stopPropagation();
                    if (isInteractiveItemRow) {
                      handleUnitRowClick(row.item, unit.unitIndex);
                    }
                  }}
                  onkeydown={(e) => {
                    if (e.target !== e.currentTarget) return;
                    if (isInteractiveItemRow && (e.key === 'Enter' || e.key === ' ')) {
                      e.preventDefault();
                      e.stopPropagation();
                      handleUnitRowClick(row.item, unit.unitIndex);
                    }
                  }}
                >
                  <span class="ei-unit-n mono-num">#{unit.unitIndex}</span>
                  <div class="ei-unit-avs">
                    {@render organizerStrip(row.item, unit.unitIndex, unit.scope, true)}
                  </div>
                  <span class="ei-unit-amt mono-num">{unit.formattedAmount}</span>
                </div>
              {/each}
            </div>
          {/if}
        </div>
      {/if}
    {/each}

    <!-- Inline Add Item -->
    {#if canAssignOthers && onAddItem}
      {#if addingItem}
        <form class="ei-add-form" onsubmit={handleAddItemSubmit}>
          <div class="ei-add-grid">
            <input
              bind:this={addDescEl}
              type="text"
              class="ei-inp"
              placeholder="Item name"
              maxlength="120"
              bind:value={addDesc}
              aria-label="Item name"
            />
            <input
              type="text"
              class="ei-inp mono-num"
              inputmode="numeric"
              placeholder="Qty"
              bind:value={addQty}
              aria-label="Quantity"
            />
            <div class="ei-money">
              <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
              <input
                type="text"
                class="ei-inp mono-num"
                inputmode={moneyInputMode}
                placeholder={moneyPlaceholder}
                bind:value={addAmount}
                aria-label="Line total"
              />
            </div>
          </div>
          <div class="ei-add-actions">
            <span class="ei-add-hint">{addItemHint}</span>
            <button type="button" class="ei-btn ei-btn-sm" onclick={cancelAddItem}>
              Cancel
            </button>
            <button
              type="submit"
              class="ei-btn ei-btn-sm ei-btn-primary"
              disabled={submittingAddItem}
            >
              Add
            </button>
          </div>
        </form>
      {:else}
        <button type="button" class="ei-add-btn" onclick={openAddItem}>
          <Icon name="plus" size={13} />
          <span>Add item</span>
        </button>
      {/if}
    {/if}
  </div>

  <!-- Collapsed Tax & Tip Row -->
  <div class={['ei-extras', extrasOpen && 'ei-extras-open']}>
    <button
      type="button"
      class="ei-extras-row"
      aria-expanded={extrasOpen}
      onclick={toggleExtras}
    >
      <span class="ei-extras-lbl">{extrasTitle}</span>
      {#if canAssignOthers}
        <Icon name="chevron-right" size={14} class="ei-extras-chev" />
      {/if}
      {#if extrasDetailLabel}
        <span class="ei-extras-detail">{extrasDetailLabel}</span>
      {/if}
      <span class="ei-spacer"></span>
      <span class="ei-extras-val mono-num">
        {formatMinor(detail.summary.extras_net_minor, paidCurrency, { signed: true })}
      </span>
      {#if !canAssignOthers}
        <span class="ei-right-slot" aria-hidden="true">
          <Icon name="chevron-right" size={14} class="ei-extras-chev" />
        </span>
      {/if}
    </button>

    {#if extrasOpen}
      {#if canAssignOthers && onUpdateCharges}
        <form class="ei-extras-form" onsubmit={handleSaveCharges}>
          <div class="ei-extras-grid">
            <div class="ei-field">
              <label for="ei-tax-{detail.expense.id}">Tax</label>
              <div class="ei-money">
                <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
                <input
                  bind:this={taxInputEl}
                  id="ei-tax-{detail.expense.id}"
                  type="text"
                  class="ei-inp mono-num"
                  inputmode={moneyInputMode}
                  placeholder={moneyPlaceholder}
                  bind:value={draftTax}
                  onkeydown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      cancelCharges();
                    }
                  }}
                />
              </div>
            </div>
            <div class="ei-field">
              <label for="ei-tip-{detail.expense.id}">Tip</label>
              <div class="ei-money">
                <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
                <input
                  id="ei-tip-{detail.expense.id}"
                  type="text"
                  class="ei-inp mono-num"
                  inputmode={moneyInputMode}
                  placeholder={moneyPlaceholder}
                  bind:value={draftTip}
                  onkeydown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      cancelCharges();
                    }
                  }}
                />
              </div>
            </div>
            <div class="ei-field">
              <label for="ei-fee-{detail.expense.id}">Fees</label>
              <div class="ei-money">
                <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
                <input
                  id="ei-fee-{detail.expense.id}"
                  type="text"
                  class="ei-inp mono-num"
                  inputmode={moneyInputMode}
                  placeholder={moneyPlaceholder}
                  bind:value={draftFee}
                  onkeydown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      cancelCharges();
                    }
                  }}
                />
              </div>
            </div>
            <div class="ei-field">
              <label for="ei-disc-{detail.expense.id}">Discount</label>
              <div class="ei-money">
                <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>−{currencySymbol}</span>
                <input
                  id="ei-disc-{detail.expense.id}"
                  type="text"
                  class="ei-inp mono-num ei-inp-disc"
                  inputmode={moneyInputMode}
                  placeholder={moneyPlaceholder}
                  bind:value={draftDiscount}
                  onkeydown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      cancelCharges();
                    }
                  }}
                />
              </div>
            </div>
          </div>
          <div class="ei-extras-actions">
            <button type="button" class="ei-btn ei-btn-sm" onclick={cancelCharges}>
              Cancel
            </button>
            <button
              type="submit"
              class="ei-btn ei-btn-sm ei-btn-primary"
              disabled={savingCharges || !chargesDirty}
            >
              {savingCharges ? 'Saving…' : 'Save'}
            </button>
          </div>
        </form>
      {:else}
        <div class="ei-extras-readonly">
          <div class="ei-ro-row">
            <span>Items subtotal</span>
            <span class="mono-num">
              {formatMinor(detail.summary.items_subtotal_minor, paidCurrency)}
            </span>
          </div>
          {#if detail.summary.tax_minor > 0}
            <div class="ei-ro-row">
              <span>Tax</span>
              <span class="mono-num">
                +{formatMinor(detail.summary.tax_minor, paidCurrency)}
              </span>
            </div>
          {/if}
          {#if detail.summary.tip_minor > 0}
            <div class="ei-ro-row">
              <span>Tip</span>
              <span class="mono-num">
                +{formatMinor(detail.summary.tip_minor, paidCurrency)}
              </span>
            </div>
          {/if}
          {#if detail.summary.fee_minor > 0}
            <div class="ei-ro-row">
              <span>Fees</span>
              <span class="mono-num">
                +{formatMinor(detail.summary.fee_minor, paidCurrency)}
              </span>
            </div>
          {/if}
          {#if detail.summary.discount_minor > 0}
            <div class="ei-ro-row">
              <span>Discount</span>
              <span class="mono-num">
                −{formatMinor(detail.summary.discount_minor, paidCurrency)}
              </span>
            </div>
          {/if}
        </div>
      {/if}
    {/if}
  </div>

  <!-- Merged People List (always expanded in organizer mode; collapsed toggle in self-claim mode) -->
  {#if canAssignOthers}
    <div class="ei-people" data-demo="ei-people">
      <div class="ei-people-head">
        <span class="ei-sec-label">People</span>
        <span class="ei-spacer"></span>
        <span class="ei-ph-hint">Tap to assign</span>
        <button
          type="button"
          class={['ei-pill', 'ei-pill-sm', brush?.type === 'all' && 'ei-pill-on']}
          aria-pressed={brush?.type === 'all'}
          onclick={toggleBrushAll}
        >
          Everyone
        </button>
      </div>

      {#each personRows as row (row.member.id)}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div
          class={[
            'ei-person',
            'ei-person-brushable',
            row.isBrushing && 'ei-person-brushing',
          ]}
          role="button"
          tabindex="0"
          title={row.isBrushing
            ? 'Stop assigning'
            : `Tap, then tap items to assign ${firstName(row.member.display_name)}`}
          onclick={() => toggleBrushMember(row.member.id)}
          onkeydown={(e) => {
            if (e.target !== e.currentTarget) return;
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              toggleBrushMember(row.member.id);
            }
          }}
        >
          <span class="ei-av ei-av-on ei-av-md" style={row.style} aria-hidden="true">
            {row.initials}
          </span>

          <div class="ei-who">
            <div class="ei-nm">
              <span class="ei-nm-text">{row.member.display_name}</span>
              {#if row.isYou}
                <span class="ei-you">(you)</span>
              {/if}
            </div>
            <div class="ei-sub">{row.subtext}</div>
          </div>

          <div class={['ei-amt', 'mono-num', row.isZero && 'ei-amt-zero']}>
            {row.formattedShare}
          </div>

          <div class="ei-act">
            {#if row.payState === 'payer'}
              <span class="ei-payer-tag">Paid by</span>
            {:else if row.payState === 'paid'}
              <span class="ei-paid-pill">
                <Icon name="check" size={11} strokeWidth={2.4} />
                <span>Paid</span>
              </span>
            {:else if row.payState === 'payable' && onSettleMember}
              <button
                type="button"
                class="ei-btn-pay"
                onclick={(e) => {
                  e.stopPropagation();
                  onSettleMember(row.member.id, row.remainingMinor);
                }}
              >
                Settle
              </button>
            {/if}
          </div>
        </div>
      {/each}
    </div>
  {:else}
    <div class={['ei-people-collapsible', peopleOpen && 'ei-people-open']}>
      <button
        type="button"
        class="ei-people-toggle"
        aria-expanded={peopleOpen}
        onclick={() => (peopleOpen = !peopleOpen)}
      >
        <span class="ei-people-toggle-lbl">Who’s in</span>
        <span class="ei-people-toggle-count">
          · {members.length} {members.length === 1 ? 'person' : 'people'}
        </span>
        <span class="ei-spacer"></span>
        <span class="ei-right-slot" aria-hidden="true">
          <Icon name="chevron-right" size={14} class="ei-people-chev" />
        </span>
      </button>

      {#if peopleOpen}
        <div class="ei-people-list-self">
          {#each personRows as row (row.member.id)}
            <div class="ei-person ei-person-self">
              <span class="ei-av ei-av-on ei-av-md" style={row.style} aria-hidden="true">
                {row.initials}
              </span>

              <div class="ei-who">
                <div class="ei-nm">
                  <span class="ei-nm-text">{row.member.display_name}</span>
                  {#if row.isYou}
                    <span class="ei-you">(you)</span>
                  {/if}
                  {#if row.payState === 'payer'}
                    <span class="ei-payer-tag-inline">Paid the bill</span>
                  {:else if row.payState === 'paid'}
                    <span class="ei-paid-pill-inline">
                      <Icon name="check" size={10} strokeWidth={2.5} />
                      <span>Paid</span>
                    </span>
                  {/if}
                </div>
                <div class="ei-sub">{row.subtext}</div>
              </div>

              <div class={['ei-amt', 'mono-num', row.isZero && 'ei-amt-zero']}>
                {row.formattedShare}
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</div>

{#snippet overflowMenuItems()}
  {#if onResetLink}
    <button
      type="button"
      class="ei-menu-item"
      role="menuitem"
      disabled={resettingLink || preparingShare}
      onclick={handleResetLinkClick}
    >
      <Icon name="refresh" size={14} />
      <span>
        Reset share link
        <small>The old link stops working</small>
      </span>
    </button>
  {/if}

  {#if onAddPerson}
    {#if onResetLink}
      <div class="ei-menu-sep"></div>
    {/if}
    {#if addingPerson}
      <form class="ei-menu-form" onsubmit={handleAddPersonSubmit}>
        <input
          bind:this={newPersonInputEl}
          type="text"
          class="ei-inp"
          placeholder="Name, e.g. Mia Chen"
          maxlength="60"
          bind:value={newPersonName}
          readonly={submittingPerson}
          aria-label="Person display name"
        />
        <button
          type="submit"
          class="ei-btn ei-btn-primary"
          disabled={submittingPerson || !newPersonName.trim()}
        >
          Add
        </button>
      </form>
    {:else}
      <button
        type="button"
        class="ei-menu-item"
        role="menuitem"
        onclick={openAddPerson}
      >
        <Icon name="user-plus" size={14} />
        <span>
          Add person
          <small>Appears as a new circle on every item</small>
        </span>
      </button>
    {/if}
  {/if}

  {#if onDeleteExpense}
    {#if onResetLink || onAddPerson}
      <div class="ei-menu-sep"></div>
    {/if}
    <button
      type="button"
      class="ei-menu-item ei-menu-danger"
      role="menuitem"
      disabled={deletingExpense}
      onclick={handleDeleteExpenseClick}
    >
      <Icon name="trash" size={14} />
      <span>
        {confirmDeleteExpense ? 'Confirm delete expense?' : 'Delete expense'}
        {#if confirmDeleteExpense}
          <small>Click again to permanently remove</small>
        {/if}
      </span>
    </button>
  {/if}
{/snippet}

{#snippet selfCheckCircle(state: 'on' | 'part' | 'off')}
  <span
    class={[
      'ei-sc-check',
      state === 'on' && 'ei-sc-check-on',
      state === 'part' && 'ei-sc-check-part',
    ]}
    aria-hidden="true"
  >
    {#if state === 'on'}
      <Icon name="check" size={13} strokeWidth={2.6} />
    {:else if state === 'part'}
      <svg class="ei-sc-half" viewBox="0 0 24 24" width="24" height="24">
        <circle cx="12" cy="12" r="10.25" fill="var(--bg-selected)" stroke="var(--focus-ring)" stroke-width="1.5" />
        <path d="M12 1.75 A10.25 10.25 0 0 0 12 22.25 Z" fill="var(--focus-ring)" />
      </svg>
    {/if}
  </span>
{/snippet}

<!-- Snippets for Smart Density Claimant Strips -->
{#snippet organizerStrip(
  item: ExpenseItem,
  unitIndex: number | null,
  scope: ScopeViewModel,
  compact: boolean,
)}
  <div class="ei-strip">
    {#if members.length <= 5}
      {#each scope.allMemberEntries as entry (entry.member.id)}
        {@render avatarButton(item, unitIndex, entry, compact)}
      {/each}
      <button
        type="button"
        data-demo="ei-claim-all"
        class={['ei-pill', compact && 'ei-pill-sm', scope.allOn && 'ei-pill-on']}
        aria-pressed={scope.allOn}
        title={scope.allOn
          ? `Clear everyone from ${scope.label}`
          : `Everyone shared ${scope.label}`}
        onclick={(e) => {
          e.stopPropagation();
          toggleAllClaim(item, unitIndex);
        }}
      >
        {#if scope.allOn}
          <Icon name="check" size={11} strokeWidth={2.4} />
          <span>All {members.length}</span>
        {:else}
          <span>All</span>
        {/if}
      </button>
    {:else if scope.allOn}
      <button
        type="button"
        class={['ei-pill', 'ei-pill-on', compact && 'ei-pill-sm']}
        aria-pressed={true}
        title="Clear everyone from {scope.label}"
        onclick={(e) => {
          e.stopPropagation();
          toggleAllClaim(item, unitIndex);
        }}
      >
        <Icon name="check" size={11} strokeWidth={2.4} />
        <span>All {members.length}</span>
      </button>
      <button
        type="button"
        class={[
          'ei-av',
          'ei-av-plus',
          compact && 'ei-av-sm',
          scope.pickerOpen && 'ei-av-plus-open',
        ]}
        aria-label="Choose who had {scope.label}"
        aria-expanded={scope.pickerOpen}
        title="Choose people"
        onclick={(e) => {
          e.stopPropagation();
          openPicker(item.id, unitIndex, e.currentTarget);
        }}
      >
        <Icon name="plus" size={compact ? 11 : 12} />
      </button>
    {:else if scope.singleExcluded}
      <button
        type="button"
        class={['ei-pill', 'ei-pill-except', compact && 'ei-pill-sm']}
        title="Everyone except {scope.singleExcluded.member.display_name}. Tap to adjust"
        onclick={(e) => {
          e.stopPropagation();
          openPicker(item.id, unitIndex, e.currentTarget);
        }}
      >
        <span>All except</span>
        <span class="ei-av ei-av-off ei-ex-av" style={scope.singleExcluded.style}>
          {scope.singleExcluded.initials}
        </span>
        <span class="ei-ex-name">{scope.singleExcluded.firstName}</span>
      </button>
      <button
        type="button"
        class={['ei-pill', compact && 'ei-pill-sm']}
        aria-pressed={false}
        title="Everyone shared {scope.label}"
        onclick={(e) => {
          e.stopPropagation();
          toggleAllClaim(item, unitIndex);
        }}
      >
        <span>All</span>
      </button>
      <button
        type="button"
        class={[
          'ei-av',
          'ei-av-plus',
          compact && 'ei-av-sm',
          scope.pickerOpen && 'ei-av-plus-open',
        ]}
        aria-label="Choose who had {scope.label}"
        aria-expanded={scope.pickerOpen}
        title="Choose people"
        onclick={(e) => {
          e.stopPropagation();
          openPicker(item.id, unitIndex, e.currentTarget);
        }}
      >
        <Icon name="plus" size={compact ? 11 : 12} />
      </button>
    {:else}
      {#each scope.shownClaimedEntries as entry (entry.member.id)}
        {@render avatarButton(item, unitIndex, entry, compact)}
      {/each}
      {#if scope.extraClaimedCount > 0}
        <button
          type="button"
          class={['ei-av', 'ei-av-more', 'mono-num', compact && 'ei-av-sm']}
          title="{scope.extraClaimedCount} more · tap to see everyone"
          onclick={(e) => {
            e.stopPropagation();
            openPicker(item.id, unitIndex, e.currentTarget);
          }}
        >
          +{scope.extraClaimedCount}
        </button>
      {/if}
      <button
        type="button"
        class={['ei-pill', compact && 'ei-pill-sm']}
        aria-pressed={false}
        title="Everyone shared {scope.label}"
        onclick={(e) => {
          e.stopPropagation();
          toggleAllClaim(item, unitIndex);
        }}
      >
        <span>All</span>
      </button>
      <button
        type="button"
        class={[
          'ei-av',
          'ei-av-plus',
          compact && 'ei-av-sm',
          scope.pickerOpen && 'ei-av-plus-open',
        ]}
        aria-label="Choose who had {scope.label}"
        aria-expanded={scope.pickerOpen}
        title="Choose people"
        onclick={(e) => {
          e.stopPropagation();
          openPicker(item.id, unitIndex, e.currentTarget);
        }}
      >
        <Icon name="plus" size={compact ? 11 : 12} />
      </button>
    {/if}
  </div>
{/snippet}

{#snippet avatarButton(
  item: ExpenseItem,
  unitIndex: number | null,
  entry: ScopeAvatarEntry,
  compact: boolean,
)}
  <button
    type="button"
    data-demo="ei-claim-{entry.member.id}"
    class={[
      'ei-av',
      entry.state === 'on' && 'ei-av-on',
      entry.state === 'off' && 'ei-av-off',
      entry.state === 'part' && 'ei-av-part',
      compact && 'ei-av-sm',
      entry.isMe && 'ei-av-me',
    ]}
    style={entry.style}
    title={entry.title}
    aria-label={entry.title}
    aria-pressed={entry.state === 'on'}
    onclick={(e) => {
      e.stopPropagation();
      toggleMemberClaim(item, entry.member.id, unitIndex);
    }}
  >
    <span>{entry.initials}</span>
    {#if entry.state === 'part'}
      <svg class="ei-av-arc" viewBox="0 0 30 30" aria-hidden="true">
        <circle class="ei-arc-track" cx="15" cy="15" r={ARC_RADIUS} />
        <circle
          class="ei-arc-fill"
          cx="15"
          cy="15"
          r={ARC_RADIUS}
          stroke-dasharray={entry.arcDasharray}
        />
      </svg>
      <span class="ei-av-frac mono-num">{entry.count}/{entry.scopeQty}</span>
    {/if}
  </button>
{/snippet}

<!-- Portaled Mobile Overflow Menu Bottom Sheet (< 640px) -->
{#if menuOpen && showOverflowMenu && isNarrowViewport}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div {@attach portal} class="ei-sheet-backdrop" onclick={menuOverlay.requestClose}></div>
  <div
    {@attach portal}
    bind:this={menuEl}
    class="ei-menu ei-menu-sheet"
    role="menu"
    aria-label="More actions"
  >
    <div class="ei-sheet-handle" aria-hidden="true"><span></span></div>
    {@render overflowMenuItems()}
  </div>
{/if}

<!-- Portaled Member Picker Popover (Desktop) / Bottom Sheet (< 640px) -->
{#if picker && pickerTarget}
  {#if isNarrowViewport}
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div {@attach portal} class="ei-sheet-backdrop" onclick={() => (picker = null)}></div>
  {/if}
  <div
    {@attach portal}
    bind:this={pickerEl}
    class={[
      'ei-picker',
      pickerPlacedAbove && !isNarrowViewport && 'ei-picker-above',
      isNarrowViewport && 'ei-picker-sheet',
    ]}
    style={isNarrowViewport ? '' : pickerStyle}
    role="dialog"
    tabindex="-1"
    aria-label="Who had {pickerTarget.label}"
  >
    {#if isNarrowViewport}
      <div class="ei-sheet-handle" aria-hidden="true"><span></span></div>
    {/if}
    <div class="ei-pk-head">
      <span class="ei-pk-title" title={pickerTarget.label}>{pickerTarget.label}</span>
      <button
        type="button"
        class="ei-pk-link"
        onclick={() =>
          pickerTarget &&
          setScopeClaims(pickerTarget.item, [], pickerTarget.unitIndex, { all: true })}
      >
        All
      </button>
      <span class="ei-pk-dot" aria-hidden="true">·</span>
      <button
        type="button"
        class="ei-pk-link"
        onclick={() =>
          pickerTarget && setScopeClaims(pickerTarget.item, [], pickerTarget.unitIndex)}
      >
        Clear
      </button>
    </div>
    <div class="ei-pk-list">
      {#each pickerTarget.rows as row (row.member.id)}
        <button
          type="button"
          class={['ei-pk-row', row.state === 'off' && 'ei-pk-row-off']}
          role="menuitemcheckbox"
          aria-checked={row.state === 'on'}
          onclick={() =>
            pickerTarget &&
            toggleMemberClaim(pickerTarget.item, row.member.id, pickerTarget.unitIndex)}
        >
          <span
            class={[
              'ei-av',
              'ei-av-sm',
              row.state !== 'off' ? 'ei-av-on' : 'ei-av-off',
            ]}
            style={row.style}
            aria-hidden="true"
          >
            {row.initials}
          </span>
          <span class="ei-pk-name">{row.member.display_name}</span>
          {#if row.state === 'part'}
            <span class="ei-pk-frac mono-num">{row.count}/{row.scopeQty}</span>
          {/if}
          <span class="ei-pk-check" aria-hidden="true">
            {#if row.state === 'on'}
              <Icon name="check" size={13} strokeWidth={2.4} />
            {/if}
          </span>
        </button>
      {/each}
    </div>
  </div>
{/if}

<!-- Receipt Lightbox -->
{#if receiptLightboxOpen && detail.receipt_id}
  <div
    {@attach portal}
    class="ei-lightbox-backdrop"
    data-lightbox-open="true"
    role="dialog"
    aria-modal="true"
    aria-label="Receipt photo"
    tabindex="-1"
    onclick={(e) => {
      if (e.target === e.currentTarget) receiptLightboxOpen = false;
    }}
    onkeydown={(e) => {
      if (e.key === 'Escape') receiptLightboxOpen = false;
    }}
  >
    <div class="ei-lightbox-frame">
      <button
        type="button"
        class="ei-lightbox-close"
        aria-label="Close receipt preview"
        onclick={() => (receiptLightboxOpen = false)}
      >
        <Icon name="x" size={16} />
      </button>
      <img
        src={api.receipts.getImageUrl(detail.receipt_id)}
        alt="Receipt for {detail.expense.title}"
        class="ei-lightbox-img"
      />
    </div>
  </div>
{/if}

<style>
  .ei-sheet {
    display: flex;
    flex-direction: column;
    min-height: 0;
    color: var(--ink-primary);
    background: var(--bg-canvas);
  }

  .ei-spacer {
    flex: 1;
    min-width: 4px;
  }

  /* ---------- Header ---------- */
  .ei-head {
    padding: 16px 18px 14px;
    border-bottom: 1px solid var(--border-hairline);
    position: relative;
  }

  .ei-sheet-variant .ei-head {
    padding-top: 14px;
  }

  .ei-title-row {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .ei-title {
    font-size: 15px;
    font-weight: 600;
    line-height: 1.3;
    flex: 1;
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  /* Phone: Share and Copy link would squeeze the title, so it takes its own line */
  @media (max-width: 639px) {
    .ei-title-row.ei-has-share {
      flex-wrap: wrap;
    }

    .ei-has-share .ei-title {
      flex-basis: 100%;
    }
  }

  .ei-total {
    font-size: 24px;
    font-weight: 600;
    letter-spacing: -0.02em;
    margin-top: 8px;
    line-height: 1.15;
    display: flex;
    align-items: baseline;
    gap: 8px;
    flex-wrap: wrap;
  }

  .ei-total-fx {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  .ei-meta {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--ink-secondary);
    font-size: 12px;
    margin-top: 5px;
    flex-wrap: wrap;
  }

  .ei-dot-sep {
    color: var(--ink-muted);
  }

  .ei-paid-by {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }

  .ei-payer-name {
    color: var(--ink-primary);
    font-weight: 500;
  }

  .ei-receipt-link {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    color: var(--ink-secondary);
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    transition: background var(--dur-fast) var(--ease-out), color var(--dur-fast);
  }

  .ei-receipt-link:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  /* ---------- Buttons ---------- */
  .ei-btn {
    height: 28px;
    padding: 0 10px;
    border-radius: 6px;
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    font-size: 12px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    white-space: nowrap;
    color: var(--ink-primary);
    flex-shrink: 0;
    transition:
      background var(--dur-fast) var(--ease-out),
      border-color var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast) var(--ease-out);
  }

  .ei-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .ei-btn:active:not(:disabled) {
    transform: scale(0.97);
  }

  .ei-btn-sm {
    height: 26px;
    padding: 0 9px;
    font-size: 12px;
  }

  .ei-btn-icon {
    width: 28px;
    padding: 0;
  }

  .ei-btn-active {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .ei-btn-copied {
    color: var(--pos-ink);
    border-color: var(--pos-border);
    background: var(--pos-bg);
  }

  .ei-btn-copied:hover:not(:disabled) {
    color: var(--pos-ink);
    border-color: var(--pos-border);
    background: var(--pos-bg);
  }

  .ei-btn-primary {
    background: var(--action-primary);
    color: var(--ink-inverse);
    border-color: var(--action-primary);
  }

  .ei-btn-primary:hover:not(:disabled) {
    background: var(--action-primary-hover);
    border-color: var(--action-primary-hover);
  }

  /* ---------- Overflow Menu ---------- */
  .ei-menu {
    position: absolute;
    right: 14px;
    top: 46px;
    width: 236px;
    background: var(--bg-elevated);
    border: 1px solid var(--border-hairline);
    border-radius: 10px;
    box-shadow: var(--shadow-popover);
    padding: 4px;
    z-index: var(--z-popover);
    animation: ei-menu-in 150ms var(--ease-out);
    transform-origin: top right;
  }

  @keyframes ei-menu-in {
    from {
      opacity: 0;
      transform: scale(0.96) translateY(-3px);
    }
    to {
      opacity: 1;
      transform: none;
    }
  }

  .ei-menu-item {
    display: flex;
    align-items: center;
    gap: 9px;
    width: 100%;
    min-height: 32px;
    padding: 6px 8px;
    border-radius: 6px;
    font-size: 12.5px;
    text-align: left;
    color: var(--ink-primary);
    transition: background var(--dur-fast) var(--ease-out), color var(--dur-fast);
  }

  .ei-menu-item:hover:not(:disabled) {
    background: var(--bg-hover);
  }

  .ei-menu-item small {
    display: block;
    font-size: 11px;
    color: var(--ink-muted);
    margin-top: 1px;
  }

  .ei-menu-danger:hover:not(:disabled) {
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  .ei-menu-danger:hover:not(:disabled) small {
    color: var(--neg-ink);
    opacity: 0.85;
  }

  .ei-menu-sep {
    height: 1px;
    background: var(--border-hairline);
    margin: 4px;
  }

  .ei-menu-form {
    display: flex;
    gap: 6px;
    padding: 6px;
  }

  /* ---------- Inline Error Notice ---------- */
  .ei-error {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    margin: 10px 14px 2px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    color: var(--neg-ink);
    font-size: 12px;
    line-height: 1.4;
    animation: ei-unfold 180ms var(--ease-out);
  }

  .ei-error-body {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .ei-error-code {
    font-size: 10px;
    padding: 1px 5px;
    border-radius: 4px;
    border: 1px solid var(--neg-border);
    background: rgba(255, 255, 255, 0.7);
  }

  .ei-error-dismiss {
    width: 20px;
    height: 20px;
    border-radius: 4px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--neg-ink);
    flex-shrink: 0;
  }

  .ei-error-dismiss:hover {
    background: rgba(225, 29, 72, 0.1);
  }

  /* ---------- Sticky Brush Bar ---------- */
  .ei-brushbar {
    position: sticky;
    top: 0;
    z-index: 20;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 14px 8px 18px;
    min-width: 0;
    background: var(--bg-selected);
    border-bottom: 1px solid var(--border-selected);
    font-size: 12.5px;
    color: var(--ink-primary);
    animation: ei-unfold 200ms var(--ease-out);
  }

  .ei-brush-who {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }

  .ei-brush-who strong {
    font-weight: 600;
  }

  .ei-brush-muted {
    color: var(--ink-secondary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
    flex-shrink: 2;
  }

  /* ---------- Avatars ---------- */
  .ei-av {
    --size: 28px;
    position: relative;
    width: var(--size);
    height: var(--size);
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    font-size: 10px;
    font-weight: 600;
    letter-spacing: 0.01em;
    line-height: 1;
    user-select: none;
    -webkit-user-select: none;
    transition:
      background var(--dur-normal) var(--ease-out),
      border-color var(--dur-normal) var(--ease-out),
      color var(--dur-normal) var(--ease-out),
      transform var(--dur-fast) var(--ease-out),
      box-shadow var(--dur-normal) var(--ease-out);
  }

  .ei-av-on {
    background: var(--av-bg);
    color: var(--av-ink);
    border: 1.5px var(--av-border, solid) var(--av-ring);
  }

  .ei-av-off {
    background: var(--bg-canvas);
    color: var(--ink-muted);
    border: 1px solid var(--border-hairline);
  }

  button.ei-av-off:hover {
    border-color: var(--av-ring);
    color: var(--av-ink);
  }

  button.ei-av-on:hover {
    border-color: var(--av-dot);
  }

  button.ei-av:active {
    transform: scale(0.9);
  }

  .ei-av-part {
    background: color-mix(in srgb, var(--av-bg) 70%, #ffffff);
    color: var(--av-ink);
    border: 1px solid transparent;
  }

  .ei-av-arc {
    position: absolute;
    left: -1px;
    top: -1px;
    width: calc(100% + 2px);
    height: calc(100% + 2px);
    transform: rotate(-90deg);
    pointer-events: none;
    overflow: visible;
  }

  .ei-av-arc circle {
    fill: none;
    stroke-width: 2;
  }

  .ei-arc-track {
    stroke: var(--av-ring);
    stroke-dasharray: 2 2.4;
  }

  .ei-arc-fill {
    stroke: var(--av-dot);
    stroke-linecap: round;
    transition: stroke-dasharray var(--dur-normal) var(--ease-out);
  }

  .ei-av-frac {
    position: absolute;
    right: -7px;
    bottom: -5px;
    font-size: 8.5px;
    font-weight: 600;
    line-height: 12px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-full);
    padding: 0 3px;
    color: var(--av-ink);
  }

  .ei-av-me::after {
    content: '';
    position: absolute;
    left: 50%;
    bottom: -6px;
    width: 4px;
    height: 4px;
    margin-left: -2px;
    border-radius: 50%;
    background: var(--focus-ring);
  }

  .ei-av-sm {
    --size: 24px;
    font-size: 9px;
  }

  .ei-av-xs {
    --size: 20px;
    font-size: 7.5px;
    letter-spacing: 0;
    border-width: 1px;
  }

  .ei-av-md {
    --size: 30px;
    font-size: 10.5px;
  }

  .ei-av-plus {
    background: var(--bg-canvas);
    color: var(--ink-muted);
    border: 1px dashed var(--border-strong);
  }

  .ei-av-plus:hover {
    color: var(--ink-primary);
    border-style: solid;
    background: var(--bg-hover);
  }

  .ei-av-plus-open {
    color: var(--ink-primary);
    border-style: solid;
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .ei-av-more {
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    border: 1px solid var(--border-hairline);
    font-size: 10px;
  }

  button.ei-av-more:hover {
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  /* ---------- Pills & Strip ---------- */
  .ei-strip {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    min-width: 0;
  }

  .ei-pill {
    height: 26px;
    padding: 0 10px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    display: inline-flex;
    align-items: center;
    gap: 5px;
    white-space: nowrap;
    flex-shrink: 0;
    user-select: none;
    -webkit-user-select: none;
    transition:
      background var(--dur-fast) var(--ease-out),
      border-color var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast) var(--ease-out);
  }

  button.ei-pill:hover {
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  button.ei-pill:active {
    transform: scale(0.95);
  }

  .ei-pill-on {
    background: var(--bg-selected);
    border-color: #bfdbfe;
    color: #1d4ed8;
  }

  button.ei-pill-on:hover {
    border-color: #93c5fd;
    color: #1e40af;
  }

  .ei-pill-sm {
    height: 22px;
    padding: 0 8px;
    font-size: 11px;
    gap: 4px;
  }

  .ei-pill-except {
    color: var(--ink-primary);
    padding-left: 10px;
    padding-right: 6px;
    gap: 5px;
  }

  .ei-pill-except .ei-ex-av {
    --size: 18px;
    font-size: 7.5px;
  }

  .ei-pill-sm.ei-pill-except .ei-ex-av {
    --size: 16px;
    font-size: 7px;
  }

  .ei-ex-name {
    color: var(--ink-muted);
    text-decoration: line-through;
    text-decoration-color: var(--border-strong);
  }

  /* ---------- Line Items ---------- */
  .ei-items {
    padding: 6px 8px 4px;
  }

  .ei-mode-self .ei-items {
    padding: 0;
  }

  .ei-item {
    position: relative;
    padding: 10px 10px 11px;
    border-radius: 8px;
    transition: background var(--dur-fast) var(--ease-out);
  }

  .ei-item:hover {
    background: var(--bg-sidebar);
  }

  .ei-item-unc::before {
    content: '';
    position: absolute;
    left: 1px;
    top: 12px;
    height: 16px;
    width: 2px;
    border-radius: 2px;
    background: var(--border-strong);
  }

  /* Self-claim mode rows: native mobile sheet feel */
  .ei-item-selfclaim {
    padding: 0;
    border-radius: 0;
    cursor: pointer;
    user-select: none;
    -webkit-user-select: none;
    border-bottom: 1px solid var(--border-subtle);
    -webkit-tap-highlight-color: transparent;
  }

  .ei-item-selfclaim:last-child {
    border-bottom: none;
  }

  .ei-item-selfclaim:hover {
    background: var(--bg-sidebar);
  }

  .ei-item-selfclaim:active {
    background: var(--bg-hover);
  }

  .ei-item-self-on,
  .ei-item-self-part {
    background: color-mix(in srgb, var(--bg-selected) 46%, transparent);
  }

  .ei-item-self-on:hover,
  .ei-item-self-part:hover {
    background: color-mix(in srgb, var(--bg-selected) 78%, transparent);
  }

  .ei-sc-row {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 58px;
    padding: 11px 18px;
  }

  .ei-sc-main {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  .ei-sc-title-line {
    display: flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
  }

  .ei-sc-name {
    font-size: 15px;
    font-weight: 500;
    line-height: 1.3;
    color: var(--ink-primary);
    min-width: 0;
    overflow: hidden;
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
  }

  .ei-sc-sub {
    font-size: 12.5px;
    line-height: 1.3;
    color: var(--ink-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-sc-sub-active {
    color: #2563eb;
  }

  .ei-sc-right {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-shrink: 0;
    margin-left: auto;
  }

  .ei-sc-amt {
    font-size: 14.5px;
    font-weight: 500;
    color: var(--ink-primary);
    text-align: right;
  }

  .ei-sc-check {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    border: 1.5px solid var(--border-strong);
    background: var(--bg-canvas);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    color: var(--ink-inverse);
    transition:
      background var(--dur-fast) var(--ease-out),
      border-color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast) var(--ease-out);
  }

  .ei-sc-check-on {
    background: var(--focus-ring);
    border-color: var(--focus-ring);
  }

  .ei-sc-check-part {
    border: none;
    background: transparent;
  }

  .ei-sc-half {
    display: block;
    width: 24px;
    height: 24px;
  }

  .ei-item-brushable {
    cursor: pointer;
    user-select: none;
    -webkit-user-select: none;
  }

  .ei-item-brushable .ei-strip,
  .ei-unit-brushable .ei-strip {
    pointer-events: none;
  }

  .ei-item-brushable:hover {
    background: var(--bg-selected);
  }

  .ei-item-brush-on::after,
  .ei-item-brush-part::after {
    content: '';
    position: absolute;
    left: 1px;
    top: 10px;
    bottom: 10px;
    width: 3px;
    border-radius: 2px;
    background: var(--brush-dot);
  }

  .ei-item-brush-part::after {
    opacity: 0.4;
  }

  .ei-brush-check {
    color: var(--brush-dot);
    display: inline-flex;
    margin-left: -2px;
    flex-shrink: 0;
  }

  .ei-item-top {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 20px;
  }

  .ei-item-name {
    flex: 1;
    min-width: 0;
    font-weight: 500;
    font-size: 13.5px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-item-amt {
    font-size: 13px;
    font-weight: 500;
    flex-shrink: 0;
    text-align: right;
  }

  .ei-qty {
    height: 22px;
    padding: 0 4px 0 6px;
    border-radius: 6px;
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    font-family: var(--font-mono);
    font-size: 11.5px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    gap: 2px;
    color: var(--ink-secondary);
    flex-shrink: 0;
    transition:
      border-color var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out),
      background var(--dur-fast) var(--ease-out);
  }

  .ei-qty-sc {
    height: 26px;
    padding: 0 6px 0 8px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
    font-size: 11.5px;
  }

  .ei-qty:hover {
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .ei-qty :global(.ei-qty-chev) {
    transition: transform var(--dur-normal) var(--ease-out);
  }

  .ei-qty-open {
    background: var(--bg-subtle);
    color: var(--ink-primary);
  }

  .ei-qty-open :global(.ei-qty-chev) {
    transform: rotate(180deg);
  }

  .ei-item-avs {
    display: flex;
    gap: 6px;
    margin-top: 8px;
    align-items: center;
    flex-wrap: wrap;
  }

  .ei-item-avs-right {
    margin-left: auto;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }

  .ei-item-sub {
    font-size: 11.5px;
    color: var(--ink-muted);
    white-space: nowrap;
  }

  .ei-item-actions {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    flex-shrink: 0;
  }

  .ei-item-act,
  .ei-item-x {
    width: 24px;
    height: 24px;
    border-radius: 5px;
    color: var(--ink-muted);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }

  .ei-item-act:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ei-item-x:hover {
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  @media (hover: hover) and (min-width: 640px) {
    .ei-item-actions {
      max-width: 0;
      opacity: 0;
      overflow: hidden;
      margin-left: 0;
      transition:
        max-width 160ms var(--ease-out),
        opacity 140ms var(--ease-out),
        margin-left 160ms var(--ease-out);
    }

    .ei-item:hover .ei-item-actions,
    .ei-item:focus-within .ei-item-actions {
      max-width: 56px;
      opacity: 1;
      margin-left: 4px;
    }
  }

  /* ---------- Discrete Units ---------- */
  .ei-units {
    margin: 8px 0 0 9px;
    padding-left: 11px;
    border-left: 1px solid var(--border-hairline);
    display: flex;
    flex-direction: column;
    gap: 2px;
    animation: ei-unfold 200ms var(--ease-out);
  }

  .ei-units-self {
    margin: 0;
    padding: 2px 0 6px;
    border-left: none;
    background: color-mix(in srgb, var(--bg-sidebar) 65%, var(--bg-canvas));
    border-top: 1px solid var(--border-subtle);
    gap: 0;
  }

  @keyframes ei-unfold {
    from {
      opacity: 0;
      transform: translateY(-4px);
    }
    to {
      opacity: 1;
      transform: none;
    }
  }

  .ei-unit {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 5px 0 5px 6px;
    border-radius: 6px;
    transition: background var(--dur-fast) var(--ease-out);
  }

  .ei-unit:hover {
    background: var(--bg-hover);
  }

  .ei-unit-selfclaim {
    min-height: 44px;
    padding: 8px 18px 8px 30px;
    border-radius: 0;
    gap: 10px;
    cursor: pointer;
    user-select: none;
    -webkit-user-select: none;
    -webkit-tap-highlight-color: transparent;
  }

  .ei-unit-selfclaim:hover {
    background: var(--bg-hover);
  }

  .ei-unit-self-on {
    background: color-mix(in srgb, var(--bg-selected) 55%, transparent);
  }

  .ei-unit-sc-sub {
    flex: 1;
    min-width: 0;
    font-size: 13px;
    color: var(--ink-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-unit-brushable {
    cursor: pointer;
    user-select: none;
    -webkit-user-select: none;
  }

  .ei-unit-brushable:hover {
    background: var(--bg-selected);
  }

  .ei-unit-brush-on .ei-unit-n {
    color: var(--brush-dot);
    font-weight: 600;
  }

  .ei-unit-n {
    font-size: 12px;
    color: var(--ink-muted);
    width: 24px;
    flex-shrink: 0;
  }

  .ei-unit-avs {
    display: flex;
    gap: 5px;
    flex-wrap: wrap;
    min-width: 0;
  }

  .ei-unit-amt {
    margin-left: auto;
    font-size: 13px;
    color: var(--ink-secondary);
    flex-shrink: 0;
    text-align: right;
  }

  .ei-unit-selfclaim .ei-unit-amt {
    margin-left: 0;
    font-size: 13.5px;
    color: var(--ink-primary);
  }

  /* ---------- Inline Add / Edit Form ---------- */
  .ei-add-btn {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--ink-secondary);
    font-size: 12.5px;
    font-weight: 500;
    padding: 8px 10px;
    border-radius: 8px;
    width: 100%;
    transition: background var(--dur-fast) var(--ease-out), color var(--dur-fast);
  }

  .ei-add-btn:hover {
    background: var(--bg-sidebar);
    color: var(--ink-primary);
  }

  .ei-add-form {
    padding: 8px 10px 10px;
    border-radius: 8px;
    background: var(--bg-sidebar);
    border: 1px solid var(--border-subtle);
    margin: 4px 0;
    animation: ei-unfold 180ms var(--ease-out);
  }

  .ei-add-grid {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 54px minmax(96px, min-content);
    gap: 6px;
  }

  .ei-add-actions {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-top: 8px;
  }

  .ei-add-hint {
    font-size: 11.5px;
    color: var(--ink-muted);
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-inp {
    height: 30px;
    width: 100%;
    border: 1px solid var(--border-hairline);
    border-radius: 6px;
    padding: 0 8px;
    background: var(--bg-canvas);
    color: var(--ink-primary);
    outline: none;
    font-size: 12.5px;
    transition:
      border-color var(--dur-fast) var(--ease-out),
      box-shadow var(--dur-fast) var(--ease-out);
  }

  .ei-inp:focus {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .ei-inp::placeholder {
    color: var(--ink-muted);
  }

  .ei-money {
    position: relative;
  }

  .ei-money-pre {
    position: absolute;
    left: 8px;
    top: 50%;
    transform: translateY(-50%);
    color: var(--ink-muted);
    font-family: var(--font-mono);
    font-size: 11.5px;
    pointer-events: none;
  }

  /* Clear of the symbol, whatever its length, with room for 12345.67 after it. */
  .ei-money .ei-inp {
    --pad-left: max(var(--ei-money-pad, 24px), calc(var(--ei-symbol-width, 0px) + 13px));
    padding-left: var(--pad-left);
    min-width: calc(var(--pad-left) + 8ch + 10px);
  }

  .ei-money .ei-inp-disc {
    --ei-money-pad: 30px;
  }

  /* ---------- Tax & Tip Row ---------- */
  .ei-extras {
    border-top: 1px solid var(--border-hairline);
  }

  .ei-extras-row {
    display: flex;
    align-items: center;
    width: 100%;
    min-height: 44px;
    padding: 11px 18px;
    gap: 8px;
    color: var(--ink-secondary);
    text-align: left;
    transition: background var(--dur-fast) var(--ease-out);
  }

  .ei-mode-self .ei-extras-row {
    gap: 12px;
    min-height: 52px;
  }

  .ei-right-slot {
    width: 24px;
    height: 24px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    color: var(--ink-muted);
  }

  .ei-extras-row:hover {
    background: var(--bg-sidebar);
  }

  .ei-extras-lbl {
    color: var(--ink-primary);
    font-weight: 500;
    font-size: 13px;
    white-space: nowrap;
  }

  .ei-mode-self .ei-extras-lbl,
  .ei-mode-self .ei-extras-val {
    font-size: 14px;
  }

  .ei-extras-detail {
    font-size: 11.5px;
    color: var(--ink-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }

  .ei-extras-val {
    color: var(--ink-primary);
    font-weight: 500;
    font-size: 13px;
    white-space: nowrap;
    text-align: right;
  }

  .ei-extras-row :global(.ei-extras-chev) {
    color: var(--ink-muted);
    transition: transform var(--dur-normal) var(--ease-out);
  }

  .ei-extras-open .ei-extras-row :global(.ei-extras-chev) {
    transform: rotate(90deg);
  }

  .ei-extras-form {
    padding: 2px 18px 14px;
    animation: ei-unfold 180ms var(--ease-out);
  }

  .ei-extras-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px 12px;
  }

  .ei-field label {
    display: block;
    font-size: 11px;
    color: var(--ink-muted);
    margin-bottom: 4px;
    font-weight: 500;
  }

  .ei-extras-actions {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
    margin-top: 10px;
  }

  .ei-extras-readonly {
    padding: 2px 18px 14px;
    display: flex;
    flex-direction: column;
    gap: 5px;
    font-size: 12px;
    color: var(--ink-secondary);
    animation: ei-unfold 180ms var(--ease-out);
  }

  .ei-ro-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  /* ---------- Merged People List ---------- */
  .ei-people {
    border-top: 1px solid var(--border-hairline);
    padding: 12px 8px 14px;
  }

  .ei-people-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 10px 6px;
    min-width: 0;
  }

  .ei-sec-label {
    font-size: 11px;
    font-weight: 600;
    color: var(--ink-muted);
    letter-spacing: 0.05em;
    text-transform: uppercase;
  }

  .ei-ph-hint {
    font-size: 11.5px;
    color: var(--ink-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }

  .ei-person {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 7px 10px;
    border-radius: 8px;
    transition:
      background var(--dur-fast) var(--ease-out),
      box-shadow var(--dur-fast) var(--ease-out);
  }

  .ei-person-brushable {
    cursor: pointer;
    user-select: none;
    -webkit-user-select: none;
  }

  .ei-person-brushable:hover {
    background: var(--bg-sidebar);
  }

  .ei-person-brushing,
  .ei-person-brushing:hover {
    background: var(--bg-selected);
    box-shadow: inset 0 0 0 1px var(--border-selected);
  }

  .ei-who {
    flex: 1;
    min-width: 0;
  }

  .ei-nm {
    font-weight: 500;
    font-size: 13px;
    display: flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
  }

  .ei-nm-text {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .ei-you {
    color: var(--ink-muted);
    font-weight: 400;
    flex-shrink: 0;
  }

  .ei-sub {
    font-size: 11.5px;
    color: var(--ink-muted);
    margin-top: 1px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .ei-amt {
    font-size: 13px;
    font-weight: 500;
    flex-shrink: 0;
  }

  .ei-amt-zero {
    color: var(--ink-muted);
    font-weight: 400;
  }

  .ei-act {
    min-width: 58px;
    display: flex;
    justify-content: flex-end;
    flex-shrink: 0;
  }

  .ei-payer-tag {
    font-size: 11.5px;
    color: var(--ink-muted);
    white-space: nowrap;
  }

  .ei-paid-pill {
    height: 24px;
    padding: 0 8px;
    border-radius: 6px;
    font-size: 11.5px;
    font-weight: 500;
    white-space: nowrap;
    color: var(--pos-ink);
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .ei-btn-pay {
    height: 24px;
    padding: 0 9px;
    font-size: 11.5px;
    border-radius: 6px;
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-weight: 500;
    white-space: nowrap;
    transition:
      background var(--dur-fast) var(--ease-out),
      border-color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast);
  }

  .ei-btn-pay:hover {
    border-color: var(--border-strong);
    background: var(--bg-hover);
  }

  .ei-btn-pay:active {
    transform: scale(0.96);
  }

  /* ---------- Collapsible People Row (Self-Claim Mode) ---------- */
  .ei-people-collapsible {
    border-top: 1px solid var(--border-hairline);
  }

  .ei-people-toggle {
    display: flex;
    align-items: center;
    width: 100%;
    min-height: 52px;
    padding: 11px 18px;
    gap: 6px;
    text-align: left;
    color: var(--ink-primary);
    transition: background var(--dur-fast) var(--ease-out);
  }

  .ei-people-toggle:hover {
    background: var(--bg-sidebar);
  }

  .ei-people-toggle-lbl {
    font-size: 14px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .ei-people-toggle-count {
    font-size: 13px;
    color: var(--ink-muted);
  }

  .ei-people-toggle :global(.ei-people-chev) {
    color: var(--ink-muted);
    transition: transform var(--dur-normal) var(--ease-out);
  }

  .ei-people-open .ei-people-toggle :global(.ei-people-chev) {
    transform: rotate(90deg);
  }

  .ei-people-list-self {
    padding: 0 8px 12px;
    animation: ei-unfold 180ms var(--ease-out);
  }

  .ei-person-self {
    min-height: 48px;
  }

  .ei-payer-tag-inline {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    border-radius: var(--radius-full);
    padding: 1px 7px;
    flex-shrink: 0;
  }

  .ei-paid-pill-inline {
    font-size: 11px;
    font-weight: 500;
    color: var(--pos-ink);
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    border-radius: var(--radius-full);
    padding: 1px 6px;
    display: inline-flex;
    align-items: center;
    gap: 3px;
    flex-shrink: 0;
  }

  /* ---------- Portaled Mobile Bottom Sheets & Member Picker ---------- */
  :global(.ei-sheet-backdrop) {
    position: fixed;
    inset: 0;
    z-index: calc(var(--z-popover) - 1);
    background: rgba(15, 23, 42, 0.36);
    backdrop-filter: blur(2px);
    animation: ei-fade-in 140ms ease-out;
  }

  @keyframes ei-fade-in {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  @keyframes ei-sheet-up {
    from {
      opacity: 0;
      transform: translateY(24px);
    }
    to {
      opacity: 1;
      transform: none;
    }
  }

  .ei-sheet-handle {
    display: flex;
    justify-content: center;
    padding: 6px 0 10px;
    flex-shrink: 0;
  }

  .ei-sheet-handle span {
    width: 36px;
    height: 4px;
    border-radius: var(--radius-full);
    background: var(--border-strong);
  }

  :global(.ei-menu.ei-menu-sheet) {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    top: auto;
    width: 100%;
    border-radius: 16px 16px 0 0;
    border-left: none;
    border-right: none;
    border-bottom: none;
    padding: 6px 10px calc(14px + env(safe-area-inset-bottom));
    box-shadow: var(--shadow-modal);
    animation: ei-sheet-up 200ms var(--ease-out);
    transform-origin: bottom center;
  }

  :global(.ei-menu.ei-menu-sheet) .ei-menu-item {
    min-height: 48px;
    padding: 10px 12px;
    font-size: 14px;
  }

  :global(.ei-menu.ei-menu-sheet) .ei-menu-form {
    padding: 8px 6px;
  }

  :global(.ei-menu.ei-menu-sheet) .ei-inp,
  :global(.ei-menu.ei-menu-sheet) .ei-btn {
    height: 44px;
    font-size: 14px;
  }

  :global(.ei-picker) {
    position: fixed;
    width: 252px;
    background: var(--bg-elevated);
    border: 1px solid var(--border-hairline);
    border-radius: 10px;
    box-shadow: var(--shadow-popover);
    padding: 4px;
    z-index: var(--z-popover);
    display: flex;
    flex-direction: column;
    animation: ei-menu-in 150ms var(--ease-out);
    transform-origin: top left;
  }

  :global(.ei-picker.ei-picker-above) {
    transform-origin: bottom left;
  }

  :global(.ei-picker.ei-picker-sheet) {
    left: 0;
    right: 0;
    bottom: 0;
    top: auto;
    width: 100%;
    max-height: 74dvh;
    border-radius: 16px 16px 0 0;
    border-left: none;
    border-right: none;
    border-bottom: none;
    padding: 6px 10px calc(14px + env(safe-area-inset-bottom));
    box-shadow: var(--shadow-modal);
    animation: ei-sheet-up 200ms var(--ease-out);
    transform-origin: bottom center;
  }

  :global(.ei-picker.ei-picker-sheet) .ei-pk-head {
    padding: 6px 10px 10px;
  }

  :global(.ei-picker.ei-picker-sheet) .ei-pk-title {
    font-size: 14px;
  }

  :global(.ei-picker.ei-picker-sheet) .ei-pk-link {
    font-size: 13.5px;
    min-height: 44px;
    min-width: 44px;
    justify-content: center;
    padding: 0 6px;
    display: inline-flex;
    align-items: center;
  }

  :global(.ei-picker.ei-picker-sheet) .ei-pk-row {
    height: 46px;
    padding: 0 10px;
    font-size: 14px;
  }

  .ei-pk-head {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border-subtle);
    margin-bottom: 3px;
    flex-shrink: 0;
  }

  .ei-pk-title {
    flex: 1;
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-primary);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-pk-link {
    font-size: 12px;
    color: var(--focus-ring);
    font-weight: 500;
    flex-shrink: 0;
  }

  .ei-pk-link:hover {
    text-decoration: underline;
  }

  .ei-pk-dot {
    color: var(--ink-muted);
  }

  .ei-pk-list {
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-height: 0;
  }

  .ei-pk-row {
    display: flex;
    align-items: center;
    gap: 9px;
    height: 34px;
    padding: 0 8px;
    border-radius: 6px;
    text-align: left;
    font-size: 12.5px;
    width: 100%;
    color: var(--ink-primary);
    flex-shrink: 0;
    transition: background var(--dur-fast) var(--ease-out);
  }

  .ei-pk-row:hover {
    background: var(--bg-hover);
  }

  .ei-pk-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-pk-row-off .ei-pk-name {
    color: var(--ink-secondary);
  }

  .ei-pk-frac {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  .ei-pk-check {
    color: var(--focus-ring);
    width: 14px;
    display: inline-flex;
    justify-content: flex-end;
    flex-shrink: 0;
  }

  /* ---------- Receipt Lightbox ---------- */
  :global(.ei-lightbox-backdrop) {
    position: fixed;
    inset: 0;
    z-index: var(--z-popover);
    background: rgba(15, 23, 42, 0.72);
    backdrop-filter: blur(4px);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 24px;
  }

  .ei-lightbox-frame {
    position: relative;
    max-width: min(92vw, 680px);
    max-height: 88vh;
    border-radius: 12px;
    overflow: hidden;
    background: var(--bg-canvas);
    box-shadow: var(--shadow-modal);
  }

  .ei-lightbox-close {
    position: absolute;
    top: 10px;
    right: 10px;
    width: 32px;
    height: 32px;
    border-radius: 50%;
    background: rgba(17, 24, 39, 0.72);
    color: #ffffff;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .ei-lightbox-close:hover {
    background: rgba(17, 24, 39, 0.9);
  }

  .ei-lightbox-img {
    display: block;
    max-width: 100%;
    max-height: 88vh;
    object-fit: contain;
  }

  @media (max-width: 767px) {
    .ei-head {
      padding: 14px 16px 12px;
    }

    .ei-btn {
      min-height: 36px;
    }

    .ei-btn-icon {
      width: 36px;
      height: 36px;
    }

    .ei-items {
      padding: 4px 6px;
    }

    .ei-mode-self .ei-items {
      padding: 0;
    }

    .ei-sc-row {
      padding: 12px 16px;
    }

    .ei-unit-selfclaim {
      padding: 8px 16px 8px 28px;
    }

    .ei-extras-row,
    .ei-people-toggle {
      padding-left: 16px;
      padding-right: 16px;
    }

    .ei-extras-form,
    .ei-extras-readonly {
      padding-left: 16px;
      padding-right: 16px;
    }

    .ei-item-act,
    .ei-item-x {
      width: 32px;
      height: 32px;
      opacity: 0.78;
    }

    /* 32px circles and buttons, 12px apart, so each has 44px to itself */
    .ei-strip,
    .ei-unit-avs,
    .ei-item-avs,
    .ei-item-avs-right,
    .ei-item-actions {
      gap: 12px;
    }

    /* Room above the faces for the quantity button */
    .ei-item-top:has(.ei-qty) {
      min-height: 40px;
      margin-top: -4px;
    }

    .ei-item-top .ei-qty {
      height: 28px;
      padding: 0 6px 0 8px;
    }

    .ei-units {
      gap: 0;
      margin-left: 2px;
      padding-left: 6px;
    }

    .ei-units-self {
      margin-left: 0;
      padding-left: 0;
    }

    .ei-unit {
      min-height: 44px;
      padding-block: 6px;
    }

    .ei-people-head {
      min-height: 44px;
      padding-bottom: 0;
    }

    .ei-menu-item,
    .ei-pk-row {
      min-height: 44px;
    }

    .ei-pk-link {
      min-width: 44px;
      min-height: 44px;
    }

    .ei-add-btn {
      min-height: 44px;
      font-size: 13.5px;
    }

    .ei-person {
      min-height: 48px;
      padding: 8px 10px;
    }

    .ei-btn-pay {
      min-height: 34px;
      padding: 0 12px;
      font-size: 12.5px;
    }

    .ei-av {
      --size: 32px;
      font-size: 10.5px;
    }

    .ei-av-sm {
      --size: 28px;
      font-size: 9.5px;
    }

    .ei-unit .ei-av-sm {
      --size: 32px;
    }

    .ei-av-xs {
      --size: 20px;
      font-size: 7.5px;
    }

    .ei-pill {
      height: 32px;
      padding: 0 12px;
      font-size: 12px;
    }

    .ei-pill-sm {
      height: 28px;
      padding: 0 10px;
      font-size: 11.5px;
    }

    .ei-add-grid {
      grid-template-columns: minmax(0, 1fr) 50px minmax(88px, min-content);
    }

    .ei-inp {
      font-size: 14px;
    }
  }
</style>
